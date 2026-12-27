package wsagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (f *boardRunnerFixture) checkForward(t *testing.T, report string, more ...wsinbox.Record) {
	t.Helper()
	p := f.backend.waitProc(t, 1)
	body := p.nextSent(t)
	f.c.do(func() {})
	original := f.spy.request.Input
	forwarded := original
	forwarded.Entry.Parts = append(slices.Clone(original.Entry.Parts), "[sidecar-pre "+original.ID()+" "+report+"]")
	want := append([]wsinbox.Record{forwarded}, more...)
	drained, err := wsinbox.Drained(f.c.inbox)
	if err != nil || !reflect.DeepEqual(drained, want) {
		t.Fatalf("drained %+v, want %+v, error %v", drained, want, err)
	}
	var ids []string
	for _, rec := range want {
		if strings.Count(body, rec.Entry.Text()) != 1 {
			t.Fatalf("missing or repeated %s in %q", rec.ID(), body)
		}
		ids = append(ids, rec.ID())
	}
	boardSteerSnapshot(t, f.c, ids...)
	if strings.Count(body, original.Entry.Parts[0]) != 1 || strings.Count(body, report) != 1 || strings.Contains(body, "<ws-router>") || strings.Contains(body, "unverified model prose") {
		t.Fatalf("incorrect decision forwarding: %q", body)
	}
	if n, err := wsinbox.RecoverRouterForwards(f.c.inbox); err != nil || n != 0 {
		t.Fatalf("duplicate recovery: %d %v", n, err)
	}
	if ok, err := wsinbox.PublishRouterForward(f.c.inbox, original.ID()); err != nil || ok {
		t.Fatalf("duplicate publication: %t %v", ok, err)
	}
	if f.backend.startCount() != 2 || f.backend.start(1).Lead == nil || f.spy.attempts != 1 || len(f.reports.list()) != 0 {
		t.Fatal("executor replay or ordinary mail")
	}
}

func TestRouterBoardPre(t *testing.T) {
	for _, tc := range []struct{ name, status, report string }{
		{"success", TurnDone, "committed e17 e18"},
		{"partial", TurnFailed, "partial e17"},
		{"error", TurnFailed, "failed without commits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardRunner(t)
			f.spy.report = tc.report
			b, route := f.admit(t, boardPre, boardDecisionInput())
			original := f.spy.request.Input
			if f.spy.request.ReadOnly || len(original.Entry.Chips) != 2 || len(original.Entry.Mentions) != 1 || len(original.Entry.CloseRequests) != 1 || len(original.Entry.Topics) != 1 {
				t.Fatal("missing structured input")
			}
			for _, chip := range original.Entry.Chips {
				if chip.SentAt != 1761200000123 {
					t.Fatalf("chip stamp %d", chip.SentAt)
				}
			}
			checkBoardJournal(t, f.c.inbox, original)
			if block, _ := f.c.passive.render(b.gen); block != "" {
				t.Fatalf("passive T1 duplicated decision: %s", block)
			}
			w := f.launch(t, route)
			if tc.name != "error" {
				if err := f.spy.request.Checkpoint("partial e17"); err != nil {
					t.Fatal(err)
				}
			}
			f.quiet(t)
			var newer []wsinbox.Record
			if tc.name == "partial" {
				// A second answer arrives while the executor is writing. Its wake
				// stays queued until the original has been published.
				m, err := wsinbox.StageMessage(wsinbox.Entry{User: true, Chips: []wsinbox.Chip{{ID: "99", Answer: "b"}}}, time.Now(), true)
				if err != nil {
					t.Fatal(err)
				}
				id, routed, err := f.commit(nil, m, true)
				if err != nil || routed {
					t.Fatalf("newer answer %q %v %v", id, routed, err)
				}
				newer = append(newer, wsinbox.Record{Name: id + ".json", Entry: m.Entry()})
				if !f.c.do(func() { f.c.kick() }) || f.backend.startCount() != 1 {
					t.Fatal("Lead started before partial settlement")
				}
			}
			if tc.status == TurnDone {
				w.p.reply("unverified model prose")
			} else {
				w.p.events <- Event{TurnEnd: true, ModelFailure: "executor refused"}
			}
			card := f.settled(t, b, tc.status)
			if card.Answer != tc.report {
				t.Fatalf("unverified T2: %+v", card)
			}
			f.checkForward(t, tc.report, newer...)
			checkBoardJournal(t, f.c.inbox, newer...)
			if err := f.spy.request.Checkpoint("late e99"); !errors.Is(err, wsinbox.ErrGone) {
				t.Fatalf("late checkpoint: %v", err)
			}
			// A late interruption for the same request must not replace the accepted
			// result or make the original eligible for another turn.
			before := f.runner.RouterHistory(f.c.id)
			f.spy.report = "late e99"
			b.settle(TurnResult{Status: TurnInterrupted})
			if !reflect.DeepEqual(before, f.runner.RouterHistory(f.c.id)) {
				t.Fatal("late settlement replaced T2")
			}
			p := f.backend.proc(1)
			if _, err := f.runner.Send(f.c.id, "next instruction"); err != nil {
				t.Fatal(err)
			}
			p.reply("recorded")
			body := p.nextSent(t)
			if !strings.Contains(body, "next instruction") || strings.Contains(body, card.ID) || strings.Contains(body, "42=a") || strings.Contains(body, original.Entry.Parts[0]) || strings.Contains(body, "late e99") {
				t.Fatalf("repeated decision: %q", body)
			}
		})
	}
}

