//go:build darwin || linux

package wslock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestNiceApplyFailOpenAndBounds(t *testing.T) {
	t.Run("zero_target_is_noop", func(t *testing.T) {
		called := false
		notice := applyProcessNice(0, func() (int, error) {
			called = true
			return 0, nil
		}, func(int) error {
			called = true
			return nil
		})
		if called || notice != "" {
			t.Fatalf("called=%v notice=%q, want no-op", called, notice)
		}
	})

	t.Run("already_at_or_above_target_skips_setpriority", func(t *testing.T) {
		setCalled := false
		notice := applyProcessNice(10, func() (int, error) {
			return 10, nil
		}, func(int) error {
			setCalled = true
			return nil
		})
		if setCalled || notice != "" {
			t.Fatalf("setCalled=%v notice=%q, want skip without notice", setCalled, notice)
		}
	})

	t.Run("raises_nice_and_clamps_to_19", func(t *testing.T) {
		var got int
		notice := applyProcessNice(25, func() (int, error) {
			return 0, nil
		}, func(prio int) error {
			got = prio
			return nil
		})
		if got != 19 || notice != "" {
			t.Fatalf("got=%d notice=%q, want (19, \"\")", got, notice)
		}
	})

	for _, errVal := range []error{unix.EPERM, unix.EACCES, errors.New("boom")} {
		t.Run("fail_open_"+errVal.Error(), func(t *testing.T) {
			notice := applyProcessNice(10, func() (int, error) {
				return 0, nil
			}, func(int) error {
				return errVal
			})
			if notice == "" {
				t.Fatalf("expected non-empty fail-open notice for %v", errVal)
			}
		})
	}

	t.Run("getpriority_error_fails_open", func(t *testing.T) {
		setCalled := false
		notice := applyProcessNice(10, func() (int, error) {
			return 0, unix.EPERM
		}, func(int) error {
			setCalled = true
			return nil
		})
		if setCalled || notice == "" {
			t.Fatalf("setCalled=%v notice=%q, want fail-open without setpriority", setCalled, notice)
		}
	})
}

func TestNiceProcessHelper(t *testing.T) {
	switch os.Getenv("WSLOCK_NICE_HELPER") {
	case "supervisor":
		if err := initializeSupervisor(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		target, err := strconv.Atoi(os.Getenv("WSLOCK_NICE_TARGET"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestNiceProcessHelper$")
		child.Env = append(os.Environ(), "WSLOCK_NICE_HELPER=child")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		child.Stdin = os.Stdin
		if err := startPayloadWithNice(child, &target); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		if err := child.Wait(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(5)
		}
		os.Exit(0)
	case "child":
		n, err := currentProcessNice()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(6)
		}
		fmt.Printf("CHILD_NICE=%d\n", n)
		// Stay alive until stdin closes or parent fences the domain.
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		os.Exit(0)
	}
}

func TestNiceInheritanceAndDomainFence(t *testing.T) {
	hostNice, err := currentProcessNice()
	if err != nil {
		t.Fatalf("currentProcessNice failed: %v", err)
	}
	if hostNice < -20 || hostNice > 19 {
		t.Fatalf("currentProcessNice out of range: %d", hostNice)
	}

	// Pick a target >= 10 and strictly above hostNice when possible so
	// Setpriority actually executes even when the test runner already runs at nice 10.
	target := 10
	if hostNice >= target && hostNice < 19 {
		target = hostNice + 1
	} else if hostNice >= 19 {
		target = 19
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestNiceProcessHelper$")
	cmd.Env = append(os.Environ(),
		"WSLOCK_NICE_HELPER=supervisor",
		"WSLOCK_NICE_TARGET="+strconv.Itoa(target),
	)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr

	d, notice, err := StartDomainWithOptions(cmd, uuid.NewString(), StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartDomainWithOptions failed: %v", err)
	}
	if notice != "" {
		t.Fatalf("unexpected Unix StartDomainWithOptions notice: %q", notice)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = stdinPipe.Close()
		_ = d.Fence(testContext(t))
		<-waited
		_ = d.Close()
	})

	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, readErr := bufio.NewReader(stdoutPipe).ReadString('\n')
		if readErr != nil {
			errCh <- readErr
			return
		}
		lineCh <- strings.TrimSpace(line)
	}()

	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	var line string
	select {
	case line = <-lineCh:
	case readErr := <-errCh:
		t.Fatalf("reading child nice line failed: %v", readErr)
	case <-timer.C:
		t.Fatal("timed out waiting for child nice report")
	}

	if !strings.HasPrefix(line, "CHILD_NICE=") {
		t.Fatalf("unexpected helper output: %q", line)
	}
	gotNice, err := strconv.Atoi(strings.TrimPrefix(line, "CHILD_NICE="))
	if err != nil {
		t.Fatalf("parse child nice %q: %v", line, err)
	}
	if gotNice < target {
		t.Fatalf("child inherited nice=%d, want >= %d (host=%d)", gotNice, target, hostNice)
	}

	// Verify Fence and Empty still work cleanly on the nice-adjusted domain.
	if err := d.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	empty, err := d.Empty()
	if err != nil || !empty {
		t.Fatalf("Empty after Fence = (%v, %v), want (true, nil)", empty, err)
	}
}
