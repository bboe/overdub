package esphome

import "testing"

func TestTheSpatialEnhancementIsASwitchAmongTheControls(t *testing.T) {
	s := NewServer("kitchen", "Echo Studio", "", "00:00:5E:00:53:2A", nil)
	find := func() map[int]pbField {
		for _, e := range listed(t, s) {
			if int(e[0].num) == msgListSwitch && string(e[1].data) == "stereo_spatial_enhancement" {
				return e
			}
		}
		return nil
	}
	if find() != nil {
		t.Error("the switch was listed on an Echo that has none wired up")
	}
	on, ok := true, true
	s.UseSpatial(func() (bool, bool) { return on, ok }, nil)
	if e := find(); e == nil || string(e[3].data) != "Stereo spatial enhancement" || e[8].num != entityCategoryNone {
		t.Errorf("listed as %v, want a control", e)
	}
	if r := s.readSpatial(); len(r) != 1 || !r[0].ok || r[0].value != 1 || r[0].kind != kindSwitch {
		t.Errorf("read %+v, want on", r)
	}
	ok = false
	if r := s.readSpatial(); len(r) != 0 {
		t.Errorf("no answer read as %+v: a switch has no missing state, so it would show off", r)
	}
}

func TestOnlyTheLastSpatialCommandDuringASetIsKept(t *testing.T) {
	s := NewServer("kitchen", "Echo Studio", "", "00:00:5E:00:53:2A", nil)
	set, hold := make(chan bool), make(chan struct{})
	s.UseSpatial(nil, func(on bool) error { set <- on; <-hold; return nil })
	c := &conn{out: make(chan frame, 32), sock: fakeAddr{}}
	send := func(on bool) {
		t.Helper()
		var command pb
		command.fixed32(1, entityKey("stereo_spatial_enhancement"))
		command.boolean(2, on)
		if err := s.handle(c, msgSwitchCommand, command.b); err != nil {
			t.Fatal(err)
		}
	}
	send(true)
	if !<-set {
		t.Error("on was sent as off")
	}
	send(true)
	send(false)
	hold <- struct{}{}
	if <-set {
		t.Error("a command that a later one replaced was sent")
	}
	hold <- struct{}{}
	<-s.sensorWake
	waitFor(t, "the worker to stop after the last command", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.spatial.working
	})
}

func TestTheSpatialEnhancementIsPolledOnlyForASubscriber(t *testing.T) {
	s := testServer(t, testPSK(t))
	stubSensors(s)
	reads := 0
	s.UseSpatial(func() (bool, bool) { reads++; return true, true }, nil)
	polled := func() bool {
		for _, r := range s.readTicked() {
			if r.key == entityKey("stereo_spatial_enhancement") {
				return true
			}
		}
		return false
	}
	if polled() || reads != 0 {
		t.Errorf("read %d times with nobody subscribed", reads)
	}
	defer quiet(s, listening(s))
	if !polled() || reads != 1 {
		t.Errorf("read %d times for a subscriber, want its state in the poll once", reads)
	}
}
