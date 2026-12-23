package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func fsIgnoreTestOptions(cache *fsIgnoreCache) *fsWalkOptions {
	return &fsWalkOptions{
		protection:  &fsProtection{cred: wsdashboard.NewProviderCredentialProtection()},
		ignoreCache: cache,
	}
}

func fsIgnoreTestStats(t *testing.T, cache *fsIgnoreCache) (entries int, totalBytes, hits, misses, evictions int64) {
	t.Helper()
	entries, totalBytes, hits, misses, evictions = cache.fsIgnoreCacheStats()
	return entries, totalBytes, hits, misses, evictions
}

func TestFSIgnoreCacheHitAndCopy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, ".gitignore", "*.tmp\n!keep.tmp\n")
	target := filepath.Join(root, ".gitignore")
	cache := newFSIgnoreCache(8, 1<<20)

	o := fsIgnoreTestOptions(cache)
	rules := o.readIgnore(target)
	if len(rules) != 2 || o.files != 1 || o.bytes != 16 || o.entries != 1 {
		t.Fatalf("first read: rules=%v files=%d bytes=%d entries=%d", len(rules), o.files, o.bytes, o.entries)
	}
	if entries, _, hits, misses, _ := fsIgnoreTestStats(t, cache); entries != 1 || hits != 0 || misses != 1 {
		t.Fatalf("after first read: entries=%d hits=%d misses=%d", entries, hits, misses)
	}

	// A fresh action re-reads the input under its own budgets (files and
	// bytes are charged again) but hits the cached parse.
	o2 := fsIgnoreTestOptions(cache)
	rules2 := o2.readIgnore(target)
	if len(rules2) != 2 || o2.files != 1 || o2.bytes != 16 || o2.entries != 1 {
		t.Fatalf("hit read must still pay per-action budgets: %+v", o2)
	}
	if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 1 || misses != 1 {
		t.Fatalf("expected one proven hit: hits=%d misses=%d", hits, misses)
	}
	if !fsIgnored(rules2, filepath.Join(root, "x.tmp"), false) || fsIgnored(rules2, filepath.Join(root, "keep.tmp"), false) {
		t.Fatal("cached rules do not match")
	}

	// Returned slices are copies: mutating or appending to one must not
	// leak into the cache or later reads.
	rules2[1].negate = false
	rules2 = append(rules2, fsIgnoreParse(root, "extra\n")...)
	o3 := fsIgnoreTestOptions(cache)
	rules3 := o3.readIgnore(target)
	if len(rules3) != 2 || rules3[0].negate || !rules3[1].negate {
		t.Fatalf("caller mutation leaked into cache: %+v", rules3)
	}
	if _, _, hits, _, _ := fsIgnoreTestStats(t, cache); hits != 2 {
		t.Fatalf("hits=%d want 2", hits)
	}
}

func TestFSIgnoreCacheEviction(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	targets := make(map[string]string)
	for _, name := range []string{"a", "b", "c"} {
		mustWrite(t, root, name+"/.gitignore", "*."+name+"\n")
		targets[name] = filepath.Join(root, name, ".gitignore")
	}
	read := func(cache *fsIgnoreCache, name string) {
		t.Helper()
		if rules := fsIgnoreTestOptions(cache).readIgnore(targets[name]); len(rules) != 1 {
			t.Fatalf("%s: rules=%d", name, len(rules))
		}
	}

	cache := newFSIgnoreCache(2, 1<<20)
	read(cache, "a")
	read(cache, "b")
	read(cache, "c") // evicts a (least recently used)
	read(cache, "a") // miss again, evicts b
	if entries, _, hits, misses, evictions := fsIgnoreTestStats(t, cache); entries != 2 || hits != 0 || misses != 4 || evictions != 2 {
		t.Fatalf("entry eviction: entries=%d hits=%d misses=%d evictions=%d", entries, hits, misses, evictions)
	}

	// A hit refreshes recency: b becomes the eviction victim, not a.
	cache = newFSIgnoreCache(2, 1<<20)
	read(cache, "a")
	read(cache, "b")
	read(cache, "a")
	read(cache, "c")
	read(cache, "b")
	if entries, _, hits, misses, evictions := fsIgnoreTestStats(t, cache); entries != 2 || hits != 1 || misses != 4 || evictions != 2 {
		t.Fatalf("LRU refresh: entries=%d hits=%d misses=%d evictions=%d", entries, hits, misses, evictions)
	}
}

