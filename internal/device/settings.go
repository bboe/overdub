package device

import (
	"context"
	"fmt"
	"slices"
	"time"
)

const (
	DoNotDisturb   = "DoNotDisturb"
	StartOfRequest = "StartOfRequest"
	EndOfRequest   = "EndOfRequest"
	GuardSound     = "AcousticSetting"
	AlertVolume    = "AlertVolume"
)

var guardSounds = []string{"NONE", "TONE"}

var settingsEvents = []string{
	"Alexa.DoNotDisturb.DoNotDisturbChanged",
	"Alexa.DoNotDisturb.ReportDoNotDisturb",
	"SpeechRecognizer.WakeWordConfirmationChanged",
	"SpeechRecognizer.WakeWordConfirmationReport",
	"SpeechRecognizer.SpeechConfirmationChanged",
	"SpeechRecognizer.SpeechConfirmationReport",
	"Alexa.EventDetectionSensor.CloudVerification.AcousticConfirmationChanged",
	"Alexa.EventDetectionSensor.CloudVerification.AcousticConfirmationReport",
	"Alerts.VolumeChanged",
}

func AlexaSettingReadBudget() time.Duration { return lipcTimeout + lipcWaitDelay }

func AlexaSetting(property string) (int, bool) {
	if property == GuardSound {
		sound, err := lipcGetString(puffin, property)
		value := slices.Index(guardSounds, sound)
		return value, err == nil && value >= 0
	}
	value, err := lipcGet(puffin, property)
	return value, err == nil
}

func SetAlexaSetting(property string, value int) error {
	var err error
	if property == GuardSound {
		err = lipcSetString(context.Background(), puffin, property, guardSounds[value], lipcTimeout)
	} else {
		err = lipcSet(puffin, property, value)
	}
	if err != nil {
		return fmt.Errorf("alexa: %s was not set to %d: %w", property, value, err)
	}
	return nil
}

func IsAlexaSettingEvent(namespace, name string) bool {
	return slices.Contains(settingsEvents, namespace+"."+name)
}
