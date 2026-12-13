package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// gatedSink stands in for a consumer that cannot take a child's output yet,
// such as a rejoined worker waiting for post-scan replay admission: while
// block is set, the child's first output event waits on gate.
type gatedSink struct {
	id          string
	block       atomic.Bool
	gate        chan struct{}
	blocked     chan struct{}
	once        sync.Once
	releaseOnce sync.Once
	mu          sync.Mutex
	out         map[string]*strings.Builder
}

func newGatedSink(id string) *gatedSink {
	return &gatedSink{id: id, gate: make(chan struct{}), blocked: make(chan struct{}), out: map[string]*strings.Builder{}}
}

func (s *gatedSink) release() {
	s.block.Store(false)
	s.releaseOnce.Do(func() { close(s.gate) })
}

func (s *gatedSink) HolderEvent(id string, e wsholder.Event) {
	if e.Event != "output" {
		return
	}
	if id == s.id && s.block.Load() {
		s.once.Do(func() { close(s.blocked) })
		<-s.gate
	}
	s.mu.Lock()
	b := s.out[id]
	if b == nil {
		b = &strings.Builder{}
		s.out[id] = b
	}
	b.Write(e.Data)
	s.mu.Unlock()
}

func (s *gatedSink) output(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.out[id]; b != nil {
		return b.String()
	}
	return ""
}

func (s *gatedSink) waitOutput(t *testing.T, what, id, want string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		got := s.output(id)
		return got == want, fmt.Sprintf("got %d bytes, want %d: %q", len(got), len(want), tail(got))
	})
}

func tail(s string) string {
	if len(s) > 80 {
		return "..." + s[len(s)-80:]
	}
	return s
}

func entryOf(h *Hub, id string) *entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.entries[id]
}

// floodGated writes more lines than the child's queue holds behind a stalled
// consumer and waits until the hub records the overflow.
func floodGated(t *testing.T, h *Hub, p *process, id string, lines int) string {
	t.Helper()
	var want strings.Builder
	for i := 0; i < lines; i++ {
		line := fmt.Sprintf("line-%03d\n", i)
		want.WriteString(line)
		if _, err := p.write.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	e := entryOf(h, id)
	wstestutil.Wait(t, "child queue overflow", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.resyncPending, fmt.Sprintf("queued %d", len(e.queue))
	})
	return want.String()
}

func requireSharedConnection(t *testing.T, h *Hub, g *generation, client *core.Client) {
	t.Helper()
	h.mu.Lock()
	current := g.clients[harnessRole]
	h.mu.Unlock()
	if current != client || client.Err() != nil {
		t.Fatalf("shared Core connection replaced or closed: same=%v err=%v", current == client, client.Err())
	}
}

// A consumer that stalls on one child (a rejoined worker before replay
// admission) must neither block Scan nor close the connection every sibling
// shares; once it drains, the child's stream resumes without loss or repeats.
func TestStalledChildOverflowSurvivesScanWithoutClosingConnection(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	s.block.Store(true)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	want := floodGated(t, h, p, id, 150)

	scanned := make(chan struct{})
	go func() { h.Scan(); close(scanned) }()
	wstestutil.WaitSignal(t, "Scan returns while a child's consumer is stalled", scanned)
	requireSharedConnection(t, h, g, client)
	if h.Snapshot().Incomplete {
		t.Fatal("a stalled consumer made the census incomplete")
	}

	s.release()
	s.waitOutput(t, "stalled child's stream resumes in order", id, want)
	requireSharedConnection(t, h, g, client)
}