func TestFSIgnoreCacheByteBudget(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, "d1/.gitignore", "*.tmp\n")
	mustWrite(t, root, "d2/.gitignore", "*.tmp\n")
	d1 := filepath.Join(root, "d1", ".gitignore")
	d2 := filepath.Join(root, "d2", ".gitignore")

	probe := newFSIgnoreCache(100, 1<<20)
	if rules := fsIgnoreTestOptions(probe).readIgnore(d1); len(rules) != 1 {
		t.Fatalf("probe read: rules=%d", len(rules))
	}
	_, charge, _, _, _ := fsIgnoreTestStats(t, probe)
	if charge <= 0 {
		t.Fatalf("charge=%d want positive", charge)
	}

	// A cache sized for exactly one entry evicts the first when the
	// second (same-sized) input is admitted.
	cache := newFSIgnoreCache(100, charge)
	fsIgnoreTestOptions(cache).readIgnore(d1)
	fsIgnoreTestOptions(cache).readIgnore(d2)
	if entries, total, _, misses, evictions := fsIgnoreTestStats(t, cache); entries != 1 || total > charge || misses != 2 || evictions != 1 {
		t.Fatalf("byte eviction: entries=%d total=%d misses=%d evictions=%d (charge=%d)", entries, total, misses, evictions, charge)
	}
	fsIgnoreTestOptions(cache).readIgnore(d1)
	if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 0 || misses != 3 {
		t.Fatalf("evicted entry must miss: hits=%d misses=%d", hits, misses)
	}

	// An entry charged above the byte cap is never admitted, but its
	// freshly parsed rules are still returned.
	tiny := newFSIgnoreCache(100, 1)
	if rules := fsIgnoreTestOptions(tiny).readIgnore(d1); len(rules) != 1 {
		t.Fatalf("over-cap read must still parse: rules=%d", len(rules))
	}
	if entries, total, _, _, _ := fsIgnoreTestStats(t, tiny); entries != 0 || total != 0 {
		t.Fatalf("over-cap entry admitted: entries=%d total=%d", entries, total)
	}
}

