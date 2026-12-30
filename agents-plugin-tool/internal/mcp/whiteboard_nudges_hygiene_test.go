package mcp

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	hygieneWindow = 6 * time.Hour
	hygieneStem   = "261101-feat-one"

	// Neither topic carries an ordinary notice: discussing is not a waiting or
	// running state.
	hygieneIdleTopic = `<wb:topic name="Work"><wb:state value="discussing"/></wb:topic>`
	hygieneAskTopic  = `<wb:topic name="Work"><wb:state value="discussing"/><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`
)

// hygieneNudgeFixture is a live terminal lead whose board has the given
// commands applied at nudgeNow and stamps user holds with clock.
type hygieneNudgeFixture struct {
	*nudgeFixture
	clock *atomic.Int64
}

func newHygieneNudgeFixture(t *testing.T, commands string) hygieneNudgeFixture {
	t.Helper()
	f := hygieneNudgeFixture{newParallelNudgeFixture(t), new(atomic.Int64)}
	f.at(nudgeNow)
	f.board(t, commands, nudgeNow)
	// The clock is read when a board opens, so the fixture's board reopens.
	f.n.stores.options.Now = f.now
	f.closeBoard(t)
	return f
}

func (f hygieneNudgeFixture) now() time.Time    { return time.Unix(0, f.clock.Load()).UTC() }
func (f hygieneNudgeFixture) at(when time.Time) { f.clock.Store(when.UnixNano()) }

func (f hygieneNudgeFixture) slot() *whiteboardSlot {
	f.n.stores.mu.Lock()
	defer f.n.stores.mu.Unlock()
	return f.n.stores.slots[f.n.stores.boardDirForKey(f.target.key)]
}

func (f hygieneNudgeFixture) closeBoard(t *testing.T) {
	t.Helper()
	slot := f.slot()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if err := slot.close(); err != nil {
		t.Fatal(err)
	}
}

