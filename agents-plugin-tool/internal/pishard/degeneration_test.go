package pishard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Advance runs callbacks after releasing the clock lock, never from AfterFunc.
// Only the production virtual-close timer uses this clock.
type degenerationClock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []*degenerationTimer
}
type degenerationTimer struct {
	clock    *degenerationClock
	due      time.Duration
	callback func()
	active   bool
}

func (c *degenerationClock) after(d time.Duration, callback func()) wsholdergo.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &degenerationTimer{c, c.now + d, callback, true}
	c.timers = append(c.timers, timer)
	return timer
}
func (t *degenerationTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	active := t.active
	t.active = false
	return active
}
func (c *degenerationClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now += d
	var callbacks []func()
	for _, timer := range c.timers {
		if timer.active && timer.due <= c.now {
			timer.active = false
			callbacks = append(callbacks, timer.callback)
		}
	}
	c.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}

func assertDegenerationSibling(t *testing.T, f *muxFixture, sibling *virtualProcess, tag string) {
	t.Helper()
	writeMux(t, sibling.Stdin(), tag+"\n")
	f.expect(t, sibling.id, "stdin", tag)
	writeMux(t, f.output, fmt.Sprintf(`{"vchild":%q,"stream":"stdout","line":%q}`+"\n", sibling.id, tag))
	data := make([]byte, len(tag)+1)
	done := make(chan struct{})
	var err error
	go func() { _, err = io.ReadFull(sibling.Stdout(), data); close(done) }()
	wstestutil.WaitSignal(t, "sibling output during teardown", done)
	if err != nil || string(data) != tag+"\n" {
		t.Fatalf("sibling output %q: %v", data, err)
	}
	if f.kills.Load() != 0 || f.closes.Load() != 0 {
		t.Fatal("teardown touched shared native process")
	}
}

func TestDegenerationShardDisposalProof(t *testing.T) {
	f := newMux(t)
	clock := &degenerationClock{}
	f.host.CloseAfterFunc = clock.after
	var drains atomic.Int32
	f.host.SetDrain(func() { drains.Add(1) })
	a, b := f.start(t, "a"), f.start(t, "b")
	for _, p := range []*virtualProcess{a, b} {
		writeMux(t, p.Stdin(), "open\n")
		f.expect(t, p.id, "open", "open")
	}
	if err := a.Close(); err == nil || err.Error() != "pishard: session cleanup pending" {
		t.Fatalf("close = %v", err)
	}
	f.expect(t, "a", "close", "")
	f.host.mu.Lock()
	live, overdue := f.host.live, a.overdue
	f.host.mu.Unlock()
	if live != 2 || overdue {
		t.Fatal("pending close released capacity or expired early")
	}
	assertDegenerationSibling(t, f, b, "L2")
	result, done := make(chan error, 1), make(chan struct{})
	go func() { result <- a.StopShardSession(); close(done) }()
	writeMux(t, f.output, `{"vchild":"a","stream":"exit","code":0}`+"\n")
	wstestutil.WaitSignal(t, "confirmed disposal", done)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("close after disposal = %v", err)
	}
	clock.advance(time.Second)
	if drains.Load() != 0 {
		t.Fatal("disposed session triggered expiry")
	}
	f.host.mu.Lock()
	live = f.host.live
	f.host.mu.Unlock()
	if live != 1 {
		t.Fatalf("live after proof = %d", live)
	}
	if _, err := f.host.Start(context.Background(), f.spec("a")); err == nil {
		t.Fatal("reused tombstoned child identity")
	}
	f.start(t, "fresh")
	assertDegenerationSibling(t, f, b, "after-proof")
}

func TestDegenerationShardDisposalExpiryFromQueue(t *testing.T) {
	f := newMux(t)
	clock := &degenerationClock{}
	f.host.CloseAfterFunc = clock.after
	var drains atomic.Int32
	f.host.SetDrain(func() { drains.Add(1) })
	a, b := f.start(t, "a"), f.start(t, "b")
	for _, p := range []*virtualProcess{a, b} {
		writeMux(t, p.Stdin(), "open\n")
		f.expect(t, p.id, "open", "open")
	}
	// Withhold the physical pipe read. Expiry must start at queueing, even
	// though the host cannot receive the close frame yet.
	if err := a.Close(); err == nil {
		t.Fatal("close supplied false disposal proof")
	}
	clock.advance(time.Second - time.Nanosecond)
	f.host.mu.Lock()
	early, live := a.overdue, f.host.live
	f.host.mu.Unlock()
	if early || live != 2 || drains.Load() != 0 {
		t.Fatal("expiry or release before queued deadline")
	}
	clock.advance(time.Nanosecond)
	if err := a.StopShardSession(); !errors.Is(err, wsholder.ErrShardCloseExpired) {
		t.Fatalf("expiry = %v", err)
	}
	if drains.Load() != 1 {
		t.Fatalf("drains = %d", drains.Load())
	}
	f.host.mu.Lock()
	live = f.host.live
	f.host.mu.Unlock()
	if live != 2 {
		t.Fatal("expiry released uncertain capacity")
	}
	if _, err := f.host.Start(context.Background(), f.spec("fresh")); err == nil {
		t.Fatal("expired host admitted replacement")
	}
	f.expect(t, "a", "close", "")
	assertDegenerationSibling(t, f, b, "L3")
	writeMux(t, f.output, `{"vchild":"a","stream":"exit","code":0}`+"\n")
	muxExit(t, a)
	if err := a.StopShardSession(); !errors.Is(err, wsholder.ErrShardCloseExpired) {
		t.Fatalf("late disposal erased expiry: %v", err)
	}
	clock.advance(time.Second)
	if drains.Load() != 1 {
		t.Fatal("duplicate expiry drain")
	}
	assertDegenerationSibling(t, f, b, "after-late-disposal")
	writeMux(t, f.output, `{"vchild":"b","stream":"exit","code":0}`+"\n")
	if exit := muxExit(t, b); exit.Code != 0 {
		t.Fatalf("sibling exit = %+v", exit)
	}
}

