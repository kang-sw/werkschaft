package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var codexTransports = []string{"dedicated", "multiplexed"}

// codexRejoin is a real runner with one held Codex worker, on either transport.
// The worker's first turn is settled, so a repeated old result would show.
// The test itself answers each thread/read, so that nothing in a recovery
// depends on timing. A real app-server sends the same lines on its own.
type codexRejoin struct {
	*leadHarness
	got        *reports
	next       func() // starts the next daemon
	id, holder string
	thread     string
	read       int         // thread/read requests seen so far
	mute       atomic.Bool // leave the next turn/steer requests unanswered
}

func newCodexRejoin(t *testing.T, transport string) *codexRejoin {
	t.Helper()
	w := &codexRejoin{}
	switch transport {
	case "dedicated":
		w.leadHarness, w.got = newWorkerRecoveryHarness(t, BackendCodex, true)
		w.script()
		w.startAt(replayTestEndpoint)
		w.next = func() { rejoinReplayDaemon(t, w.leadHarness) }
		w.id, w.holder = spawnHeldRecoveryWorker(t, w.leadHarness, BackendCodex, "workdir-write")
	case "multiplexed":
		f := newCodexShardHarness(t)
		w.leadHarness, w.got = f.leadHarness, f.mailLog
		w.script()
		w.next = f.startRunner
		rec := f.startWorker()
		w.id, w.holder = rec.ReplyID, rec.HolderID
		if _, ok := f.host.shardKeyFor(w.holder); !ok {
			t.Fatal("the worker does not run on a shard")
		}
	}
	w.waitPrompts(1)
	w.thread = w.record(w.id).SessionID
	w.holders.out(w.holder, w.turnEnd("turn-1", "full", turnItem("r0", "agentMessage", "first result")))
	w.waitResults("first result")
	waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
	return w
}

// newOpenCodexRejoin is newCodexRejoin with turn-2 open and its identity stored.
func newOpenCodexRejoin(t *testing.T, transport string) *codexRejoin {
	t.Helper()
	w := newCodexRejoin(t, transport)
	w.send(w.id, "second task")
	w.waitPrompts(2)
	assertStoredCodexTurn(t, w.leadHarness, w.id, w.holder, "turn-2")
	return w
}

// script gives every turn its own id and leaves every thread/read to the test.
func (w *codexRejoin) script() {
	var starts atomic.Int32
	w.holders.set(func() {
		base := w.holders.acp
		w.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			switch method {
			case "turn/start":
				turn := map[string]any{"id": fmt.Sprintf("turn-%d", starts.Add(1)), "status": "inProgress"}
				w.holders.out(holder, codexSyntheticNotification("turn/started", map[string]any{"threadId": jsonAt(params, "threadId"), "turn": turn}))
				return jsonLine(map[string]any{"turn": turn}), "", true
			case "turn/steer":
				return `{"turnId":"turn-2"}`, "", !w.mute.Load()
			case "thread/read":
				return "", "", false
			}
			return base(holder, method, params)
		}
	})
}

func (w *codexRejoin) line(method, turn string, item map[string]any) string {
	return codexSyntheticNotification(method, map[string]any{"threadId": w.thread, "turnId": turn, "item": item})
}

func (w *codexRejoin) turnEnd(turn, view string, items ...map[string]any) string {
	return codexSyntheticNotification("turn/completed", map[string]any{"threadId": w.thread,
		"turn": map[string]any{"id": turn, "status": "completed", "itemsView": view, "items": items}})
}

// stop ends the daemon. Its holder and the Codex process run on.
func (w *codexRejoin) stop() {
	w.runner.Close()
	w.holders.restart()
}

// lose makes the next daemon miss every record so far. It returns the sequence
// of the first one that is left.
func (w *codexRejoin) lose(mode string) uint64 {
	w.holders.out(w.holder, codexSyntheticNotification("synthetic/keepalive", map[string]any{"threadId": w.thread}))
	next := uint64(w.holders.records(w.holder))
	loseReplayBefore(w.leadHarness, w.holder, mode, next)
	return next
}

// runningTurn is the id of the last turn the worker's process started.
func (w *codexRejoin) runningTurn() string {
	w.t.Helper()
	var id string
	c := w.runner.conv(w.id)
	c.doT(w.t, func(failf func(string, ...any)) {
		// The record on disk names the turn only at the next cursor write.
		rec := c.record()
		if id = rec.codexWorkerTurnID(); id == "" {
			failf("no running turn")
		}
	})
	return id
}