func (f hygieneNudgeFixture) boardOpen() bool {
	slot := f.slot()
	if slot == nil {
		return false
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.board != nil
}

func (f hygieneNudgeFixture) hold(t *testing.T, held bool) {
	t.Helper()
	if _, ok, err := dashboardPageSource(t, nil, f.n.stores).SetBoardHold(f.row, 1, held); err != nil || !ok {
		t.Fatalf("SetBoardHold: ok=%v err=%v", ok, err)
	}
}

func (f hygieneNudgeFixture) snooze(t *testing.T, value string, now time.Time) {
	t.Helper()
	if err := f.n.stores.use(f.target.root, f.target.key, nil, true, func(slot *whiteboardSlot) error {
		_, problems, committed, err := slot.board.Apply(`<wb:topic name="Work"><wb:snooze for="`+value+`"/></wb:topic>`, wswhiteboard.Env{Now: now}, nil)
		if len(problems) > 0 || !committed {
			return fmt.Errorf("snooze committed=%v: %v", committed, problems)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// sql runs one statement on the closed board file, as another process would.
func (f hygieneNudgeFixture) sql(t *testing.T, statement string) {
	t.Helper()
	f.closeBoard(t)
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(f.n.stores.boardDirForKey(f.target.key), ".board.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(statement)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
}

// mails splits the lead's queue into ordinary and hygiene notices. Only the
// hygiene notice names the snooze command.
func (f hygieneNudgeFixture) mails(t *testing.T) (ordinary, hygiene []string) {
	t.Helper()
	for _, mail := range f.queue(t) {
		if strings.Contains(mail.Content, "<wb:snooze") {
			hygiene = append(hygiene, mail.Content)
		} else {
			ordinary = append(ordinary, mail.Content)
		}
	}
	return ordinary, hygiene
}

func (f hygieneNudgeFixture) wantMails(t *testing.T, step string, ordinary, hygiene int) {
	t.Helper()
	if o, h := f.mails(t); len(o) != ordinary || len(h) != hygiene {
		t.Fatalf("%s: %d ordinary and %d hygiene mails, want %d and %d", step, len(o), len(h), ordinary, hygiene)
	}
}

// pass runs one scheduler pass and checks its deadline, zero for none.
func (f hygieneNudgeFixture) pass(t *testing.T, step string, now, want time.Time) {
	t.Helper()
	next, presence := f.n.processBoard(f.target, now)
	if presence != nudgePresent || !next.Equal(want) {
		t.Fatalf("%s: next=%v presence=%v, want %v", step, next, presence, want)
	}
}

func TestWhiteboardHygieneTerminalLeadMailedOncePerWindow(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneIdleTopic)
	due := nudgeNow.Add(hygieneWindow)
	f.pass(t, "before the idle age", nudgeNow.Add(time.Hour), due)
	f.wantMails(t, "before the idle age", 0, 0)
	f.pass(t, "due", due, due.Add(hygieneWindow))
	f.wantMails(t, "due", 0, 1)
	if _, mails := f.mails(t); !strings.Contains(mails[0], "Work (discussing)") {
		t.Fatalf("notice does not list the topic:\n%s", mails[0])
	}
	f.pass(t, "inside the window", due.Add(5*time.Hour), due.Add(hygieneWindow))
	f.wantMails(t, "inside the window", 0, 1)

	// The receipt is on disk: a new scheduler over a reopened board keeps it.
	f.closeBoard(t)
	restarted := NewWhiteboardNudges(f.n.dir, nil, io.Discard, f.n.stores)
	defer restarted.Close()
	if next, _ := restarted.processBoard(f.target, due.Add(5*time.Hour)); !next.Equal(due.Add(hygieneWindow)) {
		t.Fatalf("restart: next=%v", next)
	}
	f.wantMails(t, "restart", 0, 1)
	f.pass(t, "next window", due.Add(hygieneWindow), due.Add(2*hygieneWindow))
	f.wantMails(t, "next window, board unchanged", 0, 2)
}

func TestWhiteboardHygieneHoldOnQuietBoardSchedulesCheck(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneAskTopic)
	nudgeImportSessions(t, f.n)
	f.n.stores.SetHygieneChanged(f.n.PokeHygiene)
	var passes atomic.Int64
	f.n.tickets = func(string) wswhiteboard.TicketResolver { passes.Add(1); return nil }
	f.n.now = f.now
	waitPasses := func(step string, want int64) {
		t.Helper()
		wstestutil.Wait(t, step, func() (bool, string) {
			got := passes.Load()
			return got >= want, fmt.Sprintf("passes=%d", got)
		})
	}
	waitMails := func(step string, want int) {
		t.Helper()
		wstestutil.Wait(t, step, func() (bool, string) {
			_, got := f.mails(t)
			return len(got) >= want, fmt.Sprintf("mails=%d", len(got))
		})
	}
	wake := func(at time.Time) {
		f.at(at)
		select {
		case f.n.changed <- struct{}{}:
		default:
		}
	}

	heldAt := nudgeNow.Add(time.Hour)
	f.at(heldAt)
	f.n.Start()
	defer f.n.Close()
	waitPasses("startup pass", 1)
	// The clock stands still, so no recovery scan is due: only the poke can
	// make the scheduler look at the board again.
	f.hold(t, true)
	waitPasses("pass after the hold", 2)
	wake(heldAt.Add(hygieneWindow))
	waitMails("check 6 hours after the hold", 1)

	snoozedAt := heldAt.Add(hygieneWindow + time.Hour)
	f.at(snoozedAt)
	before := passes.Load()
	f.snooze(t, "12h", snoozedAt)
	waitPasses("pass after the snooze", before+1)
	wake(snoozedAt.Add(12 * time.Hour))
	waitMails("check at the snooze expiry", 2)
	f.n.Close()
	f.wantMails(t, "whole run", 0, 2)
}

func TestWhiteboardHygieneDeadlineFollowsHoldAndSnooze(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneAskTopic)
	at := nudgeNow.Add(time.Hour)
	f.at(at)
	f.pass(t, "open item", at, time.Time{})
	f.hold(t, true)
	f.pass(t, "held", at, at.Add(hygieneWindow))
	f.snooze(t, "48h", at)
	f.pass(t, "snoozed", at.Add(hygieneWindow), at.Add(48*time.Hour))
	f.snooze(t, "pinned", at)
	f.pass(t, "pinned", at.Add(hygieneWindow), time.Time{})
	f.wantMails(t, "excepted", 0, 0)
	f.snooze(t, "none", at)
	f.pass(t, "cleared", at.Add(hygieneWindow), at.Add(2*hygieneWindow))
	f.wantMails(t, "cleared", 0, 1)
}

func TestWhiteboardHygieneRecoveryRepairsLostPokeOnly(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneAskTopic)
	next, _ := f.n.processBoard(f.target, nudgeNow)
	recover := func() bool {
		found := map[nudgeTarget]time.Time{f.target: {}}
		return f.n.recoverSchedule(found, map[nudgeTarget]time.Time{f.target: next}, map[nudgeTarget]nudgePresence{f.target: nudgePresent}, nil)[f.target]
	}
	if recover() {
		t.Fatal("an unchanged board was refreshed")
	}
	f.hold(t, true) // no poke is installed
	if !recover() {
		t.Fatal("a hold with a lost poke was not refreshed")
	}
	f.n.processBoard(f.target, nudgeNow)
	if recover() {
		t.Fatal("the refreshed board is refreshed again")
	}
}

func TestWhiteboardHygienePokeMatchesReplyID(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneAskTopic)
	other := nudgeTarget{"another-hygiene-lead", f.target.root}
	later := nudgeNow.Add(hygieneWindow)
	boards := map[nudgeTarget]time.Time{f.target: later, other: later}
	rearmHygiene(boards, map[string]bool{f.row.ReplyID: true, "unscheduled": true})
	if len(boards) != 2 || !boards[f.target].IsZero() || !boards[other].Equal(later) {
		t.Fatalf("rearmed %v", boards)
	}
}

// A commit that moves only the hygiene revision notifies by reply ID, outside
// the board lock; every other use stays silent.
func TestWhiteboardHygieneStoreNotification(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, hygieneAskTopic)
	var pokes []string
	changed := 0
	f.n.stores.SetChanged(func(string, string) { changed++ })
	f.n.stores.SetHygieneChanged(func(replyID string) {
		pokes = append(pokes, replyID)
		if !f.boardOpen() { // takes the admission lock
			t.Error("board closed inside the notification")
		}
	})
	want := func(step string, wantPokes, wantChanged int) {
		t.Helper()
		if len(pokes) != wantPokes || changed != wantChanged {
			t.Fatalf("%s: hygiene=%d changed=%d, want %d and %d", step, len(pokes), changed, wantPokes, wantChanged)
		}
	}
	f.pass(t, "open", nudgeNow, time.Time{})
	want("opening the board", 0, 0)
	f.hold(t, true)
	want("hold", 1, 0)
	f.hold(t, true)
	want("unchanged hold", 1, 0)
	f.snooze(t, "pinned", nudgeNow)
	want("snooze", 2, 0)
	if err := dashboardAnswer(t, f); err != nil {
		t.Fatal(err)
	}
	// An answer also advances the board revision, whose poke covers it.
	want("dashboard answer", 2, 1)
	if !slices.Equal(pokes, []string{f.row.ReplyID, f.row.ReplyID}) {
		t.Fatalf("notified %v, want reply ID %s", pokes, f.row.ReplyID)
	}
}

