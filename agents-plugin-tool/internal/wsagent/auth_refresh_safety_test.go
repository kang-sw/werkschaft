package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// compactProcTokenSends counts, per process index, the sends that carry
// token.
func compactProcTokenSends(b *wsCompactBackend, token string) map[int]int {
	_, _, procs := b.snapshot()
	out := map[int]int{}
	for _, p := range procs {
		sends, _ := p.sent()
		for _, s := range sends {
			if strings.Contains(s, token) {
				out[p.idx]++
			}
		}
	}
	return out
}

func totalInputs(got map[string]int) int {
	n := 0
	for _, v := range got {
		n += v
	}
	return n
}

// TestAuthRefreshSafetyRotationPendingRecycleDispatchesNothing: a stale idle
// child whose recycle start turns into a pooled account-slot rotation (a
// queued slot switch, Path 2b) dispatches nothing while the summary runs:
// kickInput returns at once, the held input waits, and the rotation's own
// continuation delivers it exactly once to the new process.
func TestAuthRefreshSafetyRotationPendingRecycleDispatchesNothing(t *testing.T) {
	reg, _ := compactionSlotRegistry(t, BackendAgy)
	slot, _ := reg.ResolveSlot(BackendAgy, "slot-next")
	writeTestAgyAuth(t, slot.ConfigDir, "ya29.next")
	b := &wsCompactBackend{}
	log := new(logBuffer)
	gotMail := &reports{}
	runner, _ := newMultiHarnessSlotRunner(t, t.TempDir(), reg, t.TempDir(), map[string]Backend{BackendAgy: b}, func(o *Options) {
		o.Log = log
		o.ChildMail = gotMail.add
	})
	pool := newControlledSummaryPool()
	installPooledSummary(t, runner, pool)
	lead, err := runner.CreateLead(BackendAgy, runner.opts.Config.RepoRoot, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendAgy), Root: runner.opts.Config.RepoRoot, Prompt: "worker task", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}, spawnerBackend: BackendAgy, PermissionLevel: PermissionReadOnly, delegatedAuthority: true})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "the worker's first send", func() (bool, string) {
		q := b.latest()
		if q == nil {
			return false, "no process yet"
		}
		s, _ := q.sent()
		return len(s) == 1, fmt.Sprintf("sends=%d", len(s))
	})
	c := runner.conv(worker.ID)
	c.do(func() { c.idleAfter = time.Hour })
	first := b.latest()
	first.events <- Event{SessionID: "agy-worker-session"}
	first.events <- Event{TurnStart: true}
	first.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "the worker's first turn to end with its process resident", func() (bool, string) {
		var turn, proc bool
		var sid string
		c.do(func() { turn, proc, sid = c.turn, c.proc != nil, c.rec.SessionID })
		return !turn && proc && sid == "agy-worker-session", fmt.Sprintf("turn=%v proc=%v sid=%q", turn, proc, sid)
	})
	wstestutil.Wait(t, "first turn child mail", func() (bool, string) {
		mails := gotMail.forRecipient(lead.ID)
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if m := gotMail.forRecipient(lead.ID)[0]; m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || m.env.Content != "(no final message)" {
		t.Fatalf("first turn child mail = %+v", m)
	}
	if rec := c.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("first turn durable state = %+v", rec)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Fatalf("the fixture started %d processes before the recycle, want only the worker's", len(starts))
	}
	runner.AccountSignedIn(BackendAgy, c.record().AccountSlotID)
	var stale bool
	c.do(func() { stale = c.credentialStaleLocked() })
	if !stale {
		t.Fatal("the sign-in marks the idle worker stale")
	}
	if _, err := runner.QueueConversationAccountSlot(worker.ID, "slot-next"); err != nil {
		t.Fatal(err)
	}

	const token = "auth-refresh-safety-rotation-3e7c"
	if _, err := runner.Deliver(worker.ID, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "the pooled summary of the recycle's rotation", func() (bool, string) {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return len(pool.requests) == 1, fmt.Sprintf("requests=%d", len(pool.requests))
	})
	pool.mu.Lock()
	acquire := pool.requests[0].Acquire
	pool.mu.Unlock()
	if acquire.AccountSlotID != "slot-next" {
		t.Fatalf("the summary is not the queued slot's rotation: %+v", acquire)
	}
	want := "agent " + worker.ID + ": restart to refresh credentials before its next input"
	if !strings.Contains(log.String(), want) {
		t.Fatalf("the rotation did not come from the stale-child recycle; log:\n%s", log.String())
	}
	var pending *pendingRotation
	c.do(func() { pending = c.summaryPending })
	if pending == nil {
		t.Fatal("no rotation is pending while the summary runs")
	}
	// The loop is free (c.do returned) and the rotation is pending: nothing
	// was dispatched, to the old process or a new one.
	if got := compactProcTokenSends(b, token); len(got) != 0 {
		t.Fatalf("the input was dispatched while the rotation was pending: %v", got)
	}
	if mails := gotMail.list(); len(mails) != 1 {
		t.Fatalf("unexpected child mail while rotation was pending: %+v", mails)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Fatalf("a process started before the rotation completed: %d starts", len(starts))
	}
	if sends, _ := first.sent(); len(sends) != 1 {
		t.Fatalf("the stale process took more input: %q", sends)
	}

	close(pool.release)
	wstestutil.WaitSignal(t, "the rotation to complete", pending.done)
	if err := awaitRotation(pending); err != nil {
		t.Fatalf("the rotation failed: %v", err)
	}
	wstestutil.Wait(t, "the input on the rotated process", func() (bool, string) {
		starts, _, _ := b.snapshot()
		sends := compactProcTokenSends(b, token)
		return len(starts) == 2 && sends[2] == 1, fmt.Sprintf("starts=%d sends=%v", len(starts), sends)
	})
	c.do(func() { stale = c.credentialStaleLocked() })
	if got := compactProcTokenSends(b, token); len(got) != 1 || got[2] != 1 {
		t.Fatalf("the input reached %v, want once on the rotated process", got)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 || stale {
		t.Fatalf("after the rotation: %d starts, stale %v", len(starts), stale)
	}
	if rec := c.record(); rec.AccountSlotID != "slot-next" || rec.PendingAccountSlotID != "" {
		t.Fatalf("the rotation did not commit the queued slot: %q pending %q", rec.AccountSlotID, rec.PendingAccountSlotID)
	}
}

// TestAuthRefreshSafetyIdleFencesKeepStaleChildProcess: a stale child that
// is not idle keeps its process and is never stopped: a running turn, a
// live hosted exec job it owns, or an awake grandchild each hold the
// recycle back.
func TestAuthRefreshSafetyIdleFencesKeepStaleChildProcess(t *testing.T) {
	t.Run("running turn", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendClaude, true)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
		c := h.runner.conv(id)
		c.do(func() { c.idleAfter = time.Hour })
		h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
		var recycled, turn bool
		c.do(func() {
			turn = c.turn
			// kick() never reaches kickInput mid-turn (canKick); the gate
			// itself also refuses for direct callers (quota continuation).
			recycled = c.recycleStaleChild(c.released())
		})
		if !turn || recycled {
			t.Fatalf("gate during a running turn: turn %v, recycled %v", turn, recycled)
		}
		const token = "auth-refresh-safety-turn-a41d"
		if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
			t.Fatal(err)
		}
		h.quiesce(id)
		h.quiesce(id)
		if stale, _ := childStale(h, id); !stale || h.holders.opCount("stop "+holder) != 0 || h.holders.opCount("launch") != 1 || h.record(id).HolderID != holder {
			t.Fatalf("a running stale child was touched: stale %v, holder calls %v", stale, h.holders.opList())
		}
		// Once the turn ends, the input reaches exactly one process once.
		h.holders.out(holder, replyLine("u1", "first result"), resultLine(), stateLine(HarnessIdle))
		eventually(t, "the input delivered once", func() bool { return totalInputs(tokenInputs(h, token)) == 1 })
		h.quiesce(id)
		if got := tokenInputs(h, token); totalInputs(got) != 1 || len(got) != 1 {
			t.Fatalf("the input reached %v, want once on one process", got)
		}
	})
	t.Run("live exec job", func(t *testing.T) {
		h, id, holder := authRefreshIdleChild(t, 0)
		jobs := newFakeExecJobs()
		h.runner.BindExecJobs(jobs)
		jobs.set(id, 1)
		h.runner.ExecJobsChanged()
		c := h.runner.conv(id)
		eventually(t, "the child's live exec job", func() bool {
			var live, idle bool
			c.do(func() { live, idle = c.ownsLiveExec(), c.idleNow() })
			return live && !idle
		})
		h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
		const token = "auth-refresh-safety-exec-7b20"
		if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the input on the running process", func() bool { return tokenInputs(h, token)[holder] == 1 })
		h.quiesce(id)
		if stale, _ := childStale(h, id); !stale || h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
			t.Fatalf("a child with a live exec job was recycled: stale %v, holder calls %v", stale, h.holders.opList())
		}
		if got := tokenInputs(h, token); len(got) != 1 || got[holder] != 1 {
			t.Fatalf("the input reached %v, want once on %s", got, holder)
		}
	})
	t.Run("awake grandchild", func(t *testing.T) {
		h, id, holder := authRefreshIdleChild(t, 0)
		caller := AgentCaller{Parent: ParentRef{Kind: ParentConversation, ReplyID: id}, Root: h.root, Harness: BackendClaude, Config: h.opts.Config}
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "inner work", Tier: "claude.small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		gid := agentID(res.Address)
		gholder := h.holder(gid)
		h.holders.out(gholder, stateLine(HarnessRunning), initLine("claude-g1", "dontAsk"))
		eventually(t, "the grandchild's open turn", func() bool { return h.record(gid).TurnOpen })
		c := h.runner.conv(id)
		var idle bool
		c.do(func() { idle = c.idleNow() })
		if idle {
			t.Fatal("an awake grandchild leaves the child idle")
		}
		h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
		const token = "auth-refresh-safety-grandchild-c58e"
		if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the input on the running process", func() bool { return tokenInputs(h, token)[holder] == 1 })
		h.quiesce(id)
		if stale, _ := childStale(h, id); !stale || h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 2 {
			t.Fatalf("a child with an awake grandchild was recycled: stale %v, holder calls %v", stale, h.holders.opList())
		}
		if got := tokenInputs(h, token); len(got) != 1 || got[holder] != 1 {
			t.Fatalf("the input reached %v, want once on %s", got, holder)
		}
	})
}

