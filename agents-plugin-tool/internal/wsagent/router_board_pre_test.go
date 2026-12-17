package wsagent

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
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
