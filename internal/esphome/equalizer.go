package esphome

import (
	"log"
	"math"
)

var equalizerBands = []string{"bass", "midrange", "treble"}

type equalizer struct {
	min, max int
	read     func() (map[string]int, bool)
	set      func(map[string]int) error
	want     map[string]int
	working  bool
}

func (s *Server) UseEqualizer(minLevel, maxLevel int, read func() (map[string]int, bool), set func(map[string]int) error) {
	s.equalizer = &equalizer{min: minLevel, max: maxLevel, read: read, set: set}
}

func equalizerBand(key uint32) (string, bool) {
	for _, band := range equalizerBands {
		if entityKey("eq_"+band) == key {
			return band, true
		}
	}
	return "", false
}

func (s *Server) listEqualizer(conn *conn) error {
	if s.equalizer == nil {
		return nil
	}
	for _, band := range equalizerBands {
		var number pb
		number.str(1, "eq_"+band)
		number.fixed32(2, entityKey("eq_"+band))
		number.str(3, "EQ "+band)
		number.str(5, equalizerIcon)
		number.float(6, float32(s.equalizer.min)) // min_value
		number.float(7, float32(s.equalizer.max)) // max_value
		number.float(8, 1)                        // step
		number.boolean(9, false)                  // disabled_by_default
		number.u32(10, entityCategoryNone)
		number.u32(12, numberModeSlider)
		if err := s.send(conn, msgListNumber, number.b); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) readEqualizer() []reading {
	levels, _ := s.equalizer.read()
	var out []reading
	for _, band := range equalizerBands {
		level, ok := levels[band]
		out = append(out, reading{key: entityKey("eq_" + band), value: float32(level), ok: ok, kind: kindNumber})
	}
	return out
}

func (s *Server) setEqualizerLocked(band string, want float32) {
	eq := s.equalizer
	level := int(math.Round(float64(max(float32(eq.min), min(want, float32(eq.max))))))
	if eq.want == nil {
		eq.want = make(map[string]int)
	}
	eq.want[band] = level
	if !eq.working {
		eq.working = true
		go s.equalizerWorker()
	}
}

func (s *Server) equalizerWorker() {
	for {
		s.mu.Lock()
		want := s.equalizer.want
		s.equalizer.want = nil
		if want == nil {
			s.equalizer.working = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.untrustedLog.Printf("esphome api: setting the equalizer to %v", want)
		if err := s.equalizer.set(want); err != nil {
			log.Print(err)
		}
		s.NoteEqualizer()
	}
}

func (s *Server) NoteEqualizer() {
	select {
	case s.sensorWake <- struct{}{}:
	default:
	}
}
