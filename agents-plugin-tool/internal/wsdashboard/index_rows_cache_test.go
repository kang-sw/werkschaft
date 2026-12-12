package wsdashboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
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
		for _, s := range want {
			ref.seedSessionForTest(s)
		}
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
	cached := x.orderedRows()
	oldView := cached[0].current.Load()
	if &cached[0] != &x.orderedRows()[0] {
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
	if oldView.Label != "" || len(cached) != 2 {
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

// publishRowsForTest follows direct fixture map/row mutations. Fixtures retain
// their existing synchronization; production writes use setSessionLocked or
// putEntryLocked instead. Publish after the mutation, never before it.
func (x *Index) publishRowsForTest() {
	x.sortedRows = nil
	for _, entry := range x.sessions {
		x.setSessionLocked(entry, entry.session)
	}
}

func TestIndexOrderSurvivesValueUpdates(t *testing.T) {
	now := testNow
	src := newFakeSource()
	dir, project := t.TempDir(), t.TempDir()
	x := NewIndex(IndexOptions{Dir: dir, Source: src, Now: func() time.Time { return now }})
	t.Cleanup(x.Close)
	x.registrationReread = func(string) {}
	a := register(t, dir, "ordera", project, now)
	b := register(t, dir, "orderb", project, now)
	x.apply(a.ReplyID, &a)
	x.apply(b.ReplyID, &b)
	reader := pageReader{index: x, dir: dir, now: func() time.Time { return now }}
	initial, _ := reader.indexStamp()
	handles := x.orderedRows()
	oldView := handles[0].current.Load()
	builds := x.orderBuilds
	rev := x.Sessions()[0].Rev
	for i := 1; i <= 100; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		x.SetSnapshotUpdatedAt(a.ReplyID, at, time.Time{})
		src.set(a.ReplyID, SessionData{SnapshotUpdatedAt: at})
		a.HeartbeatAt = stampFor(at)
		if x.apply(a.ReplyID, &a) {
			t.Fatal("heartbeat-only replacement raised change")
		}
		rows := x.Sessions()
		if rows[0].SnapshotUpdatedAt != at || rows[0].HeartbeatAt != a.HeartbeatAt || rows[0].Rev != rev {
			t.Fatalf("row values did not refresh: %+v", rows[0])
		}
		if stamp, _ := reader.indexStamp(); stamp != initial {
			t.Fatal("heartbeat changed stamp")
		}
	}
	if x.orderBuilds != builds || &handles[0] != &x.orderedRows()[0] {
		t.Fatalf("value-only updates rebuilt order: %d -> %d", builds, x.orderBuilds)
	}
	if !oldView.SnapshotUpdatedAt.IsZero() {
		t.Fatal("previous published view mutated")
	}
	if allocs := testing.AllocsPerRun(100, func() { x.SetSnapshotUpdatedAt(a.ReplyID, now, time.Time{}) }); allocs != 1 {
		t.Fatalf("clock publish allocs=%g want one row", allocs)
	}
	src.set(a.ReplyID, SessionData{HasBoard: true, Fingerprint: "changed"})
	if !x.apply(a.ReplyID, &a) {
		t.Fatal("changed replacement not applied")
	}
	if rows := x.Sessions(); !rows[0].HasBoard {
		t.Fatal("new board value not visible")
	}
	if stamp, _ := reader.indexStamp(); stamp == initial {
		t.Fatal("changed row revision not visible")
	}
	if x.orderBuilds != builds {
		t.Fatal("changed values rebuilt order")
	}
	// Listener value-only replacement also publishes without changing order.
	a.HostStopped = true
	x.registrationChanged(a.ReplyID, &a)
	if !x.Sessions()[0].HostStopped || x.orderBuilds != builds {
		t.Fatal("listener value update rebuilt order or lost value")
	}
	// Project is the only mutable sort key. Membership changes rebuild once.
	a.Project = t.TempDir()
	x.apply(a.ReplyID, &a)
	rows := x.Sessions()
	builds++
	if x.orderBuilds != builds || rows[0].ReplyID != b.ReplyID {
		t.Fatal("project change did not reorder")
	}
	c := register(t, dir, "orderc", project, now)
	x.apply(c.ReplyID, &c)
	rows = x.Sessions()
	builds++
	if x.orderBuilds != builds || len(rows) != 3 || rows[1].ReplyID != c.ReplyID {
		t.Fatal("insert did not reorder")
	}
	x.apply(b.ReplyID, nil)
	rows = x.Sessions()
	builds++
	if x.orderBuilds != builds || len(rows) != 2 || rows[0].ReplyID != c.ReplyID {
		t.Fatal("remove did not reorder")
	}
}

func TestIndexOrderSurvivesDeferredEntryReplacement(t *testing.T) {
	now := testNow
	x := NewIndex(IndexOptions{Dir: t.TempDir(), Source: newFakeSource(), Now: func() time.Time { return now }})
	t.Cleanup(x.Close)
	reg := Registration{ReplyID: "coldorder", Project: t.TempDir(), EndedAt: stampFor(now)}
	sweep := &RefreshSweep{sequences: x.snapshotRegistrations()}
	if !x.deferListed(reg, wsstate.DirStamp{}, sweep, wsstate.StartupPhase{}) {
		t.Fatal("not deferred")
	}
	rows := x.orderedRows()
	old := rows[0].current.Load()
	builds := x.orderBuilds
	reg.HostStopped = true
	if !x.deferListed(reg, wsstate.DirStamp{}, sweep, wsstate.StartupPhase{}) {
		t.Fatal("not replaced")
	}
	if !x.Sessions()[0].HostStopped || x.orderBuilds != builds || rows[0] != x.orderedRows()[0] {
		t.Fatal("metadata replacement lost stable row handle")
	}
	if old.HostStopped {
		t.Fatal("old view mutated")
	}
}

// seedSessionForTest inserts and publishes a fixture row in one step.
func (x *Index) seedSessionForTest(s Session) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.putEntryLocked(s.ReplyID, &indexEntry{session: s})
}

