//go:build !windows

package wsholdergo

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func TestServiceReadinessSurvivesBrokenStdout(t *testing.T) {
	if os.Getenv("HOLDER_BROKEN_READY_HELPER") == "1" {
		if safe, err := PrepareServiceProcess(); err != nil || !safe {
			os.Exit(2)
		}
		if _, err := os.Stdout.Write([]byte("readiness")); err == nil {
			os.Exit(3)
		}
		os.Exit(0) // EPIPE is recoverable; SIGPIPE must not kill the service.
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read.Close() // Launcher is already gone before the service writes fd 1.
	defer write.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(testContext(t), exe, "-test.run=^TestServiceReadinessSurvivesBrokenStdout$")
	cmd.Env = append(os.Environ(), "HOLDER_BROKEN_READY_HELPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = write
	if err := cmd.Run(); err != nil {
		t.Fatalf("service died after launcher disappearance: %v", err)
	}
}
