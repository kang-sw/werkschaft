package wsdashboard

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// lockPathFixture serves hierarchy evidence from RAM only; any file, Git, or
// lifecycle probe fails the test.
func lockPathFixture(t *testing.T) (*Daemon, *wslockview.Projector, *stubAgentMetaHost) {
	t.Helper()
	d, p, _, _ := lockHistoryFixture(t)
	d.dir = t.TempDir()
	d.snapshots = &SnapshotCache{}
	d.snapshots.load = func(string) (parsedSnapshot, error) {
		t.Fatal("lock hierarchy read a snapshot file")
		return parsedSnapshot{}, nil
	}
	d.index = &Index{opts: IndexOptions{Now: time.Now, ClosedAt: func(string) string { t.Fatal("lock hierarchy evaluated lifecycle"); return "" }}, sessions: map[string]*indexEntry{}}
	d.rail = &railLister{repos: map[string]railRepo{filepath.Clean("/work/devenv"): {Read: true, Entries: []railWorktreeEntry{
		{Path: filepath.Clean("/work/devenv"), Branch: "develop"},
		{Path: filepath.Clean("/work/wt-a"), Branch: "impl/feature-x"},
		{Path: filepath.Clean("/work/wt-detached"), Branch: "old", Detached: true},
	}}}}
	d.rail.read = func(string, []Registration) (RepoWorktrees, error) {
		t.Fatal("lock hierarchy scheduled Git")
		return RepoWorktrees{}, nil
	}
	host := &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{}}
	d.agents = host
	return d, p, host
}

func (d *Daemon) addLockPathSession(id, project, parent, label string) {
	reg := Registration{ReplyID: id, Project: filepath.Clean(project), GitCommonDir: "/work/devenv/.git", Branch: "impl/feature-x", ParentReplyID: parent}
	d.index.sessions[id] = &indexEntry{session: Session{Registration: reg, Label: label}}
	d.index.publishRowsForTest()
}

func TestLockSessionPathDirectLeadAcrossLists(t *testing.T) {
	d, p, _ := lockPathFixture(t)
	d.addLockPathSession("lead", "/work/wt-a", "", "Lead A")
	running, queued, done := uuid.NewString(), uuid.NewString(), uuid.NewString()
	p.Track(running, execjob.LockMeta{ExecID: "exec_run", Owner: "lead", Lane: "heavy", Profile: "builder"})
	if err := p.Wake(wslockview.WakeMeta{Domain: running, Lane: "heavy", Profile: "builder", Event: "running", Remote: json.RawMessage(`{"state":"running","holder":{"pid":7}}`)}); err != nil {
		t.Fatal(err)
	}
	p.Track(queued, execjob.LockMeta{ExecID: "exec_q", Owner: "lead", Lane: "heavy", Profile: "builder"})
	if err := p.Wake(wslockview.WakeMeta{Domain: queued, Lane: "heavy", Profile: "builder", Event: "queued", Remote: json.RawMessage(`{"state":"queued","position":1}`)}); err != nil {
		t.Fatal(err)
	}
	d.RecordLockFinished(execjob.LockFinish{Domain: done, Lane: "heavy", ExecID: "exec_done", Owner: "lead", Outcome: "pass", FinishedAt: time.Now()})
	state, err := p.State()
	v := d.locksView(state, err)
	if len(v.Active) != 1 || len(v.Queued) != 1 || len(v.History) != 1 {
		t.Fatal(v)
	}
	want := &lockSessionPath{RootDir: "devenv", Branch: "impl/feature-x", LeadLabel: "Lead A"}
	for name, item := range map[string]lockTimelineItem{"active": v.Active[0], "queued": v.Queued[0], "history": v.History[0]} {
		if !reflect.DeepEqual(item.SessionPath, want) {
			t.Fatalf("%s session_path = %+v, want %+v", name, item.SessionPath, want)
		}
	}
	raw, err := json.Marshal(v.History[0])
	if err != nil || !strings.Contains(string(raw), `"session_path":{"root_dir":"devenv","branch":"impl/feature-x","lead_label":"Lead A"}`) || strings.Contains(string(raw), `"subagents"`) {
		t.Fatal(string(raw), err)
	}
	// T0: the existing active session_address contract is untouched.
	if v.Active[0].SessionAddress != "wt-a/impl/feature-x/Lead A" {
		t.Fatal(v.Active[0].SessionAddress)
	}
}