func dashboardAnswer(t *testing.T, f hygieneNudgeFixture) error {
	t.Helper()
	return f.n.stores.use(f.target.root, f.target.key, nil, true, func(slot *whiteboardSlot) error {
		return slot.board.RecordDashboardAnswer("inbox", nudgeNow.Add(time.Hour), nil, []string{"Work"})
	})
}

func TestWhiteboardHygieneTicketCloseNoticedByRecovery(t *testing.T) {
	t.Parallel()
	f := newHygieneNudgeFixture(t, `<wb:topic name="Work" tickets="`+hygieneStem+`"><wb:state value="discussing"/><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`)
	r := &waitingNudgeTickets{status: "ready"}
	f.n.tickets = func(string) wswhiteboard.TicketResolver { return r }
	next := time.Time{}
	pass := func(at time.Time) { next, _ = f.n.processBoard(f.target, at) }
	recheck := func() bool {
		found := map[nudgeTarget]time.Time{f.target: {}}
		return f.n.recoverSchedule(found, map[nudgeTarget]time.Time{f.target: next}, map[nudgeTarget]nudgePresence{f.target: nudgePresent}, nil)[f.target]
	}
	due := nudgeNow.Add(hygieneWindow)
	pass(nudgeNow)
	if r.calls != 0 || recheck() || !next.Equal(due) {
		t.Fatalf("before the idle age: lookups=%d next=%v", r.calls, next)
	}
	pass(due)
	if r.calls != 1 || recheck() {
		t.Fatalf("idle topic on an open ticket: lookups=%d recheck=%v", r.calls, recheck())
	}
	f.wantMails(t, "open ticket", 0, 0)
	r.status = "done"
	if !recheck() {
		t.Fatal("closed ticket did not trigger recovery")
	}
	pass(due.Add(whiteboardNudgeRecoveryInterval))
	f.wantMails(t, "closed ticket", 0, 1)
	if _, mails := f.mails(t); !strings.Contains(mails[0], hygieneStem) {
		t.Fatalf("notice does not name the ticket:\n%s", mails[0])
	}
	if recheck() {
		t.Fatal("the ticket re-check outlived the notice")
	}
}

