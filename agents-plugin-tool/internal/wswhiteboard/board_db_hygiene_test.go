package wswhiteboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	hygieneBase   = time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	hygieneClosed = stubTicketResolver{"261101-feat-one": TicketDone, "261102-bug-two": TicketDropped, "261103-feat-open": TicketReady}
)

func hygieneState(t *testing.T, commands string) *State {
	t.Helper()
	s := &State{}
	stateApply(t, s, commands, hygieneBase)
	return s
}

// hygieneUndeclare drops every state declaration. A new topic declares
// discussing by itself; only an older board has topics with no state.
func hygieneUndeclare(s *State) *State {
	for i := range s.Topics {
		s.Topics[i].Entries = slices.DeleteFunc(s.Topics[i].Entries, func(e Entry) bool { return len(e.TopicState) > 0 })
	}
	return s
}

func hygieneBoard(t *testing.T, s *State, opts BoardDBOptions) *BoardDB {
	t.Helper()
	b, err := CreateBoardDB(filepath.Join(t.TempDir(), "board"), s, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// hygieneTopic is one topic with a log and, unless state is "", that state in
// place of the default.
func hygieneTopic(name, attrs, state, extra string) string {
	out := `<wb:topic name="` + name + `"` + attrs + `><wb:log>work</wb:log>` + extra
	if state != "" {
		out += `<wb:state value="` + state + `"/>`
	}
	return out + `</wb:topic>`
}

func hygienePeek(t *testing.T, b *BoardDB, reply string, now time.Time, tickets TicketResolver) HygienePlan {
	t.Helper()
	plan, err := b.PeekHygiene(reply, now, tickets)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Next.IsZero() && !plan.Next.After(now) {
		t.Fatalf("Next %v is not after now %v", plan.Next, now)
	}
	return plan
}

// hygieneListed returns the topic names a notice lists, in order.
func hygieneListed(plan HygienePlan) []string {
	var names []string
	for _, line := range strings.Split(plan.Message, "\n") {
		if name, _, ok := strings.Cut(strings.TrimPrefix(line, "- "), " ("); ok && strings.HasPrefix(line, "- ") {
			names = append(names, name)
		}
	}
	return names
}

// hygieneTopicLine returns the notice line that lists name, or "".
func hygieneTopicLine(plan HygienePlan, name string) string {
	for _, line := range strings.Split(plan.Message, "\n") {
		if strings.HasPrefix(line, "- "+name+" (") {
			return line
		}
	}
	return ""
}

func hygieneSnooze(t *testing.T, b *BoardDB, topic, snooze string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	dir := b.topicDirs[topic]
	row := b.topicHygieneLocked(dir)
	row.Snooze = snooze
	tx, err := b.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	publish, err := b.putTopicHygieneLocked(tx, map[string]topicHygieneRow{dir: row})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	publish()
}

func hygieneRow(b *BoardDB, topic string) topicHygieneRow {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.topicHygieneLocked(b.topicDirs[topic])
}

func hygieneAccept() bool { return true }

func hygieneNotify(t *testing.T, b *BoardDB, reply string, now time.Time) (HygienePlan, int) {
	t.Helper()
	sent := 0
	plan, err := b.NotifyHygiene(reply, now, hygieneAccept, func(string) error { sent++; return nil }, func() {}, hygieneClosed)
	if err != nil {
		t.Fatal(err)
	}
	return plan, sent
}

func TestHygieneTargets(t *testing.T) {
	const ask = `<wb:add class="check"><wb:title>Verify</wb:title></wb:add>`
	const run = `<wb:topic name="T"%s><wb:log>work</wb:log><wb:state value="implementing" owner="worker" eta_minutes="30"/></wb:topic>`
	const closed = ` tickets="261101-feat-one 261102-bug-two"`
	const mixed = ` tickets="261101-feat-one 261103-feat-open"`
	idleAt := hygieneBase.Add(hygieneInterval)
	late := idleAt.Add(2 * time.Hour)
	const whyEmpty, whyHeld, whyTickets = "no open", "held", "261101-feat-one"
	for _, tc := range []struct {
		name     string
		commands string
		setup    func(*testing.T, *BoardDB)
		now      time.Time
		why      []string // reason tokens of a listed topic; no other may appear
		tickets  bool
		next     time.Time
	}{
		{name: "waiting", commands: hygieneTopic("T", "", StateWaiting, ""), now: idleAt, why: []string{whyEmpty}},
		{name: "discussing", commands: hygieneTopic("T", "", StateDiscussing, ""), now: idleAt, why: []string{whyEmpty}},
		{name: "researching", commands: hygieneTopic("T", "", StateResearching, ""), now: idleAt, why: []string{whyEmpty}},
		{name: "under six hours", commands: hygieneTopic("T", "", StateWaiting, ""), now: idleAt.Add(-time.Second), next: idleAt},
		{name: "open unheld item", commands: hygieneTopic("T", "", StateWaiting, ask), now: late},
		{name: "held only", commands: hygieneTopic("T", "", StateWaiting, ask), now: late, why: []string{whyHeld}, setup: func(t *testing.T, b *BoardDB) {
			if _, err := b.SetHold(1, true); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "one held one not", commands: hygieneTopic("T", "", StateWaiting, ask+ask), now: late, setup: func(t *testing.T, b *BoardDB) {
			if _, err := b.SetHold(1, true); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "active snooze", commands: hygieneTopic("T", "", StateWaiting, ""), now: late, next: late.Add(time.Hour), setup: func(t *testing.T, b *BoardDB) {
			hygieneSnooze(t, b, "T", late.Add(time.Hour).Format(time.RFC3339Nano))
		}},
		{name: "expired snooze", commands: hygieneTopic("T", "", StateWaiting, ""), now: late, why: []string{whyEmpty}, setup: func(t *testing.T, b *BoardDB) {
			hygieneSnooze(t, b, "T", late.Format(time.RFC3339Nano))
		}},
		{name: "unreadable snooze", commands: hygieneTopic("T", "", StateWaiting, ""), now: late, why: []string{whyEmpty}, setup: func(t *testing.T, b *BoardDB) {
			hygieneSnooze(t, b, "T", "later")
		}},
		{name: "pinned", commands: hygieneTopic("T", closed, StateWaiting, ""), now: late, setup: func(t *testing.T, b *BoardDB) {
			hygieneSnooze(t, b, "T", hygienePinned)
		}},
		{name: "implementing", commands: fmt.Sprintf(run, ""), now: late},
		{name: "implementing with closed tickets", commands: fmt.Sprintf(run, closed), now: late, why: []string{whyTickets}},
		{name: "implementing with closed tickets under six hours", commands: fmt.Sprintf(run, closed), now: idleAt.Add(-time.Second), next: idleAt},
		{name: "implementing with an open ticket", commands: fmt.Sprintf(run, mixed), now: late, tickets: true},
		{name: "awaiting-confirmation", commands: hygieneTopic("T", "", StateAwaitingConfirmation, ""), now: late},
		{name: "awaiting-confirmation held only", commands: hygieneTopic("T", "", StateAwaitingConfirmation, ask), now: late, setup: func(t *testing.T, b *BoardDB) {
			if _, err := b.SetHold(1, true); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "awaiting-confirmation with closed tickets", commands: hygieneTopic("T", closed, StateAwaitingConfirmation, ask), now: late, why: []string{whyTickets}},
		{name: "no declared state", commands: hygieneTopic("T", "", "", ""), now: late},
		{name: "no declared state with closed tickets", commands: hygieneTopic("T", closed, "", ""), now: late, why: []string{whyTickets}},
		{name: "unresolved ticket", commands: hygieneTopic("T", ` tickets="261101-feat-one 261109-feat-gone"`, "", ""), now: late, tickets: true},
		{name: "both rules", commands: hygieneTopic("T", closed, StateWaiting, ""), now: late, why: []string{whyEmpty, whyTickets}},
		{name: "both rules held", commands: hygieneTopic("T", closed, StateWaiting, ask), now: late, why: []string{whyHeld, whyTickets}, setup: func(t *testing.T, b *BoardDB) {
			if _, err := b.SetHold(1, true); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "idle rule despite an open ticket", commands: hygieneTopic("T", mixed, StateWaiting, ""), now: late, why: []string{whyEmpty}},
		{name: "closed", commands: hygieneTopic("T", closed, StateWaiting, "") + `<wb:topic name="T"><wb:close result="done"/></wb:topic>`, now: late},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := hygieneState(t, tc.commands)
			if strings.HasPrefix(tc.name, "no declared state") || tc.name == "unresolved ticket" {
				hygieneUndeclare(s)
			}
			b := hygieneBoard(t, s, BoardDBOptions{Now: func() time.Time { return hygieneBase }})
			if tc.setup != nil {
				tc.setup(t, b)
			}
			plan := hygienePeek(t, b, "lead", tc.now, hygieneClosed)
			want := []string(nil)
			if len(tc.why) > 0 {
				want = []string{"T"}
			}
			if got := hygieneListed(plan); !slices.Equal(got, want) || plan.Due() != (len(tc.why) > 0) {
				t.Fatalf("listed %v, want %v\n%s", got, want, plan.Message)
			}
			line := hygieneTopicLine(plan, "T")
			for _, token := range []string{whyEmpty, whyHeld, whyTickets} {
				if strings.Contains(line, token) != slices.Contains(tc.why, token) {
					t.Fatalf("reason %q, want only %q", line, tc.why)
				}
			}
			if plan.Tickets != tc.tickets || !plan.Next.Equal(tc.next) {
				t.Fatalf("tickets %v next %v, want %v %v", plan.Tickets, plan.Next, tc.tickets, tc.next)
			}
		})
	}
}

func TestHygieneUnreadableEvidenceIsNotIdle(t *testing.T) {
	// A malformed stem cannot be written through a command; an older store may
	// still hold one.
	s := hygieneUndeclare(hygieneState(t, hygieneTopic("T", ` tickets="261101-feat-one"`, "", "")))
	s.Topics[0].Tickets = append(s.Topics[0].Tickets, "not a stem")
	b := hygieneBoard(t, s, BoardDBOptions{})
	late := hygieneBase.Add(24 * time.Hour)
	if plan := hygienePeek(t, b, "lead", late, stubTicketResolver{"261101-feat-one": TicketDone, "not a stem": TicketDone}); plan.Due() || !plan.Tickets {
		t.Fatalf("malformed stem counted as closed: %+v", plan)
	}
	if plan := hygienePeek(t, b, "lead", late, nil); plan.Due() {
		t.Fatal("a missing resolver counted tickets as closed")
	}

	s = hygieneState(t, hygieneTopic("T", "", StateWaiting, ""))
	for i := range s.Topics[0].Entries {
		s.Topics[0].Entries[i].At = ""
	}
	b = hygieneBoard(t, s, BoardDBOptions{})
	if plan := hygienePeek(t, b, "lead", late, nil); plan.Due() || !plan.Next.IsZero() || plan.Tickets {
		t.Fatalf("topic with no activity time was treated as idle: %+v", plan)
	}
}

func TestHygieneActivity(t *testing.T) {
	setup := hygieneTopic("T", ` tickets="261101-feat-one"`, StateWaiting, `<wb:body>first</wb:body><wb:add class="policy"><wb:title>Pick</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>`)
	apply := func(commands string) func(*testing.T, *BoardDB, time.Time) {
		return func(t *testing.T, b *BoardDB, at time.Time) {
			if _, problems, committed, err := b.Apply(commands, Env{Now: at}, nil); err != nil || len(problems) != 0 || !committed {
				t.Fatalf("Apply: %v %v %v", committed, problems, err)
			}
		}
	}
	for _, tc := range []struct {
		name   string
		act    func(*testing.T, *BoardDB, time.Time)
		counts bool
	}{
		{"log", apply(`<wb:topic name="T"><wb:log>more</wb:log></wb:topic>`), true},
		{"body", apply(`<wb:topic name="T"><wb:body>second</wb:body></wb:topic>`), true},
		{"state", apply(`<wb:topic name="T"><wb:state value="discussing"/></wb:topic>`), true},
		{"wait target", apply(`<wb:topic name="T"><wb:state value="waiting" on="ticket:261103-feat-open"/></wb:topic>`), true},
		{"item answer", apply(`<wb:answer id="1" value="a">1=a</wb:answer>`), true},
		{"recap", apply(`<wb:topic name="T" recap="Now settled"/>`), true},
		{"ticket link", apply(`<wb:topic name="T" tickets="261102-bug-two"/>`), false},
		{"answer marker", func(t *testing.T, b *BoardDB, at time.Time) {
			if err := b.RecordDashboardAnswer("inbox", at, nil, nil); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"hygiene receipt", func(t *testing.T, b *BoardDB, at time.Time) {
			if err := b.RecordHygieneReceipt("lead", at); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"snooze", func(t *testing.T, b *BoardDB, at time.Time) {
			hygieneSnooze(t, b, "T", hygieneBase.Format(time.RFC3339Nano))
		}, false},
		{"hourly notice", func(t *testing.T, b *BoardDB, at time.Time) {
			sent := 0
			if _, err := b.Notify("lead", at, hygieneAccept, func(string) error { sent++; return nil }, func() {}); err != nil || sent != 1 {
				t.Fatalf("hourly notice sent %d: %v", sent, err)
			}
		}, false},
		{"unblocked receipt", func(t *testing.T, b *BoardDB, at time.Time) {
			// An open question would keep T blocked.
			apply(`<wb:answer id="1" value="a">1=a</wb:answer>`)(t, b, hygieneBase)
			apply(`<wb:topic name="T"><wb:state value="waiting" on="ticket:261101-feat-one"/></wb:topic>`)(t, b, hygieneBase)
			var sent []string
			if _, err := b.Notify("lead", at, hygieneAccept, func(message string) error { sent = append(sent, message); return nil }, func() {}, hygieneClosed); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(b.State().Topics[0].Entries, func(e Entry) bool { return len(e.UnblockedReceipt) > 0 }) {
				t.Fatalf("no unblocked receipt was written, notices %q", sent)
			}
		}, false},
		{"stale receipt", func(t *testing.T, b *BoardDB, at time.Time) {
			// The nudge needs a crowded board; closing the others afterwards
			// leaves T the only candidate.
			others, closes := "", ""
			for _, name := range []string{"A", "B", "C", "D"} {
				others += hygieneTopic(name, "", StateWaiting, "")
				closes += `<wb:topic name="` + name + `"><wb:close result="done"/></wb:topic>`
			}
			apply(others)(t, b, hygieneBase)
			apply(`<wb:answer id="1" value="a">1=a</wb:answer>`)(t, b, hygieneBase)
			apply(`<wb:topic name="A"><wb:log>more</wb:log></wb:topic>`)(t, b, at)
			if b.State().StaleNudgeRevision == "" {
				t.Fatal("no stale receipt was written")
			}
			apply(closes)(t, b, at)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := hygieneBoard(t, hygieneState(t, setup), BoardDBOptions{})
			at := hygieneBase.Add(3 * time.Hour)
			tc.act(t, b, at)
			want := hygieneBase
			if tc.counts {
				want = at
			}
			b.mu.Lock()
			candidates, err := b.hygieneCandidatesLocked()
			b.mu.Unlock()
			if err != nil || len(candidates) != 1 || !candidates[0].activity.Equal(want) {
				t.Fatalf("activity %+v (%v), want %v", candidates, err, want)
			}
		})
	}
	// The answer that clears a hold is activity of its item, not of the user's
	// hold: only the hold itself stamps the topic.
	t.Run("automatic hold clear", func(t *testing.T) {
		b := hygieneBoard(t, hygieneState(t, setup), BoardDBOptions{Now: func() time.Time { return hygieneBase }})
		if held, err := b.SetHold(1, true); err != nil || len(held) != 1 {
			t.Fatalf("held %v: %v", held, err)
		}
		before := hygieneRow(b, "T")
		apply(`<wb:answer id="1" value="a">1=a</wb:answer>`)(t, b, hygieneBase.Add(3*time.Hour))
		if held := b.HeldIDs(); len(held) != 0 {
			t.Fatalf("the answer left holds %v", held)
		}
		if after := hygieneRow(b, "T"); before.UserAt == "" || after != before {
			t.Fatalf("clearing the hold changed the row: %+v, had %+v", after, before)
		}
	})
	t.Run("reopen", func(t *testing.T) {
		s := hygieneState(t, hygieneTopic("T", ` tickets="261101-feat-one"`, StateWaiting, "")+`<wb:topic name="T"><wb:close result="done"/></wb:topic>`)
		at := hygieneBase.Add(3 * time.Hour)
		s.reopenWithEvent("T", at)
		b := hygieneBoard(t, s, BoardDBOptions{})
		if plan := hygienePeek(t, b, "lead", hygieneBase.Add(7*time.Hour), nil); plan.Due() || !plan.Next.Equal(at.Add(hygieneInterval)) {
			t.Fatalf("reopen did not restart the idle time: %+v", plan)
		}
	})
}

func TestHygieneWindowPerReply(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	now := hygieneBase.Add(8 * time.Hour)
	end := now.Add(hygieneInterval)
	plan, sent := hygieneNotify(t, b, "lead", now)
	if sent != 1 || plan.Due() || !plan.Next.Equal(end) {
		t.Fatalf("sent %d, after %+v", sent, plan)
	}
	if plan := hygienePeek(t, b, "lead", end.Add(-time.Second), nil); plan.Due() || !plan.Next.Equal(end) {
		t.Fatalf("due inside the window: %+v", plan)
	}
	if plan := hygienePeek(t, b, "other", now, nil); !plan.Due() {
		t.Fatal("one reply's receipt suppressed another's notice")
	}
	// No board change is needed for the repeat.
	if _, sent := hygieneNotify(t, b, "lead", end); sent != 1 {
		t.Fatal("no repeat after the window")
	}
	// A receipt from a clock ahead of now must not silence the check.
	if err := b.RecordHygieneReceipt("lead", end.Add(100*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if plan := hygienePeek(t, b, "lead", end.Add(time.Hour), nil); !plan.Due() {
		t.Fatal("future receipt suppressed the notice")
	}
	if err := b.RecordHygieneReceipt(" ", now); err == nil {
		t.Fatal("empty reply ID accepted")
	}
}

// A late receipt never shortens the window a later delivery opened.
func TestHygieneSettleReceiptKeepsNewerWindow(t *testing.T) {
	t.Parallel()
	sent := hygieneBase.Add(hygieneInterval)
	for _, tc := range []struct {
		name  string
		newer time.Duration // of another delivery after sent, zero for none
		end   time.Time
	}{
		{"no other delivery", 0, sent.Add(hygieneInterval)},
		{"newer delivery", time.Hour, sent.Add(time.Hour + hygieneInterval)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
			if tc.newer > 0 {
				if err := b.RecordHygieneReceipt("lead", sent.Add(tc.newer)); err != nil {
					t.Fatal(err)
				}
			}
			now := sent.Add(2 * time.Hour)
			if err := b.SettleHygieneReceipt("lead", sent, now); err != nil {
				t.Fatal(err)
			}
			if plan := hygienePeek(t, b, "lead", now, hygieneClosed); plan.Due() || !plan.Next.Equal(tc.end) {
				t.Fatalf("due=%v next=%v, want %v", plan.Due(), plan.Next, tc.end)
			}
		})
	}
}

func TestHygieneReceiptPrunesElapsedReplies(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	for _, step := range []struct {
		reply string
		after time.Duration
	}{{"old", 0}, {"recent", 5 * time.Hour}, {"new", 6 * time.Hour}} {
		if err := b.RecordHygieneReceipt(step.reply, hygieneBase.Add(step.after)); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM hygiene_receipts WHERE reply_id IN ('recent','new')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("live receipts %d: %v", n, err)
	}
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM hygiene_receipts`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("elapsed receipt kept, %d rows: %v", n, err)
	}
}

func TestNotifyHygieneOrderAndFailures(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	now := hygieneBase.Add(8 * time.Hour)
	var calls []string
	enqueueErr := error(nil)
	allow := false
	notify := func(at time.Time) (HygienePlan, error) {
		calls = nil
		return b.NotifyHygiene("lead", at,
			func() bool { calls = append(calls, "eligible"); return allow },
			func(string) error { calls = append(calls, "enqueue"); return enqueueErr },
			func() { calls = append(calls, "wake") }, nil)
	}
	if plan, err := notify(hygieneBase); err != nil || plan.Due() || len(calls) != 0 {
		t.Fatalf("callbacks ran with nothing due: %v %+v %v", calls, plan, err)
	}
	if plan, err := notify(now); err != nil || !plan.Due() || !slices.Equal(calls, []string{"eligible"}) {
		t.Fatalf("refused: %v %+v %v", calls, plan, err)
	}
	allow, enqueueErr = true, errors.New("mailbox full")
	if plan, err := notify(now); !errors.Is(err, enqueueErr) || !plan.Due() || !slices.Equal(calls, []string{"eligible", "enqueue"}) {
		t.Fatalf("failed enqueue: %v %+v %v", calls, plan, err)
	}
	enqueueErr = nil
	if plan, err := notify(now); err != nil || plan.Due() || !slices.Equal(calls, []string{"eligible", "enqueue", "wake"}) {
		t.Fatalf("delivery: %v %+v %v", calls, plan, err)
	}
	if _, err := b.db.Exec(`DROP TABLE hygiene_receipts`); err != nil {
		t.Fatal(err)
	}
	if plan, err := notify(now.Add(hygieneInterval)); err == nil || !plan.Due() || len(calls) != 3 {
		t.Fatalf("a lost receipt was not reported: %v %+v %v", calls, plan, err)
	}
}

func TestHygieneTicketStems(t *testing.T) {
	b := hygieneBoard(t, hygieneState(t,
		hygieneTopic("A", ` tickets="261102-bug-two 261101-feat-one"`, "", "")+
			hygieneTopic("B", ` tickets="261101-feat-one"`, StateWaiting, "")+
			hygieneTopic("Pinned", ` tickets="261104-feat-pinned"`, "", "")+
			hygieneTopic("Closed", ` tickets="261105-feat-closed"`, "", `<wb:close result="done"/>`)), BoardDBOptions{})
	hygieneSnooze(t, b, "Pinned", hygienePinned)
	now := hygieneBase.Add(hygieneInterval)
	stems := func(at time.Time) []string {
		t.Helper()
		got, err := b.HygieneTicketStems("lead", at)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := stems(now); !slices.Equal(got, []string{"261101-feat-one", "261102-bug-two"}) {
		t.Fatalf("stems %v", got)
	}
	if got := stems(now.Add(-time.Second)); len(got) != 0 {
		t.Fatalf("stems before the idle age: %v", got)
	}
	if err := b.RecordHygieneReceipt("lead", now); err != nil {
		t.Fatal(err)
	}
	if got := stems(now.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("stems inside the window: %v", got)
	}
}

func TestHygieneNoticeOrderAndCap(t *testing.T) {
	s := &State{}
	var want []string
	for i := range hygieneMaxTopics + 3 {
		name := fmt.Sprintf("topic-%02d", i)
		// Later topics are older, so board order cannot pass for age order.
		stateApply(t, s, hygieneTopic(name, "", StateWaiting, ""), hygieneBase.Add(-time.Duration(i)*time.Hour))
		want = append([]string{name}, want...)
	}
	b := hygieneBoard(t, s, BoardDBOptions{})
	plan := hygienePeek(t, b, "lead", hygieneBase.Add(hygieneInterval), nil)
	if got := hygieneListed(plan); !slices.Equal(got, want[:hygieneMaxTopics]) {
		t.Fatalf("listed %v, want %v", got, want[:hygieneMaxTopics])
	}
	if !strings.Contains(plan.Message, "3 more") || !strings.Contains(plan.Message, "idle 18h") {
		t.Fatalf("notice lacks the rest count or the idle hours:\n%s", plan.Message)
	}
}

// hygieneFootprint is everything a hygiene write must leave alone.
func hygieneFootprint(t *testing.T, b *BoardDB) string {
	t.Helper()
	projection, revision, _ := b.DisplayProjection()
	b.mu.Lock()
	notice := b.noticeRevisionLocked()
	b.mu.Unlock()
	view := BuildProjectedView(projection, ViewInput{ReplyID: "fixture", LazyHistory: true, Location: time.UTC})
	out := fmt.Sprint(revision, " ", notice, " ", string(folderJSON(b.State())))
	for _, topic := range view.Topics {
		out += fmt.Sprint("|", topic.Name, " ", topic.UpdatedAt)
	}
	return out
}

func TestHygieneWritesLeaveBoardAlone(t *testing.T) {
	const ask = `<wb:add class="check"><wb:title>Verify</wb:title></wb:add>`
	now := hygieneBase.Add(2 * time.Hour)
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("First", "", StateWaiting, "")+hygieneTopic("Second", "", StateWaiting, ask)), BoardDBOptions{Now: func() time.Time { return now }})
	if _, err := b.Notify("lead", now, hygieneAccept, func(string) error { return nil }, func() {}); err != nil {
		t.Fatal(err)
	}
	before, hygiene := hygieneFootprint(t, b), b.HygieneRevision()
	if err := b.RecordHygieneReceipt("lead", now); err != nil {
		t.Fatal(err)
	}
	if b.HygieneRevision() != hygiene {
		t.Fatal("a receipt advanced HygieneRevision")
	}
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if row := hygieneRow(b, "Second"); row.UserAt == "" || b.HygieneRevision() == hygiene {
		t.Fatalf("hold left no activity: %+v", row)
	}
	if after := hygieneFootprint(t, b); after != before {
		t.Fatalf("hygiene writes changed the board:\n%s\n%s", before, after)
	}
	if _, due, err := b.PeekNotify("lead", now.Add(3*time.Hour)); err != nil || due {
		t.Fatalf("hygiene writes re-armed the hourly notice: %v %v", due, err)
	}
}

func TestHoldsStampChangedTopics(t *testing.T) {
	const ask = `<wb:add class="check"><wb:title>Verify</wb:title></wb:add>`
	commands := hygieneTopic("First", "", StateWaiting, ask) + hygieneTopic("Second", "", StateWaiting, ask) + hygieneTopic("Third", "", StateWaiting, ask)
	for _, tc := range []struct {
		name string
		act  func(*BoardDB) error
	}{
		{"SetHold", func(b *BoardDB) error { _, err := b.SetHold(2, true); return err }},
		{"SetHolds", func(b *BoardDB) error { _, _, err := b.SetHolds([]int{2, 99}, true); return err }},
		{"SetOpenHolds", func(b *BoardDB) error { _, _, err := b.SetOpenHolds([]string{"Second"}, nil); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := hygieneBase.Add(time.Hour)
			b := hygieneBoard(t, hygieneState(t, commands), BoardDBOptions{Now: func() time.Time { return clock }})
			check := func(want time.Time) {
				t.Helper()
				if got := hygieneRow(b, "Second").UserAt; got != want.Format(time.RFC3339Nano) {
					t.Fatalf("Second stamped %q, want %v", got, want)
				}
				if hygieneRow(b, "First").UserAt != "" || hygieneRow(b, "Third").UserAt != "" {
					t.Fatal("another topic was stamped")
				}
			}
			if err := tc.act(b); err != nil {
				t.Fatal(err)
			}
			check(clock)
			// Repeating the same hold is not activity.
			first, revision := clock, b.HygieneRevision()
			clock = clock.Add(time.Hour)
			if err := tc.act(b); err != nil {
				t.Fatal(err)
			}
			check(first)
			if b.HygieneRevision() != revision {
				t.Fatal("an unchanged hold advanced HygieneRevision")
			}
			// Clearing it is.
			if _, err := b.SetHold(2, false); err != nil {
				t.Fatal(err)
			}
			check(clock)
		})
	}
}

func TestDashboardAnswerStampsAnsweredTopics(t *testing.T) {
	const settled = `<wb:add class="technical"><wb:title>Note</wb:title></wb:add>`
	s := hygieneState(t, hygieneTopic("First", "", StateWaiting, "")+
		hygieneTopic("Second", "", StateWaiting, settled)+
		hygieneTopic("third", ` label="Third label"`, StateWaiting, "")+
		hygieneTopic("Fourth", "", StateWaiting, ""))
	s.LoadedAt = hygieneBase.Format(reaskLayout)
	fail := false
	b := hygieneBoard(t, s, BoardDBOptions{Fault: func(stage string) error {
		if fail && stage == "transaction-before-commit" {
			return errors.New("disk")
		}
		return nil
	}})
	answer := func(id string, at time.Time) error {
		return b.RecordDashboardAnswer(id, at, []string{"01", "77", "x"}, []string{"Third label", "Unknown"})
	}
	if err := answer("too-old", hygieneBase.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := answer("one", hygieneBase.Add(time.Hour)); err == nil {
		t.Fatal("commit fault not reported")
	}
	fail = false
	if len(b.topicHygiene) != 0 {
		t.Fatalf("stamped without a commit: %v", b.topicHygiene)
	}
	at := hygieneBase.Add(4 * time.Hour)
	if err := answer("one", at); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for topic, want := range map[string]string{"First": "", "Second": at.Format(time.RFC3339Nano), "third": at.Format(time.RFC3339Nano), "Fourth": ""} {
			if got := hygieneRow(b, topic).UserAt; got != want {
				t.Fatalf("%s stamped %q, want %q", topic, got, want)
			}
		}
	}
	check()
	revision := b.HygieneRevision()
	if err := answer("one", at.Add(time.Hour)); err != nil { // replay
		t.Fatal(err)
	}
	if err := answer("two", at.Add(-time.Hour)); err != nil { // late, older
		t.Fatal(err)
	}
	check()
	if b.HygieneRevision() != revision {
		t.Fatal("a replayed or older answer advanced HygieneRevision")
	}
	// The marker sits in the board's first topic, which stays idle.
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if got := hygieneListed(hygienePeek(t, b, "lead", hygieneBase.Add(7*time.Hour), nil)); !slices.Equal(got, []string{"First", "Fourth"}) {
		t.Fatalf("listed %v", got)
	}
}

func TestHygieneRowsFollowBoardLoad(t *testing.T) {
	clock := archiveLoadNow
	archiveLoadNow = func() time.Time { return hygieneBase.Add(time.Hour) }
	t.Cleanup(func() { archiveLoadNow = clock })
	b := hygieneBoard(t, hygieneState(t, hygieneTopic("T", "", StateWaiting, "")), BoardDBOptions{})
	dir := b.dir
	now := hygieneBase.Add(8 * time.Hour)
	hygieneSnooze(t, b, "T", hygienePinned)
	if err := b.RecordHygieneReceipt("lead", now); err != nil {
		t.Fatal(err)
	}
	oldLoad := b.State().LoadedAt

	// Both survive a plain reopen.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if hygieneRow(b, "T").Snooze != hygienePinned || len(b.hygieneReceipts) != 1 {
		t.Fatal("hygiene rows lost on reopen")
	}

	data, err := b.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(zipPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.LoadArchive(zipPath, now); err != nil {
		t.Fatal(err)
	}
	if plan := hygienePeek(t, b, "lead", now, nil); !plan.Due() {
		t.Fatal("rows of the replaced board still apply")
	}
	count := func() (n int) {
		t.Helper()
		if err := b.db.QueryRow(`SELECT (SELECT COUNT(*) FROM hygiene_receipts)+(SELECT COUNT(*) FROM topic_hygiene)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count() != 0 {
		t.Fatal("archive load kept hygiene rows")
	}

	// An older binary's load leaves both tables as they were; a row for a
	// missing topic dir is dropped too.
	newLoad := b.State().LoadedAt
	if newLoad == oldLoad {
		t.Fatal("archive load kept the load token")
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO topic_hygiene(topic_dir,loaded_at,snooze,user_at) VALUES(?,?,?,'')`, []any{b.topicDirs["T"], oldLoad, hygienePinned}},
		{`INSERT INTO topic_hygiene(topic_dir,loaded_at,snooze,user_at) VALUES('t999',?,?,'')`, []any{newLoad, hygienePinned}},
		{`INSERT INTO hygiene_receipts(reply_id,sent_at,loaded_at) VALUES('lead',?,?)`, []any{now.Format(time.RFC3339Nano), oldLoad}},
	} {
		if _, err := b.db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if plan := hygienePeek(t, b, "lead", now, nil); !plan.Due() {
		t.Fatal("stale rows applied after reopen")
	}
	if count() != 0 {
		t.Fatal("stale rows survived reopen")
	}
}

func TestHygieneColdOpenReadsNoHistory(t *testing.T) {
	dir := createDisplayDB(t, *hygieneState(t, hygieneTopic("Talk", "", StateDiscussing, "")+hygieneTopic("Look", "", StateResearching, "")))
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	now := hygieneBase.Add(7 * time.Hour)
	if got := hygieneListed(hygienePeek(t, b, "lead", now, nil)); !slices.Equal(got, []string{"Look", "Talk"}) {
		t.Fatalf("listed %v", got)
	}
	if _, err := b.HygieneTicketStems("lead", now); err != nil {
		t.Fatal(err)
	}
	if _, sent := hygieneNotify(t, b, "lead", now); sent != 1 {
		t.Fatal("notice not sent")
	}
	if o.count("entries-full-load") != 0 || o.count("display-summary-rebuild") != 0 || o.readRows() != 0 {
		t.Fatalf("cold evaluation loaded history: %v %v", o.stages, o.rows)
	}
}

func TestHygieneRebuildsFormatEightSummary(t *testing.T) {
	dir := createDisplayDB(t, *hygieneState(t, hygieneTopic("T", "", StateWaiting, "")))
	raw, err := openBoardDBHandle(dir, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE display_summary SET payload=CAST(json_remove(CAST(payload AS TEXT),'$.Facts.ActivityAt') AS BLOB) WHERE topic_dir IN (SELECT topic_dir FROM topics)`,
		`UPDATE display_summary SET payload=json_set(CAST(payload AS TEXT),'$.Format',8) WHERE topic_dir='$stamp'`,
	} {
		if _, err := raw.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	if o.count("display-summary-rebuild") != 1 {
		t.Fatal("format 8 summary was not rebuilt")
	}
	if plan := hygienePeek(t, b, "lead", hygieneBase.Add(hygieneInterval), nil); !plan.Due() {
		t.Fatal("rebuilt summary has no activity time")
	}
}

func TestHygieneRebuildsFormatNineSummary(t *testing.T) {
	s := latestMessageHistoryFixture(true)
	dir := createDisplayDB(t, s)
	raw, err := openBoardDBHandle(dir, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	for _, q := range []string{
		`UPDATE display_summary SET payload=CAST(json_remove(CAST(payload AS TEXT),'$.Facts.Stream.LatestMessageEntry','$.Facts.OrderSeq','$.Facts.OrderAt') AS BLOB) WHERE topic_dir IN (SELECT topic_dir FROM topics)`,
		`UPDATE display_summary SET payload=json_set(CAST(payload AS TEXT),'$.Format',9) WHERE topic_dir='$stamp'`,
	} {
		if _, err := raw.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var oldStamp boardDisplayStamp
	var payload []byte
	if err := raw.db.QueryRow(`SELECT payload FROM display_summary WHERE topic_dir='$stamp'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &oldStamp); err != nil {
		t.Fatal(err)
	}
	var missing int
	if err := raw.db.QueryRow(`SELECT count(*) FROM display_summary WHERE topic_dir IN (SELECT topic_dir FROM topics) AND json_type(CAST(payload AS TEXT),'$.Facts.Stream.LatestMessageEntry') IS NULL`).Scan(&missing); err != nil {
		t.Fatal(err)
	}
	var missingOrder int
	if err := raw.db.QueryRow(`SELECT count(*) FROM display_summary WHERE topic_dir IN (SELECT topic_dir FROM topics) AND json_type(CAST(payload AS TEXT),'$.Facts.OrderSeq') IS NULL AND json_type(CAST(payload AS TEXT),'$.Facts.OrderAt') IS NULL`).Scan(&missingOrder); err != nil {
		t.Fatal(err)
	}
	if oldStamp.Format != 9 || missing != 1 || missingOrder != 1 {
		t.Fatalf("fixture stamp=%+v, summaries without latest-message field=%d, summaries without order fields=%d", oldStamp, missing, missingOrder)
	}
	// Compare immutable authored bytes as well as the generation: rebuilding
	// derived facts must work before any board write repairs the old cache.
	var beforeEntries string
	if err := raw.db.QueryRow(`SELECT group_concat(CAST(entry_json AS TEXT),'') FROM (SELECT entry_json FROM entries ORDER BY entry_seq)`).Scan(&beforeEntries); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	var observer displayObserver
	b := openTestBoardDB(t, dir, nil, observer.options())
	if got := observer.count("display-summary-rebuild"); got != 1 {
		t.Fatalf("format 9 summary rebuilt %d times, want one", got)
	}
	p, generation, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if generation != uint64(oldStamp.Generation) {
		t.Fatalf("cache rebuild changed generation: %d -> %d", oldStamp.Generation, generation)
	}
	assertLatestMessageProjection(t, p, true, collectTopicFactsTail(&s, DisplayTail)["latest"].Timeline)
	var stamp boardDisplayStamp
	if err := b.db.QueryRow(`SELECT payload FROM display_summary WHERE topic_dir='$stamp'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &stamp); err != nil {
		t.Fatal(err)
	}
	if stamp.Format != summaryFormat || stamp.Generation != oldStamp.Generation {
		t.Fatalf("rebuilt stamp = %+v, want format %d at generation %d", stamp, summaryFormat, oldStamp.Generation)
	}
	if err := b.db.QueryRow(`SELECT payload FROM display_summary WHERE topic_dir IN (SELECT topic_dir FROM topics)`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var persisted topicDisplaySummary
	if err := json.Unmarshal(payload, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.Facts.Stream.LatestMessageEntry != "e2" {
		t.Fatalf("rebuilt persistent target = %q, want e2", persisted.Facts.Stream.LatestMessageEntry)
	}
	var afterEntries string
	if err := b.db.QueryRow(`SELECT group_concat(CAST(entry_json AS TEXT),'') FROM (SELECT entry_json FROM entries ORDER BY entry_seq)`).Scan(&afterEntries); err != nil {
		t.Fatal(err)
	}
	if afterEntries != beforeEntries {
		t.Fatal("derived cache rebuild changed immutable entry history")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var reopenedObserver displayObserver
	reopened := openTestBoardDB(t, dir, nil, reopenedObserver.options())
	again, _, _, err := reopened.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertLatestMessageProjection(t, again, true, collectTopicFactsTail(&s, DisplayTail)["latest"].Timeline)
	if reopenedObserver.count("display-summary-rebuild") != 0 || reopenedObserver.count("entries-full-load") != 0 || reopened.full {
		t.Fatal("rebuilt format 10 cache was not reusable on the next cold open")
	}
}
