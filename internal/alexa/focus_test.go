package alexa

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type levels struct {
	mu     sync.Mutex
	seen   []int
	music  []bool
	sounds []string
}

func focusWatcher() (*FocusWatcher, *levels) {
	l := &levels{}
	w := &FocusWatcher{
		alive: func(string) bool { return true },
		OnLevel: func(percent int) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.seen = append(l.seen, percent)
		},
		OnMusic: func(playing bool) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.music = append(l.music, playing)
		},
		OnSound: func(channel string) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.sounds = append(l.sounds, channel)
		},
	}
	return w, l
}

func (l *levels) sounding() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.sounds...)
}

func (l *levels) playing() []bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bool(nil), l.music...)
}

func (l *levels) heard() []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]int(nil), l.seen...)
}

func (l *levels) last() int {
	seen := l.heard()
	if len(seen) == 0 {
		return fullPercent
	}
	return seen[len(seen)-1]
}

const (
	listenTake   = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5e] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechRecognizer"
	listenGive   = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5e] FocusManager:releaseChannel:channelName=Dialog"
	replyTake    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5f] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer"
	replyGive    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5f] FocusManager:releaseChannel:channelName=Dialog"
	alertTake    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:69] FocusManager:acquireChannel:channelName=Alert,interface=Alerts"
	alertGive    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:69] FocusManager:releaseChannel:channelName=Alert"
	callTake     = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:71] FocusManager:acquireChannel:channelName=Communications,interface=SipUserAgent"
	musicTake    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:62] FocusManager:acquireChannel:channelName=Content,interface=AudioPlayer"
	musicGive    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:62] FocusManager:releaseChannel:channelName=Content"
	replyPlaying = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:60] TTSObserverAdapter:onStateChanged::onStateChanged:SpeechSynthesizerState=PLAYING,mediaSourceId=0"
	replyDone    = "11-14 19:04:06.783  1003  2114 I PuffinApp: [e:60] TTSObserverAdapter:onStateChanged::onStateChanged:SpeechSynthesizerState=FINISHED,mediaSourceId=0"
)

func lines(ls ...string) *strings.Reader {
	return strings.NewReader(strings.Join(ls, "\n") + "\n")
}

func TestAReplyDucksUntilItsChannelIsReleased(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(replyTake, replyPlaying))
	if got := l.last(); got != duckPercent {
		t.Fatalf("level %d while she speaks, want %d", got, duckPercent)
	}
	w.read(lines(replyGive))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]", got, duckPercent, fullPercent)
	}
}

func TestTheListenersLateReleaseDoesNotEndTheReply(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(listenTake, replyTake, listenGive))
	if got := l.last(); got != duckPercent {
		t.Fatalf("level %d after the recognizer released a channel the synthesizer had"+
			" taken over, want %d: she is still speaking", got, duckPercent)
	}
	w.read(lines(replyGive))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]", got, duckPercent, fullPercent)
	}
}

func TestAnAlertDucksDeeperThanHerSpeech(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(alertTake, replyTake))
	if got := l.last(); got != deepDuckPercent {
		t.Fatalf("level %d with an alert and a reply held, want %d: the deepest wins",
			got, deepDuckPercent)
	}
	w.read(lines(alertGive, replyGive))
	if got := l.heard(); !slices.Equal(got, []int{deepDuckPercent, duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d %d]", got, deepDuckPercent, duckPercent,
			fullPercent)
	}
}

func TestACallDucksDeep(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(callTake))
	if got := l.last(); got != deepDuckPercent {
		t.Errorf("level %d during a call, want %d", got, deepDuckPercent)
	}
}

func TestHerOwnMusicDoesNotDuck(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(musicTake, musicGive))
	if got := l.heard(); len(got) != 0 {
		t.Errorf("heard levels %v for her music, want none: it plays alongside", got)
	}
}

func TestHerSpeechOverHerMusicDucks(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(musicTake, replyTake, replyGive, musicGive))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]: her reply ducks whatever else holds a"+
			" channel", got, duckPercent, fullPercent)
	}
}

func TestHerMusicIsReportedBothWays(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(musicTake))
	if got := l.playing(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("heard music %v once she took the content channel, want [true]", got)
	}
	w.read(lines(replyTake, replyGive, musicGive))
	if got := l.playing(); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("heard music %v, want [true false]: her reply is not her music", got)
	}
}

