package device

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTheEqualizerIsReadOverLIPC(t *testing.T) {
	defer func(c func(context.Context, []string) ([]byte, error)) { lipcCommand = c }(lipcCommand)
	for _, tt := range []struct {
		out  string
		err  error
		want map[string]int
	}{
		{`{"bands":[{"name":"BASS","level":3},{"name":"MIDRANGE","level":0},{"name":"TREBLE","level":-2}]}` + "\n", nil,
			map[string]int{"bass": 3, "midrange": 0, "treble": -2}},
		{"", errors.New("killed"), nil},
		{"\n", nil, nil},
		{`{"bands":[]}`, nil, nil},
		{`{"bands":[{"name":"BASS","level":3}]}`, nil, nil},
	} {
		var asked []string
		lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
			asked = argv
			return []byte(tt.out), tt.err
		}
		if got, ok := Equalizer(); ok != (tt.want != nil) || !maps.Equal(got, tt.want) {
			t.Errorf("%q, %v read as %v, %v; want %v", tt.out, tt.err, got, ok, tt.want)
		}
		want := []string{lipcGetPath, "-s", "-q", "com.doppler.lasp", "LASP_CMD_GET_USER_EQ_INFO"}
		if !slices.Equal(asked, want) {
			t.Errorf("asked %v, want %v", asked, want)
		}
	}
}

func TestTheEqualizerIsSetWithTheBandsAsked(t *testing.T) {
	defer func(c func(context.Context, []string) ([]byte, error)) { lipcCommand = c }(lipcCommand)
	var asked []string
	var refused error
	lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
		asked = argv
		return nil, refused
	}
	if err := writeEqualizer(map[string]int{"bass": 0, "treble": -2}); err != nil {
		t.Fatal(err)
	}
	want := []string{lipcSetPath, "-s", "-q", "com.doppler.lasp", "LASP_CMD_SET_USER_EQ_INFO"}
	if len(asked) != 6 || !slices.Equal(asked[:5], want) {
		t.Fatalf("asked %v, want %v and the bands", asked, want)
	}
	var sent struct {
		Bands []map[string]any `json:"bands"`
	}
	if err := json.Unmarshal([]byte(asked[5]), &sent); err != nil {
		t.Fatal(err)
	}
	got := map[any]any{}
	for _, band := range sent.Bands {
		got[band["name"]] = band["level"]
	}
	if !maps.Equal(got, map[any]any{"BASS": 0.0, "TREBLE": -2.0}) {
		t.Errorf("sent %s, want BASS at 0 and TREBLE at -2 and nothing else", asked[5])
	}
	refused = errors.New("exit status 1")
	if writeEqualizer(map[string]int{"bass": 1}) == nil {
		t.Error("a refused level read as set")
	}
}

func TestALevelAlexaTakesIsNotSetBehindHerBack(t *testing.T) {
	command, poll, settle := lipcCommand, equalizerPoll, equalizerSettle
	defer func() { lipcCommand, equalizerPoll, equalizerSettle = command, poll, settle }()
	equalizerPoll = time.Millisecond
	refused := errors.New("no downchannel")
	for _, tt := range []struct {
		name    string
		alexa   error
		applies int
		settle  time.Duration
		direct  bool
	}{
		{"she applies it on the third read", nil, 3, 10 * time.Second, false},
		{"she never applies it", nil, 0, 20 * time.Millisecond, true},
		{"she cannot be reached", refused, 0, 10 * time.Second, true},
	} {
		equalizerSettle = tt.settle
		reads, bass, direct := 0, 0, ""
		lipcCommand = func(_ context.Context, argv []string) ([]byte, error) {
			if argv[0] == lipcSetPath {
				direct = argv[5]
				return nil, nil
			}
			if reads++; reads == tt.applies {
				bass = 3
			}
			return json.Marshal(equalizerBands{[]equalizerBand{{"BASS", bass}, {"MIDRANGE", 1}, {"TREBLE", 0}}})
		}
		var told map[string]int
		want := map[string]int{"bass": 3}
		if err := SetEqualizer(func(levels map[string]int) error { told = levels; return tt.alexa }, want); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if !maps.Equal(told, want) {
			t.Errorf("%s: she was told %v, want %v", tt.name, told, want)
		}
		if got := strings.Contains(direct, `{"name":"BASS","level":3}`); got != tt.direct {
			t.Errorf("%s: the direct set was %q, want one: %v", tt.name, direct, tt.direct)
		}
		if tt.alexa != nil && reads != 0 {
			t.Errorf("%s: %d reads waited for a level nobody was told", tt.name, reads)
		}
	}
}

func TestEachEqualizerEventIsNoted(t *testing.T) {
	defer func(argv []string) { equalizerWatchArgv = argv }(equalizerWatchArgv)
	equalizerWatchArgv = []string{"sh", "-c", `echo 'EqualizerBandLevelChanged "BASS" 3'
echo 'I/SPCH-SIM_SIMSCLSession( 1251): sendEvent EqualizerController:EqualizerChanged'
echo 'I/SPCH-SIM_SIMSCLSession( 1251): sendEvent Alexa.AudioSignal.Upmixing:UpmixModeReport'
echo '--------- beginning of main'
echo 'I/SPCH-SIM_SIMSCLSession( 1251): sendEvent Speaker:VolumeChanged'`}
	noted := 0
	if err := followEqualizer(func() { noted++ }); err == nil {
		t.Error("a watch that ended read as still running, so nothing starts it again")
	}
	if noted != 4 {
		t.Errorf("%d changes were noted, want 3 and the start", noted)
	}
}
