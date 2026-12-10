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

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestCtxBreakdownBrowser drives the real click popover in headless Chromium.
// The popover markup is rendered by the production Go code (ctxBreakdownHTML);
// the page script and CSS are the shipped assets.
func TestCtxBreakdownBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Playwright browser tests")
	}
	render := func(b *wslive.ContextBreakdown) string {
		bar := &ContextBar{Known: true, TipCurrent: "140,400", TipSoft: "110K", TipM1: "133K", TipM2: "157K", TipHard: "180K", TipNative: "1.0M", Breakdown: ctxBreakdownView(b)}
		out, err := ctxBreakdownHTML("en", bar)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	fixture := map[string]string{
		"available": render(&wslive.ContextBreakdown{HasData: true, WSPrompt: 2000, Compaction: 3000, WS: 52000, File: 31000, Exec: 14000, Agent: 9000, Mailbox: 2500, Base: 26900}),
		"changed":   render(&wslive.ContextBreakdown{HasData: true, WSPrompt: 2000, Compaction: 3000, WS: 60000, File: 31000, Exec: 14000, Agent: 9000, Mailbox: 2500, Other: 800, Base: 18100}),
		"na":        render(&wslive.ContextBreakdown{}),
	}
	fixture["meter"], _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(140400), Window: 180000, CacheHit: f64p(92),
		Breakdown: &wslive.ContextBreakdown{HasData: true, WSPrompt: 2000, Compaction: 3000, WS: 52000, File: 31000, Exec: 14000, Agent: 9000, Mailbox: 2500, Other: 800, Base: 26100},
	}}, nil)
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	fixPath := filepath.Join(dir, "popover.json")
	if err := os.WriteFile(fixPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	shots := os.Getenv("WS_CTX_BREAKDOWN_SHOTS")
	if shots == "" {
		shots = filepath.Join(dir, "shots")
	} else if !filepath.IsAbs(shots) {
		t.Fatal("WS_CTX_BREAKDOWN_SHOTS must be absolute")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ctx-breakdown.browser.cjs", fixPath, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("ctx breakdown browser test failed: %v", err)
	}
}