func TestStalledChildOverflowDoesNotDisconnectSibling(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	stalled := reserve(t, h, g, "agent-worker")
	s := newGatedSink(stalled)
	t.Cleanup(s.release)
	s.block.Store(true)
	h.AddSink(s)
	spawn(t, h, stalled)
	ps := <-processes
	sibling := reserve(t, h, g, "lead")
	spawn(t, h, sibling)
	pl := <-processes

	want := floodGated(t, h, ps, stalled, 150)
	if _, err := pl.write.Write([]byte("sibling\n")); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "sibling keeps receiving", sibling, "sibling\n")
	requireSharedConnection(t, h, g, client)

	s.release()
	s.waitOutput(t, "stalled child resumes", stalled, want)
	if _, err := pl.write.Write([]byte("after\n")); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "sibling still attached", sibling, "sibling\nafter\n")
	requireSharedConnection(t, h, g, client)
}

// Records queued before a Replay request must not make deliver discard the
// replayed records (the cursor is fenced per request, never reset).
func TestReplayAfterQueuedRecordsDeliversReplay(t *testing.T) {
	h, _, _, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	for _, line := range []string{"1\n", "2\n", "3\n"} {
		if _, err := p.write.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	s.waitOutput(t, "initial records", id, "1\n2\n3\n")

	s.block.Store(true)
	if _, err := p.write.Write([]byte("4\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "consumer stalled on record 4", s.blocked)
	if _, err := p.write.Write([]byte("5\n")); err != nil {
		t.Fatal(err)
	}
	e := entryOf(h, id)
	wstestutil.Wait(t, "record 5 queued behind the stalled delivery", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(e.queue) > 0, "queue empty"
	})
	if err := h.Replay(id); err != nil {
		t.Fatal(err)
	}
	s.release()
	s.waitOutput(t, "queued records then the full replay", id, "1\n2\n3\n4\n5\n1\n2\n3\n4\n5\n")
	if _, err := p.write.Write([]byte("6\n")); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "live records after the replay", id, "1\n2\n3\n4\n5\n1\n2\n3\n4\n5\n6\n")
}

func epochOf(h *Hub, e *entry) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return e.status.AttachmentEpoch
}

func waitInput(t *testing.T, p *process, want string) {
	t.Helper()
	wstestutil.Wait(t, "input "+want, func() (bool, string) {
		p.input.mu.Lock()
		defer p.input.mu.Unlock()
		return string(p.input.data) == want, string(p.input.data)
	})
}

// A census that listed a child before Spawn attached it waits on transportMu;
// after Spawn it must keep Spawn's attachment instead of replacing the epoch
// the spawner's first input ("initialize") is about to use.
func TestCensusAttachKeepsSpawnAttachment(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	spawned := epochOf(h, e)
	if spawned == 0 {
		t.Fatal("Spawn left no attachment")
	}
	// The census decision was taken before Spawn set the attachment.
	ctx, cancel := callContext()
	defer cancel()
	if err := h.attach(ctx, e, client, 1, false); err != nil {
		t.Fatal(err)
	}
	h.Scan()
	if got := epochOf(h, e); got != spawned {
		t.Fatalf("census replaced Spawn's attachment epoch %d with %d", spawned, got)
	}
	if err := h.Input(id, []byte("initialize\n"), false); err != nil {
		t.Fatal(err)
	}
	waitInput(t, p, "initialize\n")
}

// Fresh spawns and their first writes run against continuous rescans: no
// census may attach a child Spawn already attached, so no first input is
// refused with "attachment epoch was replaced".
func TestConcurrentScanSpawnWriteKeepsAttachment(t *testing.T) {
	h, _, _, g, processes, specs := fixture(t, nil)
	stop := make(chan struct{})
	scanned := make(chan struct{})
	var stopOnce sync.Once
	stopScanner := func() {
		stopOnce.Do(func() { close(stop) })
		wstestutil.WaitSignal(t, "scanner stopped", scanned)
	}
	go func() {
		defer close(scanned)
		for {
			select {
			case <-stop:
				return
			default:
				h.Scan()
			}
		}
	}()
	t.Cleanup(stopScanner)
	for i := 0; i < 24; i++ {
		kind := []string{"agent-worker", "lead"}[i%2]
		id := reserve(t, h, g, kind)
		spawn(t, h, id)
		p := <-processes
		<-specs
		e := entryOf(h, id)
		spawned := epochOf(h, e)
		for j := 0; j < 3; j++ {
			if err := h.Input(id, []byte("initialize\n"), false); err != nil {
				t.Fatalf("child %d input %d after spawn: %v", i, j, err)
			}
		}
		waitInput(t, p, "initialize\ninitialize\ninitialize\n")
		if got := epochOf(h, e); got != spawned {
			t.Fatalf("child %d: a rescan replaced Spawn's epoch %d with %d", i, spawned, got)
		}
	}
	stopScanner()
}

