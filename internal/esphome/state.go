package esphome

import (
	"fmt"
	"log"
	"strconv"
	"time"
)

const (
	kindSensor = iota
	kindBinary
	kindSelect
	kindSwitch
	kindMedia
	kindText
	kindTextSensor
	kindNumber
	kindUpdate
)

const (
	luxStep  float32 = 5
	luxShare float32 = 0.1
)

type UpdateState struct {
	Current     string
	Latest      string
	Title       string
	Notes       string
	URL         string
	InProgress  bool
	HasProgress bool
	Progress    float32
}

type reading struct {
	key   uint32
	value float32
	text  string
	muted bool
	state uint32
	ok    bool
	kind  int

	update UpdateState
}

func (s *Server) readTicked() []reading {
	up, upOK := s.uptime()
	signal, signalOK := s.wifi()
	out := []reading{
		{key: s.keyUptime, value: up, ok: upOK},
		{key: s.keyWifi, value: signal, ok: signalOK},
		s.readLux(),
	}
	if s.anyStateSubscriber() {
		registered, alexaOK := s.alexa()
		out = append(out, reading{
			key: s.keyAlexa, value: boolValue(registered), ok: alexaOK, kind: kindBinary,
		})
		connected, connectedOK := s.btDevice()
		out = append(out, reading{
			key: s.keyBTDevice, text: connected, ok: connectedOK, kind: kindTextSensor,
		})
		keys, keysOK := s.keyList()
		out = append(out, reading{key: s.keyKeyList, text: keys, ok: keysOK, kind: kindTextSensor})
		if s.equalizer != nil {
			out = append(out, s.readEqualizer()...)
		}
		out = append(out, s.readSettings()...)
		if s.spatial != nil {
			out = append(out, s.readSpatial()...)
		}
	}
	for _, b := range s.buttons {
		out = append(out, reading{key: b.keyMode, text: b.mode(), ok: true, kind: kindSelect})
	}
	if s.voiceMode != nil {
		out = append(out, reading{key: s.keyVoice, text: s.voiceMode(), ok: true, kind: kindSelect})
	}
	return out
}

func (s *Server) readLux() reading {
	lux, ok := s.lux()
	r := reading{key: s.keyLux, value: lux, ok: ok}
	if !ok {
		return r
	}
	s.mu.Lock()
	was := s.published[s.keyLux]
	s.mu.Unlock()
	moved := lux - was.value
	if moved < 0 {
		moved = -moved
	}
	if was.ok && moved < max(luxStep, luxShare*was.value) {
		return was
	}
	return r
}

func (s *Server) UsePlaying(now func() string) {
	s.mu.Lock()
	s.nowPlaying = now
	s.mu.Unlock()
}

