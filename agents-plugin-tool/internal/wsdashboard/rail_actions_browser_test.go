//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRailActionsBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	var css string
	for _, name := range []string{"dashboard.css", "dashboard-rail.css", "dashboard-rail-tree.css", "dashboard-rail-overlays.css", "dashboard-rail-popovers.css", "dashboard-rail-leads.css", "dashboard-rail-leads-compact.css"} {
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
	tables, err := filepath.Glob("../wsi18n/tables/*.json")
	if err != nil || len(tables) != 11 {
		t.Fatalf("locale tables: %v, %v", tables, err)
	}
	labels := make(map[string]string)
	for _, table := range tables {
		data, err := os.ReadFile(table)
		if err != nil {
			t.Fatal(err)
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(data, &values); err != nil {
			t.Fatal(err)
		}
		var label string
		if err := json.Unmarshal(values["rail.new.short"], &label); err != nil {
			t.Fatal(err)
		}
		labels[filepath.Base(table)] = label
	}
	data, err := json.Marshal(labels)
	if err != nil {
		t.Fatal(err)
	}
	labelsFile := filepath.Join(filepath.Dir(file), "labels.json")
	if err := os.WriteFile(labelsFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/rail-actions.browser.cjs", file, labelsFile).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
