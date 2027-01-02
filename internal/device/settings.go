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
	AscendingAlarm = "AscendingAlarm"
)

var tones = []string{"NONE", "TONE"}

type Direct func(namespace, name string, payload any) error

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
	"Notifications.VolumeChanged",
	"Alerts.AlarmVolumeRampChanged",
	"Alerts.AlarmVolumeRampReport",
	"Settings.SettingsUpdated",
}

func AlexaSettingReadBudget() time.Duration { return max(lipcTimeout, androidTimeout) + lipcWaitDelay }

func AlexaSetting(property string) (int, bool) {
	if IsAndroid() {
		return androidSetting(property)
	}
	if property == GuardSound {
		sound, err := lipcGetString(puffin, property)
		value := slices.Index(tones, sound)
		return value, err == nil && value >= 0
	}
	value, err := lipcGet(puffin, property)
	return value, err == nil
}

func SetAlexaSetting(direct Direct, property string, value int) error {
	var err error
	if IsAndroid() {
		err = setAndroidSetting(direct, property, value)
	} else if property == GuardSound {
		err = lipcSetString(context.Background(), puffin, property, tones[value], lipcTimeout)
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
