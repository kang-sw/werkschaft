package wsagent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// piEffortFakeClock is a mutex-guarded injectable clock: cache time reads
// happen outside the cache lock, so concurrent readers must not race it.
type piEffortFakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *piEffortFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *piEffortFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newPiEffortTestCache(t0 time.Time) (*piEffortCache, *piEffortFakeClock) {
	clock := &piEffortFakeClock{t: t0}
	c := newPiEffortCache()
	c.now = clock.now
	return c, clock
}

func piEffortTestKey(model string) wsmeta.PiEffortKey {
	return wsmeta.PiEffortKey{Provider: "openrouter", Endpoint: "https://openrouter.ai/api/v1", Model: model}
}

func (c *piEffortCache) residentStats() (keys, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.residentBytes
}

func (c *piEffortCache) pendingStats() (keys, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending), c.pendingBytes
}

var piEffortAllLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func TestPiRPCEffortCacheLearnFilterNormalize(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, _ := newPiEffortTestCache(t0)
	key := piEffortTestKey("vendor/model")

	// No-list rejection: the rejected level and everything above is unsupported.
	c.learn(key, "xhigh", nil)
	row, ok := c.lookup(key)
	if !ok || row.Supported != nil || len(row.Unsupported) != 2 || row.Unsupported[0] != "xhigh" || row.Unsupported[1] != "max" {
		t.Fatalf("lookup after no-list learn = %+v ok=%v", row, ok)
	}
	if got := c.filter(key, piEffortAllLevels); len(got) != 5 || got[4] != "high" {
		t.Fatalf("filter = %v, want scale without xhigh/max", got)
	}
	if got := c.normalize(key, "max", nil); got != "high" {
		t.Fatalf("normalize max = %q, want high", got)
	}
	if got := c.normalize(key, "high", nil); got != "high" {
		t.Fatalf("normalize high = %q, want high unchanged", got)
	}
	if got := c.normalize(key, "off", nil); got != "off" {
		t.Fatalf("normalize off = %q, want off untouched", got)
	}

	// Lookup returns a clone: mutating it must not corrupt the cache.
	row.Unsupported[0] = "low"
	again, _ := c.lookup(key)
	if again.Unsupported[0] != "xhigh" {
		t.Fatal("lookup result aliases cache state")
	}
	// Filter never mutates its input and returns a fresh slice.
	input := append([]string(nil), piEffortAllLevels...)
	filtered := c.filter(key, input)
	filtered[0] = "bogus"
	if input[0] != "off" {
		t.Fatal("filter mutated or aliased its input")
	}

	// Explicit supported list replaces the constraint; the rejected level
	// is removed even when a stale list still echoes it.
	c.learn(key, "xhigh", []string{"low", "high", "xhigh"})
	row, ok = c.lookup(key)
	if !ok || row.Unsupported != nil || len(row.Supported) != 2 || row.Supported[0] != "low" || row.Supported[1] != "high" {
		t.Fatalf("lookup after list learn = %+v ok=%v", row, ok)
	}
	if got := c.normalize(key, "xhigh", nil); got != "high" {
		t.Fatalf("normalize xhigh against list = %q, want high", got)
	}
	if got := c.filter(key, piEffortAllLevels); len(got) != 2 {
		t.Fatalf("filter against list = %v, want [low high]", got)
	}

	// Explicit empty supported list is the off-only constraint.
	offKey := piEffortTestKey("vendor/off-only")
	c.learn(offKey, "high", []string{})
	row, ok = c.lookup(offKey)
	if !ok || row.Supported == nil || len(row.Supported) != 0 {
		t.Fatalf("off-only lookup = %+v ok=%v, want non-nil empty Supported", row, ok)
	}
	if got := c.filter(offKey, piEffortAllLevels); len(got) != 1 || got[0] != "off" {
		t.Fatalf("off-only filter = %v, want [off]", got)
	}
	if got := c.normalize(offKey, "high", nil); got != "off" {
		t.Fatalf("off-only normalize = %q, want off", got)
	}
	// Off-only filter yields nothing when the raw levels lack off.
	if got := c.filter(offKey, []string{"low", "high"}); len(got) != 0 {
		t.Fatalf("off-only filter without off raw = %v, want empty", got)
	}

	// Provider spelling "none" in a learned list means pi off.
	noneKey := piEffortTestKey("vendor/none")
	c.learn(noneKey, "high", []string{"none", "low"})
	row, ok = c.lookup(noneKey)
	if !ok || len(row.Supported) != 2 || row.Supported[0] != "off" || row.Supported[1] != "low" {
		t.Fatalf("none-list lookup = %+v ok=%v", row, ok)
	}
	if got := c.normalize(noneKey, "high", nil); got != "low" {
		t.Fatalf("none-list normalize = %q, want low", got)
	}

	// A rejection of off itself teaches nothing.
	offRejectKey := piEffortTestKey("vendor/off-reject")
	c.learn(offRejectKey, "off", nil)
	if _, ok := c.lookup(offRejectKey); ok {
		t.Fatal("learning rejected=off created an entry")
	}

	// Unresolved keys are no-ops everywhere.
	bad := wsmeta.PiEffortKey{Provider: "openrouter", Model: "vendor/model"} // no endpoint
	c.learn(bad, "max", nil)
	if _, ok := c.lookup(bad); ok {
		t.Fatal("unresolved key learned an entry")
	}
	if got := c.filter(bad, piEffortAllLevels); len(got) != len(piEffortAllLevels) {
		t.Fatalf("unresolved filter = %v, want unchanged", got)
	}
	if got := c.normalize(bad, "max", nil); got != "max" {
		t.Fatalf("unresolved normalize = %q, want max unchanged", got)
	}
	// Unknown (never learned) keys pass through unchanged.
	unknown := piEffortTestKey("vendor/unknown")
	if _, ok := c.lookup(unknown); ok {
		t.Fatal("unknown key reported learned")
	}
	if got := c.normalize(unknown, "max", nil); got != "max" {
		t.Fatalf("unknown normalize = %q, want max unchanged", got)
	}
}

func TestPiRPCEffortCacheFakeClockExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, clock := newPiEffortTestCache(t0)
	key := piEffortTestKey("vendor/expiry")
	c.learn(key, "xhigh", nil)

	// Exactly at the TTL boundary the entry is still live (expiry is > TTL).
	clock.advance(piEffortTTL)
	if _, ok := c.lookup(key); !ok {
		t.Fatal("entry expired at exactly TTL, want live")
	}
	if got := c.normalize(key, "xhigh", nil); got != "high" {
		t.Fatalf("normalize at TTL boundary = %q, want clamped high", got)
	}
	// One nanosecond past: expired on read, higher levels re-probe.
	clock.advance(time.Nanosecond)
	if _, ok := c.lookup(key); ok {
		t.Fatal("entry still live past TTL")
	}
	if keys, _ := c.residentStats(); keys != 0 {
		t.Fatalf("expired entry retained: %d resident keys", keys)
	}
	if got := c.normalize(key, "xhigh", nil); got != "xhigh" {
		t.Fatalf("normalize after expiry = %q, want xhigh re-probe", got)
	}
	if got := c.filter(key, piEffortAllLevels); len(got) != len(piEffortAllLevels) {
		t.Fatalf("filter after expiry = %v, want unfiltered", got)
	}
	// Relearning after expiry works from a clean base.
	c.learn(key, "max", nil)
	row, ok := c.lookup(key)
	if !ok || len(row.Unsupported) != 1 || row.Unsupported[0] != "max" {
		t.Fatalf("relearned row = %+v ok=%v, want Unsupported [max] only", row, ok)
	}
}

