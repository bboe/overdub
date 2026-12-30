package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bboe/overdub/internal/alexa"
	"github.com/bboe/overdub/internal/audio"
	"github.com/bboe/overdub/internal/avs"
	"github.com/bboe/overdub/internal/button"
	"github.com/bboe/overdub/internal/clip"
	"github.com/bboe/overdub/internal/device"
	"github.com/bboe/overdub/internal/esphome"
	"github.com/bboe/overdub/internal/evdev"
	"github.com/bboe/overdub/internal/mdns"
	"github.com/bboe/overdub/internal/sendspin"
	"github.com/bboe/overdub/internal/untrustedlog"
	"github.com/bboe/overdub/internal/update"
)

const (
	actionKey = 138
	muteKey   = 113
	wifiIface = device.WifiInterface
	apiPort   = 6053

	noiseKeyPath      = "/data/local/bin/.overdub-noise-key"
	sendspinKeyPath   = "/data/local/bin/.overdub-sendspin-key"
	sendspinPairsPath = "/data/local/bin/.overdub-sendspin-pairs"
	sendspinLastPath  = "/data/local/bin/.overdub-sendspin-last"

	binPath    = "/data/local/bin/overdub"
	prevPath   = binPath + ".prev"
	trialPath  = "/data/local/bin/.overdub-trial"
	failedPath = "/data/local/bin/.overdub-failed"
	trialWait  = 60 * time.Second
	bootPath   = "/data/local/bin/overdub.sh"

	updateFirst = time.Minute
	updateEvery = 6 * time.Hour
	updateRetry = 30 * time.Minute
	updateWait  = 5 * time.Minute

	rebootWait = 30 * time.Second

	sendspinBuffer          = 500
	sendspinBluetoothBuffer = 900
	sendspinAndroidBuffer   = 700
	sendspinLead            = 350
	sendspinBluetoothLead   = 1100

	nodeWait    = 60 * time.Second
	guardWait   = 2 * time.Second
	volumeWait  = 30 * time.Second
	addressWait = 5 * time.Minute
	macWait     = 60 * time.Second
	macRetry    = 30 * time.Second
	sensorTick  = 60 * time.Second
	liveTick    = 500 * time.Millisecond
	firewallRe  = 30 * time.Second

	holdTime = 600 * time.Millisecond

	commandRetry = 5 * time.Minute

	clipDial          = 15 * time.Second
	clipHeaderWait    = 15 * time.Second
	announceDuckLevel = 20

	multiGap = 350 * time.Millisecond
)

var releasesURL = "https://api.github.com/repos/bboe/overdub/releases?per_page=10"

var advertised atomic.Pointer[mdns.Responder]

var api atomic.Pointer[esphome.Server]

var switched atomic.Pointer[sendspinSwitch]

var (
	alexaPlaying atomic.Bool
	clipPlaying  atomic.Bool
)

func elsewhere() bool { return alexaPlaying.Load() || clipPlaying.Load() }

type nowPlaying struct {
	mu     sync.Mutex
	alexa  string
	clip   bool
	stream func() bool
}

var sounding nowPlaying

func (p *nowPlaying) change(mutate func()) {
	p.mu.Lock()
	mutate()
	p.mu.Unlock()
	if server := api.Load(); server != nil {
		server.NotePlaying()
	}
}

func (p *nowPlaying) current() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.alexa != "" && p.alexa != "content":
		return p.alexa
	case p.clip:
		return "clip"
	case p.alexa != "":
		return p.alexa
	case p.stream != nil && p.stream():
		return "sendspin"
	}
	return ""
}

func noteElsewhere() {
	if s := switched.Load(); s != nil {
		s.noteElsewhere()
	}
}

func noteAlexaPlaying(playing bool) {
	alexaPlaying.Store(playing)
	noteElsewhere()
}

type ducker struct {
	set  func(percent int)
	clip func(percent int)

	mu         sync.Mutex
	alexa      int
	announcing bool
}

func (d *ducker) alexaAt(percent int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alexa = percent
	d.apply()
}

func (d *ducker) announce(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.announcing = on
	d.apply()
}

func (d *ducker) apply() {
	level := d.alexa
	if level == 0 {
		level = 100
	}
	if d.clip != nil {
		d.clip(level)
	}
	if d.announcing {
		level = min(level, announceDuckLevel)
	}
	d.set(level)
}

func noteClip(d *ducker, playing, announcement bool) {
	d.announce(playing && announcement)
	sounding.change(func() { sounding.clip = playing })
	if clipPlaying.Swap(playing && !announcement) != (playing && !announcement) {
		noteElsewhere()
	}
	server := api.Load()
	if server == nil {
		return
	}
	server.NotePlayback(playing)
}

func newClips(chime *audio.Chime, d *ducker) *clip.Player {
	dial := device.Dialer(clipDial)
	return &clip.Player{
		Open: func(rate int, done func()) (clip.Feed, error) {
			f, err := chime.OpenFeed(rate, done)
			if err != nil {
				return nil, err
			}
			return f, nil
		},
		Client: &http.Client{Transport: &http.Transport{
			DialContext:           dial.DialContext,
			ResponseHeaderTimeout: clipHeaderWait,
			TLSHandshakeTimeout:   clipHeaderWait,
			DisableKeepAlives:     true,
		}},
		OnStart: func(announcement bool) { noteClip(d, true, announcement) },
		OnEnd: func(announcement bool, err error) {
			noteClip(d, false, announcement)
			if server := api.Load(); server != nil && err != nil {
				server.NotePlaybackFailed(err.Error())
			}
		},
	}
}

var voiced atomic.Bool

func withdraw() {
	if r := advertised.Load(); r != nil {
		r.Goodbye()
	}
}

func stopping() {
	withdraw()
	if s := switched.Load(); s != nil {
		s.flush()
	}
	if voiced.Load() {
		stopVoiceRelay()
	}
}

