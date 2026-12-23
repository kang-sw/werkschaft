package regexcache

import (
	"regexp"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

func mustCompile(t *testing.T, c *Cache, pattern string) *regexp.Regexp {
	t.Helper()
	re, err := c.Compile(pattern)
	if err != nil {
		t.Fatalf("Compile(%q): %v", pattern, err)
	}
	return re
}

func TestCompileCachesSameInstance(t *testing.T) {
	c := New(4, 1<<20)
	first := mustCompile(t, c, `foo.*bar`)
	second := mustCompile(t, c, `foo.*bar`)
	if first != second {
		t.Fatalf("repeated Compile returned different instances: %p vs %p", first, second)
	}
	if !first.MatchString("xxfoo--baryy") || first.MatchString("foo--baz") {
		t.Fatalf("cached regexp matched incorrectly: %q", first.String())
	}
	if got := len(c.items); got != 1 {
		t.Fatalf("cache holds %d entries, want 1", got)
	}
}

func TestCompileProcessSingleton(t *testing.T) {
	first, err := Compile(`regexcache-singleton-probe`)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Compile(`regexcache-singleton-probe`)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("package Compile returned different instances: %p vs %p", first, second)
	}
}

func TestCompileTransformKeySeparation(t *testing.T) {
	c := New(16, 1<<20)
	plain := mustCompile(t, c, `foo`)
	fold := mustCompile(t, c, `(?i)foo`)
	quoted := mustCompile(t, c, regexp.QuoteMeta("f.o"))
	rawDot := mustCompile(t, c, `f.o`)
	if plain == fold {
		t.Fatal("(?i) transform must not share the plain pattern's instance")
	}
	if quoted == rawDot {
		t.Fatal("QuoteMeta transform must not share the raw pattern's instance")
	}
	if !fold.MatchString("FOO") || plain.MatchString("FOO") {
		t.Fatal("(?i) key separation changed match semantics")
	}
	if !quoted.MatchString("f.o") || quoted.MatchString("fxo") {
		t.Fatal("QuoteMeta instance does not match literally")
	}
	if !rawDot.MatchString("fxo") {
		t.Fatal("raw instance lost its wildcard semantics")
	}
}

func TestCompileErrorsUncachedAndExact(t *testing.T) {
	c := New(4, 1<<20)
	for _, pattern := range []string{`[`, `*bad`, `a{2,1}`, `(?P<>x)`, `\p{NoSuchClass}`} {
		_, wantErr := regexp.Compile(pattern)
		if wantErr == nil {
			t.Fatalf("test pattern %q unexpectedly compiles", pattern)
		}
		for attempt := 0; attempt < 2; attempt++ {
			_, err := c.Compile(pattern)
			if err == nil {
				t.Fatalf("Compile(%q) attempt %d: nil error, want %v", pattern, attempt, wantErr)
			}
			if err.Error() != wantErr.Error() {
				t.Fatalf("Compile(%q) error = %q, want exact %q", pattern, err, wantErr)
			}
		}
	}
	if got := len(c.items); got != 0 {
		t.Fatalf("failed compiles left %d cached entries, want 0", got)
	}
	if c.total != 0 {
		t.Fatalf("failed compiles left %d charge, want 0", c.total)
	}
	// A valid pattern still compiles and caches after the failures.
	re := mustCompile(t, c, `ok`)
	if re != mustCompile(t, c, `ok`) {
		t.Fatal("valid pattern after errors was not cached")
	}
}

func TestCompileEmptyPattern(t *testing.T) {
	c := New(4, 1<<20)
	re := mustCompile(t, c, "")
	if !re.MatchString("") || !re.MatchString("anything") {
		t.Fatal("empty pattern should match every string")
	}
	if again := mustCompile(t, c, ""); again != re {
		t.Fatal("empty pattern was not cached as one instance")
	}
}

func TestLRUEvictsLeastRecentlyUsedByEntries(t *testing.T) {
	c := New(2, 1<<20)
	p1 := mustCompile(t, c, `one`)
	p2 := mustCompile(t, c, `two`)
	if again := mustCompile(t, c, `one`); again != p1 {
		t.Fatal("touch of `one` should hit")
	}
	// `two` is now least recently used; admitting `three` evicts it.
	p3 := mustCompile(t, c, `three`)
	_ = p3
	if again := mustCompile(t, c, `one`); again != p1 {
		t.Fatal("`one` should survive eviction of the least-recently-used entry")
	}
	if again := mustCompile(t, c, `two`); again == p2 {
		t.Fatal("evicted `two` should recompile to a fresh instance")
	}
	if got := len(c.items); got != 2 {
		t.Fatalf("cache holds %d entries, want the cap of 2", got)
	}
}

