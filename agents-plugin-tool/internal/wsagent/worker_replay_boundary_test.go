package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	replayTestEndpoint      = "http://127.0.0.1:1"
	replayUnreconcilable    = "the held process cannot reconcile RPC messages"
	replayPreTurnLogTail    = "all of them precede the open turn"
	replayRecoveryLogPrefix = "worker recovery failed: "
)

var replayLossModes = []string{"trim", "gap"}

// openSecondWorkerTurn leaves a held worker inside its second turn and
// returns that turn's boundary. A holder's first turn starts at sequence 0, so
// only a later one has records before it that the ring can evict.
func openSecondWorkerTurn(t *testing.T, h *leadHarness, backend string) (id, holder string, boundary uint64) {
	t.Helper()
	id, holder = settledFirstWorkerTurn(t, h, backend)
	h.send(id, "second task")
	switch backend {
	case BackendClaude:
		h.holders.out(holder, stateLine(HarnessRunning), replyLine("u2", "partial"))
	case BackendCodex:
		wstestutil.Wait(t, "the second Codex turn/start", func() (bool, string) {
			n := len(h.holders.acpInputs(holder, "turn/start"))
			return n == 2, fmt.Sprintf("starts=%d", n)
		})
	}
	waitHolderSeqApplied(t, h, id, holder)
	rec := h.record(id)
	if !rec.TurnOpen || rec.TurnStartSeq == 0 || rec.TurnStartHolderID != holder || rec.HolderIdleSeq != 0 {
		t.Fatalf("second turn: open=%v boundary=%d bound=%q idle=%d, want a bound nonzero boundary under %s",
			rec.TurnOpen, rec.TurnStartSeq, rec.TurnStartHolderID, rec.HolderIdleSeq, holder)
	}
	return id, holder, rec.TurnStartSeq
}

func settledFirstWorkerTurn(t *testing.T, h *leadHarness, backend string) (id, holder string) {
	t.Helper()
	id, holder = spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
	completeRecoveryWorker(t, h, backend, holder)
	waitHolderSeqApplied(t, h, id, holder)
	wstestutil.Wait(t, "first turn settled", func() (bool, string) {
		rec := h.record(id)
		return !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("open=%v", rec.TurnOpen)
	})
	return id, holder
}

// stopReplayDaemon ends the daemon. The next one finds a Codex server that
// refuses to read the thread, unless the test gave it a history: the fake drops
// an empty answer, which would leave the request to its timeout.
func stopReplayDaemon(h *leadHarness) {
	h.runner.Close()
	h.holders.set(func() {
		base := h.holders.acp
		if base == nil {
			return
		}
		h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			result, refusal, ok := base(holder, method, params)
			if method == "thread/read" && result == "" && refusal == "" {
				refusal = "no saved history"
			}
			return result, refusal, ok
		}
	})
	h.holders.restart()
}

// loseReplayBefore makes the next rejoin miss every record before next.
func loseReplayBefore(h *leadHarness, holder, mode string, next uint64) {
	if mode == "gap" {
		h.holders.gapOnReplay(holder, 1, next)
		return
	}
	h.holders.trim(holder, int(next-1))
}

// ringSeq is the sequence of the holder's last record containing text.
func ringSeq(t *testing.T, h *leadHarness, holder, text string) uint64 {
	t.Helper()
	h.holders.mu.Lock()
	defer h.holders.mu.Unlock()
	ring := h.holders.holders[holder].ring
	for i := len(ring) - 1; i >= 0; i-- {
		if strings.Contains(string(ring[i].Data), text) {
			return ring[i].Seq
		}
	}
	t.Fatalf("no holder record contains %q", text)
	return 0
}

func rejoinReplayDaemon(t *testing.T, h *leadHarness) {
	t.Helper()
	h.startAt(replayTestEndpoint)
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
}

