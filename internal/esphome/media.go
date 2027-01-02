package esphome

import (
	"fmt"
	"log"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/bboe/overdub/internal/untrustedlog"
)

// From aioesphomeapi's MediaPlayerEntityFeature.
const (
	featPause         = 1 << 0
	featVolumeSet     = 1 << 2
	featVolumeMute    = 1 << 3
	featPlayMedia     = 1 << 9
	featVolumeStep    = 1 << 10
	featStop          = 1 << 12
	featPlay          = 1 << 14
	featMediaAnnounce = 1 << 20
)

const (
	clipCodec = "flac"

	formatPurposeDefault      = 0
	formatPurposeAnnouncement = 1
)

const (
	mediaStateIdle    = 1
	mediaStatePlaying = 2
	mediaStatePaused  = 3

	mediaPlay       = 0
	mediaPause      = 1
	mediaStop       = 2
	mediaMute       = 3
	mediaUnmute     = 4
	mediaToggle     = 5
	mediaVolumeUp   = 6
	mediaVolumeDown = 7
)

const (
	controlPlay  = "play"
	controlPause = "pause"

	groupPlaying = "playing"
)

type volumeWant struct {
	fraction float32
	absolute bool
	steps    int
}

func (w volumeWant) String() string {
	switch {
	case w.absolute && w.steps != 0:
		return fmt.Sprintf("%.0f%% and %+d steps", w.fraction*100, w.steps)
	case w.absolute:
		return fmt.Sprintf("%.0f%%", w.fraction*100)
	}
	return fmt.Sprintf("%+d steps", w.steps)
}

func mediaState(key uint32, state uint32, volume float32, muted bool) []byte {
	var p pb
	p.fixed32(1, key)
	p.u32(2, state)
	p.float(3, volume)
	p.boolean(4, muted)
	return p.b
}

func (s *Server) mediaStateLocked() uint32 {
	switch {
	case s.mpPlaying || s.groupPlaying:
		return mediaStatePlaying
	case s.paused:
		return mediaStatePaused
	}
	return mediaStateIdle
}

func (s *Server) mediaState() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mediaStateLocked()
}

const (
	routeSpeaker   = "speaker"
	routeJack      = "jack"
	routeBluetooth = "bluetooth"
)

func (s *Server) OmitSpeaker() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speakerless = true
}

func (s *Server) UseInputJack() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputJack = true
}

func (s *Server) jackName() string {
	if s.inputJack {
		return "Line in"
	}
	return "Audio jack"
}

func (s *Server) jackRoute(occupied, known bool) (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputJack {
		return false, true
	}
	return occupied, known
}

func (s *Server) route(btOn, btKnown, occupied, jackKnown bool) (string, bool) {
	route, known := activeRoute(btOn, btKnown, occupied, jackKnown)
	s.mu.Lock()
	defer s.mu.Unlock()
	if route == routeSpeaker && s.speakerless {
		return "", false
	}
	return route, known
}

func activeRoute(btOn, btKnown, occupied, jackKnown bool) (string, bool) {
	if !btKnown {
		return "", false
	}
	if btOn {
		return routeBluetooth, true
	}
	if !jackKnown {
		return "", false
	}
	if occupied {
		return routeJack, true
	}
	return routeSpeaker, true
}

func (s *Server) mediaFeatures() uint32 {
	var flags uint32
	if s.CanSetVolume() {
		flags |= featVolumeSet | featVolumeStep
	}
	if s.CanMute() {
		flags |= featVolumeMute
	}
	if s.play != nil {
		flags |= featPlayMedia | featMediaAnnounce
	}
	if s.play != nil && s.stopPlay != nil {
		flags |= featStop
	}
	if s.control != nil {
		flags |= featPause | featPlay
	}
	return flags
}

