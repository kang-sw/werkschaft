//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSelectionCaptureBrowser drags a real pointer selection through a rich
// topic body in Chromium and requires the captured mention to be exactly the
// selected text. Requires Playwright, like TestSelectionNoteBrowser.
func TestSelectionCaptureBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	body := "First paragraph with **bold words** and `inline code` here.\n\nSecond paragraph: alpha beta gamma delta.\n\n- list one\n- list two\n"
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 10, Board: boardRegions(t, body)})
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/selection-capture.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium selection capture: %v", err)
	}
}
