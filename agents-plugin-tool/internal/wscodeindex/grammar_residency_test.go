package wscodeindex

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

// The residency tests observe the process-global grammarruntime embedded
// cache, the catalog reader and the package-level SQL lease count
// (grammar_runtime.go). None of the tests touching that state calls
// t.Parallel at the top level, so no other test of the package overlaps
// them; parallel subtests stay inside their own top-level test. Cache counts
// are compared as deltas, so a leftover entry from another test cannot fail
// an assertion here.

// embeddedLoaded is the number of decoded entries in the runtime's cache.
func embeddedLoaded() int {
	n, _ := grammarruntime.EmbeddedLanguageCacheStats()
	return n
}

// sqlLeases reads the package-level SQL residency count.
func sqlLeases() int {
	rt := &grammarRuntime
	rt.sqlMu.Lock()
	defer rt.sqlMu.Unlock()
	return rt.sqlRefs
}

// residentSQLSum is the digest of the SQL blob held resident, zero when none.
func residentSQLSum() [sha256.Size]byte {
	rt := &grammarRuntime
	rt.sqlMu.Lock()
	defer rt.sqlMu.Unlock()
	return rt.sqlSum
}

func loaderHasKey(l *grammarLoader, key grammarKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.langs[key]
	return ok
}

func loaderMissesAndFetches(l *grammarLoader) (misses, fetches int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.misses), len(l.fetches)
}

// requireNoSQLLease fails a test that needs the SQL residency to start
// empty; a non-zero count here means an earlier test leaked a lease.
func requireNoSQLLease(t *testing.T) {
	t.Helper()
	if n := sqlLeases(); n != 0 {
		t.Fatalf("%d SQL leases are held before the test starts; an earlier test leaked one", n)
	}
}

// assertNotResident checks that name's blob is neither decoded in the
// runtime's cache nor served by the catalog reader, and that the cache did
// not grow past before. For sql it requires that no SQL lease is held.
func assertNotResident(t *testing.T, name string, before int) {
	t.Helper()
	file := name + ".bin"
	if after := embeddedLoaded(); after > before {
		t.Errorf("embedded cache grew from %d to %d entries after %s", before, after, name)
	}
	if _, _, err := readServedGrammarBlob(file); err == nil {
		t.Errorf("catalog still serves %s", file)
	}
	if name == sqlGrammarName {
		if n := sqlLeases(); n != 0 {
			t.Errorf("%d SQL leases still held", n)
		}
	}
	// Unloading reports whether the entry was still cached.
	if grammarruntime.UnloadEmbeddedLanguage(file) {
		t.Errorf("%s stayed in the embedded cache", file)
	}
}

