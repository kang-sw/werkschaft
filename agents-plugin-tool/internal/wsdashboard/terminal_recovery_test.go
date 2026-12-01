package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These POSIX acceptance tests check the process itself, independently of the
// registry forgetting it. Windows shell selection and ConPTY teardown have
// portable/mock coverage in TestPickShell and the Python holder suite.
func terminalPIDAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

func terminalDescriptor(t *testing.T, dir, id string) wsholder.Descriptor {
	t.Helper()
	d, err := wsholder.ReadDescriptor(filepath.Join(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if d.PID <= 0 || !terminalPIDAlive(d.PID) {
		t.Fatalf("holder is not alive: %+v", d)
	}
	return d
}

func terminalGone(t *testing.T, dir string, d wsholder.Descriptor, start time.Time) {
	t.Helper()
	wstestutil.Wait(t, "holder cleanup", func() (bool, string) {
		_, err := os.Stat(filepath.Join(dir, d.ID))
		alive := terminalPIDAlive(d.PID)
		if !alive && os.IsNotExist(err) {
			t.Logf("holder %s PID %d gone and directory deleted after %s (bound 5s)", d.ID, d.PID, time.Since(start))
			return true, "holder gone and directory deleted"
		}
		return false, fmt.Sprintf("pid alive=%v directory error=%v", alive, err)
	})
}

func terminalInput(t *testing.T, m *wsholder.Manager, id, line string) {
	t.Helper()
	if err := m.Client(id).Input([]byte(line+"\n"), false); err != nil {
		t.Fatal(err)
	}
}

func terminalExitReceived(t *testing.T, c *termClient) {
	t.Helper()
	termWait(t, "ordered exit and reaped close", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.exit != nil && c.closed && c.reaped && c.ended
	})
	c.mu.Lock()
	if c.exit.ExitCode == nil || *c.exit.ExitCode != 7 {
		t.Errorf("exit = %+v, want 7", c.exit)
	}
	c.mu.Unlock()
	c.waitText(t, "final-42")
	c.assertContiguous(t, "viewer through final exit", 1)
}

func TestTerminalRealHolderExitCleanup(t *testing.T) {
	for _, scenario := range []string{"viewers", "no-viewers", "lost-last-viewer", "restart-running"} {
		t.Run(scenario, func(t *testing.T) {
			dir, python := termHoldersDir(t)
			f := startTermFixture(t, dir, python, 0)
			info := f.create(t, "{}")
			desc := terminalDescriptor(t, dir, info.ID)
			var viewers []*termClient
			switch scenario {
			case "viewers":
				viewers = []*termClient{f.open(t, info.ID, 0), f.open(t, info.ID, 0)}
			case "lost-last-viewer", "restart-running":
				old := f.open(t, info.ID, 0)
				old.typeLine(t, "echo before-$((2+2))")
				old.waitText(t, "before-4")
				old.conn.Close()
				if scenario == "restart-running" {
					f.d.Close()
					if !terminalPIDAlive(desc.PID) {
						t.Fatal("daemon shutdown killed live holder")
					}
					f = startTermFixture(t, dir, python, 0)
					termWait(t, "reattached running shell", func() bool {
						list := f.list(t, "livesession")
						return len(list.Terminals) == 1 && list.Terminals[0].ID == info.ID && list.Terminals[0].State == "running"
					})
					reconnected := f.open(t, info.ID, 0)
					reconnected.waitText(t, "before-4")
					reconnected.typeLine(t, "echo resumed-$((3+3))")
					reconnected.waitText(t, "resumed-6")
					viewers = []*termClient{reconnected}
				} else {
					term := f.d.terminals.get(info.ID)
					termWait(t, "last viewer detached", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return len(term.viewers) == 0 })
					if !terminalPIDAlive(desc.PID) {
						t.Fatal("viewer detach killed running holder")
					}
				}
			}
			start := time.Now()
			terminalInput(t, f.manager, info.ID, "echo final-$((40+2)); exit 7")
			for _, c := range viewers {
				terminalExitReceived(t, c)
			}
			terminalGone(t, dir, desc, start)
			if got := f.list(t, "livesession"); len(got.Terminals) != 0 {
				t.Fatalf("reaped terminal listed: %+v", got)
			}
		})
	}
}

// Hold a viewer's exit acknowledgement to put a real late WebSocket inside
// the exit drain window. Its entire ring, including exit, must replay in order.
func TestTerminalRealHolderLateReplayAtExit(t *testing.T) {
	dir, python := termHoldersDir(t)
	f := startTermFixture(t, dir, python, 0)
	info := f.create(t, "{}")
	desc := terminalDescriptor(t, dir, info.ID)
	term := f.d.terminals.get(info.ID)
	hold := term.join(0)
	defer term.leave(hold)
	start := time.Now()
	terminalInput(t, f.manager, info.ID, "echo final-$((40+2)); exit 7")
	termWait(t, "live exit before late viewer joins", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.exited })
	late := f.open(t, info.ID, 0)
	termWait(t, "late replayed exit", func() bool { late.mu.Lock(); defer late.mu.Unlock(); return late.exit != nil })
	term.leave(hold)
	terminalExitReceived(t, late)
	terminalGone(t, dir, desc, start)
}