// An operation that read the epoch before this hub reattached the child on
// the same connection (resync) retries with the new epoch; an attachment
// taken by another connection still refuses it.
func TestOperationsFollowOwnReattachOnly(t *testing.T) {
	h, svc, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)
	stale := epochOf(h, e)
	ctx, cancel := callContext()
	defer cancel()
	if err := h.attach(ctx, e, client, 1, true); err != nil {
		t.Fatal(err)
	}
	if epochOf(h, e) <= stale {
		t.Fatal("reattach kept the epoch")
	}
	err := h.withEpoch(e, client, stale, func(epoch uint64) error {
		_, err := client.Stdin(ctx, e.raw, epoch, []byte("after resync\n"), false)
		return err
	})
	if err != nil {
		t.Fatalf("stale epoch after own reattach: %v", err)
	}
	waitInput(t, p, "after resync\n")

	other, err := core.Dial(context.Background(), svc.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Attach(ctx, e.raw, 1); err != nil {
		t.Fatal(err)
	}
	var refused *core.Error
	if err := h.Input(id, []byte("foreign\n"), false); !errors.As(err, &refused) || refused.Code != "detached" {
		t.Fatalf("input after a foreign attachment: %v", err)
	}
}

func TestPersistExitWithoutClientReportsDetached(t *testing.T) {
	h := &Hub{}
	e := &entry{id: "gc-fixture", generation: &generation{}, exitSeen: true, status: core.Status{State: "exited", Exit: &core.ExitStatus{Code: 1}}}
	err := h.persistExit(e)
	if !errors.Is(err, wsholder.ErrDetached) || !errors.Is(e.persistErr, wsholder.ErrDetached) {
		t.Fatalf("persistExit without client: err=%v recorded=%v", err, e.persistErr)
	}
}

