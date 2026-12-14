package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestAuthRefreshRejectsBadRequestsAndIgnoresSettledSessions: an unknown
// mode or a negative confirmation is a bad request; any mode on a lead that
// needs no refresh changes nothing.
func TestAuthRefreshRejectsBadRequestsAndIgnoresSettledSessions(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	for _, tc := range []struct {
		mode      string
		confirmed int
	}{{"restart", 0}, {"", 0}, {authRefreshNow, -1}} {
		if _, err := l.r.AuthRefresh(l.id, tc.mode, tc.confirmed); requestStatus(err) != http.StatusBadRequest {
			t.Fatalf("AuthRefresh(%q, %d) = %v, want a bad request", tc.mode, tc.confirmed, err)
		}
	}
	if _, err := l.r.AuthRefresh("nosuchconversation", authRefreshNow, 0); err == nil {
		t.Fatal("an unknown conversation refreshes")
	}
	for _, mode := range []string{authRefreshNow, authRefreshInterrupt, authRefreshQueue, authRefreshCancel} {
		if st := l.refresh(mode, 0); st.AuthRefreshQueued || st.CredentialStale || !st.Process {
			t.Fatalf("%s on a fresh lead: %+v", mode, st)
		}
	}
	if l.starts() != 1 || l.queued() {
		t.Fatalf("a lead needing no refresh restarted: starts %d, queued %v", l.starts(), l.queued())
	}
}

// TestAuthRefreshDuringATurn: while a turn runs, now is refused as busy and
// interrupt restarts at once; queue restarts exactly once when the turn
// ends, cleanly or with an error, and a repeated queue adds nothing.
func TestAuthRefreshDuringATurn(t *testing.T) {
	t.Parallel()
	t.Run("now conflicts and interrupt restarts", func(t *testing.T) {
		t.Parallel()
		l := newAuthRefreshLead(t, nil)
		l.r.AccountSignedIn(BackendClaude, "default")
		l.startTurn("work")
		_, err := l.r.AuthRefresh(l.id, authRefreshNow, 0)
		if !isConflict(err) || !strings.Contains(err.Error(), "conversation_busy") || l.starts() != 1 {
			t.Fatalf("now during a turn = %v, starts %d", err, l.starts())
		}
		st := l.refresh(authRefreshInterrupt, 0)
		if l.starts() != 2 || st.CredentialStale || !st.Process || st.AuthRefreshQueued || l.startGen() != 1 {
			t.Fatalf("interrupt: starts %d, state %+v", l.starts(), st)
		}
	})
	for _, tc := range []struct{ name, turnErr string }{{"clean end", ""}, {"error end", "boom"}} {
		t.Run("queue fires once at the "+tc.name, func(t *testing.T) {
			t.Parallel()
			l := newAuthRefreshLead(t, nil)
			l.r.AccountSignedIn(BackendClaude, "default")
			l.startTurn("work")
			for i := 0; i < 2; i++ {
				if st := l.refresh(authRefreshQueue, 0); !st.AuthRefreshQueued || !st.CredentialStale || l.starts() != 1 {
					t.Fatalf("queue %d: %+v, starts %d", i, st, l.starts())
				}
			}
			if meta, ok := l.r.SessionMeta(l.id); !ok || !meta.AuthRefreshQueued {
				t.Fatalf("session meta while queued = %+v (%v)", meta, ok)
			}
			l.endTurn(tc.turnErr)
			if st := l.state(); l.starts() != 2 || st.AuthRefreshQueued || st.CredentialStale || !st.Process || l.queued() || l.startGen() != 1 {
				t.Fatalf("after the turn end: starts %d, state %+v", l.starts(), st)
			}
			// The refreshed process runs its turns without another restart.
			l.startTurn("next")
			l.endTurn("")
			l.refresh(authRefreshNow, 0)
			l.refresh(authRefreshQueue, 0)
			if l.starts() != 2 || l.queued() {
				t.Fatalf("a settled refresh restarted again: starts %d, queued %v", l.starts(), l.queued())
			}
		})
	}
}