func TestTerminalRealHolderExplicitCloseRacesExitReplay(t *testing.T) {
	dir, python := termHoldersDir(t)
	f := startTermFixture(t, dir, python, 0)
	info := f.create(t, "{}")
	desc := terminalDescriptor(t, dir, info.ID)
	term := f.d.terminals.get(info.ID)
	hold := term.join(0)
	defer term.leave(hold)
	late := f.open(t, info.ID, 0)
	start := time.Now()
	terminalInput(t, f.manager, info.ID, "echo final-$((40+2)); exit 7")
	termWait(t, "exit retained for replay", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.exited })
	done := make(chan error, 1)
	go func() { _, err := f.d.terminals.close(info.ID); done <- err }()
	watchdog := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-watchdog.C:
		t.Fatal("explicit close deadlocked with exit/replay")
	}
	termWait(t, "explicit close reaches viewer", func() bool { late.mu.Lock(); defer late.mu.Unlock(); return late.closed && late.ended })
	late.mu.Lock()
	reaped := late.reaped
	late.mu.Unlock()
	if reaped {
		t.Fatal("explicit close was reported as background reap")
	}
	terminalGone(t, dir, desc, start)
}

// This starts the frozen pre-audit Python process itself, rather than a fake
// descriptor or server. No dashboard exists when its shell exits; startup must
// import and reap that legacy holder from the descriptor and child status.
func TestTerminalRealLegacyExitedHolderScanReaps(t *testing.T) {
	dir, python := termHoldersDir(t)
	const id = "hlegacyexit"
	meta, _ := json.Marshal(terminalSession{Kind: terminalKind, ReplyID: "livesession", Cwd: t.TempDir(), Shell: "/bin/sh"})
	script, err := filepath.Abs("../wsholder/testdata/holder-pre-audit.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, script, "--dir", filepath.Join(dir, id), "--id", id, "--session", string(meta))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-wait })
	termWait(t, "legacy descriptor", func() bool { _, err := wsholder.ReadDescriptor(filepath.Join(dir, id)); return err == nil })
	desc := terminalDescriptor(t, dir, id)
	legacy := wsholder.New(wsholder.Options{Dir: dir, Python: python})
	legacy.Scan()
	if legacy.Client(id) == nil {
		t.Fatal("legacy holder did not attach")
	}
	if _, err := legacy.Client(id).Spawn(wsholder.SpawnSpec{Argv: []string{"/bin/sh", "-c", "echo legacy-final; exit 7"}, Mode: "pty", Rows: 14, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	termWait(t, "legacy shell already exited", func() bool {
		for _, h := range legacy.List().Holders {
			if h.ID == id && h.Child != nil && h.Child.State == "exited" {
				return true
			}
		}
		return false
	})
	legacy.Close()
	if !terminalPIDAlive(desc.PID) {
		t.Fatal("legacy holder did not survive completed shell")
	}
	start := time.Now()
	f := startTermFixture(t, dir, python, 0)
	terminalGone(t, dir, desc, start)
	if got := f.list(t, "livesession"); len(got.Terminals) != 0 {
		t.Fatalf("legacy exited terminal resurrected: %+v", got)
	}
}

func TestTerminalRealHolderLastViewerLeavesAfterExit(t *testing.T) {
	terminalRealHolderLastViewerLeavesAfterExit(t)
}

func terminalRealHolderLastViewerLeavesAfterExit(t *testing.T) time.Duration {
	t.Helper()
	dir, python := termHoldersDir(t)
	f := startTermFixture(t, dir, python, 0)
	info := f.create(t, "{}")
	desc := terminalDescriptor(t, dir, info.ID)
	term := f.d.terminals.get(info.ID)
	// An unacknowledged viewer models a WebSocket lost just before writing
	// exit. Its departure must allow the drain to complete.
	last := term.join(0)
	defer term.leave(last)
	start := time.Now()
	terminalInput(t, f.manager, info.ID, "exit 7")
	termWait(t, "exit waiting for last viewer", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.exited })
	if !terminalPIDAlive(desc.PID) {
		t.Fatal("holder vanished before pending exit viewer left")
	}
	term.leave(last)
	terminalGone(t, dir, desc, start)
	return time.Since(start)
}

func testTerminalLastViewerLeaves(t *testing.T, check func(time.Duration)) {
	t.Helper()
	elapsed := terminalRealHolderLastViewerLeavesAfterExit(t)
	if check != nil {
		check(elapsed)
	}
}
