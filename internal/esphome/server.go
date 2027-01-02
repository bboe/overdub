// Package esphome pretends to be an ESPHome device, so Home Assistant adopts
// the Echo Dot with its own first-party integration: no custom component and no
// MQTT. The API is encrypted, and the pre-shared key it needs is the one
// credential the Dot holds.
// docs/api.md has the measurements.
package esphome

import (
	"bufio"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bboe/overdub/internal/device"
	"github.com/bboe/overdub/internal/untrustedlog"
)

const (
	maxConns  = 8
	sendQueue = 64

	pingAfter = 60 * time.Second
	idleWait  = pingAfter * 5 / 2

	clientKeepalive = 20 * time.Second

	minLiveReadGap = time.Second

	jackSettles = 2 * time.Second

	HeavyEvery = 5

	SoundEvery = 1

	MinSensorTick = 30 * time.Second

	commandQueue = 4
)

// Message ids from esphome/components/api/api.proto.
const (
	msgHelloRequest      = 1
	msgHelloResponse     = 2
	msgConnectRequest    = 3
	msgConnectResponse   = 4
	msgDisconnectRequest = 5
	msgDisconnectResp    = 6
	msgPingRequest       = 7
	msgPingResponse      = 8
	msgDeviceInfoRequest = 9
	msgDeviceInfoResp    = 10
	msgListEntitiesReq   = 11
	msgListBinarySensor  = 12
	msgListSensor        = 16
	msgListSwitch        = 17
	msgListTextSensor    = 18
	msgListEntitiesDone  = 19
	msgSubscribeStates   = 20
	msgBinarySensorState = 21
	msgSensorState       = 25
	msgSwitchState       = 26
	msgTextSensorState   = 27
	msgSubscribeLogs     = 28
	msgSwitchCommand     = 33
	msgSubscribeHAServ   = 34
	msgHomeassistantAct  = 35
	msgSubscribeHAStates = 38
	msgListService       = 41
	msgExecuteService    = 42
	msgListNumber        = 49
	msgNumberState       = 50
	msgNumberCommand     = 51
	msgListSelect        = 52
	msgSelectState       = 53
	msgSelectCommand     = 54
	msgListButton        = 61
	msgButtonCommand     = 62
	msgListMediaPlayer   = 63
	msgMediaPlayerState  = 64
	msgMediaPlayerCmd    = 65
	msgListText          = 97
	msgTextState         = 98
	msgTextCommand       = 99
	msgListEvent         = 107
	msgEventState        = 108
	msgListUpdate        = 116
	msgUpdateState       = 117
	msgUpdateCommand     = 118
	msgCapabilitiesReq   = 149
	msgCapabilitiesResp  = 150
	msgSendspinTokenReq  = 159
	msgSendspinTokenResp = 160
)

const (
	sendspinPairingToken = 1 << 0

	sendspinTokenOK     = 1
	sendspinTokenFailed = 4
)

type physicalButton struct {
	objectID string
	name     string
	keyEvent uint32
	keyMode  uint32

	mode    func() string
	setMode func(string)
	options []string
}

func shipped(mode string) func() string { return func() string { return mode } }

func entityKey(objectID string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(objectID))
	return h.Sum32()
}

type frame struct {
	msgType int
	payload []byte
}

type conn struct {
	sock   net.Conn
	rw     *noiseRW
	out    chan frame
	states bool // sent SubscribeStatesRequest

	services bool

	said string

	noted string
}

