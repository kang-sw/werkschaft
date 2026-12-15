// agent_expiry_test.go holds child waiting expiry tests.
package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func expiryHarness(t *testing.T) (*harness, *testClock) {
	t.Helper()
	h, _, clk := expiryMailHarness(t)
	return h, clk
}

func expiryMailHarness(t *testing.T) (*harness, *reports, *testClock) {
	t.Helper()
	clk := newTestClock()
	h, got := agentHarness(t, func(o *Options) {
		o.Now = clk.Now
		o.ChildWaitingDays = 2
	})
	return h, got, clk
}

// retainedExpired checks retirement while keeping the record and session directory.
func retainedExpired(h *harness, id string) bool {
	st, err := h.runner.Get(id)
	if err != nil || st.Status != StatusClosed || h.runner.residentConv(id) {
		return false
	}
	dir := wsdashboard.SessionDir(h.dir, id)
	rec, err := readRecord(dir)
	info, statErr := os.Stat(dir)
	return err == nil && rec.ClosedAt != "" && statErr == nil && info.IsDir()
}

// card is a conversation opened as a whiteboard agent card is: no spawn
// parent (ParentRef), settled and asleep.
func (h *harness) card() string {
	h.t.Helper()
	n := h.backend.startCount()
	id := h.create("chat").ID
	if _, err := h.runner.Send(id, "card work"); err != nil {
		h.t.Fatal(err)
	}
	p := h.backend.waitProc(h.t, n)
	p.nextSent(h.t)
	p.reply("card done")
	wstestutil.Wait(h.t, "the card's turn settled", func() (bool, string) {
		st := h.state(id)
		return st.Status == StatusIdle, fmt.Sprintf("status=%s", st.Status)
	})
	if _, err := h.runner.Stop(id); err != nil {
		h.t.Fatal(err)
	}
	wstestutil.Wait(h.t, "the card stopped", func() (bool, string) {
		st := h.state(id)
		return !st.Process, fmt.Sprintf("process=%v", st.Process)
	})
	return id
}

func TestChildWaitingPastItsExpiryIsDeletedDeepestFirst(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	a, b := settledPair(t, h)
	card := h.card()
	if st := h.state(card); st.Lifecycle == wsdashboard.SessionChildWaiting {
		t.Fatalf("a card is no waiting child: %+v", st)
	}
	// b was active after a, so a expires first and takes b with it.
	h.runner.conv(b).update(func(rec *Record) { rec.LastActiveAt = clk.Now().Add(day).UTC().Format(time.RFC3339) })
	var mu sync.Mutex
	var order []string
	stop := h.runner.Watch(func(st State) {
		mu.Lock()
		defer mu.Unlock()
		if st.Status == StatusClosed && !slices.Contains(order, st.ID) {
			order = append(order, st.ID)
		}
	})
	defer stop()

	clk.advance(day + 12*time.Hour)
	for _, id := range []string{a, b} {
		c := h.runner.conv(id)
		if c == nil {
			t.Fatalf("expected resident loop for %s before expiry", id)
		}
		var expiring bool
		if !c.do(func() {
			c.heartbeat()
			c.mu.Lock()
			expiring = c.expiring
			c.mu.Unlock()
		}) {
			t.Fatalf("heartbeat failed on %s before expiry", id)
		}
		if expiring {
			t.Fatalf("%s scheduled expiry before its age reached threshold", id)
		}
	}
	if gone(h, a) || gone(h, b) || h.state(a).Status == StatusClosed || h.state(b).Status == StatusClosed {
		t.Fatal("a child was deleted before its expiry")
	}
	clk.advance(day)
	wstestutil.Wait(t, "the expired subtree retired", func() (bool, string) {
		expA, expB := retainedExpired(h, a), retainedExpired(h, b)
		return expA && expB, fmt.Sprintf("expA=%v expB=%v", expA, expB)
	})
	wstestutil.Wait(t, "both close callbacks", func() (bool, string) {
		mu.Lock()
		n := len(order)
		mu.Unlock()
		return n == 2, fmt.Sprintf("closed=%d", n)
	})
	mu.Lock()
	closed := slices.Clone(order)
	mu.Unlock()
	if !slices.Equal(closed, []string{b, a}) {
		t.Fatalf("close order = %v, want the child first", closed)
	}
	for _, child := range h.runner.AgentList(h.leadCaller()) {
		if child.State != AgentClosed {
			t.Fatalf("expired child still active: %+v", child)
		}
	}
	// A card is never expired or cascaded.
	clk.advance(30 * day)
	cardConv := h.runner.conv(card)
	if cardConv == nil {
		t.Fatal("expected resident loop for card")
	}
	var cardExpiring bool
	if !cardConv.do(func() {
		cardConv.heartbeat()
		cardConv.mu.Lock()
		cardExpiring = cardConv.expiring
		cardConv.mu.Unlock()
	}) {
		t.Fatal("heartbeat failed on card")
	}
	if cardExpiring {
		t.Fatal("card scheduled expiry")
	}
	if st := h.state(card); st.Status == StatusClosed {
		t.Fatalf("the card = %+v", st)
	}
	if _, err := os.Stat(wsdashboard.SessionDir(h.dir, card)); err != nil {
		t.Fatalf("the card's directory: %v", err)
	}
}

