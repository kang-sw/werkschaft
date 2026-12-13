package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeEphemeralBackend records every StartSpec and constructs fakeEphemeralProcess instances.
type fakeEphemeralBackend struct {
	mu       sync.Mutex
	specs    []StartSpec
	procs    []*fakeEphemeralProcess
	newProc  func(spec StartSpec, idx int) *fakeEphemeralProcess
	startErr error
}

func (b *fakeEphemeralBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.specs = append(b.specs, spec)
	if b.startErr != nil {
		return nil, b.startErr
	}
	idx := len(b.procs) + 1
	var p *fakeEphemeralProcess
	if b.newProc != nil {
		p = b.newProc(spec, idx)
	} else {
		p = newFakeEphemeralProcess(idx, true)
	}
	b.procs = append(b.procs, p)
	return p, nil
}

func (b *fakeEphemeralBackend) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.specs)
}

type fakeEphemeralProcess struct {
	id           int
	supportReset bool
	resetErr     error
	events       chan Event
	mu           sync.Mutex
	sends        []string
	resets       int
	interrupts   int
	closed       bool
	onSend       func(p *fakeEphemeralProcess, text string)
	onInterrupt  func(p *fakeEphemeralProcess) error
	onResetCtx   func(context.Context) error
	onReset      func(p *fakeEphemeralProcess) error
	onClose      func(p *fakeEphemeralProcess)
	closeOnce    sync.Once
}

func newFakeEphemeralProcess(id int, supportReset bool) *fakeEphemeralProcess {
	p := &fakeEphemeralProcess{
		id:           id,
		supportReset: supportReset,
		events:       make(chan Event, 64),
	}
	p.onSend = func(fp *fakeEphemeralProcess, text string) {
		fp.events <- Event{
			Live: &wslive.Event{Kind: wslive.KindReply, Text: fmt.Sprintf("p%d:%s", fp.id, text), Final: true},
		}
		fp.events <- Event{TurnEnd: true}
	}
	return p
}

func (p *fakeEphemeralProcess) Events() <-chan Event { return p.events }

func (p *fakeEphemeralProcess) Send(text string) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("closed")
	}
	p.sends = append(p.sends, text)
	fn := p.onSend
	p.mu.Unlock()
	if fn != nil {
		go fn(p, text)
	}
	return nil
}

func (p *fakeEphemeralProcess) Interrupt() error {
	p.mu.Lock()
	p.interrupts++
	fn := p.onInterrupt
	p.mu.Unlock()
	if fn != nil {
		if err := fn(p); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.events <- Event{TurnEnd: true, TurnError: "interrupted"}
	}
	return nil
}

func (p *fakeEphemeralProcess) SetModel(string) error  { return nil }
func (p *fakeEphemeralProcess) SetEffort(string) error { return nil }

func (p *fakeEphemeralProcess) Reset(ctx context.Context) error {
	if !p.supportReset {
		return ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	p.resets++
	err := p.resetErr
	fn := p.onReset
	ctxFn := p.onResetCtx
	p.mu.Unlock()
	if ctxFn != nil {
		return ctxFn(ctx)
	}
	if fn != nil {
		return fn(p)
	}
	return err
}

func (p *fakeEphemeralProcess) processControls() processControls {
	c := processControls{Process: p}
	if p.supportReset {
		c.reset = p
	}
	return c
}

func (p *fakeEphemeralProcess) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		fn := p.onClose
		p.mu.Unlock()
		close(p.events)
		if fn != nil {
			fn(p)
		}
	})
	return nil
}

func TestEphemeralPoolExactKeyingAndZeroSideEffects(t *testing.T) {
	t.Parallel()
	claudeFake := &fakeEphemeralBackend{}
	codexFake := &fakeEphemeralBackend{}
	scratch := t.TempDir()

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{
			BackendClaude: claudeFake,
			BackendCodex:  codexFake,
		},
		ScratchRoot:   scratch,
		SweepInterval: -1,
	})
	defer pool.Close()

	// Call 1 & 2 on identical (claude, haiku, low) -> reuse same slot/process.
	spec1 := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: BoundedRotation, SystemPrompt: "be concise"}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec1, Prompt: "hi"})
	if err != nil || r1 != "p1:hi" {
		t.Fatalf("call 1 = (%q, %v), want p1:hi", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec1, Prompt: "again"})
	if err != nil || r2 != "p1:again" {
		t.Fatalf("call 2 = (%q, %v), want p1:again", r2, err)
	}
	if claudeFake.startCount() != 1 {
		t.Fatalf("claude starts = %d, want 1", claudeFake.startCount())
	}

	// Different effort -> distinct slot, never reuses (claude, haiku, low).
	spec2 := spec1
	spec2.Effort = "high"
	r3, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec2, Prompt: "deep"})
	if err != nil || r3 != "p2:deep" {
		t.Fatalf("different effort = (%q, %v), want p2:deep", r3, err)
	}

	// Different model -> distinct slot.
	spec3 := spec1
	spec3.Model = "sonnet"
	r4, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec3, Prompt: "sonnet"})
	if err != nil || r4 != "p3:sonnet" {
		t.Fatalf("different model = (%q, %v), want p3:sonnet", r4, err)
	}

	// Different harness -> distinct slot.
	spec4 := AcquireSpec{Harness: BackendCodex, Model: "o3", Effort: "low", Mode: PureOneShot}
	r5, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec4, Prompt: "codex"})
	if err != nil || r5 != "p1:codex" {
		t.Fatalf("different harness = (%q, %v), want p1:codex", r5, err)
	}

	if pool.SlotCount() != 4 {
		t.Fatalf("SlotCount = %d, want 4", pool.SlotCount())
	}

	// Verify StartSpec has zero Runner/holder/MCP/audit/session-dir plumbing and uses pool scratch cwd.
	spec := claudeFake.specs[0]
	if !spec.Ephemeral {
		t.Fatal("StartSpec.Ephemeral = false, want true")
	}
	if spec.Dir != "" || spec.Holder != nil || spec.MCPSession != nil || spec.WSMCP != nil || spec.Lead != nil || spec.audit != nil {
		t.Fatalf("StartSpec leaked session plumbing: %+v", spec)
	}
	if spec.PermissionLevel != PermissionReadOnly {
		t.Fatalf("PermissionLevel = %q, want %q", spec.PermissionLevel, PermissionReadOnly)
	}
	if spec.SystemPrompt != "be concise" {
		t.Fatalf("SystemPrompt = %q, want %q", spec.SystemPrompt, "be concise")
	}
	if !strings.HasPrefix(spec.Cwd, scratch) || spec.Root != spec.Cwd {
		t.Fatalf("Cwd/Root = (%q, %q), want scratch under %q", spec.Cwd, spec.Root, scratch)
	}
}

func TestEphemeralPoolModesPureOneShotAndBoundedRotation(t *testing.T) {
	t.Parallel()
	var tokenReport atomic.Int64
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onSend = func(fp *fakeEphemeralProcess, text string) {
				if tok := tokenReport.Load(); tok > 0 {
					v := tok
					fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &v}}}
				}
				fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		},
	}

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	// PureOneShot: 3 calls on same key -> 1 process, 2 resets (before call 2 and call 3).
	oneShot := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot}
	for i := 0; i < 3; i++ {
		if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: fmt.Sprintf("q%d", i)}); err != nil {
			t.Fatalf("oneShot %d: %v", i, err)
		}
	}
	if fake.startCount() != 1 || fake.procs[0].resets != 2 {
		t.Fatalf("PureOneShot starts=%d resets=%d, want 1 and 2", fake.startCount(), fake.procs[0].resets)
	}

	// BoundedRotation by MaxTurns=2: 3 calls -> 0 resets on call 1-2, 1 reset before call 3.
	bounded := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation, MaxTurns: 2}
	for i := 0; i < 3; i++ {
		if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: bounded, Prompt: fmt.Sprintf("b%d", i)}); err != nil {
			t.Fatalf("bounded %d: %v", i, err)
		}
	}
	if fake.startCount() != 2 || fake.procs[1].resets != 1 {
		t.Fatalf("BoundedRotation MaxTurns starts=%d resets=%d, want 2 and 1", fake.startCount(), fake.procs[1].resets)
	}

	// BoundedRotation by MaxTokens=500: report 600 tokens on turn 1 -> turn 2 triggers Reset even though MaxTurns=10.
	tokenReport.Store(600)
	tokBounded := AcquireSpec{Harness: BackendClaude, Model: "sonnet", Mode: BoundedRotation, MaxTurns: 10, MaxTokens: 500}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: tokBounded, Prompt: "t1"}); err != nil {
		t.Fatalf("tokBounded 1: %v", err)
	}
	tokenReport.Store(100)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: tokBounded, Prompt: "t2"}); err != nil {
		t.Fatalf("tokBounded 2: %v", err)
	}
	if fake.procs[2].resets != 1 {
		t.Fatalf("BoundedRotation MaxTokens resets=%d, want 1", fake.procs[2].resets)
	}
}

func TestEphemeralPoolResetUnsupportedFallbackRestart(t *testing.T) {
	t.Parallel()
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			// Does NOT support Reset -> returns ErrUnsupported.
			return newFakeEphemeralProcess(idx, false)
		},
	}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first"})
	if err != nil || r1 != "p1:first" {
		t.Fatalf("call 1 = (%q, %v)", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "second"})
	if err != nil || r2 != "p2:second" {
		t.Fatalf("call 2 = (%q, %v), want p2:second after restart", r2, err)
	}
	if !fake.procs[0].closed {
		t.Fatal("first process was not closed on ErrUnsupported fallback")
	}
	if fake.startCount() != 2 {
		t.Fatalf("starts = %d, want 2", fake.startCount())
	}
}