func TestFSIgnoreCacheSameSizeTimeReplace(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (root, target string, cache *fsIgnoreCache, modTime time.Time) {
		t.Helper()
		root = t.TempDir()
		mustWrite(t, root, ".gitignore", "*.log\n")
		target = filepath.Join(root, ".gitignore")
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		cache = newFSIgnoreCache(8, 1<<20)
		if rules := fsIgnoreTestOptions(cache).readIgnore(target); len(rules) != 1 {
			t.Fatalf("setup read: rules=%d", len(rules))
		}
		return root, target, cache, info.ModTime()
	}
	assertReparsed := func(t *testing.T, root, target string, cache *fsIgnoreCache) {
		t.Helper()
		rules := fsIgnoreTestOptions(cache).readIgnore(target)
		if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 0 || misses != 2 {
			t.Fatalf("same size/time change must miss on validation: hits=%d misses=%d", hits, misses)
		}
		if !fsIgnored(rules, filepath.Join(root, "x.tmp"), false) || fsIgnored(rules, filepath.Join(root, "x.log"), false) {
			t.Fatal("stale rules replayed after same-size/time replacement")
		}
		fsIgnoreTestOptions(cache).readIgnore(target)
		if _, _, hits, _, _ := fsIgnoreTestStats(t, cache); hits != 1 {
			t.Fatalf("reparsed rules must cache: hits=%d", hits)
		}
	}

	t.Run("rename replace", func(t *testing.T) {
		t.Parallel()
		root, target, cache, modTime := setup(t)
		before, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		staged := filepath.Join(root, ".gitignore.staged")
		if err := os.WriteFile(staged, []byte("*.tmp\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(staged, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(staged, target); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			t.Fatalf("precondition size/time changed: %d/%v -> %d/%v", before.Size(), before.ModTime(), after.Size(), after.ModTime())
		}
		assertReparsed(t, root, target, cache)
	})

	t.Run("in-place edit", func(t *testing.T) {
		t.Parallel()
		root, target, cache, modTime := setup(t)
		before, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(target, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte("*.tmp\n"), 0); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(target, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		// Metadata is indistinguishable; only the exact bytes can tell.
		if !wsstate.SameFileMetadata(before, after) {
			t.Fatalf("precondition: metadata should be identical, got %v -> %v", before.ModTime(), after.ModTime())
		}
		assertReparsed(t, root, target, cache)
	})
}

func TestFSIgnoreCacheDeniedAndBudgets(t *testing.T) {
	// No Parallel: subtests lower the process-wide scan caps via setCap.

	t.Run("name denied never serves", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		target := filepath.Join(root, ".gitignore")
		cache := newFSIgnoreCache(8, 1<<20)
		if rules := fsIgnoreTestOptions(cache).readIgnore(target); len(rules) != 1 {
			t.Fatalf("setup read: rules=%d", len(rules))
		}
		denied := &fsWalkOptions{
			protection: &fsProtection{
				cred:  wsdashboard.NewProviderCredentialProtection(),
				guard: &fsCacheGuard{roots: []fsGuardRoot{{segments: fsGuardSegments(root)}}},
			},
			ignoreCache: cache,
		}
		if !denied.protection.DeniesName(target) {
			t.Fatal("precondition: guard must deny the target by name")
		}
		if rules := denied.readIgnore(target); len(rules) != 0 || denied.files != 0 || denied.bytes != 0 {
			t.Fatalf("denied read: rules=%d files=%d bytes=%d", len(rules), denied.files, denied.bytes)
		}
		if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 0 || misses != 1 {
			t.Fatalf("denied read must not serve or look up: hits=%d misses=%d", hits, misses)
		}
	})

	t.Run("deadline never serves", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		target := filepath.Join(root, ".gitignore")
		cache := newFSIgnoreCache(8, 1<<20)
		fsIgnoreTestOptions(cache).readIgnore(target)
		late := fsIgnoreTestOptions(cache)
		late.now = func() time.Time { return time.Unix(30, 0) }
		late.deadline = time.Unix(0, 0)
		if rules := late.readIgnore(target); len(rules) != 0 || late.reason != "time" {
			t.Fatalf("deadline read: rules=%d reason=%q", len(rules), late.reason)
		}
		if _, _, hits, _, _ := fsIgnoreTestStats(t, cache); hits != 0 {
			t.Fatalf("hits=%d want 0", hits)
		}
	})

	t.Run("file cap", func(t *testing.T) {
		setCap(t, &fsGrepMaxFiles, 0)
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		cache := newFSIgnoreCache(8, 1<<20)
		o := fsIgnoreTestOptions(cache)
		if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.reason != "files" || o.files != 0 {
			t.Fatalf("file cap: rules=%d reason=%q files=%d", len(rules), o.reason, o.files)
		}
		if entries, _, _, misses, _ := fsIgnoreTestStats(t, cache); entries != 0 || misses != 0 {
			t.Fatalf("file-capped read admitted/looked up: entries=%d misses=%d", entries, misses)
		}
	})

	t.Run("byte cap before read", func(t *testing.T) {
		setCap(t, &fsGrepScanBytes, 0)
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		cache := newFSIgnoreCache(8, 1<<20)
		o := fsIgnoreTestOptions(cache)
		if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.reason != "bytes" {
			t.Fatalf("byte cap: rules=%d reason=%q", len(rules), o.reason)
		}
		if entries, _, _, _, _ := fsIgnoreTestStats(t, cache); entries != 0 {
			t.Fatalf("byte-capped read admitted: entries=%d", entries)
		}
	})

	t.Run("entry cap", func(t *testing.T) {
		setCap(t, &fsGrepScanEntries, 0)
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		cache := newFSIgnoreCache(8, 1<<20)
		o := fsIgnoreTestOptions(cache)
		if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.reason != "entries" || o.files != 1 || o.entries != 1 {
			t.Fatalf("entry cap: rules=%d reason=%q files=%d entries=%d", len(rules), o.reason, o.files, o.entries)
		}
		if entries, _, _, _, _ := fsIgnoreTestStats(t, cache); entries != 0 {
			t.Fatalf("entry-capped read admitted: entries=%d", entries)
		}
	})

	t.Run("per-file size cap", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(strings.Repeat("x", 1<<20+1)), 0o644); err != nil {
			t.Fatal(err)
		}
		cache := newFSIgnoreCache(8, 1<<20)
		o := fsIgnoreTestOptions(cache)
		if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.files != 1 || o.bytes != 0 {
			t.Fatalf("oversized: rules=%d files=%d bytes=%d", len(rules), o.files, o.bytes)
		}
		if entries, _, _, _, _ := fsIgnoreTestStats(t, cache); entries != 0 {
			t.Fatalf("oversized read admitted: entries=%d", entries)
		}
	})

	t.Run("truncated by scan byte budget", func(t *testing.T) {
		setCap(t, &fsGrepScanBytes, 3)
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.txt\n")
		cache := newFSIgnoreCache(8, 1<<20)
		o := fsIgnoreTestOptions(cache)
		if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.reason != "bytes" || o.files != 1 || o.bytes != 3 {
			t.Fatalf("truncated: rules=%d reason=%q files=%d bytes=%d", len(rules), o.reason, o.files, o.bytes)
		}
		if entries, _, _, misses, _ := fsIgnoreTestStats(t, cache); entries != 0 || misses != 0 {
			t.Fatalf("truncated read admitted/looked up: entries=%d misses=%d", entries, misses)
		}
	})

	t.Run("failed read after admission never serves", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		target := filepath.Join(root, ".gitignore")
		cache := newFSIgnoreCache(8, 1<<20)
		fsIgnoreTestOptions(cache).readIgnore(target)
		if err := os.WriteFile(target, []byte(strings.Repeat("x", 1<<20+1)), 0o644); err != nil {
			t.Fatal(err)
		}
		if rules := fsIgnoreTestOptions(cache).readIgnore(target); len(rules) != 0 {
			t.Fatalf("oversized re-read served stale rules: rules=%d", len(rules))
		}
		if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 0 || misses != 1 {
			t.Fatalf("hits=%d misses=%d want 0/1", hits, misses)
		}
		mustWrite(t, root, ".gitignore", "*.tmp\n")
		if rules := fsIgnoreTestOptions(cache).readIgnore(target); len(rules) != 1 {
			t.Fatalf("restored read: rules=%d", len(rules))
		}
		if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 0 || misses != 2 {
			t.Fatalf("restored read must reparse: hits=%d misses=%d", hits, misses)
		}
	})
}

