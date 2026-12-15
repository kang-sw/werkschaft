package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type recordingTimer struct {
	mu        sync.Mutex
	durations []time.Duration
	timers    []*debounceTimer
}

func (rt *recordingTimer) start(d time.Duration) (<-chan time.Time, func()) {
	dt := &debounceTimer{c: make(chan time.Time, 1)}
	rt.mu.Lock()
	rt.durations = append(rt.durations, d)
	rt.timers = append(rt.timers, dt)
	rt.mu.Unlock()
	return dt.c, func() {
		rt.mu.Lock()
		dt.stopped = true
		rt.mu.Unlock()
	}
}

func (rt *recordingTimer) counts() (started, stopped int, durations []time.Duration) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, dt := range rt.timers {
		if dt.stopped {
			stopped++
		}
	}
	return len(rt.timers), stopped, slices.Clone(rt.durations)
}

type heldPeekingMail struct {
	*heldFakeMail
	peekMu sync.Mutex
	peeks  map[string]int
}

func newHeldPeekingMail() *heldPeekingMail {
	return &heldPeekingMail{
		heldFakeMail: newHeldFakeMail(),
		peeks:        make(map[string]int),
	}
}

func (m *heldPeekingMail) PeekMailSenders(_, key string) ([]string, error) {
	m.mu.Lock()
	var senders []string
	for _, cm := range m.queued[key] {
		senders = append(senders, cm.Sender)
	}
	m.mu.Unlock()
	m.holdMu.Lock()
	for _, slot := range m.holds[key] {
		if slot.hold == nil || !slot.hold.Held() {
			senders = append(senders, slot.cm.Sender)
		}
	}
	m.holdMu.Unlock()
	m.peekMu.Lock()
	m.peeks[key]++
	m.peekMu.Unlock()
	return senders, nil
}

func (m *heldPeekingMail) peekCount(key string) int {
	m.peekMu.Lock()
	defer m.peekMu.Unlock()
	return m.peeks[key]
}

func drainWakeHard(sub *wswake.Sub) {
	for {
		select {
		case <-sub.Hard():
		default:
			return
		}
	}
}

func TestChildMailBodyFormatting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		res  TurnResult
		want string
	}{
		{
			name: "done_text",
			res:  TurnResult{Status: TurnDone, Message: "finished cleanly"},
			want: "finished cleanly",
		},
		{
			name: "done_empty",
			res:  TurnResult{Status: TurnDone, Message: "  \n\t "},
			want: "(no final message)",
		},
		{
			name: "failed_with_multiline_error_and_message",
			res:  TurnResult{Status: TurnFailed, Error: "line one\n  line\ttwo ", Message: "partial reply"},
			want: "turn failed: line one line two\n\npartial reply",
		},
		{
			name: "interrupted_without_message",
			res:  TurnResult{Status: TurnInterrupted, Error: "daemon restart", Message: "  "},
			want: "turn interrupted: daemon restart",
		},
		{
			name: "empty_status_defaults_to_failed",
			res:  TurnResult{Error: "boom"},
			want: "turn failed: boom",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := childMailBody(tc.res); got != tc.want {
				t.Fatalf("childMailBody(%+v) = %q, want %q", tc.res, got, tc.want)
			}
		})
	}
}

