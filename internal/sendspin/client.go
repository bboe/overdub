package sendspin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bboe/overdub/internal/mdns"

	"github.com/bboe/overdub/internal/untrustedlog"
)

const (
	Service = "_sendspin._tcp.local."
	Port    = 8928
	Path    = "/sendspin"

	bufferSeconds  = 2
	BufferCapacity = StreamRate * StreamChannels * (StreamBitDepth / 8) * bufferSeconds

	maxConns    = 8
	maxAdmitted = maxConns - 1

	maxNoted = 16

	handshakeWait   = 30 * time.Second
	goodbyeWait     = 2 * time.Second
	provisionalWait = 30 * time.Second
	pingAfter       = 60 * time.Second
	volumeEvery     = 2500 * time.Millisecond
	outputEvery     = 2500 * time.Millisecond
	idleWait        = pingAfter * 5 / 2

	typeClientState = "client/state"
	typeGroupUpdate = "group/update"
	typeServerState = "server/state"
	typeServerComm  = "server/command"
	typeStreamStart = "stream/start"
	typeStreamClear = "stream/clear"
	typeStreamEnd   = "stream/end"
	typeServerTime  = "server/time"
)

const bootIDPath = "/proc/sys/kernel/random/boot_id"

var instance = bootToken(bootIDPath)

func bootToken(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	id := bytes.TrimSpace(raw)
	if len(id) == 0 {
		return ""
	}
	sum := sha256.Sum256(id)
	return hex.EncodeToString(sum[:4])
}

func Advert(name string) mdns.Advert {
	records := []string{"path=" + Path, "name=" + name}
	if instance != "" {
		records = append(records, "overdub_boot="+instance)
	}
	return mdns.Advert{
		Service: Service,
		Port:    Port,
		Records: records,
	}
}

type playerState struct {
	Volume             *int         `json:"volume,omitempty"`
	Muted              *bool        `json:"muted,omitempty"`
	OutputDelayMS      int          `json:"output_delay_ms"`
	RequiredLeadTimeMS int          `json:"required_lead_time_ms"`
	MinBufferMS        int          `json:"min_buffer_ms"`
	SupportedCommands  []string     `json:"supported_commands"`
	Format             *audioFormat `json:"format,omitempty"`
}

type clientState struct {
	Available bool         `json:"available"`
	Player    *playerState `json:"player,omitempty"`
}

type groupUpdate struct {
	PlaybackState string `json:"playback_state"`
	GroupID       string `json:"group_id"`
	GroupName     string `json:"group_name"`
}

type Client struct {
	Config Config
	Keys   Keys
	PSKs   PSKSet

	MinBufferMS          int
	BluetoothMinBufferMS int
	RequiredLeadMS       int
	BluetoothLeadMS      int
	DelayMS              int
	DelayUnknown         bool
	SaveDelay            func(ms int) error

	Player Player
	Last   *LastPlayback

	delay      atomic.Int64
	bluetooth  atomic.Bool
	elsewhere  atomic.Bool
	toldVolume atomic.Int64
	toldMute   atomic.Int64
	onDisk     atomic.Int64
	firstDelay sync.Once
	keepWake   chan struct{}
	keepEvery  time.Duration

	handshakeAfter   time.Duration
	provisionalAfter time.Duration
	pingEvery        time.Duration
	goodbyeAfter     time.Duration
	timeEvery        time.Duration
	reportEvery      time.Duration
	volumeEvery      time.Duration
	outputEvery      time.Duration
	answerAfter      time.Duration
	attemptAfter     time.Duration

	Peer *untrustedlog.Log
	Play *untrustedlog.Log

	stating sync.Mutex
	saving  sync.Mutex

	grouping  sync.Mutex
	groupFrom *Session

	mu        sync.Mutex
	held      *Session
	heldReady bool
	live      map[net.Conn]*Session
	admitted  map[net.Conn]rank
	closed    bool
}

type rank int

const (
	rankEmpty rank = iota
	rankPairing
	rankPlayback
)

