package wsstate

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCloneProjectDirMemo(t *testing.T) {
	repo := initRepo(t)
	opts := Options{CacheHome: t.TempDir()}
	layout, _, _, err := NewManager(opts).Resolve(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CloneProjectDir(opts, repo)
	if err != nil || got != layout.ProjectDir {
		t.Fatalf("clone dir = %s, %v; want %s", got, err, layout.ProjectDir)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("CloneProjectDir created directory: %v", err)
	}
	// PATH is not a GIT_* identity input. A warm call with git unavailable must
	// still succeed, with no .git stat. The clean absolute anchor is the key.
	opts.Env = gitEnvWithoutGit(t)
	before := FileIOCounters()["file_io_total"]
	for i := 0; i < 3; i++ {
		warm, err := CloneProjectDir(opts, filepath.Join(repo, ".")+string(os.PathSeparator))
		if err != nil || warm != got {
			t.Fatalf("memo = %s, %v", warm, err)
		}
	}
	if n := FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("memo attempted %d file operations", n)
	}
	other := opts
	other.CacheHome = t.TempDir()
	moved, err := CloneProjectDir(other, repo)
	otherCacheRoot, cacheErr := CacheRoot(other)
	if err != nil || cacheErr != nil || filepath.Base(moved) != filepath.Base(got) || filepath.Dir(moved) != filepath.Join(otherCacheRoot, "proj") {
		t.Fatalf("cache-independent identity = %s, %v", moved, err)
	}
	if _, err := CloneProjectDir(opts, ""); err == nil {
		t.Fatal("empty anchor accepted")
	}
}

func TestCloneProjectDirConcurrentPlainFolder(t *testing.T) {
	root := t.TempDir()
	opts := Options{CacheHome: t.TempDir()}
	results := make(chan string, 2)
	errs := make(chan error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			path, err := CloneProjectDir(opts, root)
			results <- path
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	cacheRoot, err := CacheRoot(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cacheRoot, "proj", shortHash(canonicalForTest(t, root)))
	for got := range results {
		if got != want {
			t.Fatalf("plain folder = %s; want %s", got, want)
		}
	}
}