func TestLockSessionPathRecursiveSubagentsIncludeClosedRecords(t *testing.T) {
	d, _, host := lockPathFixture(t)
	d.addLockPathSession("lead", "/work/wt-a", "", "Lead A")
	// "child" is still indexed; "grandchild" exists only as a closed runner record.
	d.addLockPathSession("child", "/work/wt-a", "lead", "child")
	host.records["child"] = AgentRecordSnapshot{ReplyID: "child", Label: "child", Parent: &AgentRecordParent{Kind: "lead", ReplyID: "lead"}}
	host.records["grandchild"] = AgentRecordSnapshot{ReplyID: "grandchild", Label: "grandchild", ClosedAt: "2026-12-08T00:00:00Z", Parent: &AgentRecordParent{Kind: "agent", ReplyID: "child"}}
	host.records["lead"] = AgentRecordSnapshot{ReplyID: "lead", Label: "Lead A", Lead: true}
	got := d.lockSessionHierarchy("grandchild")
	want := &lockSessionPath{RootDir: "devenv", Branch: "impl/feature-x", LeadLabel: "Lead A", Subagents: []string{"child", "grandchild"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	// An index-only subagent (no runner record) resolves through ParentReplyID.
	d.addLockPathSession("indexed", "/work/wt-a", "child", "indexed")
	if got := d.lockSessionHierarchy("indexed"); !reflect.DeepEqual(got.Subagents, []string{"child", "indexed"}) || got.LeadLabel != "Lead A" {
		t.Fatalf("%+v", got)
	}
	// Unlabelled hops are skipped rather than rendered as empty segments.
	host.records["grandchild"] = AgentRecordSnapshot{ReplyID: "grandchild", Parent: &AgentRecordParent{ReplyID: "child"}}
	if got := d.lockSessionHierarchy("grandchild"); !reflect.DeepEqual(got.Subagents, []string{"child"}) {
		t.Fatalf("%+v", got)
	}
}

func TestLockSessionPathDetachedCycleAndExternal(t *testing.T) {
	d, _, host := lockPathFixture(t)
	d.addLockPathSession("detached", "/work/wt-detached", "", "Lead D")
	got := d.lockSessionHierarchy("detached")
	if got == nil || got.Branch != "" || !got.Detached || got.Worktree != "wt-detached" || got.RootDir != "devenv" || got.LeadLabel != "Lead D" {
		t.Fatalf("detached: %+v", got)
	}
	// A parent cycle terminates and still reports the labels it saw.
	host.records["a"] = AgentRecordSnapshot{ReplyID: "a", Label: "a", Parent: &AgentRecordParent{ReplyID: "b"}}
	host.records["b"] = AgentRecordSnapshot{ReplyID: "b", Label: "b", Parent: &AgentRecordParent{ReplyID: "a"}}
	if got := d.lockSessionHierarchy("a"); got == nil || !reflect.DeepEqual(got.Subagents, []string{"a"}) {
		t.Fatalf("cycle: %+v", got)
	}
	host.records["self"] = AgentRecordSnapshot{ReplyID: "self", Label: "self", Parent: &AgentRecordParent{ReplyID: "self"}}
	if got := d.lockSessionHierarchy("self"); got == nil || len(got.Subagents) != 0 || got.LeadLabel != "self" {
		t.Fatalf("self parent: %+v", got)
	}
	// A very long chain is bounded.
	for i := 0; i < 40; i++ {
		id, parent := "n"+string(rune('A'+i)), "n"+string(rune('A'+i+1))
		host.records[id] = AgentRecordSnapshot{ReplyID: id, Label: id, Parent: &AgentRecordParent{ReplyID: parent}}
	}
	if got := d.lockSessionHierarchy("nA"); got == nil || len(got.Subagents) >= lockSessionPathDepth {
		t.Fatalf("depth: %+v", got)
	}
	for _, owner := range []string{"", "unknown external", "nobody"} {
		if got := d.lockSessionHierarchy(owner); got != nil {
			t.Fatalf("%q resolved to %+v", owner, got)
		}
	}
}

func TestLockSessionPathOmittedForExternalHolders(t *testing.T) {
	d, p, _ := lockPathFixture(t)
	d.addLockPathSession("lead", "/work/wt-a", "", "Lead A")
	d.RecordLockFinished(execjob.LockFinish{Domain: uuid.NewString(), Lane: "heavy", ExecID: "exec_ext", Owner: "unknown external", Outcome: "fail", FinishedAt: time.Now()})
	state, err := p.State()
	v := d.locksView(state, err)
	if len(v.History) != 1 || v.History[0].SessionPath != nil {
		t.Fatal(v.History)
	}
	if raw, _ := json.Marshal(v.History[0]); strings.Contains(string(raw), "session_path") {
		t.Fatal(string(raw))
	}
}

func TestLockSessionPathRootEvidence(t *testing.T) {
	for _, common := range []string{`D:\Repos\MyApp\.git`, "D:/Repos/MyApp/.git/", `D:\Repos\MyApp\.git\worktrees\wt1`} {
		d, _, _ := lockPathFixture(t)
		d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{Project: "/work/worktree-261019-1353", GitCommonDir: common, Branch: "strata"}, Label: "Lead"}}
		d.index.publishRowsForTest()
		got := d.lockSessionHierarchy("lead")
		if got.RootDir != "MyApp" || got.Branch != "strata" || got.Detached {
			t.Fatalf("%q: %+v", common, got)
		}
	}
	d, _, _ := lockPathFixture(t)
	for _, project := range []string{"/work/wt-a", "D:/Repos/.ws-worktrees/devenv/wt-name"} {
		d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{Project: project, Detached: true}}}
		d.index.publishRowsForTest()
		got := d.lockSessionHierarchy("lead")
		if got.RootDir != "devenv" {
			t.Fatalf("%s: %+v", project, got)
		}
	}
	d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{Project: "/unloaded/wt", Detached: true, Branch: "stale"}}}
	d.index.publishRowsForTest()
	got := d.lockSessionHierarchy("lead")
	if !got.Detached || got.Branch != "" || got.Worktree != "wt" {
		t.Fatalf("%+v", got)
	}
}