type Server struct {
	name    string
	model   string
	version string
	mac     string

	psk []byte

	keyUptime   uint32
	keyWifi     uint32
	keyVolume   uint32
	keyCPU      uint32
	keyMemory   uint32
	keyLux      uint32
	keyJackOn   uint32
	keyOutput   uint32
	keyBTDevice uint32
	keyPlaying  uint32
	keySpeaker  uint32
	keyMicMute  uint32
	keySendspin uint32
	keyBTPair   uint32
	keyBTForget uint32
	keyBTOn     uint32
	keyDelay    uint32
	keyADBKeys  uint32
	keyKeyList  uint32
	keyAlexa    uint32
	keyText     uint32
	keyCommand  uint32
	keyUpdate   uint32
	keyRestart  uint32
	keyVoice    uint32
	keyReply    uint32

	buttons []*physicalButton

	micWorking    bool
	micHasPending bool
	micPending    bool
	micSettled    bool
	micLive       bool

	mpPlaying    bool
	groupPlaying bool
	paused       bool
	resumed      int

	ctlWorking    bool
	ctlHasPending bool
	ctlWant       string

	playWorking    bool
	playHasPending bool
	playWant       string
	playAnnounce   bool

	volWorking    bool
	volHasPending bool
	volWant       volumeWant

	cmdWorking bool
	cmdQueue   []string

	clock func() time.Time

	lastRoute string

	uptime    func() (float32, bool)
	wifi      func() (float32, bool)
	volumes   func() device.MusicVolume
	volumeSet func(step int) error
	control   func(command string) error
	muteSet   func(on bool)

	muteWant       bool
	muteHasPending bool
	muteWorking    bool
	jack           func() (bool, bool)
	btRoute        func() (bool, bool)
	nowPlaying     func() string
	micMute        func() (bool, bool)

	sendspinOn  func() bool
	sendspinSet func(bool)

	pairSpeaker    func()
	forgetSpeaker  func()
	connectSpeaker func(bool)

	delayMS     func() int
	delaySet    func(int)
	delayMaxMS  int
	delayAsked  int
	delayWasSet bool
	equalizer   *equalizer
	settings    settings
	spatial     *spatial
	cpu         func() (float32, bool)
	alexa       func() (bool, bool)
	btDevice    func() (string, bool)
	memory      func() (float32, bool)
	lux         func() (float32, bool)

	sendspinClientID string
	sendspinToken    string

	updateCheck   func()
	restart       func()
	updateInstall func()

	voiceModes []string
	voiceMode  func() string
	voiceSet   func(string)
	reply      func() string

	play     func(url string, announcement bool) error
	stopPlay func()
	command  func(text string) error
	micSet   func(muted bool) error
	adbHold  func() error
	adbKeys  func(text string) (int, error)
	adbNames func() (unlocking, set []string, ok bool)

	adbRefused string
	adbGen     uint64
	adbSetMu   sync.Mutex

	replyMu sync.Mutex

	satellite   bool
	inputJack   bool
	speakerless bool
	voiceConn   *conn
	turn        *Turn

	handshakeWait time.Duration
	pingWait      time.Duration
	wakeGap       time.Duration
	jackSettles   time.Duration
	micSettle     time.Duration

	mu        sync.Mutex
	conns     map[*conn]struct{}
	served    chan struct{}
	wasServed bool

	published map[uint32]reading

	liveWake   chan struct{}
	sensorWake chan struct{}

	untrustedLog untrustedlog.Log
}

