package wsdashboard

import (
	"strings"
	"testing"
)

// TestRailKidBusy pins the working-descendant count beside a parent's
// toggle: a row counts when its lead works or it runs a subagent, once
// even when both, at any depth; an idle row (an approval wait is not work)
// does not.
func TestRailKidBusy(t *testing.T) {
	cases := []struct {
		name string
		rows []RailRow
		want int
	}{
		{"none", nil, 0},
		{"all idle", []RailRow{{ReplyID: "a"}, {ReplyID: "b", Approval: &ApprovalWait{Tool: "Bash"}}}, 0},
		{"working", []RailRow{{ReplyID: "a", Working: true}, {ReplyID: "b"}}, 1},
		{"idle with subagents", []RailRow{{ReplyID: "a", Subagents: 2}}, 1},
		{"working with subagents counts once", []RailRow{{ReplyID: "a", Working: true, Subagents: 3}}, 1},
		{"nested descendants", []RailRow{
			{ReplyID: "a", Children: []RailRow{{ReplyID: "a1", Working: true}, {ReplyID: "a2", Subagents: 1, Children: []RailRow{{ReplyID: "a2x", Working: true}}}}},
			{ReplyID: "b", Working: true},
		}, 4},
	}
	for _, c := range cases {
		if got := railKidBusy(c.rows); got != c.want {
			t.Errorf("%s: railKidBusy = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestRailMarkupKidBusy(t *testing.T) {
	view := railTreeView()
	row := view.Workspaces[1].Worktrees[0].Sessions[0]
	if row.KidRunning != 1 || row.KidIdle != 1 || row.KidSubagents != 2 {
		t.Fatalf("tokens: %+v", row)
	}
	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(region.HTML)
	for _, want := range []string{`class="b-tok run"`, `class="b-tok idle"`, `class="b-tok perm"`, `class="b-tok sub"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(html, `class="drmsg"`) {
		t.Fatal("rail message preview remains")
	}
}

func TestRailKidTokens(t *testing.T) {
	for _, c := range []struct {
		rows             []RailRow
		run, idle, total int
	}{
		{nil, 0, 0, 0},
		{[]RailRow{{}, {Approval: &ApprovalWait{}}}, 0, 2, 2},
		{[]RailRow{{Working: true, Subagents: 2}, {Children: []RailRow{{Subagents: 1}}}}, 1, 1, 6},
	} {
		r, i, n := railKidTokens(c.rows)
		if r != c.run || i != c.idle || n != c.total {
			t.Fatalf("got %d %d %d want %d %d %d", r, i, n, c.run, c.idle, c.total)
		}
	}
}

// TestRailMarkupAvatarBadges pins a row's line 1 and a parent's second
// line: the harness icon in its wrap with the question dot (its count read
// aloud) and the own-subagent robot icon (its count in title and aria-label),
// nothing between the wrap and the name, no .bots badge or policy capsule; a
// parent's toggle (chevron, person, count) and micro-dot tokens on its
// second line, without a message preview; and a child row with no second
// line, badges or not.
func TestRailMarkupAvatarBadges(t *testing.T) {
	kid := RailRow{ReplyID: "kid", Harness: "pi", Live: true, Child: true, Group: "/w/folder", CountPolicy: 1, OpenAskIDs: "40", Subagents: 1, Message: "child text"}
	par := RailRow{ReplyID: "par", Harness: "claude", Live: true, HasChildren: true, Children: []RailRow{kid}, KidBusy: 1}
	q := RailRow{ReplyID: "q", Harness: "claude", Live: true, CountPolicy: 2, OpenAskIDs: "12 15", Subagents: 3, Message: "last reply"}
	p := RailRow{ReplyID: "p", Harness: "codex", Live: true, Message: "plain"}
	view := RailView{Workspaces: []RailWorkspace{{Name: "folder", Path: "/w/folder", Repo: true, Worktrees: []RailWorktree{{Path: "/w/folder", Sessions: []RailRow{par, q, p}}}}}}
	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(region.HTML)
	rowOf := func(id string) string {
		_, rest, _ := strings.Cut(html, `data-rid="`+id+`"`)
		row, _, _ := strings.Cut(rest, `<div class="rs`)
		row, _, _ = strings.Cut(row, `<div class="rkids"`)
		return row
	}
	for _, want := range []string{
		`></span><span class="qdot" role="img" aria-label="2 items to answer" title="2 items to answer"></span><span class="sbn" role="img" title="3 subagents running" aria-label="3 subagents running"><svg class="i" aria-hidden="true"><use href="#i-robot"/></svg></span></span><span class="rid">q</span>`,
	} {
		if !strings.Contains(rowOf("q"), want) {
			t.Errorf("row q lacks %s:\n%s", want, rowOf("q"))
		}
	}
	if row := rowOf("p"); !strings.Contains(row, `<span class="hiw"><span class="hb" data-h="codex"`) || !strings.Contains(row, `></span></span><span class="rid">p</span>`) || strings.Contains(row, `class="sbn"`) {
		t.Errorf("a row without badges must keep the bare wrap before its name:\n%s", row)
	}
	if row := rowOf("par"); !strings.Contains(row, `class="b-tokens"`) || strings.Contains(row, `class="drmsg"`) {
		t.Errorf("parent metadata: %s", row)
	}
	for _, id := range []string{"q", "p"} {
		if row := rowOf(id); strings.Contains(row, "drmeta") || strings.Contains(row, "drmsg") {
			t.Errorf("root must be one row: %s", row)
		}
	}
	if row := rowOf("kid"); strings.Contains(row, "drmeta") || strings.Contains(row, "drmsg") || !strings.Contains(row, `aria-label="1 item to answer"`) || !strings.Contains(row, `<span class="sbn" role="img" title="1 subagents running" aria-label="1 subagents running"><svg class="i" aria-hidden="true"><use href="#i-robot"/></svg></span>`) {
		t.Errorf("a child row is one line with its badges on the icon:\n%s", row)
	}
	for _, want := range []string{
		`data-rid="q" data-asks="12 15"`,
		`data-rid="kid" data-asks="40"`,
		`data-rid="p" data-asks=""`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the rail lacks ask-ID attribute %s", want)
		}
	}
	for _, gone := range []string{`class="bots"`, `chip policy`} {
		if strings.Contains(html, gone) {
			t.Errorf("the rail still carries %s", gone)
		}
	}
}

func TestRailSubagentIconCSSContract(t *testing.T) {
	cssBytes, err := dashboardTestAsset("dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(cssBytes)
	for _, want := range []string{
		`.rail .sbn { position: absolute;`,
		`top: -4px; right: -4px;`,
		`background: var(--rs-ground);`,
		`.rail .hb.sm ~ .sbn {`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard.css lacks %q", want)
		}
	}
}

// The inert notification source must survive SSR escaping for compact roots
// and parents; neither shape gains a visible message row.
func TestRailNotificationMessageSource(t *testing.T) {
	for _, parent := range []bool{false, true} {
		row := RailRow{ReplyID: "notify", Message: "<tag> & \"quoted\"", User: true, Live: true}
		if parent {
			row.HasChildren = true
			row.Children = []RailRow{{ReplyID: "kid", Child: true}}
		}
		view := RailView{Workspaces: []RailWorkspace{{Name: "repo", Path: "/repo", Repo: true, Worktrees: []RailWorktree{{Path: "/repo", Sessions: []RailRow{row}}}}}}
		region, err := renderRailRegion(view, "en")
		if err != nil {
			t.Fatal(err)
		}
		html := string(region.HTML)
		if !strings.Contains(html, `data-notify-message="you · &lt;tag&gt; &amp; &#34;quoted&#34;"`) {
			t.Fatalf("escaped message missing: %s", html)
		}
		if strings.Contains(html, `class="drmsg"`) {
			t.Fatal("visible preview remains")
		}
	}
}
