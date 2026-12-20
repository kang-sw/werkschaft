package wsdashboard

import (
	"html"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func treeStopTestInput(id string, meta AgentSessionMeta, adjust func(*railInput)) railInput {
	beat := stampFor(testNow)
	in := railInput{
		Session: Session{Registration: Registration{
			ReplyID:      id,
			Project:      "/w/repo",
			Harness:      "claude",
			Hosted:       true,
			RegisteredAt: beat,
			HeartbeatAt:  beat,
		}},
		Repo:      "/w/repo",
		AgentMeta: railHistoryMeta{id: meta},
	}
	if adjust != nil {
		adjust(&in)
	}
	return in
}

func treeStopTestView(sessions []railInput) RailView {
	repos := map[string]railRepo{"/w/repo": {Read: true, Entries: []railWorktreeEntry{{Path: "/w/repo", Branch: "main"}}}}
	view := buildRailView(sessions, repos, nil, testNow)
	splitRailArchived(&view)
	return view
}

func treeStopRow(t *testing.T, view RailView, id string) RailRow {
	t.Helper()
	for _, ws := range view.Workspaces {
		for _, list := range [][]RailRow{ws.Sessions, ws.Ended, ws.Archived} {
			for _, r := range list {
				if r.ReplyID == id {
					return r
				}
				for _, kid := range r.Children {
					if kid.ReplyID == id {
						return kid
					}
				}
			}
		}
		for _, wt := range ws.Worktrees {
			for _, list := range [][]RailRow{wt.Sessions, wt.Ended, wt.Archived} {
				for _, r := range list {
					if r.ReplyID == id {
						return r
					}
					for _, kid := range r.Children {
						if kid.ReplyID == id {
							return kid
						}
					}
				}
			}
		}
	}
	t.Fatalf("row %s missing from rail view", id)
	return RailRow{}
}

func treeStopRowMarkup(t *testing.T, rendered, id string) string {
	t.Helper()
	_, rest, ok := strings.Cut(rendered, `data-rid="`+id+`"`)
	if !ok {
		t.Fatalf("row %s missing from markup", id)
	}
	if i := strings.Index(rest, `<div class="rs`); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func TestRailTreeStopProjection(t *testing.T) {
	cases := []struct {
		name             string
		meta             AgentSessionMeta
		adjust           func(*railInput)
		wantSafeStop     bool
		wantTreeStop     bool
		wantRailSafeStop bool
	}{
		{
			name:             "safe self and no live tree",
			meta:             AgentSessionMeta{HasProcess: true, SafeStop: true},
			wantSafeStop:     true,
			wantTreeStop:     false,
			wantRailSafeStop: true,
		},
		{
			name:             "self unsafe single process",
			meta:             AgentSessionMeta{HasProcess: true, SafeStop: false},
			wantSafeStop:     false,
			wantTreeStop:     false,
			wantRailSafeStop: false,
		},
		{
			name:             "live idle child keeps self safe but needs tree hold",
			meta:             AgentSessionMeta{HasProcess: true, SafeStop: true, HasLiveTree: true},
			wantSafeStop:     true,
			wantTreeStop:     true,
			wantRailSafeStop: false,
		},
		{
			name: "live subtree agent exec needs tree hold",
			meta: AgentSessionMeta{HasProcess: true, SafeStop: true},
			adjust: func(in *railInput) {
				in.OwnAgentExecJobs = 1
			},
			wantSafeStop:     true,
			wantTreeStop:     true,
			wantRailSafeStop: false,
		},
		{
			name: "descendant agent exec needs tree hold",
			meta: AgentSessionMeta{HasProcess: true, SafeStop: true},
			adjust: func(in *railInput) {
				in.DescendantExecJobs = 1
			},
			wantSafeStop:     true,
			wantTreeStop:     true,
			wantRailSafeStop: false,
		},
		{
			name: "user origin exec alone does not trigger tree stop",
			meta: AgentSessionMeta{HasProcess: true, SafeStop: true},
			adjust: func(in *railInput) {
				in.OwnUserExecJobs = 1
			},
			wantSafeStop:     true,
			wantTreeStop:     false,
			wantRailSafeStop: true,
		},
		{
			name:             "self busy with live tree",
			meta:             AgentSessionMeta{HasProcess: true, SafeStop: false, HasLiveTree: true},
			wantSafeStop:     false,
			wantTreeStop:     true,
			wantRailSafeStop: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := railRow(treeStopTestInput("lead", tc.meta, tc.adjust), true, testNow)
			if row.SafeStop != tc.wantSafeStop || row.TreeStop != tc.wantTreeStop || row.RailSafeStop != tc.wantRailSafeStop {
				t.Fatalf("projection = SafeStop:%v TreeStop:%v RailSafeStop:%v, want %v/%v/%v",
					row.SafeStop, row.TreeStop, row.RailSafeStop, tc.wantSafeStop, tc.wantTreeStop, tc.wantRailSafeStop)
			}
		})
	}
}

func TestRailTreeStopHiredPeerAndDisplayChildExclusion(t *testing.T) {
	sessions := []railInput{
		treeStopTestInput("peersafe", AgentSessionMeta{HasProcess: true, SafeStop: true}, nil),
		treeStopTestInput("hiredrow", AgentSessionMeta{HasProcess: true, SafeStop: true}, nil),
	}
	view := treeStopTestView(sessions)
	facts := railFactsOf(view)
	doc := emptyLayout()
	if reason := applyRailLayoutOp(doc, railLayoutRequest{Op: "attach", RID: "hiredrow", Parent: "peersafe"}, facts, true); reason != "" {
		t.Fatalf("attach display child: %s", reason)
	}
	orderRailView(&view, doc, facts)

	parent := treeStopRow(t, view, "peersafe")
	if len(parent.Children) != 1 || parent.Children[0].ReplyID != "hiredrow" {
		t.Fatalf("display child layout missing: %d children", len(parent.Children))
	}
	if !parent.SafeStop || parent.TreeStop || !parent.RailSafeStop {
		t.Fatalf("display child/hired peer changed parent projection: SafeStop=%v TreeStop=%v RailSafeStop=%v",
			parent.SafeStop, parent.TreeStop, parent.RailSafeStop)
	}
	child := treeStopRow(t, view, "hiredrow")
	if !child.Child || !child.RailSafeStop {
		t.Fatalf("display child row projection = Child:%v RailSafeStop:%v, want true/true", child.Child, child.RailSafeStop)
	}
}

func TestRailTreeStopMarkup(t *testing.T) {
	sessions := []railInput{
		treeStopTestInput("saferow", AgentSessionMeta{HasProcess: true, SafeStop: true}, nil),
		treeStopTestInput("selfbusyrow", AgentSessionMeta{HasProcess: true, SafeStop: false}, nil),
		treeStopTestInput("livechildrow", AgentSessionMeta{HasProcess: true, SafeStop: true, HasLiveTree: true}, nil),
		treeStopTestInput("liveexecrow", AgentSessionMeta{HasProcess: true, SafeStop: true}, func(in *railInput) {
			in.OwnAgentExecJobs = 1
		}),
	}
	view := treeStopTestView(sessions)

	ko, err := renderRailRegion(view, "ko")
	if err != nil {
		t.Fatal(err)
	}
	htmlKo := string(ko.HTML)
	safeKo := treeStopRowMarkup(t, htmlKo, "saferow")
	for _, want := range []string{
		`class="drstop d-stop-safe" data-safe="1"`,
		`data-hold-mode="radial"`,
		`title="` + html.EscapeString(wsi18n.T("ko", "rail.stop.safe")) + `"`,
		`aria-label="` + html.EscapeString(wsi18n.T("ko", "rail.stop.safe")) + `"`,
		`data-hold-hint="` + html.EscapeString(wsi18n.T("ko", "rail.stop.tree")) + `"`,
		`data-tree="0"`,
		`#i-moon`,
	} {
		if !strings.Contains(safeKo, want) {
			t.Errorf("safe row lacks %q:\n%s", want, safeKo)
		}
	}
	if strings.Contains(safeKo, "#i-stop") {
		t.Errorf("safe row rendered stop icon:\n%s", safeKo)
	}

	busyKo := treeStopRowMarkup(t, htmlKo, "selfbusyrow")
	for _, want := range []string{
		`class="drstop d-stop-unsafe" data-safe="0" data-hold-mode="radial"`,
		`title="` + html.EscapeString(wsi18n.T("ko", "rail.stop.unsafe")) + `"`,
		`aria-label="` + html.EscapeString(wsi18n.T("ko", "rail.stop.unsafe")) + `"`,
		`data-tree="0"`,
		`#i-stop`,
	} {
		if !strings.Contains(busyKo, want) {
			t.Errorf("self-busy row lacks %q:\n%s", want, busyKo)
		}
	}
	if strings.Contains(busyKo, "data-hold-hint=") {
		t.Errorf("self-busy row carries a tree hold hint:\n%s", busyKo)
	}

	for _, id := range []string{"livechildrow", "liveexecrow"} {
		treeKo := treeStopRowMarkup(t, htmlKo, id)
		for _, want := range []string{
			`class="drstop d-stop-unsafe" data-safe="0" data-hold-mode="radial"`,
			`title="` + html.EscapeString(wsi18n.T("ko", "rail.stop.tree")) + `"`,
			`aria-label="` + html.EscapeString(wsi18n.T("ko", "rail.stop.tree")) + `"`,
			`data-tree="1"`,
			`#i-stop`,
		} {
			if !strings.Contains(treeKo, want) {
				t.Errorf("%s row lacks %q:\n%s", id, want, treeKo)
			}
		}
		if strings.Contains(treeKo, "#i-moon") {
			t.Errorf("%s row rendered moon icon:\n%s", id, treeKo)
		}
	}

	en, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	htmlEn := string(en.HTML)
	if got := wsi18n.T("en", "rail.stop.safe"); got != "Sleep · click to stop an idle session with no active subagents or tasks" {
		t.Errorf("English rail.stop.safe = %q", got)
	}
	enSafe := treeStopRowMarkup(t, htmlEn, "saferow")
	if !strings.Contains(enSafe, `title="`+html.EscapeString(wsi18n.T("en", "rail.stop.safe"))+`"`) {
		t.Errorf("English safe row title unexpected:\n%s", enSafe)
	}
	enTree := treeStopRowMarkup(t, htmlEn, "livechildrow")
	if !strings.Contains(enTree, `title="`+html.EscapeString(wsi18n.T("en", "rail.stop.tree"))+`"`) {
		t.Errorf("English tree row title unexpected:\n%s", enTree)
	}
	if !strings.Contains(wsi18n.T("en", "rail.stop.tree"), "Stop tree") {
		t.Errorf("English rail.stop.tree = %q", wsi18n.T("en", "rail.stop.tree"))
	}
}

func TestRailTreeStopLocaleParity(t *testing.T) {
	langs := wsi18n.Languages()
	if len(langs) != 11 {
		t.Fatalf("Languages() count = %d, want 11", len(langs))
	}
	keys := []string{
		"rail.stop.safe",
		"rail.stop.tree",
		"rail.stop.unsafe",
		"js.lead.stop",
		"js.lead.stop.note",
		"js.rail.stop.tree.partial",
		"js.rail.stop.tree.unsupported",
	}
	for _, lang := range langs {
		table := wsi18n.Table(lang.Code)
		for _, key := range keys {
			text := strings.TrimSpace(table[key])
			if text == "" {
				t.Errorf("%s: missing or empty %q", lang.Code, key)
				continue
			}
			if text == key {
				t.Errorf("%s: %q renders as its key", lang.Code, key)
			}
		}
		partial := table["js.rail.stop.tree.partial"]
		if !strings.Contains(partial, "{0}") {
			t.Errorf("%s: js.rail.stop.tree.partial lacks {0}: %q", lang.Code, partial)
		}
		if strings.Contains(partial, "{count}") {
			t.Errorf("%s: js.rail.stop.tree.partial uses unsupported {count}: %q", lang.Code, partial)
		}
	}
	if got := wsi18n.T("en", "js.lead.stop"); got != "Stop this process only" {
		t.Errorf("en js.lead.stop = %q", got)
	}
	if got := wsi18n.T("ko", "js.lead.stop"); got != "이 프로세스만 끄기" {
		t.Errorf("ko js.lead.stop = %q", got)
	}
	if got := wsi18n.T("en", "js.rail.stop.tree.partial", 2); !strings.Contains(got, "2") {
		t.Errorf("en partial count substitution = %q", got)
	}
	if got := wsi18n.T("ko", "js.rail.stop.tree.partial", 3); !strings.Contains(got, "3") {
		t.Errorf("ko partial count substitution = %q", got)
	}

	view := treeStopTestView([]railInput{
		treeStopTestInput("saferow", AgentSessionMeta{HasProcess: true, SafeStop: true}, nil),
		treeStopTestInput("selfbusyrow", AgentSessionMeta{HasProcess: true, SafeStop: false}, nil),
		treeStopTestInput("livechildrow", AgentSessionMeta{HasProcess: true, SafeStop: true, HasLiveTree: true}, nil),
	})
	for _, lang := range langs {
		region, err := renderRailRegion(view, lang.Code)
		if err != nil {
			t.Fatalf("%s: %v", lang.Code, err)
		}
		rendered := string(region.HTML)
		for id, key := range map[string]string{
			"saferow":      "rail.stop.safe",
			"selfbusyrow":  "rail.stop.unsafe",
			"livechildrow": "rail.stop.tree",
		} {
			want := `title="` + html.EscapeString(wsi18n.T(lang.Code, key)) + `"`
			if seg := treeStopRowMarkup(t, rendered, id); !strings.Contains(seg, want) {
				t.Errorf("%s %s markup lacks %s:\n%s", lang.Code, id, want, seg)
			}
		}
	}
}
