package wsdashboard

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// gitTry runs git in dir like gitRun but hands back its failure: a merge
// that stops on a conflict exits non-zero by design.
func gitTry(t *testing.T, dir string, args ...string) error {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	return cmd.Run()
}

// diffRepo is a fresh repository on main with one commit of a, or skips
// without git.
func diffRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	work := filepath.Join(t.TempDir(), "work")
	gitRun(t, filepath.Dir(work), "init", "-q", "-b", "main", work)
	gitCommit(t, work, "a")
	return work
}

func readBadgeCounted(root string) (GitBadge, int) {
	run := &countingBadgeRunner{}
	return readGitBadgeWith(context.Background(), run, root), run.calls
}

func TestSumNumstat(t *testing.T) {
	out := "3\t1\ta.go\n-\t-\timage.png\n0\t7\tgone.txt\n12\t0\tsub/new file.txt\nbogus\n\n"
	if a, d := sumNumstat([]byte(out)); a != 15 || d != 8 {
		t.Fatalf("sumNumstat = +%d -%d, want +15 -8", a, d)
	}
	if a, d := sumNumstat(nil); a != 0 || d != 0 {
		t.Fatalf("empty numstat = +%d -%d", a, d)
	}
}

// TestGitBadgeLineCountsOnlyForADirtyTree: a clean tree costs the read's two
// spawns and carries no line counts; tracked changes (unstaged and staged)
// add one numstat whose sums skip a binary file; untracked files alone have
// no lines and spawn nothing more.
func TestGitBadgeLineCountsOnlyForADirtyTree(t *testing.T) {
	work := diffRepo(t)
	writeFile(t, filepath.Join(work, "bin"), "\x00\x01\x02")
	gitRun(t, work, "add", "bin")
	gitRun(t, work, "commit", "-q", "-m", "bin")

	b, calls := readBadgeCounted(work)
	if b.State != gitOK || calls != 2 || b.AddedLines != 0 || b.DeletedLines != 0 || b.Conflicted != 0 || b.OpState != "" {
		t.Fatalf("clean badge = %+v after %d spawns, want ok after 2", b, calls)
	}
	writeFile(t, filepath.Join(work, "only-new"), "x\ny\n")
	if b, calls = readBadgeCounted(work); b.Untracked != 1 || calls != 2 || b.AddedLines != 0 {
		t.Fatalf("untracked-only badge = %+v after %d spawns", b, calls)
	}

	writeFile(t, filepath.Join(work, "a"), "x\ny\n") // a: +2 -1
	writeFile(t, filepath.Join(work, "s"), "1\n2\n3\n")
	gitRun(t, work, "add", "s") // s: +3, staged
	writeFile(t, filepath.Join(work, "bin"), "\x00\x03")
	b, calls = readBadgeCounted(work)
	if calls != 3 || b.Modified != 2 || b.Staged != 1 || b.AddedLines != 5 || b.DeletedLines != 1 {
		t.Fatalf("dirty badge = %+v after %d spawns, want +5 -1 after 3", b, calls)
	}
}

// TestGitBadgeConflictedMerge: a merge stopped on a conflict reads as
// merging with its unmerged entry counted apart (and still in Modified, as
// the Git page's change count has it); an abort clears both.
func TestGitBadgeConflictedMerge(t *testing.T) {
	work := diffRepo(t)
	gitRun(t, work, "checkout", "-q", "-b", "topic")
	writeFile(t, filepath.Join(work, "a"), "topic\n")
	gitRun(t, work, "commit", "-q", "-am", "topic")
	gitRun(t, work, "checkout", "-q", "main")
	writeFile(t, filepath.Join(work, "a"), "main\n")
	gitRun(t, work, "commit", "-q", "-am", "main")
	if err := gitTry(t, work, "merge", "-q", "topic"); err == nil {
		t.Fatal("the merge did not stop on its conflict")
	}

	b := readGitBadge(work)
	if b.State != gitOK || b.OpState != "merging" || b.Conflicted != 1 || b.Modified != 1 || b.AddedLines == 0 {
		t.Fatalf("conflicted badge = %+v", b)
	}
	gitRun(t, work, "merge", "--abort")
	if b = readGitBadge(work); b.OpState != "" || b.Conflicted != 0 || b.Modified != 0 || b.AddedLines != 0 {
		t.Fatalf("aborted badge = %+v", b)
	}
}

