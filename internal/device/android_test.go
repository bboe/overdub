package device

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const androidAudioDump = `Stream volumes (device: index)
- STREAM_ALARM:
   Muted: false
   Min: 0
   Max: 30
   Current: 4 (headset): 11, 40000000 (default): 12
   Devices: headset
- STREAM_MUSIC:
   Muted: MUTED
   Min: 0
   Max: 30
   Current: 2 (speaker): 18, 4 (headset): 9, 80 (bt_a2dp): 30, 40000000 (default): 6
   Devices: DEVICES
- STREAM_TTS:
   Muted: false
   Min: 0
   Max: 30
   Current: 2 (speaker): 9
   Devices: speaker
`

func androidDump(muted, devices string) string {
	return strings.NewReplacer("MUTED", muted, "DEVICES", devices).Replace(androidAudioDump)
}

func TestTheMusicStreamIsReadOnTheDeviceItPlaysOn(t *testing.T) {
	for _, tt := range []struct {
		muted, devices string
		level          int
		wantMuted      bool
		output         string
	}{
		{"false", "headset", 30, false, "AUX##"},
		{"true", "headset", 30, true, "AUX##"},
		{"false", "speaker", 60, false, "SPEAKER##"},
		{"false", "bt_a2dp", 100, false, "BT##"},
		{"false", "speaker bt_a2dp", 100, false, "BT##"},
		{"false", "headphone", 20, false, "AUX##"},
	} {
		level, muted, output, err := parseStream(androidDump(tt.muted, tt.devices), "MUSIC")
		if err != nil || level != tt.level || muted != tt.wantMuted || output != tt.output {
			t.Errorf("muted %s on %s: %d, %v, %q, %v; want %d, %v, %q", tt.muted, tt.devices,
				level, muted, output, err, tt.level, tt.wantMuted, tt.output)
		}
	}
}

func TestLevelZeroIsNotAMute(t *testing.T) {
	dump := strings.Replace(androidDump("true", "headset"), "(headset): 9", "(headset): 0", 1)
	level, muted, _, err := parseStream(dump, "MUSIC")
	if err != nil || level != 0 || muted {
		t.Errorf("level 0 reads %d, muted %v, %v; Android calls it muted, and an unmute"+
			" there lifts nothing", level, muted, err)
	}
}

func TestADumpWithoutAMusicLevelIsAnError(t *testing.T) {
	for name, dump := range map[string]string{
		"empty":      "",
		"no music":   "- STREAM_ALARM:\n   Muted: false\n",
		"no maximum": strings.Replace(androidDump("false", "headset"), "Max: 30", "", 2),
		"no mute":    androidDump("", "headset"),
		"no device":  androidDump("false", ""),
		"no levels":  strings.ReplaceAll(androidDump("false", "headset"), "Current:", "Was:"),
	} {
		if _, _, _, err := parseStream(dump, "MUSIC"); err == nil {
			t.Errorf("%s: read as a level", name)
		}
	}
}