func restartReaders(i *button.Interceptor) {
	clone, err := i.CloneNode(nodeWait)
	if err != nil {
		log.Printf("warning: %v; key readers were not restarted, and keys passed on may"+
			" reach nothing until a reboot", err)
		return
	}
	restart := func(why string) {
		began := time.Now()
		restarted, err := device.RestartInputReaders(clone, inputName)
		if err != nil {
			log.Printf("warning: %v; keys passed on may reach nothing until a reboot", err)
		}
		if len(restarted) > 0 {
			log.Printf("restarted %s %s, onto the clone at %s, read back in %v",
				strings.Join(restarted, " and "), why, clone, time.Since(began).Round(time.Millisecond))
		}
	}
	err = device.WatchInputNodes(func() { restart("at start") }, func(names []string) {
		for _, name := range names {
			if name != filepath.Base(clone) {
				restart("off a destroyed input node")
				return
			}
		}
	})
	log.Printf("warning: %v; a key reader left holding a destroyed node is not restarted", err)
}

func voiceOffered(lipc, android bool) bool { return (lipc || android) && !deviceSealed }

func offerRestart(server interface {
	OmitADBKeys()
	UseRestart(restart func())
}, restart func()) {
	if deviceSealed {
		log.Printf("verity seals this %s's system, so root and this daemon last until the"+
			" next reboot; voice modes, the restart button and set_adb_keys are not offered", deviceModel)
		server.OmitADBKeys()
		return
	}
	server.UseRestart(restart)
}

func inputName(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return evdev.DeviceName(f)
}

var (
	deviceBoard, deviceModel string
	deviceSealed             bool
)

func serve(flags config) error {
	psk, err := loadPSK(noiseKeyPath)
	if err != nil {
		return err
	}
	deviceBoard = device.Board()
	deviceModel = device.ModelName(deviceBoard)

	if deviceBoard == "" {
		log.Print("warning: ro.product.device reads empty, so the model is shown as Echo")
	}

	if deviceSealed, err = device.SystemSealed(); err != nil {
		return err
	}

	actionNode, err := button.FindNode(nodeWait, actionKey)
	if err != nil {
		return err
	}
	i, err := button.Open(actionNode, nodeWait, buttonStart())
	if err != nil {
		return err
	}
	defer i.Close()
	keys := keyOwners(i)
	muteGuard = volumeGuardFor(i)
	go restartReaders(i)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		stopping()
		i.Close()
		os.Exit(0)
	}()

	chime, err := audio.NewChime(func(rate int) int { return device.OutputLagMS(deviceBoard, rate, device.JackRouted()) },
		device.LosesBluetoothVolume(deviceBoard))
	if err != nil {
		log.Printf("warning: %v; presses will be silent", err)
		chime = nil
	} else {
		defer chime.Close()
	}

	var player sendspin.Player
	var clips *clip.Player
	if chime != nil {
		player = chimePlayer{chime: chime}
		sounding.change(func() { sounding.stream = chime.Streaming })
		d := &ducker{set: chime.Duck, clip: chime.DuckClips}
		clips = newClips(chime, d)
		go (&alexa.FocusWatcher{Android: device.LogsAudioFocus(deviceBoard), OnLevel: d.alexaAt, OnMusic: func(playing bool) {
			noteAlexaPlaying(playing)
			if playing {
				clips.Yield()
			}
		}, OnSound: func(channel string) {
			sounding.change(func() { sounding.alexa = channel })
		}}).Run()
	}

	go serveAPI(flags.Name, psk, i, keys, player, clips, chime)

	var held []string
	for code, b := range buttons {
		if owner := keys[code]; owner != nil {
			held = append(held, fmt.Sprintf("%d %s (%v) on %s", code, b.objectID, b.start, owner.Path()))
		}
	}
	sort.Strings(held)
	log.Printf("watching %s", strings.Join(held, ", "))

	chains := map[uint16]*button.MultiPress{}
	for code, b := range buttons {
		objectID := b.objectID
		chains[code] = button.NewMultiPress(multiGap, holdTime,
			func(g button.Gesture, count int, holdFor time.Duration) {
				event, ok := pressEvent(g)
				if !ok {
					log.Printf("%s %d: gesture %v has no esphome name; not reported", objectID, code, g)
					return
				}
				switch {
				case holdFor > 0:
					log.Printf("%s %d: %s (held %v)", objectID, code, event, holdFor.Round(time.Millisecond))
				case count > 0:
					log.Printf("%s %d: %s (%d)", objectID, code, event, count)
				default:
					log.Printf("%s %d: %s", objectID, code, event)
				}
				if server := api.Load(); server != nil {
					server.FirePress(objectID, event, count, holdFor)
				}
			})
	}

	down := func(code uint16, mode button.Mode) {
		chains[code].Down()
		if chime == nil || !chimes(code, mode) {
			return
		}
		go func() {
			if err := chime.Play(); err != nil {
				log.Printf("chime: %v", err)
			}
		}()
	}
	up := func(code uint16, _ button.Mode, held time.Duration) { chains[code].Up(held) }
	if w := keys[muteKey]; w != nil && w != i {
		defer w.Close()
		watchedDown := func(code uint16, mode button.Mode) {
			if echoes.down(code) {
				log.Printf("mute_button %d: the driver's key for the daemon's own mute; not reported", code)
				return
			}
			down(code, mode)
		}
		watchedUp := func(code uint16, mode button.Mode, held time.Duration) {
			if !echoes.up(code) {
				up(code, mode, held)
			}
		}
		go func() {
			err := w.Run(watchedDown, watchedUp)
			log.Printf("mute_button: watching %s stopped: %v; its presses go unreported until"+
				" the daemon restarts", w.Path(), err)
		}()
	}
	return i.Run(down, up)
}