func (s *Server) UsePlay(play func(url string, announcement bool) error, stop func()) {
	s.mu.Lock()
	relist := s.play == nil && play != nil
	s.play, s.stopPlay = play, stop
	var dropped []string
	if relist {
		for c := range s.conns {
			dropped = append(dropped, c.sock.RemoteAddr().String())
			delete(s.conns, c)
			c.sock.Close()
		}
	}
	s.mu.Unlock()

	for _, addr := range dropped {
		log.Printf("esphome api: dropped %s so it lists the entities again; the media player "+
			"can play now", addr)
	}
}

func (s *Server) NotePlayback(playing bool) {
	s.mu.Lock()
	before := s.mediaStateLocked()
	s.mpPlaying = playing
	changed := s.mediaStateLocked() != before
	s.mu.Unlock()
	if changed {
		s.wakeLive()
	}
}

func (s *Server) wakeLive() {
	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

func (s *Server) UseControl(control func(command string) error) {
	s.control = control
}

func (s *Server) NoteGroup(state string) {
	s.mu.Lock()
	before := s.mediaStateLocked()
	s.groupPlaying = state == groupPlaying
	if s.groupPlaying || state == "" {
		s.paused = false
		s.resumed++
	}
	changed := s.mediaStateLocked() != before
	s.mu.Unlock()
	if changed {
		s.wakeLive()
	}
}

func (s *Server) controlLocked(conn *conn, command uint64) {
	if s.control == nil {
		conn.noted = fmt.Sprintf("esphome api: %s asked for command %d, and there is nothing "+
			"here to pause or play", conn.sock.RemoteAddr(), command)
		return
	}
	want := controlPlay
	if command == mediaPause || (command == mediaToggle && s.groupPlaying) {
		want = controlPause
	}
	conn.noted = fmt.Sprintf("esphome api: %s asked Sendspin to %s", conn.sock.RemoteAddr(), want)
	s.ctlWant, s.ctlHasPending = want, true
	if s.ctlWorking {
		return
	}
	s.ctlWorking = true
	go s.controlWorker()
}

func (s *Server) controlWorker() {
	for {
		s.mu.Lock()
		if !s.ctlHasPending {
			s.ctlWorking = false
			s.mu.Unlock()
			return
		}
		want, control, resumed := s.ctlWant, s.control, s.resumed
		s.ctlHasPending = false
		s.mu.Unlock()

		if err := control(want); err != nil {
			s.untrustedLog.Printf("sendspin: could not %s: %v", want, err)
			continue
		}
		if want != controlPause {
			continue
		}
		s.mu.Lock()
		before := s.mediaStateLocked()
		s.paused = s.resumed == resumed
		changed := s.mediaStateLocked() != before
		s.mu.Unlock()
		if changed {
			s.wakeLive()
		}
	}
}

func (s *Server) NotePlaybackFailed(detail string) {
	if detail == "" {
		detail = "no reason given"
	}
	s.untrustedLog.Printf("playback: %s", untrustedlog.Cut(detail))
	s.NotePlayback(false)
}

func (s *Server) playLocked(conn *conn, url string, announcement bool) {
	if s.play == nil {
		conn.noted = fmt.Sprintf("esphome api: %s asked to play %s, and there is nothing here "+
			"that plays", conn.sock.RemoteAddr(), untrustedlog.Cut(url))
		return
	}
	conn.noted = fmt.Sprintf("esphome api: %s asked to play %s (announcement=%v)",
		conn.sock.RemoteAddr(), untrustedlog.Cut(url), announcement)

	s.playWant, s.playAnnounce, s.playHasPending = url, announcement, true
	if s.playWorking {
		return
	}
	s.playWorking = true
	go s.playWorker()
}

func (s *Server) stopLocked(conn *conn) {
	if s.stopPlay == nil {
		conn.noted = fmt.Sprintf("esphome api: %s asked to stop, and there is nothing here "+
			"that plays", conn.sock.RemoteAddr())
		return
	}
	conn.noted = fmt.Sprintf("esphome api: %s stopped playback", conn.sock.RemoteAddr())
	s.playWant, s.playHasPending = "", true
	if s.playWorking {
		return
	}
	s.playWorking = true
	go s.playWorker()
}

func (s *Server) playWorker() {
	for {
		s.mu.Lock()
		if !s.playHasPending {
			s.playWorking = false
			s.mu.Unlock()
			return
		}
		url, announcement, play, stop := s.playWant, s.playAnnounce, s.play, s.stopPlay
		s.playHasPending = false
		s.mu.Unlock()

		if url == "" {
			if stop != nil {
				stop()
			}
			continue
		}
		if play == nil {
			continue
		}
		if err := play(url, announcement); err != nil {
			s.untrustedLog.Printf("playback: %s", untrustedlog.Cut(err.Error()))
			s.NotePlayback(false)
		}
	}
}

func (s *Server) UseCommand(send func(text string) error) {
	s.mu.Lock()
	relist := s.command == nil && send != nil
	s.command = send
	if send != nil {
		if _, told := s.published[s.keyText]; !told {
			s.published[s.keyText] = reading{key: s.keyText, ok: true, kind: kindText}
		}
	}
	var dropped []string
	if relist {
		for c := range s.conns {
			dropped = append(dropped, c.sock.RemoteAddr().String())
			delete(s.conns, c)
			c.sock.Close()
		}
	}
	s.mu.Unlock()

	for _, addr := range dropped {
		log.Printf("esphome api: dropped %s so it lists the entities again; alexa commands "+
			"can run now", addr)
	}
}

func (s *Server) hasCommand() bool { return s.command != nil }

func (s *Server) commandLocked(conn *conn, text string) {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n > commandMaxLength {
		conn.noted = fmt.Sprintf("esphome api: %s asked alexa to run %d characters, and the "+
			"box takes %d; it was dropped rather than sent",
			conn.sock.RemoteAddr(), n, commandMaxLength)
		return
	}
	if s.command == nil {
		conn.noted = fmt.Sprintf("esphome api: %s asked alexa to run %s, and no credential was "+
			"found to run it with", conn.sock.RemoteAddr(), untrustedlog.Cut(text))
		return
	}
	if len(s.cmdQueue) >= commandQueue {
		conn.noted = fmt.Sprintf("esphome api: %s asked alexa to run %s, and %d are already "+
			"waiting; it was dropped rather than queued",
			conn.sock.RemoteAddr(), untrustedlog.Cut(text), len(s.cmdQueue))
		return
	}
	if text == "" {
		conn.noted = fmt.Sprintf("esphome api: %s emptied the command box",
			conn.sock.RemoteAddr())
	} else {
		conn.noted = fmt.Sprintf("esphome api: %s asked alexa to run %s",
			conn.sock.RemoteAddr(), untrustedlog.Cut(text))
	}

	s.cmdQueue = append(s.cmdQueue, text)
	if s.cmdWorking {
		return
	}
	s.cmdWorking = true
	go s.commandWorker()
}

func (s *Server) commandWorker() {
	for {
		s.mu.Lock()
		if len(s.cmdQueue) == 0 {
			s.cmdWorking = false
			s.mu.Unlock()
			return
		}
		text, send := s.cmdQueue[0], s.command
		s.cmdQueue = s.cmdQueue[1:]
		s.mu.Unlock()

		if send == nil {
			continue
		}
		s.publish("command", []reading{{key: s.keyText, text: text, ok: true, kind: kindText}})
		if text == "" {
			continue
		}
		if err := send(text); err != nil {
			s.untrustedLog.Printf("alexa command: %v", err)
		}
	}
}

func isFinite(v float32) bool { return !math.IsInf(float64(v), 0) && !math.IsNaN(float64(v)) }

func (s *Server) UseVolumeSetter(set func(step int) error) {
	s.volumeSet = set
}

func (s *Server) UseMute(set func(on bool)) {
	s.muteSet = set
}

func (s *Server) CanMute() bool { return s.muteSet != nil }

func (s *Server) SetSpeakerMute(on bool) {
	if !s.CanMute() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queueMuteLocked(on)
}

func (s *Server) setMuteLocked(conn *conn, on bool) {
	if !s.CanMute() {
		conn.noted = fmt.Sprintf("esphome api: %s asked for a mute, and there is nothing"+
			" here to set", conn.sock.RemoteAddr())
		return
	}
	s.queueMuteLocked(on)
	conn.noted = fmt.Sprintf("esphome api: %s set the mute to %v",
		conn.sock.RemoteAddr(), on)
}

func (s *Server) queueMuteLocked(on bool) {
	s.muteWant, s.muteHasPending = on, true
	if s.muteWorking {
		return
	}
	s.muteWorking = true
	go s.muteWorker()
}

func (s *Server) muteWorker() {
	for {
		s.mu.Lock()
		if !s.muteHasPending {
			s.muteWorking = false
			s.mu.Unlock()
			return
		}
		on, set := s.muteWant, s.muteSet
		s.muteHasPending = false
		s.mu.Unlock()

		set(on)

		select {
		case s.liveWake <- struct{}{}:
		default:
		}
	}
}

func (s *Server) setVolumeLocked(conn *conn, want volumeWant) {
	s.queueVolumeLocked(want)
	conn.noted = fmt.Sprintf("esphome api: %s set the volume to %s",
		conn.sock.RemoteAddr(), s.volWant)
}

func (s *Server) queueVolumeLocked(want volumeWant) {
	if s.volHasPending && !want.absolute {
		s.volWant.steps += want.steps
	} else {
		s.volWant = want
	}
	s.volHasPending = true
	if s.volWorking {
		return
	}
	s.volWorking = true
	go s.volumeWorker()
}

func (s *Server) CanSetVolume() bool { return s.volumeSet != nil }

func (s *Server) SpeakerLevel() (percent int, muted, ok bool) {
	step, max, muted, ok := s.readVolumeStep()
	if !ok {
		return 0, false, false
	}
	return int(math.Round(float64(step) * 100 / float64(max))), muted, true
}

func (s *Server) SetSpeakerVolume(percent int) {
	if !s.CanSetVolume() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queueVolumeLocked(volumeWant{fraction: float32(percent) / 100, absolute: true})
}

func (s *Server) volumeWorker() {
	for {
		s.mu.Lock()
		if !s.volHasPending {
			s.volWorking = false
			s.mu.Unlock()
			return
		}
		want := s.volWant
		s.volHasPending = false
		s.mu.Unlock()

		s.setVolume(want)
	}
}

func (s *Server) setVolume(want volumeWant) {
	s.applyVolume(want)

	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

func (s *Server) applyVolume(want volumeWant) {
	step, max, _, ok := s.readVolumeStep()
	if !ok {
		s.untrustedLog.Printf("volume: asked for %s, and the level could not be read", want)
		return
	}
	target := clampStep(want.target(step, max), max)
	if target == step {
		return
	}
	s.setStep(target, max, want)
}

func (s *Server) setStep(target, max int, want volumeWant) {
	if s.volumeSet == nil {
		s.untrustedLog.Printf("volume: asked for %s, and there is nothing to set it with", want)
		return
	}
	if err := s.volumeSet(target); err != nil {
		s.untrustedLog.Printf("volume: %v", err)
		return
	}
	switch at, _, _, ok := s.readVolumeStep(); {
	case !ok:
		s.untrustedLog.Printf("volume: asked for step %d of %d, and the level could not be"+
			" read back", target, max)
	case at != target:
		s.untrustedLog.Printf("volume: asked for step %d of %d, device is at %d", target, max, at)
	default:
		s.untrustedLog.Printf("volume: step %d of %d", at, max)
	}
}

func (w volumeWant) target(step, max int) int {
	base := step
	if w.absolute {
		base = int(math.Round(float64(w.fraction) * float64(max)))
	}
	return base + w.steps
}

func (s *Server) readVolumeStep() (step, max int, muted, ok bool) {
	v := s.volumes()
	if !v.OK || v.Max <= 0 {
		return 0, 0, false, false
	}
	return v.Step, v.Max, v.Muted, true
}

func clampStep(step, max int) int {
	if step < 0 {
		return 0
	}
	if step > max {
		return max
	}
	return step
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
