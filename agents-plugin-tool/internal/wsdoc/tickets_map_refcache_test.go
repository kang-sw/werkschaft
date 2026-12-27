package wsdoc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc/wsdoctest"
)

// Tests in this file swap the ticketRefCache clock and sweep seams and reset
// package state, so none of them may run in parallel.

// refCacheClock is a fake ticketRefCache clock that records armed idle sweeps
// instead of scheduling them.
type refCacheClock struct {
	mu     sync.Mutex
	now    time.Time
	sweeps []func()
	waits  []time.Duration
}

func useRefCacheClock(t *testing.T) *refCacheClock {
	t.Helper()
	c := &refCacheClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	// The seams are swapped under the cache lock: an idle sweep armed by an
	// earlier real-clock test reads them under that lock.
	ticketRefCache.Lock()
	origNow, origAfter := ticketRefCacheNow, ticketRefCacheAfterFunc
	ticketRefCacheNow = func() time.Time {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.now
	}
	ticketRefCacheAfterFunc = func(d time.Duration, f func()) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.sweeps = append(c.sweeps, f)
		c.waits = append(c.waits, d)
	}
	ticketRefCache.Unlock()
	resetTicketMapState(t)
	t.Cleanup(func() {
		resetTicketMapState(t)
		ticketRefCache.Lock()
		ticketRefCacheNow, ticketRefCacheAfterFunc = origNow, origAfter
		ticketRefCache.Unlock()
	})
	return c
}

func (c *refCacheClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// armed returns the recorded sweeps and their waits.
func (c *refCacheClock) armed() ([]func(), []time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]func(){}, c.sweeps...), append([]time.Duration{}, c.waits...)
}

// checkRefCacheAccounting asserts the map, the LRU list and the byte counter
// agree, the list is ordered by last use, and both caps hold.
func checkRefCacheAccounting(t *testing.T) ticketRefCacheStats {
	t.Helper()
	ticketRefCache.Lock()
	var sum int64
	n := 0
	var newer time.Time
	for el := ticketRefCache.lru.Front(); el != nil; el = el.Next() {
		item := el.Value.(*ticketRefItem)
		if ticketRefCache.files[item.path] != el {
			t.Errorf("LRU item %s is not the map's element", item.path)
		}
		if n > 0 && item.used.After(newer) {
			t.Errorf("LRU item %s used %v after the newer item's %v", item.path, item.used, newer)
		}
		newer = item.used
		sum += item.bytes
		n++
	}
	files, total := len(ticketRefCache.files), ticketRefCache.bytes
	ticketRefCache.Unlock()
	if n != files || sum != total {
		t.Errorf("accounting: list %d items / %d bytes, map %d entries, counter %d bytes", n, sum, files, total)
	}
	if files > ticketRefCacheMaxEntries || total > ticketRefCacheMaxBytes {
		t.Errorf("caps exceeded: %d entries, %d bytes", files, total)
	}
	return ticketRefCache.stats()
}

func refTestPath(i int) string {
	return filepath.Join(string(filepath.Separator)+"board", TicketsDir, ".done", fmt.Sprintf("260101-feat-ref-%04d.md", i))
}

func refTestEntry(title string) ticketCacheEntry {
	return ticketCacheEntry{size: 1, info: TicketInfo{Stem: "260101-feat-ref", Title: title}, doc: &ticketDoc{Terms: map[string]*termStat{}}}
}

// storeInNewBuild stores one entry as its own map build, so the caps may
// evict any older item.
func storeInNewBuild(path string, entry ticketCacheEntry) {
	ticketRefCache.beginBuild()
	ticketRefCache.store(path, entry)
}

