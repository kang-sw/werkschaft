package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// writeDarwinMarker publishes a marker atomically so pollers never read a
// partial value.
func writeDarwinMarker(path, value string) {
	tmp := path + ".tmp"
	if os.WriteFile(tmp, []byte(value), 0o644) != nil || os.Rename(tmp, path) != nil {
		os.Exit(34)
	}
}

func readDarwinMarker(t *testing.T, path string) string {
	t.Helper()
	var value string
	wstestutil.Wait(t, filepath.Base(path)+" marker", func() (bool, string) {
		raw, err := os.ReadFile(path)
		value = string(raw)
		return err == nil, fmt.Sprint(err)
	})
	return value
}

func darwinReaped(t *testing.T, pidText string) {
	t.Helper()
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("unverified child %d survived: %v", pid, err)
	}
}

// TestDarwinCanonicalImageHelper runs as the published canonical image. Args
// after "--" are mode, variant and the state dir; stdin bytes gate each step.
func TestDarwinCanonicalImageHelper(t *testing.T) {
	if os.Getenv("WS_CANONICAL_IMAGE_HELPER") != "1" {
		return
	}
	n := len(os.Args)
	mode, variant, dir := os.Args[n-3], os.Args[n-2], os.Args[n-1]
	gate := func() {
		var b [1]byte
		if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
			os.Exit(0)
		}
	}
	switch mode {
	case "gate":
		writeDarwinMarker(filepath.Join(dir, "pre"), strconv.Itoa(os.Getpid()))
		gate()
	case "wrong-once":
		first := filepath.Join(dir, "first")
		if _, err := os.Stat(first); errors.Is(err, fs.ErrNotExist) {
			writeDarwinMarker(first, strconv.Itoa(os.Getpid()))
			// Model an unlocked 0.56.x writer replacing canonical after exec.
			writeDarwinMarker(filepath.Join(dir, stagedBinDir, stableDaemonName), "foreign 0.56 bytes")
			fmt.Fprintln(os.Stdout, wsexecidentity.LinePrefix+strings.Repeat("0", 64))
			os.Exit(0)
		}
	}
	if err := wsexecidentity.VerifyEnvironment(os.Stdout); err != nil {
		os.Exit(31)
	}
	switch variant {
	case "prepared":
		writeDarwinMarker(filepath.Join(dir, "post"), "identity")
		if mode == "gate" {
			gate()
		}
		os.Stdout.Write([]byte{1})
	case "cold":
		if mode == "gate" {
			gate()
			// A daemon started from canonical names its candidate by the captured
			// identity even after canonical was replaced.
			exe, _ := os.Executable()
			candidate, err := LaunchCandidate(exe, dir)
			if err != nil {
				candidate = "error: " + err.Error()
			}
			writeDarwinMarker(filepath.Join(dir, "candidate"), candidate)
		}
	}
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

type darwinLaunch struct {
	dir, binDir, canonical, lockPath, self, sum string
}

func newDarwinLaunch(t *testing.T) darwinLaunch {
	t.Helper()
	t.Setenv("WS_CANONICAL_IMAGE_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Production sources carry no extension; keep twin names identical whether
	// derived from this source or from the running canonical path.
	self := filepath.Join(t.TempDir(), "ws-mcp")
	if err := copyExecutable(exe, self); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, stagedBinDir)
	// A predecessor build owns canonical before this launch.
	canonical, err := LaunchExecutable(writeDarwinFixture(t, t.TempDir(), "predecessor", "predecessor bytes"), dir)
	if err != nil {
		t.Fatal(err)
	}
	return darwinLaunch{dir: dir, binDir: binDir, canonical: canonical, lockPath: filepath.Join(binDir, publisherLockName), self: self, sum: ExecutableContentHash(self)}
}

func (l darwinLaunch) args(mode, variant string) []string {
	return []string{"-test.run=^TestDarwinCanonicalImageHelper$", "--", mode, variant, l.dir}
}

func TestDarwinLaunchCandidateStagesTwinWithoutPublisher(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	dir := t.TempDir()
	src := t.TempDir()
	canonical, err := LaunchExecutable(writeDarwinFixture(t, src, "winner", "winning bytes"), dir)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(canonical)
	if err != nil {
		t.Fatal(err)
	}
	release, err := AcquirePublisher(ctx, filepath.Join(dir, stagedBinDir))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// The losing candidate finishes while another publisher owns the lock.
	loser := writeDarwinFixture(t, src, "loser", "losing bytes")
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() { p, err := LaunchCandidate(loser, dir); done <- result{p, err} }()
	r := darwinRecv(t, ctx, "LaunchCandidate without publisher", done)
	sum := ExecutableContentHash(loser)
	if r.err != nil || r.path != filepath.Join(dir, stagedBinDir, stagedExecutableName(loser, sum)) || ExecutableContentHash(r.path) != sum {
		t.Fatalf("candidate=%q err=%v", r.path, r.err)
	}
	after := assertDarwinStable(t, canonical, ExecutableContentHash(filepath.Join(src, "winner")))
	if !os.SameFile(before, after) {
		t.Fatal("losing candidate replaced canonical")
	}
}

