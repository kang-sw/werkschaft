package wsdashboard

import (
	"os"
	"regexp"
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
// aloud), the C1 subagent badge inside .rl immediately after .rid (with
// data-digits, #i-robot, and ×N subscript), no .bots badge or policy capsule;
// a parent's toggle (chevron, person, count) and micro-dot tokens on its
// second line, without a message preview; and a child row with no second
// line, badges or not.
func TestRailMarkupAvatarBadges(t *testing.T) {
	kid := RailRow{ReplyID: "kid", Harness: "pi", Live: true, Child: true, Group: "/w/folder", CountPolicy: 1, OpenAskIDs: "40", Subagents: 1, Message: "child text"}
	par := RailRow{ReplyID: "par", Harness: "claude", Live: true, HasChildren: true, Children: []RailRow{kid}, KidBusy: 1}
	q := RailRow{ReplyID: "q", Harness: "claude", Live: true, CountPolicy: 2, OpenAskIDs: "12 15", Subagents: 3, Message: "last reply"}
	d2 := RailRow{ReplyID: "d2", Harness: "codex", Live: true, Subagents: 12}
	d3 := RailRow{ReplyID: "d3", Harness: "codex", Live: true, Subagents: 100}
	p := RailRow{ReplyID: "p", Harness: "codex", Live: true, Message: "plain"}
	view := RailView{Workspaces: []RailWorkspace{{Name: "folder", Path: "/w/folder", Repo: true, Worktrees: []RailWorktree{{Path: "/w/folder", Sessions: []RailRow{par, q, d2, d3, p}}}}}}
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
		`class="qbn" role="img" data-digits="1" title="2 items to answer" aria-label="2 items to answer"><svg class="i" aria-hidden="true"><use href="#i-rail-ask"/></svg><span class="d-qbn-sub" aria-hidden="true">×2</span></span>`,
	} {
		if !strings.Contains(rowOf("q"), want) {
			t.Errorf("row q lacks %s:\n%s", want, rowOf("q"))
		}
	}
	if row := rowOf("d2"); !strings.Contains(row, `<span class="rid">d2</span><span class="sbn" role="img" data-digits="2" title="12 subagents running" aria-label="12 subagents running"><svg class="i" aria-hidden="true"><use href="#i-robot"/></svg><span class="d-sbn-sub" aria-hidden="true">×12</span></span>`) {
		t.Errorf("row d2 lacks two-digit C1 badge:\n%s", row)
	}
	if row := rowOf("d3"); !strings.Contains(row, `<span class="rid">d3</span><span class="sbn" role="img" data-digits="3" title="100 subagents running" aria-label="100 subagents running"><svg class="i" aria-hidden="true"><use href="#i-robot"/></svg><span class="d-sbn-sub" aria-hidden="true">×100</span></span>`) {
		t.Errorf("row d3 lacks three-digit C1 badge:\n%s", row)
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
	if row := rowOf("kid"); strings.Contains(row, "drmeta") || strings.Contains(row, "drmsg") || !strings.Contains(row, `aria-label="1 item to answer"`) || !strings.Contains(row, `<span class="rid">kid</span><span class="sbn" role="img" data-digits="1" title="1 subagents running" aria-label="1 subagents running"><svg class="i" aria-hidden="true"><use href="#i-robot"/></svg><span class="d-sbn-sub" aria-hidden="true">×1</span></span>`) {
		t.Errorf("a child row is one line with its qbn after the counters and C1 badge after .rid:\n%s", row)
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
	leadsBytes, err := dashboardTestAsset("dashboard-rail-leads.css")
	if err != nil {
		t.Fatal(err)
	}
	leadsCompactBytes, err := dashboardTestAsset("dashboard-rail-leads-compact.css")
	if err != nil {
		t.Fatal(err)
	}
	leads := string(leadsBytes) + string(leadsCompactBytes)
	for _, want := range []string{
		`--sbn-accent:`,
		`--sbn-num:`,
		`font-weight: 800;`,
		`.rail :is(.sbn, .ebn, .qbn, .ubn, .cbn) {`,
		`position: relative;`,
		`padding: 1px 6px 0 0;`,
		`.rail :is(.sbn, .ebn, .qbn, .ubn, .cbn)[data-digits="2"] { padding-right: 10px; }`,
		`.rail :is(.sbn, .ebn, .qbn, .ubn, .cbn)[data-digits="3"] { padding-right: 14px; }`,
		`.rail :is(.sbn, .ebn, .qbn, .ubn, .cbn) .i {`,
		`.rail :is(.sbn, .ebn, .qbn, .ubn, .cbn) :is(.d-sbn-sub, .d-ebn-sub, .d-qbn-sub, .d-ubn-sub, .d-cbn-sub) {`,
		`.rail { --ubn-accent: #86e39f; --ubn-glow: rgb(134 227 159 / .32); }`,
		`:root[data-theme="light"] .rail { --ubn-accent: var(--wb-ok); --ubn-glow: transparent; }`,
		`.rail .ubn { padding-right: 3.5px; }`,
		`.rail .ubn[data-digits="2"] { padding-right: 7.5px; }`,
		`.rail .ubn[data-digits="3"] { padding-right: 11.5px; }`,
		`.rail .ubn .i { width: 14.5px; height: 14.5px; color: var(--ubn-accent); fill: currentColor; stroke: none; filter: drop-shadow(0 0 2px var(--ubn-glow)); }`,
		`.rail .wthd .wt-rollup-ubn .i { width: 11.5px; height: 11.5px; color: var(--ubn-accent); fill: currentColor; stroke: none; filter: drop-shadow(0 0 1.5px var(--ubn-glow)); }`,
		`.rail { --cbn-accent: var(--ubn-accent); --cbn-glow: var(--ubn-glow); }`,
		`.rail .cbn:not([data-digits]) { padding-right: 0; }`,
		`.rail .cbn .i { color: var(--cbn-accent); fill: none; stroke: currentColor; filter: drop-shadow(0 0 2px var(--cbn-glow)); }`,
		`.rail .wthd .wt-rollup-cbn .i { width: 11px; height: 11px; color: var(--cbn-accent); fill: none; stroke: currentColor; filter: drop-shadow(0 0 1.5px var(--cbn-glow)); }`,
		`position: absolute;`,
		`right: 0;`,
		`bottom: 0;`,
		`0 0 2px var(--rs-ground),`,
		`1px 0 0 var(--rs-ground),`,
		`-1px 0 0 var(--rs-ground),`,
		`0 1px 0 var(--rs-ground),`,
		`0 -1px 0 var(--rs-ground);`,
		`@container rail-s1 (max-width: 186px)`,
	} {
		if !strings.Contains(leads, want) {
			t.Errorf("dashboard-rail-leads.css lacks %q", want)
		}
	}
	for _, gone := range []string{"sbn-breathe-soft"} {
		if strings.Contains(leads, gone) {
			t.Errorf("static badge contains %q", gone)
		}
	}
	railBytes, err := dashboardTestAsset("dashboard-rail.css")
	if err != nil {
		t.Fatal(err)
	}
	railTreeBytes, err := dashboardTestAsset("dashboard-rail-tree.css")
	if err != nil {
		t.Fatal(err)
	}
	rail := string(railBytes) + string(railTreeBytes)
	for _, gone := range []string{`@keyframes rail-blink`, `.rail .sbn`, `.rail .hb.sm ~ .sbn`} {
		if strings.Contains(rail, gone) {
			t.Errorf("dashboard-rail.css still contains retired %q", gone)
		}
	}
	if !strings.Contains(rail, `.rail .rl { display: flex; align-items: center; gap: 5px; flex: 0 1 auto; min-width: 0; overflow: hidden; padding: 5px 0 5px 5px;`) {
		t.Error("dashboard-rail.css lost the .rl left-gutter padding")
	}
	subscript := strings.Split(strings.Split(leads, ".rail :is(.sbn, .ebn, .qbn, .ubn, .cbn) :is(.d-sbn-sub, .d-ebn-sub, .d-qbn-sub, .d-ubn-sub, .d-cbn-sub) {")[1], "}")[0]
	for _, gone := range []string{`position: static;`, `flex: 0 0 auto;`, `text-shadow: none;`} {
		if strings.Contains(subscript, gone) {
			t.Errorf("dashboard-rail-leads.css still contains retired badge layout %q", gone)
		}
	}
	overlaysBytes, err := dashboardTestAsset("dashboard-rail-overlays.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(overlaysBytes), `.rhc-metric.cron .i { color: var(--wb-ok); fill: none; stroke: currentColor; opacity: 1; }`) {
		t.Error("dashboard-rail-overlays.css lacks stroke-based green .rhc-metric.cron .i rule")
	}
}

// dashboard.tmpl emits the whiteboard sprite ahead of the dashboard sprite, so
// the first #i-play wins; both definitions must stay identical.
func TestIPlaySpriteParity(t *testing.T) {
	re := regexp.MustCompile(`<symbol id="i-play"[^>]*>.*?</symbol>`)
	wb, err := os.ReadFile("../wswhiteboard/assets/sprite.svg")
	if err != nil {
		t.Fatal(err)
	}
	db, err := os.ReadFile("assets/sprite.svg")
	if err != nil {
		t.Fatal(err)
	}
	wbAll, dbAll := re.FindAll(wb, -1), re.FindAll(db, -1)
	if len(wbAll) != 1 || len(dbAll) != 1 {
		t.Fatalf("want exactly one #i-play symbol per sprite: whiteboard=%d dashboard=%d", len(wbAll), len(dbAll))
	}
	a, b := wbAll[0], dbAll[0]
	// Callers pick fill or stroke; an inline paint would break stroked .wb-hold-play/#hd-pause.
	for _, sym := range [][]byte{a, b} {
		if strings.Contains(string(sym), "fill=") || strings.Contains(string(sym), "stroke=") {
			t.Errorf("#i-play must not carry inline fill/stroke: %s", sym)
		}
	}
	if string(a) != string(b) {
		t.Errorf("#i-play differs between sprites:\nwhiteboard: %s\ndashboard: %s", a, b)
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