// Run's legacy exit hooks consult the hub listing (persistHolderExit), so Core
// discovery has to finish before the first legacy scan cleans up a holder.
func TestRunDiscoversCoreBeforeLegacyExitHooks(t *testing.T) {
	h, _, _, g, processes, _ := fixture(t, nil)
	coreID := reserve(t, h, g, "lead")
	spawn(t, h, coreID)
	<-processes

	// A finished process's PID stands in for a dead legacy holder.
	dead := exec.Command(os.Args[0], "-test.run=^$")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	legacyDir := t.TempDir()
	desc := wsholder.Descriptor{ID: "legacy1", PID: dead.Process.Pid, Port: 1, Token: "token", Session: json.RawMessage(`{"kind":"lead","reply_id":"fixture"}`)}
	if err := os.Mkdir(filepath.Join(legacyDir, desc.ID), 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(desc)
	if err := os.WriteFile(filepath.Join(legacyDir, desc.ID, "descriptor.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	var second *Hub
	hooked := make(chan struct{})
	var listed atomic.Bool
	var once sync.Once
	legacy := wsholder.New(wsholder.Options{Dir: legacyDir, OnExit: func(d wsholder.Descriptor, _ wsholder.Exit) error {
		if d.ID != desc.ID {
			return nil
		}
		for _, info := range second.Snapshot().Holders {
			if info.ID == coreID {
				listed.Store(true)
			}
		}
		once.Do(func() { close(hooked) })
		return nil
	}})
	second = New(Options{Legacy: legacy, Core: h.opts.Core})
	ran := make(chan struct{})
	go func() { second.Run(); close(ran) }()
	wstestutil.WaitSignal(t, "legacy exit hook", hooked)
	second.Close()
	wstestutil.WaitSignal(t, "Run returns", ran)
	if !listed.Load() {
		t.Fatal("legacy exit hook ran before Core discovery listed the Core child")
	}
}

// Regression for rocking-kinsman-upheld: when resync's reattach fails while the
// shared client stays open, needsReattach must survive Status refreshes and
// force the next census to reattach so queued/future output and exit never hang.
func TestFailedResyncNeedsReattachSurvivesStatusRefreshAndRecoversOnScan(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	s.block.Store(true)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)

	failedOnce := make(chan struct{})
	var failCount atomic.Int32
	h.attachForResync = func(ctx context.Context, target *entry, c *core.Client, from uint64) error {
		if failCount.Add(1) == 1 {
			close(failedOnce)
			return context.DeadlineExceeded
		}
		return h.attach(ctx, target, c, from, true)
	}

	want := floodGated(t, h, p, id, 150)
	initialEpoch := epochOf(h, e)
	s.release()
	wstestutil.WaitSignal(t, "resync attach failed once", failedOnce)
	wstestutil.Wait(t, "needsReattach recorded after failed resync", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.needsReattach && h.incomplete, fmt.Sprintf("needsReattach=%v incomplete=%v", e.needsReattach, h.incomplete)
	})
	requireSharedConnection(t, h, g, client)

	// A Status refresh returns the server's non-zero AttachmentEpoch; it must
	// never clear needsReattach or mark the child attached.
	if _, err := h.Status(id); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	stillNeeds := e.needsReattach
	h.mu.Unlock()
	if !stillNeeds {
		t.Fatal("Status refresh cleared needsReattach")
	}
	for _, info := range h.Snapshot().Holders {
		if info.ID == id && info.Attached {
			t.Fatal("Snapshot reported child attached while needsReattach is set")
		}
	}

	// Write one more line and finish the child; Scan/census must reattach on a
	// newer epoch and deliver every remaining record and the exit.
	tailLine := "after-failed-resync\n"
	if _, err := p.write.Write([]byte(tailLine)); err != nil {
		t.Fatal(err)
	}
	p.finish()

	h.Scan()
	wstestutil.WaitSignal(t, "recovered child exit delivered", e.exitDelivered)
	s.waitOutput(t, "recovered child output complete without loss", id, want+tailLine)
	if got := epochOf(h, e); got <= initialEpoch {
		t.Fatalf("Scan did not advance attachment epoch after needsReattach: initial=%d got=%d", initialEpoch, got)
	}
	requireSharedConnection(t, h, g, client)
}

// Regression for track-hunger-rebound: a Core Replay requested while the child
// is overflowed must not be dropped by the old epoch's overflow filter; after
// the stalled queue drains, resync must reattach from the requested sequence on
// a fresh epoch and rewind the delivery cursor.
func TestCoreReplayDuringOverflowDeliversRequestedRangeAfterResync(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	s.block.Store(true)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)

	want := floodGated(t, h, p, id, 150)

	// Install a late sink while the child is already overflowed and request a
	// full Core replay from the start.
	late := newGatedSink("")
	h.AddSink(late)
	if err := h.Replay(id); err != nil {
		t.Fatal(err)
	}
	// Release the stalled sink so queued records drain and resync reattaches
	// from the requested replay origin on a fresh epoch. Like
	// TestReplayAfterQueuedRecordsDeliversReplay, already-queued live records
	// drain first, followed by the complete replayed range (including line-000
	// which predated the late sink).
	s.release()
	wstestutil.Wait(t, "late sink received full replayed range after overflow resync", func() (bool, string) {
		got := late.output(id)
		return strings.HasSuffix(got, want), fmt.Sprintf("got %d bytes (want suffix %d): %q", len(got), len(want), tail(got))
	})
	if _, err := p.write.Write([]byte("live-after-replay\n")); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "late sink receives live output after replay", func() (bool, string) {
		got := late.output(id)
		suffix := want + "live-after-replay\n"
		return strings.HasSuffix(got, suffix), fmt.Sprintf("got %d bytes: %q", len(got), tail(got))
	})
	wstestutil.Wait(t, "replay barrier cleared", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.replay == nil, fmt.Sprintf("replay=%+v", e.replay)
	})
	requireSharedConnection(t, h, g, client)
}

