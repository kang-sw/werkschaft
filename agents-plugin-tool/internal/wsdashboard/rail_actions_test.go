package wsdashboard

import (
	"html"
	"strings"
	"testing"
)

func TestRailActionLabelsAndCounts(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{{0, ""}, {1, "1"}, {99, "99"}, {100, "99+"}, {250, "99+"}} {
		if got := railCount(tc.n); got != tc.want {
			t.Fatalf("count %d: %q", tc.n, got)
		}
		view := RailView{CanAdd: true, CanSpawn: true, Workspaces: []RailWorkspace{{Name: "repo", Path: "/repo", Repo: true, Worktrees: []RailWorktree{{Path: "/repo", Branch: "main", Folder: "repo", Archived: make([]RailRow, tc.n), Ended: make([]RailRow, tc.n)}}}}}
		region, err := renderRailRegion(view, "en")
		if err != nil {
			t.Fatal(err)
		}
		markup := html.UnescapeString(string(region.HTML))
		wantBadges := 2
		if tc.n == 0 {
			wantBadges = 0
		}
		if got := strings.Count(markup, `class="d-rfh-sub"`); got != wantBadges {
			t.Fatalf("count %d badges=%d", tc.n, got)
		}
		if tc.n > 0 && strings.Count(markup, `class="d-rfh-sub" aria-hidden="true">`+tc.want+`</span>`) != 2 {
			t.Fatalf("count %d: missing badge text", tc.n)
		}
		for _, label := range []string{`class="lbl">New workspace</span>`, `class="d-rnew-text">New session</span>`} {
			if !strings.Contains(markup, label) {
				t.Fatal("missing " + label)
			}
		}
		_, hd, _ := strings.Cut(markup, `class="wt-label"`)
		gear := strings.Index(hd, `class="r-config-gear"`)
		newButton := strings.Index(hd, `class="rnew"`)
		if gear < 0 || newButton < gear {
			t.Fatal("gear must precede new session")
		}
	}
}
