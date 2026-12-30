package device

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed btspeaker.jar
var btSpeakerJar []byte

const (
	audioSink = "0000110b-0000-1000-8000-00805f9b34fb"

	listBonded    = "bondedlist"
	listConnected = "connectedlist"

	btSpeakerMain = "BtSpeaker"
)

var (
	btConfigPath     = "/data/misc/bluedroid/bt_config.conf"
	btClientArgv     = []string{"/system/bin/btclient"}
	btSpeakerJarPath = "/data/local/.overdub-btspeaker.jar"
	btSpeakerStart   = 5 * time.Second
	btTimeout        = time.Second
	btWait           = 500 * time.Millisecond
	btQuitAfter      = 300 * time.Millisecond
)

func BluetoothReadBudget() time.Duration { return btTimeout + btWait }

func BluetoothRouted() (connected, known bool) {
	volume.mu.Lock()
	output, ok := volume.output, volume.outputOK
	volume.mu.Unlock()
	if !ok {
		return false, false
	}
	return outputBluetooth(output)
}

func JackRouted() bool {
	volume.mu.Lock()
	defer volume.mu.Unlock()
	return strings.HasPrefix(volume.output, "AUX##")
}

func outputBluetooth(output string) (connected, known bool) {
	kind, _, ok := strings.Cut(output, "##")
	if !ok {
		return false, false
	}
	switch kind {
	case "BT":
		return true, true
	case "SPEAKER", "AUX":
		return false, true
	}
	return false, false
}

func BluetoothDevice() (string, bool) {
	if IsAndroid() {
		return androidBluetoothDevice()
	}
	connected, known := BluetoothRouted()
	if !known {
		return "", false
	}
	if !connected {
		return "", true
	}
	addresses, err := connectedDevices()
	if err != nil || len(addresses) == 0 {
		return "", false
	}
	sections := btSections()
	pick := ""
	for _, address := range addresses {
		if strings.Contains(strings.ToLower(sections[address]["Service"]), audioSink) {
			pick = address
			break
		}
	}
	if pick == "" {
		if len(addresses) > 1 {
			return "", false
		}
		pick = addresses[0]
	}
	return btName(sections, pick), true
}

func btSections() map[string]map[string]string {
	config, err := os.ReadFile(btConfigPath)
	if err != nil {
		return nil
	}
	return parseBTConfig(string(config))
}

func btName(sections map[string]map[string]string, address string) string {
	if name := strings.TrimSpace(sections[address]["Name"]); name != "" {
		return strings.ToValidUTF8(name, "\uFFFD")
	}
	return address
}

var (
	btAddress = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)
	btLine    = regexp.MustCompile(`INFO\[\d+\]: (.*)$`)
	btCount   = regexp.MustCompile(`^Got (\d+) devices for get(?:Connected|Bonded)Devices$`)
)

func connectedDevices() ([]string, error) { return deviceList(listConnected) }

func deviceList(command string) (addresses []string, err error) {
	err = btSession(btTimeout, func(r io.Reader) (err error) {
		addresses, err = readConnected(r)
		return err
	}, btStep{command, btQuitAfter})
	return addresses, err
}

type btStep struct {
	command string
	wait    time.Duration
}

func btCommand(ctx context.Context) (*exec.Cmd, error) {
	if !IsAndroid() {
		return exec.CommandContext(ctx, btClientArgv[0], btClientArgv[1:]...), nil
	}
	if err := stageOnce(btSpeakerJarPath, btSpeakerJar); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, appProcessPath, "/data/local/tmp", btSpeakerMain)
	cmd.Env = append(os.Environ(), "CLASSPATH="+btSpeakerJarPath)
	return cmd, nil
}

func btSession(timeout time.Duration, read func(io.Reader) error, steps ...btStep) (err error) {
	if IsAndroid() {
		timeout += btSpeakerStart
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd, err := btCommand(ctx)
	if err != nil {
		return err
	}
	cmd.WaitDelay = btWait
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var reason bytes.Buffer
	if IsAndroid() {
		cmd.Stderr = &reason
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	defer func() {
		_ = stdin.Close()
		if failed := cmd.Wait(); failed != nil && IsAndroid() {
			err = fmt.Errorf("the Bluetooth helper failed: %w: %s", cmp.Or(ctx.Err(), failed),
				bytes.TrimSpace(reason.Bytes()))
		}
	}()
	for _, step := range append(steps, btStep{command: "quit"}) {
		if _, err := io.WriteString(stdin, step.command+"\n"); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(step.wait):
		}
	}
	return read(stdout)
}

func readConnected(r io.Reader) ([]string, error) {
	sc := bufio.NewScanner(r)
	want := -1
	var addresses []string
	for sc.Scan() {
		line := btLine.FindStringSubmatch(sc.Text())
		if line == nil {
			continue
		}
		if want < 0 {
			if m := btCount.FindStringSubmatch(line[1]); m != nil {
				want, _ = strconv.Atoi(m[1])
			}
		} else if btAddress.MatchString(line[1]) {
			addresses = append(addresses, strings.ToLower(line[1]))
		}
		if want >= 0 && len(addresses) == want {
			return addresses, nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

func parseBTConfig(config string) map[string]map[string]string {
	sections := map[string]map[string]string{}
	var current map[string]string
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "["); ok {
			name = strings.TrimSuffix(name, "]")
			current = nil
			if btAddress.MatchString(name) {
				current = map[string]string{}
				sections[strings.ToLower(name)] = current
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if current != nil && ok {
			current[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return sections
}
