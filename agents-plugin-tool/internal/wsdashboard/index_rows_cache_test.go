package wsdashboard

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

type closureCountingHost struct {
	AgentHost
	closed  map[string]string
	records int
}

func (h *closureCountingHost) AgentClosedAt(id string) (string, bool) {
	v, ok := h.closed[id]
	return v, ok
}
func (h *closureCountingHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	h.records++
	return AgentRecordSnapshot{ClosedAt: h.closed[id]}, true
}

// oldIndexRows deliberately repeats the uncached map/copy/project/sort path.
func oldIndexRows(x *Index) []Session {
	now := x.opts.Now()
	x.mu.Lock()
	rows := make([]Session, 0, len(x.sessions))
	for _, e := range x.sessions {
		rows = append(rows, e.session)
	}
	x.mu.Unlock()
	for i := range rows {
		rows[i].Registration = x.effective(rows[i].Registration, now)
		rows[i].Live = rows[i].Registration.Live(now)
		rows[i].Lifecycle = DeriveSessionLifecycle(rows[i].Registration, rows[i].Hidden, now)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Project != rows[j].Project {
			return rows[i].Project < rows[j].Project
		}
		return rows[i].ReplyID < rows[j].ReplyID
	})
	return rows
}

func TestIndexRowsCacheLivenessAndMutation(t *testing.T) {
	now := testNow
	host := &closureCountingHost{closed: map[string]string{}}
	dir, root := t.TempDir(), t.TempDir()
	x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Now: func() time.Time { return now },
		ClosedAt: func(id string) string { return agentClosedAt(host, id) },
	})
	t.Cleanup(x.Close)
	a := register(t, dir, "cachea", root, now)
	b := register(t, dir, "cacheb", root, now)
	x.apply(a.ReplyID, &a)
	x.apply(b.ReplyID, &b)
	reader := pageReader{index: x, dir: dir, now: func() time.Time { return now }}
	d := &Daemon{index: x, dir: dir}
	check := func() {
		t.Helper()
		want := oldIndexRows(x)
		got := x.Sessions()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Sessions=%+v want %+v", got, want)
		}
		// Freeze reference rows freshly computed the old way. No production cache
		// is reused by the expected stamp or rail.
		ref := NewIndex(x.opts)
		ref.sortedRows = want
		rr := reader
		rr.index = ref
		actual, _ := reader.indexStamp()
		expected, _ := rr.indexStamp()
		if actual != expected {
			t.Fatalf("stamp=%q want %q", actual, expected)
		}
		view := d.railBaseView(reader)
		rd := &Daemon{index: ref, dir: dir}
		if expected := rd.railBaseView(rr); !reflect.DeepEqual(view, expected) {
			t.Fatalf("rail mismatch: %+v want %+v", view, expected)
		}
	}
	check()
	initial, _ := reader.indexStamp()
	cached := x.storedRows()
	if &cached[0] != &x.storedRows()[0] {
		t.Fatal("unchanged rows rebuilt")
	}
	// Returned slices and older generations must survive caller edits and writes.
	rows := x.Sessions()
	rows[0].Label = "caller"
	check()
	now = now.Add(48 * time.Hour)
	check()
	aged, _ := reader.indexStamp()
	if initial == aged {
		t.Fatal("clock advance did not change stamp")
	}
	host.closed[a.ReplyID] = stampFor(now)
	check()
	closed, _ := reader.indexStamp()
	if aged == closed {
		t.Fatal("closure did not change stamp")
	}
	b.Project = t.TempDir()
	x.apply(b.ReplyID, &b)
	check()
	x.SetSnapshotUpdatedAt(b.ReplyID, now, time.Time{})
	check()
	c := register(t, dir, "cachec", root, now)
	x.apply(c.ReplyID, &c)
	check()
	x.apply(a.ReplyID, nil)
	check()
	if len(x.Sessions()) != 2 {
		t.Fatal("remove did not land")
	}
	if cached[0].Label != "" || len(cached) != 2 {
		t.Fatal("cached generation changed")
	}
	if host.records != 0 {
		t.Fatalf("AgentRecord called %d times", host.records)
	}
}

func TestAgentClosedAtLegacyFallback(t *testing.T) {
	host := &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{"closed": {ClosedAt: "exact closure"}}}
	if got := agentClosedAt(host, "closed"); got != "exact closure" {
		t.Fatalf("fallback=%q", got)
	}
	if got := agentClosedAt(host, "unknown"); got != "" {
		t.Fatalf("unknown=%q", got)
	}
}

func TestIndexRowsCacheOtherWriters(t *testing.T) {
	now := testNow
	x := NewIndex(IndexOptions{Dir: t.TempDir(), Source: newFakeSource(), Now: func() time.Time { return now }})
	t.Cleanup(x.Close)
	// Observe listener mutations synchronously, before their scheduled source read.
	x.registrationReread = func(string) {}
	reg := Registration{ReplyID: "restored", Project: t.TempDir(), HeartbeatAt: stampFor(now)}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	x.Sessions() // warm the empty generation before restoration
	x.HydrateFromSnapshot(&wsmeta.Snapshot{SessionIndexSeeded: true, SessionIndex: map[string]wsmeta.SessionIndexEntry{
		reg.ReplyID: {RegistrationJSON: raw},
	}})
	if rows := x.Sessions(); len(rows) != 1 || rows[0].ReplyID != reg.ReplyID {
		t.Fatalf("restore=%+v", rows)
	}
	reg.Project = t.TempDir()
	x.registrationChanged(reg.ReplyID, &reg)
	if rows := x.Sessions(); len(rows) != 1 || rows[0].Project != reg.Project {
		t.Fatalf("registration update=%+v", rows)
	}
	x.registrationChanged(reg.ReplyID, nil)
	if rows := x.Sessions(); len(rows) != 0 {
		t.Fatalf("registration removal=%+v", rows)
	}
	cold := Registration{ReplyID: "deferred", Project: t.TempDir(), EndedAt: stampFor(now)}
	sweep := &RefreshSweep{sequences: x.snapshotRegistrations()}
	if !x.deferListed(cold, wsstate.DirStamp{}, sweep, wsstate.StartupPhase{}) {
		t.Fatal("cold row not deferred")
	}
	if rows := x.Sessions(); len(rows) != 1 || rows[0].ReplyID != cold.ReplyID {
		t.Fatalf("defer=%+v", rows)
	}
	cold.Project = t.TempDir()
	if !x.deferListed(cold, wsstate.DirStamp{}, sweep, wsstate.StartupPhase{}) {
		t.Fatal("cold row not updated")
	}
	if rows := x.Sessions(); rows[0].Project != cold.Project {
		t.Fatalf("defer update=%+v", rows)
	}
	// Holding an immutable generation must not race writers or other readers.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				for range x.sessionRows() {
				}
			}
		}()
	}
	for i := range 100 {
		x.SetSnapshotUpdatedAt(cold.ReplyID, now.Add(time.Duration(i)*time.Second), time.Time{})
	}
	wg.Wait()
}
