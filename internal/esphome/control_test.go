package esphome

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

type fakeControl struct {
	mu   sync.Mutex
	sent []string
	err  error
}

func (f *fakeControl) control(command string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, command)
	return f.err
}

func (f *fakeControl) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

func waitControlIdle(t *testing.T, s *Server) {
	t.Helper()
	waitFor(t, "the control worker", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.ctlWorking && !s.ctlHasPending
	})
}

func transport(s *Server, command uint64) []byte {
	return mediaCommand(s, func(p *pb) {
		p.boolean(2, true)
		p.u32(3, uint32(command))
	})
}

func TestPauseAndPlayAreOfferedOnlyWithSomethingToControl(t *testing.T) {
	s := testServer(t, testPSK(t))
	if got := s.mediaFeatures(); got&(featPause|featPlay) != 0 {
		t.Errorf("feature_flags %d offers pause and play with nothing behind them", got)
	}
	s.UseControl((&fakeControl{}).control)
	if got := s.mediaFeatures(); got&(featPause|featPlay) != featPause|featPlay {
		t.Errorf("feature_flags %d lacks pause or play; home assistant's resume picks a"+
			" player without checking for play, and a player without it fails the call", got)
	}
}

func TestPauseAndPlayGoToTheController(t *testing.T) {
	s := testServer(t, testPSK(t))
	f := &fakeControl{}
	s.UseControl(f.control)
	c := &conn{sock: fakeAddr{}}
	for _, command := range []uint64{mediaPause, mediaPlay} {
		if err := s.handle(c, msgMediaPlayerCmd, transport(s, command)); err != nil {
			t.Fatal(err)
		}
		waitControlIdle(t, s)
	}
	if got, want := f.got(), []string{controlPause, controlPlay}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestAToggleFollowsTheGroup(t *testing.T) {
	s := testServer(t, testPSK(t))
	f := &fakeControl{}
	s.UseControl(f.control)
	c := &conn{sock: fakeAddr{}}
	s.NoteGroup(groupPlaying)
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaToggle)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	s.NoteGroup("stopped")
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaToggle)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	if got, want := f.got(), []string{controlPause, controlPlay}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestTheSpeakerReportsTheGroupAndItsOwnPause(t *testing.T) {
	s := testServer(t, testPSK(t))
	f := &fakeControl{}
	s.UseControl(f.control)
	c := &conn{sock: fakeAddr{}}
	check := func(when string, want uint32) {
		t.Helper()
		if got := s.mediaState(); got != want {
			t.Errorf("%s: the speaker reads %d, want %d", when, got, want)
		}
	}

	check("before anything", mediaStateIdle)
	s.NoteGroup(groupPlaying)
	check("while the group plays", mediaStatePlaying)
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	check("paused while the group has yet to stop", mediaStatePlaying)
	s.NoteGroup("stopped")
	check("after this dot paused the group", mediaStatePaused)
	s.NotePlayback(true)
	check("while an answer plays", mediaStatePlaying)
	s.NotePlayback(false)
	check("after the answer", mediaStatePaused)
	s.NoteGroup(groupPlaying)
	s.NoteGroup("stopped")
	check("after the group played again and stopped on its own", mediaStateIdle)
	s.NoteGroup(groupPlaying)
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	s.NoteGroup("")
	check("with the server gone", mediaStateIdle)
}

func TestAPauseThatFailedIsNotReportedAsPaused(t *testing.T) {
	s := testServer(t, testPSK(t))
	f := &fakeControl{err: errors.New("no server holds this player")}
	s.UseControl(f.control)
	c := &conn{sock: fakeAddr{}}
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	if got := s.mediaState(); got != mediaStateIdle {
		t.Errorf("the speaker reads %d after a pause that never left, want idle", got)
	}
}

func TestWithNothingToControlAPauseDoesNothing(t *testing.T) {
	s := testServer(t, testPSK(t))
	c := &conn{sock: fakeAddr{}}
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	working := s.ctlWorking
	s.mu.Unlock()
	if working {
		t.Error("a pause started a worker with no controller behind it")
	}
}

func TestTheGroupWakesThePollThatPublishesIt(t *testing.T) {
	s := testServer(t, testPSK(t))
	s.NoteGroup(groupPlaying)
	select {
	case <-s.liveWake:
	default:
		t.Error("the group started playing and the poll was not woken, so home assistant" +
			" learns it up to a minute late")
	}
	s.NoteGroup(groupPlaying)
	select {
	case <-s.liveWake:
		t.Error("a group already playing woke the poll again")
	default:
	}
}

func TestAPlayWithTheCommandLeftOffTheWireIsAPlay(t *testing.T) {
	s := testServer(t, testPSK(t))
	f := &fakeControl{}
	s.UseControl(f.control)
	c := &conn{sock: fakeAddr{}}
	cmd := mediaCommand(s, func(p *pb) { p.boolean(2, true) })
	if err := s.handle(c, msgMediaPlayerCmd, cmd); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	if got := f.got(); !slices.Equal(got, []string{controlPlay}) {
		t.Errorf("sent %q, want play: PLAY is 0, and proto3 leaves a zero off the wire", got)
	}
}

func TestAPlayDoesNotReadAsPaused(t *testing.T) {
	s := testServer(t, testPSK(t))
	s.UseControl((&fakeControl{}).control)
	c := &conn{sock: fakeAddr{}}
	s.NoteGroup("stopped")
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPlay)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	if got := s.mediaState(); got != mediaStateIdle {
		t.Errorf("the speaker reads %d after a play the group has yet to follow, want idle", got)
	}
}

func TestAPauseAfterTheGroupStoppedWakesThePoll(t *testing.T) {
	s := testServer(t, testPSK(t))
	s.UseControl((&fakeControl{}).control)
	c := &conn{sock: fakeAddr{}}
	s.NoteGroup(groupPlaying)
	s.NoteGroup("stopped")
	select {
	case <-s.liveWake:
	default:
	}
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	select {
	case <-s.liveWake:
	default:
		t.Error("the speaker turned paused and the poll was not woken, so home assistant" +
			" reads idle until the next tick")
	}
}

func TestAGroupResumedWhileAPauseWasInFlightIsNotLeftPaused(t *testing.T) {
	s := testServer(t, testPSK(t))
	s.UseControl(func(string) error {
		s.NoteGroup(groupPlaying)
		return nil
	})
	c := &conn{sock: fakeAddr{}}
	s.NoteGroup(groupPlaying)
	if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
		t.Fatal(err)
	}
	waitControlIdle(t, s)
	s.NoteGroup("stopped")
	if got := s.mediaState(); got != mediaStateIdle {
		t.Errorf("the speaker reads %d after the group resumed past the pause and then stopped"+
			" on its own, want idle: a stale paused draws home assistant's resume here", got)
	}
}

func TestFailedControlsGoThroughTheLimitedLog(t *testing.T) {
	var out lockedBuffer
	defer restoreLog(t, &out)()
	s := testServer(t, testPSK(t))
	s.UseControl((&fakeControl{err: errors.New("sendspin is switched off")}).control)
	c := &conn{sock: fakeAddr{}}
	for range 30 {
		if err := s.handle(c, msgMediaPlayerCmd, transport(s, mediaPause)); err != nil {
			t.Fatal(err)
		}
		waitControlIdle(t, s)
	}
	if n := strings.Count(out.String(), "could not pause"); n == 0 || n > 20 {
		t.Errorf("%d failures were logged, want between 1 and 20: a peer sends these, and"+
			" only the limited log caps what a peer can make the daemon write", n)
	}
}