// waitRead returns the id of the next thread/read, which stays unanswered.
func (w *codexRejoin) waitRead() string {
	w.t.Helper()
	w.read++
	var id string
	wstestutil.Wait(w.t, "a thread/read", func() (bool, string) {
		ids := codexCallIDs(w.leadHarness, w.holder, "thread/read")
		if len(ids) >= w.read {
			id = ids[w.read-1]
		}
		return id != "", fmt.Sprintf("reads=%d want=%d mail=%+v log=%s", len(ids), w.read, w.got.list(), w.log.String())
	})
	return id
}

func (w *codexRejoin) answer(id, result string) {
	w.holders.out(w.holder, jsonLine(map[string]any{"id": id, "result": json.RawMessage(result)}))
}

// saved is the history of the thread: turn-1 and then these turns.
func (w *codexRejoin) saved(status string, turns ...map[string]any) string {
	first := savedTurn("turn-1", "completed", turnItem("p0", "userMessage", "work"), turnItem("r0", "agentMessage", "first result"))
	return codexThreadRead(w.thread, status, append([]map[string]any{first}, turns...)...)
}

// prompts are the turn/start inputs of the worker's process, oldest first.
func (w *codexRejoin) prompts() []string { return w.written("turn/start") }

func (w *codexRejoin) written(method string) []string {
	var texts []string
	for _, params := range w.holders.acpInputs(w.holder, method) {
		var p struct{ Input []struct{ Text string } }
		_ = json.Unmarshal(params, &p)
		for _, in := range p.Input {
			texts = append(texts, in.Text)
		}
	}
	return texts
}

// waitPrompts waits until the worker's process has started its nth turn. The
// fake lists a prompt before it writes that turn's start, and an end written
// in between would belong to no turn.
func (w *codexRejoin) waitPrompts(n int) {
	w.t.Helper()
	wstestutil.Wait(w.t, fmt.Sprintf("prompt %d", n), func() (bool, string) {
		got, started := w.prompts(), 0
		w.holders.set(func() {
			for _, ev := range w.holders.holders[w.holder].ring {
				if strings.Contains(string(ev.Data), `"turn/started"`) {
					started++
				}
			}
		})
		return len(got) >= n && started >= n, fmt.Sprintf("prompts=%q mail=%+v log=%s", got, w.got.list(), w.log.String())
	})
	w.checkPrompts(n)
}

func (w *codexRejoin) checkPrompts(n int) {
	w.t.Helper()
	waitHolderSeqApplied(w.t, w.leadHarness, w.id, w.holder)
	w.quiesce(w.id)
	if got := w.prompts(); len(got) != n {
		w.t.Fatalf("prompts = %q, want %d", got, n)
	}
}

// waitResults: the parent has exactly these results of the worker.
func (w *codexRejoin) waitResults(want ...string) {
	w.t.Helper()
	wstestutil.Wait(w.t, "the worker's result", func() (bool, string) {
		return len(w.got.list()) >= len(want), fmt.Sprintf("mail=%+v log=%s", w.got.list(), w.log.String())
	})
	w.checkResults(want...)
}

func (w *codexRejoin) checkResults(want ...string) {
	w.t.Helper()
	w.quiesce(w.id)
	var got []string
	for _, m := range w.got.list() {
		if m.recipient != leadParent.ReplyID {
			w.t.Fatalf("mail to %s: %+v", m.recipient, m.env)
		}
		got = append(got, m.env.Content)
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("results = %q, want %q", got, want)
	}
}

// held: the open turn still waits for its history, with nothing reported and
// nothing written to Codex.
func (w *codexRejoin) held() {
	w.t.Helper()
	waitHolderSeqApplied(w.t, w.leadHarness, w.id, w.holder)
	w.checkPrompts(2)
	w.checkResults("first result")
	c := w.runner.conv(w.id)
	c.doT(w.t, func(failf func(string, ...any)) {
		if !c.wrapHold || !c.turn || !c.rec.TurnOpen {
			failf("the open turn is not held: wrapHold=%v turn=%v open=%v", c.wrapHold, c.turn, c.rec.TurnOpen)
		}
	})
}

// story is the conversation log from the second prompt on.
func (w *codexRejoin) story() []string {
	w.t.Helper()
	var out []string
	users := 0
	for _, entry := range w.ring(w.id) {
		switch entry.Kind {
		case wslive.RingUser:
			users++
			out = append(out, "user:"+entry.Text)
		case wslive.RingReply:
			out = append(out, "reply:"+entry.Text)
		case wslive.RingTurn:
			out = append(out, "turn")
		}
		if users < 2 {
			out = nil
		}
	}
	return out
}

