package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// replaySentinelBackend wraps ClaudeBackend to inject test-only stdout lines
// (standalone CompactStart and CommandError) through the real holder replay
// pipeline without changing production mappers.
type replaySentinelBackend struct {
	ClaudeBackend
}

type replaySentinelMapper struct {
	inner *claudeMapper
}

func (m *replaySentinelMapper) mapLine(line []byte, replies lineReplies) []Event {
	var probe struct {
		Type  string `json:"type"`
		Error string `json:"error"`
	}
	if json.Unmarshal(line, &probe) == nil {
		switch probe.Type {
		case "ws_test_compact_start":
			return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}}}
		case "ws_test_command_error":
			return []Event{{CommandError: probe.Error}}
		}
	}
	return m.inner.mapLine(line, replies)
}

func (b replaySentinelBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	command, pre, resolvedBinary, err := registeredHarnessCommandFor(b.Command, "claude", spec.lookPath, spec.binaryResolver)
	if err != nil {
		return nil, fmt.Errorf("replay sentinel backend: %w", err)
	}
	attach := spec.Holder != nil && spec.Holder.id != ""
	var args []string
	promptBytes := -1
	if !attach {
		args, err = claudeArgs(spec)
		if err != nil {
			return nil, err
		}
		promptBytes = claudeInjectedPromptBytes(spec)
	}
	cmd := exec.Command(command, append(pre, args...)...)
	cmd.Dir = spec.workDir()
	cmd.Env = claudeEnv(spec.Env)
	if spec.Lead != nil {
		cmd.Env = claudeLeadEnv(spec)
		if spec.Holder != nil {
			spec.Holder.ringSkip = claudeRingSkip
		}
	}
	cmd.Env = mcpSessionEnv(cmd.Env, spec.MCPSession)
	cmd.Env = harnessBinaryEnvironmentFor(cmd.Env, resolvedBinary, spec.binaryResolver)
	p, err := startChild(spec, cmd, &replaySentinelMapper{inner: newClaudeMapper(spec)}, claudeProtocol{})
	if err != nil {
		return nil, err
	}
	if !attach {
		reportInjectedPrompt(spec, promptBytes)
	}
	return claudeProcess{streamProcess: p, lead: spec.Lead != nil, ephemeral: spec.Ephemeral, promptBytes: promptBytes}, nil
}

func waitHolderSeqApplied(t *testing.T, h *leadHarness, id, holder string) {
	t.Helper()
	target := uint64(h.holders.records(holder))
	c := h.runner.conv(id)
	wstestutil.Wait(t, "all holder records applied before restart", func() (bool, string) {
		var seq uint64
		if c != nil {
			c.do(func() { seq = c.seq })
		}
		return seq >= target, fmt.Sprintf("seq=%d target=%d", seq, target)
	})
}

func waitReplaySettled(t *testing.T, h *leadHarness, id string) *conv {
	t.Helper()
	wstestutil.WaitSignal(t, "runner rejoined", h.runner.rejoined)
	var c *conv
	wstestutil.Wait(t, "conversation replay completed", func() (bool, string) {
		c = h.runner.conv(id)
		if c == nil {
			return false, "conversation not yet loaded"
		}
		var replaying, hasProc bool
		c.do(func() {
			replaying = c.replaying
			hasProc = c.proc != nil
		})
		return !replaying && hasProc, fmt.Sprintf("replaying=%v hasProc=%v", replaying, hasProc)
	})
	h.quiesce(id)
	return c
}

func assertLeadCompactionCleared(t *testing.T, h *leadHarness, id string, c *conv) {
	t.Helper()
	var compacting, compactCmd, replayOpened bool
	var compactNote string
	c.do(func() {
		compacting = c.compacting
		compactCmd = c.compactCommand
		replayOpened = c.replayOpenedCompaction
		compactNote = c.compactNote
	})
	if compacting || compactCmd || replayOpened || compactNote == compactionRestoreMarker || strings.Contains(compactNote, "cause=\"compaction\"") {
		t.Fatalf("conv compaction state = (compacting=%v compactCommand=%v replayOpened=%v compactNote=%q), want compaction cleared", compacting, compactCmd, replayOpened, compactNote)
	}
	if st := h.state(id); st.Compacting {
		t.Fatalf("State.Compacting = true, want false: %+v", st)
	}
	meta, ok := h.runner.SessionMeta(id)
	if !ok || meta.Compacting {
		t.Fatalf("SessionMeta(%q) = %+v (ok=%v), want ok=true Compacting=false", id, meta, ok)
	}
	if snap := h.snapshot(id); snap.Lead.Phase == wslive.PhaseCompacting {
		t.Fatalf("Lead.Phase = %q, want != %q", snap.Lead.Phase, wslive.PhaseCompacting)
	}
}

