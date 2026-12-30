package audio

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const idleStatus = `state: XRUN
owner_pid   : 629
trigger_time: 51391.544955203
tstamp      : 52477.314108112
delay       : 0
avail       : 2352
avail_max   : 0
-----
hw_ptr      : 487728
appl_ptr    : 488448
`

func status(t *testing.T, text string) pcmStatus {
	t.Helper()
	st, err := parseStatus(bufio.NewScanner(strings.NewReader(text)))
	if err != nil {
		t.Fatalf("parseStatus: %v", err)
	}
	return st
}

func TestTheStatusFileIsReadAsTheDriverWritesIt(t *testing.T) {
	st := status(t, idleStatus)
	if st.State != "XRUN" {
		t.Errorf("state came back as %q; it is the one line the driver writes with no"+
			" padding before the colon", st.State)
	}
	if st.Delay != 0 {
		t.Errorf("delay came back as %d, want 0", st.Delay)
	}
}

func TestAnOutputThatIsNotRunningIsNotMistakenForOne(t *testing.T) {
	if status(t, idleStatus).running() {
		t.Error("an output in XRUN was read as running, and its delay of 0 would be" +
			" taken for a queue that had drained rather than one that never filled")
	}
	if !status(t, strings.Replace(idleStatus, "XRUN", "RUNNING", 1)).running() {
		t.Error("a running output was not read as one")
	}
}

func TestAStatusNamingNoStateIsRefused(t *testing.T) {
	without := strings.Replace(idleStatus, "state: XRUN\n", "", 1)
	if _, err := parseStatus(bufio.NewScanner(strings.NewReader(without))); err == nil {
		t.Error("a status file with no state line was read as one, so a closed output" +
			" reports whatever delay was left in the file")
	}
}

func garble(t *testing.T, field string) string {
	t.Helper()
	lines := strings.Split(idleStatus, "\n")
	for i, line := range lines {
		if name, _, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) == field {
			lines[i] = name + ": x"
			return strings.Join(lines, "\n")
		}
	}
	t.Fatalf("the fixture has no %s line, so nothing was garbled", field)
	return ""
}

func TestAStatusFieldThatIsNotANumberIsRefused(t *testing.T) {
	for _, field := range []string{"delay"} {
		text := garble(t, field)
		if _, err := parseStatus(bufio.NewScanner(strings.NewReader(text))); err == nil {
			t.Errorf("%s was read as a number when it was not, so it counts as zero and"+
				" the position it feeds is silently wrong", field)
		}
	}
}

func TestAMissingStatusFileIsReported(t *testing.T) {
	if _, err := readStatus("/proc/asound/card0/pcm99p/sub0/status"); err == nil {
		t.Error("a status file that is not there was read without complaint")
	}
}

func running(delay int64) pcmStatus { return pcmStatus{State: "RUNNING", Delay: delay} }

func TestWhatIsAheadIsOurQueueAndTheHALTogether(t *testing.T) {
	at := time.Now()
	pt, err := point(3840, running(3056), at, ChimeRate)
	if err != nil {
		t.Fatalf("point: %v", err)
	}
	if pt.Ahead != 6896 {
		t.Errorf("a full queue over a 3,056-frame HAL buffer came back as %d, want the"+
			" 6,896 the two hold between them", pt.Ahead)
	}
	if !pt.At.Equal(at) {
		t.Error("the reading came back stamped at a different moment than it was taken")
	}
}

func TestTheHALsDelayIsCountedInThePlayersFrames(t *testing.T) {
	pt, err := point(3840, running(3072), time.Now(), BluetoothRate)
	if err != nil {
		t.Fatalf("point: %v", err)
	}
	if pt.Ahead != 3840+2822 {
		t.Errorf("a full queue at %d Hz over a HAL holding 3,072 frames at %d Hz came back"+
			" as %d, want %d: the HAL's 64 ms is 2,822 of the player's frames",
			BluetoothRate, ChimeRate, pt.Ahead, 3840+2822)
	}
}

