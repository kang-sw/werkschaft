package wscron

import (
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestOwnerSummaryTotal(t *testing.T) {
	if got := (OwnerSummary{}).Total(); got != 0 {
		t.Fatalf("zero Total() = %d, want 0", got)
	}
	if got := (OwnerSummary{Recurring: 2, Once: 3}).Total(); got != 5 {
		t.Fatalf("Total() = %d, want 5", got)
	}
}

func TestSummariesLifecycle(t *testing.T) {
	var nilSched *Scheduler
	if got := nilSched.Summaries(); got == nil || len(got) != 0 {
		t.Fatalf("nil Summaries() = %#v, want empty map", got)
	}

	e := newEnv(t, "2026-03-10T00:00:30Z", "lead", "other")
	assertSummaries := func(what string, want map[string]OwnerSummary) {
		t.Helper()
		// Hold the store lock so the background writer cannot add ops mid-probe
		// (the scheduler never nests s.mu and store.mu, so this cannot deadlock).
		e.s.store.mu.Lock()
		opsBefore := e.s.store.ops.Load()
		got := e.s.Summaries()
		opsAfter := e.s.store.ops.Load()
		e.s.store.mu.Unlock()
		if opsAfter != opsBefore {
			t.Fatalf("%s: Summaries touched store (%d -> %d ops)", what, opsBefore, opsAfter)
		}
		if got == nil {
			t.Fatalf("%s: Summaries() returned nil, want non-nil map", what)
		}
		if !maps.Equal(got, want) {
			t.Fatalf("%s: Summaries() = %+v, want %+v", what, got, want)
		}
		for owner, sum := range got {
			if sum.Total() == 0 {
				t.Fatalf("%s: zero-count owner %q present in Summaries()", what, owner)
			}
		}
		// Returned map is caller-owned; mutating it must not affect scheduler state.
		got["mutated"] = OwnerSummary{Recurring: 99, Once: 99}
		if _, leaked := e.s.Summaries()["mutated"]; leaked {
			t.Fatalf("%s: Summaries() shared internal map", what)
		}
	}

	assertSummaries("empty", map[string]OwnerSummary{})

	// Recurring add -> counted; other owner absent.
	recID := e.add("lead", "tick", "* * * * *", "")
	assertSummaries("after recurring add", map[string]OwnerSummary{
		"lead": {Recurring: 1, Once: 0},
	})

	// Recurring fire keeps it counted.
	e.clock.Advance(30 * time.Second) // 00:01
	assertSummaries("after recurring fire", map[string]OwnerSummary{
		"lead": {Recurring: 1, Once: 0},
	})

	// Inbox entry removal clears pending on recurring schedule, keeping it counted.
	recs, err := wsinbox.Held(e.sess.inbox("lead"))
	if err != nil || len(recs) != 1 {
		t.Fatalf("held = %+v, err = %v", recs, err)
	}
	if _, err := wsinbox.Cancel(e.sess.inbox("lead"), recs[0].Name); err != nil {
		t.Fatal(err)
	}
	assertSummaries("after recurring inbox entry removal", map[string]OwnerSummary{
		"lead": {Recurring: 1, Once: 0},
	})

	// One-shot AddAt + another owner's recurring add.
	e.addAt("lead", "wake", "2026-03-10T00:05:00Z")
	e.add("other", "hourly", "@hourly", "")
	assertSummaries("with recurring and one-shot across two owners", map[string]OwnerSummary{
		"lead":  {Recurring: 1, Once: 1},
		"other": {Recurring: 1, Once: 0},
	})

	// Advance past 00:05: the one-shot settles and is removed; recurring stays.
	e.clock.Advance(4 * time.Minute)
	assertSummaries("after one-shot settled", map[string]OwnerSummary{
		"lead":  {Recurring: 1, Once: 0},
		"other": {Recurring: 1, Once: 0},
	})

	// Draining the delivered one-shot's inbox entry keeps it absent and recurring intact.
	if _, err := wsinbox.Drain(e.sess.inbox("lead")); err != nil {
		t.Fatal(err)
	}
	assertSummaries("after draining delivered one-shot inbox entry", map[string]OwnerSummary{
		"lead":  {Recurring: 1, Once: 0},
		"other": {Recurring: 1, Once: 0},
	})

	// Delete removes the schedule and drops the owner when none remain.
	if err := e.s.Delete("lead", recID); err != nil {
		t.Fatal(err)
	}
	assertSummaries("after deleting lead's last schedule", map[string]OwnerSummary{
		"other": {Recurring: 1, Once: 0},
	})

	// ConversationGone removes all of an owner's schedules.
	e.addAt("other", "later", "2026-03-10T02:00:00Z")
	assertSummaries("other has recurring and one-shot", map[string]OwnerSummary{
		"other": {Recurring: 1, Once: 1},
	})
	e.s.ConversationGone("other")
	assertSummaries("after ConversationGone", map[string]OwnerSummary{})

	// Reconcile removes owners the runner no longer knows, keeping known ones.
	e.add("lead", "keep", "@daily", "")
	e.add("other", "drop", "@daily", "")
	e.sess.forget("other")
	e.s.Reconcile()
	assertSummaries("after Reconcile", map[string]OwnerSummary{
		"lead": {Recurring: 1, Once: 0},
	})
}

func TestSummariesOneShotInflightRetryAndDrop(t *testing.T) {
	t.Run("inflight delivery stays counted until settled", func(t *testing.T) {
		e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
		e.addAt("lead", "wake", "2026-03-10T00:01:00Z")
		_, release, fired := blockedFire(t, e, 30*time.Second)
		if got := e.s.Summaries(); !maps.Equal(got, map[string]OwnerSummary{"lead": {Once: 1}}) {
			release()
			<-fired
			t.Fatalf("during inflight one-shot delivery: Summaries() = %+v, want Once=1", got)
		}
		release()
		<-fired
		if got := e.s.Summaries(); len(got) != 0 {
			t.Fatalf("after settled one-shot delivery: Summaries() = %+v, want empty", got)
		}
	})

	t.Run("retry keeps it counted until max attempts drop", func(t *testing.T) {
		e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
		e.addAt("lead", "wake", "2026-03-10T00:01:00Z")
		e.sess.mu.Lock()
		e.sess.fail = errors.New("inbox busy")
		e.sess.mu.Unlock()

		e.clock.Advance(30 * time.Second) // attempt 1 fails -> armed for retry
		if got := e.s.Summaries(); !maps.Equal(got, map[string]OwnerSummary{"lead": {Once: 1}}) {
			t.Fatalf("after 1st failed attempt: Summaries() = %+v, want Once=1", got)
		}
		e.clock.Advance(time.Minute) // attempt 2 fails -> armed for retry
		if got := e.s.Summaries(); !maps.Equal(got, map[string]OwnerSummary{"lead": {Once: 1}}) {
			t.Fatalf("after 2nd failed attempt: Summaries() = %+v, want Once=1", got)
		}
		e.clock.Advance(time.Minute) // attempt 3 fails -> deleted
		if got := e.s.Summaries(); len(got) != 0 {
			t.Fatalf("after 3rd failed attempt (dropped): Summaries() = %+v, want empty", got)
		}
	})

	t.Run("retry succeeds on second attempt and removes owner", func(t *testing.T) {
		e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
		e.addAt("lead", "wake", "2026-03-10T00:01:00Z")
		e.sess.mu.Lock()
		e.sess.fail = errors.New("inbox busy")
		e.sess.mu.Unlock()

		e.clock.Advance(30 * time.Second)
		if got := e.s.Summaries(); !maps.Equal(got, map[string]OwnerSummary{"lead": {Once: 1}}) {
			t.Fatalf("waiting to retry: Summaries() = %+v, want Once=1", got)
		}
		e.sess.mu.Lock()
		e.sess.fail = nil
		e.sess.mu.Unlock()
		e.clock.Advance(time.Minute)
		if got := e.s.Summaries(); len(got) != 0 {
			t.Fatalf("after retry succeeded: Summaries() = %+v, want empty", got)
		}
	})

	t.Run("suppressed closed target drops one-shot", func(t *testing.T) {
		e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
		e.addAt("lead", "wake", "2026-03-10T00:01:00Z")
		e.sess.mu.Lock()
		e.sess.shut["lead"] = true
		e.sess.mu.Unlock()

		e.clock.Advance(30 * time.Second)
		if got := e.s.Summaries(); len(got) != 0 {
			t.Fatalf("after suppressed fire: Summaries() = %+v, want empty", got)
		}
	})
}

func TestSummariesRestartAndConcurrentAccess(t *testing.T) {
	e := newEnv(t, "2026-03-10T00:00:30Z", "lead", "other")
	e.add("lead", "daily", "@daily", "")
	e.addAt("lead", "wake", "2026-03-10T03:00:00Z")
	// A one-shot still held in its inbox at start was already delivered and is reaped on load.
	if err := e.s.store.Put(Row{ID: "cron-0c0c0c", Owner: "other", Name: "stale", TZ: "UTC", Prompt: "p", CreatedAt: 1, RunAt: mustTime(t, "2026-03-10T00:00:00Z").Unix()}); err != nil {
		t.Fatal(err)
	}
	mark := wsinbox.Cron{ID: "cron-0c0c0c", Name: "stale", At: "2026-03-10T00:00:00Z"}
	if _, _, err := wsinbox.Send(e.sess.inbox("other"), wsinbox.Entry{Parts: []string{"p"}, Cron: &mark}, time.Now()); err != nil {
		t.Fatal(err)
	}

	e.restart()
	if gen := e.s.SummaryGen(); gen == 0 {
		t.Fatal("SummaryGen() = 0 after start-up load, want > 0")
	}
	if got := e.s.Summaries(); !maps.Equal(got, map[string]OwnerSummary{"lead": {Recurring: 1, Once: 1}}) {
		t.Fatalf("after restart: Summaries() = %+v, want lead={1,1} only", got)
	}

	// Concurrent reads/mutations under -race.
	var wg sync.WaitGroup
	for _, owner := range []string{"lead", "other"} {
		wg.Add(1)
		go func(owner string) {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				if _, _, err := e.s.Add(owner, "r", "* * * * *", "p", ""); err != nil {
					t.Errorf("add %s: %v", owner, err)
					return
				}
				_ = e.s.Summaries()
				if err := e.s.Delete(owner, "r"); err != nil {
					t.Errorf("delete %s: %v", owner, err)
					return
				}
			}
		}(owner)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 12; i++ {
			_ = e.s.Summaries()
		}
	}()
	wg.Wait()
}

