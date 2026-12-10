//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Opt in with WS_PLAYWRIGHT_MODULE pointing at an installed playwright module.
// Disposable fixture session only, never an installed/shared daemon.
func TestSelectionQuickSendBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	for _, id := range []string{"livesession", "boardsession"} {
		writeSnapshot(t, f.dir, id, &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	}
	state := &wswhiteboard.State{}
	_, problems := wswhiteboard.Apply(state, `<wb:topic name="handoff" label="Quick send"><wb:log>Selectable quote text</wb:log><wb:add class="policy"><wb:title>First choice</wb:title><wb:option>Approve</wb:option><wb:option>Revisit</wb:option></wb:add><wb:add class="policy"><wb:title>Second choice</wb:title><wb:option>Ship</wb:option><wb:option>Hold</wb:option></wb:add></wb:topic>`, wswhiteboard.Env{Now: testNow})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 10, Board: board})
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/selection-quick-send.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium quick-send acceptance: %v", err)
	}
}
