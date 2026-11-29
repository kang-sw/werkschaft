package wswhiteboard

import (
	"strings"
	"testing"
	"time"
)

// overdueFixture is topic A implementing with a 10-minute ETA, nudged at its
// deadline (stateNow+10m) and stamped, so every case starts inside a cooldown.
func overdueFixture(t *testing.T) (*State, map[string]string, time.Time) {
	t.Helper()
	s := &State{}
	noticeTopic(t, s, "A", StateImplementing, 10, stateNow)
	dirs := map[string]string{"A": "t1"}
	at := stateNow.Add(10 * time.Minute)
	p := s.planNotice("lead", dirs, at)
	noticeReasons(t, p, "overdue")
	noticeStamp(t, s, p, at)
	return s, dirs, at
}

// A board edit while the same overdue run and ETA stay uncleared must not
// re-nudge until the cooldown since the last receipt has passed, however many
// edits and checks land inside it.
func TestBoardNoticeOverdueCooldownHoldsRepeatedEdits(t *testing.T) {
	s, dirs, sent := overdueFixture(t)
	// Unchanged board: nothing, and only the hourly clock is scheduled.
	if p := s.planNotice("lead", dirs, sent.Add(time.Second)); p.message != "" || !p.next.Equal(stateNow.Add(time.Hour)) {
		t.Fatalf("unchanged board: %+v", p)
	}
	// A burst of edits within seconds: each changes the revision, none nudges.
	for i := 1; i <= 5; i++ {
		at := sent.Add(time.Duration(i) * 2 * time.Second)
		noticeTopic(t, s, "Note", StateDiscussing, 0, at)
		p := s.planNotice("lead", dirs, at)
		noticeReasons(t, p)
		if want := sent.Add(overdueRenudgeCooldown); !p.next.Equal(want) {
			t.Fatalf("edit %d: next = %s, want the cooldown end %s", i, p.next, want)
		}
	}
	end := sent.Add(overdueRenudgeCooldown)
	noticeReasons(t, s.planNotice("lead", dirs, end.Add(-time.Nanosecond)))
	// The cooldown over, the changed board nudges once, with the full list.
	p := s.planNotice("lead", dirs, end)
	noticeReasons(t, p, "overdue")
	if len(p.receipt.Covered) != 1 || !strings.Contains(p.message, "- A; owner A executor;") {
		t.Fatalf("expired cooldown: %+v", p)
	}
	noticeStamp(t, s, p, end)
	// Stamped for this revision: quiet again, and a new edit restarts the hold.
	noticeReasons(t, s.planNotice("lead", dirs, end.Add(time.Minute)))
	noticeTopic(t, s, "Note", StateDiscussing, 0, end.Add(time.Minute))
	p = s.planNotice("lead", dirs, end.Add(time.Minute))
	noticeReasons(t, p)
	if want := end.Add(overdueRenudgeCooldown); !p.next.Equal(want) {
		t.Fatalf("second cooldown: next = %s, want %s", p.next, want)
	}
}

// A topic that newly goes overdue, and a topic whose ETA is extended and then
// crossed again, are news: neither waits out another topic's cooldown, and the
// nudge that carries them is one message listing every overdue topic.
func TestBoardNoticeNewOverdueAndRenewedETABypassCooldown(t *testing.T) {
	s, dirs, sent := overdueFixture(t)
	noticeTopic(t, s, "B", StateImplementing, 3, sent.Add(-time.Minute)) // due at sent+2m
	dirs["B"] = "t2"
	at := sent.Add(2 * time.Minute)
	p := s.planNotice("lead", dirs, at)
	noticeReasons(t, p, "overdue")
	if len(p.receipt.Covered) != 2 || strings.Count(p.message, "Whiteboard lead nudge") != 1 ||
		!strings.Contains(p.message, "- A;") || !strings.Contains(p.message, "- B;") {
		t.Fatalf("new overdue topic was held or not coalesced: %+v", p)
	}
	noticeStamp(t, s, p, at)
	noticeReasons(t, s.planNotice("lead", dirs, at.Add(time.Second)))
	// A's ETA is extended to 14 minutes (the edit also changes the revision,
	// which B's cooldown holds) and crossed again within A's own cooldown.
	stateApply(t, s, `<wb:topic name="A"><wb:eta minutes="14" reason="more work"/></wb:topic>`, sent.Add(3*time.Minute))
	noticeReasons(t, s.planNotice("lead", dirs, sent.Add(3*time.Minute+30*time.Second)))
	p = s.planNotice("lead", dirs, stateNow.Add(14*time.Minute))
	noticeReasons(t, p, "overdue")
	if !strings.Contains(p.message, "extension to 14 minutes: more work") {
		t.Fatalf("renewed ETA: %s", p.message)
	}
}

// A receipt stamped in the future (clock skew) cannot defer the nudge by more
// than one cooldown from now.
func TestBoardNoticeOverdueCooldownBoundsFutureReceipt(t *testing.T) {
	s := &State{}
	noticeTopic(t, s, "A", StateImplementing, 10, stateNow)
	dirs := map[string]string{"A": "t1"}
	future := stateNow.Add(5 * time.Hour)
	p := s.planNotice("lead", dirs, future)
	noticeReasons(t, p, "overdue", "hourly")
	noticeStamp(t, s, p, future)
	now := stateNow.Add(time.Hour)
	noticeTopic(t, s, "Note", StateDiscussing, 0, now)
	p = s.planNotice("lead", dirs, now)
	noticeReasons(t, p)
	if want := now.Add(overdueRenudgeCooldown); p.next.After(want) {
		t.Fatalf("future receipt deferred past %s: next = %s", want, p.next)
	}
}