// TestAuthRefreshQueueWaitsForBackgroundTasks: a queued refresh on an idle
// lead with a background task holds until the task list empties, then
// restarts once; a direct refresh needs every running task confirmed.
func TestAuthRefreshQueueWaitsForBackgroundTasks(t *testing.T) {
	t.Parallel()
	one, none := 1, 0
	t.Run("queue", func(t *testing.T) {
		t.Parallel()
		l := newAuthRefreshLead(t, nil)
		l.emit(Event{BackgroundTasks: &one})
		eventually(t, "the background task", func() bool { return l.state().BackgroundTasks == 1 })
		l.r.AccountSignedIn(BackendClaude, "default")
		// The queue call ran restartIfDue in the loop and found no idle point.
		if st := l.refresh(authRefreshQueue, 0); !st.AuthRefreshQueued || l.starts() != 1 {
			t.Fatalf("queued behind a task: %+v, starts %d", st, l.starts())
		}
		l.emit(Event{BackgroundTasks: &none})
		wstestutil.Wait(t, "the restart once the task ended", func() (bool, string) {
			n := l.starts()
			return n == 2, fmt.Sprintf("starts=%d", n)
		})
		// Causal barrier: startLead increments starts() inside startBackend before
		// setStatus and authRefreshLaunched settle the conversation state.
		l.inLoop(func(*conv) {})
		if st := l.state(); l.starts() != 2 || st.AuthRefreshQueued || st.CredentialStale || !st.Process || l.queued() {
			t.Fatalf("after the task ended: starts %d, %+v", l.starts(), st)
		}
	})
	t.Run("now", func(t *testing.T) {
		t.Parallel()
		l := newAuthRefreshLead(t, nil)
		l.emit(Event{BackgroundTasks: &one})
		eventually(t, "the background task", func() bool { return l.state().BackgroundTasks == 1 })
		l.r.AccountSignedIn(BackendClaude, "default")
		for _, mode := range []string{authRefreshNow, authRefreshInterrupt} {
			_, err := l.r.AuthRefresh(l.id, mode, 0)
			if !isConflict(err) || !strings.Contains(err.Error(), "background_tasks_unconfirmed") || l.starts() != 1 {
				t.Fatalf("%s with an unconfirmed task = %v, starts %d", mode, err, l.starts())
			}
		}
		if st := l.refresh(authRefreshNow, 1); l.starts() != 2 || st.CredentialStale || !st.Process {
			t.Fatalf("now with the task confirmed: starts %d, state %+v", l.starts(), st)
		}
	})
}

// TestAuthRefreshCancelDropsQueuedRefresh: a cancelled queue does not
// restart at the turn end, and the session stays stale for the card.
func TestAuthRefreshCancelDropsQueuedRefresh(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	l.r.AccountSignedIn(BackendClaude, "default")
	l.startTurn("work")
	l.refresh(authRefreshQueue, 0)
	for i := 0; i < 2; i++ {
		if st := l.refresh(authRefreshCancel, 0); st.AuthRefreshQueued || !st.CredentialStale {
			t.Fatalf("cancel %d: %+v", i, st)
		}
	}
	l.endTurn("")
	if st := l.state(); l.starts() != 1 || !st.CredentialStale || st.AuthRefreshQueued || l.queued() {
		t.Fatalf("after a cancelled queue's turn end: starts %d, state %+v", l.starts(), st)
	}
}

// TestAuthRefreshStoppedLoginFailureStartsFresh: a lead whose process
// stopped after a login failure starts at once on queue, and the fresh
// launch settles both the failure and the request.
func TestAuthRefreshStoppedLoginFailureStartsFresh(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	l.startTurn("work")
	l.emit(Event{Alert: &wslive.Notice{Kind: wslive.NoticeLogin, Text: "Not logged in"}})
	l.endTurn("Not logged in")
	stopConvProcess(t, l.r, l.id)
	if st := l.state(); st.Process || st.Failure == nil || st.Failure.Kind != wslive.NoticeLogin {
		t.Fatalf("a stopped lead after a login failure: %+v", st)
	}
	st := l.refresh(authRefreshQueue, 0)
	if l.starts() != 2 || !st.Process || st.Failure != nil || st.AuthRefreshQueued || l.queued() {
		t.Fatalf("queue on a stopped lead: starts %d, state %+v", l.starts(), st)
	}
}