func TestHerMusicNeverExpires(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(musicTake))
	now = now.Add(4 * holdFor)
	w.expire()
	if got := l.playing(); !slices.Equal(got, []bool{true}) {
		t.Errorf("heard music %v after %v, want [true]: her music runs for hours, and an"+
			" expiry would hand the speaker back mid-song", got, 4*holdFor)
	}
}

func TestOtherChannelsThatDoNotDuckAreNotHeld(t *testing.T) {
	w, _ := focusWatcher()

	w.read(lines("11-14 19:04:06.783  1003  2114 I PuffinApp: [e:70] FocusManager:acquireChannel:channelName=Visual,interface=TemplateRuntime"))
	if len(w.holders) != 0 {
		t.Errorf("holding %v for a channel that neither ducks nor is her music", w.holders)
	}
}

func TestAPuffinAppRestartReleasesEverything(t *testing.T) {
	w, l := focusWatcher()
	w.alive = func(string) bool { return false }

	w.read(lines(musicTake, replyTake,
		"11-14 19:04:06.783  2044  2114 I PuffinApp: [e:12] AlexaClientSDKInit:initialize"))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]: the process that took the channel is gone"+
			" and will never release it", got, duckPercent, fullPercent)
	}
	if got := l.playing(); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("heard music %v, want [true false]", got)
	}

	w.read(lines("11-14 19:04:06.783  2044  2114 I PuffinApp: [e:63] FocusManager:acquireChannel:channelName=Content,interface=AudioPlayer"))
	if got := l.playing(); !slices.Equal(got, []bool{true, false, true}) {
		t.Errorf("heard music %v after the new process took the channel, want [true false true]", got)
	}
}

func TestAReleaseWithMoreFieldsStillReleases(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(replyTake, replyGive+",interface=SpeechSynthesizer"))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]: a release cut differently from its acquire"+
			" never matches, and every reply ducks for %v", got, duckPercent, fullPercent, holdFor)
	}
}

func TestTheFollowerStartsAtTheMomentItIsStarted(t *testing.T) {
	at := time.Unix(1794700000, 123456789)
	argv := strings.Join((&FocusWatcher{}).argv(at), " ")
	if !strings.Contains(argv, "-T 1794700000.123 ") {
		t.Errorf("logcat runs as %q, want it to start at 1794700000.123: -T 1 replays the"+
			" newest line, and a channel taken in it may have been released while logcat"+
			" was down", argv)
	}
	if !strings.HasSuffix(argv, "-s PuffinApp GALACTUS") {
		t.Errorf("logcat runs as %q, want the tag of each Alexa: without hers, the music"+
			" never ducks on that Echo", argv)
	}
	if android := (&FocusWatcher{Android: true}).argv(at); android[len(android)-1] != "MediaFocusControl" {
		t.Errorf("logcat runs as %q, want the tag Android logs focus under", android)
	}
	if !strings.Contains(argv, "-v threadtime") {
		t.Errorf("logcat runs as %q, want threadtime: it prints the process id apart from"+
			" the thread's", argv)
	}
}

func TestTheLevelIsOnlySentWhenItChanges(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(listenTake, replyTake, replyTake, listenGive, replyGive, replyGive, alertGive))
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v, want [%d %d]: a level already set is not news",
			got, duckPercent, fullPercent)
	}
}

func TestAHoldNobodyReleasesExpires(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(listenTake))
	now = now.Add(dialogHoldFor / 2)
	w.read(lines(alertTake))

	now = now.Add(dialogHoldFor)
	w.expire()
	w.mu.Lock()
	_, listening := w.holders["Dialog"]
	w.mu.Unlock()
	if listening {
		t.Fatalf("Dialog still held %v after she started listening, want it expired", dialogHoldFor*3/2)
	}
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, deepDuckPercent}) {
		t.Fatalf("heard levels %v after the listen's hold expired, want [%d %d]: the alert"+
			" was taken later and has not", got, duckPercent, deepDuckPercent)
	}

	now = now.Add(holdFor)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, deepDuckPercent, fullPercent}) {
		t.Fatalf("heard levels %v, want [%d %d %d]: a missed release would otherwise leave"+
			" the music ducked for good", got, duckPercent, deepDuckPercent, fullPercent)
	}

	w.expire()
	if got := l.heard(); len(got) != 3 {
		t.Errorf("heard levels %v; a sweep with nothing to expire sent a level", got)
	}
}

