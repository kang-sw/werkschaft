package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func overrideRetiredSummaryRestartBudgets(t *testing.T, maxPasses int, responseStart, inference, wallClock time.Duration) {
	t.Helper()
	prevMax := retiredSummaryRestartMaxPasses
	prevResp := retiredSummaryRestartResponseStartBudget
	prevInf := retiredSummaryRestartInferenceBudget
	prevWall := retiredSummaryRestartWallClockBudget
	retiredSummaryRestartMaxPasses = maxPasses
	retiredSummaryRestartResponseStartBudget = responseStart
	retiredSummaryRestartInferenceBudget = inference
	retiredSummaryRestartWallClockBudget = wallClock
	t.Cleanup(func() {
		retiredSummaryRestartMaxPasses = prevMax
		retiredSummaryRestartResponseStartBudget = prevResp
		retiredSummaryRestartInferenceBudget = prevInf
		retiredSummaryRestartWallClockBudget = prevWall
	})
}

func awaitRestartSummaryRequest(t *testing.T, p *controlledSummaryPool) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-p.called:
	case <-ctx.Done():
		t.Fatal("restart summary pool was not invoked")
	}
}

type restartDeadlinePool struct {
	*controlledSummaryPool
	failFirst int32
	calls     atomic.Int32
}

func (p *restartDeadlinePool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	if p.calls.Add(1) <= p.failFirst {
		if err := p.checkBudgets(ctx, req); err != nil {
			return "", err
		}
		p.mu.Lock()
		p.requests = append(p.requests, req)
		p.mu.Unlock()
		p.called <- req
		return "", overflowFixtureError()
	}
	return p.controlledSummaryPool.Execute(ctx, req)
}

func restartLeadWithPool(t *testing.T, h *leadHarness, p SupervisorPool) int {
	t.Helper()
	h.runner.Close()
	h.holders.restart()
	logOffset := len(h.log.String())
	h.runner = NewRunner(h.opts)
	if h.endpoint != "" {
		h.runner.SetEndpoint(h.endpoint)
	}
	h.runner.opts.TierRoles = func() ([]wsconfig.TierRole, error) {
		return []wsconfig.TierRole{{Name: CompactionSummaryRole, Size: "medium"}}, nil
	}
	cfg := wsconfig.NewResolver(h.runner.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.runner.SetCompactionSummary(CompactionSummaryWiring{
		Pool:  p,
		Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return `{"agenda":{"next":"loaded agenda"},"todos":[{"title":"loaded todo"}]}` },
	})
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	t.Cleanup(h.runner.Close)
	t.Cleanup(h.holders.drain)
	return logOffset
}

func longFoldHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	h.opts.AuditWindow = &evidenceWindowFixture{window: foldAuditFixture(96)}
	return h.start()
}

func startRetiredSummaryBeforeRestart(t *testing.T, userPrompt, assistantReply string) (*leadHarness, string, string, string) {
	t.Helper()
	h := longFoldHarness(t)
	pool1 := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool1)
	release1 := releaseSummaryOnce(pool1)
	t.Cleanup(release1)

	id, h1 := h.runLead(userPrompt)
	h.holders.out(h1, turnLines("sess-1", "u1", assistantReply)...)
	h.idle(id)
	waitHolderSeqApplied(t, h, id, h1)

	key := h.record(id).WSKey
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("Compact = %+v, want queued", res)
	}
	awaitRestartSummaryRequest(t, pool1)
	if pc := h.record(id).PendingCompaction; pc == nil || pc.Stage != compactStageRetired {
		t.Fatalf("pre-restart PendingCompaction = %+v, want stage=%q", pc, compactStageRetired)
	}
	return h, id, key, h1
}

func openAndKickRetiredRestart(t *testing.T, h *leadHarness, id string) *conv {
	t.Helper()
	nc, err := h.runner.open(id)
	if err != nil {
		t.Fatalf("open(%q): %v", id, err)
	}
	wstestutil.Wait(t, "startup holder scan", func() (bool, string) {
		return h.runner.scanDone(), ""
	})
	nc.do(func() { nc.kick() })
	return nc
}