// TestAuthRefreshSafetyCompactionWorkOwnsTheRecycle: accepted compaction work
// (compactPending, compactResume) and a released binding hold the recycle
// back. kick() settles that compaction work in compactIdle before
// kickInput, so the gate's own checks only meet it from direct kickInput
// callers; they are driven on the loop here. With the work gone, the same
// child recycles before its next input.
func TestAuthRefreshSafetyCompactionWorkOwnsTheRecycle(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 0)
	h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
	c := h.runner.conv(id)
	var pendingGate, resumeGate, releasedGate, stale bool
	c.do(func() {
		c.compactPending = &compactRequest{}
		pendingGate = c.recycleStaleChild("")
		c.compactPending = nil
		c.compactResume = true
		resumeGate = c.recycleStaleChild("")
		c.compactResume = false
		releasedGate = c.recycleStaleChild("released-checkout")
		stale = c.credentialStaleLocked()
	})
	if pendingGate || resumeGate || releasedGate || !stale {
		t.Fatalf("gates: compactPending %v, compactResume %v, released %v, still stale %v", pendingGate, resumeGate, releasedGate, stale)
	}
	if h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
		t.Fatalf("a held-back recycle touched the process: %v", h.holders.opList())
	}
	const token = "auth-refresh-safety-cleared-gate-0f93"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the recycle once the work is gone", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	var next string
	eventually(t, "the new holder", func() bool { next = h.record(id).HolderID; return next != "" && next != holder })
	eventually(t, "the input on the new process", func() bool { return tokenInputs(h, token)[next] == 1 })
	h.quiesce(id)
	if got := tokenInputs(h, token); len(got) != 1 || got[next] != 1 {
		t.Fatalf("the input reached %v, want once on %s", got, next)
	}
}

