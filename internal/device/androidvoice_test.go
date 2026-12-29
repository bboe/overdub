package device

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const (
	relayURL = "https://127.0.0.1:8443"
	euURL    = "https://bob-dispatch-prod-eu.amazon.com"
)

type fakeAlexa struct {
	sets  []string
	kills []int
	order []string
}

func fakeAndroidVoice(t *testing.T, stored string, onKill func()) *fakeAlexa {
	t.Helper()
	fakeAndroid(t, func([]string) (string, error) { return "", nil })
	oldDB, oldKill, oldProc, oldSet, oldWait := gatewayDBPath, killProcess, procDir, setProp, propWaitFor
	oldAppWait, oldAppPoll := puffinWaitFor, puffinPoll
	t.Cleanup(func() {
		gatewayDBPath, killProcess, procDir, setProp, propWaitFor = oldDB, oldKill, oldProc, oldSet, oldWait
		puffinWaitFor, puffinPoll = oldAppWait, oldAppPoll
	})
	propWaitFor = time.Second
	puffinWaitFor, puffinPoll = 20*time.Millisecond, time.Millisecond
	gatewayDBPath = filepath.Join(t.TempDir(), "miscDatabase.db")
	if stored != "" {
		storeGateway(t, stored)
	}
	procDir = t.TempDir()
	for pid, name := range map[string]string{"41": "amazon.speech.sim", "42": "amazon.speech.simulator"} {
		if err := os.Mkdir(filepath.Join(procDir, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(procDir, pid, "cmdline"), []byte(name+"\x00\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeAlexa{}
	setProp = func(key, value string) error {
		f.sets = append(f.sets, key+"="+value)
		f.order = append(f.order, "set")
		return nil
	}
	killProcess = func(pid int) error {
		f.kills = append(f.kills, pid)
		f.order = append(f.order, "kill")
		if onKill != nil {
			onKill()
		}
		return nil
	}
	return f
}

func storeGateway(t *testing.T, fixture string) {
	t.Helper()
	db, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gatewayDBPath, db, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAnAndroidEndpointIsTheGatewayAlexaSaved(t *testing.T) {
	for fixture, want := range map[string]string{
		"gateway-amazon.db": euURL,
		"gateway-relay.db":  relayURL,
		"unregistered.db":   androidStockVoice,
		"":                  androidStockVoice,
	} {
		fakeAndroidVoice(t, fixture, nil)
		if got, err := SpeechEndpoint(); err != nil || got != want {
			t.Errorf("%q: the endpoint is %q, %v; want %q", fixture, got, err, want)
		}
	}
}

func TestAnAndroidWriteRestartsAlexaAndClearsTheOverride(t *testing.T) {
	f := fakeAndroidVoice(t, "gateway-amazon.db", func() { storeGateway(t, "gateway-relay.db") })
	if err := SendSpeech(context.Background(), relayURL); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.kills, []int{41}) {
		t.Errorf("killed %v, want only Alexa, 41", f.kills)
	}
	if want := []string{"set", "kill", "set"}; !slices.Equal(f.order, want) {
		t.Errorf("the write went %v, want %v: she reads the property only when she starts", f.order, want)
	}
	if want := []string{speechHostProp + "=" + relayURL, speechHostProp + "="}; !slices.Equal(f.sets, want) {
		t.Errorf("set %q, want %q: an override left behind outlives a gateway Amazon chooses", f.sets, want)
	}
}

func TestAnAndroidWriteAStopInterruptsLeavesTheOverrideToTheStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := fakeAndroidVoice(t, "gateway-amazon.db", cancel)
	if err := SendSpeech(ctx, relayURL); err == nil {
		t.Error("an interrupted write was reported as landed")
	}
	if err := SendSpeech(ctx, relayURL); err == nil || len(f.kills) != 1 {
		t.Errorf("a write after the stop restarted Alexa: killed %v", f.kills)
	}
}

func TestAnAndroidWriteAlexaNeverSavesIsAnError(t *testing.T) {
	fakeAndroidVoice(t, "gateway-amazon.db", nil)
	propWaitFor = 20 * time.Millisecond
	if err := SendSpeech(context.Background(), relayURL); err == nil {
		t.Error("a gateway Alexa never saved was reported as landed")
	}
}

func TestAnAndroidUpstreamLeftOnTheRelayIsWrittenBeforeTheRelay(t *testing.T) {
	f := fakeAndroidVoice(t, "gateway-relay.db", nil)
	propWaitFor = 20 * time.Millisecond
	got, err := SpeechUpstream(relayURL)
	if err != nil || got != androidStockVoice {
		t.Errorf("upstream = %q, %v; want %q", got, err, androidStockVoice)
	}
	if len(f.sets) == 0 || f.sets[0] != speechHostProp+"="+androidStockVoice {
		t.Errorf("set %q; Alexa checks her gateway only after a change", f.sets)
	}
}

func TestTheAndroidRelayWaitsForAlexa(t *testing.T) {
	fakeAndroidVoice(t, "gateway-amazon.db", nil)
	procDir = t.TempDir()
	if got, err := SpeechUpstream(relayURL); err == nil {
		t.Errorf("upstream = %q with no Alexa running", got)
	}
}

func TestLeavingAlexaUndoesTheGatewayWhenThePropertyWillNotRead(t *testing.T) {
	was := readProp
	t.Cleanup(func() { readProp = was })
	f := fakeAndroidVoice(t, "gateway-relay.db", func() { storeGateway(t, "gateway-amazon.db") })
	propWaitFor = 20 * time.Millisecond
	readProp = func(string) (string, error) { return "", os.ErrDeadlineExceeded }
	_ = LeaveSpeech(relayURL)
	if len(f.sets) == 0 || f.sets[0] != speechHostProp+"="+androidStockVoice || len(f.kills) != 1 {
		t.Errorf("set %q and killed %v; Alexa was left on a relay that is not running", f.sets, f.kills)
	}
}

func TestAPointAlexaSavedLateDropsTheOverride(t *testing.T) {
	was := readProp
	t.Cleanup(func() { readProp = was })
	f := fakeAndroidVoice(t, "gateway-relay.db", nil)
	readProp = func(string) (string, error) { return relayURL, nil }
	if err := PointSpeech(context.Background(), relayURL); err != nil {
		t.Fatal(err)
	}
	if want := []string{speechHostProp + "="}; !slices.Equal(f.sets, want) || len(f.kills) > 0 {
		t.Errorf("set %q and killed %v, want %q and no restart: she reads it at her next start, when the"+
			" relay may be gone", f.sets, f.kills, want)
	}
}

func TestLeavingAlexaDropsAnOverrideSheHasNotSaved(t *testing.T) {
	was := readProp
	t.Cleanup(func() { readProp = was })
	for held, want := range map[string][]string{
		relayURL: {speechHostProp + "="},
		euURL:    nil,
		"":       nil,
	} {
		f := fakeAndroidVoice(t, "gateway-amazon.db", nil)
		readProp = func(string) (string, error) { return held, nil }
		if err := LeaveSpeech(relayURL); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(f.sets, want) || len(f.kills) > 0 {
			t.Errorf("with %q held: set %q and killed %v, want %q and no restart", held, f.sets, f.kills, want)
		}
	}
}
