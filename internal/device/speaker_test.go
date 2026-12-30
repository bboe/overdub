package device

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const scanHead = "INFO[1]: Device scan called!\nINFO[1]: ACEBT_DISCOVERY_STATE_STARTED\n"

func scanned(address, name, class string) string {
	out := "INFO[1]: CLI device_discovered_cback : addr: " + address + "\n"
	if name != "" {
		out += "INFO[1]:    name: " + name + "\n"
	}
	if class != "" {
		out += "INFO[1]: Class of Device " + class + "\n"
	}
	return out + "INFO[1]: Type of Device DEVICE_TYPE_BREDR\n"
}

func TestReadSpeakers(t *testing.T) {
	jbl := scanned("F8:5C:7D:39:15:31", "JBL Go 3", "240414")
	want := foundSpeaker{"f8:5c:7d:39:15:31", "JBL Go 3"}
	for _, tt := range []struct {
		name  string
		out   string
		want  []foundSpeaker
		fails bool
	}{
		{"a speaker among other devices", scanHead + scanned("00:00:5E:00:53:01", "", "1f00") +
			scanned("00:00:5E:00:53:02", "A set-top box", "280424") + jbl +
			scanned("00:00:5E:00:53:03", "A display", "8043c"), []foundSpeaker{want}, false},
		{"a speaker seen twice is one", scanHead + jbl + jbl, []foundSpeaker{want}, false},
		{"a class belongs to the address above it", scanHead + jbl +
			scanned("00:00:5E:00:53:04", "No class", ""), []foundSpeaker{want}, false},
		{"a speaker with no name goes by its address",
			scanHead + scanned("F8:5C:7D:39:15:31", "", "240414"),
			[]foundSpeaker{{"f8:5c:7d:39:15:31", "f8:5c:7d:39:15:31"}}, false},
		{"a class after an address that is not one is nobody's",
			scanHead + scanned("F8:5C;quit", "", "240414"), nil, false},
		{"nothing", scanHead, nil, false},
		{"a scan that never started", "INFO[1]: BT Client :: start\n", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readSpeakers(strings.NewReader(tt.out))
			if (err != nil) != tt.fails || !slices.Equal(got, tt.want) {
				t.Errorf("readSpeakers = %q, %v; want %q, failing %v", got, err, tt.want, tt.fails)
			}
		})
	}
}

func TestOnlyAClassThatPlaysSoundIsASpeaker(t *testing.T) {
	for _, tt := range []struct {
		class uint64
		want  bool
	}{
		{0x240414, true},  // loudspeaker
		{0x240404, true},  // headset
		{0x240418, true},  // headphones
		{0x24041c, true},  // portable audio
		{0x240428, true},  // hi-fi
		{0x240400, true},  // audio, uncategorized
		{0x240408, true},  // hands-free
		{0x240420, true},  // car audio
		{0x240410, false}, // microphone
		{0x280424, false}, // set-top box
		{0x08043c, false}, // display with loudspeaker
		{0x5a020c, false}, // phone
		{0x001f00, false}, // uncategorized
	} {
		if got := playsSound(tt.class); got != tt.want {
			t.Errorf("playsSound(%06x) = %v, want %v", tt.class, got, tt.want)
		}
	}
}