func TestDegenerationShardDisposalBypassesBlockedStdin(t *testing.T) {
	f := newMux(t)
	clock := &degenerationClock{}
	f.host.CloseAfterFunc = clock.after
	a := f.start(t, "a")
	b := f.start(t, "b")
	writeMux(t, a.Stdin(), "open\n")
	f.expect(t, "a", "open", "open")
	// One frame blocks the physical writer, then the bounded virtual queue fills.
	writeMux(t, a.Stdin(), "blocked\n")
	wstestutil.Wait(t, "physical writer took blocked frame", func() (bool, string) {
		f.host.mu.Lock()
		defer f.host.mu.Unlock()
		return len(a.input) == 0, fmt.Sprintf("queued=%d", len(a.input))
	})
	for i := 0; i < maxInputs; i++ {
		writeMux(t, a.Stdin(), "queued\n")
	}
	writeDone := make(chan struct{})
	var writeErr error
	go func() { _, writeErr = io.WriteString(a.Stdin(), "overflow\n"); close(writeDone) }()
	wstestutil.Wait(t, "stdin writer holds serialization lock", func() (bool, string) {
		if a.stdin.writeMu.TryLock() {
			a.stdin.writeMu.Unlock()
			return false, "writer not entered"
		}
		return true, "writer blocked on full queue"
	})
	stopDone := make(chan struct{})
	var stopErr error
	go func() { stopErr = a.StopShardSession(); close(stopDone) }()
	wstestutil.WaitSignal(t, "blocked stdin canceled by scoped stop", writeDone)
	if !errors.Is(writeErr, io.ErrClosedPipe) {
		t.Fatalf("write = %v", writeErr)
	}
	clock.advance(time.Second)
	wstestutil.WaitSignal(t, "stop observes close expiry", stopDone)
	if !errors.Is(stopErr, wsholder.ErrShardCloseExpired) {
		t.Fatalf("stop = %v", stopErr)
	}
	f.expect(t, "a", "stdin", "blocked")
	f.expect(t, "a", "close", "")
	writeMux(t, b.Stdin(), "open\n")
	f.expect(t, "b", "open", "open")
	assertDegenerationSibling(t, f, b, "still-live")
}

func TestTenantDrainPanicDuringShardSessionExpiry(t *testing.T) {
	fault := newTenantFault("drain")
	h, n, reports, diag := tenantFixture(t, fault)
	clock := &degenerationClock{}
	h.CloseAfterFunc = clock.after
	p := tenantStart(t, h, "a").(*virtualProcess)
	tenantStart(t, h, "b") // Keep native shutdown from racing the drain callback.
	writeMux(t, p.Stdin(), "open\n")
	wstestutil.Wait(t, "virtual open sent", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return p.sent, "open pending"
	})
	done := make(chan struct{})
	var err error
	go func() { err = p.StopShardSession(); close(done) }()
	wstestutil.Wait(t, "virtual close timer armed", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return p.closing != nil, "close pending"
	})
	clock.advance(time.Second)
	wstestutil.WaitSignal(t, "expiry releases stop despite drain panic", done)
	wstestutil.WaitSignal(t, "panic quarantine published", h.drained)
	p.closeExpired() // A late callback must not publish expiry twice.
	tenantClose(t, h.CloseHost)
	wstestutil.WaitSignal(t, "native workers joined", h.joined)
	if !errors.Is(err, wsholder.ErrShardCloseExpired) || !errors.Is(p.StopShardSession(), wsholder.ErrShardCloseExpired) {
		t.Fatalf("disposal lost expiry after panic: %v", err)
	}
	reports.check(t, fault, diag)
	reports.mu.Lock()
	defer reports.mu.Unlock()
	if len(reports.stacks) != 1 {
		t.Fatalf("panic reports = %d, want only drain", len(reports.stacks))
	}
	tenantJoined(t, n)
}
