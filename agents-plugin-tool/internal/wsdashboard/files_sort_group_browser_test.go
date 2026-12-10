//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// filesSortGroupNow is the browser's clock in the sort/group acceptance:
// Friday 2026-12-18 14:30 in Asia/Seoul (no DST), the approved mockup's
// reference instant, so every one of the eight date buckets has a member.
// The script pins the browser to the same zone (timezoneId) and offsets
// Date.now to this instant before any page script runs.
var filesSortGroupZone = time.FixedZone("KST", 9*3600)

func filesSortGroupAt(y int, m time.Month, d, hh int) time.Time {
	return time.Date(y, m, d, hh, 0, 0, 0, filesSortGroupZone)
}

// TestFilesSortGroupBrowser drives the shipped Files script (with the
// generated sort/group bundle prepended exactly as FilesScript assembles it)
// against the real /fs/list route of a disposable session root: the Details
// header cycle, date grouping, selection and keys over groups, the other
// views' name sort, the 2,000-entry cap and reload persistence.
// WS_FILES_SORT_GROUP_SHOTS=<abs dir> also writes the visual acceptance
// captures (and, with WS_FILES_SORT_GROUP_MOCKUP=<index.html>, the approved
// mockup at matching sizes).
func TestFilesSortGroupBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium sort/group acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	wsdevassets.Revert()
	if _, err := generatedAssetFrom(nil, filesSortGroupModule); err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
			t.Skip("frontend build has not run; node frontend/build.mjs emits " + filesSortGroupModule)
		}
		t.Fatalf("build the frontend before the sort/group acceptance: %v", err)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	shots := os.Getenv("WS_FILES_SORT_GROUP_SHOTS")
	if shots != "" {
		if !filepath.IsAbs(shots) {
			t.Fatal("WS_FILES_SORT_GROUP_SHOTS must be an absolute directory outside the repository")
		}
		if err := os.MkdirAll(shots, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scratch := t.TempDir()
	script := filepath.Join(scratch, "files.js")
	sprite := filepath.Join(scratch, "sprite.svg")
	if err := os.WriteFile(script, []byte(assets.data.FilesScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sprite, []byte(assets.data.LucideSprite), 0o600); err != nil {
		t.Fatal(err)
	}

	f := startPageFixture(t)
	seedFilesSortGroupRoot(t, f.project)

	now := filesSortGroupAt(2026, time.December, 18, 14).Add(30 * time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 4*time.Minute))
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/files-sort-group.browser.cjs", f.base, script, sprite, strconv.FormatInt(now.UnixMilli(), 10), shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium sort/group acceptance: %v", err)
	}
}

// seedFilesSortGroupRoot fills the session root. Names avoid punctuation
// collation differences; item9/item10 separate natural name order from the
// server's byte order; sizes include a zero-byte file; gone.txt is tracked
// then deleted, so the listing carries it as a gone entry without metadata
// (the Unspecified bucket). Each mtime sits hours away from a local midnight.
func seedFilesSortGroupRoot(t *testing.T, root string) {
	t.Helper()
	gitRun(t, root, "init", "-q")
	write := func(rel string, size int, at time.Time) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if !at.IsZero() {
			if err := os.Chtimes(p, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("gone.txt", 4, time.Time{})
	gitRun(t, root, "add", "gone.txt")
	gitRun(t, root, "commit", "-q", "-m", "seed")
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct {
		name string
		size int
		at   time.Time
	}{
		{"apple.txt", 10, filesSortGroupAt(2026, time.December, 18, 9)},     // today
		{"Banana.md", 2048, filesSortGroupAt(2026, time.December, 17, 16)},  // yesterday
		{"cherry.go", 0, filesSortGroupAt(2026, time.December, 15, 11)},     // earlier this week (Sunday 13th starts it)
		{"date.json", 5000, filesSortGroupAt(2026, time.December, 9, 10)},   // last week
		{"elder.csv", 1, filesSortGroupAt(2026, time.December, 3, 10)},      // earlier this month
		{"fig.png", 3 << 20, filesSortGroupAt(2026, time.November, 20, 10)}, // last month
		{"grape.log", 300, filesSortGroupAt(2026, time.June, 15, 10)},       // earlier this year
		{"item9.txt", 9, filesSortGroupAt(2026, time.March, 3, 10)},
		{"item10.txt", 100, filesSortGroupAt(2026, time.March, 4, 10)},
		{"honey.TXT", 42, filesSortGroupAt(2024, time.March, 1, 10)}, // a long time ago
		{"alpha/x.txt", 1, filesSortGroupAt(2026, time.December, 1, 10)},
		{"alpha/Y.txt", 2, filesSortGroupAt(2026, time.December, 1, 10)},
		{"alpha/gamma/keep.txt", 1, filesSortGroupAt(2026, time.December, 1, 10)},
		{"alpha/beta/one.txt", 1, filesSortGroupAt(2026, time.December, 1, 10)},
		{"alpha/beta/Three.txt", 3, filesSortGroupAt(2026, time.December, 1, 10)},
		{"alpha/beta/two.txt", 2, filesSortGroupAt(2026, time.December, 1, 10)},
	} {
		write(file.name, file.size, file.at)
	}
	// 2,001 empty files: one past the server's fsListMax, so the listing of
	// many/ answers more: true.
	many := filepath.Join(root, "many")
	if err := os.MkdirAll(many, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= fsListMax; i++ {
		if err := os.WriteFile(filepath.Join(many, fmt.Sprintf("n%04d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Folder times last: adding children moved them.
	for rel, at := range map[string]time.Time{
		"alpha/beta":  filesSortGroupAt(2026, time.December, 2, 10),
		"alpha/gamma": filesSortGroupAt(2026, time.December, 2, 10),
		"alpha":       filesSortGroupAt(2026, time.December, 18, 8), // today
		"Zeta":        filesSortGroupAt(2026, time.November, 2, 10), // last month
		"many":        filesSortGroupAt(2025, time.January, 5, 10),  // a long time ago
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
}
