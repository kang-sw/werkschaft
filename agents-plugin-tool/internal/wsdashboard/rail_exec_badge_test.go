package wsdashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRailExecBadge(t *testing.T) {
	for _, tc := range []struct {
		name      string
		own, desc int
	}{
		{"zero", 0, 0}, {"direct", 2, 0}, {"descendants", 0, 5}, {"combined", 2, 5}, {"three digits", 100, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := railInput{Session: Session{Registration: Registration{ReplyID: "lead"}}, OwnExecJobs: tc.own, DescendantExecJobs: tc.desc, ExecDescendantIDs: "child deep"}
			row := railRow(in, true, time.Now())
			railRowHover(&row, in, nil, "", "", time.Now())
			if row.SubtreeExecJobs != tc.own+tc.desc || row.Hover.Execs != row.SubtreeExecJobs {
				t.Fatalf("counts: %+v", row)
			}
			html := renderNamed(t, "rrow", row)
			if strings.Contains(html, `class="ebn"`) != (tc.own+tc.desc > 0) {
				t.Fatalf("badge visibility: %s", html)
			}
			if tc.own+tc.desc > 0 && !strings.Contains(html, fmt.Sprintf(`data-bgexec="%d"`, tc.own+tc.desc)) {
				t.Fatal("missing total")
			}
			if tc.own+tc.desc > 0 {
				if !strings.Contains(html, `href="#i-rail-exec"`) || !strings.Contains(html, `data-exec-descendants="child deep"`) {
					t.Fatal("missing terminal icon or rollup coverage")
				}
			}
			hover := renderNamed(t, "session-hover", row)
			want := fmt.Sprintf("direct %d · subagents %d", tc.own, tc.desc)
			if strings.Contains(hover, want) != (tc.desc > 0) {
				t.Fatalf("hover breakdown: %s", hover)
			}
		})
	}
}

func TestRailExecDescendantOwners(t *testing.T) {
	nodes := []ExecTreeNode{{ID: "lead"}, {ID: "child", Depth: 1}, {ID: "deep", Depth: 2}, {ID: "child", Depth: 3}, {ID: "lead", Depth: 4}, {}}
	// RunningOwners includes agent-origin and user-origin jobs in each owner
	// count; unrelated leads must never contribute, even in the same worktree.
	owned := map[string]int{"lead": 2, "child": 3, "deep": 4, "sibling": 100}
	if got := railDescendantExecJobs("lead", nodes, owned); got != 7 {
		t.Fatalf("got %d", got)
	}
	if got := railDescendantExecJobs("lead", nodes, nil); got != 0 {
		t.Fatalf("empty got %d", got)
	}
}
