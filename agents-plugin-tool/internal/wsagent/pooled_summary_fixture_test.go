package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type summaryPoolResult struct {
	raw string
	err error
}
type controlledSummaryPool struct {
	mu                 sync.Mutex
	requests           []EphemeralRequest
	results            []summaryPoolResult
	unsupportedHarness map[string]bool
	called             chan EphemeralRequest
	release            chan struct{}
	canceled           chan struct{}
	raw                string
	err                error
	unsupported        bool
	restart            bool
	once               sync.Once
}

func newControlledSummaryPool() *controlledSummaryPool {
	return &controlledSummaryPool{called: make(chan EphemeralRequest, 32), release: make(chan struct{}), canceled: make(chan struct{}), raw: `{"current_work":"pooled unique checkpoint","next_step":"continue"}`}
}

// newRestartSummaryPool returns a controlledSummaryPool that verifies the
// bounded retired_summary_restart per-attempt budgets and wall-clock deadline.
func newRestartSummaryPool() *controlledSummaryPool {
	p := newControlledSummaryPool()
	p.restart = true
	return p
}
func (p *controlledSummaryPool) SupportsHarness(h string) bool {
	return !p.unsupported && !p.unsupportedHarness[h]
}
func (p *controlledSummaryPool) checkBudgets(ctx context.Context, req EphemeralRequest) error {
	if !p.restart {
		// The caller applies only the fold-wide budget; it must always admit a
		// full per-attempt response-start + inference window.
		dl, ok := ctx.Deadline()
		remaining := time.Until(dl)
		budget := summaryFoldBudget(summaryFoldMaxPasses, pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget)
		if !ok || remaining > budget || remaining < budget/2 || req.Timeout != 0 ||
			req.ResponseStartTimeout != pooledSummaryResponseStartBudget || req.InferenceTimeout != pooledSummaryInferenceBudget {
			return errors.New("summary must use per-attempt budgets under a fold-wide deadline")
		}
		return nil
	}
	if req.Timeout != 0 || req.ResponseStartTimeout != retiredSummaryRestartResponseStartBudget || req.InferenceTimeout != retiredSummaryRestartInferenceBudget {
		return errors.New("restart summary must use retiredSummaryRestart per-attempt budgets")
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return errors.New("restart summary must set a wall-clock deadline")
	}
	passBudget := summaryFoldBudget(retiredSummaryRestartMaxPasses, retiredSummaryRestartResponseStartBudget, retiredSummaryRestartInferenceBudget)
	expectedWall := min(passBudget, retiredSummaryRestartWallClockBudget)
	remaining := time.Until(dl)
	if remaining > expectedWall || (expectedWall >= 5*time.Second && remaining < expectedWall/2) {
		return errors.New("restart summary must use retiredSummaryRestart wall-clock deadline")
	}
	return nil
}
func (p *controlledSummaryPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	if err := p.checkBudgets(ctx, req); err != nil {
		return "", err
	}
	p.mu.Lock()
	index := len(p.requests)
	p.requests = append(p.requests, req)
	result := summaryPoolResult{p.raw, p.err}
	if index < len(p.results) {
		result = p.results[index]
	}
	p.mu.Unlock()
	p.called <- req
	select {
	case <-ctx.Done():
		p.once.Do(func() { close(p.canceled) })
		return "", ctx.Err()
	case <-p.release:
		return result.raw, result.err
	}
}

func setPooledSummaryMode(t *testing.T, r *Runner) {
	t.Helper()
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
}

func installPooledSummary(t *testing.T, r *Runner, p *controlledSummaryPool) {
	t.Helper()
	r.opts.TierRoles = func() ([]wsconfig.TierRole, error) {
		return []wsconfig.TierRole{{Name: CompactionSummaryRole, Size: "medium"}}, nil
	}
	r.SetCompactionSummary(CompactionSummaryWiring{Pool: p, Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)}, State: func(string) string { return `{"agenda":{"next":"loaded agenda"},"todos":[{"title":"loaded todo"}]}` }})
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
}

func pooledTestRunner(t *testing.T, p *controlledSummaryPool) (*Runner, *wsCompactBackend, string, *conv) {
	t.Helper()
	return pooledTestRunnerWith(t, p, nil, nil)
}