func TestChildWaitingExpiryRestartsOnActivity(t *testing.T) {
	t.Parallel()
	h, got, clk := expiryMailHarness(t)
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "x", Tier: "small", Authority: "read-only"})
	ap.reply("done")
	wstestutil.Wait(t, "the turn settled", func() (bool, string) {
		rec := h.record(a)
		mails := got.lead()
		return h.state(a).Status == StatusIdle && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 1,
			fmt.Sprintf("status=%s open=%v lastTurn=%+v mails=%d", h.state(a).Status, rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "done" {
		t.Fatalf("first child mail = %+v", rep)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, a, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "done" {
		t.Fatalf("first wait = %+v, %v", res, err)
	}
	h.asleep(a)
	clk.advance(day + 12*time.Hour)
	if _, err := h.runner.Deliver(a, Delivery{Text: "more"}); err != nil {
		t.Fatal(err)
	}
	// Send resets expiry in RAM immediately; the stamp rides the next turn
	// boundary or graceful shutdown, not a standalone record replacement.
	if rec := h.runner.conv(a).record(); rec.LastActiveAt != clk.Now().UTC().Format(time.RFC3339) {
		t.Fatalf("a send's LastActiveAt = %q", rec.LastActiveAt)
	}
	p := h.backend.waitProc(t, 1)
	p.nextSent(t)
	p.reply("more done")
	wstestutil.Wait(t, "the second turn settled", func() (bool, string) {
		rec := h.record(a)
		mails := got.lead()
		return h.state(a).Status == StatusIdle && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 2,
			fmt.Sprintf("status=%s open=%v lastTurn=%+v mails=%d", h.state(a).Status, rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "more done" {
		t.Fatalf("second child mail = %+v", rep)
	}
	if res, err := h.runner.Wait(ctx, a, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "more done" {
		t.Fatalf("second wait = %+v, %v", res, err)
	}
	h.asleep(a)
	// Two and a half days after the spawn, one after the last activity.
	clk.advance(day)
	aConv := h.runner.conv(a)
	if aConv == nil {
		t.Fatal("expected resident loop for child before expiry")
	}
	var expiring bool
	if !aConv.do(func() {
		aConv.heartbeat()
		aConv.mu.Lock()
		expiring = aConv.expiring
		aConv.mu.Unlock()
	}) {
		t.Fatal("heartbeat failed on child before expiry")
	}
	if expiring || gone(h, a) || h.state(a).Status == StatusClosed {
		t.Fatal("a child active a day ago expired")
	}
	clk.advance(day + time.Hour)
	wstestutil.Wait(t, "the child expired", func() (bool, string) {
		expired := retainedExpired(h, a)
		return expired, fmt.Sprintf("expired=%v", expired)
	})
}

// An expiring child with an awake descendant is kept.
func TestChildWaitingWithAnAwakeDescendantIsKept(t *testing.T) {
	t.Parallel()
	h, got, clk := expiryMailHarness(t)
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "x", Tier: "medium", Authority: "workdir-write"})
	ap.reply("done")
	wstestutil.Wait(t, "the turn settled", func() (bool, string) {
		rec := h.record(a)
		mails := got.lead()
		return h.state(a).Status == StatusIdle && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 1,
			fmt.Sprintf("status=%s open=%v lastTurn=%+v mails=%d", h.state(a).Status, rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "done" {
		t.Fatalf("ancestor child mail = %+v", rep)
	}
	h.asleep(a)
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "long", Tier: "small", Authority: "read-only"})
	// A sibling as old with no descendant shows the sweep ran.
	s, sp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "x", Tier: "small", Authority: "read-only"})
	sp.reply("done")
	wstestutil.Wait(t, "the sibling's turn settled", func() (bool, string) {
		rec := h.record(s)
		mails := got.lead()
		return h.state(s).Status == StatusIdle && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 2,
			fmt.Sprintf("status=%s open=%v lastTurn=%+v mails=%d", h.state(s).Status, rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+s || rep.env.Content != "done" {
		t.Fatalf("sibling child mail = %+v", rep)
	}
	h.asleep(s)
	clk.advance(3 * day)
	wstestutil.Wait(t, "the sibling expired", func() (bool, string) {
		expired := retainedExpired(h, s)
		return expired, fmt.Sprintf("expired=%v", expired)
	})
	aConv := h.runner.conv(a)
	if aConv == nil {
		t.Fatal("expected resident loop for ancestor a")
	}
	wstestutil.Wait(t, "prior expiry attempt settled before explicit heartbeat", func() (bool, string) {
		var expiring bool
		if !aConv.do(func() {
			aConv.mu.Lock()
			expiring = aConv.expiring
			aConv.mu.Unlock()
		}) {
			return false, "ancestor loop exited"
		}
		return !expiring, fmt.Sprintf("expiring=%v", expiring)
	})
	if !aConv.do(aConv.heartbeat) {
		t.Fatal("heartbeat failed on ancestor a")
	}
	wstestutil.Wait(t, "ancestor expiry decision settled", func() (bool, string) {
		var expiring bool
		if !aConv.do(func() {
			aConv.mu.Lock()
			expiring = aConv.expiring
			aConv.mu.Unlock()
		}) {
			return false, "ancestor loop exited"
		}
		return !expiring, fmt.Sprintf("expiring=%v", expiring)
	})
	if gone(h, a) || gone(h, b) || h.state(a).Status == StatusClosed || h.state(b).Status == StatusClosed {
		t.Fatal("a waiting child with an awake descendant was deleted")
	}
	if st := h.state(a); st.Status == StatusClosed || st.Lifecycle != wsdashboard.SessionChildWaiting {
		t.Fatalf("the kept child = %+v", st)
	}
}

func TestDaemonStartDeletesAnExpiredSubtreeWithoutALoop(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	a, b := settledPair(t, h)
	card := h.card()
	young, yp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "x", Tier: "small", Authority: "read-only"})
	yp.reply("done")
	// Status turns idle before the settle's record write, which stamps
	// LastActiveAt with the current time; wait for that write, or it
	// overwrites the refresh below.
	wstestutil.Wait(t, "the young child's turn settled", func() (bool, string) {
		rec := h.record(young)
		st := h.state(young)
		return st.Status == StatusIdle && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && !rec.TurnOpen,
			fmt.Sprintf("status=%s open=%v lastTurn=%+v", st.Status, rec.TurnOpen, rec.LastTurn)
	})
	h.runner.conv(young).update(func(rec *Record) { rec.LastActiveAt = clk.Now().Add(2 * day).UTC().Format(time.RFC3339) })
	h.runner.Close()
	clk.advance(3 * day)
	h.start()
	for _, id := range []string{a, b} {
		if h.runner.residentConv(id) || !retainedExpired(h, id) {
			t.Fatalf("%s was not retired with its record retained", id)
		}
	}
	for _, id := range []string{card, young} {
		if h.runner.conv(id) == nil {
			t.Fatalf("%s got no loop", id)
		}
		if st := h.state(id); st.Status == StatusClosed {
			t.Fatalf("%s = %+v", id, st)
		}
	}
}

func expiryRecordWriter(h *harness, clk *testClock) func(string, ParentRef, time.Duration, bool, bool) {
	now := clk.Now()
	old := now.Add(-3 * day).Format(time.RFC3339)
	return func(id string, parent ParentRef, age time.Duration, closed, turnOpen bool) {
		h.t.Helper()
		rec := Record{
			ReplyID: id, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
			SpawnerBackend: BackendClaude, Parent: &parent,
			Root: h.root, WSKey: id, CreatedAt: old, TurnOpen: turnOpen,
			LastActiveAt: now.Add(-age).Format(time.RFC3339),
		}
		if closed {
			rec.ClosedAt = old
		}
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			h.t.Fatal(err)
		}
	}
}

// writeExpiryBridge seeds an open worker, its closed child and, optionally,
// an open grandchild. The caller starts a new runner over these records.
func writeExpiryBridge(h *harness, clk *testClock, ancestorAge, leafAge time.Duration, turnOpen bool) {
	h.t.Helper()
	write := expiryRecordWriter(h, clk)
	write("ancestor", leadParent, ancestorAge, false, false)
	write("bridge", ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, 3*day, true, false)
	if leafAge != 0 {
		write("leaf", ParentRef{Kind: ParentConversation, ReplyID: "bridge"}, leafAge, false, turnOpen)
	}
}

type expiryStartupHost struct {
	leafOpening chan struct{}
	resume      chan struct{}
}

func (h expiryStartupHost) OpenHostedSlot(dir string) (wsdashboard.HostedSlot, bool) {
	if filepath.Base(dir) == "leaf" {
		close(h.leafOpening)
		<-h.resume
	}
	return nil, false
}

func TestHeartbeatExpiryWaitsForStartupRegistration(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	h.runner.Close()
	writeExpiryBridge(h, clk, 3*day, time.Hour, false)

	host := expiryStartupHost{leafOpening: make(chan struct{}), resume: make(chan struct{})}
	h.config.LiveHost = host
	h.config.heartbeat = time.Hour
	h.runner = NewRunner(h.config)
	t.Cleanup(h.runner.Close)
	started := make(chan struct{})
	go func() {
		h.runner.Start(nil)
		close(started)
	}()
	defer func() {
		close(host.resume)
		wait(t, "runner startup", started)
	}()

	wait(t, "startup to reach the leaf", host.leafOpening)
	ancestor := h.runner.conv("ancestor")
	if ancestor == nil || h.runner.conv("leaf") != nil {
		t.Fatal("expected the ancestor to be registered before the leaf")
	}
	var scheduled bool
	ancestor.do(func() {
		ancestor.heartbeat()
		ancestor.mu.Lock()
		scheduled = ancestor.expiring
		ancestor.mu.Unlock()
	})
	if scheduled {
		eventually(t, "the premature expiry to retire the ancestor", func() bool { return retainedExpired(h, "ancestor") })
		t.Fatal("heartbeat retired the ancestor before startup registered the leaf")
	}
	t.Cleanup(func() {
		for _, id := range []string{"ancestor", "bridge", "leaf"} {
			if _, err := readRecord(wsdashboard.SessionDir(h.dir, id)); err != nil {
				t.Errorf("%s did not survive startup: %v", id, err)
			}
		}
	})
}

func TestExpiredAtStartKeepsAncestorAcrossClosedBridge(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		leafAge  time.Duration
		turnOpen bool
	}{
		{name: "open turn below the bridge", leafAge: 3 * day, turnOpen: true},
		{name: "young idle leaf below the bridge", leafAge: time.Hour},
		{name: "without open grandchild"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, clk := expiryHarness(t)
			h.runner.Close()
			write := expiryRecordWriter(h, clk)
			write("ancestor", leadParent, 3*day, false, false)
			write("bridge", ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, 3*day, true, false)
			if tc.leafAge != 0 {
				write("leaf", ParentRef{Kind: ParentConversation, ReplyID: "bridge"}, tc.leafAge, false, tc.turnOpen)
			}
			// This case checks startup selection only. Keep the real-time
			// heartbeat from expiring the ancestor while the leaf is still
			// registering; that unfenced in-loop race is tracked separately.
			h.config.heartbeat = time.Hour
			h.start()
			if tc.leafAge == 0 {
				if !retainedExpired(h, "ancestor") || h.runner.residentConv("ancestor") {
					t.Fatal("expired ancestor without an open grandchild was not retained closed")
				}
				if _, err := readRecord(wsdashboard.SessionDir(h.dir, "bridge")); err != nil {
					t.Fatalf("startup removed already closed bridge: %v", err)
				}
				return
			}
			for _, id := range []string{"ancestor", "bridge", "leaf"} {
				if _, err := readRecord(wsdashboard.SessionDir(h.dir, id)); err != nil {
					t.Errorf("%s did not survive startup: %v", id, err)
				}
			}
			rows := SpawnTree(leadParent, h.runner.Children)
			if len(rows) != 3 || rows[0].ID != "ancestor" || rows[1].ID != "bridge" || rows[1].Status != StatusClosed || rows[2].ID != "leaf" {
				t.Fatalf("spawn tree after startup = %+v, want ancestor, closed bridge and leaf", rows)
			}
		})
	}
}

func TestHeartbeatExpiryKeepsAncestorAcrossClosedBridge(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		hasLeaf bool
		turn    bool
	}{
		{name: "open turn below the bridge", hasLeaf: true, turn: true},
		{name: "young idle leaf below the bridge", hasLeaf: true},
		{name: "without open grandchild"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, clk := expiryHarness(t)
			h.runner.Close()
			var leafAge time.Duration
			if tc.hasLeaf {
				leafAge = time.Hour
			}
			writeExpiryBridge(h, clk, day, leafAge, false)
			h.config.heartbeat = time.Hour
			h.start()
			ancestor := h.runner.conv("ancestor")
			if ancestor == nil {
				t.Fatal("ancestor must start before reaching its expiry")
			}
			if tc.hasLeaf {
				leaf := h.runner.conv("leaf")
				if leaf == nil {
					t.Fatal("leaf did not start")
				}
				if tc.turn {
					leaf.do(func() { leaf.setStatus(func() { leaf.turn = true }) })
				}
			}
			clk.advance(day + time.Hour)
			if !tc.hasLeaf {
				ancestor.do(ancestor.heartbeat)
				eventually(t, "ancestor expiry with no open leaf", func() bool { return retainedExpired(h, "ancestor") })
				return
			}
			for range 2 {
				if !ancestor.do(ancestor.heartbeat) {
					t.Fatal("heartbeat closed the ancestor despite its open grandchild")
				}
				eventually(t, "heartbeat expiry decision", func() bool {
					var scheduled bool
					ancestor.do(func() {
						ancestor.mu.Lock()
						scheduled = ancestor.expiring
						ancestor.mu.Unlock()
					})
					return !scheduled
				})
				if h.runner.conv("ancestor") == nil || h.state("ancestor").Status == StatusClosed {
					t.Fatal("heartbeat closed the ancestor despite its open grandchild")
				}
			}
			if st := h.state("leaf"); st.Status == StatusClosed {
				t.Fatal("heartbeat closed the open grandchild")
			}
			if !tc.turn {
				clk.advance(day)
				leaf := h.runner.conv("leaf")
				leaf.do(leaf.heartbeat)
				eventually(t, "the leaf to expire on its own heartbeat", func() bool { return retainedExpired(h, "leaf") })
				ancestor.do(ancestor.heartbeat)
				eventually(t, "ancestor expiry after the leaf expired", func() bool { return retainedExpired(h, "ancestor") })
			}
		})
	}
}

