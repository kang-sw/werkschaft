package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const codexRecoverySecret = "PRIVATE-HISTORY"

// codexReadProc is a held Codex process whose history answers the test writes.
type codexReadProc struct {
	*codexSteerProc
	m     *codexMapper
	asked []string
	errs  chan error // what the waiting requests return
}

func (p *codexReadProc) recoveryStreamOwnsSettlement() bool { return true }

func (p *codexReadProc) readTurn(turn string) (string, func() error) {
	id := fmt.Sprintf("wsc/recover/e2/%d", len(p.asked)+1)
	p.asked = append(p.asked, id)
	p.m.expectTurnRead(id, turn)
	return id, func() error { return <-p.errs }
}

// codexRecovery joins a worker's mapper and runner. The test owns the loop.
type codexRecovery struct {
	t    *testing.T
	c    *conv
	p    *codexReadProc
	run  *codexRun
	mail *childMailRecorder
	log  *logBuffer
	seq  uint64
}

// newCodexRecovery rejoins open worker turn t1, before any replayed record.
func newCodexRecovery(t *testing.T, steered ...steeredReport) *codexRecovery {
	t.Helper()
	c, sp, log := newCodexSteerWorker(t, steered...)
	h := &codexRecovery{t: t, c: c, run: newCodexRun("session"), mail: &childMailRecorder{}, log: log, seq: c.rec.HolderSeq}
	h.run.m.worker = true
	h.run.m.seedWorkerTurn("t1")
	h.p = &codexReadProc{codexSteerProc: sp, m: h.run.m, errs: make(chan error)}
	t.Cleanup(func() { close(h.p.errs) })
	c.r.opts.ChildMail = h.mail.add
	c.proc, c.replaying, c.turn = h.p, true, true
	c.reqs, c.done = make(chan func()), make(chan struct{})
	return h
}

func (h *codexRecovery) mark(ev Event) {
	h.run.m.replayState(ev)
	h.c.handle(ev)
}

// lose replays a gap inside t1, so the replay's end starts the recovery.
func (h *codexRecovery) lose() *codexRecovery {
	h.t.Helper()
	h.mark(Event{ReplayGap: true})
	h.mark(Event{ReplayDone: true})
	h.held(1)
	return h
}

func (h *codexRecovery) out(lines ...string) {
	for _, line := range lines {
		h.seq++
		for _, ev := range h.run.feed(line) {
			ev.Seq = h.seq
			h.c.handle(ev)
		}
	}
}

func (h *codexRecovery) answer(thread string) {
	h.out(fmt.Sprintf(`{"id":%q,"result":%s}`, h.p.asked[len(h.p.asked)-1], thread))
}

// held checks that the turn still waits after this many reads.
func (h *codexRecovery) held(reads int) {
	h.t.Helper()
	if !h.c.wrapHold || !h.c.rec.TurnOpen || len(h.p.asked) != reads || len(h.mail.list()) != 0 {
		h.t.Fatalf("held=%v open=%v reads=%d mail=%+v, want a held turn after %d reads: %s",
			h.c.wrapHold, h.c.rec.TurnOpen, len(h.p.asked), h.mail.list(), reads, h.log)
	}
}

// settled checks the only report the parent got, and that t1 is over.
func (h *codexRecovery) settled(want string) {
	h.t.Helper()
	mails := h.mail.list()
	if h.c.wrapHold || h.c.turn || h.c.rec.TurnOpen || len(mails) != 1 || mails[0].env.Content != want {
		h.t.Fatalf("held=%v turn=%v open=%v mail=%+v, want only %q: %s", h.c.wrapHold, h.c.turn, h.c.rec.TurnOpen, mails, want, h.log)
	}
}