// assertOpenTurnContinues: the rejoined turn runs on in the same holder, adds
// no mail, holds no input, and still pins a superseded Core by its own guard.
func assertOpenTurnContinues(t *testing.T, h *leadHarness, got *reports, id, holder string, mails int) {
	t.Helper()
	waitRejoinedReplayFinished(t, h, id, "open turn replay finished")
	h.quiesce(id)
	if log := h.log.String(); strings.Contains(log, replayRecoveryLogPrefix) {
		t.Fatalf("a turn that lost nothing failed recovery: %s", log)
	}
	if all := got.list(); len(all) != mails {
		t.Fatalf("child mail after rejoin = %+v, want %d", all, mails)
	}
	if h.holders.opCount("stop") != 0 {
		t.Fatalf("rejoin stopped the running holder: %v", h.holders.opList())
	}
	if rec := h.record(id); !rec.TurnOpen || rec.HolderID != holder {
		t.Fatalf("rejoined record: open=%v holder=%q", rec.TurnOpen, rec.HolderID)
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || c.proc == nil || c.wrapHold {
			failf("rejoined turn: turn=%v proc=%v wrapHold=%v", c.turn, c.proc != nil, c.wrapHold)
			return
		}
		if guard := c.supersededStopBlocker(); guard != "turn" {
			failf("superseded recycle guard = %q, want turn", guard)
		}
		c.turn = false
		guard := c.supersededStopBlocker()
		c.turn = true
		if guard == "" {
			failf("an open turn's record alone does not block the superseded recycle")
		}
	})
}

// assertSecondTurnSettledOnce: the second turn reports exactly one result.
func assertSecondTurnSettledOnce(t *testing.T, h *leadHarness, got *reports, id, status, message string) {
	t.Helper()
	wstestutil.Wait(t, "second turn settled", func() (bool, string) {
		rec := h.record(id)
		n := len(got.lead())
		return !rec.TurnOpen && n >= 2, fmt.Sprintf("open=%v mails=%d log=%s", rec.TurnOpen, n, h.log.String())
	})
	h.quiesce(id)
	mails := got.lead()
	if len(mails) != 2 || len(got.list()) != 2 {
		t.Fatalf("child mail = %+v, want the first result and one more", got.list())
	}
	content := mails[1].env.Content
	if status == TurnDone && content != message {
		t.Fatalf("second result = %q, want %q", content, message)
	}
	if status != TurnDone && (!strings.HasPrefix(content, "turn "+status) || !strings.Contains(content, message)) {
		t.Fatalf("second result = %q, want turn %s with %q", content, status, message)
	}
	rec := h.record(id)
	if rec.LastTurn == nil || rec.LastTurn.Result.Status != status || rec.LastTurn.Mark != rec.Sends {
		t.Fatalf("settled record: last=%+v sends=%d", rec.LastTurn, rec.Sends)
	}
}

type recoveryFailureLine struct {
	id, backend, holder, first, reason string
	turnStart, applied                 uint64
}

var recoveryFailureRE = regexp.MustCompile(`(?m)^agent (\S+): worker recovery failed: backend=(\S+) holder=("(?:[^"\\]|\\.)*") first_seq=(\S+) turn_start_seq=(\d+) applied_seq=(\d+) reason=("(?:[^"\\]|\\.)*")$`)

// recoveryFailureLog parses the log's only recovery failure line.
func recoveryFailureLog(t *testing.T, h *leadHarness) recoveryFailureLine {
	t.Helper()
	log := h.log.String()
	all := recoveryFailureRE.FindAllStringSubmatch(log, -1)
	if len(all) != 1 || strings.Count(log, replayRecoveryLogPrefix) != 1 {
		t.Fatalf("recovery failure lines = %d, want 1 parseable: %s", len(all), log)
	}
	m := all[0]
	line := recoveryFailureLine{id: m[1], backend: m[2], first: m[4]}
	var errs [4]error
	line.holder, errs[0] = strconv.Unquote(m[3])
	line.turnStart, errs[1] = strconv.ParseUint(m[5], 10, 64)
	line.applied, errs[2] = strconv.ParseUint(m[6], 10, 64)
	line.reason, errs[3] = strconv.Unquote(m[7])
	if err := errors.Join(errs[:]...); err != nil {
		t.Fatalf("recovery failure line %q: %v", m[0], err)
	}
	return line
}