func TestIndexSessionsKeepsCapturedSortKeys(t *testing.T) {
	for _, replace := range []bool{false, true} {
		for _, key := range []string{"Project", "ReplyID"} {
			t.Run(fmt.Sprintf("replace=%v/%s", replace, key), func(t *testing.T) {
				var onNow func()
				x := NewIndex(IndexOptions{Now: func() time.Time {
					if onNow != nil {
						fn := onNow
						onNow = nil
						fn()
					}
					return testNow
				}})
				t.Cleanup(x.Close)
				first := Session{Registration: Registration{ReplyID: "rowb", Project: "/b"}}
				second := Session{Registration: Registration{ReplyID: "rowc", Project: "/c"}}
				if key == "ReplyID" {
					first.Project = "/same"
					second.Project = "/same"
				}
				x.seedSessionForTest(first)
				x.seedSessionForTest(second)
				before := x.Sessions()
				handles := x.orderedRows()
				old := handles[1].current.Load()
				next := second
				if key == "Project" {
					next.Project = "/a"
				} else {
					next.ReplyID = "rowa"
				}
				// Sessions captures order before calling Now, so this performs the
				// publication exactly between capture and the first atomic row load.
				onNow = func() {
					x.mu.Lock()
					defer x.mu.Unlock()
					if replace {
						x.putEntryLocked(second.ReplyID, &indexEntry{session: next})
					} else {
						x.setSessionLocked(x.sessions[second.ReplyID], next)
					}
				}
				got := x.Sessions()
				if !reflect.DeepEqual(got, before) {
					t.Fatalf("captured order changed: got %+v want %+v", got, before)
				}
				if handles[1].current.Load() != old {
					t.Fatal("old handle received a different sort key")
				}
				got = x.Sessions()
				if len(got) != 2 || got[0].Project != next.Project || got[0].ReplyID != next.ReplyID {
					t.Fatalf("new key not in new order: %+v", got)
				}
				if !sessionsSortedForTest(got) {
					t.Fatalf("new order not sorted: %+v", got)
				}
			})
		}
	}
}

func sessionsSortedForTest(rows []Session) bool {
	return sort.SliceIsSorted(rows, func(i, j int) bool {
		if rows[i].Project != rows[j].Project {
			return rows[i].Project < rows[j].Project
		}
		return rows[i].ReplyID < rows[j].ReplyID
	})
}

func TestIndexSessionsSortedDuringConcurrentProjectChanges(t *testing.T) {
	x := NewIndex(IndexOptions{Now: func() time.Time { return testNow }})
	t.Cleanup(x.Close)
	for _, s := range []Session{
		{Registration: Registration{ReplyID: "rowb", Project: "/b"}},
		{Registration: Registration{ReplyID: "rowc", Project: "/c"}},
		{Registration: Registration{ReplyID: "moving", Project: "/a"}},
	} {
		x.seedSessionForTest(s)
	}
	start := make(chan struct{})
	failures := make(chan []Session, 1)
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for range 1000 {
				rows := x.Sessions()
				if !sessionsSortedForTest(rows) {
					select {
					case failures <- rows:
					default:
					}
					return
				}
			}
		}()
	}
	close(start)
	for i := range 2000 {
		x.mu.Lock()
		next := x.sessions["moving"].session
		if i%2 == 0 {
			next.Project = "/z"
		} else {
			next.Project = "/a"
		}
		if i%4 < 2 {
			x.setSessionLocked(x.sessions["moving"], next)
		} else {
			x.putEntryLocked("moving", &indexEntry{session: next})
		}
		x.mu.Unlock()
	}
	readers.Wait()
	select {
	case rows := <-failures:
		t.Fatalf("unsorted concurrent rows: %+v", rows)
	default:
	}
}
