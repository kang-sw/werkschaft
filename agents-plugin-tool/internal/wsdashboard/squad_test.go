package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func squadFixture(t *testing.T) (*Daemon, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	d := &Daemon{}
	d.index = &Index{opts: IndexOptions{Now: func() time.Time { return now }}, sessions: map[string]*indexEntry{}}
	d.layout = &railLayoutStore{doc: emptyLayout()}
	return d, &now
}
func squadPut(d *Daemon, s Session) {
	d.index.sessions[s.ReplyID] = &indexEntry{session: s}
	d.index.sortedRows = nil
	d.index.publishRowsForTest()
	d.squadDirty()
}

func squadSession(id, project, repo string, now time.Time) Session {
	return Session{Registration: Registration{ReplyID: id, Project: project, GitCommonDir: filepath.Join(repo, ".git"), Hosted: true, RegisteredAt: now.Format(time.RFC3339Nano), HeartbeatAt: now.Format(time.RFC3339Nano)}, Label: "label " + id}
}
func squadWant(t *testing.T, d *Daemon, id, leader string) {
	t.Helper()
	v, ok := d.SquadFor(id)
	if leader == "" {
		if ok {
			t.Fatalf("%s unexpectedly eligible: %+v", id, v)
		}
		return
	}
	if !ok || v.LeaderID != leader {
		t.Fatalf("%s: %+v %v; want leader %s", id, v, ok, leader)
	}
}
func TestSquadElectionGroupsAndTail(t *testing.T) {
	d, now := squadFixture(t)
	root := filepath.Clean("/repo")
	linked := filepath.Clean("/linked")
	other := filepath.Clean("/other")
	pooled := filepath.Clean("/pool/one")
	// Completed lists are immutable. No lister worker is needed in this fixture.
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}, {Path: linked}, {Path: pooled}}, Pools: []string{filepath.Clean("/pool")}}
	d.rail.repos[other] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: other}}}
	for i, tc := range []struct{ id, path, repo string }{{"a", root, root}, {"b", root, root}, {"c", linked, root}, {"d", other, other}, {"pooled", pooled, root}} {
		squadPut(d, squadSession(tc.id, tc.path, tc.repo, now.Add(time.Duration(i)*time.Second)))
	}
	for id, leader := range map[string]string{"a": "a", "b": "a", "c": "c", "d": "d", "pooled": "pooled"} {
		squadWant(t, d, id, leader)
	}
	d.layout.doc.Workspaces[root] = &railLayoutWS{Order: []string{"a", "b"}, Stars: []string{"b"}}
	d.squadDirty()
	squadWant(t, d, "a", "b")
	s := squadSession("new", root, root, now.Add(time.Hour))
	squadPut(d, s)
	squadWant(t, d, "new", "b")
	// A promoted member and a drag before the first row are exactly one move.
	facts := railFactsOf(RailView{Workspaces: []RailWorkspace{{Path: root, Sessions: []RailRow{{ReplyID: "a", Live: true}, {ReplyID: "b", Live: true}, {ReplyID: "new", Live: true}}}}})
	if reason := applyRailLayoutOp(d.layout.doc, railLayoutRequest{Op: "move", RID: "a", Before: "b"}, facts, true); reason != "" {
		t.Fatal(reason)
	}
	d.squadDirty()
	squadWant(t, d, "new", "a")
	old := d.index.sessions["a"].session
	old.Hidden = true
	squadPut(d, old)
	squadWant(t, d, "b", "b")
	old = d.index.sessions["b"].session
	old.EndedAt = now.Format(time.RFC3339Nano)
	squadPut(d, old)
	squadWant(t, d, "new", "new")
	// Election does not consult ParallelWorktreeMode, history, or snapshots.
	if v, ok := d.SquadFor("new"); !ok || v.LeaderLabel != "label new" || v.WorktreeKey != admissionPathKey(root) {
		t.Fatalf("view %+v", v)
	}
}

