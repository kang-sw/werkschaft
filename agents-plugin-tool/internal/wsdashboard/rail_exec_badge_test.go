package wsdashboard

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestRailExecBadge(t *testing.T) {
	for _, tc := range []struct {
		name            string
		ownAgent        int
		ownUser         int
		desc            int
		wantSubtree     int
		wantCombinedOwn int
	}{
		{"zero", 0, 0, 0, 0, 0},
		{"direct agent", 2, 0, 0, 2, 2},
		{"descendants agent", 0, 0, 5, 5, 0},
		{"combined agent", 2, 0, 5, 7, 2},
		{"three digits", 100, 0, 12, 112, 100},
		{"user only", 0, 3, 0, 0, 3},
		{"user two digits", 0, 12, 0, 0, 12},
		{"user three digits", 0, 100, 0, 0, 100},
		{"agent and user", 2, 3, 4, 6, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := railInput{
				Session:            Session{Registration: Registration{ReplyID: "lead"}},
				OwnExecJobs:        tc.wantCombinedOwn,
				OwnAgentExecJobs:   tc.ownAgent,
				OwnUserExecJobs:    tc.ownUser,
				DescendantExecJobs: tc.desc,
				ExecDescendantIDs:  "child deep",
			}
			row := railRow(in, true, time.Now())
			railRowHover(&row, in, nil, "", "", time.Now())
			if row.SubtreeExecJobs != tc.wantSubtree || row.Hover.Execs != row.SubtreeExecJobs {
				t.Fatalf("subtree counts: %+v (hover=%+v)", row, row.Hover)
			}
			if row.OwnExecJobs != tc.wantCombinedOwn || row.OwnAgentExecJobs != tc.ownAgent || row.OwnUserExecJobs != tc.ownUser {
				t.Fatalf("own counts: %+v", row)
			}
			if row.Hover.OwnExecJobs != tc.ownAgent || row.Hover.DescendantExecJobs != tc.desc || row.Hover.OwnExecJobs+row.Hover.DescendantExecJobs != row.Hover.Execs {
				t.Fatalf("hover agent breakdown mismatch: %+v", row.Hover)
			}
			if row.Hover.OwnUserExecJobs != tc.ownUser {
				t.Fatalf("hover user count = %d, want %d", row.Hover.OwnUserExecJobs, tc.ownUser)
			}
			html := renderNamed(t, "rrow", row)
			if strings.Contains(html, `class="ebn"`) != (tc.wantSubtree > 0) {
				t.Fatalf("badge visibility: %s", html)
			}
			if tc.wantSubtree > 0 && !strings.Contains(html, fmt.Sprintf(`data-bgexec="%d"`, tc.wantSubtree)) {
				t.Fatal("missing total")
			}
			if tc.wantSubtree > 0 {
				if !strings.Contains(html, `href="#i-rail-exec"`) || !strings.Contains(html, `data-exec-descendants="child deep"`) {
					t.Fatal("missing terminal icon or rollup coverage")
				}
			}
			if strings.Contains(html, `class="ubn"`) != (tc.ownUser > 0) {
				t.Fatalf("user badge visibility (ownUser=%d): %s", tc.ownUser, html)
			}
			if tc.ownUser > 0 {
				digits := 1
				if tc.ownUser >= 100 {
					digits = 3
				} else if tc.ownUser >= 10 {
					digits = 2
				}
				wantUbn := fmt.Sprintf(`<span class="ubn" role="img" data-userexec="%d" data-digits="%d" title="Running user commands: %d" aria-label="Running user commands: %d"><svg class="i" aria-hidden="true"><use href="#i-play"/></svg><span class="d-ubn-sub" aria-hidden="true">×%d</span></span>`, tc.ownUser, digits, tc.ownUser, tc.ownUser, tc.ownUser)
				if !strings.Contains(html, wantUbn) {
					t.Fatalf("missing user exec badge %q in %s", wantUbn, html)
				}
			}
			if strings.Contains(html, `data-bg="1"`) != (tc.wantCombinedOwn > 0) {
				t.Fatalf("data-bg visibility mismatch (combinedOwn=%d): %s", tc.wantCombinedOwn, html)
			}
			hover := renderNamed(t, "session-hover", row)
			want := fmt.Sprintf("direct %d · subagents %d", tc.ownAgent, tc.desc)
			if strings.Contains(hover, want) != (tc.wantSubtree > 0 && tc.desc > 0) {
				t.Fatalf("hover breakdown (%q): %s", want, hover)
			}
			if strings.Contains(hover, `class="rhc-metric uexec"`) != (tc.ownUser > 0) {
				t.Fatalf("hover user metric visibility (ownUser=%d): %s", tc.ownUser, hover)
			}
			if tc.ownUser > 0 {
				wantHoverUser := fmt.Sprintf(`<span class="rhc-metric uexec"><svg class="i" aria-hidden="true"><use href="#i-play"/></svg>user exec <b>%d</b></span>`, tc.ownUser)
				if !strings.Contains(hover, `class="rhc-metrics"`) || !strings.Contains(hover, wantHoverUser) {
					t.Fatalf("missing hover user exec metric %q in %s", wantHoverUser, hover)
				}
			}
		})
	}
}