func TestSummaryGenTracksStructuralChangesOnly(t *testing.T) {
	var nilSched *Scheduler
	if got := nilSched.SummaryGen(); got != 0 {
		t.Fatalf("nil SummaryGen() = %d, want 0", got)
	}

	e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
	gen := e.s.SummaryGen()
	moved := func(what string) {
		t.Helper()
		// Hold the store lock so the background writer cannot add ops mid-probe.
		e.s.store.mu.Lock()
		opsBefore := e.s.store.ops.Load()
		next := e.s.SummaryGen()
		opsAfter := e.s.store.ops.Load()
		e.s.store.mu.Unlock()
		if opsAfter != opsBefore {
			t.Fatalf("%s: SummaryGen touched store (%d -> %d ops)", what, opsBefore, opsAfter)
		}
		if next <= gen {
			t.Fatalf("%s: SummaryGen = %d, want > %d", what, next, gen)
		}
		gen = next
	}
	same := func(what string) {
		t.Helper()
		if next := e.s.SummaryGen(); next != gen {
			t.Fatalf("%s: SummaryGen = %d, want unchanged %d", what, next, gen)
		}
	}

	recID := e.add("lead", "tick", "* * * * *", "")
	moved("recurring add")

	e.clock.Advance(30 * time.Second) // 00:01 recurring fire
	same("recurring fire")
	if drained, err := wsinbox.Drain(e.sess.inbox("lead")); err != nil || len(drained) != 1 {
		t.Fatalf("drain = %d entries, err = %v; want the one fired entry", len(drained), err)
	}
	same("recurring inbox drain")

	// One-shot retry keeps the schedule; its settle removes it.
	e.addAt("lead", "wake", "2026-03-10T00:02:00Z")
	moved("one-shot add")
	e.sess.mu.Lock()
	e.sess.fail = errors.New("inbox busy")
	e.sess.mu.Unlock()
	e.clock.Advance(time.Minute) // 00:02 one-shot attempt fails -> retry
	same("one-shot retry")
	e.sess.mu.Lock()
	e.sess.fail = nil
	e.sess.mu.Unlock()
	e.clock.Advance(time.Minute) // 00:03 retry delivers -> settled and removed
	moved("one-shot settle")

	// A -> B -> A: counts return to their earlier value, the generation does not.
	before := e.s.Summaries()
	id := e.add("lead", "brief", "@daily", "")
	if err := e.s.Delete("lead", id); err != nil {
		t.Fatal(err)
	}
	if after := e.s.Summaries(); !maps.Equal(after, before) {
		t.Fatalf("A->B->A counts = %+v, want %+v", after, before)
	}
	moved("add then delete (A->B->A)")

	if err := e.s.Delete("lead", recID); err != nil {
		t.Fatal(err)
	}
	moved("delete")
	e.add("lead", "again", "@daily", "")
	moved("re-add")
	e.s.ConversationGone("lead")
	moved("ConversationGone")
}
