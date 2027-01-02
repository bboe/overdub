package device

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestAnAlexaSettingIsReadAndSetOverLIPC(t *testing.T) {
	defer func(c func(context.Context, []string) ([]byte, error)) { lipcCommand = c }(lipcCommand)
	var asked []string
	out, failed := "45\n", error(nil)
	lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
		asked = argv
		return []byte(out), failed
	}
	if got, ok := AlexaSetting(AlertVolume); got != 45 || !ok {
		t.Errorf("read %d, %v; want 45", got, ok)
	}
	if want := []string{lipcGetPath, "-i", "-q", "com.amazon.puffin", "AlertVolume"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	if err := SetAlexaSetting(nil, DoNotDisturb, 1); err != nil {
		t.Error(err)
	}
	if want := []string{lipcSetPath, "-i", "-q", "com.amazon.puffin", "DoNotDisturb", "1"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	failed = errors.New("killed")
	if _, ok := AlexaSetting(DoNotDisturb); ok {
		t.Error("no answer read as off")
	}
	if SetAlexaSetting(nil, DoNotDisturb, 1) == nil {
		t.Error("a refused set read as made")
	}
}

func TestEachWholeNumberSettingHasItsOwnProperty(t *testing.T) {
	defer func(c func(context.Context, []string) ([]byte, error)) { lipcCommand = c }(lipcCommand)
	var asked []string
	lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
		asked = argv
		return []byte("1\n"), nil
	}
	for setting, property := range map[string]string{
		DoNotDisturb:   "DoNotDisturb",
		StartOfRequest: "StartOfRequest",
		EndOfRequest:   "EndOfRequest",
		AlertVolume:    "AlertVolume",
		AscendingAlarm: "AscendingAlarm",
	} {
		AlexaSetting(setting)
		if want := []string{lipcGetPath, "-i", "-q", "com.amazon.puffin", property}; !slices.Equal(asked, want) {
			t.Errorf("asked %v, want %v", asked, want)
		}
	}
}

func TestTheGuardSoundIsReadAndSetAsAWord(t *testing.T) {
	defer func(c func(context.Context, []string) ([]byte, error)) { lipcCommand = c }(lipcCommand)
	var asked []string
	out := ""
	lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
		asked = argv
		return []byte(out), nil
	}
	for _, c := range []struct {
		out  string
		want int
		ok   bool
	}{{"NONE\n", 0, true}, {"TONE\n", 1, true}, {"CHIME\n", 0, false}, {"", 0, false}} {
		out = c.out
		if got, ok := AlexaSetting(GuardSound); ok != c.ok || ok && got != c.want {
			t.Errorf("%q read as %d, %v; want %d, %v", c.out, got, ok, c.want, c.ok)
		}
	}
	if want := []string{lipcGetPath, "-s", "-q", "com.amazon.puffin", "AcousticSetting"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	for value, word := range []string{"NONE", "TONE"} {
		if err := SetAlexaSetting(nil, GuardSound, value); err != nil {
			t.Error(err)
		}
		if want := []string{lipcSetPath, "-s", "-q", "com.amazon.puffin", "AcousticSetting", word}; !slices.Equal(asked, want) {
			t.Errorf("asked %v, want %v", asked, want)
		}
	}
}

func TestOnlyTheSettingsEventsAreNoted(t *testing.T) {
	for _, c := range []struct {
		namespace, name string
		want            bool
	}{
		{"Alexa.DoNotDisturb", "DoNotDisturbChanged", true},
		{"SpeechRecognizer", "WakeWordConfirmationChanged", true},
		{"SpeechRecognizer", "SpeechConfirmationChanged", true},
		{"Alexa.DoNotDisturb", "ReportDoNotDisturb", true},
		{"SpeechRecognizer", "WakeWordConfirmationReport", true},
		{"SpeechRecognizer", "SpeechConfirmationReport", true},
		{"Alexa.EventDetectionSensor.CloudVerification", "AcousticConfirmationChanged", true},
		{"Alexa.EventDetectionSensor.CloudVerification", "AcousticConfirmationReport", true},
		{"Alerts", "VolumeChanged", true},
		{"Alerts", "AlarmVolumeRampChanged", true},
		{"Alerts", "AlarmVolumeRampReport", true},
		{"SpeechRecognizer", "Recognize", false},
		{"Notifications", "VolumeChanged", true},
		{"Settings", "SettingsUpdated", true},
		{"Speaker", "VolumeChanged", false},
	} {
		if got := IsAlexaSettingEvent(c.namespace, c.name); got != c.want {
			t.Errorf("%s.%s read as a setting: %v, want %v", c.namespace, c.name, got, c.want)
		}
	}
}
