package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// gatedSink stands in for a consumer that cannot take a child's output yet,
// such as a rejoined worker waiting for post-scan replay admission: while
// block is set, the child's first output event waits on gate.
type gatedSink struct {
	id      string
	block   atomic.Bool
	gate    chan struct{}
	blocked chan struct{}
	once    sync.Once
	mu      sync.Mutex
	out     map[string]*strings.Builder
}

func newGatedSink(id string) *gatedSink {
	return &gatedSink{id: id, gate: make(chan struct{}), blocked: make(chan struct{}), out: map[string]*strings.Builder{}}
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
	current := g.client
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

	close(s.gate)
	s.waitOutput(t, "stalled child's stream resumes in order", id, want)
	requireSharedConnection(t, h, g, client)
}

func TestStalledChildOverflowDoesNotDisconnectSibling(t *testing.T) {
	h, _, client, g, processes, _ := fixture(t, nil)
	stalled := reserve(t, h, g, "agent-worker")
	s := newGatedSink(stalled)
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

	close(s.gate)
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
	close(s.gate)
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
				close(stop)
				t.Fatalf("child %d input %d after spawn: %v", i, j, err)
			}
		}
		waitInput(t, p, "initialize\ninitialize\ninitialize\n")
		if got := epochOf(h, e); got != spawned {
			close(stop)
			t.Fatalf("child %d: a rescan replaced Spawn's epoch %d with %d", i, spawned, got)
		}
	}
	close(stop)
	wstestutil.WaitSignal(t, "scanner stopped", scanned)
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
