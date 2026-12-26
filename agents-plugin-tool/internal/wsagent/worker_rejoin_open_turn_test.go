package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitRejoinedReplayFinished(t *testing.T, h *leadHarness, id, what string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		c := h.runner.conv(id)
		if c == nil {
			return false, "conversation not yet resident"
		}
		var ready bool
		c.do(func() { ready = !c.replaying })
		return ready, fmt.Sprintf("replaying=%v", !ready)
	})
}

func assertSettledOpenTurnChild(t *testing.T, h *leadHarness, got *reports, id, wantStatus, wantMessage, wantErrSubstr string) {
	t.Helper()
	all := got.list()
	mails := got.lead()
	if len(all) != 1 || len(mails) != 1 {
		t.Fatalf("child mail = %+v (lead=%+v), want 1 lead mail", all, mails)
	}
	mail := mails[0]
	if mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mail.hold != nil {
		t.Fatalf("child mail envelope = %+v, want recipient=%s empty From ReplyTo=%s nil hold", mail, leadParent.ReplyID, wsmailbox.ReplyIDPrefix+id)
	}
	if wantStatus == TurnDone {
		if mail.env.Content != wantMessage {
			t.Fatalf("child mail content = %q, want %q", mail.env.Content, wantMessage)
		}
	} else {
		if !strings.HasPrefix(mail.env.Content, "turn "+wantStatus) {
			t.Fatalf("child mail content = %q, want prefix %q", mail.env.Content, "turn "+wantStatus)
		}
		if wantErrSubstr != "" && !strings.Contains(mail.env.Content, wantErrSubstr) {
			t.Fatalf("child mail content = %q, want substring %q", mail.env.Content, wantErrSubstr)
		}
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil || res.ID != id || res.Status != wantStatus {
		t.Fatalf("runner.Wait = %+v, err=%v, want id=%s status=%s", res, err, id, wantStatus)
	}
	if wantStatus == TurnDone && res.Message != wantMessage {
		t.Fatalf("runner.Wait message = %q, want %q", res.Message, wantMessage)
	}
	if wantErrSubstr != "" && !strings.Contains(res.Error+res.Message, wantErrSubstr) {
		t.Fatalf("runner.Wait result = %+v, want substring %q", res, wantErrSubstr)
	}

	rec := h.record(id)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wantStatus || rec.Sends > rec.LastTurn.Mark {
		t.Fatalf("settled record = %+v, want !TurnOpen and LastTurn status %q covering sends", rec, wantStatus)
	}
	if st := h.state(id); st.Holding {
		t.Fatalf("settled state = %+v, want !Holding", st)
	}
}

// TestHeldChildOpenTurnReattachWithoutBoundaryStaysInFlight verifies the
// 2cecabaa fix in conv.replayDone: a hosted child with TurnOpen reattaching
// to a live holder after a complete replay (!lost) that observed no TurnEnd
// boundary (!boundary) and left c.turn == false (because TurnStart was absent
// or skipped at seq <= TurnStartSeq) stays in flight via c.beginTurn(true)
// instead of prematurely settling TurnDone("") and sleeping via finishedIdleChild.
func TestHeldChildOpenTurnReattachWithoutBoundaryStaysInFlight(t *testing.T) {
	t.Parallel()

	t.Run("claude/absent_turn_start", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendClaude)
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(res.Address)
		holder := h.holder(id)
		// Emit only init (no HarnessRunning / TurnStart yet) so replay has no TurnStart.
		h.holders.out(holder, initLine("claude-s1", "dontAsk"))
		wstestutil.Wait(t, "worker init seq persisted", func() (bool, string) {
			rec := h.record(id)
			return rec.TurnOpen && rec.TurnStartSeq == 0 && rec.HolderSeq >= 1, fmt.Sprintf("rec=%+v", rec)
		})
		before := h.record(id)

		h.runner.Close()
		h.holders.restart()
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		waitRejoinedReplayFinished(t, h, id, "open-turn child finished replay")
		h.quiesce(id)

		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("replayDone prematurely settled open child turn: %+v", reps)
		}
		if h.holders.opCount("stop") != 0 {
			t.Fatalf("finishedIdleChild stopped still-running holder: %v", h.holders.opList())
		}
		h.runner.conv(id).doT(t, func(failf func(string, ...any)) {
			c := h.runner.conv(id)
			if !c.turn || c.proc == nil {
				failf("child lost in-flight state after replayDone: turn=%v proc=%v", c.turn, c.proc != nil)
			}
		})
		if rec := h.record(id); !rec.TurnOpen || rec.HolderID != holder || rec.HostPID != before.HostPID {
			t.Fatalf("rejoined child lost open turn or holder: before=%+v after=%+v", before, rec)
		}
		if st := h.state(id); !st.Process || st.Status != StatusRunning {
			t.Fatalf("rejoined child state = %+v, want running with live process", st)
		}

		h.holders.out(holder, replyLine("u1", "live final reply"), resultLine(), stateLine(HarnessIdle))
		wstestutil.Wait(t, "exactly one TurnDone after live TurnEnd", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnDone, "live final reply", "")
	})

	t.Run("claude/skipped_turn_start_preserves_quiet_reply", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendClaude)
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(res.Address)
		holder := h.holder(id)
		h.holders.out(holder,
			stateLine(HarnessRunning),
			initLine("claude-s1", "dontAsk"),
			replyLine("u1", "quiet replayed block"),
		)
		wstestutil.Wait(t, "pre-restart records applied", func() (bool, string) {
			c := h.runner.conv(id)
			if c == nil {
				return false, "conv not resident"
			}
			var seq uint64
			c.do(func() { seq = c.seq })
			rec := h.record(id)
			return seq >= 3 && rec.HolderSeq >= 3, fmt.Sprintf("seq=%d holderSeq=%d", seq, rec.HolderSeq)
		})
		h.runner.Close()
		// Persist TurnStartSeq at the TurnStart line so replay skips TurnStart (1 <= 1)
		// while still quietly accumulating the subsequent KindReply (3 > 1).
		rec := h.record(id)
		rec.TurnStartSeq = 1
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}

		h.holders.restart()
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		waitRejoinedReplayFinished(t, h, id, "open-turn child finished replay with skipped TurnStart")
		h.quiesce(id)

		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("replayDone prematurely settled open child turn: %+v", reps)
		}
		if h.holders.opCount("stop") != 0 {
			t.Fatalf("finishedIdleChild stopped still-running holder: %v", h.holders.opList())
		}
		h.runner.conv(id).doT(t, func(failf func(string, ...any)) {
			c := h.runner.conv(id)
			if !c.turn || c.proc == nil {
				failf("child lost in-flight state after replayDone: turn=%v proc=%v", c.turn, c.proc != nil)
			}
		})
		if after := h.record(id); !after.TurnOpen || after.HolderID != holder {
			t.Fatalf("rejoined child lost open turn or holder: %+v", after)
		}

		h.holders.out(holder, replyLine("u2", "live final block"), resultLine(), stateLine(HarnessIdle))
		wstestutil.Wait(t, "TurnDone preserves quiet reply and appends live block", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnDone, "quiet replayed block\n\nlive final block", "")
	})

	// startConvWithCursor (runner_conversation.go) already seeds c.turn = true
	// for held children with TurnOpen == true, so the end-to-end subtests
	// above arrive at replayDone with c.turn == true. This whitebox check
	// directly exercises the 2cecabaa guard inside conv.replayDone when
	// c.rec.TurnOpen && !c.turn && !lost && !boundary.
	t.Run("claude/direct_replay_done_turn_false_stays_in_flight", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendClaude)
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(res.Address)
		holder := h.holder(id)
		h.holders.out(holder,
			stateLine(HarnessRunning),
			initLine("claude-s1", "dontAsk"),
			replyLine("u1", "quiet replayed block"),
		)
		wstestutil.Wait(t, "pre-restart records applied", func() (bool, string) {
			c := h.runner.conv(id)
			if c == nil {
				return false, "conv not resident"
			}
			var seq uint64
			c.do(func() { seq = c.seq })
			rec := h.record(id)
			return seq >= 3 && rec.HolderSeq >= 3, fmt.Sprintf("seq=%d holderSeq=%d", seq, rec.HolderSeq)
		})
		h.runner.Close()
		rec := h.record(id)
		rec.TurnStartSeq = 1
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}

		h.holders.restart()
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		waitRejoinedReplayFinished(t, h, id, "rejoin replay finished")
		h.quiesce(id)

		c := h.runner.conv(id)
		c.do(func() {
			c.turn = false
			c.replaying = true
			c.replayGap = false
			c.replayBoundary = false
			c.replayDone(false)
		})
		h.quiesce(id)

		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("replayDone with !turn && !lost && !boundary settled prematurely: %+v", reps)
		}
		if h.holders.opCount("stop") != 0 {
			t.Fatalf("finishedIdleChild stopped holder after !turn replayDone: %v", h.holders.opList())
		}
		c.doT(t, func(failf func(string, ...any)) {
			if !c.turn || c.proc == nil || c.reply != "quiet replayed block" {
				failf("post-replayDone state = (turn=%v proc=%v reply=%q), want turn=true, live proc, quiet reply preserved", c.turn, c.proc != nil, c.reply)
			}
		})
		if after := h.record(id); !after.TurnOpen || after.HolderID != holder {
			t.Fatalf("record lost open turn or holder: %+v", after)
		}

		h.holders.out(holder, replyLine("u2", "live final block"), resultLine(), stateLine(HarnessIdle))
		wstestutil.Wait(t, "TurnDone preserves quiet reply and appends live block", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnDone, "quiet replayed block\n\nlive final block", "")
	})

	t.Run("codex/absent_turn_start", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendCodex, true)
		baseACP := h.holders.acp
		h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "turn/start" {
				// Accept turn/start without emitting turn/started notification yet.
				return `{"turn":{"id":"t1","status":"inProgress"}}`, "", true
			}
			return baseACP(holder, method, params)
		}
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "codex.small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(res.Address)
		holder := h.holder(id)
		wstestutil.Wait(t, "codex turn/start accepted with TurnOpen", func() (bool, string) {
			inputs := len(h.holders.acpInputs(holder, "turn/start"))
			turnOpen := h.record(id).TurnOpen
			return inputs == 1 && turnOpen, fmt.Sprintf("inputs=%d turnOpen=%v", inputs, turnOpen)
		})
		before := h.record(id)

		h.runner.Close()
		h.holders.restart()
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
		waitRejoinedReplayFinished(t, h, id, "codex child finished replay without TurnStart")
		h.quiesce(id)

		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("replayDone prematurely settled codex child: %+v", reps)
		}
		if h.holders.opCount("stop") != 0 {
			t.Fatalf("finishedIdleChild stopped codex holder: %v", h.holders.opList())
		}
		h.runner.conv(id).doT(t, func(failf func(string, ...any)) {
			c := h.runner.conv(id)
			if !c.turn || c.proc == nil {
				failf("codex child lost in-flight state after replayDone: turn=%v proc=%v", c.turn, c.proc != nil)
			}
		})
		if rec := h.record(id); !rec.TurnOpen || rec.HolderID != holder || rec.HostPID != before.HostPID {
			t.Fatalf("codex child record after rejoin = %+v, want TurnOpen under %s", rec, holder)
		}

		h.holders.out(holder, codexSyntheticEnd("t1", "codex live final", "completed"))
		wstestutil.Wait(t, "codex child TurnDone after live TurnEnd", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnDone, "codex live final", "")
	})
}

