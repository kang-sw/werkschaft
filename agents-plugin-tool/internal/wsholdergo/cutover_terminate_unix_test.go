//go:build !windows

package wsholdergo

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
)

// spawnCutoverSleeper re-execs the test binary as a detached session
// leader (the shape a real holder publishes), blocks it on stdin, and
// reports its exit on the returned channel.
func spawnCutoverSleeper(t *testing.T) (*exec.Cmd, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCutoverTerminateSleeper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "CUTOVER_TERMINATE_SLEEPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var once sync.Once
	wait := func() {
		once.Do(func() {
			_ = cmd.Wait()
			close(done)
		})
	}
	go wait()
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		wait()
	})
	return cmd, done
}
