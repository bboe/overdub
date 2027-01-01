package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/bboe/overdub/internal/avs"
	"github.com/bboe/overdub/internal/device"
)

const (
	voiceIdentityPath = "/data/local/bin/.overdub-avs-identity"

	voicePort = 8443
	voiceAddr = "127.0.0.1:8443"
	voiceURL  = "https://" + voiceAddr

	voiceModeFlag  = "voice_mode"
	voiceIntercept = "intercept"
	voiceMonitor   = "monitor"
	voicePass      = "pass through"

	voiceRestMost = time.Hour
)

var voiceModes = []string{voiceIntercept, voiceMonitor, voicePass}

type voiceMode struct {
	keep sync.Mutex

	cutMu   sync.Mutex
	up      bool
	cutting bool
	stopCut chan struct{}

	mu     sync.Mutex
	mode   string
	reply  string
	relay  *avs.Relay
	note   func()
	event  func(namespace, name string)
	answer avs.Answerer
}

func keptVoiceMode() *voiceMode {
	v := &voiceMode{mode: voicePass}
	kept, known, err := device.Text(voiceModeFlag)
	switch {
	case err != nil:
		log.Printf("voice: %v; starting in %s", err, voicePass)
	case known && slices.Contains(voiceModes, kept):
		v.mode = kept
	case known:
		log.Printf("voice: the kept mode %q is not one this build offers; starting in %s", kept, voicePass)
	}
	return v
}

func (v *voiceMode) Mode() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode
}

func (v *voiceMode) Reply() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.reply
}

func (v *voiceMode) Set(choice string) {
	v.mu.Lock()
	v.mode = choice
	if choice != voiceMonitor {
		v.reply = ""
	}
	if v.relay != nil {
		v.relay.Watch(choice == voiceMonitor)
		v.relay.Intercept(choice == voiceIntercept)
	}
	v.mu.Unlock()
	log.Printf("voice: mode %s", choice)
	go v.keepMode()
	go v.cutHybrid()
}

func (v *voiceMode) cutHybrid() {
	if device.IsAndroid() {
		return
	}
	v.cutMu.Lock()
	defer v.cutMu.Unlock()
	if v.up {
		v.cutLocked()
	}
}

func (v *voiceMode) relayUp() {
	if device.IsAndroid() {
		return
	}
	v.cutMu.Lock()
	defer v.cutMu.Unlock()
	v.up = true
	if err := device.RestoreHybrid(); err != nil {
		log.Printf("voice: %v", err)
	}
	v.cutLocked()
}

func (v *voiceMode) cutLocked() {
	on := v.Mode() == voiceIntercept
	if on == v.cutting {
		return
	}
	v.cutting = on
	if on {
		if err := device.CutHybrid(); err != nil {
			log.Printf("voice: %v; Amazon's hybrid engine can still send it what you say", err)
		} else {
			log.Printf("voice: cut Amazon's hybrid engine off from the network")
		}
		v.stopCut = make(chan struct{})
		go device.HoldHybridCut(firewallRe, v.stopCut)
		return
	}
	close(v.stopCut)
	if err := device.RestoreHybrid(); err != nil {
		log.Printf("voice: %v", err)
		return
	}
	log.Printf("voice: gave Amazon's hybrid engine the network back")
}

func (v *voiceMode) keepMode() {
	v.keep.Lock()
	defer v.keep.Unlock()
	mode := v.Mode()
	if err := device.SetText(voiceModeFlag, mode); err != nil {
		log.Printf("voice: %v; %s holds until the next restart", err, mode)
	}
}

func (v *voiceMode) heard(text string) {
	v.mu.Lock()
	if v.mode != voiceMonitor {
		v.mu.Unlock()
		return
	}
	v.reply = text
	note := v.note
	v.mu.Unlock()
	if note != nil {
		note()
	}
}

func (v *voiceMode) serve(relay *avs.Relay) {
	relay.OnSpeech(v.heard)
	relay.UseAnswerer(v.answer)
	relay.OnEvent(v.event)
	v.mu.Lock()
	v.relay = relay
	relay.Watch(v.mode == voiceMonitor)
	relay.Intercept(v.mode == voiceIntercept)
	v.mu.Unlock()
}

func (v *voiceMode) reach(use func(*avs.Relay) error) error {
	v.mu.Lock()
	relay := v.relay
	v.mu.Unlock()
	if relay == nil {
		return errors.New("voice: no relay to reach Alexa through")
	}
	return use(relay)
}

func (v *voiceMode) setBands(levels map[string]int) error {
	return v.reach(func(relay *avs.Relay) error { return relay.SetBands(levels) })
}

func (v *voiceMode) direct(namespace, name string, payload any) error {
	return v.reach(func(relay *avs.Relay) error { return relay.Direct(namespace, name, payload) })
}

var (
	voiceMu       sync.Mutex
	voiceUpstream string
	voiceMoved    string
	voicePending  bool
	voiceRest     time.Duration
	voiceNext     time.Time

	voiceStop, stopFollowing = context.WithCancel(context.Background())

	speechEndpoint = device.SpeechEndpoint
	sendSpeech     = device.SendSpeech
	pointSpeech    = device.PointSpeech
	restoreHybrid  = device.RestoreHybrid
	writeRestarts  = device.IsAndroid
)

func upstreamTarget(upstream string) (string, bool) {
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", false
	}
	if u.Port() == "" {
		return net.JoinHostPort(u.Hostname(), "443"), true
	}
	return u.Host, true
}