// settledInput: every accepted input is covered, and nothing waits to be sent.
func (w *codexRejoin) settledInput() {
	w.t.Helper()
	w.quiesce(w.id)
	rec := w.record(w.id)
	if rec.TurnOpen || rec.Drained != rec.Sends || rec.LastTurn == nil || rec.LastTurn.Mark != rec.Sends ||
		len(rec.Steered)+len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 {
		w.t.Fatalf("settled record still holds input: %+v", rec)
	}
	if left, err := wsinbox.ClaimNames(wsinbox.Dir(wsdashboard.SessionDir(w.dir, w.id))); err != nil || len(left) != 0 {
		w.t.Fatalf("inbox claims = %v, %v", left, err)
	}
}

// reloadRepeatsNothing starts one more daemon over everything the holder still
// has. Settled turns are not read, reported or logged again.
func (w *codexRejoin) reloadRepeatsNothing() {
	w.t.Helper()
	waitHolderSeqApplied(w.t, w.leadHarness, w.id, w.holder)
	w.quiesce(w.id)
	prompts, steers, story := w.prompts(), w.written("turn/steer"), w.story()
	mails, spawns := len(w.got.list()), w.holders.opCount("spawn ")
	reads := len(codexCallIDs(w.leadHarness, w.holder, "thread/read"))
	w.stop()
	w.next()
	waitRejoinedReplayFinished(w.t, w.leadHarness, w.id, "the next daemon's replay")
	w.quiesce(w.id)
	if w.holders.records(w.holder) == 0 { // the finished worker's process was put to sleep
		prompts, steers, reads = nil, nil, 0
	}
	if got := w.prompts(); !slices.Equal(got, prompts) {
		w.t.Fatalf("prompts after another reload = %q, want %q", got, prompts)
	}
	if got := w.written("turn/steer"); !slices.Equal(got, steers) {
		w.t.Fatalf("steers after another reload = %q, want %q", got, steers)
	}
	if got := w.story(); !slices.Equal(got, story) {
		w.t.Fatalf("conversation after another reload = %q, want %q", got, story)
	}
	if got := w.got.list(); len(got) != mails {
		w.t.Fatalf("mail after another reload = %+v, want %d", got, mails)
	}
	if got := len(codexCallIDs(w.leadHarness, w.holder, "thread/read")); got != reads {
		w.t.Fatalf("thread/read after another reload = %d, want %d", got, reads)
	}
	if n := w.holders.opCount("spawn "); n != spawns {
		w.t.Fatalf("another reload started a process: %v", w.holders.opList())
	}
}

// The worker counterpart of the lead's wrap-hold recovery: the open turn is
// settled once with its whole reply, whether it ended while no daemon ran or
// still runs, and only then is waiting input sent.
func TestCodexWorkerRejoin(t *testing.T) {
	prompt := turnItem("p", "userMessage", "second task")
	one, two := turnItem("r1", "agentMessage", "one"), turnItem("r2", "agentMessage", "two")
	for _, transport := range codexTransports {
		for _, mode := range replayLossModes {
			for _, ends := range []string{"while down", "while down, later turn", "live summary", "live notLoaded"} {
				t.Run(transport+"/"+mode+"/"+ends, func(t *testing.T) {
					w := newOpenCodexRejoin(t, transport)
					w.holders.out(w.holder, w.line("item/completed", "turn-2", one))
					waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
					w.stop()
					live := strings.HasPrefix(ends, "live")
					if !live {
						w.holders.out(w.holder, w.line("item/completed", "turn-2", two), w.turnEnd("turn-2", "summary", two))
					}
					w.lose(mode)
					w.next()

					read := w.waitRead()
					w.send(w.id, "third task")
					w.held()
					if n := w.state(w.id).Held; n != 1 {
						t.Fatalf("held inputs = %d, want 1", n)
					}
					if live {
						w.answer(read, w.saved("active", savedTurn("turn-2", "inProgress", prompt, one)))
						w.held()
						end := w.turnEnd("turn-2", "summary", two)
						if ends == "live notLoaded" {
							end = w.turnEnd("turn-2", "notLoaded")
						}
						w.holders.out(w.holder, w.line("item/completed", "turn-2", two), end)
						read = w.waitRead()
						w.held()
					}
					turns := []map[string]any{savedTurn("turn-2", "completed", prompt, one, two)}
					if ends == "while down, later turn" {
						// A compaction of Codex's own ran after the worker's turn.
						turns = append(turns, savedTurn("compact-1", "completed", turnItem("rc", "agentMessage", "unrelated")))
					}
					w.answer(read, w.saved("idle", turns...))

					w.waitPrompts(3)
					w.checkResults("first result", "one\n\ntwo")
					prompts := w.prompts()
					// The restarted daemon's notice reaches the worker with its first
					// accepted input; the conversation keeps the user's text alone.
					shown, told := strings.CutSuffix(prompts[2], "\n\n"+ambientBlock(restartApprovalDenial))
					if !told || !strings.Contains(shown, "third task") {
						t.Fatalf("third prompt = %q", prompts[2])
					}
					want := []string{"user:" + prompts[1], "reply:one", "reply:two", "turn", "user:" + shown}
					if got := w.story(); !slices.Equal(got, want) {
						t.Fatalf("conversation = %q, want %q", got, want)
					}
					w.holders.out(w.holder, w.turnEnd("turn-3", "full", turnItem("r3", "agentMessage", "third result")))
					w.waitResults("first result", "one\n\ntwo", "third result")
					w.settledInput()
					w.reloadRepeatsNothing()
				})
			}
		}
	}
}