func TestAMissedReplyReleaseUnducksWithinAMinute(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(replyTake, replyPlaying, replyDone))
	now = now.Add(time.Minute - time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Fatalf("heard levels %v %v after she finished, want [%d]: another segment may follow",
			got, time.Minute-time.Second, duckPercent)
	}
	now = now.Add(2 * time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v %v after a reply whose release was missed, want [%d %d]:"+
			" the music stays at a fifth for the alerts' %v", got, time.Minute+time.Second,
			duckPercent, fullPercent, holdFor)
	}
}

func TestAConversationRenewsTheHold(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(replyTake))
	now = now.Add(dialogHoldFor * 5 / 6)
	w.read(lines(listenTake))
	now = now.Add(dialogHoldFor * 5 / 6)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Errorf("heard levels %v %v after she listened again, want [%d]:"+
			" taking the channel again must renew the hold", got, dialogHoldFor*5/6, duckPercent)
	}
}

func TestAReplyStaysDuckedWhileSheSpeaks(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(replyTake, replyPlaying))
	now = now.Add(5 * time.Minute)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Fatalf("heard levels %v 5 minutes into one segment of a story, want [%d]", got, duckPercent)
	}
	w.read(lines(replyDone))
	now = now.Add(time.Minute - time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Fatalf("heard levels %v %v after a segment finished, want [%d]: the next may follow",
			got, time.Minute-time.Second, duckPercent)
	}
	now = now.Add(2 * time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v %v after she stopped speaking with no release, want [%d %d]",
			got, time.Minute+time.Second, duckPercent, fullPercent)
	}
}

func TestSpeechThatNeverFinishesExpiresWithTheAlerts(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(replyTake, replyPlaying))
	now = now.Add(holdFor - time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Fatalf("heard levels %v %v into her speech, want [%d]", got, holdFor-time.Second, duckPercent)
	}
	now = now.Add(2 * time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, fullPercent}) {
		t.Errorf("heard levels %v %v after a PLAYING with no FINISHED, want [%d %d]",
			got, holdFor+time.Second, duckPercent, fullPercent)
	}
}

func TestAReplyWithNoSpeechStatesKeepsTheLongHold(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(replyTake))
	now = now.Add(holdFor - time.Second)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Errorf("heard levels %v %v into a reply that logged no speech state, want [%d]:"+
			" nothing says she has stopped", got, holdFor-time.Second, duckPercent)
	}
}

func TestSpeechRenewsOnlyDialog(t *testing.T) {
	w, l := focusWatcher()
	now := time.Now()
	w.now = func() time.Time { return now }

	w.read(lines(alertTake, replyTake))
	now = now.Add(holdFor - time.Minute)
	w.read(lines(replyPlaying))
	now = now.Add(2 * time.Minute)
	w.expire()
	if got := l.heard(); !slices.Equal(got, []int{deepDuckPercent, duckPercent}) {
		t.Errorf("heard levels %v %v after the alarm was taken, want [%d %d]: her speech"+
			" must not renew the alarm", got, holdFor+time.Minute, deepDuckPercent, duckPercent)
	}
}

func TestSpeechWithNoChannelHeldTakesNothing(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(replyPlaying, replyDone))
	if got := l.heard(); len(got) != 0 {
		t.Errorf("heard levels %v from speech states with no channel held, want none", got)
	}
}

func TestALogcatThatEndsLeavesTheMusicAtFullLevel(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(replyTake, alertTake, musicTake))
	w.reset()
	w.reset()
	if got := l.playing(); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("heard music %v, want [true false]", got)
	}
	if got := l.heard(); !slices.Equal(got, []int{duckPercent, deepDuckPercent, fullPercent}) {
		t.Fatalf("heard levels %v, want [%d %d %d]: the releases logcat missed while it"+
			" was down will never arrive", got, duckPercent, deepDuckPercent, fullPercent)
	}

	w.read(lines(replyGive))
	if got := l.heard(); len(got) != 3 {
		t.Errorf("heard levels %v; a holder survived the reset", got)
	}
}

func TestAResetAtFullLevelSendsNothing(t *testing.T) {
	w, l := focusWatcher()

	w.reset()
	if got := l.heard(); len(got) != 0 {
		t.Errorf("heard levels %v from a reset with nothing held, want none", got)
	}
}

