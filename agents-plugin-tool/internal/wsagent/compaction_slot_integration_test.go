package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func compactionSlotRegistry(t *testing.T, harness string) (*wscred.AccountSlotRegistry, string) {
	t.Helper()
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	dir := t.TempDir()
	if harness == BackendClaude {
		writeTestClaudeAuth(t, dir, "target-slot-token")
	} else {
		writeTestCodexAuth(t, dir, "target-slot-token")
	}
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-next", Harness: harness, ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	return reg, dir
}

// Install the registry before starting the runner, so its first process and
// every later boundary share the real slot-resolution and authentication path.
func compactionSlotWorker(t *testing.T, reg *wscred.AccountSlotRegistry) (*leadHarness, string, string) {
	t.Helper()
	h := newLeadHarness(t)
	h.opts.AccountSlots = reg
	registration := h.opts.Backends[BackendClaude]
	registration.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = registration
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	h.globalProfile("compact-slot-worker", `{"backend":"claude"}`)
	h.holders.setControl("get_context_usage", "", `{"totalTokens":4193,"maxTokens":320000,"rawMaxTokens":320000,"autocompactSource":"env"}`)
	worker, err := h.runner.Spawn(SpawnSpec{Profile: "compact-slot-worker", Root: h.root, Prompt: "initial slot work"})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(worker.ID)
	eventually(t, "initial slot worker turn", func() bool { return len(h.userInputs(holder)) == 1 })
	return h, worker.ID, holder
}

func queueCompactionSlot(t *testing.T, runner *Runner, reg *wscred.AccountSlotRegistry, harness string) uint64 {
	t.Helper()
	rev, _, err := reg.SetActiveWithRevision(harness, "slot-next")
	if err != nil {
		t.Fatal(err)
	}
	queued, _, err := runner.QueueHarnessAccountSlotAt(harness, "slot-next", rev)
	if err != nil || queued != 1 {
		t.Fatalf("QueueHarnessAccountSlotAt = (%d, %v), want one queued conversation", queued, err)
	}
	return rev
}

func TestWSRotationCommitsPendingAccountSlot(t *testing.T) {
	for _, pending := range []bool{false, true} {
		name := "ordinary_rotates_without_slot_change"
		if pending {
			name = "authenticated_pending_forces_rotation"
		}
		t.Run(name, func(t *testing.T) {
			reg, slotDir := compactionSlotRegistry(t, BackendClaude)
			h, id, holder := compactionSlotWorker(t, reg)
			key := h.record(id).WSKey
			var rev uint64
			if pending {
				rev = queueCompactionSlot(t, h.runner, reg, BackendClaude)
				assertRevisionFailoverSlot(t, h.runner.conv(id), wscred.DefaultAccountSlotID, "slot-next", rev)
			}
			if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
				t.Fatalf("Compact = %+v", res)
			}
			h.holders.out(holder, resultLine())
			if !pending {
				eventually(t, "ordinary rotation and continuation", func() bool {
					rec := h.record(id)
					return rec.HolderID != "" && rec.HolderID != holder && rec.AccountSlotID == "" &&
						strings.Contains(strings.Join(h.userInputs(rec.HolderID), "\n"), "Continue the work that was pending.")
				})
				if slices.Contains(h.userInputs(holder), "/compact") {
					t.Fatal("ordinary ws-managed worker used native compaction instead of rotating")
				}
				if got := h.holders.spawned(h.holder(id)).Env["CLAUDE_CONFIG_DIR"]; got == filepath.Clean(slotDir) {
					t.Fatalf("ordinary rotation switched to unqueued slot %q", got)
				}
				if h.record(id).WSKey != key {
					t.Fatal("ordinary rotation changed hosted authority")
				}
				return
			}
			eventually(t, "pending slot rotation and continuation", func() bool {
				rec := h.record(id)
				return rec.HolderID != "" && rec.HolderID != holder && rec.AccountSlotID == "slot-next" &&
					strings.Contains(strings.Join(h.userInputs(rec.HolderID), "\n"), "Continue the work that was pending.")
			})
			assertRevisionFailoverSlot(t, h.runner.conv(id), "slot-next", "", rev)
			if slices.Contains(h.userInputs(holder), "/compact") {
				t.Fatal("authenticated pending switch was reduced to native compaction")
			}
			if got := h.holders.spawned(h.holder(id)).Env["CLAUDE_CONFIG_DIR"]; got != filepath.Clean(slotDir) {
				t.Fatalf("replacement auth home = %q, want %q", got, slotDir)
			}
			if h.record(id).WSKey != key {
				t.Fatal("slot rotation changed hosted authority")
			}
		})
	}
}