// failed checks one failure with this reason, and that nothing private or
// partial left with it.
func (h *codexRecovery) failed(reason string, seqs ...string) {
	h.t.Helper()
	mails := h.mail.list()
	if h.c.wrapHold || h.c.rec.TurnOpen || len(mails) != 1 {
		h.t.Fatalf("held=%v open=%v mail=%+v, want one failure: %s", h.c.wrapHold, h.c.rec.TurnOpen, mails, h.log)
	}
	got := mails[0].env.Content
	if !strings.HasPrefix(got, "turn "+TurnFailed+": ") || !strings.Contains(got, reason) {
		h.t.Fatalf("report = %q, want a failure with %q", got, reason)
	}
	if n := strings.Count(h.log.String(), replayRecoveryLogPrefix); n != 1 || !strings.Contains(h.log.String(), reason) {
		h.t.Fatalf("failure lines = %d, want 1 with %q: %s", n, reason, h.log)
	}
	for _, seq := range seqs {
		if !strings.Contains(got, "sequence "+seq) || !strings.Contains(got, AgentAddress("worker")) {
			h.t.Errorf("report %q does not name the worker and steer %s", got, seq)
		}
	}
	for where, text := range map[string]string{"report": got, "log": h.log.String(), "status": h.c.lastError()} {
		if strings.Contains(text, codexRecoverySecret) {
			h.t.Errorf("%s holds private text: %s", where, text)
		}
	}
	rec := h.c.rec
	if len(rec.Steered)+len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 || len(h.c.steered) != 0 {
		h.t.Errorf("uncertain input is still pending: steered=%+v reports=%q", rec.Steered, rec.Reports)
	}
}

func turnItem(id, kind, text string) map[string]any {
	if kind == "userMessage" {
		return map[string]any{"id": id, "type": kind, "content": []any{map[string]any{"type": "text", "text": text}}}
	}
	return map[string]any{"id": id, "type": kind, "text": text}
}

func savedTurn(id, status string, items ...map[string]any) map[string]any {
	return map[string]any{"id": id, "status": status, "itemsView": "full", "items": items}
}

func turnLine(method, id, status string, items ...map[string]any) string {
	return codexSyntheticNotification(method, map[string]any{"threadId": "session",
		"turn": map[string]any{"id": id, "status": status, "itemsView": "summary", "items": items}})
}

func itemLine(turn string, item map[string]any) string {
	return codexSyntheticNotification("item/completed", map[string]any{"threadId": "session", "turnId": turn, "item": item})
}

var (
	savedPrompt = turnItem("p", "userMessage", "prompt")
	savedFirst  = turnItem("r1", "agentMessage", "first")
	savedSecond = turnItem("r2", "agentMessage", "second")
	savedT1     = savedTurn("t1", "completed", savedPrompt, savedFirst, savedSecond)
)

const savedReply = "first\n\nsecond"

// The history settles the expected turn once, wherever it is, with its whole
// reply. A steer it shows was taken.
func TestCodexWorkerRecoveryIdle(t *testing.T) {
	h := newCodexRecovery(t, pendingSteers("taken")...)
	// The replay kept one part of the reply.
	h.out(itemLine("t1", savedFirst))
	h.lose()
	h.answer(codexThreadRead("session", "idle",
		savedTurn("t0", "completed", turnItem("r0", "agentMessage", "older")),
		savedTurn("t1", "completed", savedPrompt, savedFirst, turnItem("s", "userMessage", "taken"), savedSecond),
		savedTurn("t9", "completed", turnItem("c", "contextCompaction", "")),
	))
	h.settled(savedReply)
	if last := h.c.rec.LastTurn; last == nil || last.Result.Status != TurnDone || len(h.c.steered) != 0 || h.p.prompt != "" {
		t.Fatalf("last=%+v steered=%+v prompt=%q, want one result and no input left", last, h.c.steered, h.p.prompt)
	}
	if n := countReplies(h.run.events); n != 2 {
		t.Fatalf("reply parts shown = %d, want each of 2 once", n)
	}
}

// A steer the history does not show goes back once and continues the task, so
// the parent gets no report for the turn that ended before it.
func TestCodexWorkerRecoveryUntakenSteer(t *testing.T) {
	h := newCodexRecovery(t, pendingSteers("taken", "untaken")...).lose()
	h.answer(codexThreadRead("session", "idle",
		savedTurn("t0", "completed", turnItem("r0", "agentMessage", "older")),
		savedTurn("t1", "completed", savedPrompt, savedFirst, turnItem("s", "userMessage", "taken"), savedSecond),
		savedTurn("t9", "completed", turnItem("c", "contextCompaction", "")),
	))
	if mails := h.mail.list(); len(mails) != 0 || h.c.wrapHold || !h.c.turn || !h.c.rec.TurnOpen {
		t.Fatalf("mail=%+v held=%v turn=%v open=%v, want the task to go on: %s", mails, h.c.wrapHold, h.c.turn, h.c.rec.TurnOpen, h.log)
	}
	// The untaken steer went out as the next turn's only input.
	if prompt := h.p.prompt; !strings.Contains(prompt, "untaken") || strings.Contains(strings.ReplaceAll(prompt, "untaken", ""), "taken") || len(h.c.steered) != 0 {
		t.Fatalf("next prompt = %q steered=%+v, want only the untaken steer", prompt, h.c.steered)
	}

	// Late boundaries of the turns it settled do not reach the next turn.
	for _, line := range []string{turnLine("turn/started", "t9", "inProgress"), turnLine("turn/completed", "t9", "completed"), turnLine("turn/completed", "t1", "completed", savedFirst)} {
		if evs := h.run.feed(line); len(evs) != 0 {
			t.Fatalf("late line %s mapped to %+v", line, evs)
		}
	}
}