func TestThePipelineCeilingIsOneSecondAtThePlayersRate(t *testing.T) {
	if _, err := point(0, running(ChimeRate), time.Now(), BluetoothRate); err != nil {
		t.Errorf("a pipeline of exactly 1 second at %d Hz was refused: %v", BluetoothRate, err)
	}
	if _, err := point(1, running(ChimeRate), time.Now(), BluetoothRate); err == nil {
		t.Errorf("a pipeline 1 frame past 1 second at %d Hz was believed", BluetoothRate)
	}
}

func TestAPlayerThatWillNotSayWhatItHoldsIsRefused(t *testing.T) {
	if _, err := point(-1, running(0), time.Now(), ChimeRate); err == nil {
		t.Error("a player that would not report its queue was believed, and a stream is" +
			" then placed against a pipeline of nothing but the HAL")
	}
}

func TestAReadingIsRefusedWhenTheOutputIsNotRunning(t *testing.T) {
	if _, err := point(3840, pcmStatus{State: "XRUN"}, time.Now(), ChimeRate); err == nil {
		t.Error("a delay of zero from a stopped output was taken for a drained queue," +
			" which places our frames about 57 ms early")
	}
}

func TestAPipelineDeeperThanTheQueueAndAnyBufferIsRefused(t *testing.T) {
	if _, err := point(3840, running(aheadCeiling), time.Now(), ChimeRate); err == nil {
		t.Errorf("a pipeline past %d frames was believed. Nothing here can hold that"+
			" much: the queue is eight blocks and the HAL buffer measured 58 to 64 ms,"+
			" so a bigger number is a broken instrument -- and believing one places"+
			" every frame that far out, consistently enough that the slip check never"+
			" fires and the whole stream is dropped as late with nothing to say why",
			aheadCeiling)
	}
}

func TestAStatusNamingNoDelayIsRefused(t *testing.T) {
	without := strings.Replace(idleStatus, "delay       : 0\n", "", 1)
	if without == idleStatus {
		t.Fatal("the fixture's delay line was not removed, so nothing here is tested")
	}
	if _, err := parseStatus(bufio.NewScanner(strings.NewReader(without))); err == nil {
		t.Error("a status with no delay line read as a drained queue, which overstates" +
			" the position by the whole HAL buffer of 58 to 64 ms")
	}
}

func TestANegativeDelayIsRefusedWithNothingInOurQueueToHideIt(t *testing.T) {
	if _, err := point(0, running(-3000), time.Now(), ChimeRate); err == nil {
		t.Error("a negative delay was believed with an empty queue, which places the" +
			" stream that far late -- consistently, which is the one shape the slip" +
			" check cannot see")
	}
}

func TestANegativeDelayIsRefusedEvenWhenOurOwnQueueCoversItUp(t *testing.T) {
	if _, err := point(3840, running(-3000), time.Now(), ChimeRate); err == nil {
		t.Error("a full queue over a delay of -3,000 was believed, and it reads as a" +
			" shallow pipeline rather than as a refusal: the stream then anchors 62.5 ms" +
			" short and places every frame that far late, consistently, which is the one" +
			" shape the slip check cannot see")
	}
}

func TestADelaySoLargeThatTheSumWrapsIsRefused(t *testing.T) {
	if _, err := point(3840, running(math.MaxInt64), time.Now(), ChimeRate); err == nil {
		t.Error("a delay of the largest int64 was believed: the sum wraps negative, which" +
			" is under the ceiling rather than over it, and the stream is then placed" +
			" against a pipeline it reads as being behind the speaker")
	}
}

const socketsA2DP = `Num       RefCount Protocol Flags    Type St Inode Path
0000000000000000: 00000002 00000000 00010000 0001 01 675213 @/data/misc/bluedroid/.a2dp_data
0000000000000000: 00000002 00000000 00010000 0001 01 627612 @/data/misc/bluedroid/.a2dp_ctrl
0000000000000000: 00000003 00000000 00000000 0001 03 688233 @/data/misc/bluedroid/.a2dp_ctrl
0000000000000000: 00000003 00000000 00000000 0001 03 675215 @/data/misc/bluedroid/.a2dp_data
0000000000000000: 00000003 00000000 00000000 0001 03 12345
`

const socketsIdle = `Num       RefCount Protocol Flags    Type St Inode Path
0000000000000000: 00000002 00000000 00010000 0001 01 627612 @/data/misc/bluedroid/.a2dp_ctrl
0000000000000000: 00000003 00000000 00000000 0001 03 12345
`

