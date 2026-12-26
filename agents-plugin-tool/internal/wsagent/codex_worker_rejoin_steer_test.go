package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// rejoinSteer is one steer written to the open turn before the daemon ends.
type rejoinSteer struct {
	body   string
	notice bool   // through the inbox, whose claim must be retired
	answer string // "" applied, or lost while down: "accepted", "refused", "never"
}

// steer writes s and waits until its journal entry is on disk. It returns the
// text that Codex received.
func (w *codexRejoin) steer(s rejoinSteer) string {
	w.t.Helper()
	before := w.record(w.id)
	w.mute.Store(s.answer != "")
	if s.notice {
		if _, err := w.runner.Deliver(w.id, Delivery{Text: s.body, SystemNotice: true}); err != nil {
			w.t.Fatal(err)
		}
	} else {
		wstestutil.Wait(w.t, "the worker mailbox watch", func() (bool, string) { return w.mail.watched(before.WSKey), "unwatched" })
		w.mail.deliverFrom(before.WSKey, leadParent.ReplyID, s.body)
	}
	answers := before.SteerAnswers
	if s.answer == "" {
		answers++
	}
	wstestutil.Wait(w.t, "the steer journaled and answered", func() (bool, string) {
		rec := w.record(w.id)
		return len(rec.Steered) == len(before.Steered)+1 && rec.SteerSeq == before.SteerSeq+1 && rec.SteerAnswers == answers &&
			len(w.written("turn/steer")) == rec.SteerSeq, fmt.Sprintf("record=%+v", rec)
	})
	waitHolderSeqApplied(w.t, w.leadHarness, w.id, w.holder)
	w.quiesce(w.id)
	steered := w.record(w.id).Steered
	last := steered[len(steered)-1]
	if sent := w.written("turn/steer"); sent[len(sent)-1] != last.Text || !strings.Contains(last.Text, s.body) || (len(last.InboxClaims) == 1) != s.notice {
		w.t.Fatalf("steer written as %q, journaled as %+v", sent[len(sent)-1], last)
	}
	return last.Text
}

// steerItem is the saved user message of the nth steer shown.
func steerItem(n int, text string) map[string]any {
	return turnItem(fmt.Sprintf("u%d", n), "userMessage", text)
}

