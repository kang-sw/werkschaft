//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestWidthGlobalSOTBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	f := startPageFixture(t)
	now := time.Now()
	for _, id := range []string{"livesess2", "livesess3"} {
		register(t, f.dir, id, f.project, now)
		f.src.setPage(id, PageContent{
			HasBoard: true,
			Seq:      5,
			Board:    boardRegions(t, "board content for "+id),
		})
		writeSnapshot(t, f.dir, id, &wslive.Snapshot{
			SchemaVersion: 1,
			Adapter:       "pi",
			UpdatedAt:     now.UnixMilli(),
			HeartbeatMs:   30000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		})
		f.d.index.Nudge(id, f.project)
	}
	f.d.index.Settle()
	f.d.Index().Refresh()
	waitFor(t, "extra live fixture sessions to index", func() bool {
		_, ok2 := f.d.Index().Session("livesess2")
		_, ok3 := f.d.Index().Session("livesess3")
		return ok2 && ok3
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/width-global-sot.browser.cjs", f.base)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium global width SOT: %v", err)
	}
}