// assertSecondTurnRecoveryFailed: real loss ends the turn once, honestly, and
// leaves one line describing it.
func assertSecondTurnRecoveryFailed(t *testing.T, h *leadHarness, got *reports, backend, id, holder, mode string, next, turnStart uint64) {
	t.Helper()
	assertSecondTurnSettledOnce(t, h, got, id, TurnFailed, replayUnreconcilable)
	assertReplayRecoveryFailure(t, h, backend, id, holder, mode, next, turnStart, replayUnreconcilable)
}

// assertReplayRecoveryFailure: the holder is stopped once, and one log line
// names it, its first sequence and the turn's boundary.
func assertReplayRecoveryFailure(t *testing.T, h *leadHarness, backend, id, holder, mode string, next, turnStart uint64, reason string) {
	t.Helper()
	if h.holders.opCount("stop "+holder) != 1 {
		t.Fatalf("the unrecoverable holder was not stopped once: %v", h.holders.opList())
	}
	line := recoveryFailureLog(t, h)
	first := "1"
	if mode == "trim" {
		first = strconv.FormatUint(next, 10)
	}
	applied := line.applied
	line.applied = 0
	if want := (recoveryFailureLine{id: id, backend: backend, holder: holder, first: first, turnStart: turnStart, reason: reason}); line != want {
		t.Fatalf("recovery failure line = %+v, want %+v", line, want)
	}
	if applied == 0 {
		t.Fatal("recovery failure line has no applied sequence")
	}
}

// The runner's turn-scoped claim narrows only which losses reach the open
// turn. The loss events themselves, which mappers and summaries read, remain.
func TestWorkerReplayLossBoundary(t *testing.T) {
	t.Parallel()
	bound := func(edit func(*Record)) Record {
		rec := Record{Parent: &leadParent, TurnOpen: true, HolderID: "h2", TurnStartHolderID: "h2", TurnStartSeq: 9, HolderSeq: 12}
		if edit != nil {
			edit(&rec)
		}
		return rec
	}
	steer := []steeredReport{{Text: "steer", Seq: 1}}
	for _, tc := range []struct {
		name   string
		rec    Record
		next   uint64 // first record after the loss
		before bool
	}{
		{"through the boundary", bound(nil), 10, true},
		{"well before the boundary", bound(nil), 4, true},
		{"one past the boundary", bound(nil), 11, false},
		{"zero boundary", bound(func(r *Record) { r.TurnStartSeq = 0 }), 2, false},
		{"unbound older record", bound(func(r *Record) { r.TurnStartHolderID = "" }), 10, false},
		{"larger boundary of an earlier holder", bound(func(r *Record) { r.TurnStartSeq, r.TurnStartHolderID = 900, "h1" }), 11, false},
		{"no holder on either side", bound(func(r *Record) { r.HolderID, r.TurnStartHolderID = "", "" }), 10, false},
		{"closed turn", bound(func(r *Record) { r.TurnOpen = false }), 10, false},
		{"lead", bound(func(r *Record) { r.Lead, r.Parent = true, nil }), 10, false},
		{"compaction cut does not move the boundary", bound(func(r *Record) {
			r.PendingCompaction = &PendingCompaction{Stage: compactStageQueued, Resume: true, AfterSeq: 20}
		}), 11, false},
		{"pending steer, loss already applied", bound(func(r *Record) { r.Steered = steer }), 10, true},
		{"pending steer, loss through the cursor", bound(func(r *Record) { r.Steered, r.HolderSeq = steer, 6 }), 7, true},
		{"pending steer, loss past the cursor", bound(func(r *Record) { r.Steered, r.HolderSeq = steer, 6 }), 8, false},
		{"no steer, loss past the cursor", bound(func(r *Record) { r.HolderSeq = 6 }), 8, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, false)
			h.resumeFrom(tc.rec)
			h.replayUntil(tc.next, tc.next-1)
			if len(p.events) != 1 {
				t.Fatalf("wrapped replay events = %d, want 1", len(p.events))
			}
			if e := <-p.events; !e.ReplayDone || !e.ReplayLost || e.lossBeforeTurn != tc.before {
				t.Fatalf("wrapped: done=%v lost=%v before=%v, want before=%v", e.ReplayDone, e.ReplayLost, e.lossBeforeTurn, tc.before)
			}

			p, h = claudeReplayInitFixture(t, false)
			h.resumeFrom(tc.rec)
			h.replayUntil(1, tc.next-1)
			h.event(wsholder.Event{Event: "gap", From: 1, To: tc.next})
			if len(p.events) != 2 {
				t.Fatalf("gap replay events = %d, want 2", len(p.events))
			}
			if e := <-p.events; !e.ReplayGap || e.lossBeforeTurn != tc.before {
				t.Fatalf("gap: gap=%v before=%v, want before=%v", e.ReplayGap, e.lossBeforeTurn, tc.before)
			}
			if e := <-p.events; !e.ReplayDone || e.ReplayLost {
				t.Fatalf("after gap: done=%v lost=%v", e.ReplayDone, e.ReplayLost)
			}
		})
	}
}