func TestCompactionSlotLatePendingBeforeIdleRotation(t *testing.T) {
	for _, authenticated := range []bool{true, false} {
		name := "authenticated"
		if !authenticated {
			name = "credentials_revoked_before_rotation"
		}
		t.Run(name, func(t *testing.T) {
			reg, slotDir := compactionSlotRegistry(t, BackendClaude)
			authPath := filepath.Join(slotDir, ".credentials.json")
			authBefore, err := os.ReadFile(authPath)
			if err != nil {
				t.Fatal(err)
			}
			h, id, holder := compactionSlotWorker(t, reg)
			key := h.record(id).WSKey
			if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
				t.Fatalf("Compact = %+v", res)
			}
			c := h.runner.conv(id)
			rev := queueCompactionSlot(t, h.runner, reg, BackendClaude)
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "slot-next", rev)
			if !authenticated {
				if err := os.Remove(authPath); err != nil {
					t.Fatal(err)
				}
			}
			h.holders.out(holder, resultLine())
			eventually(t, "rotation replacement and continuation", func() bool {
				rec := h.record(id)
				return rec.HolderID != "" && rec.HolderID != holder &&
					strings.Contains(strings.Join(h.userInputs(rec.HolderID), "\n"), "Continue the work that was pending.")
			})
			if slices.Contains(h.userInputs(holder), "/compact") {
				t.Fatal("ws-managed worker sent native /compact before rotating")
			}
			next := h.holder(id)
			continuation := strings.Join(h.userInputs(next), "\n")
			if !strings.Contains(continuation, `<compaction-checkpoint role="worker">`) || !strings.Contains(continuation, "initial slot work") {
				t.Fatalf("rotation lost the worker checkpoint: %s", continuation)
			}
			if authenticated {
				assertRevisionFailoverSlot(t, c, "slot-next", "", rev)
				if got := h.holders.spawned(next).Env["CLAUDE_CONFIG_DIR"]; got != filepath.Clean(slotDir) {
					t.Fatalf("rotation auth home = %q, want %q", got, slotDir)
				}
				authAfter, err := os.ReadFile(authPath)
				if err != nil || string(authAfter) != string(authBefore) {
					t.Fatalf("target credentials changed during rotation: %v", err)
				}
			} else {
				assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "slot-next", rev)
				if h.holders.spawned(next).Env["CLAUDE_CONFIG_DIR"] == filepath.Clean(slotDir) {
					t.Fatal("rotation launched with revoked credentials")
				}
			}
			c.do(func() {
				if c.compactPending != nil || c.compactCommand || c.rec.WSKey != key {
					t.Errorf("rotation did not settle with original authority")
				}
			})
		})
	}
}

type compactionSlotSummaryProc struct {
	*wsCompactProc
	summaryCalls int // guarded by wsCompactProc.mu
}

