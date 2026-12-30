package device

import (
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
	for _, board := range []string{"biscuit", "cupcake", "donut", "radar", "unknown", ""} {
		if name := ModelName(board); strings.Contains(name, ".") {
			t.Errorf("%q names %q; Home Assistant splits project_name on the dot and takes"+
				" [1] as the model, so a dot truncates it on the device page", board, name)
		}
	}
	for board, want := range map[string]string{
		"biscuit": "Echo Dot (2nd Generation)",
		"cupcake": "Echo Input",
		"donut":   "Echo Dot (3rd Generation)",
		"radar":   "Echo (2nd Generation)",
	} {
		if got := ModelName(board); got != want {
			t.Errorf("%s is named %q, want %q", board, got, want)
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

func TestOnlyTheEchoInputHasNoSpeaker(t *testing.T) {
	for board := range models {
		if got, want := HasSpeaker(board), board != "cupcake"; got != want {
			t.Errorf("HasSpeaker(%q) = %v, want %v", board, got, want)
		}
	}
}
