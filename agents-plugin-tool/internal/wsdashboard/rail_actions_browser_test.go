package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRailActionsBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE")
	}
	var css string
	for _, name := range []string{"dashboard.css", "dashboard-rail.css", "dashboard-rail-popovers.css", "dashboard-rail-leads.css"} {
		b, err := os.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		css += string(b)
	}
	view := RailView{CanAdd: true, CanSpawn: true, Workspaces: []RailWorkspace{{Name: "repo", Path: "/repo", Repo: true}}}
	for _, n := range []int{0, 1, 99, 100, 250} {
		view.Workspaces[0].Worktrees = append(view.Workspaces[0].Worktrees, RailWorktree{Path: "/repo", Branch: "feature/branch", Folder: "a-very-long-worktree-folder-name", Archived: make([]RailRow, n), Ended: make([]RailRow, n)})
	}
	region, err := renderRailRegion(view, "en")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "rail.html")
	content := `<!doctype html><html class="rail-open" data-can-control data-sysopen><style>` + css + ` .rail {width:500px} </style><div class="rail">` + string(region.HTML) + `</div>`
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/rail-actions.browser.cjs", file).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
