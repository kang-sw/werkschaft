package wsagent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cancelRetiredClaudeBackend struct {
	ClaudeBackend
	*cancelStartBackend
}

func (b *cancelRetiredClaudeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return b.cancelStartBackend.Start(ctx, spec)
}

type retiredShutdownFixture struct {
	h             *leadHarness
	id            string
	key           string
	hint          string
	oldHolder     string
	c             *conv
	release1      func()
	cancelBackend *cancelRetiredClaudeBackend
}

func setupRetiredSummaryShutdownFixture(t *testing.T, role string, wrapCancel bool, userPrompt, assistantReply string) *retiredShutdownFixture {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()

	var cancelBackend *cancelRetiredClaudeBackend
	if wrapCancel {
		base, ok := reg.Backend.(ClaudeBackend)
		if !ok {
			t.Fatalf("Claude backend = %T, want ClaudeBackend", reg.Backend)
		}
		cs := newCancelStartBackend(base)
		cs.block.Store(false)
		cancelBackend = &cancelRetiredClaudeBackend{ClaudeBackend: base, cancelStartBackend: cs}
		reg.Backend = cancelBackend
	}
	h.opts.Backends[BackendClaude] = reg

	if role == "worker" {
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		for _, kv := range [][2]string{
			{wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS},
			{"compaction.worker_advisory", "50%|160k"},
			{"compaction.worker_hard", "80%|200k"},
		} {
			if err := resolver.Set(kv[0], kv[1], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
		}
		NotifyCompactionConfigChanged()
	}

	h.start()
	if cancelBackend != nil {
		// Registered after h.start()'s Close cleanup so abort runs first.
		t.Cleanup(func() { close(cancelBackend.abort) })
	}

	pool1 := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool1)
	release1 := releaseSummaryOnce(pool1)
	t.Cleanup(release1)

	var (
		id, h1, key, hint string
		resume            = true
	)
	if role == "lead" {
		id, h1 = h.runLead(userPrompt)
		h.holders.out(h1, turnLines("sess-1", "u1", assistantReply)...)
		h.idle(id)
		waitHolderSeqApplied(t, h, id, h1)
		key = h.record(id).WSKey
		hint = hintFixture(key)
		if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
	} else {
		h.globalProfile("compact-worker", `{"backend":"claude"}`)
		h.holders.setControl("get_context_usage", "", `{"totalTokens":4193,"maxTokens":320000,"rawMaxTokens":320000,"autocompactSource":"env"}`)
		worker, err := h.runner.Spawn(SpawnSpec{Profile: "compact-worker", Root: h.root, Prompt: userPrompt})
		if err != nil {
			t.Fatalf("Spawn worker: %v", err)
		}
		id = worker.ID
		h1 = h.holder(id)
		eventually(t, "initial worker turn dispatched", func() bool { return len(h.userInputs(h1)) == 1 })
		key = h.record(id).WSKey
		hint = hintFixture(key)
		// Workers retire their process at turn end, so queue while the turn is open.
		if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		h.holders.out(h1, stateLine(HarnessRunning), initLine("sess-1", "dontAsk"), replyLine("u1", assistantReply), resultLine(), stateLine(HarnessIdle))
	}
	awaitRestartSummaryRequest(t, pool1)

	rec := h.record(id)
	if rec.HolderID != "" || rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageRetired || !rec.PendingCompaction.Resume || rec.PendingCompaction.Hint != hint {
		t.Fatalf("pre-shutdown retired record = %+v (holder=%q), want stage=%q resume=true hint=%q", rec.PendingCompaction, rec.HolderID, compactStageRetired, hint)
	}
	c := h.runner.conv(id)
	if c == nil {
		t.Fatalf("missing conversation %q", id)
	}
	var hasSummaryPending bool
	c.do(func() { hasSummaryPending = c.summaryPending != nil })
	if !hasSummaryPending {
		t.Fatal("summaryPending is nil while summary pool is blocked")
	}

	return &retiredShutdownFixture{
		h:             h,
		id:            id,
		key:           key,
		hint:          hint,
		oldHolder:     h1,
		c:             c,
		release1:      release1,
		cancelBackend: cancelBackend,
	}
}

