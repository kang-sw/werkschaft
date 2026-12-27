package wsagent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRouterBoardCapabilities(t *testing.T) {
	f := newBoardRunner(t)
	r, id := f.runner, f.c.id
	if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
		t.Fatal(err)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision(boardDirect)})
	if r.ClassifyPageInput(context.Background(), id, routerQuestion(boardQuestion)) != nil {
		t.Fatal("disabled executor advertised")
	}
	checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new")
	if _, err := r.SetWhiteboardSidecar(id, true); err != nil {
		t.Fatal(err)
	}
	enableRouter(t, r, id, false)
	if r.ClassifyPageInput(context.Background(), id, routerQuestion(boardQuestion)) != nil || len(f.pool.requests()) != 1 {
		t.Fatal("router opt-out ignored")
	}
	enableRouter(t, r, id, true)
	if _, err := r.Send(id, "ongoing work"); err != nil {
		t.Fatal(err)
	}
	lead := f.backend.waitProc(t, 0)
	if !strings.Contains(lead.nextSent(t), "ongoing work") {
		t.Fatal("missing Lead work")
	}
	previous, _, _ := r.BoardSidecarInputs(f.lead.WSKey)
	if len(previous) != 1 {
		t.Fatalf("initial Lead IDs %v", previous)
	}
	e := boardDecisionInput()
	e.Steer = true
	m, err := wsinbox.StageMessage(e, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.ClassifyPageInput(context.Background(), id, m.Entry()) != nil || len(f.pool.requests()) != 1 {
		t.Fatal("busy decision reached classification")
	}
	key, routed, err := f.commit(nil, m, true)
	if err != nil || routed {
		t.Fatalf("busy mutation: routed=%v err=%v", routed, err)
	}
	f.c.do(func() {})
	steers, _ := lead.steered()
	if len(steers) != 1 || !strings.Contains(steers[0], m.Entry().Text()) {
		t.Fatalf("busy mutation did not steer: %q", steers)
	}
	boardSteerSnapshot(t, f.c, previous[0], key)
	card, p := f.dispatch(t, "explore_new", boardQuestion, 1)
	checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new")
	f.answer(t, card, p, "open in plan.go:42")
	var busy bool
	f.c.do(func() { busy = f.c.turn })
	if got, _ := lead.steered(); !slices.Equal(got, steers) || f.spy.attempts != 0 || !busy {
		t.Fatal("read interrupted Lead or touched the board executor")
	}
}

func checkBoardJournal(t *testing.T, dir string, records ...wsinbox.Record) {
	t.Helper()
	var got []wsinbox.Record
	if err := wsinbox.ReplayAnswerJournal(dir, func(id string, e wsinbox.Entry) error {
		got = append(got, wsinbox.Record{Name: id + ".json", Entry: e})
		return nil
	}); err != nil || !reflect.DeepEqual(got, records) {
		t.Fatalf("answer journal %+v, want %+v, err=%v", got, records, err)
	}
}

// holdAdmission serves one pin request on the actor, then keeps the loop
// occupied until cleanup. A declined admission wakes the Lead, which would
// otherwise be free to consume the held input before the test inspects it.
func (f *boardRunnerFixture) holdAdmission(t *testing.T) {
	t.Helper()
	admission, ready, exited := make(chan func(), 1), make(chan struct{}), make(chan struct{})
	g := newGate(t, func() {})
	go func() {
		defer close(exited)
		f.c.do(func() {
			f.c.boardAdmission = admission
			close(ready)
			select {
			case admit := <-admission:
				admit()
				g.wait()
			case <-g.ch:
			}
		})
	}()
	t.Cleanup(func() {
		g.release()
		wstestutil.WaitSignal(t, "Lead loop released", exited)
	})
	wstestutil.WaitSignal(t, "Lead loop ready for admission", ready)
}