func TestWhiteboardHygieneBesideOrdinaryNotices(t *testing.T) {
	t.Parallel()
	const running = `<wb:topic name="Run"><wb:log>run</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`
	due := nudgeNow.Add(hygieneWindow)

	alone := newHygieneNudgeFixture(t, hygieneAskTopic+running)
	alone.pass(t, "ordinary alone", due, time.Time{})
	alone.wantMails(t, "ordinary alone", 1, 0)

	both := newHygieneNudgeFixture(t, hygieneIdleTopic+running)
	both.pass(t, "both due", due, due.Add(hygieneWindow))
	both.wantMails(t, "both due", 1, 1)
	both.pass(t, "both sent", due.Add(time.Hour), due.Add(hygieneWindow))
	both.wantMails(t, "both sent", 1, 1)
	// The ordinary notice stays silent on an unchanged board; hygiene repeats.
	both.pass(t, "next window", due.Add(hygieneWindow), due.Add(2*hygieneWindow))
	both.wantMails(t, "next window", 1, 2)

	failing := newHygieneNudgeFixture(t, hygieneIdleTopic+running)
	mailer, refuse := failing.n.mailer, true
	failing.n.mailer = func() func(string, string, time.Time) error {
		post := mailer()
		return func(replyID, message string, at time.Time) error {
			if refuse && strings.Contains(message, "<wb:snooze") {
				return errors.New("mailbox full")
			}
			return post(replyID, message, at)
		}
	}
	retry := due.Add(failing.n.interval)
	failing.pass(t, "hygiene enqueue failing", due, retry)
	failing.wantMails(t, "hygiene enqueue failing", 1, 0)
	refuse = false
	failing.pass(t, "retry", retry, retry.Add(hygieneWindow))
	failing.wantMails(t, "retry", 1, 1)
}

func TestWhiteboardHygieneRetriesWhenBoardChangesDuringLookup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testing.T, hygieneNudgeFixture)
	}{
		{"board revision", func(t *testing.T, f hygieneNudgeFixture) {
			f.board(t, `<wb:topic name="Side"><wb:log>edit</wb:log></wb:topic>`, nudgeNow.Add(hygieneWindow))
		}},
		{"hygiene revision", func(t *testing.T, f hygieneNudgeFixture) { f.hold(t, true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newHygieneNudgeFixture(t, `<wb:topic name="Work" tickets="`+hygieneStem+`"><wb:state value="discussing"/></wb:topic><wb:topic name="Other"><wb:log>x</wb:log><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`)
			due := nudgeNow.Add(hygieneWindow)
			lookups := 0
			f.n.tickets = func(string) wswhiteboard.TicketResolver {
				return nudgeTicketFunc(func(string) (string, bool) {
					// Possible only outside the admission and board locks.
					if lookups++; lookups == 1 {
						tc.change(t, f)
					}
					return "done", true
				})
			}
			retry := due.Add(f.n.interval)
			f.pass(t, "changed during lookup", due, retry)
			f.wantMails(t, "changed during lookup", 0, 0)
			f.pass(t, "retry", retry, retry.Add(hygieneWindow))
			f.wantMails(t, "retry", 0, 1)
		})
	}
}

