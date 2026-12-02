package holderhub

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOverflowDiscardsLaterBufferedEvents(t *testing.T) {
	c := &core.Client{}
	e := &entry{queue: make(chan delivery, 2)}
	if !e.enqueueLocked(delivery{event: core.Event{Seq: 1}, client: c}) || !e.enqueueLocked(delivery{event: core.Event{Seq: 2}, client: c}) {
		t.Fatal("initial queue failed")
	}
	if e.enqueueLocked(delivery{event: core.Event{Seq: 3}, client: c}) {
		t.Fatal("expected overflow")
	}
	<-e.queue // Sink frees space while the client's buffered frames drain.
	if e.enqueueLocked(delivery{event: core.Event{Seq: 4}, client: c}) {
		t.Fatal("cursor could cross missing sequence 3")
	}
	if len(e.queue) != 1 {
		t.Fatal("later frame reached the old queue")
	}
}

func TestRetiredGenerationDoesNotLeaveGhost(t *testing.T) {
	h, svc, client, g, _, _ := fixture(t, nil)
	// Empty shutdown has idle retirement's unlink/close effects without waiting.
	if _, err := svc.Shutdown(context.Background(), core.ShutdownOptions{}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "retired connection closed", func() (bool, string) { return client.Err() != nil, "still connected" })
	h.Scan()
	h.mu.Lock()
	retained := h.generations[g.record.ID] != nil
	h.mu.Unlock()
	if retained || h.List().Incomplete || len(h.List().Holders) != 0 {
		t.Fatal("retired generation left a ghost")
	}
	result, release := h.StopAllFenced()
	defer release()
	if len(result.Remaining) != 0 {
		t.Fatalf("retirement blocked full quit: %+v", result)
	}
}

func TestAckAndFailedSpawnReclaimEntryWorkers(t *testing.T) {
	h, _, _, g, processes, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	h.mu.Lock()
	e := h.entries[id]
	h.mu.Unlock()
	spawn(t, h, id)
	(<-processes).finish()
	wstestutil.WaitSignal(t, "acked worker reclaimed", e.workerDone)
	h.Scan()
	h.mu.Lock()
	count := len(h.entries)
	h.mu.Unlock()
	if count != 0 {
		t.Fatalf("acked entries recreated: %d", count)
	}
	id = reserve(t, h, g, "exec")
	h.mu.Lock()
	e = h.entries[id]
	h.mu.Unlock()
	if _, err := h.Spawn(id, wsholder.SpawnSpec{Mode: "pipe", Env: map[string]string{}}); err == nil {
		t.Fatal("invalid spawn accepted")
	}
	wstestutil.WaitSignal(t, "rejected worker reclaimed", e.workerDone)
	if len(h.List().Holders) != 0 {
		t.Fatal("failed spawn remains listed")
	}
	id = reserve(t, h, g, "exec")
	h.mu.Lock()
	e = h.entries[id]
	h.mu.Unlock()
	if err := h.Stop(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "cancelled reservation reclaimed", e.workerDone)
}

type approvalClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *approvalClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

// Admission checks expiry directly. This fixture holds lifecycle callbacks.
func (c *approvalClock) AfterFunc(time.Duration, func()) core.Timer { return heldTimer{} }

type heldTimer struct{}

func (heldTimer) Stop() bool                     { return true }
func (c *approvalClock) advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

func TestExpiredApprovalReservationKeepsExternalIdentity(t *testing.T) {
	clock := &approvalClock{now: time.Now()}
	var durableID string
	h, _, client, g, processes, specs := fixture(t, func(d wsholder.Descriptor, _ wsholder.Exit) error { durableID = d.ID; return nil }, func(o *core.Options) { o.Clock = clock })
	id := reserve(t, h, g, "exec")
	h.mu.Lock()
	e := h.entries[id]
	original := e.raw
	h.mu.Unlock()
	clock.advance(21 * time.Second)
	spawn(t, h, id)
	actual := <-specs
	if actual.ChildID == original || mapped(actual.ChildID) == id {
		t.Fatal("expired allocation not replaced")
	}
	if len(h.List().Holders) != 1 || h.List().Holders[0].ID != id {
		t.Fatal("external identity changed")
	}
	if err := h.Input(id, []byte("approval"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Status(id); err != nil {
		t.Fatal(err)
	}
	(<-processes).finish()
	wstestutil.WaitSignal(t, "aliased exit persisted", e.workerDone)
	if durableID != id {
		t.Fatalf("durable ID %s want %s", durableID, id)
	}
	st, err := client.Status(context.Background(), actual.ChildID)
	if err != nil || !st.Acked {
		t.Fatalf("replacement not acked: %+v %v", st, err)
	}
}
func TestAmbiguousSpawnDoesNotAllocateReplacement(t *testing.T) {
	h, _, client, g, _, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	client.Close()
	_, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: map[string]string{}})
	var protocol *core.Error
	if err == nil || !errors.As(err, &protocol) || !protocol.Uncertain {
		t.Fatalf("expected uncertain transport error: %v", err)
	}
	h.mu.Lock()
	e := h.entries[id]
	h.mu.Unlock()
	if e == nil || !strings.HasSuffix(e.raw, ":1") {
		t.Fatal("ambiguous spawn changed identity")
	}
}
