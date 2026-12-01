package wsdashboard

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestShortenPathsRelativizesRootsAndAbbreviatesOthers(t *testing.T) {
	for _, tc := range []struct {
		in    string
		roots []string
		want  string
	}{
		{`{"path":"/home/u/wt/src/a.go"}`, []string{"/home/u/wt"}, `{"path":"src/a.go"}`},
		{`cd /home/u/wt && ls`, []string{"/home/u/wt/"}, `cd . && ls`},
		{`D:\repo\WT\src\b.go`, []string{`D:\Repo\wt`}, `src/b.go`},
		{`cat /var/lib/x/y/z.txt`, nil, `cat …/x/y/z.txt`},
		{`C:\Users\x\AppData\f.txt`, nil, `…/x/AppData/f.txt`},
		{`ls /tmp/a`, nil, `ls /tmp/a`},
		// A sibling folder that merely shares the root's prefix is not under it.
		{`/home/u/wt2/file`, []string{"/home/u/wt"}, `…/u/wt2/file`},
		// The longer root wins over its parent.
		{`/w/main/sub/x.go and /w/main/y.go`, []string{"/w/main", "/w/main/sub"}, `x.go and y.go`},
		{``, []string{"/w"}, ``},
		// A bare drive root is no project root: its paths only abbreviate.
		{`D:\a\b\c\d.txt`, []string{`D:\`}, `…/b/c/d.txt`},
	} {
		if got := shortenPaths(tc.in, tc.roots...); got != tc.want {
			t.Errorf("shortenPaths(%q, %q) = %q, want %q", tc.in, tc.roots, got, tc.want)
		}
	}
}

func TestWorktreeChipShowsOnlyWhatDiffers(t *testing.T) {
	for _, tc := range []struct {
		project, self, branch, selfBranch string
		text, title                       string
	}{
		{"/w/main", "/w/main", "develop", "develop", "", ""},
		{"", "/w/main", "", "develop", "", ""},
		{"/w/other", "/w/main", "impl/develop/feat", "develop", "other · feat", "/w/other\nimpl/develop/feat"},
		{"/w/main", "/w/main", "impl/develop/feat", "develop", "feat", "impl/develop/feat"},
		{"/w/other", "/w/main", "develop", "develop", "other", "/w/other"},
	} {
		text, title := worktreeChip(tc.project, tc.self, tc.branch, tc.selfBranch)
		if text != tc.text || title != tc.title {
			t.Errorf("worktreeChip(%q, %q, %q, %q) = (%q, %q), want (%q, %q)", tc.project, tc.self, tc.branch, tc.selfBranch, text, title, tc.text, tc.title)
		}
	}
}

func panelTestLookup(sessions map[string]Session, snaps map[string]*wslive.Snapshot) sessionLookup {
	return sessionLookup{
		session: func(rid string) (Session, bool) {
			s, ok := sessions[rid]
			return s, ok
		},
		snapshot: func(rid string) *wslive.Snapshot { return snaps[rid] },
	}
}

func TestExcludeOwnedPeersDropsOwnAgentsAndTheirDescendants(t *testing.T) {
	sess := func(parent string) Session { return Session{Registration: Registration{ParentReplyID: parent}} }
	lookup := panelTestLookup(map[string]Session{
		"b": sess("self"),
		"c": sess("b"),
		"d": sess("other"),
		"e": sess("e"),
	}, nil)
	contacts := []Contact{
		{Address: "id:a", ReplyID: "a"},
		{Address: "id:b"},
		{Address: "id:c"},
		{Address: "id:d", ReplyID: "d"},
		{Address: "id:e"},
		{Address: "lead@machine"},
	}
	got := excludeOwnedPeers(contacts, "self", map[string]bool{"a": true}, lookup)
	var addrs []string
	for _, c := range got {
		addrs = append(addrs, c.Address)
	}
	want := []string{"id:d", "id:e", "lead@machine"}
	if len(addrs) != len(want) {
		t.Fatalf("kept %q, want %q", addrs, want)
	}
	for i := range want {
		if addrs[i] != want[i] {
			t.Fatalf("kept %q, want %q", addrs, want)
		}
	}
}

func TestDecoratePanelTreeAttachesLinkedAgentsAndReconcilesCounts(t *testing.T) {
	now := time.Now()
	run := func(id, parent, rid string) wslive.Agent {
		return wslive.Agent{ID: id, ParentID: parent, ReplyID: rid, Status: wslive.StatusRunning}
	}
	nodes := []AgentNode{{
		Agent:    run("a", "", "ra"),
		Running:  &wslive.RunningView{ToolName: "Read", ArgsPreview: `{"path":"/w/other/src/x.go"}`},
		Children: []AgentNode{{Agent: run("a1", "a", "")}},
	}, {
		Agent: wslive.Agent{ID: "b", ReplyID: "rb", Status: "done"},
	}}
	lookup := panelTestLookup(map[string]Session{
		"ra": {Registration: Registration{ReplyID: "ra", Project: "/w/other"}},
		"rb": {Registration: Registration{ReplyID: "rb", Project: "/w/main"}},
	}, map[string]*wslive.Snapshot{
		"ra": {
			Adapter:   "claude",
			UpdatedAt: now.UnixMilli(),
			Repo:      &wslive.Repo{Branch: "impl/develop/feat"},
			Agents: []wslive.Agent{
				run("x", "", ""),
				{ID: "y", Status: "done"},
				run("a1", "", ""),
			},
		},
	})
	decoratePanelTree(nodes, "self", "/w/main", "develop", lookup, now)

	a := nodes[0]
	if a.Panel.Depth != 1 || a.Panel.Attached {
		t.Fatalf("direct child panel = %+v", a.Panel)
	}
	if a.Panel.Wt != "other · feat" {
		t.Errorf("worktree chip = %q", a.Panel.Wt)
	}
	if a.Panel.ActKind != "run" || a.Panel.ActTool != "Read" || a.Panel.ActDetail != `{"path":"src/x.go"}` {
		t.Errorf("activity = %q %q %q", a.Panel.ActKind, a.Panel.ActTool, a.Panel.ActDetail)
	}
	if len(a.Children) != 2 || a.Children[0].ID != "a1" || a.Children[1].ID != "x" {
		var ids []string
		for _, c := range a.Children {
			ids = append(ids, c.ID)
		}
		t.Fatalf("children = %q, want [a1 x] (no duplicate a1, no ended y)", ids)
	}
	if c := a.Children[0].Panel; c.Depth != 2 || c.Attached {
		t.Errorf("own grandchild panel = %+v", c)
	}
	if c := a.Children[1].Panel; c.Depth != 2 || !c.Attached {
		t.Errorf("attached grandchild panel = %+v", c)
	}
	if b := nodes[1]; len(b.Children) != 0 || b.Panel.Wt != "" {
		t.Errorf("ended direct child = %+v", b.Panel)
	}
	if direct, sub := panelRunning(nodes); direct != 1 || sub != 2 {
		t.Errorf("panelRunning = (%d, %d), want (1, 2)", direct, sub)
	}
}
