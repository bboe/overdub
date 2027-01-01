package device

import (
	"context"
	"fmt"
	"log"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	setStreamVolume    = "3"
	adjustStreamVolume = "2"
	streamMusic        = "3"
	adjustMute         = "-100"
	adjustUnmute       = "100"
	serviceCaller      = "overdub"
)

var (
	dumpsysPath = "/system/bin/dumpsys"
	servicePath = "/system/bin/service"

	androidTimeout = time.Second
	androidPoll    = 2 * time.Second
	androidMisses  = 3

	androidCommand = func(ctx context.Context, argv []string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.WaitDelay = lipcWaitDelay
		return cmd.Output()
	}

	androidAudio sync.Mutex
)

func androidRun(argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), androidTimeout)
	defer cancel()
	out, err := androidCommand(ctx, argv)
	return string(out), err
}

func followAndroidVolume() {
	missed := 0
	for {
		missed = pollAndroidVolume(missed)
		time.Sleep(androidPoll)
	}
}

func pollAndroidVolume(missed int) int {
	androidAudio.Lock()
	defer androidAudio.Unlock()
	err := readAndroidVolume()
	if err == nil {
		return 0
	}
	missed++
	if missed >= androidMisses && MusicVolumes().OK {
		forgetVolume()
	}
	if missed == androidMisses {
		log.Printf("volume: %v, %d times in a row; retrying every %v, and saying so once",
			err, missed, androidPoll)
	}
	return missed
}

func readAndroidVolume() error {
	dump, err := androidRun(dumpsysPath, "audio")
	var level int
	var muted bool
	var output string
	if err == nil {
		level, muted, output, err = parseStream(dump, "MUSIC")
	}
	if err != nil {
		return err
	}
	volume.mu.Lock()
	defer volume.mu.Unlock()
	volume.level, volume.levelOK = level, true
	volume.muted, volume.muteOK = muted, true
	volume.output, volume.outputOK = output, true
	notifyLocked()
	return nil
}

var streamIndex = regexp.MustCompile(`\(([a-z0-9_]+)\): (\d+)`)

func parseStream(dump, stream string) (level int, muted bool, output string, err error) {
	_, section, ok := strings.Cut(dump, "- STREAM_"+stream+":\n")
	stream = strings.ToLower(stream)
	if !ok {
		return 0, false, "", fmt.Errorf("dumpsys audio names no %s stream", stream)
	}
	section, _, _ = strings.Cut(section, "\n- STREAM_")
	fields := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && fields[name] == "" {
			fields[name] = strings.TrimSpace(value)
		}
	}
	top, err := strconv.Atoi(fields["Max"])
	if err != nil || top <= 0 {
		return 0, false, "", fmt.Errorf("dumpsys audio gives the %s stream a maximum of %q", stream, fields["Max"])
	}
	muted, err = strconv.ParseBool(fields["Muted"])
	if err != nil {
		return 0, false, "", fmt.Errorf("dumpsys audio gives the %s stream a mute of %q", stream, fields["Muted"])
	}
	device, output := musicDevice(fields["Devices"])
	if device == "" {
		return 0, false, "", fmt.Errorf("dumpsys audio names no device for the %s stream", stream)
	}
	index, found := 0, false
	for _, m := range streamIndex.FindAllStringSubmatch(fields["Current"], -1) {
		if m[1] == device || m[1] == "default" && !found {
			index, _ = strconv.Atoi(m[2])
			found = true
		}
		if m[1] == device {
			break
		}
	}
	if !found {
		return 0, false, "", fmt.Errorf("dumpsys audio gives the %s stream no level on %q", stream, fields["Devices"])
	}
	return clampLevel(int(math.Round(float64(index) * 100 / float64(top)))), muted && index > 0, output, nil
}

func musicDevice(devices string) (device, output string) {
	names := strings.FieldsFunc(devices, func(r rune) bool { return r == ' ' || r == ',' || r == '|' })
	for _, name := range names {
		if strings.HasPrefix(name, "bt_a2dp") {
			return name, "BT##"
		}
	}
	for _, name := range names {
		if name == "headset" || name == "headphone" || name == "line" {
			return name, "AUX##"
		}
	}
	if len(names) == 0 {
		return "", ""
	}
	return names[0], "SPEAKER##"
}

func setAndroidVolume(step int) error {
	return callAudio(func() bool { return levelStep(volume.level) == step },
		fmt.Sprintf("step %d", step),
		setStreamVolume, "i32", streamMusic, "i32", strconv.Itoa(step))
}

func setAndroidMute(on bool) error {
	direction, what := adjustUnmute, "the unmute"
	if on {
		direction, what = adjustMute, "the mute"
	}
	return callAudio(func() bool { return volume.muted == on || volume.level == 0 },
		what, adjustStreamVolume, "i32", streamMusic, "i32", direction)
}

func callAudio(took func() bool, what, code string, args ...string) error {
	androidAudio.Lock()
	defer androidAudio.Unlock()
	argv := append([]string{servicePath, "call", "audio", code}, args...)
	argv = append(argv, "i32", "0", "s16", serviceCaller)
	if _, err := androidRun(argv...); err != nil {
		return fmt.Errorf("volume: %s was refused: %w", what, err)
	}
	if err := readAndroidVolume(); err != nil {
		return fmt.Errorf("volume: %s could not be read back: %w", what, err)
	}
	volume.mu.Lock()
	defer volume.mu.Unlock()
	if !took() {
		return fmt.Errorf("volume: %s did not take: the level is %d%%, muted %t", what,
			volume.level, volume.muted)
	}
	return nil
}

func androidBluetoothDevice() (string, bool) {
	dump, err := androidRun(dumpsysPath, "bluetooth_manager")
	if err != nil {
		return "", false
	}
	address, ok := parseA2DPAddress(dump)
	if !ok || address == "" {
		return "", ok
	}
	return btName(btSections(), address), true
}

func parseA2DPAddress(dump string) (string, bool) {
	_, profile, ok := strings.Cut(dump, "Profile: A2dpService\n")
	if !ok {
		return "", false
	}
	profile, _, _ = strings.Cut(profile, "\nProfile: ")
	for _, line := range strings.Split(profile, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "mCurrentDevice:")
		if !ok {
			continue
		}
		address := strings.ToLower(strings.TrimSpace(value))
		if address == "null" {
			return "", true
		}
		return address, btAddress.MatchString(address)
	}
	return "", false
}

func androidRegistered() (registered, ok bool) {
	dump, err := androidRun(dumpsysPath, "account")
	if err != nil {
		return false, false
	}
	return parseAccounts(dump)
}

func parseAccounts(dump string) (registered, ok bool) {
	for _, line := range strings.Split(dump, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Accounts:") {
			ok = true
		}
		if strings.HasPrefix(line, "Account {") && strings.HasSuffix(line, "type=com.amazon.account}") {
			return true, true
		}
	}
	return false, ok
}
