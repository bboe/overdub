package device

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func onAndroid(t *testing.T, answer func(argv []string) (string, error)) {
	t.Helper()
	app, command, poll, settle := appProcessPath, androidCommand, equalizerPoll, equalizerSettle
	t.Cleanup(func() { appProcessPath, androidCommand, equalizerPoll, equalizerSettle = app, command, poll, settle })
	appProcessPath = filepath.Join(t.TempDir(), "app_process")
	if err := os.WriteFile(appProcessPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	equalizerPoll, equalizerSettle = time.Millisecond, 20*time.Millisecond
	androidCommand = func(_ context.Context, argv []string) ([]byte, error) {
		out, err := answer(argv)
		return []byte(out), err
	}
}

const studioLevels = `Result: Parcel(
  0x00000000: 00000000 00000000 00000100 6162227b '............{"ba'
  0x00000010: 2273646e 227b5b3a 656d616e 42223a22 'nds":[{"name":"B'
  0x00000020: 22535341 656c222c 226c6576 2c7d303a 'ASS","level":0},'
  0x00000030: 616e227b 3a22656d 44494d22 474e4152 '{"name":"MIDRANG'
  0x00000040: 222c2245 6576656c 303a226c 227b2c7d 'E","level":0},{"'
  0x00000050: 656d616e 54223a22 4c424552 222c2245 'name":"TREBLE","'
  0x00000060: 6576656c 333a226c 007d5d7d 00000000 'level":3}]}.....'
  0x00000070: 00000000 00000000 00000000          '............    ')
`

func TestTheStudiosEqualizerIsReadFromItsParcel(t *testing.T) {
	for _, tt := range []struct {
		out  string
		err  error
		want map[string]int
	}{
		{studioLevels, nil, map[string]int{"bass": 0, "midrange": 0, "treble": 3}},
		{studioLevels, errors.New("killed"), nil},
		{"Result: Parcel(\n  0x00000000: 00000000 ffffffea 00000100 6573227b '............{\"se'\n" +
			"  0x00000010: 6e657571 7d313a22 00000000 00000000 'quence\":1}......')\n", nil, nil},
		{"Result: Parcel(00000000    '....')\n", nil, nil},
		{"service: Service audiosignalprocessor does not exist\n", nil, nil},
	} {
		onAndroid(t, func(argv []string) (string, error) {
			if want := []string{servicePath, "call", "audiosignalprocessor", "3", "i32", "29", "i32", "0", "i32", "256"}; !slices.Equal(argv, want) {
				t.Errorf("asked %v, want %v", argv, want)
			}
			return tt.out, tt.err
		})
		if got, ok := Equalizer(); ok != (tt.want != nil) || !maps.Equal(got, tt.want) {
			t.Errorf("%q, %v read as %v, %v; want %v", tt.out, tt.err, got, ok, tt.want)
		}
	}
}

func TestAStudioLevelIsBroadcastToAlexaAndReadBack(t *testing.T) {
	var sent []string
	applies := true
	onAndroid(t, func(argv []string) (string, error) {
		if argv[0] == amPath {
			sent = argv
			return "", nil
		}
		if sent != nil && applies {
			return strings.Replace(studioLevels, `level":3`, `level":2`, 1), nil
		}
		return studioLevels, nil
	})
	if err := SetEqualizer(BroadcastBands, map[string]int{"treble": 2}); err != nil {
		t.Fatal(err)
	}
	want := []string{amPath, "broadcast", "-n", equalizerReceiver, "-a", "com.amazon.speech.EqualizerController_SetBands",
		"--es", "directiveId", "overdub", "--es", "namespace", "EqualizerController", "--es", "name", "SetBands",
		"--es", "payload", `{"bands":[{"name":"TREBLE","level":2}]}`, "--es", "payloadVersion", "3", "--es", "keyMap", ""}
	if !slices.Equal(sent, want) {
		t.Errorf("broadcast %q, want %q: her receiver drops one that lacks an extra", sent, want)
	}
	if watch := equalizerWatch(); watch[0] != "/system/bin/logcat" {
		t.Errorf("changes are followed with %v, which an Echo without LIPC does not have", watch)
	}
	applies = false
	if SetEqualizer(BroadcastBands, map[string]int{"treble": 1}) == nil {
		t.Error("a level that never landed read as set")
	}
}

func TestTheSpatialEnhancementIsBroadcastAndReadBack(t *testing.T) {
	answer := func(on string) string {
		return `Result: Parcel(
  0x00000000: 00000000 00000000 00000100 '............{"up'
  0x00000010: 00000000 00000000 00000000 'mixMode":[{"isEn'
  0x00000020: 00000000 00000000 00000000 'abled":` + on + `,"target":{"type":"SINGLETON"}}]}..')
`
	}
	payload := func(on string) string {
		return `{"upmixMode":[{"isEnabled":` + on + `,"target":{"type":"SINGLETON"}}]}`
	}
	now, applies := "false", true
	var sent []string
	onAndroid(t, func(argv []string) (string, error) {
		if argv[0] == amPath {
			sent = argv
			if applies {
				now = "false"
				if slices.Contains(argv, payload("true")) {
					now = "true"
				}
			}
			return "", nil
		}
		if argv[5] != "67" {
			t.Errorf("asked %v, want command 67", argv)
		}
		return answer(now), nil
	})
	if on, ok := SpatialEnhancement(); on || !ok {
		t.Errorf("read %v, %v; want off", on, ok)
	}
	if err := SetSpatialEnhancement(true); err != nil {
		t.Error(err)
	}
	want := []string{amPath, "broadcast", "-n", spatialReceiver, "-a", "com.amazon.speech.Alexa.AudioSignal.Upmixing_SetUpmixMode",
		"--es", "directiveId", "overdub", "--es", "namespace", "Alexa.AudioSignal.Upmixing", "--es", "name", "SetUpmixMode",
		"--es", "payload", payload("true"),
		"--es", "payloadVersion", "3", "--es", "keyMap", ""}
	if !slices.Equal(sent, want) {
		t.Errorf("broadcast %q, want %q", sent, want)
	}
	if err := SetSpatialEnhancement(false); err != nil || !slices.Contains(sent, payload("false")) {
		t.Errorf("switching off answered %v after broadcast %q", err, sent)
	}
	applies = false
	if SetSpatialEnhancement(true) == nil {
		t.Error("a change that never landed read as made")
	}
	androidCommand = func(context.Context, []string) ([]byte, error) { return []byte("'{\"upmixMode\":[]}'"), nil }
	if _, ok := SpatialEnhancement(); ok {
		t.Error("an answer with no mode read as off")
	}
}