func TestCompactionSlotPinnedWorkerWithoutResumeStillRotates(t *testing.T) {
	reg, slotDir := compactionSlotRegistry(t, BackendClaude)
	h, id, holder := compactionSlotWorker(t, reg)
	var original *fakeHolder
	h.holders.set(func() { original = h.holders.holders[holder] })
	c := h.runner.conv(id)
	const rev = uint64(7)
	req := &compactRequest{targetSlotID: "slot-next", slotOverrideRev: rev}
	c.do(func() {
		c.commitHarnessSlotCursor(slotCursor{rev: rev})
		c.compactPending = req
	})
	h.holders.out(holder, resultLine())
	eventually(t, "pinned worker replacement without continuation", func() bool {
		rec := h.record(id)
		return rec.HolderID != "" && rec.HolderID != holder && rec.AccountSlotID == "slot-next"
	})
	assertRevisionFailoverSlot(t, c, "slot-next", "", rev)
	c.do(func() {
		if req.err != nil || c.proc == nil || c.rec.PendingCompaction == nil ||
			!strings.Contains(c.rec.PendingCompaction.Note, `<compaction-checkpoint role="worker">`) {
			t.Errorf("pinned worker was retired without a replacement checkpoint: err=%v pending=%+v", req.err, c.rec.PendingCompaction)
		}
	})
	if got := h.holders.spawned(h.holder(id)).Env["CLAUDE_CONFIG_DIR"]; got != filepath.Clean(slotDir) {
		t.Fatalf("pinned worker auth home = %q, want %q", got, slotDir)
	}
	// Retirement removes the holder from the fake host's map. Inspect the
	// retained holder under its mutex to prove no extra prompt was sent.
	h.holders.set(func() {
		userInputs := 0
		for _, input := range original.inputs {
			var line struct{ Type string }
			if json.Unmarshal([]byte(input), &line) == nil && line.Type == "user" {
				userInputs++
			}
		}
		if userInputs != 1 {
			t.Errorf("pinned worker dispatched a prompt or native compaction: user inputs=%d", userInputs)
		}
	})
	if inputs := h.userInputs(h.holder(id)); len(inputs) != 0 {
		t.Fatalf("resume=false worker reopened its turn: %q", inputs)
	}
}

func (p *compactionSlotSummaryProc) compactWithSummary(*wscompact.LeadDraft) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.summaryCalls++
	return nil
}

func TestCompactionSlotPinnedRequestOverridesSummaryCompactor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		rev    uint64
	}{
		{name: "target_only", target: "slot-next"},
		{name: "revision_only", rev: 7},
		{name: "target_and_revision", target: "slot-next", rev: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, slotDir := compactionSlotRegistry(t, BackendCodex)
			backend := &slotTestBackend{}
			var original *compactionSlotSummaryProc
			backend.onStart = func(spec StartSpec) (Process, error) {
				p, err := backend.wsCompactBackend.Start(context.Background(), spec)
				if err != nil {
					return nil, err
				}
				wrapped := &compactionSlotSummaryProc{wsCompactProc: p.(*wsCompactProc)}
				if original == nil {
					original = wrapped
				}
				return wrapped, nil
			}
			runner, id := newSlotTestRunner(t, t.TempDir(), wsconfig.CompactionModeWS, reg, t.TempDir(), backend)
			settleWarmTurn(t, runner, &backend.wsCompactBackend, id, "native-before-pin")
			c := runner.conv(id)
			key := c.record().WSKey
			const previousRev = uint64(3)
			wantRev := max(previousRev, tc.rev)
			req := &compactRequest{resume: true, lead: testLeadSummary(), targetSlotID: tc.target, slotOverrideRev: tc.rev}
			c.do(func() {
				c.update(func(rec *Record) { rec.stampAccountSlot(previousRev) })
				c.commitHarnessSlotCursor(slotCursor{rev: wantRev})
				if c.rec.PendingAccountSlotID != "" {
					t.Error("pin test requires an empty pending record")
				}
				c.compactPending = req
				c.kick()
			})
			waitWSCompact(t, "pinned request replaces summary-capable process", func() bool {
				starts, _, _ := backend.snapshot()
				sends, _ := backend.latest().sent()
				return len(starts) == 2 && len(sends) == 1 && strings.Contains(sends[0], "Continue the work that was pending.")
			})
			if req.err != nil {
				t.Fatalf("pinned compaction: %v", req.err)
			}
			original.mu.Lock()
			calls, closed := original.summaryCalls, original.closed
			original.mu.Unlock()
			oldSends, commands := original.sent()
			if calls != 0 || !closed || len(commands) != 0 || len(oldSends) != 1 {
				t.Fatalf("old process reused: summaries=%d closed=%v commands=%v sends=%q", calls, closed, commands, oldSends)
			}
			starts, _, _ := backend.snapshot()
			wantSlot, wantDir := wscred.DefaultAccountSlotID, ""
			if tc.target != "" {
				wantSlot, wantDir = tc.target, slotDir
			}
			if starts[1].AccountSlotID != wantSlot || starts[1].AccountConfigDir != wantDir || starts[1].SessionID != "" {
				t.Fatalf("pinned replacement = %+v", starts[1])
			}
			assertRevisionFailoverSlot(t, c, wantSlot, "", wantRev)
			_, audits := backend.latest().audits()
			if len(audits) != 1 || !strings.Contains(audits[0].Out, "implementing phase 1") {
				t.Fatalf("replacement did not commit supplied checkpoint: %+v", audits)
			}
			if c.record().WSKey != key {
				t.Fatal("pinned rotation changed hosted authority")
			}
		})
	}
}

