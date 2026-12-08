package wsstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadFileCachedLeaseWarmExpiryAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		got, err := ReadFileCachedWithLease(path, 2*time.Second)
		if err != nil || string(got) != want {
			t.Fatalf("read=%q %v want %q", got, err, want)
		}
	}
	read("before")
	before := FileIOCounters()["file_io_total"]
	for range 20 {
		read("before")
	}
	if n := FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("warm reads: %d file operations", n)
	}
	if err := os.WriteFile(path, []byte("after!"), 0600); err != nil {
		t.Fatal(err)
	}
	read("before")
	readCache.mu.Lock()
	entry := readCache.entries[path]
	entry.checkedAt = time.Now().Add(-2 * time.Second)
	readCache.entries[path] = entry
	readCache.mu.Unlock()
	read("after!")
	if err := os.WriteFile(path, []byte("local!"), 0600); err != nil {
		t.Fatal(err)
	}
	InvalidateReadCache(path)
	read("local!")
	// A leased recent read cannot weaken the stat-always security reader.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFileCached(path); err != nil || string(got) != "secret" {
		t.Fatalf("stat-always racy read=%q %v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFileCached(path); !os.IsNotExist(err) {
		t.Fatalf("stat-always delete=%v", err)
	}
	if _, err := ReadFileCachedWithLease(path, 2*time.Second); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	before = FileIOCounters()["file_io_total"]
	if _, err := ReadFileCachedWithLease(path, 2*time.Second); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if n := FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("leased absent config=%d file operations", n)
	}
}

func TestReadCachePrefixAndInflightInvalidation(t *testing.T) {
	dir := t.TempDir()
	path, sibling := filepath.Join(dir, "config"), dir+"-sibling"
	for _, p := range []string{path, sibling} {
		if err := os.WriteFile(p, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFileCachedWithLease(p, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Remove(sibling) })
	readCache.mu.Lock()
	epoch := readCache.epoch
	entry := readCache.entries[path]
	readCache.mu.Unlock()
	InvalidateReadCachePrefix(dir)
	publishReadCache(path, entry, epoch) // stale I/O completing after invalidation
	readCache.mu.Lock()
	_, stale := readCache.entries[path]
	_, kept := readCache.entries[sibling]
	readCache.mu.Unlock()
	if stale || !kept {
		t.Fatalf("invalidated=%v sibling-kept=%v", !stale, kept)
	}
}

func TestGitIdentityLeaseWarmAndExplicitInvalidation(t *testing.T) {
	oldWindow := gitIdentityWindow.Load()
	EnableGitIdentityWindow()
	t.Cleanup(func() { gitIdentityWindow.Store(oldWindow) })
	repo := initRepo(t)
	if _, _, _, err := gitIdentity(nil, repo); err != nil {
		t.Fatal(err)
	}
	before := FileIOCounters()["file_io_total"]
	for range 10 {
		if _, _, _, err := gitIdentity(nil, repo); err != nil {
			t.Fatal(err)
		}
	}
	if n := FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("warm git identity: %d file operations", n)
	}
	ForgetPlainRoot(repo)
	if _, ok := gitIdentities.Load(gitIdentityKey(nil, repo)); ok {
		t.Fatal("explicit root invalidation retained Git identity")
	}
}

func TestGitIdentityKeyPreservesEnvironmentPrefixSemantics(t *testing.T) {
	env := []string{"PATH=lowercase", "GIT_DIR=One", "git_dir=Two", "gıT_x=unicode", "GIT_=duplicate", "GIT_=duplicate", "GIT", "GIT=ignored"}
	want := "/root"
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			want += "\x00" + kv
		}
	}
	if got := gitIdentityKey(env, "/root"); got != want {
		t.Fatalf("key=%q want %q", got, want)
	}
	t.Setenv("GIT_WAVE_A2_TEST", "first")
	first := gitIdentityKey(nil, "/root")
	t.Setenv("GIT_WAVE_A2_TEST", "second")
	if first == gitIdentityKey(nil, "/root") {
		t.Fatal("nil environment did not stay live")
	}
}