func TestRouterBoardAdmissionFallback(t *testing.T) {
	for _, tc := range []string{"structured-direct", "changed-input", "disabled", "pre-router-off", "replaced", "competing-execute", "held", "claimed", "occupied-loop"} {
		t.Run(tc, func(t *testing.T) {
			f := newBoardRunner(t)
			r, id, dir := f.runner, f.c.id, f.c.inbox
			input := boardDecisionInput()
			var route wsdashboard.PageRoute
			var m *wsinbox.StagedMessage
			var err error
			if tc == "structured-direct" || tc == "changed-input" {
				m, err = wsinbox.StageMessage(input, time.Now(), false)
				if err != nil {
					t.Fatal(err)
				}
				if tc == "structured-direct" {
					f.pool.script("haiku", supervisorPoolReply{text: routerDecision(boardDirect)})
					if r.ClassifyPageInput(context.Background(), id, m.Entry()) != nil {
						t.Fatal("decision accepted for direct routing")
					}
					checkRouterSchema(t, f.pool.requests()[0], "lead", boardPre)
				} else {
					route, _ = f.candidate(t, boardDirect, routerQuestion(input.Parts[0]))
				}
			} else {
				route, m = f.candidate(t, boardPre, input)
			}
			attempts, releases := 0, 0
			var pending string
			switch tc {
			case "disabled":
				if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
					t.Fatal(err)
				}
			case "pre-router-off":
				enableRouter(t, r, id, false)
			case "replaced":
				if err := r.BindBoardSidecar(f.lead.WSKey, "", "replacement"); err != nil {
					t.Fatal(err)
				}
			case "competing-execute":
				release, err := f.spy.acquire(f.lead.WSKey)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				attempts = 1
			case "held", "claimed":
				// Publish durable work before its coalesced wake reaches the loop.
				f.holdAdmission(t)
				pending, _, err = wsinbox.Send(dir, routerQuestion("a newer Lead input"), time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if tc == "claimed" {
					claimed, err := wsinbox.ClaimInputs(dir, []wsinbox.Record{{Name: pending, Entry: routerQuestion("a newer Lead input")}})
					if err != nil || len(claimed) != 1 {
						t.Fatalf("claim %v %v", claimed, err)
					}
				}
				attempts, releases = 1, 1
			case "occupied-loop":
				g := newGate(t, func() {})
				exited := make(chan struct{})
				go func() { defer close(exited); f.c.do(g.wait) }()
				defer func() { g.release(); wstestutil.WaitSignal(t, "Lead loop released", exited) }()
				g.awaitEntered(t)
				attempts, releases = 1, 1
			}
			// Admission must return even while the Lead loop cannot service requests.
			done := make(chan struct{})
			var key string
			var routed bool
			go func() { defer close(done); key, routed, err = f.commit(route, m, false) }()
			wstestutil.WaitSignal(t, "page admission returned", done)
			if err != nil || routed || key == "" {
				t.Fatalf("fallback: routed=%t key=%q err=%v", routed, key, err)
			}
			want := wsinbox.Record{Name: key + ".json", Entry: m.Entry()}
			got, err := wsinbox.ReadHeld(dir, want.Name)
			if err != nil || !reflect.DeepEqual(got, want.Entry) {
				t.Fatalf("fallback mutated input: %+v %v", got, err)
			}
			checkBoardJournal(t, dir, want)
			if pending != "" {
				list := wsinbox.Names
				if tc == "claimed" {
					list = wsinbox.ClaimNames
				}
				if names, err := list(dir); err != nil || !slices.Contains(names, pending) {
					t.Fatalf("lost competing input %v %v", names, err)
				}
			}
			if n, err := wsinbox.RecoverRouterForwards(dir); err != nil || n != 0 {
				t.Fatalf("recoverable duplicate %d %v", n, err)
			}
			if f.spy.attempts != attempts || f.spy.finishes != releases || f.spy.releases != releases || f.backend.startCount() != 0 || f.c.boardRoute.Load() != nil || r.RouterHistory(id).Revision != 0 {
				t.Fatalf("unexpected dispatch, reservations %d/%d/%d", f.spy.attempts, f.spy.finishes, f.spy.releases)
			}
		})
	}
}