func TestPooledSummarySlotNowWaitsOutsideLoop(t *testing.T) {
	reg, _ := compactionSlotRegistry(t, BackendCodex)
	backend := &slotTestBackend{}
	r, id := newSlotTestRunner(t, t.TempDir(), wsconfig.CompactionModeWS, reg, t.TempDir(), backend)
	pool := newControlledSummaryPool()
	installPooledSummary(t, r, pool)
	settleWarmTurn(t, r, &backend.wsCompactBackend, id, "")
	done := make(chan error, 1)
	go func() { _, err := r.SwitchConversationAccountSlotNow(id, "slot-next"); done <- err }()
	req := awaitSummaryRequest(t, pool)
	if req.Acquire.AccountSlotID != "slot-next" || req.Acquire.Harness != BackendCodex {
		t.Fatalf("route=%+v", req.Acquire)
	}
	c := r.conv(id)
	responsive := make(chan struct{})
	go func() { c.do(func() {}); close(responsive) }()
	wstestutil.WaitSignal(t, "slot API did not block conv loop", responsive)
	select {
	case err := <-done:
		t.Fatalf("slot API returned before rotation: %v", err)
	default:
	}
	close(pool.release)
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("slot API did not complete")
	}
	if got := c.record().AccountSlotID; got != "slot-next" {
		t.Fatal(got)
	}
}

func TestPooledSummarySlotPeekAndCacheNoIO(t *testing.T) {
	pool := newControlledSummaryPool()
	_, _, _, c := pooledTestRunner(t, pool)
	c.do(func() {
		c.update(func(rec *Record) { rec.AccountSlotID = "current"; rec.PendingAccountSlotID = "pending" })
	})
	// Record persistence is existing lifecycle work, outside the summary peek.
	before := wsstate.FileIOCounters()
	c.do(func() {
		for range 100 {
			if got := c.summaryAccountSlot(&compactRequest{}, BackendClaude); got != "pending" {
				t.Errorf("pending=%q", got)
			}
			if got := c.summaryAccountSlot(&compactRequest{targetSlotID: "explicit"}, BackendClaude); got != "explicit" {
				t.Errorf("explicit=%q", got)
			}
			c.loadCompactionSummary(c.summaryCache.gen)
		}
	})
	after := wsstate.FileIOCounters()
	for site, n := range after {
		if n != before[site] {
			t.Errorf("peek/cache %s delta=%d", site, n-before[site])
		}
	}
}

