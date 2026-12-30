package wsagent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Use a real companion actor and persisted conversation; only inference is
// controlled. Every caller owns its pool, records, ring and audit sink.
type companionPooledFixture struct {
	r     *Runner
	b     *wsCompactBackend
	id    string
	c     *conv
	pool  *controlledSummaryPool
	audit *memSink
	log   *logBuffer
}

func newCompanionPooledFixture(t *testing.T) *companionPooledFixture {
	t.Helper()
	root := t.TempDir()
	r, b, id := newBrainRotateTestRunner(t, root, BackendClaude, &fakePromptSource{head: brainHead("Fixture")})
	if _, err := r.Send(id, "source dialog anchor"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "companion source accepts initial input", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no source process"
		}
		sends, _ := p.sent()
		return len(sends) == 1, fmt.Sprintf("sends=%q", sends)
	})
	b.latest().events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "source reply anchor"}}
	b.latest().events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "companion source settles", func() (bool, string) {
		s, err := r.Get(id)
		return err == nil && s.Status == StatusIdle, fmt.Sprintf("state=%+v err=%v", s, err)
	})
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	pool := newHandoffSummaryPool()
	installPooledSummary(t, r, pool)
	sink := &memSink{}
	c.do(func() { r.opts.AuditSink = sink })
	return &companionPooledFixture{r: r, b: b, id: id, c: c, pool: pool, audit: sink, log: pooledSummaryLogs(t, c)}
}

func (f *companionPooledFixture) begin(t *testing.T) *CompanionFold {
	t.Helper()
	fold, err := f.r.BeginCompanionHandoff(f.id)
	if err != nil || fold == nil {
		t.Fatalf("BeginCompanionHandoff = %v, %v", fold, err)
	}
	if !f.r.IsCompanionHandoffHeld(f.id) {
		t.Fatal("source is not held")
	}
	// Begin returned after stop evidence and its actor barrier, so these are
	// causal no-restart assertions rather than zero-wait scheduler probes.
	f.c.do(func() {
		if f.c.proc != nil || f.c.record().HolderID != "" {
			t.Error("source still has a process or holder")
		}
	})
	return fold
}

type companionFoldAnswer struct {
	checkpoint string
	carry      []wslive.RingRecord
	err        error
}

func startCompanionFold(t *testing.T, fold *CompanionFold, ctx context.Context) <-chan companionFoldAnswer {
	t.Helper()
	done := make(chan struct{})
	answer := make(chan companionFoldAnswer, 1)
	go func() {
		defer close(done)
		cp, carry, err := fold.Fold(ctx)
		answer <- companionFoldAnswer{cp, carry, err}
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "companion fold goroutine exits", done) })
	return answer
}

func awaitCompanionFold(t *testing.T, answer <-chan companionFoldAnswer) companionFoldAnswer {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-answer:
		return got
	case <-ctx.Done():
		t.Fatal("companion fold did not complete")
		return companionFoldAnswer{}
	}
}

func companionHandoffCuts(sink *memSink) []wsaudit.Envelope {
	var out []wsaudit.Envelope
	for _, ev := range sink.events() {
		if ev.Kind == wsaudit.KindCompaction {
			out = append(out, ev)
		}
	}
	return out
}

func TestCompanionPooledCheckpointAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, raw, class, outcome string
		err                       error
		calls                     int
		success                   bool
	}{
		{name: "success", raw: `{"current_work":"pooled companion checkpoint","next_step":"continue fixture"}`, class: "succeeded", outcome: "pooled", calls: 1, success: true},
		{name: "pool_error", err: ErrEphemeralPoolClosed, class: "turn_failed", outcome: "mechanical", calls: 1},
		{name: "response_start_timeout", err: ErrResponseStartTimeout, class: "phase1_timeout", outcome: "mechanical", calls: 3},
		{name: "inference_timeout", err: ErrInferenceTimeout, class: "phase2_timeout", outcome: "mechanical", calls: 2},
		{name: "invalid_json", raw: "not a checkpoint", class: "rejected_summary", outcome: "mechanical", calls: 5},
		{name: "empty_update", raw: "{}", class: "rejected_summary", outcome: "mechanical", calls: 5},
		{name: "three_pass_cap", err: overflowFixtureError(), class: "pass3: pass_limit", outcome: "mechanical", calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			f.pool.raw, f.pool.err = tc.raw, tc.err
			if tc.name == "three_pass_cap" {
				var rows []wslive.RingEntry
				for i := 0; i < 12; i++ {
					rows = append(rows, wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("overflow evidence %d ", i) + strings.Repeat("context fixture ", 400)})
				}
				if err := wslive.AppendRing(carryRing(f.r, f.id), rows); err != nil {
					t.Fatal(err)
				}
			}
			fold := f.begin(t)
			mechanical, carry, err := f.r.CompanionHandoffCarry(f.id, "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			answer := startCompanionFold(t, fold, ctx)
			t.Cleanup(cancel)
			req := awaitSummaryRequest(t, f.pool)
			if req.ResponseStartTimeout != 30*time.Second || req.InferenceTimeout != 2*time.Minute || req.Timeout != 0 {
				t.Fatalf("handoff attempt budgets = %+v", req)
			}
			// controlledSummaryPool also checks the actual 5m context deadline.
			if req.Attribution.Session != f.id || req.Attribution.Role != summaryRolePrimary || len(req.ResponseSchema) == 0 {
				t.Fatalf("summary attribution/schema = %+v", req)
			}
			if !strings.Contains(req.Prompt, "source dialog anchor") {
				t.Fatal("source evidence missing from fold")
			}
			// Inference is gated: a full actor operation must still complete.
			if _, err := f.r.Get(f.id); err != nil {
				t.Fatal(err)
			}
			close(f.pool.release)
			got := awaitCompanionFold(t, answer)
			if got.err != nil {
				t.Fatal(got.err)
			}
			if tc.success {
				if !strings.Contains(got.checkpoint, "pooled companion checkpoint") || got.checkpoint == mechanical {
					t.Fatal("successful pooled prose was not used")
				}
			} else if got.checkpoint != mechanical {
				t.Fatalf("fallback changed mechanical checkpoint:\ngot %s\nwant %s", got.checkpoint, mechanical)
			}
			if !reflect.DeepEqual(got.carry, carry) {
				t.Fatal("fold changed chat carry")
			}
			f.pool.mu.Lock()
			calls := len(f.pool.requests)
			f.pool.mu.Unlock()
			if calls != tc.calls {
				t.Fatalf("pool calls=%d, want %d; log=%s", calls, tc.calls, f.log.String())
			}
			if cuts := companionHandoffCuts(f.audit); len(cuts) != 0 {
				t.Fatalf("unpublished fold wrote %d audit cuts", len(cuts))
			}
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			var cutErr error
			if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { cutErr = fold.RecordCut() }); err != nil {
				t.Fatal(err)
			}
			if cutErr != nil {
				t.Fatal(cutErr)
			}
			if err := fold.RecordCut(); err != nil {
				t.Fatal(err)
			}
			cuts := companionHandoffCuts(f.audit)
			if len(cuts) != 1 || cuts[0].Out != got.checkpoint {
				t.Fatalf("audit cuts=%+v", cuts)
			}
			for key, want := range map[string]string{"mode": wsconfig.CompactionModeWS, "trigger": wslive.TriggerAuto, "trigger_path": "companion_handoff"} {
				if cuts[0].Meta[key] != want {
					t.Fatalf("audit %s=%v, want %s", key, cuts[0].Meta[key], want)
				}
				if !strings.Contains(f.log.String(), key+"="+want) {
					t.Fatalf("telemetry missing %s: %s", key, f.log.String())
				}
			}
			assertSummaryLog(t, f.log, f.id, "outcome", tc.outcome)
			if !strings.Contains(f.log.String(), tc.class) {
				t.Fatalf("missing failure/success classification %s: %s", tc.class, f.log.String())
			}
		})
	}
}

