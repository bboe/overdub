package device

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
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
	argv, retry := settingsWatchArgv, volumeRetry
	defer func() { settingsWatchArgv, volumeRetry = argv, retry }()
	const actor = "echo 'I/HR-RouterActor( 3815): Incoming client event:namespace="
	settingsWatchArgv = []string{"sh", "-c", "echo '--------- beginning of main'\n" +
		actor + "Alexa.DoNotDisturb,name=DoNotDisturbChanged,'\n" +
		actor + "SpeechRecognizer,name=WakeWordConfirmationChanged,'\n" +
		actor + "SpeechRecognizer,name=Recognize,'\n" +
		actor + "SpeechRecognizer,name=SpeechConfirmationChanged,'\n" +
		actor + "Speaker,name=VolumeChanged,'\n" +
		actor + "Alerts,name=VolumeChanged,'\nsleep 60"}
	noted := make(chan struct{}, 10)
	go FollowAlexaSettings(func() { noted <- struct{}{} })
	for i := range 5 {
		select {
		case <-noted:
		case <-time.After(10 * time.Second):
			t.Fatalf("%d changes were noted, want 4 and the start, for a change made while nothing followed", i)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if len(noted) != 0 {
		t.Errorf("%d more were noted: a turn or the volume woke every reading", len(noted))
	}
}