func TestPiRPCEffortCacheBoundedResidentLRU(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, _ := newPiEffortTestCache(t0) // save == nil: no drain goroutine, no pending

	keyAt := func(i int) wsmeta.PiEffortKey {
		return piEffortTestKey(fmt.Sprintf("vendor/model-%d", i))
	}
	// Touch model-0 after model-1 so model-1 is the LRU victim when the
	// 1024-key resident cap is exceeded by one.
	c.learn(keyAt(0), "max", nil)
	c.learn(keyAt(1), "max", nil)
	if _, ok := c.lookup(keyAt(0)); !ok {
		t.Fatal("model-0 missing before fill")
	}
	for i := 2; i < piEffortCacheMaxKeys+1; i++ {
		c.learn(keyAt(i), "max", nil)
	}
	keys, bytes := c.residentStats()
	if keys != piEffortCacheMaxKeys {
		t.Fatalf("resident keys = %d, want cap %d", keys, piEffortCacheMaxKeys)
	}
	if bytes > piEffortCacheMaxBytes {
		t.Fatalf("resident bytes = %d over cap %d", bytes, piEffortCacheMaxBytes)
	}
	if _, ok := c.lookup(keyAt(1)); ok {
		t.Fatal("LRU victim model-1 retained, want evicted")
	}
	if _, ok := c.lookup(keyAt(0)); !ok {
		t.Fatal("recently-used model-0 evicted")
	}
	if _, ok := c.lookup(keyAt(piEffortCacheMaxKeys)); !ok {
		t.Fatal("newest entry missing")
	}
	// Eviction is memory-only: an evicted entry is simply unknown again.
	if got := c.normalize(keyAt(1), "max", nil); got != "max" {
		t.Fatalf("evicted normalize = %q, want unknown pass-through max", got)
	}

	// Byte cap: fat rows evict by accounted bytes well before the key cap.
	fat := newPiEffortCache()
	fat.now = c.now
	for i := 0; i < 100; i++ {
		row := wsmeta.PiEfforts{
			Key:       wsmeta.PiEffortKey{Provider: "p", Endpoint: "e", Model: strings.Repeat("x", 50_000) + fmt.Sprint(i)},
			Supported: []string{"low"},
			UpdatedAt: t0,
		}
		fat.insertResidentLocked(row)
	}
	keys, bytes = fat.residentStats()
	if bytes > piEffortCacheMaxBytes {
		t.Fatalf("fat resident bytes = %d over cap %d", bytes, piEffortCacheMaxBytes)
	}
	if keys >= 100 {
		t.Fatalf("fat rows = %d, want byte-cap evictions below 100 inserted", keys)
	}
	oldFat := wsmeta.PiEffortKey{Provider: "p", Endpoint: "e", Model: strings.Repeat("x", 50_000) + "0"}
	if _, ok := fat.lookup(oldFat); ok {
		t.Fatal("oldest fat row retained under byte pressure")
	}
}