func TestCompanionPooledFrozenEvidenceAndRepeat(t *testing.T) {
	f := newCompanionPooledFixture(t)
	fold := f.begin(t)
	if err := fold.RecordCut(); err == nil {
		t.Fatal("unfolded checkpoint was auditable")
	}
	wantCarry := companionCarryHistory(fold.ring, CompanionCarryEntries, CompanionCarryBytes)
	ctx, cancel := context.WithCancel(context.Background())
	answer := startCompanionFold(t, fold, ctx)
	t.Cleanup(cancel)
	req := awaitSummaryRequest(t, f.pool)
	if err := wslive.AppendRing(carryRing(f.r, f.id), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "late evidence must remain outside frozen fold"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Send(f.id, "buffered during inference"); err != nil {
		t.Fatal(err)
	}
	f.c.do(func() { f.c.inboxChanged(); f.c.kick() })
	starts, _, _ := f.b.snapshot()
	if len(starts) != 1 {
		t.Fatalf("held source restarted: %d starts", len(starts))
	}
	if strings.Contains(req.Prompt, "late evidence") {
		t.Fatal("fold reread evidence")
	}
	close(f.pool.release)
	first := awaitCompanionFold(t, answer)
	if first.err != nil || !reflect.DeepEqual(first.carry, wantCarry) {
		t.Fatalf("frozen carry=%+v err=%v", first.carry, first.err)
	}
	if strings.Contains(first.checkpoint, "late evidence") {
		t.Fatal("checkpoint reread live source")
	}
	if len(first.carry) == 0 {
		t.Fatal("fixture has no dialog carry")
	}
	first.carry[0].Text = "caller mutation"
	cp, second, err := fold.Fold(context.Background())
	if err != nil || cp != first.checkpoint || !reflect.DeepEqual(second, wantCarry) {
		t.Fatal("repeat fold changed result or shared carry backing array")
	}
	f.pool.mu.Lock()
	calls := len(f.pool.requests)
	f.pool.mu.Unlock()
	if calls != 1 {
		t.Fatalf("repeat fold re-entered pool %d times", calls)
	}
}

func TestCompanionPooledCancellationHasNoAuditCut(t *testing.T) {
	for _, mode := range []string{"caller", "handoff", "session_close", "runner_close"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			fold := f.begin(t)
			ctx, cancel := context.WithCancel(context.Background())
			answer := startCompanionFold(t, fold, ctx)
			t.Cleanup(cancel)
			awaitSummaryRequest(t, f.pool)
			switch mode {
			case "caller":
				cancel()
			case "handoff":
				f.r.CancelCompanionHandoff(f.id)
			case "session_close":
				if _, err := f.r.CloseConversation(f.id); err != nil {
					t.Fatal(err)
				}
			case "runner_close":
				f.r.Close()
			}
			wstestutil.WaitSignal(t, "cancellation reaches companion pool", f.pool.canceled)
			got := awaitCompanionFold(t, answer)
			if !errors.Is(got.err, context.Canceled) || got.checkpoint != "" || got.carry != nil {
				t.Fatalf("canceled result=%+v", got)
			}
			if err := fold.RecordCut(); err == nil {
				t.Fatal("canceled fold accepted audit cut")
			}
			if len(companionHandoffCuts(f.audit)) != 0 {
				t.Fatal("cancellation wrote a compaction cut")
			}
			if mode == "caller" || mode == "handoff" {
				if !f.r.IsCompanionHandoffHeld(f.id) {
					t.Fatal("cancellation released durable input hold")
				}
			}
			assertSummaryLog(t, f.log, f.id, "outcome", "aborted")
		})
	}
}