func TestRouterBoardPreAutoDismiss(t *testing.T) {
	for _, tc := range []struct {
		name, target, status string
		clean, dismissed     bool
		// fault damages the staged forward while the executor is running.
		fault string
	}{
		{name: "clean", target: boardPre, status: TurnDone, clean: true, dismissed: true},
		{name: "not clean", target: boardPre, status: TurnDone},
		{name: "failed", target: boardPre, status: TurnFailed, clean: true},
		{name: "interrupted", target: boardPre, status: TurnInterrupted, clean: true},
		{name: "checkpoint failure", target: boardPre, status: TurnDone, clean: true, fault: "checkpoint"},
		{name: "publish failure", target: boardPre, status: TurnDone, clean: true, fault: "publish"},
		{name: "direct", target: boardDirect, status: TurnDone, clean: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardRunner(t)
			f.spy.clean = tc.clean
			var mu sync.Mutex
			var seen []wsdashboard.RouterSnapshot
			f.runner.SetUserRouter(f.pool, func(id string) {
				h := f.runner.RouterHistory(id)
				mu.Lock()
				defer mu.Unlock()
				seen = append(seen, h)
			})
			entry := boardDecisionInput()
			if tc.target == boardDirect {
				entry = routerQuestion(boardQuestion)
			}
			b, route := f.admit(t, tc.target, entry)
			w := f.launch(t, route)
			if h := f.runner.RouterHistory(f.c.id); h.Revision != 1 || h.Cards[0].Status != "running" || h.Cards[0].Dismissed {
				t.Fatalf("running card: %+v", h)
			}
			// A directory holding the public name makes the publishing rename fail.
			blocked := filepath.Join(f.c.inbox, b.card.ID+".json")
			switch tc.fault {
			case "checkpoint":
				// Without its report paragraph the forward refuses a checkpoint
				// but still publishes.
				path := filepath.Join(f.c.inbox, ".router-forward-"+b.card.ID)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var saved wsinbox.Entry
				if err := json.Unmarshal(raw, &saved); err != nil {
					t.Fatal(err)
				}
				saved.Parts = saved.Parts[:len(saved.Parts)-1]
				if err := os.WriteFile(path, mustJSON(t, saved), 0600); err != nil {
					t.Fatal(err)
				}
			case "publish":
				if err := os.MkdirAll(filepath.Join(blocked, "child"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.status {
			case TurnDone:
				w.p.reply("answer")
			case TurnFailed:
				w.p.events <- Event{TurnEnd: true, ModelFailure: "executor refused"}
			case TurnInterrupted:
				f.deadline <- time.Unix(0, 0)
			}
			wstestutil.WaitSignal(t, "board release and Lead unpin", b.done)
			revision := uint64(2)
			if tc.dismissed {
				revision = 3
			}
			check := func() {
				t.Helper()
				h := f.runner.RouterHistory(f.c.id)
				if h.Revision != revision || len(h.Cards) != 1 || h.Cards[0].Status != tc.status || h.Cards[0].Dismissed != tc.dismissed {
					t.Fatalf("settled card: %+v", h)
				}
			}
			check()
			mu.Lock()
			terminal := slices.IndexFunc(seen, func(h wsdashboard.RouterSnapshot) bool {
				return len(h.Cards) == 1 && h.Cards[0].Status != "running"
			})
			if terminal < 0 || seen[terminal].Revision != revision || seen[terminal].Cards[0].Dismissed != tc.dismissed {
				t.Errorf("first terminal notification: %+v", seen)
			}
			mu.Unlock()
			switch {
			case tc.fault == "publish":
				// Later recovery delivers the forward without hiding the card.
				if err := os.RemoveAll(blocked); err != nil {
					t.Fatal(err)
				}
				var recovered bool
				if !f.c.do(func() { recovered = f.c.recoverBoardForwards() }) {
					t.Fatal("Lead loop ended")
				}
				if _, err := os.Stat(filepath.Join(f.c.inbox, ".router-forward-"+b.card.ID)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("forward not recovered (%t): %v", recovered, err)
				}
				check()
			case tc.dismissed:
				// A late settlement must not hide a card the user restored.
				h := f.runner.RouterHistory(f.c.id)
				if !f.runner.SetRouterDismissed(f.c.id, h.Generation, b.card.ID, false) {
					t.Fatal("restore refused")
				}
				b.settle(TurnResult{Status: TurnDone})
				if h := f.runner.RouterHistory(f.c.id); h.Revision != revision+1 || h.Cards[0].Dismissed {
					t.Fatalf("restored card: %+v", h)
				}
			}
		})
	}
}

func TestDismissRouter(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	gen := c.openGen()
	cards := map[string]string{"running": "", TurnFailed: "", TurnInterrupted: "", TurnDone: ""}
	n := 0
	for status := range cards {
		card := routerTestCard(n)
		n++
		cards[status] = card.ID
		dispatchRouterCard(t, c, card)
		if status != "running" && !c.finishRouter(gen, card.ID, status, "answer", nil) {
			t.Fatalf("finish %s", status)
		}
	}
	before := c.r.RouterHistory(c.rec.ReplyID)
	for _, status := range []string{"running", TurnFailed, TurnInterrupted} {
		if c.dismissRouter(gen, cards[status]) {
			t.Fatalf("dismissed %s card", status)
		}
	}
	if c.dismissRouter(gen+1, cards[TurnDone]) || c.dismissRouter(gen, routerTestCard(n).ID) {
		t.Fatal("dismissed a stale generation or unknown card")
	}
	if !reflect.DeepEqual(before, c.r.RouterHistory(c.rec.ReplyID)) {
		t.Fatal("refused dismissal changed history")
	}
	if !c.dismissRouter(gen, cards[TurnDone]) || c.dismissRouter(gen, cards[TurnDone]) {
		t.Fatal("dismissal is not once-only")
	}
	h := c.r.RouterHistory(c.rec.ReplyID)
	if h.Revision != before.Revision+1 {
		t.Fatalf("revision %d after %d", h.Revision, before.Revision)
	}
	for _, card := range h.Cards {
		if card.Dismissed != (card.ID == cards[TurnDone]) {
			t.Fatalf("card %+v", card)
		}
	}
}

// A voice-authored structured board reply must route through boardPre with
// VoiceInput and every structured field intact. Declined admission must
// fall back to exactly one held Lead record carrying the same entry.
func TestRouterVoiceBoardPre(t *testing.T) {
	voiceBoard := func() wsinbox.Entry {
		e := boardDecisionInput()
		e.VoiceInput = true
		return e
	}
	t.Run("routed", func(t *testing.T) {
		f := newBoardRunner(t)
		f.spy.report = "verified e17"
		b, route := f.admit(t, boardPre, voiceBoard())
		original := f.spy.request.Input
		if !original.Entry.VoiceInput || len(original.Entry.Chips) != 2 || len(original.Entry.Mentions) != 1 ||
			len(original.Entry.CloseRequests) != 1 || len(original.Entry.Topics) != 1 ||
			!strings.Contains(original.Entry.Text(), wsinbox.VoiceInputTag) {
			t.Fatalf("voice board admission lost fields: %+v", original.Entry)
		}
		checkBoardJournal(t, f.c.inbox, original)
		w := f.launch(t, route)
		if err := f.spy.request.Checkpoint("partial e17"); err != nil {
			t.Fatal(err)
		}
		f.quiet(t)
		w.p.reply("unverified model prose")
		card := f.settled(t, b, TurnDone)
		if card.Answer != f.spy.report {
			t.Fatalf("unverified T2: %+v", card)
		}
		// checkForward drains the published forward exactly once and proves
		// duplicate publication/recovery are inert.
		f.checkForward(t, f.spy.report)
	})
	t.Run("declined", func(t *testing.T) {
		f := newBoardRunner(t)
		route, m := f.candidate(t, boardPre, voiceBoard())
		want := m.Entry()
		if !want.VoiceInput {
			t.Fatalf("staged voice board entry lost VoiceInput: %+v", want)
		}
		f.spy.afterReserve = func() {
			if rev, err := f.runner.SetUserMessagePreRouter(f.c.id, false); err != nil || rev <= 0 {
				t.Errorf("pre-router opt-out after reservation = (%d, %v)", rev, err)
			}
			// The opt-out needs the loop, so hold it only from here on.
			f.holdAdmission(t)
		}
		// CommitBoard directly (not via PageInput/wmu) so the opt-out queued
		// on the Lead loop can acquire wmu; mirrors the admission-decline
		// fixture in router_board_admission_test.go.
		id, routed, err := m.CommitBoard(f.c.inbox, true, route.(wsdashboard.BoardPageRoute).AdmitBoard)
		if err != nil || routed || id == "" {
			t.Fatalf("declined voice board: id=%q routed=%t err=%v", id, routed, err)
		}
		held, err := wsinbox.ReadHeld(f.c.inbox, id+".json")
		if err != nil || !reflect.DeepEqual(held, want) {
			t.Fatalf("declined voice board held = %+v, want %+v (%v)", held, want, err)
		}
		checkBoardJournal(t, f.c.inbox, wsinbox.Record{Name: id + ".json", Entry: want})
		if names, err := wsinbox.Names(f.c.inbox); err != nil || len(names) != 1 || names[0] != id+".json" {
			t.Fatalf("declined voice board names = %v (%v)", names, err)
		}
		if h := f.runner.RouterHistory(f.c.id); h.Revision != 0 || len(h.Cards) != 0 {
			t.Fatalf("declined voice board left router card: %+v", h)
		}
		if f.c.boardRoute.Load() != nil || f.backend.startCount() != 0 || f.spy.attempts != 1 || f.spy.finishes != 1 || f.spy.releases != 1 {
			t.Fatalf("declined voice board leaked start/reservation: starts=%d finish/release=%d/%d attempts=%d", f.backend.startCount(), f.spy.finishes, f.spy.releases, f.spy.attempts)
		}
		if _, _, err := m.CommitBoard(f.c.inbox, true, nil); !errors.Is(err, wsinbox.ErrGone) {
			t.Fatalf("duplicate declined commit: %v", err)
		}
		if names, err := wsinbox.Names(f.c.inbox); err != nil || len(names) != 1 {
			t.Fatalf("duplicate commit changed held set: %v (%v)", names, err)
		}
		release, err := f.spy.acquire(f.lead.WSKey)
		if err != nil {
			t.Fatalf("board reservation remained held: %v", err)
		}
		release()
	})
}

// Fill with direct reports whose passive references are still pending. A
// running pre card is protected without passive references. Its T2 releases
// both the count and byte reservation as soon as the forward owns delivery.
func TestRouterBoardHistoryPressure(t *testing.T) {
	for _, mode := range []string{"count", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			c, _ := newBoardSidecarLead(t)
			gen := c.openGen()
			n, answer := routerHistoryMaxCards, "short"
			var refs []string
			if mode == "bytes" {
				n = routerHistoryMaxBytes / (routerAnswerMaxBytes + routerCitationMaxBytes)
				answer = strings.Repeat("x", routerAnswerMaxBytes)
				refs = []string{strings.Repeat("r", routerCitationMaxBytes)}
			}
			for i := 0; i < n-1; i++ {
				card := routerTestCard(i)
				card.Route = boardDirect
				dispatchRouterCard(t, c, card)
				if !c.finishRouter(gen, card.ID, TurnDone, answer, refs) {
					t.Fatal("direct refused")
				}
			}
			pre := routerTestCard(n - 1)
			pre.Route = boardPre
			dispatchRouterCard(t, c, pre)
			next := routerTestCard(n)
			next.Route = boardDirect
			if c.reserveRouter(gen, next) {
				t.Fatal("ran over protected capacity at T1")
			}
			if !c.finishRouter(gen, pre.ID, TurnDone, answer, refs) {
				t.Fatal("pre refused")
			}
			if _, pending := c.passive.render(gen); len(pending) != 2*(n-1) {
				t.Fatalf("pending = %d", len(pending))
			}
			dispatchRouterCard(t, c, next)
			h := c.r.RouterHistory(c.rec.ReplyID)
			if len(h.Cards) != n || h.Revision != uint64(2*n+1) || h.Cards[n-1].ID != next.ID {
				t.Fatalf("cards=%d revision=%d", len(h.Cards), h.Revision)
			}
			for i, card := range h.Cards[:n-1] {
				if card.ID != routerTestCard(i).ID {
					t.Fatal("evicted a pending reference before completed pre")
				}
			}
		})
	}
}

