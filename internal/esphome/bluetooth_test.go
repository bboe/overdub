package esphome

import (
	"slices"
	"testing"
)

func bluetoothServer() (*Server, *[]string) {
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	var asked []string
	s.UseBluetooth(func() { asked = append(asked, "pair") }, func() { asked = append(asked, "forget") },
		func(on bool) { asked = append(asked, "connect "+onOff(on)) })
	return s, &asked
}

func TestTheBluetoothControlsAreListedOnlyWhenWired(t *testing.T) {
	bare := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	s, _ := bluetoothServer()
	for _, tt := range []struct {
		list int
		id   string
		name string
		key  uint32
	}{
		{msgListButton, "pair_bluetooth_speaker", "Pair Bluetooth speaker", s.keyBTPair},
		{msgListButton, "forget_bluetooth_speaker", "Forget Bluetooth speaker", s.keyBTForget},
		{msgListSwitch, "bluetooth_speaker_connected", "Bluetooth speaker connected", s.keyBTOn},
	} {
		if _, _, ok := listedEntity(t, bare, tt.list, tt.id); ok {
			t.Errorf("%s was listed with nothing behind it", tt.id)
		}
		e, _, ok := listedEntity(t, s, tt.list, tt.id)
		if !ok || uint32(e[2].num) != tt.key || string(e[3].data) != tt.name {
			t.Errorf("%s was listed %v as %q, key %d", tt.id, ok, e[3].data, e[2].num)
		}
	}
}

func TestEachBluetoothControlDoesItsOwnThing(t *testing.T) {
	s, asked := bluetoothServer()
	c := &conn{out: make(chan frame, 32), sock: fakeAddr{}}
	press := func(key uint32) []byte {
		var msg pb
		msg.fixed32(1, key)
		return msg.b
	}
	for _, m := range []struct {
		kind    int
		payload []byte
	}{
		{msgButtonCommand, press(s.keyBTPair)},
		{msgButtonCommand, press(s.keyBTForget)},
		{msgButtonCommand, press(s.keyUpdate)},
		{msgSwitchCommand, switchCommand(s.keyBTOn, true)},
		{msgSwitchCommand, switchCommand(s.keyBTOn, false)},
		{msgSwitchCommand, switchCommand(s.keySendspin, true)},
	} {
		if err := s.handle(c, m.kind, m.payload); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"pair", "forget", "connect on", "connect off"}; !slices.Equal(*asked, want) {
		t.Errorf("the controls asked for %q, want %q", *asked, want)
	}
}

func TestTheBluetoothSwitchFollowsTheRoute(t *testing.T) {
	s, _ := bluetoothServer()
	for _, tt := range []struct {
		on, known bool
	}{{true, true}, {false, true}, {false, false}} {
		stubSensors(s)
		s.btRoute = func() (bool, bool) { return tt.on, tt.known }
		readings := s.readLive()
		i := slices.IndexFunc(readings, func(r reading) bool { return r.key == s.keyBTOn })
		if !tt.known {
			if i >= 0 {
				t.Error("an unread route was published as a switch state")
			}
			continue
		}
		if i < 0 || readings[i].kind != kindSwitch || readings[i].value != boolValue(tt.on) {
			t.Errorf("with the route on bluetooth %v, the switch reads %+v", tt.on, readings)
		}
	}
}
