package wsracegroup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeClock is a deterministic wslockremote.TimerClock: timers fire only
// when the test calls fire.
type fakeClock struct {
	mu     sync.Mutex
	timers []*fakeTimer
}

type fakeTimer struct {
	d       time.Duration
	ch      chan time.Time
	mu      sync.Mutex
	stopped bool
}

var _ wslockremote.TimerClock = (*fakeClock)(nil)

func (c *fakeClock) Now() time.Time { return time.Unix(0, 0) }

func (c *fakeClock) NewTicker(time.Duration) wslockremote.Ticker {
	panic("fakeClock: NewTicker is not used by wsracegroup")
}

func (c *fakeClock) NewTimer(d time.Duration) wslockremote.Timer {
	t := &fakeTimer{d: d, ch: make(chan time.Time, 1)}
	c.mu.Lock()
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	return t
}

func (c *fakeClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

func (c *fakeClock) timer(t *testing.T, i int) *fakeTimer {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if i >= len(c.timers) {
		t.Fatalf("timer %d not created (have %d)", i, len(c.timers))
	}
	return c.timers[i]
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.d, t.stopped = d, false
	return false
}

func (t *fakeTimer) isStopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

func (t *fakeTimer) fire() { t.ch <- time.Unix(0, 0) }

type grantResult struct {
	d   Decision
	err error
}

func startGrant(ctx context.Context, c *Coordinator, id string) <-chan grantResult {
	ch := make(chan grantResult, 1)
	go func() {
		d, err := c.Grant(ctx, id)
		ch <- grantResult{d, err}
	}()
	return ch
}

func recv[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", what, ctx.Err())
		var zero T
		return zero
	}
}

func waitRequesting(t *testing.T, c *Coordinator, id string) {
	t.Helper()
	wstestutil.Wait(t, id+" requesting", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		s := c.execs[id]
		if s == nil {
			return false, "not a live member"
		}
		return s.state == stRequesting && s.pending > 0, "not requesting yet"
	})
}

func waitTimers(t *testing.T, clock *fakeClock, n int) {
	t.Helper()
	wstestutil.Wait(t, "window timer armed", func() (bool, string) {
		return clock.count() >= n, fmt.Sprintf("timers armed: %d", clock.count())
	})
}

func admit(t *testing.T, c *Coordinator, key Key, id string, max int) AdmitResult {
	t.Helper()
	res, err := c.Admit(key, Candidate{ExecID: id, Profile: "p-" + id}, max)
	if err != nil {
		t.Fatalf("Admit(%s): %v", id, err)
	}
	return res
}

func mustDecision(t *testing.T, what string, got grantResult, win bool, winner string) {
	t.Helper()
	if got.err != nil || got.d.Win != win || got.d.Winner != winner {
		t.Fatalf("%s = %+v, %v; want Win=%v Winner=%s", what, got.d, got.err, win, winner)
	}
}

type loseLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *loseLog) record(id, winner string) {
	l.mu.Lock()
	l.calls = append(l.calls, id+"->"+winner)
	l.mu.Unlock()
}

func (l *loseLog) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}

var keyA = Key{Session: "s1", Group: "build-1"}

