//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRailLabelSlashProjectionBrowser(t *testing.T) {
	runRailLabelSlash(t, "projection")
}

func TestRailLabelSlashRenameBrowser(t *testing.T) {
	runRailLabelSlash(t, "rename")
}

func TestRailLabelSlashMoveBrowser(t *testing.T) {
	runRailLabelSlash(t, "move")
}

func TestRailLabelSlashKeyboardBrowser(t *testing.T) {
	runRailLabelSlash(t, "keyboard")
}

func TestRailLabelSlashSectionsBrowser(t *testing.T) {
	runRailLabelSlash(t, "sections")
}

func TestRailLabelSlashTargetsBrowser(t *testing.T) {
	runRailLabelSlash(t, "targets")
}

func TestRailLabelSlashRootDropBrowser(t *testing.T) {
	runRailLabelSlash(t, "rootDrop")
}

func TestRailLabelSlashChildLeafPreviewBrowser(t *testing.T) {
	runRailLabelSlash(t, "childLeafPreview")
}

func TestRailLabelSlashCollapseRetentionBrowser(t *testing.T) {
	runRailLabelSlash(t, "collapseRetention")
}

func TestRailLabelSlashRefusalReasonsBrowser(t *testing.T) {
	runRailLabelSlash(t, "refusalReasons")
}

func TestRailLabelSlashDetachBrowser(t *testing.T) {
	for _, scenario := range []string{
		"folder", "root", "label-refused", "detach-refused",
		"label-applied", "label-unapplied", "label-conflict",
		"detach-applied", "detach-unapplied",
	} {
		t.Run(scenario, func(t *testing.T) {
			runRailLabelSlash(t, scenario)
		})
	}
}

func runRailLabelSlash(t *testing.T, scenario string) {
	t.Helper()
	if testing.Short() {
		t.Skip("disposable daemon and Chromium")
	}
	shots := os.Getenv("WS_RAIL_DRAG_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_RAIL_DRAG_SHOTS must be an absolute directory")
	}
	// The fixture resolves Playwright before isolating HOME.
	base, churn := railDragFixture(t, "mainlead", "execfour", "discuss")
	value, ok := localhostTestDaemons.Load(base)
	if !ok {
		t.Fatal("missing disposable daemon")
	}
	d := value.(*Daemon)
	hired := HiringMetadata{Hired: true, RequestID: "rail-slash-hire"}
	if err := d.writeHiringMetadata("execfour", hired); err != nil {
		t.Fatal(err)
	}
	// The drag fixture has an empty .git marker and no real worktree
	// list. Resolve its unique directory as a plain workspace so the
	// daemon can elect the actual leader from the persisted order.
	if scenario == "projection" || scenario == "keyboard" || scenario == "move" || scenario == "rootDrop" {
		session, ok := d.Index().Session("discuss")
		if !ok {
			t.Fatal("missing fixture session")
		}
		project := session.Project
		railFallbacks.Store(project, "")
		t.Cleanup(func() { railFallbacks.Delete(project) })
		d.squad.dirty.Store(true)
	}
	if scenario == "projection" {
		churn(2)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/rail-label-slash.browser.cjs", base, scenario, shots)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rail label folders (%s): %v", scenario, err)
	}
	if got, err := d.readHiringMetadata("execfour"); err != nil || got != hired {
		t.Fatalf("hired peer after %s: got %+v, err %v, want %+v", scenario, got, err, hired)
	}
}