// Regression for empty/forward Core ReplayFrom: when ReplayFrom requests the
// next unseen sequence (no record <= e.seq emitted), replay_done must clear the
// replay barrier so a later queue overflow resumes from last-delivered+1
// instead of rewinding and duplicating already-delivered output.
func TestCoreEmptyForwardReplayClearsBarrierBeforeSubsequentOverflow(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)

	var initial strings.Builder
	for i := 0; i < 100; i++ {
		line := fmt.Sprintf("init-%03d\n", i)
		initial.WriteString(line)
		if _, err := p.write.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	s.waitOutput(t, "initial 100 lines delivered", id, initial.String())
	ctx, cancel := callContext()
	st, err := client.Status(ctx, e.raw)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if st.NextSeq <= 1 {
		t.Fatalf("expected non-empty output sequence after initial writes, NextSeq=%d", st.NextSeq)
	}
	deliveredSeq := st.NextSeq - 1
	wstestutil.Wait(t, "hub cursor advanced to final initial sequence", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.seq == deliveredSeq, fmt.Sprintf("seq=%d want=%d", e.seq, deliveredSeq)
	})

	// Request an empty/forward replay starting right after the last delivered
	// sequence. No rewind record <= e.seq will be emitted; replay_done alone
	// must clear e.replay.
	if err := h.ReplayFrom(id, deliveredSeq+1); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "empty forward replay barrier cleared at replay_done", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.replay == nil, fmt.Sprintf("replay=%+v", e.replay)
	})

	// Emit and deliver newer live output past deliveredSeq+1, then stall and
	// trigger a queue overflow. Resync must resume from last-delivered+1 with
	// zero rewind or duplication of afterLive.
	afterLive := "after-empty-1\nafter-empty-2\nafter-empty-3\n"
	if _, err := p.write.Write([]byte(afterLive)); err != nil {
		t.Fatal(err)
	}
	s.waitOutput(t, "live output after empty replay delivered", id, initial.String()+afterLive)

	s.block.Store(true)
	flooded := floodGated(t, h, p, id, 150)
	s.release()

	want := initial.String() + afterLive + flooded
	s.waitOutput(t, "overflow after empty replay resumes without rewind or duplication", id, want)
	requireSharedConnection(t, h, g, client)
}