// TestGitOpStateMarkers pins each marker's state and git's precedence
// between markers left together; no directory names nothing.
func TestGitOpStateMarkers(t *testing.T) {
	for _, c := range []struct {
		markers []string
		want    string
	}{
		{nil, ""},
		{[]string{"rebase-merge/"}, "rebasing"},
		{[]string{"rebase-apply/"}, "rebasing"},
		{[]string{"MERGE_HEAD"}, "merging"},
		{[]string{"CHERRY_PICK_HEAD"}, "cherry-picking"},
		{[]string{"REVERT_HEAD"}, "reverting"},
		{[]string{"BISECT_LOG"}, "bisecting"},
		{[]string{"CHERRY_PICK_HEAD", "rebase-merge/"}, "rebasing"},
		{[]string{"BISECT_LOG", "MERGE_HEAD"}, "merging"},
		{[]string{"ORIG_HEAD", "FETCH_HEAD"}, ""},
	} {
		dir := t.TempDir()
		for _, m := range c.markers {
			var err error
			if name, ok := strings.CutSuffix(m, "/"); ok {
				err = os.Mkdir(filepath.Join(dir, name), 0o755)
			} else {
				err = os.WriteFile(filepath.Join(dir, m), nil, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := gitOpState(dir); got != c.want {
			t.Errorf("markers %v: %q, want %q", c.markers, got, c.want)
		}
	}
	if got := gitOpState(""); got != "" {
		t.Errorf("unknown git dir: %q", got)
	}
	if got := gitOpState(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Errorf("missing git dir: %q", got)
	}
}

// TestGitBadgeOpStatePerLinkedWorktree: a linked worktree keeps its markers
// in its own git directory, so an operation in one tree never shows in the
// other. The linked tree is a fixture inside the test's temporary directory.
func TestGitBadgeOpStatePerLinkedWorktree(t *testing.T) {
	work := diffRepo(t)
	linked := filepath.Join(filepath.Dir(work), "linked")
	gitRun(t, work, "worktree", "add", "-q", "-b", "side", linked)

	gitRun(t, linked, "bisect", "start")
	if b := readGitBadge(linked); b.State != gitOK || b.OpState != "bisecting" || b.Branch != "side" {
		t.Fatalf("linked badge = %+v", b)
	}
	if b := readGitBadge(work); b.State != gitOK || b.OpState != "" {
		t.Fatalf("main tree badge during the linked bisect = %+v", b)
	}
	gitRun(t, linked, "bisect", "reset")
	if b := readGitBadge(linked); b.OpState != "" {
		t.Fatalf("linked badge after reset = %+v", b)
	}

	// A cherry-pick stopped in the main tree stays there.
	gitRun(t, work, "checkout", "-q", "-b", "pick")
	writeFile(t, filepath.Join(work, "a"), "pick\n")
	gitRun(t, work, "commit", "-q", "-am", "pick")
	gitRun(t, work, "checkout", "-q", "main")
	writeFile(t, filepath.Join(work, "a"), "main\n")
	gitRun(t, work, "commit", "-q", "-am", "main")
	if err := gitTry(t, work, "cherry-pick", "pick"); err == nil {
		t.Fatal("the cherry-pick did not stop on its conflict")
	}
	if b := readGitBadge(work); b.OpState != "cherry-picking" || b.Conflicted != 1 {
		t.Fatalf("main tree badge during the cherry-pick = %+v", b)
	}
	if b := readGitBadge(linked); b.OpState != "" || b.Conflicted != 0 {
		t.Fatalf("linked badge during the main tree's cherry-pick = %+v", b)
	}
}

// TestGitDataCarriesDiffFigures: the carrier names the conflict count, the
// line counts and the operation only when there is one, so a clean tree's
// carrier is byte-for-byte what it was.
func TestGitDataCarriesDiffFigures(t *testing.T) {
	render := func(r wslive.Repo) string {
		t.Helper()
		regions, err := renderSessionRegions(SessionView{ReplyID: "x", Git: &GitBadge{State: gitOK, Root: "/p", Repo: r, At: 42}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(regions[regionGit].HTML)
	}
	html := render(wslive.Repo{Branch: "main", Modified: 3, Conflicted: 2, AddedLines: 40, DeletedLines: 7, OpState: "merging"})
	if want := `data-untracked="0" data-conflicted="2" data-add="40" data-del="7" data-op="merging"`; !strings.Contains(html, want) {
		t.Fatalf("missing %q in %s", want, html)
	}
	html = render(wslive.Repo{Branch: "main", OpState: `<x>"`})
	if !strings.Contains(html, `data-op="&lt;x&gt;&#34;"`) || strings.Contains(html, "data-add") {
		t.Fatalf("escaped operation alone: %s", html)
	}
	html = render(wslive.Repo{Branch: "main", Upstream: "origin/main"})
	for _, n := range []string{"data-conflicted", "data-add", "data-del", "data-op"} {
		if strings.Contains(html, n) {
			t.Errorf("clean carrier holds %q: %s", n, html)
		}
	}
}

// TestGitWatcherSuppressesUnchangedDiffFigures: a read whose conflict, line
// or operation figures moved tells a change (the stream sends the git
// region); a read that found them all again tells none.
func TestGitWatcherSuppressesUnchangedDiffFigures(t *testing.T) {
	base := wslive.Repo{Branch: "main", Modified: 1}
	op := base
	op.OpState = "rebasing"
	lines := op
	lines.AddedLines, lines.DeletedLines = 3, 1
	conflict := lines
	conflict.Conflicted = 1
	// The last read only closes the books: a root's reads and changes run in
	// order on its one goroutine, so each read sees every change told by
	// the reads before it.
	seq := []wslive.Repo{base, base, op, op, lines, lines, conflict, conflict, conflict}
	f := newFakeGit()
	var mu sync.Mutex
	next, told := 0, 0
	toldBefore := make([]int, len(seq))
	read := func(root string) GitBadge {
		mu.Lock()
		r := seq[next]
		toldBefore[next] = told
		next++
		mu.Unlock()
		f.reads <- root
		return GitBadge{State: gitOK, Root: root, Repo: r}
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	g := newGitWatcher(read, func(string) {
		mu.Lock()
		told++
		mu.Unlock()
	}, stop)
	g.after, g.gap = f.after, 0
	release := g.watch("/repo")
	defer release()
	expectRead(t, f, "/repo")
	for range seq[1:] {
		if !g.refresh("/repo") {
			t.Fatal("refresh refused")
		}
		expectRead(t, f, "/repo")
	}
	mu.Lock()
	got := slices.Clone(toldBefore)
	mu.Unlock()
	if want := []int{0, 1, 1, 2, 2, 3, 3, 4, 4}; !slices.Equal(got, want) {
		t.Fatalf("changes told before each read = %v, want %v", got, want)
	}
	if !sameBadge(GitBadge{Repo: lines, At: 1}, GitBadge{Repo: lines, At: 2}) || sameBadge(GitBadge{Repo: op}, GitBadge{Repo: lines}) {
		t.Fatal("sameBadge must ignore At alone")
	}
}

// TestFollowIgnoresBadgeOnlyFigures: a snapshot never carries the badge's
// own figures, so a badge holding them still agrees with its snapshot.
func TestFollowIgnoresBadgeOnlyFigures(t *testing.T) {
	snap := wslive.Repo{Folder: "p", Branch: "main", Modified: 2}
	badge := snap
	badge.Folder, badge.Conflicted, badge.OpState, badge.AddedLines, badge.DeletedLines = "", 1, "merging", 9, 4
	if followRepo(snap) != followRepo(badge) {
		t.Fatalf("follow compares badge-only figures: %+v vs %+v", followRepo(snap), followRepo(badge))
	}
}

func TestTopbarGitDiffModuleDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function mount() {}"
	writeFile(t, filepath.Join(gen, topbarGitDiffModule), body)
	if got, err := generatedAssetFrom(root, topbarGitDiffModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

// TestTopbarGitDiffAssetRoute: the session page loads the content-hashed
// module, which the session routes serve to an authenticated page only.
func TestTopbarGitDiffAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := topbarGitDiffAsset()
	if name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("topbar-git-diff module missing; build the frontend before building the daemon")
		}
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^topbar-git-diff-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected a content-hashed filename, got %s", name)
	}
	if !bytes.Contains(data, []byte("mount")) || !bytes.Contains(data, []byte("export {")) {
		t.Fatal("the module is missing its compiled exports")
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a.data.TopbarGitDiffFile != name {
		t.Fatalf("pages load %q, want %q", a.data.TopbarGitDiffFile, name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
}