func TestHeartbeatExpiryRechecksTreeAfterCheckoutRelease(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	h.runner.Close()
	worktree := releaseTestWorktree(t, h.root)
	write := expiryRecordWriter(h, clk)
	write("ancestor", leadParent, day, false, false)
	write("bridge", ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, day, false, false)
	write("leaf", ParentRef{Kind: ParentConversation, ReplyID: "bridge"}, time.Hour, false, false)
	bridgeDir := wsdashboard.SessionDir(h.dir, "bridge")
	bridge := h.record("bridge")
	bridge.Root = worktree
	if err := writeRecord(bridgeDir, bridge); err != nil {
		t.Fatal(err)
	}

	h.config.heartbeat = time.Hour
	closing, resume := make(chan struct{}), make(chan struct{})
	h.config.beforeExpiryClose = func() {
		close(closing)
		<-resume
	}
	h.start()
	r := h.runner
	unpause := sync.OnceFunc(func() { close(resume) })
	defer unpause()

	clk.advance(day + time.Hour)
	ancestor := r.conv("ancestor")
	if ancestor == nil || !ancestor.do(ancestor.heartbeat) {
		t.Fatal("ancestor did not reach its heartbeat")
	}
	// Pause expiry at the close gate and close only the bridge through release.
	wait(t, "expiry at its close gate", closing)
	at := releaseAfterBindings(t, clk, worktree)
	released := r.CheckoutReleased(worktree, at, false)
	if len(released) != 1 || released[0].Address != AgentAddress("bridge") || released[0].State != AgentClosed {
		t.Fatalf("release outcomes = %+v, want only the bridge closed", released)
	}
	unpause()
	eventually(t, "expiry decision", func() bool {
		var expiring bool
		return !ancestor.do(func() {
			ancestor.mu.Lock()
			expiring = ancestor.expiring
			ancestor.mu.Unlock()
		}) || !expiring
	})
	for _, id := range []string{"ancestor", "leaf"} {
		if r.conv(id) == nil {
			t.Errorf("%s closed during heartbeat expiry across the released bridge", id)
		}
	}
}