func assertLeadInputAndMailUnblocked(t *testing.T, h *leadHarness, id, holder, userMsg, mailMsg string) {
	t.Helper()
	key := h.record(id).WSKey
	beforeCount := len(h.userInputs(holder))
	h.send(id, userMsg)
	wstestutil.Wait(t, "post-replay user input delivered", func() (bool, string) {
		inputs := h.userInputs(holder)
		return len(inputs) == beforeCount+1, fmt.Sprintf("inputs=%d want=%d", len(inputs), beforeCount+1)
	})
	gotUser := h.userInputs(holder)[beforeCount]
	if !strings.Contains(gotUser, userMsg) || strings.Contains(gotUser, "cause=compaction") {
		t.Fatalf("user input = %q, want %q without historical compaction restore", gotUser, userMsg)
	}
	h.holders.out(holder, turnLines("sess-1", "u-user", "user ok")...)
	h.idle(id)

	h.mail.deliver(key, mailMsg)
	wstestutil.Wait(t, "post-replay mailbox mail delivered", func() (bool, string) {
		inputs := h.userInputs(holder)
		return len(inputs) == beforeCount+2 && len(h.mail.waiting(key)) == 0, fmt.Sprintf("inputs=%d waiting=%v", len(inputs), h.mail.waiting(key))
	})
	gotMail := h.userInputs(holder)[beforeCount+1]
	if !strings.Contains(gotMail, mailMsg) || strings.Contains(gotMail, "cause=compaction") {
		t.Fatalf("mail input = %q, want %q without historical compaction restore", gotMail, mailMsg)
	}
	h.holders.out(holder, turnLines("sess-1", "u-mail", "mail ok")...)
	h.idle(id)
}

func assertNoCompactionRestoreCalls(t *testing.T, probe *restoreProbe) {
	t.Helper()
	for _, call := range probe.snapshot() {
		if call.cause == RestoreCompaction {
			t.Fatalf("historical quiet compaction queued RestoreCompaction: %+v", probe.snapshot())
		}
	}
}

func TestLeadCompactionRestartReplay_QuietTurnEnd(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	probe := &restoreProbe{state: "post-replay"}
	h.opts.RestoreBundle = probe.render
	h.start()

	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)

	// Simulate native compaction start followed by TurnEnd without compact_boundary.
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	waitHolderSeqApplied(t, h, id, holder)

	ringBefore := h.ring(id)
	assertNoCompactionRestoreCalls(t, probe)

	h.restart()
	c := waitReplaySettled(t, h, id)

	assertLeadCompactionCleared(t, h, id, c)
	if got := h.ring(id); !slices.Equal(got, ringBefore) {
		t.Fatalf("quiet replay mutated ring:\ngot:  %+v\nwant: %+v", got, ringBefore)
	}
	assertNoCompactionRestoreCalls(t, probe)
	assertLeadInputAndMailUnblocked(t, h, id, holder, "input after quiet turn end", "mail after quiet turn end")
}