// Each attempt publishes canonical and holds the publisher lock until the
// exec'd child proves identity; prepared admission happens after release, and
// cancellation kills the specific unverified child.
func TestDarwinLaunchDetachedHoldsPublisherUntilIdentity(t *testing.T) {
	for _, variant := range []string{"cold", "prepared", "cancel"} {
		t.Run(variant, func(t *testing.T) {
			// WaitContext's own cleanup cancels after the launch cleanup below.
			ctx, _ := wstestutil.WaitContext(t)
			l := newDarwinLaunch(t)
			input, admit, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			var ready, stdout *os.File
			mode := detachCold
			if variant == "prepared" {
				var output *os.File
				if ready, output, err = os.Pipe(); err != nil {
					t.Fatal(err)
				}
				defer ready.Close()
				defer output.Close()
				stdout, mode = output, detachReplace
			}
			launchCtx, stop := context.WithCancel(ctx)
			type result struct {
				cmd *exec.Cmd
				err error
			}
			done := make(chan result, 1)
			go func() {
				cmd, err := startLaunchDetached(launchCtx, l.self, l.args("gate", variant), l.dir, input, stdout, mode)
				done <- result{cmd, err}
			}()
			var r *result
			t.Cleanup(func() {
				admit.Close()
				stop()
				if r == nil {
					v := darwinRecv(t, ctx, "launch result", done)
					r = &v
				}
				if r.cmd != nil {
					r.cmd.Process.Kill()
					r.cmd.Wait()
				}
				input.Close()
			})
			finish := func() result {
				v := darwinRecv(t, ctx, "launch result", done)
				r = &v
				return v
			}

			pid := readDarwinMarker(t, filepath.Join(l.dir, "pre"))
			// The child runs the published image before proving its identity.
			assertDarwinStable(t, l.canonical, l.sum)
			if darwinLockFree(t, l.lockPath) {
				t.Fatal("publisher released before child identity")
			}
			if variant == "cancel" {
				stop()
				if v := finish(); v.err == nil {
					t.Fatal("cancelled launch succeeded")
				}
				if !darwinLockFree(t, l.lockPath) {
					t.Fatal("publisher held after cancelled launch")
				}
				darwinReaped(t, pid)
				return
			}
			admit.Write([]byte{1})
			if variant == "prepared" {
				readDarwinMarker(t, filepath.Join(l.dir, "post"))
				wstestutil.Wait(t, "publisher released before admission", func() (bool, string) {
					return darwinLockFree(t, l.lockPath), "publisher held"
				})
				// The child is gated before its preflight byte, so relay cannot finish.
				select {
				case v := <-done:
					t.Fatalf("launch returned before admission: %v", v.err)
				default:
				}
				admit.Write([]byte{1})
				if v := finish(); v.err != nil {
					t.Fatal(v.err)
				}
				var b [1]byte
				if _, err := io.ReadFull(ready, b[:]); err != nil || b[0] != 1 {
					t.Fatalf("preflight=%v err=%v", b, err)
				}
				return
			}
			if v := finish(); v.err != nil {
				t.Fatal(v.err)
			}
			if !darwinLockFree(t, l.lockPath) {
				t.Fatal("publisher held after identity")
			}
			// A later publisher replaces canonical; the running daemon's candidate
			// stays its own verified twin and does not touch canonical.
			successor := writeDarwinFixture(t, t.TempDir(), "successor", "successor bytes")
			if _, err := LaunchExecutable(successor, l.dir); err != nil {
				t.Fatal(err)
			}
			replaced := assertDarwinStable(t, l.canonical, ExecutableContentHash(successor))
			admit.Write([]byte{1})
			twin := filepath.Join(l.binDir, stagedExecutableName(l.self, l.sum))
			if got := readDarwinMarker(t, filepath.Join(l.dir, "candidate")); got != twin {
				t.Fatalf("running daemon candidate=%q want %q", got, twin)
			}
			if after := assertDarwinStable(t, l.canonical, ExecutableContentHash(successor)); !os.SameFile(replaced, after) {
				t.Fatal("candidate selection touched canonical")
			}
		})
	}
}

// An exec'd image that fails identity (an unlocked writer replaced canonical
// after publish) is reaped and the next attempt republishes canonical.
func TestDarwinLaunchDetachedRetriesUnprovenImage(t *testing.T) {
	for _, variant := range []string{"cold", "prepared"} {
		t.Run(variant, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			l := newDarwinLaunch(t)
			input, admit, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer admit.Close()
			var ready, stdout *os.File
			mode := detachCold
			if variant == "prepared" {
				var output *os.File
				if ready, output, err = os.Pipe(); err != nil {
					t.Fatal(err)
				}
				defer ready.Close()
				defer output.Close()
				stdout, mode = output, detachReplace
			}
			cmd, err := startLaunchDetached(ctx, l.self, l.args("wrong-once", variant), l.dir, input, stdout, mode)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
			darwinReaped(t, readDarwinMarker(t, filepath.Join(l.dir, "first")))
			assertDarwinStable(t, l.canonical, l.sum)
			if !darwinLockFree(t, l.lockPath) {
				t.Fatal("publisher held after verified retry")
			}
			if variant == "prepared" {
				var b [1]byte
				if _, err := io.ReadFull(ready, b[:]); err != nil || b[0] != 1 {
					t.Fatalf("preflight=%v err=%v", b, err)
				}
			}
			admit.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
