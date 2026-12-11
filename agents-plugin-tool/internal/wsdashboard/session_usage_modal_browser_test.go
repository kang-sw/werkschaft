//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Drive the production session page, the compiled context-bar-morph and
// session-usage-modal modules, View D's table, and GET /s/{id}/usage in
// Chromium against real ledger rows for a parent and its child session.
func TestSessionUsageModalBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium session telemetry acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	now := time.Now()
	for _, s := range []struct {
		id     string
		tokens int64
	}{{"livesession", 60000}, {"boardsession", 90000}} {
		writeSnapshot(t, f.dir, s.id, &wslive.Snapshot{
			SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying},
				Reply: &wslive.Reply{Text: "Session telemetry reply"}},
			Usage: ctxMorphUsage(s.tokens),
		})
		seedCtxMorphRing(t, f.dir, s.id, s.tokens)
		f.d.snapshots.Invalidate(f.dir, s.id)
		f.src.set(s.id, SessionData{HasBoard: true, Fingerprint: "ssu-" + s.id, SnapshotUpdatedAt: now})
	}
	// The tree: livesession and its child boardsession (a ledger parent edge).
	// Ages put each row in a different range, so 5H < 24H < 7D < all:
	// 5H 37,000 (1 active), 24H 43,000 (1), 7D 103,000 (2), all 223,000 (2).
	for i, row := range []struct {
		id, parent, harness, model string
		age                        time.Duration
		in, out, cr, cw, turns     int64
	}{
		{"livesession", "", "claude", "claude-opus-4-5", 30 * time.Minute, 1000, 2000, 30000, 4000, 3},
		{"livesession", "", "codex", "gpt-5.4", 10 * time.Hour, 5000, 1000, 0, 0, 2},
		{"boardsession", "livesession", "claude", "claude-opus-4-5", 72 * time.Hour, 2000, 3000, 50000, 5000, 4},
		{"boardsession", "livesession", "codex", "unpriced-model-x", 12 * 24 * time.Hour, 100000, 20000, 0, 0, 5},
	} {
		f.d.RecordHarnessTokenUsage(HarnessTokenUsageDelta{
			ProjectRoot: f.project, AtMs: now.Add(-row.age).UnixMilli(), Harness: row.harness, AccountKey: "acct",
			Model: row.model, Input: row.in, Output: row.out, CacheRead: row.cr, CacheWrite: row.cw, Turns: row.turns,
			EventID: "ssu-" + string(rune('a'+i)), ReplyID: row.id, RootReplyID: "livesession", ParentID: row.parent,
		})
	}
	f.d.Index().Refresh()
	_, html := get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(html, `src="/s/session-usage-modal-`) || !strings.Contains(html, `data-reply-id="livesession"`) {
		t.Fatalf("session page lacks the session usage modal module or the r-ctx row")
	}
	args := []string{"testdata/session-usage-modal.browser.cjs", f.base}
	// WS_SESSION_USAGE_SHOTS opts into the visual-comparison captures; the
	// mockup reference also needs WS_CTX_BAR_MOCKUP (the same mockup file).
	if dir := os.Getenv("WS_SESSION_USAGE_SHOTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		args = append(args, dir)
	}
	// The subprocess owns Chromium and joins it before fixture cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium session usage modal: %v", err)
	}
}