func TestChildMailPostAttributionStdioWakeAndErrors(t *testing.T) {
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	drainWakeHard(sub)

	fixedNow := time.Date(2026, 12, 15, 4, 30, 0, 0, time.UTC)
	memberKey := "key-childattr01"
	memberID := wsmailbox.ReplyID(memberKey)
	rec := Record{ReplyID: memberID, WSKey: memberKey}

	var failNext error
	var calls int
	captured := &childMailRecorder{}
	r := NewRunner(Options{
		Now: func() time.Time { return fixedNow },
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			calls++
			if failNext != nil {
				return failNext
			}
			_ = captured.add(recipient, env, hold)
			if hold != nil {
				hold.Enqueued()
			}
			return nil
		},
	})
	t.Cleanup(r.Close)

	if err := r.postChildMail(rec, leadParent, "worker answer"); err != nil {
		t.Fatalf("postChildMail: %v", err)
	}
	wstestutil.WaitSignal(t, "unheld child mail wakes stdio mailbox", sub.Hard())
	list := captured.list()
	if len(list) != 1 {
		t.Fatalf("captured = %+v, want 1", list)
	}
	env := list[0].env
	if list[0].recipient != leadParent.ReplyID || env.From != "" || env.ReplyTo != wsmailbox.ReplyIDPrefix+rec.ReplyID ||
		env.Label != "" || env.Content != "worker answer" || env.SentAt != fixedNow.Format(time.RFC3339) {
		t.Fatalf("child mail envelope = %+v", list[0])
	}

	drainWakeHard(sub)
	if err := r.postParentNotice(leadParent, "parent system notice"); err != nil {
		t.Fatalf("postParentNotice: %v", err)
	}
	wstestutil.WaitSignal(t, "parent notice wakes stdio mailbox", sub.Hard())
	list = captured.list()
	if len(list) != 2 {
		t.Fatalf("captured = %+v, want 2", list)
	}
	notice := list[1]
	if notice.recipient != leadParent.ReplyID || notice.env.From != "" || notice.env.ReplyTo != "" ||
		notice.env.Label != wsmailbox.SystemLabel || notice.env.Content != "parent system notice" || notice.hold != nil {
		t.Fatalf("parent notice envelope = %+v", notice)
	}

	// Failed ChildMail calls hold.PostFailed(), skips wake, and releases the collection member.
	g := r.newSpawnCollection(leadParent, CollectionAnyMail, 0)
	m := &collectionMember{group: g}
	m.enroll(rec)
	g.seal()
	drainWakeHard(sub)
	failNext = errors.New("enqueue rejected")
	if err := r.postChildMail(rec, leadParent, "should fail"); err == nil {
		t.Fatal("expected postChildMail error")
	}
	select {
	case <-sub.Hard():
		t.Fatal("failed postChildMail woke stdio mailbox")
	default:
	}
	if !m.skipped || m.mailed || r.CollectionRestoreState(leadParent.ReplyID) != "" {
		t.Fatalf("failed post did not release collection member: skipped=%v mailed=%v state=%q", m.skipped, m.mailed, r.CollectionRestoreState(leadParent.ReplyID))
	}

	// Duplicate BeginPost on the same hold is a no-op without calling ChildMail again.
	beforeCalls := calls
	failNext = nil
	g2 := r.newSpawnCollection(leadParent, CollectionAnyMail, 0)
	m2 := &collectionMember{group: g2}
	m2.enroll(rec)
	g2.seal()
	hold := r.CollectionMail(rec.WSKey, leadParent.ReplyID)
	if !hold.BeginPost() {
		t.Fatal("first BeginPost failed")
	}
	if hold.BeginPost() {
		t.Fatal("second BeginPost unexpectedly succeeded")
	}
	if calls != beforeCalls {
		t.Fatalf("duplicate BeginPost called ChildMail")
	}
	// Empty parent or nil runner/ChildMail fail cleanly.
	if err := r.postChildMail(rec, ParentRef{Kind: ParentLead, ReplyID: ""}, "x"); err == nil {
		t.Fatal("expected empty parent reply-id error")
	}
	noPoster := NewRunner(Options{})
	t.Cleanup(noPoster.Close)
	if err := noPoster.postChildMail(rec, leadParent, "x"); err == nil {
		t.Fatal("expected unconfigured ChildMail error")
	}
	if err := (*Runner)(nil).postChildMail(rec, leadParent, "x"); err == nil {
		t.Fatal("expected nil runner error")
	}
}