// Regression for same-(epoch, fence) replay collision while a sink is stalled:
// Replay A's queued replay_done(ToSeq=6) must not clear Replay B's barrier even
// when both share the same AttachmentEpoch and NextSeq fence, so a late sink
// added before Replay B receives the full replayed range including record 1.
func TestCoreConsecutiveSameFenceReplaysWhileSinkStalled(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "agent-worker")
	s := newGatedSink(id)
	t.Cleanup(s.release)
	h.AddSink(s)
	spawn(t, h, id)
	p := <-processes
	e := entryOf(h, id)

	// Write 5 separate records (seq 1..5) and wait after each so they do not
	// coalesce in the OS pipe and e.seq reaches 5.
	records := []string{"r1\n", "r2\n", "r3\n", "r4\n", "r5\n"}
	var initial strings.Builder
	for i, line := range records {
		initial.WriteString(line)
		if _, err := p.write.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		s.waitOutput(t, fmt.Sprintf("initial record %d delivered", i+1), id, initial.String())
		wantSeq := uint64(i + 1)
		wstestutil.Wait(t, fmt.Sprintf("cursor reached seq %d", wantSeq), func() (bool, string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return e.seq == wantSeq, fmt.Sprintf("seq=%d want=%d", e.seq, wantSeq)
		})
	}

	// Block the existing sink on Replay A's first replayed record (seq 1), and
	// wait until Replay A's records 2..5 and replay_done(ToSeq=6) are queued
	// behind it without overflowing the queue.
	s.block.Store(true)
	if err := h.ReplayFrom(id, 1); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "existing sink blocked on Replay A record 1", s.blocked)
	wstestutil.Wait(t, "Replay A records 2..5 and replay_done queued", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(e.queue) == 5 && !e.resyncPending, fmt.Sprintf("queued=%d resync=%v", len(e.queue), e.resyncPending)
	})

	// Add a late sink and issue Replay B from seq 1 with the exact same
	// (epoch, fence=6) while the first sink is still blocked.
	late := newGatedSink("")
	h.AddSink(late)
	if err := h.ReplayFrom(id, 1); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "Replay B records 1..5 and replay_done queued after Replay A", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(e.queue) == 11 && !e.resyncPending, fmt.Sprintf("queued=%d resync=%v", len(e.queue), e.resyncPending)
	})

	// Unblock delivery: Replay A's records 2..5 drain first, its replay_done
	// must NOT clear Replay B's barrier, and Replay B delivers the full 1..5
	// range (including record 1) to the late sink before clearing e.replay.
	s.release()
	wantLate := "r2\nr3\nr4\nr5\nr1\nr2\nr3\nr4\nr5\n"
	late.waitOutput(t, "late sink received Replay B full range including record 1", id, wantLate)
	wstestutil.Wait(t, "Replay B barrier cleared at its own replay_done", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return e.replay == nil, fmt.Sprintf("replay=%+v", e.replay)
	})

	if _, err := p.write.Write([]byte("live-after-b\n")); err != nil {
		t.Fatal(err)
	}
	late.waitOutput(t, "late sink continues receiving live output after Replay B", id, wantLate+"live-after-b\n")
	requireSharedConnection(t, h, g, client)
}