func assertRetiredRotationFallbackAndDelivery(t *testing.T, h *leadHarness, id, key, oldHolder, userPrompt, assistantReply, heldInput, heldMail string) {
	t.Helper()
	var h2 string
	wstestutil.Wait(t, "replacement holder respawned with fallback continuation", func() (bool, string) {
		rec, err := h.readRecord(id)
		if err != nil {
			return false, err.Error()
		}
		h2 = rec.HolderID
		if h2 == "" || h2 == oldHolder || rec.HostPID == 0 {
			return false, fmt.Sprintf("holder=%q pid=%d", h2, rec.HostPID)
		}
		if rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageRetired {
			return false, fmt.Sprintf("retired stage still present: %+v", rec.PendingCompaction)
		}
		inputs := h.userInputs(h2)
		return len(inputs) >= 1, fmt.Sprintf("inputs=%d", len(inputs))
	})
	h.quiesce(id)

	if pc := h.record(id).PendingCompaction; pc != nil {
		t.Fatalf("PendingCompaction after fallback continuation = %+v, want nil", pc)
	}
	if st := h.state(id); st.Compacting {
		t.Fatalf("State.Compacting = true after rotation, want false: %+v", st)
	}
	if meta, ok := h.runner.SessionMeta(id); !ok || meta.Compacting {
		t.Fatalf("SessionMeta(%q) = %+v (ok=%v), want ok=true Compacting=false", id, meta, ok)
	}

	cont := h.userInputs(h2)[0]
	for _, want := range []string{"<dialog>", userPrompt, assistantReply, "Continue the work that was pending.", heldMail} {
		if !strings.Contains(cont, want) {
			t.Fatalf("fallback continuation missing %q:\n%s", want, cont)
		}
	}
	if waiting := h.mail.waiting(key); len(waiting) != 0 {
		t.Fatalf("held mail still waiting after fallback continuation: %v", waiting)
	}

	h.holders.out(h2, turnLines("sess-2", "u2", "resumed after fallback")...)
	wstestutil.Wait(t, "held input delivered on replacement holder", func() (bool, string) {
		inputs := h.userInputs(h2)
		return len(inputs) == 2, fmt.Sprintf("inputs=%d", len(inputs))
	})
	if got := h.userInputs(h2)[1]; !strings.Contains(got, heldInput) {
		t.Fatalf("held input = %q, want %q", got, heldInput)
	}
	h.holders.out(h2, turnLines("sess-2", "u3", "held input done")...)
	h.idle(id)
}

func TestRetiredSummaryRestartDefaults(t *testing.T) {
	if retiredSummaryRestartMaxPasses != 3 {
		t.Fatalf("retiredSummaryRestartMaxPasses = %d, want 3", retiredSummaryRestartMaxPasses)
	}
	if retiredSummaryRestartResponseStartBudget != 30*time.Second {
		t.Fatalf("retiredSummaryRestartResponseStartBudget = %v, want 30s", retiredSummaryRestartResponseStartBudget)
	}
	if retiredSummaryRestartInferenceBudget != 2*time.Minute {
		t.Fatalf("retiredSummaryRestartInferenceBudget = %v, want 2m", retiredSummaryRestartInferenceBudget)
	}
	if retiredSummaryRestartWallClockBudget != 5*time.Minute {
		t.Fatalf("retiredSummaryRestartWallClockBudget = %v, want 5m", retiredSummaryRestartWallClockBudget)
	}
}

func TestRetiredSummaryRestartPassCap(t *testing.T) {
	t.Run("normal_rotation_attempts_all_8_passes", func(t *testing.T) {
		h := longFoldHarness(t)
		pool := newControlledSummaryPool()
		pool.err = overflowFixtureError()
		installPooledSummary(t, h.runner, pool)
		release := releaseSummaryOnce(pool)
		t.Cleanup(release)

		const userPrompt = "normal 8-pass user dialog"
		const assistantReply = "normal 8-pass assistant dialog"
		id, h1 := h.runLead(userPrompt)
		h.holders.out(h1, turnLines("sess-1", "u1", assistantReply)...)
		h.idle(id)

		key := h.record(id).WSKey
		if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
			t.Fatalf("Compact = %+v, want queued", res)
		}
		awaitRestartSummaryRequest(t, pool)
		release()

		h2 := waitHolderSwap(t, h, id, h1)
		cont := waitFirstInput(t, h, h2)
		for _, want := range []string{"<dialog>", userPrompt, assistantReply, "Continue the work that was pending."} {
			if !strings.Contains(cont, want) {
				t.Fatalf("normal fallback continuation missing %q:\n%s", want, cont)
			}
		}

		pool.mu.Lock()
		roles := make([]string, len(pool.requests))
		for i, req := range pool.requests {
			roles[i] = req.Attribution.Role
		}
		pool.mu.Unlock()
		if len(roles) != 8 || slices.ContainsFunc(roles, func(role string) bool { return role != summaryRolePrimary }) {
			t.Fatalf("normal rotation roles=%v", roles)
		}
	})

	t.Run("restart_caps_at_3_passes", func(t *testing.T) {
		const userPrompt = "restart user dialog"
		const assistantReply = "restart assistant dialog"
		const heldInput = "held input during restart"
		const heldMail = "held mail during restart"
		h, id, key, h1 := startRetiredSummaryBeforeRestart(t, userPrompt, assistantReply)
		pool2 := newRestartSummaryPool()
		pool2.err = overflowFixtureError()
		release2 := releaseSummaryOnce(pool2)
		t.Cleanup(release2)

		logOffset := restartLeadWithPool(t, h, pool2)
		nc := openAndKickRetiredRestart(t, h, id)
		awaitRestartSummaryRequest(t, pool2)

		nc.doT(t, func(failf func(string, ...any)) {
			_, hasPrimary := nc.summaryCache.targets[summaryTargetKey{BackendClaude, summaryTierCeiling(nc.rec.Tier)}]
			if !hasPrimary {
				failf("no primary route on restart")
			}
		})

		if meta, ok := h.runner.SessionMeta(id); !ok || !meta.Compacting {
			t.Fatalf("SessionMeta(%q) during restart summary = %+v (ok=%v), want Compacting=true", id, meta, ok)
		}
		h.send(id, heldInput)
		h.mail.deliver(key, heldMail)
		h.mailSettled(id)
		if rec := h.record(id); rec.HolderID != "" {
			t.Fatalf("respawned holder %q before restart summary finished", rec.HolderID)
		}

		release2()
		assertRetiredRotationFallbackAndDelivery(t, h, id, key, h1, userPrompt, assistantReply, heldInput, heldMail)

		pool2.mu.Lock()
		roles := make([]string, len(pool2.requests))
		for i, req := range pool2.requests {
			roles[i] = req.Attribution.Role
		}
		pool2.mu.Unlock()
		logs := h.log.String()[logOffset:]
		if !slices.Equal(roles, []string{summaryRolePrimary, summaryRolePrimary, summaryRolePrimary}) || !strings.Contains(logs, "pass3: pass_limit") {
			t.Fatalf("restart roles=%v logs=%s", roles, logs)
		}
	})
}

