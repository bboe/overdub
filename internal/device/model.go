package device

import (
	"errors"
	"fmt"
	"strings"
)

var models = map[string]string{
	"biscuit": "Echo Dot (2nd Generation)",
	"cupcake": "Echo Input",
	"donut":   "Echo Dot (3rd Generation)",
	"octave":  "Echo Studio (1st Generation)",
	"radar":   "Echo (2nd Generation)",
}

func Board() string {
	board, _, _ := strings.Cut(Getprop("ro.product.device"), "_")
	return board
}

func SystemSealed() (bool, error) {
	mode, err := readProp("ro.boot.veritymode")
	if err != nil {
		return false, fmt.Errorf("ro.boot.veritymode could not be read: %w", err)
	}
	if mode == "" {
		return false, errors.New("ro.boot.veritymode is not set")
	}
	return mode != "disabled", nil
}

func refuseSealed() error {
	sealed, err := SystemSealed()
	if err == nil && sealed {
		return errors.New("verity seals the system, so it is not written, its adb keys are not changed and it is not rebooted")
	}
	return err
}

func HasSpeaker(board string) bool { return board != "cupcake" }

func JackPlays(board string) bool { return board != "octave" }

func OutputLagMS(board string, rate int, jack bool) int {
	if board == "octave" {
		return -70
	}
	if board != "biscuit" && board != "donut" && board != "radar" {
		return 0
	}
	lag := 0
	if jack {
		lag = -20
	} else if board == "radar" {
		lag = 26
	}
	if rate == 44100 {
		lag += 17
	}
	return lag
}

func HidesResamplingDelay(board string) bool { return board == "octave" }

func LosesBluetoothVolume(board string) bool { return board == "octave" }

func LogsAudioFocus(board string) bool { return board == "octave" }

func ModelName(board string) string {
	if name, ok := models[board]; ok {
		return name
	}
	if board == "" {
		return "Echo"
	}
	return "Echo (" + board + ")"
}
