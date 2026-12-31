package wsdashboard

import (
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestIndexIdentitiesMembershipOrderAndReplacement(t *testing.T) {
	callbacks := 0
	src := newFakeSource()
	x := NewIndex(IndexOptions{Source: src,
		Now:         func() time.Time { callbacks++; return testNow },
		ClosedAt:    func(string) string { callbacks++; return "" },
		OwnedLive:   func(string) bool { callbacks++; return false },
		OwnedParked: func(string) bool { callbacks++; return false },
		OnHydrated:  func(string) { t.Error("identity traversal hydrated a row") },
	})
	// Arm the demand-promotion seam without starting background hydration.
	x.loaded.Store(true)
	x.hydrationActive = true
	for _, s := range []Session{
		{Registration: Registration{ReplyID: "z", Project: "/b", Hosted: true, HostStopped: true}},
		{Registration: Registration{ReplyID: "b", Project: "/a", Unlisted: true}},
		{Registration: Registration{ReplyID: "a", Project: "/a"}, Hidden: true},
	} {
		x.putEntryLocked(s.ReplyID, &indexEntry{session: s, pendingHydration: true})
	}
	collect := func(seq func(func(string, string) bool)) [][2]string {
		var out [][2]string
		seq(func(id, project string) bool { out = append(out, [2]string{id, project}); return true })
		return out
	}
	check := func() {
		t.Helper()
		var want [][2]string
		for _, s := range oldIndexRows(x) {
			want = append(want, [2]string{s.ReplyID, s.Project})
		}
		before := callbacks
		if got := collect(x.sessionIdentities()); !reflect.DeepEqual(got, want) {
			t.Fatalf("identities=%v full projection=%v", got, want)
		}
		if callbacks != before || len(src.readCounts()) != 0 || len(x.hydrationPriority) != 0 {
			t.Fatalf("identity traversal called projection/hydration: callbacks=%d reads=%v priority=%v", callbacks-before, src.readCounts(), x.hydrationPriority)
		}
	}
	check()
	captured := x.sessionIdentities()
	builds := x.orderBuilds
	// Replacing an entry with the same keys must retain its order handle.
	x.mu.Lock()
	s := x.sessions["b"].session
	s.Label = "replacement"
	x.putEntryLocked("b", &indexEntry{session: s, pendingHydration: true})
	x.mu.Unlock()
	check()
	if x.orderBuilds != builds {
		t.Fatal("value replacement rebuilt identity order")
	}
	// Key replacement and membership edits keep a previously captured view
	// ordered with its old keys; the next traversal sees the new roster.
	x.mu.Lock()
	s.Project = "/0"
	x.putEntryLocked("b", &indexEntry{session: s, pendingHydration: true})
	delete(x.sessions, "z")
	x.sortedRows = nil
	x.mu.Unlock()
	x.seedSessionForTest(Session{Registration: Registration{ReplyID: "new", Project: "/c"}})
	if got, want := collect(captured), ([][2]string{{"a", "/a"}, {"b", "/a"}, {"z", "/b"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("captured identities=%v want=%v", got, want)
	}
	check()
	// A changed ID is a sort-key change even when the map slot is retained.
	captured = x.sessionIdentities()
	x.mu.Lock()
	s.ReplyID = "renamed"
	x.setSessionLocked(x.sessions["b"], s)
	x.mu.Unlock()
	if got := collect(captured); got[0] != [2]string{"b", "/0"} {
		t.Fatalf("captured ID changed: %v", got)
	}
	check()
}

func TestIndexIdentitiesEarlyStopWithoutProjection(t *testing.T) {
	x := NewIndex(IndexOptions{
		Now:        func() time.Time { panic("identity traversal called clock") },
		ClosedAt:   func(string) string { panic("identity traversal called closure") },
		OwnedLive:  func(string) bool { panic("identity traversal called ownership") },
		OnHydrated: func(string) { panic("identity traversal hydrated") },
	})
	for _, id := range []string{"a", "b", "c"} {
		x.seedSessionForTest(Session{Registration: Registration{ReplyID: id, Project: "/p"}})
	}
	calls := 0
	x.sessionIdentities()(func(id, project string) bool {
		calls++
		if id != "a" || project != "/p" {
			t.Fatalf("first identity=%s %s", id, project)
		}
		// Re-entering the publisher proves the yield runs outside x.mu.
		x.seedSessionForTest(Session{Registration: Registration{ReplyID: "d", Project: "/p"}})
		return false
	})
	if calls != 1 || x.sessionsCalls.Load() != 0 {
		t.Fatalf("early-stop yields=%d full Sessions calls=%d", calls, x.sessionsCalls.Load())
	}
}

func TestIndexIdentitiesOverviewProjectRoster(t *testing.T) {
	d, src, host := overviewFixture(t)
	src.links["topic"] = []wswhiteboard.TopicAgentLink{{ReplyID: "worker"}}
	host.records["worker"] = AgentRecordSnapshot{Status: "running"}
	host.records["child"] = AgentRecordSnapshot{Status: "running", Parent: &AgentRecordParent{ReplyID: "worker"}}
	for _, id := range []string{"worker", "child"} {
		s := Session{Registration: Registration{ReplyID: id, Project: "/worktree", Unlisted: true, HostStopped: true}, Hidden: true}
		d.index.putEntryLocked(id, &indexEntry{session: s, pendingHydration: true})
	}
	d.index.loaded.Store(true)
	d.index.hydrationActive = true
	clocks := 0
	d.index.opts.Now = func() time.Time { clocks++; return testNow }
	d.index.opts.ClosedAt = func(id string) string {
		if id != "owner" {
			t.Errorf("project roster projected closure for %q", id)
		}
		return ""
	}
	answer := overviewAnswer(t, overviewRequest(t, d, "GET", "owner", "", true))
	rows := answer.Topics["topic"].Active
	if len(rows) != 1 || rows[0].Cwd != "/worktree" || rows[0].Git == nil || rows[0].Git.Repo != "worktree" || len(rows[0].Children) != 1 || rows[0].Children[0].ReplyID != "child" {
		t.Fatalf("overview lost project/child roster: %+v", rows)
	}
	if clocks != 1 || d.index.sessionsCalls.Load() != 0 || len(d.index.hydrationPriority) != 0 || len(src.readCounts()) != 0 {
		t.Fatalf("overview expanded full rows or hydration: clocks=%d full=%d priority=%v reads=%v", clocks, d.index.sessionsCalls.Load(), d.index.hydrationPriority, src.readCounts())
	}
}
