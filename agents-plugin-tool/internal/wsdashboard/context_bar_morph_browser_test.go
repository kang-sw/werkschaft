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

// seedCtxMorphRing writes and pins a ring whose tracked bytes split the
// context into several slices (bytes are 4 per token), so the daemon-derived
// breakdown gives the open bar inline labels and both callout lanes.
func seedCtxMorphRing(t *testing.T, dir, id string, tokens int64) {
	t.Helper()
	bytes := func(pct int64) int { return int(tokens * pct / 100 * 4) }
	call := func(name string, pct int64) wslive.ToolCallArgs {
		return wslive.ToolCallArgs{Name: name, InBytes: bytes(pct) / 10, OutBytes: bytes(pct) - bytes(pct)/10}
	}
	calls := []wslive.ToolCallArgs{call("mcp__ws__todo_add", 22), call("read", 18), call("bash", 11), call("websearch", 3)}
	var in, out int
	for _, c := range calls {
		in, out = in+c.InBytes, out+c.OutBytes
	}
	ring := wslive.RingDir(SessionDir(dir, id))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{
		{Kind: wslive.RingUser, BodyBytes: bytes(4)},
		{Kind: wslive.RingReply, BodyBytes: bytes(3)},
		{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:boardsession", BodyBytes: bytes(2)},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: len(calls), InBytes: in, OutBytes: out,
			Batches: []wslive.ToolBatch{{Calls: len(calls), InBytes: in, OutBytes: out, CallArgs: calls}}}},
	}); err != nil {
		t.Fatal(err)
	}
	unpin := wslive.PinRing(ring)
	t.Cleanup(func() { _ = unpin() })
	if _, err := wslive.ReadRing(ring); err != nil {
		t.Fatal(err)
	}
}

// ctxMorphUsage is a hosted context tracked against the hard threshold.
func ctxMorphUsage(tokens int64) *wslive.Usage {
	return ctxMorphUsageAt(tokens, 110000, 180000, 1000000)
}

// ctxMorphUsageAt tracks tokens against explicit soft/hard thresholds and window.
func ctxMorphUsageAt(tokens, soft, hard, window int64) *wslive.Usage {
	return &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(tokens), Window: window,
		Compaction: &wslive.UsageCompaction{Soft: soft, Hard: hard, AdvisoryEnabled: true},
	}}
}

// Drive the production session page, template, stylesheet and compiled
// context-bar-morph module in Chromium.
func TestContextBarMorphBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium context bar acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	now := time.Now()
	register(t, f.dir, "thsession", f.project, now)
	f.src.setPage("thsession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "threshold board")})
	for _, s := range []struct {
		id     string
		tokens int64
		usage  *wslive.Usage
	}{
		{"livesession", 60000, ctxMorphUsage(60000)},   // wide fill-to-soft gutter
		{"boardsession", 171000, ctxMorphUsage(171000)}, // fill past soft
		// The reported popup: soft at 87.5% of a 206,720 hard track, window appended to the hard label.
		{"thsession", 35911, ctxMorphUsageAt(35911, 180880, 206720, 258400)},
	} {
		writeSnapshot(t, f.dir, s.id, &wslive.Snapshot{
			SchemaVersion: 1, Adapter: "codex", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying},
				Reply: &wslive.Reply{Text: "Context bar reply"}},
			Usage: s.usage,
		})
		seedCtxMorphRing(t, f.dir, s.id, s.tokens)
		f.d.snapshots.Invalidate(f.dir, s.id)
		f.src.set(s.id, SessionData{HasBoard: true, Fingerprint: "ctx-morph-" + s.id, SnapshotUpdatedAt: now})
	}
	f.d.Index().Refresh()
	for _, id := range []string{"livesession", "boardsession", "thsession"} {
		_, html := get(t, f.base+"/s/"+id+"?frame=1")
		if !strings.Contains(html, `class="sb-segment cbd-k-file"`) || !strings.Contains(html, `data-reply-id="`+id+`"`) {
			i := max(strings.Index(html, `id="r-ctx"`), 0)
			t.Fatalf("%s: seeded context breakdown missing from production page: %.600s", id, html[i:])
		}
	}
	args := []string{"testdata/context-bar-morph.browser.cjs", f.base}
	// WS_CTX_BAR_SHOTS opts into the visual-comparison screenshots.
	if dir := os.Getenv("WS_CTX_BAR_SHOTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		args = append(args, dir)
	}
	// The subprocess owns Chromium and joins it before fixture cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium context bar morph: %v", err)
	}
}
