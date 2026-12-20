package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func vgTestFacts() railVirtualFacts {
	return railVirtualFacts{kinds: map[string]railVirtualSessionKind{
		"root":  railVirtualEligible,
		"root2": railVirtualEligible,
		"child": railVirtualChild,
		"ended": railVirtualEnded,
		"un":    railVirtualUnadmitted,
	}}
}

func vgMustApply(t *testing.T, s *railVirtualGroupsStore, req railVirtualGroupsRequest, facts railVirtualFacts, loaded bool, retain func(string) bool) railVirtualGroupsAnswer {
	t.Helper()
	ans, err := s.apply(req, facts, loaded, retain)
	if err != nil {
		t.Fatalf("apply %+v: %v", req, err)
	}
	return ans
}

func vgCreate(t *testing.T, s *railVirtualGroupsStore, name string) string {
	t.Helper()
	ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: name}, vgTestFacts(), false, nil)
	if !ans.Changed || ans.Reason != "" {
		t.Fatalf("create %q = %+v", name, ans)
	}
	snap := s.current()
	return snap.Groups[len(snap.Groups)-1].ID
}

func TestRailVirtualGroupsStoreLifecycleAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s := openRailVirtualGroupsStore(dir)
	defer s.close()
	if snap := s.current(); snap.Err != nil || len(snap.Groups) != 0 || snap.Gen == 0 {
		t.Fatalf("fresh store = %+v, want empty with generation", snap)
	}
	if _, err := os.Stat(filepath.Join(dir, "rail-layout.json")); err == nil {
		t.Fatal("virtual groups must not create rail-layout.json")
	}
	facts := vgTestFacts()
	first := vgCreate(t, s, "  Work  ")
	second := vgCreate(t, s, "Later")
	if !strings.HasPrefix(first, "vg-") || first == second {
		t.Fatalf("ids = %q, %q", first, second)
	}
	if snap := s.current(); snap.Groups[0].Name != "Work" || snap.Groups[1].Name != "Later" {
		t.Fatalf("groups = %+v", snap.Groups)
	}
	// Validation, uniqueness and no-write on unchanged state.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: "work"}, facts, false, nil); ans.Reason != vgDuplicate || ans.Changed {
		t.Fatalf("case-insensitive duplicate = %+v", ans)
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: "   "}, facts, false, nil); ans.Reason != vgName {
		t.Fatalf("blank name = %+v", ans)
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: strings.Repeat("x", 29)}, facts, false, nil); ans.Reason != vgName {
		t.Fatalf("long name = %+v", ans)
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "rename", ID: first, Name: "Work"}, facts, false, nil); ans.Changed || ans.Reason != "" {
		t.Fatalf("unchanged rename = %+v", ans)
	}
	before := s.current().Gen
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root", Group: first}, facts, true, nil); !ans.Changed {
		t.Fatalf("assign = %+v", ans)
	}
	afterAssign := s.current().Gen
	if afterAssign == before {
		t.Fatal("assign did not advance generation")
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root", Group: first}, facts, true, nil); ans.Changed || s.current().Gen != afterAssign {
		t.Fatalf("unchanged assign wrote: %+v", ans)
	}
	for _, tc := range []struct {
		req  railVirtualGroupsRequest
		want string
	}{
		{railVirtualGroupsRequest{Op: "assign", RID: "child", Group: first}, vgChild},
		{railVirtualGroupsRequest{Op: "assign", RID: "ended", Group: first}, vgEnded},
		{railVirtualGroupsRequest{Op: "assign", RID: "un", Group: first}, vgUnadmitted},
		{railVirtualGroupsRequest{Op: "assign", RID: "missing", Group: first}, vgUnknown},
		{railVirtualGroupsRequest{Op: "assign", RID: "root", Group: "nope"}, vgGroup},
		{railVirtualGroupsRequest{Op: "assign", RID: "missing", Group: first}, vgUnknown},
		{railVirtualGroupsRequest{Op: "reorder", ID: first, Before: first}, vgSelf},
		{railVirtualGroupsRequest{Op: "delete", ID: first}, vgConfirm},
	} {
		if ans := vgMustApply(t, s, tc.req, facts, true, nil); ans.Reason != tc.want || ans.Changed {
			t.Errorf("%+v = %+v, want %s", tc.req, ans, tc.want)
		}
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "missing", Group: first}, facts, false, nil); ans.Reason != vgRetry {
		t.Fatalf("unloaded unknown = %+v, want retry", ans)
	}
	// Reorder persists.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "reorder", ID: second, Before: first}, facts, true, nil); !ans.Changed {
		t.Fatalf("reorder = %+v", ans)
	}
	if snap := s.current(); snap.Groups[0].ID != second || snap.Groups[1].ID != first {
		t.Fatalf("order after reorder = %+v", snap.Groups)
	}
	// Delete non-empty with confirm returns roots home.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "delete", ID: first, Confirm: true}, facts, true, nil); !ans.Changed {
		t.Fatalf("confirmed delete = %+v", ans)
	}
	if snap := s.current(); len(snap.Groups) != 1 || snap.Groups[0].ID != second {
		t.Fatalf("after delete = %+v", snap.Groups)
	}
	// Reopen keeps group order and state.
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	reopened := openRailVirtualGroupsStore(dir)
	defer reopened.close()
	if snap := reopened.current(); snap.Err != nil || len(snap.Groups) != 1 || snap.Groups[0].ID != second {
		t.Fatalf("reopened = %+v", snap)
	}
	if ans, err := reopened.apply(railVirtualGroupsRequest{Op: "create", Name: "After Close"}, facts, false, nil); err != nil || !ans.Changed {
		t.Fatalf("reopened create = %+v %v", ans, err)
	}
}