func TestPooledSummaryWorkerSlotRotationHoldsMail(t *testing.T) {
	for _, mode := range []string{"success", "failure", "repair_success", "interrupt", "failed_interrupt", "threshold_interrupt"} {
		t.Run(mode, func(t *testing.T) {
			reg, _ := compactionSlotRegistry(t, BackendAgy)
			// The shared helper writes Codex credentials for non-Claude harnesses.
			slot, _ := reg.ResolveSlot(BackendAgy, "slot-next")
			writeTestAgyAuth(t, slot.ConfigDir, "ya29.healthy")
			b := &wsCompactBackend{}
			got := &reports{}
			runner, _ := newMultiHarnessSlotRunner(t, t.TempDir(), reg, t.TempDir(), map[string]Backend{BackendAgy: b}, func(o *Options) {
				if mode == "threshold_interrupt" {
					// Natural-end rotation without native command support reaches the pool directly.
					reg := o.Backends[BackendAgy]
					reg.NativeCompaction = &CompactionProtocol{}
					o.Backends[BackendAgy] = reg
				}
				o.ChildMail = got.add
			})
			pool := newControlledSummaryPool()
			if mode == "failure" {
				pool.err = context.DeadlineExceeded
			}
			if mode == "repair_success" {
				pool.results = []summaryPoolResult{{err: ErrSchemaViolation}, {raw: `{"current_work":"worker repaired checkpoint"}`}}
			}
			installPooledSummary(t, runner, pool)
			lead, err := runner.CreateLead(BackendAgy, runner.opts.Config.RepoRoot, LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			worker, err := runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendAgy), Root: runner.opts.Config.RepoRoot, Prompt: "worker task", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}, spawnerBackend: BackendAgy, PermissionLevel: PermissionReadOnly, delegatedAuthority: true})
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "worker initial", func() (bool, string) {
				q := b.latest()
				if q == nil {
					return false, "no process yet"
				}
				s, _ := q.sent()
				return len(s) == 1, fmt.Sprintf("sent=%d", len(s))
			})
			c := runner.conv(worker.ID)
			if mode == "threshold_interrupt" {
				// A worker at its natural threshold retires before summarization.
				c.do(func() {
					c.handle(hardUsage(550_000, 1_000_000))
					c.endTurn("", false)
				})
			} else {
				if _, err := runner.QueueConversationAccountSlot(worker.ID, "slot-next"); err != nil {
					t.Fatal(err)
				}
				if res := runner.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
					t.Fatalf("worker compaction = %+v", res)
				}
				c.do(func() {
					if c.compactPending == nil {
						t.Error("missing queued worker compaction")
						return
					}
					turnErr := ""
					if mode == "interrupt" || mode == "failed_interrupt" {
						// Pin the slot so this rotation can abort before retiring its holder.
						c.compactPending.targetSlotID = "slot-next"
						if mode == "failed_interrupt" {
							turnErr = "worker failed"
						} else {
							c.reply = "interim work before rotation"
						}
					}
					c.endTurn(turnErr, false)
				})
			}
			req := awaitSummaryRequest(t, pool)
			if mode != "threshold_interrupt" && req.Acquire.AccountSlotID != "slot-next" {
				t.Fatalf("summary used wrong pending slot: %+v", req.Acquire)
			}
			c.do(func() {
				if c.summaryPending == nil || !c.compactCommand {
					t.Errorf("worker summary rotation state missing: summaryPending=%v compactCommand=%v", c.summaryPending != nil, c.compactCommand)
				}
				if c.rec.TurnOpen || !c.holding {
					t.Errorf("rotation state unexpected: turnOpen=%v holding=%v", c.rec.TurnOpen, c.holding)
				}
				if mode == "interrupt" && (c.rec.LastTurn != nil || c.settled.Status != TurnDone || c.settled.Message != "interim work before rotation") {
					t.Errorf("expected interim worker success, got stamp=%+v settled=%+v", c.rec.LastTurn, c.settled)
				}
			})
			// Threshold success and a genuine failure are already terminal.
			// Only queued success waits for continuation or interruption.
			terminal := mode == "threshold_interrupt" || mode == "failed_interrupt"
			if mails := got.list(); len(mails) != map[bool]int{false: 0, true: 1}[terminal] {
				t.Fatalf("unexpected child mails before rotation=%+v", mails)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 1 {
				t.Fatalf("unexpected replacement before summary: %d starts", len(starts))
			}
			if strings.Contains(mode, "interrupt") {
				// A threshold rotation retired its holder before the summary, so
				// the interrupt lands on the deterministic fallback and respawns;
				// the account-slot rotation keeps its holder and aborts in place.
				retired := mode == "threshold_interrupt"
				var pending *pendingRotation
				c.do(func() { pending = c.summaryPending })
				if _, _, err := runner.Interrupt(worker.ID); err != nil {
					t.Fatal(err)
				}
				if retired {
					wstestutil.WaitSignal(t, "retired rotation settled", pending.done)
					if err := awaitRotation(pending); err != nil {
						t.Fatalf("interrupted retired rotation failed: %v", err)
					}
				} else {
					select {
					case <-pending.done:
					default:
						t.Fatal("Interrupt returned without finishing rotation")
					}
				}
				wstestutil.Wait(t, "interrupted worker child mail delivered", func() (bool, string) {
					mails := got.forRecipient(lead.ID)
					return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
				})
				wantStatus, wantErr := TurnDone, ""
				if mode == "failed_interrupt" {
					wantStatus, wantErr = TurnFailed, "worker failed"
				} else if !retired {
					wantStatus, wantErr = TurnInterrupted, errSummaryInterrupted.Error()
				}
				wantContent := childMailBody(TurnResult{Status: wantStatus, Error: wantErr})
				if m := got.forRecipient(lead.ID)[0]; m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || m.env.Content != wantContent {
					t.Fatalf("unexpected interrupted child mail: %+v (want content %q)", m, wantContent)
				}
				waitCtx, waitCancel := wstestutil.WaitContext(t)
				defer waitCancel()
				if res, err := runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != wantStatus || res.Error != wantErr || res.Message != "" {
					t.Fatalf("Wait after interrupt = %+v, err=%v (want status=%q err=%q)", res, err, wantStatus, wantErr)
				}
				c.do(func() {
					if c.rec.TurnOpen || c.rec.PendingCompaction != nil && !retired || c.summaryPending != nil || c.compactCommand || c.compactResume || c.compactResumeInternal || c.compactOrigin != "" && !retired || c.holding {
						t.Errorf("worker not settled after interrupt: open=%v pending=%+v summary=%v command=%v holding=%v", c.rec.TurnOpen, c.rec.PendingCompaction, c.summaryPending, c.compactCommand, c.holding)
					}
					if c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != wantStatus {
						t.Errorf("unexpected durable LastTurn after interrupt: %+v", c.rec.LastTurn)
					}
				})
				rec, ok := runner.readAgentRecordFromStore(worker.ID, BackendAgy)
				if !ok || rec.LastTurn == nil || rec.LastTurn.Result.Status != wantStatus || rec.LastTurn.Mark != 1 {
					t.Fatalf("unexpected stored worker stamp after interrupt: %+v (found=%v)", rec.LastTurn, ok)
				}
				st, err := runner.Get(worker.ID)
				if err != nil || st.Compacting || st.Holding {
					t.Fatalf("unexpected dashboard state after interrupt: %+v err=%v", st, err)
				}
				starts, _, _ := b.snapshot()
				if want := map[bool]int{false: 1, true: 2}[retired]; len(starts) != want {
					t.Fatalf("interrupted worker holders=%d want %d", len(starts), want)
				}
				if retired && c.record().SessionID != "" {
					t.Fatal("interrupted retired rotation resumed the old session")
				}
				return
			}
			close(pool.release)
			wstestutil.Wait(t, "worker resumed on queued slot", func() (bool, string) {
				starts, _, _ := b.snapshot()
				if len(starts) != 2 {
					return false, fmt.Sprintf("starts=%d", len(starts))
				}
				s, _ := b.latest().sent()
				return len(s) == 1, fmt.Sprintf("sent=%d", len(s))
			})
			starts, _, _ = b.snapshot()
			if rec := c.record(); starts[1].AccountSlotID != "slot-next" || rec.AccountSlotID != "slot-next" || rec.PendingAccountSlotID != "" {
				t.Fatalf("replacement slot=%q current=%q pending=%q", starts[1].AccountSlotID, rec.AccountSlotID, rec.PendingAccountSlotID)
			}
			_, audit := b.latest().audits()
			if len(audit) != 1 || !strings.Contains(audit[0].Out, `<compaction-checkpoint role="worker">`) || (mode == "failure" && !strings.Contains(audit[0].Out, "worker task")) {
				t.Fatalf("worker checkpoint missing: %+v", audit)
			}
			if mode == "repair_success" && !strings.Contains(audit[0].Out, "worker repaired checkpoint") {
				t.Fatal(audit[0].Out)
			}
			pool.mu.Lock()
			calls := append([]EphemeralRequest(nil), pool.requests...)
			pool.mu.Unlock()
			// Success stops at pass 1; a rejected summary gets exactly one repair
			// inside pass 1; per-pass timeouts walk every resolved pass (3 primary
			// + 2 large when the large tier resolves). The session's own tuple is
			// never used.
			wantCalls := map[string][]int{"success": {1}, "repair_success": {2}, "failure": {3, 5}}[mode]
			if !slices.Contains(wantCalls, len(calls)) {
				t.Fatalf("worker attempts=%d want one of %v", len(calls), wantCalls)
			}
			for i, call := range calls {
				if role := call.Attribution.Role; role != summaryRolePrimary && role != summaryRoleLarge {
					t.Fatalf("attempt %d role=%q", i, role)
				}
				if i < 3 && call.Attribution.Role != summaryRolePrimary {
					t.Fatalf("attempt %d left the primary tier early: %q", i, call.Attribution.Role)
				}
			}
			if mode == "repair_success" && !strings.Contains(calls[1].Prompt, "field=summary rule=nonempty_usable") {
				t.Fatalf("repair attempt lacks fixed diagnostic: %q", calls[1].Prompt)
			}
			if mails := got.list(); len(mails) != 0 {
				t.Fatalf("premature child mail after continuation: %+v", mails)
			}
			b.latest().events <- Event{TurnEnd: true}
			// Mail admission precedes the checkpoint, and Wait can still
			// answer with the interim result at the same send mark.
			wstestutil.Wait(t, "one worker child mail and continuation checkpoint", func() (bool, string) {
				mails := got.forRecipient(lead.ID)
				rec := c.record()
				return len(mails) == 1 && !rec.TurnOpen && rec.LastTurn != nil,
					fmt.Sprintf("mails=%+v open=%v last=%+v", mails, rec.TurnOpen, rec.LastTurn)
			})
			m := got.forRecipient(lead.ID)[0]
			if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || m.env.Content != childMailBody(TurnResult{Status: TurnDone}) {
				t.Fatalf("unexpected continuation child mail: %+v", m)
			}
			waitCtx, waitCancel := wstestutil.WaitContext(t)
			defer waitCancel()
			if res, err := runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone {
				t.Fatalf("Wait after continuation = %+v, err=%v", res, err)
			}
			if rec := c.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("unexpected worker record after continuation: %+v", rec)
			}
			if st, err := runner.Get(worker.ID); err != nil || st.Holding {
				t.Fatalf("unexpected worker holding state after continuation: %+v err=%v", st, err)
			}
		})
	}
}

