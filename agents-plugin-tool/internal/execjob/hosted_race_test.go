package execjob

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// raceTestClock is a deterministic wslockremote.TimerClock for the
// race_group tie-break window: its timers fire only when a test fires them.
type raceTestClock struct {
	mu     sync.Mutex
	timers []*raceTestTimer
}

type raceTestTimer struct {
	ch      chan time.Time
	mu      sync.Mutex
	stopped bool
}

var _ wslockremote.TimerClock = (*raceTestClock)(nil)

func (c *raceTestClock) Now() time.Time { return time.Unix(0, 0) }

func (c *raceTestClock) NewTicker(time.Duration) wslockremote.Ticker {
	panic("raceTestClock: NewTicker is not used by the race_group window")
}

func (c *raceTestClock) NewTimer(time.Duration) wslockremote.Timer {
	t := &raceTestTimer{ch: make(chan time.Time, 1)}
	c.mu.Lock()
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	return t
}

func (c *raceTestClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// fire fires the n-th window timer (1-based) once it is armed.
func (c *raceTestClock) fire(t *testing.T, n int) {
	t.Helper()
	wstestutil.Wait(t, "race_group window timer armed", func() (bool, string) {
		return c.count() >= n, fmt.Sprintf("timers armed: %d", c.count())
	})
	c.mu.Lock()
	timer := c.timers[n-1]
	c.mu.Unlock()
	timer.ch <- time.Unix(0, 0)
}

func (t *raceTestTimer) C() <-chan time.Time { return t.ch }

func (t *raceTestTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (t *raceTestTimer) Reset(time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = false
	return false
}

// newRaceFixture is a Hosted whose race_group window runs on a fake clock,
// with a lock controller configured and a fake lock projection.
func newRaceFixture(t *testing.T) (*hostedFixture, *raceTestClock) {
	t.Helper()
	clock := &raceTestClock{}
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: t.TempDir(), raceClock: clock}
	fx.open(time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
	fx.h.opts.Locks = &testLockProjector{}
	return fx, clock
}

func raceLaunch(t *testing.T, fx *hostedFixture, async bool, spec LockSpec) (HostedView, error) {
	t.Helper()
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fx.launch(context.Background(), nil, HostedLaunch{Tool: "exec.locked", Argv: []string{payload, "payload"}, Environ: os.Environ(), Async: async, Lock: &spec})
}

func mustRaceLaunch(t *testing.T, fx *hostedFixture, group string) HostedView {
	t.Helper()
	v, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: group})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func raceTokenOf(fx *hostedFixture, id string) string {
	fx.h.mu.Lock()
	defer fx.h.mu.Unlock()
	if j := fx.h.jobs[id]; j != nil {
		return j.raceToken
	}
	return ""
}

func raceServerAddr(fx *hostedFixture) string {
	fx.h.race.srvMu.Lock()
	defer fx.h.race.srvMu.Unlock()
	if fx.h.race.server == nil {
		return ""
	}
	return fx.h.race.server.Address()
}

type raceGrantResult struct {
	d   wsracegroup.Decision
	err error
}

// startRaceResolve asks the daemon's resolver for id's grant, as its lock
// controller does at its gate.
func startRaceResolve(fx *hostedFixture, id string) <-chan raceGrantResult {
	token := raceTokenOf(fx, id)
	ch := make(chan raceGrantResult, 1)
	go func() {
		d, err := fx.h.raceResolve(context.Background(), token)
		ch <- raceGrantResult{d, err}
	}()
	return ch
}

func recvRace[T any](t *testing.T, what string, ch <-chan T) T {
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

func waitRaceTerminal(t *testing.T, fx *hostedFixture, id string) HostedView {
	t.Helper()
	var v HostedView
	wstestutil.Wait(t, id+" terminal", func() (bool, string) {
		var err error
		v, err = fx.h.Get("lead", id)
		return err == nil && v.Terminal(), fmt.Sprintf("view=%+v err=%v", v.HostedJobRow, err)
	})
	return v
}

func raceNoticeFor(fx *hostedFixture, id string) []execNotice {
	var out []execNotice
	for _, n := range fx.sessions.noticeList() {
		if strings.Contains(n.text, id) {
			out = append(out, n)
		}
	}
	return out
}

// raceNoNoticeOwed checks, under h.mu, that id's terminal transition owes
// neither a completion notice nor a stop notice: the state every notice
// delivery starts from.
func raceNoNoticeOwed(t *testing.T, fx *hostedFixture, id string) {
	t.Helper()
	fx.h.mu.Lock()
	defer fx.h.mu.Unlock()
	j := fx.h.jobs[id]
	if j == nil {
		t.Fatalf("%s not retained", id)
	}
	if j.row.Notice == NoticePending || j.row.Notice == NoticeDelivered || j.stopOwed || j.stopIntent {
		t.Fatalf("%s owes a notice: notice=%q stopOwed=%v stopIntent=%v", id, j.row.Notice, j.stopOwed, j.stopIntent)
	}
}

func TestRaceGroupEnvelopeRejections(t *testing.T) {
	for _, tc := range []struct {
		name  string
		async bool
		spec  LockSpec
		want  string
	}{
		{"async_omitted", false, LockSpec{Lane: "build", RaceGroup: "g"}, "race_group requires async: true"},
		{"hold", true, LockSpec{Profile: "builder", Mode: wslockremote.ModeHold, Lane: "build", RaceGroup: "g"}, `race_group forbids mode "hold"`},
		{"invalid_token", true, LockSpec{Lane: "build", RaceGroup: "bad token"}, "race_group must be 1-64 characters"},
		{"max_below", true, LockSpec{Lane: "build", RaceGroup: "g", RaceGroupMax: 1}, "race_group cap must be from 2 to 4"},
		{"max_above", true, LockSpec{Lane: "build", RaceGroup: "g", RaceGroupMax: 5}, "race_group cap must be from 2 to 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, _ := newRaceFixture(t)
			_, err := raceLaunch(t, fx, tc.async, tc.spec)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "race_group") {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
			fx.h.mu.Lock()
			jobs := len(fx.h.jobs)
			fx.h.mu.Unlock()
			if jobs != 0 || len(fx.sessions.approvals) != 0 || raceServerAddr(fx) != "" {
				t.Fatalf("rejected envelope reached admission: jobs=%d approvals=%d", jobs, len(fx.sessions.approvals))
			}
		})
	}
}

func TestRaceGroupArgvCarriesGrantEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec LockSpec
	}{
		{"local", LockSpec{Lane: "build", RaceGroup: "argv"}},
		{"remote", LockSpec{Profile: "builder", Lane: "build", RaceGroup: "argv"}},
		{"plain", LockSpec{Lane: "build"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, _ := newRaceFixture(t)
			v, err := raceLaunch(t, fx, true, tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			argv := fx.holders.spawnOf(v.HolderID).Argv
			sep := slices.Index(argv, "--")
			if len(argv) == 0 || argv[0] != "/native/ws-mcp" || sep < 0 {
				t.Fatalf("argv=%q", argv)
			}
			if tc.spec.RaceGroup == "" {
				if slices.Contains(argv, "--race-address") || slices.Contains(argv, "--race-token") || raceServerAddr(fx) != "" {
					t.Fatalf("plain lock argv=%q server=%q", argv, raceServerAddr(fx))
				}
				return
			}
			token := raceTokenOf(fx, v.ID)
			if raw, err := hex.DecodeString(token); err != nil || len(token) < 32 || len(raw) != raceTokenBytes {
				t.Fatalf("token=%q err=%v", token, err)
			}
			want := []string{"--race-address", raceServerAddr(fx), "--race-token", token}
			if sep < 4 || !slices.Equal(argv[sep-4:sep], want) || slices.Index(argv, "--race-token") > sep {
				t.Fatalf("argv=%q want %q before --", argv, want)
			}
			if tc.spec.Profile != "" && !slices.Contains(argv[:sep], "--profile") {
				t.Fatalf("remote argv=%q", argv)
			}
			if v.RaceGroup != "argv" {
				t.Fatalf("view=%+v", v.HostedJobRow)
			}
			if stored, ok := fx.store.row(v.ID); !ok || stored.RaceGroup != "argv" {
				t.Fatalf("stored=%+v", stored)
			}
		})
	}
}