func NewServer(name, model, version, mac string, psk []byte) *Server {
	if version == "" {
		version = unversioned
	}
	return &Server{
		name:         name,
		model:        model,
		version:      version,
		mac:          mac,
		psk:          psk,
		untrustedLog: untrustedlog.Log{Subject: "esphome api"},
		keyUptime:    entityKey("uptime"),
		keyWifi:      entityKey("wifi_signal"),
		keyVolume:    entityKey("volume"),
		keyCPU:       entityKey("cpu_temperature"),
		keyMemory:    entityKey("memory_available"),
		keyLux:       entityKey("illuminance"),
		keyOutput:    entityKey("output_device"),
		keyBTDevice:  entityKey("bluetooth_device"),
		keyJackOn:    entityKey("audio_jack"),
		keyPlaying:   entityKey("playing"),
		keySpeaker:   entityKey("speaker"),
		keyMicMute:   entityKey("microphone_muted"),
		keySendspin:  entityKey("sendspin"),
		keyBTPair:    entityKey("pair_bluetooth_speaker"),
		keyBTForget:  entityKey("forget_bluetooth_speaker"),
		keyBTOn:      entityKey("bluetooth_speaker_connected"),
		keyDelay:     entityKey("sendspin_output_delay"),
		keyADBKeys:   entityKey("set_adb_keys"),
		keyKeyList:   entityKey("adb_keys"),
		keyAlexa:     entityKey("alexa_registered"),
		keyText:      entityKey("alexa_command"),
		keyCommand:   entityKey("send_command"),
		keyUpdate:    entityKey("firmware"),
		keyRestart:   entityKey("restart"),
		keyVoice:     entityKey("voice_mode"),
		keyReply:     entityKey("alexa_reply"),
		buttons:      newButtons(),
		uptime:       device.UptimeSeconds,
		wifi:         device.WifiSignal,
		volumes:      device.MusicVolumes,
		jack:         device.JackOccupied,
		btRoute:      device.BluetoothRouted,
		cpu:          device.CPUTemperature,
		micMute:      device.MicMuted,
		alexa:        device.AlexaRegistered,
		btDevice:     device.BluetoothDevice,
		micSet: func(bool) error {
			return fmt.Errorf("nothing sets the microphone: the switch is not wired")
		},
		adbHold:       device.HoldADBOpen,
		adbKeys:       device.SetADBKeys,
		adbNames:      device.ADBKeyNames,
		memory:        device.AvailableMemory,
		lux:           device.Illuminance,
		handshakeWait: 10 * time.Second,
		pingWait:      pingAfter,
		wakeGap:       minLiveReadGap,
		jackSettles:   jackSettles,
		micSettle:     micSettleFor,
		clock:         time.Now,
		conns:         map[*conn]struct{}{},
		served:        make(chan struct{}),
		published:     map[uint32]reading{},
		liveWake:      make(chan struct{}, 1),
		sensorWake:    make(chan struct{}, 1),
	}
}

func newButtons() []*physicalButton {
	var out []*physicalButton
	for _, b := range []struct{ objectID, name string }{
		{"action_button", "Action button"},
		{"mute_button", "Mute button"},
	} {
		out = append(out, &physicalButton{
			objectID: b.objectID,
			name:     b.name,
			keyEvent: entityKey(b.objectID),
			keyMode:  entityKey(b.objectID + "_mode"),
			mode:     shipped(buttonModes[0]),
			options:  buttonModes,
		})
	}
	return out
}

func (s *Server) Buttons() []string {
	out := make([]string, 0, len(s.buttons))
	for _, b := range s.buttons {
		out = append(out, b.objectID)
	}
	return out
}

func (s *Server) HasButton(objectID string) bool { return s.button(objectID) != nil }

func (s *Server) button(objectID string) *physicalButton {
	for _, b := range s.buttons {
		if b.objectID == objectID {
			return b
		}
	}
	return nil
}

func (s *Server) UseButton(objectID string, mode func() string, setMode func(string)) {
	if b := s.button(objectID); b != nil {
		b.mode, b.setMode = mode, setMode
	}
}

func (s *Server) OfferModes(objectID string, options []string) {
	if b := s.button(objectID); b != nil {
		b.options = slices.Clone(options)
	}
}

func (s *Server) UseSendspin(on func() bool, set func(bool)) {
	s.sendspinOn, s.sendspinSet = on, set
}

func (s *Server) UseSendspinPairing(clientID, token string) {
	s.sendspinClientID, s.sendspinToken = clientID, token
}

func (s *Server) UseSendspinDelay(maxMS int, ms func() int, set func(int)) {
	s.delayMaxMS, s.delayMS, s.delaySet = maxMS, ms, set
}

func (s *Server) UseVoice(modes []string, mode func() string, set func(string), reply func() string) {
	s.voiceModes, s.voiceMode, s.voiceSet, s.reply = slices.Clone(modes), mode, set, reply
	s.mu.Lock()
	s.published[s.keyReply] = reading{key: s.keyReply, text: reply(), ok: true, kind: kindTextSensor}
	s.mu.Unlock()
}

func (s *Server) NoteReply() {
	s.replyMu.Lock()
	defer s.replyMu.Unlock()
	s.publish("reply", []reading{{key: s.keyReply, text: s.reply(), ok: true, kind: kindTextSensor}})
}