// TestAuthRefreshSafetyRecycleRunsBeforeCompactionNudge: a stale idle child
// with a ready standalone compaction advisory recycles first; the advisory
// never starts a turn on the stale process, and the waiting input goes once
// to the new process (whose usage is not fresh, so no advisory turn).
func TestAuthRefreshSafetyRecycleRunsBeforeCompactionNudge(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 0)
	h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
	const nudge = "auth-refresh-safety-advisory-2d6a"
	c := h.runner.conv(id)
	var ready bool
	c.do(func() {
		c.compactNudge = compactionNudge{text: nudge, level: 1, standalone: true}
		c.compactUsageFresh = true
		ready = c.compactionNudgeReady()
	})
	if !ready {
		t.Fatal("the fixture's advisory is not ready to send")
	}
	const token = "auth-refresh-safety-after-advisory-8e14"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the recycle", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	var next string
	eventually(t, "the new holder", func() bool { next = h.record(id).HolderID; return next != "" && next != holder })
	eventually(t, "the input on the new process", func() bool { return tokenInputs(h, token)[next] == 1 })
	h.sync(id, next)
	if got := tokenInputs(h, nudge); len(got) != 0 {
		t.Fatalf("the advisory reached %v, want no process", got)
	}
	if got := tokenInputs(h, token); len(got) != 1 || got[next] != 1 {
		t.Fatalf("the input reached %v, want once on %s", got, next)
	}
	if stale, gen := childStale(h, id); stale || gen != 1 {
		t.Fatalf("after the recycle: stale %v, generation %d", stale, gen)
	}
}

