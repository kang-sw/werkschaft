package wsdashboard

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestSquadAttachFoldStores(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		for _, cross := range []bool{false, true} {
			t.Run(fmt.Sprintf("sqlite=%v/cross=%v", sqlite, cross), func(t *testing.T) {
				d, now := squadFixture(t)
				d.dir = t.TempDir()
				if sqlite {
					d.meta, _ = openTestMetaStore(t, d.dir)
					d.layout = reopenLayoutForTest(t, d)
				} else {
					d.layout = openRailLayoutStore(d.dir)
				}
				root := filepath.Clean("/repo")
				linked := filepath.Clean("/linked")
				doc := emptyLayout()
				doc.Workspaces[root] = &railLayoutWS{Order: []string{"P", "B", "A"}, Stars: []string{"B", "A"}}
				view := RailView{Workspaces: []RailWorkspace{{Path: root, Sessions: []RailRow{{ReplyID: "P", Live: true}, {ReplyID: "B", Live: true}, {ReplyID: "A", Live: true}}}}}
				if cross {
					view.Workspaces[0] = RailWorkspace{Path: root, Repo: true, Worktrees: []RailWorktree{
						{Path: root, Sessions: []RailRow{{ReplyID: "B", Live: true}, {ReplyID: "A", Live: true}}},
						{Path: linked, Sessions: []RailRow{{ReplyID: "P", Live: true}}},
					}}
				}
				replaceLayoutForTest(t, d.layout, doc)
				if cross {
					d.rail = newRailLister(nil, nil, nil)
					d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}, {Path: linked}}}
				}
				for i, id := range []string{"P", "B", "A"} {
					s := squadSession(id, root, "/bare", now.Add(time.Duration(i)*time.Second))
					s.GitCommonDir = "/bare"
					if cross {
						s.GitCommonDir = filepath.Join(root, ".git")
						if id == "P" {
							s.Project = linked
						}
					}
					squadPut(d, s)
				}
				squadWant(t, d, "A", "B")
				facts := railFactsOf(view)
				answer, err := d.layout.apply(railLayoutRequest{Op: "attach", RID: "A", Parent: "P"}, facts, true)
				if err != nil || answer.Reason != "" || !answer.Changed {
					t.Fatalf("%+v %v", answer, err)
				}
				d.layout = reopenLayoutForTest(t, d)
				w := d.layout.doc.Workspaces[root]
				wantOrder := []string{"B", "P"}
				if cross {
					wantOrder = []string{"P", "B"}
				}
				if len(w.Stars) != 0 || !slices.Equal(w.Order, wantOrder) {
					t.Fatalf("order=%v stars=%v", w.Order, w.Stars)
				}
				d.squadDirty()
				squadWant(t, d, "B", "B")
				p := d.index.sessions["P"].session
				p.EndedAt = "ended"
				squadPut(d, p)
				wantLeader := "B"
				// Cross-group orphans have rank -2 by the settled contract.
				if cross {
					wantLeader = "A"
				}
				squadWant(t, d, "B", wantLeader)
			})
		}
	}
}

func TestSquadCrossGroupFoldPaths(t *testing.T) {
	for _, op := range []string{"attach-orphan", "detach", "move-children"} {
		t.Run(op, func(t *testing.T) {
			f := railFacts{rows: map[string]railFact{}, groups: map[string][]string{}}
			for g, ids := range map[string][]string{"source": {"A", "B"}, "dest": {"P", "Q", "E"}} {
				for i, id := range ids {
					f.rows[id] = railFact{WS: "ws", Group: g, Live: id != "E", Pos: i}
				}
				f.groups[g] = ids
			}
			doc := emptyLayout()
			w := &railLayoutWS{Order: []string{"A", "B", "P", "Q", "E"}, Stars: []string{"B", "Q"}, Children: map[string][]string{}}
			doc.Workspaces["ws"] = w
			var req railLayoutRequest
			switch op {
			case "attach-orphan":
				w.Children["E"] = []string{"P"}
				req = railLayoutRequest{Op: "attach", RID: "A", Parent: "P"}
			case "detach":
				w.Children["P"] = []string{"A"}
				req = railLayoutRequest{Op: "detach", RID: "A"}
			case "move-children":
				w.Children["P"] = []string{"A", "Q"}
				req = railLayoutRequest{Op: "move", RID: "A", Before: "Q"}
			}
			if reason := applyRailLayoutOp(doc, req, f, true); reason != "" {
				t.Fatal(reason)
			}
			if slices.Contains(w.Stars, "B") {
				t.Fatalf("source not folded: %+v", w)
			}
			if op == "attach-orphan" && len(w.Stars) != 0 {
				t.Fatalf("destination settlement not folded: %+v", w)
			}
			if op != "attach-orphan" && !slices.Contains(w.Stars, "Q") {
				t.Fatal("unmodified destination order folded")
			}
		})
	}
}

