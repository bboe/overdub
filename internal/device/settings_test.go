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
	if err := SetAlexaSetting(DoNotDisturb, 1); err != nil {
		t.Error(err)
	}
	if want := []string{lipcSetPath, "-i", "-q", "com.amazon.puffin", "DoNotDisturb", "1"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	failed = errors.New("killed")
	if _, ok := AlexaSetting(DoNotDisturb); ok {
		t.Error("no answer read as off")
	}
	if SetAlexaSetting(DoNotDisturb, 1) == nil {
		t.Error("a refused set read as made")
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
		{"Alerts", "VolumeChanged", true},
		{"SpeechRecognizer", "Recognize", false},
		{"Speaker", "VolumeChanged", false},
	} {
		if got := IsAlexaSettingEvent(c.namespace, c.name); got != c.want {
			t.Errorf("%s.%s read as a setting: %v, want %v", c.namespace, c.name, got, c.want)
		}
	}
}
