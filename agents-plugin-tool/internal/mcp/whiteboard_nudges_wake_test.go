package mcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// wakingAgents is a runner whose hosted leads are all woken, or all not.
type wakingAgents struct {
	*fakePiAgents
	woken atomic.Bool
}

func (a *wakingAgents) LeadWoken(string) bool { return a.woken.Load() }

// newWakeNudgeFixture is a hosted lead with a running process that no ordinary
// turn has woken yet.
func newWakeNudgeFixture(t *testing.T, commands string) (hygieneNudgeFixture, *wakingAgents) {
	t.Helper()
	f := newHygieneNudgeFixture(t, commands)
	_, fake := f.hosted(t)
	a := &wakingAgents{fakePiAgents: fake}
	f.n.agents = a
	nudgeImportSessions(t, f.n)
	return f, a
}

func (f hygieneNudgeFixture) wakeNotice(t *testing.T, now time.Time) wsagent.LeadWakeNotice {
	t.Helper()
	notice, err := f.n.LeadWakeNotice(f.row.ReplyID, now)
	if err != nil {
		t.Fatal(err)
	}
	return notice
}

func TestWhiteboardHygieneWakeHostedLeadMailedOncePerWindow(t *testing.T) {
	t.Parallel()
	f, a := newWakeNudgeFixture(t, hygieneIdleTopic)
	a.woken.Store(true)
	due := nudgeNow.Add(hygieneWindow)
	f.pass(t, "before the idle age", nudgeNow, due)
	f.pass(t, "due", due, due.Add(hygieneWindow))
	f.wantMails(t, "due", 0, 1)
	f.pass(t, "inside the window", due.Add(time.Hour), due.Add(hygieneWindow))
	f.closeBoard(t) // the receipt is on disk
	f.pass(t, "reopened board", due.Add(2*time.Hour), due.Add(hygieneWindow))
	f.wantMails(t, "inside the window", 0, 1)
	if notice := f.wakeNotice(t, due.Add(3*time.Hour)); notice.Text != "" {
		t.Fatalf("a wakeup inside the window repeats the notice:\n%s", notice.Text)
	}
	f.pass(t, "next window", due.Add(hygieneWindow), due.Add(2*hygieneWindow))
	f.wantMails(t, "next window", 0, 2)
}