func TestSquadEligibility(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Daemon, *Session)
		want bool
	}{
		{"ordinary", func(*Daemon, *Session) {}, true},
		{"asleep", func(_ *Daemon, s *Session) { s.HostStopped = true; s.HostExitReason = "idle_timeout" }, true},
		{"stopped", func(_ *Daemon, s *Session) {
			s.HostStopped = true
			s.HostStoppedAt = "stamp"
			s.HostExitReason = "exit"
		}, true},
		{"agent", func(_ *Daemon, s *Session) { s.Agent = true }, false},
		{"parent", func(_ *Daemon, s *Session) { s.ParentReplyID = "owner" }, false},
		{"unlisted", func(_ *Daemon, s *Session) { s.Unlisted = true }, false},
		{"support", func(_ *Daemon, s *Session) { s.Agent = true; s.Unlisted = true }, false},
		{"hidden", func(_ *Daemon, s *Session) { s.Hidden = true }, false},
		{"ended", func(_ *Daemon, s *Session) { s.EndedAt = "ended" }, false},
		{"pending", func(_ *Daemon, s *Session) { s.Hosted = false; s.HeartbeatAt = "" }, false},
		{"mini", func(d *Daemon, s *Session) { d.miniPrivate.Store(s.ReplyID, true) }, false},
		{"card", func(d *Daemon, s *Session) { d.cardBound = func(id string) bool { return id == s.ReplyID } }, false},
		{"nonlead", func(d *Daemon, s *Session) {
			d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{s.ReplyID: {}}}
		}, false},
		{"runnerparent", func(d *Daemon, s *Session) {
			d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{s.ReplyID: {Lead: true, Parent: &AgentRecordParent{ReplyID: "owner"}}}}
		}, false},
		{"companion", func(d *Daemon, s *Session) {
			d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{s.ReplyID: {Lead: true, CompanionRole: "work"}}}
		}, false},
		{"runnerclosed", func(d *Daemon, s *Session) {
			d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{s.ReplyID: {Lead: true, ClosedAt: "ended"}}}
		}, false},
		{"conflictinglineage", func(d *Daemon, s *Session) {
			s.ParentReplyID = "owner"
			d.agents = &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{s.ReplyID: {Lead: true}}}
		}, false},
		{"attached", func(_ *Daemon, s *Session) { s.Hosted = false }, true},
		{"nested", func(d *Daemon, s *Session) {
			d.layout.doc.Workspaces[s.Project] = &railLayoutWS{Children: map[string][]string{"owner": {s.ReplyID}}}
		}, false},
		{"orphan", func(d *Daemon, s *Session) {
			d.layout.doc.Workspaces[s.Project] = &railLayoutWS{Children: map[string][]string{"gone": {s.ReplyID}}}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, now := squadFixture(t)
			root := filepath.Clean("/repo")
			// Bare/submodule common directories are plain folders, with resolved identity.
			s := squadSession("member", root, root, *now)
			s.GitCommonDir = filepath.Clean("/bare")
			owner := squadSession("owner", root, root, now.Add(time.Second))
			owner.GitCommonDir = s.GitCommonDir
			squadPut(d, owner)
			tc.edit(d, &s)
			squadPut(d, s)
			leader := ""
			if tc.want {
				leader = "member"
			}
			squadWant(t, d, "member", leader)
		})
	}
}
func TestSquadHeartbeatDeadline(t *testing.T) {
	d, now := squadFixture(t)
	s := squadSession("a", filepath.Clean("/plain"), "/bare", *now)
	s.GitCommonDir = filepath.Clean("/bare")
	s.Hosted = false
	squadPut(d, s)
	squadWant(t, d, "a", "a")
	first := d.squad.snap.Load()
	*now = now.Add(LiveWindow)
	squadWant(t, d, "a", "a")
	if d.squad.snap.Load() != first {
		t.Fatal("rebuilt before inclusive deadline")
	}
	*now = now.Add(time.Nanosecond)
	squadWant(t, d, "a", "")
	if d.squad.snap.Load() == first {
		t.Fatal("did not expire")
	}
}

