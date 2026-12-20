package wsagent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Regression tests for the partial-durable-claim seal accounting: a claim
// plan that excludes a refused cron must not preserve the barrier-fresh
// seal of a fresh operator input that was actually delivered (an old,
// pre-barrier cron is residual work behind the tree-stop latch), and it
// must preserve the seal when the excluded cron itself was admitted
// fresh during the barrier (that cron is owed the release wake). Every
// wait is causal: the gated first model request, request observation,
// idle/quiesce loop folds and the consent-refusal settlement wait. No
// timing sleeps.

// treeCronFixture builds a durable OpenAI (Werk) lead whose first two
// model requests block until releaseFirst / releaseSecond close; later
// requests return at once. Background consent stays off, so cron
// prompts are refused. Gating the operator request keeps its turn in
// flight at latch/stop time, so no follow-up kick can settle the
// excluded cron before the barrier release evaluates.
func treeCronFixture(t *testing.T) (*leadHarness, string, *conv, *werkModel, chan cronModelRequest, chan struct{}, chan struct{}) {
	t.Helper()
	requests := make(chan cronModelRequest, 8)
	releaseFirst := make(chan struct{})
	releaseSecond := make(chan struct{})
	observe := func(ctx context.Context, req werk.Request) {
		requests <- cronModelRequest{werk.InteractiveTurn(ctx), req.Input}
	}
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			observe(ctx, req)
			select {
			case <-releaseFirst:
				return werkMessage("initial done")(ctx, req)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			observe(ctx, req)
			select {
			case <-releaseSecond:
				return werkMessage("operator done")(ctx, req)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			observe(ctx, req)
			return werkMessage("wake done")(ctx, req)
		},
		func(ctx context.Context, req werk.Request) (*werk.Response, error) {
			observe(ctx, req)
			return werkMessage("wake done")(ctx, req)
		},
	}}
	h, _, _ := werkHarnessWithBackend(t, model, WerkBackend{credentials: cronPlanStatus{}})
	id := h.lead(BackendWerk, LeadOptions{Provider: string(wscred.ProviderOpenAI), Model: "fixture-model"}).ID
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("conversation not resident")
	}
	h.send(id, "initial prompt")
	if req := nextCronModelRequest(t, requests); !req.contains("initial prompt") {
		t.Fatalf("first request = %+v, want the initial prompt", req)
	}
	return h, id, c, model, requests, releaseFirst, releaseSecond
}

func fenceTreeBarrier(t *testing.T, r *Runner, id string) {
	t.Helper()
	r.mu.Lock()
	r.fenceTreeWakeLocked([]string{id})
	r.mu.Unlock()
}

// cronPromptPresent reports whether prompt is still held or claimed in
// the inbox (a refused cron mid-turn sits in pending claims, not held).
func cronPromptPresent(t *testing.T, c *conv, prompt string) bool {
	t.Helper()
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(held, func(rec wsinbox.Record) bool { return strings.Contains(rec.Entry.Text(), prompt) }) {
		return true
	}
	pending, err := wsinbox.PendingClaims(c.inbox, nil)
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(pending, func(rec wsinbox.Record) bool { return strings.Contains(rec.Entry.Text(), prompt) })
}