func TestCompanionPooledUnwiredKeepsSynchronousCarry(t *testing.T) {
	for _, mode := range []string{"unwired", "disabled_route"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			wiring := CompactionSummaryWiring{}
			if mode == "disabled_route" {
				wiring.Pool = f.pool
			}
			f.r.SetCompactionSummary(wiring)
			fold, err := f.r.PrepareCompanionFold(f.id)
			if err != nil || fold != nil {
				t.Fatalf("Prepare=%v, %v", fold, err)
			}
			fold, err = f.r.BeginCompanionHandoff(f.id)
			if err != nil || fold != nil || f.r.IsCompanionHandoffHeld(f.id) {
				t.Fatalf("Begin=%v, %v; hold=%v", fold, err, f.r.IsCompanionHandoffHeld(f.id))
			}
			cp, carry, err := f.r.CompanionHandoffCarry(f.id, "")
			if err != nil || cp == "" || len(carry) == 0 || !strings.Contains(cp, "source dialog anchor") {
				t.Fatalf("synchronous carry=%q rows=%d err=%v", cp, len(carry), err)
			}
			f.c.do(func() {
				if f.c.proc == nil {
					t.Error("unwired Begin stopped the source")
				}
			})
			f.pool.mu.Lock()
			calls := len(f.pool.requests)
			f.pool.mu.Unlock()
			if calls != 0 {
				t.Fatal("unwired handoff invoked inference")
			}
		})
	}
}

func TestCompanionPooledAuditAppendRetry(t *testing.T) {
	f := newCompanionPooledFixture(t)
	var mu sync.Mutex
	attempts := 0
	f.audit.fail = func(ev wsaudit.Envelope) error {
		if ev.Kind != wsaudit.KindCompaction {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts == 1 {
			return errors.New("fixture audit append failure")
		}
		return nil
	}
	fold := f.begin(t)
	close(f.pool.release)
	cp, _, err := fold.Fold(context.Background())
	if err != nil || cp == "" {
		t.Fatalf("Fold=%q, %v", cp, err)
	}
	dst := stageCompanionHeldTarget(t, f.r, f.id)
	var firstCutErr error
	if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { firstCutErr = fold.RecordCut() }); err != nil {
		t.Fatal(err)
	}
	if firstCutErr == nil {
		t.Fatal("audit append failure swallowed")
	}
	if len(companionHandoffCuts(f.audit)) != 0 {
		t.Fatal("failed audit append recorded a cut")
	}
	if err := fold.RecordCut(); err != nil {
		t.Fatal(err)
	}
	if err := fold.RecordCut(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := attempts
	mu.Unlock()
	if n != 2 || len(companionHandoffCuts(f.audit)) != 1 {
		t.Fatalf("audit retry attempts=%d cuts=%d", n, len(companionHandoffCuts(f.audit)))
	}
}

// Only full-window reads block. The real store still applies record/kind/byte
// limits and observes appends made after Begin's frozen boundary.
type companionFoldAuditReader struct {
	AuditWindowReader
	t        *testing.T
	entered  chan struct{}
	release  chan struct{}
	canceled chan struct{}
	once     sync.Once
	readErr  error
}

func (r *companionFoldAuditReader) CurrentWindow(ctx context.Context, session string, lim wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	full := lim.MaxBytes == compactionAuditReadBudget && lim.MaxRecords == 0
	budget := compactionCaptureDrainBudget
	if full {
		budget = compactionAuditReadTimeout
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > budget {
		r.t.Errorf("audit read lacks its bounded context: full=%v deadline=%v", full, deadline)
	}
	if full {
		r.once.Do(func() { close(r.entered) })
		select {
		case <-ctx.Done():
			close(r.canceled)
			return wsauditstore.CompactionWindow{}, ctx.Err()
		case <-r.release:
		}
		if r.readErr != nil {
			return wsauditstore.CompactionWindow{}, r.readErr
		}
	}
	return r.AuditWindowReader.CurrentWindow(ctx, session, lim)
}

func (r *companionFoldAuditReader) LatestCompaction(ctx context.Context, session string) (wsaudit.Envelope, bool, error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > compactionCaptureDrainBudget {
		r.t.Errorf("prior lookup lacks its short capture deadline: %v", deadline)
	}
	return r.AuditWindowReader.LatestCompaction(ctx, session)
}

func companionFoldAuditStore(t *testing.T, f *companionPooledFixture) *wsauditstore.Store {
	t.Helper()
	store, err := wsauditstore.Open(wsauditstore.Options{Root: t.TempDir(), SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.r.mu.Lock()
	f.r.opts.AuditWindow = store
	f.r.mu.Unlock()
	return store
}

func gateCompanionFoldAudit(t *testing.T, f *companionPooledFixture, store *wsauditstore.Store) *companionFoldAuditReader {
	t.Helper()
	r := &companionFoldAuditReader{AuditWindowReader: store, t: t,
		entered: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{})}
	f.r.mu.Lock()
	f.r.opts.AuditWindow = r
	f.r.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-r.release:
		default:
			close(r.release)
		}
	})
	return r
}