func (s *Server) UseBluetooth(pair, forget func(), connect func(bool)) {
	s.pairSpeaker, s.forgetSpeaker, s.connectSpeaker = pair, forget, connect
}

func (s *Server) UseRestart(restart func()) {
	s.restart = restart
}

func (s *Server) UseUpdate(check, install func()) {
	s.updateCheck, s.updateInstall = check, install
}

func (s *Server) SetUpdate(state UpdateState) {
	s.publish("update", []reading{{key: s.keyUpdate, update: state, ok: true, kind: kindUpdate}})
}

func (s *Server) Served() <-chan struct{} { return s.served }

func (s *Server) NoteSendspin() {
	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	log.Printf("esphome api listening on %s (device name %q, mac %s)", addr, s.name, s.mac)
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			s.untrustedLog.Printf("esphome api: accept: %v", err)
			time.Sleep(time.Second)
			continue
		}
		go s.serveConn(c)
	}
}

func (s *Server) serveConn(netConn net.Conn) {
	conn := &conn{sock: netConn, out: make(chan frame, sendQueue)}

	s.mu.Lock()
	if len(s.conns) >= maxConns {
		s.mu.Unlock()
		s.untrustedLog.Printf("esphome api: %s refused: %d connections already", netConn.RemoteAddr(), maxConns)
		netConn.Close()
		return
	}
	s.conns[conn] = struct{}{}
	s.mu.Unlock()

	s.untrustedLog.Printf("esphome api: %s connected", netConn.RemoteAddr())
	written := make(chan struct{})
	writing := false
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.dropVoiceLocked(conn)
		s.mu.Unlock()
		if writing {
			close(conn.out)
			select {
			case <-written:
			case <-time.After(2 * time.Second):
			}
		}
		netConn.Close()
		s.untrustedLog.Printf("esphome api: %s disconnected", netConn.RemoteAddr())
	}()

	reader := bufio.NewReader(netConn)
	writer := bufio.NewWriter(netConn)

	handshakeDeadline := time.Now().Add(s.handshakeWait)
	netConn.SetReadDeadline(handshakeDeadline)
	lead, err := reader.Peek(1)
	if err != nil {
		s.untrustedLog.Printf("esphome api: %s: %v", netConn.RemoteAddr(), err)
		return
	}
	if lead[0] != leadEncrypted {
		s.untrustedLog.Printf("esphome api: %s tried plaintext", netConn.RemoteAddr())
		netConn.SetWriteDeadline(time.Now().Add(s.handshakeWait))
		_ = writeNoiseFrame(writer, nil)
		_ = writer.Flush()
		return
	}

	session, err := noiseAccept(netConn, reader, writer, s.name, s.psk, handshakeDeadline)
	if err != nil {
		s.untrustedLog.Printf("esphome api: %s handshake failed: %v", netConn.RemoteAddr(), err)
		return
	}
	conn.rw = session
	s.untrustedLog.Printf("esphome api: %s encrypted session established", netConn.RemoteAddr())

	writing = true
	go func() {
		s.writeLoop(conn)
		close(written)
	}()

	decrypted := false
	pinged := false
	for {
		if decrypted {
			netConn.SetReadDeadline(time.Now().Add(s.readWait(pinged)))
		} else {
			netConn.SetReadDeadline(handshakeDeadline)
		}
		msgType, payload, err := conn.rw.read()
		if err != nil {
			if decrypted && !pinged && resumable(err) {
				pinged = true
				if err := s.send(conn, msgPingRequest, nil); err != nil {
					s.untrustedLog.Printf("esphome api: %s ping: %v", netConn.RemoteAddr(), err)
					return
				}
				continue
			}
			s.untrustedLog.Printf("esphome api: %s read: %v", netConn.RemoteAddr(), err)
			return
		}
		decrypted = true
		pinged = false
		if err := s.handle(conn, msgType, payload); err != nil {
			s.untrustedLog.Printf("esphome api: %s handling message %d: %v", netConn.RemoteAddr(), msgType, err)
			return
		}
		s.noteFrom(conn)
	}
}

