package device

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	equalizerReceiver = "amazon.speech.sim/com.amazon.headless.controller.volumecontrol.EqualizerDirectiveReceiver"
	spatialReceiver   = "com.amazon.device.audiosettings/com.amazon.device.audiosettings.deviceaudiosettingsservice.SimDirectiveReceiver"

	getEqualizer = "29"
	getUpmixing  = "67"
)

func androidEqualizer() (string, error) { return audioSetting(getEqualizer) }

func audioSetting(command string) (string, error) {
	out, err := androidRun(servicePath, "call", "audiosignalprocessor", "3",
		"i32", command,
		"i32", "0", // size of the data sent
		"i32", "256") // size of the answer
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for line := range strings.Lines(out) {
		from, to := strings.Index(line, "'"), strings.LastIndex(line, "'")
		if from < to {
			text.WriteString(line[from+1 : to])
		}
	}
	answer := text.String()
	from, to := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if from < 0 || to < from {
		return "", fmt.Errorf("audio settings: command %s got no answer", command)
	}
	return answer[from : to+1], nil
}

func BroadcastBands(levels map[string]int) error {
	return broadcastDirective(equalizerReceiver, "EqualizerController", "SetBands", bandsOf(levels))
}

func broadcastDirective(receiver, namespace, name string, content any) error {
	payload, err := json.Marshal(content)
	if err != nil {
		return err
	}
	return runApp(amPath, "broadcast", "-n", receiver,
		"-a", "com.amazon.speech."+namespace+"_"+name,
		"--es", "directiveId", "overdub",
		"--es", "namespace", namespace,
		"--es", "name", name,
		"--es", "payload", string(payload),
		"--es", "payloadVersion", "3",
		"--es", "keyMap", "")
}

type upmixTarget struct {
	Type string `json:"type"`
}

type upmixMode struct {
	IsEnabled bool        `json:"isEnabled"`
	Target    upmixTarget `json:"target"`
}

type upmixing struct {
	UpmixMode []upmixMode `json:"upmixMode"`
}

func SpatialReadBudget() time.Duration { return androidTimeout + lipcWaitDelay }

func SpatialEnhancement() (on, ok bool) {
	out, err := audioSetting(getUpmixing)
	if err != nil {
		return false, false
	}
	var read upmixing
	if json.Unmarshal([]byte(out), &read) != nil || len(read.UpmixMode) != 1 {
		return false, false
	}
	return read.UpmixMode[0].IsEnabled, true
}

func SetSpatialEnhancement(on bool) error {
	err := broadcastDirective(spatialReceiver, "Alexa.AudioSignal.Upmixing", "SetUpmixMode",
		upmixing{[]upmixMode{{on, upmixTarget{"SINGLETON"}}}})
	if err != nil {
		return fmt.Errorf("spatial enhancement: %w", err)
	}
	if !reaches(equalizerSettle, func() bool { now, ok := SpatialEnhancement(); return ok && now == on }) {
		return errors.New("spatial enhancement: Alexa did not apply it")
	}
	return nil
}