func TestCompanionPooledAuditReadOutsideLifecycleLocks(t *testing.T) {
	for _, mode := range []string{"caller", "handoff", "session_close", "runner_close"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			store := companionFoldAuditStore(t, f)
			if err := store.Append(context.Background(), wsaudit.Envelope{
				V: wsaudit.SchemaVersion, ID: "capture-boundary", Seq: 1, At: time.Now(), Session: f.id,
				Harness: BackendClaude, Kind: wsaudit.KindAssistantText, Out: "audit capture anchor",
			}); err != nil {
				t.Fatal(err)
			}
			reader := gateCompanionFoldAudit(t, f, store)
			var launchMu sync.Mutex // The production caller's launch fence.
			type beginAnswer struct {
				fold *CompanionFold
				err  error
			}
			begun := make(chan beginAnswer, 1)
			beginDone := make(chan struct{})
			go func() {
				defer close(beginDone)
				launchMu.Lock()
				fold, err := f.r.BeginCompanionHandoff(f.id)
				launchMu.Unlock()
				begun <- beginAnswer{fold, err}
			}()
			t.Cleanup(func() {
				select {
				case <-reader.release:
				default:
					close(reader.release)
				}
				wstestutil.WaitSignal(t, "Begin goroutine exits", beginDone)
			})
			got, returned := wstestutil.WaitSignalOr(t, "Begin returns before full audit read", reader.entered, begun)
			if !returned {
				t.Fatal("Begin entered the full-window read while holding lifecycle locks")
			}
			if got.err != nil || got.fold == nil {
				t.Fatalf("Begin=%v, %v", got.fold, got.err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			answer := startCompanionFold(t, got.fold, ctx)
			t.Cleanup(cancel)
			wstestutil.WaitSignal(t, "full-window audit read starts in Fold", reader.entered)
			if !launchMu.TryLock() {
				t.Fatal("full-window read retained launch lock")
			}
			launchMu.Unlock()
			if !f.r.resumeMu.TryLock() {
				t.Fatal("full-window read retained runner lifecycle lock")
			}
			f.r.resumeMu.Unlock()
			actorDone := make(chan struct{})
			go func() { f.c.do(func() {}); close(actorDone) }()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "actor probe exits", actorDone) })
			wstestutil.WaitSignal(t, "actor remains responsive during full audit read", actorDone)
			switch mode {
			case "caller":
				cancel()
			case "handoff":
				f.r.CancelCompanionHandoff(f.id)
			case "session_close":
				if _, err := f.r.CloseConversation(f.id); err != nil {
					t.Fatal(err)
				}
			case "runner_close":
				f.r.Close()
			}
			wstestutil.WaitSignal(t, "cancellation interrupts full audit read", reader.canceled)
			folded := awaitCompanionFold(t, answer)
			if !errors.Is(folded.err, context.Canceled) || folded.checkpoint != "" || folded.carry != nil {
				t.Fatalf("canceled audit fold=%+v", folded)
			}
			if err := got.fold.RecordCut(); err == nil || len(companionHandoffCuts(f.audit)) != 0 {
				t.Fatal("canceled audit read produced a publishable checkpoint or cut")
			}
			f.pool.mu.Lock()
			calls := len(f.pool.requests)
			f.pool.mu.Unlock()
			if starts, _, _ := f.b.snapshot(); len(starts) != 1 || calls != 0 {
				t.Fatalf("canceled audit read launched inference/replacement: pool=%d starts=%d", calls, len(starts))
			}
			assertSummaryLog(t, f.log, f.id, "outcome", "aborted")
		})
	}
}