func TestChildMailDefault30sDebounceAndImmediateFlush(t *testing.T) {
	t.Parallel()
	for _, status := range []string{TurnDone, TurnFailed, TurnInterrupted} {
		t.Run(status, func(t *testing.T) {
			mail := newPeekingMail()
			rt := &recordingTimer{}
			h, got := agentHarness(t, func(o *Options) {
				o.Mail = mail
				// Leave o.mailDebounce zero to verify the default 30s debounce window.
				o.Timer = rt.start
			})
			if h.runner.opts.mailDebounce != 30*time.Second {
				t.Fatalf("default runner mailDebounce = %v, want 30s", h.runner.opts.mailDebounce)
			}
			a, ap, b, bp := runningPair(t, h, mail)
			aKey := h.keyOf(a)
			bKey := h.keyOf(b)
			wstestutil.Wait(t, "child mailbox watched", func() (bool, string) {
				return mail.watched(bKey), "unwatched"
			})
			h.settledLoop(b)
			ap.reply("waiting for child")
			wstestutil.Wait(t, "parent idle and holding", func() (bool, string) {
				st := h.state(a)
				return st.Status == StatusIdle && st.Holding, fmt.Sprintf("status=%s holding=%v", st.Status, st.Holding)
			})
			h.settledLoop(a)

			beforeDrains := mail.drainCount()
			h.deliverPeeked(mail, a, aKey, b, "mailbox progress")
			wstestutil.Wait(t, "default 30s debounce armed", func() (bool, string) {
				started, _, _ := rt.counts()
				return started == 1, fmt.Sprintf("started=%d", started)
			})
			started, stopped, durations := rt.counts()
			if started != 1 || stopped != 0 || len(durations) != 1 || durations[0] != 30*time.Second {
				t.Fatalf("timer counts = started=%d stopped=%d durations=%v, want 1/0/[30s]", started, stopped, durations)
			}
			if n := mail.drainCount(); n != beforeDrains {
				t.Fatalf("debounce drained child mail early: %d -> %d", beforeDrains, n)
			}

			want := "turn complete"
			if status == TurnDone {
				bp.reply(want)
			} else {
				// Outstanding child work must not suppress failure or interruption mail.
				_, _ = h.agentRunning(h.holderOf(b), AgentSpawnRequest{Prompt: "outstanding", Tier: "small", Authority: "read-only"})
				c := h.settledLoop(b)
				var err error
				c.do(func() { c.reply = "turn complete"; err = c.completeTurn(status, "terminal error", 1) })
				if err != nil {
					t.Fatal(err)
				}
				want = "turn " + status + ": terminal error"
				if status == TurnFailed {
					want += "\n\nturn complete"
				}
			}
			turnText := ap.nextSent(t)
			progressIdx := strings.Index(turnText, "(child) mailbox progress")
			doneIdx := strings.Index(turnText, "(child) "+want)
			if progressIdx < 0 || doneIdx < 0 || progressIdx > doneIdx {
				t.Fatalf("parent wake = %q, want progress before turn complete", turnText)
			}
			c := h.settledLoop(a)
			_, stopped, _ = rt.counts()
			if stopped != 1 || c.mailDebounce.armed.Load() {
				t.Fatalf("immediate flush state: stopped=%d armed=%v", stopped, c.mailDebounce.armed.Load())
			}
			if n := mail.drainCount(); n < beforeDrains+1 {
				t.Fatalf("drain count = %d, want >= %d", n, beforeDrains+1)
			}
			if waiting := mail.waiting(aKey); len(waiting) != 0 {
				t.Fatalf("a's mailbox still has waiting mail after flush: %q", waiting)
			}
			h.settledLoop(b)
			h.settledLoop(a)
			select {
			case duplicate := <-ap.sent:
				t.Fatalf("duplicate parent wake: %q", duplicate)
			default:
			}
			childMails := got.forRecipient(a)
			if len(childMails) != 1 || childMails[0].env.From != "" || childMails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+b || childMails[0].env.Content != want {
				t.Fatalf("child turn mail = %+v", childMails)
			}

		})
	}
}