func keyOwners(i *button.Interceptor) map[uint16]*button.Interceptor {
	owners := map[uint16]*button.Interceptor{}
	for code, b := range buttons {
		if i.Declares(code) {
			owners[code] = i
			continue
		}
		path, err := button.FindNode(0, code)
		if err == nil {
			owners[code], err = button.Watch(path, map[uint16]button.Mode{code: b.start})
		}
		if err != nil {
			log.Printf("%s: %v; it is not reported", b.objectID, err)
			delete(owners, code)
		}
	}
	return owners
}

func volumeGuardFor(i *button.Interceptor) func() (volumeGuard, error) {
	var path string
	return func() (volumeGuard, error) {
		if path == "" {
			found, err := button.FindNode(0, button.KeyVolumeUp, button.KeyVolumeDown)
			if err != nil {
				return nil, err
			}
			path = found
		}
		if path != i.Path() {
			return button.GuardVolume(path, guardWait)
		}
		h, err := i.HoldVolume()
		if err != nil {
			return nil, err
		}
		return h, nil
	}
}

type trial struct {
	marker, prev, failed string
}

func (t trial) settle(version string, served <-chan struct{}, wait time.Duration) {
	marked, err := os.ReadFile(t.marker)
	if err != nil {
		return
	}
	if string(marked) != version+"\n" {
		log.Printf("update: the trial is for %.40q, not this binary's %s, so an install stopped "+
			"partway; forgetting it", marked, version)
		t.remove(t.marker, t.prev)
		return
	}
	<-served
	time.Sleep(wait)
	if now, err := os.ReadFile(t.marker); err != nil || !bytes.Equal(now, marked) {
		return
	}
	if err := os.Remove(t.marker); err != nil {
		log.Printf("update: %v; the boot script may still go back to the previous binary", err)
		return
	}
	log.Printf("update: served Home Assistant for %v, so the boot script keeps this binary", wait)
	t.remove(t.prev, t.failed)
}

func (t trial) remove(paths ...string) {
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("update: %v", err)
		}
	}
}

var buttons = map[uint16]struct {
	objectID string
	start    button.Mode
	chime    bool
	modes    []string
}{
	actionKey: {"action_button", button.ModeIntercept, true, nil},
	muteKey:   {"mute_button", button.ModeMonitor, false, muteModes},
}

func buttonStart() map[uint16]button.Mode {
	out := map[uint16]button.Mode{}
	for code, b := range buttons {
		out[code] = b.start
	}
	return out
}

const micEcho = 1500 * time.Millisecond

var echoes = &muteEchoes{}

type muteEchoes struct {
	mu    sync.Mutex
	until time.Time
	held  bool
}

func (e *muteEchoes) arm(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.until = now.Add(micEcho)
}

