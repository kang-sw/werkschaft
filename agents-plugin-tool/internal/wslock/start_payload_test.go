package wslock

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWave2aStartPayloadValidation(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		valid      bool
	}{
		{"legacy", "G", true},
		{"env-nice", `G{"env":{"WS_LOCK_SLOT":"2"},"nice":10}`, true},
		{"empty", "", false}, {"wrong-signal", "X", false},
		{"malformed", "G{", false}, {"trailing", `G{}{}`, false},
		{"oversized", "G" + strings.Repeat(" ", maxStartPayload+1), false},
		{"bad-nice", `G{"nice":-1}`, false},
		{"bad-key", `G{"env":{"BAD=KEY":"x"}}`, false},
		{"private-channel", `G{"env":{"WSLOCK_START_CHANNEL":"4"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readStartPayload(strings.NewReader(tc.data))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
		})
	}
	env := mergeGateEnv([]string{"WS_LOCK_SLOT=stale", "UNCHANGED=yes"}, map[string]string{"WS_LOCK_SLOT": "2"})
	if strings.Join(env, ",") != "UNCHANGED=yes,WS_LOCK_SLOT=2" {
		t.Fatal(env)
	}
}

func TestWave2aStartGateEnvironmentAndAbort(t *testing.T) {
	for _, mode := range []string{"env", "malformed", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
			cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=gate-supervisor", "WSLOCK_PAYLOAD_MARKER="+marker,
				"WS_LOCK_SLOT=stale", "WSLOCK_EXPECTED_SLOT=2")
			cmd.Stdin = strings.NewReader("input preserved\n")
			pipes, err := attachOwnedDomainPipes(cmd, false)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			gate, err := NewStartGate(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Abort()
			d, err := StartDomain(cmd, uuid.NewString())
			if err != nil {
				pipes.closeAfterFailedStart()
				t.Fatal(err)
			}
			pipes.closeChildCopies()
			waited := false
			t.Cleanup(func() {
				_ = d.Fence(context.Background())
				if !waited {
					_ = waitOwnedDomain(d, cmd)
				}
				_ = pipes.output.Close()
				_ = d.Close()
			})
			if err = gate.Started(); err != nil {
				t.Fatal(err)
			}
			s := &supervisor{domain: d, cmd: cmd, output: bufio.NewReader(pipes.output)}
			if got := s.line(t); got != "GATE_READY" {
				t.Fatal(got)
			}
			if mode == "env" {
				nice := 0
				err = gate.OpenWithPayload(StartGatePayload{Env: map[string]string{
					"WS_LOCK_SLOT": "2", "WS_LOCK_SLOTS": "2", "WS_LOCK_CAPACITY": "3",
					"WS_LOCK_EXCLUSIVE": "0", "WS_LOCK_PRIORITY": "user"}, Nice: &nice})
			} else {
				data := "G{"
				if mode == "oversized" {
					data = "G" + strings.Repeat(" ", maxStartPayload+1)
				}
				_, _ = gate.parent.Write([]byte(data))
				_ = gate.parent.Close()
				gate.parent = nil
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "env" {
				if got := s.line(t); got != "PAYLOAD" {
					t.Fatal(got)
				}
				if got := s.line(t); got != "input preserved" {
					t.Fatal(got)
				}
			}
			err = waitGatedCommand(t, cmd, d)
			waited = true
			if mode == "env" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = os.Stat(marker); err != nil {
					t.Fatal(err)
				}
			} else {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != supervisorAbortExit {
					t.Fatalf("invalid gate exit %v", err)
				}
				if _, err = os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("invalid gate ran payload: %v", err)
				}
			}
		})
	}
}