func TestLRUEvictsByByteCharge(t *testing.T) {
	// Each pattern below charges len(pattern)+expandedCost = 21+21 = 42,
	// so a 100-unit budget holds two of them but not three.
	c := New(100, 100)
	p1 := mustCompile(t, c, strings.Repeat("a", 20)+"1")
	p2 := mustCompile(t, c, strings.Repeat("a", 20)+"2")
	if c.total > 100 {
		t.Fatalf("charge %d exceeds budget 100 after two admits", c.total)
	}
	_ = mustCompile(t, c, strings.Repeat("a", 20)+"3")
	if c.total > 100 {
		t.Fatalf("charge %d exceeds budget 100 after eviction", c.total)
	}
	if again := mustCompile(t, c, strings.Repeat("a", 20)+"2"); again != p2 {
		t.Fatal("second entry should survive byte-budget eviction")
	}
	if again := mustCompile(t, c, strings.Repeat("a", 20)+"1"); again == p1 {
		t.Fatal("least-recently-used entry should have been evicted by byte budget")
	}
}

func TestOverlengthPatternCompilesWithoutAdmission(t *testing.T) {
	c := New(4, 1<<20)
	pattern := strings.Repeat("a", maxPatternBytes+1)
	first := mustCompile(t, c, pattern)
	second := mustCompile(t, c, pattern)
	if first == second {
		t.Fatal("overlength pattern must compile without admission, not be cached")
	}
	if !first.MatchString(pattern) {
		t.Fatal("overlength pattern compiled incorrectly")
	}
	if got := len(c.items); got != 0 {
		t.Fatalf("overlength pattern left %d entries, want 0", got)
	}
}

func TestCountedRepeatExpansionNotAdmitted(t *testing.T) {
	c := New(4, 1<<20)
	// Short spellings whose counted repeats expand far beyond the
	// per-entry cost cap must not be admitted.
	for _, pattern := range []string{`(?:abc){1000}`, `(?:abcd){600}`, `(?:\pL){100}`} {
		first := mustCompile(t, c, pattern)
		second := mustCompile(t, c, pattern)
		if first == second {
			t.Fatalf("pattern %q expands past the admission cap but was cached", pattern)
		}
	}
	if got := len(c.items); got != 0 {
		t.Fatalf("expanded patterns left %d entries, want 0", got)
	}
}

func TestAdmittedPatternDoesNotRetainCallerBacking(t *testing.T) {
	c := New(4, 1<<20)
	big := strings.Repeat("z", 1<<20) + "abc"
	pattern := big[len(big)-3:]
	re := mustCompile(t, c, pattern)
	if re.String() != "abc" {
		t.Fatalf("compiled %q, want %q", re.String(), "abc")
	}
	if unsafe.StringData(re.String()) == unsafe.StringData(pattern) {
		t.Fatal("compiled expression retains the caller's large backing array")
	}
	c.mu.Lock()
	front := c.order.Front()
	c.mu.Unlock()
	if front == nil {
		t.Fatal("admitted pattern missing from cache")
	}
	key := front.Value.(*entry).key
	if unsafe.StringData(key) == unsafe.StringData(pattern) {
		t.Fatal("cache key retains the caller's large backing array")
	}
}

func TestNewDefaults(t *testing.T) {
	c := New(0, 0)
	if c.maxEntries != DefaultMaxEntries || c.maxBytes != DefaultMaxBytes {
		t.Fatalf("New(0,0) limits = %d/%d, want defaults %d/%d",
			c.maxEntries, c.maxBytes, DefaultMaxEntries, DefaultMaxBytes)
	}
}

func TestCompileConcurrentSharedInstances(t *testing.T) {
	c := New(64, 1<<20)
	patterns := []string{`alpha`, `(?i)beta`, `[0-9]+`, `gamma|delta`}
	const workers = 8
	const rounds = 25
	results := make([][]*regexp.Regexp, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			results[w] = make([]*regexp.Regexp, rounds*len(patterns))
			for r := 0; r < rounds; r++ {
				for i, pattern := range patterns {
					re, err := c.Compile(pattern)
					if err != nil {
						errs[w] = err
						return
					}
					results[w][r*len(patterns)+i] = re
				}
			}
		}(w)
	}
	wg.Wait()
	for w := range errs {
		if errs[w] != nil {
			t.Fatalf("worker %d: %v", w, errs[w])
		}
	}
	for i, pattern := range patterns {
		want := results[0][i]
		if want == nil {
			t.Fatalf("pattern %q: nil result", pattern)
		}
		for w := range results {
			for r := 0; r < rounds; r++ {
				if got := results[w][r*len(patterns)+i]; got != want {
					t.Fatalf("pattern %q: worker %d round %d got %p, want shared %p", pattern, w, r, got, want)
				}
			}
		}
	}
	if !results[0][2].MatchString("abc123") {
		t.Fatal("concurrently compiled [0-9]+ does not match")
	}
}