func writeFile(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOnlyAConnectedA2DPDataSocketMeansBluetooth(t *testing.T) {
	for _, tt := range []struct {
		name  string
		table string
		want  bool
	}{
		{"a speaker taking audio", socketsA2DP, true},
		{"nothing connected", socketsIdle, false},
		{"the data socket only listening",
			"x: 00000002 00000000 00010000 0001 01 675213 @/data/misc/bluedroid/.a2dp_data\n",
			false},
		{"only the control socket connected",
			"x: 00000003 00000000 00000000 0001 03 688233 @/data/misc/bluedroid/.a2dp_ctrl\n",
			false},
		{"a path that only ends the same way",
			"x: 00000003 00000000 00000000 0001 03 1 @/data/misc/bluedroid/.a2dp_data2\n",
			false},
		{"a path with more after a space",
			"x: 00000003 00000000 00000000 0001 03 1 @/data/misc/bluedroid/.a2dp_data x\n",
			false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := overBluetooth(writeFile(t, "unix", tt.table)); got != tt.want {
				t.Errorf("overBluetooth = %v, want %v", got, tt.want)
			}
		})
	}
	if overBluetooth(filepath.Join(t.TempDir(), "gone")) {
		t.Error("a socket table that could not be read was taken for a speaker")
	}
}

func TestTheOutputRateIsTheRateOfTheOutputInUse(t *testing.T) {
	if got := outputRate(writeFile(t, "unix", socketsA2DP)); got != BluetoothRate {
		t.Errorf("with a speaker taking audio the output rate is %d, want %d", got,
			BluetoothRate)
	}
	if got := outputRate(writeFile(t, "unix", socketsIdle)); got != ChimeRate {
		t.Errorf("with no speaker connected the output rate is %d, want %d", got, ChimeRate)
	}
}

func TestBluetoothTakesTheA2DPDelayWhateverThePCMSays(t *testing.T) {
	sockets := writeFile(t, "unix", socketsA2DP)
	for _, pcm := range []string{
		writeFile(t, "idle", idleStatus),
		writeFile(t, "busy", strings.Replace(idleStatus, "XRUN", "RUNNING", 1)),
		filepath.Join(t.TempDir(), "gone"),
	} {
		want := pcmStatus{State: "RUNNING", Delay: 231 * ChimeRate / 1000, bursty: true, bluetooth: true}
		st, err := outputStatus(sockets, 231, 0, 0, func() string { return pcm })
		if err != nil || st != want {
			t.Errorf("over Bluetooth the output read %+v, %v; want %+v", st, err, want)
		}
	}
}

func TestAReadingSaysWhetherItsOutputTakesAudioInBursts(t *testing.T) {
	pt, err := point(3840, pcmStatus{State: "RUNNING", Delay: 231 * ChimeRate / 1000, bursty: true}, time.Now(), ChimeRate)
	if err != nil || !pt.Bursty {
		t.Errorf("a Bluetooth reading came back as %+v, %v; want it marked bursty", pt, err)
	}
	if pt, _ := point(3840, running(3056), time.Now(), ChimeRate); pt.Bursty {
		t.Error("a reading of the speaker's PCM was marked bursty")
	}
}