func assertQuitStillOpen(t *testing.T, r *Runner, when string) {
	t.Helper()
	select {
	case <-r.quit:
		t.Fatalf("runner.quit closed unexpectedly %s", when)
	default:
	}
}

func assertRetiredPendingPreserved(t *testing.T, f *retiredShutdownFixture, when string) {
	t.Helper()
	var memPC *PendingCompaction
	var memPending bool
	f.c.do(func() {
		memPC = clonePendingCompaction(f.c.rec.PendingCompaction)
		memPending = f.c.summaryPending != nil
	})
	if memPending {
		t.Fatalf("%s: summaryPending still set", when)
	}
	if memPC == nil || memPC.Stage != compactStageRetired || !memPC.Resume || memPC.Hint != f.hint {
		t.Fatalf("%s: in-memory PendingCompaction = %+v, want stage=%q resume=true hint=%q", when, memPC, compactStageRetired, f.hint)
	}
	rec := f.h.record(f.id)
	if rec.HolderID != "" {
		t.Fatalf("%s: spawned replacement holder %q during shutdown", when, rec.HolderID)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageRetired || !rec.PendingCompaction.Resume || rec.PendingCompaction.Hint != f.hint {
		t.Fatalf("%s: persisted PendingCompaction = %+v, want stage=%q resume=true hint=%q", when, rec.PendingCompaction, compactStageRetired, f.hint)
	}
	if got := f.c.lastError(); got != "" {
		t.Fatalf("%s: unexpected lastErr = %q, want empty", when, got)
	}
	if st := f.h.state(f.id); st.Error != "" {
		t.Fatalf("%s: unexpected State.Error = %q, want empty", when, st.Error)
	}
}

func assertRetiredHandoffSurvivesCloseAndRestoresOnRestart(t *testing.T, f *retiredShutdownFixture) {
	t.Helper()
	if f.cancelBackend != nil {
		f.cancelBackend.block.Store(false)
	}

	f.h.runner.Close()
	recAfterClose, err := ReadRecord(f.h.dir, f.id)
	if err != nil {
		t.Fatalf("ReadRecord after Close: %v", err)
	}
	if recAfterClose.HolderID != "" || recAfterClose.PendingCompaction == nil || recAfterClose.PendingCompaction.Stage != compactStageRetired || !recAfterClose.PendingCompaction.Resume || recAfterClose.PendingCompaction.Hint != f.hint {
		t.Fatalf("after Close PendingCompaction = %+v (holder=%q), want stage=%q resume=true hint=%q", recAfterClose.PendingCompaction, recAfterClose.HolderID, compactStageRetired, f.hint)
	}

	pool2 := newRestartSummaryPool()
	release2 := releaseSummaryOnce(pool2)
	t.Cleanup(release2)
	restartLeadWithPool(t, f.h, pool2)
	openAndKickRetiredRestart(t, f.h, f.id)

	req2 := awaitSummaryRequest(t, pool2)
	assertHintSection(t, "restarted retired summary prompt", req2.Prompt, f.hint, f.key)
	release2()

	var h2 string
	wstestutil.Wait(t, "replacement holder respawned after restart", func() (bool, string) {
		rec, err := f.h.readRecord(f.id)
		if err != nil {
			return false, err.Error()
		}
		h2 = rec.HolderID
		if h2 == "" || h2 == f.oldHolder || rec.HostPID == 0 {
			return false, fmt.Sprintf("holder=%q pid=%d", h2, rec.HostPID)
		}
		if rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageRetired {
			return false, fmt.Sprintf("retired stage still present: %+v", rec.PendingCompaction)
		}
		inputs := f.h.userInputs(h2)
		return len(inputs) >= 1, fmt.Sprintf("inputs=%d", len(inputs))
	})
	f.h.quiesce(f.id)

	cont := f.h.userInputs(h2)[0]
	for _, want := range []string{"pooled unique checkpoint", "Continue the work that was pending."} {
		if !strings.Contains(cont, want) {
			t.Fatalf("resumed continuation missing %q:\n%s", want, cont)
		}
	}
	const (
		checkpointOpenPrefix = `<compaction-checkpoint role="`
		checkpointCloseTag   = `</compaction-checkpoint>`
	)
	openIdx := strings.Index(cont, checkpointOpenPrefix)
	if openIdx < 0 {
		t.Fatalf("resumed continuation missing %s...> delimiter:\n%s", checkpointOpenPrefix, cont)
	}
	tagEndRel := strings.IndexByte(cont[openIdx:], '>')
	closeRel := strings.Index(cont[openIdx:], checkpointCloseTag)
	if tagEndRel < 0 || closeRel < 0 || closeRel < tagEndRel {
		t.Fatalf("resumed continuation missing framed <compaction-checkpoint role=...>...</compaction-checkpoint> delimiters:\n%s", cont)
	}
	checkpoint := cont[openIdx : openIdx+closeRel+len(checkpointCloseTag)]
	assertCheckpointHint(t, "restarted retired checkpoint", checkpoint, f.hint, f.key)

	if pc := f.h.record(f.id).PendingCompaction; pc != nil {
		t.Fatalf("PendingCompaction after restart continuation = %+v, want nil", pc)
	}
	if st := f.h.state(f.id); st.Compacting {
		t.Fatalf("State.Compacting = true after restart rotation, want false: %+v", st)
	}
	if meta, ok := f.h.runner.SessionMeta(f.id); !ok || meta.Compacting {
		t.Fatalf("SessionMeta(%q) = %+v (ok=%v), want ok=true Compacting=false", f.id, meta, ok)
	}

	f.h.holders.out(h2, stateLine(HarnessRunning), initLine("sess-2", "dontAsk"), replyLine("u2", "resumed after shutdown"), resultLine(), stateLine(HarnessIdle))
	f.h.idle(f.id)
}

func TestBeginShutdownRetiredSummary(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		t.Run("mid_summary/"+role, func(t *testing.T) {
			f := setupRetiredSummaryShutdownFixture(t, role, false, "user prompt "+role, "assistant reply "+role)

			f.h.runner.BeginShutdown()
			assertQuitStillOpen(t, f.h.runner, "after BeginShutdown before pool release")

			// Release the blocked summary pool while r.quit is still open.
			f.release1()

			wstestutil.Wait(t, "summaryPending cleared after BeginShutdown", func() (bool, string) {
				var pending bool
				f.c.do(func() { pending = f.c.summaryPending != nil })
				return !pending, fmt.Sprintf("summaryPending=%v", pending)
			})
			f.h.quiesce(f.id)
			assertQuitStillOpen(t, f.h.runner, "after summaryPending settled")

			assertRetiredPendingPreserved(t, f, "after BeginShutdown mid-summary")
			assertRetiredHandoffSurvivesCloseAndRestoresOnRestart(t, f)
		})

		t.Run("replacement_start/"+role, func(t *testing.T) {
			f := setupRetiredSummaryShutdownFixture(t, role, true, "user prompt start "+role, "assistant reply start "+role)

			f.cancelBackend.block.Store(true)
			f.release1()
			wstestutil.WaitSignal(t, "replacement start entered backend", f.cancelBackend.entered)
			assertQuitStillOpen(t, f.h.runner, "when replacement start entered backend")

			f.h.runner.BeginShutdown()
			f.cancelBackend.awaitCancelled(t)

			wstestutil.Wait(t, "summaryPending cleared after cancelled replacement start", func() (bool, string) {
				var pending bool
				f.c.do(func() { pending = f.c.summaryPending != nil })
				return !pending, fmt.Sprintf("summaryPending=%v", pending)
			})
			f.h.quiesce(f.id)
			assertQuitStillOpen(t, f.h.runner, "after replacement start cancelled by BeginShutdown")

			assertRetiredPendingPreserved(t, f, "after BeginShutdown during replacement start")
			assertRetiredHandoffSurvivesCloseAndRestoresOnRestart(t, f)
		})
	}
}