func rankOf(activities, roles []string) rank {
	switch {
	case len(roles) > 0, slices.Contains(activities, activityPlayback):
		return rankPlayback
	case slices.Contains(activities, activityPairing):
		return rankPairing
	default:
		return rankEmpty
	}
}

var (
	errBusy         = errors.New("another server already holds this client")
	errNoRoom       = errors.New("too many connections already")
	errClosed       = errors.New("sendspin is switched off")
	errInadmissible = errors.New("an activation this client answered with pair/abort")
)

type noteSet struct {
	seen map[string]bool
}

func (n *noteSet) first(key string) bool {
	if n.seen[key] || len(n.seen) >= maxNoted {
		return false
	}
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	n.seen[key] = true
	return true
}

func waitOr(d, fallback time.Duration) time.Duration {
	if d == 0 {
		return fallback
	}
	return d
}

func (c *Client) subject() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Peer == nil {
		return ""
	}
	return c.Peer.Subject
}

func (c *Client) Serve(ln net.Listener) error {
	defer ln.Close()
	c.mu.Lock()
	if c.Peer == nil {
		c.Peer = &untrustedlog.Log{Subject: "sendspin"}
	}
	if c.Play == nil {
		c.Play = &untrustedlog.Log{Subject: "sendspin playback"}
	}
	c.firstDelay.Do(c.takeKeptDelay)
	stored := HoldDelayMS(c.DelayMS)
	if put := c.onDisk.Load(); put > 0 {
		stored = int(put - 1)
	}
	kept := make(chan struct{}, 1)
	c.keepWake = kept
	c.mu.Unlock()
	c.Peer.Printf("sendspin listening on %s (client %q)", ln.Addr(), c.Config.Name)
	if held := c.heldDelay(); held > 0 {
		c.Peer.Printf("sendspin: output delay of %s kept from last time", held)
	}
	if c.SaveDelay != nil {
		done, stopped := make(chan struct{}), make(chan struct{})
		defer func() {
			c.mu.Lock()
			c.keepWake = nil
			c.mu.Unlock()
			close(done)
			<-stopped
		}()
		go func() {
			defer close(stopped)
			c.keepDelays(kept, done, stored)
		}()
		c.keep()
	}
	for {
		nc, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			c.Peer.Printf("sendspin: accept: %v", err)
			time.Sleep(time.Second)
			continue
		}
		if err := c.enter(nc); err != nil {
			c.Peer.Printf("sendspin: %s refused: %v", nc.RemoteAddr(), err)
			nc.Close()
			continue
		}
		go func() {
			defer c.leave(nc)
			c.serveConn(nc)
		}()
	}
}

func (c *Client) enter(nc net.Conn) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	if len(c.live) >= maxConns {
		return errNoRoom
	}
	if c.live == nil {
		c.live = map[net.Conn]*Session{}
	}
	c.live[nc] = nil
	return nil
}

func (c *Client) track(nc net.Conn, session *Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.live[nc]; ok {
		c.live[nc] = session
	}
}

func (c *Client) leave(nc net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.live, nc)
	delete(c.admitted, nc)
}

func (c *Client) admit(nc net.Conn, s *Session, r rank, holds, ready bool) (
	map[net.Conn]*Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.displaced.Load() {
		return nil, errBusy
	}
	out := map[net.Conn]*Session{}
	if r == rankPlayback {
		for other, held := range c.admitted {
			if other == nc || held != rankPlayback {
				continue
			}
			out[other] = c.live[other]
		}
	}
	if _, ok := c.admitted[nc]; !ok && len(c.admitted)-len(out) >= maxAdmitted {
		last := c.Last.id()
		for other, held := range c.admitted {
			if held != rankEmpty {
				continue
			}
			if r == rankEmpty && (last == "" || s.ServerID() != last ||
				c.live[other].ServerID() == last) {
				return nil, errBusy
			}
			out[other] = c.live[other]
		}
		if len(out) == 0 {
			return nil, errBusy
		}
	}
	for other, gone := range out {
		gone.displaced.Store(true)
		delete(c.admitted, other)
		if c.held == gone {
			c.held, c.heldReady = nil, false
		}
	}
	c.setAdmitted(nc, r)
	if holds {
		c.held, c.heldReady = s, ready
	}
	return out, nil
}

