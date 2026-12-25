package wsagent

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Regression tests for the barrier-fresh seal snapshot: the seal a drain
// covers is fixed at the drain's own synchronization point, never
// re-read after the drain releases its locks. Every wait is causal
// (loop gates, the fake backend send gate, the gated cascade); no
// timing sleeps.

// TestTreeWakeSealSnapshotExcludesAfterDrainAdmission: with the tree
// barrier held and the grandchild loop gated (so the test drives the
// drain itself), message A is drained, then B is admitted after the
// drain. The drain's seal must cover A only — B keeps a higher seal
// and stays owed a release wake instead of being marked consumed by
// A's turn. A PageInput admission (which counts pageInputs, not sends)
// must likewise be covered by the seal even though the drain's Send
// coverage does not move.
func TestTreeWakeSealSnapshotExcludesAfterDrainAdmission(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	r := fx.h.runner
	grand := r.conv(fx.tree.grand)

	entered := make(chan struct{})
	gate := make(chan struct{})
	var once sync.Once
	releaseLoop := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(releaseLoop)
	go func() {
		grand.do(func() {
			close(entered)
			<-gate
		})
	}()
	wstestutil.WaitSignal(t, "grandchild loop gated", entered)

	r.mu.Lock()
	r.fenceTreeWakeLocked([]string{fx.tree.grand})
	r.mu.Unlock()
	defer func() {
		releaseLoop()
		fx.h.quiesce(fx.tree.grand)
		r.unfenceTreeWake([]string{fx.tree.grand})
		fx.h.quiesce(fx.tree.grand)
	}()

	base := grand.treeFreshSeq.Load()
	if _, err := r.Send(fx.tree.grand, "seal turn A"); err != nil {
		t.Fatalf("Send A: %v", err)
	}
	seqA := grand.treeFreshSeq.Load()
	if seqA != base+1 {
		t.Fatalf("Send A seal = %d, want %d", seqA, base+1)
	}

	recs, covered, seal := grand.drainUnconfirmedInboxSealed(false, nil)
	if len(recs) != 1 || !strings.Contains(recs[0].Entry.Text(), "seal turn A") {
		t.Fatalf("drained records = %+v, want turn A only", recs)
	}
	if covered != grand.sendCount() {
		t.Fatalf("drain coverage = %d, want sends %d", covered, grand.sendCount())
	}
	if seal.freshSeq != seqA {
		t.Fatalf("drain seal = %d, want turn A's seal %d", seal.freshSeq, seqA)
	}

	// B is admitted after the drain released its locks: it must keep a
	// higher seal than the drain covered and remain held in the inbox.
	if _, err := r.Send(fx.tree.grand, "seal turn B"); err != nil {
		t.Fatalf("Send B: %v", err)
	}
	seqB := grand.treeFreshSeq.Load()
	if seqB != seqA+1 {
		t.Fatalf("Send B seal = %d, want %d", seqB, seqA+1)
	}
	if seal.freshSeq != seqB-1 {
		t.Fatalf("drain seal %d covers B's seal %d; B would be swallowed by A's turn", seal.freshSeq, seqB)
	}
	held, err := wsinbox.Held(grand.inbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || !strings.Contains(held[0].Entry.Text(), "seal turn B") {
		t.Fatalf("held inbox after drain+Send B = %+v, want B only", held)
	}

	// A committed PageInput is genuine fresh work too, but counts
	// pageInputs rather than sends: the next drain's seal must cover it
	// while its Send coverage stays put.
	sendsBefore := grand.sendCount()
	inbox := wsinbox.Dir(wsdashboard.SessionDir(fx.h.dir, fx.tree.grand))
	if err := r.PageInput(fx.tree.grand, func() bool {
		if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{User: true, Parts: []string{"seal page input"}}, fx.h.opts.Now()); err != nil {
			t.Errorf("wsinbox.Send: %v", err)
			return false
		}
		return true
	}); err != nil {
		t.Fatalf("PageInput: %v", err)
	}
	if got := grand.sendCount(); got != sendsBefore {
		t.Fatalf("PageInput moved sends %d -> %d, want unchanged", sendsBefore, got)
	}
	seqPage := grand.treeFreshSeq.Load()
	if seqPage != seqB+1 {
		t.Fatalf("PageInput seal = %d, want %d", seqPage, seqB+1)
	}
	recs, covered, seal = grand.drainUnconfirmedInboxSealed(false, nil)
	if covered != sendsBefore {
		t.Fatalf("second drain coverage = %d, want unchanged sends %d", covered, sendsBefore)
	}
	if seal.freshSeq != seqPage {
		t.Fatalf("second drain seal = %d, want page input's seal %d", seal.freshSeq, seqPage)
	}
	var texts []string
	for _, rec := range recs {
		texts = append(texts, rec.Entry.Text())
	}
	if len(recs) != 2 || !slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "seal turn B") }) ||
		!slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "seal page input") }) {
		t.Fatalf("second drain texts = %q, want B and the page input", texts)
	}
}

