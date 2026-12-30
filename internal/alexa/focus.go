package alexa

import (
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	duckPercent     = 20
	deepDuckPercent = 10
	fullPercent     = 100
	holdFor         = 15 * time.Minute
	dialogHoldFor   = time.Minute

	acquireMark = "FocusManager:acquireChannel:channelName="
	releaseMark = "FocusManager:releaseChannel:channelName="
	speechMark  = "SpeechSynthesizerState="
	yieldMark   = "SpeechMediaPlayer:releaseForegroundFocus"
	dialogMark  = "DialogUXStateAggregator:executeSetState:"
	dialogIdle  = ",to=IDLE,"
	dialogMoved = ",validTransition=true"
	puffinTag   = "PuffinApp"
	galactusTag = "GALACTUS"
	androidTag  = "MediaFocusControl"

	musicChannel = "Content"
	speech       = "SpeechSynthesizer"
	interfaceKey = "interface="

	alertsClient = ".alexa.alerts."
	focusGain    = "1" // AUDIOFOCUS_GAIN
)

var androidFocus = regexp.MustCompile(`: +AudioFocus +(request|abandon)AudioFocus\(\) from uid/pid \d+/(\d+) clientId=(\S+)(?: req=(\d))?`)

func (w *FocusWatcher) argv(from time.Time) []string {
	since := fmt.Sprintf("%d.%03d", from.Unix(), from.Nanosecond()/int(time.Millisecond))
	argv := []string{"/system/bin/logcat", "-T", since, "-v", "threadtime", "-s"}
	if w.Android {
		return append(argv, androidTag)
	}
	return append(argv, puffinTag, galactusTag)
}

type focusHolder struct {
	channel  string
	executor string
	iface    string
	pid      string
	until    time.Time
}

type FocusWatcher struct {
	Android bool

	OnLevel func(percent int)
	OnMusic func(playing bool)
	OnSound func(channel string)

	notify  sync.Mutex
	mu      sync.Mutex
	holders map[string]focusHolder
	level   int
	music   bool
	sound   string
	pid     string
	yielded bool
	now     func() time.Time
	alive   func(pid string) bool
}

func (w *FocusWatcher) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

func (w *FocusWatcher) Run() {
	go w.sweep()
	keepFollowing("focus watcher", w.argv, w.line, w.reset)
}

func (w *FocusWatcher) sweep() {
	for range time.Tick(sweepEvery) {
		w.expire()
	}
}

func (w *FocusWatcher) read(r io.Reader) error {
	return readLines(r, w.line)
}

func (w *FocusWatcher) line(line string) {
	if w.Android {
		w.android(line)
		return
	}
	if pid := pidOf(line); pid != "" {
		w.mu.Lock()
		was := w.pid
		w.mu.Unlock()
		switch {
		case pid == was:
		case was == "":
			w.change(func() { w.pid = pid })
		case !w.running(was):
			log.Printf("focus watcher: Alexa is pid %s now, and %s is gone, so every"+
				" channel the old one held is released", pid, was)
			w.change(func() {
				w.forget()
				w.pid = pid
			})
		}
	}
	if strings.Contains(line, " "+galactusTag+": ") {
		w.galactus(line)
		return
	}
	if i := strings.Index(line, acquireMark); i >= 0 {
		channel, rest, _ := strings.Cut(line[i+len(acquireMark):], ",")
		iface, _ := strings.CutPrefix(strings.TrimSpace(rest), interfaceKey)
		iface, _, _ = strings.Cut(iface, ",")
		if executor, ok := executorOf(line[:i]); ok {
			w.acquire(strings.TrimSpace(channel), executor, strings.TrimSpace(iface))
		}
		return
	}
	if i := strings.Index(line, releaseMark); i >= 0 {
		channel, _, _ := strings.Cut(line[i+len(releaseMark):], ",")
		if executor, ok := executorOf(line[:i]); ok {
			w.release(strings.TrimSpace(channel), executor)
		}
		return
	}
	if i := strings.Index(line, speechMark); i >= 0 {
		state, _, _ := strings.Cut(line[i+len(speechMark):], ",")
		w.speaking(strings.TrimSpace(state) == "PLAYING")
	}
}

func (w *FocusWatcher) android(line string) {
	m := androidFocus.FindStringSubmatch(line)
	if m == nil {
		return
	}
	pid, client, gain := m[2], m[3], m[4]
	h := focusHolder{channel: "Dialog", iface: speech, pid: pid, until: w.clock().Add(holdFor)}
	switch {
	case gain == focusGain:
		h.channel, h.iface, h.until = musicChannel, "", time.Time{}
	case strings.Contains(client, alertsClient):
		h.channel, h.iface = "Alert", ""
	}
	w.change(func() {
		if m[1] == "abandon" {
			delete(w.holders, client)
			return
		}
		if w.holders == nil {
			w.holders = map[string]focusHolder{}
		}
		w.holders[client] = h
	})
}