func TestEphemeralPoolIdleTTLEviction(t *testing.T) {
	t.Parallel()
	fake := &fakeEphemeralBackend{}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	clock := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		IdleTTL:       5 * time.Minute,
		SweepInterval: -1,
		Now:           clock,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	advance(4 * time.Minute)
	if evicted := pool.SweepIdle(); evicted != 0 || pool.SlotCount() != 1 {
		t.Fatalf("early sweep evicted=%d count=%d, want 0 and 1", evicted, pool.SlotCount())
	}
	advance(2 * time.Minute)
	if evicted := pool.SweepIdle(); evicted != 1 || pool.SlotCount() != 0 {
		t.Fatalf("idle sweep evicted=%d count=%d, want 1 and 0", evicted, pool.SlotCount())
	}
	if !fake.procs[0].closed {
		t.Fatal("evicted slot process was not closed")
	}
}

func TestEphemeralPoolTimeoutInterruptAndRestart(t *testing.T) {
	t.Parallel()
	firstStarted := make(chan struct{})
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, idx != 1)
			if idx == 1 {
				p.onSend = func(fp *fakeEphemeralProcess, _ string) {
					close(firstStarted)
					// Stall indefinitely until closed.
				}
			}
			return p
		},
	}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation}
	_, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: spec,
		Prompt:  "slow",
		Timeout: 40 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want DeadlineExceeded", err)
	}
	<-firstStarted

	// Next call on the same key must wait for cleanup and start a clean p2.
	reply, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: spec,
		Prompt:  "fast",
		Timeout: time.Second,
	})
	if err != nil || reply != "p2:fast" {
		t.Fatalf("post-timeout call = (%q, %v), want p2:fast", reply, err)
	}
	p1 := fake.procs[0]
	p1.mu.Lock()
	interrupted, closed := p1.interrupts, p1.closed
	p1.mu.Unlock()
	if interrupted == 0 || !closed {
		t.Fatalf("p1 interrupts=%d closed=%v, want >=1 and true", interrupted, closed)
	}
}

func TestEphemeralPoolDefaultTimeoutAndPreSendExpiry(t *testing.T) {
	t.Parallel()
	// Zero DefaultTimeout uses documented DefaultEphemeralTimeout (30s).
	defaultPool := NewEphemeralPool(EphemeralPoolOptions{SweepInterval: -1})
	defer defaultPool.Close()
	if defaultPool.defaultTimeout != DefaultEphemeralTimeout {
		t.Fatalf("defaultTimeout = %v, want %v", defaultPool.defaultTimeout, DefaultEphemeralTimeout)
	}

	// Zero req.Timeout falls back to DefaultTimeout and interrupts a hung process.
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, idx != 1)
			if idx == 1 {
				p.onSend = func(_ *fakeEphemeralProcess, _ string) {
					// Hang without TurnEnd to verify zero-Timeout fallback bounds the wait.
				}
			}
			return p
		},
	}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:       map[string]Backend{BackendClaude: fake},
		ScratchRoot:    t.TempDir(),
		DefaultTimeout: 40 * time.Millisecond,
		SweepInterval:  -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation}
	_, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: spec,
		Prompt:  "hang-with-zero-timeout",
		Timeout: 0,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("zero-Timeout err = %v, want DeadlineExceeded", err)
	}

	// Warm slot recovers on next call.
	reply, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: spec,
		Prompt:  "healthy",
		Timeout: time.Second,
	})
	if err != nil || reply != "p2:healthy" {
		t.Fatalf("recovery call = (%q, %v), want p2:healthy", reply, err)
	}

	// A pre-cancelled ctx must not tear down the healthy warm process.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pool.Execute(cancelled, EphemeralRequest{Acquire: spec, Prompt: "cancelled"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call err = %v, want context.Canceled", err)
	}
	if fake.procs[1].closed {
		t.Fatal("pre-send cancelled context closed a healthy warm process")
	}
	reply, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "still-warm", Timeout: time.Second})
	if err != nil || reply != "p2:still-warm" {
		t.Fatalf("post-cancel warm call = (%q, %v), want p2:still-warm", reply, err)
	}
	if fake.startCount() != 2 {
		t.Fatalf("starts = %d, want 2 (no unnecessary restart)", fake.startCount())
	}
}

func TestEphemeralPoolFIFOSerializationSameKey(t *testing.T) {
	t.Parallel()
	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32
	var mu sync.Mutex
	var order []string
	releaseFirst := make(chan struct{})
	firstEntered := make(chan struct{})

	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onSend = func(fp *fakeEphemeralProcess, text string) {
				cur := inFlight.Add(1)
				for {
					prev := maxConcurrent.Load()
					if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
						break
					}
				}
				mu.Lock()
				order = append(order, text)
				mu.Unlock()
				if text == "first" {
					close(firstEntered)
					<-releaseFirst
				}
				inFlight.Add(-1)
				fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		},
	}

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation}
	var wg sync.WaitGroup
	errs := make([]error, 3)

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, errs[0] = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first", Timeout: 2 * time.Second})
	}()
	<-firstEntered

	// Queue "second" then "third" strictly in FIFO order while "first" is running.
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, errs[1] = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "second", Timeout: 2 * time.Second})
	}()
	// Wait briefly until "second" has queued onto slot.gate.
	time.Sleep(20 * time.Millisecond)

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, errs[2] = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "third", Timeout: 2 * time.Second})
	}()
	time.Sleep(20 * time.Millisecond)

	close(releaseFirst)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d err: %v", i, err)
		}
	}
	if fake.startCount() != 1 {
		t.Fatalf("same-key concurrent starts = %d, want 1", fake.startCount())
	}
	if maxConcurrent.Load() != 1 {
		t.Fatalf("maxConcurrent on same slot = %d, want 1", maxConcurrent.Load())
	}
	if want := []string{"first", "second", "third"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("FIFO order = %v, want %v", order, want)
	}
}

func TestEphemeralPoolResponseSchemaValidation(t *testing.T) {
	t.Parallel()
	replies := []string{
		"```json\n{\"tier\":\"small\"}\n```",
		`{"tier":"huge"}`,
		"not json at all",
		`{"tier":"medium","extra":true}`,
	}
	var idx atomic.Int32
	fake := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, id int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(id, true)
			p.onSend = func(fp *fakeEphemeralProcess, _ string) {
				i := int(idx.Add(1)) - 1
				fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: replies[i], Final: true}}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		},
	}

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: fake},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	schema := json.RawMessage(`{
		"type": "object",
		"required": ["tier"],
		"additionalProperties": false,
		"properties": {
			"tier": {"type": "string", "enum": ["small", "medium", "large"]}
		}
	}`)
	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: BoundedRotation}

	// 1. Valid fenced JSON -> passes and returns cleaned JSON.
	got, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "1", ResponseSchema: schema})
	if err != nil || got != `{"tier":"small"}` {
		t.Fatalf("valid JSON = (%q, %v)", got, err)
	}
	// 2. Enum mismatch -> ErrSchemaViolation.
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "2", ResponseSchema: schema}); !errors.Is(err, ErrSchemaViolation) {
		t.Fatalf("enum mismatch err = %v, want ErrSchemaViolation", err)
	}
	// 3. Invalid JSON -> ErrInvalidJSONResponse.
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "3", ResponseSchema: schema}); !errors.Is(err, ErrInvalidJSONResponse) {
		t.Fatalf("invalid JSON err = %v, want ErrInvalidJSONResponse", err)
	}
	// 4. Additional property rejected -> ErrSchemaViolation.
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "4", ResponseSchema: schema}); !errors.Is(err, ErrSchemaViolation) {
		t.Fatalf("additionalProperties err = %v, want ErrSchemaViolation", err)
	}
	// Validation errors should not kill the warm process.
	if fake.startCount() != 1 {
		t.Fatalf("starts = %d, want 1", fake.startCount())
	}
}

func TestEphemeralPoolAgyBoundedCleanupAndEviction(t *testing.T) {
	t.Parallel()
	var createdStateDir string
	fake := &fakeEphemeralBackend{
		newProc: func(spec StartSpec, idx int) *fakeEphemeralProcess {
			createdStateDir = spec.ephemeralStateDir
			p := newFakeEphemeralProcess(idx, true)
			sessSeq := 0
			p.onReset = func(fp *fakeEphemeralProcess) error {
				sessSeq++
				sid := fmt.Sprintf("sess-%d", sessSeq)
				// Simulate agy writing brain/<sid> and <sid>.db artifacts inside --gemini-dir.
				brainDir := filepath.Join(spec.ephemeralStateDir, "antigravity-cli", "brain", sid)
				_ = os.MkdirAll(brainDir, 0o755)
				_ = os.WriteFile(filepath.Join(brainDir, "meta.txt"), []byte(sid), 0o644)
				dbPath := filepath.Join(spec.ephemeralStateDir, "antigravity-cli", sid+".db")
				_ = os.WriteFile(dbPath, []byte("sqlite"), 0o644)
				// Bump mtime monotonically so LRU order is deterministic.
				mt := time.Now().Add(time.Duration(sessSeq) * time.Second)
				_ = os.Chtimes(brainDir, mt, mt)
				_ = os.Chtimes(dbPath, mt, mt)
				fp.events <- Event{SessionID: sid}
				return nil
			}
			return p
		},
	}

	scratch := t.TempDir()
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:         map[string]Backend{BackendAgy: fake},
		ScratchRoot:      scratch,
		MaxStateSessions: 2,
		SweepInterval:    -1,
	})

	spec := AcquireSpec{Harness: BackendAgy, Model: "flash", Mode: PureOneShot}
	// 5 calls -> 4 resets -> prune triggers at resets 2 and 4 keeping at most 2 (+ active).
	for i := 0; i < 5; i++ {
		if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: fmt.Sprintf("m%d", i)}); err != nil {
			t.Fatalf("agy call %d: %v", i, err)
		}
	}
	if createdStateDir == "" {
		t.Fatal("agy StartSpec.ephemeralStateDir was empty")
	}
	brainEntries, err := os.ReadDir(filepath.Join(createdStateDir, "antigravity-cli", "brain"))
	if err != nil {
		t.Fatalf("read brain dir: %v", err)
	}
	// Active sess-4 plus at most MaxStateSessions(2) older entries -> <= 3.
	if len(brainEntries) > 3 {
		t.Fatalf("brain entries after bounded prune = %d, want <= 3", len(brainEntries))
	}

	// Pool Close must remove the entire isolated --gemini-dir and scratch cwd.
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(createdStateDir); !os.IsNotExist(err) {
		t.Fatalf("agy stateDir %q still exists after pool.Close(): err=%v", createdStateDir, err)
	}
}

