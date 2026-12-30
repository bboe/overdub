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

	androidWatchArgv = []string{"/system/bin/logcat", "-T", "1", "-v", "brief", "-s", "SPCH-SIM_SIMSCLSession:I"}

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
	get := func() (string, error) { return lipcGetString(lasp, "LASP_CMD_GET_USER_EQ_INFO") }
	if IsAndroid() {
		get = androidEqualizer
	}
	out, err := get()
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

func EqualizerReadBudget() time.Duration { return max(lipcTimeout, androidTimeout) + lipcWaitDelay }

func SetEqualizer(alexa func(map[string]int) error, want map[string]int) error {
	err := alexa(want)
	if err == nil {
		if reaches(equalizerSettle, func() bool { levels, ok := Equalizer(); return ok && holds(levels, want) }) {
			return nil
		}
		err = errors.New("Alexa did not apply it")
	}
	if IsAndroid() {
		return fmt.Errorf("equalizer: %v was not set: %w", want, err)
	}
	log.Printf("equalizer: %v; setting %v without her, which she can undo", err, want)
	return writeEqualizer(want)
}

func reaches(limit time.Duration, want func() bool) bool {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(equalizerPoll) {
		if want() {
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

func bandsOf(levels map[string]int) equalizerBands {
	var bands equalizerBands
	for name, level := range levels {
		bands.Bands = append(bands.Bands, equalizerBand{strings.ToUpper(name), level})
	}
	return bands
}

func writeEqualizer(levels map[string]int) error {
	value, err := json.Marshal(bandsOf(levels))
	if err != nil {
		return err
	}
	if err := lipcSetString(context.Background(), lasp, "LASP_CMD_SET_USER_EQ_INFO", string(value), lipcTimeout); err != nil {
		return fmt.Errorf("equalizer: %s was refused: %w", value, err)
	}
	return nil
}

func equalizerWatch() []string {
	if IsAndroid() {
		return androidWatchArgv
	}
	return equalizerWatchArgv
}

func FollowEqualizer(changed func()) {
	said := false
	for {
		start := time.Now()
		err := followEqualizer(changed)
		if time.Since(start) >= volumeRetry {
			said = false
		}
		if !said {
			log.Printf("equalizer: %v; retrying every %v, and saying so once", err, volumeRetry)
			said = true
		}
		time.Sleep(volumeRetry)
	}
}

func followEqualizer(changed func()) error {
	argv := equalizerWatch()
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
		if line := sc.Text(); strings.Contains(line, "Equalizer") || strings.Contains(line, "UpmixModeReport") {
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