func (e *muteEchoes) down(code uint16) bool {
	if code != muteKey {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.held = time.Now().Before(e.until)
	return e.held
}

func (e *muteEchoes) up(code uint16) bool {
	if code != muteKey {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	was := e.held
	e.held = false
	return was
}

func micSetter(i *button.Interceptor) func(muted bool) error {
	var nudge func() error
	if i.Declares(muteKey) {
		nudge = func() error {
			err := i.Press(muteKey)
			if errors.Is(err, button.ErrKeyStuck) {
				log.Printf("microphone: %v; exiting so the clone is rebuilt", err)
				stopping()
				i.Close()
				os.Exit(1)
			}
			return err
		}
	}
	return func(muted bool) error {
		if !muted {
			return device.ErrMicButtonOnly
		}
		echoes.arm(time.Now())
		return device.SetMicMute(true, nudge)
	}
}

var muteModes = []string{button.ModeMonitor.String(), button.ModePassThrough.String()}

func chimes(code uint16, mode button.Mode) bool {
	return mode == button.ModeIntercept && buttons[code].chime
}

func parseButtonMode(choice string) (button.Mode, bool) {
	for _, m := range []button.Mode{button.ModeIntercept, button.ModeMonitor, button.ModePassThrough} {
		if m.String() == choice {
			return m, true
		}
	}
	return button.ModeIntercept, false
}

func pressEvent(g button.Gesture) (esphome.EventType, bool) {
	switch g {
	case button.GesturePressEnd:
		return esphome.EventPressEnd, true
	case button.GestureMultiEnd:
		return esphome.EventMultiEnd, true
	case button.GestureLongStart:
		return esphome.EventLongPressStart, true
	case button.GestureLongEnd:
		return esphome.EventLongPressEnd, true
	}
	return "", false
}

const settingsSaved = 3 * time.Second

func alexaSettings(android bool, direct device.Direct) []esphome.Setting {
	offered := []esphome.Setting{
		alexaSetting(direct, device.StartOfRequest, esphome.Setting{ObjectID: "start_of_request_sound", Name: "Start of request sound", Icon: "mdi:ear-hearing", Max: 1}),
		alexaSetting(direct, device.EndOfRequest, esphome.Setting{ObjectID: "end_of_request_sound", Name: "End of request sound", Icon: "mdi:check-circle", Max: 1}),
		alexaSetting(direct, device.GuardSound, esphome.Setting{ObjectID: "guard_detection_sound", Name: "Guard detection sound", Icon: "mdi:shield-home", Max: 1}),
		alexaSetting(direct, device.AlertVolume, esphome.Setting{ObjectID: "alarm_and_timer_volume", Name: "Alarm and timer volume", Icon: "mdi:alarm", Min: 1, Max: 100}),
		alexaSetting(direct, device.AscendingAlarm, esphome.Setting{ObjectID: "gradually_increase_alarm_volume", Name: "Gradually increase alarm volume", Icon: "mdi:volume-plus", Max: 1}),
	}
	if !android {
		offered = append(offered, alexaSetting(direct, device.DoNotDisturb, esphome.Setting{ObjectID: "do_not_disturb", Name: "Do not disturb", Icon: "mdi:minus-circle", Max: 1}))
	}
	return offered
}

func alexaSetting(direct device.Direct, property string, s esphome.Setting) esphome.Setting {
	s.Read = func() (int, bool) { return device.AlexaSetting(property) }
	s.Set = func(value int) error { return device.SetAlexaSetting(direct, property, value) }
	return s
}

func serveAPI(name string, psk []byte, i *button.Interceptor,
	owners map[uint16]*button.Interceptor, player sendspin.Player,
	clips *clip.Player, chime *audio.Chime) {
	mac := device.WaitForMAC(wifiIface, macWait)
	if mac == "" {
		log.Printf("%s has no address yet; the button works, and the api starts if it appears", wifiIface)
		for mac == "" {
			time.Sleep(macRetry)
			mac = device.MACAddress(wifiIface)
		}
		log.Printf("%s appeared", wifiIface)
	}
	server := esphome.NewServer(name, deviceModel, version, mac, psk)
	go trial{marker: trialPath, prev: prevPath, failed: failedPath}.
		settle(version, server.Served(), trialWait)
	for code, b := range buttons {
		owner := owners[code]
		if owner == nil {
			continue
		}
		server.UseButton(b.objectID,
			func() string { return owner.Mode(code).String() },
			func(choice string) {
				if m, ok := parseButtonMode(choice); ok {
					owner.SetMode(code, m)
				}
			})
		if b.modes != nil {
			server.OfferModes(b.objectID, b.modes)
		}
	}
	server.UseMicMute(micSetter(i))

	lipc, android := device.HasLIPC(), device.IsAndroid()
	offerVoice := voiceOffered(lipc, android)
	voice := keptVoiceMode()
	if lipc || android {
		go device.FollowVolume()
		server.UseVolumeSetter(device.SetMusicVolume)
	}
	if !device.HasSpeaker(deviceBoard) {
		server.OmitSpeaker()
	}
	if lipc || android && device.HasSpeaker(deviceBoard) {
		tellAlexa := voice.setBands
		if android {
			tellAlexa = device.BroadcastBands
			server.UseSpatial(device.SpatialEnhancement, device.SetSpatialEnhancement)
		}
		server.UseEqualizer(device.EqualizerMin, device.EqualizerMax, device.Equalizer,
			func(want map[string]int) error { return device.SetEqualizer(tellAlexa, want) })
		go device.FollowEqualizer(server.NoteEqualizer)
	}
	if !device.JackPlays(deviceBoard) {
		server.UseInputJack()
	}
	_, noKeys := button.FindNode(0, button.KeyVolumeUp, button.KeyVolumeDown)
	if android && noKeys != nil {
		server.UseMute(muteWithoutKeys)
	}
	if lipc || android && noKeys == nil {
		server.UseMute(setSpeakerMute)
		useMuteLevel(server.SpeakerLevel)
		var lifted <-chan time.Time
		if android {
			lifted = time.Tick(liftedEvery)
		}
		go func() {
			device.AwaitVolume(volumeWait)
			holdKeysIfMuted()
			for range lifted {
				releaseKeysIfLifted()
			}
		}()
	} else if !android {
		log.Printf("this %s has no LIPC, so alexa commands are not offered", deviceModel)
	}
	if offerVoice {
		server.UseSettings(alexaSettings(android, voice.direct))
		voice.event = func(namespace, name string) {
			switch {
			case !device.IsAlexaSettingEvent(namespace, name):
			case android:
				time.AfterFunc(settingsSaved, server.NoteSettings)
			default:
				server.NoteSettings()
			}
		}
		voice.note = server.NoteReply
		server.UseVoice(voiceModes, voice.Mode, voice.Set, voice.Reply)
	}

	if clips != nil {
		server.UsePlay(clips.Play, clips.Stop)
		if offerVoice {
			server.UseSatellite()
		}
		voice.answer = avs.Answerer{
			Start: func(ctx context.Context) (avs.Turn, error) {
				t, err := server.StartTurn(ctx)
				if err != nil {
					return nil, err
				}
				return t, nil
			},
			Announce: clips.Announce,
			Fail: func() {
				if err := chime.PlayError(); err != nil {
					log.Printf("voice: the error tone: %v", err)
				}
			},
		}
		server.UsePlaying(sounding.current)
	}

	switch {
	case !lipc && !android:
	case commandReady(device.AlexaRegistered()):
		server.UseCommand(alexa.NewClient().Send)
	default:
		log.Printf("alexa: this dot holds no amazon account, so a command would have no "+
			"credential to run with and the api offers no command box; asking again every %v",
			commandRetry)
		go waitForCommand(server)
	}

	useUpdate(server, name, func() {
		stopping()
		i.Close()
		os.Exit(0)
	})

	if device.CanPairSpeaker() {
		useBluetooth(server)
	}

	var rebooting sync.Once
	offerRestart(server, func() {
		rebooting.Do(func() {
			stopping()
			i.Close()
			if err := device.Reboot(); err != nil {
				log.Printf("reboot: %v; exiting so the boot script restarts the daemon", err)
				os.Exit(1)
			}
			log.Printf("reboot: asked init to reboot")
			time.Sleep(rebootWait)
			log.Printf("reboot: still up %v after asking; exiting so the boot script restarts the daemon", rebootWait)
			os.Exit(1)
		})
	})

	api.Store(server)

	base := []mdns.Advert{esphome.Advert(name, mac, deviceBoard, apiPort)}
	keys, records, haveKeys := sendspinKeys()
	last, err := sendspin.LoadLastPlayback(sendspinLastPath)
	if err != nil {
		log.Printf("sendspin: %v; no server counts as the last to play", err)
	}
	wantSendspin, known, err := device.Flag(sendspinFlag)
	switch {
	case err != nil:
		log.Printf("sendspin: %v; staying off until the switch says otherwise", err)
		wantSendspin = false
	case !known:
		wantSendspin = true
	}

	responder := &mdns.Responder{Instance: name, Iface: wifiIface, Services: base}
	advertised.Store(responder)
	go responder.Run()

	delay, delayKnown := keptDelay()
	up := false
	if haveKeys {
		toggle := &sendspinSwitch{
			name: name, mac: mac, keys: keys, records: records, last: last, player: player,
			responder: responder, base: base,
			wake:      server.NoteSendspin,
			peer:      &untrustedlog.Log{Subject: "sendspin"},
			want:      make(chan bool, 1),
			wantDelay: make(chan int, 1),
		}
		toggle.tookDelay(delay, delayKnown)
		switched.Store(toggle)
		go toggle.run()
		if wantSendspin {
			toggle.enable()
			up = toggle.On()
		} else if known {
			log.Printf("sendspin: switched off at the last restart, so it stays off")
		}
		server.UseSendspin(toggle.On, toggle.Set)
		server.UseControl(toggle.Control)
		server.UseSendspinPairing(keys.Identity.ClientID(), keys.PairingToken())
		server.UseSendspinDelay(sendspin.MaxOutputDelayMS, toggle.Delay, toggle.SetDelay)
	}
	if !up {
		go sweepSendspinRule()
	}

	if offerVoice {
		go relayVoice(voice)
	}

	if err := device.AllowTCP(apiPort); err != nil {
		log.Printf("firewall: %v", err)
	}
	go device.HoldTCPOpen(apiPort, firewallRe, nil)
	server.Poll(sensorTick, liveTick)

	log.Printf("esphome api stopped: %v", server.Listen(fmt.Sprintf(":%d", apiPort)))
	stopping()
	os.Exit(1)
}

func useUpdate(server *esphome.Server, name string, restart func()) {
	if version == "" {
		log.Printf("update: an unversioned build offers no updates")
		return
	}
	key, err := releaseKey()
	if err != nil {
		log.Printf("update: %v; no updates are offered", err)
		return
	}
	u := &update.Updater{
		Current: version,
		Name:    name,
		Board:   deviceBoard,
		Key:     key,
		Paths: update.Paths{
			Binary: binPath, Prev: prevPath, Trial: trialPath, Failed: failedPath, Boot: bootPath,
		},
		API: releasesURL,
		Client: &http.Client{
			Timeout:   updateWait,
			Transport: &http.Transport{DialContext: device.Dialer(15 * time.Second).DialContext},
		},
		Rollback: os.Getenv("OVERDUB_ROLLBACK") == "1",
		Publish:  server.SetUpdate,
		Restart:  restart,
	}
	u.Start(updateFirst, updateEvery, updateRetry)
	server.UseUpdate(u.Check, u.Install)
}

func waitForCommand(server *esphome.Server) {
	for {
		time.Sleep(commandRetry)
		if commandReady(device.AlexaRegistered()) {
			server.UseCommand(alexa.NewClient().Send)
			log.Printf("alexa: an account is here now; the command box is offered")
			return
		}
	}
}

func commandReady(registered, known bool) bool { return registered || !known }

func loadPSK(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w (overdub-installer generates one)", err)
	}
	psk, err := esphome.DecodeNoisePSK(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return psk, nil
}

const (
	sendspinFlag  = "sendspin"
	sendspinDelay = "sendspin_delay"
	sendspinFlush = 2 * time.Second
)

type advertiser interface {
	Advertise([]mdns.Advert) error
}

type sendspinServer interface {
	Serve(net.Listener) error
	Delay() int
	SetDelay(ms int)
	Close()
	NoteElsewhere()
	Control(command string) error
}

type chimePlayer struct{ chime *audio.Chime }

func (p chimePlayer) OpenStream(rate int, say func(string, ...any)) (sendspin.Stream, error) {
	stream, err := p.chime.OpenStream(rate, say)
	if err != nil {
		return nil, err
	}
	sounding.change(func() {})
	return stream, nil
}

type sendspinSwitch struct {
	name, mac string
	keys      sendspin.Keys
	records   *sendspin.Records
	last      *sendspin.LastPlayback
	player    sendspin.Player
	responder advertiser
	base      []mdns.Advert
	wake      func()
	deny      func(int) error
	allow     func(int) error
	ready     func(<-chan struct{}) bool
	save      func(int) error
	kept      func() (int, bool)
	flag      func(bool) error
	holdOpen  func(<-chan struct{})
	group     func(state string)
	peer      *untrustedlog.Log

	want      chan bool
	wantDelay chan int

	flushFor  time.Duration
	keepEvery time.Duration

	writing  sync.Mutex
	grouping sync.Mutex

	mu          sync.Mutex
	on          bool
	delayMS     int
	diskMS      int
	diskUnknown bool
	owes        bool
	owedFor     int
	owedTries   int
	wroteAt     time.Time
	working     bool
	client      sendspinServer
	ln          net.Listener
	served      chan struct{}
	hold        chan struct{}
	held        sync.WaitGroup
}

func (s *sendspinSwitch) noteElsewhere() {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client != nil {
		client.NoteElsewhere()
	}
}

func (s *sendspinSwitch) On() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on
}

func (s *sendspinSwitch) Set(on bool) {
	select {
	case s.want <- on:
	default:
		select {
		case <-s.want:
		default:
		}
		select {
		case s.want <- on:
		default:
		}
	}
}

func (s *sendspinSwitch) Delay() int {
	s.mu.Lock()
	client, ms := s.client, s.delayMS
	s.mu.Unlock()
	if client != nil {
		return client.Delay()
	}
	return ms
}

func (s *sendspinSwitch) SetDelay(ms int) {
	select {
	case s.wantDelay <- ms:
	default:
		select {
		case <-s.wantDelay:
		default:
		}
		select {
		case s.wantDelay <- ms:
		default:
		}
	}
}

func (s *sendspinSwitch) applyDelay(ms int) {
	s.mu.Lock()
	client, held := s.client, sendspin.HoldDelayMS(ms)
	s.mu.Unlock()
	if client != nil {
		client.SetDelay(held)
		return
	}
	if s.Delay() == held {
		return
	}
	s.mu.Lock()
	s.delayMS = held
	s.mu.Unlock()
	s.keepOwed(false)
}

func (s *sendspinSwitch) keptDelay() (int, bool) {
	if s.kept != nil {
		return s.kept()
	}
	return keptDelay()
}

func (s *sendspinSwitch) tookDelay(ms int, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tookDelayLocked(ms, known)
}

func (s *sendspinSwitch) tookDelayLocked(ms int, known bool) {
	s.delayMS, s.diskMS, s.owedFor = ms, ms, ms
	s.diskUnknown, s.owes, s.owedTries = !known, false, 0
}

func (s *sendspinSwitch) owed() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.owes && !(s.diskUnknown && s.owedTries < sendspin.KeepTries) {
		return 0, false
	}
	apart := s.keepEvery
	if apart <= 0 {
		apart = sendspin.KeepApart
	}
	if wait := apart - time.Since(s.wroteAt); wait > 0 {
		return wait, true
	}
	return 0, true
}