func TestChildMailHeldCollectionDoesNotFlushUnrelatedDebounceOrWakeStdio(t *testing.T) {
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)

	mail := newHeldPeekingMail()
	timers := &debounceTimers{}
	var h *harness
	got := &reports{}
	h, _ = agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.mailDebounce = debounceWindow
		o.Timer = timers.start
		o.ChildMail = func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			_ = got.childMailRecorder.add(recipient, env, hold)
			if h != nil && h.runner != nil {
				if rec, ok := h.runner.memoryRecordOf(recipient); ok && rec.WSKey != "" {
					sender, _ := strings.CutPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
					mail.deliverEnvelope(rec.WSKey, sender, env.Content, hold)
					return nil
				}
			}
			if hold != nil {
				hold.Enqueued()
			}
			return nil
		}
	})
	got.h = h

	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	parentKey := h.keyOf(parent)
	wstestutil.Wait(t, "parent mailbox watched", func() (bool, string) {
		return mail.watched(parentKey), "unwatched"
	})

	// Unrelated child outside the collection sends progress and arms parent's debounce.
	unrelated, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "unrelated", Tier: "small", Authority: "workdir-write"})

	// Two-member collection under the same parent.
	batchOut, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
		Collect: true,
		Agents:  []AgentBatchItem{collectionItem("first"), collectionItem("second")},
	}, nil)
	if err != nil || batchOut.Collection == nil || len(batchOut.Collection.Members) != 2 {
		t.Fatalf("AgentSpawnBatch = %+v, %v", batchOut, err)
	}
	m1 := batchOut.Collection.Members[0]
	m2 := batchOut.Collection.Members[1]
	p1 := h.backend.waitProc(t, 2)
	p1.nextSent(t)
	p2 := h.backend.waitProc(t, 3)
	p2.nextSent(t)

	// Put parent idle so a flush would wake it immediately if triggered.
	pp.reply("waiting")
	wstestutil.Wait(t, "parent idle and holding", func() (bool, string) {
		st := h.state(parent)
		return st.Status == StatusIdle && st.Holding, fmt.Sprintf("status=%s holding=%v", st.Status, st.Holding)
	})
	h.settledLoop(parent)

	beforePeeks := mail.peekCount(parentKey)
	mail.deliverFrom(parentKey, unrelated, "unrelated progress")
	wstestutil.Wait(t, "unrelated child mail peeked and debounced", func() (bool, string) {
		started, _ := timers.counts()
		return mail.peekCount(parentKey) > beforePeeks && started == 1, fmt.Sprintf("peeks=%d started=%d", mail.peekCount(parentKey), started)
	})
	cParent := h.settledLoop(parent)
	drainsBeforeHeld := mail.drainCount()
	drainWakeHard(sub)

	// First batch member completes while second is still running: mail is held by collection.
	p1.reply("first batch member done")
	wstestutil.Wait(t, "held batch mail captured", func() (bool, string) {
		mails := got.forRecipient(parent)
		return len(mails) == 1, fmt.Sprintf("captured=%d", len(mails))
	})
	h.settledLoop(m1)
	firstMail := got.forRecipient(parent)[0]
	if firstMail.hold == nil || !firstMail.hold.Captured() || !firstMail.hold.Held() {
		t.Fatalf("first collection mail was not held: %+v", firstMail)
	}

	// Causal barrier: ensure parent loop processes any pending wake/signal before negative assertions.
	h.settledLoop(parent)
	select {
	case <-sub.Hard():
		t.Fatal("held collection mail woke stdio mailbox")
	default:
	}
	if _, stopped := timers.counts(); stopped != 0 || !cParent.mailDebounce.armed.Load() {
		t.Fatalf("held collection mail flushed unrelated debounce: stopped=%d armed=%v", stopped, cParent.mailDebounce.armed.Load())
	}
	if n := mail.drainCount(); n != drainsBeforeHeld {
		t.Fatalf("held collection mail triggered drain: %d -> %d", drainsBeforeHeld, n)
	}
	if waiting := mail.waiting(parentKey); !slices.Contains(waiting, "unrelated progress") {
		t.Fatalf("unrelated child mail disappeared from mailbox: %q", waiting)
	}

	// Second batch member completes: collection releases, wakes stdio mailbox, and flushes all mail together.
	p2.reply("second batch member done")
	wstestutil.WaitSignal(t, "released collection wakes stdio mailbox", sub.Hard())
	wokeText := pp.nextSent(t)
	for _, want := range []string{"(child) unrelated progress", "(child) first batch member done", "(child) second batch member done"} {
		if !strings.Contains(wokeText, want) {
			t.Fatalf("parent wake missing %q: %q", want, wokeText)
		}
	}
	h.settledLoop(parent)
	if _, stopped := timers.counts(); stopped != 1 || cParent.mailDebounce.armed.Load() {
		t.Fatalf("collection release did not flush debounce: stopped=%d armed=%v", stopped, cParent.mailDebounce.armed.Load())
	}
	if firstMail.hold.Held() {
		t.Fatal("first collection mail remained held after release")
	}
	if st := h.state(m1); st.Holding {
		t.Fatalf("m1 holding = true after settle")
	}
	if st := h.state(m2); st.Holding {
		t.Fatalf("m2 holding = true after settle")
	}
}