func TestLinesThatAreNotFocusChangesAreIgnored(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(
		"",
		"--------- beginning of main",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: [] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: e:5f] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5f] FocusManager:acquireChannel:channelName=,interface=SpeechSynthesizer",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: [e:5f] FocusManager:acquireChannel:channelName=",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: [e:4c] SpeechMediaPlayer:onFocusChanged:newFocus=FOREGROUND,MixingBehavior=PRIMARY",
		"11-14 19:04:06.783  1003  2114 I PuffinApp: [e:69] AlertsCapabilityAgent:acquireChannel:token=amzn1.as-ct.v1",
		replyPlaying,
	))
	if got := l.heard(); len(got) != 0 {
		t.Errorf("heard levels %v from lines that take no channel, want none", got)
	}
}

func TestAPidChangeWhileTheFirstProcessRunsIsNotARestart(t *testing.T) {
	w, l := focusWatcher()
	live := map[string]bool{"1074": true, "1562": true}
	w.alive = func(pid string) bool { return live[pid] }

	w.read(lines("11-14 19:04:06.783  1074  2114 I PuffinApp: [e:63] FocusManager:acquireChannel:channelName=Content,interface=AudioPlayer"))
	w.read(lines("11-14 19:04:07.000  1562  1562 I PuffinApp: [e:af] CurlSocketMonitor:ConnectionDump"))
	live["1562"] = false
	w.read(lines("11-14 19:04:08.000  1074  2114 I PuffinApp: [e:5f] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer"))
	if got := l.playing(); !slices.Equal(got, []bool{true}) {
		t.Errorf("heard music %v, want [true]: the process that took the channel never"+
			" stopped, whatever else logged in between", got)
	}
	if got := l.heard(); !slices.Equal(got, []int{duckPercent}) {
		t.Errorf("heard levels %v, want [%d]", got, duckPercent)
	}
}

func TestAPuffinAppThatDiesSilentlyIsReleasedByTheSweep(t *testing.T) {
	w, l := focusWatcher()
	live := true
	w.alive = func(string) bool { return live }

	w.read(lines(musicTake))
	w.expire()
	if got := l.playing(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("heard music %v while PuffinApp runs, want [true]", got)
	}
	live = false
	w.expire()
	if got := l.playing(); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("heard music %v after PuffinApp died, want [true false]: no line will ever"+
			" release her channel, and sendspin would stay unavailable", got)
	}
	live = true
	w.read(lines("11-14 19:05:00.000  2044  2044 I PuffinApp: [e:63] FocusManager:acquireChannel:channelName=Content,interface=AudioPlayer"))
	if got := l.playing(); !slices.Equal(got, []bool{true, false, true}) {
		t.Errorf("heard music %v once the new PuffinApp took the channel, want [true false true]", got)
	}
}

func TestListeningIsNotSoundButHerReplyIs(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(listenTake))
	if got := l.sounding(); len(got) != 0 {
		t.Fatalf("listening reported %q; the recognizer makes no sound", got)
	}
	w.read(lines(replyTake, listenGive, replyGive))
	if got := l.sounding(); !slices.Equal(got, []string{"dialog", ""}) {
		t.Errorf("a turn reported %q, want [dialog \"\"]", got)
	}
}

func TestTheForegroundChannelIsTheOneNamed(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(musicTake, replyTake, alertTake, alertGive, replyGive, musicGive, callTake))
	want := []string{"content", "dialog", "alert", "dialog", "content", "", "communications"}
	if got := l.sounding(); !slices.Equal(got, want) {
		t.Errorf("reported %q, want %q", got, want)
	}
}

func TestAnEarconIsNotSound(t *testing.T) {
	w, l := focusWatcher()

	w.read(lines(
		"11-15 16:56:34.136  1028  1561 I PuffinApp: [160] FocusManager:acquireChannel:channelName=Earcon,interface=UXEventArbitrator",
		"11-15 16:56:35.774  1028 11283 I PuffinApp: [e:b] FocusManager:releaseChannel:channelName=Earcon"))
	if got := l.sounding(); len(got) != 0 {
		t.Errorf("an earcon reported %q", got)
	}
}