// TestAuthRefreshFailedRestartKeepsTheRequest: a queued restart whose start
// fails leaves no process and keeps the request; the next start settles it,
// delivers the next input once and restarts nothing more.
func TestAuthRefreshFailedRestartKeepsTheRequest(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	l.r.AccountSignedIn(BackendClaude, "default")
	l.startTurn("work")
	l.refresh(authRefreshQueue, 0)
	l.b.mu.Lock()
	l.b.failStartAt = 2
	l.b.mu.Unlock()
	l.endTurn("")
	if st := l.state(); st.Process || st.Error == "" || st.AuthRefreshQueued || !l.queued() || l.starts() != 1 {
		t.Fatalf("after the failed restart: state %+v, queued %v, starts %d", st, l.queued(), l.starts())
	}
	l.b.mu.Lock()
	l.b.failStartAt = 0
	l.b.mu.Unlock()
	if _, err := l.r.Send(l.id, "after the failure"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the next start", func() bool { return l.starts() == 2 && l.state().Process })
	eventually(t, "its input", func() bool { sends, _ := l.b.latest().sent(); return len(sends) == 1 })
	if st := l.state(); st.AuthRefreshQueued || st.CredentialStale || l.queued() || l.startGen() != 1 {
		t.Fatalf("after the next start: %+v, queued %v", st, l.queued())
	}
	l.emit(Event{TurnStart: true})
	eventually(t, "the turn to open", l.turnOpen)
	l.endTurn("")
	if sends, _ := l.b.latest().sent(); l.starts() != 2 || len(sends) != 1 || !strings.Contains(sends[0], "after the failure") {
		t.Fatalf("starts %d, sends %q", l.starts(), sends)
	}
}

// TestAuthRefreshSettingsStopStartsOnce: a turn end whose settings change
// stops the process honors a queued refresh with exactly one start; without
// the queue the stopped process stays stopped.
func TestAuthRefreshSettingsStopStartsOnce(t *testing.T) {
	t.Parallel()
	restartOnPermission := func(opts *Options) {
		reg := opts.Backends[BackendClaude]
		reg.Lifecycle.RestartLeadOnPermissionChange = true
		opts.Backends[BackendClaude] = reg
	}
	for _, queued := range []bool{false, true} {
		name := "unqueued"
		if queued {
			name = "queued"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newAuthRefreshLead(t, restartOnPermission)
			l.r.AccountSignedIn(BackendClaude, "default")
			l.startTurn("work")
			if queued {
				l.refresh(authRefreshQueue, 0)
			}
			// A permission change during the turn applies at its end.
			l.inLoop(func(c *conv) { c.dirtyPermission = true })
			l.endTurn("")
			_, order, _ := l.b.snapshot()
			if !slices.Contains(order, "close:1") {
				t.Fatalf("the settings change stopped no process: %v", order)
			}
			st := l.state()
			if !queued {
				if l.starts() != 1 || st.Process {
					t.Fatalf("an unqueued settings stop started a process: %v, %+v", order, st)
				}
				return
			}
			if l.starts() != 2 || !st.Process || st.AuthRefreshQueued || st.CredentialStale || l.queued() {
				t.Fatalf("queued settings stop: order %v, state %+v", order, st)
			}
			l.startTurn("next")
			l.endTurn("")
			if l.starts() != 2 {
				t.Fatalf("a later turn restarted again: starts %d", l.starts())
			}
		})
	}
}

// TestAuthRefreshQuotaFailoverRestartsOnce: when the queued turn ends in a
// usage limit that fails over to another slot, the failover's start is the
// refresh: no second restart follows at the turn end or after the
// continuation turn.
func TestAuthRefreshQuotaFailoverRestartsOnce(t *testing.T) {
	t.Parallel()
	root, home := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	healthyDir := filepath.Join(t.TempDir(), "agy-healthy")
	writeTestAgyAuth(t, healthyDir, "ya29.tok-healthy")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-healthy", Harness: BackendAgy, Label: "Healthy", ConfigDir: healthyDir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	b := &wsCompactBackend{}
	runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
		opts.Now = func() time.Time { return now }
	})
	created, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
	if err != nil {
		t.Fatal(err)
	}
	l := &authRefreshLead{t: t, r: runner, b: b, id: created.ID, notes: map[string]int{}}
	settleWarmTurn(t, runner, b, l.id, "agy-auth-1")
	runner.AccountSignedIn(BackendAgy, "default")
	if !l.state().CredentialStale {
		t.Fatal("the default slot's sign-in marks the agy lead stale")
	}
	l.startTurn("do work")
	if st := l.refresh(authRefreshQueue, 0); !st.AuthRefreshQueued {
		t.Fatalf("queued: %+v", st)
	}
	l.emit(Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "HTTP 429 rate limit exceeded", ResetsAt: now.Add(3 * time.Hour).UnixMilli()}})
	l.emit(Event{TurnEnd: true, TurnError: "HTTP 429 rate limit exceeded"})
	eventually(t, "the failover start and its continuation", func() bool {
		if l.starts() != 2 {
			return false
		}
		sends, _ := b.latest().sent()
		return len(sends) == 1
	})
	waitSlotRecord(t, runner, l.id, "slot-healthy", "the failover")
	if st := l.state(); st.AuthRefreshQueued || st.CredentialStale || l.queued() || l.starts() != 2 {
		t.Fatalf("after the failover: state %+v, queued %v, starts %d", st, l.queued(), l.starts())
	}
	if !l.turnOpen() {
		l.emit(Event{TurnStart: true})
		eventually(t, "the continuation turn", l.turnOpen)
	}
	l.endTurn("")
	if l.starts() != 2 || l.queued() {
		t.Fatalf("the continuation's end restarted again: starts %d, queued %v", l.starts(), l.queued())
	}
}

