package device

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
)

const (
	servedDomain = "u:r:su:s0"
	movedEnv     = "OVERDUB_DOMAIN"
)

var (
	appProcessPath = "/system/bin/app_process"
	domainPath     = "/proc/self/attr/current"
	execute        = syscall.Exec
)

func IsAndroid() bool {
	_, err := os.Stat(appProcessPath)
	return err == nil
}

func EnterServedDomain() error {
	if !IsAndroid() {
		return nil
	}
	raw, err := os.ReadFile(domainPath)
	if err != nil {
		return err
	}
	now := string(bytes.TrimRight(raw, "\x00\n"))
	if now == servedDomain {
		return nil
	}
	if os.Getenv(movedEnv) != "" {
		return fmt.Errorf("still in %s after a move to %s", now, servedDomain)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	argv := append([]string{"/system/bin/runcon", servedDomain, "/system/bin/sh", "-c",
		`exec "$0" "$@"`, self}, os.Args[1:]...)
	return fmt.Errorf("moving to %s: %w", servedDomain,
		execute(argv[0], argv, append(os.Environ(), movedEnv+"="+servedDomain)))
}
