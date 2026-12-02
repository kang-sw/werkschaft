//go:build !windows

package wsholdergo

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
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

// The isolated service exercises both Go's fd 1/2 EPIPE special case and a
// normal fd, then starts a native child through the holder's real spawn path.
func TestPreparedServiceSIGPIPEAndChildDefault(t *testing.T) {
	if os.Getenv("HOLDER_SIGPIPE_HELPER") == "1" {
		var wg sync.WaitGroup
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if safe, err := PrepareServiceProcess(); err != nil || !safe {
					t.Errorf("prepare: safe=%t err=%v", safe, err)
				}
			}()
		}
		wg.Wait()
		if t.Failed() {
			os.Exit(1)
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		defer w.Close()
		// Repeated writes fill Notify's buffer. Full delivery must not kill
		// the service or require a forever-running drain goroutine.
		for _, f := range []*os.File{os.Stdout, os.Stderr, w} {
			for range 4 {
				if _, err := f.Write([]byte("closed pipe")); !errors.Is(err, syscall.EPIPE) {
					t.Fatalf("fd %d: %v", f.Fd(), err)
				}
			}
		}
		yes, err := exec.LookPath("yes")
		if err != nil {
			t.Fatal(err)
		}
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		p, err := (nativeStarter{}).Start(testContext(t), SpawnSpec{Argv: []string{yes}, Env: os.Environ(), Cwd: cwd})
		if err != nil {
			t.Fatal(err)
		}
		// Remove the only reader. A default-disposition native producer
		// must die by SIGPIPE, not return an EPIPE write-error exit code.
		p.Stdout().Close()
		diagnostic, err := io.ReadAll(p.Stderr())
		if err != nil {
			t.Fatal(err)
		}
		status := p.Wait()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if status.Code != -1 || status.Signal != syscall.SIGPIPE.String() || len(diagnostic) != 0 {
			t.Fatalf("child SIGPIPE default lost: %+v stderr=%q", status, diagnostic)
		}
		os.Exit(0)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(testContext(t), exe, "-test.run=^TestPreparedServiceSIGPIPEAndChildDefault$")
	cmd.Env = append(os.Environ(), "HOLDER_SIGPIPE_HELPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		t.Fatalf("prepared service / child SIGPIPE regression: %v", err)
	}
}