// TestAuthRefreshRouteTakesTheTrustedGate: the auth-refresh route is a lead
// control write: refused from another device, strict about its body, and a
// repeated click after the refresh changes nothing.
func TestAuthRefreshRouteTakesTheTrustedGate(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	var local, own bool
	h.opts.Trusted = func(*http.Request) (bool, bool) { return local, own }
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "fine")...)
	h.idle(id)
	h.runner.AccountSignedIn(BackendClaude, "default")
	if !h.state(id).CredentialStale {
		t.Fatal("the sign-in marks the lead stale")
	}
	path := "/agents/" + id + "/auth-refresh"
	local, own = false, true
	if r := h.route(localBrowser, http.MethodPost, path, map[string]any{"mode": "now"}); r.status != http.StatusNotFound || h.holders.opCount("launch") != 1 {
		t.Fatalf("auth-refresh from another device = %d %s, holder calls %v", r.status, r.body, h.holders.opList())
	}
	local, own = true, true
	for _, body := range []any{map[string]any{"mode": "later"}, map[string]any{"mode": "now", "force": true}, map[string]any{"mode": "now", "confirmed_background_tasks": -1}} {
		if r := h.route(localBrowser, http.MethodPost, path, body); r.status != http.StatusBadRequest || h.holders.opCount("launch") != 1 {
			t.Fatalf("auth-refresh %v = %d %s, holder calls %v", body, r.status, r.body, h.holders.opList())
		}
	}
	r := h.route(localBrowser, http.MethodPost, path, map[string]any{"mode": "now", "confirmed_background_tasks": 0})
	st := decodeState(t, r)
	if r.status != http.StatusOK || st.CredentialStale || !st.Process || h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("auth-refresh = %d %s, holder calls %v", r.status, r.body, h.holders.opList())
	}
	if r := h.route(localBrowser, http.MethodPost, path, map[string]any{"mode": "now"}); r.status != http.StatusOK || h.holders.opCount("launch") != 2 {
		t.Fatalf("a repeated click = %d %s, holder calls %v", r.status, r.body, h.holders.opList())
	}
}

// authRefreshIdleChild is a Claude worker whose first turn ended with its
// process resident (with tasks background tasks still running); its idle
// timer is long, so only the test's actions stop it.
func authRefreshIdleChild(t *testing.T, tasks int) (h *leadHarness, id, holder string) {
	t.Helper()
	h, got := workerRecoveryHarness(t, BackendClaude, true)
	id, holder = spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	c := h.runner.conv(id)
	c.do(func() { c.idleAfter = time.Hour })
	var lines []string
	if tasks > 0 {
		lines = append(lines, tasksLine(tasks))
	}
	h.holders.out(holder, append(lines, replyLine("u1", "first result"), resultLine(), stateLine(HarnessIdle))...)
	eventually(t, "the child's first turn to end", func() bool {
		turn, proc, bg := true, false, -1
		c.do(func() { turn, proc, bg = c.turn, c.proc != nil, c.bgTasks })
		return !turn && proc && bg == tasks
	})
	if tasks == 0 {
		eventually(t, "the child's report", func() bool { return len(got.list()) == 1 })
	}
	return h, id, holder
}

