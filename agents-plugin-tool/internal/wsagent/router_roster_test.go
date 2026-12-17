package wsagent

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func reuseRouterSlot(agent string) string { return "explore_reuse(" + agent + ")" }

func (f *routerFixture) dispatch(t *testing.T, name, query string, worker int) (wsdashboard.RouterCard, *fakeProc) {
	t.Helper()
	route, staged := f.classify(t, name, query)
	id, ok, err := staged.Commit(f.c.inbox, true, route.Admit)
	if err != nil || !ok {
		t.Fatalf("admit %s = %v %v", name, ok, err)
	}
	cards := f.runner.RouterHistory(f.c.id).Cards
	i := slices.IndexFunc(cards, func(card wsdashboard.RouterCard) bool { return card.ID == id })
	if i < 0 {
		t.Fatalf("missing T1 %q before Start", id)
	}
	card := cards[i]
	if card.Status != "running" || card.Query != query || card.SentAt != staged.Entry().SentAt || card.Route != name || !regexp.MustCompile(`^explore-[0-9a-f]{16}$`).MatchString(card.Agent) {
		t.Fatalf("invalid T1 %+v", card)
	}
	route.Start()
	p := f.backend.waitProc(t, worker)
	if prompt := p.nextSent(t); !strings.Contains(prompt, query) || !strings.Contains(prompt, f.c.id) {
		t.Fatalf("worker %d prompt %q", worker, prompt)
	}
	return card, p
}

func (f *routerFixture) terminal(t *testing.T, card wsdashboard.RouterCard, status string) wsdashboard.RouterCard {
	t.Helper()
	var got wsdashboard.RouterCard
	wstestutil.Wait(t, "terminal card "+card.ID, func() (bool, string) {
		for _, v := range f.runner.RouterHistory(f.c.id).Cards {
			if v.ID == card.ID {
				got = v
				return got.Status != "running", got.Status
			}
		}
		return false, "missing card"
	})
	if got.Status != status || got.Agent != card.Agent || got.Route != card.Route || got.Query != card.Query {
		t.Fatalf("completion %+v for %+v", got, card)
	}
	return got
}

func (f *routerFixture) answer(t *testing.T, card wsdashboard.RouterCard, p *fakeProc, answer string) {
	t.Helper()
	p.reply(answer)
	got := f.terminal(t, card, TurnDone)
	if got.Answer != answer {
		t.Fatalf("answer %q, want %q", got.Answer, answer)
	}
}

func TestRouterRosterReusesOnlyIdleSlots(t *testing.T) {
	f := newRouterFixture(t)
	a, pa := f.dispatch(t, "explore_new", "Where is feature A?", 0)
	b, pb := f.dispatch(t, "explore_new", "What is feature B?", 1)
	checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new")
	if a.Agent == b.Agent {
		t.Fatal("busy slot reused")
	}
	f.answer(t, b, pb, "See b.go:8")
	first := f.runner.RouterHistory(f.c.id)
	if len(first.Cards) != 2 || !reflect.DeepEqual(first.Cards[0], a) || first.Cards[1].ID != b.ID || first.Cards[1].Status != TurnDone {
		t.Fatalf("out-of-order completion changed positions %+v", first)
	}
	f.answer(t, a, pa, "Source a.go:12 and a.go:12, https://example.org/a.")
	cards := f.runner.RouterHistory(f.c.id).Cards
	if !slices.Equal(cards[0].Citations, []string{"a.go:12", "https://example.org/a"}) || !slices.Equal(cards[1].Citations, []string{"b.go:8"}) {
		t.Fatalf("wrong citations %+v", cards)
	}
	reuse := reuseRouterSlot(a.Agent)
	stale, entry := f.classify(t, reuse, "old follow-up?")
	checkRouterSchema(t, f.pool.requests()[2], "lead", "explore_new", reuse, reuseRouterSlot(b.Agent))
	for _, invalid := range []string{a.Agent, reuseRouterSlot(strings.ToUpper(a.Agent)), "explore_reuse(" + a.Agent + ") "} {
		f.pool.script("haiku", supervisorPoolReply{text: routerDecision(invalid)})
		if f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is A called?")) != nil {
			t.Fatalf("accepted inexact reuse %q", invalid)
		}
	}
	next, p := f.dispatch(t, reuse, "Where is A called?", 0)
	if next.Agent != a.Agent || p != pa || f.backend.startCount() != 2 {
		t.Fatalf("cold or misdirected A follow-up %+v", next)
	}
	f.answer(t, next, p, "See caller.go:4")
	before := f.runner.RouterHistory(f.c.id)
	checkRouterFallback(t, stale, entry)
	if !reflect.DeepEqual(before, f.runner.RouterHistory(f.c.id)) {
		t.Fatal("idle-busy-idle accepted stale reuse")
	}
	slots := f.c.router.snapshot()
	if len(slots) != 2 || slots[1].ID != a.Agent || slots[1].Topic != a.Query || slots[1].Query != next.Query || slots[1].State != "idle" || slots[1].ActiveAt <= 0 {
		t.Fatalf("warm roster %+v", slots)
	}
	f.quiet(t)
}