func (s *sendspinSwitch) keepOwed(now bool) {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.mu.Lock()
	ms, tries := s.delayMS, s.owedTries
	if ms != s.owedFor {
		s.owedFor, tries = ms, 0
		s.owedTries = 0
	}
	s.owes = ms != s.diskMS || s.diskUnknown
	owes := s.owes
	s.mu.Unlock()
	if !owes {
		return
	}
	if wait, _ := s.owed(); wait > 0 && !now {
		if s.wake != nil {
			s.wake()
		}
		return
	}
	err := s.keepDelay(ms)
	s.mu.Lock()
	s.wroteAt = time.Now()
	if err == nil {
		s.owes, s.owedTries = false, 0
	} else {
		s.owedTries = tries + 1
		s.owes = s.owedTries < sendspin.KeepTries
	}
	s.mu.Unlock()
	if err != nil {
		log.Printf("sendspin: %v; the output delay holds until the next restart only", err)
	}
}

func (s *sendspinSwitch) flush() {
	s.keepOwed(true)
	s.mu.Lock()
	ln, served := s.ln, s.served
	s.mu.Unlock()
	if ln == nil {
		return
	}
	ln.Close()
	s.settle(served)
}

func (s *sendspinSwitch) settle(served <-chan struct{}) {
	if served == nil {
		return
	}
	wait := s.flushFor
	if wait <= 0 {
		wait = sendspinFlush
	}
	select {
	case <-served:
	case <-time.After(wait):
	}
}

