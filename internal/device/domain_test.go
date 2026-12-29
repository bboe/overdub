package device

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func fakeDomain(t *testing.T, now string) *[][]string {
	t.Helper()
	oldApp, oldPath, oldExecute, oldArgs := appProcessPath, domainPath, execute, os.Args
	t.Cleanup(func() { appProcessPath, domainPath, execute, os.Args = oldApp, oldPath, oldExecute, oldArgs })
	t.Setenv(movedEnv, "")
	appProcessPath = filepath.Join(t.TempDir(), "app_process")
	if err := os.WriteFile(appProcessPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	domainPath = filepath.Join(t.TempDir(), "current")
	if err := os.WriteFile(domainPath, []byte(now), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"overdub", "-name", "kitchen"}
	var ran [][]string
	execute = func(_ string, argv, env []string) error {
		ran = append(ran, argv, env)
		return errors.New("refused")
	}
	return &ran
}

func TestAnAndroidDaemonMovesToTheDomainItsServersAnswer(t *testing.T) {
	ran := fakeDomain(t, "u:r:adbd:s0\x00")
	if err := EnterServedDomain(); err == nil {
		t.Error("a move that was refused was reported as done")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/system/bin/runcon", "u:r:su:s0", "/system/bin/sh", "-c", `exec "$0" "$@"`,
		self, "-name", "kitchen"}
	if len(*ran) != 2 || !slices.Equal((*ran)[0], want) {
		t.Fatalf("ran %q, want %q", *ran, want)
	}
	if !slices.Contains((*ran)[1], movedEnv+"="+servedDomain) {
		t.Error("the move left no mark, so one that changes nothing would repeat for ever")
	}
}

func TestADaemonThatNeedsNoMoveStaysWhereItIs(t *testing.T) {
	ran := fakeDomain(t, "u:r:su:s0\x00")
	if err := EnterServedDomain(); err != nil || len(*ran) != 0 {
		t.Errorf("already in the domain: ran %q, %v", *ran, err)
	}
	ran = fakeDomain(t, "u:r:adbd:s0\x00")
	appProcessPath = filepath.Join(t.TempDir(), "gone")
	if err := EnterServedDomain(); err != nil || len(*ran) != 0 {
		t.Errorf("off Android: ran %q, %v", *ran, err)
	}
}

func TestAMoveThatChangedNothingIsNotRepeated(t *testing.T) {
	ran := fakeDomain(t, "u:r:adbd:s0\x00")
	t.Setenv(movedEnv, servedDomain)
	if err := EnterServedDomain(); err == nil || len(*ran) != 0 {
		t.Errorf("ran %q, %v; want an error and no second move", *ran, err)
	}
}