// A running turn is read again after its end, whose own summary is partial.
func TestCodexWorkerRecoveryRunning(t *testing.T) {
	running := codexThreadRead("session", "active", savedTurn("t1", "inProgress", savedPrompt, savedFirst))
	end := turnLine("turn/completed", "t1", "completed", savedSecond)
	for name, order := range map[string]func(*codexRecovery){
		"answer, then end": func(h *codexRecovery) {
			h.answer(running)
			h.held(1)
			h.out(end)
		},
		"end crosses the answer": func(h *codexRecovery) {
			h.out(end)
			h.held(1)
			h.answer(running)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCodexRecovery(t).lose()
			if _, turn := h.run.m.active(); turn != "t1" {
				t.Fatalf("an interrupt would reach turn %q, want t1", turn)
			}
			order(h)
			h.held(2)
			h.answer(codexThreadRead("session", "idle", savedT1))
			h.settled(savedReply)
			if n := countReplies(h.run.events); n != 2 {
				t.Fatalf("reply parts shown = %d, want each of 2 once", n)
			}
		})
	}
}

// The end of another turn is never the task's result.
func TestCodexWorkerRecoveryOtherTurn(t *testing.T) {
	compacted := savedTurn("t9", "completed", turnItem("c", "contextCompaction", ""))
	other := turnLine("turn/completed", "t9", "completed", turnItem("x", "agentMessage", "not the result"))
	for name, order := range map[string]func(*codexRecovery){
		"history shows it running": func(h *codexRecovery) {
			h.answer(codexThreadRead("session", "active", savedT1, savedTurn("t9", "inProgress")))
		},
		"it starts before the answer": func(h *codexRecovery) {
			h.out(turnLine("turn/started", "t9", "inProgress"))
			h.answer(codexThreadRead("session", "idle", savedT1))
		},
		"it ends before the answer": func(h *codexRecovery) {
			h.out(turnLine("turn/started", "t9", "inProgress"), other)
			h.held(1)
			h.answer(codexThreadRead("session", "active", savedT1, savedTurn("t9", "inProgress")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCodexRecovery(t).lose()
			order(h)
			if len(h.p.asked) == 1 {
				h.held(1)
				h.out(other)
			}
			h.held(2)
			h.answer(codexThreadRead("session", "idle", savedT1, compacted))
			h.settled(savedReply)
		})
	}
}

// Every unusable answer fails the turn once, with a fixed reason and without
// the partial reply. Its steers are neither delivered nor sent again.
func TestCodexWorkerRecoveryFailures(t *testing.T) {
	secret := turnItem("z", "agentMessage", codexRecoverySecret)
	partial := savedTurn("t1", "completed", savedPrompt, secret)
	partial["itemsView"] = "summary"
	for _, tc := range []struct{ name, thread, reason string }{
		{"no thread", `{"thread":null}`, codexReadMalformed},
		{"wrong shape", `{"thread":{"turns":"` + codexRecoverySecret + `"}}`, codexReadMalformed},
		{"unknown status", codexThreadRead("session", codexRecoverySecret, savedT1), codexReadMalformed},
		{"foreign thread", codexThreadRead(codexRecoverySecret, "idle", savedT1), codexReadContradictory},
		{"empty", codexThreadRead("session", "idle"), codexReadEmpty},
		{"turn missing", codexThreadRead("session", "idle", savedTurn("t2", "completed", secret)), codexReadMissing},
		{"turn repeated", codexThreadRead("session", "idle", savedT1, partial), codexReadContradictory},
		{"idle but in progress", codexThreadRead("session", "idle", savedTurn("t1", "inProgress", secret)), codexReadContradictory},
		{"unknown turn status", codexThreadRead("session", "idle", savedTurn("t1", codexRecoverySecret, secret)), codexReadContradictory},
		{"in progress before another turn", codexThreadRead("session", "active", savedTurn("t1", "inProgress"), savedTurn("t2", "completed", secret)), codexReadContradictory},
		{"summary only", codexThreadRead("session", "idle", partial), codexReadIncomplete},
		{"undecided steer", codexThreadRead("session", "idle", savedTurn("t1", "completed", secret)), "does not settle 1 pending steer(s)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCodexRecovery(t, pendingSteers(codexRecoverySecret+" steer")...)
			h.out(itemLine("t1", secret))
			h.lose()
			h.answer(tc.thread)
			h.failed(tc.reason, "1")
			if len(h.p.asked) != 1 {
				t.Fatalf("reads = %d, want 1", len(h.p.asked))
			}
		})
	}
	t.Run("request fails", func(t *testing.T) {
		h := newCodexRecovery(t, pendingSteers(codexRecoverySecret+" steer")...)
		h.out(itemLine("t1", secret))
		h.lose()
		h.p.errs <- errors.New(codexRecoverySecret + " from the server")
		fn, ok := wstestutil.WaitSignalOr(t, "the failed request", nil, h.c.reqs)
		if !ok {
			t.Fatal("the failed request did not reach the loop")
		}
		fn()
		h.failed(codexReadUnavailable, "1")
		// An answer after all does not settle anything.
		h.answer(codexThreadRead("session", "idle", savedT1))
		h.failed(codexReadUnavailable, "1")
	})
	t.Run("no identity", func(t *testing.T) {
		h := newCodexRecovery(t, pendingSteers("steer")...)
		h.c.rec.CodexWorkerTurn = nil
		h.mark(Event{ReplayGap: true})
		h.mark(Event{ReplayDone: true})
		h.failed(codexReadUnavailable, "1")
		if len(h.p.asked) != 0 {
			t.Fatal("a turn without an identity was read")
		}
	})
}