func (s *sendspinSwitch) keepDelay(ms int) error {
	save := s.save
	if save == nil {
		save = func(ms int) error { return device.SetNumber(sendspinDelay, ms) }
	}
	if err := save(ms); err != nil {
		return err
	}
	s.mu.Lock()
	s.diskMS, s.wroteAt, s.diskUnknown = ms, time.Now(), false
	if s.client != nil {
		s.delayMS = ms
	}
	s.mu.Unlock()
	if s.wake != nil {
		s.wake()
	}
	return nil
}

func (s *sendspinSwitch) run() {
	for {
		var due <-chan time.Time
		if wait, owes := s.owed(); owes {
			due = time.After(wait)
		}
		select {
		case on := <-s.want:
			s.applyWant(on)
		case ms := <-s.wantDelay:
			s.applyDelay(ms)
		case <-due:
			s.keepOwed(false)
		}
	}
}

func (s *sendspinSwitch) applyWant(on bool) {
	accepted := false
	if on {
		s.keepOwed(true)
		accepted = s.enable()
	} else {
		accepted = s.disable()
	}
	if !accepted {
		return
	}
	if err := s.setFlag(on); err != nil {
		log.Printf("sendspin: %v; the switch holds until the next restart only", err)
	}
	if s.wake != nil {
		s.wake()
	}
}

func sweepSendspinRule() {
	if err := device.DenyTCP(sendspin.Port); err != nil {
		log.Printf("firewall: %v; a rule for tcp/%d may be left from an earlier run",
			err, sendspin.Port)
	}
}

func (s *sendspinSwitch) begin(want bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.working || s.on == want {
		return false
	}
	s.working = true
	return true
}

func (s *sendspinSwitch) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.working = false
}

func (s *sendspinSwitch) enable() bool {
	if !s.begin(true) {
		return false
	}
	defer s.end()

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", sendspin.Port))
	if err != nil {
		log.Printf("sendspin: %v; the dot will not join a music assistant group", err)
		return true
	}
	if err := s.allowRule(); err != nil {
		log.Printf("firewall: %v", err)
	}
	hold := make(chan struct{})
	s.held.Add(1)
	go func() {
		defer s.held.Done()
		s.holdRuleOpen(hold)
	}()

	delay, delayKnown := s.keptDelay()
	s.mu.Lock()
	if !delayKnown || s.delayMS != s.diskMS {
		delay, delayKnown = s.delayMS, false
	}
	s.tookDelayLocked(delay, delayKnown)
	client := sendspinClient(s.name, s.mac, s.keys, s.records, s.last, s.player, s.peer, delay,
		!delayKnown, s.keepDelay)
	client.Config.Group = s.groupFor(client)
	served := make(chan struct{})
	s.on, s.client, s.ln, s.served, s.hold = true, client, ln, served, hold
	s.mu.Unlock()

	go func() {
		defer close(served)
		s.peer.Printf("sendspin stopped: %v", client.Serve(ln))
	}()
	s.held.Add(1)
	go func() {
		defer s.held.Done()
		s.advertiseOnceReachable(hold)
	}()
	s.peer.Printf("sendspin: switched on")
	return true
}

func (s *sendspinSwitch) groupFor(client sendspinServer) func(state string) {
	return func(state string) {
		s.grouping.Lock()
		defer s.grouping.Unlock()
		s.mu.Lock()
		current := s.client
		s.mu.Unlock()
		if current != client && (current != nil || state != "") {
			return
		}
		s.noteGroup(state)
	}
}

func (s *sendspinSwitch) noteGroup(state string) {
	if s.group != nil {
		s.group(state)
		return
	}
	noteGroup(state)
}