func TestSquadMinKeyEquivalent(t *testing.T) {
	rng := rand.New(rand.NewSource(1729))
	for iteration := 0; iteration < 300; iteration++ {
		f := railFacts{rows: map[string]railFact{}, groups: map[string][]string{}}
		w := &railLayoutWS{Children: map[string][]string{}}
		for i := 0; i < 30; i++ {
			id := fmt.Sprint(i)
			g := "g"
			if i%4 == 0 {
				g = "other"
			}
			f.rows[id] = railFact{WS: "ws", Group: g, Live: rng.Intn(3) != 0, Pos: len(f.groups[g])}
			f.groups[g] = append(f.groups[g], id)
			if rng.Intn(2) == 0 {
				w.Order = append(w.Order, id)
			}
			if rng.Intn(3) == 0 {
				w.Stars = append(w.Stars, id)
			}
			if i > 0 && rng.Intn(3) == 0 {
				p := fmt.Sprint(rng.Intn(i))
				w.Children[p] = append(w.Children[p], id)
			}
		}
		rng.Shuffle(len(w.Order), func(i, j int) { w.Order[i], w.Order[j] = w.Order[j], w.Order[i] })
		s := layoutScope{ws: "ws", w: w, f: f}
		o := newSquadOrder(s)
		for g, ids := range f.groups {
			eligible := map[string]bool{}
			for _, id := range ids {
				if got, want := o.rank(s, id), s.rank(id); got != want {
					t.Fatalf("rank %s got %d want %d", id, got, want)
				}
				if f.rows[id].Live && !s.child(id) && rng.Intn(3) != 0 {
					eligible[id] = true
				}
			}
			want := ""
			for _, id := range s.effectiveSeq(g) {
				if eligible[id] {
					want = id
					break
				}
			}
			if got := o.leader(s, eligible); got != want {
				t.Fatalf("iteration %d got %s want %s", iteration, got, want)
			}
		}
	}
}

func TestSquadRetainedElectionWork(t *testing.T) {
	d, now := squadFixture(t)
	root := filepath.Clean("/plain")
	w := &railLayoutWS{}
	d.layout.doc.Workspaces[root] = w
	for i := 0; i < 5003; i++ {
		id := fmt.Sprintf("row%05d", i)
		s := squadSession(id, root, "/bare", now.Add(time.Duration(i)*time.Second))
		s.GitCommonDir = "/bare"
		if i < 5000 {
			s.EndedAt = "ended"
		}
		d.index.sessions[id] = &indexEntry{session: s}
		w.Order = append(w.Order, id)
	}
	d.index.publishRowsForTest()
	snap, _, _ := d.buildSquad(*now)
	if len(snap.views) != 3 || snap.electionCandidates != 3 || snap.electionOrderEntries != 5003 {
		t.Fatalf("views=%d candidates=%d order entries=%d", len(snap.views), snap.electionCandidates, snap.electionOrderEntries)
	}
	// Prior seq called slices.Index once per retained row: with this complete
	// order, 1+2+...+N comparisons, before any sorting/effectiveSeq work.
	before := 5003 * 5004 / 2
	after := snap.electionOrderEntries + snap.electionCandidates
	if after > 5010 {
		t.Fatal(after)
	}
	t.Logf("before order comparisons=%d; after indexed entries + candidate keys=%d", before, after)
}

