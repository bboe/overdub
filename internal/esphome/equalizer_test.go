package esphome

import (
	"errors"
	"maps"
	"math"
	"testing"
	"time"
)

func TestTheEqualizerIsListedAsThreeSliders(t *testing.T) {
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	if numberIn(listed(t, s), "eq_bass") != nil {
		t.Error("the equalizer was listed on an Echo that has none wired up")
	}
	s.UseEqualizer(-6, 6, func() (map[string]int, bool) { return nil, false }, nil)
	entities := listed(t, s)
	for _, band := range []string{"bass", "midrange", "treble"} {
		n := numberIn(entities, "eq_"+band)
		if n == nil {
			t.Fatalf("no %s was listed", band)
		}
		if uint32(n[2].num) != entityKey("eq_"+band) || string(n[3].data) != "EQ "+band || float(n[6]) != -6 || float(n[7]) != 6 ||
			float(n[8]) != 1 || n[10].num != entityCategoryNone || n[12].num != numberModeSlider {
			t.Errorf("%s is listed as %v, want a control, a slider from -6 to 6 in steps of 1", band, n)
		}
	}
}

func TestAnEqualizerCommandReachesItsBandAndIsReadBack(t *testing.T) {
	for _, tt := range []struct {
		band  string
		asked float32
		want  int
	}{{"bass", 3, 3}, {"midrange", -2.4, -2}, {"treble", 99, 6}, {"treble", -math.MaxFloat32, -6}} {
		s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
		set := make(chan map[string]int, 1)
		s.UseEqualizer(-6, 6, nil, func(levels map[string]int) error { set <- levels; return nil })
		c := &conn{out: make(chan frame, 32), sock: fakeAddr{}}
		if err := s.handle(c, msgNumberCommand, delayCommand(entityKey("eq_"+tt.band), tt.asked)); err != nil {
			t.Fatal(err)
		}
		if got := <-set; !maps.Equal(got, map[string]int{tt.band: tt.want}) {
			t.Errorf("%s at %v set %v, want %d", tt.band, tt.asked, got, tt.want)
		}
		select {
		case <-s.sensorWake:
		case <-time.After(5 * time.Second):
			t.Fatal("nothing read the level back, so Home Assistant shows the old one for a minute")
		}
	}
}

func TestEqualizerCommandsThatArriveDuringAWriteBecomeOne(t *testing.T) {
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	set, hold := make(chan map[string]int), make(chan struct{})
	s.UseEqualizer(-6, 6, nil, func(levels map[string]int) error {
		set <- levels
		<-hold
		return errors.New("refused")
	})
	c := &conn{out: make(chan frame, 32), sock: fakeAddr{}}
	send := func(band string, level float32) {
		t.Helper()
		if err := s.handle(c, msgNumberCommand, delayCommand(entityKey("eq_"+band), level)); err != nil {
			t.Fatal(err)
		}
	}
	send("bass", 1)
	<-set
	if c.noted != "" {
		t.Errorf("a command noted %q: a drag would spend the peer log's minute", c.noted)
	}
	send("bass", 2)
	send("bass", 4)
	send("treble", -1)
	hold <- struct{}{}
	if got := <-set; !maps.Equal(got, map[string]int{"bass": 4, "treble": -1}) {
		t.Errorf("the next write set %v, want the last level of each band", got)
	}
	hold <- struct{}{}
}

func TestAnEqualizerThatDoesNotAnswerIsMissing(t *testing.T) {
	s := NewServer("kitchen", "Echo Dot", "", "00:00:5E:00:53:2A", nil)
	levels, ok := map[string]int{"bass": 2, "midrange": 0, "treble": -3}, true
	s.UseEqualizer(-6, 6, func() (map[string]int, bool) { return levels, ok }, nil)
	for band, level := range levels {
		if r, found := numberReading(s.readEqualizer(), entityKey("eq_"+band)); !found || !r.ok || r.value != float32(level) {
			t.Errorf("%s read %+v, want %d", band, r, level)
		}
	}
	levels, ok = nil, false
	for _, r := range s.readEqualizer() {
		if r.ok {
			t.Errorf("a band with no answer read %+v: a flat equalizer is a real setting", r)
		}
	}
}