func (s *Server) noteFrom(conn *conn) {
	if conn.said != "" {
		s.untrustedLog.Printf("esphome api: %s hello from %q", conn.sock.RemoteAddr(), conn.said)
		conn.said = ""
	}
	if conn.noted != "" {
		s.untrustedLog.Printf("%s", conn.noted)
		conn.noted = ""
	}
}

func (s *Server) send(conn *conn, msgType int, payload []byte) error {
	select {
	case conn.out <- frame{msgType, payload}:
		return nil
	default:
		return fmt.Errorf("send queue full after %d frames", cap(conn.out))
	}
}

func (s *Server) writeLoop(conn *conn) {
	for f := range conn.out {
		if err := conn.rw.write(f.msgType, f.payload); err != nil {
			s.untrustedLog.Printf("esphome api: %s write: %v", conn.sock.RemoteAddr(), err)
			conn.sock.Close()
			return
		}
	}
}

func walk(what string, payload []byte, fn func(pbField)) error {
	if err := pbWalk(payload, fn); err != nil {
		return fmt.Errorf("malformed %s: %w", what, err)
	}
	return nil
}

func resumable(err error) bool {
	return errors.Is(err, os.ErrDeadlineExceeded) && !errors.Is(err, errMidFrame)
}

func (s *Server) readWait(pinged bool) time.Duration {
	if pinged {
		return s.pingWait * 3 / 2
	}
	return s.pingWait
}