func TestFSIgnoreCacheExcludeCached(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, ".git/info/exclude", "excluded.txt\n")
	mustWrite(t, root, ".gitignore", "*.tmp\n")
	mustWrite(t, root, "src/.gitignore", "!keep.tmp\n")
	cache := newFSIgnoreCache(8, 1<<20)
	base := filepath.Join(root, "src")

	rules, excluded := fsIgnoreTestOptions(cache).initialIgnore(base)
	if excluded || len(rules) != 2 {
		t.Fatalf("initialIgnore: rules=%d excluded=%v", len(rules), excluded)
	}
	if entries, _, hits, misses, _ := fsIgnoreTestStats(t, cache); entries != 2 || hits != 0 || misses != 2 {
		t.Fatalf("first action: entries=%d hits=%d misses=%d", entries, hits, misses)
	}

	// A second action re-reads both inputs under its budgets but hits
	// both cached parses.
	o2 := fsIgnoreTestOptions(cache)
	rules2, excluded := o2.initialIgnore(base)
	if excluded || len(rules2) != 2 || o2.files != 2 {
		t.Fatalf("second action: rules=%d excluded=%v files=%d", len(rules2), excluded, o2.files)
	}
	if _, _, hits, misses, _ := fsIgnoreTestStats(t, cache); hits != 2 || misses != 2 {
		t.Fatalf("exclude/.gitignore hits: hits=%d misses=%d", hits, misses)
	}
	if !fsIgnored(rules2, filepath.Join(root, "excluded.txt"), false) || !fsIgnored(rules2, filepath.Join(root, "src", "x.tmp"), false) {
		t.Fatal("cached exclude/ancestor rules do not match")
	}
	// Callers append to the returned slice in initialIgnore; the cache
	// must stay intact across actions.
	rules2 = append(rules2, fsIgnoreParse(root, "extra\n")...)
	if rules3, _ := fsIgnoreTestOptions(cache).initialIgnore(base); len(rules3) != 2 {
		t.Fatalf("caller append leaked into cache: rules=%d", len(rules3))
	}
}