func TestSquadBackgroundResolutionAndWantedUnion(t *testing.T) {
	d, now := squadFixture(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	railFallbacks.Delete(root)
	t.Cleanup(func() { railFallbacks.Delete(root) })
	done := make(chan struct{}, 10)
	stop := make(chan struct{})
	d.rail = newRailLister(func(repo string, _ []Registration) (RepoWorktrees, error) {
		if repo != root {
			return RepoWorktrees{}, errors.New("unexpected repo")
		}
		return RepoWorktrees{Worktrees: []RepoWorktree{{Path: root}}}, nil
	}, nil, stop)
	d.rail.probe = func(string) (string, error) { return "", nil }
	d.rail.directoryChanged = func() { d.squadDirty(); done <- struct{}{} }
	d.rail.identityResolved = d.squadDirty
	s := squadSession("a", root, root, *now)
	s.GitCommonDir = ""
	squadPut(d, s)
	squadWant(t, d, "a", "")
	wstestutil.Wait(t, "background list completed", func() (bool, string) {
		d.rail.mu.Lock()
		defer d.rail.mu.Unlock()
		return d.rail.repos[root].Read, "waiting for no-viewer read"
	})
	squadWant(t, d, "a", "a")
	d.rail.lists(map[string][]Registration{})
	d.rail.mu.Lock()
	kept := d.rail.repos[root].Read
	d.rail.mu.Unlock()
	if !kept {
		t.Fatal("page render forgot squad repository")
	}
	d.rail.squadLists(map[string][]Registration{}, nil)
	d.rail.mu.Lock()
	_, kept = d.rail.repos[root]
	d.rail.mu.Unlock()
	if kept {
		t.Fatal("unused repository retained")
	}
	close(stop)
	wstestutil.Wait(t, "lister stopped", func() (bool, string) { d.rail.mu.Lock(); defer d.rail.mu.Unlock(); return !d.rail.running, "running" })
}

func TestSquadHookOutsideLocksAndNil(t *testing.T) {
	d, _ := squadFixture(t)
	n := 0
	d.SetSquadChanged(func() {
		if !d.squad.mu.TryLock() {
			t.Fatal("hook under squad lock")
		}
		d.squad.mu.Unlock()
		n++
	})
	d.squadDirty()
	d.squadDirty()
	if n != 2 {
		t.Fatalf("hook count %d", n)
	}
	d.SetSquadChanged(nil)
	d.squadDirty()
	if n != 2 {
		t.Fatal("nil did not clear hook")
	}
}

// Fold compatibility covers both stores and exact retained fields.
func TestSquadFoldCompatibilityStores(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "sqlite"}[sqlite], func(t *testing.T) {
			d, now := squadFixture(t)
			d.dir = t.TempDir()
			if sqlite {
				d.meta, _ = openTestMetaStore(t, d.dir)
				snap, err := d.meta.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				d.layout = openRailLayoutStoreFromMeta(d.dir, d.meta, snap)
			} else {
				d.layout = openRailLayoutStore(d.dir)
			}
			root := filepath.Clean("/plain")
			other := filepath.Clean("/other")
			doc := emptyLayout()
			doc.extra = map[string]json.RawMessage{"future": json.RawMessage("{\"n\":7}")}
			doc.Workspaces[root] = &railLayoutWS{Order: []string{"a", "b", "ended"}, Children: map[string][]string{"a": {"nested"}}, Stars: []string{"b", "nested", "ended"}, extra: map[string]json.RawMessage{"unknown": json.RawMessage("[1,\"x\"]")}}
			doc.Workspaces[other] = &railLayoutWS{Order: []string{"other"}, Stars: []string{"other"}, extra: map[string]json.RawMessage{"keep": json.RawMessage("true")}}
			replaceLayoutForTest(t, d.layout, doc)
			s := squadSession("a", root, root, *now)
			s.GitCommonDir = "/bare"
			squadPut(d, s)
			s.ReplyID = "b"
			s.Label = "label b"
			s.RegisteredAt = now.Add(time.Second).Format(time.RFC3339Nano)
			squadPut(d, s)
			facts := railFactsOf(RailView{Workspaces: []RailWorkspace{
				{Path: root, Sessions: []RailRow{{ReplyID: "a", Live: true}, {ReplyID: "b", Live: true}, {ReplyID: "nested", Live: true}}, Ended: []RailRow{{ReplyID: "ended"}}},
				{Path: other, Sessions: []RailRow{{ReplyID: "other", Live: true}}},
			}})
			before, _ := d.layout.doc.encode()
			gen := d.layout.gen
			squadWant(t, d, "a", "b")
			after, _ := d.layout.doc.encode()
			if !slices.Equal(before, after) || gen != d.layout.gen {
				t.Fatal("upgrade read wrote layout")
			}
			apply := func(req railLayoutRequest) {
				t.Helper()
				answer, err := d.layout.apply(req, facts, true)
				if err != nil || answer.Reason != "" {
					t.Fatalf("apply %+v: %+v %v", req, answer, err)
				}
				if answer.Changed {
					d.squadDirty()
				}
				d.layout = reopenLayoutForTest(t, d)
			}
			apply(railLayoutRequest{Op: "move", RID: "a", Before: "b"})
			squadWant(t, d, "b", "a")
			got := d.layout.doc

			// Both stores normalize JSON whitespace and nil slices on encode.
			expected := doc.clone()
			expected.Workspaces[root].Order = []string{"a", "b", "ended"}
			expected.Workspaces[root].Stars = nil
			value := func(v any) any {
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var out any
				if err := json.Unmarshal(raw, &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			if !reflect.DeepEqual(value(got), value(expected)) {
				t.Fatalf("retained fields differ: got %v want %v", value(got), value(expected))
			}

			scope := got.scope(root, facts, false)
			oldRows := []RailRow{{ReplyID: "b", Live: true}, {ReplyID: "a", Live: true}}
			scope.orderRows(oldRows, nil)
			if !slices.Equal(railIDs(oldRows), []string{"a", "b"}) {
				t.Fatal("old star-aware reader differs")
			}

			if !slices.Equal(scope.effectiveSeq(root+string([]byte{0})+root), []string{"a", "b", "ended"}) {
				t.Fatal("old display changed")
			}
			apply(railLayoutRequest{Op: "star", RID: "b"})
			squadWant(t, d, "a", "b")
			restarted := &Daemon{index: d.index, layout: reopenLayoutForTest(t, d)}
			squadWant(t, restarted, "a", "b")

			apply(railLayoutRequest{Op: "unstar", RID: "b"})
			squadWant(t, d, "a", "a")
			apply(railLayoutRequest{Op: "move", RID: "b", Before: "a"})
			squadWant(t, d, "a", "b")

			noOpGen := d.layout.gen
			noOp, err := d.layout.apply(railLayoutRequest{Op: "move", RID: "b", Before: "a"}, facts, true)
			if err != nil || noOp.Changed || d.layout.gen != noOpGen {
				t.Fatalf("no-op wrote: %+v %v", noOp, err)
			}
			answer, err := d.layout.apply(railLayoutRequest{Op: "import", Order: []string{"a", "b"}}, facts, true)
			if err != nil || answer.Reason != layoutNotApplied || answer.Changed {
				t.Fatalf("legacy import %+v %v", answer, err)
			}
			d.squadDirty()
			squadWant(t, d, "a", "b")

			// An old writer can prune without changing new effective order.
			legacy := d.layout.doc.clone()
			legacy.Workspaces[other].Order = append(legacy.Workspaces[other].Order, "gone")
			legacy.Workspaces[other].Stars = append(legacy.Workspaces[other].Stars, "gone")
			replaceLayoutForTest(t, d.layout, legacy)
			apply(railLayoutRequest{Op: "star", RID: "a"})
			apply(railLayoutRequest{Op: "unstar", RID: "a"})
			if slices.Contains(d.layout.doc.Workspaces[other].Order, "gone") ||
				slices.Contains(d.layout.doc.Workspaces[other].Stars, "gone") {
				t.Fatal("legacy prune did not survive reopen")
			}
			squadWant(t, d, "a", "b")
			committed := d.layout.doc
			// Force a real store failure, retaining the committed projection.
			if sqlite {
				if err := d.meta.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				// A directory where the layout file belongs fails the store's
				// read on every platform. (A file blocking its parent reads as
				// ENOTDIR on POSIX but as not-exist on Windows, which the store
				// adopts as an externally deleted layout.)
				d.layout.file = filepath.Join(d.dir, "blocked", "layout.json")
				if err := os.MkdirAll(d.layout.file, 0700); err != nil {
					t.Fatal(err)
				}
			}
			n := 0
			d.SetSquadChanged(func() { n++ })
			answer, err = d.layout.apply(railLayoutRequest{Op: "move", RID: "a", Before: "b"}, facts, true)
			if answer.Changed && err == nil {
				d.squadDirty()
			}
			if err == nil || answer.Changed || n != 0 || d.layout.doc != committed {
				t.Fatalf("failed write published: %+v %v hooks=%d", answer, err, n)
			}
			squadWant(t, d, "a", "b")
		})
	}
}