// expiredAtStart picks each quiet subtree past its expiry, deepest first;
// a busy descendant keeps its ancestors, a recent or busy child is kept,
// and a conversation with no spawn parent is never picked.
func TestExpiredAtStartPicksQuietExpiredSubtrees(t *testing.T) {
	now := time.Now()
	r := NewRunner(Options{Dir: t.TempDir(), Now: func() time.Time { return now }, ChildWaitingDays: 2})
	old, recent := now.Add(-3*day).UTC().Format(time.RFC3339), now.Add(-day).UTC().Format(time.RFC3339)
	lead := func(id, at string) Record {
		return Record{ReplyID: id, Parent: &leadParent, CreatedAt: at}
	}
	child := func(id, parent, at string) Record {
		return Record{ReplyID: id, Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent}, CreatedAt: at}
	}
	busy := child("busy", "c", old)
	busy.TurnOpen = true
	pending := lead("pending", old)
	pending.Sends = 1
	refreshed := lead("refreshed", old)
	refreshed.LastActiveAt = recent
	open := []Record{
		lead("a", old), child("b", "a", old),
		lead("c", old), busy, child("e", "busy", old),
		lead("fresh", recent), refreshed, pending,
		{ReplyID: "card", CreatedAt: old},
		{ReplyID: "leadconv", Lead: true, CreatedAt: old},
	}
	if got := r.expiredAtStart(open, nil); !slices.Equal(got, []string{"b", "a", "e"}) {
		t.Fatalf("expiredAtStart = %v, want [b a e]", got)
	}
}