func (c *Client) setAdmitted(nc net.Conn, r rank) {
	if c.admitted == nil {
		c.admitted = map[net.Conn]rank{}
	}
	c.admitted[nc] = r
}

func (c *Client) displace(nc net.Conn, s *Session) {
	c.Peer.Printf("sendspin: a connection made room for one the spec ranks above it")
	budget := waitOr(c.goodbyeAfter, goodbyeWait)
	cut := time.AfterFunc(2*budget, func() { nc.Close() })
	defer cut.Stop()
	_ = nc.SetWriteDeadline(time.Now().Add(budget))
	if s != nil {
		s.ws.setIdle(budget)
		_ = s.Goodbye(goodbyeAnotherServer)
	}
	nc.Close()
}

func (c *Client) conns() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.live)
}

func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	live := make(map[net.Conn]*Session, len(c.live))
	for nc, session := range c.live {
		live[nc] = session
	}
	c.mu.Unlock()

	budget := waitOr(c.goodbyeAfter, goodbyeWait)
	var saying sync.WaitGroup
	for nc, session := range live {
		saying.Add(1)
		go func() {
			defer saying.Done()
			if session != nil {
				session.ws.setIdle(budget)
				_ = nc.SetWriteDeadline(time.Now().Add(budget))
				said := make(chan struct{})
				defer close(said)
				go func() {
					select {
					case <-said:
					case <-time.After(2 * budget):
						nc.Close()
					}
				}()
				_ = session.Goodbye(goodbyeShutdown)
				if err := session.closeWS(closeNormal, goodbyeShutdown); err == nil {
					return
				}
			}
			nc.Close()
		}()
	}
	saying.Wait()
}

func (c *Client) serveConn(nc net.Conn) {
	defer nc.Close()
	if err := nc.SetDeadline(time.Now().Add(waitOr(c.handshakeAfter, handshakeWait))); err != nil {
		c.Peer.Printf("sendspin: deadline: %v", err)
		return
	}
	ws, err := Accept(nc, Path)
	if err != nil {
		c.Peer.Printf("sendspin: %v", err)
		return
	}
	session, err := Handshake(ws, c.Keys, c.PSKs)
	if err != nil {
		c.Peer.Printf("sendspin: %v", err)
		return
	}
	session.attemptWait = c.attemptAfter
	c.track(nc, session)
	name, err := session.Greet(c.Config)
	if err != nil {
		c.Peer.Printf("sendspin: %v", err)
		return
	}
	c.Peer.Printf("sendspin: handshake with %q complete on the %s psk",
		untrustedlog.Cut(name), session.Matched())

	if err := c.run(nc, ws, session, untrustedlog.Cut(name)); err != nil {
		c.Peer.Printf("sendspin: %q: %v", untrustedlog.Cut(name), err)
	}
	c.release(session)
}

func (c *Client) hold(s *Session, ready bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held != nil && c.held != s {
		return errBusy
	}
	if s.displaced.Load() {
		return errBusy
	}
	c.held, c.heldReady = s, ready
	return nil
}

func (c *Client) release(s *Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == s {
		c.held, c.heldReady = nil, false
	}
}

func (c *Client) holdReady(s *Session, ready bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == s {
		c.heldReady = ready
	}
}

func (c *Client) reporting() (*Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.held, c.heldReady
}

