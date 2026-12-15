package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// debounceFence is a fenceFixture whose worker's mailbox is a peekingMail
// with a test-fired debounce timer, and a closed child of the worker whose
// mail the debounce holds.
type debounceFence struct {
	*fenceFixture
	mail     *peekingMail
	timers   *debounceTimers
	captured *childMailRecorder
	key      string
	child    string
	childRec Record
}

func newDebounceFence(t *testing.T) *debounceFence {
	t.Helper()
	d := &debounceFence{mail: newPeekingMail(), timers: &debounceTimers{}, captured: &childMailRecorder{}}
	f := &fenceFixture{log: &logBuffer{}, remote: &fenceRemoteMail{}, skew: &atomic.Int64{}}
	var workerID atomic.Pointer[string]
	f.r, f.b, f.c = rotationWorkerWith(t, BackendCodex, wsconfig.CompactionModeWS, func(o *Options) {
		o.Log = f.log
		o.RemoteMail = f.remote
		o.Now = func() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) }
		o.Mail = d.mail
		o.mailDebounce = debounceWindow
		o.Timer = d.timers.start
		o.ChildMail = func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			_ = d.captured.add(recipient, env, hold)
			// Isolate mailbox delivery to the worker; parent mail is recorded
			// without waking the parent lead on the shared wsCompactBackend.
			target := workerID.Load()
			if target == nil || recipient != *target {
				if hold != nil {
					hold.Enqueued()
				}
				return nil
			}
			rec, ok := f.r.memoryRecordOf(recipient)
			if !ok || rec.WSKey == "" {
				if hold != nil {
					hold.Enqueued()
				}
				return nil
			}
			sender, _ := strings.CutPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
			if sender == "" {
				sender, _ = strings.CutPrefix(env.From, wsmailbox.ReplyIDPrefix)
			}
			enqueueFakeMail(d.mail.fakeMail, rec.WSKey, sender, env.Content, hold)
			return nil
		}
	})
	rec := f.c.record()
	f.id, f.parent = rec.ReplyID, rec.Parent.ReplyID
	workerID.Store(&f.id)
	d.fenceFixture, d.key = f, rec.WSKey
	// A closed child of the worker: its mail reads as the worker's child's
	// (mailRelation), so the debounce holds it.
	d.child = f.id + "-child"
	d.childRec = Record{ReplyID: d.child, Root: rec.Root, Parent: &ParentRef{Kind: ParentConversation, ReplyID: f.id}, ClosedAt: "closed"}
	f.r.mu.Lock()
	f.r.closed[d.child] = d.childRec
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

