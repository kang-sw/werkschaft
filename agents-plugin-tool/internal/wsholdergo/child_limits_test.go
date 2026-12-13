package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLimitsBeforeAdmissionAndReservationExpiry(t *testing.T) {
	var starts atomic.Int32
	for _, limits := range []Limits{{LiveEntries: -1}, {OutputBytes: -1}, {PendingCalls: 129}, {ConnectionBytes: 4<<20 + 1}, {ChildStdinBytes: 1<<20 + 1}, {MetadataBytes: 64<<20 + 1}} {
		if _, err := NewService(Options{Endpoint: endpoint(), Limits: limits}); err == nil {
			t.Fatalf("invalid limits accepted: %+v", limits)
		}
	}
	clock := newClock()
	s := testService(t, Options{Clock: clock, Limits: Limits{LiveEntries: 1, MetadataBytes: 512}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { starts.Add(1); return nil, errors.New("unused") })})
	spec := reserveSpec(t, s)
	_, err := s.reserve()
	code(t, err, "capacity")
	spec.Session = []byte(`"` + strings.Repeat("x", 500) + `"`)
	_, err = s.spawn(testContext(t), nil, spec)
	code(t, err, "capacity")
	s.mu.Lock()
	state := s.children[spec.ChildID].state
	metadata := s.metadata
	s.mu.Unlock()
	if state != "reserved" || metadata != 0 || starts.Load() != 0 {
		t.Fatal("capacity refusal mutated admission")
	}
	clock.Advance(20 * time.Second)
	_, err = s.status(spec.ChildID)
	code(t, err, "result_expired")
	next, err := s.reserve()
	if err != nil || next == spec.ChildID {
		t.Fatalf("new reservation=%q %v", next, err)
	}
}

func TestPendingInputAndAggregateQueueBound(t *testing.T) {
	p := newProcess()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s := testService(t, Options{Limits: Limits{ChildStdinBytes: 4, StdinBytes: 4}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { close(entered); <-release; return p, nil })})
	c := testClient(t, s)
	ctx := testContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	spec.Input = []byte("1234")
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	spawned := make(chan struct{})
	var spawnErr error
	go func() { _, spawnErr = c.Spawn(ctx, spec); close(spawned) }()
	wstestutil.WaitSignal(t, "pending launch accepted input", entered)
	f, err := c.Attach(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	n, err := c.Stdin(ctx, id, f.AttachmentEpoch, []byte("5"), false)
	code(t, err, "capacity")
	if n != 0 {
		t.Fatal("overflow acknowledged bytes")
	}
	if _, err = c.Stdin(ctx, id, f.AttachmentEpoch, nil, true); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "launch completes", spawned)
	if spawnErr != nil {
		t.Fatal(spawnErr)
	}
	wstestutil.Wait(t, "accepted input drains in order", func() (bool, string) {
		p.in.mu.Lock()
		defer p.in.mu.Unlock()
		return p.in.closed && string(p.in.data) == "1234", string(p.in.data)
	})
	s.mu.Lock()
	queued := s.stdinBytes
	s.mu.Unlock()
	if queued != 0 {
		t.Fatalf("queued bytes leaked: %d", queued)
	}
}

func TestShutdownFencesDeletedReservationAndConcurrentJoin(t *testing.T) {
	p := newProcess()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil }), Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error { close(entered); <-release; return nil }}})
	a, b := testClient(t, s), testClient(t, s)
	ctx := testContext(t)
	reserved, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Spawn(ctx, fakeSpec(t, id)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	results := make(chan ShutdownResult, 2)
	errs := make(chan error, 2)
	finished := make(chan struct{})
	go func() { r, e := a.Shutdown(ctx, ShutdownOptions{}); results <- r; errs <- e; close(finished) }()
	wstestutil.WaitSignal(t, "retirement barrier", entered)
	_, err = b.Spawn(ctx, fakeSpec(t, reserved))
	code(t, err, "draining")
	_, err = b.Reserve(ctx)
	code(t, err, "draining")
	second := make(chan struct{})
	go func() { r, e := b.Shutdown(ctx, ShutdownOptions{}); results <- r; errs <- e; close(second) }()
	// Establish the second reply hold before releasing guarded cleanup, so both
	// shutdown calls join the same in-progress outcome rather than racing EOF.
	wstestutil.Wait(t, "both shutdown requests joined", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.closeHolds == 2, fmt.Sprint(s.closeHolds)
	})
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "first shutdown reply", finished)
	wstestutil.WaitSignal(t, "second shutdown reply", second)
	for i := 0; i < 2; i++ {
		if err = <-errs; err != nil {
			t.Fatal(err)
		}
		r := <-results
		if !r.ShuttingDown || len(r.Remaining) != 0 {
			t.Fatalf("shutdown=%+v", r)
		}
	}
	if p.waits.Load() != 1 {
		t.Fatal("concurrent shutdown waited twice")
	}
}

func TestControlQueueBytesAndInventoryPagination(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint(), Limits: Limits{ConnectionBytes: 64}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	conn := newServerConn(s, a)
	s.mu.Lock()
	ok := conn.enqueueLocked(map[string]string{"large": strings.Repeat("x", 65)}, nil)
	s.mu.Unlock()
	if !ok {
		t.Fatal("deferred frame was not queued")
	}
	go conn.writer()
	wstestutil.WaitSignal(t, "overfull control queue detached", conn.stop)
	for i := 0; i < 128; i++ {
		id := fmt.Sprintf("%03d", i)
		s.children[id] = &child{id: id, state: "exited", session: []byte(`"` + strings.Repeat("x", 16<<10-2) + `"`), ring: outputRing{next: 1}}
	}
	var ids []string
	after := ""
	for {
		page, err := s.list(ListOptions{After: after, Limit: 128})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := encodeFrame(response(1, page, nil))
		if err != nil || len(frame) > MaxFrameBytes {
			t.Fatalf("list frame bytes=%d err=%v", len(frame), err)
		}
		for _, v := range page.Children {
			ids = append(ids, v.ChildID)
		}
		if page.Next == "" {
			break
		}
		if page.Next <= after {
			t.Fatal("pagination did not advance")
		}
		after = page.Next
	}
	if len(ids) != 128 {
		t.Fatalf("paged inventory contains %d entries", len(ids))
	}
}

func TestNoisyPipeCannotGrowRingWithoutBound(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Limits: Limits{OutputBytes: 1024}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	spec := reserveSpec(t, s)
	spec.RingBytes = 512
	if _, err := s.spawn(testContext(t), nil, spec); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 128; i++ {
		if _, err := p.outWriter.Write([]byte(strings.Repeat("x", 100) + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.Wait(t, "all noisy bytes drained", func() (bool, string) {
		v, err := s.status(spec.ChildID)
		return err == nil && v.Totals.Stdout == 128*101, fmt.Sprint(v.Totals)
	})
	s.mu.Lock()
	bytes := s.outputBytes
	records := len(s.children[spec.ChildID].ring.records)
	s.mu.Unlock()
	if bytes > 512 || records > 1 {
		t.Fatalf("ring bytes=%d records=%d", bytes, records)
	}
}
