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

// TestProjectRowsEquivalenceAcrossStates holds every row reader to the uncached
// projection, and to literal expectations, across the states a row can be in.
func TestProjectRowsEquivalenceAcrossStates(t *testing.T) {
	now := testNow.Add(750 * time.Millisecond)
	owned, closed := map[string]bool{}, map[string]string{}
	x := NewIndex(IndexOptions{Dir: t.TempDir(), Source: newFakeSource(), Now: func() time.Time { return now },
		OwnedLive: func(id string) bool { return owned[id] },
		ClosedAt:  func(id string) string { return closed[id] },
	})
	t.Cleanup(x.Close)

	fresh := stampFor(now)
	old := stampFor(now.Add(-48 * time.Hour))
	offset := now.In(time.FixedZone("", 9*60*60)).Format(time.RFC3339)
	fraction := now.Add(-time.Second).UTC().Format("2006-01-02T15:04:05") + ".500Z"
	cases := []struct {
		id        string
		reg       Registration
		hidden    bool
		owned     bool
		closedAt  string
		live      bool
		lifecycle SessionLifecycle
		due       bool // RefreshClock re-reads it once LiveWindow has passed.
	}{
		{id: "ownactive", reg: Registration{Hosted: true, HeartbeatAt: old}, owned: true, live: true, lifecycle: SessionActiveOn},
		{id: "ownasleep", reg: Registration{Hosted: true, HeartbeatAt: old, HostStopped: true, HostExitReason: "idle_timeout"}, owned: true, live: true, lifecycle: SessionAsleep},
		{id: "ownstopped", reg: Registration{Hosted: true, HeartbeatAt: old, HostStopped: true, HostExitReason: "crash"}, owned: true, live: true, lifecycle: SessionStopped},
		{id: "ownarchived", reg: Registration{Hosted: true, HeartbeatAt: old}, hidden: true, owned: true, live: true, lifecycle: SessionArchived},
		{id: "ownexternal", reg: Registration{HeartbeatAt: old}, owned: true, live: true, lifecycle: SessionActiveOn},
		{id: "parkedown", reg: Registration{Hosted: true, HeartbeatAt: old, HostStopped: true, HostExitReason: "stop"}, owned: true, live: true, lifecycle: SessionAsleep},
		{id: "unowned", reg: Registration{Hosted: true, HeartbeatAt: fresh, HostStopped: true}, live: true, lifecycle: SessionAsleep, due: true},
		{id: "closedowned", reg: Registration{Hosted: true, HeartbeatAt: fresh}, owned: true, closedAt: fresh, lifecycle: SessionPendingDeletion},
		{id: "ended", reg: Registration{HeartbeatAt: fresh, EndedAt: fresh}, owned: true, lifecycle: SessionPendingDeletion},
		{id: "live", reg: Registration{HeartbeatAt: fresh}, live: true, lifecycle: SessionActiveOn, due: true},
		{id: "expired", reg: Registration{HeartbeatAt: old}, lifecycle: SessionPendingDeletion},
		{id: "empty", reg: Registration{}, lifecycle: SessionPendingDeletion},
		{id: "malformed", reg: Registration{HeartbeatAt: "yesterday"}, lifecycle: SessionPendingDeletion},
		{id: "offset", reg: Registration{HeartbeatAt: offset}, live: true, lifecycle: SessionActiveOn, due: true},
		{id: "fraction", reg: Registration{HeartbeatAt: fraction}, live: true, lifecycle: SessionActiveOn, due: true},
	}
	for _, c := range cases {
		reg := c.reg
		reg.ReplyID, reg.Project = c.id, "/project"
		owned[c.id] = c.owned
		closed[c.id] = c.closedAt
		// Stored Live and Lifecycle are what RefreshClock compares against.
		x.seedSessionForTest(Session{Registration: reg, Hidden: c.hidden, Live: c.live, Lifecycle: c.lifecycle})
	}

	check := func() map[string]Session {
		t.Helper()
		want := oldIndexRows(x)
		if got := x.Sessions(); !reflect.DeepEqual(got, want) {
			t.Fatalf("Sessions=%+v want %+v", got, want)
		}
		var iterated []Session
		for s := range x.sessionRows() {
			iterated = append(iterated, s)
		}
		if !reflect.DeepEqual(iterated, want) {
			t.Fatalf("sessionRows=%+v want %+v", iterated, want)
		}
		byID := map[string]Session{}
		for _, w := range want {
			if got, ok := x.Session(w.ReplyID); !ok || !reflect.DeepEqual(got, w) {
				t.Fatalf("Session(%s)=%+v want %+v", w.ReplyID, got, w)
			}
			byID[w.ReplyID] = w
		}
		return byID
	}
	rows := check()
	if len(rows) != len(cases) {
		t.Fatalf("rows=%d want %d", len(rows), len(cases))
	}
	for _, c := range cases {
		s := rows[c.id]
		if s.Live != c.live || s.Lifecycle != c.lifecycle {
			t.Fatalf("%s: live=%v lifecycle=%s want %v %s", c.id, s.Live, s.Lifecycle, c.live, c.lifecycle)
		}
		if c.owned && c.live && s.HeartbeatAt != now.UTC().Format(time.RFC3339) {
			t.Fatalf("%s: owned heartbeat=%q", c.id, s.HeartbeatAt)
		}
	}

	// No seeded row has a registration on disk, so a re-read removes it: the
	// removed rows are exactly those the clock tick found due.
	x.RefreshClock()
	x.Settle()
	if got := len(x.Sessions()); got != len(cases) {
		t.Fatalf("unchanged clock tick left %d rows, want %d", got, len(cases))
	}
	now = now.Add(LiveWindow + time.Second)
	check()
	x.RefreshClock()
	x.Settle()
	rows = check()
	for _, c := range cases {
		if _, kept := rows[c.id]; kept == c.due {
			t.Fatalf("%s: due=%v but kept=%v", c.id, c.due, kept)
		}
	}
}