func TestCompanionPooledDeferredAuditPreservesFrozenEvidence(t *testing.T) {
	for _, mode := range []string{"success", "pool_error", "read_timeout", "changed_window"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			store := companionFoldAuditStore(t, f)
			live := newLiveSurface(f.r)
			prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
			prior.Prose[0] = live.text("frozen authored summary")
			meta, ok := wscompact.EncodeCompactionSummaryMeta(prior)
			if !ok {
				t.Fatal("cannot encode fixture summary")
			}
			appendAudit := func(id string, seq uint64, kind wsaudit.Kind, body string, metadata map[string]any) {
				t.Helper()
				if err := store.Append(context.Background(), wsaudit.Envelope{
					V: wsaudit.SchemaVersion, ID: id, Seq: seq, At: time.Now(), Session: f.id, Harness: BackendClaude,
					Kind: kind, Out: body, Meta: metadata,
				}); err != nil {
					t.Fatal(err)
				}
			}
			appendAudit("frozen-cut", 1, wsaudit.KindCompaction, "frozen prior output", map[string]any{wsaudit.MetaCompactionSummary: meta})
			appendAudit("frozen-dialog", 2, wsaudit.KindAssistantText, live.text("full window anchor"), nil)
			appendAudit("frozen-failure", 3, wsaudit.KindToolResult, live.text("frozen failed tool"), map[string]any{"failed": true})
			mechanical, wantCarry, err := f.r.CompanionHandoffCarry(f.id, "")
			if err != nil {
				t.Fatal(err)
			}
			reader := gateCompanionFoldAudit(t, f, store)
			if mode == "read_timeout" {
				reader.readErr = context.DeadlineExceeded
			}
			if mode == "pool_error" || mode == "read_timeout" {
				f.pool.err = ErrEphemeralPoolClosed
			}
			fold := f.begin(t)
			ctx, cancel := context.WithCancel(context.Background())
			answer := startCompanionFold(t, fold, ctx)
			t.Cleanup(cancel)
			wstestutil.WaitSignal(t, "deferred full audit read enters gate", reader.entered)
			if mode == "changed_window" {
				appendAudit("late-cut", 4, wsaudit.KindCompaction, "post-freeze cut output", nil)
			}
			appendAudit("late-evidence", 5, wsaudit.KindAssistantText, "post-freeze audit evidence", nil)
			if err := wslive.AppendRing(carryRing(f.r, f.id), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "post-freeze ring evidence"}}); err != nil {
				t.Fatal(err)
			}
			close(reader.release)
			req := awaitSummaryRequest(t, f.pool)
			if strings.Contains(req.Prompt, "post-freeze") || live.leaks(req.Prompt) {
				t.Fatal("summary prompt leaked post-freeze evidence or a live token")
			}
			// Structured prior prose takes precedence over the raw cut output.
			live.assert(t, "frozen prior summary", req.Prompt, "frozen authored summary")
			if mode == "success" || mode == "pool_error" {
				live.assert(t, "fold prompt", req.Prompt, "full window anchor", "frozen failed tool")
			}
			close(f.pool.release)
			got := awaitCompanionFold(t, answer)
			if got.err != nil || !reflect.DeepEqual(got.carry, wantCarry) {
				t.Fatalf("deferred result changed carry: %v", got.err)
			}
			if (mode == "pool_error" || mode == "read_timeout") && got.checkpoint != mechanical {
				t.Fatal("deferred read changed mechanical checkpoint bytes")
			}
			if strings.Contains(got.checkpoint, "post-freeze") || live.leaks(got.checkpoint) {
				t.Fatal("checkpoint leaked post-freeze evidence or live token")
			}
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			var cutErr error
			if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { cutErr = fold.RecordCut() }); err != nil {
				t.Fatal(err)
			}
			if cutErr != nil {
				t.Fatal(cutErr)
			}
			cuts := companionHandoffCuts(f.audit)
			if len(cuts) != 1 || cuts[0].Meta["prev_cut_id"] != "frozen-cut" || cuts[0].Out != got.checkpoint {
				t.Fatalf("frozen cut linkage/checkpoint changed: %+v", cuts)
			}
			if _, ok := cuts[0].Meta[wsaudit.MetaCompactionSummary]; !ok {
				t.Fatal("cut lost structured summary metadata")
			}
		})
	}
}