func TestSquadSessionFingerprint(t *testing.T) {
	f := startPageFixture(t)
	d := f.d
	id := "livesession"
	d.sessionChanged(id)
	var calls atomic.Int32
	d.SetSquadChanged(func() { calls.Add(1) })
	d.squad.dirty.Store(false)
	update := func(edit func(*Session)) {
		t.Helper()
		d.index.mu.Lock()
		entry := d.index.sessions[id]
		s := entry.session
		edit(&s)
		d.index.setSessionLocked(entry, s)
		d.index.mu.Unlock()
		d.sessionChanged(id)
	}
	for i := 0; i < 20; i++ {
		update(func(s *Session) {
			s.LastCallAt = time.Now().Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
			s.CountPolicy = i
			s.SnapshotUpdatedAt = time.Now()
		})
	}
	if calls.Load() != 0 || d.squad.dirty.Load() {
		t.Fatalf("activity invalidations=%d dirty=%v", calls.Load(), d.squad.dirty.Load())
	}
	for _, edit := range []func(*Session){
		func(s *Session) { s.Label = "renamed" },
		func(s *Session) { s.HostStopped = true; s.HostExitReason = "idle_timeout" },
		func(s *Session) { s.EndedAt = "ended" },
	} {
		before := calls.Load()
		d.squad.dirty.Store(false)
		update(edit)
		if calls.Load() != before+1 || !d.squad.dirty.Load() {
			t.Fatalf("relevant change missed: %d -> %d", before, calls.Load())
		}
	}
	// Removal clears the bounded map and notifies exactly once.
	d.index.mu.Lock()
	delete(d.index.sessions, id)
	d.index.mu.Unlock()
	before := calls.Load()
	d.sessionChanged(id)
	if calls.Load() != before+1 {
		t.Fatal("removal missed")
	}
	d.squad.fingerprintMu.Lock()
	_, retained := d.squad.fingerprints[id]
	d.squad.fingerprintMu.Unlock()
	if retained {
		t.Fatal("removed fingerprint retained")
	}
}

func TestSquadFingerprintHeartbeatResurrection(t *testing.T) {
	d, now := squadFixture(t)
	s := squadSession("attached", filepath.Clean("/plain"), "/bare", *now)
	s.GitCommonDir = "/bare"
	s.Hosted = false
	squadPut(d, s)
	d.squadSessionChanged(s.ReplyID)
	squadWant(t, d, s.ReplyID, s.ReplyID)
	calls := 0
	d.SetSquadChanged(func() { calls++ })
	*now = now.Add(time.Second)
	s.HeartbeatAt = now.Format(time.RFC3339Nano)
	squadPut(d, s)
	calls = 0 // squadPut is the old fixture's unconditional publication helper.
	d.squad.dirty.Store(false)
	d.squadSessionChanged(s.ReplyID)
	if calls != 0 || d.squad.dirty.Load() {
		t.Fatal("live heartbeat dirtied")
	}
	*now = now.Add(LiveWindow + time.Nanosecond)
	squadWant(t, d, s.ReplyID, "")
	s.HeartbeatAt = now.Format(time.RFC3339Nano)
	d.index.sessions[s.ReplyID] = &indexEntry{session: s}
	d.index.publishRowsForTest()
	d.squadSessionChanged(s.ReplyID)
	if calls != 1 || !d.squad.dirty.Load() {
		t.Fatal("resurrection did not dirty")
	}
	squadWant(t, d, s.ReplyID, s.ReplyID)
}

func TestSquadFingerprintRecord(t *testing.T) {
	d, now := squadFixture(t)
	id := "recordlead"
	squadPut(d, squadSession(id, "/plain", "/bare", *now))
	d.squadSessionChanged(id)
	calls := 0
	d.SetSquadChanged(func() { calls++ })
	// Runner-record changes are RAM inputs even when registration is unchanged.
	before := calls
	d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{id: {Lead: true}}}
	d.squadSessionChanged(id)
	if calls != before+1 {
		t.Fatal("record change missed")
	}
	before = calls
	d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{id: {Lead: false, ClosedAt: "closed"}}}
	d.squadSessionChanged(id)
	if calls != before+1 {
		t.Fatal("record bits missed")
	}
}