func (s *Server) handle(conn *conn, msgType int, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch msgType {
	case msgHelloRequest:
		var client string
		if err := walk("HelloRequest", payload, func(f pbField) {
			if f.field == 1 {
				client = string(f.data)
			}
		}); err != nil {
			return err
		}
		conn.said = untrustedlog.Cut(client)
		var msg pb
		msg.u32(1, 1)  // api_version_major
		msg.u32(2, 15) // api_version_minor
		msg.str(3, "overdub")
		msg.str(4, s.name)
		return s.send(conn, msgHelloResponse, msg.b)

	case msgConnectRequest:
		var msg pb
		msg.boolean(1, false) // invalid_password
		return s.send(conn, msgConnectResponse, msg.b)

	case msgPingRequest:
		return s.send(conn, msgPingResponse, nil)

	case msgDeviceInfoRequest:
		return s.send(conn, msgDeviceInfoResp, s.deviceInfo())

	case msgCapabilitiesReq:
		var msg pb
		if s.sendspinToken != "" {
			var sendspin pb
			sendspin.u32(1, sendspinPairingToken) // feature_flags
			sendspin.str(2, s.sendspinClientID)   // client_id
			msg.sub(6, sendspin.b)                // sendspin
		}
		return s.send(conn, msgCapabilitiesResp, msg.b)

	case msgSendspinTokenReq:
		var msg pb
		if s.sendspinToken == "" {
			msg.u32(1, sendspinTokenFailed) // status
		} else {
			msg.u32(1, sendspinTokenOK) // status
			msg.str(2, s.sendspinToken) // token
		}
		return s.send(conn, msgSendspinTokenResp, msg.b)

	case msgListEntitiesReq:
		return s.listEntities(conn)

	case msgSubscribeStates:
		first := !conn.states
		conn.states = true
		if !s.wasServed {
			s.wasServed = true
			close(s.served)
		}
		if err := s.sendSensorsAt(conn, s.snapshot()); err != nil {
			return err
		}
		if first && !s.stateSubscriberBesides(conn) {
			for _, wake := range []chan struct{}{s.liveWake, s.sensorWake} {
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		}
		return nil

	case msgTextCommand:
		var key uint32
		var text string
		if err := walk("TextCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				text = string(f.data)
			}
		}); err != nil {
			return err
		}
		if key == s.keyText {
			s.commandLocked(conn, text)
		}
		return nil

	case msgExecuteService:
		var key uint32
		var text string
		var argErr error
		if err := walk("ExecuteServiceRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				if err := pbWalk(f.data, func(a pbField) {
					if a.field == 4 && text == "" {
						text = string(a.data)
					}
				}); err != nil && argErr == nil {
					argErr = err
				}
			}
		}); err != nil {
			return err
		}
		if argErr != nil {
			return fmt.Errorf("ExecuteServiceArgument: %w", argErr)
		}
		switch key {
		case s.keyCommand:
			s.commandLocked(conn, text)
		case s.keyADBKeys:
			if s.adbKeys != nil {
				s.setADBKeysLocked(conn, text)
			}
		}
		return nil

	case msgDisconnectRequest:
		s.send(conn, msgDisconnectResp, nil)
		return fmt.Errorf("home assistant asked to disconnect")

	case msgSelectCommand:
		var key uint32
		var choice string
		if err := walk("SelectCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				choice = string(f.data)
			}
		}); err != nil {
			return err
		}
		for _, b := range s.buttons {
			if key == b.keyMode {
				s.setModeLocked(conn, b, choice)
				break
			}
		}
		if key == s.keyVoice && s.voiceSet != nil {
			s.setVoiceLocked(conn, choice)
		}
		return nil

	case msgNumberCommand:
		var key uint32
		var want float32
		var sawState, isFloat bool
		if err := walk("NumberCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				sawState, isFloat = true, f.wire == wireFixed32
				if isFloat {
					want = math.Float32frombits(uint32(f.num))
				}
			}
		}); err != nil {
			return err
		}
		if !sawState {
			want, isFloat = 0, true
		}
		if key == s.keyDelay && s.delaySet != nil && isFloat && isFinite(want) {
			s.setDelayLocked(conn, want)
		}
		if band, known := equalizerBand(key); known && s.equalizer != nil && isFloat && isFinite(want) {
			s.setEqualizerLocked(band, want)
		}
		if isFloat && isFinite(want) {
			s.setSettingLocked(key, false, int(math.Round(float64(max(-1e6, min(want, 1e6))))))
		}
		return nil

	case msgSwitchCommand:
		var key uint32
		var on bool
		if err := walk("SwitchCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				on = f.num != 0
			}
		}); err != nil {
			return err
		}
		if key == s.keyMicMute {
			s.setMicLocked(conn, on)
		}
		if s.sendspinSet != nil && key == s.keySendspin {
			conn.noted = fmt.Sprintf("esphome api: %s switched sendspin %s",
				conn.sock.RemoteAddr(), onOff(on))
			s.sendspinSet(on)
		}
		if s.spatial != nil && key == entityKey("stereo_spatial_enhancement") {
			s.setSpatialLocked(on)
		}
		if s.connectSpeaker != nil && key == s.keyBTOn {
			conn.noted = fmt.Sprintf("esphome api: %s switched the bluetooth speaker %s",
				conn.sock.RemoteAddr(), onOff(on))
			s.connectSpeaker(on)
		}
		s.setSettingLocked(key, true, int(boolValue(on)))
		return nil

	case msgUpdateCommand:
		var key uint32
		var command uint64
		if err := walk("UpdateCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				command = f.num
			}
		}); err != nil {
			return err
		}
		if key != s.keyUpdate || s.updateCheck == nil {
			return nil
		}
		switch command {
		case updateCommandInstall:
			conn.noted = fmt.Sprintf("esphome api: %s asked to install the update", conn.sock.RemoteAddr())
			s.updateInstall()
		case updateCommandCheck:
			s.updateCheck()
		}
		return nil

	case msgButtonCommand:
		var key uint32
		if err := walk("ButtonCommandRequest", payload, func(f pbField) {
			if f.field == 1 {
				key = uint32(f.num)
			}
		}); err != nil {
			return err
		}
		if key == s.keyRestart && s.restart != nil {
			conn.noted = fmt.Sprintf("esphome api: %s asked to restart the Dot", conn.sock.RemoteAddr())
			go s.restart()
		}
		if key == s.keyBTPair && s.pairSpeaker != nil {
			conn.noted = fmt.Sprintf("esphome api: %s asked to pair a bluetooth speaker", conn.sock.RemoteAddr())
			s.pairSpeaker()
		}
		if key == s.keyBTForget && s.forgetSpeaker != nil {
			conn.noted = fmt.Sprintf("esphome api: %s asked to forget the bluetooth speaker", conn.sock.RemoteAddr())
			s.forgetSpeaker()
		}
		return nil

	case msgMediaPlayerCmd:
		var key uint32
		var command uint64
		var hasCommand, hasVolume, sawVolume, volumeIsFloat, hasURL, announcement bool
		var volume float32
		var url string
		if err := walk("MediaPlayerCommandRequest", payload, func(f pbField) {
			switch f.field {
			case 1:
				key = uint32(f.num)
			case 2:
				hasCommand = f.num != 0
			case 3:
				command = f.num
			case 4:
				hasVolume = f.num != 0
			case 5:
				sawVolume, volumeIsFloat = true, f.wire == wireFixed32
				if volumeIsFloat {
					volume = math.Float32frombits(uint32(f.num))
				}
			case 6:
				hasURL = f.num != 0
			case 7:
				url = string(f.data)
			case 9:
				announcement = f.num != 0
			}
		}); err != nil {
			return err
		}
		if key != s.keySpeaker {
			return nil
		}
		if hasVolume && !sawVolume {
			volume, volumeIsFloat = 0, true
		}
		switch {
		case hasURL && url != "":
			s.playLocked(conn, url, announcement)
		case hasCommand && command == mediaStop:
			s.stopLocked(conn)
		case hasCommand && (command == mediaPlay || command == mediaPause || command == mediaToggle):
			s.controlLocked(conn, command)
		case hasVolume && volumeIsFloat && isFinite(volume):
			s.setVolumeLocked(conn, volumeWant{fraction: volume, absolute: true})
		case hasCommand && command == mediaMute:
			s.setMuteLocked(conn, true)
		case hasCommand && command == mediaUnmute:
			s.setMuteLocked(conn, false)
		case hasCommand && command == mediaVolumeUp:
			s.setVolumeLocked(conn, volumeWant{steps: 1})
		case hasCommand && command == mediaVolumeDown:
			s.setVolumeLocked(conn, volumeWant{steps: -1})
		}
		return nil

	case msgSubscribeHAServ:
		conn.services = true
		return nil

	case msgSubscribeVoice, msgVoiceResponse, msgVoiceEvent:
		return s.handleVoice(conn, msgType, payload)

	case msgSubscribeLogs, msgSubscribeHAStates:
		return nil

	default:
		return nil
	}
}

