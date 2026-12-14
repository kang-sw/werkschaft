package wsdashboard

import (
	"path/filepath"
	"strings"
	"testing"
)

// The rail's Move/Clone drag and row menu refuse a Move-retired row by its
// grip's data-retired; a live hosted lead carries none.
func TestRailRowMarksRetiredGrip(t *testing.T) {
	repo := filepath.Clean("/w/repo")
	view := RailView{
		Workspaces: []RailWorkspace{{
			Name: "repo",
			Path: repo,
			Repo: true,
			Worktrees: []RailWorktree{{
				Path:   repo,
				Branch: "main",
				Sessions: []RailRow{{
					ReplyID:   "livelead",
					Live:      true,
					Lifecycle: SessionActiveOn,
					Hosted:    true,
				}},
				Ended: []RailRow{{
					ReplyID:   "movedsrc",
					Lifecycle: SessionPendingDeletion,
					Hosted:    true,
					Retired:   true,
				}},
			}},
		}},
	}
	reg, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	html := string(reg.HTML)
	grip := func(rid string) string {
		_, rest, ok := strings.Cut(html, `data-rid="`+rid+`"`)
		if !ok {
			t.Fatalf("row %s missing:\n%s", rid, html)
		}
		_, rest, _ = strings.Cut(rest, `<span class="drgrip"`)
		g, _, _ := strings.Cut(rest, ">")
		return g
	}
	if g := grip("movedsrc"); !strings.Contains(g, `data-host="1"`) || !strings.HasSuffix(g, ` data-retired="1"`) {
		t.Errorf("retired row grip = %q, want data-host and a trailing data-retired", g)
	}
	if g := grip("livelead"); strings.Contains(g, `data-retired`) || !strings.Contains(g, `data-host="1"`) {
		t.Errorf("live hosted lead grip = %q, want data-host without data-retired", g)
	}
}