func TestRaceGroupValidateToken(t *testing.T) {
	for _, ok := range []string{"a", "build_1.x-Y", strings.Repeat("z", 64)} {
		if err := ValidateToken(ok); err != nil {
			t.Fatalf("ValidateToken(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", strings.Repeat("z", 65), "a b", "a/b", "é"} {
		err := ValidateToken(bad)
		if err == nil || !strings.Contains(err.Error(), "race_group") || !strings.Contains(err.Error(), "[A-Za-z0-9._-]") {
			t.Fatalf("ValidateToken(%q) = %v", bad, err)
		}
	}
}

func TestRaceGroupParseMaxSiblings(t *testing.T) {
	for raw, want := range map[string]int{"": 2, " ": 2, "3": 3, `"4"`: 4, "2": 2} {
		got, err := ParseMaxSiblings(raw)
		if err != nil || got != want {
			t.Fatalf("ParseMaxSiblings(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, bad := range []string{"1", "5", "junk", "2.5"} {
		_, err := ParseMaxSiblings(bad)
		if err == nil || !strings.Contains(err.Error(), ConfigKey) || !strings.Contains(err.Error(), "2 to 4") {
			t.Fatalf("ParseMaxSiblings(%q) = %v", bad, err)
		}
	}
}

func TestRaceGroupAdmitCapAndLateLost(t *testing.T) {
	clock := &fakeClock{}
	var lost loseLog
	c := NewCoordinator(Options{Clock: clock, OnLose: lost.record})
	admit(t, c, keyA, "a", DefaultMaxSiblings)
	admit(t, c, keyA, "b", DefaultMaxSiblings)
	_, err := c.Admit(keyA, Candidate{ExecID: "c"}, DefaultMaxSiblings)
	var capErr *CapError
	if !errors.As(err, &capErr) || capErr.Max != 2 || capErr.Group != keyA.Group {
		t.Fatalf("third Admit = %v; want CapError(2)", err)
	}
	if !strings.Contains(err.Error(), ConfigKey) {
		t.Fatalf("cap error %q does not name %s", err, ConfigKey)
	}
	if _, err := c.Admit(keyA, Candidate{ExecID: "a"}, 4); err == nil {
		t.Fatal("duplicate exec id admitted")
	}

	// Configured cap 3 under another token.
	k3 := Key{Session: "s1", Group: "cap3"}
	for _, id := range []string{"x", "y", "z"} {
		admit(t, c, k3, id, 3)
	}
	if _, err := c.Admit(k3, Candidate{ExecID: "w"}, 3); !errors.As(err, &capErr) || capErr.Max != 3 {
		t.Fatalf("fourth Admit at cap 3 = %v", err)
	}

	// a wins after the window while b is pending; late arrivals are race_lost
	// before any cap check (8093), even though the group is at its cap.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	ga := startGrant(ctx, c, "a")
	waitTimers(t, clock, 1)
	clock.timer(t, 0).fire()
	mustDecision(t, "Grant(a)", recv(t, "grant a", ga), true, "a")
	for _, id := range []string{"c", "d"} {
		res, err := c.Admit(keyA, Candidate{ExecID: id}, DefaultMaxSiblings)
		if err != nil || !res.LateLost || res.Winner != "a" {
			t.Fatalf("late Admit(%s) = %+v, %v; want LateLost winner a", id, res, err)
		}
		if _, out, w, ok := c.Outcome(id); !ok || out != OutcomeLost || w != "a" {
			t.Fatalf("Outcome(%s) = %s %s %v", id, out, w, ok)
		}
		if d := c.End(id, "never ran"); !d.Member || !d.Suppress || d.Outcome != OutcomeLost || d.Winner != "a" {
			t.Fatalf("End(late %s) = %+v", id, d)
		}
	}
	if got := lost.get(); len(got) != 1 || got[0] != "b->a" {
		t.Fatalf("OnLose calls = %v; want [b->a]", got)
	}
	d := c.End("a", "exited 0")
	if d.Suppress || d.Outcome != OutcomeWinner || d.Extra != "race_cancelled: b race_lost; c race_lost; d race_lost\n" {
		t.Fatalf("End(a) = %+v", d)
	}
}

func TestRaceGroupPreGateFailureFreesSlot(t *testing.T) {
	c := NewCoordinator(Options{Clock: &fakeClock{}})
	admit(t, c, keyA, "a", 2)
	admit(t, c, keyA, "b", 2)
	d := c.End("b", "ssh: connect refused")
	if !d.Member || !d.Suppress || d.Outcome != "" || d.Extra != "" {
		t.Fatalf("End(b) = %+v; want suppressed pre-gate failure", d)
	}
	admit(t, c, keyA, "c", 2) // failover replacement takes the freed slot
	var capErr *CapError
	if _, err := c.Admit(keyA, Candidate{ExecID: "d"}, 2); !errors.As(err, &capErr) {
		t.Fatalf("Admit(d) = %v; want CapError", err)
	}
	if _, err := c.Grant(context.Background(), "b"); !errors.Is(err, ErrUnknownSibling) {
		t.Fatalf("Grant(ended b) = %v", err)
	}
}

func TestRaceGroupSingleLiveImmediateWinAndResolution(t *testing.T) {
	clock := &fakeClock{}
	c := NewCoordinator(Options{Clock: clock})
	admit(t, c, keyA, "a", 2)
	got, err := c.Grant(context.Background(), "a")
	mustDecision(t, "Grant(a)", grantResult{got, err}, true, "a")
	if n := clock.count(); n != 0 {
		t.Fatalf("immediate win armed %d timers", n)
	}
	// A repeated grant answers the stored decision.
	got, err = c.Grant(context.Background(), "a")
	mustDecision(t, "repeat Grant(a)", grantResult{got, err}, true, "a")
	if g, out, w, ok := c.Outcome("a"); !ok || g != keyA.Group || out != OutcomeWinner || w != "a" {
		t.Fatalf("Outcome(a) = %s %s %s %v", g, out, w, ok)
	}
	d := c.End("a", "exited 0")
	if !d.Member || d.Suppress || d.Outcome != OutcomeWinner || d.Winner != "a" || d.Extra != "" {
		t.Fatalf("End(a) = %+v", d)
	}
	if again := c.End("a", "other"); again != d {
		t.Fatalf("End not idempotent: %+v vs %+v", again, d)
	}
	if _, out, _, ok := c.Outcome("a"); !ok || out != OutcomeWinner {
		t.Fatalf("post-End Outcome(a) = %s %v; want cached winner", out, ok)
	}
	var resolved *ResolvedError
	if _, err := c.Admit(keyA, Candidate{ExecID: "late"}, 2); !errors.As(err, &resolved) || !strings.Contains(err.Error(), "new race_group token") {
		t.Fatalf("Admit after resolution = %v; want ResolvedError", err)
	}
	// Session scoping: the same token under another session is independent.
	other := Key{Session: "s2", Group: keyA.Group}
	admit(t, c, other, "o1", 2)
	if _, _, _, ok := c.Outcome("o1"); !ok {
		t.Fatal("other-session sibling not a member")
	}
	if d := c.End("nobody", "x"); d.Member {
		t.Fatalf("End(non-member) = %+v", d)
	}
	if _, _, _, ok := c.Outcome("nobody"); ok {
		t.Fatal("Outcome(non-member) ok")
	}
}

func TestRaceGroupResolvedRetentionEvictsOldest(t *testing.T) {
	c := NewCoordinator(Options{Clock: &fakeClock{}, ResolvedRetention: 1})
	k1, k2 := Key{"s", "one"}, Key{"s", "two"}
	admit(t, c, k1, "a", 2)
	c.End("a", "failed")
	admit(t, c, k2, "b", 2)
	c.End("b", "failed")
	var resolved *ResolvedError
	if _, err := c.Admit(k2, Candidate{ExecID: "b2"}, 2); !errors.As(err, &resolved) {
		t.Fatalf("Admit(k2) = %v; want ResolvedError", err)
	}
	admit(t, c, k1, "a2", 2) // evicted from the bounded resolved set
}

func TestRaceGroupTieBreakLowerScoreWins(t *testing.T) {
	scores := map[string]float64{"local": 5, "remote": 1}
	for _, tc := range []struct {
		name   string
		score  func(Candidate) float64
		winner string
	}{
		{"less-congested", func(c Candidate) float64 { return scores[c.Profile] }, "b"},
		{"equal-earliest", nil, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := &fakeClock{}
			var lost loseLog
			c := NewCoordinator(Options{Clock: clock, Score: tc.score, OnLose: lost.record})
			if _, err := c.Admit(keyA, Candidate{ExecID: "a", Profile: "local"}, 2); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Admit(keyA, Candidate{ExecID: "b", Profile: "remote"}, 2); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			ga := startGrant(ctx, c, "a")
			waitTimers(t, clock, 1)
			if d := clock.timer(t, 0).d; d != TieBreakWindow {
				t.Fatalf("window = %v; want %v", d, TieBreakWindow)
			}
			// The second request closes the window early: no fire needed.
			gb := startGrant(ctx, c, "b")
			ra, rb := recv(t, "grant a", ga), recv(t, "grant b", gb)
			mustDecision(t, "Grant(a)", ra, tc.winner == "a", tc.winner)
			mustDecision(t, "Grant(b)", rb, tc.winner == "b", tc.winner)
			wstestutil.Wait(t, "window timer stopped", func() (bool, string) {
				return clock.timer(t, 0).isStopped(), "timer still armed"
			})
			if got := lost.get(); len(got) != 0 {
				t.Fatalf("OnLose called for requesters: %v", got)
			}
			loser := "a"
			if tc.winner == "a" {
				loser = "b"
			}
			if _, out, w, _ := c.Outcome(loser); out != OutcomeLost || w != tc.winner {
				t.Fatalf("Outcome(%s) = %s %s", loser, out, w)
			}
			if d := c.End(loser, "cancelled"); !d.Suppress || d.Outcome != OutcomeLost || d.Winner != tc.winner {
				t.Fatalf("End(loser) = %+v", d)
			}
		})
	}
}

func TestRaceGroupWindowExpiryLosesPendingSibling(t *testing.T) {
	clock := &fakeClock{}
	var c *Coordinator
	var lost loseLog
	reentered := make(chan string, 4)
	c = NewCoordinator(Options{Clock: clock, OnLose: func(id, winner string) {
		lost.record(id, winner)
		// Re-entering the coordinator proves OnLose runs outside its lock.
		_, out, _, _ := c.Outcome(id)
		reentered <- out
	}})
	admit(t, c, keyA, "a", 3)
	admit(t, c, keyA, "b", 3)
	admit(t, c, keyA, "c", 3)
	if d := c.End("c", "exited with code 3"); !d.Suppress {
		t.Fatalf("End(c) = %+v", d)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	ga := startGrant(ctx, c, "a")
	waitTimers(t, clock, 1)
	clock.timer(t, 0).fire()
	mustDecision(t, "Grant(a)", recv(t, "grant a", ga), true, "a")
	if out := recv(t, "OnLose re-entry", reentered); out != OutcomeLost {
		t.Fatalf("Outcome in OnLose = %q", out)
	}
	if got := lost.get(); len(got) != 1 || got[0] != "b->a" {
		t.Fatalf("OnLose calls = %v; want exactly [b->a]", got)
	}
	got, err := c.Grant(ctx, "b")
	mustDecision(t, "Grant(lost b)", grantResult{got, err}, false, "a")
	d := c.End("a", "exited 0")
	if d.Suppress || d.Extra != "race_cancelled: b race_lost; c failed (exited with code 3)\n" {
		t.Fatalf("End(a) = %+v", d)
	}
	// The group is resolved; the lost sibling's late End still suppresses.
	if d := c.End("b", "cancelled"); !d.Member || !d.Suppress || d.Outcome != OutcomeLost || d.Winner != "a" {
		t.Fatalf("End(b) after resolution = %+v", d)
	}
	if got := lost.get(); len(got) != 1 {
		t.Fatalf("OnLose calls after resolution = %v", got)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.execs) != 0 || len(c.groups) != 0 {
		t.Fatalf("state leaked: execs=%d groups=%d", len(c.execs), len(c.groups))
	}
}

func TestRaceGroupGrantUnknownSibling(t *testing.T) {
	c := NewCoordinator(Options{Clock: &fakeClock{}})
	if _, err := c.Grant(context.Background(), "ghost"); !errors.Is(err, ErrUnknownSibling) {
		t.Fatalf("Grant(ghost) = %v", err)
	}
}

func TestRaceGroupGrantCancelWithdraws(t *testing.T) {
	clock := &fakeClock{}
	c := NewCoordinator(Options{Clock: clock})
	admit(t, c, keyA, "a", 2)
	admit(t, c, keyA, "b", 2)
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	ctx, cancel := context.WithCancel(waitCtx)
	ga := startGrant(ctx, c, "a")
	waitRequesting(t, c, "a")
	cancel()
	if r := recv(t, "withdrawn grant", ga); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("withdrawn Grant(a) = %+v, %v", r.d, r.err)
	}
	if _, out, _, ok := c.Outcome("a"); !ok || out != "" {
		t.Fatalf("withdrawn a: Outcome = %q %v; want live", out, ok)
	}
	// The window closes with no requesters: no decision.
	clock.timer(t, 0).fire()
	wstestutil.Wait(t, "empty round abandoned", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		g := c.groups[keyA]
		return g != nil && g.round == nil && g.winner == "", "round still open"
	})
	// The next request starts a fresh round; b's request closes it early.
	gb := startGrant(waitCtx, c, "b")
	waitTimers(t, clock, 2)
	ga = startGrant(waitCtx, c, "a")
	mustDecision(t, "Grant(b)", recv(t, "grant b", gb), true, "b")
	mustDecision(t, "Grant(a)", recv(t, "grant a", ga), false, "b")
}

func TestRaceGroupRequesterEndsBeforeDecision(t *testing.T) {
	clock := &fakeClock{}
	c := NewCoordinator(Options{Clock: clock})
	admit(t, c, keyA, "a", 2)
	admit(t, c, keyA, "b", 2)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	ga := startGrant(ctx, c, "a")
	waitRequesting(t, c, "a")
	if d := c.End("a", "killed"); !d.Suppress || d.Outcome != "" {
		t.Fatalf("End(requesting a) = %+v", d)
	}
	if r := recv(t, "ended requester", ga); !errors.Is(r.err, ErrUnknownSibling) {
		t.Fatalf("Grant(a) after End = %+v, %v", r.d, r.err)
	}
	got, err := c.Grant(ctx, "b")
	mustDecision(t, "Grant(b)", grantResult{got, err}, true, "b")
	if d := c.End("b", "exited 0"); d.Extra != "race_cancelled: a failed (killed)\n" {
		t.Fatalf("End(b) = %+v", d)
	}
}

func TestRaceGroupEndClosesWindowEarly(t *testing.T) {
	clock := &fakeClock{}
	c := NewCoordinator(Options{Clock: clock})
	admit(t, c, keyA, "a", 2)
	admit(t, c, keyA, "b", 2)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	ga := startGrant(ctx, c, "a")
	waitRequesting(t, c, "a")
	c.End("b", "bootstrap failed") // the only remaining live sibling is requesting
	mustDecision(t, "Grant(a)", recv(t, "grant a", ga), true, "a")
}

func TestRaceGroupAllFailSingleNotice(t *testing.T) {
	c := NewCoordinator(Options{Clock: &fakeClock{}})
	admit(t, c, keyA, "a", 2)
	admit(t, c, keyA, "b", 2)
	first := c.End("a", "ssh: connect refused")
	if !first.Member || !first.Suppress || first.Extra != "" {
		t.Fatalf("End(a) = %+v", first)
	}
	last := c.End("b", "exited with code 3\nstderr tail")
	want := "race_failed: all 2 siblings failed before acquiring: a (ssh: connect refused); b (exited with code 3 stderr tail)\n"
	if !last.Member || last.Suppress || last.Outcome != "" || last.Extra != want {
		t.Fatalf("End(b) = %+v; want Extra %q", last, want)
	}
	if c.End("a", "again") != first || c.End("b", "again") != last {
		t.Fatal("End not idempotent")
	}
	var resolved *ResolvedError
	if _, err := c.Admit(keyA, Candidate{ExecID: "c"}, 2); !errors.As(err, &resolved) {
		t.Fatalf("Admit after all-fail = %v", err)
	}
}

func TestRaceGroupWindowBound(t *testing.T) {
	if TieBreakWindow > 250*time.Millisecond {
		t.Fatalf("TieBreakWindow %v exceeds 250ms", TieBreakWindow)
	}
	for in, want := range map[time.Duration]time.Duration{0: TieBreakWindow, 50 * time.Millisecond: 50 * time.Millisecond, time.Second: 250 * time.Millisecond} {
		if got := NewCoordinator(Options{Window: in}).window; got != want {
			t.Fatalf("window(%v) = %v; want %v", in, got, want)
		}
	}
	if LostNotice("x1") != "race_lost: winner=x1" {
		t.Fatalf("LostNotice = %q", LostNotice("x1"))
	}
}