func TestLockSessionPathExecutingWorktreeAcrossLists(t *testing.T) {
	for _, detached := range []bool{false, true} {
		t.Run(map[bool]string{true: "detached-child", false: "attached-child"}[detached], func(t *testing.T) {
			d, p, _ := lockPathFixture(t)
			lead, child := "/work/wt-a", "/work/wt-detached"
			branch := ""
			worktree := "wt-detached"
			if !detached {
				lead, child = child, lead
				branch = "impl/feature-x"
				worktree = ""
			}
			d.addLockPathSession("lead", lead, "", "Lead")
			d.addLockPathSession("child", child, "lead", "Worker")
			domain := uuid.NewString()
			p.Track(domain, execjob.LockMeta{ExecID: "exec_child", Owner: "child", Lane: "heavy", Profile: "builder"})
			if err := p.Wake(wslockview.WakeMeta{Domain: domain, Lane: "heavy", Profile: "builder", Event: "running", Remote: json.RawMessage(`{"state":"running","holder":{"pid":7}}`)}); err != nil {
				t.Fatal(err)
			}
			d.RecordLockFinished(execjob.LockFinish{Domain: uuid.NewString(), Lane: "heavy", ExecID: "exec_done", Owner: "child", Outcome: "pass", FinishedAt: time.Now()})
			state, err := p.State()
			view := d.locksView(state, err)
			if len(view.Active) != 1 || len(view.History) != 1 {
				t.Fatal(view)
			}
			want := &lockSessionPath{RootDir: "devenv", Branch: branch, Detached: detached, Worktree: worktree, LeadLabel: "Lead", Subagents: []string{"Worker"}}
			for name, item := range map[string]lockTimelineItem{"active": view.Active[0], "history": view.History[0]} {
				if !reflect.DeepEqual(item.SessionPath, want) {
					t.Fatalf("%s: %+v want %+v", name, item.SessionPath, want)
				}
			}
		})
	}
}

func TestLockSessionPathWindowsCachedRootIdentity(t *testing.T) {
	for _, cache := range []*sync.Map{&worktreeMains, &railFallbacks} {
		t.Run(map[*sync.Map]string{&worktreeMains: "main", &railFallbacks: "rail"}[cache], func(t *testing.T) {
			key := `D:\Repos\Review-Custom-Wt`
			cache.Store(key, "D:/Repos/MyApp")
			t.Cleanup(func() { cache.Delete(key) })
			d, _, _ := lockPathFixture(t)
			for _, project := range []string{"d:/repos/review-custom-wt", `d:\REPOS\REVIEW-CUSTOM-WT`, "D:/Repos/Review-Custom-Wt/"} {
				if got := d.lockRepoRoot(Registration{Project: project}); got != "D:/Repos/MyApp" {
					t.Fatalf("%s: %q", project, got)
				}
			}
		})
	}
	d, _, _ := lockPathFixture(t)
	if got := d.lockRepoRoot(Registration{Project: `D:\Repos\.WS-WORKTREES\MyApp\wt-name`}); got != "MyApp" {
		t.Fatal(got)
	}
}