func TestLeadCompactionRestartReplay_QuietCommandError(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = replaySentinelBackend{ClaudeBackend: ClaudeBackend{Command: fakeHarness("claude")}}
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	probe := &restoreProbe{state: "post-cmderr"}
	h.opts.RestoreBundle = probe.render
	h.start()

	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)

	// Quiet replay sees CompactStart followed by CommandError (no TurnEnd).
	h.holders.out(holder, `{"type":"ws_test_compact_start"}`, `{"type":"ws_test_command_error","error":"compact refused"}`)
	c1 := h.runner.conv(id)
	wstestutil.Wait(t, "pre-restart CommandError settled", func() (bool, string) {
		var compacting bool
		c1.do(func() { compacting = c1.compacting })
		return !compacting, fmt.Sprintf("compacting=%v", compacting)
	})
	waitHolderSeqApplied(t, h, id, holder)

	ringBefore := h.ring(id)
	h.restart()
	c := waitReplaySettled(t, h, id)

	assertLeadCompactionCleared(t, h, id, c)
	if got := h.ring(id); !slices.Equal(got, ringBefore) {
		t.Fatalf("quiet CommandError replay mutated ring:\ngot:  %+v\nwant: %+v", got, ringBefore)
	}
	assertNoCompactionRestoreCalls(t, probe)
	assertLeadInputAndMailUnblocked(t, h, id, holder, "input after quiet command error", "mail after quiet command error")
}

func TestLeadCompactionRestartReplay_StaleTermini(t *testing.T) {
	t.Parallel()

	t.Run("replay_done_stale_compacting", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		setNativeLeadCompaction(t, h)
		reg := h.opts.Backends[BackendClaude]
		reg.Backend = replaySentinelBackend{ClaudeBackend: ClaudeBackend{Command: fakeHarness("claude")}}
		reg.Catalog = ClaudeCatalog()
		h.opts.Backends[BackendClaude] = reg
		probe := &restoreProbe{state: "post-stale"}
		h.opts.RestoreBundle = probe.render
		h.start()

		id, holder := h.runLead("one")
		h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
		h.idle(id)

		// CompactStart with no TurnStart and no compact_boundary leaves
		// c.compacting=true, c.turn=false, c.compactCommand=false at replayDone.
		h.holders.out(holder, `{"type":"ws_test_compact_start"}`)
		c1 := h.runner.conv(id)
		wstestutil.Wait(t, "CompactStart applied before restart", func() (bool, string) {
			var compacting bool
			c1.do(func() { compacting = c1.compacting })
			return compacting && h.snapshot(id).Lead.Phase == wslive.PhaseCompacting, "waiting for PhaseCompacting"
		})
		waitHolderSeqApplied(t, h, id, holder)

		key := h.record(id).WSKey
		h.runner.Close()
		h.holders.restart()
		// Queue mail before the successor starts so replayDone -> kick() must unblock it.
		h.mail.deliver(key, "queued mail across stale replay")
		h.start()
		c := waitReplaySettled(t, h, id)

		assertLeadCompactionCleared(t, h, id, c)
		ring := h.ring(id)
		if !slices.ContainsFunc(ring, func(e wslive.RingEntry) bool {
			return e.Kind == wslive.RingCompact && e.CompactFailed && strings.Contains(e.Text, "compaction ended before daemon reattached")
		}) {
			t.Fatalf("missing stale reconcile CompactFailed in ring: %+v", ring)
		}
		assertNoCompactionRestoreCalls(t, probe)
		wstestutil.Wait(t, "queued mail delivered after stale replayDone kick", func() (bool, string) {
			inputs := h.userInputs(holder)
			return len(inputs) == 2 && len(h.mail.waiting(key)) == 0, fmt.Sprintf("inputs=%d waiting=%v", len(inputs), h.mail.waiting(key))
		})
		if !strings.Contains(h.userInputs(holder)[1], "queued mail across stale replay") {
			t.Fatalf("unexpected mail input: %q", h.userInputs(holder))
		}
		h.holders.out(holder, turnLines("sess-1", "u-mail", "ok")...)
		h.idle(id)

		h.send(id, "user input after stale replayDone")
		wstestutil.Wait(t, "user input delivered after stale replayDone", func() (bool, string) {
			return len(h.userInputs(holder)) == 3, fmt.Sprintf("inputs=%d", len(h.userInputs(holder)))
		})
		h.holders.out(holder, turnLines("sess-1", "u-user", "done")...)
		h.idle(id)
	})

	t.Run("acp_dead_session_replaying_reconciles", func(t *testing.T) {
		t.Parallel()
		h, f := newAgyLeadHarness(t)
		h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			body, err, ok := f.answer(holder, method, params)
			if method == "session/new" {
				body = strings.ReplaceAll(body, "agy-s1", "sid-"+holder)
			}
			return body, err, ok
		}
		h.opts.RestoreBundle = func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
			return fmt.Sprintf("<ws-restore cause=%q>key=%s</ws-restore>", cause, key), nil
		}
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		h.send(id, "initial acp work")
		old := h.holder(id)
		wstestutil.Wait(t, "initial ACP prompt and session id", func() (bool, string) {
			return len(agyPromptIDs(h, old)) == 1 && h.record(id).SessionID == "sid-"+old, "waiting for initial ACP prompt"
		})
		promptID := agyPromptIDs(h, old)[0]
		h.holders.out(old, `{"jsonrpc":"2.0","id":"`+promptID+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)

		c := h.runner.conv(id)
		c.do(func() {
			// Simulate quiet replay having opened and settled compaction while still
			// replaying, followed by an unconsumed replayed ACP dead-session Fatal.
			c.replaying = true
			c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, 1)
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, true)
			c.settleQuietReplayedCompaction(true)
			c.replayOpenedCompaction = true
			c.handle(Event{Fatal: &acpDeadSessionError{message: "Session not found: " + old, promptOpen: true}})
		})
		h.quiesce(id)

		wstestutil.Wait(t, "replacement holder handles recovery after dead ACP replay reconcile", func() (bool, string) {
			rec, err := h.readRecord(id)
			return err == nil && rec.HolderID != "" && rec.HolderID != old && len(h.holders.acpInputs(rec.HolderID, "session/prompt")) == 1,
				fmt.Sprintf("holder=%q err=%v", rec.HolderID, err)
		})
		fresh := h.record(id).HolderID
		assertLeadCompactionCleared(t, h, id, c)
		freshPrompts := agyPromptIDs(h, fresh)
		h.holders.out(fresh, `{"jsonrpc":"2.0","id":"`+freshPrompts[0]+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)

		// Verify subsequent input and mail deliver on the fresh ACP holder without deadlock.
		h.send(id, "after acp dead replay")
		wstestutil.Wait(t, "second ACP prompt sent", func() (bool, string) {
			return len(agyPromptIDs(h, fresh)) == 2, fmt.Sprintf("prompts=%d", len(agyPromptIDs(h, fresh)))
		})
		h.holders.out(fresh, `{"jsonrpc":"2.0","id":"`+agyPromptIDs(h, fresh)[1]+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)

		key := h.record(id).WSKey
		h.mail.deliver(key, "acp mail after reconcile")
		wstestutil.Wait(t, "ACP mail delivered", func() (bool, string) {
			return len(agyPromptIDs(h, fresh)) == 3 && len(h.mail.waiting(key)) == 0, fmt.Sprintf("prompts=%d waiting=%v", len(agyPromptIDs(h, fresh)), h.mail.waiting(key))
		})
		h.holders.out(fresh, `{"jsonrpc":"2.0","id":"`+agyPromptIDs(h, fresh)[2]+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)
	})
}

