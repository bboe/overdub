package device

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func settingsOnAndroid(t *testing.T, run func(argv []string) (string, error)) (save func(name, value string)) {
	t.Helper()
	app, command, db, poll, settle := appProcessPath, androidCommand, confirmationDBPath, equalizerPoll, androidSettle
	secure, system := secureSettingsPath, systemSettingsPath
	t.Cleanup(func() {
		appProcessPath, androidCommand, confirmationDBPath = app, command, db
		equalizerPoll, androidSettle = poll, settle
		secureSettingsPath, systemSettingsPath = secure, system
	})
	appProcessPath = filepath.Join(t.TempDir(), "app_process")
	if err := os.WriteFile(appProcessPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	secureSettingsPath = filepath.Join(t.TempDir(), "settings_secure.xml")
	systemSettingsPath = filepath.Join(t.TempDir(), "settings_system.xml")
	confirmationDBPath = filepath.Join(t.TempDir(), "deviceSettingsDatabase.db")
	equalizerPoll, androidSettle = time.Millisecond, 20*time.Millisecond
	androidCommand = func(_ context.Context, argv []string) ([]byte, error) {
		out, err := run(argv)
		return []byte(out), err
	}
	return func(name, value string) {
		t.Helper()
		saveSettings(t, secureSettingsPath, name, value)
	}
}

func saveSettings(t *testing.T, path, name, value string) {
	t.Helper()
	text := "<settings version=\"131\">\n  <setting id=\"1\" name=\"other\" value=\"true\" package=\"a\" />\n"
	if name != "" {
		text += "  <setting id=\"2\" name=\"" + name + "\" value=\"" + value + "\" package=\"amazon.speech.sim\" />\n"
	}
	if err := os.WriteFile(path, []byte(text+"</settings>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func saveConfirmations(t *testing.T, fixture string) {
	t.Helper()
	db, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(confirmationDBPath, db, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheGuardSoundOnAndroidIsASecureSetting(t *testing.T) {
	var sent []string
	var save func(name, value string)
	tone := ""
	save = settingsOnAndroid(t, func(argv []string) (string, error) {
		sent = argv
		save(guardSoundKey, tone)
		return "", nil
	})
	if _, ok := AlexaSetting(GuardSound); ok {
		t.Error("a missing file read as off")
	}
	save("", "")
	if got, ok := AlexaSetting(GuardSound); got != 0 || !ok {
		t.Errorf("never set, it read %d, %v; want off", got, ok)
	}
	for value, word := range tones {
		tone = word
		if err := SetAlexaSetting(nil, GuardSound, value); err != nil {
			t.Error(err)
		}
		want := []string{amPath, "broadcast", "-n", updateSettingsReceiver, "-a", "com.amazon.speech.System_UpdateSettings",
			"--es", "payload", `{"settings":[{"key":"Alexa.EventDetectionSensor.CloudVerification.acousticConfirmation","value":"` + word + `"}]}`}
		if !slices.Equal(sent, want) {
			t.Errorf("sent %q, want %q", sent, want)
		}
	}
	if SetAlexaSetting(nil, GuardSound, 0) == nil {
		t.Error("a change that never landed read as made")
	}
	save(guardSoundKey, "CHIME")
	if _, ok := AlexaSetting(GuardSound); ok {
		t.Error("an unknown sound read as off")
	}
	if err := os.WriteFile(secureSettingsPath, []byte("<settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := AlexaSetting(GuardSound); ok {
		t.Error("a file cut short read as off")
	}
}

func TestTheGradualAlarmOnAndroidIsASystemSetting(t *testing.T) {
	var sent []string
	saved := ""
	settingsOnAndroid(t, func(argv []string) (string, error) {
		sent = argv
		saveSettings(t, systemSettingsPath, "com.amazon.alexa.ascendingAlarmVolumeEnabled", saved)
		return "", nil
	})
	if _, ok := AlexaSetting(AscendingAlarm); ok {
		t.Error("a missing file read as off")
	}
	saveSettings(t, systemSettingsPath, "", "")
	if got, ok := AlexaSetting(AscendingAlarm); got != 0 || !ok {
		t.Errorf("never set, it read %d, %v; want off", got, ok)
	}
	for _, c := range []struct {
		value       int
		saved, word string
	}{{1, "1", "enabled"}, {0, "0", "disabled"}} {
		saved = c.saved
		if err := SetAlexaSetting(nil, AscendingAlarm, c.value); err != nil {
			t.Error(err)
		}
		want := []string{amPath, "broadcast", "-n", updateSettingsReceiver, "-a", "com.amazon.speech.System_UpdateSettings",
			"--es", "payload", `{"settings":[{"key":"com.amazon.alexa.ascendingAlarmVolume","value":"` + c.word + `"}]}`}
		if !slices.Equal(sent, want) {
			t.Errorf("sent %q, want %q", sent, want)
		}
	}
	if SetAlexaSetting(nil, AscendingAlarm, 1) == nil {
		t.Error("a change that never landed read as made")
	}
}

func TestARequestSoundGoesThroughAlexasOwnSession(t *testing.T) {
	var ran [][]string
	var save func(name, value string)
	save = settingsOnAndroid(t, func(argv []string) (string, error) {
		ran = append(ran, argv)
		save(argv[4], argv[5])
		return "", nil
	})
	save("", "")
	if _, ok := AlexaSetting(StartOfRequest); ok {
		t.Error("a missing database read as off")
	}
	saveConfirmations(t, "settings-end.db")
	for property, want := range map[string]int{StartOfRequest: 0, EndOfRequest: 1} {
		if got, ok := AlexaSetting(property); got != want || !ok {
			t.Errorf("%s read %d, %v; want %d", property, got, ok, want)
		}
	}
	save("com.amazon.alexa.earcon.wakewordConfirmation", "true")
	if got, ok := AlexaSetting(StartOfRequest); got != 1 || !ok {
		t.Errorf("with only the second copy on, which plays, it read %d, %v", got, ok)
	}
	var told string
	lands := "settings-start.db"
	direct := func(namespace, name string, payload any) error {
		told = fmt.Sprint(namespace, ".", name, " ", payload)
		saveConfirmations(t, lands)
		return nil
	}
	if err := SetAlexaSetting(direct, StartOfRequest, 1); err != nil {
		t.Error(err)
	}
	if want := "SpeechRecognizer.SetWakeWordConfirmation map[wakeWordConfirmation:TONE]"; told != want {
		t.Errorf("Alexa was told %q, want %q", told, want)
	}
	quiet := []string{shellPath, settingsPath, "put", "secure", "com.amazon.alexa.earcon.wakewordConfirmation", "false"}
	if len(ran) != 1 || !slices.Equal(ran[0], quiet) {
		t.Errorf("ran %q, want only %q", ran, quiet)
	}
	saveConfirmations(t, "settings-start.db")
	save("com.amazon.alexa.earcon.wakewordConfirmation", "true")
	lands = "settings-end.db"
	if err := SetAlexaSetting(direct, StartOfRequest, 0); err != nil {
		t.Error(err)
	}
	lands = "settings-start.db"
	ran = nil
	if err := SetAlexaSetting(direct, EndOfRequest, 0); err != nil {
		t.Error(err)
	}
	if want := "SpeechRecognizer.SetSpeechConfirmation map[speechConfirmation:NONE]"; told != want {
		t.Errorf("Alexa was told %q, want %q", told, want)
	}
	if len(ran) != 0 {
		t.Errorf("the second copy was off already, and it ran %q", ran)
	}
	save("com.amazon.alexa.earcon.speechConfirmation", "true")
	if got, ok := AlexaSetting(EndOfRequest); got != 1 || !ok {
		t.Errorf("with only the second copy of the end sound on, it read %d, %v", got, ok)
	}
	for _, failing := range []Direct{
		func(string, string, any) error { return errors.New("no relay") },
		func(string, string, any) error { return nil },
	} {
		if SetAlexaSetting(failing, EndOfRequest, 1) == nil {
			t.Error("the second copy read as the change Alexa never made")
		}
		if len(ran) != 0 {
			t.Errorf("a change that failed turned the sound off: ran %q", ran)
		}
	}
	save("", "")
	if SetAlexaSetting(direct, EndOfRequest, 1) == nil {
		t.Error("a change that never landed read as made")
	}
	if SetAlexaSetting(func(string, string, any) error { return errors.New("no relay") }, EndOfRequest, 0) == nil {
		t.Error("a change Alexa was never told of read as made")
	}
	if err := os.WriteFile(secureSettingsPath, []byte("<settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	told = ""
	if SetAlexaSetting(direct, EndOfRequest, 0) == nil || told != "" {
		t.Error("the second copy could not be read, and the change read as made")
	}
}

func TestAnAndroidEchoLeavesDoNotDisturbAlone(t *testing.T) {
	settingsOnAndroid(t, func(argv []string) (string, error) {
		t.Errorf("ran %q", argv)
		return "", nil
	})
	if _, ok := AlexaSetting(DoNotDisturb); ok {
		t.Error("do not disturb was read")
	}
	if SetAlexaSetting(nil, DoNotDisturb, 1) == nil {
		t.Error("do not disturb was set, which Amazon takes back")
	}
}

func TestTheAlarmVolumeIsTheAlarmStream(t *testing.T) {
	step, saved, told := 18, 6, ""
	settingsOnAndroid(t, func(argv []string) (string, error) {
		if argv[0] != dumpsysPath {
			t.Errorf("ran %q, which her saved level undoes when an alarm stops", argv)
		}
		return strings.Replace(androidDump("false", "headset"), "(headset): 11", fmt.Sprintf("(headset): %d", step), 1), nil
	})
	direct := func(namespace, name string, payload any) error {
		asked := payload.(map[string]any)
		told = fmt.Sprint(namespace, ".", name, " ", asked["adjustmentType"])
		if next := int(math.Round(float64(asked["volume"].(int)) * 30 / 100)); next != step {
			step, saved = next, next
		}
		return nil
	}
	if got, ok := AlexaSetting(AlertVolume); got != 60 || !ok {
		t.Errorf("read %d, %v; want 60", got, ok)
	}
	for _, inUse := range []int{18, 1, 30} {
		step, saved = inUse, 6
		if err := SetAlexaSetting(direct, AlertVolume, stepLevel(inUse)); err != nil {
			t.Error(err)
		}
		if step != inUse || saved != inUse {
			t.Errorf("step %d was in use and asked for: it is at %d, and the next alarm puts it at %d", inUse, step, saved)
		}
	}
	for value, want := range map[int]int{50: 15, 52: 16, 1: 1, 100: 30} {
		if err := SetAlexaSetting(direct, AlertVolume, value); err != nil {
			t.Error(err)
		}
		if step != want || told != "Notifications.SetVolume absolute" {
			t.Errorf("%d%% sent %q for step %d, want step %d", value, told, step, want)
		}
	}
	if SetAlexaSetting(func(string, string, any) error { return errors.New("no relay") }, AlertVolume, 50) == nil {
		t.Error("a change Alexa was never told of read as made")
	}
	step = 18
	if SetAlexaSetting(func(string, string, any) error { return nil }, AlertVolume, 50) == nil {
		t.Error("a change that never landed read as made")
	}
}