func TestTicketRefCacheEntryCapEvictsLeastRecentlyUsed(t *testing.T) {
	useRefCacheClock(t)
	for i := 0; i < ticketRefCacheMaxEntries; i++ {
		storeInNewBuild(refTestPath(i), refTestEntry("ref"))
	}
	if _, ok := ticketRefCache.lookup(refTestPath(0)); !ok {
		t.Fatal("entry 0 missing before the cap is reached")
	}
	for i := ticketRefCacheMaxEntries; i < 1000; i++ {
		storeInNewBuild(refTestPath(i), refTestEntry("ref"))
		if stats := checkRefCacheAccounting(t); stats.Entries != ticketRefCacheMaxEntries {
			t.Fatalf("after store %d: %d entries, want %d", i, stats.Entries, ticketRefCacheMaxEntries)
		}
	}
	// Touching entry 0 made entries 1..488 the least recently used.
	evicted := 1000 - ticketRefCacheMaxEntries
	if got := ticketRefCache.stats().Evictions[ticketRefEvictEntries]; got != uint64(evicted) {
		t.Errorf("entry-cap evictions = %d, want %d", got, evicted)
	}
	for _, i := range []int{1, evicted} {
		if _, ok := ticketRefCache.lookup(refTestPath(i)); ok {
			t.Errorf("entry %d survived the entry cap", i)
		}
	}
	for _, i := range []int{0, evicted + 1, 999} {
		if _, ok := ticketRefCache.lookup(refTestPath(i)); !ok {
			t.Errorf("entry %d was evicted", i)
		}
	}
}

func TestTicketRefCacheByteCapEvictsByEstimatedBytes(t *testing.T) {
	useRefCacheClock(t)
	big := strings.Repeat("x", ticketRefCacheMaxBytes/16)
	for i := 0; i < 20; i++ {
		storeInNewBuild(refTestPath(i), refTestEntry(big))
		checkRefCacheAccounting(t)
	}
	stats := ticketRefCache.stats()
	if stats.Entries >= 16 || stats.Evictions[ticketRefEvictBytes] == 0 || stats.Evictions[ticketRefEvictEntries] != 0 {
		t.Errorf("cap/16 entries x20: %d entries, %d byte evictions, %d entry evictions", stats.Entries, stats.Evictions[ticketRefEvictBytes], stats.Evictions[ticketRefEvictEntries])
	}
	if _, ok := ticketRefCache.lookup(refTestPath(19)); !ok {
		t.Error("the newest entry was evicted by the byte cap")
	}

	// An entry larger than the whole cap is not cached and evicts nothing.
	before := ticketRefCache.stats()
	storeInNewBuild(refTestPath(100), refTestEntry(strings.Repeat("y", ticketRefCacheMaxBytes)))
	after := checkRefCacheAccounting(t)
	if _, ok := ticketRefCache.lookup(refTestPath(100)); ok || after.Entries != before.Entries {
		t.Errorf("oversized entry cached=%v, entries %d -> %d", ok, before.Entries, after.Entries)
	}
	if after.Evictions[ticketRefEvictBytes] != before.Evictions[ticketRefEvictBytes]+1 {
		t.Errorf("oversized entry not counted as a byte eviction")
	}
}

// TestTicketRefCacheCyclicScanKeepsStableSubset replays map builds that probe
// more refs than the entry cap in the same order each time: plain LRU would
// evict every entry before its next probe, so the cap must instead keep the
// first cap-many entries cached and decline the rest.
func TestTicketRefCacheCyclicScanKeepsStableSubset(t *testing.T) {
	useRefCacheClock(t)
	const refs = ticketRefCacheMaxEntries + 88
	for build := 0; build < 3; build++ {
		ticketRefCache.beginBuild()
		hits := 0
		for i := 0; i < refs; i++ {
			if _, ok := ticketRefCache.lookup(refTestPath(i)); ok {
				hits++
				continue
			}
			ticketRefCache.store(refTestPath(i), refTestEntry("ref"))
		}
		if want := min(build, 1) * ticketRefCacheMaxEntries; hits != want {
			t.Errorf("build %d: %d hits, want %d", build, hits, want)
		}
	}
	stats := checkRefCacheAccounting(t)
	if stats.Entries != ticketRefCacheMaxEntries || stats.Declined != 3*88 || stats.Evictions[ticketRefEvictEntries] != 0 {
		t.Errorf("after 3 builds: %d entries, %d declined, %d entry evictions; want %d, %d, 0", stats.Entries, stats.Declined, stats.Evictions[ticketRefEvictEntries], ticketRefCacheMaxEntries, 3*88)
	}
	// A later build that no longer probes the old refs evicts them.
	storeInNewBuild(refTestPath(5000), refTestEntry("ref"))
	if got := ticketRefCache.stats().Evictions[ticketRefEvictEntries]; got != 1 {
		t.Errorf("a new build's store evicted %d entries, want 1", got)
	}
}

