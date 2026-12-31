package esphome

import (
	"slices"
	"testing"
)

func testSettings(read func() (int, bool), set func(string, int) error) []Setting {
	return []Setting{
		{ObjectID: "do_not_disturb", Name: "Do not disturb", Max: 1, Read: read,
			Set: func(value int) error { return set("do_not_disturb", value) }},
		{ObjectID: "alarm_and_timer_volume", Name: "Alarm and timer volume", Min: 1, Max: 100, Read: read,
			Set: func(value int) error { return set("alarm_and_timer_volume", value) }},
	}
}

func TestASettingIsASwitchOrASlider(t *testing.T) {
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	value, ok := 1, true
	s.UseSettings(testSettings(func() (int, bool) { return value, ok }, nil))
	entities := listed(t, s)
	i := slices.IndexFunc(entities, func(e map[int]pbField) bool { return string(e[1].data) == "do_not_disturb" })
	if i < 0 || int(entities[i][0].num) != msgListSwitch || entities[i][8].num != entityCategoryConfig {
		t.Error("do not disturb is not a switch under the configuration")
	}
	n := numberIn(entities, "alarm_and_timer_volume")
	if n == nil || float(n[6]) != 1 || float(n[7]) != 100 || n[10].num != entityCategoryNone || string(n[11].data) != "%" {
		t.Errorf("the alarm volume is listed as %v, want a control from 1 to 100%%", n)
	}
	readings := s.readSettings()
	if len(readings) != 2 || readings[0].kind != kindSwitch || readings[1].kind != kindNumber || readings[0].value != 1 || !readings[1].ok {
		t.Errorf("read %+v", readings)
	}
	ok = false
	readings = s.readSettings()
	if len(readings) != 1 || readings[0].kind != kindNumber || readings[0].ok {
		t.Errorf("no answer read as %+v: a switch has no missing state, so it would show off", readings)
	}
}

func TestSettingCommandsThatArriveDuringASetKeepTheLastOfEach(t *testing.T) {
	type set struct {
		id    string
		value int
	}
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	sets, hold := make(chan set), make(chan struct{})
	s.UseSettings(testSettings(nil, func(id string, value int) error {
		sets <- set{id, value}
		<-hold
		return nil
	}))
	c := &conn{out: make(chan frame, 32), sock: fakeAddr{}}
	send := func(msgType int, payload []byte) {
		t.Helper()
		if err := s.handle(c, msgType, payload); err != nil {
			t.Fatal(err)
		}
	}
	disturb := func(id string, on bool) []byte {
		var command pb
		command.fixed32(1, entityKey(id))
		command.boolean(2, on)
		return command.b
	}
	volume := entityKey("alarm_and_timer_volume")
	expect := func(want set) {
		t.Helper()
		if got := <-sets; got != want {
			t.Errorf("set %v, want %v", got, want)
		}
		hold <- struct{}{}
	}
	send(msgNumberCommand, delayCommand(volume, 0))
	first := <-sets
	if first.value != 1 {
		t.Errorf("0 was set as %d, and at 0 the Echo mutes everything", first.value)
	}
	send(msgSwitchCommand, disturb("do_not_disturb", true))
	send(msgSwitchCommand, disturb("do_not_disturb", false))
	send(msgSwitchCommand, disturb("alarm_and_timer_volume", true))
	send(msgNumberCommand, delayCommand(volume, 40))
	send(msgNumberCommand, delayCommand(volume, 250))
	hold <- struct{}{}
	expect(set{"do_not_disturb", 0})
	expect(set{"alarm_and_timer_volume", 100})
	<-s.sensorWake
}