func TestSquadSerialRootIgnoresParallelToggle(t *testing.T) {
	_, root := worktreeRepo(t)
	d, now := squadFixture(t)
	d.dir = filepath.Join(t.TempDir(), "daemon")
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
	squadPut(d, squadSession("a", root, root, *now))
	squadPut(d, squadSession("b", root, root, now.Add(time.Second)))
	mgr := wsstate.NewManager(d.stateOptions())
	if mgr.ParallelWorktreeMode(root) {
		t.Fatal("expected serial root")
	}
	squadWant(t, d, "b", "a")
	before := d.squad.snap.Load()
	hooks := 0
	d.SetSquadChanged(func() { hooks++ })
	if err := mgr.SetParallelWorktreeMode(root, true); err != nil {
		t.Fatal(err)
	}
	squadWant(t, d, "b", "a")
	if d.squad.snap.Load() != before || hooks != 0 {
		t.Fatal("parallel mode invalidated squad")
	}
	// Even an unrelated invalidation rebuilds the exact same view.
	d.squadDirty()
	squadWant(t, d, "b", "a")
	if !reflect.DeepEqual(before.views, d.squad.snap.Load().views) {
		t.Fatal("parallel mode influenced election")
	}
}

func TestSquadTriggerHooks(t *testing.T) {
	// Keep lock assertions deterministic: a live daemon's background index
	// reader can legitimately hold the mutex during a callback on another goroutine.
	d := workspaceDropDaemon(t)
	d.stats = &streamStats{}
	d.rail.directoryChanged = d.squadDirty
	sd, now := squadFixture(t)
	d.index = sd.index
	d.snapshots = &SnapshotCache{}
	d.railMsgs = newRailMessages()
	root := t.TempDir()
	for _, id := range []string{"livesession", "boardsession"} {
		s := squadSession(id, root, "/bare", *now)
		s.GitCommonDir = filepath.Join(root, "bare-common")
		squadPut(d, s)
		d.sessionChanged(id)
	}
	// Initial registry and layout are ready before observing committed mutations.
	var calls atomic.Int32
	d.SetSquadChanged(func() {
		if !d.squad.mu.TryLock() {
			t.Error("hook under squad mutex")
		} else {
			d.squad.mu.Unlock()
		}
		if !d.layout.mu.TryLock() {
			t.Error("hook under layout mutex")
		} else {
			d.layout.mu.Unlock()
		}
		if !d.index.mu.TryLock() {
			t.Error("hook under index mutex")
		} else {
			d.index.mu.Unlock()
		}
		calls.Add(1)
	})
	// A repeated index notification is suppressed; a relevant edit notifies.
	d.index.mu.Lock()
	entry := d.index.sessions["livesession"]
	session := entry.session
	session.Label = "changed squad label"
	d.index.setSessionLocked(entry, session)
	d.index.mu.Unlock()
	d.sessionChanged("livesession")
	if calls.Load() != 1 {
		t.Fatalf("session trigger: %d", calls.Load())
	}
	d.rail.directoryChanged()
	if calls.Load() != 2 {
		t.Fatalf("directory trigger: %d", calls.Load())
	}
	post := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "http://squad.test"+railLayoutRoute, strings.NewReader(body))
		req.Header.Set("Origin", "http://squad.test")
		w := httptest.NewRecorder()
		d.handleRailLayout(w, req)
		return w.Code
	}
	// A legacy star is a committed layout mutation and has the same hook.
	before := calls.Load()
	if code := post("{\"op\":\"star\",\"rid\":\"boardsession\"}"); code != 200 {
		t.Fatalf("star HTTP %d", code)
	}
	if calls.Load() != before+1 {
		t.Fatalf("layout trigger calls: %d -> %d", before, calls.Load())
	}
	before = calls.Load()
	if code := post("{\"op\":\"star\",\"rid\":\"boardsession\"}"); code != 200 {
		t.Fatalf("no-op HTTP %d", code)
	}
	if calls.Load() != before {
		t.Fatal("no-op layout notified")
	}
	// Refuse a store mutation without changing the already-published document.
	d.layout.mu.Lock()
	if err := os.WriteFile(d.layout.file, []byte("{"), 0600); err != nil {
		d.layout.mu.Unlock()
		t.Fatal(err)
	}
	d.layout.mu.Unlock()
	before = calls.Load()
	if code := post("{\"op\":\"unstar\",\"rid\":\"boardsession\"}"); code != 500 {
		t.Fatalf("failed write HTTP %d", code)
	}
	if calls.Load() != before {
		t.Fatal("failed layout notified")
	}
	d.SetSquadChanged(nil)
}