func TestTheAndroidAlexasLinesNameNoExecutor(t *testing.T) {
	w, l := focusWatcher()
	const prefix = "12-29 17:11:23.023  1185  3237 I GALACTUS: FocusManager:"
	w.line(prefix + "acquireChannel:channelName=Dialog,interface=SpeechRecognizer")
	if got := l.last(); got != duckPercent {
		t.Errorf("listening left the music at %d%%, want %d%%", got, duckPercent)
	}
	w.line(prefix + "releaseChannel:channelName=Dialog")
	if got := l.last(); got != fullPercent {
		t.Errorf("the release left the music at %d%%, want %d%%", got, fullPercent)
	}
	w.line(prefix + "acquireChannel:channelName=Dialog,interface=SpeechSynthesizer")
	if got := l.sounding(); !slices.Equal(got, []string{"dialog"}) {
		t.Errorf("her reply was named %q, want dialog", got)
	}
}

func TestTheAndroidAlexaKeepsTheMusicDownWhileSheAnswers(t *testing.T) {
	const (
		tag       = "12-29 19:18:21.341  1669  1801 I GALACTUS: "
		listen    = tag + "FocusManager:acquireChannel:channelName=Dialog,interface=SpeechRecognizer"
		speak     = tag + "FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer"
		letGo     = tag + "FocusManager:releaseChannel:channelName=Dialog"
		alertGo   = tag + "FocusManager:releaseChannel:channelName=Alert"
		yield     = tag + "SpeechMediaPlayer:releaseForegroundFocus:forced=false"
		uxPrefix  = tag + "DialogUXStateAggregator:executeSetState:internalState=currentState=SPEAKING,smpState=IDLE,from=SPEAKING"
		uxIdle    = uxPrefix + ",to=IDLE,origin=IDLE_EVALUATION_TIMER,validTransition=true"
		uxRefused = uxPrefix + ",to=IDLE,origin=IDLE_EVALUATION_TIMER,validTransition=false"
		uxSpeaker = uxPrefix + ",to=SPEAKING,origin=DIRECT,validTransition=false"
	)
	for _, step := range []struct {
		name  string
		lines []string
		want  int
	}{
		{"the recognizer lets go under her reply", []string{listen, speak, letGo}, duckPercent},
		{"a second reply is queued behind the first", []string{listen, speak, letGo, uxSpeaker}, duckPercent},
		{"her reply lets go", []string{listen, speak, letGo, yield, letGo}, fullPercent},
		{"the dialog goes idle and no release is seen", []string{listen, speak, letGo, uxIdle}, fullPercent},
		{"a move to idle is refused", []string{listen, speak, letGo, uxRefused}, duckPercent},
		{"a second reply takes over from one that yielded", []string{speak, yield, speak, letGo}, duckPercent},
		{"another channel is let go between her last 2 lines", []string{listen, speak, letGo, yield, alertGo, letGo}, fullPercent},
		{"a new question cuts her reply off", []string{listen, speak, letGo, listen, yield, letGo}, duckPercent},
		{"a new question lands between her last 2 lines", []string{listen, speak, letGo, yield, listen, letGo}, duckPercent},
		{"and then ends with no reply", []string{listen, speak, letGo, yield, listen, letGo, letGo}, fullPercent},
		{"a question after a release that never came", []string{listen, speak, letGo, yield, uxIdle, listen, letGo}, fullPercent},
		{"that question ends with no reply", []string{listen, speak, letGo, listen, yield, letGo, letGo}, fullPercent},
	} {
		w, l := focusWatcher()
		for _, line := range step.lines {
			w.line(line)
		}
		if got := l.last(); got != step.want {
			t.Errorf("%s: the music is at %d%%, want %d%%", step.name, got, step.want)
		}
	}
}

func TestAnAndroidAlexaThatGoesTakesHerYieldWithHer(t *testing.T) {
	const (
		first  = "12-29 19:18:21.341  1669  1801 I GALACTUS: "
		second = "12-29 19:19:21.341  2044  2101 I GALACTUS: "
		listen = "FocusManager:acquireChannel:channelName=Dialog,interface=SpeechRecognizer"
		speak  = "FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer"
		letGo  = "FocusManager:releaseChannel:channelName=Dialog"
		yield  = "SpeechMediaPlayer:releaseForegroundFocus:forced=false"
	)
	for name, tt := range map[string]struct {
		gone func(w *FocusWatcher)
		tag  string
	}{
		"logcat restarted":  {(*FocusWatcher).reset, first},
		"she restarted":     {func(w *FocusWatcher) { w.alive = func(string) bool { return false } }, second},
		"the sweep saw her": {func(w *FocusWatcher) { w.alive = func(string) bool { return false }; w.expire() }, second},
	} {
		w, l := focusWatcher()
		w.alive = func(string) bool { return true }
		w.line(first + speak)
		w.line(first + yield)
		tt.gone(w)
		w.line(tt.tag + listen)
		w.line(tt.tag + letGo)
		if got := l.last(); got != fullPercent {
			t.Errorf("%s: a question with no reply left the music at %d%%, want %d%%", name, got, fullPercent)
		}
	}
}