// A history that keeps showing an ended turn as running cannot hold the
// conversation forever.
func TestCodexWorkerRecoveryStaleAnswers(t *testing.T) {
	h := newCodexRecovery(t).lose()
	for i := 1; i < maxStaleCodexReads; i++ {
		h.answer(codexThreadRead("session", "active", savedT1))
		h.held(i + 1)
	}
	h.answer(codexThreadRead("session", "active", savedT1))
	h.failed(codexReadContradictory)
}

// A request that an earlier daemon wrote is not this recovery's answer.
func TestCodexWorkerRecoveryEarlierAnswer(t *testing.T) {
	h := newCodexRecovery(t)
	old := `{"id":"wsc/recover/e1/1","result":` + codexThreadRead("session", "idle", savedTurn("t1", "completed", turnItem("x", "agentMessage", "stale"))) + `}`
	h.out(old)
	h.lose()
	h.out(old)
	h.held(1)
	if len(h.run.events) != 0 {
		t.Fatalf("an earlier daemon's answer mapped to %+v", h.run.events)
	}
	h.answer(codexThreadRead("session", "idle", savedT1))
	h.settled(savedReply)
}

// The daemon's own cut is not the task's result, unlike a requested interrupt.
func TestCodexWorkerRecoveryInterrupted(t *testing.T) {
	interrupted := codexThreadRead("session", "idle", savedTurn("t1", "interrupted", savedPrompt, savedFirst))
	for _, asked := range []bool{false, true} {
		t.Run(fmt.Sprintf("asked=%v", asked), func(t *testing.T) {
			h := newCodexRecovery(t).lose()
			h.c.rec.PendingCompaction = &PendingCompaction{Stage: compactStageQueued, Resume: true}
			h.c.interruptAsked = asked
			h.answer(interrupted)
			if !asked {
				h.failed(codexReadCut)
				return
			}
			mails := h.mail.list()
			if len(mails) != 1 || !strings.HasPrefix(mails[0].env.Content, "turn "+TurnInterrupted) || h.c.rec.TurnOpen {
				t.Fatalf("mail=%+v open=%v, want one interrupted result", mails, h.c.rec.TurnOpen)
			}
		})
	}
}

// A process that ends before the history arrives leaves its steers uncertain.
func TestCodexWorkerRecoveryProcessEnds(t *testing.T) {
	for name, end := range map[string]func(*codexRecovery){
		"exit while waiting":    func(h *codexRecovery) { h.lose(); h.c.processExited() },
		"exit during replay":    func(h *codexRecovery) { h.c.processExited() },
		"stopped while waiting": func(h *codexRecovery) { h.lose(); h.c.stopProcess("") },
		"holder gone":           func(h *codexRecovery) { h.c.processGone() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newCodexRecovery(t, pendingSteers(codexRecoverySecret+" steer")...)
			h.c.reply = codexRecoverySecret
			end(h)
			h.failed(codexReadExited, "1")
			if h.p.prompt != "" {
				t.Fatalf("a new turn was sent: %q", h.p.prompt)
			}
		})
	}
}