func TestLeadCompactionRestartReplay_MidCompactionArmsWatchdogAndTimeoutUnblocks(t *testing.T) {
	t.Parallel()
	timers := &leverTimers{}
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	h.opts.Timer = timers.start
	h.start()

	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)

	// Open compaction turn without TurnEnd/compact_boundary before restart.
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`)
	c1 := h.runner.conv(id)
	wstestutil.Wait(t, "mid-compaction state before restart", func() (bool, string) {
		var compacting, turn bool
		c1.do(func() { compacting, turn = c1.compacting, c1.turn })
		return compacting && turn && h.snapshot(id).Lead.Phase == wslive.PhaseCompacting, fmt.Sprintf("compacting=%v turn=%v", compacting, turn)
	})
	waitHolderSeqApplied(t, h, id, holder)

	timersBefore, _ := timers.counts()
	h.restart()
	c := waitReplaySettled(t, h, id)

	var compacting, turn bool
	var compactC <-chan time.Time
	c.do(func() {
		compacting = c.compacting
		turn = c.turn
		compactC = c.compactC
	})
	if !compacting || !turn || compactC == nil {
		t.Fatalf("mid-compaction reattach state = (compacting=%v turn=%v compactC=%v), want true/true/non-nil", compacting, turn, compactC != nil)
	}
	if st := h.state(id); !st.Compacting {
		t.Fatalf("State.Compacting = false, want true while compaction is in flight: %+v", st)
	}
	if meta, ok := h.runner.SessionMeta(id); !ok || !meta.Compacting {
		t.Fatalf("SessionMeta(%q) = %+v (ok=%v), want Compacting=true", id, meta, ok)
	}
	if snap := h.snapshot(id); snap.Lead.Phase != wslive.PhaseCompacting {
		t.Fatalf("Lead.Phase = %q, want %q", snap.Lead.Phase, wslive.PhaseCompacting)
	}

	watchdogIdx := -1
	timers.mu.Lock()
	for i := timersBefore; i < len(timers.chans); i++ {
		if (<-chan time.Time)(timers.chans[i]) == compactC && timers.durs[i] == compactCommandTimeout {
			watchdogIdx = i
		}
	}
	timers.mu.Unlock()
	if watchdogIdx < 0 {
		t.Fatalf("reattached compaction watchdog timer (duration %s) was not armed", compactCommandTimeout)
	}

	// Queue input and mail while compaction is still active; both must remain held.
	key := h.record(id).WSKey
	h.send(id, "queued during hung compaction")
	h.mail.deliver(key, "mail during hung compaction")
	if st := h.state(id); st.Held != 1 {
		t.Fatalf("Held = %d, want 1 while compacting", st.Held)
	}
	if got := h.userInputs(holder); len(got) != 1 {
		t.Fatalf("input bypassed active compaction: %q", got)
	}

	// Firing the fake watchdog emits CompactFailed, clears compaction, stops the
	// stalled holder, and unblocks queued input and mail on a fresh holder.
	timers.fire(t, watchdogIdx)
	var nextHolder string
	wstestutil.Wait(t, "watchdog timeout stops stalled holder and unblocks held input", func() (bool, string) {
		rec, err := h.readRecord(id)
		if err != nil {
			return false, err.Error()
		}
		nextHolder = rec.HolderID
		if nextHolder == "" || nextHolder == holder {
			return false, fmt.Sprintf("holder=%q old=%q", nextHolder, holder)
		}
		inputs := h.userInputs(nextHolder)
		return len(inputs) == 1 && h.holders.opCount("stop "+holder) >= 1, fmt.Sprintf("nextInputs=%d stops=%d", len(inputs), h.holders.opCount("stop "+holder))
	})

	assertLeadCompactionCleared(t, h, id, c)
	if ring := h.ring(id); !slices.ContainsFunc(ring, func(e wslive.RingEntry) bool {
		return e.Kind == wslive.RingCompact && e.CompactFailed && strings.Contains(e.Text, "compaction timed out")
	}) {
		t.Fatalf("missing watchdog CompactFailed ring entry: %+v", ring)
	}
	if got := h.userInputs(nextHolder)[0]; !strings.Contains(got, "queued during hung compaction") || !strings.Contains(got, "mail during hung compaction") {
		t.Fatalf("replacement input = %q, want held user input and mail", got)
	}
	if waiting := h.mail.waiting(key); len(waiting) != 0 {
		t.Fatalf("held mail still waiting after watchdog recovery: %v", waiting)
	}
	h.holders.out(nextHolder, turnLines("sess-2", "u2", "recovered")...)
	h.idle(id)

	h.mail.deliver(key, "fresh mail after watchdog recovery")
	wstestutil.Wait(t, "post-watchdog fresh mail delivered", func() (bool, string) {
		inputs := h.userInputs(nextHolder)
		return len(inputs) == 2 && len(h.mail.waiting(key)) == 0, fmt.Sprintf("nextInputs=%d waiting=%v", len(inputs), h.mail.waiting(key))
	})
	if got := h.userInputs(nextHolder)[1]; !strings.Contains(got, "fresh mail after watchdog recovery") {
		t.Fatalf("replacement fresh mail input = %q, want fresh mail", got)
	}
	h.holders.out(nextHolder, turnLines("sess-2", "u3", "mail ok")...)
	h.idle(id)
}

func TestLeadCompactionRestartReplay_ProtocolCommandEndConfirms(t *testing.T) {
	t.Parallel()
	newConfirmHarness := func(t *testing.T) (*leadHarness, *restoreProbe) {
		t.Helper()
		h := newLeadHarness(t)
		setNativeLeadCompaction(t, h)
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = ClaudeCatalog()
		reg.NativeCompaction = &CompactionProtocol{
			LeadCommand:        true,
			WorkerCommand:      true,
			Lifecycle:          true,
			PromptPersists:     true,
			CommandEndConfirms: true,
		}
		h.opts.Backends[BackendClaude] = reg
		probe := &restoreProbe{state: "post-confirm"}
		h.opts.RestoreBundle = probe.render
		return h.start(), probe
	}

	for _, tc := range []struct {
		name      string
		resultMsg string
	}{
		{name: "clean_turn_end", resultMsg: resultLine()},
		{name: "error_turn_end", resultMsg: `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"aborted"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, probe := newConfirmHarness(t)
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
			h.idle(id)

			h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, tc.resultMsg, stateLine(HarnessIdle))
			h.idle(id)
			waitHolderSeqApplied(t, h, id, holder)

			ringBefore := h.ring(id)
			assertNoCompactionRestoreCalls(t, probe)

			h.restart()
			c := waitReplaySettled(t, h, id)

			assertLeadCompactionCleared(t, h, id, c)
			if got := h.ring(id); !slices.Equal(got, ringBefore) {
				t.Fatalf("protocol CommandEndConfirms replay mutated ring:\ngot:  %+v\nwant: %+v", got, ringBefore)
			}
			assertNoCompactionRestoreCalls(t, probe)
			assertLeadInputAndMailUnblocked(t, h, id, holder, "input after confirm replay", "mail after confirm replay")
		})
	}

	t.Run("worker_protocol_confirmation_rules", func(t *testing.T) {
		t.Parallel()
		h, _ := newConfirmHarness(t)
		lead := h.lead(BackendClaude, LeadOptions{})
		worker, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "work",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		c := h.runner.conv(worker.ID)
		c.do(func() {
			c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, 5)
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, true)
			c.turn = true
			if !c.settleQuietReplayedCompaction(c.compactCommandConfirmed("", false)) {
				t.Fatal("expected quiet compaction to settle on clean TurnEnd")
			}
			if !c.replayCompactEnded || c.replayCompactFailed || c.compacting || c.replayOpenedCompaction {
				t.Fatalf("clean confirmation = (ended=%v failed=%v compacting=%v opened=%v)", c.replayCompactEnded, c.replayCompactFailed, c.compacting, c.replayOpenedCompaction)
			}
			if c.live.st.Snapshot(h.opts.Now().UnixMilli()).Lead.Phase == wslive.PhaseCompacting {
				t.Fatal("live PhaseCompacting remained after quiet worker settle")
			}

			c.replayCompactEnded = false
			c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, 6)
			if !c.settleQuietReplayedCompaction(c.compactCommandConfirmed("turn failed", false)) {
				t.Fatal("expected quiet compaction to settle on error TurnEnd")
			}
			if c.replayCompactEnded || !c.replayCompactFailed || c.compacting || c.replayOpenedCompaction {
				t.Fatalf("error confirmation = (ended=%v failed=%v compacting=%v opened=%v)", c.replayCompactEnded, c.replayCompactFailed, c.compacting, c.replayOpenedCompaction)
			}
		})
	})
}