func (s *Server) NotePlaying() {
	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

func (s *Server) readPlaying() reading {
	s.mu.Lock()
	now := s.nowPlaying
	s.mu.Unlock()
	if now == nil {
		return reading{key: s.keyPlaying, kind: kindTextSensor}
	}
	return reading{key: s.keyPlaying, text: now(), ok: true, kind: kindTextSensor}
}

func (s *Server) readLive() []reading {
	cpu, cpuOK := s.cpu()
	memory, memoryOK := s.memory()
	volumes := s.volumes()
	occupied, jackOK := s.jack()
	btOn, btOK := s.btRoute()
	muted, micOK := s.micMute()
	out := []reading{
		{key: s.keyCPU, value: cpu, ok: cpuOK},
		{key: s.keyMemory, value: memory, ok: memoryOK},
		{key: s.keyVolume, value: volumes.Percent, ok: volumes.OK},
		{key: s.keyJackOn, value: boolValue(occupied), ok: jackOK, kind: kindBinary},
	}
	occupied, jackOK = s.jackRoute(occupied, jackOK)
	route, routeKnown := s.route(btOn, btOK, occupied, jackOK)
	out = append(out, reading{key: s.keyOutput, text: route, ok: routeKnown, kind: kindTextSensor})
	s.routeObserved(activeRoute(btOn, btOK, occupied, jackOK))
	if volumes.OK && volumes.Max > 0 {
		out = append(out, reading{
			key:   s.keySpeaker,
			value: float32(volumes.Step) / float32(volumes.Max),
			muted: volumes.Muted,
			state: s.mediaState(),
			ok:    true,
			kind:  kindMedia,
		})
	}
	if micOK {
		s.micObserved(muted)
		out = append(out, reading{key: s.keyMicMute, value: boolValue(muted), ok: true, kind: kindSwitch})
	}
	if s.connectSpeaker != nil && btOK {
		out = append(out, reading{key: s.keyBTOn, value: boolValue(btOn), ok: true, kind: kindSwitch})
	}
	if s.sendspinOn != nil {
		out = append(out, reading{key: s.keySendspin, value: boolValue(s.sendspinOn()), ok: true, kind: kindSwitch})
	}
	if s.delayMS != nil {
		out = append(out, reading{key: s.keyDelay, value: float32(s.delayMS()), ok: true, kind: kindNumber})
	}
	return out
}

func (s *Server) routeObserved(route string, known bool) {
	if !known {
		return
	}
	last := s.lastRoute
	s.lastRoute = route
	switch {
	case last == "" || route == last:
	case route == routeBluetooth || last == routeBluetooth:
		s.NoteSettings()
	default:
		time.AfterFunc(s.jackSettles, s.NoteSettings)
	}
}

func boolValue(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func (s *Server) snapshot() []reading {
	readings := make([]reading, 0, len(s.published))
	for _, r := range s.published {
		readings = append(readings, r)
	}
	return readings
}

func (s *Server) sendSensorsAt(conn *conn, readings []reading) error {
	for _, r := range readings {
		msgType, payload := msgSensorState, floatState(r.key, r.value, !r.ok)
		switch r.kind {
		case kindBinary:
			msgType, payload = msgBinarySensorState, binaryState(r.key, r.value != 0, !r.ok)
		case kindSelect:
			msgType, payload = msgSelectState, selectState(r.key, r.text)
		case kindSwitch:
			msgType, payload = msgSwitchState, switchState(r.key, r.value != 0)
		case kindMedia:
			msgType, payload = msgMediaPlayerState, mediaState(r.key, r.state, r.value, r.muted)
		case kindText:
			msgType, payload = msgTextState, textState(r.key, r.text, false)
		case kindTextSensor:
			msgType, payload = msgTextSensorState, textState(r.key, r.text, !r.ok)
		case kindNumber:
			msgType, payload = msgNumberState, floatState(r.key, r.value, !r.ok)
		case kindUpdate:
			msgType, payload = msgUpdateState, updateState(r.key, r.update, !r.ok)
		}
		if err := s.send(conn, msgType, payload); err != nil {
			return err
		}
	}
	return nil
}

func textState(key uint32, text string, missing bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.str(2, text)
	p.boolean(3, missing)
	return p.b
}

func updateState(key uint32, u UpdateState, missing bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.boolean(2, missing)
	p.boolean(3, u.InProgress)
	p.boolean(4, u.HasProgress)
	p.float(5, u.Progress)
	p.str(6, u.Current)
	p.str(7, u.Latest)
	p.str(8, u.Title)
	p.str(9, u.Notes)
	p.str(10, u.URL)
	return p.b
}

func selectState(key uint32, choice string) []byte {
	var p pb
	p.fixed32(1, key)
	p.str(2, choice)
	return p.b
}

func switchState(key uint32, on bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.boolean(2, on)
	return p.b
}

func binaryState(key uint32, on, missing bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.boolean(2, on)
	p.boolean(3, missing)
	return p.b
}

func floatState(key uint32, v float32, missing bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.float(2, v)
	p.boolean(3, missing)
	return p.b
}

func (s *Server) eachConn(what string, wants func(*conn) bool, send func(*conn) error) []string {
	var failed []string
	for conn := range s.conns {
		if !wants(conn) {
			continue
		}
		if err := send(conn); err != nil {
			failed = append(failed, fmt.Sprintf("esphome api: %s to %s failed: %v",
				what, conn.sock.RemoteAddr(), err))
			delete(s.conns, conn)
			conn.sock.Close()
		}
	}
	return failed
}

func wantsStates(c *conn) bool { return c.states }

func wantsServices(c *conn) bool { return c.services }

func (s *Server) publish(what string, readings []reading) []reading {
	s.mu.Lock()
	var changed []reading
	for _, r := range readings {
		if was, told := s.published[r.key]; told && was == r {
			continue
		}
		s.published[r.key] = r
		changed = append(changed, r)
	}
	var failed []string
	if len(changed) > 0 {
		failed = s.eachConn(what, wantsStates, func(c *conn) error {
			return s.sendSensorsAt(c, changed)
		})
	}
	s.mu.Unlock()
	for _, line := range failed {
		s.untrustedLog.Printf("%s", line)
	}
	return changed
}

func (s *Server) FirePress(objectID string, eventType EventType, count int, holdFor time.Duration) {
	b := s.button(objectID)
	if b == nil {
		return
	}
	var event pb
	event.fixed32(1, b.keyEvent)
	event.str(2, string(eventType))

	var action pb
	action.str(1, "esphome.overdub_pressed")
	action.sub(2, kv("event_type", string(eventType)))
	action.sub(2, kv("device", s.name))
	action.sub(2, kv("button", b.objectID))
	if count > 0 {
		action.sub(3, kv("multi_press_count", strconv.Itoa(count)))
	}
	if holdFor > 0 {
		action.sub(3, kv("held_ms", strconv.FormatInt(holdFor.Milliseconds(), 10)))
	}
	action.boolean(5, true) // is_event

	s.mu.Lock()
	failed := s.eachConn("event", wantsStates, func(c *conn) error {
		return s.send(c, msgEventState, event.b)
	})
	failed = append(failed, s.eachConn("event count", wantsServices, func(c *conn) error {
		return s.send(c, msgHomeassistantAct, action.b)
	})...)
	s.mu.Unlock()
	for _, line := range failed {
		s.untrustedLog.Printf("%s", line)
	}
}

func kv(key, value string) []byte {
	var p pb
	p.str(1, key)
	p.str(2, value)
	return p.b
}

func (s *Server) Poll(sensorTick, liveTick time.Duration) {
	go s.PollSensors(sensorTick)
	go s.PollLive(liveTick)
}

func (s *Server) PollSensors(every time.Duration) {
	if every < MinSensorTick {
		log.Printf("esphome api: sensor tick of %v raised to the %v floor", every, MinSensorTick)
		every = MinSensorTick
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		_ = s.adbHold()
		s.publish("sensors", s.readTicked())
		read := time.Now()
		select {
		case <-tick.C:
		case <-s.sensorWake:
			if left := s.wakeGap - time.Since(read); left > 0 {
				time.Sleep(left)
			}
		}
	}
}

func (s *Server) PollLive(every time.Duration) {
	if every <= 0 {
		log.Printf("esphome api: live tick of %v raised to %v", every, minLiveReadGap)
		every = minLiveReadGap
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	var lastWake time.Time
	woke, owed := false, false
	ticks := 0
	watched := false
	for {
		listening := s.anyStateSubscriber()
		if listening != watched {
			if !listening {
				s.mu.Lock()
				delete(s.published, s.keyPlaying)
				s.mu.Unlock()
				s.lastRoute = ""
			}
			watched = listening
		}
		serve := listening && owed && time.Since(lastWake) >= s.wakeGap
		if serve {
			lastWake, owed = time.Now(), false
		}
		if listening && (!woke || serve) {
			var readings []reading
			if serve || ticks%SoundEvery == 0 {
				readings = append(readings, s.readPlaying())
			}
			if serve || ticks%HeavyEvery == 0 {
				readings = append(readings, s.readLive()...)
			}
			if len(readings) > 0 {
				s.publish("live", readings)
			}
		}
		if !woke {
			ticks++
		}
		select {
		case <-tick.C:
			woke = false
		case <-s.liveWake:
			woke, owed = true, true
		}
	}
}

func (s *Server) anyStateSubscriber() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateSubscriberBesides(nil)
}

func (s *Server) stateSubscriberBesides(except *conn) bool {
	for conn := range s.conns {
		if conn != except && conn.states {
			return true
		}
	}
	return false
}
