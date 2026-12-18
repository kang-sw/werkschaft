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
				f.readyReceiver(t)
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
	f.readyReceiver(t)
	f.spy.afterReserve = func() {
		t.Helper()
		if rev, err := r.SetUserMessagePreRouter(id, false); err != nil || rev <= 0 {
			t.Fatalf("pre-router opt-out after reservation = (%d, %v), want success", rev, err)
		}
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
	if r.ClassifyPageInput(ctx, id, routerQuestion("Which files changed?")) != nil {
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
	if r.ClassifyPageInput(ctx, id, routerQuestion("Which files changed?")) != nil {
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
