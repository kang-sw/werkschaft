package mcp

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A lead editing the board while a topic stays overdue changes the board
// revision on every edit. Before the cooldown, each edit-and-check re-sent the
// whole overdue nudge within seconds; now the same overdue run and ETA nudge
// again only once the cooldown has passed, while a newly overdue topic is
// delivered at once, as one coalesced message.
func TestWhiteboardNudgeOverdueCooldownAcrossBoardEdits(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	first := nudgeNow.Add(2 * time.Hour)
	f.n.process(f.target, first)
	if len(f.queue(t)) != 1 {
		t.Fatalf("first overdue nudge: %d queued", len(f.queue(t)))
	}
	edit := func(i int, at time.Time) {
		f.board(t, fmt.Sprintf(`<wb:topic name="Side"><wb:log>edit %d</wb:log></wb:topic>`, i), at)
	}
	// Repeated edits and checks inside the cooldown send nothing, and the
	// next check is scheduled at the cooldown's end, not spun.
	var next time.Time
	for i := 1; i <= 6; i++ {
		at := first.Add(time.Duration(i) * 2 * time.Second)
		edit(i, at)
		next = f.n.process(f.target, at.Add(time.Second))
		if got := len(f.queue(t)); got != 1 {
			t.Fatalf("edit %d inside the cooldown re-sent the nudge: %d queued", i, got)
		}
	}
	if want := first.Add(10 * time.Minute); !next.Equal(want) {
		t.Fatalf("next check = %s, want the cooldown end %s", next, want)
	}
	// A topic newly overdue is news: one message, listing both topics.
	at := first.Add(2 * time.Minute)
	f.board(t, `<wb:topic name="Late"><wb:log>late</wb:log><wb:state value="implementing" owner="late-owner" eta_minutes="1"/></wb:topic>`, first.Add(20*time.Second))
	f.n.process(f.target, at)
	q := f.queue(t)
	if len(q) != 2 {
		t.Fatalf("new overdue topic: %d queued, want 2", len(q))
	}
	if body := q[1].Content; strings.Count(body, "Whiteboard lead nudge") != 1 || !strings.Contains(body, "Late; owner late-owner") || !strings.Contains(body, "Work; owner executor") {
		t.Fatalf("new overdue nudge is not one coalesced message: %q", body)
	}
	f.n.process(f.target, at.Add(time.Second))
	if len(f.queue(t)) != 2 {
		t.Fatal("recheck re-sent the nudge")
	}
	// After the cooldown from the last receipt, the changed board nudges once.
	edit(7, at.Add(time.Minute))
	f.n.process(f.target, at.Add(9*time.Minute))
	if len(f.queue(t)) != 2 {
		t.Fatal("nudged before the cooldown ended")
	}
	f.n.process(f.target, at.Add(10*time.Minute))
	if len(f.queue(t)) != 3 {
		t.Fatalf("expired cooldown: %d queued, want 3", len(f.queue(t)))
	}
	f.n.process(f.target, at.Add(10*time.Minute+time.Second))
	if len(f.queue(t)) != 3 {
		t.Fatal("re-sent after the cooldown for an unchanged board")
	}
}
