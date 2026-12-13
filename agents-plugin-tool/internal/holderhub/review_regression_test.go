package holderhub

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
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
	h, _, _, g, _, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	h.mu.Lock()
	client := h.entries[id].clientLocked()
	h.mu.Unlock()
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

type delayedCloseConn struct {
	net.Conn
	closeEntered chan struct{}
	releaseClose chan struct{}
	enterOnce    sync.Once
	releaseOnce  sync.Once
	closing      atomic.Bool
}

func (c *delayedCloseConn) release() {
	c.releaseOnce.Do(func() { close(c.releaseClose) })
}

func (c *delayedCloseConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.closing.Load() {
		// Simulate the remote socket finishing teardown right as a follow-up
		// request (such as finalInventory's List) arrives on the dying conn.
		c.release()
		_ = c.Conn.Close()
		return 0, errors.New("connection closed during retirement")
	}
	return n, err
}

func (c *delayedCloseConn) Close() error {
	c.closing.Store(true)
	c.enterOnce.Do(func() { close(c.closeEntered) })
	<-c.releaseClose
	return c.Conn.Close()
}

func TestStopAllFencedRetiresShutdownGenerationImmediately(t *testing.T) {
	var connMu sync.Mutex
	var wrapped []*delayedCloseConn
	releaseAll := func() {
		connMu.Lock()
		defer connMu.Unlock()
		for _, c := range wrapped {
			c.release()
		}
	}
	h, _, client, g, processes, _ := fixture(t, nil, func(o *core.Options) {
		o.Hooks.WrapConn = func(raw net.Conn) net.Conn {
			dc := &delayedCloseConn{Conn: raw, closeEntered: make(chan struct{}), releaseClose: make(chan struct{})}
			connMu.Lock()
			wrapped = append(wrapped, dc)
			connMu.Unlock()
			return dc
		}
	})
	t.Cleanup(releaseAll)
	// Keep one live child and one reserved child so StopAllFenced exercises
	// both child stop and reserved-entry retirement on generation shutdown.
	liveID := reserve(t, h, g, "exec")
	spawn(t, h, liveID)
	<-processes
	reservedID := reserve(t, h, g, "exec")
	h.mu.Lock()
	reservedEntry := h.entries[reservedID]
	h.mu.Unlock()

	first, release := h.StopAllFenced()
	release()
	if len(first.Remaining) != 0 {
		t.Fatalf("first StopAllFenced survivors: %+v", first)
	}
	// Do not release remote Close yet: even while the holder process has not
	// finished closing the TCP socket after its Shutdown reply, the hub must
	// have retired the generation, closed its client, and retired reserved
	// entries so a follow-up Scan/List/StopAllFenced cannot hit EOF.
	h.mu.Lock()
	retained := h.generations[g.record.ID] != nil
	h.mu.Unlock()
	if retained {
		t.Fatal("StopAllFenced left retired generation in hub")
	}
	if client.Err() == nil {
		t.Fatal("StopAllFenced left retired generation client open")
	}
	wstestutil.WaitSignal(t, "reserved entry worker retired", reservedEntry.workerDone)
	if list := h.List(); list.Incomplete || len(list.Holders) != 0 {
		t.Fatalf("post-shutdown listing retained ghost: %+v", list)
	}
	second, release := h.StopAllFenced()
	release()
	if len(second.Remaining) != 0 {
		t.Fatalf("follow-up StopAllFenced survivors: %+v", second)
	}
	releaseAll()
}