// TestAuthRefreshSafetyColdStartStoppedChildRecordsGeneration: a waiting
// child whose process already stopped is never stale (no process holds old
// credentials); its cold start on the next input records the slot's current
// generation and takes no recycle restart.
func TestAuthRefreshSafetyColdStartStoppedChildRecordsGeneration(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 0)
	stopConvProcess(t, h.runner, id)
	slotID := h.record(id).AccountSlotID
	h.runner.AccountSignedIn(BackendClaude, slotID)
	h.runner.AccountSignedIn(BackendClaude, slotID)
	if stale, gen := childStale(h, id); stale || gen != 0 {
		t.Fatalf("a stopped child: stale %v, generation %d", stale, gen)
	}
	if got := h.runner.slotCredGen(BackendClaude, slotID); got != 2 {
		t.Fatalf("slot generation = %d, want 2", got)
	}
	const token = "auth-refresh-safety-cold-start-41a9"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	var next string
	eventually(t, "the cold start", func() bool { next = h.record(id).HolderID; return next != "" && next != holder && h.state(id).Process })
	eventually(t, "the input on the new process", func() bool { return tokenInputs(h, token)[next] == 1 })
	h.sync(id, next)
	if got := tokenInputs(h, token); len(got) != 1 || got[next] != 1 {
		t.Fatalf("the input reached %v, want once on %s", got, next)
	}
	if stale, gen := childStale(h, id); stale || gen != 2 {
		t.Fatalf("after the cold start: stale %v, generation %d", stale, gen)
	}
	if h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("the cold start restarted more than once: %v", h.holders.opList())
	}
	if strings.Contains(h.log.String(), "restart to refresh credentials") {
		t.Fatalf("a cold start took the recycle restart:\n%s", h.log.String())
	}
}