func (w *FocusWatcher) galactus(line string) {
	if i := strings.Index(line, acquireMark); i >= 0 {
		channel, rest, _ := strings.Cut(line[i+len(acquireMark):], ",")
		iface, _ := strings.CutPrefix(strings.TrimSpace(rest), interfaceKey)
		iface, _, _ = strings.Cut(iface, ",")
		if channel == "Dialog" && iface == speech {
			w.yield(false)
		}
		w.acquire(channel, galactusHolder(channel, iface == speech), iface)
		return
	}
	if i := strings.Index(line, releaseMark); i >= 0 {
		channel, _, _ := strings.Cut(line[i+len(releaseMark):], ",")
		channel = strings.TrimSpace(channel)
		hers := channel == "Dialog" && w.yield(false)
		w.release(channel, galactusHolder(channel, hers))
		return
	}
	if strings.Contains(line, yieldMark) {
		w.yield(true)
		return
	}
	if strings.Contains(line, dialogMark) && strings.Contains(line, dialogIdle) &&
		strings.Contains(line, dialogMoved) {
		w.yield(false)
		w.release("Dialog", speech)
	}
}

func galactusHolder(channel string, speaking bool) string {
	if channel == "Dialog" && speaking {
		return speech
	}
	return ""
}

func (w *FocusWatcher) running(pid string) bool {
	if w.alive != nil {
		return w.alive(pid)
	}
	_, err := os.Stat("/proc/" + pid)
	return err == nil
}

func pidOf(line string) string {
	i := strings.Index(line, " "+puffinTag+": ")
	if i < 0 {
		i = strings.Index(line, " "+galactusTag+": ")
	}
	if i < 0 {
		return ""
	}
	fields := strings.Fields(line[:i])
	if len(fields) != 5 {
		return ""
	}
	return fields[2]
}

func executorOf(prefix string) (string, bool) {
	prefix = strings.TrimRight(prefix, " ")
	if !strings.HasSuffix(prefix, "]") {
		return "", false
	}
	open := strings.LastIndex(prefix, "[")
	if open < 0 {
		return "", false
	}
	executor := prefix[open+1 : len(prefix)-1]
	return executor, executor != ""
}

func (w *FocusWatcher) acquire(channel, executor, iface string) {
	var until time.Time
	switch {
	case channel == "Dialog" && iface == speech:
		until = w.clock().Add(holdFor)
	case channel == "Dialog":
		until = w.clock().Add(dialogHoldFor)
	case percentFor(channel) < fullPercent:
		until = w.clock().Add(holdFor)
	case channel != musicChannel:
		return
	}
	w.change(func() {
		if w.holders == nil {
			w.holders = map[string]focusHolder{}
		}
		w.holders[channel] = focusHolder{channel: channel, executor: executor, iface: iface, until: until}
	})
}

func (w *FocusWatcher) speaking(playing bool) {
	until := w.clock().Add(dialogHoldFor)
	if playing {
		until = w.clock().Add(holdFor)
	}
	w.change(func() {
		if h, ok := w.holders["Dialog"]; ok {
			h.until = until
			w.holders["Dialog"] = h
		}
	})
}

func (w *FocusWatcher) release(channel, executor string) {
	w.change(func() {
		if h, ok := w.holders[channel]; ok && h.executor == executor {
			delete(w.holders, channel)
		}
	})
}

func (w *FocusWatcher) expire() {
	w.mu.Lock()
	pid := w.pid
	w.mu.Unlock()
	if pid != "" && !w.running(pid) {
		held := 0
		w.change(func() {
			held = len(w.holders)
			w.forget()
			w.pid = ""
		})
		log.Printf("focus watcher: Alexa %s is gone, so the %d channels it held are"+
			" released", pid, held)
		return
	}
	var dropped []string
	w.change(func() {
		now := w.clock()
		for held, h := range w.holders {
			if !h.until.IsZero() && now.After(h.until) || h.pid != "" && !w.running(h.pid) {
				delete(w.holders, held)
				dropped = append(dropped, h.channel)
			}
		}
	})
	if len(dropped) > 0 {
		slices.Sort(dropped)
		log.Printf("focus watcher: hold ran out before a release: %s",
			strings.Join(dropped, ", "))
	}
}

func (w *FocusWatcher) reset() {
	w.change(w.forget)
}

func (w *FocusWatcher) forget() {
	clear(w.holders)
	w.yielded = false
}

func (w *FocusWatcher) yield(on bool) (was bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	was, w.yielded = w.yielded, on
	return was
}

func (w *FocusWatcher) change(mutate func()) {
	w.notify.Lock()
	defer w.notify.Unlock()

	w.mu.Lock()
	mutate()
	level, music := fullPercent, false
	for _, h := range w.holders {
		level = min(level, percentFor(h.channel))
		music = music || h.channel == musicChannel
	}
	sound := soundOf(w.holders)
	was, wasMusic, wasSound := w.level, w.music, w.sound
	if was == 0 {
		was = fullPercent
	}
	w.level, w.music, w.sound = level, music, sound
	w.mu.Unlock()

	if level != was && w.OnLevel != nil {
		w.OnLevel(level)
	}
	if music != wasMusic && w.OnMusic != nil {
		w.OnMusic(music)
	}
	if sound != wasSound && w.OnSound != nil {
		w.OnSound(sound)
	}
}

func soundOf(holders map[string]focusHolder) string {
	for _, channel := range []string{"Alert", "Communications", "Dialog", musicChannel} {
		for _, h := range holders {
			if h.channel == channel && (channel != "Dialog" || h.iface == speech) {
				return strings.ToLower(channel)
			}
		}
	}
	return ""
}

func percentFor(channel string) int {
	switch channel {
	case "Dialog":
		return duckPercent
	case "Alert", "Communications":
		return deepDuckPercent
	}
	return fullPercent
}