func TestExpiredAtStartPeeksOnlyCandidatesAcrossClosedBridges(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0).UTC()
	old, young := now.Add(-3*day).Format(time.RFC3339), now.Add(-day).Format(time.RFC3339)
	child := func(id, parent, at string) Record {
		return Record{ReplyID: id, WSKey: "key-" + id, Root: "root", CreatedAt: at,
			Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent}}
	}
	open := []Record{
		child("ancestor", "missing", old),
		child("almost-due", "ancestor", now.Add(-2*day+time.Second).Format(time.RFC3339)),
		child("branch", "bridge2", old),
		child("sibling", "branch", young),
		child("inbox", "branch", young),
		child("independent", "branch", old),
		child("leaf", "independent", young),
		child("cycle", "loop", old),
	}
	closed := func(id, parent string) closedSummary {
		return closedSummary{state: State{ID: id, Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent}}}
	}
	wantPeeks := []string{"key-sibling", "key-inbox", "key-leaf", "key-independent", "key-branch"}
	for _, tc := range []struct {
		name   string
		unread bool
		want   []string
	}{
		{"empty", false, []string{"sibling", "inbox", "leaf", "independent", "branch"}},
		{"unread", true, []string{"leaf", "independent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mail := newGuardedPeekMail()
			clk := &testClock{now: now}
			r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, ChildWaitingDays: 2, Mail: mail})
			r.closedIndex = map[string]closedSummary{
				"bridge1": closed("bridge1", "ancestor"),
				"bridge2": closed("bridge2", "bridge1"),
				"loop":    closed("loop", "cycle"),
			}
			var peeks []string
			mail.peekHook = func(root, key string) (bool, []string, error) {
				if !r.mu.TryLock() {
					t.Fatal("peek held the runner lock")
				}
				r.mu.Unlock()
				if root != "root" {
					t.Fatalf("peek root = %q, want root", root)
				}
				// Crossing the deadline during peeks must not add an unpeeked retirement.
				if len(peeks) == 0 {
					clk.advance(time.Second)
				}
				peeks = append(peeks, key)
				if tc.unread && key == "key-inbox" {
					return true, []string{"sender"}, nil
				}
				return true, nil, nil
			}
			got := r.expiredAtStart(open, nil)
			if !slices.Equal(peeks, wantPeeks) {
				t.Errorf("peeks = %v, want %v", peeks, wantPeeks)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("expired = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChildWaitingExpiryReadsItsConfig(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	if got := NewRunner(Options{Config: cfg}).childWaitingExpiry(); got != DefaultChildWaitingDays*day {
		t.Fatalf("the default expiry = %v", got)
	}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentChildWaitingDays, "3", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got := NewRunner(Options{Config: cfg}).childWaitingExpiry(); got != 3*day {
		t.Fatalf("the configured expiry = %v", got)
	}
	if got := NewRunner(Options{Config: cfg, ChildWaitingDays: 1}).childWaitingExpiry(); got != day {
		t.Fatalf("the override = %v", got)
	}
}

// TestChildWaitingExpiryRetriesAfterFailedClose: when expire's CloseConversation
// fails with a non-errClosed error, expire resets c.expiring so a later
// heartbeat retries and retires the expired child.
func TestChildWaitingExpiryRetriesAfterFailedClose(t *testing.T) {
	t.Parallel()
	clk := newTestClock()
	var logBuf logBuffer
	h, _ := agentHarness(t, func(o *Options) {
		o.Now = clk.Now
		o.ChildWaitingDays = 2
		o.Log = &logBuf
		o.heartbeat = time.Hour
	})
	a, b := settledPair(t, h)
	// b was active after a, so a expires first and closes b before closing a.
	h.runner.conv(b).update(func(rec *Record) { rec.LastActiveAt = clk.Now().Add(day).UTC().Format(time.RFC3339) })
	ca := h.runner.conv(a)
	if ca == nil {
		t.Fatal("settled parent child has no conv")
	}

	// Inject a transient non-errClosed failure on CloseConversation(a): when
	// CloseConversation(a) finishes closing descendant b, remove a from r.convs
	// once so closeOne(a) returns errUnknown instead of closing a.
	var mu sync.Mutex
	var saved *conv
	injected := false
	stop := h.runner.Watch(func(st State) {
		if st.ID != b || st.Status != StatusClosed {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if injected {
			return
		}
		injected = true
		h.runner.mu.Lock()
		saved = h.runner.convs[a]
		delete(h.runner.convs, a)
		h.runner.mu.Unlock()
	})
	defer stop()

	// Advance 2.5 days so a (age 2.5d >= 2d) expires while b (age 1.5d < 2d)
	// does not expire on its own and only closes inside CloseConversation(a).
	clk.advance(2*day + 12*time.Hour)
	if !ca.do(ca.heartbeat) {
		t.Fatal("initial heartbeat did not reach parent conv")
	}
	wstestutil.Wait(t, "the failed expiry close is logged", func() (bool, string) {
		got := logBuf.String()
		return strings.Contains(got, "agent "+a+": expire:"), got
	})
	mu.Lock()
	c := saved
	mu.Unlock()
	if c == nil {
		t.Fatal("failed-close injection did not capture parent conv")
	}
	// expire must clear c.expiring after the non-errClosed failure so the
	// heartbeat can retry.
	wstestutil.Wait(t, "expiring flag cleared for heartbeat retry", func() (bool, string) {
		var expiring bool
		if !c.do(func() {
			c.mu.Lock()
			expiring = c.expiring
			c.mu.Unlock()
		}) {
			return false, "conv loop exited"
		}
		return !expiring, fmt.Sprintf("expiring=%v", expiring)
	})
	if gone(h, a) || c.record().ClosedAt != "" {
		t.Fatal("child retired despite failed close")
	}

	// Restore a into r.convs and drive the retry heartbeat explicitly.
	h.runner.mu.Lock()
	h.runner.convs[a] = c
	h.runner.mu.Unlock()
	if !c.do(c.heartbeat) {
		t.Fatal("retry heartbeat did not reach parent conv")
	}
	wstestutil.Wait(t, "heartbeat retried expiry and retired child", func() (bool, string) {
		if retainedExpired(h, a) {
			return true, "retired"
		}
		st, err := h.runner.Get(a)
		if err != nil {
			return false, err.Error()
		}
		return false, fmt.Sprintf("status=%v resident=%v", st.Status, h.runner.residentConv(a))
	})
	for _, child := range h.runner.AgentList(h.leadCaller()) {
		if child.State != AgentClosed {
			t.Fatalf("retried expired child still active: %+v", child)
		}
	}
}

func TestExpiryIncarnationAbortsOnSettledCountOrMarkChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		atClose  bool
		bumpMark bool
	}{
		{name: "cascade settled count"},
		{name: "cascade last turn mark", bumpMark: true},
		{name: "close settled count", atClose: true},
		{name: "close last turn mark", atClose: true, bumpMark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := newTestClock()
			var ranOnce atomic.Bool
			var h *harness
			var rootID, childID string
			mutate := func() {
				c := h.runner.conv(childID)
				if c == nil {
					t.Errorf("missing resident conv for %s", childID)
					return
				}
				c.do(func() {
					c.mu.Lock()
					if tc.bumpMark {
						c.rec.LastTurn = turnStamp(lastTurnMark(c.rec)+1, TurnDone)
					} else {
						c.settled.n++
					}
					c.mu.Unlock()
				})
			}
			h, _ = agentHarness(t, func(o *Options) {
				o.Now = clk.Now
				o.ChildWaitingDays = 2
				o.heartbeat = time.Hour
				if tc.atClose {
					o.beforeExpiryNodeClose = func(id string) {
						if id == childID && ranOnce.CompareAndSwap(false, true) {
							mutate()
						}
					}
				} else {
					o.beforeExpiryCascade = func(id string) {
						if id == rootID && ranOnce.CompareAndSwap(false, true) {
							mutate()
						}
					}
				}
			})
			a, b := settledPair(t, h)
			rootID, childID = a, b
			wantMark := lastTurnMark(h.record(b))
			if tc.bumpMark {
				wantMark++
			}
			if h.runner.expire(a) {
				t.Fatal("expire retired subtree despite incarnation change")
			}
			if !ranOnce.Load() {
				t.Fatal("expected expiry hook to run")
			}
			if gone(h, a) || gone(h, b) {
				t.Fatalf("aborted expiry deleted subtree: gone(%s)=%v gone(%s)=%v", a, gone(h, a), b, gone(h, b))
			}
			if stA, stB := h.state(a), h.state(b); stA.Status != StatusIdle || stB.Status != StatusIdle {
				t.Fatalf("aborted expiry changed status: a=%+v b=%+v", stA, stB)
			}
			for _, id := range []string{a, b} {
				c := h.runner.conv(id)
				var expiring bool
				if c == nil || !c.do(func() {
					c.mu.Lock()
					expiring = c.expiring
					c.mu.Unlock()
				}) || expiring {
					t.Fatalf("%s left expiring=%v after aborted expiry", id, expiring)
				}
			}
			bConv := h.runner.conv(b)
			bRec := bConv.record()
			if bRec.LastTurn == nil || bRec.LastTurn.Result.Status != TurnDone || bRec.LastTurn.Mark != wantMark {
				t.Fatalf("child LastTurn = %+v, want status=%q mark=%d", bRec.LastTurn, TurnDone, wantMark)
			}
			// A fresh expiry attempt with the updated incarnation succeeds.
			if !h.runner.expire(a) || !retainedExpired(h, a) || !retainedExpired(h, b) {
				t.Fatalf("fresh expire after incarnation update did not retire %s/%s", a, b)
			}
		})
	}
}