// TestStopTreeOldRefusedCronDoesNotRestartAfterFreshOperatorDelivered:
// a cron held refused from before the tree barrier, a fresh operator
// send admitted during the barrier and delivered by the running
// process, then latch + stop + barrier release. The delivered
// operator's seal must be consumed, so the release owes no wake: the
// old cron alone must not restart the stopped process. A later genuine
// send still wakes the conversation (without the cron prompt).
func TestStopTreeOldRefusedCronDoesNotRestartAfterFreshOperatorDelivered(t *testing.T) {
	t.Parallel()
	h, id, c, _, requests, releaseFirst, _ := treeCronFixture(t)
	r := h.runner

	oldMark := wsinbox.Cron{ID: "cron-tree-old", Name: "old", At: "2026-03-10T09:00:00Z"}
	const oldPrompt = "scheduled before barrier"
	if ok, err := r.DeliverCron(id, oldMark, oldPrompt); !ok || err != nil {
		t.Fatalf("DeliverCron (pre-barrier) = %v, %v", ok, err)
	}
	h.quiesce(id)
	if seq := c.treeFreshSeq.Load(); seq != 0 {
		t.Fatalf("pre-barrier cron sealed fresh seq = %d, want 0", seq)
	}

	fenceTreeBarrier(t, r, id)
	unfenced := false
	defer func() {
		if !unfenced {
			r.unfenceTreeWake([]string{id})
		}
	}()

	opsBefore := c.treeFreshSeq.Load()
	h.send(id, "operator fresh during barrier")
	seqOp := c.treeFreshSeq.Load()
	if seqOp != opsBefore+1 {
		t.Fatalf("operator seal = %d, want %d", seqOp, opsBefore+1)
	}

	close(releaseFirst)
	if req := nextCronModelRequest(t, requests); !req.interactive || !req.contains("operator fresh during barrier") || req.contains(oldPrompt) {
		t.Fatalf("operator request interactive=%v, operator=%v, old cron=%v", req.interactive, req.contains("operator fresh during barrier"), req.contains(oldPrompt))
	}
	h.quiesce(id)
	if got := c.treeFreshConsumed.Load(); got != seqOp {
		t.Fatalf("consumed seal after delivered operator = %d, want %d (old excluded cron preserved it)", got, seqOp)
	}
	if !cronPromptPresent(t, c, oldPrompt) {
		t.Fatal("old refused cron was drained by the operator turn")
	}

	c.do(func() { c.latchTreeWake() })
	if _, err := r.stop(id, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "process stopped behind the barrier", func() bool { return !h.state(id).Process })
	if !c.treeWakeLatched.Load() {
		t.Fatal("latch lost before barrier release")
	}

	unfenced = true
	r.unfenceTreeWake([]string{id})
	// quiesce folds any release wake signal into the loop before the
	// empty step runs, so a wrongful restart would be visible here.
	h.quiesce(id)
	if h.state(id).Process {
		t.Fatal("old pre-barrier refused cron restarted the stopped process at barrier release")
	}
	if !c.treeWakeLatched.Load() {
		t.Fatal("latch cleared by the release; old cron treated as the wake")
	}
	if !cronPromptPresent(t, c, oldPrompt) {
		t.Fatal("old refused cron lost behind the latch")
	}

	// Resumability: a genuine send wakes the conversation, and the old
	// cron still does not ride along.
	h.send(id, "genuine wake after stop")
	eventually(t, "genuine send to wake a new process", func() bool { return h.state(id).Process })
	if req := nextCronModelRequest(t, requests); req.contains(oldPrompt) || !req.contains("genuine wake after stop") && !req.contains("operator fresh during barrier") {
		t.Fatalf("wake request = %+v, want genuine/operator resubmit without the old cron", req)
	}
	h.idle(id)
}

// TestStopTreeFreshRefusedCronKeepsSealOwed: the positive direction.
// A cron admitted during the barrier (sealed fresh) and excluded from
// the operator turn that the running process delivers is genuinely
// pending fresh work: the operator drain must not consume its seal.
// The fresh cron then settles as its consent refusal (on the running
// process's follow-up drain) and never reaches the model; latch +
// stop + release owe no further wake for it.
func TestStopTreeFreshRefusedCronKeepsSealOwed(t *testing.T) {
	t.Parallel()
	h, id, c, model, requests, releaseFirst, releaseSecond := treeCronFixture(t)
	r := h.runner

	fenceTreeBarrier(t, r, id)
	unfenced := false
	defer func() {
		if !unfenced {
			r.unfenceTreeWake([]string{id})
		}
	}()

	freshMark := wsinbox.Cron{ID: "cron-tree-fresh", Name: "fresh", At: "2026-03-10T09:00:00Z"}
	const freshPrompt = "scheduled during barrier"
	opsBefore := c.treeFreshSeq.Load()
	if ok, err := r.DeliverCron(id, freshMark, freshPrompt); !ok || err != nil {
		t.Fatalf("DeliverCron (during barrier) = %v, %v", ok, err)
	}
	seqCron := c.treeFreshSeq.Load()
	if seqCron != opsBefore+1 {
		t.Fatalf("fresh cron seal = %d, want %d", seqCron, opsBefore+1)
	}
	h.send(id, "operator after fresh cron")
	seqOp := c.treeFreshSeq.Load()
	if seqOp != seqCron+1 {
		t.Fatalf("operator seal = %d, want %d", seqOp, seqCron+1)
	}
	h.quiesce(id)
	if !cronPromptPresent(t, c, freshPrompt) {
		t.Fatal("fresh cron not held during the barrier")
	}

	close(releaseFirst)
	if req := nextCronModelRequest(t, requests); !req.interactive || !req.contains("operator after fresh cron") || req.contains(freshPrompt) {
		t.Fatalf("operator request interactive=%v, operator=%v, fresh cron=%v", req.interactive, req.contains("operator after fresh cron"), req.contains(freshPrompt))
	}
	close(releaseSecond)
	h.idle(id)
	h.quiesce(id)
	if got := c.treeFreshConsumed.Load(); got >= seqOp {
		t.Fatalf("consumed seal = %d consumed the excluded fresh cron's seal %d", got, seqCron)
	}
	c.do(func() { c.latchTreeWake() })
	if _, err := r.stop(id, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "process stopped behind the barrier", func() bool { return !h.state(id).Process })

	unfenced = true
	r.unfenceTreeWake([]string{id})
	// The fresh cron settles as a consent refusal (on the running
	// process's follow-up drain or the release wake's drain); it never
	// reaches the model.
	waitForCronConsentRefusal(t, h, id)
	if cronPromptPresent(t, c, freshPrompt) {
		t.Fatal("fresh cron still held after its consent refusal")
	}
	if n := model.requestCount(); n != 2 {
		t.Fatalf("model requests = %d, want initial + operator only", n)
	}
}