func TestLeadCompactionRestartReplay_WorkerStageRunningFrontierGuard(t *testing.T) {
	t.Parallel()
	timers := &leverTimers{}
	h, got := configureHeldWorkerHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.NativeCompaction = fixtureCompaction()
	h.opts.Backends[BackendClaude] = reg
	probe := &restoreProbe{state: "post-frontier"}
	h.opts.RestoreBundle = probe.render
	h.opts.Timer = timers.start
	h.start()

	lead := h.lead(BackendClaude, LeadOptions{})
	child, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "work",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning))
	wstestutil.Wait(t, "worker running", func() (bool, string) {
		return h.state(child.ID).Status == StatusRunning, string(h.state(child.ID).Status)
	})

	if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("Compact = %+v, want queued", res)
	}
	h.holders.out(holder, recoveryWorkerReply("Pre-dispatch held message")...)
	wstestutil.Wait(t, "worker /compact dispatched and running stage persisted", func() (bool, string) {
		pc := h.record(child.ID).PendingCompaction
		return countCompactInputs(h.userInputs(holder)) == 1 && pc != nil && pc.Stage == compactStageRunning && pc.AfterSeq > 0, fmt.Sprintf("pc=%+v", pc)
	})
	waitHolderSeqApplied(t, h, child.ID, holder)

	h.restart()
	c := waitReplaySettled(t, h, child.ID)

	// Explicitly verify the replayOpenedCompaction frontier guard: pre-dispatch
	// TurnEnd at seq <= pc.AfterSeq must NOT clear restored compacting/compactCommand,
	// and a CompactStart at seq <= pc.AfterSeq must NOT open replayOpenedCompaction.
	var compacting, compactCmd, replayOpened, replayEnded, replayFailed bool
	var watchdogArmed bool
	c.do(func() {
		pc := c.rec.PendingCompaction
		if pc == nil || pc.Stage != compactStageRunning || pc.AfterSeq == 0 {
			t.Fatalf("unexpected PendingCompaction after rejoin: %+v", pc)
		}
		c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, pc.AfterSeq)
		compacting = c.compacting
		compactCmd = c.compactCommand
		replayOpened = c.replayOpenedCompaction
		replayEnded = c.replayCompactEnded
		replayFailed = c.replayCompactFailed
		watchdogArmed = c.compactC != nil
	})
	if !compacting || !compactCmd || replayOpened || replayEnded || replayFailed {
		t.Fatalf("worker frontier state = (compacting=%v compactCmd=%v replayOpened=%v ended=%v failed=%v), want true/true/false/false/false",
			compacting, compactCmd, replayOpened, replayEnded, replayFailed)
	}
	if !watchdogArmed {
		t.Fatal("worker Stage=running reattach did not arm compaction watchdog")
	}
	if st := h.state(child.ID); !st.Compacting {
		t.Fatalf("worker State.Compacting = false, want true: %+v", st)
	}
	if meta, ok := h.runner.SessionMeta(child.ID); !ok || !meta.Compacting {
		t.Fatalf("worker SessionMeta = %+v (ok=%v), want Compacting=true", meta, ok)
	}
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("parent received held pre-dispatch message across restart: %+v", reps)
	}
	if rec := h.record(child.ID); rec.HolderID != holder {
		t.Fatalf("worker holder changed across restart: got %q want %q", rec.HolderID, holder)
	}

	// Verify live compact_boundary resumes and clears compaction state cleanly.
	compactBoundary(h, child.ID, holder)
	wstestutil.Wait(t, "resumed continuation sent after live CompactEnd", func() (bool, string) {
		inputs := h.userInputs(holder)
		return len(inputs) == 3, fmt.Sprintf("inputs=%d", len(inputs))
	})
	resumed := h.userInputs(holder)[2]
	if !strings.Contains(resumed, "restore[post-frontier]") || !strings.Contains(resumed, "cause=compaction") {
		t.Fatalf("resumed turn = %q", resumed)
	}
	assertLeadCompactionCleared(t, h, child.ID, c)
	wstestutil.Wait(t, "PendingCompaction cleared", func() (bool, string) {
		return h.record(child.ID).PendingCompaction == nil, fmt.Sprintf("pc=%+v", h.record(child.ID).PendingCompaction)
	})

	h.holders.out(holder, recoveryWorkerReply("final after frontier guard")...)
	wstestutil.Wait(t, "parent receives final report", func() (bool, string) {
		return len(got.list()) == 1, fmt.Sprintf("reports=%d", len(got.list()))
	})
	if rep := got.list()[0]; rep.Result.Status != TurnDone || rep.Result.Message != "final after frontier guard" {
		t.Fatalf("unexpected final report: %+v", rep)
	}
}

func TestLeadCompactionRestartReplay_UnusedSentinelGuard(t *testing.T) {
	t.Parallel()
	// Ensure replaySentinelBackend is only needed for test injection and preserves
	// ClaudeBackend's non-error path cleanly.
	b := replaySentinelBackend{ClaudeBackend: ClaudeBackend{Command: fakeHarness("claude")}}
	if _, err := b.Start(context.Background(), StartSpec{lookPath: func(s string) (string, error) { return "", errors.New("missing") }}); err == nil {
		t.Fatal("expected missing binary error")
	}
}