// Regression for proud-eraser-nemeses: closing the Hub must promptly cancel an
// in-flight initial scan in Run, and Run's initial scan must obey its separate
// timeout so a hung Core endpoint cannot indefinitely block Legacy.Run.
func TestRunInitialScanCancelsOnHubCloseAndRespectsTimeout(t *testing.T) {
	writeHungCoreRecord := func(t *testing.T) (string, chan struct{}) {
		t.Helper()
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		accepted := make(chan struct{})
		var acceptOnce sync.Once
		var connMu sync.Mutex
		var conns []net.Conn
		acceptDone := make(chan struct{})
		go func() {
			defer close(acceptDone)
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				connMu.Lock()
				conns = append(conns, conn)
				connMu.Unlock()
				acceptOnce.Do(func() { close(accepted) })
			}
		}()
		t.Cleanup(func() {
			ln.Close()
			connMu.Lock()
			for _, conn := range conns {
				conn.Close()
			}
			connMu.Unlock()
			wstestutil.WaitSignal(t, "hung listener joined", acceptDone)
		})
		_, portText, _ := net.SplitHostPort(ln.Addr().String())
		port, _ := strconv.Atoi(portText)
		dir := t.TempDir()
		safe := false
		record := liveCoreRecord(t)
		record.Port = port
		record.Token = strings.Repeat("8", 64)
		record.RestartSafe = &safe

		holderDir := filepath.Join(dir, "holders-go")
		if err := os.MkdirAll(holderDir, 0700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(record)
		if err := os.WriteFile(filepath.Join(holderDir, record.Generation()+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		return dir, accepted
	}

	t.Run("close-cancels-initial-scan", func(t *testing.T) {
		dir, accepted := writeHungCoreRecord(t)
		mgr, err := core.NewManager(core.EnsureOptions{CacheDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		h := New(Options{
			Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")}),
			Core:   mgr,
		})
		ran := make(chan struct{})
		go func() { defer close(ran); h.Run() }()
		wstestutil.WaitSignal(t, "initial scan connected to hung endpoint", accepted)
		closed := make(chan struct{})
		go func() { defer close(closed); h.Close() }()
		wstestutil.WaitSignal(t, "Hub.Close cancelled initial scan", closed)
		wstestutil.WaitSignal(t, "Hub.Run exited after Close", ran)
	})

	t.Run("separate-initial-scan-timeout", func(t *testing.T) {
		dir, accepted := writeHungCoreRecord(t)
		mgr, err := core.NewManager(core.EnsureOptions{CacheDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		// Seed a dead legacy descriptor so Legacy.Run's first scan fires OnExit,
		// proving Run moved past the timed-out Core initial scan.
		dead := exec.Command(os.Args[0], "-test.run=^$")
		if err := dead.Run(); err != nil {
			t.Fatal(err)
		}
		legacyDir := filepath.Join(dir, "holders")
		desc := wsholder.Descriptor{ID: "legacy-after-timeout", PID: dead.Process.Pid, Port: 1, Token: "token", Session: json.RawMessage(`{"kind":"lead","reply_id":"fixture"}`)}
		if err := os.MkdirAll(filepath.Join(legacyDir, desc.ID), 0700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(desc)
		if err := os.WriteFile(filepath.Join(legacyDir, desc.ID, "descriptor.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		legacyRan := make(chan struct{})
		var once sync.Once
		scanTimeout := time.Until(wstestutil.Deadline(t, 250*time.Millisecond))
		if scanTimeout < 50*time.Millisecond {
			scanTimeout = 50 * time.Millisecond
		}
		h := New(Options{
			Legacy: wsholder.New(wsholder.Options{Dir: legacyDir, OnExit: func(d wsholder.Descriptor, _ wsholder.Exit) error {
				if d.ID == desc.ID {
					once.Do(func() { close(legacyRan) })
				}
				return nil
			}}),
			Core:               mgr,
			InitialScanTimeout: scanTimeout,
		})
		ran := make(chan struct{})
		go func() { defer close(ran); h.Run() }()
		t.Cleanup(func() {
			h.Close()
			wstestutil.WaitSignal(t, "Hub.Run joined", ran)
		})
		wstestutil.WaitSignal(t, "initial scan attempted hung endpoint", accepted)
		wstestutil.WaitSignal(t, "Legacy.Run started after initial scan timeout", legacyRan)
		if !h.Snapshot().Incomplete {
			t.Fatal("timed-out initial scan did not mark snapshot incomplete")
		}
	})
}

// liveCoreRecord obtains the real OS creation identity through service
// publication, keeping that service alive until the caller's cleanup.
func liveCoreRecord(t *testing.T) core.Record {
	t.Helper()
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("7", 64)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var serviceErr error
	go func() {
		defer close(done)
		serviceErr = core.ServeCoreHolder(ctx, core.ServeOptions{
			CacheDir: dir, Executable: core.ExecutableIdentity{Path: executable, Hash: hash}, IdleGrace: time.Hour,
		})
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "identity holder shutdown", done)
		if serviceErr != nil {
			t.Errorf("identity holder: %v", serviceErr)
		}
	})
	var record core.Record
	path := filepath.Join(dir, "holders-go", "core-v1-"+hash+".json")
	wstestutil.Wait(t, "identity holder publication", func() (bool, string) {
		raw, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(raw, &record)
		}
		return err == nil, fmt.Sprint(err)
	})
	return record
}
