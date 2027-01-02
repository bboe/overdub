package device

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	updateSettingsReceiver = "amazon.speech.sim/com.amazon.headless.controller.devicesettings.SystemUpdateSettingsDirectiveReceiver"
	guardSoundKey          = "Alexa.EventDetectionSensor.CloudVerification.acousticConfirmation"
	ascendingAlarmKey      = "com.amazon.alexa.ascendingAlarmVolume"
	ascendingAlarmSavedKey = "com.amazon.alexa.ascendingAlarmVolumeEnabled"
	confirmationTable      = "deviceSettings"
)

var (
	amPath             = "/system/bin/am"
	shellPath          = "/system/bin/sh"
	settingsPath       = "/system/bin/settings"
	appTimeout         = 5 * time.Second
	androidSettle      = 4 * time.Second
	secureSettingsPath = "/data/system/users/0/settings_secure.xml"
	systemSettingsPath = "/data/system/users/0/settings_system.xml"
	confirmationDBPath = "/data/data/amazon.speech.sim/databases/deviceSettingsDatabase.db"
)

type confirmation struct {
	key, directive, field, secondKey string
}

var confirmations = map[string]confirmation{
	StartOfRequest: {"SpeechRecognizer::wakeWordConfirmation", "SetWakeWordConfirmation", "wakeWordConfirmation",
		"com.amazon.alexa.earcon.wakewordConfirmation"},
	EndOfRequest: {"SpeechRecognizer::speechConfirmation", "SetSpeechConfirmation", "speechConfirmation",
		"com.amazon.alexa.earcon.speechConfirmation"},
}

func androidSetting(property string) (int, bool) {
	switch property {
	case AlertVolume:
		dump, err := androidRun(dumpsysPath, "audio")
		if err != nil {
			return 0, false
		}
		level, _, _, err := parseStream(dump, "ALARM")
		return level, err == nil
	case GuardSound:
		sound, ok := secureSetting(guardSoundKey)
		if sound == "" {
			return 0, ok
		}
		value := slices.Index(tones, sound)
		return value, value >= 0
	case AscendingAlarm:
		saved, ok := savedSetting(systemSettingsPath, ascendingAlarmSavedKey)
		if saved == "1" {
			return 1, ok
		}
		return 0, ok
	case StartOfRequest, EndOfRequest:
		c := confirmations[property]
		second, ok := secureSetting(c.secondKey)
		if !ok || second == "true" {
			return 1, ok
		}
		return savedConfirmation(c.key)
	}
	return 0, false
}

func secureSetting(key string) (value string, ok bool) { return savedSetting(secureSettingsPath, key) }

func savedSetting(path, key string) (value string, ok bool) {
	saved, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(saved), "</settings>") {
		return "", false
	}
	_, rest, _ := strings.Cut(string(saved), ` name="`+key+`" value="`)
	value, _, _ = strings.Cut(rest, `"`)
	return value, true
}

func savedConfirmation(key string) (int, bool) {
	db, err := readSettled(confirmationDBPath)
	if err != nil {
		return 0, false
	}
	raw, _, err := sqliteLookup(db, confirmationTable, key)
	var tone string
	if err != nil || json.Unmarshal(raw, &tone) != nil {
		return 0, false
	}
	value := slices.Index(tones, tone)
	return value, value >= 0
}

func setAndroidSetting(direct Direct, property string, value int) error {
	var err error
	switch property {
	case AlertVolume:
		step := max(levelStep(value), 1)
		value = stepLevel(step)
		if now, ok := androidSetting(AlertVolume); ok && now == value {
			beside := step - 1
			if step == 1 {
				beside = 2
			}
			if err := setAndroidAlarm(direct, stepLevel(beside)); err != nil {
				return err
			}
		}
		return setAndroidAlarm(direct, value)
	case GuardSound:
		err = updateSetting(guardSoundKey, tones[value])
	case AscendingAlarm:
		err = updateSetting(ascendingAlarmKey, []string{"disabled", "enabled"}[value])
	case StartOfRequest, EndOfRequest:
		err = setConfirmation(direct, confirmations[property], value)
	default:
		err = errors.New("this Echo does not keep it")
	}
	if err != nil {
		return err
	}
	return landed(func() (int, bool) { return androidSetting(property) }, value)
}

func landed(read func() (int, bool), value int) error {
	if !reaches(androidSettle, func() bool { now, ok := read(); return ok && now == value }) {
		return errors.New("Alexa did not apply it")
	}
	return nil
}

func setAndroidAlarm(direct Direct, level int) error {
	if err := direct("Notifications", "SetVolume", map[string]any{"adjustmentType": "absolute", "volume": level}); err != nil {
		return err
	}
	return landed(func() (int, bool) { return androidSetting(AlertVolume) }, level)
}

func updateSetting(key, value string) error {
	payload, err := json.Marshal(map[string]any{"settings": []map[string]string{{"key": key, "value": value}}})
	if err != nil {
		return err
	}
	return runApp(amPath, "broadcast", "-n", updateSettingsReceiver,
		"-a", "com.amazon.speech.System_UpdateSettings", "--es", "payload", string(payload))
}

func setConfirmation(direct Direct, c confirmation, value int) error {
	second, ok := secureSetting(c.secondKey)
	if !ok {
		return errors.New("Android's secure settings cannot be read")
	}
	if err := direct("SpeechRecognizer", c.directive, map[string]string{c.field: tones[value]}); err != nil {
		return err
	}
	if err := landed(func() (int, bool) { return savedConfirmation(c.key) }, value); err != nil || second != "true" {
		return err
	}
	return runApp(shellPath, settingsPath, "put", "secure", c.secondKey, "false")
}

func runApp(argv ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), appTimeout)
	defer cancel()
	_, err := androidCommand(ctx, argv)
	return err
}