func TestRailExecDescendantOwners(t *testing.T) {
	nodes := []string{"lead", "child", "deep", "child", "lead", ""}
	// railDescendantExecJobs takes the agent-only owner map; unrelated leads
	// must never contribute, even in the same worktree.
	owned := map[string]int{"lead": 2, "child": 3, "deep": 4, "sibling": 100}
	if got := railDescendantExecJobs("lead", nodes, owned); got != 7 {
		t.Fatalf("got %d", got)
	}
	if got := railDescendantExecJobs("lead", nodes, nil); got != 0 {
		t.Fatalf("empty got %d", got)
	}
}

func findRailRowInView(view RailView, replyID string) (RailRow, bool) {
	for _, ws := range view.Workspaces {
		for _, r := range ws.Sessions {
			if r.ReplyID == replyID {
				return r, true
			}
		}
		for _, wt := range ws.Worktrees {
			for _, r := range wt.Sessions {
				if r.ReplyID == replyID {
					return r, true
				}
			}
		}
	}
	return RailRow{}, false
}

func TestRailDaemonSplitsAgentAndUserExecJobsAndFallsBackWhenNil(t *testing.T) {
	now := time.Now()
	project := t.TempDir()
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "lead", Project: project, HeartbeatAt: stampFor(now)}, Rev: 1}}
	d.index.sessions["child"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "child", Project: project, HeartbeatAt: stampFor(now)}, Rev: 1}}
	d.index.publishRowsForTest()

	combined := map[string]int{"lead": 3, "child": 6}
	agentOnly := map[string]int{"lead": 1, "child": 2}
	userOnly := map[string]int{"lead": 2, "child": 4}
	d.hostedExecJobs = func() map[string]int { return combined }
	d.hostedAgentExecJobs = func() map[string]int { return agentOnly }
	d.hostedUserExecJobs = func() map[string]int { return userOnly }
	tree := &hotfixExecTree{execTreeFake: &execTreeFake{execJobsFake: &execJobsFake{}, trees: map[string][]ExecTreeNode{"lead": {{ID: "child"}}}}}
	d.SetExecJobs(tree)

	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	view := d.railBaseView(pages)
	leadRow, ok := findRailRowInView(view, "lead")
	if !ok {
		t.Fatal("lead row missing from railBaseView")
	}
	// User jobs on child must never reach parent's DescendantExecJobs.
	if leadRow.OwnExecJobs != 3 || leadRow.OwnAgentExecJobs != 1 || leadRow.OwnUserExecJobs != 2 || leadRow.DescendantExecJobs != 2 || leadRow.SubtreeExecJobs != 3 {
		t.Fatalf("split leadRow = %+v", leadRow)
	}
	if leadRow.Hover.Execs != 3 || leadRow.Hover.OwnExecJobs != 1 || leadRow.Hover.DescendantExecJobs != 2 || leadRow.Hover.OwnUserExecJobs != 2 {
		t.Fatalf("split leadRow.Hover = %+v", leadRow.Hover)
	}
	childRow, ok := findRailRowInView(view, "child")
	if !ok {
		t.Fatal("child row missing from railBaseView")
	}
	if childRow.OwnExecJobs != 6 || childRow.OwnAgentExecJobs != 2 || childRow.OwnUserExecJobs != 4 || childRow.SubtreeExecJobs != 2 {
		t.Fatalf("split childRow = %+v", childRow)
	}

	// When HostedAgentExecJobs is nil, railBaseView falls back to HostedExecJobs
	// for agent counts and descendant rollup; nil HostedUserExecJobs counts 0.
	d.hostedAgentExecJobs = nil
	d.hostedUserExecJobs = nil
	d.execRev.Add(1)
	fallbackView := d.railBaseView(pages)
	fallbackLead, ok := findRailRowInView(fallbackView, "lead")
	if !ok {
		t.Fatal("lead row missing from fallback railBaseView")
	}
	if fallbackLead.OwnExecJobs != 3 || fallbackLead.OwnAgentExecJobs != 3 || fallbackLead.OwnUserExecJobs != 0 || fallbackLead.DescendantExecJobs != 6 || fallbackLead.SubtreeExecJobs != 9 {
		t.Fatalf("fallback leadRow = %+v", fallbackLead)
	}
	if fallbackLead.Hover.Execs != 9 || fallbackLead.Hover.OwnExecJobs != 3 || fallbackLead.Hover.DescendantExecJobs != 6 || fallbackLead.Hover.OwnUserExecJobs != 0 {
		t.Fatalf("fallback leadRow.Hover = %+v", fallbackLead.Hover)
	}
}