// pooledTestRunnerWith is pooledTestRunner over newWSCompactTestRunnerWith.
func pooledTestRunnerWith(t *testing.T, p *controlledSummaryPool, configure func(*Options), notify func(replyID, project string)) (*Runner, *wsCompactBackend, string, *conv) {
	t.Helper()
	r, b, id := newWSCompactTestRunnerWith(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil, configure, notify)
	installPooledSummary(t, r, p)
	if _, err := r.Send(id, "original task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "initial send", func() (bool, string) {
		q := b.latest()
		if q == nil {
			return false, "no proc started"
		}
		s, _ := q.sent()
		return len(s) == 1, fmt.Sprintf("sent=%d", len(s))
	})
	b.latest().events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "initial idle", func() (bool, string) {
		s, err := r.Get(id)
		if err != nil {
			return false, fmt.Sprintf("Get err=%v", err)
		}
		return s.Status == StatusIdle, fmt.Sprintf("status=%v", s.Status)
	})
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	return r, b, id, c
}

func awaitSummaryRequest(t *testing.T, p *controlledSummaryPool) EphemeralRequest {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case req := <-p.called:
		return req
	case <-ctx.Done():
		t.Fatal("pool was not invoked")
		return EphemeralRequest{}
	}
}

func TestPooledSummaryRotationFallbackAndHold(t *testing.T) {
	for _, kind := range []string{"success", "malformed", "failure", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			switch kind {
			case "malformed":
				pool.raw = "{"
			case "failure":
				pool.err = errors.New("acquisition failed")
			case "timeout":
				pool.err = context.DeadlineExceeded
			}
			r, b, id, c := pooledTestRunner(t, pool)
			before := b.latest()
			result := r.Compact(c.record().WSKey, "", nil)
			if result.Status != "queued" {
				t.Fatalf("%+v", result)
			}
			req := awaitSummaryRequest(t, pool)
			if req.Acquire.Mode != PureOneShot || !strings.Contains(req.Prompt, "loaded agenda") || !strings.Contains(req.Prompt, "loaded todo") {
				t.Fatalf("request=%+v", req)
			}
			if _, cmds := before.sent(); len(cmds) != 0 {
				t.Fatalf("native compact before rotation: %+v", cmds)
			}
			done := make(chan struct{})
			go func() { c.do(func() {}); close(done) }()
			wstestutil.WaitSignal(t, "summary does not block conv loop", done)
			if _, err := r.Send(id, "queued during summary"); err != nil {
				t.Fatal(err)
			}
			var pending, hold bool
			c.do(func() { pending = c.summaryPending != nil; hold = c.compactHoldsReport() })
			if !pending || !hold {
				t.Fatalf("pending=%v reportHold=%v", pending, hold)
			}
			starts, _, _ := b.snapshot()
			sends, _ := before.sent()
			if len(starts) != 1 || len(sends) != 1 {
				t.Fatalf("old holder received input: starts=%d sends=%d", len(starts), len(sends))
			}
			// Retire-first: the old holder closed before the summarizer ran, so no
			// late event from it can lift the pooled hold.
			before.mu.Lock()
			retired := before.closed
			before.mu.Unlock()
			if !retired {
				t.Fatal("old holder still running during the pooled summary")
			}
			close(pool.release)
			waitWSCompact(t, "one replacement", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
			replacement := b.latest()
			waitWSCompact(t, "replacement continuation", func() bool { s, _ := replacement.sent(); return len(s) > 0 })
			_, audits := replacement.audits()
			if len(audits) != 1 {
				t.Fatalf("audits=%d", len(audits))
			}
			has := strings.Contains(audits[0].Out, "pooled unique checkpoint")
			if has != (kind == "success") {
				t.Fatalf("kind=%s pooled prose=%v", kind, has)
			}
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			want := 1
			if kind == "malformed" {
				want++
			}
			if calls != want {
				t.Fatalf("kind=%s summary calls=%d want %d", kind, calls, want)
			}
			replacement.events <- Event{TurnEnd: true}
			waitWSCompact(t, "queued input reconciled", func() bool {
				s, _ := replacement.sent()
				return strings.Contains(strings.Join(s, "\n"), "queued during summary")
			})
		})
	}
}

