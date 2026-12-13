package wsholder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests run real holders: the embedded script under the python3 (or
// python) on PATH, started detached as the daemon starts them. Every holder
// a test leaves behind is killed by its recorded launch identity and joined.

// testPython is the interpreter the tests run holders under.
func testPython(t *testing.T) string {
	t.Helper()
	path, prefix, err := pythonresolve.Resolve(runtime.GOOS, os.Getenv, nil, nil)
	if err == nil {
		if len(prefix) != 0 {
			t.Skipf("Python launcher requires prefix args %v", prefix)
		}
		return path
	}
	t.Skipf("no Python >= 3.10 interpreter on PATH: %v", err)
	return ""
}

// tickChild is a pipe child that echoes each stdin line as "echo:<line>",
// prints "tick <n>" every 50 ms on its own, and ends on "quit" or after a
// minute, so a leaked one does not stay.
const tickChild = `
import sys, threading, time
def ticks():
    n = 0
    while n < 1200:
        n += 1
        print("tick %d" % n, flush=True)
        time.sleep(0.05)
    sys.exit(0)
threading.Thread(target=ticks, daemon=True).start()
for line in sys.stdin:
    line = line.strip()
    if line == "quit":
        break
    print("echo:" + line, flush=True)
sys.exit(7)
`

// collector is a Sink that keeps every event per holder.
type collector struct {
	mu     sync.Mutex
	events map[string][]Event
}

func newCollector() *collector { return &collector{events: map[string][]Event{}} }

func (c *collector) HolderEvent(id string, ev Event) {
	c.mu.Lock()
	c.events[id] = append(c.events[id], ev)
	c.mu.Unlock()
}

func (c *collector) snapshot(id string) []Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Event(nil), c.events[id]...)
}

// output is the bytes of id's output records so far.
func (c *collector) output(id string) string {
	var b bytes.Buffer
	for _, ev := range c.snapshot(id) {
		if ev.Event == "output" {
			b.Write(ev.Data)
		}
	}
	return b.String()
}

