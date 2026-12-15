//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the production session template, stylesheet bundle and badge consumers.
func TestConvoComposerLayoutBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	now := time.Now()
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "codex", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying},
			Reply: &wslive.Reply{Text: "Live layout reply"}},
		Usage: &wslive.Usage{Context: &wslive.UsageContext{
			Tokens: i64p(99000), Window: 1000000,
			Compaction: &wslive.UsageCompaction{Soft: 110000, Hard: 180000,
				Milestones: []int64{133333, 156667}, AdvisoryEnabled: true},
		}},
	})
	// Model the producer change signal: the fake source fingerprints pages only.
	f.d.snapshots.Invalidate(f.dir, "livesession")
	f.src.set("livesession", SessionData{HasBoard: true, Fingerprint: "layout-context", SnapshotUpdatedAt: now})
	f.d.Index().Refresh()
	_, html := get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(html, `data-soft="110000"`) {
		t.Fatal("seeded context meter missing from production page")
	}
	// The subprocess owns Chromium and joins it before fixture cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/convo-composer-layout.browser.cjs", f.base)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium conversation/composer layout: %v", err)
	}
}