func TestPooledSummaryCancellationAndInvalidation(t *testing.T) {
	for _, kind := range []string{"stop", "close", "quit", "turn", "superseded"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			r, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
				t.Fatal(result)
			}
			awaitSummaryRequest(t, pool)
			var future *pendingRotation
			c.do(func() { future = c.summaryPending })
			switch kind {
			case "stop":
				if _, err := r.Stop(id); err != nil {
					t.Fatal(err)
				}
			case "close":
				if _, err := r.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			case "quit":
				r.Close()
			case "turn":
				c.do(func() { c.apply(wslive.Event{Kind: wslive.KindTurnStart}) })
				close(pool.release)
			case "superseded":
				c.do(func() { c.cancelSummaryRotation(errSummarySuperseded) })
			}
			wstestutil.WaitSignal(t, "rotation waiter", future.done)
			if kind == "stop" || kind == "turn" {
				// Retire-first: the holder is already gone, so a stop or a stray turn
				// epoch cannot resume it; the rotation respawns (deterministic after a
				// stop, the accepted summary after a turn) instead of aborting.
				if err := awaitRotation(future); err != nil {
					t.Fatalf("retired rotation aborted: %v", err)
				}
				waitWSCompact(t, "retired rotation respawn", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
				if kind == "stop" {
					assertSummaryLog(t, log, id, "outcome", "deterministic_after_retire")
				}
				if strings.Contains(log.String(), "outcome: aborted") {
					t.Fatal(log.String())
				}
				return
			}
			if !errors.Is(awaitRotation(future), context.Canceled) {
				t.Fatalf("future=%v", future.err)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 1 {
				t.Fatalf("invalidated rotation replaced holder: %d", len(starts))
			}
			assertSummaryLog(t, log, id, "outcome", "aborted")
			if strings.Contains(log.String(), "outcome: mechanical") {
				t.Fatal(log.String())
			}
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if calls != 1 {
				t.Fatalf("canceled summary calls=%d", calls)
			}
			if kind == "superseded" {
				assertSummaryLog(t, log, id, "pass1", "stopped:superseded")
			}
		})
	}
}

func TestPooledSummaryExplicitAndUnsupported(t *testing.T) {
	for _, kind := range []string{"explicit", "unsupported"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			pool.unsupported = kind == "unsupported"
			_, b, _, c := pooledTestRunner(t, pool)
			req := &compactRequest{rotate: true}
			if kind == "explicit" {
				req.lead = testLeadSummary()
			}
			var rotated bool
			var err error
			c.do(func() { rotated, err = c.rotateExternalSession(req, wslive.TriggerManual) })
			if !rotated || err != nil {
				t.Fatalf("rotated=%v err=%v", rotated, err)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				t.Fatal(len(starts))
			}
			select {
			case <-pool.called:
				t.Fatal("pool ran despite precedence/default/support")
			default:
			}
		})
	}
}

func TestPooledSummaryDeprecatedSelfModeUsesPooledFold(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode+"."+BackendClaude, wsconfig.CompactionSummarySelf, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	var modeEnabled bool
	c.do(func() {
		c.refreshCompaction()
		modeEnabled = c.summaryCache.mode[BackendClaude]
	})
	if !modeEnabled {
		t.Fatalf("summaryCache.mode[%s] = false for summary_mode=self, want true", BackendClaude)
	}
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	awaitSummaryRequest(t, pool)
	close(pool.release)
	waitWSCompact(t, "pooled cut under deprecated self mode", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
	_ = id
}

func TestPooledSummarySkipsSelfPromptAndNativeFirst(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto=%v", auto), func(t *testing.T) {
			pool := newControlledSummaryPool()
			_, b, _, c := pooledTestRunner(t, pool)
			old := b.latest()
			c.do(func() { c.compactPending = &compactRequest{auto: auto, resume: true}; c.kick() })
			awaitSummaryRequest(t, pool)
			sends, commands := old.sent()
			if len(sends) != 1 || len(commands) != 0 {
				t.Fatalf("self-summary/native steer before pool: %q %+v", sends, commands)
			}
			close(pool.release)
			waitWSCompact(t, "pooled cut", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
		})
	}
}

func TestPooledSummaryNoResumeHoldsNewInput(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	resume := false
	if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
		t.Fatal(res)
	}
	awaitSummaryRequest(t, pool)
	if _, err := r.Send(id, "fresh after no-resume cut"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		if !c.compactHoldsReport() {
			t.Error("resume=false lifted hold")
		}
	})
	if sent, _ := b.latest().sent(); len(sent) != 1 {
		t.Fatal(sent)
	}
	close(pool.release)
	waitWSCompact(t, "fresh input on replacement", func() bool {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false
		}
		sent, _ := b.latest().sent()
		return strings.Contains(strings.Join(sent, "\n"), "fresh after no-resume cut")
	})
}