func TestParseRFC3339MatchesStdlib(t *testing.T) {
	for _, s := range []string{
		"", "2026-11-06T12:00:00Z", "0000-01-01T00:00:00Z", "9999-12-31T23:59:59Z",
		"2024-02-29T00:00:00Z", "2025-02-29T00:00:00Z", "2000-02-29T00:00:00Z", "1900-02-29T00:00:00Z",
		"2026-04-31T00:00:00Z", "2026-00-10T00:00:00Z", "2026-13-10T00:00:00Z",
		"2026-01-00T00:00:00Z", "2026-01-32T00:00:00Z", "2026-01-01T24:00:00Z",
		"2026-01-01T00:60:00Z", "2026-01-01T00:00:60Z",
		"2026-01-01t00:00:00Z", "2026-01-01T00:00:00z", "2026-01-01 00:00:00Z",
		"2026-01-01T00:00:00+09:00", "2026-01-01T00:00:00-05:30", "2026-01-01T00:00:00.123456Z",
		"2026-01-01T00:00:00", "2026-01-01T00:00:00Zx", "2026-01-01", "garbage",
		"abcd-ef-ghTij:kl:mnZ", "2026-1 -01T00:00:00Z", "+026-01-01T00:00:00Z", "2026-01-01T 1:00:00Z",
		"2026-01-01T00:00:0/Z", "2026-01-01T00:00:0:Z",
	} {
		want, err := time.Parse(time.RFC3339, s)
		if err != nil {
			want = time.Time{}
		}
		got, ok := parseRFC3339(s)
		if ok != (err == nil) || !reflect.DeepEqual(got, want) {
			t.Errorf("parseRFC3339(%q) = %v, %v; time.Parse = %v, %v", s, got, ok, want, err)
		}
	}
}

// benchIndexProjectRows seeds a representative 270-row index across the
// lifecycle and heartbeat states a long-lived daemon holds.
func benchIndexProjectRows(b *testing.B) *Index {
	b.Helper()
	now := testNow
	owned, closed := map[string]bool{}, map[string]string{}
	x := NewIndex(IndexOptions{Now: func() time.Time { return now },
		OwnedLive: func(id string) bool { return owned[id] },
		ClosedAt:  func(id string) string { return closed[id] },
	})
	b.Cleanup(x.Close)
	for i := range 270 {
		id := fmt.Sprintf("bench%03d", i)
		reg := Registration{ReplyID: id, Project: fmt.Sprintf("/project%d", i%9), RegisteredAt: stampFor(now), HeartbeatAt: stampFor(now)}
		hidden := false
		switch i % 7 {
		case 0: // owned-live hosted
			reg.Hosted = true
			owned[id] = true
		case 1: // owned-parked
			reg.Hosted, reg.HostStopped, reg.HostExitReason = true, true, "idle_timeout"
			owned[id] = true
		case 2: // closed
			reg.Hosted = true
			closed[id] = stampFor(now)
		case 3: // non-hosted live
		case 4: // non-hosted expired
			reg.HeartbeatAt = stampFor(now.Add(-48 * time.Hour))
		case 5: // non-hosted empty heartbeat
			reg.HeartbeatAt = ""
		case 6: // archived hosted
			reg.Hosted, reg.HostStopped = true, true
			hidden = true
		}
		x.seedSessionForTest(Session{Registration: reg, Hidden: hidden})
	}
	return x
}

func BenchmarkIndexProjectRows(b *testing.B) {
	x := benchIndexProjectRows(b)
	b.Run("Sessions", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if len(x.Sessions()) != 270 {
				b.Fatal("row count")
			}
		}
	})
	b.Run("SessionRows", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			for range x.sessionRows() {
			}
		}
	})
}