// writeBlob writes data as name.bin into a new temp dir and returns the dir.
func writeBlob(t *testing.T, name string, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name+".bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeCacheBlob writes data as name.bin into a new cache root's grammar dir
// and returns the root.
func writeCacheBlob(t *testing.T, name string, data []byte) string {
	t.Helper()
	root := t.TempDir()
	dir := grammarCacheDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func offlineLoader(t *testing.T, blobs map[string][]byte) (*grammarLoader, *refusingTransport) {
	t.Helper()
	sums := grammarSums{blobs: map[string][sha256.Size]byte{}}
	for name, data := range blobs {
		sums.blobs[name] = sha256.Sum256(data)
	}
	rt := &refusingTransport{}
	l := newGrammarLoaderWith(sums, nil, &http.Client{Transport: rt}, offlinePackURL)
	t.Cleanup(l.close)
	return l, rt
}

// sqlDollarSource has a dollar-quoted function body; only the SQL external
// scanner (SqlExternalScanner.Scan, which re-fetches its language through
// SqlLanguage) lexes the $$ tags and the content between them.
const sqlDollarSource = "CREATE FUNCTION f() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;\n"

// parseDollarQuoted parses sqlDollarSource and checks the tree holds the
// dollar-quoted string the external scanner produced. A panic in the scanner
// is returned as an error, so a parse in a goroutine cannot crash the binary.
func parseDollarQuoted(lang *gotreesitter.Language) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("SQL parse panicked: " + strings.TrimSpace(stringOf(r)))
		}
	}()
	src := []byte(sqlDollarSource)
	tree, err := gotreesitter.NewParser(lang).Parse(src)
	if err != nil {
		return err
	}
	defer tree.Release()
	root := tree.RootNode()
	if root == nil || root.HasError() {
		return errors.New("SQL parse has errors")
	}
	var found bool
	var walk func(n *gotreesitter.Node)
	walk = func(n *gotreesitter.Node) {
		if n.Type(lang) == "string" && n.Text(src) == "$$ SELECT 1 $$" {
			for i := 0; i < n.ChildCount(); i++ {
				if c := n.Child(i); c.Type(lang) == "content" && c.Text(src) == " SELECT 1 " {
					found = true
				}
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(root)
	if !found {
		return errors.New("SQL parse has no dollar-quoted string with scanned content")
	}
	return nil
}

func stringOf(v any) string {
	if err, ok := v.(error); ok {
		return err.Error()
	}
	if s, ok := v.(string); ok {
		return s
	}
	return "non-string panic value"
}

// evictAll pushes every older entry out of l's LRU by leasing
// grammarCacheEntries fresh json keys, each under its own LocalDir.
func evictAll(t *testing.T, l *grammarLoader, jsonData []byte) {
	t.Helper()
	for i := 0; i < grammarCacheEntries; i++ {
		lang, release, status, err := l.lease(context.Background(), Options{LocalDir: writeBlob(t, "json", jsonData)}, "json")
		release()
		if lang == nil {
			t.Fatalf("eviction lease %d: status=%q err=%v", i, status, err)
		}
	}
}

// regzipped returns data, a gzip stream, recompressed at another level: other
// bytes that decode to the same grammar.
func regzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(buf.Bytes(), data) {
		t.Fatal("recompressed SQL blob equals the original")
	}
	if len(buf.Bytes()) > maxGrammarBlobBytes {
		t.Fatalf("recompressed SQL blob has %d bytes, over the blob bound", buf.Len())
	}
	return buf.Bytes()
}

// TestGrammarResidencyNonSQLUnloaded checks that no non-SQL load, direct or
// through a loader lease, leaves its blob decoded in the runtime's cache or
// served by the catalog reader.
func TestGrammarResidencyNonSQLUnloaded(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	names := []string{"go", "json", "rust", "python", "javascript", "c"}
	blobs := map[string][]byte{}
	for _, name := range names {
		blobs[name] = pinnedGrammarBlob(t, moduleDir, name)
	}
	for _, name := range names {
		before := embeddedLoaded()
		lang, release, err := loadGrammarLanguage(name, blobs[name])
		if err != nil || lang == nil {
			t.Fatalf("load %s: lang=%v err=%v", name, lang != nil, err)
		}
		release()
		assertNotResident(t, name, before)
	}
	l, rt := offlineLoader(t, blobs)
	local := t.TempDir()
	for name, data := range blobs {
		if err := os.WriteFile(filepath.Join(local, name+".bin"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		before := embeddedLoaded()
		lang, release, status, err := l.lease(context.Background(), Options{LocalDir: local}, name)
		if lang == nil {
			t.Fatalf("lease %s: status=%q err=%v", name, status, err)
		}
		assertNotResident(t, name, before)
		release()
		// The language outlives its unloaded cache entry.
		if name == "json" {
			parseClean(t, lang, `{"a": [1, 2]}`)
		}
	}
	if rt.calls.Load() != 0 {
		t.Fatal("a local lease reached the network")
	}
}

// TestGrammarResidencyParallelSameName loads "json" concurrently from two
// different blobs, the real json.bin and go.bin's bytes written as json.bin,
// and checks every load returns the language decoded from its own bytes.
func TestGrammarResidencyParallelSameName(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	sources := map[string][]byte{
		"json": pinnedGrammarBlob(t, moduleDir, "json"),
		"go":   pinnedGrammarBlob(t, moduleDir, "go"),
	}
	refs := map[string]*gotreesitter.Language{}
	for src, data := range sources {
		ref, err := grammarruntime.DecodeAndCertifyLanguageBlob("json", data)
		if err != nil {
			t.Fatalf("reference decode of %s bytes as json: %v", src, err)
		}
		refs[src] = ref
	}
	if slices.Equal(refs["json"].SymbolNames, refs["go"].SymbolNames) {
		t.Fatal("the two json blobs decode to the same symbol table; the test cannot tell them apart")
	}
	before := embeddedLoaded()
	const iterations = 20
	t.Run("group", func(t *testing.T) {
		for src, data := range sources {
			dir := writeBlob(t, "json", data)
			sums := grammarSums{blobs: map[string][sha256.Size]byte{"json": sha256.Sum256(data)}}
			want := refs[src].SymbolNames
			t.Run(src, func(t *testing.T) {
				t.Parallel()
				rt := &refusingTransport{}
				for i := 0; i < iterations; i++ {
					lang, release, err := loadGrammarLanguage("json", data)
					if err != nil {
						t.Fatalf("direct load %d: %v", i, err)
					}
					release()
					if !slices.Equal(lang.SymbolNames, want) {
						t.Fatalf("direct load %d returned another blob's language (%d symbols, want %d)", i, len(lang.SymbolNames), len(want))
					}
					// A fresh loader per iteration so every lease decodes.
					l := newGrammarLoaderWith(sums, nil, &http.Client{Transport: rt}, offlinePackURL)
					lang, release, status, err := l.lease(context.Background(), Options{LocalDir: dir}, "json")
					release()
					l.close()
					if lang == nil {
						t.Fatalf("lease %d: status=%q err=%v", i, status, err)
					}
					if !slices.Equal(lang.SymbolNames, want) {
						t.Fatalf("lease %d returned another blob's language (%d symbols, want %d)", i, len(lang.SymbolNames), len(want))
					}
				}
				if rt.calls.Load() != 0 {
					t.Fatal("a local lease reached the network")
				}
			})
		}
	})
	assertNotResident(t, "json", before)
}

// TestGrammarResidencyDecodeFailure checks that corrupt bytes return an error
// without a panic, leave nothing decoded or served, and do not block a later
// load of valid bytes, for a plain grammar and for SQL.
func TestGrammarResidencyDecodeFailure(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	for _, name := range []string{"json", sqlGrammarName} {
		valid := pinnedGrammarBlob(t, moduleDir, name)
		for kind, data := range corruptions(valid) {
			before := embeddedLoaded()
			lang, release, err := loadGrammarLanguage(name, data)
			if lang != nil || release != nil || err == nil {
				t.Fatalf("%s %s bytes: lang=%v release=%v err=%v", name, kind, lang != nil, release != nil, err)
			}
			if errors.Is(err, errGrammarSQLBusy) {
				t.Fatalf("%s %s bytes: refused as busy instead of decoded: %v", name, kind, err)
			}
			assertNotResident(t, name, before)
		}
		before := embeddedLoaded()
		lang, release, err := loadGrammarLanguage(name, valid)
		if err != nil || lang == nil {
			t.Fatalf("valid %s after decode failures: lang=%v err=%v", name, lang != nil, err)
		}
		if name == sqlGrammarName {
			if err := parseDollarQuoted(lang); err != nil {
				t.Fatal(err)
			}
		}
		release()
		assertNotResident(t, name, before)
	}
}

// TestGrammarSQLDollarQuotedParse leases SQL through a loader and parses a
// dollar-quoted body, which drives the scanner's own SqlLanguage lookup.
func TestGrammarSQLDollarQuotedParse(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	data := pinnedGrammarBlob(t, moduleDir, "sql")
	before := embeddedLoaded()
	l, rt := offlineLoader(t, map[string][]byte{"sql": data})
	lang, release, status, err := l.lease(context.Background(), Options{LocalDir: writeBlob(t, "sql", data)}, "sql")
	if lang == nil {
		t.Fatalf("lease sql: status=%q err=%v", status, err)
	}
	// One lease for the LRU entry, one for this handout.
	if n := sqlLeases(); n != 2 {
		t.Fatalf("%d SQL leases, want 2", n)
	}
	if _, _, err := readServedGrammarBlob(sqlGrammarFile); err != nil {
		t.Fatalf("leased sql.bin is not served: %v", err)
	}
	if err := parseDollarQuoted(lang); err != nil {
		t.Fatal(err)
	}
	release()
	if n := sqlLeases(); n != 1 {
		t.Fatalf("%d SQL leases after the handout release, want 1", n)
	}
	l.close()
	assertNotResident(t, sqlGrammarName, before)
	if rt.calls.Load() != 0 {
		t.Fatal("a local lease reached the network")
	}
}

// TestGrammarSQLEvictionBeforeParse is window (i): the LRU drops sql after
// the loader handed it out but before the holder parses with it.
func TestGrammarSQLEvictionBeforeParse(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	sqlData, jsonData := pinnedGrammarBlob(t, moduleDir, "sql"), pinnedGrammarBlob(t, moduleDir, "json")
	before := embeddedLoaded()
	l, _ := offlineLoader(t, map[string][]byte{"sql": sqlData, "json": jsonData})
	opts := Options{LocalDir: writeBlob(t, "sql", sqlData)}
	lang, release, status, err := l.lease(context.Background(), opts, "sql")
	if lang == nil {
		t.Fatalf("lease sql: status=%q err=%v", status, err)
	}
	t.Cleanup(release)
	evictAll(t, l, jsonData)
	if loaderHasKey(l, grammarKeyFor(opts, "sql")) {
		t.Fatal("sql is still in the LRU after the eviction")
	}
	if n := sqlLeases(); n != 1 {
		t.Fatalf("%d SQL leases after the eviction, want the handout's 1", n)
	}
	for i := 0; i < 3; i++ {
		if err := parseDollarQuoted(lang); err != nil {
			t.Fatalf("parse %d after the eviction: %v", i, err)
		}
	}
	release()
	assertNotResident(t, sqlGrammarName, before)
	assertNotResident(t, "json", before) // the evicting loads were unloaded too

	// A re-lease loads sql.bin again and parses.
	lang, release2, status, err := l.lease(context.Background(), opts, "sql")
	if lang == nil {
		t.Fatalf("re-lease sql: status=%q err=%v", status, err)
	}
	if err := parseDollarQuoted(lang); err != nil {
		t.Fatalf("parse after re-lease: %v", err)
	}
	release2()
	l.close()
	assertNotResident(t, sqlGrammarName, before)
}

// TestGrammarSQLEvictionDuringParse is window (ii): the LRU drops sql while
// another goroutine keeps parsing with the language it was handed.
func TestGrammarSQLEvictionDuringParse(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	sqlData, jsonData := pinnedGrammarBlob(t, moduleDir, "sql"), pinnedGrammarBlob(t, moduleDir, "json")
	before := embeddedLoaded()
	l, _ := offlineLoader(t, map[string][]byte{"sql": sqlData, "json": jsonData})
	opts := Options{LocalDir: writeBlob(t, "sql", sqlData)}
	lang, release, status, err := l.lease(context.Background(), opts, "sql")
	if lang == nil {
		t.Fatalf("lease sql: status=%q err=%v", status, err)
	}
	t.Cleanup(release)

	const parses, afterEviction = 40, 20
	first, evicted, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var evictOnce sync.Once
	markEvicted := func() { evictOnce.Do(func() { close(evicted) }) }
	var mu sync.Mutex
	var failures []string
	go func() {
		defer close(done)
		for i := 0; i < parses; i++ {
			if i == parses-afterEviction {
				<-evicted // the last parses run after the eviction completed
			}
			if err := parseDollarQuoted(lang); err != nil {
				mu.Lock()
				failures = append(failures, err.Error())
				mu.Unlock()
			}
			if i == 0 {
				close(first)
			}
		}
	}()
	// Joined before the handout release and the loader close run.
	t.Cleanup(func() { markEvicted(); <-done })

	wstestutil.WaitSignal(t, "first SQL parse finished", first)
	evictAll(t, l, jsonData) // overlaps the worker's parses
	if loaderHasKey(l, grammarKeyFor(opts, "sql")) {
		t.Fatal("sql is still in the LRU after the eviction")
	}
	if n := sqlLeases(); n != 1 {
		t.Fatalf("%d SQL leases after the eviction, want the handout's 1", n)
	}
	markEvicted()
	wstestutil.WaitSignal(t, "SQL parse worker finished", done)
	mu.Lock()
	got := slices.Clone(failures)
	mu.Unlock()
	if len(got) != 0 {
		t.Fatalf("%d of %d parses failed: %q", len(got), parses, got)
	}
	release()
	assertNotResident(t, sqlGrammarName, before)
	assertNotResident(t, "json", before)

	lang, release2, status, err := l.lease(context.Background(), opts, "sql")
	if lang == nil {
		t.Fatalf("re-lease sql: status=%q err=%v", status, err)
	}
	if err := parseDollarQuoted(lang); err != nil {
		t.Fatalf("parse after re-lease: %v", err)
	}
	release2()
	l.close()
	assertNotResident(t, sqlGrammarName, before)
}

// TestGrammarSQLDistinctBlobsSerialize checks that a second, different SQL
// blob is refused while another is resident, without a cached miss or a
// fetch, and loads once the first is fully released.
func TestGrammarSQLDistinctBlobsSerialize(t *testing.T) {
	requireNoSQLLease(t)
	moduleDir, _ := pinnedGrammarModule(t)
	orig := pinnedGrammarBlob(t, moduleDir, "sql")
	other := regzipped(t, orig)
	if _, err := grammarruntime.DecodeAndCertifyLanguageBlob("sql", other); err != nil {
		t.Fatalf("recompressed SQL blob does not decode: %v", err)
	}
	origSum, otherSum := sha256.Sum256(orig), sha256.Sum256(other)
	before := embeddedLoaded()
	ctx := context.Background()

	a, rtA := offlineLoader(t, map[string][]byte{"sql": orig})
	aOpts := Options{LocalDir: writeBlob(t, "sql", orig)}
	langA, releaseA, status, err := a.lease(ctx, aOpts, "sql")
	if langA == nil {
		t.Fatalf("loader A lease: status=%q err=%v", status, err)
	}
	t.Cleanup(releaseA)

	b, rtB := offlineLoader(t, map[string][]byte{"sql": other})
	bLocal := Options{LocalDir: writeBlob(t, "sql", other), CacheRoot: t.TempDir()}
	bCache := Options{CacheRoot: writeCacheBlob(t, "sql", other)}
	for round := 0; round < 2; round++ {
		for what, opts := range map[string]Options{"local dir": bLocal, "cache root": bCache} {
			lang, release, status, err := b.lease(ctx, opts, "sql")
			release()
			if lang != nil || status != grammarPartial || !errors.Is(err, errGrammarSQLBusy) {
				t.Fatalf("loader B %s round %d while A holds sql: lang=%v status=%q err=%v", what, round, lang != nil, status, err)
			}
		}
	}
	if misses, fetches := loaderMissesAndFetches(b); misses != 0 || fetches != 0 {
		t.Fatalf("a busy refusal recorded %d misses and %d fetch states", misses, fetches)
	}
	if residentSQLSum() != origSum {
		t.Fatal("the resident SQL blob changed while A held it")
	}
	if err := parseDollarQuoted(langA); err != nil {
		t.Fatalf("loader A parse while B was refused: %v", err)
	}

	releaseA()
	a.close()
	assertNotResident(t, sqlGrammarName, before)

	// Without a clock advance: the refusal left no retry window behind.
	for what, opts := range map[string]Options{"local dir": bLocal, "cache root": bCache} {
		lang, release, status, err := b.lease(ctx, opts, "sql")
		if lang == nil {
			t.Fatalf("loader B %s after A released: status=%q err=%v", what, status, err)
		}
		if residentSQLSum() != otherSum {
			t.Fatalf("loader B %s parses against another blob", what)
		}
		if err := parseDollarQuoted(lang); err != nil {
			t.Fatalf("loader B %s parse: %v", what, err)
		}
		release()
	}
	// Now A's blob is the one refused.
	a2, rtA2 := offlineLoader(t, map[string][]byte{"sql": orig})
	if lang, release, _, err := a2.lease(ctx, aOpts, "sql"); lang != nil || !errors.Is(err, errGrammarSQLBusy) {
		release()
		t.Fatalf("original blob while B holds sql: lang=%v err=%v", lang != nil, err)
	}
	b.close()
	a2.close()
	assertNotResident(t, sqlGrammarName, before)
	if rtA.calls.Load()+rtB.calls.Load()+rtA2.calls.Load() != 0 {
		t.Fatal("an SQL residency refusal reached the network")
	}
}

// TestGrammarSQLRefreshReleasesLeases runs refreshes over a worktree with a
// dollar-quoted .sql file and checks that only the loader's LRU entry keeps
// an SQL lease afterwards, on the success and the cancel paths.
func TestGrammarSQLRefreshReleasesLeases(t *testing.T) {
	requireNoSQLLease(t)
	before := embeddedLoaded()
	t.Run("complete", func(t *testing.T) {
		h := newSnapshotHarness(t, "sql")
		repo := newGitRepo(t, map[string]string{"q.sql": sqlDollarSource})
		repo.write("dirty.sql", strings.ReplaceAll(sqlDollarSource, "f()", "g()"))
		s := h.refresh(repo, nil)
		if s.status != "" {
			t.Fatalf("refresh: status=%q notes=%q", s.status, s.notes)
		}
		for _, n := range s.notes {
			if strings.Contains(n, "failed to parse") {
				t.Fatalf("refresh note: %q", n)
			}
		}
		if got := h.mapping(repo.root); len(got) != 2 {
			t.Fatalf("mapping = %v, want q.sql and dirty.sql", got)
		}
		if n := sqlLeases(); n != 1 {
			t.Fatalf("%d SQL leases after refresh, want the LRU entry's 1", n)
		}
		h.loader.close()
		assertNotResident(t, sqlGrammarName, before)
	})
	t.Run("canceled", func(t *testing.T) {
		h := newSnapshotHarness(t, "sql")
		repo := newGitRepo(t, map[string]string{"q.sql": sqlDollarSource})
		repo.write("dirty.sql", strings.ReplaceAll(sqlDollarSource, "f()", "g()"))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		opts := h.opts(repo)
		opts.OpenDirty = func(p string) (*os.File, error) {
			cancel()
			return nil, errors.New("canceled by test")
		}
		if _, err := refresh(ctx, h.db, h.loader, h.slots, opts, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled refresh: %v", err)
		}
		if !loaderHasKey(h.loader, grammarKeyFor(opts, "sql")) {
			t.Fatal("the canceled refresh never leased sql")
		}
		if n := sqlLeases(); n != 1 {
			t.Fatalf("%d SQL leases after a canceled refresh, want the LRU entry's 1", n)
		}
		h.loader.close()
		assertNotResident(t, sqlGrammarName, before)
	})
}

// TestGrammarEnvBlobDirGuard sets the runtime's blob-dir override to a
// directory whose rust.bin is another valid grammar, and checks that the code
// index refuses rust on every path instead of loading the override.
func TestGrammarEnvBlobDirGuard(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	rust, goData := pinnedGrammarBlob(t, moduleDir, "rust"), pinnedGrammarBlob(t, moduleDir, "go")
	ref, err := grammarruntime.DecodeAndCertifyLanguageBlob("rust", rust)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	l, rt := offlineLoader(t, map[string][]byte{"rust": rust})
	local := Options{LocalDir: writeBlob(t, "rust", rust)}
	cache := Options{CacheRoot: writeCacheBlob(t, "rust", rust)}
	if lang, _, status, err := l.lease(ctx, local, "rust"); lang == nil {
		t.Fatalf("rust before the override: status=%q err=%v", status, err)
	}
	if !loaderHasKey(l, grammarKeyFor(local, "rust")) {
		t.Fatal("rust is not in the LRU")
	}

	t.Setenv(grammarBlobDirEnv, writeBlob(t, "rust", goData))
	refused := func(what string, lang *gotreesitter.Language, status string, err error) {
		t.Helper()
		if lang != nil || status == "" || !errors.Is(err, errGrammarBlobDirOverride) || errors.Is(err, errGrammarDecode) {
			t.Fatalf("%s with the override set: lang=%v status=%q err=%v", what, lang != nil, status, err)
		}
		if !strings.Contains(err.Error(), "GOTREESITTER_GRAMMARGEN_BLOB_DIR") {
			t.Fatalf("%s error does not name the variable: %v", what, err)
		}
	}
	for what, opts := range map[string]Options{"cached local dir": local, "cache root": cache} {
		lang, release, status, err := l.lease(ctx, opts, "rust")
		release()
		refused(what, lang, status, err)
	}
	for _, name := range []string{"rust", sqlGrammarName} {
		data := rust
		if name == sqlGrammarName {
			data = pinnedGrammarBlob(t, moduleDir, name)
		}
		lang, release, err := loadGrammarLanguage(name, data)
		if release != nil {
			release()
		}
		refused("loadGrammarLanguage "+name, lang, "partial", err)
	}
	if misses, fetches := loaderMissesAndFetches(l); misses != 0 || fetches != 0 || rt.calls.Load() != 0 {
		t.Fatalf("the override refusal recorded %d misses, %d fetch states, %d requests", misses, fetches, rt.calls.Load())
	}

	// A whitespace-only value is not an override.
	t.Setenv(grammarBlobDirEnv, "  ")
	for what, opts := range map[string]Options{"cached local dir": local, "cache root": cache} {
		lang, release, status, err := l.lease(ctx, opts, "rust")
		release()
		if lang == nil {
			t.Fatalf("%s with a blank override: status=%q err=%v", what, status, err)
		}
		if !slices.Equal(lang.SymbolNames, ref.SymbolNames) {
			t.Fatalf("%s with a blank override is not the verified rust grammar", what)
		}
	}
	if rt.calls.Load() != 0 {
		t.Fatal("a rust lease reached the network")
	}
}

// TestGrammarEnvBlobDirGuardRefreshNote checks that the override refusal
// reaches the refresh summary notes with the variable's name.
func TestGrammarEnvBlobDirGuardRefreshNote(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	h := newSnapshotHarness(t, "rust")
	repo := newGitRepo(t, map[string]string{"main.rs": "fn main() {}\n"})
	t.Setenv(grammarBlobDirEnv, writeBlob(t, "rust", pinnedGrammarBlob(t, moduleDir, "go")))
	s := h.refresh(repo, nil)
	if s.status != grammarPartial {
		t.Fatalf("refresh with the override: status=%q notes=%q", s.status, s.notes)
	}
	if !slices.ContainsFunc(s.notes, func(n string) bool {
		return strings.Contains(n, "rust") && strings.Contains(n, "GOTREESITTER_GRAMMARGEN_BLOB_DIR")
	}) {
		t.Fatalf("no note names the override variable: %q", s.notes)
	}
	if _, fetches := loaderMissesAndFetches(h.loader); fetches != 0 {
		t.Fatal("the override refusal started a grammar fetch")
	}
}