// A Codex turn whose start is still in the ring continues after pre-turn
// eviction; without the start, it has no reply to map and fails honestly.
func TestWorkerReplayCodexStartedTurn(t *testing.T) {
	t.Parallel()
	for _, mode := range replayLossModes {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/start_lost=%v", mode, lost), func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendCodex, true)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
				start := ringSeq(t, h, holder, "turn/started")
				if start <= boundary {
					t.Fatalf("fixture: turn start %d is not after boundary %d", start, boundary)
				}
				stopReplayDaemon(h)
				next := boundary + 1
				if lost {
					next = start + 1
					// A marker the previous daemon left behind, as if the start
					// was never seen, does not excuse a loss past its boundary.
					rewriteRecord(t, h, id, func(rec *Record) { rec.CodexPromptSeq = rec.TurnStartSeq })
				}
				loseReplayBefore(h, holder, mode, next)
				rejoinReplayDaemon(t, h)
				if lost {
					assertSecondTurnRecoveryFailed(t, h, got, BackendCodex, id, holder, mode, next, boundary)
					return
				}
				assertOpenTurnContinues(t, h, got, id, holder, 1)
				h.holders.out(holder, codexReplyItem("t2", "second result"), codexSyntheticEnd("t2", "", "completed"))
				assertSecondTurnSettledOnce(t, h, got, id, TurnDone, "second result")
			})
		}
	}
}

func codexReplyItem(turn, text string) string {
	return codexSyntheticNotification("item/completed", map[string]any{"threadId": "codex-s1", "turnId": turn,
		"item": map[string]any{"id": "reply-" + turn, "type": "agentMessage", "text": text}})
}

func codexStarted(turn string) string {
	return codexSyntheticNotification("turn/started", map[string]any{"threadId": "codex-s1", "turn": map[string]any{"id": turn, "status": "inProgress"}})
}

// withholdSecondCodexStart accepts the second prompt without its turn/started.
func withholdSecondCodexStart(h *leadHarness) {
	var starts atomic.Int32
	h.holders.set(func() {
		base := h.holders.acp
		h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "turn/start" && starts.Add(1) == 2 {
				return `{"turn":{"id":"t2","status":"inProgress"}}`, "", true
			}
			return base(holder, method, params)
		}
	})
}