func TestRetiredSummaryRestartMissingPrimary(t *testing.T) {
	const user, reply = "restart question", "restart answer"
	const held, mail = "input before restart", "mail before restart"
	h, id, key, old := startRetiredSummaryBeforeRestart(t, user, reply)
	h.send(id, held)
	h.mail.deliver(key, mail)

	// The initial holder could use its primary route. After restart only
	// the former escalation route would be available.
	setTierRouting(t, h.opts.Config, `{"nodes":{"compaction-summary":{"medium":"codex.medium","large":"claude.large"}}}`)
	pool := newRestartSummaryPool()
	pool.unsupportedHarness = map[string]bool{BackendCodex: true}
	close(pool.release)
	restartLeadWithPool(t, h, pool)
	openAndKickRetiredRestart(t, h, id)
	assertRetiredRotationFallbackAndDelivery(t, h, id, key, old, user, reply, held, mail)
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if len(pool.requests) != 0 {
		t.Fatalf("missing primary triggered %d requests", len(pool.requests))
	}
}

func TestRetiredSummaryRestartWallClockDeadline(t *testing.T) {
	for _, tc := range []struct {
		name           string
		failFirst      int32
		wallClock      time.Duration
		wantStoppedLog string
	}{
		{
			name:           "first_window_deadline",
			failFirst:      0,
			wallClock:      500 * time.Millisecond,
			wantStoppedLog: "compaction summary pass1: stopped:fold_deadline",
		},
		{
			name:           "final_attempt_deadline",
			failFirst:      2,
			wallClock:      500 * time.Millisecond,
			wantStoppedLog: "compaction summary pass3: stopped:fold_deadline",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overrideRetiredSummaryRestartBudgets(t, retiredSummaryRestartMaxPasses, 20*time.Millisecond, 180*time.Millisecond, tc.wallClock)

			userPrompt := "deadline user dialog " + tc.name
			assistantReply := "deadline assistant dialog " + tc.name
			heldInput := "held input across " + tc.name
			heldMail := "held mail across " + tc.name

			h, id, key, h1 := startRetiredSummaryBeforeRestart(t, userPrompt, assistantReply)

			// Queue held input into persisted Record.Inbox and held mail into fakeMail
			// before the short deadline window starts so delivery does not race the timer.
			h.send(id, heldInput)
			h.mail.deliver(key, heldMail)

			basePool := newRestartSummaryPool()
			t.Cleanup(releaseSummaryOnce(basePool))
			pool2 := &restartDeadlinePool{controlledSummaryPool: basePool, failFirst: tc.failFirst}

			logOffset := restartLeadWithPool(t, h, pool2)
			openAndKickRetiredRestart(t, h, id)

			awaitRestartSummaryRequest(t, basePool)
			wstestutil.WaitSignal(t, "blocking restart summary canceled by fold deadline", basePool.canceled)

			assertRetiredRotationFallbackAndDelivery(t, h, id, key, h1, userPrompt, assistantReply, heldInput, heldMail)

			logs := h.log.String()[logOffset:]
			if !strings.Contains(logs, tc.wantStoppedLog) {
				t.Fatalf("missing %q in logs:\n%s", tc.wantStoppedLog, logs)
			}
			if strings.Contains(logs, "outcome: aborted") {
				t.Fatalf("deadline must fall back cleanly instead of aborting:\n%s", logs)
			}
		})
	}
}