// seqs are the sequence numbers of id's records so far, in arrival order.
func (c *collector) seqs(id string) []uint64 {
	var out []uint64
	for _, ev := range c.snapshot(id) {
		if ev.Seq > 0 {
			out = append(out, ev.Seq)
		}
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testHolderRuns records only processes launched by this test harness, never
// PIDs read from descriptors that tests can forge or rewrite.
var testHolderRuns sync.Map // directory -> *testHolderRunSet

type testHolderRunSet struct {
	waitSignal func(testing.TB, string, <-chan struct{})
	mu         sync.Mutex
	runs       []testHolderRun
}

type testHolderRun struct {
	pid      int
	started  time.Time
	ticks    uint64
	startErr error
	done     <-chan struct{}
}

func (runs *testHolderRunSet) cleanup(t *testing.T) {
	t.Helper()
	runs.mu.Lock()
	owned := append([]testHolderRun(nil), runs.runs...)
	runs.mu.Unlock()
	for _, run := range owned {
		select {
		case <-run.done:
			continue
		default:
		}
		// Use the real OS clock, independent of a manager's injected guard.
		// Refuse a reused PID or an identity we could not establish at launch.
		if processAlive(run.pid) {
			// Linux wall-clock estimates move on each read; boot ticks are stable.
			// Darwin and Windows expose fixed OS timestamps and zero boot ticks.
			same := false
			if run.startErr == nil {
				if run.ticks != 0 {
					ticks, err := processStartTicks(run.pid)
					same = err == nil && ticks == run.ticks
				} else {
					now, err := processStartTime(run.pid)
					same = err == nil && now.Equal(run.started)
				}
			}
			if !same {
				t.Errorf("refusing cleanup kill of holder %d: process identity unavailable or changed", run.pid)
				continue
			}
			if err := killHolder(run.pid); err != nil {
				t.Errorf("kill test holder %d: %v", run.pid, err)
			}
		}
		wait := runs.waitSignal
		if wait == nil {
			wait = wstestutil.WaitSignal
		}
		wait(t, fmt.Sprintf("test holder %d Wait completion", run.pid), run.done)
	}
}

// testHoldersDir joins its known holder processes before TempDir deletion.
func testHoldersDir(t *testing.T) string {
	t.Helper()
	// Other OSes cannot establish a safe kill identity (proc_other.go).
	// Skip before launching anything rather than leak or kill an unknown PID.
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		t.Skip("test holder teardown requires readable OS process identity")
	}
	dir := filepath.Join(t.TempDir(), DirName)
	runs := &testHolderRunSet{}
	testHolderRuns.Store(dir, runs)
	t.Cleanup(func() {
		defer testHolderRuns.Delete(dir)
		runs.cleanup(t)
	})
	return dir
}

// Keep completion controlled until the cleanup asks to join it. Removing just
// the join deterministically leaves joined false, regardless of scheduling.
func TestTestHolderCleanupJoinsCompletion(t *testing.T) {
	done := make(chan struct{})
	joined := false
	runs := &testHolderRunSet{
		runs: []testHolderRun{{done: done}},
		waitSignal: func(tb testing.TB, condition string, signal <-chan struct{}) {
			if signal != done {
				t.Fatal("cleanup joined a different process")
			}
			joined = true
			close(done)
			wstestutil.WaitSignal(tb, condition, signal)
		},
	}
	runs.cleanup(t) // PID zero is already gone; completion remains controlled.
	if !joined {
		t.Fatal("cleanup returned without joining completion")
	}
}

// The nested test runs all cleanup before we inspect its Wait signal and
// directory. Corrupt discovery data to ensure ownership comes from launch.
func TestTestHoldersDirJoinsOwnedHolder(t *testing.T) {
	var done <-chan struct{}
	var dir string
	outer := t
	t.Run("owner", func(t *testing.T) {
		dir = testHoldersDir(t)
		m := testManager(t, dir, nil)
		id, err := m.historicalLaunch(nil)
		if err != nil {
			t.Fatal(err)
		}
		value, _ := testHolderRuns.Load(dir)
		runs := value.(*testHolderRunSet)
		// Also reap on a regression assertion failure.
		outer.Cleanup(func() { runs.cleanup(outer) })
		runs.mu.Lock()
		done = runs.runs[0].done
		runs.mu.Unlock()
		rewriteDescriptor(t, dir, id, map[string]any{"pid": os.Getpid()})
	})
	if done == nil {
		t.Fatal("holder was not launched")
	}
	select {
	case <-done:
	default:
		t.Fatal("directory cleanup returned before holder Wait completed")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("holder directory survived TempDir cleanup: %v", err)
	}
}

// testManager is a manager on dir with short holder periods; it is closed
// when the test ends.
func testManager(t *testing.T, dir string, sink Sink, mutate ...func(*Options)) *Manager {
	t.Helper()
	opts := Options{
		Dir:        dir,
		Python:     testPython(t),
		Sink:       sink,
		holderArgs: []string{"--idle-exit-seconds", "60", "--stop-grace-seconds", "1"},
	}
	for _, f := range mutate {
		f(&opts)
	}
	m := New(opts)
	t.Cleanup(m.Close)
	return m
}

func spawnTicker(t *testing.T, m *Manager, id string) ChildStatus {
	t.Helper()
	child, err := m.Client(id).Spawn(SpawnSpec{Argv: []string{testPython(t), "-c", tickChild}, Mode: "pipe"})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if child.State != "running" || child.PID <= 0 {
		t.Fatalf("spawned child = %+v, want it running", child)
	}
	return child
}

func contiguousFrom(seqs []uint64, first uint64) bool {
	for i, s := range seqs {
		if s != first+uint64(i) {
			return false
		}
	}
	return len(seqs) > 0
}

// TestChildSurvivesADaemonRestart pins the holder's purpose: the child of a
// holder keeps running while one manager (a daemon) closes and another
// starts, the successor finds the holder through its descriptor and replays
// the whole ring, a reattach inside one manager continues after the last
// sequence it saw, and a client that kept its own last sequence across the
// restart receives no record twice.
func TestChildSurvivesADaemonRestart(t *testing.T) {
	dir := testHoldersDir(t)
	first := newCollector()
	m1 := testManager(t, dir, first)
	id, err := m1.historicalLaunch(json.RawMessage(`{"kind":"test","label":"ticker"}`))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	child := spawnTicker(t, m1, id)
	if err := m1.Client(id).Input([]byte("one\n"), false); err != nil {
		t.Fatalf("Input: %v", err)
	}
	waitFor(t, "the echo on the first daemon", func() bool { return strings.Contains(first.output(id), "echo:one") })

	// The daemon goes away; the child keeps producing output meanwhile.
	m1.Close()
	seen := first.seqs(id)
	if !contiguousFrom(seen, 1) {
		t.Fatalf("first daemon's sequences = %v, want 1.. without holes", seen)
	}
	keptLast := seen[len(seen)-1]
	time.Sleep(300 * time.Millisecond)

	second := newCollector()
	m2 := testManager(t, dir, second)
	m2.Scan()
	listing := m2.List()
	if len(listing.Holders) != 1 || !listing.Holders[0].Attached || listing.Holders[0].ID != id {
		t.Fatalf("after the restart the listing = %+v, want holder %s attached", listing, id)
	}
	if got := listing.Holders[0]; got.Child == nil || got.Child.State != "running" || got.Child.PID != child.PID {
		t.Fatalf("after the restart the child = %+v, want pid %d still running", got.Child, child.PID)
	}
	if string(listing.Holders[0].Session) != `{"kind": "test", "label": "ticker"}` && !strings.Contains(string(listing.Holders[0].Session), `"ticker"`) {
		t.Errorf("session descriptor = %s", listing.Holders[0].Session)
	}
	// A new daemon process replays the whole ring: what the first saw, then
	// what the child wrote while nobody was attached.
	waitFor(t, "the replay on the second daemon", func() bool {
		s := second.seqs(id)
		return len(s) > 0 && s[len(s)-1] > keptLast+3
	})
	if s := second.seqs(id); !contiguousFrom(s, 1) {
		t.Fatalf("second daemon's sequences = %v, want the whole ring from 1 without holes", s)
	}
	if out := second.output(id); !strings.HasPrefix(out, first.output(id)) {
		t.Fatalf("the replay does not begin with what the first daemon saw")
	}

	// A dropped connection inside one daemon process: the reattach continues
	// after the last sequence it saw.
	m2.Client(id).Close()
	waitFor(t, "the drop to show", func() bool { return m2.Client(id) == nil })
	before := len(second.seqs(id))
	m2.Scan()
	waitFor(t, "records after the reattach", func() bool { return len(second.seqs(id)) > before+3 })
	if s := second.seqs(id); !contiguousFrom(s, 1) {
		t.Fatalf("sequences across the reattach = %v, want no duplicate and no hole", s)
	}

	// A client outside the daemon that kept its last sequence across the
	// restart asks for what follows it and gets no duplicate.
	desc, err := ReadDescriptor(filepath.Join(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	outside := newCollector()
	client, _, err := Attach(context.Background(), desc, func(ev Event) { outside.HolderEvent(id, ev) })
	if err != nil {
		t.Fatalf("outside attach: %v", err)
	}
	defer client.Close()
	if _, _, err := client.Replay(keptLast + 1); err != nil {
		t.Fatalf("outside replay: %v", err)
	}
	waitFor(t, "the outside client's records", func() bool { return len(outside.seqs(id)) > 3 })
	if s := outside.seqs(id); !contiguousFrom(s, keptLast+1) {
		t.Fatalf("outside client's sequences = %v, want them to start at %d without holes", s, keptLast+1)
	}
	for _, ev := range outside.snapshot(id) {
		if ev.Event == "gap" {
			t.Fatalf("outside client got a gap %+v with its sequence still in the ring", ev)
		}
	}
	// The outside attach took the slot over; the daemon's connection ended.
	waitFor(t, "the takeover to detach the daemon", func() bool { return m2.Client(id) == nil })
	client.Close()

	// The daemon reattaches on its next scan and stops the holder through
	// the protocol: the child ends and the holder removes its directory.
	m2.Scan()
	if m2.Client(id) == nil {
		t.Fatalf("the daemon did not reattach: %+v", m2.List())
	}
	if err := m2.Stop(id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if processAlive(desc.PID) || processAlive(child.PID) {
		t.Errorf("after the stop: holder alive %v, child alive %v", processAlive(desc.PID), processAlive(child.PID))
	}
	if _, err := os.Stat(filepath.Join(dir, id)); !os.IsNotExist(err) {
		t.Errorf("the holder directory still exists after the stop: %v", err)
	}
	if got := m2.List().Holders; len(got) != 0 {
		t.Errorf("listing after the stop = %+v, want none", got)
	}
}

// launchWithChild starts a holder with a running ticker child through a
// manager that is then closed, as a daemon that has gone away leaves it.
func launchWithChild(t *testing.T, dir string) (Descriptor, ChildStatus) {
	t.Helper()
	m := testManager(t, dir, nil)
	id, err := m.historicalLaunch(nil)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	child := spawnTicker(t, m, id)
	desc, err := ReadDescriptor(filepath.Join(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	return desc, child
}

// rewriteDescriptor changes fields of a holder's descriptor on disk.
func rewriteDescriptor(t *testing.T, dir, id string, fields map[string]any) {
	t.Helper()
	path := filepath.Join(dir, id, descriptorName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		doc[k] = v
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

// unattachable makes the running holder desc one a daemon cannot attach to,
// for the given cause.
func unattachable(t *testing.T, dir string, desc Descriptor, cause Cause) {
	t.Helper()
	switch cause {
	case CauseNoAnswer:
		rewriteDescriptor(t, dir, desc.ID, map[string]any{"port": closedPort(t)})
	case CauseToken:
		rewriteDescriptor(t, dir, desc.ID, map[string]any{"token": "not-the-token"})
	case CauseProtocol:
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_, _ = fmt.Fprintln(c, `{"hello":"ws-holder","protocol":999}`)
				_ = c.Close()
			}
		}()
		t.Cleanup(func() { _ = ln.Close(); <-done })
		rewriteDescriptor(t, dir, desc.ID, map[string]any{"port": ln.Addr().(*net.TCPAddr).Port})
	}
}

// TestUnattachedHolderIsListedWithItsCauseAndKilledUnderTheGuard pins the
// three ways a live holder stays unattached, each listed with its cause,
// and that stopping one kills it under the start-time guard, its child
// included, and removes its directory.
func TestUnattachedHolderIsListedWithItsCauseAndKilledUnderTheGuard(t *testing.T) {
	for _, cause := range []Cause{CauseNoAnswer, CauseProtocol, CauseToken} {
		t.Run(string(cause), func(t *testing.T) {
			dir := testHoldersDir(t)
			desc, child := launchWithChild(t, dir)
			unattachable(t, dir, desc, cause)

			m := testManager(t, dir, nil)
			m.Scan()
			listing := m.List()
			if len(listing.Holders) != 1 {
				t.Fatalf("listing = %+v, want the one holder", listing)
			}
			got := listing.Holders[0]
			if got.Attached || got.Cause != cause || got.ID != desc.ID || got.PID != desc.PID {
				t.Fatalf("holder = %+v, want %s unattached with cause %q", got, desc.ID, cause)
			}
			if !processAlive(desc.PID) || !processAlive(child.PID) {
				t.Fatalf("a failed attach ended something: holder alive %v, child alive %v", processAlive(desc.PID), processAlive(child.PID))
			}

			if err := m.Stop(desc.ID); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if processAlive(desc.PID) {
				t.Errorf("the holder (pid %d) is alive after the kill", desc.PID)
			}
			waitFor(t, "the child to end with its holder", func() bool { return !processAlive(child.PID) })
			if _, err := os.Stat(filepath.Join(dir, desc.ID)); !os.IsNotExist(err) {
				t.Errorf("the holder directory still exists after the kill: %v", err)
			}
			if rest := m.List().Holders; len(rest) != 0 {
				t.Errorf("listing after the kill = %+v, want none", rest)
			}
		})
	}
}

// TestGuardedKillIsRefusedOnAStartTimeMismatch pins the guard itself: when
// the process under a holder's PID did not start when the descriptor says,
// the PID may have been reused, so nothing is killed and the holder stays
// listed.
func TestGuardedKillIsRefusedOnAStartTimeMismatch(t *testing.T) {
	dir := testHoldersDir(t)
	desc, child := launchWithChild(t, dir)
	unattachable(t, dir, desc, CauseToken)

	killed := false
	m := testManager(t, dir, nil, func(o *Options) {
		// Both clocks disagree with the descriptor, so the refusal holds
		// whichever one this OS matches on.
		o.procStart = func(pid int) (time.Time, error) {
			real, err := processStartTime(pid)
			return real.Add(startTimeTolerance + time.Second), err
		}
		o.procTicks = func(pid int) (uint64, error) {
			real, err := processStartTicks(pid)
			if real != 0 {
				real++
			}
			return real, err
		}
		o.kill = func(pid int) error { killed = true; return killHolder(pid) }
	})
	m.Scan()
	if err := m.Stop(desc.ID); !errors.Is(err, ErrStartTimeMismatch) {
		t.Fatalf("Stop = %v, want ErrStartTimeMismatch", err)
	}
	if killed || !processAlive(desc.PID) || !processAlive(child.PID) {
		t.Fatalf("a refused kill ended something: kill called %v, holder alive %v, child alive %v", killed, processAlive(desc.PID), processAlive(child.PID))
	}
	if rest := m.List().Holders; len(rest) != 1 || rest[0].ID != desc.ID {
		t.Errorf("listing after the refusal = %+v, want the holder still listed", rest)
	}
	if _, err := ReadDescriptor(filepath.Join(dir, desc.ID)); err != nil {
		t.Errorf("the descriptor is gone after a refused kill: %v", err)
	}
}

// TestScanClearsADescriptorWhoseProcessIsAnother pins the cleanup of a
// holder that died without removing its directory: once its PID belongs to
// another process, which neither answers the endpoint nor started when the
// descriptor says, the scan removes the directory and lists nothing. A
// holder that merely does not answer is kept
// (TestUnattachedHolderIsListedWithItsCauseAndKilledUnderTheGuard).
func TestScanClearsADescriptorWhoseProcessIsAnother(t *testing.T) {
	dir := testHoldersDir(t)
	holderDir := filepath.Join(dir, "departed")
	if err := os.MkdirAll(holderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The PID is alive (this test's own process) but started long after
	// the recorded start.
	desc, _ := json.Marshal(Descriptor{Schema: 1, ID: "departed", PID: os.Getpid(), Port: closedPort(t), Token: "t", Protocol: 1, StartedAt: 1, ScriptHash: "h"})
	if err := os.WriteFile(filepath.Join(holderDir, descriptorName), desc, 0o600); err != nil {
		t.Fatal(err)
	}

	killed := false
	m := testManager(t, dir, nil, func(o *Options) {
		o.kill = func(int) error { killed = true; return nil }
	})
	m.Scan()
	if rest := m.List().Holders; len(rest) != 0 {
		t.Errorf("listing = %+v, want the departed holder cleared", rest)
	}
	if _, err := os.Stat(holderDir); !os.IsNotExist(err) {
		t.Errorf("the departed holder's directory still exists: %v", err)
	}
	if killed {
		t.Error("clearing a departed holder killed the process that now has its PID")
	}
}

// TestGuardedKillHoldsAfterAWallClockStep pins the boot-clock match: where
// the OS derives a creation time from the boot clock, a wall clock that
// stepped after the holder started moves that time away from the recorded
// start, and the holder is still recognized and killed.
func TestGuardedKillHoldsAfterAWallClockStep(t *testing.T) {
	dir := testHoldersDir(t)
	desc, child := launchWithChild(t, dir)
	if desc.StartTicks == 0 {
		t.Skip("this OS keeps a stored creation time; a holder records no boot-clock start")
	}
	unattachable(t, dir, desc, CauseToken)

	m := testManager(t, dir, nil, func(o *Options) {
		o.procStart = func(pid int) (time.Time, error) {
			real, err := processStartTime(pid)
			return real.Add(-10 * time.Second), err
		}
	})
	m.Scan()
	if err := m.Stop(desc.ID); err != nil {
		t.Fatalf("Stop after a wall-clock step = %v, want the holder killed", err)
	}
	waitFor(t, "the holder to end", func() bool { return !processAlive(desc.PID) })
	waitFor(t, "the child to end with its holder", func() bool { return !processAlive(child.PID) })
}

// TestRecordedStartMatchesTheOSCreationTime pins what the guard relies on:
// the start time a holder records sits within the tolerance of the creation
// time the OS reports for its process.
func TestRecordedStartMatchesTheOSCreationTime(t *testing.T) {
	dir := testHoldersDir(t)
	desc, _ := launchWithChild(t, dir)
	started, err := processStartTime(desc.PID)
	if err != nil {
		t.Fatalf("processStartTime: %v", err)
	}
	recorded := time.Unix(0, int64(desc.StartedAt*float64(time.Second)))
	if diff := started.Sub(recorded); diff > startTimeTolerance || diff < -startTimeTolerance {
		t.Fatalf("OS creation time %s and recorded start %s differ by %s, more than the %s tolerance", started, recorded, diff, startTimeTolerance)
	}
	ticks, err := processStartTicks(desc.PID)
	if err != nil {
		t.Fatalf("processStartTicks: %v", err)
	}
	if ticks != desc.StartTicks {
		t.Fatalf("OS start ticks %d, recorded start ticks %d", ticks, desc.StartTicks)
	}
}

// TestRunFindsHoldersAtStartAndOnTheRescan pins discovery: a starting
// daemon attaches to the holders already running, and a holder that
// appears later is found on the rescan without a restart.
func TestRunFindsHoldersAtStartAndOnTheRescan(t *testing.T) {
	dir := testHoldersDir(t)
	early, _ := launchWithChild(t, dir)
	// The second holder runs from the start but registers later: its
	// descriptor is held aside until the daemon is up.
	late, _ := launchWithChild(t, dir)
	registered := filepath.Join(dir, late.ID, descriptorName)
	aside := filepath.Join(t.TempDir(), descriptorName)
	if err := os.Rename(registered, aside); err != nil {
		t.Fatal(err)
	}

	m := testManager(t, dir, nil, func(o *Options) { o.RescanInterval = 100 * time.Millisecond })
	go m.Run()
	attached := func(id string) bool {
		for _, h := range m.List().Holders {
			if h.ID == id {
				return h.Attached
			}
		}
		return false
	}
	waitFor(t, "the holder running at start", func() bool { return attached(early.ID) })

	if got := m.List().Holders; len(got) != 1 {
		t.Fatalf("holders before the second registers = %+v, want only the first", got)
	}
	if err := os.Rename(aside, registered); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the holder that appeared later", func() bool { return attached(late.ID) })
	if !attached(early.ID) {
		t.Errorf("the first holder lost its attach: %+v", m.List())
	}

	// A holder that has gone is dropped on a rescan, with its directory.
	if err := killHolder(late.PID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the dead holder to leave the listing", func() bool {
		for _, h := range m.List().Holders {
			if h.ID == late.ID {
				return false
			}
		}
		_, err := os.Stat(filepath.Join(dir, late.ID))
		return os.IsNotExist(err)
	})
	m.Close()
	// Closing the daemon's side ends no holder.
	if !processAlive(early.PID) {
		t.Errorf("closing the manager ended holder %d", early.PID)
	}
}

// TestInterpreterFallsBackToPython3OnPath pins the interpreter choice: the
// configured one when set, otherwise python3 from PATH, and a start failure
// that names both when neither exists.
func TestInterpreterFallsBackToPython3OnPath(t *testing.T) {
	python := testPython(t)
	dir := testHoldersDir(t)
	var asked []string
	m := testManager(t, dir, nil, func(o *Options) {
		o.Python = ""
		o.lookPath = func(name string) (string, error) {
			asked = append(asked, name)
			return python, nil
		}
	})
	id, err := m.historicalLaunch(nil)
	if err != nil {
		t.Fatalf("Launch with no configured interpreter: %v", err)
	}
	// pythonresolve.Resolve looks up every candidate name before probing; on
	// Windows the names are python3, py, python. The python3 hit is added
	// first and the identical later hits dedupe, so python3 still wins.
	wantAsked := []string{"python3"}
	if runtime.GOOS == "windows" {
		wantAsked = []string{"python3", "py", "python"}
	}
	if !slices.Equal(asked, wantAsked) {
		t.Fatalf("PATH was asked for %v, want %v", asked, wantAsked)
	}
	if err := m.Stop(id); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	none := testManager(t, testHoldersDir(t), nil, func(o *Options) {
		o.Python = ""
		o.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
		o.pythonProbe = func(string, []string) (bool, error) { return false, nil }
	})
	_, err = none.historicalLaunch(json.RawMessage(`{"label":"lost"}`))
	if err == nil || !strings.Contains(err.Error(), PythonEnv) || !strings.Contains(err.Error(), "python3") {
		t.Fatalf("Launch with no interpreter at all = %v, want an error naming %s and python3", err, PythonEnv)
	}
	failures := none.List().Failures
	if len(failures) != 1 || failures[0].Message != err.Error() || string(failures[0].Session) != `{"label":"lost"}` {
		t.Fatalf("failures = %+v, want the one start failure with its session", failures)
	}
}

// TestInterpreterFallsBackToPyLauncherOnWindows pins that when Python is unset
// and python3 is absent on Windows PATH, the manager falls back to `py -3`,
// passing `-3` ahead of the holder script to start; on non-Windows it does not
// probe `py`.
func TestInterpreterFallsBackToPyLauncherOnWindows(t *testing.T) {
	var asked []string
	m := New(Options{Dir: t.TempDir(), lookPath: func(name string) (string, error) {
		asked = append(asked, name)
		if name == "py" {
			return `C:\Windows\py.exe`, nil
		}
		return "", exec.ErrNotFound
	}, pythonProbe: func(string, []string) (bool, error) { return true, nil }})
	exe, args, err := m.pythonForOS("windows")
	if err != nil || exe != `C:\Windows\py.exe` || !slices.Equal(args, []string{"-3"}) || !slices.Equal(asked, []string{"python3", "py", "python"}) {
		t.Fatalf("Windows resolver = %q %v %v; lookups %v", exe, args, err, asked)
	}
	asked = nil
	m.opts.pythonProbe = func(string, []string) (bool, error) { return false, nil }
	if _, _, err := m.pythonForOS("linux"); err == nil || !slices.Equal(asked, []string{"python3"}) {
		t.Fatalf("Linux resolver error = %v; lookups %v", err, asked)
	}
	m.opts.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	m.opts.pythonProbe = func(string, []string) (bool, error) { return false, nil }
	if _, _, err := m.pythonForOS("windows"); err == nil || !strings.Contains(err.Error(), PythonEnv) || !strings.Contains(err.Error(), "python3") || !strings.Contains(err.Error(), "py") {
		t.Fatalf("Windows missing interpreter = %v", err)
	}
}

// TestFailedStartsAreListed pins that a holder that cannot start, or ends
// before it registers, is kept for the listing, newest first and bounded,
// and leaves no directory behind.
func TestFailedStartsAreListed(t *testing.T) {
	dir := testHoldersDir(t)
	missing := testManager(t, dir, nil, func(o *Options) { o.Python = filepath.Join(dir, "no-such-python") })
	if _, err := missing.historicalLaunch(nil); err == nil {
		t.Fatal("Launch with a missing interpreter succeeded")
	}
	if got := missing.List().Failures; len(got) != 1 || !strings.Contains(got[0].Message, "no-such-python") {
		t.Fatalf("failures = %+v, want one naming the interpreter", got)
	}

	early := testManager(t, dir, nil, func(o *Options) { o.holderArgs = []string{"--no-such-option"} })
	for range maxFailures + 2 {
		if _, err := early.historicalLaunch(nil); err == nil || !strings.Contains(err.Error(), "ended before it registered") {
			t.Fatalf("Launch of a holder that exits at once = %v, want it reported as ended before it registered", err)
		}
	}
	if got := early.List().Failures; len(got) != maxFailures {
		t.Fatalf("%d failures listed, want the newest %d", len(got), maxFailures)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != scriptDirName {
			t.Errorf("a failed start left %s behind", entry.Name())
		}
	}
}

// TestRefusedBreakawayStartsAHolderMarkedNotRestartSafe pins the Windows
// job fallback: when the start that asks to leave the starter's job is
// refused, the holder still starts, inside the job, and is listed as not
// restart-safe.
func TestRefusedBreakawayStartsAHolderMarkedNotRestartSafe(t *testing.T) {
	dir := testHoldersDir(t)
	var attempts []bool
	applies := true
	m := testManager(t, dir, nil, func(o *Options) {
		o.breakaway = &applies
		o.start = func(exe string, args []string, cwd string, breakaway bool) (*exec.Cmd, error) {
			attempts = append(attempts, breakaway)
			if breakaway {
				return nil, errors.New("access is denied")
			}
			return startDetached(exe, args, cwd, false)
		}
	})
	id, err := m.historicalLaunch(nil)
	if err != nil {
		t.Fatalf("Launch after a refused breakaway: %v", err)
	}
	if len(attempts) != 2 || !attempts[0] || attempts[1] {
		t.Fatalf("start attempts (breakaway) = %v, want [true false]", attempts)
	}
	holders := m.List().Holders
	if len(holders) != 1 || holders[0].ID != id || !holders[0].Attached || holders[0].RestartSafe {
		t.Fatalf("holders = %+v, want %s attached and not restart-safe", holders, id)
	}
	if err := m.Stop(id); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// A start that leaves the job, or needs no breakaway, is restart-safe.
	// Both are injected: the test's own job may forbid breakaway (a GitHub
	// Windows runner's does), which would take the fallback above.
	for name, applies := range map[string]bool{"granted breakaway": true, "no breakaway": false} {
		plain := testManager(t, dir, nil, func(o *Options) {
			o.breakaway = &applies
			o.start = func(exe string, args []string, cwd string, _ bool) (*exec.Cmd, error) {
				return startDetached(exe, args, cwd, false)
			}
		})
		id, err = plain.historicalLaunch(nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if holders := plain.List().Holders; len(holders) != 1 || !holders[0].RestartSafe {
			t.Fatalf("%s: holders = %+v, want %s restart-safe", name, holders, id)
		}
		if err := plain.Stop(id); err != nil {
			t.Fatalf("%s: Stop: %v", name, err)
		}
	}
}

// TestLaunchRingBytes pins the retained size and optional per-launch ceiling.
func TestLaunchRingBytes(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		manager, spec, ceiling int
		want, wantCeiling      string
	}{
		{"holder default", 0, 0, 0, "", ""},
		{"manager default", 512, 0, 0, "512", ""},
		{"per launch", 512, 4096, 0, "4096", ""},
		{"per launch only", 0, 4096, 0, "4096", ""},
		{"per launch with ceiling", 0, 32 << 20, 1 << 30, "33554432", "1073741824"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			applies := false
			m := New(Options{
				Dir:       testHoldersDir(t),
				Python:    "python3",
				RingBytes: tc.manager,
				breakaway: &applies,
				start: func(exe string, args []string, cwd string, breakaway bool) (*exec.Cmd, error) {
					got = args
					return nil, errors.New("not started")
				},
			})
			t.Cleanup(m.Close)
			if _, err := m.historicalLaunchWith(LaunchSpec{RingBytes: tc.spec, RingCeilingBytes: tc.ceiling}); err == nil {
				t.Fatal("LaunchWith with a failing start succeeded")
			}
			ring, ceiling := "", ""
			for i, arg := range got {
				if i+1 == len(got) {
					break
				}
				switch arg {
				case "--ring-bytes":
					ring = got[i+1]
				case "--ring-ceiling-bytes":
					ceiling = got[i+1]
				}
			}
			if ring != tc.want {
				t.Fatalf("--ring-bytes = %q, want %q (args %q)", ring, tc.want, got)
			}
			if ceiling != tc.wantCeiling {
				t.Fatalf("--ring-ceiling-bytes = %q, want %q (args %q)", ceiling, tc.wantCeiling, got)
			}
		})
	}
}

// TestLaunchRingSkip pins the skip pattern a start passes a holder: a
// launch's own RingSkip, and no flag without one.
func TestLaunchRingSkip(t *testing.T) {
	for _, want := range []string{"", `^\{"type":"x"`} {
		var got []string
		applies := false
		m := New(Options{
			Dir:       testHoldersDir(t),
			Python:    "python3",
			breakaway: &applies,
			start: func(exe string, args []string, cwd string, breakaway bool) (*exec.Cmd, error) {
				got = args
				return nil, errors.New("not started")
			},
		})
		t.Cleanup(m.Close)
		if _, err := m.historicalLaunchWith(LaunchSpec{RingSkip: want}); err == nil {
			t.Fatal("LaunchWith with a failing start succeeded")
		}
		skip, flagged := "", false
		for i, arg := range got {
			if arg == "--ring-skip" && i+1 < len(got) {
				skip, flagged = got[i+1], true
			}
		}
		if skip != want || flagged != (want != "") {
			t.Fatalf("--ring-skip = %q (flagged %v), want %q (args %q)", skip, flagged, want, got)
		}
	}
}

func TestLaunchRingPulse(t *testing.T) {
	for _, want := range []string{"", `{"type":"activity"}`} {
		var got []string
		applies := false
		m := New(Options{
			Dir:       testHoldersDir(t),
			Python:    "python3",
			breakaway: &applies,
			start: func(exe string, args []string, cwd string, breakaway bool) (*exec.Cmd, error) {
				got = args
				return nil, errors.New("not started")
			},
		})
		t.Cleanup(m.Close)
		if _, err := m.historicalLaunchWith(LaunchSpec{RingPulse: want}); err == nil {
			t.Fatal("LaunchWith with a failing start succeeded")
		}
		pulse, flagged := "", false
		for i, arg := range got {
			if arg == "--ring-pulse" && i+1 < len(got) {
				pulse, flagged = got[i+1], true
			}
		}
		if pulse != want || flagged != (want != "") {
			t.Fatalf("--ring-pulse = %q (flagged %v), want %q (args %q)", pulse, flagged, want, got)
		}
	}
}

// TestAttachSpeaksTheHoldersOlderProtocol pins version tolerance from the
// daemon's side: arbitrary advertised version jumps still attach to v1,
// speaking the holder's version.
func TestAttachSpeaksTheHoldersOlderProtocol(t *testing.T) {
	dir := testHoldersDir(t)
	desc, _ := launchWithChild(t, dir)
	old := protocolVersion
	for _, version := range []int{2, 3, 50, 999} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			protocolVersion = version
			defer func() { protocolVersion = old }()

			client, info, err := Attach(context.Background(), desc, nil)
			if err != nil {
				t.Fatalf("Attach from a daemon one version ahead: %v", err)
			}
			defer client.Close()
			if info.Protocol != old || desc.Protocol != old {
				t.Fatalf("spoken protocol = %d (descriptor %d), want the holder's %d", info.Protocol, desc.Protocol, old)
			}
			if status, err := client.Status(); err != nil || status.Child.State != "running" {
				t.Fatalf("Status over the older protocol = %+v, %v", status, err)
			}
		})
	}
}

// TestStagedScriptsNoLiveHolderRunsArePrunedAtStart pins the staged script
// cleanup: at daemon start a script that no live holder's descriptor names
// is removed, while the embedded script's copy, a script a live holder
// runs, and a freshly staged one stay.
func TestStagedScriptsNoLiveHolderRunsArePrunedAtStart(t *testing.T) {
	dir := testHoldersDir(t)
	current, err := historicalStageScript(dir)
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Dir(current)
	const liveHash = "1111111111111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	inUse := filepath.Join(binDir, stagedScriptName(liveHash))
	stale := filepath.Join(binDir, stagedScriptName("2222222222222222"))
	fresh := filepath.Join(binDir, stagedScriptName("3333333333333333"))
	other := filepath.Join(binDir, "notes.txt")
	long := time.Now().Add(-time.Hour)
	for _, path := range []string{inUse, stale, fresh, other} {
		if err := os.WriteFile(path, []byte("# staged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if path != fresh {
			if err := os.Chtimes(path, long, long); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Chtimes(current, long, long); err != nil {
		t.Fatal(err)
	}
	// A live holder from an older build: its process is alive (this test's
	// own), its endpoint does not answer, and its descriptor names the
	// script it runs.
	holderDir := filepath.Join(dir, "older")
	if err := os.MkdirAll(holderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := processStartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	ticks, err := processStartTicks(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	desc, _ := json.Marshal(Descriptor{Schema: 1, ID: "older", PID: os.Getpid(), Port: closedPort(t), Token: "t", Protocol: 1, StartedAt: float64(self.UnixNano()) / 1e9, StartTicks: ticks, ScriptHash: liveHash})
	if err := os.WriteFile(filepath.Join(holderDir, descriptorName), desc, 0o600); err != nil {
		t.Fatal(err)
	}

	m := New(Options{Dir: dir, RescanInterval: time.Hour})
	go m.Run()
	defer m.Close()
	waitFor(t, "the stale script to be pruned", func() bool {
		_, err := os.Stat(stale)
		return os.IsNotExist(err)
	})
	for _, path := range []string{current, inUse, fresh, other} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was removed: %v", filepath.Base(path), err)
		}
	}
	if holders := m.List().Holders; len(holders) != 1 || holders[0].Attached || holders[0].Cause != CauseNoAnswer {
		t.Errorf("holders = %+v, want the older holder unattached with no answer", holders)
	}
}

// TestScriptIsStagedUnderItsContentHash pins staging: the embedded script
// lands under a name taken from its content, an intact copy is reused
// rather than rewritten, and a damaged copy is replaced.
func TestScriptIsStagedUnderItsContentHash(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	path, err := historicalStageScript(dir)
	if err != nil {
		t.Fatalf("StageScript: %v", err)
	}
	sum := sha256.Sum256(script)
	want := filepath.Join(dir, scriptDirName, "holder-"+hex.EncodeToString(sum[:])[:16]+".py")
	if path != want {
		t.Fatalf("staged at %s, want %s", path, want)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, script) {
		t.Fatalf("staged content differs from the embedded script (%v)", err)
	}
	long := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, long, long); err != nil {
		t.Fatal(err)
	}
	if again, err := historicalStageScript(dir); err != nil || again != path {
		t.Fatalf("second StageScript = %s, %v", again, err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(long) {
		t.Fatalf("an intact staged copy was rewritten")
	}
	if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := historicalStageScript(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, script) {
		t.Fatalf("a damaged staged copy was not replaced")
	}
}

// TestAConsumersReplayIsNoLoss pins what a consumer of the manager's events
// gets beside the manager's own bookkeeping: a sink added after New receives
// the holders' events beside the one New was given, RingBytes sizes a new holder's ring, and a replay the
// consumer asks for from a sequence the ring has dropped reports the gap to
// the sink without counting records lost, since the manager had received
// them all.
func TestAConsumersReplayIsNoLoss(t *testing.T) {
	dir := testHoldersDir(t)
	given := newCollector()
	m := testManager(t, dir, given, func(o *Options) { o.RingBytes = 512 })
	sink := newCollector()
	m.AddSink(sink)
	id, err := m.historicalLaunch(json.RawMessage(`{"kind":"test"}`))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// Drive output by input rather than waiting for 201 scheduled ticks.
	// Await each record before producing the next: an unpaced burst could
	// overrun the live reader as well as the ring and genuinely lose records.
	child, err := m.Client(id).Spawn(SpawnSpec{Argv: []string{testPython(t), "-c", `
import sys
for line in sys.stdin:
    print(line, end="", flush=True)
`}, Mode: "pipe"})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if child.State != "running" || child.PID <= 0 {
		t.Fatalf("spawned child = %+v, want it running", child)
	}
	const records = 201
	for n := 1; n <= records; n++ {
		if err := m.Client(id).Input([]byte("tick\n"), false); err != nil {
			t.Fatalf("Input: %v", err)
		}
		waitFor(t, "the requested record to reach the sink", func() bool { return len(sink.seqs(id)) >= n })
	}
	// The payload alone exceeds 512 bytes; Replay below verifies that
	// records really left the ring after every one reached the live sink.
	if seqs := sink.seqs(id); len(seqs) != records || !contiguousFrom(seqs, 1) {
		t.Fatalf("the sink's sequences = %v..., want 1..%d without holes", seqs[:min(len(seqs), 8)], records)
	}
	if seqs := given.seqs(id); len(seqs) != records || !contiguousFrom(seqs, 1) {
		t.Errorf("the sink New was given received sequences %v, want 1..%d without holes", seqs, records)
	}
	lost := func() uint64 {
		for _, h := range m.List().Holders {
			if h.ID == id {
				return h.Lost
			}
		}
		t.Fatalf("holder %s is not listed", id)
		return 0
	}
	if n := lost(); n != 0 {
		t.Fatalf("before the replay the holder has lost %d records, want none", n)
	}
	first, _, err := m.Client(id).Replay(1)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if first <= 1 {
		t.Fatalf("the ring's first sequence after %d records in 512 bytes = %d, want the ring to have dropped records", records, first)
	}
	waitFor(t, "the replay's gap to reach the sink", func() bool {
		for _, ev := range sink.snapshot(id) {
			if ev.Event == "gap" && ev.From == 1 && ev.To == first {
				return true
			}
		}
		return false
	})
	if n := lost(); n != 0 {
		t.Errorf("after a consumer's replay the holder has lost %d records, want none: the manager received them all", n)
	}
}

// TestSpawnHTTP2CaptureFiltersStderr: a spawn's HTTP2Capture reaches a real
// holder, which keeps framer summaries in the capture file and every Go
// HTTP/2 debug line out of the records the daemon receives; ordinary stderr
// still arrives. The trace text is synthetic. The child's stderr is
// reconfigured to LF: Python's text-mode stderr writes "\r\n" for "\n" on
// Windows, and the holder relays the child's bytes as written.
func TestSpawnHTTP2CaptureFiltersStderr(t *testing.T) {
	dir := testHoldersDir(t)
	sink := newCollector()
	m := testManager(t, dir, sink)
	id, err := m.historicalLaunch(json.RawMessage(`{"kind":"test"}`))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	capture := filepath.Join(t.TempDir(), "frames.log")
	child := `
import sys
sys.stderr.reconfigure(newline="\n")
sys.stderr.write("plain before\n")
sys.stderr.write("2026/11/22 12:00:00 http2: Transport encoding header \"authorization\" = \"Bearer SECRET\"\n")
sys.stderr.write("2026/11/22 12:00:00 http2: Framer 0xc0001: wrote HEADERS flags=END_HEADERS stream=1 len=300\n")
sys.stderr.write("http2: Framer 0xc0001: read DATA stream=1 len=20 data=\"SECRET reply\"\n")
sys.stderr.write("plain after\n")
sys.stderr.flush()
`
	if _, err := m.Client(id).Spawn(SpawnSpec{Argv: []string{testPython(t), "-c", child}, Mode: "pipe", HTTP2Capture: &HTTP2Capture{Path: capture, MaxBytes: 1 << 20}}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	waitFor(t, "the child's exit record", func() bool {
		for _, ev := range sink.snapshot(id) {
			if ev.Event == "exit" {
				return true
			}
		}
		return false
	})
	if got := sink.output(id); got != "plain before\nplain after\n" {
		t.Fatalf("records = %q, want only the plain stderr lines", got)
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		_, rest, _ := strings.Cut(line, " ")
		kept = append(kept, rest)
	}
	want := []string{"Framer 0xc0001: wrote HEADERS flags=END_HEADERS stream=1 len=300", "Framer 0xc0001: read DATA stream=1 len=20"}
	if !slices.Equal(kept, want) || strings.Contains(string(data), "SECRET") {
		t.Fatalf("capture = %q, want %q", data, want)
	}
}

// The daemon's cutoff marker goes through the holder's capture, which is
// the file's only writer; a child spawned without a capture gets none.
func TestCaptureNoteWritesThroughTheHolderCapture(t *testing.T) {
	dir := testHoldersDir(t)
	sink := newCollector()
	m := testManager(t, dir, sink)
	child := "import sys\nprint('ready', flush=True)\nsys.stdin.read()\n"
	for _, withCapture := range []bool{true, false} {
		id, err := m.historicalLaunch(json.RawMessage(`{"kind":"test"}`))
		if err != nil {
			t.Fatalf("Launch: %v", err)
		}
		capture := filepath.Join(t.TempDir(), "frames.log")
		spec := SpawnSpec{Argv: []string{testPython(t), "-c", child}, Mode: "pipe"}
		if withCapture {
			spec.HTTP2Capture = &HTTP2Capture{Path: capture, MaxBytes: 1 << 20}
		}
		c := m.Client(id)
		if _, err := c.Spawn(spec); err != nil {
			t.Fatalf("spawn: %v", err)
		}
		waitFor(t, "the child's ready line", func() bool { return strings.Contains(sink.output(id), "ready") })
		captured, err := c.CaptureNote("ws: headerless cutoff boundary=b cutoff=c")
		if err != nil || captured != withCapture {
			t.Fatalf("capture %v: CaptureNote = %v, %v", withCapture, captured, err)
		}
		data, err := os.ReadFile(capture)
		switch {
		case withCapture && (err != nil || !strings.HasSuffix(string(data), " ws: headerless cutoff boundary=b cutoff=c\n")):
			t.Fatalf("capture = %q, %v", data, err)
		case !withCapture && !os.IsNotExist(err):
			t.Fatalf("a child without a capture got a file: %q, %v", data, err)
		}
		if err := c.Input(nil, true); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLaunchThatFailsToAttachReturnsTheHolderID: a holder that registered
// but could not be attached runs on, so LaunchWith's failure names it and
// the caller can stop it.
func TestLaunchThatFailsToAttachReturnsTheHolderID(t *testing.T) {
	python := testPython(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	var started string
	applies := false
	holders := testHoldersDir(t)
	m := New(Options{
		Dir:       holders,
		Python:    python,
		breakaway: &applies,
		start: func(exe string, args []string, cwd string, breakaway bool) (*exec.Cmd, error) {
			var dir string
			for i := 0; i+1 < len(args); i++ {
				switch args[i] {
				case "--dir":
					dir = args[i+1]
				case "--id":
					started = args[i+1]
				}
			}
			// A process that registers a port nothing answers on.
			cmd := exec.Command(python, "-c", "import time; time.sleep(60)")
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			// This child is no group leader, so the harness's Unix group kill
			// misses it: kill it here. Then join the harness's own Wait signal:
			// Windows TerminateProcess is asynchronous, and a still-terminating
			// PID would otherwise reach the harness's taskkill and fail it
			// (exit 128, process not found).
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				value, ok := testHolderRuns.Load(holders)
				if !ok {
					return
				}
				runs := value.(*testHolderRunSet)
				runs.mu.Lock()
				var done <-chan struct{}
				for _, run := range runs.runs {
					if run.pid == cmd.Process.Pid {
						done = run.done
					}
				}
				runs.mu.Unlock()
				if done != nil {
					wstestutil.WaitSignal(t, "killed unattachable holder Wait completion", done)
				}
			})
			raw, _ := json.Marshal(Descriptor{Schema: 1, ID: started, PID: cmd.Process.Pid, Port: port, Token: "t", Protocol: protocolVersion})
			if err := os.WriteFile(filepath.Join(dir, descriptorName), raw, 0o600); err != nil {
				_ = cmd.Process.Kill()
				return nil, err
			}
			return cmd, nil
		},
	})
	t.Cleanup(m.Close)
	id, err := m.historicalLaunchWith(LaunchSpec{})
	if err == nil {
		t.Fatal("LaunchWith with a holder that does not answer succeeded")
	}
	if id == "" || id != started {
		t.Fatalf("LaunchWith's failure named holder %q, want %q (%v)", id, started, err)
	}
}

// TestScanReportsADescriptorItCouldNotRead: a holder directory whose
// descriptor does not read (and is too fresh to clear as an orphan) may
// hold a running holder, so the listing says it is incomplete until a scan
// reads every registration again.
func TestScanReportsADescriptorItCouldNotRead(t *testing.T) {
	dir := testHoldersDir(t)
	m := testManager(t, dir, nil)
	m.Scan()
	if m.List().Incomplete {
		t.Fatal("an empty holders directory listed as incomplete")
	}
	holderDir := filepath.Join(dir, "unreadable")
	if err := os.MkdirAll(holderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(holderDir, descriptorName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	if !m.List().Incomplete {
		t.Fatal("a scan that could not read a holder's descriptor listed as complete")
	}
	if err := os.RemoveAll(holderDir); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	if m.List().Incomplete {
		t.Fatal("a scan that read every descriptor still listed as incomplete")
	}
}

// TestScanKeepsAnAgedDirectoryWhoseDescriptorDoesNotRead: past the orphan
// grace, a holder directory with no descriptor is cleared and the listing
// is complete, but one whose descriptor exists and does not parse may still
// belong to a live holder: it stays, and the listing stays incomplete.
func TestScanKeepsAnAgedDirectoryWhoseDescriptorDoesNotRead(t *testing.T) {
	dir := testHoldersDir(t)
	long := time.Now().Add(-2 * orphanDirGrace)
	empty := filepath.Join(dir, "empty")
	corrupt := filepath.Join(dir, "corrupt")
	for _, d := range []string{empty, corrupt} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(corrupt, descriptorName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{empty, corrupt} {
		if err := os.Chtimes(d, long, long); err != nil {
			t.Fatal(err)
		}
	}
	m := testManager(t, dir, nil)
	m.Scan()
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Errorf("the aged directory with no descriptor was not cleared: %v", err)
	}
	if _, err := os.Stat(corrupt); err != nil {
		t.Errorf("the aged directory whose descriptor does not read was removed: %v", err)
	}
	if !m.List().Incomplete {
		t.Error("a scan that could not read an existing descriptor listed as complete")
	}
	if err := os.RemoveAll(corrupt); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	if m.List().Incomplete {
		t.Error("a scan with only cleared orphans still listed as incomplete")
	}
}

// TestStopOfAnUnknownHolderSaysWhetherTheCensusWasComplete: an id the index
// lacks is absent for certain only when the last scan read every
// registration; otherwise the answer, taken with the lookup, says the holder
// may still run, and it stays that answer after a later scan completes.
func TestStopOfAnUnknownHolderSaysWhetherTheCensusWasComplete(t *testing.T) {
	dir := testHoldersDir(t)
	m := testManager(t, dir, nil)
	m.Scan()
	err := m.Stop("nobody")
	if !errors.Is(err, ErrUnknownHolder) || errors.Is(err, ErrUnknownHolderIncomplete) {
		t.Fatalf("a stop under a complete census = %v", err)
	}
	holderDir := filepath.Join(dir, "unreadable")
	if err := os.MkdirAll(holderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(holderDir, descriptorName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	err = m.Stop("nobody")
	if !errors.Is(err, ErrUnknownHolder) || !errors.Is(err, ErrUnknownHolderIncomplete) {
		t.Fatalf("a stop under an incomplete census = %v", err)
	}
	if err := os.RemoveAll(holderDir); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	if err := m.Stop("nobody"); !errors.Is(err, ErrUnknownHolder) || errors.Is(err, ErrUnknownHolderIncomplete) {
		t.Fatalf("a stop after a complete scan = %v", err)
	}
}
