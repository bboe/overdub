package esphome

import "log"

type Setting struct {
	ObjectID string
	Name     string
	Icon     string
	Min, Max int
	Read     func() (int, bool)
	Set      func(int) error
}

func (setting Setting) isSwitch() bool { return setting.Max == 1 }

type settings struct {
	offered []Setting
	want    map[uint32]int
	working bool
}

func (s *Server) UseSettings(offered []Setting) { s.settings.offered = offered }

func (s *Server) listSettings(conn *conn) error {
	for _, setting := range s.settings.offered {
		var entity pb
		entity.str(1, setting.ObjectID)
		entity.fixed32(2, entityKey(setting.ObjectID))
		entity.str(3, setting.Name)
		entity.str(5, setting.Icon)
		msgType := msgListSwitch
		if setting.isSwitch() {
			entity.boolean(6, false) // assumed_state
			entity.boolean(7, false) // disabled_by_default
			entity.u32(8, entityCategoryConfig)
		} else {
			msgType = msgListNumber
			entity.float(6, float32(setting.Min)) // min_value
			entity.float(7, float32(setting.Max)) // max_value
			entity.float(8, 1)                    // step
			entity.boolean(9, false)              // disabled_by_default
			entity.u32(10, entityCategoryNone)
			entity.str(11, "%") // unit_of_measurement
			entity.u32(12, numberModeSlider)
		}
		if err := s.send(conn, msgType, entity.b); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) readSettings() []reading {
	var out []reading
	for _, setting := range s.settings.offered {
		value, ok := setting.Read()
		kind := kindNumber
		if setting.isSwitch() {
			if !ok {
				continue
			}
			kind = kindSwitch
		}
		out = append(out, reading{key: entityKey(setting.ObjectID), value: float32(value), ok: ok, kind: kind})
	}
	return out
}

func (s *Server) setSettingLocked(key uint32, isSwitch bool, value int) {
	for _, setting := range s.settings.offered {
		if entityKey(setting.ObjectID) != key || setting.isSwitch() != isSwitch {
			continue
		}
		if s.settings.want == nil {
			s.settings.want = make(map[uint32]int)
		}
		s.settings.want[key] = max(setting.Min, min(value, setting.Max))
		if !s.settings.working {
			s.settings.working = true
			go s.settingsWorker()
		}
	}
}

func (s *Server) settingsWorker() {
	for {
		s.mu.Lock()
		want := s.settings.want
		s.settings.want = nil
		if want == nil {
			s.settings.working = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		for _, setting := range s.settings.offered {
			value, asked := want[entityKey(setting.ObjectID)]
			if !asked {
				continue
			}
			s.untrustedLog.Printf("esphome api: setting %s to %d", setting.ObjectID, value)
			if err := setting.Set(value); err != nil {
				log.Print(err)
			}
		}
		s.NoteSettings()
	}
}

func (s *Server) NoteSettings() {
	select {
	case s.sensorWake <- struct{}{}:
	default:
	}
}