func TestFSIgnoreCacheWorktreeExcludeReadsUncached(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	common := t.TempDir()
	mustWrite(t, common, "info/exclude", "secret.txt\n")
	mustWrite(t, common, "worktrees/test/commondir", "../..\n")
	mustWrite(t, root, ".git", "gitdir: "+filepath.Join(common, "worktrees", "test")+"\n")
	cache := newFSIgnoreCache(8, 1<<20)

	o1 := fsIgnoreTestOptions(cache)
	rules, _ := o1.initialIgnore(root)
	if len(rules) != 1 || !fsIgnored(rules, filepath.Join(root, "secret.txt"), false) {
		t.Fatalf("worktree exclude: rules=%v", rules)
	}
	// The .git pointer and commondir reads stay uncached plain reads;
	// only the exclude parse is admitted.
	if o1.files != 3 {
		t.Fatalf("files=%d want 3 (.git, commondir, exclude)", o1.files)
	}
	if entries, _, _, misses, _ := fsIgnoreTestStats(t, cache); entries != 1 || misses != 1 {
		t.Fatalf("entries=%d misses=%d want the exclude only", entries, misses)
	}

	o2 := fsIgnoreTestOptions(cache)
	if _, _ = o2.initialIgnore(root); o2.files != 3 {
		t.Fatalf("second action files=%d want 3 uncached reads charged again", o2.files)
	}
	if _, _, hits, _, _ := fsIgnoreTestStats(t, cache); hits != 1 {
		t.Fatalf("hits=%d want 1 (exclude parse)", hits)
	}
}

func TestFSIgnoreCacheConcurrentReaders(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, ".gitignore", "*.tmp\n!keep.tmp\n")
	target := filepath.Join(root, ".gitignore")
	cache := newFSIgnoreCache(8, 1<<20)

	const readers, rounds = 16, 4
	start := make(chan struct{})
	var wg sync.WaitGroup
	ok := make([]bool, readers)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			good := true
			for range rounds {
				o := fsIgnoreTestOptions(cache)
				rules := o.readIgnore(target)
				if len(rules) != 2 || o.files != 1 ||
					!fsIgnored(rules, filepath.Join(root, "x.tmp"), false) ||
					fsIgnored(rules, filepath.Join(root, "keep.tmp"), false) {
					good = false
				}
			}
			ok[slot] = good
		}(i)
	}
	close(start)
	wg.Wait()
	for i, good := range ok {
		if !good {
			t.Fatalf("reader %d saw wrong rules", i)
		}
	}
	entries, _, hits, misses, _ := fsIgnoreTestStats(t, cache)
	if entries != 1 || hits+misses != readers*rounds || hits == 0 {
		t.Fatalf("concurrent stats: entries=%d hits=%d misses=%d", entries, hits, misses)
	}
}

func TestFSIgnoredScopeParity(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	combined := append(fsIgnoreParse(root, "*.tmp\n!keep.tmp\n/cache-only.txt\ncache/\n"),
		fsIgnoreParse(sub, "keep.tmp\n!special.tmp\nlocal/\n")...)
	ordered := append(fsIgnoreParse(root, "*.txt\n"),
		fsIgnoreParse(filepath.Join(root, "a"), "!*.txt\n")...)

	for _, tc := range []struct {
		rules []fsIgnoreRule
		path  string
		dir   bool
		want  bool
	}{
		{combined, "x.tmp", false, true},
		{combined, "keep.tmp", false, false},
		{combined, "sub/keep.tmp", false, true}, // later scope re-ignores: last match wins across groups
		{combined, "sub/special.tmp", false, false},
		{combined, "sub/x.tmp", false, true},
		{combined, "cache", true, true},
		{combined, "cache", false, false}, // directory-only rule fast-skips files
		{combined, "sub/local", true, true},
		{combined, "local", true, false}, // sub scope must not leak outside
		{combined, "cache-only.txt", false, true},
		{combined, "sub/cache-only.txt", false, false},
		{combined, "sub", true, false},
		{ordered, "a/b.txt", false, false},
		{ordered, "b.txt", false, true},
		{ordered, "a/sub/b.txt", false, false},
		{nil, "x.tmp", false, false},
	} {
		got := fsIgnored(tc.rules, filepath.Join(root, filepath.FromSlash(tc.path)), tc.dir)
		if got != tc.want {
			t.Fatalf("path=%q dir=%v ignored=%v want %v", tc.path, tc.dir, got, tc.want)
		}
	}

	// A basename rule in a nested scope matches at any depth below that
	// scope, and nowhere outside it.
	nested := fsIgnoreParse(sub, "*.tmp\n")
	if fsIgnored(nested, filepath.Join(root, "x.tmp"), false) {
		t.Fatal("nested basename rule leaked to parent")
	}
	if !fsIgnored(nested, filepath.Join(root, "sub", "deep", "x.tmp"), false) {
		t.Fatal("nested basename rule missed below its scope")
	}
}
