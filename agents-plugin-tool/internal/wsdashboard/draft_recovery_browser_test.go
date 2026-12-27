//go:build browser

package wsdashboard

import (
	"context"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The draft recovery merge clamps to the composer's IMG_MAX, which must be
// the inbox's per-message cap (inbox_routes.go refuses more).
func TestDraftImageCapMatchesInbox(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("assets", "dashboard-composer-images.js"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`var IMG_MAX = (\d+)`).FindSubmatch(src)
	if m == nil || string(m[1]) != strconv.Itoa(wsinbox.MaxImages) {
		t.Fatalf("IMG_MAX = %q, want wsinbox.MaxImages = %d", m, wsinbox.MaxImages)
	}
}

// TestDraftRecoveryMerge runs saveDraft's shared-row merge in node VMs:
// byte identity for ID-less images, no eviction past the image cap, and
// tombstones applied only once a write commits.
func TestDraftRecoveryMerge(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/draft-merge.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("draft merge fixture: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestDraftUnloadJournal(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/draft-unload.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("draft unload fixture: %v\n%s", err, out)
	}
	t.Log(string(out))
}

// TestDashboardDraftUnloadBrowser needs a board on livesession for its
// selection memo scenarios.
func TestDashboardDraftUnloadBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/draft-unload.browser.cjs", func(f *pageFixture) {
		board := boardRegions(t, "Draft unload selection text")
		board.Board = template.HTML(`<section class="topic" data-topic="review" data-changed="1"><div class="tophead"><div class="tbar"><b>Review</b></div></div><div class="topic-stream"><div class="entry" data-entry="e7" data-entry-item="3"><p id="quote-first">First immutable quote</p></div><div class="entry" data-entry="e8"><p id="quote-next">Second immutable quote</p></div></div></section>`) + board.Board
		f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 10, Board: board})
		f.d.Index().Refresh()
	})
}

func TestDashboardDraftSwapReloadBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/draft-swap-reload.browser.cjs", func(f *pageFixture) { addLivePeer(t, f) })
}

func TestDashboardDraftRecoveryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	f := startPageFixture(t)
	f.withCommands(t, wslive.SlashCommand{Name: "compact", Source: "builtin"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/draft-recovery.browser.cjs", f.base)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("dashboard draft recovery in Chromium: %v", err)
	}
	if os.Getenv("WS_DRAFT_CAPTURE_BEFORE") == "" {
		held := f.held(t)
		if len(held) != 4 {
			t.Fatalf("expected four independently accepted POSTs, got %d: %+v", len(held), held)
		}
		var queued int
		for _, msg := range held {
			if inboxBody(t, msg.Entry) == "Queued exactly once across tabs" {
				queued++
			}
		}
		if queued != 1 {
			t.Fatalf("queued send count across the two tabs = %d, want 1", queued)
		}
	}
}