func (c *Client) run(nc net.Conn, ws *Conn, session *Session, name string) error {
	if err := nc.SetDeadline(time.Now().Add(waitOr(c.provisionalAfter, provisionalWait))); err != nil {
		return err
	}
	stated := false
	synced := false
	available := false
	rekeyed := false
	alive := false
	roleless := false
	stop := make(chan struct{})
	defer close(stop)

	var noted noteSet
	group, seen := "", ""
	defer func() {
		if group != "" {
			c.noteGroup(session, "")
		}
	}()
	play := playback{player: c.Player, say: c.Play.Printf, name: name,
		held: c.heldDelay, gate: &session.streams}
	defer play.stop()
	heard := chunkRun{every: waitOr(c.reportEvery, reportEvery), play: &play}
	defer func() { heard.done(c.Play, name) }()
	once := func(format string, args ...any) {
		if noted.first(format + "\x00" + fmt.Sprint(args...)) {
			c.Peer.Printf(format, args...)
		}
	}

	for {
		msg, body, err := session.Read()
		if err != nil {
			return err
		}
		if session.displaced.Load() {
			play.stop()
			continue
		}
		heard.tick(c.Play, name)
		if msg != msgJSON {
			switch {
			case msg == binaryAudioChunk:
				chunk, err := session.AudioChunk(body)
				switch {
				case err != nil:
					once("sendspin: %q sent audio this player cannot read: %v", name, err)
				case chunk != nil:
					heard.took(c.Play, name, session, chunk)
					play.take(session, chunk)
				}
			case playerBinary(msg):
				once("sendspin: %q sent %#x, which the player reserves and does not carry"+
					" audio", name, msg)
			default:
				once("sendspin: %q sent a %#x message, which is not handled yet", name, msg)
			}
			continue
		}
		kind, payload, err := decodeEnvelope(body)
		if err != nil {
			return err
		}
		switch {
		case kind == typeNoiseHandshake:
			if err := session.Rehandshake(payload, c.Keys, c.PSKs); err != nil {
				return err
			}
			rekeyed = true
			c.Peer.Printf("sendspin: %q re-keyed the connection onto the %s psk", name,
				session.Matched())
			continue
		case pairingKind(kind):
			if err := c.pairingMessage(session, kind, payload, name, once); err != nil {
				return err
			}
			continue
		}
		switch kind {
		case typeServerActivate:
			roles, err := session.Activate(payload)
			if errors.Is(err, errInadmissible) {
				continue
			}
			if err != nil {
				return err
			}
			resync := rekeyed
			rekeyed = false
			if !holdsPlayer(roles) {
				heard.done(c.Play, name)
				play.stop()
				if group != "" {
					c.noteGroup(session, "")
					group = ""
				}
			} else if seen != group {
				c.noteGroup(session, seen)
				group = seen
			}
			out, err := c.admit(nc, session, rankOf(session.activities, roles), len(roles) > 0,
				available)
			if err != nil {
				_ = session.Goodbye(goodbyeConcurrent)
				return err
			}
			for other, gone := range out {
				gone.streams.close()
				go c.displace(other, gone)
			}
			if slices.Contains(session.activities, activityPlayback) {
				if err := c.Last.set(session.peer); err != nil {
					c.Peer.Printf("sendspin: the last server to play was not kept: %v", err)
				}
			}
			if !alive {
				ws.setIdle(idleWait)
				go c.keepalive(ws, nc, stop, waitOr(c.pingEvery, pingAfter))
				alive = true
			}
			if len(roles) == 0 {
				c.release(session)
				roleless = true
				once("sendspin: %q holds no role now", name)
				continue
			}
			regained := roleless
			if err := c.hold(session, available); err != nil {
				_ = session.Goodbye(goodbyeConcurrent)
				return err
			}
			roleless = false
			if !stated {
				if err := c.state(session, available); err != nil {
					return err
				}
				go c.keepTime(session, nc, stop)
				go c.reportDelays(session, nc, stop)
				go c.watchVolume(stop)
				go c.watchOutput(session, nc, stop, name)
				stated = true
			} else if resync {
				if err := c.state(session, available); err != nil {
					return err
				}
			} else if regained {
				c.tellServer()
			}
			once("sendspin: %q activated %s", name, strings.Join(roles, ","))
		case typeGroupUpdate:
			var g groupUpdate
			if err := json.Unmarshal(payload, &g); err != nil {
				return fmt.Errorf("group/update: %w", err)
			}
			once("sendspin: group %q is %q", untrustedlog.Cut(g.GroupName),
				untrustedlog.Cut(g.PlaybackState))
			state := g.PlaybackState
			if state != GroupPlaying {
				state = GroupStopped
			}
			seen = state
			if holdsPlayer(session.roles) && state != group {
				c.noteGroup(session, state)
				group = state
			}
		case typeServerTime:
			got, err := session.clock.observe(payload, nowMicros())
			if err != nil {
				return err
			}
			if got != measured {
				once("sendspin: %q answered the time with %s", name, got)
				continue
			}
			if !synced {
				if converged, spread := session.clock.filter.state(); converged {
					synced = true
					available = c.Player != nil
					c.holdReady(session, available)
					c.Peer.Printf("sendspin: clock agreed with %q to within %d us", name, spread)
					if err := c.state(session, available); err != nil {
						return err
					}
				}
			}
		case typeStreamStart:
			offered, err := session.StartStream(payload)
			if err != nil {
				return err
			}
			if offered != nil {
				heard.done(c.Play, name)
			}
			switch {
			case offered == nil:
				c.Play.Printf("sendspin: %q started a stream carrying nothing for a player",
					name)
			case session.Streaming():
				play.open(offered.SampleRate)
				c.Play.Printf("sendspin: %q started a %s stream", name, offered)
			case !holdsPlayer(session.roles):
				c.Play.Printf("sendspin: %q started a stream for a role this client does"+
					" not hold", name)
			default:
				play.stop()
				c.Play.Printf("sendspin: %q offered a %s stream, and this player takes %s"+
					" or %s at %d or %d Hz, %d ch %d bit", name, offered, codecFLAC, codecPCM,
					StreamRate, BluetoothRate, StreamChannels, StreamBitDepth)
			}
		case typeStreamEnd:
			ours, err := session.EndStream(payload)
			if err != nil {
				return err
			}
			if ours {
				heard.done(c.Play, name)
				play.finish()
				c.Play.Printf("sendspin: %q ended its stream", name)
			}
		case typeStreamClear:
			ours, err := session.ClearStream(payload)
			if err != nil {
				return err
			}
			if ours {
				heard.report(c.Play, name)
				play.clear()
				c.Play.Printf("sendspin: %q cleared what it had sent", name)
			}
		case typeServerComm:
			percent, mine, err := session.Volume(payload)
			if err != nil {
				once("sendspin: %q sent a command this player will not take: %v", name, err)
				continue
			}
			if mine {
				if !c.Config.setsVolume() {
					once("sendspin: %q sent a volume, and this player never offered one",
						name)
					continue
				}
				if held := HoldVolume(percent); held != percent {
					once("sendspin: %q asked for a volume of %d, and the spec holds one to"+
						" 0 through 100, so %d is what this player takes", name, percent, held)
				}
				c.Config.SetVolume(HoldVolume(percent))
				once("sendspin: %q is setting this player's volume", name)
				continue
			}
			on, mineMute, err := session.Mute(payload)
			if err != nil {
				once("sendspin: %q sent a command this player will not take: %v", name, err)
				continue
			}
			if mineMute {
				if !c.Config.setsMute() {
					once("sendspin: %q sent a mute, and this player never offered one", name)
					continue
				}
				c.Config.SetMute(on)
				once("sendspin: %q is setting this player's mute", name)
				continue
			}
			want, asked, ours, err := session.OutputDelay(payload)
			if err != nil {
				once("sendspin: %q sent a command this player will not take: %v", name, err)
				continue
			}
			if !ours {
				once("sendspin: %q sent a command that is not handled yet", name)
				continue
			}
			if asked != int(want/time.Millisecond) {
				once("sendspin: %q asked for a %d ms output delay, and the spec holds one"+
					" to 0 through %d, so %s is what this player takes", name, asked,
					MaxOutputDelayMS, want)
			}
			if !c.takeDelay(int(want / time.Millisecond)) {
				continue
			}
			c.keep()
			once("sendspin: %q is setting this player's output delay, and every summary"+
				" below says what it currently is", name)
			if err := c.state(session, available); err != nil {
				return err
			}
		case typeServerState:
			offered, ours, err := session.takeState(payload)
			if err != nil {
				return err
			}
			if ours {
				once("sendspin: %q offers %s to this controller", name,
					untrustedlog.Cut(strings.Join(offered, ",")))
			}
		default:
			once("sendspin: ignoring %q", untrustedlog.Cut(kind))
		}
	}
}