func TestRailVirtualGroupsStoreNewerSchemaRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, railVirtualGroupsFileName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE virtual_groups_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO virtual_groups_meta(key, value) VALUES('schema_version', '99')`,
		`CREATE TABLE virtual_groups (id TEXT PRIMARY KEY, name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO virtual_groups(id, name, position) VALUES('future', 'Future', 0)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s := openRailVirtualGroupsStore(dir)
	defer s.close()
	snap := s.current()
	if snap.Err == nil || len(snap.Groups) != 0 {
		t.Fatalf("newer schema snapshot = %+v", snap)
	}
	ans, err := s.apply(railVirtualGroupsRequest{Op: "create", Name: "X"}, vgTestFacts(), true, nil)
	if err == nil || ans.Reason != vgStore {
		t.Fatalf("newer schema apply = %+v %v, want store refusal", ans, err)
	}
	db, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version string
	if err := db.QueryRow(`SELECT value FROM virtual_groups_meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "99" {
		t.Fatalf("schema_version = %q %v, want preserved 99", version, err)
	}
	var groups int
	if err := db.QueryRow(`SELECT COUNT(*) FROM virtual_groups`).Scan(&groups); err != nil || groups != 1 {
		t.Fatalf("newer groups = %d %v, want preserved 1", groups, err)
	}
}

func TestRailVirtualGroupsStorePreservesUnknownMembersAndPrunesLoaded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, railVirtualGroupsFileName)
	// Seed a valid store with an orphan member referencing an unknown group.
	seed := openRailVirtualGroupsStore(dir)
	keepID := vgCreate(t, seed, "Keep")
	seed.close()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO virtual_group_members(rid, group_id, position) VALUES('orphan-rid', 'future-group', 0)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s := openRailVirtualGroupsStore(dir)
	defer s.close()
	if got := s.current().Groups; len(got) != 1 || got[0].ID != keepID {
		t.Fatalf("loaded groups = %+v", got)
	}
	if orphans := s.doc.withOrphans(); len(orphans["future-group"]) != 1 || orphans["future-group"][0] != "orphan-rid" {
		t.Fatalf("orphans = %+v", orphans)
	}
	// An unrelated write must preserve the unknown member.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "rename", ID: keepID, Name: "Renamed"}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("rename = %+v", ans)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM virtual_group_members WHERE rid='orphan-rid' AND group_id='future-group'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("orphan member after write = %d %v, want 1", n, err)
	}
	// Loaded prune removes unknown members only when retain says no.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root", Group: keepID}, vgTestFacts(), true, func(rid string) bool { return rid == "orphan-rid" }); !ans.Changed {
		t.Fatalf("assign retain = %+v", ans)
	}
	if orphans := s.doc.withOrphans(); len(orphans["future-group"]) != 1 {
		t.Fatalf("retain dropped orphan: %+v", orphans)
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root2", Group: keepID}, vgTestFacts(), true, func(string) bool { return false }); !ans.Changed {
		t.Fatalf("assign prune = %+v", ans)
	}
	if orphans := s.doc.withOrphans(); len(orphans) != 0 {
		t.Fatalf("authoritative prune kept orphan: %+v", orphans)
	}
	// Known ended/dormant member survives a loaded write.
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "ended", Group: keepID}, vgTestFacts(), false, nil); ans.Reason != vgEnded {
		t.Fatalf("assign ended = %+v", ans)
	}
	// Insert dormant assignment directly and verify it survives a loaded prune.
	s.close()
	db, _ = sql.Open("sqlite", wssqlite.FileURI(path))
	if _, err := db.Exec(`INSERT INTO virtual_group_members(rid, group_id, position) VALUES('ended', ?, 9)`, keepID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s2 := openRailVirtualGroupsStore(dir)
	defer s2.close()
	if ans := vgMustApply(t, s2, railVirtualGroupsRequest{Op: "rename", ID: keepID, Name: "Still"}, vgTestFacts(), true, func(string) bool { return false }); !ans.Changed {
		t.Fatalf("rename with dormant = %+v", ans)
	}
	group := s2.current().Groups[0]
	found := false
	for _, rid := range group.Members {
		if rid == "ended" {
			found = true
		}
	}
	if !found {
		t.Fatalf("dormant ended assignment pruned: %+v", group.Members)
	}
}

func TestRailVirtualGroupsDeltaWrites(t *testing.T) {
	s := openRailVirtualGroupsStore(t.TempDir())
	defer s.close()
	g1 := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: "One"}, vgTestFacts(), false, nil)
	if !g1.Changed {
		t.Fatalf("create one = %+v", g1)
	}
	g2 := vgMustApply(t, s, railVirtualGroupsRequest{Op: "create", Name: "Two"}, vgTestFacts(), false, nil)
	if !g2.Changed {
		t.Fatalf("create two = %+v", g2)
	}
	snap := s.current()
	id1, id2 := snap.Groups[0].ID, snap.Groups[1].ID
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root", Group: id1}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("assign root = %+v", ans)
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root2", Group: id2}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("assign root2 = %+v", ans)
	}
	for _, stmt := range []string{
		`CREATE TABLE audit_groups(op TEXT, id TEXT)`,
		`CREATE TABLE audit_members(op TEXT, rid TEXT)`,
		`CREATE TRIGGER audit_groups_i AFTER INSERT ON virtual_groups BEGIN INSERT INTO audit_groups VALUES('i', NEW.id); END`,
		`CREATE TRIGGER audit_groups_u AFTER UPDATE ON virtual_groups BEGIN INSERT INTO audit_groups VALUES('u', NEW.id); END`,
		`CREATE TRIGGER audit_groups_d AFTER DELETE ON virtual_groups BEGIN INSERT INTO audit_groups VALUES('d', OLD.id); END`,
		`CREATE TRIGGER audit_members_i AFTER INSERT ON virtual_group_members BEGIN INSERT INTO audit_members VALUES('i', NEW.rid); END`,
		`CREATE TRIGGER audit_members_u AFTER UPDATE ON virtual_group_members BEGIN INSERT INTO audit_members VALUES('u', NEW.rid); END`,
		`CREATE TRIGGER audit_members_d AFTER DELETE ON virtual_group_members BEGIN INSERT INTO audit_members VALUES('d', OLD.rid); END`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	audit := func() ([]string, []string) {
		t.Helper()
		var groups, members []string
		rows, err := s.db.Query(`SELECT op || ':' || id FROM audit_groups ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			groups = append(groups, v)
		}
		rows.Close()
		rows, err = s.db.Query(`SELECT op || ':' || rid FROM audit_members ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			members = append(members, v)
		}
		rows.Close()
		return groups, members
	}
	clear := func() {
		if _, err := s.db.Exec(`DELETE FROM audit_groups; DELETE FROM audit_members`); err != nil {
			t.Fatal(err)
		}
	}
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "rename", ID: id1, Name: "Renamed"}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("rename = %+v", ans)
	}
	groups, members := audit()
	if strings.Join(groups, ",") != "u:"+id1 || len(members) != 0 {
		t.Fatalf("rename wrote groups=%v members=%v, want only u:%s", groups, members, id1)
	}
	clear()
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "unassign", RID: "root"}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("unassign = %+v", ans)
	}
	groups, members = audit()
	if len(groups) != 0 || strings.Join(members, ",") != "d:root" {
		t.Fatalf("unassign wrote groups=%v members=%v, want only d:root", groups, members)
	}
	clear()
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "assign", RID: "root", Group: id1}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("reassign = %+v", ans)
	}
	groups, members = audit()
	if len(groups) != 0 || strings.Join(members, ",") != "i:root" {
		t.Fatalf("reassign wrote groups=%v members=%v, want only i:root", groups, members)
	}
	clear()
	if ans := vgMustApply(t, s, railVirtualGroupsRequest{Op: "delete", ID: id1, Confirm: true}, vgTestFacts(), false, nil); !ans.Changed {
		t.Fatalf("delete = %+v", ans)
	}
	groups, members = audit()
	// Deleting the first group shifts the surviving group's position, so only
	// that row and the deleted group/member are written.
	if strings.Join(groups, ",") != "u:"+id2+",d:"+id1 || strings.Join(members, ",") != "d:root" {
		t.Fatalf("delete wrote groups=%v members=%v", groups, members)
	}
}

func TestRailVirtualGroupsRetainFencesInFlightInvalidation(t *testing.T) {
	const deletedID = "deletedarchived"
	const controlID = "controlarchived"
	const liveID = "liveroot"
	dir := t.TempDir()
	meta, snap := openTestMetaStore(t, dir)
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta})
	t.Cleanup(idx.Close)
	layout := openRailLayoutStoreFromMeta(dir, meta, snap)
	d := &Daemon{dir: dir, meta: meta, index: idx, layout: layout, log: io.Discard}
	a := newSessionArchive(d)
	d.archive = a
	ctx := context.Background()
	rows := []wsmeta.CatalogRow{
		{ReplyID: deletedID, Location: wsmeta.ArchiveArchived, BucketDate: "20261211", DateSource: "test"},
		{ReplyID: controlID, Location: wsmeta.ArchiveArchived, BucketDate: "20261211", DateSource: "test"},
	}
	if err := meta.CatalogPutBatch(ctx, rows, &wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}); err != nil {
		t.Fatalf("seed archive catalog: %v", err)
	}
	idx.Refresh()
	if !idx.Loaded() {
		t.Fatal("index did not load")
	}
	store := openRailVirtualGroupsStore(dir)
	d.virtualGroups = store
	t.Cleanup(func() { _ = store.close() })
	setupFacts := railVirtualFacts{kinds: map[string]railVirtualSessionKind{
		liveID:    railVirtualEligible,
		deletedID: railVirtualEligible,
		controlID: railVirtualEligible,
	}}
	if ans := vgMustApply(t, store, railVirtualGroupsRequest{Op: "create", Name: "Group"}, setupFacts, false, nil); !ans.Changed {
		t.Fatalf("create group = %+v", ans)
	}
	gid := store.current().Groups[0].ID
	for _, rid := range []string{deletedID, controlID} {
		if ans := vgMustApply(t, store, railVirtualGroupsRequest{Op: "assign", RID: rid, Group: gid}, setupFacts, false, nil); !ans.Changed {
			t.Fatalf("assign %s = %+v", rid, ans)
		}
	}
	pruneFacts := railVirtualFacts{kinds: map[string]railVirtualSessionKind{liveID: railVirtualEligible}}

	started, release := make(chan struct{}), make(chan struct{})
	var startedOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	d.virtualRetain.beforePublish = func() {
		startedOnce.Do(func() { close(started) })
		<-release
	}
	type opResult struct {
		ans railVirtualGroupsAnswer
		err error
	}
	racing := make(chan opResult, 1)
	go func() {
		retain := d.railVirtualGroupRetain(pruneFacts)
		ans, err := store.apply(railVirtualGroupsRequest{Op: "rename", ID: gid, Name: "Racing"}, pruneFacts, true, retain)
		racing <- opResult{ans: ans, err: err}
	}()
	wstestutil.WaitSignal(t, "catalog lookup to return before cache publication", started)
	if err := idx.purge(deletedID); err != nil {
		t.Fatalf("purge %s: %v", deletedID, err)
	}
	unblock()
	res, ok := wstestutil.WaitSignalOr(t, "racing virtual group operation", nil, racing)
	if !ok || res.err != nil || !res.ans.Changed {
		t.Fatalf("racing operation = %+v ok=%v", res, ok)
	}
	d.virtualRetain.beforePublish = nil

	// A subsequent loaded-index operation re-reads the invalidated ID while the
	// extant dormant archived control stays cached and retained.
	fresh := d.railVirtualGroupRetain(pruneFacts)
	next, err := store.apply(railVirtualGroupsRequest{Op: "assign", RID: liveID, Group: gid}, pruneFacts, true, fresh)
	if err != nil || !next.Changed {
		t.Fatalf("subsequent operation = %+v, err=%v", next, err)
	}
	members := store.current().Groups[0].Members
	hasDeleted, hasControl := false, false
	for _, rid := range members {
		if rid == deletedID {
			hasDeleted = true
		}
		if rid == controlID {
			hasControl = true
		}
	}
	if hasDeleted {
		t.Fatalf("deleted ID survived prune: %v", members)
	}
	if !hasControl {
		t.Fatalf("dormant archived control was pruned: %v", members)
	}

	// Fence state stays bounded: completed lookups and later invalidations of
	// non-in-flight IDs leave no per-ID entries behind.
	a.noteCatalogWrite(deletedID, controlID, "unrelateddormant")
	d.virtualRetain.mu.Lock()
	fences := len(d.virtualRetain.fences)
	d.virtualRetain.mu.Unlock()
	if fences != 0 {
		t.Fatalf("fence entries leaked: %d", fences)
	}
}

func TestRailVirtualGroupsStoreConcurrentOps(t *testing.T) {
	s := openRailVirtualGroupsStore(t.TempDir())
	defer s.close()
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ans, err := s.apply(railVirtualGroupsRequest{Op: "create", Name: "G" + string(rune('A'+i))}, vgTestFacts(), false, nil)
			if err != nil || !ans.Changed {
				errs <- "create failed"
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	if len(s.current().Groups) != 8 {
		t.Fatalf("groups = %d, want 8", len(s.current().Groups))
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.apply(railVirtualGroupsRequest{Op: "create", Name: "Closed"}, vgTestFacts(), false, nil); err == nil {
		t.Fatal("apply after close succeeded")
	}
}

func TestRailVirtualGroupsProjectionAndRender(t *testing.T) {
	child := RailRow{ReplyID: "pc1", Live: true}
	view := RailView{Workspaces: []RailWorkspace{
		{Name: "plain", Path: "/w/plain", Stored: true, Sessions: []RailRow{
			{ReplyID: "p1", Live: true, Children: []RailRow{child}},
			{ReplyID: "p2", Live: true},
		}, Ended: []RailRow{{ReplyID: "pe"}}},
		{Name: "repo", Path: "/w/repo", Repo: true, Stored: true, Worktrees: []RailWorktree{
			{Path: "/w/repo", Root: true, Branch: "main", Sessions: []RailRow{{ReplyID: "r1", Live: true}}},
			{Path: "/w/wt", Folder: "wt", Detached: true, Sessions: []RailRow{{ReplyID: "w1", Live: true}}},
			{Path: "/w/un", Admission: "pending", Sessions: []RailRow{{ReplyID: "u1", Live: true}}},
		}},
		{Name: "only", Path: "/w/only", Stored: true, Sessions: []RailRow{{ReplyID: "o1", Live: true}}},
	}}
	snap := railVirtualGroupsSnapshot{Gen: 42, Groups: []*railVirtualGroup{
		{ID: "g1", Name: "One", Position: 0, Members: []string{"p1", "r1", "w1", "pe", "u1", "missing"}},
		{ID: "g2", Name: "Only", Position: 1, Members: []string{"o1"}},
	}}
	projectRailVirtualGroups(&view, snap, true)
	plain, repo, only := &view.Workspaces[0], &view.Workspaces[1], &view.Workspaces[2]
	p1 := &plain.Sessions[0]
	if p1.OriginFolder != "plain" || p1.OriginPath != "/w/plain" || p1.OriginBranch != "" || p1.OriginTooltip != "/w/plain" || p1.VirtualGroup != "g1" || !p1.VirtualEligible {
		t.Fatalf("plain origin/group = %+v", p1)
	}
	if plain.VirtualAllAssigned || plain.VirtualAssigned != 1 || plain.VirtualLiveRoots != 2 {
		t.Fatalf("plain stats = assigned %d live %d all %v", plain.VirtualAssigned, plain.VirtualLiveRoots, plain.VirtualAllAssigned)
	}
	r1 := &repo.Worktrees[0].Sessions[0]
	if r1.OriginFolder != "repo" || r1.OriginPath != "/w/repo" || r1.OriginBranch != "main" || r1.OriginTooltip != "/w/repo | main" || r1.VirtualGroup != "g1" {
		t.Fatalf("repo origin = %+v", r1)
	}
	w1 := &repo.Worktrees[1].Sessions[0]
	if w1.OriginBranch != "" || w1.OriginTooltip != "/w/repo" || w1.VirtualGroup != "g1" {
		t.Fatalf("detached origin = %+v", w1)
	}
	if u1 := &repo.Worktrees[2].Sessions[0]; u1.VirtualEligible || u1.VirtualGroup != "" {
		t.Fatalf("unadmitted marked eligible: %+v", u1)
	}
	if !only.VirtualAllAssigned || only.VirtualAssigned != 1 || only.VirtualLiveRoots != 1 {
		t.Fatalf("only stats = %+v", only)
	}
	if len(view.VirtualGroups) != 2 || view.VirtualGroups[0].Count != 3 {
		t.Fatalf("virtual groups = %+v", view.VirtualGroups)
	}
	ids := []string{}
	for _, r := range view.VirtualGroups[0].Rows {
		ids = append(ids, r.ReplyID)
		if r.ReplyID == "p1" && len(r.Children) != 1 {
			t.Fatal("assigned root lost children")
		}
	}
	if strings.Join(ids, ",") != "p1,r1,w1" {
		t.Fatalf("virtual rows = %v, want live admitted roots only", ids)
	}
	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(region.HTML)
	for _, want := range []string{
		`data-vgen="42"`, `data-vzone`, `data-vgroup="g1"`, `class="vrow`, `data-vrid="p1"`,
		`data-vfolder="plain"`, `data-vorigin="/w/plain"`, `data-vfolder="repo"`, `data-vbranch="main"`,
		`data-vorigin="/w/repo | main"`, `data-vreturn="p1"`, `aria-label="Hold to return to the physical workspace"`,
		`class="holdbtn"`, `class="ws-note"`, `Assigned to virtual groups`,
		`class="rref vtoggle"`, `data-vtoggle`, `aria-pressed="false"`, `href="#i-tag"`,
		`<span class="drgrip" data-vdrag data-drag="1"`, `data-vsep`, `class="vzone-intro"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("render lacks %s", want)
		}
	}
	introStart := strings.Index(html, `<div class="vzone-intro">`)
	addStart := strings.Index(html, `data-vgroup-add`)
	if introStart < 0 || addStart < 0 {
		t.Error("render lacks the virtual zone intro or add-group control")
	} else if introEnd := strings.Index(html[introStart:], "</div>"); introEnd < 0 || addStart > introStart+introEnd {
		t.Error("add-group control is not inside .vzone-intro")
	}
	if strings.Contains(html, "vg-hint") || strings.Contains(html, "rtog-off") || strings.Contains(html, "rtog-on") {
		t.Error("obsolete virtual toggle or hint markup rendered")
	}
	// Virtual rows render a stable shell carrying only identity and group;
	// live presentation is mirrored from the canonical physical row client-side
	// so physical keyed updates do not invalidate the virtual shell.
	if strings.Contains(html, `class="vrow" data-vrid="w1" data-vgroup="g1"`) == false {
		t.Error("detached virtual row lost its stable shell")
	}
	if strings.Contains(html, `data-vrid="w1" data-vgroup="g1" data-veligible=`) || strings.Contains(html, `data-vrid="w1" data-vgroup="g1" data-vfolder=`) {
		t.Error("virtual row shell serialized dynamic physical state")
	}
	if strings.Contains(html, `data-vrid="u1"`) || strings.Contains(html, `data-vrid="pe"`) || strings.Contains(html, `data-vrid="missing"`) {
		t.Error("ineligible or dormant row rendered in virtual zone")
	}
	if strings.Contains(html, `data-vgroup="g1"><span class="lbl">`) {
		t.Error("return control must stay icon-only")
	}
	// Physical row for assigned root carries data-vgroup; child has no assignment target.
	if !strings.Contains(html, `data-veligible="1" data-vfolder="plain" data-vpath="/w/plain" data-vbranch="" data-vorigin="/w/plain" data-vgroup="g1"`) {
		t.Error("physical assigned root lacks virtual attributes")
	}
	// Virtual generation in the shell forces full region swaps; physical keyed
	// row updates with the same generation keep the keyed rail-rows path.
	first := splitRailRows(html)
	view2 := view
	view2.VirtualGen = 43
	region2, err := renderRailRegion(view2, "en")
	if err != nil {
		t.Fatal(err)
	}
	state := keyedRowState{name: regionRail, previous: first}
	if name, _ := state.event(region2, splitRailRows(string(region2.HTML))); name != "region" {
		t.Fatalf("virtual generation change event = %s, want full region", name)
	}
	view3 := view
	view3.Workspaces = append([]RailWorkspace(nil), view.Workspaces...)
	view3.Workspaces[0].Sessions = append([]RailRow(nil), view.Workspaces[0].Sessions...)
	view3.Workspaces[0].Sessions[1].Message = "changed physical row"
	region3, err := renderRailRegion(view3, "en")
	if err != nil {
		t.Fatal(err)
	}
	state3 := keyedRowState{name: regionRail, previous: splitRailRows(html)}
	if name, _ := state3.event(region3, splitRailRows(string(region3.HTML))); name != "rail-rows" {
		t.Fatalf("physical row update event = %s, want rail-rows", name)
	}
	// A virtual row's dynamic presentation mirrors the canonical physical row,
	// so a busy/label update on that physical row leaves the virtual shell
	// byte-identical and arrives as a keyed rail-rows delta.
	view4 := view
	view4.Workspaces = append([]RailWorkspace(nil), view.Workspaces...)
	view4.Workspaces[1] = view.Workspaces[1]
	view4.Workspaces[1].Worktrees = append([]RailWorktree(nil), view.Workspaces[1].Worktrees...)
	view4.Workspaces[1].Worktrees[0].Sessions = append([]RailRow(nil), view.Workspaces[1].Worktrees[0].Sessions...)
	view4.Workspaces[1].Worktrees[0].Sessions[0].Busy = true
	view4.Workspaces[1].Worktrees[0].Sessions[0].Message = "virtual row changed"
	region4, err := renderRailRegion(view4, "en")
	if err != nil {
		t.Fatal(err)
	}
	next4 := splitRailRows(string(region4.HTML))
	if next4 == nil {
		t.Fatal("render4 did not split")
	}
	prev4 := splitRailRows(html)
	if strings.Join(next4.shell, "") != strings.Join(prev4.shell, "") {
		t.Fatal("virtual row physical-state update changed the rail shell")
	}
	state4 := keyedRowState{name: regionRail, previous: prev4}
	name4, ev4 := state4.event(region4, next4)
	if name4 != "rail-rows" {
		t.Fatalf("virtual physical-row update event = %s, want rail-rows", name4)
	}
	if delta, ok := ev4.(keyedRowsEvent); !ok || len(delta.Rows) == 0 || delta.Rows[0].Key != "r1" {
		t.Fatalf("virtual physical-row delta = %#v, want nonempty r1 row", ev4)
	}
}

func TestRailVirtualGroupsIgnoreMigrationReservedRows(t *testing.T) {
	bridge := &fakeSessionMigrationJobs{}
	d := &Daemon{sessionMigration: bridge}

	t.Run("plain", func(t *testing.T) {
		view := RailView{Workspaces: []RailWorkspace{{
			Name: "plain", Path: "/w/plain", Stored: true,
			Sessions: []RailRow{
				{ReplyID: "p1", Live: true, Lifecycle: SessionActiveOn},
				{ReplyID: "movesrc", Live: true, Lifecycle: SessionActiveOn},
				{ReplyID: "movedst", Live: true, Lifecycle: SessionActiveOn},
			},
		}}}
		bridge.setViews(
			SessionMigrationView{JobID: "job-p", SourceReplyID: "psrc", ReplyID: "pres", Root: "/w/plain", Label: "Preparing", Status: MigrationPreparing, Mode: MigrationClone},
			SessionMigrationView{JobID: "job-m", SourceReplyID: "movesrc", ReplyID: "movedst", Root: "/w/plain", Status: MigrationSummarizing, Mode: MigrationMove},
		)
		d.overlaySessionMigrations(&view)
		f := railVirtualFactsOf(view, true)
		if f.kind("pres") != railVirtualUnknown || f.known("pres") {
			t.Fatalf("reserved row facts = %v known=%v, want unknown", f.kind("pres"), f.known("pres"))
		}
		for _, rid := range []string{"p1", "movesrc", "movedst"} {
			if f.kind(rid) != railVirtualEligible {
				t.Fatalf("%s facts = %v, want eligible", rid, f.kind(rid))
			}
		}
		snap := railVirtualGroupsSnapshot{Gen: 7, Groups: []*railVirtualGroup{{
			ID: "g1", Name: "One", Position: 0, Members: []string{"p1", "movesrc", "movedst", "pres"},
		}}}
		projectRailVirtualGroups(&view, snap, true)
		plain := &view.Workspaces[0]
		var reserved *RailRow
		for i := range plain.Sessions {
			switch plain.Sessions[i].ReplyID {
			case "pres":
				reserved = &plain.Sessions[i]
			case "movesrc", "movedst":
				if plain.Sessions[i].MigrationReserved {
					t.Fatalf("real row %s marked reserved: %+v", plain.Sessions[i].ReplyID, plain.Sessions[i])
				}
			}
		}
		if reserved == nil {
			t.Fatal("preparing reserved row disappeared from physical workspace")
		}
		if !reserved.MigrationReserved || reserved.VirtualEligible || reserved.VirtualGroup != "" || reserved.OriginFolder != "" || reserved.OriginPath != "" || reserved.OriginBranch != "" || reserved.OriginTooltip != "" {
			t.Fatalf("reserved row gained live/virtual metadata: %+v", *reserved)
		}
		if plain.VirtualLiveRoots != 3 || plain.VirtualAssigned != 3 || plain.VirtualAllAssigned {
			t.Fatalf("plain stats = live %d assigned %d all %v", plain.VirtualLiveRoots, plain.VirtualAssigned, plain.VirtualAllAssigned)
		}
		if len(view.VirtualGroups) != 1 || view.VirtualGroups[0].Count != 3 {
			t.Fatalf("virtual groups = %+v", view.VirtualGroups)
		}
		for _, r := range view.VirtualGroups[0].Rows {
			if r.ReplyID == "pres" {
				t.Fatal("reserved row rendered in virtual group")
			}
		}
		html := migrationRenderRail(t, view)
		if strings.Count(html, `data-rid="pres"`) != 1 {
			t.Fatalf("preparing row rendered %d times, want once:\n%s", strings.Count(html, `data-rid="pres"`), html)
		}
		reservedHTML, ok := migrationRowHTML(html, "pres")
		if !ok || !strings.Contains(reservedHTML, `data-migration-status="preparing"`) || strings.Contains(reservedHTML, "data-veligible") || strings.Contains(reservedHTML, "data-vgroup") {
			t.Fatalf("reserved row markup = ok %v:\n%s", ok, reservedHTML)
		}
		if strings.Contains(html, "data-vallassigned") || strings.Contains(html, `rail.virtual.assigned_placeholder`) || strings.Contains(html, `class="ws-note"`) {
			t.Fatalf("assigned placeholder emitted beside preparing row:\n%s", html)
		}
	})

	t.Run("repo", func(t *testing.T) {
		view := RailView{Workspaces: []RailWorkspace{{
			Name: "repo", Path: "/w/repo", Repo: true, Stored: true,
			Worktrees: []RailWorktree{
				{Path: "/w/repo", Root: true, Branch: "main", Sessions: []RailRow{{ReplyID: "r1", Live: true, Lifecycle: SessionActiveOn}}},
				{Path: "/w/wt", Folder: "wt", Branch: "feat", Sessions: []RailRow{{ReplyID: "r2", Live: true, Lifecycle: SessionActiveOn}}},
			},
		}}}
		bridge.setViews(SessionMigrationView{JobID: "job-r", SourceReplyID: "r1", ReplyID: "rres", Root: "/w/repo", Label: "Preparing R", Status: MigrationPreparing, Mode: MigrationClone})
		d.overlaySessionMigrations(&view)
		f := railVirtualFactsOf(view, true)
		if f.kind("rres") != railVirtualUnknown || f.known("rres") {
			t.Fatalf("reserved worktree row facts = %v known=%v, want unknown", f.kind("rres"), f.known("rres"))
		}
		if f.kind("r1") != railVirtualEligible || f.kind("r2") != railVirtualEligible {
			t.Fatalf("real worktree facts = r1 %v r2 %v", f.kind("r1"), f.kind("r2"))
		}
		snap := railVirtualGroupsSnapshot{Gen: 8, Groups: []*railVirtualGroup{{
			ID: "g1", Name: "One", Position: 0, Members: []string{"r1", "r2", "rres"},
		}}}
		projectRailVirtualGroups(&view, snap, true)
		repo := &view.Workspaces[0]
		rootWT, otherWT := &repo.Worktrees[0], &repo.Worktrees[1]
		var reserved *RailRow
		for i := range rootWT.Sessions {
			if rootWT.Sessions[i].ReplyID == "rres" {
				reserved = &rootWT.Sessions[i]
			}
		}
		if reserved == nil {
			t.Fatal("preparing reserved row disappeared from physical worktree")
		}
		if !reserved.MigrationReserved || reserved.VirtualEligible || reserved.VirtualGroup != "" || reserved.OriginFolder != "" || reserved.OriginPath != "" || reserved.OriginBranch != "" || reserved.OriginTooltip != "" {
			t.Fatalf("reserved worktree row gained live/virtual metadata: %+v", *reserved)
		}
		if rootWT.VirtualLiveRoots != 1 || rootWT.VirtualAssigned != 1 || rootWT.VirtualAllAssigned {
			t.Fatalf("root worktree stats = live %d assigned %d all %v", rootWT.VirtualLiveRoots, rootWT.VirtualAssigned, rootWT.VirtualAllAssigned)
		}
		if otherWT.VirtualLiveRoots != 1 || otherWT.VirtualAssigned != 1 || !otherWT.VirtualAllAssigned {
			t.Fatalf("other worktree stats = live %d assigned %d all %v", otherWT.VirtualLiveRoots, otherWT.VirtualAssigned, otherWT.VirtualAllAssigned)
		}
		if repo.VirtualLiveRoots != 2 || repo.VirtualAssigned != 2 || repo.VirtualAllAssigned {
			t.Fatalf("repo stats = live %d assigned %d all %v", repo.VirtualLiveRoots, repo.VirtualAssigned, repo.VirtualAllAssigned)
		}
		if len(view.VirtualGroups) != 1 || view.VirtualGroups[0].Count != 2 {
			t.Fatalf("virtual groups = %+v", view.VirtualGroups)
		}
		html := migrationRenderRail(t, view)
		if strings.Count(html, `data-rid="rres"`) != 1 || strings.Contains(html, `data-g="/w/repo" data-vlive="1" data-vassigned="1" data-vallassigned="1"`) {
			t.Fatalf("root worktree placeholder/markup hid preparing row:\n%s", html)
		}
		if !strings.Contains(html, `data-g="/w/wt" data-vlive="1" data-vassigned="1" data-vallassigned="1"`) {
			t.Fatalf("other fully assigned worktree lost placeholder:\n%s", html)
		}
		reservedHTML, ok := migrationRowHTML(html, "rres")
		if !ok || !strings.Contains(reservedHTML, `data-migration-status="preparing"`) || strings.Contains(reservedHTML, "data-veligible") || strings.Contains(reservedHTML, "data-vgroup") {
			t.Fatalf("reserved worktree row markup = ok %v:\n%s", ok, reservedHTML)
		}
	})
}

func TestRailVirtualGroupsRoute(t *testing.T) {
	f := startPageFixture(t, withWorkspaces(t))
	if _, err := f.d.workspaces.add(f.project, false); err != nil {
		t.Fatal(err)
	}
	base := f.base + railVirtualGroupsRoute
	post := func(body string) (int, railVirtualGroupsReply) {
		t.Helper()
		code, _, raw := postJSON(t, base, f.base, body)
		var reply railVirtualGroupsReply
		if strings.HasPrefix(raw, "{") {
			if err := json.Unmarshal([]byte(raw), &reply); err != nil {
				t.Fatalf("POST %s = %d %q: %v", body, code, raw, err)
			}
		}
		return code, reply
	}
	// Method and origin guards.
	if code, _ := get(t, base); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET route = %d, want 405", code)
	}
	if code, _, _ := postJSON(t, base, "http://evil.example", `{"op":"create","name":"X"}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d, want 403", code)
	}
	// Body cap.
	if code, _, _ := postJSON(t, base, f.base, `{"op":"create","name":"`+strings.Repeat("a", railVirtualGroupsBodyLimit+10)+`"}`); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413", code)
	}
	if code, reply := post(`{bad json`); code != http.StatusBadRequest || reply.Reason != vgInvalid {
		t.Fatalf("malformed json = %d %+v", code, reply)
	}
	if code, reply := post(`{"op":"create","name":"  "}`); code != http.StatusConflict || reply.Reason != vgName {
		t.Fatalf("bad name = %d %+v", code, reply)
	}
	stampBefore := func() string { s, _ := f.d.railPageSource("en", "").stamp(refreshInputs{}); return s }
	before := stampBefore()
	code, created := post(`{"op":"create","name":"  Alpha  "}`)
	if code != http.StatusOK || !created.Applied || created.Gen == 0 {
		t.Fatalf("create = %d %+v", code, created)
	}
	snap := f.d.virtualGroups.current()
	if len(snap.Groups) != 1 || snap.Groups[0].Name != "Alpha" {
		t.Fatalf("stored groups = %+v", snap.Groups)
	}
	gid := snap.Groups[0].ID
	if code, reply := post(`{"op":"create","name":"alpha"}`); code != http.StatusConflict || reply.Reason != vgDuplicate {
		t.Fatalf("duplicate = %d %+v", code, reply)
	}
	if stampBefore() == before {
		t.Fatal("virtual change did not move rail source stamp")
	}
	code, assigned := post(`{"op":"assign","rid":"livesession","group":"` + gid + `"}`)
	if code != http.StatusOK || !assigned.Applied {
		t.Fatalf("assign = %d %+v", code, assigned)
	}
	if code, reply := post(`{"op":"assign","rid":"nosuch","group":"` + gid + `"}`); code != http.StatusConflict || reply.Reason != vgUnknown {
		t.Fatalf("unknown assign = %d %+v", code, reply)
	}
	if code, reply := post(`{"op":"delete","id":"` + gid + `"}`); code != http.StatusConflict || reply.Reason != vgConfirm {
		t.Fatalf("delete without confirm = %d %+v", code, reply)
	}
	code, deleted := post(`{"op":"delete","id":"` + gid + `","confirm":true}`)
	if code != http.StatusOK || !deleted.Applied {
		t.Fatalf("delete confirm = %d %+v", code, deleted)
	}
	if got := f.d.virtualGroups.current().Groups; len(got) != 0 {
		t.Fatalf("groups after delete = %+v", got)
	}
	// Direct handler guard when the store is absent.
	d := &Daemon{log: io.Discard}
	rec := &testResponseWriter{header: http.Header{}}
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/rail/virtual-groups", strings.NewReader(`{"op":"create","name":"X"}`))
	req.Host = "127.0.0.1"
	req.Header.Set("Origin", "http://127.0.0.1")
	d.handleRailVirtualGroups(rec, req)
	if rec.code != http.StatusInternalServerError {
		t.Fatalf("nil store route = %d, want 500", rec.code)
	}
}

type testResponseWriter struct {
	header http.Header
	code   int
	body   []byte
}

func (w *testResponseWriter) Header() http.Header  { return w.header }
func (w *testResponseWriter) WriteHeader(code int) { w.code = code }
func (w *testResponseWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	w.body = append(w.body, p...)
	return len(p), nil
}