func (s *sendspinSwitch) Control(command string) error {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client == nil {
		return errors.New("sendspin is switched off")
	}
	return client.Control(command)
}

func (s *sendspinSwitch) setFlag(on bool) error {
	if s.flag != nil {
		return s.flag(on)
	}
	return device.SetFlag(sendspinFlag, on)
}

func (s *sendspinSwitch) holdRuleOpen(stop <-chan struct{}) {
	if s.holdOpen != nil {
		s.holdOpen(stop)
		return
	}
	device.HoldTCPOpen(sendspin.Port, firewallRe, stop)
}

func (s *sendspinSwitch) allowRule() error {
	if s.allow != nil {
		return s.allow(sendspin.Port)
	}
	return device.AllowTCP(sendspin.Port)
}

func (s *sendspinSwitch) waitReachable(stop <-chan struct{}) bool {
	if s.ready != nil {
		return s.ready(stop)
	}
	return device.WaitForIPv4(wifiIface, addressWait, stop)
}

func stopped(hold <-chan struct{}) bool {
	select {
	case <-hold:
		return true
	default:
		return false
	}
}

func (s *sendspinSwitch) advertiseOnceReachable(hold <-chan struct{}) {
	if !s.waitReachable(hold) {
		if stopped(hold) {
			return
		}
		log.Printf("sendspin: %s still has no address; advertising anyway", wifiIface)
	}
	if stopped(hold) {
		return
	}
	if err := s.allowRule(); err != nil {
		log.Printf("firewall: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.on {
		return
	}
	if err := s.responder.Advertise(append(append([]mdns.Advert{}, s.base...),
		sendspin.Advert(s.name))); err != nil {
		log.Printf("mdns: %v; sendspin answers queries but was not announced", err)
	}
}

func (s *sendspinSwitch) disable() bool {
	if !s.begin(false) {
		return false
	}
	defer s.end()

	s.mu.Lock()
	client, ln, served, hold := s.client, s.ln, s.served, s.hold
	s.on, s.client, s.ln, s.served, s.hold = false, nil, nil, nil, nil
	s.mu.Unlock()

	if err := s.responder.Advertise(append([]mdns.Advert{}, s.base...)); err != nil {
		log.Printf("mdns: %v; sendspin was not withdrawn cleanly", err)
	}
	close(hold)
	s.held.Wait()
	ln.Close()
	client.Close()
	s.grouping.Lock()
	s.noteGroup("")
	s.grouping.Unlock()
	s.settle(served)
	s.mu.Lock()
	s.delayMS = client.Delay()
	s.mu.Unlock()
	if err := s.denyRule(); err != nil {
		log.Printf("firewall: %v; tcp/%d stays open with nothing behind it until netd"+
			" rebuilds the chain", err, sendspin.Port)
	}
	s.peer.Printf("sendspin: switched off")
	return true
}

func (s *sendspinSwitch) denyRule() error {
	if s.deny != nil {
		return s.deny(sendspin.Port)
	}
	return device.DenyTCP(sendspin.Port)
}

func sendspinKeys() (sendspin.Keys, *sendspin.Records, bool) {
	keys, created, err := sendspin.LoadOrCreateKeys(sendspinKeyPath)
	if err != nil {
		log.Printf("sendspin: %v; the dot will not join a music assistant group", err)
		return sendspin.Keys{}, nil, false
	}
	if created {
		log.Printf("sendspin: this dot had no identity, so one was generated at %s",
			sendspinKeyPath)
	}
	records, err := sendspin.LoadRecords(sendspinPairsPath)
	if err != nil {
		log.Printf("sendspin: %v; the dot will not join a music assistant group", err)
		return sendspin.Keys{}, nil, false
	}
	log.Printf("sendspin: client %s, servers paired: %d; overdub-installer prints the"+
		" pairing token", keys.Identity.ClientID(), records.Len())
	return keys, records, true
}

func keptDelay() (ms int, known bool) {
	delay, stored, err := device.Number(sendspinDelay)
	if err != nil {
		log.Printf("sendspin: %v; starting with no output delay", err)
		return 0, false
	}
	if !stored {
		return 0, true
	}
	return sendspin.HoldDelayMS(delay), true
}

type volumeGuard interface {
	Wait() error
	Close()
}

const (
	volumeGuardTries = 3
	liftedEvery      = time.Second
)

var muted struct {
	mu    sync.Mutex
	guard volumeGuard
	lost  int
}

var (
	mutePeer    = &untrustedlog.Log{Subject: "volume"}
	speakerPeer = &untrustedlog.Log{Subject: "bluetooth"}
	muteSetter  = device.SetMusicMute
	muteLevel   func() (percent int, muted, ok bool)

	muteGuard func() (volumeGuard, error)
)

func useMuteLevel(level func() (percent int, muted, ok bool)) {
	muted.mu.Lock()
	defer muted.mu.Unlock()
	muteLevel = level
}

func useBluetooth(server *esphome.Server) {
	var busy sync.Mutex
	run := func(what string, act func() (string, error)) {
		if !busy.TryLock() {
			speakerPeer.Printf("bluetooth: asked to %s a speaker while still busy with the last"+
				" request, so nothing was done", what)
			return
		}
		go func() {
			defer busy.Unlock()
			name, err := act()
			name = untrustedlog.Cut(name)
			if err != nil {
				if name != "" {
					what = fmt.Sprintf("%s %q", what, name)
				}
				speakerPeer.Printf("bluetooth: could not %s: %v", what, err)
				return
			}
			speakerPeer.Printf("bluetooth: %s: %q, done", what, name)
		}()
	}
	server.UseBluetooth(
		func() { run("pair", device.PairSpeaker) },
		func() { run("forget", device.ForgetSpeaker) },
		func(on bool) {
			if on {
				run("connect", device.ConnectSpeaker)
				return
			}
			run("disconnect", device.DisconnectSpeaker)
		})
}

func setSpeakerMute(on bool) {
	muted.mu.Lock()
	defer muted.mu.Unlock()
	setMuteLocked(on)
}

func muteWithoutKeys(on bool) {
	if err := device.SetMusicMute(on); err != nil {
		mutePeer.Printf("%v", err)
	}
}

func setMuteLocked(on bool) {
	if muteLevel == nil {
		mutePeer.Printf("volume: a mute arrived before the level could be read, so" +
			" there is nothing to hold the keys against")
		return
	}
	_, was, known := muteLevel()
	if on {
		if !known || !was {
			if err := muteSetter(true); err != nil {
				mutePeer.Printf("volume: %v", err)
				return
			}
		}
		holdVolumeKeys()
		return
	}
	if known && !was {
		releaseVolumeGuard()
		return
	}
	if err := muteSetter(false); err != nil {
		mutePeer.Printf("volume: %v", err)
		return
	}
	if _, still, ok := muteLevel(); ok && still {
		mutePeer.Printf("volume: the mute did not lift, so the volume keys stay held")
		return
	}
	releaseVolumeGuard()
}

func releaseKeysIfLifted() {
	muted.mu.Lock()
	defer muted.mu.Unlock()
	if muted.guard == nil || muteLevel == nil {
		return
	}
	if _, on, ok := muteLevel(); ok && !on {
		releaseVolumeGuard()
	}
}

func holdKeysIfMuted() {
	muted.mu.Lock()
	defer muted.mu.Unlock()
	if muteLevel == nil {
		log.Print("volume: the level is not wired yet, so a dot that came up muted" +
			" holds none of its keys")
		return
	}
	if _, on, ok := muteLevel(); !ok || !on {
		return
	}
	log.Printf("volume: this dot came up muted, so the volume keys are held until" +
		" something lifts it")
	holdVolumeKeys()
}

func holdVolumeKeys() {
	if muted.guard != nil {
		return
	}
	guard, err := muteGuard()
	if err != nil {
		mutePeer.Printf("volume: the volume keys could not be held while muted, so a"+
			" press moves a level nobody can hear: %v", err)
		return
	}
	muted.guard = guard
	go watchVolumeKeys(guard)
}

func watchVolumeKeys(guard volumeGuard) {
	for {
		if err := guard.Wait(); err != nil {
			forgetVolumeGuard(guard)
			return
		}
		muted.mu.Lock()
		if muted.guard != guard {
			muted.mu.Unlock()
			return
		}
		setMuteLocked(false)
		held := muted.guard == guard
		muted.mu.Unlock()
		if !held {
			return
		}
	}
}

func forgetVolumeGuard(guard volumeGuard) {
	muted.mu.Lock()
	defer muted.mu.Unlock()
	guard.Close()
	if muted.guard != guard {
		return
	}
	muted.guard = nil
	if muteLevel == nil {
		return
	}
	_, on, ok := muteLevel()
	if !ok {
		mutePeer.Printf("volume: the volume keys went away and the level could not be" +
			" read, so they are left alone")
		return
	}
	if !on {
		return
	}
	muted.lost++
	if muted.lost > volumeGuardTries {
		mutePeer.Printf("volume: the volume keys went away %d times while muted, so"+
			" they are left alone until the mute lifts", muted.lost)
		return
	}
	mutePeer.Printf("volume: the volume keys were lost while muted, so they are held again")
	holdVolumeKeys()
}

func releaseVolumeGuard() {
	muted.lost = 0
	if muted.guard == nil {
		return
	}
	muted.guard.Close()
	muted.guard = nil
}

func speakerLevel() (percent int, muted, ok bool) {
	server := api.Load()
	if server == nil {
		return 0, false, false
	}
	return server.SpeakerLevel()
}

func noteGroup(state string) {
	if server := api.Load(); server != nil {
		server.NoteGroup(state)
	}
}

func setSpeakerVolume(percent int) {
	if server := api.Load(); server != nil {
		server.SetSpeakerVolume(percent)
	}
}

var (
	onAndroid       = device.IsAndroid
	bluetoothRouted = device.BluetoothRouted
)

func outputRate(android, routed bool, rate int) int {
	if android && routed {
		return audio.BluetoothRate
	}
	return rate
}

func sendspinClient(name, mac string, keys sendspin.Keys, records *sendspin.Records,
	last *sendspin.LastPlayback, player sendspin.Player,
	peer *untrustedlog.Log, delay int, unknown bool,
	save func(ms int) error) *sendspin.Client {
	config := sendspin.Config{
		Name:           name,
		ProductName:    deviceModel,
		Manufacturer:   "Amazon",
		MACAddress:     strings.ToLower(mac),
		BufferCapacity: sendspin.BufferCapacity,
	}
	if device.HidesResamplingDelay(deviceBoard) {
		config.Rates = []int{sendspin.StreamRate}
	}
	if player != nil {
		config.OutputRate = func() int {
			routed, _ := bluetoothRouted()
			return outputRate(onAndroid(), routed, audio.OutputRate())
		}
		config.Elsewhere = elsewhere
	}
	if server := api.Load(); server != nil && server.CanSetVolume() {
		config.Level, config.SetVolume = speakerLevel, setSpeakerVolume
		if server.CanMute() {
			config.SetMute = server.SetSpeakerMute
		}
	}
	buffer := sendspinBuffer
	if onAndroid() {
		buffer = sendspinAndroidBuffer
	}
	return &sendspin.Client{
		Config:               config,
		Keys:                 keys,
		PSKs:                 sendspin.PSKSet{Pairing: keys.PairingPSK, Records: records},
		MinBufferMS:          buffer,
		BluetoothMinBufferMS: sendspinBluetoothBuffer,
		RequiredLeadMS:       sendspinLead,
		BluetoothLeadMS:      sendspinBluetoothLead,
		DelayMS:              delay,
		DelayUnknown:         unknown,
		SaveDelay:            save,
		Player:               player,
		Last:                 last,
		Peer:                 peer,
	}
}