func TestRouterBoardDirectFailure(t *testing.T) {
	for _, tc := range []string{"timeout", "model", "empty", "launch"} {
		t.Run(tc, func(t *testing.T) {
			f := newBoardRunner(t)
			b, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
			status := TurnFailed
			if tc == "launch" {
				f.backend.mu.Lock()
				f.backend.startErr = errors.New("launch refused")
				f.backend.mu.Unlock()
				route.Start()
			} else {
				w := f.launch(t, route)
				switch tc {
				case "timeout":
					status = TurnInterrupted
					f.deadline <- time.Unix(0, 0)
				case "model":
					w.p.events <- Event{TurnEnd: true, ModelFailure: "request failed"}
				case "empty":
					w.p.reply("")
				}
				f.gone(t, w)
			}
			if card := f.settled(t, b, status); card.Answer != f.spy.report {
				t.Fatalf("failure card %+v", card)
			}
			if tc == "timeout" && !strings.Contains(f.spy.result.Error, "timed out") {
				t.Fatalf("termination: %s", f.spy.result.Error)
			}
			f.quiet(t)
			if held, err := wsinbox.Held(f.c.inbox); err != nil || len(held) != 0 {
				t.Fatalf("direct failure queued input %v %v", held, err)
			}
		})
	}
}