func TestPiRPCEffortCachePendingSaturationCoalescingAndDrain(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, _ := newPiEffortTestCache(t0)

	var savedMu sync.Mutex
	var saved []wsmeta.PiEfforts
	var saveCalls atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{})
	var enterOnce sync.Once
	c.save = func(row wsmeta.PiEfforts) error {
		saveCalls.Add(1)
		enterOnce.Do(func() { close(entered) })
		<-release // barrier: the first save stalls the drain deterministically
		savedMu.Lock()
		saved = append(saved, row)
		savedMu.Unlock()
		return nil
	}
	var logMu sync.Mutex
	var logs []string
	c.logf = func(format string, args ...any) {
		logMu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}

	first := piEffortTestKey("vendor/first")
	c.learn(first, "max", nil)
	wstestutil.WaitSignal(t, "drain entered stalled save", entered)

	// Coalescing: repeated learns for one key stay a single pending write,
	// carrying the latest constraint.
	coal := piEffortTestKey("vendor/coalesced")
	c.learn(coal, "xhigh", nil)
	c.learn(coal, "max", nil)
	if keys, _ := c.pendingStats(); keys != 1 {
		t.Fatalf("pending after coalesced learns = %d keys, want 1", keys)
	}

	// Saturation: pending is independently capped at 1024 keys; the oldest
	// pending updates are discarded with diagnostics.
	for i := 0; i < piEffortCacheMaxKeys+6; i++ {
		c.learn(piEffortTestKey(fmt.Sprintf("vendor/flood-%d", i)), "max", nil)
	}
	keys, bytes := c.pendingStats()
	if keys != piEffortCacheMaxKeys {
		t.Fatalf("pending keys = %d, want cap %d", keys, piEffortCacheMaxKeys)
	}
	if bytes > piEffortCacheMaxBytes {
		t.Fatalf("pending bytes = %d over cap %d", bytes, piEffortCacheMaxBytes)
	}
	drops := 0
	logMu.Lock()
	for _, line := range logs {
		if strings.Contains(line, "dropped oldest pending") {
			drops++
		}
	}
	logMu.Unlock()
	// 1030 flood keys + 1 coalesced key into a 1024 pending cap: the 7
	// oldest pending updates (coalesced first, then flood-0..5) are dropped.
	if drops != 7 {
		t.Fatalf("pending drop diagnostics = %d, want 7 (logs=%v)", drops, logs)
	}

	close(release)
	// close() waits for the drain (and cleanup) to finish: every retained
	// pending write is saved before close returns.
	c.close()
	if keys, _ := c.pendingStats(); keys != 0 {
		t.Fatalf("pending after close = %d, want drained empty", keys)
	}
	savedMu.Lock()
	defer savedMu.Unlock()
	// 1 in-flight first row + 1024 retained pending rows.
	if len(saved) != 1+piEffortCacheMaxKeys {
		t.Fatalf("saved rows = %d, want %d", len(saved), 1+piEffortCacheMaxKeys)
	}
	byModel := make(map[string]wsmeta.PiEfforts, len(saved))
	for _, row := range saved {
		byModel[row.Key.Model] = row
	}
	if _, ok := byModel["vendor/coalesced"]; ok {
		t.Fatal("dropped coalesced update was persisted")
	}
	if _, ok := byModel["vendor/flood-0"]; ok {
		t.Fatal("dropped oldest flood update was persisted")
	}
	if row, ok := byModel["vendor/flood-1029"]; !ok || len(row.Unsupported) != 1 {
		t.Fatalf("newest flood row saved = %+v ok=%v", row, ok)
	}
	if row, ok := byModel["vendor/first"]; !ok || len(row.Unsupported) != 1 || row.Unsupported[0] != "max" {
		t.Fatalf("in-flight first row = %+v ok=%v", row, ok)
	}
}

func TestPiRPCEffortCacheOversizeRowDroppedWithDiagnostic(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, _ := newPiEffortTestCache(t0)
	var logs []string
	c.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }

	huge := wsmeta.PiEffortKey{Provider: "p", Endpoint: "e", Model: strings.Repeat("x", piEffortCacheMaxBytes+1)}
	c.learn(huge, "max", nil)
	if _, ok := c.lookup(huge); ok {
		t.Fatal("oversize row was retained")
	}
	found := false
	for _, line := range logs {
		if strings.Contains(line, "row exceeds cache byte cap") {
			found = true
		}
	}
	if !found {
		t.Fatalf("oversize drop diagnostic missing, logs=%v", logs)
	}
}

func TestPiRPCEffortCacheHotReadsDoNoIO(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, _ := newPiEffortTestCache(t0)
	var saves atomic.Int32
	c.save = func(row wsmeta.PiEfforts) error {
		saves.Add(1)
		return nil
	}
	key := piEffortTestKey("vendor/hot")
	c.learn(key, "xhigh", nil)
	wstestutil.Wait(t, "initial async save drained", func() (bool, string) {
		keys, _ := c.pendingStats()
		return saves.Load() >= 1 && keys == 0, fmt.Sprintf("saves=%d pending=%d", saves.Load(), keys)
	})
	saves.Store(0)
	for i := 0; i < 50; i++ {
		if _, ok := c.lookup(key); !ok {
			t.Fatal("hot lookup lost learned entry")
		}
		_ = c.filter(key, piEffortAllLevels)
		_ = c.normalize(key, "max", nil)
	}
	if got := saves.Load(); got != 0 {
		t.Fatalf("hot reads triggered %d saves, want zero I/O", got)
	}
	c.close()
}