const (
	androidRequest = "12-30 10:19:34.424   672  1351 I MediaFocusControl:  AudioFocus  requestAudioFocus() from uid/pid 10044/%PID clientId=%CLIENT req=%REQ flags=0x0"
	androidAbandon = "12-30 10:19:36.747   672  1134 I MediaFocusControl:  AudioFocus  abandonAudioFocus() from uid/pid 10044/%PID clientId=%CLIENT"
	androidSpeech  = "android.media.AudioManager@426b37damazon.speech.util.AudioFocusHelper$2@ed8b272"
	androidAlert   = "android.media.AudioManager@c150f4damazon.alexa.alerts.audioplayer.DefaultFocusChangeListener@22f2a02"
	androidMusic   = "android.media.AudioManager@e56c870amazon.speech.jobscheduler.SimJobClient$FocusListener@2a5a7e9"
)

func androidLine(line, pid, client, req string) string {
	return strings.NewReplacer("%PID", pid, "%CLIENT", client, "%REQ", req).Replace(line)
}

func TestAndroidsAudioFocusDucksForSpeechAndAlerts(t *testing.T) {
	w, l := focusWatcher()
	w.Android = true
	w.line(androidLine(androidRequest, "1262", androidSpeech, "3"))
	w.line(androidLine(androidRequest, "973", androidAlert, "3"))
	w.line(androidLine(androidAbandon, "973", strings.Replace(androidAlert, "22f2a02", "a1565bd", 1), ""))
	w.line(androidLine(androidAbandon, "973", androidAlert, ""))
	w.line(androidLine(androidAbandon, "1262", androidSpeech, ""))
	if got, want := l.heard(), []int{20, 10, 20, 100}; !slices.Equal(got, want) {
		t.Errorf("levels %v, want %v", got, want)
	}
	if got, want := l.sounding(), []string{"dialog", "alert", "dialog", ""}; !slices.Equal(got, want) {
		t.Errorf("sounds %v, want %v", got, want)
	}
}

func TestAndroidsFullGainIsHerMusicAndDoesNotDuck(t *testing.T) {
	w, l := focusWatcher()
	w.Android = true
	w.line(androidLine(androidRequest, "1205", androidMusic, "1"))
	w.line(androidLine(androidAbandon, "1205", androidMusic, ""))
	if got, want := l.playing(), []bool{true, false}; !slices.Equal(got, want) {
		t.Errorf("music %v, want %v", got, want)
	}
	if got := l.heard(); len(got) != 0 {
		t.Errorf("her music sent levels %v", got)
	}
}

func TestTwoAndroidClientsHoldTheSameChannelApart(t *testing.T) {
	w, l := focusWatcher()
	w.Android = true
	listening := strings.Replace(androidSpeech, "ed8b272", "d48f8ab", 1)
	w.line(androidLine(androidRequest, "1262", androidSpeech, "3"))
	w.line(androidLine(androidRequest, "1262", listening, "3"))
	w.line(androidLine(androidAbandon, "1262", listening, ""))
	if got, want := l.heard(), []int{20}; !slices.Equal(got, want) {
		t.Errorf("one of 2 holders let go: levels %v, want %v", got, want)
	}
	w.line(androidLine(androidAbandon, "1262", androidSpeech, ""))
	if got, want := l.heard(), []int{20, 100}; !slices.Equal(got, want) {
		t.Errorf("both let go: levels %v, want %v", got, want)
	}
}

func TestAnAndroidFocusHolderThatDiesIsReleased(t *testing.T) {
	w, l := focusWatcher()
	w.Android = true
	w.alive = func(pid string) bool { return pid != "1205" }
	w.line(androidLine(androidRequest, "1262", androidSpeech, "3"))
	w.line(androidLine(androidRequest, "1205", androidMusic, "1"))
	w.expire()
	if got, want := l.playing(), []bool{true, false}; !slices.Equal(got, want) {
		t.Errorf("music %v, want %v", got, want)
	}
	if got := l.last(); got != 20 {
		t.Errorf("her live speech was dropped too: level %d", got)
	}
}