// The saved history decides every steer whose answer or message was lost. A
// taken one is only acknowledged. An untaken one reaches the worker exactly
// once more, as the next turn of the same task, and only that turn's result is
// final.
func TestCodexWorkerRejoinSteer(t *testing.T) {
	prompt, reply := turnItem("p", "userMessage", "second task"), turnItem("r", "agentMessage", "answer")
	for _, tc := range []struct {
		name    string
		steers  []rejoinSteer
		applied int      // steers whose message the first daemon applied
		echoed  int      // steers whose message reached the stream at all
		live    bool     // the turn still runs at the rejoin
		waiting string   // mail that arrives while the turn is held
		shown   []int    // the steers in the saved turn, after its prompt
		again   []string // what the next turn carries
	}{
		{name: "taken", steers: []rejoinSteer{{body: "alpha"}}, echoed: 1, shown: []int{0}},
		{name: "taken, answer lost too", steers: []rejoinSteer{{body: "alpha", answer: "accepted"}}, echoed: 1, shown: []int{0}},
		{name: "taken from the inbox", steers: []rejoinSteer{{body: "alpha", notice: true}}, echoed: 1, shown: []int{0}},
		{name: "taken during the live tail", steers: []rejoinSteer{{body: "alpha"}}, echoed: 1, live: true, shown: []int{0}},
		{name: "taken during the live tail, never shown", steers: []rejoinSteer{{body: "alpha"}}, live: true, shown: []int{0}},
		{name: "taken after the same text", steers: []rejoinSteer{{body: "same"}, {body: "same"}}, applied: 1, echoed: 2,
			shown: []int{0, 1}},
		{name: "untaken after the same text", steers: []rejoinSteer{{body: "same"}, {body: "same"}}, applied: 1, echoed: 1,
			shown: []int{0}, again: []string{"same"}},
		{name: "one of an identical pair taken", steers: []rejoinSteer{{body: "same"}, {body: "same", answer: "accepted"}}, echoed: 1,
			shown: []int{0}, again: []string{"same"}},
		{name: "accepted but untaken", steers: []rejoinSteer{{body: "alpha"}}, again: []string{"alpha"}},
		{name: "refused", steers: []rejoinSteer{{body: "alpha", answer: "refused"}}, again: []string{"alpha"}},
		{name: "never answered", steers: []rejoinSteer{{body: "alpha", answer: "never"}}, again: []string{"alpha"}},
		{name: "untaken from the inbox", steers: []rejoinSteer{{body: "alpha", notice: true}}, again: []string{"alpha"}},
		{name: "untaken during the live tail", steers: []rejoinSteer{{body: "alpha"}}, live: true, again: []string{"alpha"}},
		{name: "taken, with mail waiting", steers: []rejoinSteer{{body: "alpha"}}, echoed: 1, waiting: "beta",
			shown: []int{0}, again: []string{"beta"}},
		{name: "mixed, with mail waiting", steers: []rejoinSteer{{body: "alpha"}, {body: "gamma", notice: true, answer: "refused"}}, echoed: 1, waiting: "beta",
			shown: []int{0}, again: []string{"gamma", "beta"}},
	} {
		for _, transport := range codexTransports {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				w := newOpenCodexRejoin(t, transport)
				texts := make([]string, len(tc.steers))
				show := func(n int) {
					w.holders.out(w.holder, w.line("item/started", "turn-2", steerItem(n+1, texts[n])))
				}
				w.holders.out(w.holder, w.line("item/started", "turn-2", prompt))
				for n, s := range tc.steers {
					texts[n] = w.steer(s)
					if n < tc.applied {
						show(n)
						wstestutil.Wait(t, "the applied steer", func() (bool, string) {
							left := len(w.record(w.id).Steered)
							return left == 0, fmt.Sprintf("pending=%d", left)
						})
					}
				}
				waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
				w.quiesce(w.id)
				w.stop()
				ids := codexCallIDs(w.leadHarness, w.holder, "turn/steer")
				for n, s := range tc.steers {
					switch s.answer {
					case "accepted":
						w.answer(ids[n], `{"turnId":"turn-2"}`)
					case "refused":
						w.holders.out(w.holder, jsonLine(map[string]any{"id": ids[n], "error": map[string]any{"message": "no active turn"}}))
					}
				}
				tail := func() {
					for n := tc.applied; n < tc.echoed; n++ {
						show(n)
					}
					w.holders.out(w.holder, w.line("item/completed", "turn-2", reply), w.turnEnd("turn-2", "summary", reply))
				}
				if !tc.live {
					tail()
				}
				w.lose("trim")
				w.next()

				read := w.waitRead()
				if tc.live {
					w.answer(read, w.saved("active", savedTurn("turn-2", "inProgress", prompt)))
					w.held()
					tail()
					read = w.waitRead()
				}
				if tc.waiting != "" {
					w.mail.deliverFrom(w.record(w.id).WSKey, leadParent.ReplyID, tc.waiting)
				}
				w.held()
				if n := len(w.written("turn/steer")); n != len(tc.steers) {
					t.Fatalf("steers while held = %d, want %d", n, len(tc.steers))
				}
				items := []map[string]any{prompt}
				for _, n := range tc.shown {
					items = append(items, steerItem(n+1, texts[n]))
				}
				w.answer(read, w.saved("idle", savedTurn("turn-2", "completed", append(items, reply)...)))

				if len(tc.again) == 0 {
					w.waitResults("first result", "answer")
					w.checkPrompts(2)
				} else {
					w.waitPrompts(3)
					sent := w.prompts()[2]
					rest := sent
					for _, body := range tc.again {
						if strings.Count(sent, body) != strings.Count(strings.Join(tc.again, "\n"), body) {
							t.Fatalf("next prompt = %q, want %q once", sent, body)
						}
						_, after, ok := strings.Cut(rest, body)
						if !ok {
							t.Fatalf("next prompt = %q, want %q in order", sent, tc.again)
						}
						rest = after
					}
					for _, s := range tc.steers {
						if !slices.Contains(tc.again, s.body) && strings.Contains(sent, s.body) {
							t.Fatalf("next prompt = %q repeats the taken %q", sent, s.body)
						}
					}
					// The turn that did not take the input is not the task's end.
					w.checkResults("first result")
					w.holders.out(w.holder, w.turnEnd("turn-3", "full", turnItem("r3", "agentMessage", "last")))
					w.waitResults("first result", "last")
				}
				if n := len(w.written("turn/steer")); n != len(tc.steers) {
					t.Fatalf("steers written = %d, want %d", n, len(tc.steers))
				}
				w.settledInput()
				w.reloadRepeatsNothing()
			})
		}
	}
}

