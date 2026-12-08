package wsstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func identityTestWindow(t *testing.T) *time.Time {
	t.Helper()
	now := time.Now()
	old := gitIdentityWindow.Load()
	gitIdentityWindow.Store(newGitIdentityWindow(func() time.Time { return now }, 3*time.Second))
	t.Cleanup(func() { gitIdentityWindow.Store(old) })
	return &now
}

// Sum every site, so moving an operation to another wrapper still counts.
func identityTestIO(operation string) int64 {
	var total int64
	for site, n := range FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:") && (operation == "" || strings.HasSuffix(site, ":"+operation)) {
			total += n
		}
	}
	return total
}

func TestGitIdentityDaemonWindowAndStandaloneStats(t *testing.T) {
	repo := initRepo(t)
	old := gitIdentityWindow.Swap(nil)
	t.Cleanup(func() { gitIdentityWindow.Store(old) })
	resolve := func() {
		t.Helper()
		if _, _, _, err := gitIdentity(nil, repo); err != nil {
			t.Fatal(err)
		}
	}
	resolve()
	before := identityTestIO("stat")
	for range 10 {
		resolve()
	}
	if delta := identityTestIO("stat") - before; delta != 10 {
		t.Fatalf("standalone stats = %d, want 10", delta)
	}
	now := identityTestWindow(t)
	// Seed this window's clock domain rather than reusing a wall-clock stamp.
	forgetGitIdentityRoot(repo)
	resolve()
	before = identityTestIO("")
	for range 10 {
		resolve()
	}
	if delta := identityTestIO("") - before; delta != 0 {
		t.Fatalf("daemon warm operations = %d, want 0", delta)
	}
	*now = now.Add(3 * time.Second)
	before = identityTestIO("stat")
	resolve()
	resolve()
	if delta := identityTestIO("stat") - before; delta != 1 {
		t.Fatalf("expired window stats = %d, want 1", delta)
	}
	ForgetPlainRoot(repo)
	if _, ok := gitIdentities.Load(gitIdentityKey(nil, repo)); ok {
		t.Fatal("root invalidation kept identity")
	}
	before = identityTestIO("stat")
	resolve()
	if delta := identityTestIO("stat") - before; delta != 1 {
		t.Fatalf("invalidated stats = %d, want 1", delta)
	}
}

func TestGitIdentityWindowBounds(t *testing.T) {
	for _, tc := range []struct{ in, want time.Duration }{
		{-time.Second, 2 * time.Second}, {time.Second, 2 * time.Second},
		{3 * time.Second, 3 * time.Second}, {time.Hour, 5 * time.Second},
	} {
		if got := newGitIdentityWindow(time.Now, tc.in).duration; got != tc.want {
			t.Fatalf("window(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
	old := gitIdentityWindow.Load()
	EnableGitIdentityWindow()
	t.Cleanup(func() { gitIdentityWindow.Store(old) })
	if got := gitIdentityWindow.Load().duration; got != 3*time.Second {
		t.Fatalf("default = %v", got)
	}
}

func TestGitIdentityDaemonWindowKeepsRacyGitfileRule(t *testing.T) {
	identityTestWindow(t)
	repo := initRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, repo, "worktree", "add", "--detach", linked, "HEAD")
	// Pin an explicitly recent mtime; no wall-clock wait is needed.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(linked, ".git"), future, future); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, _, err := gitIdentity(nil, linked); err != nil {
			t.Fatal(err)
		}
	}
	entry, ok := gitIdentities.Load(gitIdentityKey(nil, linked))
	if !ok || entry.(gitIdentityEntry).stable {
		t.Fatal("recent gitfile was marked stable")
	}
	before := identityTestIO("stat")
	if _, _, _, err := gitIdentity(nil, linked); err != nil {
		t.Fatal(err)
	}
	if delta := identityTestIO("stat") - before; delta != 1 {
		t.Fatalf("racy gitfile stats = %d, want 1", delta)
	}
}
