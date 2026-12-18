package wsagent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newFoldPool(t *testing.T, opts EphemeralPoolOptions) *EphemeralPool {
	t.Helper()
	opts.ScratchRoot = t.TempDir()
	opts.SweepInterval = -1
	pool := NewEphemeralPool(opts)
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close pool: %v", err)
		}
	})
	return pool
}

func foldLiveBackend(window int64, tokens *int64) *fakeEphemeralBackend {
	return &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		p.onSend = func(fp *fakeEphemeralProcess, _ string) {
			fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Window: window, Tokens: tokens}}}
			fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "{}", Final: true}}
			fp.events <- Event{TurnEnd: true}
		}
		return p
	}}
}

func TestFoldPoolLiveWindow(t *testing.T) {
	tokens := int64(81)
	for _, tc := range []struct {
		name   string
		tokens *int64
		window int64
		want   int
	}{
		{"window only", nil, 81_920, 81_920},
		{"window and tokens", &tokens, 1_000_000, 1_000_000},
		{"native window only", nil, 1_048_576, 1_048_576},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			backend := foldLiveBackend(tc.window, tc.tokens)
			opts := EphemeralPoolOptions{Backends: map[string]Backend{BackendCodex: backend}}
			pool := newFoldPool(t, opts)
			spec := AcquireSpec{Harness: BackendCodex, Provider: "fixture", Model: "small", Mode: BoundedRotation}
			turn := EphemeralRequest{Acquire: spec, Prompt: "ordinary call"}
			if _, err := pool.Execute(ctx, turn); err != nil {
				t.Fatal(err)
			}
			key := wscompact.WindowKey{Harness: BackendCodex, Provider: "fixture", Model: "small"}
			if got := pool.summaryWindowCache().Resolve(ctx, key, nil); got != tc.want {
				t.Fatalf("ordinary runTurn cached %d, want %d", got, tc.want)
			}
			other := newFoldPool(t, opts)
			if got := other.summaryWindowCache().Resolve(ctx, key, nil); got != 128_000 {
				t.Fatalf("live window leaked into another pool: %d", got)
			}
			spec.Mode = PureOneShot
			spec.Effort = "low"
			spec.SystemPrompt = "summary"
			if got := summaryWindow(ctx, pool, spec); got != tc.want {
				t.Fatalf("shared summary window = %d", got)
			}
			tightenSummaryWindow(pool, spec, 48_000)
			if _, err := pool.Execute(ctx, turn); err != nil {
				t.Fatal(err)
			}
			if got := summaryWindow(ctx, pool, spec); got != 48_000 || pool.CallLog().List("").TotalRecorded != 2 {
				t.Fatalf("window after overflow and another live status = %d, total calls = %d", got, pool.CallLog().List("").TotalRecorded)
			}
		})
	}
}

func TestFoldPoolProbeResolvedSpec(t *testing.T) {
	const def = wscred.DefaultAccountSlotID
	for _, tc := range []struct {
		name, harness, slot string
		implicit            bool
	}{
		{"pinned implicit default", BackendClaude, def, true},
		{"explicit default", BackendClaude, def, false},
		{"named", BackendCodex, "slot-b", false},
		{"agy", BackendAgy, "slot-b", false},
		{"pi-rpc", BackendPiRPC, "slot-b", false},
		{"pi", "pi", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			backend := foldLiveBackend(72_000, nil)
			var registered Backend = backend
			if tc.harness == BackendClaude {
				registered = strictClaudeTestBackend{backend}
			}
			var admissions atomic.Int32
			dir := t.TempDir()
			pool := newFoldPool(t, EphemeralPoolOptions{
				Backends:            map[string]Backend{tc.harness: registered},
				ActiveAccountSlotID: func(string) string { return "unexpected-active-slot" },
				ResolveAccountSlot: func(harness, slot string) (string, error) {
					admissions.Add(1)
					want := tc.slot
					if tc.implicit {
						want = ""
					}
					if slot != want || harness != tc.harness {
						return "", fmt.Errorf("admitted %q/%q, want %q/%q", harness, slot, tc.harness, want)
					}
					return dir, nil
				},
			})
			spec := AcquireSpec{
				Harness: tc.harness, Model: "small", Provider: "fixture", Effort: "low",
				Mode: PureOneShot, AccountSlotID: tc.slot, implicitDefault: tc.implicit,
				SystemPrompt: "fixed summary task", summaryConsumer: true,
			}
			for range 2 {
				if got := summaryWindow(ctx, pool, spec); got != 72_000 {
					t.Fatalf("probe window = %d, admissions = %d", got, admissions.Load())
				}
			}
			log := pool.CallLog().List("")
			if len(log.Calls) != 1 || log.Calls[0].Mode != "pure_one_shot" || log.Calls[0].Role != "compaction-window-probe" || backend.startCount() != 1 {
				t.Fatalf("expected one pure probe, got %+v", log.Calls)
			}
			start := backend.specs[0]
			if !start.Ephemeral || start.AccountSlotID != tc.slot || start.Model != spec.Model || start.Effort != spec.Effort ||
				start.Provider != spec.Provider || start.SystemPrompt != spec.SystemPrompt {
				t.Fatalf("probe start slot=%q model=%q effort=%q provider=%q prompt=%q", start.AccountSlotID, start.Model, start.Effort, start.Provider, start.SystemPrompt)
			}
			if tc.slot != "" && (admissions.Load() != 1 || start.AccountConfigDir != dir) {
				t.Fatal("probe bypassed account admission")
			}
			if _, err := pool.Execute(ctx, EphemeralRequest{Acquire: spec, Prompt: "summarize"}); err != nil {
				t.Fatal(err)
			}
			if backend.startCount() != 1 || pool.SlotCount() != 1 {
				t.Fatal("probe changed the resolved compaction slot")
			}
			proc := backend.procs[0]
			proc.mu.Lock()
			defer proc.mu.Unlock()
			if len(proc.sends) != 2 || proc.sends[0] != "Reply with OK only." || proc.sends[1] != "summarize" || proc.resets != 1 {
				t.Fatalf("expected a minimal probe followed by a reset and the summary, sends=%q resets=%d", proc.sends, proc.resets)
			}
		})
	}
}

func TestFoldPoolProbeFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"no window", nil}, {"startup failure", errors.New("fixture unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			backend := foldLiveBackend(0, nil)
			backend.startErr = tc.err
			pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}})
			spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot}
			for range 2 {
				if got := summaryWindow(ctx, pool, spec); got != 200_000 {
					t.Fatalf("fallback = %d", got)
				}
			}
			if n := pool.CallLog().List("").TotalRecorded; n != 1 {
				t.Fatalf("probe attempted %d times", n)
			}
		})
	}
}

// Verify the discovery boundary even if a backend returns immediately.
type foldDeadlinePool struct {
	*EphemeralPool
	want AcquireSpec
}

func (p *foldDeadlinePool) probeSummaryWindow(ctx context.Context, spec AcquireSpec) (int64, error) {
	deadline, ok := ctx.Deadline()
	if spec != p.want || !ok || time.Until(deadline) > 15*time.Second {
		return 0, errors.New("probe missing the resolved spec or a bounded deadline")
	}
	return 90_000, nil
}

func TestFoldProbeBudget(t *testing.T) {
	spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot, AccountSlotID: "default", implicitDefault: true, IdleTTL: time.Minute, MaxTurns: 7}
	pool := &foldDeadlinePool{EphemeralPool: newFoldPool(t, EphemeralPoolOptions{}), want: spec}
	if got := summaryWindow(context.Background(), pool, spec); got != 90_000 {
		t.Fatalf("bounded probe did not receive the resolved spec, window=%d", got)
	}
}

func TestFoldPoolDeadlineDuringAdmission(t *testing.T) {
	backend := &fakeEphemeralBackend{}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	pool := newFoldPool(t, EphemeralPoolOptions{
		Backends: map[string]Backend{BackendCodex: backend},
		ResolveAccountSlot: func(string, string) (string, error) {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return "", errors.New("admission unavailable")
		},
	})
	defer close(release)
	spec := AcquireSpec{Harness: BackendCodex, AccountSlotID: "slot-a", Model: "small", Mode: PureOneShot}
	ctx := &ephemeralDeadlineContext{Context: context.Background(), done: make(chan struct{})}
	expire := sync.OnceFunc(func() { close(ctx.done) })
	defer expire()
	done := make(chan struct{})
	var got int
	go func() {
		defer close(done)
		got = summaryWindow(ctx, pool, spec)
	}()
	wstestutil.WaitSignal(t, "pool probe blocked at admission", entered)
	expire()
	wstestutil.WaitSignal(t, "caller released before admission returns", done)
	wait, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if again := summaryWindow(wait, pool, spec); got != 128_000 || again != got || pool.CallLog().List("").TotalRecorded != 1 {
		t.Fatalf("deadline fallback=%d cached=%d calls=%d", got, again, pool.CallLog().List("").TotalRecorded)
	}
}