func (s *Server) setDelayLocked(conn *conn, want float32) {
	ms := int(math.Round(float64(want)))
	ms = max(0, min(ms, s.delayMaxMS))
	if s.delayMS != nil && s.delayMS() == ms && (!s.delayWasSet || s.delayAsked == ms) {
		return
	}
	s.delayAsked, s.delayWasSet = ms, true
	s.delaySet(ms)
	conn.noted = fmt.Sprintf("esphome api: %s set the sendspin output delay to %d ms",
		conn.sock.RemoteAddr(), ms)
}

func (s *Server) setModeLocked(conn *conn, b *physicalButton, choice string) {
	if !slices.Contains(b.options, choice) {
		conn.noted = fmt.Sprintf("esphome api: %s asked %s for mode %q, which was not offered",
			conn.sock.RemoteAddr(), b.objectID, untrustedlog.Cut(choice))
		return
	}
	if b.setMode == nil || b.mode() == choice {
		return
	}
	b.setMode(choice)
	conn.noted = fmt.Sprintf("esphome api: %s set %s to %s",
		conn.sock.RemoteAddr(), b.objectID, choice)
	select {
	case s.sensorWake <- struct{}{}:
	default:
	}
}

func (s *Server) setVoiceLocked(conn *conn, choice string) {
	if !slices.Contains(s.voiceModes, choice) {
		conn.noted = fmt.Sprintf("esphome api: %s asked for voice mode %q, which was not offered",
			conn.sock.RemoteAddr(), untrustedlog.Cut(choice))
		return
	}
	if s.voiceMode() == choice {
		return
	}
	s.voiceSet(choice)
	go s.NoteReply()
	conn.noted = fmt.Sprintf("esphome api: %s set voice_mode to %s", conn.sock.RemoteAddr(), choice)
	select {
	case s.sensorWake <- struct{}{}:
	default:
	}
}