func dueExpiryChild(t *testing.T) (*harness, string, *conv) {
	t.Helper()
	clk := newTestClock()
	h, _ := agentHarness(t, func(o *Options) {
		o.Now = clk.Now
		o.ChildWaitingDays = 2
		o.heartbeat = time.Hour
	})
	id, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	ap.reply("done")
	wstestutil.Wait(t, "child turn settled", func() (bool, string) {
		rec := h.record(id)
		return rec.LastTurn != nil && !rec.TurnOpen, fmt.Sprintf("turnOpen=%v", rec.TurnOpen)
	})
	h.asleep(id)
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("settled child has no conv")
	}
	clk.advance(3 * day)
	return h, id, c
}

func TestChildWaitingExpiryClearsFlagWhenConvMissing(t *testing.T) {
	t.Parallel()
	h, id, c := dueExpiryChild(t)

	h.runner.mu.Lock()
	delete(h.runner.convs, id)
	h.runner.mu.Unlock()

	if !c.do(c.heartbeat) {
		t.Fatal("child loop exited before heartbeat")
	}
	wstestutil.Wait(t, "expiring flag cleared after missing conv abort", func() (bool, string) {
		c.mu.Lock()
		expiring := c.expiring
		c.mu.Unlock()
		return !expiring, fmt.Sprintf("expiring=%v", expiring)
	})
}

