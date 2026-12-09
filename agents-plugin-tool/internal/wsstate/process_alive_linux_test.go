package wsstate

import (
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestProcessStatExited(t *testing.T) {
	for _, tc := range []struct {
		stat   string
		exited bool
	}{
		{"123 (worker) R 1 2", false},
		{"123 (worker with spaces) S 1 2", false},
		{"123 (worker (nested) name)) Z 1 2", true},
		{"123 (worker) X 1 2", true},
		{"123 (worker) I 1 2", false},
		{"123 (worker)", false},
		{"malformed", false},
		{"123 (worker) Zombie", false},
	} {
		t.Run(tc.stat, func(t *testing.T) {
			if got := processStatExited([]byte(tc.stat)); got != tc.exited {
				t.Fatalf("processStatExited(%q) = %v, want %v", tc.stat, got, tc.exited)
			}
		})
	}
}

func TestProcessAliveRejectsZombie(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	// Observe exit without Wait: the child must remain unreaped for this check.
	wstestutil.Wait(t, "child becomes zombie", func() (bool, string) {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")
		return err == nil && processStatExited(stat), string(stat)
	})
	if ProcessAlive(cmd.Process.Pid) {
		t.Fatal("zombie reported alive")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if ProcessAlive(cmd.Process.Pid) {
		t.Fatal("reaped child reported alive")
	}
	if !ProcessAlive(os.Getpid()) {
		t.Fatal("current process reported dead")
	}
}