// Whatever hygiene owes a lead that is not woken, its schedule holds no hygiene
// deadline, so nothing retries until an ordinary notice or a poke is due.
func TestWhiteboardHygieneWakeUnwokenLeadHasNoDeadline(t *testing.T) {
	t.Parallel()
	overdue := nudgeNow.Add(3 * hygieneWindow)
	t.Run("process without an ordinary turn", func(t *testing.T) {
		t.Parallel()
		f, _ := newWakeNudgeFixture(t, hygieneIdleTopic)
		f.pass(t, "not due", nudgeNow, time.Time{})
		f.pass(t, "overdue", overdue, time.Time{})
		f.wantMails(t, "overdue", 0, 0)
		if f.wakeNotice(t, overdue).Text == "" {
			t.Fatal("the next ordinary turn carries no notice")
		}
	})
	t.Run("linked ticket", func(t *testing.T) {
		t.Parallel()
		f, _ := newWakeNudgeFixture(t, `<wb:topic name="Work" tickets="`+hygieneStem+`"><wb:state value="discussing"/><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`)
		r := &waitingNudgeTickets{status: "ready"}
		f.n.tickets = func(string) wswhiteboard.TicketResolver { return r }
		f.pass(t, "overdue", overdue, time.Time{})
		if r.calls != 0 || len(f.n.checks[f.target].tickets) != 0 {
			t.Fatalf("hygiene looked up tickets %d times, re-check=%v", r.calls, f.n.checks[f.target].tickets)
		}
	})
	for _, tc := range []struct {
		kind, commands string
		at             time.Time
		next           time.Time // the hourly clock, once per board revision
	}{
		{"overdue", `<wb:topic name="Run"><wb:log>run</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`, overdue, time.Time{}},
		{"hourly", `<wb:topic name="Wait"><wb:log>wait</wb:log><wb:state value="waiting"/></wb:topic>`, overdue, time.Time{}},
		{"unblocked", `<wb:topic name="Wait"><wb:log>wait</wb:log><wb:state value="waiting" on="ticket:` + hygieneStem + `"/></wb:topic>`, nudgeNow, nudgeNow.Add(time.Hour)},
	} {
		t.Run(tc.kind+" notice unchanged", func(t *testing.T) {
			t.Parallel()
			f, _ := newWakeNudgeFixture(t, hygieneIdleTopic+tc.commands)
			f.n.tickets = func(string) wswhiteboard.TicketResolver { return &waitingNudgeTickets{status: "done"} }
			f.pass(t, tc.kind, tc.at, tc.next)
			f.wantMails(t, tc.kind, 1, 0)
			if mails, _ := f.mails(t); !strings.Contains(mails[0], tc.kind) {
				t.Fatalf("mail is not the %s notice:\n%s", tc.kind, mails[0])
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change func(hygieneNudgeFixture, *wakingAgents)
	}{
		{"stopped", func(f hygieneNudgeFixture, _ *wakingAgents) { f.n.alive = func(int) bool { return false } }},
		{"marked stopped, woken flag stale", func(f hygieneNudgeFixture, a *wakingAgents) {
			f.row.HostStopped = true
			a.woken.Store(true)
		}},
		{"closed, woken flag stale", func(f hygieneNudgeFixture, a *wakingAgents) {
			f.row.EndedAt = nudgeNow.Format(time.RFC3339)
			a.woken.Store(true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, a := newWakeNudgeFixture(t, hygieneIdleTopic)
			tc.change(f, a)
			f.save(t)
			next, presence := f.n.processBoard(f.target, overdue)
			if presence != nudgeUnknown || !next.Equal(overdue.Add(whiteboardNudgeRecoveryInterval)) || f.boardOpen() {
				t.Fatalf("next=%v presence=%v board open=%v", next, presence, f.boardOpen())
			}
			f.wantMails(t, tc.name, 0, 0)
			if len(a.sent) != 0 || a.n != 0 {
				t.Fatalf("the pass drove the runner: sent=%v spawned=%d", a.sent, a.n)
			}
		})
	}
}

func TestWhiteboardHygieneWakeNoticeRecordsOnlyDelivery(t *testing.T) {
	t.Parallel()
	f, a := newWakeNudgeFixture(t, hygieneIdleTopic)
	due := nudgeNow.Add(hygieneWindow)
	if notice := f.wakeNotice(t, due.Add(-time.Second)); notice.Text != "" {
		t.Fatalf("notice before the idle age:\n%s", notice.Text)
	}
	notice := f.wakeNotice(t, due)
	if notice.Text == "" || notice.Delivered == nil {
		t.Fatalf("due check returned %+v", notice)
	}
	// An answer that is dropped leaves the notice due.
	if again := f.wakeNotice(t, due.Add(time.Minute)); again.Text == "" {
		t.Fatal("checking recorded a delivery")
	}
	delivered := due.Add(2 * time.Minute)
	if err := notice.Delivered(delivered); err != nil {
		t.Fatal(err)
	}
	a.woken.Store(true)
	f.pass(t, "after the wakeup", due.Add(time.Hour), delivered.Add(hygieneWindow))
	f.wantMails(t, "after the wakeup", 0, 0)
}

func TestWhiteboardHygieneWakeNoticeNeedsOneKnownBoard(t *testing.T) {
	t.Parallel()
	due := nudgeNow.Add(hygieneWindow)
	t.Run("unknown lead", func(t *testing.T) {
		t.Parallel()
		f, _ := newWakeNudgeFixture(t, hygieneIdleTopic)
		if notice, err := f.n.LeadWakeNotice("no-such-lead", due); err != nil || notice.Text != "" {
			t.Fatalf("notice=%+v err=%v", notice, err)
		}
	})
	t.Run("no session database", func(t *testing.T) {
		t.Parallel()
		n := NewWhiteboardNudges(t.TempDir(), nil, io.Discard)
		defer n.Close()
		if notice, err := n.LeadWakeNotice("lead", due); err != nil || notice.Text != "" {
			t.Fatalf("notice=%+v err=%v", notice, err)
		}
	})
	t.Run("no board", func(t *testing.T) {
		t.Parallel()
		f, _ := newWakeNudgeFixture(t, hygieneIdleTopic)
		dir := f.n.stores.boardDirForKey(f.target.key)
		f.closeBoard(t)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if notice := f.wakeNotice(t, due); notice.Text != "" {
			t.Fatalf("notice for an absent board:\n%s", notice.Text)
		}
		if _, err := wsstate.Stat(dir); err == nil {
			t.Fatal("the check created a board")
		}
	})
	t.Run("shared reply ID", func(t *testing.T) {
		t.Parallel()
		f := newHygieneNudgeFixture(t, hygieneIdleTopic)
		nudgeWriteJSON(t, f.n.dirs().partPath("other-wake-lead", partKey), f.record)
		nudgeImportSessions(t, f.n)
		if f.wakeNotice(t, due).Text == "" {
			t.Fatal("no notice while the reply ID is unique")
		}
		// A real hash collision is no deterministic fixture.
		if err := f.n.records.withSessionDB(f.n.dirs(), func(db *sessionDB) error {
			res, err := db.db.ExecContext(context.Background(), `UPDATE sessions SET reply_id = ? WHERE key = 'other-wake-lead'`, f.row.ReplyID)
			if err != nil {
				return err
			}
			if rows, err := res.RowsAffected(); err != nil || rows != 1 {
				return fmt.Errorf("updated %d rows: %v", rows, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if notice := f.wakeNotice(t, due); notice.Text != "" {
			t.Fatalf("notice for an ambiguous reply ID:\n%s", notice.Text)
		}
	})
}

// A mail whose receipt was lost repeats once with a wakeup, whose receipt then
// holds: the scheduler does not replace it with the older mail's.
func TestWhiteboardHygieneWakeAfterLostReceipt(t *testing.T) {
	t.Parallel()
	f, a := newWakeNudgeFixture(t, hygieneIdleTopic)
	a.woken.Store(true)
	sent := nudgeNow.Add(hygieneWindow)
	f.sql(t, `CREATE TRIGGER refuse_receipt BEFORE INSERT ON hygiene_receipts BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	f.pass(t, "receipt refused", sent, sent.Add(f.n.interval))
	f.sql(t, `DROP TRIGGER refuse_receipt`)

	a.woken.Store(false)
	wokenAt := sent.Add(time.Hour)
	notice := f.wakeNotice(t, wokenAt)
	if notice.Text == "" {
		t.Fatal("the wakeup knows of the unrecorded mail")
	}
	if err := notice.Delivered(wokenAt); err != nil {
		t.Fatal(err)
	}
	a.woken.Store(true)
	f.pass(t, "after the wakeup", wokenAt.Add(time.Minute), wokenAt.Add(hygieneWindow))
	if len(f.n.hygieneUnrecorded) != 0 {
		t.Fatalf("the older receipt is still owed: %v", f.n.hygieneUnrecorded)
	}
	f.pass(t, "old window's end", sent.Add(hygieneWindow), wokenAt.Add(hygieneWindow))
	f.wantMails(t, "one window", 0, 1)
}

// The first scan schedules a lead woken before the scheduler existed; one woken
// later is scheduled by its poke, with no recovery scan due.
func TestWhiteboardHygieneWakeSchedulesLead(t *testing.T) {
	t.Parallel()
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("wokenBeforeStart=%v", early), func(t *testing.T) {
			t.Parallel()
			f, a := newWakeNudgeFixture(t, hygieneIdleTopic)
			var passes atomic.Int64
			f.n.tickets = func(string) wswhiteboard.TicketResolver { passes.Add(1); return nil }
			f.n.now = f.now
			f.at(nudgeNow.Add(hygieneWindow))
			a.woken.Store(early)
			f.n.Start()
			defer f.n.Close()
			if !early {
				wstestutil.Wait(t, "startup pass", func() (bool, string) { return passes.Load() > 0, "no pass" })
				a.woken.Store(true)
				f.n.PokeHygiene(f.row.ReplyID)
			}
			wstestutil.Wait(t, "hygiene mail", func() (bool, string) {
				_, mails := f.mails(t)
				return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
			})
			f.n.Close()
			f.wantMails(t, "whole run", 0, 1)
		})
	}
}