type stubSquadSessionMetaHost struct {
	*stubAgentMetaHost
	metas map[string]AgentSessionMeta
}

func (h *stubSquadSessionMetaHost) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	meta, ok := h.metas[replyID]
	return meta, ok
}

func TestSquadExcludesVanillaAndHonorsAppliedPrecedence(t *testing.T) {
	root := filepath.Clean("/repo")
	setup := func(t *testing.T, metas map[string]AgentSessionMeta, stars []string, order []string, ids ...string) *Daemon {
		t.Helper()
		d, now := squadFixture(t)
		d.rail = newRailLister(nil, nil, nil)
		d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
		records := map[string]AgentRecordSnapshot{}
		for i, id := range ids {
			records[id] = AgentRecordSnapshot{Lead: true}
			squadPut(d, squadSession(id, root, root, now.Add(time.Duration(i)*time.Second)))
		}
		d.agents = &stubSquadSessionMetaHost{
			stubAgentMetaHost: &stubAgentMetaHost{records: records},
			metas:             metas,
		}
		if len(stars) > 0 || len(order) > 0 {
			d.layout.doc.Workspaces[root] = &railLayoutWS{Order: order, Stars: stars}
		}
		d.squadDirty()
		return d
	}

	t.Run("vanilla_above_wsflow_and_starred_does_not_steal", func(t *testing.T) {
		d := setup(t, map[string]AgentSessionMeta{
			"van":  {Hosted: true, WorkflowModeApplied: "vanilla", WorkflowModeEffective: "vanilla", WorkflowModeActive: "vanilla", WorkflowModeOverride: true},
			"flow": {Hosted: true, WorkflowModeApplied: "wsflow", WorkflowModeEffective: "wsflow", WorkflowModeActive: "wsflow"},
		}, []string{"van"}, []string{"van", "flow"}, "van", "flow")
		squadWant(t, d, "van", "")
		squadWant(t, d, "flow", "flow")
	})

	t.Run("lone_vanilla_lead_elects_none", func(t *testing.T) {
		d := setup(t, map[string]AgentSessionMeta{
			"van": {Hosted: true, WorkflowModeActive: "vanilla", WorkflowModeEffective: "vanilla", WorkflowModeOverride: true},
		}, nil, nil, "van")
		squadWant(t, d, "van", "")
	})

	t.Run("applied_wsflow_stale_to_vanilla_retains_leader_while_never_started_vanilla_excluded", func(t *testing.T) {
		d := setup(t, map[string]AgentSessionMeta{
			"freshvan": {Hosted: true, WorkflowModeEffective: "vanilla", WorkflowModeActive: "vanilla"},
			"stale":    {Hosted: true, WorkflowModeApplied: "wsflow", WorkflowModeEffective: "vanilla", WorkflowModeActive: "wsflow", WorkflowModeStale: true},
		}, []string{"freshvan"}, []string{"freshvan", "stale"}, "freshvan", "stale")
		squadWant(t, d, "freshvan", "")
		squadWant(t, d, "stale", "stale")
	})

	t.Run("active_mode_helper_precedence", func(t *testing.T) {
		d := setup(t, map[string]AgentSessionMeta{
			"fallbackapplied": {Hosted: true, WorkflowModeApplied: "vanilla", WorkflowModeEffective: "wsflow"},
			"fallbackeff":     {Hosted: true, WorkflowModeEffective: "vanilla"},
			"activewins":      {Hosted: true, WorkflowModeActive: "wsflow", WorkflowModeApplied: "vanilla", WorkflowModeEffective: "vanilla"},
		}, nil, nil, "fallbackapplied", "fallbackeff", "activewins")
		squadWant(t, d, "fallbackapplied", "")
		squadWant(t, d, "fallbackeff", "")
		squadWant(t, d, "activewins", "activewins")
	})
}