func TestRouterBoardPinnedLead(t *testing.T) {
	f := newBoardRunner(t)
	r, id, key := f.runner, f.c.id, f.lead.WSKey
	b, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
	if _, err := r.SetWhiteboardSidecar(id, false); !errors.Is(err, ErrConversationBusy) {
		t.Fatalf("mode changed under reservation: %v", err)
	}
	// Pre-router opt-out must take effect immediately even while the board route pins the lead.
	if rev, err := r.SetUserMessagePreRouter(id, false); err != nil || rev <= 0 {
		t.Fatalf("pre-router opt-out under reservation = (%d, %v), want success", rev, err)
	}
	if meta, ok := r.SessionMeta(id); !ok || meta.UserMessagePreRouter {
		t.Fatalf("pre-router still on after T1 opt-out: %+v (ok=%v)", meta, ok)
	}
	if err := r.BindBoardSidecar(key, "", "replacement"); err == nil {
		t.Fatal("replaced executor during T1")
	}
	if got := r.Compact(key, "", nil); got.Status != "error" || got.Reason != ErrConversationBusy.Error() {
		t.Fatalf("compaction during T1: %+v", got)
	}
	ready, err := r.SessionMigrationReadiness(context.Background(), id)
	if err != nil || ready.CloneReady || ready.MoveReady || !slices.Contains(blockerKinds(ready.CloneBlockers), wsdashboard.BlockHolding) {
		t.Fatalf("migration during T1: %+v %v", ready, err)
	}
	if _, err := r.Send(id, "queued behind executor"); err != nil {
		t.Fatal(err)
	}
	w := f.launch(t, route)
	if release, err := f.spy.acquire(key); err == nil {
		release()
		t.Fatal("public writer admitted")
	}
	if !f.c.do(func() { f.c.kick() }) || f.backend.startCount() != 1 || f.c.record().TurnOpen {
		t.Fatal("Lead ran alongside the board writer")
	}
	if held, err := wsinbox.Held(f.c.inbox); err != nil || len(held) != 1 || !strings.Contains(held[0].Entry.Text(), "queued behind executor") {
		t.Fatalf("lost queued input %v %v", held, err)
	}
	w.p.reply("settled before Lead")
	f.settled(t, b, TurnDone)
	body := f.backend.waitProc(t, 1).nextSent(t)
	if strings.Count(body, "queued behind executor") != 1 || strings.Count(body, "settled before Lead") != 1 {
		t.Fatalf("lost handoff %q", body)
	}
	release, err := f.spy.acquire(key)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestRouterBoardAdmissionPreRouterOffAfterReservation(t *testing.T) {
	f := newBoardRunner(t)
	r, id := f.runner, f.c.id
	route, m := f.candidate(t, boardPre, boardDecisionInput())
	f.spy.afterReserve = func() {
		t.Helper()
		if rev, err := r.SetUserMessagePreRouter(id, false); err != nil || rev <= 0 {
			t.Fatalf("pre-router opt-out after reservation = (%d, %v), want success", rev, err)
		}
		// The opt-out needs the loop, so hold it only from here on.
		f.holdAdmission(t)
	}

	id, routed, err := m.CommitBoard(f.c.inbox, true, route.(wsdashboard.BoardPageRoute).AdmitBoard)
	if err != nil || routed || id == "" {
		t.Fatalf("post-reservation opt-out fallback: id=%q routed=%t err=%v", id, routed, err)
	}
	want := wsinbox.Record{Name: id + ".json", Entry: m.Entry()}
	if got, readErr := wsinbox.ReadHeld(f.c.inbox, want.Name); readErr != nil || !reflect.DeepEqual(got, want.Entry) {
		t.Fatalf("original input not held after declined admission: %+v %v", got, readErr)
	}
	checkBoardJournal(t, f.c.inbox, want)
	if h := r.RouterHistory(f.c.id); h.Revision != 0 || len(h.Cards) != 0 {
		t.Fatalf("declined admission left router card: %+v", h)
	}
	if f.c.boardRoute.Load() != nil || f.backend.startCount() != 0 || f.spy.finishes != 1 || f.spy.releases != 1 {
		t.Fatalf("declined admission leaked card, start, or reservation: board=%v starts=%d finish/release=%d/%d", f.c.boardRoute.Load(), f.backend.startCount(), f.spy.finishes, f.spy.releases)
	}
	release, acquireErr := f.spy.acquire(f.lead.WSKey)
	if acquireErr != nil {
		t.Fatalf("board reservation remained held: %v", acquireErr)
	}
	release()
}

func TestRouterBoardPreRouterSidecarGates(t *testing.T) {
	f := newBoardRunner(t)
	r, id := f.runner, f.c.id
	ctx := context.Background()

	// ON with sidecar enabled and whiteboard_only on advertises explore and board routes.
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if routedAway(r.ClassifyPageInput(ctx, id, routerQuestion("Which files changed?"))) {
		t.Fatal("lead decision must fail open")
	}
	checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new", boardPre, boardDirect)

	// Turning whiteboard_only off removes board targets while explore remains available.
	if _, err := r.SetWhiteboardOnly(id, false); err != nil {
		t.Fatal(err)
	}
	if rec := f.c.record(); rec.WhiteboardOnly || !rec.BoardSidecarEnabled || !rec.UserMessagePreRouter {
		t.Fatalf("record after whiteboard_only off = %+v, want sidecar and pre-router still enabled", rec)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if routedAway(r.ClassifyPageInput(ctx, id, routerQuestion("Which files changed?"))) {
		t.Fatal("lead decision must fail open")
	}
	checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new")

	// Board-shaped input offers no board target while whiteboard_only is off and fails open without a classifier call.
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if r.ClassifyPageInput(ctx, id, boardDecisionInput()) != nil || len(f.pool.requests()) != 2 {
		t.Fatalf("board input after whiteboard_only off = route/calls %d, want fail-open without classification", len(f.pool.requests()))
	}
}

func TestRouterBoardRevocation(t *testing.T) {
	for _, tc := range []string{"replaced", "disabled"} {
		t.Run(tc, func(t *testing.T) {
			f := newBoardRunner(t)
			b, route := f.admit(t, boardDirect, routerQuestion(boardQuestion))
			w := f.launch(t, route)
			// Bypass the settings admission interlock to simulate a stale binding.
			var err error
			f.c.do(func() {
				err = f.c.update(func(rec *Record) {
					if tc == "disabled" {
						rec.BoardSidecarEnabled = false
					} else {
						rec.BoardSidecarKey = "replacement"
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			id, key := w.c.id, f.spy.key
			if _, ok := f.runner.RouterBoardOwner(id, key); ok || f.runner.RouterExploreActive(id, key) || f.runner.RouterTranscriptOwns(id, key, f.c.id) {
				t.Fatal("stale worker retained access")
			}
			w.p.reply("late answer")
			if card := f.settled(t, b, TurnInterrupted); strings.Contains(card.Answer, "late answer") {
				t.Fatal("accepted late answer")
			}
			f.gone(t, w)
		})
	}
}

// Frontend-shaped bare WhiteboardFirst=true plain questions (no structured
// board fields or <wb:> tags) must regain Explore and generic admission on
// whiteboard_only sessions, busy and idle, without weakening structured
// board routing ((6475)-(6478)).
func TestRouterWhiteboardFirstBareIdleGenericAdmission(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect, "explore_new"} {
		t.Run(target, func(t *testing.T) {
			f := newBoardRunner(t)
			e := bareWhiteboardFirstQuestion(boardQuestion)
			route, m := f.candidate(t, target, e)
			checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new", boardPre, boardDirect)
			if target != "explore_new" {
				f.readyReceiver(t)
			}
			id, routed, err := f.commitGeneric(route, m)
			if err != nil || !routed || id == "" {
				t.Fatalf("generic admit %s: routed=%t err=%v", target, routed, err)
			}
			h := f.runner.RouterHistory(f.c.id)
			if len(h.Cards) != 1 || h.Cards[0].ID != id || h.Cards[0].Route != target {
				t.Fatalf("card %+v", h)
			}
			if target == "explore_new" {
				route.Start()
				p := f.backend.waitProc(t, 0)
				if prompt := p.nextSent(t); !strings.Contains(prompt, boardQuestion) {
					t.Fatalf("explorer prompt %q", prompt)
				}
				f.answer(t, h.Cards[0], p, "open in plan.go:42")
				if f.spy.attempts != 0 {
					t.Fatal("explore touched board executor")
				}
				return
			}
			b := f.c.boardRoute.Load()
			if b == nil || !reflect.DeepEqual(f.spy.request.Input.Entry, m.Entry()) || !f.spy.request.Input.Entry.WhiteboardFirst {
				t.Fatalf("board snapshot %+v", f.spy.request.Input.Entry)
			}
			if (f.spy.request.Checkpoint != nil) != (target == boardPre) {
				t.Fatalf("checkpoint for %s", target)
			}
			w := f.launch(t, route)
			w.p.reply("checked")
			f.settled(t, b, TurnDone)
			f.gone(t, w)
		})
	}
}

func TestRouterWhiteboardFirstBareBusyAndSidecarDisabled(t *testing.T) {
	t.Run("busy explore_new", func(t *testing.T) {
		f := newBoardRunner(t)
		if _, err := f.runner.Send(f.c.id, "ongoing work"); err != nil {
			t.Fatal(err)
		}
		lead := f.backend.waitProc(t, 0)
		if !strings.Contains(lead.nextSent(t), "ongoing work") {
			t.Fatal("missing Lead work")
		}
		route, m := f.candidate(t, "explore_new", bareWhiteboardFirstQuestion(boardQuestion))
		checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new")
		id, routed, err := m.Commit(f.c.inbox, true, route.Admit)
		if err != nil || !routed {
			t.Fatalf("busy generic admit routed=%t err=%v", routed, err)
		}
		route.Start()
		p := f.backend.waitProc(t, 1)
		if prompt := p.nextSent(t); !strings.Contains(prompt, boardQuestion) {
			t.Fatalf("explorer prompt %q", prompt)
		}
		h := f.runner.RouterHistory(f.c.id)
		if len(h.Cards) != 1 || h.Cards[0].ID != id {
			t.Fatalf("cards %+v", h)
		}
		f.answer(t, h.Cards[0], p, "open in board.go:1")
		if f.spy.attempts != 0 {
			t.Fatal("busy explore touched board executor")
		}
	})

	t.Run("sidecar disabled", func(t *testing.T) {
		f := newBoardRunner(t)
		if _, err := f.runner.SetWhiteboardSidecar(f.c.id, false); err != nil {
			t.Fatal(err)
		}
		route, m := f.candidate(t, "explore_new", bareWhiteboardFirstQuestion(boardQuestion))
		checkRouterSchema(t, f.pool.requests()[0], "lead", "explore_new")
		id, routed, err := m.Commit(f.c.inbox, true, route.Admit)
		if err != nil || !routed {
			t.Fatalf("sidecar-off admit routed=%t err=%v", routed, err)
		}
		route.Start()
		p := f.backend.waitProc(t, 0)
		_ = p.nextSent(t)
		h := f.runner.RouterHistory(f.c.id)
		if len(h.Cards) != 1 || h.Cards[0].ID != id {
			t.Fatalf("cards %+v", h)
		}
		f.answer(t, h.Cards[0], p, "open in board.go:2")
	})

	t.Run("busy reuse", func(t *testing.T) {
		f := newBoardRunner(t)
		route, m := f.candidate(t, "explore_new", bareWhiteboardFirstQuestion(boardQuestion))
		if _, routed, err := m.Commit(f.c.inbox, true, route.Admit); err != nil || !routed {
			t.Fatalf("first admit routed=%t err=%v", routed, err)
		}
		route.Start()
		p := f.backend.waitProc(t, 0)
		_ = p.nextSent(t)
		card := f.runner.RouterHistory(f.c.id).Cards[0]
		f.answer(t, card, p, "first answer")
		if _, err := f.runner.Send(f.c.id, "ongoing work"); err != nil {
			t.Fatal(err)
		}
		lead := f.backend.waitProc(t, 1)
		if !strings.Contains(lead.nextSent(t), "ongoing work") {
			t.Fatal("missing Lead work")
		}
		reuse := reuseRouterSlot(card.Agent)
		route2, m2 := f.candidate(t, reuse, bareWhiteboardFirstQuestion("What is still open?"))
		checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new", reuse)
		if _, routed, err := m2.Commit(f.c.inbox, true, route2.Admit); err != nil || !routed {
			t.Fatalf("reuse admit routed=%t err=%v", routed, err)
		}
		route2.Start()
		// Reuse resumes the idle explorer's existing process (proc 0); the
		// busy Lead is proc 1 and no new process starts.
		if f.backend.startCount() != 2 {
			t.Fatalf("reuse started a cold process: starts=%d", f.backend.startCount())
		}
		if prompt := p.nextSent(t); !strings.Contains(prompt, "What is still open?") {
			t.Fatalf("reuse prompt %q", prompt)
		}
		cards := f.runner.RouterHistory(f.c.id).Cards
		f.answer(t, cards[len(cards)-1], p, "second answer")
		if f.backend.startCount() != 2 {
			t.Fatalf("reuse started a cold process: starts=%d", f.backend.startCount())
		}
		if f.spy.attempts != 0 {
			t.Fatal("busy reuse touched board executor")
		}
	})
}

func TestRouterWhiteboardFirstStructuredBusyLeadDeliveryAndIdleBoardPreOnly(t *testing.T) {
	structured := func(name string, e wsinbox.Entry) wsinbox.Entry {
		e.WhiteboardFirst = true
		return e
	}
	cases := []struct {
		name  string
		entry wsinbox.Entry
	}{
		{"chips", structured("chips", wsinbox.Entry{User: true, Operator: true, Parts: []string{"Record it."}, Chips: []wsinbox.Chip{{ID: "42", Answer: "a"}}})},
		{"topics", structured("topics", wsinbox.Entry{User: true, Operator: true, Parts: []string{"Record it."}, Topics: []wsinbox.TopicNote{{Topic: "plan", Note: "approved"}}})},
		{"close", structured("close", wsinbox.Entry{User: true, Operator: true, Parts: []string{"Record it."}, CloseRequests: []wsinbox.CloseRequest{{Topic: "plan", Reason: "resolved"}}})},
		{"mentions", structured("mentions", wsinbox.Entry{User: true, Operator: true, Parts: []string{"Record it."}, Mentions: []wsinbox.Mention{{Topic: "plan", ID: "42", Entry: "e5", Text: "option A"}}})},
		{"wb tag", structured("wb", routerQuestion("Record <wb:answers>42=a</wb:answers>"))},
	}
	for _, tc := range cases {
		for _, delivery := range []string{routerDeliveryFollowUp, routerDeliverySteer} {
			t.Run(tc.name+" busy "+delivery, func(t *testing.T) {
				f := newBoardRunner(t)
				if _, err := f.runner.Send(f.c.id, "ongoing work"); err != nil {
					t.Fatal(err)
				}
				lead := f.backend.waitProc(t, 0)
				_ = lead.nextSent(t)
				staged, err := wsinbox.StageMessage(tc.entry, time.UnixMilli(1761200000123), false)
				if err != nil {
					t.Fatal(err)
				}
				f.pool.script("haiku", supervisorPoolReply{text: routerDelivery("lead", "high", false, delivery)})
				route, ok := f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry()).(*leadRoute)
				if !ok || len(f.pool.requests()) != 1 {
					t.Fatalf("structured busy route %+v, calls=%d", route, len(f.pool.requests()))
				}
				checkRouterSchema(t, f.pool.requests()[0], "lead")
				steer := route.SteerAtCommit(true)
				if steer != (delivery == routerDeliverySteer) {
					t.Fatalf("SteerAtCommit = %t for %s", steer, delivery)
				}
				dir := wsinbox.Dir(t.TempDir())
				id, routed, err := staged.CommitLead(dir, steer)
				if err != nil || routed || id == "" {
					t.Fatalf("commit lead %q routed=%t err=%v", id, routed, err)
				}
				want := staged.Entry()
				want.Routing, want.Steer = nil, steer
				held, err := wsinbox.Held(dir)
				if err != nil || len(held) != 1 || held[0].ID() != id || !reflect.DeepEqual(held[0].Entry, want) {
					t.Fatalf("held %+v, want %+v, err=%v", held, want, err)
				}
				if staged.Journaled() {
					checkBoardJournal(t, dir, held[0])
				} else {
					checkBoardJournal(t, dir)
				}
				checkBoardJournal(t, dir)
			})
		}
	}
	// Idle structured input (chips retained in the normalized entry) offers
	// only boardPre and admits through the existing journaled board path.
	f := newBoardRunner(t)
	e := wsinbox.Entry{User: true, Operator: true, WhiteboardFirst: true,
		Parts: []string{"Record the decision."}, Chips: []wsinbox.Chip{{ID: "42", Answer: "a", SentAt: 1}}}
	b, route := f.admit(t, boardPre, e)
	w := f.launch(t, route)
	w.p.reply("recorded")
	f.settled(t, b, TurnDone)
	f.gone(t, w)
}

func TestRouterWhiteboardFirstBareFallbackPreservesFlag(t *testing.T) {
	f := newRouterFixture(t)
	e := bareWhiteboardFirstQuestion("Where is the parser?")
	staged, err := wsinbox.StageMessage(e, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	route := f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry())
	if route == nil || len(f.pool.requests()) != 1 {
		t.Fatal("bare WhiteboardFirst plain question was not classified")
	}
	// Declined admission after the route goes stale must publish the staged
	// record unchanged, WhiteboardFirst included (asserted by
	// checkRouterFallback's DeepEqual against the staged entry).
	enableRouter(t, f.runner, f.c.id, false)
	checkRouterFallback(t, route, staged)
	if !staged.Entry().WhiteboardFirst {
		t.Fatal("staged entry lost WhiteboardFirst")
	}
	f.quiet(t)
}