func TestWhiteboardHygieneSkipsUnreachableLead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testing.T, hygieneNudgeFixture)
	}{
		{"dead process", func(_ *testing.T, f hygieneNudgeFixture) { f.n.alive = func(int) bool { return false } }},
		{"stopped", func(t *testing.T, f hygieneNudgeFixture) {
			f.row.HostStopped = true
			f.save(t)
		}},
		{"unregistered", func(t *testing.T, f hygieneNudgeFixture) {
			if err := os.Remove(wsdashboard.RegistrationPath(f.n.dir, f.row.ReplyID)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newHygieneNudgeFixture(t, hygieneIdleTopic)
			tc.change(t, f)
			due := nudgeNow.Add(hygieneWindow)
			next, presence := f.n.processBoard(f.target, due)
			if presence != nudgeUnknown || !next.Equal(due.Add(whiteboardNudgeRecoveryInterval)) || f.boardOpen() {
				t.Fatalf("next=%v presence=%v board open=%v", next, presence, f.boardOpen())
			}
			f.wantMails(t, tc.name, 0, 0)
		})
	}
}

func TestWhiteboardHygieneLeavesHostedLeadToOrdinaryNotices(t *testing.T) {
	t.Parallel()
	due := nudgeNow.Add(hygieneWindow)
	idle := newHygieneNudgeFixture(t, hygieneIdleTopic)
	idle.hosted(t)
	idle.pass(t, "idle board", due, time.Time{})
	idle.wantMails(t, "idle board", 0, 0)

	running := newHygieneNudgeFixture(t, hygieneIdleTopic+`<wb:topic name="Run"><wb:log>run</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`)
	running.hosted(t)
	running.pass(t, "overdue board", due, time.Time{})
	running.wantMails(t, "overdue board", 1, 0)
}

// The notice went out but its receipt cannot be stored: later passes only retry
// the receipt, and the lead is not mailed again inside the window.
func TestWhiteboardHygieneLostReceiptDoesNotRepeatMail(t *testing.T) {
	t.Parallel()
	const breakReceipts = `CREATE TRIGGER refuse_receipt BEFORE INSERT ON hygiene_receipts BEGIN SELECT RAISE(ABORT, 'refused'); END`
	sent := nudgeNow.Add(hygieneWindow)
	start := func(t *testing.T) hygieneNudgeFixture {
		f := newHygieneNudgeFixture(t, hygieneIdleTopic)
		f.sql(t, breakReceipts)
		f.pass(t, "receipt refused", sent, sent.Add(f.n.interval))
		f.wantMails(t, "receipt refused", 0, 1)
		for i := range 3 {
			at := sent.Add(f.n.interval + time.Duration(i)*whiteboardNudgeRecoveryInterval)
			f.pass(t, "receipt still refused", at, at.Add(whiteboardNudgeRecoveryInterval))
		}
		f.wantMails(t, "receipt still refused", 0, 1)
		return f
	}
	t.Run("receipt recovers", func(t *testing.T) {
		t.Parallel()
		f := start(t)
		f.sql(t, `DROP TRIGGER refuse_receipt`)
		// The window runs from the mail, not from the late receipt.
		f.pass(t, "receipt stored", sent.Add(time.Hour), sent.Add(hygieneWindow))
		f.wantMails(t, "receipt stored", 0, 1)
		if len(f.n.hygieneUnrecorded) != 0 {
			t.Fatalf("stored receipt is still owed: %v", f.n.hygieneUnrecorded)
		}
		f.pass(t, "next window", sent.Add(hygieneWindow), sent.Add(2*hygieneWindow))
		f.wantMails(t, "next window", 0, 2)
	})
	t.Run("window passes first", func(t *testing.T) {
		t.Parallel()
		f := start(t)
		next := sent.Add(hygieneWindow)
		f.pass(t, "next window", next, next.Add(f.n.interval))
		f.wantMails(t, "next window", 0, 2)
		f.pass(t, "after the next mail", next.Add(f.n.interval), next.Add(f.n.interval+whiteboardNudgeRecoveryInterval))
		f.wantMails(t, "after the next mail", 0, 2)
	})
}