func (c *Client) keepalive(ws *Conn, nc net.Conn, stop <-chan struct{}, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if err := ws.Ping(); err != nil {
				c.Peer.Printf("sendspin: this player could not reach its server to keep"+
					" the connection alive, so the connection goes: %v", err)
				nc.Close()
				return
			}
		}
	}
}

func (c *Client) heldDelay() time.Duration {
	c.firstDelay.Do(c.takeKeptDelay)
	return time.Duration(c.delay.Load()) * time.Millisecond
}

func (c *Client) Delay() int {
	c.firstDelay.Do(c.takeKeptDelay)
	return int(c.delay.Load())
}

func (c *Client) takeKeptDelay() {
	c.delay.Store(int64(HoldDelayMS(c.DelayMS)))
}

func (c *Client) takeDelay(ms int) bool {
	c.firstDelay.Do(c.takeKeptDelay)
	return int(c.delay.Swap(int64(ms))) != ms
}

func (c *Client) SetDelay(ms int) {
	if !c.takeDelay(HoldDelayMS(ms)) {
		return
	}
	c.keep()
	c.tellServer()
}

func (c *Client) NoteElsewhere() {
	session, _ := c.reporting()
	if session == nil {
		return
	}
	select {
	case session.recheck <- struct{}{}:
	default:
	}
}