func fakeAndroid(t *testing.T, answer func(argv []string) (string, error)) *lipcCalls {
	t.Helper()
	resetVolume(t)
	calls := &lipcCalls{}
	wasPath, wasCommand := appProcessPath, androidCommand
	t.Cleanup(func() { appProcessPath, androidCommand = wasPath, wasCommand })
	appProcessPath = filepath.Join(t.TempDir(), "app_process")
	if err := os.WriteFile(appProcessPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	androidCommand = func(_ context.Context, argv []string) ([]byte, error) {
		calls.record(argv)
		out, err := answer(argv)
		return []byte(out), err
	}
	return calls
}

func TestAnAndroidVolumeIsSetAndReadBack(t *testing.T) {
	calls := fakeAndroid(t, func([]string) (string, error) {
		return androidDump("false", "headset"), nil
	})
	if err := SetMusicVolume(9); err != nil {
		t.Errorf("a set that took returned %v", err)
	}
	want := "/system/bin/service call audio 3 i32 3 i32 9 i32 0 s16 overdub\n" +
		"/system/bin/dumpsys audio"
	if got := strings.Join(calls.all(), "\n"); got != want {
		t.Errorf("the calls were\n%s\nwant\n%s", got, want)
	}
	if v := MusicVolumes(); !v.OK || v.Step != 9 {
		t.Errorf("the reading is %+v, want step 9", v)
	}
	if err := SetMusicVolume(12); err == nil {
		t.Error("a set the Echo answered and ignored was reported as done")
	}
}

func TestAnAndroidMuteIsAnAdjustment(t *testing.T) {
	muted := "true"
	calls := fakeAndroid(t, func([]string) (string, error) {
		return androidDump(muted, "headset"), nil
	})
	if err := SetMusicMute(true); err != nil {
		t.Errorf("a mute that took returned %v", err)
	}
	if err := SetMusicMute(false); err == nil {
		t.Error("an unmute that left the Echo muted was reported as done")
	}
	muted = "false"
	if err := SetMusicMute(false); err != nil {
		t.Errorf("an unmute that took returned %v", err)
	}
	if got := calls.all()[0]; got != "/system/bin/service call audio 2 i32 3 i32 -100 i32 0 s16 overdub" {
		t.Errorf("the mute was %q", got)
	}
}

func TestAMuteAtLevelZeroIsNotAFailure(t *testing.T) {
	fakeAndroid(t, func([]string) (string, error) {
		return strings.Replace(androidDump("true", "headset"), "(headset): 9", "(headset): 0", 1), nil
	})
	if err := SetMusicMute(true); err != nil {
		t.Errorf("a mute at level 0, which reads as not muted, gave %v", err)
	}
}

func TestOnlyRepeatedFailedAndroidPollsForgetTheVolume(t *testing.T) {
	fail := false
	fakeAndroid(t, func([]string) (string, error) {
		if fail {
			return "", errors.New("exit status 1")
		}
		return androidDump("false", "headset"), nil
	})
	missed := pollAndroidVolume(0)
	if missed != 0 || !MusicVolumes().OK {
		t.Fatalf("the first poll missed %d and read %+v", missed, MusicVolumes())
	}
	fail = true
	for want := 1; want <= androidMisses+1; want++ {
		missed = pollAndroidVolume(missed)
		if known := MusicVolumes().OK; missed != want || known != (want < androidMisses) {
			t.Errorf("after %d failed polls: counted %d, volume known %v", want, missed, known)
		}
	}
	fail = false
	if err := SetMusicMute(false); err != nil || !MusicVolumes().OK {
		t.Fatalf("a mute that read back gave %v and %+v", err, MusicVolumes())
	}
	fail = true
	if missed = pollAndroidVolume(missed); MusicVolumes().OK {
		t.Error("a level from a read-back between failed polls is reported for good")
	}
	fail = false
	if missed = pollAndroidVolume(missed); missed != 0 || !MusicVolumes().OK {
		t.Errorf("a good poll left %d misses and read %+v", missed, MusicVolumes())
	}
}

func TestTheAndroidBluetoothDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bt_config.conf")
	if err := os.WriteFile(path, []byte(btConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	was := btConfigPath
	t.Cleanup(func() { btConfigPath = was })
	btConfigPath = path
	const other = "Profile: HeadsetService\n  mCurrentDevice: 00:00:5E:00:53:2A\n\n"
	for _, tt := range []struct {
		dump, want string
		ok         bool
	}{
		{other + "Profile: A2dpService\n  mCurrentDevice: F8:5C:7D:39:15:31\n", "JBL Go 3", true},
		{other + "Profile: A2dpService\n  mCurrentDevice: 00:00:5E:00:53:2B\n", "00:00:5e:00:53:2b", true},
		{other + "Profile: A2dpService\n  mCurrentDevice: null\n", "", true},
		{"Profile: A2dpService\n  StateMachine:\n\n" + other, "", false},
		{other, "", false},
	} {
		fakeAndroid(t, func([]string) (string, error) { return tt.dump, nil })
		got, ok := BluetoothDevice()
		if ok != tt.ok || ok && got != tt.want {
			t.Errorf("%q: %q, %v; want %q, %v", tt.dump, got, ok, tt.want, tt.ok)
		}
	}
}

func TestTheAndroidRegistration(t *testing.T) {
	for _, tt := range []struct {
		dump           string
		registered, ok bool
	}{
		{"  Accounts: 1\n    Account {name=A, type=com.amazon.account}\n", true, true},
		{"  Accounts: 0\n", false, true},
		{"  Accounts: 1\n    Account {name=A, type=com.example}\n", false, true},
		{"", false, false},
	} {
		fakeAndroid(t, func([]string) (string, error) { return tt.dump, nil })
		if registered, ok := AlexaRegistered(); registered != tt.registered || ok != tt.ok {
			t.Errorf("%q: %v, %v; want %v, %v", tt.dump, registered, ok, tt.registered, tt.ok)
		}
	}
}