// TestStopTreeWakeAfterDrainAdmissionNotSwallowedByPriorTurn: the
// finding's race end to end. With the barrier held and a process
// running, turn A is drained and parked inside the process send; B is
// admitted after that drain. A's delivery must consume only A's seal,
// so when the conversation is then latched and stopped, the barrier
// release owes B a wake and B starts the next process.
func TestStopTreeWakeAfterDrainAdmissionNotSwallowedByPriorTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{"chat": chatProfile})
	id := h.create("chat").ID
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("conversation not resident")
	}

	if _, err := h.runner.Send(id, "initial prompt"); err != nil {
		t.Fatal(err)
	}
	p0 := h.backend.waitProc(t, 0)
	if sent := p0.nextSent(t); !strings.Contains(sent, "initial prompt") {
		t.Fatalf("first proc sent %q, want the initial prompt", sent)
	}

	r := h.runner
	r.mu.Lock()
	r.fenceTreeWakeLocked([]string{id})
	r.mu.Unlock()
	unfenced := false
	defer func() {
		if !unfenced {
			r.unfenceTreeWake([]string{id})
		}
	}()

	gate := h.backend.gateSends(t)
	if _, err := h.runner.Send(id, "turn A text"); err != nil {
		t.Fatal(err)
	}
	seqA := c.treeFreshSeq.Load()
	p0.reply("initial done")
	// The loop has drained A (its seal is fixed) and is parked inside
	// the process send: exactly the after-drain window.
	gate.awaitEntered(t)

	if _, err := h.runner.Send(id, "turn B text"); err != nil {
		t.Fatal(err)
	}
	seqB := c.treeFreshSeq.Load()
	if seqB != seqA+1 {
		t.Fatalf("B seal = %d, want A's %d + 1", seqB, seqA)
	}

	gate.release()
	// A loop step queued now runs after A's submit step (the reqs case
	// first folds in B's inbox signal, whose kick finds A's turn
	// running), so the consumed seal it observes is A's delivery's.
	c.do(func() {})
	if got := c.treeFreshConsumed.Load(); got != seqA {
		t.Fatalf("consumed seal after A = %d, want A's %d (B at %d swallowed)", got, seqA, seqB)
	}

	c.do(func() { c.latchTreeWake() })
	if _, err := h.runner.stop(id, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "process stopped behind the barrier", func() bool { return !h.state(id).Process })
	if !c.treeWakeLatched.Load() {
		t.Fatal("latch lost before barrier release")
	}

	unfenced = true
	r.unfenceTreeWake([]string{id})
	eventually(t, "held B to wake a new process on release", func() bool { return h.state(id).Process })
	p1 := h.backend.waitProc(t, 1)
	if sent := p1.nextSent(t); !strings.Contains(sent, "turn B text") {
		t.Fatalf("second proc sent %q, want held B", sent)
	}
}

// TestStopTreeWakeOldPreBarrierMailStaysResidual: mailbox mail claimed
// into the record before the cascade fences (signaled and claimed
// pre-barrier, held behind a pending settlement so no turn delivers
// it) is residual work: the barrier release must not wake the stopped
// tree for it, the mail stays preserved, and a later genuine send
// still wakes the leaf.
//
// The ambient heartbeat is pinned off: it would retry the hand-set
// empty settlement hold, which completes and lets the buffered inbox
// signal kick a turn that delivers the mail before the cascade latches
// the grandchild (an unlatched, non-residual delivery, not the case
// under test).
func TestStopTreeWakeOldPreBarrierMailStaysResidual(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t, withoutAmbientHeartbeat)
	grand := fx.h.runner.conv(fx.tree.grand)

	fx.sleepProcess(t, fx.tree.grand)
	grand.do(func() { grand.pendingSettlement = &settlementRetry{} })

	key := fx.h.record(fx.tree.grand).WSKey
	fx.h.mail.deliverFrom(key, fx.tree.lead, "old pre-barrier mail")
	eventually(t, "old mail claimed pre-barrier", func() bool {
		return slices.ContainsFunc(fx.h.record(fx.tree.grand).Mail, func(m string) bool {
			return strings.Contains(m, "old pre-barrier mail")
		})
	})

	// The settlement gate clears while the cascade is parked at the
	// root exec gate (the grandchild already retired and latched), so
	// nothing but a genuine wake can start it after the release.
	resCh, errCh, release := gatedCascade(t, fx)
	var held, latched bool
	grand.do(func() {
		held = grand.pendingSettlement != nil
		latched = grand.treeWakeLatched.Load()
		grand.pendingSettlement = nil
	})
	if !held || !latched {
		t.Fatalf("before clearing the hold: held=%v latched=%v, want both (mail must stay pre-latch residual)", held, latched)
	}
	// An ambient heartbeat behind the latch must not deliver it either.
	grand.do(grand.heartbeat)
	fx.h.quiesce(fx.tree.grand)
	if fx.h.state(fx.tree.grand).Process {
		t.Fatal("grandchild process survived its retirement")
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}

	// The release wake evaluated with the old mail already claimed: it
	// must not have started the stopped tree. quiesce is causal here —
	// the loop folds any queued inbox signal in before the step runs.
	fx.h.quiesce(fx.tree.grand)
	if fx.h.state(fx.tree.grand).Process {
		t.Fatal("old pre-barrier mail re-woke the tree on barrier release")
	}
	var heldMail []string
	grand.do(func() {
		grand.mu.Lock()
		heldMail = slices.Clone(grand.rec.Mail)
		for _, q := range grand.rec.Queued {
			heldMail = append(heldMail, q.Text)
		}
		grand.mu.Unlock()
	})
	if !slices.ContainsFunc(heldMail, func(s string) bool { return strings.Contains(s, "old pre-barrier mail") }) {
		t.Fatalf("old mail not preserved behind the latch: %q", heldMail)
	}
	if !grand.treeWakeLatched.Load() {
		t.Fatal("latch cleared by the release; old mail treated as the wake")
	}

	if _, err := fx.h.runner.Send(fx.tree.grand, "genuine wake"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "genuine send to wake grandchild", func() bool { return fx.h.state(fx.tree.grand).Process })
	fx.assertRunnerFencesReleased(t)
}