// TestHeldChildOpenTurnLostReplayAndDeadHolderSettle verifies that the
// non-!lost/!boundary branches in conv.replayDone and checkReattach continue to
// settle rather than hanging:
// - ReplayLost/gap while TurnOpen still routes to probeWorkerRecovery;
// - Exited or vanished holders while down settle via processExited / processGone.
func TestHeldChildOpenTurnLostReplayAndDeadHolderSettle(t *testing.T) {
	t.Parallel()

	// Records evicted from before the open turn are not part of it.
	t.Run("pre_turn_eviction_continues", func(t *testing.T) {
		for _, mode := range replayLossModes {
			t.Run(mode, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendClaude)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendClaude)
				stopReplayDaemon(h)
				loseReplayBefore(h, holder, mode, boundary+1)
				rejoinReplayDaemon(t, h)
				assertOpenTurnContinues(t, h, got, id, holder, 1)
				h.holders.out(holder, replyLine("u3", "final"), resultLine(), stateLine(HarnessIdle))
				assertSecondTurnSettledOnce(t, h, got, id, TurnDone, "partial\n\nfinal")
			})
		}
	})

	// One record of the open turn is enough to make the loss real.
	t.Run("mid_turn_loss_enters_probe_worker_recovery", func(t *testing.T) {
		for _, mode := range replayLossModes {
			t.Run(mode, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendClaude)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendClaude)
				stopReplayDaemon(h)
				loseReplayBefore(h, holder, mode, boundary+2)
				rejoinReplayDaemon(t, h)
				assertSecondTurnRecoveryFailed(t, h, got, BackendClaude, id, holder, mode, boundary+2, boundary)
			})
		}
	})

	// A holder's first turn starts at sequence 0, so any loss may be its own.
	t.Run("first_turn_loss_enters_probe_worker_recovery", func(t *testing.T) {
		for _, mode := range replayLossModes {
			t.Run(mode, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendClaude)
				id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
				h.holders.out(holder, replyLine("u1", "partial"))
				wstestutil.Wait(t, "partial record applied", func() (bool, string) {
					seq := h.record(id).HolderSeq
					return seq >= 3, fmt.Sprintf("holderSeq=%d", seq)
				})

				h.runner.Close()
				h.holders.restart()
				if mode == "trim" {
					h.holders.trim(holder, h.holders.records(holder)-1)
				} else {
					n := uint64(h.holders.records(holder))
					h.holders.gapOnReplay(holder, 1, n)
				}
				h.startAt("http://127.0.0.1:1")
				wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)

				// Claude has no workerRecoverer control, so probeWorkerRecovery
				// fails explicitly via recoveryFailed instead of hanging or
				// falsely settling TurnDone.
				wstestutil.Wait(t, "probeWorkerRecovery settles TurnFailed", func() (bool, string) {
					mails := got.lead()
					rec := h.record(id)
					return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
				})
				h.quiesce(id)
				assertSettledOpenTurnChild(t, h, got, id, TurnFailed, "", "cannot reconcile RPC messages")
				if h.holders.opCount("stop "+holder) != 1 {
					t.Fatalf("recoveryFailed did not stop unrecoverable holder: %v", h.holders.opList())
				}
			})
		}
	})

	t.Run("exited_holder_while_down_settles", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendClaude)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		h.holders.exit(holder, 1)
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)

		wstestutil.Wait(t, "exited child settles TurnInterrupted", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%d turnOpen=%v", len(mails), rec.TurnOpen)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnInterrupted, "", "")
	})

	t.Run("vanished_holder_while_down_settles", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendClaude)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(holder)
		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)

		wstestutil.Wait(t, "vanished child settles TurnInterrupted", func() (bool, string) {
			mails := got.lead()
			rec := h.record(id)
			return len(mails) == 1 && !rec.TurnOpen && rec.HolderID == "", fmt.Sprintf("mails=%d turnOpen=%v holder=%q", len(mails), rec.TurnOpen, rec.HolderID)
		})
		h.quiesce(id)
		assertSettledOpenTurnChild(t, h, got, id, TurnInterrupted, "", "")
	})
}
