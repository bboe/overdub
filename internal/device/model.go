package device

import "strings"

var models = map[string]string{
	"biscuit": "Echo Dot (2nd Generation)",
	"cupcake": "Echo Input",
	"donut":   "Echo Dot (3rd Generation)",
	"radar":   "Echo (2nd Generation)",
}

func Board() string {
	board, _, _ := strings.Cut(Getprop("ro.product.device"), "_")
	return board
}

func HasSpeaker(board string) bool { return board != "cupcake" }

func OutputLagMS(board string, rate int, jack bool) int {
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

func ModelName(board string) string {
	if name, ok := models[board]; ok {
		return name
	}
	if board == "" {
		return "Echo"
	}
	return "Echo (" + board + ")"
}