// tokenInputs counts, per holder, the user inputs that carry token.
func tokenInputs(h *leadHarness, token string) map[string]int {
	h.holders.mu.Lock()
	ids := slices.Clone(h.holders.order)
	h.holders.mu.Unlock()
	out := map[string]int{}
	for _, id := range ids {
		for _, line := range h.holders.inputs(id, "user") {
			if strings.Contains(line, token) {
				out[id]++
			}
		}
	}
	return out
}

func childStale(h *leadHarness, id string) (stale bool, gen uint64) {
	c := h.runner.conv(id)
	c.do(func() { stale, gen = c.credentialStaleLocked(), c.startCredGen })
	return stale, gen
}

// TestAuthRefreshRecyclesIdleStaleChildBeforeItsInput: an idle reusable
// child whose resident process predates its slot's sign-in restarts before
// the next input reaches it, and the restart's own kick delivers that input
// exactly once, to the new process.
func TestAuthRefreshRecyclesIdleStaleChildBeforeItsInput(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 0)
	if _, err := h.runner.AuthRefresh(id, authRefreshNow, 0); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("auth refresh on a child = %v, want a bad request", err)
	}
	h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
	if stale, _ := childStale(h, id); !stale {
		t.Fatal("the sign-in marks the idle child stale")
	}
	const token = "auth-refresh-recycle-7f3a"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the recycle", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	var next string
	eventually(t, "the new holder", func() bool { next = h.record(id).HolderID; return next != "" && next != holder })
	eventually(t, "the input on the new process", func() bool { return tokenInputs(h, token)[next] == 1 })
	h.sync(id, next)
	if got := tokenInputs(h, token); len(got) != 1 || got[next] != 1 {
		t.Fatalf("the input reached %v, want once on %s", got, next)
	}
	if stale, gen := childStale(h, id); stale || gen != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("after the recycle: stale %v, generation %d, holder calls %v", stale, gen, h.holders.opList())
	}
}

// TestAuthRefreshKeepsBusyStaleChildProcess: a stale child that is not
// idle (a background task runs) keeps its process; the input goes to it.
func TestAuthRefreshKeepsBusyStaleChildProcess(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 1)
	h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
	const token = "auth-refresh-busy-child-91c2"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the input on the running process", func() bool { return tokenInputs(h, token)[holder] == 1 })
	h.quiesce(id)
	if stale, _ := childStale(h, id); !stale || h.holders.opCount("stop") != 0 || h.holders.opCount("launch") != 1 {
		t.Fatalf("a busy child was recycled: stale %v, holder calls %v", stale, h.holders.opList())
	}
}

// TestAuthRefreshChildRecycleStartErrorDispatchesNothing: a recycle whose
// start fails sends the input nowhere; the next start delivers it once.
func TestAuthRefreshChildRecycleStartErrorDispatchesNothing(t *testing.T) {
	h, id, holder := authRefreshIdleChild(t, 0)
	h.runner.AccountSignedIn(BackendClaude, h.record(id).AccountSlotID)
	h.holders.set(func() { h.holders.spawnErr = errors.New("spawn refused") })
	const token = "auth-refresh-failed-recycle-5d0e"
	if _, err := h.runner.Deliver(id, Delivery{Text: token}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failed recycle", func() bool {
		st := h.state(id)
		return h.holders.opCount("stop "+holder) == 1 && !st.Process && st.Error != ""
	})
	h.quiesce(id)
	if got := tokenInputs(h, token); len(got) != 0 {
		t.Fatalf("a failed recycle dispatched the input: %v", got)
	}
	h.holders.set(func() { h.holders.spawnErr = nil })
	const second = "auth-refresh-after-failure-6b1f"
	if _, err := h.runner.Deliver(id, Delivery{Text: second}); err != nil {
		t.Fatal(err)
	}
	var next string
	eventually(t, "both inputs on one new process", func() bool {
		a, b := tokenInputs(h, token), tokenInputs(h, second)
		for holderID, n := range a {
			if n == 1 && b[holderID] == 1 && holderID != holder {
				next = holderID
				return true
			}
		}
		return false
	})
	eventually(t, "the new holder on the record", func() bool { return h.record(id).HolderID == next && h.state(id).Process })
	h.sync(id, next)
	if a, b := tokenInputs(h, token), tokenInputs(h, second); len(a) != 1 || a[next] != 1 || len(b) != 1 || b[next] != 1 {
		t.Fatalf("inputs after the next start: %v, %v", a, b)
	}
	if stale, _ := childStale(h, id); stale {
		t.Fatal("the next start is fresh")
	}
}