// An ordinary Codex prompt still awaiting its turn start lost nothing when
// only earlier activity left the ring. Only a marker matching the current
// holder and boundary proves that; anything else fails honestly.
func TestWorkerReplayCodexPromptAwaitingStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*Record)
		past uint64 // extra records lost after the boundary
		ok   bool
	}{
		{name: "awaiting start", ok: true},
		{name: "marker absent", edit: func(rec *Record) { rec.CodexPromptSeq = 0 }},
		{name: "marker of another sequence", edit: func(rec *Record) { rec.CodexPromptSeq-- }},
		{name: "marker of another holder", edit: func(rec *Record) { rec.TurnStartHolderID = "earlier-holder" }},
		{name: "loss past the marker", past: 1},
	} {
		for _, mode := range replayLossModes {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendCodex, true)
				withholdSecondCodexStart(h)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
				if rec := h.record(id); rec.CodexPromptSeq != boundary {
					t.Fatalf("prompt marker = %d, want boundary %d", rec.CodexPromptSeq, boundary)
				}
				stopReplayDaemon(h)
				if tc.edit != nil {
					rewriteRecord(t, h, id, tc.edit)
				}
				next := boundary + 1 + tc.past
				loseReplayBefore(h, holder, mode, next)
				rejoinReplayDaemon(t, h)
				if !tc.ok {
					assertSecondTurnRecoveryFailed(t, h, got, BackendCodex, id, holder, mode, next, boundary)
					return
				}
				assertOpenTurnContinues(t, h, got, id, holder, 1)
				if !strings.Contains(h.log.String(), replayPreTurnLogTail) {
					t.Fatalf("pre-turn eviction left no log line: %s", h.log.String())
				}
				h.holders.out(holder, codexStarted("t2"), codexReplyItem("t2", "second result"), codexSyntheticEnd("t2", "", "completed"))
				assertSecondTurnSettledOnce(t, h, got, id, TurnDone, "second result")
				if marker := h.record(id).CodexPromptSeq; marker != 0 {
					t.Fatalf("settled turn kept prompt marker %d", marker)
				}
			})
		}
	}
}

