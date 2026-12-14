package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// debounceFence is a fenceFixture whose worker's mailbox is a peekingMail
// with a test-fired debounce timer, and a closed child of the worker whose
// mail the debounce holds.
type debounceFence struct {
	*fenceFixture
	mail   *peekingMail
	timers *debounceTimers
	key    string
	child  string
}

func newDebounceFence(t *testing.T) *debounceFence {
	t.Helper()
	d := &debounceFence{mail: newPeekingMail(), timers: &debounceTimers{}}
	f := &fenceFixture{log: &logBuffer{}, remote: &fenceRemoteMail{}, skew: &atomic.Int64{}}
	f.r, f.b, f.c = rotationWorkerWith(t, BackendCodex, wsconfig.CompactionModeWS, func(o *Options) {
		o.Log = f.log
		o.RemoteMail = f.remote
		o.Now = func() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) }
		o.Mail = d.mail
		o.mailDebounce = debounceWindow
		o.Timer = d.timers.start
	})
	rec := f.c.record()
	f.id, f.parent = rec.ReplyID, rec.Parent.ReplyID
	d.fenceFixture, d.key = f, rec.WSKey
	// A closed child of the worker: its mail reads as the worker's child's
	// (mailRelation), so the debounce holds it.
	d.child = f.id + "-child"
	f.r.mu.Lock()
	f.r.closed[d.child] = Record{ReplyID: d.child, Root: rec.Root, Parent: &ParentRef{Kind: ParentConversation, ReplyID: f.id}, ClosedAt: "closed"}
	f.r.mu.Unlock()
	wstestutil.Wait(t, "worker mailbox watched", func() (bool, string) {
		return d.mail.watched(d.key), "unwatched"
	})
	return d
}

// holdChildMail delivers child mail the worker's debounce holds in the
// mailbox.
func (d *debounceFence) holdChildMail(t *testing.T, text string) {
	t.Helper()
	before := d.mail.peekCount(d.key)
	d.mail.deliverFrom(d.key, d.child, text)
	wstestutil.Wait(t, "the debounce held the child mail", func() (bool, string) {
		started, _ := d.timers.counts()
		return d.mail.peekCount(d.key) > before && started == 1, fmt.Sprintf("started=%d", started)
	})
	d.c.doT(t, func(failf func(string, ...any)) {
		if !d.c.mailDebounce.armed.Load() || !slices.Equal(d.mail.waiting(d.key), []string{text}) {
			failf("armed=%v mailbox=%q", d.c.mailDebounce.armed.Load(), d.mail.waiting(d.key))
		}
	})
}

// handOff runs deliver's hand-off of a child's turn report with the held
// mail (takeReportsWithMail) in the worker's loop.
func (d *debounceFence) handOff(t *testing.T, report string) {
	t.Helper()
	d.c.doT(t, func(failf func(string, ...any)) {
		if d.c.turn {
			failf("the hand-off needs an idle worker")
			return
		}
		d.c.takeReportsWithMail([]string{report})
	})
}

// mailBeforeReport reports whether one of texts carries mail, then report.
func mailBeforeReport(texts []string, mail, report string) bool {
	for _, text := range texts {
		m, r := strings.Index(text, mail), strings.Index(text, report)
		if m >= 0 && r > m {
			return true
		}
	}
	return false
}

// Held child mail a report hand-off moves into Record.Reports is post-abort
// mail: it lifts a worker's cap-abort fence, and the mail and the report
// start one turn, the mail first.
func TestCapAbortFenceLiftedByMailMovedIntoReports(t *testing.T) {
	d := newDebounceFence(t)
	d.capAbort(t)
	const mail, report = "child progress after the cap", "child turn report after the cap"
	d.holdChildMail(t, mail)
	d.handOff(t, report)
	wstestutil.Wait(t, "mail and report start one turn", func() (bool, string) {
		sends := d.sends()
		return len(sends) == 2 && mailBeforeReport(sends[1:], mail, report), fmt.Sprintf("sends=%q", sends)
	})
	d.c.doT(t, func(failf func(string, ...any)) {
		if !d.c.turn || d.c.compactCapAborted != nil {
			failf("turn=%v fence=%v", d.c.turn, d.c.compactCapAborted != nil)
		}
		if len(d.c.rec.Reports) != 0 || len(d.c.rec.Mail) != 0 || d.c.mailDebounce.reportMail != nil || d.c.heldSenders != nil {
			failf("reports=%q mail=%q reportMail=%q heldSenders=%q", d.c.rec.Reports, d.c.rec.Mail, d.c.mailDebounce.reportMail, d.c.heldSenders)
		}
	})
	if kinds := fenceDropKinds(d.b.latest()); len(kinds) != 0 {
		t.Fatalf("the fence dropped %v", kinds)
	}
	if !strings.Contains(d.log.String(), "compaction cap fence lifted by genuine mail") {
		t.Fatalf("log lacks the lift:\n%s", d.log.String())
	}
}

