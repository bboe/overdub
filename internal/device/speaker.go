package device

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	classAudio = 0x04

	classUnsaid     = 0x00
	classHeadset    = 0x01
	classHandsFree  = 0x02
	classSpeaker    = 0x05
	classHeadphones = 0x06
	classPortable   = 0x07
	classCar        = 0x08
	classHiFi       = 0x0a
)

var (
	btScanWait   = 15 * time.Second
	btPairWait   = 8 * time.Second
	btAskWait    = 2 * time.Second
	btSettleWait = 15 * time.Second
	btSettlePoll = 500 * time.Millisecond

	btFound = regexp.MustCompile(`^CLI device_discovered_cback : addr: (\S+)$`)
	btClass = regexp.MustCompile(`^Class of Device ([0-9a-fA-F]+)$`)
	btNamed = regexp.MustCompile(`^\s*name: (.*)$`)
)

type foundSpeaker struct {
	address string
	name    string
}

func CanPairSpeaker() bool {
	if IsAndroid() {
		return true
	}
	_, err := os.Stat(btClientArgv[0])
	return err == nil
}

func PairSpeaker() (string, error) {
	var found []foundSpeaker
	err := btSession(btScanWait+btTimeout+btSettlePoll, func(r io.Reader) (err error) {
		found, err = readSpeakers(r)
		return err
	}, btStep{"scan", btScanWait}, btStep{"stopscan", btQuitAfter})
	if err != nil {
		return "", fmt.Errorf("looking for a speaker: %w", err)
	}
	if len(found) == 0 {
		return "", errors.New("no speaker in pairing mode answered")
	}
	if len(found) > 1 {
		return "", fmt.Errorf("%d speakers in pairing mode answered, so none was paired;"+
			" leave one in pairing mode", len(found))
	}
	speaker := found[0]
	if err := btAsk("pairconnect "+speaker.address, btPairWait); err != nil {
		return speaker.name, err
	}
	return speaker.name, speakerSettles(speaker.address, true)
}

func ConnectSpeaker() (string, error) {
	sections := btSections()
	speakers, err := speakersIn(listBonded, sections)
	if err != nil {
		return "", err
	}
	if len(speakers) == 0 {
		return "", errors.New("no speaker is paired")
	}
	connected, err := speakersIn(listConnected, sections)
	if err != nil {
		return "", err
	}
	routed, known := BluetoothRouted()
	if !known {
		return "", errors.New("where the sound goes has not been read yet")
	}
	if routed && len(connected) > 0 {
		return btName(sections, connected[0]), nil
	}
	var failed []error
	for _, address := range speakers {
		err := connectSpeaker(address, slices.Contains(connected, address))
		if err == nil {
			return btName(sections, address), nil
		}
		failed = append(failed, err)
	}
	return btName(sections, speakers[len(speakers)-1]), errors.Join(failed...)
}

func connectSpeaker(address string, silent bool) error {
	if silent {
		if err := btAsk("disconnect "+address, btAskWait); err != nil {
			return err
		}
	}
	if err := btAsk("connect "+address, btAskWait); err != nil {
		return err
	}
	return speakerSettles(address, true)
}

func DisconnectSpeaker() (string, error) {
	sections := btSections()
	speakers, err := speakersIn(listConnected, sections)
	if err != nil {
		return "", err
	}
	if len(speakers) == 0 {
		return "", errors.New("no speaker is connected")
	}
	address := speakers[0]
	if err := btAsk("disconnect "+address, btAskWait); err != nil {
		return btName(sections, address), err
	}
	return btName(sections, address), speakerSettles(address, false)
}

func ForgetSpeaker() (string, error) {
	sections := btSections()
	speakers, err := speakersIn(listConnected, sections)
	if err != nil {
		return "", err
	}
	if len(speakers) == 0 {
		if speakers, err = speakersIn(listBonded, sections); err != nil {
			return "", err
		}
	}
	if len(speakers) == 0 {
		return "", errors.New("no speaker is paired")
	}
	if len(speakers) > 1 {
		return "", fmt.Errorf("%d speakers are paired and none is connected; connect the"+
			" one to forget", len(speakers))
	}
	address := speakers[0]
	name := btName(sections, address)
	if err := btAsk("unpair "+address, btAskWait); err != nil {
		return name, err
	}
	bonded, err := deviceList(listBonded)
	if err != nil {
		return name, err
	}
	if slices.Contains(bonded, address) {
		return name, errors.New("the speaker is still paired")
	}
	return name, nil
}

func speakersIn(command string, sections map[string]map[string]string) ([]string, error) {
	addresses, err := deviceList(command)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(addresses, func(address string) bool {
		return !strings.Contains(strings.ToLower(sections[address]["Service"]), audioSink)
	}), nil
}

func speakerSettles(address string, want bool) error {
	for deadline := time.Now().Add(btSettleWait); ; time.Sleep(btSettlePoll) {
		connected, err := connectedDevices()
		routed, known := BluetoothRouted()
		if err == nil && known && slices.Contains(connected, address) == want && routed == want {
			return nil
		}
		if time.Now().After(deadline) {
			if want {
				return fmt.Errorf("the speaker did not connect within %v", btSettleWait)
			}
			return fmt.Errorf("the speaker did not disconnect within %v", btSettleWait)
		}
	}
}

func btAsk(command string, wait time.Duration) error {
	return btSession(wait+btTimeout+btSettlePoll, func(r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	}, btStep{command, wait})
}

func readSpeakers(r io.Reader) ([]foundSpeaker, error) {
	names := map[string]string{}
	var order []string
	address, started := "", false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := btLine.FindStringSubmatch(sc.Text())
		if line == nil {
			continue
		}
		started = started || line[1] == "ACEBT_DISCOVERY_STATE_STARTED"
		if m := btFound.FindStringSubmatch(line[1]); m != nil {
			address = ""
			if btAddress.MatchString(m[1]) {
				address = strings.ToLower(m[1])
			}
		} else if m := btNamed.FindStringSubmatch(line[1]); m != nil && address != "" {
			names[address] = strings.ToValidUTF8(strings.TrimSpace(m[1]), "\uFFFD")
		} else if m := btClass.FindStringSubmatch(line[1]); m != nil && address != "" {
			class, err := strconv.ParseUint(m[1], 16, 32)
			if err == nil && playsSound(class) && !slices.Contains(order, address) {
				order = append(order, address)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !started {
		return nil, errors.New("the scan did not start")
	}
	found := make([]foundSpeaker, 0, len(order))
	for _, address := range order {
		name := names[address]
		if name == "" {
			name = address
		}
		found = append(found, foundSpeaker{address, name})
	}
	return found, nil
}

func playsSound(class uint64) bool {
	major, minor := class>>8&0x1f, class>>2&0x3f
	if major != classAudio {
		return false
	}
	switch minor {
	case classUnsaid, classHeadset, classHandsFree, classSpeaker, classHeadphones, classPortable,
		classCar, classHiFi:
		return true
	}
	return false
}