// The trusted identity lets the replay map a turn whose start is gone, without
// hiding a start that is still there or repeating a reply already on disk.
func TestCodexWorkerRecoveryIdentitySeed(t *testing.T) {
	seeded := func() *codexRun {
		r := newCodexRun("session")
		r.m.worker = true
		r.m.seedWorkerTurn("t1")
		return r
	}
	starts := func(evs []Event) (n int) {
		for _, ev := range evs {
			if ev.TurnStart {
				n++
			}
		}
		return n
	}
	r := seeded()
	if _, turn := r.m.active(); turn != "" {
		t.Fatalf("running turn before the replay = %q", turn)
	}
	start := turnLine("turn/started", "t1", "inProgress")
	r.feed(start)
	r.feed(start)
	if n := starts(r.events); n != 1 {
		t.Fatalf("retained start emitted %d times, want 1", n)
	}

	r = seeded()
	r.m.persisted["codex/session/t1/r1"] = true
	evs := append(r.feed(itemLine("t1", savedFirst)), r.feed(itemLine("t1", savedSecond))...)
	if countReplies(evs) != 1 || evs[0].Live.Text != "second" {
		t.Fatalf("items after a lost start = %+v, want only the part not on disk", evs)
	}

	for name, line := range map[string]string{
		"ended":               turnLine("turn/completed", "t1", "completed"),
		"another one started": turnLine("turn/started", "t2", "inProgress") + "\n" + turnLine("turn/completed", "t2", "completed"),
	} {
		r := seeded()
		for _, l := range strings.Split(line, "\n") {
			r.feed(l)
		}
		r.m.replayState(Event{ReplayDone: true})
		if _, turn := r.m.active(); turn != "" {
			t.Errorf("%s: running turn = %q, want none", name, turn)
		}
	}
}

// The real process names its request before writing it, and reports a refusal.
func TestCodexWorkerRecoveryRequest(t *testing.T) {
	for _, refusal := range []string{"", "no such thread"} {
		p := newCodexProbeProcess(t, func(req codexWire) (string, string) {
			if req.Method != "thread/read" || jsonAt(req.Params, "threadId") != "session" || jsonAt(req.Params, "includeTurns") != true {
				t.Errorf("request = %s %s", req.Method, req.Params)
			}
			return codexThreadRead("session", "idle", savedT1), refusal
		})
		p.worker, p.m.worker = true, true
		id, ask := p.readTurn("t1")
		if err := ask(); (err != nil) != (refusal != "") {
			t.Fatalf("refusal %q: err = %v", refusal, err)
		}
		if refusal != "" {
			if len(p.events) != 0 {
				t.Fatal("a refused read reached the stream")
			}
			continue
		}
		var evs []Event
		for len(p.events) > 0 {
			evs = append(evs, <-p.events)
		}
		reads := slices.DeleteFunc(slices.Clone(evs), func(ev Event) bool { return ev.codexRead == nil })
		if len(reads) != 2 || reads[0].TurnEnd || !reads[1].TurnEnd || reads[0].codexRead != reads[1].codexRead || reads[0].codexRead.id != id || countReplies(evs) != 2 {
			t.Fatalf("mapped answer = %+v", evs)
		}
	}
}

// A worker with no open turn keeps the plain probe, for its own request only.
func TestCodexWorkerRecoveryNoOpenTurn(t *testing.T) {
	p := newCodexProbeProcess(t, func(codexWire) (string, string) { return codexThreadRead("session", "idle"), "" })
	p.worker, p.m.worker = true, true
	p.feed([]byte(`{"id":"wsc/recover/e1/1","result":`+codexThreadRead("session", "idle")+`}`), 0, false)
	if len(p.events) != 0 {
		t.Fatal("an earlier daemon's probe ended a turn")
	}
	if running, err := p.TurnRunning(); running || err != nil {
		t.Fatalf("TurnRunning = %v, %v", running, err)
	}
	ends := 0
	for len(p.events) > 0 {
		if ev := <-p.events; ev.TurnEnd {
			ends++
		} else if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
			t.Fatalf("unexpected reply: %+v", ev)
		}
	}
	if ends != 1 {
		t.Fatalf("turn ends = %d, want 1", ends)
	}
}