func TestSquadSessionChangedInvalidatesOnWorkflowModeFlip(t *testing.T) {
	d, now := squadFixture(t)
	root := filepath.Clean("/repo")
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
	squadPut(d, squadSession("first", root, root, *now))
	squadPut(d, squadSession("second", root, root, now.Add(time.Second)))
	host := &stubSquadSessionMetaHost{
		stubAgentMetaHost: &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{
			"first":  {Lead: true},
			"second": {Lead: true},
		}},
		metas: map[string]AgentSessionMeta{
			"first":  {Hosted: true, WorkflowModeActive: "wsflow"},
			"second": {Hosted: true, WorkflowModeActive: "wsflow"},
		},
	}
	d.agents = host
	d.squadSessionChanged("first")
	d.squadSessionChanged("second")
	squadWant(t, d, "first", "first")
	squadWant(t, d, "second", "first")

	var calls atomic.Int32
	d.SetSquadChanged(func() { calls.Add(1) })
	d.squad.dirty.Store(false)

	// No-op check leaves cached projection clean.
	d.squadSessionChanged("first")
	if calls.Load() != 0 || d.squad.dirty.Load() {
		t.Fatalf("unchanged workflow mode dirtied squad: calls=%d dirty=%v", calls.Load(), d.squad.dirty.Load())
	}

	// Flipping first to vanilla marks projection dirty and hands leadership to second.
	host.metas["first"] = AgentSessionMeta{Hosted: true, WorkflowModeActive: "vanilla"}
	d.squadSessionChanged("first")
	if calls.Load() != 1 || !d.squad.dirty.Load() {
		t.Fatalf("wsflow->vanilla did not dirty squad: calls=%d dirty=%v", calls.Load(), d.squad.dirty.Load())
	}
	squadWant(t, d, "first", "")
	squadWant(t, d, "second", "second")

	// Flipping first back to wsflow marks projection dirty and restores leadership.
	calls.Store(0)
	d.squad.dirty.Store(false)
	host.metas["first"] = AgentSessionMeta{Hosted: true, WorkflowModeActive: "wsflow"}
	d.squadSessionChanged("first")
	if calls.Load() != 1 || !d.squad.dirty.Load() {
		t.Fatalf("vanilla->wsflow did not dirty squad: calls=%d dirty=%v", calls.Load(), d.squad.dirty.Load())
	}
	squadWant(t, d, "first", "first")
	squadWant(t, d, "second", "first")
}