func TestRaceGroupCapRejection(t *testing.T) {
	for _, tc := range []struct {
		name string
		max  int
		cap  int
	}{
		{"default", 0, wsracegroup.DefaultMaxSiblings},
		{"max3", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, _ := newRaceFixture(t)
			spec := LockSpec{Lane: "build", RaceGroup: "cap", RaceGroupMax: tc.max}
			for i := 0; i < tc.cap; i++ {
				if _, err := raceLaunch(t, fx, true, spec); err != nil {
					t.Fatalf("sibling %d: %v", i, err)
				}
			}
			fx.sessions.mu.Lock()
			approvals := len(fx.sessions.approvals)
			fx.sessions.mu.Unlock()
			_, err := raceLaunch(t, fx, true, spec)
			var capErr *wsracegroup.CapError
			if !errors.As(err, &capErr) || capErr.Max != tc.cap || !strings.Contains(err.Error(), "race_group") {
				t.Fatalf("err=%v", err)
			}
			fx.sessions.mu.Lock()
			after := len(fx.sessions.approvals)
			fx.sessions.mu.Unlock()
			fx.h.mu.Lock()
			jobs, reserved := len(fx.h.jobs), len(fx.h.race.reserved)
			fx.h.mu.Unlock()
			if jobs != tc.cap || reserved != 0 || after != approvals {
				t.Fatalf("jobs=%d reserved=%d approvals %d->%d", jobs, reserved, approvals, after)
			}
			// Another group of the same owner is independent.
			if _, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "other"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestRaceGroupOnLoseStopsQueuedSiblingAndLateSiblingAtCap: a grant to one
// sibling stops the still-queued other with a non-user stop (lock_outcome
// cancelled, race_lost notice, no mail), and a sibling arriving while the
// group is still at cap is recorded race_lost without a holder or mail.
func TestRaceGroupOnLoseStopsQueuedSiblingAndLateSiblingAtCap(t *testing.T) {
	fx, clock := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "g")
	b := mustRaceLaunch(t, fx, "g")
	if b.LockState != "queued" {
		t.Fatalf("b=%+v", b)
	}
	release := make(chan struct{})
	stopping := make(chan string, 4)
	fx.holders.mu.Lock()
	fx.holders.beforeStop = func(id string) {
		stopping <- id
		if id == b.HolderID {
			<-release
		}
	}
	fx.holders.mu.Unlock()

	grant := startRaceResolve(fx, a.ID)
	clock.fire(t, 1)
	if got := recvRace(t, "a's grant", grant); got.err != nil || !got.d.Win || got.d.Winner != a.ID {
		t.Fatalf("grant=%+v", got)
	}
	if id := recvRace(t, "b's OnLose stop", stopping); id != b.HolderID {
		t.Fatalf("stopped holder %s, want %s", id, b.HolderID)
	}
	// b's stop is held in flight: the group is still at its cap of 2.
	if v, err := fx.h.Get("lead", a.ID); err != nil || v.RaceOutcome != wsracegroup.OutcomeWinner {
		t.Fatalf("a=%+v err=%v", v.HostedJobRow, err)
	}
	if v, err := fx.h.Get("lead", b.ID); err != nil || v.Terminal() || v.RaceOutcome != wsracegroup.OutcomeLost || !strings.Contains(v.LockNotice, wsracegroup.LostNotice(a.ID)) {
		t.Fatalf("b=%+v err=%v", v.HostedJobRow, err)
	}

	fx.holders.mu.Lock()
	launched := len(fx.holders.launched)
	fx.holders.mu.Unlock()
	c, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "g"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Outcome != OutcomeAsync || c.State != HostedStopped || c.HolderID != "" || c.RaceOutcome != wsracegroup.OutcomeLost || c.LockOutcome != wslock.OutcomeCancelled || !strings.Contains(c.LockNotice, wsracegroup.LostNotice(a.ID)) {
		t.Fatalf("late sibling=%+v", c.HostedJobRow)
	}
	fx.holders.mu.Lock()
	launchedAfter := len(fx.holders.launched)
	fx.holders.mu.Unlock()
	if launchedAfter != launched {
		t.Fatalf("late sibling launched a holder: %d -> %d", launched, launchedAfter)
	}
	if stored, ok := fx.store.row(c.ID); !ok || stored.Notice != NoticeSuppressed || stored.RaceOutcome != wsracegroup.OutcomeLost || stored.LockOutcome != wslock.OutcomeCancelled || stored.RaceGroup != "g" {
		t.Fatalf("stored late sibling=%+v", stored)
	}
	raceNoNoticeOwed(t, fx, c.ID)

	close(release)
	bv := waitRaceTerminal(t, fx, b.ID)
	if bv.LockOutcome != wslock.OutcomeCancelled || bv.RaceOutcome != wsracegroup.OutcomeLost || !strings.Contains(bv.LockNotice, wsracegroup.LostNotice(a.ID)) {
		t.Fatalf("loser=%+v", bv.HostedJobRow)
	}
	if stored, ok := fx.store.row(b.ID); !ok || stored.RaceOutcome != wsracegroup.OutcomeLost || stored.LockOutcome != wslock.OutcomeCancelled {
		t.Fatalf("stored loser=%+v", stored)
	}
	raceNoNoticeOwed(t, fx, b.ID)
	if hands := fx.sessions.handList(); len(hands) != 0 {
		t.Fatalf("hands=%+v", hands)
	}
	if n := raceNoticeFor(fx, b.ID); len(n) != 0 {
		t.Fatalf("loser notices=%+v", n)
	}
}

// TestRaceGroupWinnerNoticeAndResolvedReuse: the loser sends no mail, the
// winner's notice lists it on a race_cancelled: line after lock_notice, and
// the resolved token cannot be reused.
func TestRaceGroupWinnerNoticeAndResolvedReuse(t *testing.T) {
	fx, clock := newRaceFixture(t)
	// A lane with resource controls gives the winner a lock_notice line,
	// which the race_cancelled: line must follow.
	profile := filepath.Join(fx.exitDir, "profile.json")
	if err := os.WriteFile(profile, []byte(`{"lanes":{"build":{"max_concurrent":2,"max_cores":4}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	fx.h.opts.LockProfileFile = profile
	a := mustRaceLaunch(t, fx, "win")
	b := mustRaceLaunch(t, fx, "win")
	grant := startRaceResolve(fx, a.ID)
	clock.fire(t, 1)
	if got := recvRace(t, "a's grant", grant); got.err != nil || !got.d.Win {
		t.Fatalf("grant=%+v", got)
	}
	bv := waitRaceTerminal(t, fx, b.ID)
	if bv.LockOutcome != wslock.OutcomeCancelled || bv.RaceOutcome != wsracegroup.OutcomeLost {
		t.Fatalf("loser=%+v", bv.HostedJobRow)
	}
	raceNoNoticeOwed(t, fx, b.ID)
	// b's token died with it: its controller fails closed.
	if _, err := fx.h.raceResolve(context.Background(), raceTokenOf(fx, b.ID)); !errors.Is(err, wsracegroup.ErrUnknownSibling) {
		t.Fatalf("loser resolve err=%v", err)
	}

	fx.holders.exit(a.HolderID, 0)
	var notice execNotice
	wstestutil.Wait(t, "winner notice", func() (bool, string) {
		got := raceNoticeFor(fx, a.ID)
		if len(got) == 0 {
			return false, "no notice yet"
		}
		notice = got[0]
		return true, ""
	})
	cancelled := strings.Index(notice.text, "race_cancelled: "+b.ID+" race_lost\n")
	lockNotice := strings.Index(notice.text, "lock_notice: ")
	if cancelled < 0 || lockNotice < 0 || cancelled < lockNotice {
		t.Fatalf("winner notice=%q", notice.text)
	}
	if stored, ok := fx.store.row(a.ID); !ok || stored.RaceOutcome != wsracegroup.OutcomeWinner || stored.LockOutcome == wslock.OutcomeCancelled {
		t.Fatalf("stored winner=%+v", stored)
	}
	if all := fx.sessions.noticeList(); len(all) != 1 {
		t.Fatalf("notices=%+v", all)
	}

	_, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "win"})
	var resolved *wsracegroup.ResolvedError
	if !errors.As(err, &resolved) || !strings.Contains(err.Error(), "race_group") {
		t.Fatalf("reuse err=%v", err)
	}
}

func TestRaceGroupAllFailSingleNotice(t *testing.T) {
	fx, _ := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "fail")
	b := mustRaceLaunch(t, fx, "fail")
	fx.holders.exit(a.HolderID, 3)
	av := waitRaceTerminal(t, fx, a.ID)
	if av.RaceOutcome != "" || av.LockOutcome == wslock.OutcomeCancelled {
		t.Fatalf("first failure=%+v", av.HostedJobRow)
	}
	if stored, ok := fx.store.row(a.ID); !ok || stored.Notice != NoticeSuppressed {
		t.Fatalf("first failure stored=%+v", stored)
	}
	raceNoNoticeOwed(t, fx, a.ID)

	fx.holders.exit(b.HolderID, 3)
	var notice execNotice
	wstestutil.Wait(t, "all-fail notice", func() (bool, string) {
		got := raceNoticeFor(fx, b.ID)
		if len(got) == 0 {
			return false, "no notice yet"
		}
		notice = got[0]
		return true, ""
	})
	if !strings.Contains(notice.text, "race_failed: all 2 siblings failed before acquiring: ") || !strings.Contains(notice.text, a.ID+" (exited with code 3)") || !strings.Contains(notice.text, b.ID+" (exited with code 3)") {
		t.Fatalf("all-fail notice=%q", notice.text)
	}
	if all := fx.sessions.noticeList(); len(all) != 1 {
		t.Fatalf("notices=%+v", all)
	}
}

func TestRaceGroupUnknownTokenFailsClosed(t *testing.T) {
	fx, _ := newRaceFixture(t)
	unknown := strings.Repeat("ab", raceTokenBytes)
	if _, err := fx.h.raceResolve(context.Background(), unknown); !errors.Is(err, wsracegroup.ErrUnknownSibling) {
		t.Fatalf("err=%v", err)
	}
	a := mustRaceLaunch(t, fx, "solo")
	addr := raceServerAddr(fx)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if _, err := wsracegroup.RequestGrant(ctx, addr, unknown); err == nil || !strings.Contains(err.Error(), wsracegroup.ErrUnknownSibling.Error()) {
		t.Fatalf("wire unknown token err=%v", err)
	}
	// A lone sibling's real token wins at once over the wire, and the
	// running view shows the grant.
	token := raceTokenOf(fx, a.ID)
	d, err := wsracegroup.RequestGrant(ctx, addr, token)
	if err != nil || !d.Win || d.Winner != a.ID {
		t.Fatalf("grant=%+v err=%v", d, err)
	}
	if v, err := fx.h.Get("lead", a.ID); err != nil || v.RaceOutcome != wsracegroup.OutcomeWinner {
		t.Fatalf("view=%+v err=%v", v.HostedJobRow, err)
	}
	fx.holders.exit(a.HolderID, 0)
	waitRaceTerminal(t, fx, a.ID)
	if _, err := fx.h.raceResolve(context.Background(), token); !errors.Is(err, wsracegroup.ErrUnknownSibling) {
		t.Fatalf("ended sibling err=%v", err)
	}
	fx.h.mu.Lock()
	tokens := len(fx.h.race.tokens)
	fx.h.mu.Unlock()
	if tokens != 0 {
		t.Fatalf("tokens retained: %d", tokens)
	}
}

func TestRaceGroupStoreRoundTripAndOldDB(t *testing.T) {
	t.Run("round_trip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "exec.db")
		s := hostedStoreTestOpen(t, path)
		row := hostedStoreFullRow()
		row.RaceGroup, row.RaceOutcome = "grp", wsracegroup.OutcomeLost
		if err := s.Put(row); err != nil {
			t.Fatal(err)
		}
		meta := row
		meta.RaceOutcome = wsracegroup.OutcomeWinner
		meta.Tails = [3][]byte{}
		if err := s.PutMeta(meta); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		rows, err := hostedStoreTestOpen(t, path).Load()
		if err != nil || len(rows) != 1 || rows[0].RaceGroup != "grp" || rows[0].RaceOutcome != wsracegroup.OutcomeWinner {
			t.Fatalf("rows=%+v err=%v", rows, err)
		}
	})
	t.Run("old_db", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "exec.db")
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err = db.Exec(hostedStoreSchema); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("PRAGMA user_version=1"); err != nil {
			t.Fatal(err)
		}
		const oldInsert = `INSERT INTO exec_jobs (id,legacy,owner,gen,tool,root,cwd,argv,command,shell,holder_id,pid,state,exit_code,signal,error,started_at,ended_at,notify,notice,stdin_bytes,written_combined,written_stdout,written_stderr,tail_combined,tail_stdout,tail_stderr) VALUES ('exec_old',0,'lead',3,'exec.locked','/repo','/repo','["fixture"]','','','h',1,'exited',0,NULL,'',1,2,0,'',0,0,0,0,NULL,NULL,NULL)`
		if _, err = db.Exec(oldInsert); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		s := hostedStoreTestOpen(t, path)
		columns, err := s.db.Query("PRAGMA table_info(exec_jobs)")
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for columns.Next() {
			var cid, notnull, pk int
			var name, typ string
			var def sql.NullString
			if err := columns.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
				t.Fatal(err)
			}
			if name == "race_group" || name == "race_outcome" {
				found++
				if typ != "TEXT" || notnull != 1 || !def.Valid || def.String != "''" {
					t.Fatalf("column %s type=%s null=%d default=%+v", name, typ, notnull, def)
				}
			}
		}
		if err := columns.Err(); err != nil {
			t.Fatal(err)
		}
		columns.Close()
		if found != 2 {
			t.Fatalf("race columns found=%d", found)
		}
		rows, err := s.Load()
		if err != nil || len(rows) != 1 || rows[0].RaceGroup != "" || rows[0].RaceOutcome != "" {
			t.Fatalf("rows=%+v err=%v", rows, err)
		}
		row := rows[0]
		row.RaceGroup, row.RaceOutcome = "late", wsracegroup.OutcomeLost
		if err := s.Put(row); err != nil {
			t.Fatal(err)
		}
		rows, err = s.Load()
		if err != nil || len(rows) != 1 || rows[0].RaceGroup != "late" || rows[0].RaceOutcome != wsracegroup.OutcomeLost {
			t.Fatalf("migrated rows=%+v err=%v", rows, err)
		}
	})
}

// raceFixtureOptions reapplies newRaceFixture's lock options after fx.open
// replaced the Hosted (a daemon restart).
func raceFixtureOptions(fx *hostedFixture) {
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
	fx.h.opts.Locks = &testLockProjector{}
}

// raceWinnerNotice waits for id's single completion notice.
func raceWinnerNotice(t *testing.T, fx *hostedFixture, id string) execNotice {
	t.Helper()
	var notice execNotice
	wstestutil.Wait(t, id+" notice", func() (bool, string) {
		got := raceNoticeFor(fx, id)
		if len(got) == 0 {
			return false, "no notice yet"
		}
		notice = got[0]
		return true, ""
	})
	return notice
}

// TestRaceGroupLockedArgvRefusesMissingGrant: a race_group row is never
// given an ungated controller argv (decision (8089)).
func TestRaceGroupLockedArgvRefusesMissingGrant(t *testing.T) {
	h := &Hosted{opts: HostedOptions{LockBinary: "ws-mcp"}}
	for _, tc := range []struct {
		name           string
		profile        string
		address, token string
	}{
		{"local_no_endpoint", "", "", ""},
		{"local_no_token", "", "127.0.0.1:1", ""},
		{"remote_no_address", "builder", "", "tok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := HostedJobRow{LockDomain: "d", LockLane: "build", LockProfile: tc.profile, RaceGroup: "g"}
			argv, err := h.lockedArgv(row, []string{"payload"}, &LockSpec{Profile: tc.profile}, tc.address, tc.token)
			if err == nil || argv != nil || !strings.Contains(err.Error(), "race_group") || !strings.Contains(err.Error(), "ungated") {
				t.Fatalf("argv=%q err=%v", argv, err)
			}
		})
	}
}

// TestRaceGroupFailoverSurvivorWins: a sibling that ends before its gate
// (exit 3) leaves the group; the survivor's grant then wins at once and its
// notice lists the failed sibling, which sends no mail of its own.
func TestRaceGroupFailoverSurvivorWins(t *testing.T) {
	fx, clock := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "failover")
	b := mustRaceLaunch(t, fx, "failover")
	fx.holders.exit(a.HolderID, 3)
	av := waitRaceTerminal(t, fx, a.ID)
	if av.RaceOutcome != "" || av.LockOutcome == wslock.OutcomeCancelled {
		t.Fatalf("failed sibling=%+v", av.HostedJobRow)
	}
	raceNoNoticeOwed(t, fx, a.ID)

	grant := startRaceResolve(fx, b.ID)
	if got := recvRace(t, "survivor's grant", grant); got.err != nil || !got.d.Win || got.d.Winner != b.ID {
		t.Fatalf("grant=%+v", got)
	}
	if n := clock.count(); n != 0 {
		t.Fatalf("lone survivor waited a tie-break window: timers=%d", n)
	}
	fx.holders.exit(b.HolderID, 0)
	notice := raceWinnerNotice(t, fx, b.ID)
	if !strings.Contains(notice.text, "race_cancelled: "+a.ID+" failed (exited with code 3)\n") {
		t.Fatalf("winner notice=%q", notice.text)
	}
	if all := fx.sessions.noticeList(); len(all) != 1 {
		t.Fatalf("notices=%+v", all)
	}
	if stored, ok := fx.store.row(b.ID); !ok || stored.RaceOutcome != wsracegroup.OutcomeWinner {
		t.Fatalf("stored winner=%+v", stored)
	}
}

// TestRaceGroupReplacementAfterPreGateFailureFreesSlot: at cap 2, a sibling
// that fails before its gate frees its slot, so a same-token replacement is
// admitted (and races), while the group is otherwise still at its cap.
func TestRaceGroupReplacementAfterPreGateFailureFreesSlot(t *testing.T) {
	fx, clock := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "replace")
	b := mustRaceLaunch(t, fx, "replace")
	var capErr *wsracegroup.CapError
	if _, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "replace"}); !errors.As(err, &capErr) || capErr.Max != wsracegroup.DefaultMaxSiblings {
		t.Fatalf("third sibling at cap err=%v", err)
	}
	fx.holders.exit(a.HolderID, 3)
	waitRaceTerminal(t, fx, a.ID)

	c := mustRaceLaunch(t, fx, "replace")
	if c.Terminal() || c.HolderID == "" || c.RaceOutcome != "" {
		t.Fatalf("replacement=%+v", c.HostedJobRow)
	}
	if _, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: "replace"}); !errors.As(err, &capErr) {
		t.Fatalf("group refilled to cap, err=%v", err)
	}

	grant := startRaceResolve(fx, c.ID)
	clock.fire(t, 1)
	if got := recvRace(t, "replacement's grant", grant); got.err != nil || !got.d.Win || got.d.Winner != c.ID {
		t.Fatalf("grant=%+v", got)
	}
	bv := waitRaceTerminal(t, fx, b.ID)
	if bv.RaceOutcome != wsracegroup.OutcomeLost || bv.LockOutcome != wslock.OutcomeCancelled {
		t.Fatalf("loser=%+v", bv.HostedJobRow)
	}
	fx.holders.exit(c.HolderID, 0)
	notice := raceWinnerNotice(t, fx, c.ID)
	if !strings.Contains(notice.text, a.ID+" failed (exited with code 3)") || !strings.Contains(notice.text, b.ID+" race_lost") {
		t.Fatalf("winner notice=%q", notice.text)
	}
	if all := fx.sessions.noticeList(); len(all) != 1 {
		t.Fatalf("notices=%+v", all)
	}
}

// TestRaceGroupStopPendingSiblingLeavesSurvivorRacing: a caller exec.stop on
// a sibling not yet granted removes only that sibling (decision (8089)); the
// survivor already waiting in the tie-break round is decided at once and
// wins, and the stopped sibling sends no mail.
func TestRaceGroupStopPendingSiblingLeavesSurvivorRacing(t *testing.T) {
	fx, clock := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "stop")
	b := mustRaceLaunch(t, fx, "stop")
	grant := startRaceResolve(fx, a.ID)
	// a is inside the collection round once its window timer is armed.
	wstestutil.Wait(t, "a's grant round open", func() (bool, string) {
		return clock.count() >= 1, fmt.Sprintf("timers armed: %d", clock.count())
	})

	bv, err := fx.h.Stop("lead", b.ID)
	if err != nil || !bv.Terminal() || bv.RaceOutcome == wsracegroup.OutcomeLost {
		t.Fatalf("stopped sibling=%+v err=%v", bv.HostedJobRow, err)
	}
	if got := recvRace(t, "survivor's grant", grant); got.err != nil || !got.d.Win || got.d.Winner != a.ID {
		t.Fatalf("grant=%+v", got)
	}
	raceNoNoticeOwed(t, fx, b.ID)
	if v, err := fx.h.Get("lead", a.ID); err != nil || v.Terminal() || v.RaceOutcome != wsracegroup.OutcomeWinner {
		t.Fatalf("survivor=%+v err=%v", v.HostedJobRow, err)
	}
	fx.holders.exit(a.HolderID, 0)
	notice := raceWinnerNotice(t, fx, a.ID)
	if !strings.Contains(notice.text, "race_cancelled: "+b.ID+" failed (") {
		t.Fatalf("winner notice=%q", notice.text)
	}
	if all := fx.sessions.noticeList(); len(all) != 1 {
		t.Fatalf("notices=%+v", all)
	}
}

// TestRaceGroupLateLostAfterEndIsIdempotent: a late-lost record for a job
// an OnLose stop already ended does not end or store it a second time.
func TestRaceGroupLateLostAfterEndIsIdempotent(t *testing.T) {
	fx, _ := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "late")
	if _, err := fx.h.Stop("lead", a.ID); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[a.ID]
	j.holderPinned = true
	before, seq := j.row, j.endSeq
	fx.h.mu.Unlock()
	v := fx.h.raceLateLost(j, "exec-other")
	fx.h.mu.Lock()
	after, afterSeq, pinned, lostWinner := j.row, j.endSeq, j.holderPinned, j.raceLostWinner
	fx.h.mu.Unlock()
	if after.EndedAt != before.EndedAt || after.State != before.State || afterSeq != seq || pinned || lostWinner != "" {
		t.Fatalf("re-ended: endedAt %d->%d state %s->%s endSeq %d->%d pinned=%v lost=%q", before.EndedAt, after.EndedAt, before.State, after.State, seq, afterSeq, pinned, lostWinner)
	}
	if !v.Terminal() || v.Outcome != OutcomeAsync {
		t.Fatalf("view=%+v", v)
	}
}

// TestRaceGroupRestoredRowRejectsTokenReuse: the coordinator forgets every
// group at a daemon restart, but a restored row (running or terminal) still
// carrying the owner's token refuses its reuse as resolved (decision (8081)),
// so a second race cannot start while the pre-restart winner may still run.
func TestRaceGroupRestoredRowRejectsTokenReuse(t *testing.T) {
	fx, clock := newRaceFixture(t)
	a := mustRaceLaunch(t, fx, "keep")
	b := mustRaceLaunch(t, fx, "keep")
	grant := startRaceResolve(fx, a.ID)
	clock.fire(t, 1)
	if got := recvRace(t, "a's grant", grant); got.err != nil || !got.d.Win {
		t.Fatalf("grant=%+v", got)
	}
	waitRaceTerminal(t, fx, b.ID)
	solo := mustRaceLaunch(t, fx, "gone")
	fx.holders.exit(solo.HolderID, 0)
	waitRaceTerminal(t, fx, solo.ID)

	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	fx.open(time.Hour)
	raceFixtureOptions(fx)
	if v, err := fx.h.Get("lead", a.ID); err != nil || v.Terminal() || v.RaceGroup != "keep" {
		t.Fatalf("restored winner=%+v err=%v", v.HostedJobRow, err)
	}
	fx.h.mu.Lock()
	jobs := len(fx.h.jobs)
	fx.h.mu.Unlock()
	fx.sessions.mu.Lock()
	approvals := len(fx.sessions.approvals)
	fx.sessions.mu.Unlock()
	for _, group := range []string{"keep", "gone"} {
		_, err := raceLaunch(t, fx, true, LockSpec{Lane: "build", RaceGroup: group})
		var resolved *wsracegroup.ResolvedError
		if !errors.As(err, &resolved) || resolved.Group != group || !strings.Contains(err.Error(), "race_group") {
			t.Fatalf("reuse of %q after restart err=%v", group, err)
		}
	}
	fx.h.mu.Lock()
	jobsAfter, reserved := len(fx.h.jobs), len(fx.h.race.reserved)
	fx.h.mu.Unlock()
	fx.sessions.mu.Lock()
	approvalsAfter := len(fx.sessions.approvals)
	fx.sessions.mu.Unlock()
	if jobsAfter != jobs || reserved != 0 || approvalsAfter != approvals {
		t.Fatalf("rejected reuse reached admission: jobs %d->%d reserved=%d approvals %d->%d", jobs, jobsAfter, reserved, approvals, approvalsAfter)
	}
	if _, _, _, ok := fx.h.race.coord.Outcome(a.ID); ok {
		t.Fatal("restart kept coordinator state")
	}
	// A new token, and the same token under another owner, still race.
	if v := mustRaceLaunch(t, fx, "fresh"); v.Terminal() || v.HolderID == "" {
		t.Fatalf("fresh token=%+v", v.HostedJobRow)
	}
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	other, err := fx.launch(context.Background(), nil, HostedLaunch{Owner: "other", Tool: "exec.locked", Argv: []string{payload, "payload"}, Environ: os.Environ(), Async: true, Lock: &LockSpec{Lane: "build", RaceGroup: "keep"}})
	if err != nil || other.Terminal() || other.HolderID == "" {
		t.Fatalf("other owner's token=%+v err=%v", other.HostedJobRow, err)
	}
}