// A masked message in the history cannot be matched to its steer. That steer
// fails with the turn, by its sequence and without its text, and is never sent
// again. What the history does decide keeps its ordinary fate.
func TestCodexWorkerRejoinSteerUncertain(t *testing.T) {
	const secret = "PRIVATE-TOKEN"
	for _, transport := range codexTransports {
		t.Run(transport, func(t *testing.T) {
			w := newOpenCodexRejoin(t, transport)
			prompt := turnItem("p", "userMessage", "second task")
			w.holders.out(w.holder, w.line("item/started", "turn-2", prompt))
			uncertain := w.steer(rejoinSteer{body: "check with " + secret + " now", notice: true})
			taken := w.steer(rejoinSteer{body: "alpha"})
			w.steer(rejoinSteer{body: "gamma"})
			w.stop()
			turnStart := w.record(w.id).TurnStartSeq
			lost := w.lose("trim")
			w.next()
			read := w.waitRead()
			w.mail.deliverFrom(w.record(w.id).WSKey, leadParent.ReplyID, "beta")
			w.held()
			old := w.holder
			w.answer(read, w.saved("idle", savedTurn("turn-2", "completed", prompt,
				steerItem(1, strings.Replace(uncertain, secret, codexMask, 1)), steerItem(2, taken), turnItem("r", "agentMessage", "partial answer"))))

			// The failed process is replaced for the input that is safe to send.
			wstestutil.Wait(t, "the next process", func() (bool, string) {
				holder := w.record(w.id).HolderID
				return holder != "" && holder != old, fmt.Sprintf("holder=%q log=%s", holder, w.log.String())
			})
			w.holder, w.read = w.leadHarness.holder(w.id), 0
			w.waitPrompts(1)
			sent := w.prompts()[0]
			if strings.Count(sent, "gamma") != 1 || strings.Count(sent, "beta") != 1 || strings.Contains(sent, secret) || strings.Contains(sent, "alpha") {
				t.Fatalf("input after the failure = %q, want gamma and beta once", sent)
			}
			if steers := w.written("turn/steer"); len(steers) != 0 {
				t.Fatalf("steers after the failure = %q", steers)
			}
			mails := w.got.list()
			if len(mails) != 2 || mails[1].recipient != leadParent.ReplyID || !strings.HasPrefix(mails[1].env.Content, "turn "+TurnFailed) {
				t.Fatalf("mail = %+v, want the failed turn", mails)
			}
			line := recoveryFailureLog(t, w.leadHarness)
			assertUnconfirmedSteer(t, line.reason, w.id, 1)
			assertUnconfirmedSteer(t, mails[1].env.Content, w.id, 1)
			assertReplayRecoveryFailure(t, w.leadHarness, BackendCodex, w.id, old, "trim", lost, turnStart, line.reason)
			for _, text := range []string{secret, "alpha", "partial answer"} {
				if strings.Contains(mails[1].env.Content, text) || strings.Contains(w.log.String(), text) {
					t.Fatalf("the failure shows %q: mail=%q log=%s", text, mails[1].env.Content, w.log.String())
				}
			}
			started := w.runningTurn()
			w.holders.out(w.holder, w.turnEnd(started, "full", turnItem("r3", "agentMessage", "last")))
			w.waitResults("first result", mails[1].env.Content, "last")
			w.settledInput()
			w.reloadRepeatsNothing()
		})
	}
}
