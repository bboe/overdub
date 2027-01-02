package device

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestTheBoardIsTheDeviceNameBeforeItsSuffix(t *testing.T) {
	was := readProp
	defer func() { readProp = was }()
	for device, want := range map[string]string{
		"biscuit_puffin": "biscuit", "donut_puffin": "donut", "biscuit": "biscuit", "": "",
	} {
		readProp = func(string) (string, error) { return device, nil }
		if got := Board(); got != want {
			t.Errorf("ro.product.device %q gave board %q, want %q", device, got, want)
		}
	}
}

func TestEveryModelNameCarriesNoDot(t *testing.T) {
	for _, board := range []string{"biscuit", "cupcake", "donut", "octave", "radar", "unknown", ""} {
		if name := ModelName(board); strings.Contains(name, ".") {
			t.Errorf("%q names %q; Home Assistant splits project_name on the dot and takes"+
				" [1] as the model, so a dot truncates it on the device page", board, name)
		}
	}
	for board, want := range map[string]string{
		"biscuit": "Echo Dot (2nd Generation)",
		"cupcake": "Echo Input",
		"donut":   "Echo Dot (3rd Generation)",
		"octave":  "Echo Studio (1st Generation)",
		"radar":   "Echo (2nd Generation)",
	} {
		if got := ModelName(board); got != want {
			t.Errorf("%s is named %q, want %q", board, got, want)
		}
	}
}

func TestOnlyADisabledVerityModeLeavesTheSystemUnsealed(t *testing.T) {
	was := readProp
	defer func() { readProp = was }()
	for mode, want := range map[string]bool{"enforcing": true, "eio": true, "disabled": false} {
		readProp = func(name string) (string, error) {
			if name != "ro.boot.veritymode" {
				t.Errorf("read %q", name)
			}
			return mode, nil
		}
		if got, err := SystemSealed(); got != want || err != nil {
			t.Errorf("verity mode %q sealed the system: %v, %v, want %v", mode, got, err, want)
		}
	}
	readProp = func(string) (string, error) { return "", errors.New("signal: killed") }
	if _, err := SystemSealed(); err == nil {
		t.Error("a verity mode nobody could read passed for an unlocked Echo")
	}
	readProp = func(string) (string, error) { return "", nil }
	if _, err := SystemSealed(); err == nil {
		t.Error("an empty verity mode passed for an answer")
	}
}

func verityMode(t *testing.T, mode string) {
	was := readProp
	t.Cleanup(func() { readProp = was })
	readProp = func(string) (string, error) { return mode, nil }
}

func TestASealedOrUnreadableSystemIsNeitherRebootedNorWritten(t *testing.T) {
	fakeKeyDir(t)
	if err := os.MkdirAll(adbKeyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(adbKeyFile, []byte("the only key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wasSet, wasRemount := setProp, remount
	defer func() { setProp, remount = wasSet, wasRemount }()
	setProp = func(key, value string) error {
		t.Errorf("set %s to %s", key, value)
		return nil
	}
	remount = func(how string) error {
		t.Errorf("remounted / %s", how)
		return nil
	}
	for name, read := range map[string]func(string) (string, error){
		"sealed":     func(string) (string, error) { return "enforcing", nil },
		"unreadable": func(string) (string, error) { return "", errors.New("signal: killed") },
	} {
		readProp = read
		if Reboot() == nil {
			t.Errorf("%s: a reboot that ends root was not refused", name)
		}
		if Trust([]string{t.TempDir() + "/ca"}, []byte("pem")) == nil {
			t.Errorf("%s: a write to the system was not refused", name)
		}
		if _, err := SetADBKeys(ADBKeysClear); err == nil {
			t.Errorf("%s: a change to the adb keys was not refused", name)
		}
		if b, _ := os.ReadFile(adbKeyFile); string(b) != "the only key\n" {
			t.Errorf("%s: the adb keys now hold %q", name, b)
		}
	}
}

func TestOnlyTheEchoStudioTakes48kHzAloneAndLogsFocus(t *testing.T) {
	for board := range models {
		if got, want := HidesResamplingDelay(board), board == "octave"; got != want {
			t.Errorf("HidesResamplingDelay(%q) = %v, want %v", board, got, want)
		}
		if got, want := LogsAudioFocus(board), board == "octave"; got != want {
			t.Errorf("LogsAudioFocus(%q) = %v, want %v", board, got, want)
		}
		if got, want := LosesBluetoothVolume(board), board == "octave"; got != want {
			t.Errorf("LosesBluetoothVolume(%q) = %v, want %v", board, got, want)
		}
	}
}

func TestTheOutputLagFollowsTheModelTheRateAndTheOutput(t *testing.T) {
	type output struct {
		rate int
		jack bool
	}
	want := map[string]map[output]int{
		"biscuit": {{44100, false}: 17, {44100, true}: -3, {48000, true}: -20},
		"donut":   {{44100, false}: 17, {44100, true}: -3, {48000, true}: -20},
		"octave":  {{44100, false}: -70, {44100, true}: -70, {48000, false}: -70, {48000, true}: -70},
		"radar":   {{44100, false}: 43, {44100, true}: -3, {48000, false}: 26, {48000, true}: -20},
	}
	for board := range models {
		for _, rate := range []int{44100, 48000} {
			for _, jack := range []bool{false, true} {
				if got := OutputLagMS(board, rate, jack); got != want[board][output{rate, jack}] {
					t.Errorf("OutputLagMS(%q, %d, %v) = %d, want %d", board, rate, jack, got, want[board][output{rate, jack}])
				}
			}
		}
	}
}

func TestTheJackIsReadFromTheRoute(t *testing.T) {
	resetVolume(t)
	if JackRouted() {
		t.Error("a route nobody has read is the jack")
	}
	for output, want := range map[string]bool{"SPEAKER##": false, "AUX##": true, "BT##": false} {
		volumeEvent(`OutputDeviceChanged "` + output + `"`)
		if got := JackRouted(); got != want {
			t.Errorf("on %s JackRouted() = %v, want %v", output, got, want)
		}
		forgetVolume()
		if got := JackRouted(); got != want {
			t.Errorf("on %s JackRouted() = %v once the route is forgotten, want %v: a stream"+
				" would jump out and back each time the follower restarts", output, got, want)
		}
	}
}

func TestOnlyTheEchoInputHasNoSpeakerAndOnlyTheEchoStudioHasAnInputJack(t *testing.T) {
	for board := range models {
		if got, want := HasSpeaker(board), board != "cupcake"; got != want {
			t.Errorf("HasSpeaker(%q) = %v, want %v", board, got, want)
		}
		if got, want := JackPlays(board), board != "octave"; got != want {
			t.Errorf("JackPlays(%q) = %v, want %v", board, got, want)
		}
	}
}