func TestChildWaitingExpiryClearsFlagOnRunnerClosing(t *testing.T) {
	t.Parallel()
	h, _, c := dueExpiryChild(t)

	h.runner.mu.Lock()
	h.runner.closing = true
	h.runner.mu.Unlock()
	defer func() {
		h.runner.mu.Lock()
		h.runner.closing = false
		h.runner.mu.Unlock()
	}()

	if !c.do(c.heartbeat) {
		t.Fatal("child loop exited during closing heartbeat")
	}
	c.mu.Lock()
	expiring := c.expiring
	c.mu.Unlock()
	if expiring {
		t.Fatal("expiring flag stayed true after closing abort")
	}
	if !c.do(func() {}) {
		t.Fatal("child loop hung or exited after closing abort")
	}
}

// agentLeadHarness runs hosted leads (claude with common permission levels,
// and a lead-only "codex" backend) whose agent.spawn children are Pi workers
// under fake holders.

func TestExpiredAtStartProtectsRecoverySubtree(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"compaction", "durable", "legacy", "drained", "unread", "peek-error"} {
		t.Run(kind, func(t *testing.T) {
			h, clk := expiryHarness(t)
			h.runner.Close()
			write := expiryRecordWriter(h, clk)
			write("ancestor", leadParent, 3*day, false, false)
			write("leaf", ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, 3*day, false, false)
			a, err := readRecord(wsdashboard.SessionDir(h.dir, "ancestor"))
			if err != nil {
				t.Fatal(err)
			}
			b, err := readRecord(wsdashboard.SessionDir(h.dir, "leaf"))
			if err != nil {
				t.Fatal(err)
			}
			protected := map[string]bool{}
			mail := newPeekingMail()
			switch kind {
			case "compaction":
				b.PendingCompaction = &PendingCompaction{Resume: true}
			case "durable":
				b.DurableTurn = &durableTurnInput{ID: "resume", Text: "continue"}
			case "legacy":
				b.unknown = map[string]json.RawMessage{legacyKeyHeldTurn: json.RawMessage(`{"status":"done","message":"retry"}`)}
			case "drained":
				protected["leaf"] = true
			case "unread":
				mail.deliverFrom(b.WSKey, "child", "waiting")
			}
			r := NewRunner(Options{Dir: h.dir, Now: clk.Now, ChildWaitingDays: 2, Mail: mail})
			if kind == "peek-error" {
				r.opts.Mail = &errorMailPeeker{fakeMail: newFakeMail()}
			}
			if got := r.expireBeforeServingProtected([]Record{a, b}, nil, protected); len(got) != 2 {
				t.Fatalf("recovery subtree was retired: %+v", got)
			}
			if kind != "unread" && kind != "peek-error" && mail.peekCount(a.WSKey)+mail.peekCount(b.WSKey) != 0 {
				t.Fatal("peeked inbox for a subtree without expiry candidates")
			}
		})
	}
}