// A genuine steer promotes an internal advisory after its turn/started. Even
// when that start leaves replay, the promoted identity recovers the full reply
// and the history acknowledges the steer without sending it again.
func TestCodexWorkerRejoinPromotedTurn(t *testing.T) {
	for _, transport := range codexTransports {
		for _, mode := range replayLossModes {
			t.Run(transport+"/"+mode, func(t *testing.T) {
				w := newCodexRejoin(t, transport)
				c := w.runner.conv(w.id)
				// The daemon's own advisory, as sendCompactionNudge sends it.
				c.doT(t, func(failf func(string, ...any)) {
					if err := c.sendStandalonePrompt(false, func() error { return c.proc.Send("advisory") }); err != nil {
						failf("advisory prompt: %v", err)
						return
					}
					c.compactInternalTurn = true
					c.beginTurn(false)
				})
				w.waitPrompts(2)
				start := ringSeq(t, w.leadHarness, w.holder, "turn/started")
				text := w.steer(rejoinSteer{body: "promote"})
				rec := w.record(w.id)
				if !rec.TurnOpen || rec.TurnStartSeq < start || rec.TurnStartHolderID != w.holder ||
					rec.TurnPromptSeq != 0 || rec.codexWorkerTurnID() != "turn-2" {
					t.Fatalf("promoted turn: start=%d record=%+v", start, rec)
				}

				one := turnItem("r1", "agentMessage", "one")
				two := turnItem("r2", "agentMessage", "two")
				w.holders.out(w.holder, w.line("item/completed", "turn-2", one))
				waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
				w.stop()
				steer := steerItem(1, text)
				w.holders.out(w.holder, w.line("item/started", "turn-2", steer),
					w.line("item/completed", "turn-2", two), w.turnEnd("turn-2", "summary", two))
				next := w.lose(mode)
				if next <= start || next <= rec.TurnStartSeq+1 {
					t.Fatalf("loss starts at %d, want past start=%d and promoted boundary=%d", next, start, rec.TurnStartSeq)
				}
				// Prove replay cannot deliver the start, before the new daemon attaches.
				w.holders.set(func() {
					h := w.holders.holders[w.holder]
					if mode == "trim" {
						if uint64(h.first) < start {
							t.Fatalf("trim retained start=%d: first=%d", start, h.first)
						}
					} else if h.lostFrom > start || h.lostTo <= start {
						t.Fatalf("gap [%d,%d) retained start=%d", h.lostFrom, h.lostTo, start)
					}
				})
				w.next()
				read := w.waitRead()
				w.held()
				prompt := turnItem("p", "userMessage", w.prompts()[1])
				prompt["clientId"], steer["clientId"] = nil, nil
				w.answer(read, w.saved("idle", savedTurn("turn-2", "completed", prompt, steer, one, two)))
				w.waitResults("first result", "one\n\ntwo")
				w.checkPrompts(2)
				if got := w.written("turn/steer"); !slices.Equal(got, []string{text}) {
					t.Fatalf("steers = %q, want the original steer once", got)
				}
				var replies []string
				for _, entry := range w.ring(w.id) {
					if entry.Kind == wslive.RingReply {
						replies = append(replies, entry.Text)
					}
				}
				if !slices.Equal(replies, []string{"first result", "one", "two"}) {
					t.Fatalf("conversation replies = %q", replies)
				}
				w.settledInput()
				w.reloadRepeatsNothing()
			})
		}
	}
}
