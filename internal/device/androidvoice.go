package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	speechApp         = "amazon.speech.sim"
	speechHostProp    = "persist.amazon.scl.host"
	gatewayTable      = "avsGatewayManager_verificationState"
	gatewayKey        = "state"
	androidStockVoice = "https://avs-alexa-14-na.amazon.com"
)

var (
	gatewayDBPath = "/data/data/amazon.speech.sim/databases/miscDatabase.db"
	killProcess   = func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

	androidVoice sync.Mutex
)

func readAndroidEndpoint() (string, error) {
	db, err := readSettled(gatewayDBPath)
	if errors.Is(err, fs.ErrNotExist) {
		return androidStockVoice, nil
	}
	if err != nil {
		return "", err
	}
	raw, found, err := sqliteLookup(db, gatewayTable, gatewayKey)
	if err != nil {
		return "", err
	}
	if !found {
		return androidStockVoice, nil
	}
	var state struct {
		URL string `json:"gatewayURL"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", fmt.Errorf("reading Alexa's saved gateway: %w", err)
	}
	return state.URL, nil
}

func writeAndroidEndpoint(ctx context.Context, url string) error {
	androidVoice.Lock()
	defer androidVoice.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := setProp(speechHostProp, url); err != nil {
		return err
	}
	for _, pid := range speechPIDs() {
		if err := killProcess(pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("restarting %s: %w", speechApp, err)
		}
	}
	for deadline := time.Now().Add(propWaitFor); ; {
		if now, err := readAndroidEndpoint(); err == nil && now == url {
			return setProp(speechHostProp, "")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not take up %s within %v", speechApp, url, propWaitFor)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(propPoll):
		}
	}
}

func dropAndroidOverride(url string) error {
	androidVoice.Lock()
	defer androidVoice.Unlock()
	held, err := readProp(speechHostProp)
	if err != nil {
		return fmt.Errorf("reading %s: %w", speechHostProp, err)
	}
	if held != url {
		return nil
	}
	return setProp(speechHostProp, "")
}

func awaitSpeechApp() error {
	for deadline := time.Now().Add(puffinWaitFor); len(speechPIDs()) == 0; time.Sleep(puffinPoll) {
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not start within %v", speechApp, puffinWaitFor)
		}
	}
	return nil
}

func speechPIDs() []int {
	var found []int
	dirs, _ := filepath.Glob(filepath.Join(procDir, "[0-9]*"))
	for _, dir := range dirs {
		argv, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil {
			continue
		}
		if first, _, _ := bytes.Cut(argv, []byte{0}); string(first) != speechApp {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(dir)); err == nil {
			found = append(found, pid)
		}
	}
	return found
}
