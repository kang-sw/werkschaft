package wscron

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// changeLog records SetOnChange calls. Each call re-enters the scheduler
// through both of its locks (ListDashboard takes mu, Reconcile takes opMu and
// mu): a call made while either lock is held deadlocks the test instead of
// passing.
type changeLog struct {
	mu     sync.Mutex
	owners []string
}

func (c *changeLog) watch(s *Scheduler) {
	s.SetOnChange(func(owner string) {
		_ = s.ListDashboard(owner)
		s.Reconcile()
		c.mu.Lock()
		c.owners = append(c.owners, owner)
		c.mu.Unlock()
	})
}

// take returns the owners recorded since the last take.
func (c *changeLog) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.owners
	c.owners = nil
	return out
}

func (c *changeLog) expect(t *testing.T, what string, want ...string) {
	t.Helper()
	if got := c.take(); !slices.Equal(got, want) {
		t.Fatalf("%s: changes = %q, want %q", what, got, want)
	}
}

func TestOnChangeReportsEveryListedChange(t *testing.T) {
	e := newEnv(t, "2026-03-10T00:00:30Z", "lead", "other")
	var log changeLog
	log.watch(e.s)

	id := e.add("lead", "tick", "* * * * *", "")
	log.expect(t, "add", "lead")
	if _, _, err := e.s.Add("lead", "tick", "* * * * *", "p", ""); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("duplicate add = %v", err)
	}
	log.expect(t, "a refused add")
	onceID, _, err := e.s.AddAt("lead", "wake", "p", mustTime(t, "2026-03-10T00:03:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	log.expect(t, "add at", "lead")

	e.clock.Advance(30 * time.Second) // 00:01: tick delivers
	log.expect(t, "a fire", "lead")
	recs, _ := wsinbox.Held(e.sess.inbox("lead"))
	if len(recs) != 1 {
		t.Fatalf("held = %+v", recs)
	}
	if _, err := wsinbox.Cancel(e.sess.inbox("lead"), recs[0].Name); err != nil {
		t.Fatal(err)
	}
	log.expect(t, "a held entry leaving its inbox", "lead")

	e.clock.Advance(2 * time.Minute) // 00:02 tick, 00:03 tick and the one-shot
	log.expect(t, "two fires", "lead", "lead")
	if got := e.s.ListDashboard("lead"); len(got) != 1 || got[0].ID != id {
		t.Fatalf("the delivered one-shot is still listed: %+v (%s)", got, onceID)
	}

	if err := e.s.Delete("lead", "cron-ffff"); !errors.Is(err, ErrUnknownSchedule) {
		t.Fatalf("unknown delete = %v", err)
	}
	log.expect(t, "a refused delete")
	if err := e.s.Delete("lead", id); err != nil {
		t.Fatal(err)
	}
	log.expect(t, "delete", "lead")

	e.add("other", "a", "@hourly", "")
	log.expect(t, "another owner's add", "other")
	e.s.ConversationGone("lead") // holds nothing now
	log.expect(t, "an empty owner's end")
	e.s.ConversationGone("other")
	log.expect(t, "an owner's end", "other")

	e.add("other", "b", "@hourly", "")
	log.take()
	e.sess.forget("other")
	e.s.Reconcile()
	log.expect(t, "reconcile", "other")
}

func TestSetOnChangeNilUnregisters(t *testing.T) {
	e := newEnv(t, "2026-03-10T00:00:30Z", "lead")
	var calls atomic.Int64
	e.s.SetOnChange(func(string) { calls.Add(1) })
	e.add("lead", "a", "@hourly", "")
	e.s.SetOnChange(nil)
	e.add("lead", "b", "@hourly", "")
	if n := calls.Load(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
}

func TestListDashboardOrderAndFields(t *testing.T) {
	e := newEnv(t, "2026-03-10T00:00:30Z", "lead", "other")
	if got := e.s.ListDashboard("lead"); got == nil || len(got) != 0 {
		t.Fatalf("empty list = %#v, want an empty non-nil slice", got)
	}
	hourly, _, err := e.s.Add("lead", "hourly", "@hourly", "check hourly", "+09:00")
	if err != nil {
		t.Fatal(err)
	}
	minuteA := e.add("lead", "ma", "* * * * *", "")
	minuteB := e.add("lead", "mb", "* * * * *", "")
	once, _, err := e.s.AddAt("lead", "wake", "wake up", mustTime(t, "2026-03-10T00:30:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	e.add("other", "theirs", "* * * * *", "")

	got := e.s.ListDashboard("lead")
	ids := make([]string, len(got))
	for i, info := range got {
		ids[i] = info.ID
	}
	minutes := []string{minuteA, minuteB}
	slices.Sort(minutes)
	if want := append(minutes, once, hourly); !slices.Equal(ids, want) {
		t.Fatalf("order = %v, want %v (soonest next, then id)", ids, want)
	}
	if h := got[3]; h.Name != "hourly" || h.Expr != "@hourly" || h.TZ != "+09:00" || h.Once || h.At != "" ||
		h.NextAt != "2026-03-10T10:00:00+09:00" || h.CreatedAt != "2026-03-10T09:00:30+09:00" || h.Prompt != "check hourly" || h.LastAt != "" {
		t.Fatalf("recurring info = %+v", h)
	}
	if o := got[2]; o.Name != "wake" || !o.Once || o.Expr != "" || o.At != "2026-03-10T00:30:00Z" || o.NextAt != o.At || o.Prompt != "wake up" {
		t.Fatalf("one-shot info = %+v", o)
	}
	e.clock.Advance(30 * time.Second) // 00:01: both minutes deliver
	got = e.s.ListDashboard("lead")
	for _, info := range got[:2] {
		if !info.Pending || info.LastAt != "2026-03-10T00:01:00Z" || info.NextAt != "2026-03-10T00:02:00Z" {
			t.Fatalf("after a fire: %+v", info)
		}
	}
	// The tool's List keeps its own fields and its creation order.
	if l := e.s.List("lead"); len(l) != 4 || l[0].ID != hourly {
		t.Fatalf("List = %+v", l)
	}
}

func TestValidID(t *testing.T) {
	for key, want := range map[string]bool{"cron-0a1b": true, "cron-": false, "cron-xyz": false, "tick": false, "": false} {
		if ValidID(key) != want {
			t.Fatalf("ValidID(%q) = %v", key, !want)
		}
	}
}

// TestOnChangeRace runs adds, deletes, fires and drains concurrently with an
// observer that reads the dashboard list on every change.
func TestOnChangeRace(t *testing.T) {
	e := newEnv(t, "2026-03-10T00:00:30Z", "lead", "other")
	var calls atomic.Int64
	e.s.SetOnChange(func(owner string) {
		_ = e.s.ListDashboard(owner)
		calls.Add(1)
	})
	var wg sync.WaitGroup
	for _, owner := range []string{"lead", "other"} {
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func(owner string, i int) {
				defer wg.Done()
				name := owner + string(rune('a'+i))
				for j := 0; j < 5; j++ {
					if _, _, err := e.s.Add(owner, name, "* * * * *", "p", ""); err != nil {
						t.Errorf("add %s: %v", name, err)
						return
					}
					_ = e.s.ListDashboard(owner)
					if err := e.s.Delete(owner, name); err != nil {
						t.Errorf("delete %s: %v", name, err)
						return
					}
				}
			}(owner, i)
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			e.clock.Advance(time.Minute)
			for _, owner := range []string{"lead", "other"} {
				if _, err := wsinbox.Drain(e.sess.inbox(owner)); err != nil {
					t.Errorf("drain: %v", err)
				}
			}
		}
	}()
	wg.Wait()
	// Every add and delete reported once at least (fires and drains add more).
	if n := calls.Load(); n < 2*3*5*2 {
		t.Fatalf("observer calls = %d, want at least %d", n, 2*3*5*2)
	}
}