// flushChildCompletion posts the child's turn-end auto-mail via postChildMail
// and triggers the runner's immediate parent debounce flush.
func (d *debounceFence) flushChildCompletion(t *testing.T, report string) {
	t.Helper()
	d.c.doT(t, func(failf func(string, ...any)) {
		if d.c.turn {
			failf("the completion flush needs an idle worker")
			return
		}
	})
	if err := d.r.postChildMail(d.childRec, ParentRef{Kind: ParentConversation, ReplyID: d.id}, report); err != nil {
		t.Fatalf("postChildMail: %v", err)
	}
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

// Held child mail flushed with a child's completion auto-mail is post-abort
// mail: it lifts a worker's cap-abort fence, and both start one turn in
// FIFO order without Record.Reports bundling.
func TestCapAbortFenceLiftedByFlushedChildMail(t *testing.T) {
	d := newDebounceFence(t)
	d.capAbort(t)
	const mail, report = "child progress after the cap", "child turn report after the cap"
	d.holdChildMail(t, mail)
	drains := d.mail.drainCount()
	d.flushChildCompletion(t, report)
	wstestutil.Wait(t, "mail and completion mail start one turn", func() (bool, string) {
		sends := d.sends()
		return len(sends) == 2 && mailBeforeReport(sends[1:], "(child) "+mail, "(child) "+report), fmt.Sprintf("sends=%q", sends)
	})
	d.c.doT(t, func(failf func(string, ...any)) {
		if !d.c.turn || d.c.compactCapAborted != nil {
			failf("turn=%v fence=%v", d.c.turn, d.c.compactCapAborted != nil)
		}
		if len(d.c.rec.Reports) != 0 || len(d.c.rec.Mail) != 0 || d.c.heldSenders != nil {
			failf("reports=%q mail=%q heldSenders=%q", d.c.rec.Reports, d.c.rec.Mail, d.c.heldSenders)
		}
		if d.c.mailDebounce.armed.Load() || d.c.mailDebounce.timerC != nil {
			failf("armed=%v timer=%v", d.c.mailDebounce.armed.Load(), d.c.mailDebounce.timerC != nil)
		}
	})
	if n := d.mail.drainCount(); n != drains+1 {
		t.Fatalf("explicit + completion claimed %d times, want 1", n-drains)
	}
	if waiting := d.mail.waiting(d.key); len(waiting) != 0 {
		t.Fatalf("mailbox still holds %q", waiting)
	}
	if _, stopped := d.timers.counts(); stopped != 1 {
		t.Fatalf("the flush did not stop the debounce (stops %d)", stopped)
	}
	var toWorker, toParent []capturedChildMail
	for _, m := range d.captured.list() {
		switch m.recipient {
		case d.id:
			toWorker = append(toWorker, m)
		case d.parent:
			toParent = append(toParent, m)
		default:
			t.Fatalf("unexpected captured child mail recipient %+v", m)
		}
	}
	if len(toWorker) != 1 || toWorker[0].env.From != "" || toWorker[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+d.child || toWorker[0].env.Content != report {
		t.Fatalf("captured worker child mail = %+v", toWorker)
	}
	if len(toParent) != 1 || toParent[0].env.From != "" || toParent[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+d.id || !strings.Contains(toParent[0].env.Content, "compaction rotation cap reached") {
		t.Fatalf("captured parent child mail = %+v", toParent)
	}
	if kinds := fenceDropKinds(d.b.latest()); len(kinds) != 0 {
		t.Fatalf("the fence dropped %v", kinds)
	}
	if !strings.Contains(d.log.String(), "compaction cap fence lifted by genuine mail") {
		t.Fatalf("log lacks the lift:\n%s", d.log.String())
	}
}

// Debounced child mail flushed with a child's completion auto-mail is
// genuine external input in Record.Mail: on a session latched above hard
// (fenced or not) preTurnHardCompaction compacts first, both land in FIFO
// order on the compacted session, and the hard-cap latches are cleared.
func TestPreTurnHardCompactionCountsFlushedChildMail(t *testing.T) {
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
			drains := d.mail.drainCount()
			d.flushChildCompletion(t, report)
			wstestutil.Wait(t, "mail and completion mail delivered on the compacted session", func() (bool, string) {
				starts, _, _ := d.b.snapshot()
				sends, _ := d.b.latest().sent()
				return len(starts) == 2 && mailBeforeReport(sends, "(child) "+mail, "(child) "+report), fmt.Sprintf("starts=%d sends=%q", len(starts), sends)
			})
			if sends, _ := old.sent(); countContaining(sends, mail) != 0 || countContaining(sends, report) != 0 {
				t.Fatalf("the flush reached the overflowed session: %q", sends)
			}
			d.c.doT(t, func(failf func(string, ...any)) {
				if d.c.compactPreTurnStaged || d.c.compactHardHandled || d.c.compactHardIssued || d.c.compactHardSteered || d.c.compactHardSteerID != "" {
					failf("latches after delivery: staged=%v handled=%v issued=%v steered=%v id=%q",
						d.c.compactPreTurnStaged, d.c.compactHardHandled, d.c.compactHardIssued, d.c.compactHardSteered, d.c.compactHardSteerID)
				}
				if !d.c.turn || d.c.compactCapAborted != nil || len(d.c.rec.Reports) != 0 || len(d.c.rec.Mail) != 0 {
					failf("turn=%v fence=%v reports=%q mail=%q", d.c.turn, d.c.compactCapAborted != nil, d.c.rec.Reports, d.c.rec.Mail)
				}
				if d.c.mailDebounce.armed.Load() {
					failf("armed remained true after flush")
				}
			})
			if n := d.mail.drainCount(); n != drains+1 {
				t.Fatalf("explicit + completion claimed %d times, want 1", n-drains)
			}
			if _, stopped := d.timers.counts(); stopped != 1 {
				t.Fatalf("the flush did not stop the debounce (stops %d)", stopped)
			}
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