func TestRouterRosterConcurrentAdmission(t *testing.T) {
	f := newRouterFixture(t)
	type candidate struct {
		route  wsdashboard.PageRoute
		staged *wsinbox.StagedMessage
		id     string
		routed bool
		err    error
	}
	var work [routerRosterLimit + 1]candidate
	for i := range work {
		work[i].route, work[i].staged = f.classify(t, "explore_new", fmt.Sprintf("Where is file %d?", i))
	}
	dir := wsinbox.Dir(t.TempDir())
	ready, done := make(chan struct{}), make(chan struct{}, len(work))
	for i := range work {
		go func(w *candidate) {
			<-ready
			w.id, w.routed, w.err = w.staged.Commit(dir, true, w.route.Admit)
			done <- struct{}{}
		}(&work[i])
	}
	close(ready)
	for range work {
		wstestutil.WaitSignal(t, "concurrent admission", done)
	}
	held, err := wsinbox.Held(dir)
	cards := f.runner.RouterHistory(f.c.id).Cards
	if err != nil || len(held) != 1 || len(cards) != routerRosterLimit || len(f.c.router.snapshot()) != routerRosterLimit {
		t.Fatalf("held=%v err=%v cards=%v", held, err, cards)
	}
	agents := map[string]bool{}
	for _, card := range cards {
		if agents[card.Agent] || card.Status != "running" {
			t.Fatalf("duplicate or inactive slot %+v", card)
		}
		agents[card.Agent] = true
	}
	for _, w := range work {
		if w.err != nil || w.routed == (held[0].ID() == w.id) {
			t.Fatalf("commit %q routed=%v err=%v", w.id, w.routed, w.err)
		}
		if !w.routed && !reflect.DeepEqual(w.staged.Entry(), held[0].Entry) {
			t.Fatal("overload mutated fallback")
		}
	}
	if f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("extra?")) != nil || len(f.pool.requests()) != len(work) {
		t.Fatal("classified with every slot busy")
	}
	// A close between PageInput and Start invalidates all reservations.
	if _, err := f.runner.CloseConversation(f.c.id); err != nil {
		t.Fatal(err)
	}
	for _, w := range work {
		if w.routed {
			w.route.Start()
		}
	}
	eventually(t, "closed session callbacks retired", func() bool { return len(f.c.router.snapshot()) == 0 })
	if f.backend.startCount() != 0 || len(f.runner.RouterHistory(f.c.id).Cards) != 0 {
		t.Fatal("delayed callbacks launched work after close")
	}
}

func TestRouterRosterLRU(t *testing.T) {
	f := newRouterFixture(t)
	var cards []wsdashboard.RouterCard
	for i := range routerRosterLimit {
		card, p := f.dispatch(t, "explore_new", fmt.Sprintf("Lookup number %d?", i), i)
		f.answer(t, card, p, "done")
		cards = append(cards, card)
	}
	again, p := f.dispatch(t, reuseRouterSlot(cards[0].Agent), "More about number zero?", 0)
	f.answer(t, again, p, "follow-up")
	next, p := f.dispatch(t, "explore_new", "Another unrelated topic?", routerRosterLimit)
	f.answer(t, next, p, "new topic")
	slots := f.c.router.snapshot()
	if len(slots) != routerRosterLimit || slots[0].ID != cards[2].Agent || slots[len(slots)-2].ID != cards[0].Agent || slots[len(slots)-1].ID != next.Agent {
		t.Fatalf("wrong eviction order %+v", slots)
	}
	evicted := f.backend.proc(1)
	evicted.mu.Lock()
	closed := evicted.closed
	evicted.mu.Unlock()
	if !closed {
		t.Fatal("evicted process still open after replacement started")
	}
	f.quiet(t)
}

func TestRouterRosterCleanup(t *testing.T) {
	for _, tc := range []string{"expired", "crashed", "empty reply"} {
		t.Run(tc, func(t *testing.T) {
			f := newRouterFixture(t)
			u := f.runner.userRouter.Load()
			if u.idleTTL != 10*time.Minute {
				t.Fatalf("idle TTL %v", u.idleTTL)
			}
			if tc == "expired" {
				u.idleTTL = 0
			}
			card, p := f.dispatch(t, "explore_new", "Which package?", 0)
			switch tc {
			case "expired":
				f.answer(t, card, p, "server")
			case "crashed":
				p.exit()
				f.terminal(t, card, TurnInterrupted)
			case "empty reply":
				p.reply("")
				f.terminal(t, card, TurnFailed)
			}
			eventually(t, "worker and slot retired", func() bool {
				f.c.router.mu.Lock()
				defer f.c.router.mu.Unlock()
				p.mu.Lock()
				defer p.mu.Unlock()
				return len(f.c.router.slots) == 0 && (tc == "crashed" || p.closed)
			})
			f.pool.script("haiku", supervisorPoolReply{text: routerDecision(reuseRouterSlot(card.Agent))})
			if f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("reuse?")) != nil {
				t.Fatal("retired slot reused")
			}
			checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new")
			f.quiet(t)
		})
	}
}
