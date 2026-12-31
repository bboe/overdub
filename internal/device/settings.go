package device

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	DoNotDisturb   = "DoNotDisturb"
	StartOfRequest = "StartOfRequest"
	EndOfRequest   = "EndOfRequest"
	AlertVolume    = "AlertVolume"
)

var (
	settingsWatchArgv = []string{"/system/bin/logcat", "-T", "1", "-v", "brief", "-s", "HR-RouterActor:I"}

	settingsEvents = []string{
		"name=DoNotDisturb",
		"name=WakeWordConfirmation",
		"name=SpeechConfirmation",
		"namespace=Alerts,name=VolumeChanged",
	}
)

func AlexaSettingReadBudget() time.Duration { return lipcTimeout + lipcWaitDelay }

func AlexaSetting(property string) (int, bool) {
	value, err := lipcGet(puffin, property)
	return value, err == nil
}

func SetAlexaSetting(property string, value int) error {
	if err := lipcSet(puffin, property, value); err != nil {
		return fmt.Errorf("alexa: %s was not set to %d: %w", property, value, err)
	}
	return nil
}

func FollowAlexaSettings(changed func()) {
	keepFollowing("alexa settings", settingsWatchArgv, func(line string) bool {
		return slices.ContainsFunc(settingsEvents, func(event string) bool { return strings.Contains(line, event) })
	}, changed)
}