// A steer promotes a Codex turn that already runs, so the promoted boundary
// follows that turn's start. Evicting the start requires saved history, whatever
// turn starts afterwards. This server refuses that read; keeping the start
// lets the turn continue without recovery.
func TestWorkerReplayCodexPromotedTurn(t *testing.T) {
	t.Parallel()
	for _, mode := range replayLossModes {
		for _, tc := range []string{"start evicted", "start evicted, later turn", "start retained"} {
			t.Run(mode+"/"+tc, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendCodex, true)
				id, holder := settledFirstWorkerTurn(t, h, BackendCodex)
				c := h.runner.conv(id)
				// The daemon's own advisory prompt, as sendCompactionNudge sends it.
				c.doT(t, func(failf func(string, ...any)) {
					if err := c.sendStandalonePrompt(false, func() error { return c.proc.Send("advisory") }); err != nil {
						failf("advisory prompt: %v", err)
						return
					}
					c.compactInternalTurn = true
					c.beginTurn(false)
				})
				waitHolderSeqApplied(t, h, id, holder)
				start := ringSeq(t, h, holder, "turn/started")
				key := h.record(id).WSKey
				wstestutil.Wait(t, "worker mailbox watch", func() (bool, string) { return h.mail.watched(key), "unwatched" })
				h.mail.deliverFrom(key, leadParent.ReplyID, "promote")
				wstestutil.Wait(t, "steer promoted the running turn", func() (bool, string) {
					rec := h.record(id)
					return rec.TurnOpen && len(rec.Steered) == 1, fmt.Sprintf("open=%v steered=%d", rec.TurnOpen, len(rec.Steered))
				})
				rec := h.record(id)
				boundary := rec.TurnStartSeq
				if boundary < start || rec.TurnStartHolderID != holder || rec.CodexPromptSeq != 0 {
					t.Fatalf("promoted boundary=%d start=%d bound=%q marker=%d", boundary, start, rec.TurnStartHolderID, rec.CodexPromptSeq)
				}
				// Retire the steer, so only the missing start can make this a loss.
				h.holders.out(holder, codexSyntheticNotification("item/started", map[string]any{"threadId": "codex-s1", "turnId": "t2",
					"item": map[string]any{"id": "steered-user", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": rec.Steered[0].Text}}}}))
				waitHolderSeqApplied(t, h, id, holder)
				wstestutil.Wait(t, "steer taken", func() (bool, string) {
					n := len(h.record(id).Steered)
					return n == 0, fmt.Sprintf("steered=%d", n)
				})
				stopReplayDaemon(h)
				next := boundary + 1
				if tc == "start retained" {
					next = start
				}
				loseReplayBefore(h, holder, mode, next)
				if tc == "start evicted, later turn" {
					h.holders.out(holder, codexSyntheticEnd("t2", "", "completed"), codexStarted("t3"))
				}
				rejoinReplayDaemon(t, h)
				if tc != "start retained" {
					assertSecondTurnRecoveryFailed(t, h, got, BackendCodex, id, holder, mode, next, boundary)
					return
				}
				assertOpenTurnContinues(t, h, got, id, holder, 1)
				h.holders.out(holder, codexReplyItem("t2", "promoted result"), codexSyntheticEnd("t2", "", "completed"))
				assertSecondTurnSettledOnce(t, h, got, id, TurnDone, "promoted result")
			})
		}
	}
}

// assertUnconfirmedSteer: text names the steer and its worker, says that its
// delivery is unconfirmed, and asks for a check before it is sent again.
func assertUnconfirmedSteer(t *testing.T, text, id string, seq int) {
	t.Helper()
	for _, want := range []string{fmt.Sprintf("sequence %d", seq), AgentAddress(id), "unconfirmed", "check", "before sending"} {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
			t.Fatalf("unconfirmed steer notice %q does not contain %q", text, want)
		}
	}
}

// A steer written before the turn has no turn identity. When its answer may
// be among the lost records, the open turn is not proven whole.
func TestWorkerReplayPreTurnSteer(t *testing.T) {
	t.Parallel()
	for _, mode := range replayLossModes {
		for _, applied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/applied=%v", mode, applied), func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendCodex, true)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
				stopReplayDaemon(h)
				rewriteRecord(t, h, id, func(rec *Record) {
					rec.Steered, rec.SteerSeq, rec.SteerAnswers = []steeredReport{{Text: "earlier steer", Seq: 1}}, 1, 0
					rec.HolderSeq = boundary
					if !applied {
						rec.HolderSeq--
					}
				})
				var sends atomic.Int32
				h.holders.set(func() {
					base := h.holders.acp
					h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
						if method == "turn/start" || method == "turn/steer" {
							sends.Add(1)
						}
						return base(holder, method, params)
					}
				})
				next := boundary + 1
				loseReplayBefore(h, holder, mode, next)
				rejoinReplayDaemon(t, h)
				if applied {
					assertOpenTurnContinues(t, h, got, id, holder, 1)
					return
				}
				// No usable history shows whether the turn took the steer, so it
				// fails with the turn and is not sent again.
				assertSecondTurnSettledOnce(t, h, got, id, TurnFailed, replayUnreconcilable)
				reason := recoveryFailureLog(t, h).reason
				if !strings.HasPrefix(reason, replayUnreconcilable) {
					t.Fatalf("reason = %q, want it to start with %q", reason, replayUnreconcilable)
				}
				assertUnconfirmedSteer(t, reason, id, 1)
				assertUnconfirmedSteer(t, got.lead()[1].env.Content, id, 1)
				assertReplayRecoveryFailure(t, h, BackendCodex, id, holder, mode, next, boundary, reason)
				rec := h.record(id)
				if len(rec.Steered)+len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 {
					t.Fatalf("the unconfirmed steer is still pending: %+v", rec)
				}
				if spawns, n := h.holders.opCount("spawn"), sends.Load(); spawns != 1 || n != 0 {
					t.Fatalf("spawns=%d sends=%d after the rejoin, want no resend: %v", spawns, n, h.holders.opList())
				}
				if shown := fmt.Sprintf("%+v %s", got.list(), h.log.String()); strings.Contains(shown, "earlier steer") {
					t.Fatalf("the failure shows the steer's text: %s", shown)
				}
			})
		}
	}
}

