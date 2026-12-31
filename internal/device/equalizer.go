package device

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	lasp = "com.doppler.lasp"

	EqualizerMin = -6
	EqualizerMax = 6
)

var (
	equalizerWatchArgv = []string{"/system/bin/lipc-wait-event", "-m", puffin, "EqualizerBandLevelChanged"}

	equalizerPoll   = 100 * time.Millisecond
	equalizerSettle = 2 * time.Second
)

type equalizerBand struct {
	Name  string `json:"name"`
	Level int    `json:"level"`
}

type equalizerBands struct {
	Bands []equalizerBand `json:"bands"`
}

func Equalizer() (map[string]int, bool) {
	out, err := lipcGetString(lasp, "LASP_CMD_GET_USER_EQ_INFO")
	if err != nil {
		return nil, false
	}
	var read equalizerBands
	if json.Unmarshal([]byte(out), &read) != nil {
		return nil, false
	}
	levels := make(map[string]int, len(read.Bands))
	for _, band := range read.Bands {
		levels[strings.ToLower(band.Name)] = band.Level
	}
	for _, name := range []string{"bass", "midrange", "treble"} {
		if _, ok := levels[name]; !ok {
			return nil, false
		}
	}
	return levels, true
}

func EqualizerReadBudget() time.Duration { return lipcTimeout + lipcWaitDelay }

func SetEqualizer(alexa func(map[string]int) error, want map[string]int) error {
	err := alexa(want)
	if err == nil {
		if equalizerReaches(want) {
			return nil
		}
		err = errors.New("Alexa did not apply it")
	}
	log.Printf("equalizer: %v; setting %v without her, which she can undo", err, want)
	return writeEqualizer(want)
}

func equalizerReaches(want map[string]int) bool {
	for deadline := time.Now().Add(equalizerSettle); time.Now().Before(deadline); time.Sleep(equalizerPoll) {
		if levels, ok := Equalizer(); ok && holds(levels, want) {
			return true
		}
	}
	return false
}

func holds(levels, want map[string]int) bool {
	for name, level := range want {
		if levels[name] != level {
			return false
		}
	}
	return true
}

func writeEqualizer(levels map[string]int) error {
	var want equalizerBands
	for name, level := range levels {
		want.Bands = append(want.Bands, equalizerBand{strings.ToUpper(name), level})
	}
	value, err := json.Marshal(want)
	if err != nil {
		return err
	}
	if err := lipcSetString(context.Background(), lasp, "LASP_CMD_SET_USER_EQ_INFO", string(value), lipcTimeout); err != nil {
		return fmt.Errorf("equalizer: %s was refused: %w", value, err)
	}
	return nil
}

func FollowEqualizer(changed func()) {
	keepFollowing("equalizer", equalizerWatchArgv, func(string) bool { return true }, changed)
}

func keepFollowing(name string, argv []string, wanted func(string) bool, changed func()) {
	said := false
	for {
		start := time.Now()
		err := follow(argv, wanted, changed)
		if time.Since(start) >= volumeRetry {
			said = false
		}
		if !said {
			log.Printf("%s: %v; retrying every %v, and saying so once", name, err, volumeRetry)
			said = true
		}
		time.Sleep(volumeRetry)
	}
}

func follow(argv []string, wanted func(string) bool, changed func()) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	changed()
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		if wanted(sc.Text()) {
			changed()
		}
	}
	scanErr := sc.Err()
	_ = cmd.Process.Kill()
	waitErr := cmd.Wait()
	if scanErr != nil {
		return scanErr
	}
	return fmt.Errorf("%s ended: %v", argv[0], waitErr)
}