func (c *Client) tellServer() {
	session, _ := c.reporting()
	if session == nil {
		return
	}
	select {
	case session.report <- struct{}{}:
	default:
	}
}

func (c *Client) reportDelays(session *Session, nc net.Conn, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-session.report:
		}
		held, available := c.reporting()
		if held != session {
			continue
		}
		if err := c.state(session, available); err != nil {
			c.Peer.Printf("sendspin: this player's output delay could not be reported,"+
				" so its connection goes: %v", err)
			nc.Close()
			return
		}
	}
}

func (c *Client) keep() {
	c.mu.Lock()
	wake := c.keepWake
	c.mu.Unlock()
	if wake == nil {
		c.keepNow()
		return
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (c *Client) keepNow() {
	if c.SaveDelay == nil {
		return
	}
	c.saving.Lock()
	defer c.saving.Unlock()
	ms := c.Delay()
	if c.onDisk.Load() == int64(ms)+1 {
		return
	}
	if err := c.SaveDelay(ms); err != nil {
		if c.Peer != nil {
			c.Peer.Printf("sendspin: this dot took a %d ms output delay and could not"+
				" remember it: %v", ms, err)
		}
		return
	}
	c.onDisk.Store(int64(ms) + 1)
}

func (c *Client) keepDelays(wake <-chan struct{}, done <-chan struct{}, written int) {
	apart := waitOr(c.keepEvery, KeepApart)
	unknown, attempted, tries := c.DelayUnknown, written, 0
	settled := func() bool {
		c.saving.Lock()
		defer c.saving.Unlock()
		ms := c.Delay()
		if !unknown && ms == written {
			return true
		}
		if c.onDisk.Load() == int64(ms)+1 {
			written, unknown = ms, false
			return true
		}
		if ms != attempted {
			attempted, tries = ms, 0
		}
		if tries >= KeepTries {
			return true
		}
		if err := c.SaveDelay(ms); err != nil {
			c.Peer.Printf("sendspin: this dot took a %d ms output delay and could not"+
				" remember it: %v", ms, err)
			tries++
			return tries >= KeepTries
		}
		written, unknown, tries = ms, false, 0
		c.onDisk.Store(int64(ms) + 1)
		return true
	}
	defer settled()
	pending := false
	if unknown {
		pending = !settled()
	}
	for {
		if !pending {
			select {
			case <-done:
				return
			case <-wake:
			}
		}
		select {
		case <-done:
			return
		case <-time.After(apart):
		}
		pending = !settled()
	}
}

func (c *Client) watchOutput(session *Session, nc net.Conn, stop <-chan struct{},
	name string) {
	if c.Config.OutputRate == nil && c.Config.Elsewhere == nil {
		return
	}
	tick := time.NewTicker(waitOr(c.outputEvery, outputEvery))
	defer tick.Stop()
	told, toldElsewhere := c.bluetooth.Load(), c.elsewhere.Load()
	for {
		rate := StreamRate
		if c.Config.OutputRate != nil {
			rate = c.Config.OutputRate()
		}
		held, available := c.reporting()
		if held == session {
			c.bluetooth.Store(rate == BluetoothRate)
			c.elsewhere.Store(c.Config.Elsewhere != nil && c.Config.Elsewhere())
		}
		if held == session && (c.bluetooth.Load() != told || c.elsewhere.Load() != toldElsewhere) {
			if err := c.state(session, available); err != nil {
				c.Peer.Printf("sendspin: this player could not declare the format, lead and"+
					" buffer its output needs, so its connection goes: %v", err)
				nc.Close()
				return
			}
			if c.bluetooth.Load() != told {
				c.Play.Printf("sendspin: this dot's output runs at %d Hz, so it asked %q for"+
					" audio at %d Hz", rate, name, c.format().SampleRate)
			}
			switch {
			case c.elsewhere.Load() == toldElsewhere:
			case c.elsewhere.Load():
				c.Play.Printf("sendspin: something else is playing on this dot, so it told"+
					" %q it is unavailable", name)
			default:
				c.Play.Printf("sendspin: nothing else is playing on this dot, so it told %q"+
					" it is available again; nothing resumes until somebody plays", name)
			}
			told, toldElsewhere = c.bluetooth.Load(), c.elsewhere.Load()
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		case <-session.recheck:
		}
	}
}

func (c *Client) state(session *Session, available bool) error {
	c.stating.Lock()
	defer c.stating.Unlock()
	if held, ready := c.reporting(); held == session {
		available = ready
	}
	player := &playerState{
		OutputDelayMS:      int(c.heldDelay() / time.Millisecond),
		RequiredLeadTimeMS: c.lead(),
		MinBufferMS:        c.minBuffer(),
		SupportedCommands:  append(c.Config.playerCommands(), commandOutputDelay),
		Format:             c.format(),
	}
	if percent, on, ok := c.level(); ok {
		if c.Config.setsVolume() {
			player.Volume = &percent
			c.toldVolume.Store(int64(percent) + 1)
		}
		if c.Config.setsMute() {
			player.Muted = &on
			c.toldMute.Store(mutedAs(on))
		}
	}
	return session.WriteJSON(typeClientState, clientState{
		Available: available && !c.elsewhere.Load(),
		Player:    player,
	})
}

func (c *Client) format() *audioFormat {
	rate := StreamRate
	if c.bluetooth.Load() && slices.Contains(c.Config.rates(), BluetoothRate) {
		rate = BluetoothRate
	}
	return &audioFormat{
		Codec:      codecFLAC,
		Channels:   StreamChannels,
		SampleRate: rate,
		BitDepth:   StreamBitDepth,
	}
}

func (c *Client) lead() int {
	if c.bluetooth.Load() {
		return c.BluetoothLeadMS
	}
	return c.RequiredLeadMS
}

func (c *Client) minBuffer() int {
	if c.bluetooth.Load() {
		return c.BluetoothMinBufferMS
	}
	return c.MinBufferMS
}

func (c *Client) level() (percent int, muted, ok bool) {
	if c.Config.Level == nil {
		return 0, false, false
	}
	percent, muted, ok = c.Config.Level()
	if !ok {
		return 0, false, false
	}
	return HoldVolume(percent), muted, true
}

func mutedAs(on bool) int64 {
	if on {
		return 2
	}
	return 1
}

func (c *Client) watchVolume(stop <-chan struct{}) {
	if !c.Config.setsVolume() && !c.Config.setsMute() {
		return
	}
	tick := time.NewTicker(waitOr(c.volumeEvery, volumeEvery))
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		percent, on, ok := c.level()
		if !ok {
			continue
		}
		if c.Config.setsMute() && c.toldMute.Load() != mutedAs(on) {
			c.tellServer()
			continue
		}
		if c.Config.setsVolume() && c.toldVolume.Load() != int64(percent)+1 {
			c.tellServer()
		}
	}
}