func TestAReadingSaysWhetherItIsOverBluetooth(t *testing.T) {
	st, err := outputStatus(writeFile(t, "unix", socketsA2DP), 257, 120, 0, func() string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := point(3840, st, time.Now(), ChimeRate); err != nil || !pt.Bluetooth {
		t.Errorf("a Bluetooth reading came back as %+v, %v; want it marked Bluetooth", pt, err)
	}
	jack := running(3056)
	jack.bursty = true
	if pt, err := point(3840, jack, time.Now(), ChimeRate); err != nil || pt.Bluetooth {
		t.Errorf("a bursty reading of the jack came back as %+v, %v; want it not marked Bluetooth", pt, err)
	}
}

func TestALagIsCountedOffBluetoothAndIsNotBursty(t *testing.T) {
	pcm := writeFile(t, "pcm", "state: RUNNING\ndelay       : 1216\n")
	for sockets, want := range map[string]pcmStatus{
		socketsIdle: {State: "RUNNING", Delay: 1216, lag: 17 * ChimeRate / 1000},
		socketsA2DP: {State: "RUNNING", Delay: 231 * ChimeRate / 1000, bursty: true, bluetooth: true},
	} {
		st, err := outputStatus(writeFile(t, "unix", sockets), 231, 0, 17, func() string { return pcm })
		if err != nil || st.Delay != want.Delay || st.lag != want.lag || st.bursty != want.bursty || st.bluetooth != want.bluetooth {
			t.Errorf("read %+v, %v; want %+v", st, err, want)
		}
	}
}

func TestThePipeIsAddedToTheJacksDelayAlone(t *testing.T) {
	read := func(sockets, status string, pipe int64) pcmStatus {
		t.Helper()
		st, err := outputStatus(writeFile(t, "unix", sockets), 257, pipe, 0, func() string { return writeFile(t, "pcm", status) })
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	jack := "state: RUNNING\ndelay       : 1216\n"
	if st := read(socketsIdle, jack, 120); st.Delay != 1216+120*ChimeRate/1000 || !st.bursty || st.bluetooth {
		t.Errorf("the jack read %+v, want the pipe counted and the reading bursty", st)
	}
	pcm := writeFile(t, "pcm", jack)
	if st, err := outputStatus(writeFile(t, "unix", socketsIdle), 257, 120, -70, func() string { return pcm }); err != nil ||
		st.Delay != 1216+120*ChimeRate/1000 || st.lag != -70*ChimeRate/1000 || !st.bursty {
		t.Errorf("a lag below zero read %+v, %v; want the pipe and the lag counted and the reading bursty", st, err)
	}
	if st := read(socketsIdle, jack, 0); st.Delay != 1216 || st.bursty {
		t.Errorf("a player with no pipe read %+v", st)
	}
	if st := read(socketsA2DP, jack, 120); st.Delay != 257*ChimeRate/1000 {
		t.Errorf("over Bluetooth the pipe was counted: %+v", st)
	}
	if st := read(socketsIdle, "state: RUNNING\ndelay       : -3000\n", 120); st.Delay >= 0 {
		t.Errorf("a delay below zero became %d, so the refusal of one never sees it", st.Delay)
	}
}

func TestWithoutBluetoothThePCMStatusDecides(t *testing.T) {
	sockets := writeFile(t, "unix", socketsIdle)
	st, err := outputStatus(sockets, 231, 0, 0, func() string { return writeFile(t, "idle", idleStatus) })
	if err != nil || st.running() {
		t.Errorf("the speaker's idle PCM read %+v, %v; want it not running", st, err)
	}
	if _, err := outputStatus(sockets, 231, 0, 0, func() string { return filepath.Join(t.TempDir(), "gone") }); err == nil {
		t.Error("a missing status file was not reported with no speaker connected")
	}
}

func fakeOutputs(t *testing.T, mixerPID string, statuses map[string]string) *outputFinder {
	t.Helper()
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	for pid, exe := range map[string]string{mixerPID: "/system/bin/mixer", "99": "/system/bin/audiod"} {
		if err := os.MkdirAll(filepath.Join(proc, pid, "task", pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if pid == mixerPID {
			if err := os.MkdirAll(filepath.Join(proc, pid, "task", "782"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(proc, pid, "cmdline"), []byte(exe+"\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range statuses {
		dir := filepath.Join(root, "asound", "card0", name, "sub0")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &outputFinder{glob: filepath.Join(root, "asound", "card*", "pcm*p", "sub0", "status"),
		exe: "/system/bin/mixer", proc: proc}
}

func runningAs(pid string) string {
	return "state: RUNNING\nowner_pid   : " + pid + "\ndelay       : 1216\n"
}

func TestTheOutputIsTheMixersRunningPCMWhateverItsNumber(t *testing.T) {
	for board, want := range map[string]string{"biscuit": "pcm23p", "donut": "pcm6p"} {
		f := fakeOutputs(t, "409", map[string]string{
			"pcm0p": "closed\n",
			"pcm5p": runningAs("99"),
			want:    runningAs("782"),
		})
		if got := f.find(time.Now()); !strings.Contains(got, "/"+want+"/") {
			t.Errorf("%s: found %q, want %s: ALSA names the thread that opened the PCM,"+
				" here 782 in the mixer's 409; one somebody else owns is not ours, and a"+
				" fixed number is one board's", board, got, want)
		}
	}
}

func TestTheOutputIsRescannedAtMostEveryTenthOfASecond(t *testing.T) {
	f := fakeOutputs(t, "409", map[string]string{"pcm6p": "closed\n"})
	now := time.Now()
	if got := f.find(now); got != "" {
		t.Fatalf("found %q with nothing running", got)
	}
	path := strings.Replace(f.glob, "card*/pcm*p", "card0/pcm6p", 1)
	if err := os.WriteFile(path, []byte(runningAs("782")), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := f.find(now.Add(outputRescan / 2)); got != "" {
		t.Errorf("rescanned within %v: the writer asks every 10 ms block", outputRescan)
	}
	if got := f.find(now.Add(outputRescan)); got != path {
		t.Errorf("found %q a second later, want %s", got, path)
	}
}

func TestOverBluetoothTheMixersPCMIsNotLookedFor(t *testing.T) {
	sockets := writeFile(t, "unix", "Num RefCount Protocol Flags Type St Inode Path\n"+
		"00000000: 00000003 00000000 00000000 0001 03 1 @/data/misc/bluedroid/.a2dp_data\n")
	st, err := outputStatus(sockets, 231, 0, 0, func() string {
		t.Error("the PCM was looked for over A2DP, where no codec PCM runs and the scan is thrown away")
		return ""
	})
	if err != nil || !st.bursty {
		t.Errorf("over A2DP read %+v, %v; want the fixed A2DP delay", st, err)
	}
}

func TestAPIDThatNoLongerRunsTheMixerIsLookedUpAgain(t *testing.T) {
	f := fakeOutputs(t, "409", map[string]string{"pcm6p": runningAs("782")})
	if f.find(time.Now()) == "" || f.owner != 409 {
		t.Fatalf("found owner %d", f.owner)
	}
	if err := os.WriteFile(filepath.Join(f.proc, "409", "cmdline"), []byte("/system/bin/sh\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.path = ""
	f.find(time.Now().Add(ownerRescan))
	if f.owner == 409 {
		t.Error("a pid that no longer runs the mixer was kept as its owner")
	}
}

func TestAMissingMixerIsLookedForAtMostEveryFiveSeconds(t *testing.T) {
	f := fakeOutputs(t, "409", map[string]string{"pcm6p": runningAs("782")})
	f.exe = "/system/bin/nothing"
	now := time.Now()
	f.find(now)
	f.exe = "/system/bin/mixer"
	if got := f.find(now.Add(outputRescan)); got != "" {
		t.Errorf("found %q within %v of a failed mixer lookup: every process's cmdline is"+
			" read under the chime's lock", got, ownerRescan)
	}
	if got := f.find(now.Add(ownerRescan)); got == "" {
		t.Error("the mixer was not looked for again after the wait")
	}
}

func TestAudioFlingerOwnsTheOutputWhereAmazonsMixerIsMissing(t *testing.T) {
	mixer := filepath.Join(t.TempDir(), "mixer")
	if got := outputOwner(mixer); got != flingerExe {
		t.Errorf("with no mixer the output's owner is %q, want %q", got, flingerExe)
	}
	if err := os.WriteFile(mixer, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := outputOwner(mixer); got != mixer {
		t.Errorf("with a mixer the output's owner is %q, want %q", got, mixer)
	}
}

func TestALagMovesTheReadingAndIsCarriedWithIt(t *testing.T) {
	for _, rate := range []int{BluetoothRate, ChimeRate} {
		for _, ms := range []int64{-20, 0, 43} {
			st := pcmStatus{State: "RUNNING", Delay: 480, lag: ms * ChimeRate / 1000}
			pt, err := point(3840, st, time.Now(), rate)
			want := 3840 + (10+ms)*int64(rate)/1000
			if err != nil || pt.Ahead != want || pt.Lag != time.Duration(ms)*time.Millisecond {
				t.Errorf("at %d Hz a lag of %d ms read %+v, %v; want %d frames ahead", rate, ms, pt, err, want)
			}
		}
	}
}
