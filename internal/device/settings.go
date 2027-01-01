package device

import (
	"fmt"
	"slices"
	"time"
)

const (
	DoNotDisturb   = "DoNotDisturb"
	StartOfRequest = "StartOfRequest"
	EndOfRequest   = "EndOfRequest"
	AlertVolume    = "AlertVolume"
)

var settingsEvents = []string{
	"Alexa.DoNotDisturb.DoNotDisturbChanged",
	"Alexa.DoNotDisturb.ReportDoNotDisturb",
	"SpeechRecognizer.WakeWordConfirmationChanged",
	"SpeechRecognizer.WakeWordConfirmationReport",
	"SpeechRecognizer.SpeechConfirmationChanged",
	"SpeechRecognizer.SpeechConfirmationReport",
	"Alerts.VolumeChanged",
}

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

func IsAlexaSettingEvent(namespace, name string) bool {
	return slices.Contains(settingsEvents, namespace+"."+name)
}