func fakeSpeakers(t *testing.T, scan, bonded, connected string) (state func(string) string) {
	t.Helper()
	resetVolume(t)
	dir := t.TempDir()
	for name, body := range map[string]string{"scan": scan, "bonded": bonded, "connected": connected, "asked": "",
		"bt_config.conf": btConfig} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fakeBTClient(t, `cd `+dir+`
list() { echo "INFO[1]: Got $(grep -c : $1) devices for get$2Devices"; sed 's/^/INFO[1]: /' $1; }
while read cmd addr; do
  case $cmd in
    *list|quit) ;;
    *) echo "$cmd $addr" >> asked ;;
  esac
  case $cmd in
    scan) cat scan ;;
    pairconnect) echo "$addr" >> bonded; echo "$addr" > connected ;;
    connect) [ -e refuse ] || echo "$addr" > connected ;;
    disconnect) : > connected ;;
    unpair) grep -v "$addr" bonded > b; mv b bonded; : > connected ;;
    bondedlist) list bonded Bonded ;;
    connectedlist) list connected Connected ;;
    quit) exit ;;
  esac
done`)
	wasPath := btConfigPath
	waits := []*time.Duration{&btScanWait, &btPairWait, &btAskWait, &btSettleWait, &btSettlePoll, &btQuitAfter, &btTimeout}
	was := make([]time.Duration, len(waits))
	for i, wait := range waits {
		was[i] = *wait
	}
	t.Cleanup(func() {
		btConfigPath = wasPath
		for i, wait := range waits {
			*wait = was[i]
		}
	})
	btConfigPath = filepath.Join(dir, "bt_config.conf")
	btScanWait, btPairWait, btAskWait, btQuitAfter = 0, 0, 0, 0
	btSettleWait, btSettlePoll, btTimeout = 300*time.Millisecond, 10*time.Millisecond, 10*time.Second
	return func(name string) string {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
}

const jblAddress = "f8:5c:7d:39:15:31"

func TestPairingTakesOneSpeakerOrNone(t *testing.T) {
	jbl := scanned("F8:5C:7D:39:15:31", "JBL Go 3", "240414")
	for _, tt := range []struct {
		name  string
		scan  string
		asked string
		says  string
	}{
		{"one", scanHead + jbl, "scan \nstopscan \npairconnect " + jblAddress + "\n", ""},
		{"none", scanHead, "scan \nstopscan \n", "no speaker in pairing mode"},
		{"two", scanHead + jbl + scanned("00:00:5E:00:53:05", "Next door", "240414"),
			"scan \nstopscan \n", "2 speakers in pairing mode"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := fakeSpeakers(t, tt.scan, "", "")
			volumeEvent(`OutputDeviceChanged "BT##"`)
			name, err := PairSpeaker()
			if got := state("asked"); got != tt.asked {
				t.Errorf("btclient was asked %q, want %q", got, tt.asked)
			}
			if tt.says == "" {
				if err != nil || name != "JBL Go 3" {
					t.Errorf("PairSpeaker = %q, %v; want the speaker", name, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.says) {
				t.Errorf("PairSpeaker said %v, want %q", err, tt.says)
			}
		})
	}
}

func TestConnectingIsBelievedOnlyWhenTheRouteMoves(t *testing.T) {
	phone := "00:00:5e:00:53:2a\n"
	state := fakeSpeakers(t, "", phone+jblAddress+"\n", "")
	volumeEvent(`OutputDeviceChanged "SPEAKER##"`)
	if _, err := ConnectSpeaker(); err == nil {
		t.Error("a speaker that never took the route was reported connected")
	}
	volumeEvent(`OutputDeviceChanged "BT##"`)
	if name, err := ConnectSpeaker(); err != nil || name != "JBL Go 3" {
		t.Errorf("ConnectSpeaker = %q, %v; want the speaker", name, err)
	}
	if strings.Contains(state("asked"), strings.TrimSpace(phone)) {
		t.Errorf("a phone was asked to connect: %q", state("asked"))
	}
}

func TestALinkThatCarriesNoSoundIsMadeAgain(t *testing.T) {
	state := fakeSpeakers(t, "", jblAddress+"\n", jblAddress+"\n")
	volumeEvent(`OutputDeviceChanged "SPEAKER##"`)
	if _, err := ConnectSpeaker(); err == nil {
		t.Error("a speaker that never took the route was reported connected")
	}
	want := "disconnect " + jblAddress + "\nconnect " + jblAddress + "\n"
	if got := state("asked"); got != want {
		t.Errorf("btclient was asked %q, want %q", got, want)
	}
	state = fakeSpeakers(t, "", jblAddress+"\n", jblAddress+"\n")
	volumeEvent(`OutputDeviceChanged "BT##"`)
	if _, err := ConnectSpeaker(); err != nil {
		t.Errorf("a speaker that already plays was refused: %v", err)
	}
	if got := state("asked"); got != "" {
		t.Errorf("a speaker that already plays was asked %q", got)
	}
}

func TestASpeakerThatPlaysIsLeftToPlay(t *testing.T) {
	other := "f8:5c:7d:39:15:32"
	state := fakeSpeakers(t, "", other+"\n"+jblAddress+"\n", jblAddress+"\n")
	config := btConfig + "\n[" + other + "]\nName = Another\nService = " + audioSink + "\n"
	if err := os.WriteFile(btConfigPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ConnectSpeaker(); err == nil {
		t.Error("a speaker was reported connected on a route nobody has read")
	}
	if got := state("asked"); got != "" {
		t.Errorf("with the route unread, btclient was asked %q; the speaker may be playing", got)
	}
	volumeEvent(`OutputDeviceChanged "BT##"`)
	if name, err := ConnectSpeaker(); err != nil || name != "JBL Go 3" {
		t.Errorf("ConnectSpeaker = %q, %v; want the speaker that plays", name, err)
	}
	if got := state("asked"); got != "" {
		t.Errorf("with a speaker playing, btclient was asked %q", got)
	}
}

func TestDisconnectingLeavesAPhoneAlone(t *testing.T) {
	state := fakeSpeakers(t, "", "", "00:00:5e:00:53:2a\n")
	if _, err := DisconnectSpeaker(); err == nil {
		t.Error("a phone was taken for the speaker")
	}
	if got := state("asked"); got != "" {
		t.Errorf("btclient was asked %q for a phone", got)
	}
	state = fakeSpeakers(t, "", "", jblAddress+"\n")
	volumeEvent(`OutputDeviceChanged "SPEAKER##"`)
	if name, err := DisconnectSpeaker(); err != nil || name != "JBL Go 3" {
		t.Errorf("DisconnectSpeaker = %q, %v; want the speaker", name, err)
	}
	if got := state("asked"); got != "disconnect "+jblAddress+"\n" {
		t.Errorf("btclient was asked %q", got)
	}
}

func TestForgettingTakesTheSpeakerThatIsMeant(t *testing.T) {
	other := "f8:5c:7d:39:15:32"
	config := btConfig + "\n[" + other + "]\nName = Another\nService = " + audioSink + "\n"
	for _, tt := range []struct {
		name      string
		bonded    string
		connected string
		asked     string
	}{
		{"the only one", jblAddress + "\n", "", "unpair " + jblAddress + "\n"},
		{"the connected one of two", other + "\n" + jblAddress + "\n", jblAddress + "\n",
			"unpair " + jblAddress + "\n"},
		{"two and neither connected", other + "\n" + jblAddress + "\n", "", ""},
		{"only a phone", "00:00:5e:00:53:2a\n", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := fakeSpeakers(t, "", tt.bonded, tt.connected)
			if err := os.WriteFile(btConfigPath, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ForgetSpeaker()
			if got := state("asked"); got != tt.asked || (err == nil) != (tt.asked != "") {
				t.Errorf("btclient was asked %q, and it said %v; want %q", got, err, tt.asked)
			}
		})
	}
}

func TestAnEchoWithNoClientAsksTheHelper(t *testing.T) {
	if CanPairSpeaker() {
		t.Fatal("an Echo with neither a client nor app_process offers to pair a speaker")
	}
	dir := t.TempDir()
	wasApp, wasJar := appProcessPath, btSpeakerJarPath
	t.Cleanup(func() { appProcessPath, btSpeakerJarPath = wasApp, wasJar })
	appProcessPath = filepath.Join(dir, "app_process")
	btSpeakerJarPath = filepath.Join(dir, "btspeaker.jar")
	script := `#!/bin/sh
[ "$2" = BtSpeaker ] && [ -s "$CLASSPATH" ] || exit 1
while read cmd; do
  [ "$cmd" = quit ] && exit
  echo "INFO[0]: Got 1 devices for getBondedDevices"
  echo "INFO[0]: ` + strings.ToUpper(jblAddress) + `"
done
`
	if err := os.WriteFile(appProcessPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if !CanPairSpeaker() {
		t.Error("an Echo with app_process does not offer to pair a speaker")
	}
	got, err := deviceList(listBonded)
	if err != nil || !slices.Equal(got, []string{jblAddress}) {
		t.Errorf("the helper's list = %q, %v; want the one speaker", got, err)
	}
	if !Trusted(btSpeakerJarPath, btSpeakerJar) {
		t.Error("the helper was not staged as it is embedded")
	}
}

func TestAHelperThatFailsSaysWhy(t *testing.T) {
	dir := t.TempDir()
	wasApp, wasJar, wasStart, wasTimeout := appProcessPath, btSpeakerJarPath, btSpeakerStart, btTimeout
	t.Cleanup(func() {
		appProcessPath, btSpeakerJarPath, btSpeakerStart, btTimeout = wasApp, wasJar, wasStart, wasTimeout
	})
	appProcessPath = filepath.Join(dir, "app_process")
	btSpeakerJarPath = filepath.Join(dir, "btspeaker.jar")
	for _, tt := range []struct {
		name, script, want string
		start              time.Duration
	}{
		{"one that gives up", "read cmd; echo 'the pairing failed' >&2; exit 1", "the pairing failed", 10 * time.Second},
		{"one that hangs", "exec sleep 30", "deadline exceeded", 200 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			btSpeakerStart, btTimeout = tt.start, 0
			if err := os.WriteFile(appProcessPath, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := btAsk("pairconnect "+jblAddress, 0); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("btAsk = %v; want it to say %q", err, tt.want)
			}
		})
	}
}