func TestPiRPCEffortCacheConcurrentAccess(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c, clock := newPiEffortTestCache(t0)
	var saves atomic.Int32
	c.save = func(row wsmeta.PiEfforts) error {
		saves.Add(1)
		return nil
	}
	c.logf = func(string, ...any) {}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			own := piEffortTestKey(fmt.Sprintf("vendor/concurrent-%d", g))
			shared := piEffortTestKey("vendor/shared")
			for i := 0; i < 200; i++ {
				c.learn(own, "xhigh", nil)
				c.learn(shared, "max", nil)
				_, _ = c.lookup(shared)
				_ = c.filter(shared, piEffortAllLevels)
				_ = c.normalize(shared, "max", nil)
				if i%50 == 0 {
					clock.advance(time.Minute)
				}
			}
		}(g)
	}
	wg.Wait()
	c.close()
	keys, bytes := c.residentStats()
	if keys > piEffortCacheMaxKeys || bytes > piEffortCacheMaxBytes {
		t.Fatalf("resident bounds violated: keys=%d bytes=%d", keys, bytes)
	}
	if keys, _ := c.pendingStats(); keys != 0 {
		t.Fatalf("pending after close = %d, want drained", keys)
	}
	if saves.Load() == 0 {
		t.Fatal("concurrent learns never drained to save")
	}
}

func TestPiRPCEffortCacheRunnerBindingRestartAndCloseDrain(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	clock := &piEffortFakeClock{t: t0}
	storeOpts := wsmeta.Options{Now: clock.now, CheckpointIdle: -1}

	key := piEffortTestKey("vendor/bound")
	seed := wsmeta.PiEfforts{
		Key:         key,
		Supported:   []string{"low", "high"},
		Unsupported: nil,
		UpdatedAt:   t0,
	}

	openStore := func() *wsmeta.Store {
		t.Helper()
		s, err := wsmeta.Open(dir, storeOpts)
		if err != nil {
			t.Fatal(err)
		}
		// A fresh store needs its one-time legacy import completed before
		// Load; a reopened store already has the marker and loads directly.
		if _, err := s.Load(ctx); err != nil {
			if _, err := s.Cutover(ctx, wsmeta.CutoverOptions{
				Validate: map[string]wsmeta.LegacyValidator{"agent_record": ValidateLegacyRecord},
			}); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	newRunner := func() (*Runner, *piEffortCache) {
		t.Helper()
		cache, _ := newPiEffortTestCache(t0)
		backend := PiRPCBackend{efforts: cache}
		name, reg := backend.registration()
		runner := NewRunner(Options{
			Dir:      dir,
			Backends: map[string]BackendRegistration{name: reg},
		})
		return runner, cache
	}

	store := openStore()
	if err := store.PutPiEfforts(ctx, seed); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runner, cache := newRunner()
	runner.SetMeta(store, snap)
	// Second SetMeta must not rebind or duplicate-load (bind is once-only).
	runner.SetMeta(store, snap)

	row, ok := cache.lookup(key)
	if !ok || len(row.Supported) != 2 || row.Supported[0] != "low" || row.Supported[1] != "high" {
		t.Fatalf("bound lookup = %+v ok=%v, want seeded supported list", row, ok)
	}

	// Learn a fresh constraint; Runner.Close must drain the async write
	// before returning, so the row is durable while the store is still open.
	fresh := piEffortTestKey("vendor/fresh")
	cache.learn(fresh, "max", nil)
	runner.Close()

	rows, err := store.LoadPiEfforts(ctx, t0.Add(-time.Hour), 16, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Key == fresh && len(r.Unsupported) == 1 && r.Unsupported[0] == "max" {
			found = true
		}
	}
	if !found {
		t.Fatalf("learned row not drained before Runner.Close returned: %+v", rows)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart: a brand-new cache + runner rebinds from the durable rows.
	store2 := openStore()
	snap2, err := store2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runner2, cache2 := newRunner()
	runner2.SetMeta(store2, snap2)
	row, ok = cache2.lookup(fresh)
	if !ok || len(row.Unsupported) != 1 || row.Unsupported[0] != "max" {
		t.Fatalf("restart lookup = %+v ok=%v, want learned [max]", row, ok)
	}
	row, ok = cache2.lookup(key)
	if !ok || len(row.Supported) != 2 {
		t.Fatalf("restart seed lookup = %+v ok=%v", row, ok)
	}
	runner2.Close()
	if err := store2.Close(); err != nil {
		t.Fatal(err)
	}
}
