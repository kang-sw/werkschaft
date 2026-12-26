//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFilesExplorerGitMarksBrowser drives the shipped Files script against the
// real /fs/list and /fs/git-marks routes: a session root that is a plain folder
// holding a repository and a plain folder, and a directory outside every
// session root. It checks that unavailable and absent marks draw nothing, that
// real and pending marks stay on the 22px row in Miller, details and side
// tree, and that they survive re-renders and navigation.
// WS_FILES_GIT_MARKS_SHOTS=<abs dir> also writes visual acceptance captures.
func TestFilesExplorerGitMarksBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	wsdevassets.Revert()
	if _, err := generatedAssetFrom(nil, filesSortGroupModule); err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
			t.Skip("frontend build has not run; node frontend/build.mjs emits " + filesSortGroupModule)
		}
		t.Fatalf("build the frontend before the git marks acceptance: %v", err)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	shots := os.Getenv("WS_FILES_GIT_MARKS_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_FILES_GIT_MARKS_SHOTS must be an absolute directory outside the repository")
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
	seedFilesGitMarksRoot(t, f.project)
	outside := wstestutil.CanonicalTempDir(t)
	for _, rel := range []string{"outside-only.txt", "sub/inner.txt", "sub/deeper/x.txt", "other/x.txt", "an-outside-file-with-a-very-long-name-that-has-to-be-cut-off-in-narrow-views.txt"} {
		writeFilesGitMarks(t, outside, rel, "x")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/files-git-marks.browser.cjs", f.base, script, sprite, outside, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium git marks acceptance: %v", err)
	}
}

func writeFilesGitMarks(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// seedFilesGitMarksRoot fills the plain session root: plain/ outside any
// repository, repo/ with modified, untracked and changed-directory entries
// (long names included), and repo-del/ whose deleted file sends the overlay
// down the full re-render path.
func seedFilesGitMarksRoot(t *testing.T, root string) {
	t.Helper()
	const long = "a-very-long-modified-file-name-that-has-to-be-cut-off-in-narrow-views.txt"
	const longDir = "changed-directory-with-a-very-long-name-that-has-to-be-cut-off"
	for _, rel := range []string{"plain/file.txt", "plain/inner/x.txt", "vanish/file.txt", "plain/another-very-long-plain-file-name-that-has-to-be-cut-off-in-narrow-views.txt"} {
		writeFilesGitMarks(t, root, rel, "x")
	}
	commit := func(repo string, files ...string) {
		t.Helper()
		for _, rel := range files {
			writeFilesGitMarks(t, repo, rel, "seed")
		}
		gitRun(t, repo, "init", "-q")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "-m", "seed")
	}
	repo := filepath.Join(root, "repo")
	commit(repo, "mod.txt", "clean.txt", long, "b-very-long-unmodified-file-name-that-has-to-be-cut-off-in-narrow-views.txt",
		"changed/inner.txt", longDir+"/inner.txt", "cleandir/x.txt")
	for _, rel := range []string{"mod.txt", long, "changed/inner.txt", longDir + "/inner.txt", "new.txt"} {
		writeFilesGitMarks(t, repo, rel, "changed")
	}
	del := filepath.Join(root, "repo-del")
	commit(del, "gone.txt", "mod.txt")
	writeFilesGitMarks(t, del, "mod.txt", "changed")
	if err := os.Remove(filepath.Join(del, "gone.txt")); err != nil {
		t.Fatal(err)
	}
}
