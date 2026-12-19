package wslock

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// runGatedFixture is called by TestProcessFixture in a fresh process.
func runGatedFixture() {
	fmt.Println("GATE_READY")
	payload := []string{os.Args[0], "-test.run=^TestGatePayloadFixture$"}
	if os.Getenv("WSLOCK_PAYLOAD_MODE") == "signal" {
		payload = []string{"sh", "-c", "kill -TERM $$"}
	}
	os.Exit(SupervisorMain(payload, os.Stdin, os.Stdout, os.Stderr))
}

func TestGatePayloadFixture(t *testing.T) {
	if os.Getenv("WSLOCK_FIXTURE") != "gate-supervisor" {
		return
	}
	if _, present := os.LookupEnv(startChannelEnv); present {
		os.Exit(91)
	}
	if expected := os.Getenv("WSLOCK_EXPECTED_SLOT"); expected != "" {
		if os.Getenv("WS_LOCK_SLOT") != expected || os.Getenv("WS_LOCK_SLOTS") != expected || os.Getenv("WS_LOCK_CAPACITY") != "3" || os.Getenv("WS_LOCK_PRIORITY") != "user" || os.Getenv("WS_LOCK_EXCLUSIVE") != "0" {
			os.Exit(95)
		}
	}
	if !verifyPayloadContainment() {
		os.Exit(94)
	}
	if marker := os.Getenv("WSLOCK_PAYLOAD_MARKER"); marker != "" {
		if err := os.WriteFile(marker, []byte("executed"), 0600); err != nil {
			os.Exit(92)
		}
	}
	fmt.Println("PAYLOAD")
	_, err := io.Copy(os.Stdout, os.Stdin)
	if err != nil {
		os.Exit(93)
	}
	code, _ := strconv.Atoi(os.Getenv("WSLOCK_PAYLOAD_EXIT"))
	os.Exit(code)
}

// waitGatedCommand joins the shared ownedWaiter for a gated supervisor.
// The waiter runs the underlying join exactly once (domain waiter on Unix,
// caller cmd.Wait on Windows), so the timeout path draining done and any
// later cleanup join through the same waiter never double-Waits.
func waitGatedCommand(t *testing.T, waiter *ownedWaiter) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- waiter.wait() }()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		_ = waiter.domain.Fence(testContext(t))
		err := <-done
		t.Fatalf("supervisor wait timed out: %v", err)
		return err
	}
}

func TestStartGateSeparateFromPayloadStdin(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run(map[bool]string{false: "open", true: "abort"}[abort], func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
			cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=gate-supervisor", "WSLOCK_PAYLOAD_MARKER="+marker, "WSLOCK_PAYLOAD_EXIT=17", startChannelEnv+"=stale")
			cmd.Stdin = strings.NewReader("untouched payload stdin\n")
			pipes, err := attachOwnedDomainPipes(cmd, false)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			gate, err := NewStartGate(cmd)
			if err != nil {
				pipes.closeAfterFailedStart()
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = gate.Abort() })
			d, err := StartDomain(cmd, uuid.NewString())
			if err != nil {
				pipes.closeAfterFailedStart()
				t.Fatal(err)
			}
			pipes.closeChildCopies()
			waiter := newOwnedWaiter(d, cmd)
			t.Cleanup(func() {
				_ = d.Fence(testContext(t))
				_ = waiter.wait()
				_ = pipes.output.Close()
				_ = d.Close()
			})
			if err = gate.Started(); err != nil {
				t.Fatal(err)
			}
			s := &supervisor{domain: d, cmd: cmd, output: bufio.NewReader(pipes.output)}
			if line := s.line(t); line != "GATE_READY" {
				t.Fatal(line)
			}
			// The supervisor has reached its startup boundary. Permission travels over
			// the inherited pipe; payload bytes are already waiting on a different fd.
			if abort {
				if err = gate.Abort(); err != nil {
					t.Fatal(err)
				}
				err = waitGatedCommand(t, waiter)
				var exited *exec.ExitError
				if !errors.As(err, &exited) || exited.ExitCode() != supervisorAbortExit {
					t.Fatal("abort exit", err)
				}
				if _, err = os.Stat(marker); !os.IsNotExist(err) {
					t.Fatal("aborted gate ran payload", err)
				}
			} else {
				if err = gate.Open(); err != nil {
					t.Fatal(err)
				}
				if line := s.line(t); line != "PAYLOAD" {
					t.Fatal(line)
				}
				if line := s.line(t); line != "untouched payload stdin" {
					t.Fatal("stdin consumed by gate", line)
				}
				err = waitGatedCommand(t, waiter)
				var exited *exec.ExitError
				if !errors.As(err, &exited) || exited.ExitCode() != 17 {
					t.Fatal("payload exit", err)
				}
				if data, err := os.ReadFile(marker); err != nil || string(data) != "executed" {
					t.Fatal(string(data), err)
				}
			}
			if err = d.Fence(testContext(t)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStartGateCommandValidationAndEnvironment(t *testing.T) {
	if _, err := NewStartGate(nil); err == nil {
		t.Fatal("accepted nil command")
	}
	cmd := exec.Command("unused")
	cmd.Env = nil
	t.Setenv("WSLOCK_INHERITED_TEST", "present")
	gate, err := NewStartGate(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Abort()
	if !strings.Contains(strings.Join(cmd.Env, "\n"), "WSLOCK_INHERITED_TEST=present") {
		t.Fatal("lost inherited environment")
	}
	for _, id := range []string{"", "junk", "{" + uuid.NewString() + "}", strings.ReplaceAll(uuid.NewString(), "-", ""), strings.ToUpper("abcdefab-1234-4567-8910-abcdefabcdef")} {
		if _, err := StartDomain(nil, id); err == nil {
			t.Fatal("accepted noncanonical UUID", id)
		}
	}
	if _, err := StartDomain(nil, uuid.NewString()); err == nil {
		t.Fatal("accepted nil command")
	}
}
