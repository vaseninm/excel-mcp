package setup

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
)

func TestProcessCodeHashTellsProgramsApart(t *testing.T) {
	own, err := processCodeHash(os.Getpid())
	if err != nil {
		if runtime.GOARCH != "arm64" {
			t.Skip("Go signs only arm64 programs")
		}
		t.Fatal(err)
	}
	other := exec.Command("/bin/sleep", "20")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	foreign, err := processCodeHash(other.Process.Pid)
	if err != nil || foreign == own {
		t.Fatal("two programs look the same", err)
	}
	if _, err := processCodeHash(1 << 30); err == nil {
		t.Fatal("a missing process has a version")
	}
}