func TestTicketRefCacheEstimateCountsParsedResidency(t *testing.T) {
	plain := refTestEntry("ref")
	withDoc := refTestEntry("ref")
	terms := map[string]*termStat{}
	for i := 0; i < 2000; i++ {
		terms[fmt.Sprintf("term-%04d", i)] = &termStat{}
	}
	withDoc.doc = &ticketDoc{Terms: terms, Preview: strings.Repeat("p", 700)}
	withInfo := refTestEntry("ref")
	withInfo.info.Phases = make([]TicketPhase, 0, 8)
	withInfo.info.RouteFacts = map[string]string{"scope.span": strings.Repeat("v", 500)}
	base := estimateTicketRefBytes(refTestPath(0), plain)
	// Each term retains at least its key, its map slot and a termStat; the
	// estimate never falls back to the file size (1 byte here).
	if got, floor := estimateTicketRefBytes(refTestPath(0), withDoc)-base, int64(2000*(9+refEstMapSlot)+700); got < floor {
		t.Errorf("2000-term doc adds %d estimated bytes, want at least %d", got, floor)
	}
	if got := estimateTicketRefBytes(refTestPath(0), withInfo) - base; got < 500 {
		t.Errorf("TicketInfo collections add %d estimated bytes, want at least 500", got)
	}
}

func TestTicketRefCacheIdleTTLExpires(t *testing.T) {
	clock := useRefCacheClock(t)
	a, b := refTestPath(1), refTestPath(2)
	ticketRefCache.store(a, refTestEntry("a"))
	clock.advance(10 * time.Minute)
	ticketRefCache.store(b, refTestEntry("b"))
	clock.advance(6 * time.Minute) // a idle 16m, b idle 6m
	if _, ok := ticketRefCache.lookup(b); !ok {
		t.Fatal("b expired before its idle TTL")
	}
	if _, ok := ticketRefCache.lookup(a); ok {
		t.Fatal("a survived its idle TTL")
	}
	if got := checkRefCacheAccounting(t).Evictions[ticketRefEvictIdle]; got != 1 {
		t.Fatalf("idle evictions = %d, want 1", got)
	}

	// The one armed sweep releases an idle cache without another lookup.
	sweeps, waits := clock.armed()
	if len(sweeps) != 1 || waits[0] != ticketRefCacheIdleTTL {
		t.Fatalf("armed sweeps %d with waits %v, want one of %v", len(sweeps), waits, ticketRefCacheIdleTTL)
	}
	clock.advance(ticketRefCacheIdleTTL)
	sweeps[0]()
	stats := checkRefCacheAccounting(t)
	if stats.Entries != 0 || stats.Bytes != 0 || stats.Evictions[ticketRefEvictIdle] != 2 {
		t.Fatalf("after the sweep: %d entries, %d bytes, %d idle evictions", stats.Entries, stats.Bytes, stats.Evictions[ticketRefEvictIdle])
	}
	if again, _ := clock.armed(); len(again) != 1 {
		t.Errorf("an empty cache re-armed its sweep (%d armed)", len(again))
	}
}

func TestTicketRefCacheEarlySweepRearms(t *testing.T) {
	clock := useRefCacheClock(t)
	path := refTestPath(1)
	ticketRefCache.store(path, refTestEntry("a"))
	clock.advance(10 * time.Minute)
	if _, ok := ticketRefCache.lookup(path); !ok {
		t.Fatal("entry missing")
	}
	clock.advance(5 * time.Minute)
	sweeps, _ := clock.armed()
	sweeps[0]()
	if _, ok := ticketRefCache.lookup(path); !ok {
		t.Fatal("a sweep evicted an entry used 5m ago")
	}
	sweeps, waits := clock.armed()
	if len(sweeps) != 2 || waits[1] != 10*time.Minute {
		t.Fatalf("re-armed sweeps %d with waits %v, want a second one of 10m", len(sweeps), waits)
	}
	// A stale sweep (superseded generation) does nothing.
	ticketRefCache.reset()
	ticketRefCache.store(path, refTestEntry("a"))
	clock.advance(time.Hour)
	sweeps[1]()
	if stats := ticketRefCache.stats(); stats.Entries != 1 {
		t.Fatalf("a superseded sweep evicted entries: %d left", stats.Entries)
	}
}

