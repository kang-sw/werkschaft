package wsstate

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestProcessAliveRestrictedProc(t *testing.T) {
	for _, killErr := range []error{nil, syscall.EPERM, fmt.Errorf("kill: %w", syscall.EPERM), syscall.ESRCH} {
		for _, tc := range []struct {
			name  string
			stat  string
			err   error
			alive bool
		}{
			{"hidepid", "", syscall.ENOENT, true},
			{"permission", "", syscall.EACCES, true},
			{"io", "", syscall.EIO, true},
			{"zombie", "123 (worker) Z 1 2", nil, false},
			{"dead", "123 (worker) X 1 2", nil, false},
			{"running", "123 (worker) R 1 2", nil, true},
			{"sleeping", "123 (worker) S 1 2", nil, true},
			{"malformed", "malformed", nil, true},
		} {
			t.Run(fmt.Sprintf("%v/%s", killErr, tc.name), func(t *testing.T) {
				got := processAliveWith(123, func(pid int, signal syscall.Signal) error {
					if pid != 123 || signal != 0 {
						t.Fatalf("kill(%d, %v)", pid, signal)
					}
					return killErr
				}, func(path string) ([]byte, error) {
					if killErr == syscall.ESRCH {
						t.Fatal("read proc after ESRCH")
					}
					if path != "/proc/123/stat" {
						t.Fatalf("unexpected read: %s", path)
					}
					if tc.err != nil {
						return nil, &os.PathError{Op: "open", Path: path, Err: tc.err}
					}
					return []byte(tc.stat), nil
				})
				want := tc.alive && killErr != syscall.ESRCH
				if got != want {
					t.Fatalf("alive = %v, want %v", got, want)
				}
			})
		}
	}
}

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