// A binding that does not name the current holder is no boundary, whether the
// value is a larger one from before a holder change or was never bound.
func TestWorkerReplayStaleBinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*Record)
		past uint64
	}{
		{"larger boundary of an earlier holder", func(rec *Record) {
			rec.TurnStartSeq, rec.TurnStartHolderID = rec.TurnStartSeq+1000, "earlier-holder"
		}, 1},
		{"older writer kept an earlier binding", func(rec *Record) { rec.TurnStartHolderID = "earlier-holder" }, 0},
		{"unbound older record", func(rec *Record) { rec.TurnStartHolderID = "" }, 0},
	} {
		for _, mode := range replayLossModes {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				h, got := workerRecoveryHarness(t, BackendClaude)
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendClaude)
				stopReplayDaemon(h)
				rewriteRecord(t, h, id, tc.edit)
				turnStart := h.record(id).TurnStartSeq
				next := boundary + 1 + tc.past
				loseReplayBefore(h, holder, mode, next)
				rejoinReplayDaemon(t, h)
				assertSecondTurnRecoveryFailed(t, h, got, BackendClaude, id, holder, mode, next, turnStart)
			})
		}
	}
}

// A line left open when a process ends numbers the old holder's stream. The
// next holder's first turn must not be stamped with it.
func TestWorkerReplayNewHolderResetsOpenLine(t *testing.T) {
	t.Parallel()
	const stale = 5000
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead=%v", lead), func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, BackendClaude)
			var id, holder string
			if lead {
				id, holder = h.settledLead()
				waitHolderSeqApplied(t, h, id, holder)
			} else {
				id, holder = settledFirstWorkerTurn(t, h, BackendClaude)
			}
			h.holders.exit(holder, 0)
			wstestutil.Wait(t, "old holder ended", func() (bool, string) {
				rec := h.record(id)
				return rec.HolderID == "", rec.HolderID
			})
			c := h.runner.conv(id)
			c.do(func() { c.lineOpen = stale })
			h.send(id, "next task")
			fresh := h.holder(id)
			wstestutil.Wait(t, "next task written", func() (bool, string) {
				n := len(h.userInputs(fresh))
				return n == 1, fmt.Sprintf("inputs=%d", n)
			})
			h.quiesce(id)
			rec := h.record(id)
			if fresh == holder || rec.TurnStartHolderID != fresh || rec.TurnStartSeq >= stale {
				t.Fatalf("new holder %s (old %s): boundary=%d bound=%q", fresh, holder, rec.TurnStartSeq, rec.TurnStartHolderID)
			}
		})
	}
}