// TestTicketRefCacheConcurrentAccess runs lookups, stores, stale forgets, root
// drops and armed sweeps together; under -race it pins that every path holds
// the cache lock, and the accounting still agrees afterwards.
func TestTicketRefCacheConcurrentAccess(t *testing.T) {
	clock := useRefCacheClock(t)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				path := refTestPath(g*1000 + i%700)
				switch i % 5 {
				case 0:
					ticketRefCache.forget(path)
				case 1:
					ticketRefCache.lookup(path)
				default:
					ticketRefCache.store(path, refTestEntry("ref"))
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			sweeps, _ := clock.armed()
			for _, sweep := range sweeps {
				sweep()
			}
			ticketRefCache.dropPrefix(refTestPath(3000)) // goroutine 3's first path
		}
	}()
	wg.Wait()
	checkRefCacheAccounting(t)
}

func refCachePaths() []string {
	ticketRefCache.Lock()
	defer ticketRefCache.Unlock()
	var out []string
	for path := range ticketRefCache.files {
		out = append(out, path)
	}
	return out
}

func TestTicketMapRefCacheDropsVanishedAndMovedRefs(t *testing.T) {
	useRefCacheClock(t)
	root := t.TempDir()
	writeEvictBoard(t, root)
	done := filepath.Join(root, filepath.FromSlash(TicketsDir), ".done", "260101-feat-closed-sample.md")
	dropped := filepath.Join(root, filepath.FromSlash(TicketsDir), ".dropped", "260101-feat-closed-sample.md")
	buildTicketMap(t, root)
	if paths := refCachePaths(); len(paths) != 1 || paths[0] != done {
		t.Fatalf("cached refs %v, want only %s", paths, done)
	}

	if err := os.MkdirAll(filepath.Dir(dropped), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(done, dropped); err != nil {
		t.Fatal(err)
	}
	if r := buildTicketMap(t, root); r.Meta.RefDropped != 1 {
		t.Fatalf("moved ref: refDropped=%d, want 1", r.Meta.RefDropped)
	}
	if paths := refCachePaths(); len(paths) != 1 || paths[0] != dropped {
		t.Fatalf("after the move cached refs %v, want only %s", paths, dropped)
	}

	if err := os.Remove(dropped); err != nil {
		t.Fatal(err)
	}
	if r := buildTicketMap(t, root); r.Meta.Dangling != 1 {
		t.Fatalf("removed ref: dangling=%d, want 1", r.Meta.Dangling)
	}
	stats := checkRefCacheAccounting(t)
	if stats.Entries != 0 || stats.Evictions[ticketRefEvictStale] != 2 {
		t.Fatalf("after removal: %d entries, %d stale evictions; want 0 and 2", stats.Entries, stats.Evictions[ticketRefEvictStale])
	}
}

func TestTicketMapRefCacheDropsEntryWhenPathBecomesDirectory(t *testing.T) {
	useRefCacheClock(t)
	root := t.TempDir()
	writeEvictBoard(t, root)
	done := filepath.Join(root, filepath.FromSlash(TicketsDir), ".done", "260101-feat-closed-sample.md")
	buildTicketMap(t, root)
	if err := os.Remove(done); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(done, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := buildTicketMap(t, root); r.Meta.Dangling != 1 {
		t.Fatalf("directory in place of the ref: dangling=%d, want 1", r.Meta.Dangling)
	}
	if stats := checkRefCacheAccounting(t); stats.Entries != 0 || stats.Evictions[ticketRefEvictStale] != 1 {
		t.Fatalf("directory in place of the ref: %d entries, %d stale evictions; want 0 and 1", stats.Entries, stats.Evictions[ticketRefEvictStale])
	}
}

func TestTicketMapRefCacheRacyRewriteAndSymlinkAreNotCached(t *testing.T) {
	useRefCacheClock(t)
	root := t.TempDir()
	writeEvictBoard(t, root)
	rel := TicketsDir + "/.done/260101-feat-closed-sample.md"
	done := filepath.Join(root, filepath.FromSlash(rel))
	buildTicketMap(t, root)
	if got := ticketRefCache.stats().Entries; got != 1 {
		t.Fatalf("cached refs %d, want 1", got)
	}

	// A rewrite inside the racy window drops the old entry and is not cached.
	mustWrite(t, root, rel, mapTicket("Closed sample rewritten"))
	buildTicketMap(t, root)
	if stats := ticketRefCache.stats(); stats.Entries != 0 || stats.Evictions[ticketRefEvictStale] != 1 {
		t.Fatalf("racy rewrite: %d entries, %d stale evictions; want 0 and 1", stats.Entries, stats.Evictions[ticketRefEvictStale])
	}
	writeOldTicket(t, root, rel, mapTicket("Closed sample rewritten"), time.Hour)
	buildTicketMap(t, root)
	if got := ticketRefCache.stats().Entries; got != 1 {
		t.Fatalf("settled rewrite: cached refs %d, want 1", got)
	}

	// A regular file turned symlink drops its entry and is reread every build.
	writeOldTicket(t, root, "elsewhere/closed.md", mapTicket("Closed sample linked"), time.Hour)
	if err := os.Remove(done); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere", "closed.md"), done); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	touches := countMapTouches(t, root)
	for build := 0; build < 2; build++ {
		buildTicketMap(t, root)
		reads, _, _ := touches.take()
		if !slices.Contains(reads, done) {
			t.Errorf("symlink build %d did not reread %s (reads %v)", build, done, reads)
		}
		if stats := checkRefCacheAccounting(t); stats.Entries != 0 || stats.Evictions[ticketRefEvictStale] != 2 {
			t.Errorf("symlink build %d: %d entries, %d stale evictions; want 0 and 2", build, stats.Entries, stats.Evictions[ticketRefEvictStale])
		}
	}
}

// TestTicketMapRefCacheEvictionFailsOpen evicts every closed ref by idle time
// and deletes one as stale: each next build rereads from disk and returns the
// same payload as the cold build.
func TestTicketMapRefCacheEvictionFailsOpen(t *testing.T) {
	clock := useRefCacheClock(t)
	root := t.TempDir()
	layout := writeTicketMapFixture(t, root, wsdoctest.TicketMapDefaultOpen)
	refs := len(layout.RefDone) + len(layout.RefDropped)
	if refs == 0 {
		t.Fatal("fixture has no closed refs")
	}
	cold := bytes.Clone(buildTicketMapJSON(t, root))
	if got := ticketRefCache.stats().Entries; got != refs {
		t.Fatalf("cold build cached %d refs, want %d", got, refs)
	}
	dropMemos := func() {
		ticketMapState.mu.Lock()
		ticketMapState.roots = map[string]*ticketMapRoot{}
		ticketMapState.mu.Unlock()
	}

	clock.advance(ticketRefCacheIdleTTL)
	dropMemos()
	touches := countMapTouches(t, root)
	idle := buildTicketMapJSON(t, root)
	reads, _, _ := touches.take()
	if !bytes.Equal(idle, cold) {
		t.Error("payload after idle eviction differs from the cold build")
	}
	stats := checkRefCacheAccounting(t)
	if len(reads) != refs || stats.Evictions[ticketRefEvictIdle] != uint64(refs) || stats.Entries != refs {
		t.Errorf("after idle eviction: %d reads, %d idle evictions, %d entries; want %d each", len(reads), stats.Evictions[ticketRefEvictIdle], stats.Entries, refs)
	}

	// Delete one ref, build (stale delete), restore it byte- and mtime-equal.
	ref := filepath.Join(root, filepath.FromSlash(TicketsDir), ".done", layout.RefDone[0]+ticketFileSuffix)
	raw, err := os.ReadFile(ref)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ref); err != nil {
		t.Fatal(err)
	}
	buildTicketMap(t, root)
	if got := ticketRefCache.stats().Evictions[ticketRefEvictStale]; got != 1 {
		t.Fatalf("stale evictions after removing a ref = %d, want 1", got)
	}
	if err := os.WriteFile(ref, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ref, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	touches.take()
	restored := buildTicketMapJSON(t, root)
	reads, _, _ = touches.take()
	if !bytes.Equal(restored, cold) || !slices.Contains(reads, ref) {
		t.Errorf("restored ref: same payload %v, reread %v", bytes.Equal(restored, cold), slices.Contains(reads, ref))
	}
}

// TestTicketMapRootEvictionKeepsRefCacheAccounting evicts a map root and
// checks the global accounting drops exactly that root's entries.
func TestTicketMapRootEvictionKeepsRefCacheAccounting(t *testing.T) {
	useRefCacheClock(t)
	roots := make([]string, ticketMapRootCap+1)
	for i := range roots {
		roots[i] = t.TempDir()
		writeEvictBoard(t, roots[i])
		buildTicketMap(t, roots[i])
	}
	stats := checkRefCacheAccounting(t)
	if stats.Entries != ticketMapRootCap || stats.Evictions[ticketRefEvictRoot] != 1 {
		t.Fatalf("after root eviction: %d entries, %d root evictions; want %d and 1", stats.Entries, stats.Evictions[ticketRefEvictRoot], ticketMapRootCap)
	}
	if _, refs := rootDocsCached(roots[0]); refs != 0 {
		t.Fatalf("evicted root keeps %d refs", refs)
	}
}

// refTermWord spells n in letters after a "zq" prefix, so each n is a distinct
// map term (no digits, no stopword).
func refTermWord(n int) string {
	word := []byte("zq")
	for {
		word = append(word, byte('a'+n%26))
		n /= 26
		if n == 0 {
			return string(word)
		}
	}
}

// writeTermRichRefBoard writes open tickets relating to refs closed tickets,
// each closed ticket carrying terms distinct words, under root.
func writeTermRichRefBoard(t *testing.T, root string, refs, terms int) {
	t.Helper()
	files := map[string]string{}
	const perOpen = 12
	for o := 0; o*perOpen < refs; o++ {
		fm := []string{"related:"}
		for k := o * perOpen; k < min(refs, (o+1)*perOpen); k++ {
			fm = append(fm, fmt.Sprintf("  250101-feat-closed-%04d: note", k))
		}
		files[fmt.Sprintf("todo/260101-feat-open-%03d", o)] = mapTicket(fmt.Sprintf("Open %d", o), fm...)
	}
	writeMapBoard(t, root, files)
	for c := 0; c < refs; c++ {
		var body strings.Builder
		for k := 0; k < terms; k++ {
			body.WriteString(refTermWord(c*terms + k))
			body.WriteByte(' ')
			if k%16 == 15 {
				body.WriteString("\n\n")
			}
		}
		writeOldTicket(t, root, fmt.Sprintf("%s/.done/250101-feat-closed-%04d.md", TicketsDir, c),
			"---\ntitle: Closed "+fmt.Sprint(c)+"\n---\n\n# Closed\n\n## Background\n\n"+body.String(), time.Hour)
	}
}

// TestTicketMapRefCacheTwoRootWorkingSetStaysResident alternates map builds
// of two worktree-sized roots (144 closed refs each at roughly the ~95 KiB
// estimate a real closed ref carries): the combined working set exceeds the
// former 16 MiB cap but fits the byte cap, so no build rereads a closed ref
// and nothing is evicted (8324).
func TestTicketMapRefCacheTwoRootWorkingSetStaysResident(t *testing.T) {
	useRefCacheClock(t)
	roots := []string{t.TempDir(), t.TempDir()}
	for _, root := range roots {
		writeTermRichRefBoard(t, root, 144, 900)
		buildTicketMap(t, root)
	}
	stats := checkRefCacheAccounting(t)
	if stats.Entries != 2*144 || stats.Bytes <= 16<<20 {
		t.Fatalf("cold working set: %d entries, %d estimated bytes; want %d entries above 16 MiB", stats.Entries, stats.Bytes, 2*144)
	}
	touches := []*mapTouches{countMapTouches(t, roots[0]), countMapTouches(t, roots[1])}
	for round := 0; round < 3; round++ {
		for i, root := range roots {
			if _, err := TicketMapJSON(root); err != nil {
				t.Fatal(err)
			}
			if reads, _, _ := touches[i].take(); len(reads) != 0 {
				t.Fatalf("round %d root %d reread %d files", round, i, len(reads))
			}
		}
	}
	if after := checkRefCacheAccounting(t); after.Evictions != ([ticketRefEvictCauses]uint64{}) || after.Entries != 2*144 {
		t.Fatalf("alternating builds: %d entries, evictions %v; want all resident and none evicted", after.Entries, after.Evictions)
	}
}