func (s *Server) OmitADBKeys() { s.adbKeys = nil }

func (s *Server) setADBKeysLocked(conn *conn, text string) {
	from := conn.sock.RemoteAddr()
	s.adbGen++
	gen := s.adbGen
	go func() {
		s.adbSetMu.Lock()
		defer s.adbSetMu.Unlock()
		s.mu.Lock()
		stale := gen != s.adbGen
		s.mu.Unlock()
		if stale {
			s.untrustedLog.Printf("esphome api: %s sent adb keys a later call replaced", from)
			return
		}
		n, err := s.adbKeys(text)
		s.mu.Lock()
		s.adbRefused = ""
		if err != nil {
			s.adbRefused = err.Error()
		}
		s.mu.Unlock()
		if err != nil {
			s.untrustedLog.Printf("esphome api: %s sent adb keys that were refused: %v", from, err)
		} else {
			s.untrustedLog.Printf("esphome api: %s set %d adb key(s)", from, n)
		}
		select {
		case s.sensorWake <- struct{}{}:
		default:
		}
	}()
}

const keyListMax = 255

func (s *Server) keyList() (string, bool) {
	s.mu.Lock()
	refused := s.adbRefused
	s.mu.Unlock()
	unlocking, set, ok := s.adbNames()
	if !ok {
		return "", false
	}
	var names []string
	for _, name := range unlocking {
		names = append(names, name+" 🔒")
	}
	list := namesOrNone(append(names, set...))
	if refused != "" {
		list = "refused: " + refused + "; " + list
	}
	return cutText(list, keyListMax), true
}

func namesOrNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func cutText(text string, most int) string {
	if len(text) <= most {
		return text
	}
	text = text[:most-3]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text + "..."
}

func (s *Server) UseMicMute(set func(muted bool) error) {
	s.micSet = set
}

func micWord(muted bool) string {
	if muted {
		return "muted"
	}
	return "live"
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (s *Server) setMicLocked(conn *conn, want bool) {
	if s.micHasPending || s.micWorking {
		if s.micPending == want {
			return
		}
	} else if s.micSettled && s.micLive == want {
		return
	}
	conn.noted = fmt.Sprintf("esphome api: %s set the microphone to %s",
		conn.sock.RemoteAddr(), micWord(want))
	s.micPending, s.micHasPending = want, true
	if s.micWorking {
		return
	}
	s.micWorking = true
	go s.micWorker()
}

func (s *Server) micWorker() {
	for {
		s.mu.Lock()
		if !s.micHasPending {
			s.micWorking = false
			s.mu.Unlock()
			return
		}
		want := s.micPending
		s.micHasPending = false
		s.mu.Unlock()

		s.setMic(want)
	}
}

const micSettleFor = 250 * time.Millisecond

func (s *Server) setMic(want bool) {
	muted, settled := s.applyMic(want)

	s.mu.Lock()
	s.micSettled = settled
	if settled {
		s.micLive = muted
	}
	s.mu.Unlock()

	select {
	case s.liveWake <- struct{}{}:
	default:
	}
}

func (s *Server) applyMic(want bool) (muted, settled bool) {
	muted, known := s.micMute()
	if !known {
		s.untrustedLog.Printf("microphone: asked for %s, and the device could not be read", micWord(want))
		return false, false
	}
	if muted == want {
		return muted, true
	}
	if err := s.micSet(want); err != nil {
		s.untrustedLog.Printf("microphone: %v", err)
		return false, false
	}
	time.Sleep(s.micSettle)

	muted, known = s.micMute()
	switch {
	case !known:
		s.untrustedLog.Printf("microphone: asked for %s, and the device could not be read back", micWord(want))
		return false, false
	case muted != want:
		s.untrustedLog.Printf("microphone: asked for %s, device is %s", micWord(want), micWord(muted))
		return muted, false
	}
	s.untrustedLog.Printf("microphone: %s", micWord(muted))
	return muted, true
}

func (s *Server) micObserved(muted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.micSettled && s.micLive != muted {
		s.micSettled = false
	}
}
