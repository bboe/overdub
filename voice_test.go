package main

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"

	"github.com/bboe/overdub/internal/avs"
)

func fakeSpeech(t *testing.T, now string, send func(context.Context, string) error) *avs.Relay {
	t.Helper()
	oldRead, oldSend, oldPoint, oldHybrid := speechEndpoint, sendSpeech, pointSpeech, restoreHybrid
	oldRestarts := writeRestarts
	oldCtx, oldStop, oldUpstream := voiceStop, stopFollowing, voiceUpstream
	t.Cleanup(func() {
		stopFollowing()
		speechEndpoint, sendSpeech, pointSpeech, restoreHybrid = oldRead, oldSend, oldPoint, oldHybrid
		voiceMoved, voicePending = "", false
		voiceRest, voiceNext, writeRestarts = 0, time.Time{}, oldRestarts
		voiceStop, stopFollowing, voiceUpstream = oldCtx, oldStop, oldUpstream
	})
	speechEndpoint = func() (string, error) { return now, nil }
	sendSpeech = send
	restoreHybrid = func() error { return nil }
	voiceStop, stopFollowing = context.WithCancel(context.Background())
	voiceUpstream = "https://avs-alexa-14-na.amazon.com"
	return avs.New(voiceAddr, "avs-alexa-14-na.amazon.com:443", tls.Certificate{}, nil)
}

func TestAnAnswerHeardOutsideMonitorIsDropped(t *testing.T) {
	noted := 0
	v := &voiceMode{mode: voicePass, note: func() { noted++ }}
	v.heard("It's 9:41.")
	if v.Reply() != "" || noted != 0 {
		t.Errorf("in pass through the reply became %q and was published %d times", v.Reply(), noted)
	}
	v.mode = voiceMonitor
	v.heard("It's 9:41.")
	if v.Reply() != "It's 9:41." || noted != 1 {
		t.Errorf("in monitor the reply is %q, published %d times", v.Reply(), noted)
	}
}

func TestAGatewayBecomesADialTarget(t *testing.T) {
	for upstream, want := range map[string]string{
		"https://bob-dispatch-prod-eu.amazon.com": "bob-dispatch-prod-eu.amazon.com:443",
		"https://127.0.0.1:8443":                  "127.0.0.1:8443",
		"http://bob-dispatch-prod-eu.amazon.com":  "",
		"https://":                                "",
		"":                                        "",
	} {
		got, ok := upstreamTarget(upstream)
		if got != want || ok != (want != "") {
			t.Errorf("upstreamTarget(%q) = %q, %v; want %q", upstream, got, ok, want)
		}
	}
}

func TestAStopInterruptsTheFollowersWrite(t *testing.T) {
	const eu = "https://bob-dispatch-prod-eu.amazon.com"
	writing, done := make(chan struct{}), make(chan struct{})
	relay := fakeSpeech(t, eu, func(ctx context.Context, _ string) error {
		close(writing)
		<-ctx.Done()
		return ctx.Err()
	})
	go func() {
		followMove(relay)
		close(done)
	}()
	<-writing
	stopFollowing()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a stop waits on the follower's write, so Alexa stays on a relay that is gone")
	}
	if voiceUpstream != eu {
		t.Errorf("the stop restores %q, not the gateway Amazon chose", voiceUpstream)
	}
}

func TestAStoppedFollowerLeavesAlexaAlone(t *testing.T) {
	relay := fakeSpeech(t, "https://bob-dispatch-prod-eu.amazon.com", func(context.Context, string) error {
		t.Error("the follower pointed Alexa at the relay after the stop")
		return nil
	})
	stopFollowing()
	followMove(relay)
}

func TestAMoveDuringTheStartKeepsTheRelay(t *testing.T) {
	const na = "https://avs-alexa-14-na.amazon.com"
	for now, want := range map[string]bool{
		"https://bob-dispatch-prod-eu.amazon.com": true,
		voiceURL: true,
		na:       false,
		"":       false,
	} {
		fakeSpeech(t, now, nil)
		if got := movedDuringStart(na); got != want {
			t.Errorf("an endpoint of %q after the write: moved %v, want %v", now, got, want)
		}
	}
}

func TestAStopKeepsAGatewayTheFollowerHasNotSeen(t *testing.T) {
	fakeSpeech(t, "https://bob-dispatch-prod-eu.amazon.com", nil)
	pointSpeech = func(_ context.Context, url string) error {
		t.Errorf("the stop wrote %q over the gateway Amazon chose", url)
		return nil
	}
	stopVoiceRelay()
}

func TestAStopRestoresTheUpstreamFromTheRelay(t *testing.T) {
	fakeSpeech(t, voiceURL, nil)
	var got string
	pointSpeech = func(_ context.Context, url string) error { got = url; return nil }
	stopVoiceRelay()
	if got != voiceUpstream {
		t.Errorf("the stop pointed Alexa at %q, want %q", got, voiceUpstream)
	}
}