func startVoiceRelay(mode *voiceMode) bool {
	cert, caPEM, err := avs.Identity(voiceIdentityPath)
	if err != nil {
		log.Printf("voice: no identity to serve: %v", err)
		return false
	}
	paths, err := avs.TrustPaths(caPEM)
	if err != nil {
		log.Printf("voice: %v", err)
		return false
	}
	body, err := avs.TrustFile(caPEM)
	if err != nil {
		log.Printf("voice: %v", err)
		return false
	}
	if device.IsAndroid() {
		paths = slices.DeleteFunc(paths, func(path string) bool {
			return filepath.Dir(path) != avs.TrustDirSHA1
		})
	}
	var missing []string
	for _, path := range paths {
		if !device.Trusted(path, body) {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		if err := device.Trust(missing, body); err != nil {
			log.Printf("voice: the device will not trust the relay, so Alexa is left alone: %v", err)
			return false
		}
		log.Printf("voice: trusted our own certificate authority as %v", missing)
	}
	upstream, err := device.SpeechUpstream(voiceURL)
	if err != nil {
		log.Printf("voice: no endpoint to pass Alexa's session on to: %v", err)
		return false
	}
	target, ok := upstreamTarget(upstream)
	if !ok {
		log.Printf("voice: %q is not an endpoint to pass Alexa's session on to", upstream)
		return false
	}
	relay := avs.New(voiceAddr, target, cert, device.Dialer(15*time.Second).DialContext)
	mode.serve(relay)
	ln, err := relay.Listen()
	if err != nil {
		log.Printf("voice: %v", err)
		return false
	}
	if err := device.AllowLoopback(voicePort); err != nil {
		log.Printf("voice: Alexa could not reach the relay: %v", err)
		ln.Close()
		return false
	}
	held := make(chan struct{})
	go device.HoldLoopbackOpen(voicePort, firewallRe, held)
	go func() {
		if err := relay.Serve(ln); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("voice: the relay stopped: %v", err)
		}
	}()
	voiceMu.Lock()
	voiceUpstream = upstream
	voicePending = true
	voiced.Store(true)
	voiceMu.Unlock()
	err = takeSpeech(upstream)
	if voiceStop.Err() != nil {
		return true
	}
	if err != nil {
		log.Printf("voice: Alexa was not pointed at the relay: %v", err)
		voiced.Store(false)
		stopVoiceRelay()
		ln.Close()
		close(held)
		return false
	}
	log.Printf("voice: Alexa's session goes through %s to %s", voiceAddr, upstream)
	go mode.relayUp()
	go followGateway(relay)
	return true
}

func relayVoice(mode *voiceMode) {
	if startVoiceRelay(mode) {
		return
	}
	if err := device.LeaveSpeech(voiceURL); err != nil {
		log.Printf("voice: Alexa may still be pointed at a relay that is not running: %v", err)
	}
}

func followGateway(relay *avs.Relay) {
	t := time.NewTicker(firewallRe)
	defer t.Stop()
	for {
		followMove(relay)
		select {
		case <-voiceStop.Done():
			return
		case <-t.C:
		}
	}
}

func restartDue(now time.Time) bool {
	if now.Before(voiceNext) {
		return false
	}
	if now.Sub(voiceNext) > voiceRestMost {
		voiceRest = firewallRe
	}
	voiceNext = now.Add(voiceRest)
	log.Printf("voice: restarting Alexa to point her back at the relay; she is left alone"+
		" for %v after this", voiceRest)
	voiceRest = min(2*voiceRest, voiceRestMost)
	return true
}

func followMove(relay *avs.Relay) {
	now, err := speechEndpoint()
	if err != nil {
		return
	}
	if now == voiceURL {
		voiceMu.Lock()
		defer voiceMu.Unlock()
		if voicePending && pointSpeech(voiceStop, voiceURL) == nil {
			voicePending = false
		}
		return
	}
	target, ok := upstreamTarget(now)
	if !ok {
		return
	}
	voiceMu.Lock()
	defer voiceMu.Unlock()
	if voiceStop.Err() != nil {
		return
	}
	voiceUpstream = now
	relay.SetTarget(target)
	news := now != voiceMoved
	voiceMoved = now
	if news {
		log.Printf("voice: Amazon moved Alexa to %s, so the relay passes her session on there", now)
	}
	if writeRestarts() && !restartDue(time.Now()) {
		return
	}
	voicePending = true
	err = sendSpeech(voiceStop, voiceURL)
	if err != nil && news {
		log.Printf("voice: Alexa was not pointed back at the relay: %v", err)
	}
}

func takeSpeech(upstream string) error {
	if err := sendSpeech(voiceStop, voiceURL); err != nil {
		if voiceStop.Err() != nil {
			return err
		}
		log.Printf("voice: %v; trying again", err)
	}
	if err := pointSpeech(voiceStop, voiceURL); err != nil && !movedDuringStart(upstream) {
		return err
	}
	return nil
}

func movedDuringStart(upstream string) bool {
	now, err := speechEndpoint()
	if err != nil || now == upstream {
		return false
	}
	_, ok := upstreamTarget(now)
	return ok
}

func stopVoiceRelay() {
	stopFollowing()
	voiceMu.Lock()
	upstream, pending := voiceUpstream, voicePending
	voiceMu.Unlock()
	if err := restoreHybrid(); err != nil {
		log.Printf("voice: %v", err)
	}
	if pending {
		if err := sendSpeech(context.Background(), upstream); err != nil {
			log.Printf("voice: %v", err)
		}
	} else if now, err := speechEndpoint(); err == nil && now != voiceURL {
		if _, ok := upstreamTarget(now); ok {
			log.Printf("voice: Alexa's session already goes to %s directly", now)
			return
		}
	}
	if err := pointSpeech(context.Background(), upstream); err != nil {
		log.Printf("voice: Alexa is still pointed at a relay that is gone: %v", err)
		return
	}
	log.Printf("voice: Alexa's session goes to %s directly again", upstream)
}
