package wsagent

import (
	"container/list"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Learned pi effort constraints are Type 2 state on the daemon's held
// SQLite handle (pi_model_efforts): reads and publication are memory only,
// changed entries drain asynchronously off the request path, and the
// resident and pending working sets are independently bounded. Entries
// expire after piEffortTTL so a later turn re-probes higher levels instead
// of being locked out by a stale rejection forever.

const (
	piEffortCacheMaxKeys  = 1024
	piEffortCacheMaxBytes = 4 << 20
	piEffortTTL           = 7 * 24 * time.Hour
	piEffortDrainBatch    = 64
	piEffortExpiryBatch   = 128
)

type piEffortEntry struct {
	row  wsmeta.PiEfforts
	size int
	elem *list.Element
}

type piEffortPending struct {
	row  wsmeta.PiEfforts
	size int
	elem *list.Element
}

type piEffortCache struct {
	mu            sync.Mutex
	entries       map[wsmeta.PiEffortKey]*piEffortEntry
	lru           *list.List // front is least recently used; values are keys
	residentBytes int
	pending       map[wsmeta.PiEffortKey]*piEffortPending
	pendingOrder  *list.List // front is oldest pending update; values are keys
	pendingBytes  int
	save          func(wsmeta.PiEfforts) error
	deleteExpired func(before time.Time, limit int) (int64, error)
	logf          func(string, ...any)
	now           func() time.Time
	done          chan struct{}
	cleanupDone   chan struct{}
	closed        bool
	bound         bool
}

func newPiEffortCache() *piEffortCache {
	return &piEffortCache{
		entries:      make(map[wsmeta.PiEffortKey]*piEffortEntry),
		lru:          list.New(),
		pending:      make(map[wsmeta.PiEffortKey]*piEffortPending),
		pendingOrder: list.New(),
		now:          time.Now,
	}
}

func (c *piEffortCache) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func piEffortExpired(row wsmeta.PiEfforts, now time.Time) bool {
	return now.Sub(row.UpdatedAt) > piEffortTTL
}

func resolvePiEffortKey(key wsmeta.PiEffortKey) (wsmeta.PiEffortKey, bool) {
	key.Provider = strings.TrimSpace(key.Provider)
	key.Endpoint = strings.TrimSpace(key.Endpoint)
	key.Model = strings.TrimSpace(key.Model)
	if key.Provider == "" || key.Endpoint == "" || key.Model == "" {
		return wsmeta.PiEffortKey{}, false
	}
	return key, true
}

func clonePiEffortSlice(levels []string) []string {
	if levels == nil {
		return nil
	}
	out := make([]string, len(levels))
	copy(out, levels)
	return out
}

func clonePiEffortsRow(row wsmeta.PiEfforts) wsmeta.PiEfforts {
	row.Supported = clonePiEffortSlice(row.Supported)
	row.Unsupported = clonePiEffortSlice(row.Unsupported)
	return row
}

func equalPiEffortSets(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}

func piEffortsInScaleOrder(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for _, level := range piThinkingLevels {
		if set[level] {
			out = append(out, level)
		}
	}
	return out
}

// removePiEffortLevelsAtOrAbove drops level and every level above it from
// an explicit supported set: a fresh rejection invalidates that part of a
// previously learned list.
func removePiEffortLevelsAtOrAbove(levels []string, rank int) []string {
	out := make([]string, 0, len(levels))
	for _, level := range canonicalPiEfforts(levels) {
		if piEffortRank(level) < rank {
			out = append(out, level)
		}
	}
	return out
}

func removePiEffortLevel(levels []string, level string) []string {
	out := make([]string, 0, len(levels))
	for _, candidate := range canonicalPiEfforts(levels) {
		if candidate != level {
			out = append(out, candidate)
		}
	}
	return out
}

func (c *piEffortCache) removeEntryLocked(key wsmeta.PiEffortKey) {
	entry, ok := c.entries[key]
	if !ok {
		return
	}
	c.residentBytes -= entry.size
	c.lru.Remove(entry.elem)
	delete(c.entries, key)
}

func (c *piEffortCache) removePendingLocked(key wsmeta.PiEffortKey) {
	pending, ok := c.pending[key]
	if !ok {
		return
	}
	c.pendingBytes -= pending.size
	c.pendingOrder.Remove(pending.elem)
	delete(c.pending, key)
}

// insertResidentLocked stores a canonical row and evicts least recently
// used entries until both resident caps hold again. Eviction only drops
// memory; the durable row (or a still-pending write) is preserved.
func (c *piEffortCache) insertResidentLocked(row wsmeta.PiEfforts) {
	size := row.SizeBytes()
	if entry, ok := c.entries[row.Key]; ok {
		c.residentBytes += size - entry.size
		entry.row = row
		entry.size = size
		c.lru.MoveToBack(entry.elem)
	} else {
		entry := &piEffortEntry{row: row, size: size}
		entry.elem = c.lru.PushBack(row.Key)
		c.entries[row.Key] = entry
		c.residentBytes += size
	}
	for len(c.entries) > piEffortCacheMaxKeys || c.residentBytes > piEffortCacheMaxBytes {
		front := c.lru.Front()
		if front == nil {
			break
		}
		key := front.Value.(wsmeta.PiEffortKey)
		c.removeEntryLocked(key)
	}
}

func (c *piEffortCache) logDropLocked(format string, args ...any) {
	if c.logf != nil {
		c.logf(format, args...)
	}
}

// addPendingLocked coalesces row into the bounded pending-write set.
// Under pressure the oldest pending updates are discarded with a
// diagnostic: the in-memory constraint still applies this run, and the
// row is simply relearned later if it matters.
func (c *piEffortCache) addPendingLocked(row wsmeta.PiEfforts) {
	size := row.SizeBytes()
	if pending, ok := c.pending[row.Key]; ok {
		c.pendingBytes += size - pending.size
		pending.row = row
		pending.size = size
		c.pendingOrder.MoveToBack(pending.elem)
	} else {
		pending := &piEffortPending{row: row, size: size}
		pending.elem = c.pendingOrder.PushBack(row.Key)
		c.pending[row.Key] = pending
		c.pendingBytes += size
	}
	for len(c.pending) > piEffortCacheMaxKeys || c.pendingBytes > piEffortCacheMaxBytes {
		front := c.pendingOrder.Front()
		if front == nil {
			break
		}
		key := front.Value.(wsmeta.PiEffortKey)
		c.removePendingLocked(key)
		// Pressure diagnostics carry no key strings: endpoints and model
		// names are unbounded and must not reach logs from a hot path.
		c.logDropLocked("pi efforts: dropped oldest pending learned effort update under cache pressure")
	}
}

// liveEntryLocked returns the entry for key, removing it first when its
// TTL has passed so expiry needs no background sweep on the read path.
func (c *piEffortCache) liveEntryLocked(key wsmeta.PiEffortKey, now time.Time) (*piEffortEntry, bool) {
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if piEffortExpired(entry.row, now) {
		c.removeEntryLocked(key)
		c.removePendingLocked(key)
		return nil, false
	}
	c.lru.MoveToBack(entry.elem)
	return entry, true
}

// learn merges one rejection into the cache. With an explicit supported
// list it replaces the supported set (minus the rejected level itself,
// which a stale or echoed list may still name) and clears the unsupported
// set. Without a list it records the rejected level and every level above
// it as unsupported, correcting any explicit supported set by dropping
// that range. Unchanged constraints schedule no write.
func (c *piEffortCache) learn(keyArg wsmeta.PiEffortKey, rejected string, supported []string) {
	if c == nil {
		return
	}
	key, ok := resolvePiEffortKey(keyArg)
	if !ok {
		return
	}
	rejectedLevel := piEffortProviderLevel(rejected)
	rejectedRank := piEffortRank(rejectedLevel)
	now := c.currentTime()
	c.mu.Lock()
	defer c.mu.Unlock()

	var base wsmeta.PiEfforts
	haveBase := false
	if _, live := c.liveEntryLocked(key, now); live {
		base = c.entries[key].row
		haveBase = true
	}

	row := wsmeta.PiEfforts{Key: key}
	if supported != nil {
		list := canonicalPiEfforts(supported)
		if rejectedRank > 0 {
			list = removePiEffortLevel(list, rejectedLevel)
		}
		row.Supported = list
	} else if haveBase && base.Supported != nil {
		list := clonePiEffortSlice(base.Supported)
		if rejectedRank > 0 {
			list = removePiEffortLevelsAtOrAbove(list, rejectedRank)
		}
		row.Supported = list
	} else {
		set := map[string]bool{}
		if haveBase {
			for _, level := range base.Unsupported {
				set[level] = true
			}
		}
		if rejectedRank > 0 {
			for _, level := range piThinkingLevels[rejectedRank:] {
				set[level] = true
			}
		}
		row.Unsupported = piEffortsInScaleOrder(set)
	}
	if row.Supported == nil && row.Unsupported == nil {
		return
	}
	row.UpdatedAt = now
	if size := row.SizeBytes(); size > piEffortCacheMaxBytes {
		c.logDropLocked("pi efforts: dropped learned effort update: row exceeds cache byte cap")
		return
	}
	if haveBase && equalPiEffortSets(base.Supported, row.Supported) && equalPiEffortSets(base.Unsupported, row.Unsupported) {
		return
	}
	c.insertResidentLocked(row)
	if c.save == nil || c.closed {
		return
	}
	c.addPendingLocked(clonePiEffortsRow(row))
	if c.done == nil {
		c.done = make(chan struct{})
		go c.drain()
	}
}

func (c *piEffortCache) lookup(keyArg wsmeta.PiEffortKey) (wsmeta.PiEfforts, bool) {
	if c == nil {
		return wsmeta.PiEfforts{}, false
	}
	key, ok := resolvePiEffortKey(keyArg)
	if !ok {
		return wsmeta.PiEfforts{}, false
	}
	now := c.currentTime()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, live := c.liveEntryLocked(key, now)
	if !live {
		return wsmeta.PiEfforts{}, false
	}
	return clonePiEffortsRow(entry.row), true
}

// filter returns a fresh slice holding only the levels the learned
// constraint for key permits. The input slice is never mutated, and an
// unknown or unresolved key returns an unchanged clone. An explicitly
// empty supported set is the off-only constraint: it yields "off" when
// the raw levels allow it (so pickers do not fall back to global
// defaults for an empty result), and nothing otherwise.
func (c *piEffortCache) filter(keyArg wsmeta.PiEffortKey, levels []string) []string {
	if levels == nil {
		return nil
	}
	if c == nil {
		return clonePiEffortSlice(levels)
	}
	key, ok := resolvePiEffortKey(keyArg)
	if !ok {
		return clonePiEffortSlice(levels)
	}
	now := c.currentTime()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, live := c.liveEntryLocked(key, now)
	if !live {
		return clonePiEffortSlice(levels)
	}
	supportedSet, _ := piEffortLevelSet(entry.row.Supported)
	unsupportedSet, _ := piEffortLevelSet(entry.row.Unsupported)
	out := make([]string, 0, len(levels))
	if entry.row.Supported != nil && len(supportedSet) == 0 {
		for _, level := range levels {
			if piEffortProviderLevel(level) == "off" {
				out = append(out, level)
			}
		}
		return out
	}
	for _, level := range levels {
		canonical := piEffortProviderLevel(level)
		if entry.row.Supported != nil {
			if supportedSet[canonical] {
				out = append(out, level)
			}
			continue
		}
		if !unsupportedSet[canonical] {
			out = append(out, level)
		}
	}
	return out
}

// normalize clamps a requested level against the learned constraint for
// key. An explicit supported set delegates to piFallbackEffort; a
// no-list constraint steps down to the nearest lower level that is
// neither unsupported nor outside the SDK's available levels. Unknown,
// expired, and unresolved keys return requested unchanged, and an off
// request is never normalized to anything else.
func (c *piEffortCache) normalize(keyArg wsmeta.PiEffortKey, requested string, available []string) string {
	if c == nil {
		return requested
	}
	key, ok := resolvePiEffortKey(keyArg)
	if !ok {
		return requested
	}
	canonical := piEffortProviderLevel(requested)
	rank := piEffortRank(canonical)
	if rank < 0 {
		return requested
	}
	if canonical == "off" {
		return requested
	}
	now := c.currentTime()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, live := c.liveEntryLocked(key, now)
	if !live {
		return requested
	}
	availableSet, hasAvailable := piEffortLevelSet(available)
	if entry.row.Supported != nil {
		if supportedSet, _ := piEffortLevelSet(entry.row.Supported); supportedSet[canonical] &&
			(!hasAvailable || availableSet[canonical]) {
			return requested
		}
		fallback, _ := piFallbackEffort(canonical, entry.row.Supported, available)
		if fallback == canonical {
			return requested
		}
		return fallback
	}
	unsupportedSet, _ := piEffortLevelSet(entry.row.Unsupported)
	if !unsupportedSet[canonical] && (!hasAvailable || availableSet[canonical]) {
		return requested
	}
	for r := rank - 1; r >= 0; r-- {
		candidate := piThinkingLevels[r]
		if unsupportedSet[candidate] {
			continue
		}
		if hasAvailable && !availableSet[candidate] {
			continue
		}
		return candidate
	}
	return requested
}

// drain persists pending updates oldest first in bounded batches from a
// single goroutine per cache. It exits when the pending set is empty and
// is restarted by the next learn that schedules a write.
func (c *piEffortCache) drain() {
	for {
		c.mu.Lock()
		if len(c.pending) == 0 {
			close(c.done)
			c.done = nil
			c.mu.Unlock()
			return
		}
		save := c.save
		logf := c.logf
		batch := make([]wsmeta.PiEfforts, 0, piEffortDrainBatch)
		for len(batch) < piEffortDrainBatch {
			front := c.pendingOrder.Front()
			if front == nil {
				break
			}
			key := front.Value.(wsmeta.PiEffortKey)
			pending := c.pending[key]
			c.removePendingLocked(key)
			batch = append(batch, clonePiEffortsRow(pending.row))
		}
		c.mu.Unlock()
		if save == nil {
			continue
		}
		for _, row := range batch {
			if err := save(row); err != nil && logf != nil {
				logf("pi efforts: persist learned effort update: %v", err)
			}
		}
	}
}

func (c *piEffortCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	done := c.done
	cleanupDone := c.cleanupDone
	c.mu.Unlock()
	if done != nil {
		<-done
	}
	if cleanupDone != nil {
		<-cleanupDone
	}
}

// bind loads the durable rows once and attaches the held store handle for
// asynchronous writes and expiry cleanup. It is a no-op after the first
// bind, so repeated SetMeta calls never spawn competing goroutines.
func (c *piEffortCache) bind(store *wsmeta.Store, logf func(string, ...any)) {
	if c == nil || store == nil {
		return
	}
	now := c.currentTime()
	c.mu.Lock()
	if c.bound {
		c.mu.Unlock()
		return
	}
	c.bound = true
	c.mu.Unlock()

	rows, err := store.LoadPiEfforts(context.Background(), now.Add(-piEffortTTL),
		piEffortCacheMaxKeys, piEffortCacheMaxBytes)
	if err != nil && logf != nil {
		logf("pi efforts: load learned effort cache: %v", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.logf = logf
	c.save = func(row wsmeta.PiEfforts) error {
		return store.PutPiEfforts(context.Background(), row)
	}
	c.deleteExpired = func(before time.Time, limit int) (int64, error) {
		return store.DeleteExpiredPiEfforts(context.Background(), before, limit)
	}
	// Rows arrive newest first; inserting oldest first leaves the newest
	// rows most recently used, and pressure evicts the oldest first.
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		key, ok := resolvePiEffortKey(row.Key)
		if !ok {
			continue
		}
		row.Key = key
		// Skip corrupt rows outright: canonicalizing a list of unknown
		// tokens would degrade it to the empty off-only set and poison
		// the model's capability for the TTL window. A skipped row stays
		// unknown (no entry) instead.
		if !validPiStoredEfforts(row.Supported) || !validPiStoredEfforts(row.Unsupported) {
			continue
		}
		row.Supported = canonicalPiEfforts(row.Supported)
		row.Unsupported = canonicalPiEfforts(row.Unsupported)
		if row.Supported == nil && row.Unsupported == nil {
			continue
		}
		if piEffortExpired(row, now) {
			continue
		}
		if row.SizeBytes() > piEffortCacheMaxBytes {
			continue
		}
		c.insertResidentLocked(row)
	}
	if !c.closed && c.cleanupDone == nil {
		c.cleanupDone = make(chan struct{})
		go c.cleanupExpired()
	}
}

// cleanupExpired deletes expired durable rows in bounded indexed batches
// until a batch comes back short, then exits. At least one batch always
// runs: close() sets closed and waits for this goroutine, so aborting
// before the first pass would silently skip the drain it is waiting for.
// After a full batch the closed flag stops further passes, leaving any
// remainder for the next startup load to skip and clean.
func (c *piEffortCache) cleanupExpired() {
	defer close(c.cleanupDone)
	for {
		now := c.currentTime()
		c.mu.Lock()
		deleteExpired := c.deleteExpired
		logf := c.logf
		c.mu.Unlock()
		if deleteExpired == nil {
			return
		}
		deleted, err := deleteExpired(now.Add(-piEffortTTL), piEffortExpiryBatch)
		if err != nil {
			if logf != nil {
				logf("pi efforts: delete expired learned effort rows: %v", err)
			}
			return
		}
		if deleted < piEffortExpiryBatch {
			return
		}
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return
		}
	}
}

func (r *Runner) bindPiEfforts(store *wsmeta.Store) {
	if r == nil || store == nil {
		return
	}
	seen := make(map[*piEffortCache]bool)
	for _, reg := range r.opts.Backends {
		backend, ok := reg.Backend.(PiRPCBackend)
		if !ok || backend.efforts == nil || seen[backend.efforts] {
			continue
		}
		seen[backend.efforts] = true
		backend.efforts.bind(store, func(format string, args ...any) {
			if r.opts.Log != nil {
				fmt.Fprintln(r.opts.Log, fmt.Sprintf(format, args...))
			}
		})
	}
}