// fakeWerkResponder captures requests sent by an ephemeral werk.Agent.
type fakeWerkResponder struct {
	mu       sync.Mutex
	requests []werk.Request
}

func (r *fakeWerkResponder) Respond(_ context.Context, req werk.Request, handler werk.StreamHandler) (*werk.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	n := len(r.requests)
	r.mu.Unlock()
	text := fmt.Sprintf("items=%d req=%d", len(req.Input), n)
	if handler.TextDelta != nil {
		handler.TextDelta(fmt.Sprintf("msg-%d", n), text)
	}
	msg, _ := json.Marshal(map[string]any{
		"type": "message",
		"id":   fmt.Sprintf("msg-%d", n),
		"role": "assistant",
		"content": []map[string]any{{
			"type": "output_text",
			"text": text,
		}},
	})
	return &werk.Response{
		ID:     fmt.Sprintf("resp-%d", n),
		Output: []json.RawMessage{msg},
		Usage:  werk.Usage{InputTokens: 10, OutputTokens: 5},
	}, nil
}

type fakeWerkBackend struct {
	responder *fakeWerkResponder
}

func (b fakeWerkBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return startWerkLoop(ctx, spec, b.responder)
}

func TestWerkEphemeralZeroDiskAndReset(t *testing.T) {
	t.Parallel()
	emptyDir := t.TempDir()
	responder := &fakeWerkResponder{}

	// Directly test werk.Agent with Ephemeral: true -> zero files created in Dir.
	turnEnds := make(chan struct{}, 8)
	agent, err := werk.New(werk.Config{
		Ephemeral:    true,
		Dir:          emptyDir,
		Root:         emptyDir,
		Authority:    werk.AuthorityReadOnly,
		Model:        "test-model",
		Instructions: "ephemeral system prompt",
		Endpoint:     responder,
		WebSearch:    func() werk.WebSearchPolicy { return werk.WebSearchPolicy{Enabled: false} },
		Emit: func(l werk.Line) {
			if l.T == werk.LineTurnEnd {
				turnEnds <- struct{}{}
			}
		},
	})
	if err != nil {
		t.Fatalf("werk.New(Ephemeral): %v", err)
	}
	defer agent.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cmds := make(chan werk.Command, 8)
	done := make(chan error, 1)
	go func() { done <- agent.ServeCommands(ctx, cmds) }()

	cmds <- werk.Command{Type: werk.CmdUser, Text: "turn-1"}
	<-turnEnds
	cmds <- werk.Command{Type: werk.CmdUser, Text: "turn-2"}
	<-turnEnds
	ack := make(chan error, 1)
	cmds <- werk.Command{Type: werk.CmdReset, Ack: ack}
	if err := <-ack; err != nil {
		t.Fatalf("CmdReset: %v", err)
	}
	if len(agent.Transcript()) != 0 {
		t.Fatalf("transcript after Reset = %d items, want 0", len(agent.Transcript()))
	}
	cmds <- werk.Command{Type: werk.CmdUser, Text: "turn-3"}
	<-turnEnds
	close(cmds)
	if err := <-done; err != nil {
		t.Fatalf("ServeCommands: %v", err)
	}
	cancel()

	entries, err := os.ReadDir(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("ephemeral werk wrote files to disk: %v", entries)
	}
	// Verify zero tools were advertised (cfg.WS == nil) and Reset cleared context.
	responder.mu.Lock()
	reqs := slices.Clone(responder.requests)
	responder.mu.Unlock()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	for i, req := range reqs {
		if len(req.Tools) != 0 {
			t.Fatalf("req %d leaked tools: %+v", i, req.Tools)
		}
		if !strings.Contains(req.Instructions, "ephemeral system prompt") {
			t.Fatalf("req %d missing inline system prompt: %q", i, req.Instructions)
		}
	}
	if len(reqs[1].Input) <= len(reqs[0].Input) {
		t.Fatalf("turn 2 should carry turn 1 context: req0=%d req1=%d", len(reqs[0].Input), len(reqs[1].Input))
	}
	if len(reqs[2].Input) != len(reqs[0].Input) {
		t.Fatalf("turn 3 after Reset should have clean context: req0=%d req2=%d", len(reqs[0].Input), len(reqs[2].Input))
	}

	// Now verify werk through EphemeralPool (PureOneShot resets between turns, zero disk I/O).
	poolResponder := &fakeWerkResponder{}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendWerk: fakeWerkBackend{responder: poolResponder}},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendWerk, Model: "test-model", Mode: PureOneShot, SystemPrompt: "classifier"}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first"})
	if err != nil || r1 != "items=1 req=1" {
		t.Fatalf("pool werk call 1 = (%q, %v)", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "second"})
	if err != nil || r2 != "items=1 req=2" {
		t.Fatalf("pool werk call 2 = (%q, %v), want items=1 req=2 (reset cleared prior turn)", r2, err)
	}
}

func writeFakeCLIScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fake CLI test")
	}
	path := filepath.Join(t.TempDir(), "fake-cli.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCodexEphemeralBackendAndReset(t *testing.T) {
	codexHome := t.TempDir()
	configTOML := `
[mcp_servers.user_http]
url = "http://127.0.0.1:1/nope"

[mcp_servers.user_stdio]
command = "/nonexistent-user-mcp"

[mcp_servers.user_stdio.env]
FOO = "bar"

[mcp_servers."dotted.srv"]
url = "http://127.0.0.1:1/dotted"
`
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(configTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexHome)

	argvFile := filepath.Join(t.TempDir(), "codex-argv.txt")
	logFile := filepath.Join(t.TempDir(), "codex-in.jsonl")
	script := writeFakeCLIScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
thread_n=0
turn_n=0
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"id":"%%s","result":{"userAgent":"codex/0.170.0"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      thread_n=$((thread_n + 1))
      id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"id":"%%s","result":{"thread":{"id":"th-%%d","cliVersion":"0.170.0","model":"o3"},"approvalPolicy":"never","sandbox":{"type":"readOnly"}}}\n' "$id" "$thread_n"
      ;;
    *'"method":"thread/unsubscribe"'*)
      id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"id":"%%s","result":{"status":"unsubscribed"}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      turn_n=$((turn_n + 1))
      id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      tid=$(printf '%%s' "$line" | sed -n 's/.*"threadId":"\([^"]*\)".*/\1/p')
      printf '{"id":"%%s","result":{"turn":{"id":"tu-%%d"}}}\n' "$id" "$turn_n"
      printf '{"method":"turn/started","params":{"threadId":"%%s","turn":{"id":"tu-%%d"}}}\n' "$tid" "$turn_n"
      printf '{"method":"item/completed","params":{"threadId":"%%s","turnId":"tu-%%d","item":{"id":"m-%%d","type":"agentMessage","text":"reply-%%s"}}}\n' "$tid" "$turn_n" "$turn_n" "$tid"
      printf '{"method":"turn/completed","params":{"threadId":"%%s","turn":{"id":"tu-%%d","status":"completed"}}}\n' "$tid" "$turn_n"
      ;;
  esac