// A queued compaction cut of the open turn survives pre-turn eviction and
// still resumes the task once; its frontier never excuses loss inside it.
func TestWorkerReplayPendingCompaction(t *testing.T) {
	for _, mode := range replayLossModes {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/mid_turn=%v", mode, lost), func(t *testing.T) {
				h, got := configureHeldWorkerHarness(t)
				reg := h.opts.Backends[BackendClaude]
				reg.Catalog = ClaudeCatalog()
				reg.NativeCompaction = fixtureCompaction()
				h.opts.Backends[BackendClaude] = reg
				resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				NotifyCompactionConfigChanged()
				h.start()
				id, holder, boundary := openSecondWorkerTurn(t, h, BackendClaude)
				h.holders.out(holder, cutToolStart)
				h.sync(id, holder)
				if res := h.runner.Compact(h.record(id).WSKey, "", nil); res.Status != "queued" {
					t.Fatal(res)
				}
				h.holders.out(holder, cutToolResult("a"), cutToolResult("b"))
				h.sync(id, holder)
				if cutInterrupts(h, holder) != 1 {
					t.Fatal("worker did not issue the self-cut")
				}
				waitHolderSeqApplied(t, h, id, holder)
				if pc := h.record(id).PendingCompaction; pc == nil || pc.AfterSeq <= boundary+1 {
					t.Fatalf("fixture: cut frontier %+v is not past boundary %d", pc, boundary)
				}
				stopReplayDaemon(h)
				h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
				next := boundary + 1
				if lost {
					next++
				}
				loseReplayBefore(h, holder, mode, next)
				rejoinReplayDaemon(t, h)
				if lost {
					assertSecondTurnRecoveryFailed(t, h, got, BackendClaude, id, holder, mode, next, boundary)
					return
				}
				waitRejoinedReplayFinished(t, h, id, "queued compaction replay")
				h.quiesce(id)
				if in := h.userInputs(holder); len(in) != 3 || in[2] != "/compact" || !h.record(id).TurnOpen || len(got.list()) != 1 {
					t.Fatalf("after replay: inputs=%q open=%v mail=%+v log=%s", in, h.record(id).TurnOpen, got.list(), h.log.String())
				}
				compactBoundary(h, id, holder)
				wstestutil.Wait(t, "one continuation", func() (bool, string) {
					in := h.userInputs(holder)
					return len(in) == 4, fmt.Sprintf("inputs=%q", in)
				})
				h.holders.out(holder, recoveryWorkerReply("finished")...)
				assertSecondTurnSettledOnce(t, h, got, id, TurnDone, "finished")
			})
		}
	}
}

type refusingAttachBackend struct {
	ClaudeBackend
	refuse *atomic.Bool
}

func (b refusingAttachBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if b.refuse.Load() {
		return nil, errors.New("synthetic attach refusal")
	}
	return b.ClaudeBackend.Start(ctx, spec)
}

// Recovery can fail before the holder reports its buffer. The line then says
// the first sequence is unavailable and still names the holder it dropped.
func TestWorkerReplayFailureLogBeforeStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reason string }{
		{"association mismatch", "held process association does not match the worker record"},
		{"attach refused", "rejoin: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, got := newWorkerRecoveryHarness(t, BackendClaude)
			var refuse atomic.Bool
			reg := h.opts.Backends[BackendClaude]
			reg.Backend = refusingAttachBackend{reg.Backend.(ClaudeBackend), &refuse}
			h.opts.Backends[BackendClaude] = reg
			h.startAt(replayTestEndpoint)
			id, holder, boundary := openSecondWorkerTurn(t, h, BackendClaude)
			applied := uint64(h.holders.records(holder))
			stopReplayDaemon(h)
			mismatch := tc.name == "association mismatch"
			if mismatch {
				h.holders.set(func() {
					var meta holderSession
					if err := json.Unmarshal(h.holders.holders[holder].session, &meta); err != nil {
						t.Error(err)
						return
					}
					meta.Cwd = "/foreign"
					h.holders.holders[holder].session, _ = json.Marshal(meta)
				})
			} else {
				refuse.Store(true)
			}
			rejoinReplayDaemon(t, h)
			assertSecondTurnSettledOnce(t, h, got, id, TurnFailed, tc.reason)
			line := recoveryFailureLog(t, h)
			if !strings.HasPrefix(line.reason, tc.reason) {
				t.Fatalf("reason = %q, want %q", line.reason, tc.reason)
			}
			line.reason = ""
			want := recoveryFailureLine{id: id, backend: BackendClaude, holder: holder, first: "unavailable", turnStart: boundary, applied: applied}
			if !mismatch {
				// Without a process no replay began in this daemon.
				want.applied = line.applied
			}
			if line != want {
				t.Fatalf("recovery failure line = %+v, want %+v", line, want)
			}
			if mismatch && (h.holders.opCount("stop") != 0 || h.record(id).HolderID != "") {
				t.Fatalf("foreign holder: ops=%v recorded=%q", h.holders.opList(), h.record(id).HolderID)
			}
		})
	}
}
