package esphome

import "log"

type spatial struct {
	read    func() (on, ok bool)
	set     func(on bool) error
	want    *bool
	working bool
}

func (s *Server) UseSpatial(read func() (on, ok bool), set func(on bool) error) {
	s.spatial = &spatial{read: read, set: set}
}

func (s *Server) listSpatial(conn *conn) error {
	if s.spatial == nil {
		return nil
	}
	var sw pb
	sw.str(1, "stereo_spatial_enhancement")
	sw.fixed32(2, entityKey("stereo_spatial_enhancement"))
	sw.str(3, "Stereo spatial enhancement")
	sw.str(5, spatialIcon)
	sw.boolean(6, false) // assumed_state
	sw.boolean(7, false) // disabled_by_default
	sw.u32(8, entityCategoryNone)
	return s.send(conn, msgListSwitch, sw.b)
}

func (s *Server) readSpatial() []reading {
	on, ok := s.spatial.read()
	if !ok {
		return nil
	}
	return []reading{{key: entityKey("stereo_spatial_enhancement"), value: boolValue(on), ok: true, kind: kindSwitch}}
}

func (s *Server) setSpatialLocked(on bool) {
	s.spatial.want = &on
	if !s.spatial.working {
		s.spatial.working = true
		go s.spatialWorker()
	}
}

func (s *Server) spatialWorker() {
	for {
		s.mu.Lock()
		want := s.spatial.want
		s.spatial.want = nil
		if want == nil {
			s.spatial.working = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.untrustedLog.Printf("esphome api: switching the stereo spatial enhancement %s", onOff(*want))
		if err := s.spatial.set(*want); err != nil {
			log.Print(err)
		}
		s.NoteEqualizer()
	}
}