done
`, argvFile, logFile))

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendCodex: CodexBackend{Command: script}},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendCodex, Model: "o3", Effort: "low", Mode: PureOneShot, SystemPrompt: "json only"}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "one", Timeout: 5 * time.Second})
	if err != nil || r1 != "reply-th-1" {
		t.Fatalf("codex call 1 = (%q, %v), want reply-th-1", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "two", Timeout: 5 * time.Second})
	if err != nil || r2 != "reply-th-2" {
		t.Fatalf("codex call 2 = (%q, %v), want reply-th-2", r2, err)
	}

	argvRaw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	for _, want := range []string{
		"app-server",
		"features.apps=false",
		"features.plugins=false",
		"mcp_servers.user_http.enabled=false",
		"mcp_servers.user_stdio.enabled=false",
	} {
		if !slices.Contains(args, want) {
			t.Fatalf("codex argv missing %q: %v", want, args)
		}
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var initCount, threadStartCount, unsubCount int
	for _, line := range lines {
		var msg map[string]any
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		switch msg["method"] {
		case "initialize":
			initCount++
		case "thread/unsubscribe":
			unsubCount++
			params, _ := msg["params"].(map[string]any)
			if params["threadId"] != "th-1" {
				t.Fatalf("thread/unsubscribe threadId = %v, want th-1", params["threadId"])
			}
		case "thread/start":
			threadStartCount++
			params, _ := msg["params"].(map[string]any)
			if params["ephemeral"] != true {
				t.Fatalf("thread/start missing ephemeral=true: %v", params)
			}
			if params["sandbox"] != "read-only" || params["approvalPolicy"] != "never" {
				t.Fatalf("thread/start confinement = (%v, %v), want (read-only, never)", params["sandbox"], params["approvalPolicy"])
			}
			if params["developerInstructions"] != "json only" {
				t.Fatalf("developerInstructions = %v, want json only", params["developerInstructions"])
			}
			cfg, _ := params["config"].(map[string]any)
			feats, _ := cfg["features"].(map[string]any)
			if feats["shell_tool"] != false || feats["apps"] != false || feats["plugins"] != false {
				t.Fatalf("features = %v, want shell_tool/apps/plugins all false", feats)
			}
			mcps, _ := cfg["mcp_servers"].(map[string]any)
			for _, srv := range []string{"ws", "wsflow", "user_http", "user_stdio", "dotted.srv"} {
				entry, _ := mcps[srv].(map[string]any)
				if entry["enabled"] != false {
					t.Fatalf("mcp_servers[%q] = %v, want enabled=false", srv, entry)
				}
			}
		}
	}
	if initCount != 1 || threadStartCount != 2 || unsubCount != 1 {
		t.Fatalf("codex init=%d thread/start=%d thread/unsubscribe=%d, want 1, 2, 1", initCount, threadStartCount, unsubCount)
	}
}

func TestClaudeEphemeralBackendAndReset(t *testing.T) {
	t.Parallel()
	argvFile := filepath.Join(t.TempDir(), "claude-argv.txt")
	inFile := filepath.Join(t.TempDir(), "claude-in.jsonl")
	script := writeFakeCLIScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
turn=0
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  case "$line" in
    *'"content":"/clear"'*)
      printf '{"type":"system","subtype":"init","session_id":"s-clear","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear","compact"]}\n'
      printf '{"type":"result","subtype":"success","is_error":false,"local_command":"clear","duration_api_ms":0,"result":""}\n'
      ;;
    *'"type":"user"'*)
      turn=$((turn + 1))
      printf '{"type":"system","subtype":"init","session_id":"s-1","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear","compact"]}\n'
      printf '{"type":"assistant","message":{"id":"m-%%d","model":"haiku","content":[{"type":"text","text":"claude-%%d"}]}}\n' "$turn" "$turn"
      printf '{"type":"result","subtype":"success","is_error":false,"result":"claude-%%d"}\n' "$turn"
      ;;
  esac
done
`, argvFile, inFile))

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: ClaudeBackend{Command: script}},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: PureOneShot, SystemPrompt: "brief"}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "p1", Timeout: 5 * time.Second})
	if err != nil || r1 != "claude-1" {
		t.Fatalf("claude call 1 = (%q, %v)", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "p2", Timeout: 5 * time.Second})
	if err != nil || r2 != "claude-2" {
		t.Fatalf("claude call 2 = (%q, %v)", r2, err)
	}

	argvRaw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	for _, want := range []string{"--no-session-persistence", "--strict-mcp-config", "--disallowedTools", "Skill", "--append-system-prompt", "brief"} {
		if !slices.Contains(args, want) {
			t.Fatalf("claude argv missing %q: %v", want, args)
		}
	}
	if slices.Contains(args, "--disable-slash-commands") {
		t.Fatalf("claude ephemeral argv must keep slash commands enabled for /clear: %v", args)
	}
	// Verify --tools "" pair.
	toolsIdx := slices.Index(args, "--tools")
	if toolsIdx < 0 || toolsIdx+1 >= len(args) || args[toolsIdx+1] != "" {
		t.Fatalf("claude argv missing --tools \"\": %v", args)
	}

	inRaw, err := os.ReadFile(inFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(inRaw), `"/clear"`) {
		t.Fatalf("expected /clear reset message in claude stdin, got:\n%s", string(inRaw))
	}
}

func TestAgyEphemeralBackendAutoDenyResetAndIsolation(t *testing.T) {
	t.Parallel()
	argvFile := filepath.Join(t.TempDir(), "agy-argv.txt")
	inFile := filepath.Join(t.TempDir(), "agy-in.jsonl")
	script := writeFakeCLIScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
sess=0
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"protocolVersion":1,"agentInfo":{"version":"1.5.15"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      sess=$((sess + 1))
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"sessionId":"agy-s%%d","modes":{"currentModeId":"default","availableModes":[{"id":"default"}]},"configOptions":[{"id":"model","currentValue":"flash","options":[{"value":"flash"}]},{"id":"thought_level","currentValue":"low","options":[{"value":"low"}]}]}}\n' "$id" "$sess"
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"configOptions":[{"id":"model","currentValue":"flash","options":[{"value":"flash"}]},{"id":"thought_level","currentValue":"low","options":[{"value":"low"}]}]}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      sid=$(printf '%%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      # On turn 1, emit an ACP permission request and wait for the client's auto-deny before answering.
      if [ "$sess" = "1" ]; then
        printf '{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission","params":{"toolCall":{"toolCallId":"tc-1","name":"run_command","title":"run_command"},"options":[{"optionId":"opt-allow","kind":"allow_once"},{"optionId":"opt-deny","kind":"reject_once"}]}}\n'
        IFS= read -r perm_reply
        printf '%%s\n' "$perm_reply" >> %q
      fi
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"agy-reply-%%s"}}}}\n' "$sid" "$sid"
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, argvFile, inFile, inFile))

	scratch := t.TempDir()
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendAgy: AgyBackend{Command: script}},
		ScratchRoot:   scratch,
		SweepInterval: -1,
	})
	defer pool.Close()

	spec := AcquireSpec{Harness: BackendAgy, Model: "flash", Effort: "low", Mode: PureOneShot, SystemPrompt: "strict"}
	r1, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "try cmd", Timeout: 5 * time.Second})
	if err != nil || r1 != "agy-reply-agy-s1" {
		t.Fatalf("agy call 1 = (%q, %v), want agy-reply-agy-s1", r1, err)
	}
	r2, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "next", Timeout: 5 * time.Second})
	if err != nil || r2 != "agy-reply-agy-s2" {
		t.Fatalf("agy call 2 = (%q, %v), want agy-reply-agy-s2", r2, err)
	}

	argvRaw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	if !slices.Contains(args, "acp") {
		t.Fatalf("agy argv missing acp: %v", args)
	}
	if slices.Contains(args, "--process-per-session") {
		t.Fatalf("agy ephemeral argv must not pass --process-per-session: %v", args)
	}
	gIdx := slices.Index(args, "--gemini-dir")
	if gIdx < 0 || gIdx+1 >= len(args) || !strings.HasPrefix(args[gIdx+1], scratch) {
		t.Fatalf("agy argv missing isolated --gemini-dir under %q: %v", scratch, args)
	}
	geminiDir := args[gIdx+1]

	inRaw, err := os.ReadFile(inFile)
	if err != nil {
		t.Fatal(err)
	}
	inText := string(inRaw)
	if !strings.Contains(inText, `"mcpServers":[]`) {
		t.Fatalf("agy session/new must pass empty mcpServers: %s", inText)
	}
	if !strings.Contains(inText, `"optionId":"opt-deny"`) {
		t.Fatalf("agy ephemeral session must auto-deny session/request_permission with reject_once: %s", inText)
	}
	if !strings.Contains(inText, `"method":"session/close"`) {
		t.Fatalf("agy Reset must call session/close on prior session: %s", inText)
	}

	// Closing the pool removes the isolated --gemini-dir.
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(geminiDir); !os.IsNotExist(err) {
		t.Fatalf("agy geminiDir %q remained after pool.Close(): %v", geminiDir, err)
	}
}

// TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles verifies
// measurable pass condition (a) at the harness layer: 20 consecutive companion
// reactions in BoundedRotation mode reuse one warm process (rotating on turn
// 21) and create zero files in harness-native session directories (for agy,
// artifacts stay strictly inside the pool's isolated --gemini-dir and are
// removed on pool.Close()).
func TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		fakeHome := t.TempDir()
		claudeConfig := filepath.Join(fakeHome, ".claude")
		if err := os.MkdirAll(claudeConfig, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", fakeHome)
		t.Setenv("CLAUDE_CONFIG_DIR", claudeConfig)

		startsFile := filepath.Join(t.TempDir(), "starts.log")
		clearsFile := filepath.Join(t.TempDir(), "clears.log")
		script := writeFakeCLIScript(t, fmt.Sprintf(`
printf 'start\n' >> %q
turn=0
while IFS= read -r line; do
  case "$line" in
    *'"content":"/clear"'*)
      printf 'clear\n' >> %q
      printf '{"type":"system","subtype":"init","session_id":"s-clear","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear"]}\n'
      printf '{"type":"result","subtype":"success","is_error":false,"local_command":"clear","duration_api_ms":0,"result":""}\n'
      ;;
    *'"type":"user"'*)
      turn=$((turn + 1))
      printf '{"type":"system","subtype":"init","session_id":"s-1","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear"]}\n'
      printf '{"type":"assistant","message":{"id":"m-%%d","model":"haiku","content":[{"type":"text","text":"{\\"quip\\":\\"tick-%%d\\"}"}]}}\n' "$turn" "$turn"
      printf '{"type":"result","subtype":"success","is_error":false,"result":"{\\"quip\\":\\"tick-%%d\\"}"}\n' "$turn"
      ;;
  esac
done
`, startsFile, clearsFile))

		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{BackendClaude: ClaudeBackend{Command: script}},
			ScratchRoot:   t.TempDir(),
			SweepInterval: -1,
		})
		defer pool.Close()

		spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: BoundedRotation, MaxTurns: 20}
		for i := 1; i <= 20; i++ {
			reply, err := pool.Execute(context.Background(), EphemeralRequest{
				Acquire: spec,
				Prompt:  fmt.Sprintf("reaction-%d", i),
				Timeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("turn %d: %v", i, err)
			}
			want := fmt.Sprintf(`{"quip":"tick-%d"}`, i)
			if reply != want {
				t.Fatalf("turn %d reply = %q, want %q", i, reply, want)
			}
		}
		if _, err := os.Stat(clearsFile); !os.IsNotExist(err) {
			t.Fatalf("expected zero /clear resets during 20-turn BoundedRotation window")
		}
		// Turn 21 triggers rotation via /clear on the same warm process.
		if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "reaction-21", Timeout: 5 * time.Second}); err != nil {
			t.Fatalf("turn 21: %v", err)
		}
		startsRaw, err := os.ReadFile(startsFile)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(strings.Split(strings.TrimSpace(string(startsRaw)), "\n")); got != 1 {
			t.Fatalf("process starts = %d, want 1 (warm reuse across 21 turns)", got)
		}
		clearsRaw, err := os.ReadFile(clearsFile)
		if err != nil {
			t.Fatalf("expected /clear on turn 21: %v", err)
		}
		if got := len(strings.Split(strings.TrimSpace(string(clearsRaw)), "\n")); got != 1 {
			t.Fatalf("/clear count = %d, want 1", got)
		}
		entries, err := os.ReadDir(claudeConfig)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("native claude dir polluted with %d entries: %v", len(entries), entries)
		}
	})

	t.Run("agy", func(t *testing.T) {
		fakeHome := t.TempDir()
		nativeGemini := filepath.Join(fakeHome, ".gemini")
		if err := os.MkdirAll(nativeGemini, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", fakeHome)

		startsFile := filepath.Join(t.TempDir(), "starts.log")
		gdirFile := filepath.Join(t.TempDir(), "gemini-dir.txt")
		script := writeFakeCLIScript(t, fmt.Sprintf(`
printf 'start\n' >> %q
gdir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then
    gdir="$arg"
  fi
  prev="$arg"
done
printf '%%s' "$gdir" > %q
sess=0
turn=0
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"protocolVersion":1,"agentInfo":{"version":"1.5.15"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      sess=$((sess + 1))
      if [ -n "$gdir" ]; then
        mkdir -p "$gdir/antigravity/conversations" "$gdir/antigravity/brain/agy-s$sess"
        printf 'db' > "$gdir/antigravity/conversations/agy-s$sess.pb"
      fi
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"sessionId":"agy-s%%d","modes":{"currentModeId":"default","availableModes":[{"id":"default"}]},"configOptions":[{"id":"model","currentValue":"flash","options":[{"value":"flash"}]},{"id":"thought_level","currentValue":"low","options":[{"value":"low"}]}]}}\n' "$id" "$sess"
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"configOptions":[{"id":"model","currentValue":"flash","options":[{"value":"flash"}]},{"id":"thought_level","currentValue":"low","options":[{"value":"low"}]}]}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      turn=$((turn + 1))
      sid=$(printf '%%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"{\\"quip\\":\\"agy-%%s-%%d\\"}"}}}}\n' "$sid" "$sid" "$turn"
      printf '{"jsonrpc":"2.0","id":"%%s","result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, startsFile, gdirFile))

		scratch := t.TempDir()
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{BackendAgy: AgyBackend{Command: script}},
			ScratchRoot:   scratch,
			SweepInterval: -1,
		})

		spec := AcquireSpec{Harness: BackendAgy, Model: "flash", Effort: "low", Mode: BoundedRotation, MaxTurns: 20}
		for i := 1; i <= 20; i++ {
			reply, err := pool.Execute(context.Background(), EphemeralRequest{
				Acquire: spec,
				Prompt:  fmt.Sprintf("reaction-%d", i),
				Timeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("agy turn %d: %v", i, err)
			}
			want := fmt.Sprintf(`{"quip":"agy-agy-s1-%d"}`, i)
			if reply != want {
				t.Fatalf("agy turn %d reply = %q, want %q", i, reply, want)
			}
		}
		// Turn 21 rotates to agy-s2 on the same shared acp process.
		r21, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "reaction-21", Timeout: 5 * time.Second})
		if err != nil || r21 != `{"quip":"agy-agy-s2-21"}` {
			t.Fatalf("agy turn 21 = (%q, %v), want agy-s2-21", r21, err)
		}
		startsRaw, err := os.ReadFile(startsFile)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(strings.Split(strings.TrimSpace(string(startsRaw)), "\n")); got != 1 {
			t.Fatalf("agy process starts = %d, want 1", got)
		}
		// Native ~/.gemini must remain untouched.
		nativeEntries, err := os.ReadDir(nativeGemini)
		if err != nil {
			t.Fatal(err)
		}
		if len(nativeEntries) != 0 {
			t.Fatalf("native ~/.gemini polluted with %d entries: %v", len(nativeEntries), nativeEntries)
		}
		isolatedDirRaw, err := os.ReadFile(gdirFile)
		if err != nil {
			t.Fatal(err)
		}
		isolatedDir := strings.TrimSpace(string(isolatedDirRaw))
		if isolatedDir == "" || !strings.HasPrefix(isolatedDir, scratch) {
			t.Fatalf("agy isolated gemini dir = %q, want prefix %q", isolatedDir, scratch)
		}
		if err := pool.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(isolatedDir); !os.IsNotExist(err) {
			t.Fatalf("isolated agy gemini dir %q survived pool.Close(): %v", isolatedDir, err)
		}
	})
}

func TestEphemeralPoolAccountSlotIsolationAndReset(t *testing.T) {
	t.Parallel()
	for _, resetSupported := range []bool{true, false} {
		t.Run(fmt.Sprint(resetSupported), func(t *testing.T) {
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess { return newFakeEphemeralProcess(idx, resetSupported) }}
			var mu sync.Mutex
			calls := map[string]int{}
			pool := NewEphemeralPool(EphemeralPoolOptions{
				Backends: map[string]Backend{BackendCodex: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
				ResolveAccountSlot: func(harness, slot string) (string, error) {
					if harness != BackendCodex {
						return "", fmt.Errorf("wrong harness %q", harness)
					}
					mu.Lock()
					calls[slot]++
					mu.Unlock()
					if slot == "default" {
						return "", nil
					}
					return "/slots/" + slot, nil
				},
			})
			defer pool.Close()
			execute := func(slot string) string {
				t.Helper()
				reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendCodex, AccountSlotID: slot, Mode: PureOneShot}, Prompt: "test"})
				if err != nil {
					t.Fatal(err)
				}
				return reply
			}
			a1 := execute("slot-a")
			b1 := execute("slot-b")
			if a1 == b1 {
				t.Fatal("account slots shared one process")
			}
			a2 := execute(" slot-a ")
			b2 := execute("slot-b")
			if resetSupported && (a1 != a2 || b1 != b2) {
				t.Fatal("reset lost exact slot")
			}
			if !resetSupported && (a1 == a2 || b1 == b2) {
				t.Fatal("unsupported reset failed to restart")
			}
			execute("default")
			execute("")
			if pool.SlotCount() != 4 {
				t.Fatalf("slots = %d, want named a/b, explicit default and implicit", pool.SlotCount())
			}
			backend.mu.Lock()
			specs := append([]StartSpec(nil), backend.specs...)
			backend.mu.Unlock()
			counts := map[string]int{}
			for _, spec := range specs {
				counts[spec.AccountSlotID]++
				want := ""
				if spec.AccountSlotID != "" && spec.AccountSlotID != "default" {
					want = "/slots/" + spec.AccountSlotID
				}
				if spec.AccountConfigDir != want {
					t.Fatalf("start slot %q configDir=%q, want %q", spec.AccountSlotID, spec.AccountConfigDir, want)
				}
			}
			wantStarts := 1
			if !resetSupported {
				wantStarts = 2
			}
			if counts["slot-a"] != wantStarts || counts["slot-b"] != wantStarts || counts["default"] != 1 || counts[""] != 1 {
				t.Fatal(counts)
			}
			mu.Lock()
			defer mu.Unlock()
			if calls["slot-a"] != wantStarts || calls["slot-b"] != wantStarts || calls["default"] != 1 || calls[""] != 0 {
				t.Fatalf("resolver calls = %v", calls)
			}
		})
	}
}

func TestEphemeralPoolExplicitAccountSlotRefusesDefaultFallback(t *testing.T) {
	t.Parallel()
	denied := errors.New("auth denied")
	for _, tc := range []struct {
		name, harness, slot string
		resolve             func(string, string) (string, error)
	}{
		{name: "missing resolver", harness: BackendCodex, slot: "slot-a"},
		{name: "unsupported", harness: BackendWerk, slot: "slot-a", resolve: func(string, string) (string, error) { return "/unused", nil }},
		{name: "unknown", harness: BackendCodex, slot: "missing", resolve: func(string, string) (string, error) { return "", errors.New("account_slot_not_found") }},
		{name: "auth", harness: BackendCodex, slot: "slot-a", resolve: func(string, string) (string, error) { return "", denied }},
		{name: "empty named directory", harness: BackendCodex, slot: "slot-a", resolve: func(string, string) (string, error) { return "", nil }},
		{name: "unauthenticated default", harness: BackendCodex, slot: "default", resolve: func(string, string) (string, error) { return "", denied }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeEphemeralBackend{}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{tc.harness: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1, ResolveAccountSlot: tc.resolve})
			defer pool.Close()
			_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: tc.harness, AccountSlotID: tc.slot}, Prompt: "test"})
			if err == nil || backend.startCount() != 0 {
				t.Fatalf("explicit slot started default: starts=%d err=%v", backend.startCount(), err)
			}
			if tc.name == "auth" && !errors.Is(err, denied) {
				t.Fatal(err)
			}
			// Ordinary empty-slot callers do not invoke the new resolver.
			if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: tc.harness}, Prompt: "test"}); err != nil || backend.startCount() != 1 {
				t.Fatalf("implicit default changed: starts=%d err=%v", backend.startCount(), err)
			}
		})
	}
}

func TestEphemeralPoolAccountSlotResolutionDeadline(t *testing.T) {
	t.Parallel()
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprintf("deadline=%v", deadline), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			backend := &fakeEphemeralBackend{}
			pool := NewEphemeralPool(EphemeralPoolOptions{
				Backends: map[string]Backend{BackendCodex: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
				ResolveAccountSlot: func(string, string) (string, error) { close(entered); <-release; return "/slots/a", nil },
			})
			defer pool.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timeout := time.Minute
			want := context.Canceled
			if deadline {
				timeout = 50 * time.Millisecond
				want = context.DeadlineExceeded
			}
			pool.startupTimeout = timeout
			done := make(chan error, 1)
			go func() {
				_, err := pool.Execute(ctx, EphemeralRequest{Acquire: AcquireSpec{Harness: BackendCodex, AccountSlotID: "a"}, Prompt: "test", Timeout: timeout})
				done <- err
			}()
			<-entered
			if !deadline {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Errorf("err=%v, want %v", err, want)
				}
			case <-time.After(time.Second):
				t.Error("credential resolution blocked caller cancellation/deadline")
			}
			close(release)
			// Close joins the owned startup cleanup; no cancelled startup can launch.
			if err := pool.Close(); err != nil {
				t.Fatal(err)
			}
			if backend.startCount() != 0 {
				t.Fatal("cancelled preflight launched a process")
			}
		})
	}
}

// Phase timers are manual: no elapsed-time assertion or context fake clock.
type fakeEphemeralPhaseTimer struct {
	duration time.Duration
	ch       chan time.Time
	stopped  atomic.Bool
}

func (t *fakeEphemeralPhaseTimer) C() <-chan time.Time { return t.ch }
func (t *fakeEphemeralPhaseTimer) Stop() bool          { return !t.stopped.Swap(true) }
func (t *fakeEphemeralPhaseTimer) fire()               { t.ch <- time.Time{} }

func ephemeralAwait[T any](t *testing.T, condition string, ch <-chan T) T {
	t.Helper()
	watchdog := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog.Stop()
	select {
	case value := <-ch:
		return value
	case <-watchdog.C:
		t.Fatalf("timed out waiting for %s", condition)
		var zero T
		return zero
	}
}

func installEphemeralPhaseTimers(pool *EphemeralPool) <-chan *fakeEphemeralPhaseTimer {
	timers := make(chan *fakeEphemeralPhaseTimer, 8)
	pool.newPhaseTimer = func(d time.Duration) ephemeralPhaseTimer {
		timer := &fakeEphemeralPhaseTimer{duration: d, ch: make(chan time.Time, 1)}
		timers <- timer
		return timer
	}
	return timers
}

func assertEphemeralPhaseTimeout(t *testing.T, pool *EphemeralPool, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrEphemeralStartFailed) {
		t.Fatalf("phase error = %v, want %v without start-failed classification", err, want)
	}
	calls := pool.CallLog().List("").Calls
	if len(calls) != 1 || calls[0].Status != EphemeralStatusTimedOut || calls[0].ErrorCode == nil || *calls[0].ErrorCode != EphemeralErrTimeout {
		t.Fatalf("timeout call log = %+v", calls)
	}
	detail, _ := pool.CallLog().Get(calls[0].ID)
	if detail.Error == nil || !strings.Contains(detail.Error.Text, want.Error()) {
		t.Fatalf("phase error text = %+v, want %q", detail.Error, want.Error())
	}
}

func TestEphemeralPoolResponseStartIgnoresMetadata(t *testing.T) {
	t.Parallel()
	metadataSent := make(chan struct{})
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		// Unbuffered deliveries establish that runTurn read these before expiry.
		p.events = make(chan Event)
		p.onInterrupt = func(*fakeEphemeralProcess) error { return ErrUnsupported }
		p.onSend = func(p *fakeEphemeralProcess, _ string) {
			for _, ev := range []Event{
				{Harness: &HarnessReport{}}, {SessionID: "metadata"},
				{Live: &wslive.Event{Kind: wslive.KindStatus}},
				{LineEnd: true}, {TokenUsages: []TokenUsageDelta{{}}},
			} {
				p.events <- ev
			}
			close(metadataSent)
		}
		return p
	}}
	pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
	defer pool.Close()
	timers := installEphemeralPhaseTimers(pool)
	done := make(chan error, 1)
	go func() {
		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 600 * time.Second})
		done <- err
	}()
	phase1 := ephemeralAwait(t, "phase 1 timer", timers)
	wstestutil.WaitSignal(t, "metadata consumed", metadataSent)
	if phase1.duration != 30*time.Second || phase1.stopped.Load() {
		t.Fatalf("metadata changed phase 1: duration=%v stopped=%v", phase1.duration, phase1.stopped.Load())
	}
	phase1.fire()
	assertEphemeralPhaseTimeout(t, pool, ephemeralAwait(t, "phase 1 expiry", done), ErrResponseStartTimeout)
}

func TestEphemeralPoolInferencePhaseHandoff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		activity Event
	}{
		{"turn-start", Event{TurnStart: true}},
		{"model-content", Event{ModelContent: true}},
		{"live-agent", Event{Live: &wslive.Event{Kind: wslive.KindAgent}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(p *fakeEphemeralProcess, _ string) { p.events <- tc.activity }
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			timers := installEphemeralPhaseTimers(pool)
			done := make(chan error, 1)
			go func() {
				_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, Timeout: time.Hour, ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 600 * time.Second})
				done <- err
			}()
			phase1 := ephemeralAwait(t, "phase 1", timers)
			phase2 := ephemeralAwait(t, "phase 2 after activity", timers)
			if !phase1.stopped.Load() || phase2.duration != 600*time.Second {
				t.Fatalf("handoff: phase1 stopped=%v phase2=%v", phase1.stopped.Load(), phase2.duration)
			}
			// Even an already queued stale firing must have no effect after disarm.
			phase1.fire()
			phase2.fire()
			assertEphemeralPhaseTimeout(t, pool, ephemeralAwait(t, "phase 2 expiry", done), ErrInferenceTimeout)
		})
	}
}

func TestEphemeralPoolTwoPhaseReplacesSingleBudget(t *testing.T) {
	t.Parallel()
	pool := NewEphemeralPool(EphemeralPoolOptions{SweepInterval: -1})
	defer pool.Close()
	for _, req := range []EphemeralRequest{
		{ResponseStartTimeout: 30 * time.Second}, {InferenceTimeout: 600 * time.Second},
		{Timeout: time.Second, ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 600 * time.Second},
	} {
		ctx, cancel := pool.deriveTurnContext(context.Background(), req)
		_, deadline := ctx.Deadline()
		cancel()
		if deadline {
			t.Fatalf("two-phase request gained default/Timeout cap: %+v", req)
		}
	}
	for _, req := range []EphemeralRequest{{}, {Timeout: time.Hour}} {
		ctx, cancel := pool.deriveTurnContext(context.Background(), req)
		deadline, ok := ctx.Deadline()
		cancel()
		budget := req.Timeout
		if budget == 0 {
			budget = DefaultEphemeralTimeout
		}
		if !ok || time.Until(deadline) > budget {
			t.Fatalf("legacy deadline %v missing/outside budget %v", deadline, budget)
		}
	}
}

type ephemeralBackendFunc func(context.Context, StartSpec) (Process, error)

func (f ephemeralBackendFunc) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return f(ctx, spec)
}

// Close signals the blocked transport. A second fixture latch delays Send's
// return after Close to prove that recovery joins it before releasing the gate.
type blockedEphemeralSend struct {
	*fakeEphemeralProcess
	entered         chan struct{}
	closed          chan struct{}
	release         chan struct{}
	returned        chan struct{}
	transportEvents chan Event
	activity        *Event
	closeTransport  sync.Once
}

func newBlockedEphemeralSend() *blockedEphemeralSend {
	return &blockedEphemeralSend{fakeEphemeralProcess: newFakeEphemeralProcess(1, true), entered: make(chan struct{}), closed: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{}), transportEvents: make(chan Event, 4)}
}
func (p *blockedEphemeralSend) Events() <-chan Event { return p.transportEvents }
func (p *blockedEphemeralSend) Send(string) error {
	close(p.entered)
	defer close(p.returned)
	if p.activity != nil {
		p.transportEvents <- *p.activity
	}
	<-p.closed
	<-p.release
	// A late delivery is confined to the discarded process, never a successor.
	p.transportEvents <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "stale", Final: true}}
	p.transportEvents <- Event{TurnEnd: true}
	return nil
}
func (p *blockedEphemeralSend) Close() error {
	p.closeTransport.Do(func() { close(p.closed) })
	return p.fakeEphemeralProcess.Close()
}

func waitEphemeralQueue(t *testing.T, pool *EphemeralPool, spec AcquireSpec) {
	t.Helper()
	wstestutil.Wait(t, "same-key caller enrolled behind held gate", func() (bool, string) {
		pool.mu.Lock()
		slot := pool.slots[slotKeyFor(spec)]
		pool.mu.Unlock()
		if slot == nil {
			return false, "slot absent"
		}
		slot.gate.mu.Lock()
		defer slot.gate.mu.Unlock()
		return len(slot.gate.waiters) == 1, fmt.Sprintf("waiters=%d locked=%v", len(slot.gate.waiters), slot.gate.locked)
	})
}

func TestEphemeralPoolBlockedSendClosesAndJoins(t *testing.T) {
	t.Parallel()
	for _, cut := range []string{"phase1", "phase2", "cancel", "cancel-inference-only", "pool-close"} {
		t.Run(cut, func(t *testing.T) {
			blocked := newBlockedEphemeralSend()
			if cut == "phase2" {
				blocked.activity = &Event{ModelContent: true}
			}
			var starts atomic.Int32
			backend := ephemeralBackendFunc(func(context.Context, StartSpec) (Process, error) {
				if starts.Add(1) == 1 {
					return blocked, nil
				}
				return newFakeEphemeralProcess(2, true), nil
			})
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			var release sync.Once
			defer release.Do(func() { close(blocked.release) })
			timers := installEphemeralPhaseTimers(pool)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			spec := AcquireSpec{Harness: BackendClaude, Mode: BoundedRotation}
			req := EphemeralRequest{Acquire: spec, ResponseStartTimeout: 30 * time.Second, InferenceTimeout: 600 * time.Second}
			if cut == "cancel-inference-only" {
				req.ResponseStartTimeout = 0
			}
			done := make(chan error, 1)
			go func() { _, err := pool.Execute(ctx, req); done <- err }()
			wstestutil.WaitSignal(t, "transport Send entered", blocked.entered)
			var shutdown chan struct{}
			if cut == "phase1" {
				ephemeralAwait(t, "phase 1 timer", timers).fire()
			} else if cut == "phase2" {
				phase1 := ephemeralAwait(t, "phase 1 before blocked activity", timers)
				phase2 := ephemeralAwait(t, "activity while Send remains blocked", timers)
				if !phase1.stopped.Load() {
					t.Fatal("activity while Send blocked did not disarm phase 1")
				}
				phase1.fire()
				phase2.fire()
			} else if cut == "pool-close" {
				shutdown = make(chan struct{})
				go func() { defer close(shutdown); _ = pool.Close() }()
			} else {
				cancel()
			}
			err := ephemeralAwait(t, "cut returns caller before Send", done)
			if cut == "phase1" {
				assertEphemeralPhaseTimeout(t, pool, err, ErrResponseStartTimeout)
			} else if cut == "phase2" {
				assertEphemeralPhaseTimeout(t, pool, err, ErrInferenceTimeout)
			} else if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel = %v", err)
			}
			wstestutil.WaitSignal(t, "recovery closed transport", blocked.closed)
			blocked.mu.Lock()
			interrupts, resets := blocked.interrupts, blocked.resets
			blocked.mu.Unlock()
			if interrupts != 0 || resets != 0 {
				t.Fatalf("blocked Send interrupted/reset: %d/%d", interrupts, resets)
			}
			if cut == "pool-close" {
				release.Do(func() { close(blocked.release) })
				wstestutil.WaitSignal(t, "shutdown joined Send", shutdown)
				return
			}
			nextDone := make(chan struct{})
			var reply string
			var nextErr error
			go func() {
				defer close(nextDone)
				reply, nextErr = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "fresh"})
			}()
			waitEphemeralQueue(t, pool, spec)
			if starts.Load() != 1 {
				t.Fatal("slot reused before Send joined")
			}
			release.Do(func() { close(blocked.release) })
			wstestutil.WaitSignal(t, "Send joined", blocked.returned)
			wstestutil.WaitSignal(t, "successor completed", nextDone)
			if nextErr != nil || reply != "p2:fresh" || starts.Load() != 2 {
				t.Fatalf("successor reply=%q err=%v starts=%d", reply, nextErr, starts.Load())
			}
		})
	}
}

func TestEphemeralPoolPhase1StartsAfterColdStart(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	backend := ephemeralBackendFunc(func(context.Context, StartSpec) (Process, error) {
		close(entered)
		<-release
		p := newFakeEphemeralProcess(1, true)
		p.onSend = nil
		return p, nil
	})
	pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
	defer pool.Close()
	defer once.Do(func() { close(release) })
	timers := installEphemeralPhaseTimers(pool)
	done := make(chan error, 1)
	go func() {
		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, ResponseStartTimeout: 30 * time.Second})
		done <- err
	}()
	wstestutil.WaitSignal(t, "cold start held before prompt", entered)
	select {
	case <-timers:
		t.Fatal("phase timer armed during startup")
	default:
	}
	once.Do(func() { close(release) })
	phase1 := ephemeralAwait(t, "full phase 1 after startup", timers)
	if phase1.duration != 30*time.Second {
		t.Fatalf("phase 1 budget = %v", phase1.duration)
	}
	phase1.fire()
	assertEphemeralPhaseTimeout(t, pool, ephemeralAwait(t, "phase 1 timeout", done), ErrResponseStartTimeout)
}

// Drives context deadline expiry by an event, independent of wall time. The
// phase timer factory deliberately does not stand in for context deadlines.
type ephemeralDeadlineContext struct {
	context.Context
	done chan struct{}
}

func (c *ephemeralDeadlineContext) Done() <-chan struct{} { return c.done }
func (c *ephemeralDeadlineContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func assertEphemeralStartFailure(t *testing.T, err error, text string, cause error) {
	t.Helper()
	if !errors.Is(err, ErrEphemeralStartFailed) || err.Error() != text || (cause != nil && !errors.Is(err, cause)) {
		t.Fatalf("start error = %v, want exact %q and cause %v", err, text, cause)
	}
}

func TestEphemeralPoolStartFailedClassification(t *testing.T) {
	t.Parallel()
	t.Run("startup", func(t *testing.T) {
		cause := errors.New("backend refused")
		pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: &fakeEphemeralBackend{startErr: cause}}, ScratchRoot: t.TempDir(), SweepInterval: -1})
		defer pool.Close()
		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}})
		assertEphemeralStartFailure(t, err, "ephemeral pool: startup: backend refused", cause)
	})
	t.Run("unknown-and-closed", func(t *testing.T) {
		pool := NewEphemeralPool(EphemeralPoolOptions{SweepInterval: -1})
		defer pool.Close()
		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: "not-a-harness"}})
		assertEphemeralStartFailure(t, err, `ephemeral pool: unknown harness "not-a-harness"`, nil)
		_ = pool.Close()
		_, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}})
		assertEphemeralStartFailure(t, err, ErrEphemeralPoolClosed.Error(), ErrEphemeralPoolClosed)
	})
	t.Run("invalid-request-schema", func(t *testing.T) {
		pool := NewEphemeralPool(EphemeralPoolOptions{SweepInterval: -1})
		defer pool.Close()
		var schema map[string]any
		parseErr := json.Unmarshal([]byte("{"), &schema)
		_, err := pool.Execute(context.Background(), EphemeralRequest{ResponseSchema: json.RawMessage("{")})
		assertEphemeralStartFailure(t, err, "ephemeral pool: invalid response schema: "+parseErr.Error(), nil)
		var syntax *json.SyntaxError
		if !errors.As(err, &syntax) {
			t.Fatalf("schema error chain lost: %v", err)
		}
	})
	for _, phase := range []string{"queue", "startup", "reset"} {
		t.Run(phase+"-timeout", func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				if phase == "startup" {
					close(entered)
					<-release
				}
				p := newFakeEphemeralProcess(idx, true)
				if phase == "queue" {
					p.onSend = func(*fakeEphemeralProcess, string) { close(entered) }
				}
				if phase == "reset" {
					p.onResetCtx = func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			defer once.Do(func() { close(release) })
			spec := AcquireSpec{Harness: BackendClaude}
			if phase == "reset" {
				if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec}); err != nil {
					t.Fatal(err)
				}
			}
			holderDone := make(chan struct{})
			if phase == "queue" {
				go func() {
					defer close(holderDone)
					_, _ = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec})
				}()
				wstestutil.WaitSignal(t, "holder Send", entered)
			}
			ctx := &ephemeralDeadlineContext{Context: context.Background(), done: make(chan struct{})}
			done := make(chan error, 1)
			go func() { _, err := pool.Execute(ctx, EphemeralRequest{Acquire: spec}); done <- err }()
			if phase == "queue" {
				waitEphemeralQueue(t, pool, spec)
			} else {
				wstestutil.WaitSignal(t, "pre-send phase entered", entered)
			}
			close(ctx.done)
			err := ephemeralAwait(t, "pre-send deadline result", done)
			prefix := "ephemeral pool: queue/startup: "
			if phase == "startup" {
				prefix = "ephemeral pool: startup: "
			}
			assertEphemeralStartFailure(t, err, prefix+context.DeadlineExceeded.Error(), context.DeadlineExceeded)
			once.Do(func() { close(release) })
			if phase == "queue" {
				_ = pool.Close()
				wstestutil.WaitSignal(t, "holder canceled and joined", holderDone)
			}
		})
	}
}

func TestEphemeralPoolTurnFailuresAreNotStartFailures(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"turn", "invalid-json", "schema"} {
		t.Run(kind, func(t *testing.T) {
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(p *fakeEphemeralProcess, _ string) {
					if kind == "turn" {
						p.events <- Event{TurnEnd: true, TurnError: "turn failed"}
						return
					}
					text := "invalid"
					if kind == "schema" {
						text = `{"answer":1}`
					}
					p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
					p.events <- Event{TurnEnd: true}
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, ResponseSchema: json.RawMessage(`{"type":"object","required":["missing"]}`)})
			if err == nil || errors.Is(err, ErrEphemeralStartFailed) {
				t.Fatalf("turn classification = %v", err)
			}
			if kind == "invalid-json" && !errors.Is(err, ErrInvalidJSONResponse) {
				t.Fatal(err)
			}
			if kind == "schema" && !errors.Is(err, ErrSchemaViolation) {
				t.Fatal(err)
			}
		})
	}
}

func TestEphemeralTurnActivityMapperEvidence(t *testing.T) {
	t.Parallel()
	acp := func() lineMapper {
		m := newACPMapper("s", agyDialect{})
		m.ephemeral = true
		m.promptSent("prompt")
		return m
	}
	werkMap := func(line string) []Event {
		var l werk.Line
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatal(err)
		}
		return newWerkMapper("s").mapEvent(l)
	}
	for _, tc := range []struct {
		name   string
		mapper func() lineMapper
		line   string
		want   bool
		field  string
	}{
		{"codex/turn-started", func() lineMapper { return newCodexMapper("s") }, `{"method":"turn/started","params":{"threadId":"s","turn":{"id":"t1"}}}`, true, "TurnStart"},
		{"pi-rpc/agent-start", func() lineMapper { return newPiRPCMapper("s", "", false) }, `{"type":"agent_start"}`, true, "TurnStart"},
		{"werk/turn-start", nil, `{"t":"turn_start","turn":1,"turn_id":"t1"}`, true, "TurnStart"},
		{"acp-agy/message", acp, `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}`, true, "TurnStart"},
		{"acp-agy/thought", acp, `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}}}`, true, "TurnStart"},
		{"acp-agy/tool", acp, `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read","status":"pending"}}}`, true, "TurnStart"},
		{"claude/message-start", func() lineMapper { return newClaudeMapper(StartSpec{Ephemeral: true}) }, `{"type":"stream_event","event":{"type":"message_start","message":{"role":"assistant"}}}`, true, "ModelContent"},
		{"claude/init", func() lineMapper { return newClaudeMapper(StartSpec{Ephemeral: true}) }, `{"type":"system","subtype":"init","session_id":"s","permissionMode":"dontAsk","tools":[],"mcp_servers":[]}`, false, ""},
		{"codex/rate-limits", func() lineMapper { return newCodexMapper("s") }, `{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":1,"windowDurationMins":300,"resetsAt":1111111111}}}}`, false, ""},
		{"acp-agy/usage", acp, `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"usage_update","used":9404,"size":1048576}}}`, false, ""},
		{"werk/init", nil, `{"t":"init","session":"s","version":"1"}`, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []Event
			if tc.mapper != nil {
				events = tc.mapper().mapLine([]byte(tc.line), nopReplies{})
			} else {
				events = werkMap(tc.line)
			}
			if len(events) == 0 {
				t.Fatal("representative protocol line mapped no events")
			}
			got := slices.ContainsFunc(events, ephemeralTurnActivity)
			if got != tc.want {
				t.Fatalf("disarms=%v want=%v events=%+v", got, tc.want, events)
			}
			if tc.field == "TurnStart" && !slices.ContainsFunc(events, func(e Event) bool { return e.TurnStart }) {
				t.Fatalf("missing TurnStart: %+v", events)
			}
			if tc.field == "ModelContent" && !slices.ContainsFunc(events, func(e Event) bool { return e.ModelContent && e.Live == nil }) {
				t.Fatalf("missing bare ModelContent: %+v", events)
			}
		})
	}
}

func TestEphemeralTurnActivityFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		event Event
		want  bool
	}{
		{"empty", Event{}, false}, {"harness", Event{Harness: &HarnessReport{}}, false},
		{"session", Event{SessionID: "s"}, false}, {"line-end", Event{LineEnd: true}, false},
		{"usage", Event{TokenUsages: []TokenUsageDelta{{Input: 1}}}, false},
		{"status", Event{Live: &wslive.Event{Kind: wslive.KindStatus}}, false},
		{"turn-start", Event{TurnStart: true}, true}, {"model-content", Event{ModelContent: true}, true},
		{"retry", Event{Retry: &wslive.Retry{}}, true},
		{"reply", Event{Live: &wslive.Event{Kind: wslive.KindReply}}, true},
		{"tool", Event{Live: &wslive.Event{Kind: wslive.KindAgent}}, true},
		{"turn-end", Event{TurnEnd: true}, true}, {"fatal", Event{Fatal: errors.New("fatal")}, true},
		{"metadata-plus-activity", Event{SessionID: "s", TurnStart: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ephemeralTurnActivity(tc.event); got != tc.want {
				t.Fatalf("activity=%v want %v", got, tc.want)
			}
		})
	}
}

func TestEphemeralPoolZeroPhaseBudgetUsesCallerContext(t *testing.T) {
	t.Parallel()
	for _, phase1Budget := range []time.Duration{0, 30 * time.Second} {
		t.Run(fmt.Sprintf("phase1=%v", phase1Budget), func(t *testing.T) {
			processed := make(chan struct{})
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.events = make(chan Event)
				p.onInterrupt = func(*fakeEphemeralProcess) error { return ErrUnsupported }
				p.onSend = func(p *fakeEphemeralProcess, _ string) {
					p.events <- Event{TurnStart: true}
					// The next receive establishes that the first event was handled.
					p.events <- Event{SessionID: "after-activity"}
					close(processed)
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			timers := installEphemeralPhaseTimers(pool)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, ResponseStartTimeout: phase1Budget}
			if phase1Budget == 0 {
				req.InferenceTimeout = 600 * time.Second
			}
			done := make(chan error, 1)
			go func() { _, err := pool.Execute(ctx, req); done <- err }()
			wstestutil.WaitSignal(t, "activity handled", processed)
			timer := ephemeralAwait(t, "only nonzero phase has timer", timers)
			if phase1Budget == 0 {
				if timer.duration != 600*time.Second {
					t.Fatalf("inference-only timer=%v", timer.duration)
				}
			} else {
				if !timer.stopped.Load() || timer.duration != phase1Budget {
					t.Fatal("response-only timer not disarmed")
				}
				// A queued firing from the disarmed phase cannot replace caller cancellation.
				timer.fire()
			}
			select {
			case <-timers:
				t.Fatal("zero phase armed an extra timer")
			default:
			}
			cancel()
			if err := ephemeralAwait(t, "caller cancellation", done); !errors.Is(err, context.Canceled) || errors.Is(err, ErrEphemeralStartFailed) {
				t.Fatalf("zero phase result=%v", err)
			}
		})
	}
}