func TestPooledSummaryProcesslessPendingSlot(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit-restart=%v", restart), func(t *testing.T) {
			reg, _ := compactionSlotRegistry(t, BackendAgy)
			slot, _ := reg.ResolveSlot(BackendAgy, "slot-next")
			writeTestAgyAuth(t, slot.ConfigDir, "ya29.next")
			b := &wsCompactBackend{}
			r, _ := newMultiHarnessSlotRunner(t, t.TempDir(), reg, t.TempDir(), map[string]Backend{BackendAgy: b}, nil)
			pool := newControlledSummaryPool()
			installPooledSummary(t, r, pool)
			st, err := r.CreateLead(BackendAgy, r.opts.Config.RepoRoot, LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			settleWarmTurn(t, r, b, st.ID, "source-session")
			if !restart {
				stopConvProcess(t, r, st.ID)
			}
			if _, err := r.QueueConversationAccountSlot(st.ID, "slot-next"); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			if restart {
				go func() { _, err := r.Restart(st.ID); done <- err }()
			} else {
				if _, err := r.Send(st.ID, "after stopped-slot rotation"); err != nil {
					t.Fatal(err)
				}
			}
			req := awaitSummaryRequest(t, pool)
			if req.Acquire.AccountSlotID != "slot-next" {
				t.Fatal(req.Acquire)
			}
			c := r.conv(st.ID)
			c.do(func() {
				if c.summaryPending == nil {
					t.Error("missing startup hold")
				}
			})
			close(pool.release)
			if restart {
				timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
				defer timer.Stop()
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-timer.C:
					t.Fatal("restart blocked")
				}
				if _, err := r.Send(st.ID, "after stopped-slot rotation"); err != nil {
					t.Fatal(err)
				}
			}
			wstestutil.Wait(t, "startup queued input", func() (bool, string) {
				starts, _, _ := b.snapshot()
				if len(starts) != 2 {
					return false, fmt.Sprintf("starts=%d", len(starts))
				}
				sent, _ := b.latest().sent()
				return strings.Contains(strings.Join(sent, "\n"), "after stopped-slot rotation"), fmt.Sprintf("sent=%q", sent)
			})
			if rec := c.record(); rec.AccountSlotID != "slot-next" || rec.PendingAccountSlotID != "" {
				t.Fatal(rec.AccountSlotID, rec.PendingAccountSlotID)
			}
		})
	}
}