// reports.add requires an explicit delivery adapter for wrapped mailboxes.
type parkedCompletionMail struct{ *parkedPeekingMail }

func (m *parkedCompletionMail) deliverEnvelope(key, sender, text string, hold *CollectionMailHold) {
	enqueueFakeMail(m.fakeMail, key, sender, text, hold)
}

// Parked watchers normally race posting against rehydration. Hold their stop
// boundary explicitly so both sides of that race are independently reproducible.
func TestChildMailParkedFlushSurvivesRegistration(t *testing.T) {
	for _, midUnpark := range []bool{false, true} {
		t.Run(fmt.Sprintf("mid_unpark=%v", midUnpark), func(t *testing.T) {
			mail := &parkedCompletionMail{newParkedPeekingMail()}
			rt := &recordingTimer{}
			h, _ := agentHarness(t, func(o *Options) {
				o.Mail = mail
				o.Timer = rt.start
				o.ParkIdleChildren = true
			})
			parent, child := settledPair(t, h)
			wstestutil.Wait(t, "parent parked", func() (bool, string) {
				return h.runner.isParked(parent), "waiting for park"
			})
			key := h.keyOf(parent)
			rec := h.record(child)
			ref := ParentRef{Kind: ParentConversation, ReplyID: parent}
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			if midUnpark {
				h.runner.mu.Lock()
				h.runner.parkStop[parent] = func() {
					close(entered)
					<-release
				}
				h.runner.mu.Unlock()
				go func() { h.runner.unpark(parent); close(done) }()
				wstestutil.WaitSignal(t, "unpark stopped before registration", entered)
			}
			if err := h.runner.postChildMail(rec, ref, "parked completion"); err != nil {
				t.Fatal(err)
			}
			h.runner.mu.Lock()
			pending := h.runner.parkedMailFlush[parent]
			h.runner.mu.Unlock()
			if !pending {
				t.Fatal("parked completion lost its flush request")
			}
			if midUnpark {
				unblock()
				wstestutil.WaitSignal(t, "unpark complete", done)
			} else {
				h.runner.unpark(parent)
			}
			p := h.backend.waitProc(t, 2)
			text := p.nextSent(t)
			if strings.Count(text, "(child) parked completion") != 1 {
				t.Fatalf("completion delivery = %q", text)
			}
			c := h.settledLoop(parent)
			h.runner.mu.Lock()
			pending = h.runner.parkedMailFlush[parent]
			h.runner.mu.Unlock()
			if pending || c.mailDebounce.flush.Load() || len(mail.waiting(key)) != 0 {
				t.Fatal("completion flush was not consumed exactly once")
			}
			before, _, _ := rt.counts()
			// Repark, then send ordinary child mail. It must arm the default
			// debounce again, proving the bypass did not leak to a later park.
			p.reply("settled again")
			h.asleep(parent)
			wstestutil.Wait(t, "parent parked again", func() (bool, string) {
				return h.runner.isParked(parent), "waiting for second park"
			})
			mail.deliverFrom(key, child, "later explicit mail")
			h.runner.unpark(parent)
			wstestutil.Wait(t, "later child mail debounced", func() (bool, string) {
				n, _, durations := rt.counts()
				return n == before+1 && durations[n-1] == 30*time.Second, fmt.Sprintf("timers=%d", n)
			})
			h.settledLoop(parent)
			if waiting := mail.waiting(key); !slices.Contains(waiting, "later explicit mail") {
				t.Fatalf("later mail bypassed debounce: %q", waiting)
			}
		})
	}
}

func TestChildMailDropParkedClearsFlush(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	r.mu.Lock()
	r.parked = map[string]bool{"parent": true}
	r.mu.Unlock()
	r.flushParentChildMail("parent")
	r.flushParentChildMail("external")
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.parkedMailFlush["parent"] || len(r.parkedMailFlush) != 1 {
		t.Fatalf("flush flags = %v", r.parkedMailFlush)
	}
	r.dropParkedLocked("parent")
	if len(r.parkedMailFlush) != 0 {
		t.Fatalf("stale flush flags = %v", r.parkedMailFlush)
	}
}