func TestAStopWritesAfterAWriteItInterrupted(t *testing.T) {
	const eu = "https://bob-dispatch-prod-eu.amazon.com"
	var wrote []string
	relay := fakeSpeech(t, eu, func(ctx context.Context, url string) error {
		wrote = append(wrote, url)
		if url == voiceURL {
			stopFollowing()
		}
		return ctx.Err()
	})
	pointSpeech = func(context.Context, string) error { return nil }
	followMove(relay)
	stopVoiceRelay()
	if len(wrote) != 2 || wrote[1] != eu {
		t.Errorf("wrote %q: a relay write still in flight lands last, on a relay that is gone", wrote)
	}
}

func TestAWriteReadBackLateIsSettledBeforeItIsForgotten(t *testing.T) {
	relay := fakeSpeech(t, voiceURL, nil)
	voicePending = true
	points := 0
	fail := true
	pointSpeech = func(_ context.Context, url string) error {
		if points++; url != voiceURL {
			t.Errorf("settled on %q, want %q", url, voiceURL)
		}
		if fail {
			return errors.New("no answer")
		}
		return nil
	}
	followMove(relay)
	if !voicePending {
		t.Error("a write that could not be settled was forgotten")
	}
	fail = false
	followMove(relay)
	followMove(relay)
	if voicePending || points != 2 {
		t.Errorf("pending %v after %d tries, want settled after 2", voicePending, points)
	}
}

func TestAStopWritesAfterAWriteNeverReadBack(t *testing.T) {
	const eu = "https://bob-dispatch-prod-eu.amazon.com"
	for _, confirmed := range []bool{false, true} {
		var wrote []string
		relay := fakeSpeech(t, eu, func(_ context.Context, url string) error {
			wrote = append(wrote, url)
			return nil
		})
		pointSpeech = func(context.Context, string) error { return nil }
		followMove(relay)
		if confirmed {
			speechEndpoint = func() (string, error) { return voiceURL, nil }
			followMove(relay)
			speechEndpoint = func() (string, error) { return eu, nil }
		}
		stopVoiceRelay()
		want := 2
		if confirmed {
			want = 1
		}
		if len(wrote) != want {
			t.Errorf("read back %v: wrote %q, want %d writes", confirmed, wrote, want)
		}
	}
}

func TestAlexaIsRestartedLessOftenTheLongerSheWillNotStay(t *testing.T) {
	fakeSpeech(t, "", nil)
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var at []time.Duration
	for since := time.Duration(0); since < 6*time.Hour; since += firewallRe {
		if restartDue(start.Add(since)) {
			at = append(at, since)
		}
	}
	if len(at) != 12 || at[0] != 0 || at[1] != firewallRe || at[11]-at[10] != voiceRestMost {
		t.Errorf("6 hours of refusals restarted her at %v", at)
	}
	later := start.Add(24 * time.Hour)
	if !restartDue(later) || !restartDue(later.Add(firewallRe)) {
		t.Error("a move a day later waited for refusals that ended")
	}
}

func TestAMoveInsideTheRestLeavesAlexaRunning(t *testing.T) {
	for _, restarts := range []bool{true, false} {
		writes := 0
		relay := fakeSpeech(t, "https://bob-dispatch-prod-eu.amazon.com", func(context.Context, string) error {
			writes++
			return nil
		})
		writeRestarts = func() bool { return restarts }
		followMove(relay)
		followMove(relay)
		if want := map[bool]int{true: 1, false: 2}[restarts]; writes != want {
			t.Errorf("a write that restarts her %v: 2 looks wrote %d times, want %d", restarts, writes, want)
		}
		voiceRest, voiceNext = 0, time.Time{}
	}
}

func TestAStopDuringTheStartLeavesTheRelayUnwritten(t *testing.T) {
	const na = "https://avs-alexa-14-na.amazon.com"
	fakeSpeech(t, na, func(ctx context.Context, _ string) error {
		stopFollowing()
		return ctx.Err()
	})
	pointSpeech = func(_ context.Context, url string) error {
		t.Errorf("the start wrote %q after the stop, so Alexa stays on a relay that is gone", url)
		return nil
	}
	if err := takeSpeech(na); err == nil {
		t.Error("a start the stop interrupted was reported as done")
	}
}

func TestTheStartsSecondWriteEndsWithTheStop(t *testing.T) {
	const na = "https://avs-alexa-14-na.amazon.com"
	fakeSpeech(t, na, func(context.Context, string) error { return errors.New("not taken up") })
	pointSpeech = func(ctx context.Context, _ string) error {
		stopFollowing()
		return ctx.Err()
	}
	if err := takeSpeech(na); err == nil {
		t.Error("the second write was not given the stop's context, so nothing can cancel it")
	}
}