func TestEphemeralJSONExtractionCascade(t *testing.T) {
	t.Parallel()
	object := `{"nested":[{"text":"braces {} [] and \"quotes\" and \\"}]}`
	for _, tc := range []struct{ name, reply, want string }{
		{"object", " \n" + object, object},
		{"array", "[1,{}]", "[1,{}]"},
		{"scalar", "42", "42"},
		{"json fence", "Here:\n\x60\x60\x60json\n{}\n\x60\x60\x60", "{}"},
		{"plain fence", "Here:\n\x60\x60\x60\n[]\n\x60\x60\x60\nDone", "[]"},
		{"initial fence", "\x60\x60\x60json\n{}\n\x60\x60\x60\nDone", "{}"},
		{"mixed fences", "\x60\x60\x60text\nnot json\n\x60\x60\x60\n\x60\x60\x60json\n{}\n\x60\x60\x60", "{}"},
		{"prose quotes", `An unmatched "quote: ` + object + " done", object},
		{"quoted placeholder object before verdict", `The placeholder "{}" is illustrative. Final: {"verdict":"WATCH","reason":"repeated failures"}`, `{"verdict":"WATCH","reason":"repeated failures"}`},
		{"quoted array and escaped json before verdict", `Examples "[1, 2]" and "{\"verdict\":\"OK\"}" ignored. {"verdict":"WATCH","reason":"loop"}`, `{"verdict":"WATCH","reason":"loop"}`},
		{"quoted open brace before verdict", `Avoid raw "{" prefix. {"verdict":"OK","reason":"progress"}`, `{"verdict":"OK","reason":"progress"}`},
		{"postamble", "{} done", "{}"},
		{"invalid outer skipped", "{bad: {}} then []", "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractJSONReply(tc.reply)
			if err != nil || got != tc.want {
				t.Fatalf("extract = %q, %v; want %q", got, err, tc.want)
			}
			got, err = validateResponseJSON(tc.reply, nil)
			if err != nil || got != tc.want {
				t.Fatalf("validate = %q, %v", got, err)
			}
		})
	}
	for _, reply := range []string{
		"no JSON here", `{"x":`, `{"x":[]`, `{[}]`, `{"bad": {}`,
		"{} {}", "\x60\x60\x60json\n{}\n\x60\x60\x60\n\x60\x60\x60\n[]\n\x60\x60\x60",
		`The literal "{}" alone`,
		`Only quoted "[1, 2]" and "{\"verdict\":\"OK\"}" in prose`,
	} {
		if _, err := validateResponseJSON(reply, nil); !errors.Is(err, ErrInvalidJSONResponse) {
			t.Errorf("accepted %q: %v", reply, err)
		}
	}
	if _, err := validateResponseJSON(`"long"`, map[string]any{"type": "string", "maxLength": float64(3)}); !errors.Is(err, ErrSchemaViolation) {
		t.Fatalf("explicit maxLength = %v", err)
	}
}

func TestEphemeralPoolSummaryConsumerBoundary(t *testing.T) {
	t.Parallel()
	for _, consumer := range []bool{false, true} {
		backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onSend = func(p *fakeEphemeralProcess, _ string) {
				p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "raw useful prose", Final: true}}
				p.events <- Event{TurnEnd: true}
			}
			return p
		}}
		pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
		reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude, summaryConsumer: consumer}, ResponseSchema: json.RawMessage(`{"type":"object"}`)})
		pool.Close()
		if consumer {
			if err != nil || reply != "raw useful prose" {
				t.Fatalf("reply=%q err=%v", reply, err)
			}
		} else if !errors.Is(err, ErrInvalidJSONResponse) {
			t.Fatal(err)
		}
	}
}
