package wsstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeHashMemo(t *testing.T) {
	repo := initRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, repo, "worktree", "add", "-b", "hash-test", linked, "HEAD")
	for _, root := range []string{linked, repo} {
		opts := Options{CacheHome: t.TempDir()}
		_, _, wt, err := NewManager(opts).Resolve(root)
		if err != nil {
			t.Fatal(err)
		}
		got, err := WorktreeHash(opts, root)
		if err != nil || got != wt.WorktreeKey && !strings.HasSuffix(wt.WorktreeKey, "@"+got) || len(got) != 8 {
			t.Fatalf("hash=%q err=%v want=%q", got, err, wt.WorktreeKey)
		}
		if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
			t.Fatal(err)
		}
		before := FileIOCounters()["file_io_total"]
		again, err := WorktreeHash(opts, root)
		if err != nil || again != got {
			t.Fatalf("warm hash=%q err=%v", again, err)
		}
		if n := FileIOCounters()["file_io_total"] - before; n != 0 {
			t.Fatalf("warm file operations=%d", n)
		}
	}
}