// Mail a report hand-off moves into Record.Reports is genuine external
// input, as Record.Mail is: on a session latched above hard (fenced or
// not) preTurnHardCompaction compacts first, the mail and report land on
// the compacted session, and the hard-cap latches are cleared.
func TestPreTurnHardCompactionCountsMailMovedIntoReports(t *testing.T) {
	for _, fenced := range []bool{false, true} {
		name := "latched"
		if fenced {
			name = "cap_abort_fenced"
		}
		t.Run(name, func(t *testing.T) {
			d := newDebounceFence(t)
			old := d.b.latest()
			if fenced {
				d.c.do(func() { latchAboveHard(d.c) })
				d.capAbort(t)
			} else {
				d.c.do(func() { d.c.handle(Event{TurnEnd: true}) })
				d.c.do(func() { latchAboveHard(d.c) })
			}
			const mail, report = "child mail on a latched session", "child report on a latched session"
			d.holdChildMail(t, mail)
			d.handOff(t, report)
			wstestutil.Wait(t, "mail and report delivered on the compacted session", func() (bool, string) {
				starts, _, _ := d.b.snapshot()
				sends, _ := d.b.latest().sent()
				return len(starts) == 2 && mailBeforeReport(sends, mail, report), fmt.Sprintf("starts=%d sends=%q", len(starts), sends)
			})
			if sends, _ := old.sent(); countContaining(sends, mail) != 0 || countContaining(sends, report) != 0 {
				t.Fatalf("the hand-off reached the overflowed session: %q", sends)
			}
			d.c.doT(t, func(failf func(string, ...any)) {
				if d.c.compactPreTurnStaged || d.c.compactHardHandled || d.c.compactHardIssued || d.c.compactHardSteered || d.c.compactHardSteerID != "" {
					failf("latches after delivery: staged=%v handled=%v issued=%v steered=%v id=%q",
						d.c.compactPreTurnStaged, d.c.compactHardHandled, d.c.compactHardIssued, d.c.compactHardSteered, d.c.compactHardSteerID)
				}
				if !d.c.turn || d.c.compactCapAborted != nil || len(d.c.rec.Reports) != 0 || d.c.mailDebounce.reportMail != nil {
					failf("turn=%v fence=%v reports=%q reportMail=%q", d.c.turn, d.c.compactCapAborted != nil, d.c.rec.Reports, d.c.mailDebounce.reportMail)
				}
			})
		})
	}
}

// Child mail the debounce still holds in the mailbox when the cap abort
// fences the worker arrived before the abort: the fence claims it into its
// snapshot at once (stopping the debounce), so it is dropped as stale mail
// and never lifts the fence later.
func TestCapAbortFenceClaimsPreAbortDebouncedMail(t *testing.T) {
	d := newDebounceFence(t)
	const mail = "child mail held through the cap abort"
	d.holdChildMail(t, mail)
	d.capAbort(t)
	wstestutil.Wait(t, "the pre-abort child mail dropped", func() (bool, string) {
		kinds := fenceDropKinds(d.b.latest())
		return slices.Equal(kinds, []string{"mail"}), fmt.Sprintf("kinds=%v", kinds)
	})
	d.c.doT(t, func(failf func(string, ...any)) {
		if d.c.turn || len(d.sends()) != 1 || d.c.compactCapAborted == nil {
			failf("turn=%v sends=%q fence=%v", d.c.turn, d.sends(), d.c.compactCapAborted != nil)
		}
		if d.c.mailDebounce.armed.Load() || d.c.mailDebounce.timerC != nil || len(d.c.rec.Mail) != 0 || d.c.heldSenders != nil {
			failf("armed=%v timer=%v mail=%q heldSenders=%q", d.c.mailDebounce.armed.Load(), d.c.mailDebounce.timerC != nil, d.c.rec.Mail, d.c.heldSenders)
		}
		if waiting := d.mail.waiting(d.key); len(waiting) != 0 {
			failf("mailbox still holds %q", waiting)
		}
	})
	if _, stopped := d.timers.counts(); stopped != 1 {
		t.Fatalf("the fence did not stop the debounce (stops %d)", stopped)
	}
}
