package wswhiteboard

import (
	"container/list"
	"crypto/sha256"
	"strings"
	"sync"
)

// panelDiffCacheMaxEntries and panelDiffCacheMaxBytes bound the global
// panel-diff LRU: 1024 entries cover a 500-topic working set of small panel
// pairs (and the 128-entry timeline window many times over) without cyclic
// eviction misses, while 4 MiB caps residency for large panels.
const (
	panelDiffCacheMaxEntries = 1024
	panelDiffCacheMaxBytes   = 4 << 20
)

// panelDiffCacheEntryOverhead conservatively covers, per retained entry
// (including nil-diff entries): the duplicated cache keys (the map key and
// entry.key, 128 bytes together), the panelDiffCacheEntry and panelDiff
// structs, the edits slice header, the list element, the map slot, and
// allocator slack. Both retained texts are counted on top of it (the stored
// diff's old field aliases the prior-text clone, so it is not counted
// twice), as is the edits backing array.
const panelDiffCacheEntryOverhead = 512

// panelDiffCacheKey names one version pair: both entry IDs and a 128-bit
// truncated SHA-256 fingerprint of each text (>= 128 bits per text).
type panelDiffCacheKey struct {
	priorID, curID string
	priorFP, curFP [16]byte
}

func panelDiffFingerprint(s string) [16]byte {
	h := sha256.New()
	// Feed bounded stack chunks through the concrete hash.Write:
	// io.WriteString on a sha256 digest falls back to []byte(s), copying
	// the whole text on every cache lookup.
	var chunk [1024]byte
	for len(s) > 0 {
		n := min(len(s), len(chunk))
		copy(chunk[:], s[:n])
		_, _ = h.Write(chunk[:n])
		s = s[n:]
	}
	var sum [sha256.Size]byte
	full := h.Sum(sum[:0])
	var fp [16]byte
	copy(fp[:], full[:16])
	return fp
}

func panelDiffCacheKeyFor(priorID, curID, priorText, curText string) panelDiffCacheKey {
	return panelDiffCacheKey{
		priorID: priorID, curID: curID,
		priorFP: panelDiffFingerprint(priorText),
		curFP:   panelDiffFingerprint(curText),
	}
}

// panelDiffCacheEntry is one retained diff. oldText/curText are owned clones
// (never substrings of a caller's larger string), kept for the exact-match
// check on every hit and counted toward the byte cap; diff is a private
// clone whose old field aliases oldText's clone. diff may be nil (the pair
// had no edits); nil entries still count their overhead and texts.
type panelDiffCacheEntry struct {
	key              panelDiffCacheKey
	oldText, curText string
	diff             *panelDiff
	cost             int
}

// panelDiffCache is a bounded LRU with O(1) lookup, promotion and eviction
// (map + doubly linked list, evicting from the back; each entry is evicted
// at most once, so no threshold sweep ever walks the whole cache).
type panelDiffCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	bytes      int
	ll         *list.List // front = most recently used; values are *panelDiffCacheEntry
	items      map[panelDiffCacheKey]*list.Element
}

func newPanelDiffCache(maxEntries, maxBytes int) *panelDiffCache {
	if maxEntries < 0 {
		maxEntries = 0
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &panelDiffCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[panelDiffCacheKey]*list.Element),
	}
}

var globalPanelDiffCache = newPanelDiffCache(panelDiffCacheMaxEntries, panelDiffCacheMaxBytes)

// size reports the retained entry count and accounted bytes.
func (c *panelDiffCache) size() (entries, bytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items), c.bytes
}

// panelDiffCacheCost accounts one entry conservatively: fixed overhead, both
// entry IDs, both retained texts, and the edits backing array at 64 bytes
// per edit (a blockEdit is 40 bytes; the slack covers slice growth).
func panelDiffCacheCost(key panelDiffCacheKey, priorText, curText string, diff *panelDiff) int {
	cost := panelDiffCacheEntryOverhead + len(key.priorID) + len(key.curID) + len(priorText) + len(curText)
	if diff != nil {
		cost += len(diff.edits) * 64
	}
	return cost
}

// clonePanelDiff copies a diff and its edits slice so cached state is never
// aliased by a caller (and vice versa). Strings are immutable and shared.
func clonePanelDiff(d *panelDiff) *panelDiff {
	if d == nil {
		return nil
	}
	c := *d
	if d.edits != nil {
		c.edits = append([]blockEdit(nil), d.edits...)
	}
	return &c
}

// get returns a clone of the retained diff for key when the retained texts
// match exactly (the fingerprint in the key only screens; a same-ID pair
// with different text, or a hash collision, misses). A hit promotes the
// entry to most-recently-used. The retained entry is immutable once put
// publishes it, so the exact-text check and the edits clone run outside
// c.mu on the captured entry; only a brief relock promotes it if it is
// still retained.
func (c *panelDiffCache) get(key panelDiffCacheKey, priorText, curText string) (*panelDiff, bool) {
	c.mu.Lock()
	el, ok := c.items[key]
	if !ok {
		c.mu.Unlock()
		return nil, false
	}
	e := el.Value.(*panelDiffCacheEntry)
	c.mu.Unlock()
	if e.oldText != priorText || e.curText != curText {
		return nil, false
	}
	d := clonePanelDiff(e.diff)
	c.mu.Lock()
	if cur, ok := c.items[key]; ok && cur == el {
		c.ll.MoveToFront(cur)
	}
	c.mu.Unlock()
	return d, true
}

// put retains a private clone of diff under key, replacing any previous
// entry for the key and evicting least-recently-used entries until both caps
// hold. An entry whose accounted cost exceeds the byte cap (or a disabled
// cache) is not retained. The returned-to-caller diff is never the stored
// one: put clones it, and the stored texts and key IDs are fresh clones, so
// no caller substring is retained.
func (c *panelDiffCache) put(key panelDiffCacheKey, priorText, curText string, diff *panelDiff) {
	cost := panelDiffCacheCost(key, priorText, curText, diff)
	if c.maxEntries <= 0 || c.maxBytes <= 0 || cost > c.maxBytes {
		return // never retained: skip the clones entirely
	}
	storedOld := strings.Clone(priorText)
	storedCur := strings.Clone(curText)
	storedKey := panelDiffCacheKey{
		priorID: strings.Clone(key.priorID), curID: strings.Clone(key.curID),
		priorFP: key.priorFP, curFP: key.curFP,
	}
	stored := clonePanelDiff(diff)
	if stored != nil {
		stored.old = storedOld
	}
	e := &panelDiffCacheEntry{key: storedKey, oldText: storedOld, curText: storedCur, diff: stored, cost: cost}

	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[storedKey]; ok {
		c.removeLocked(el)
	}
	for len(c.items) >= c.maxEntries || c.bytes+cost > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
	c.items[storedKey] = c.ll.PushFront(e)
	c.bytes += cost
}

func (c *panelDiffCache) removeLocked(el *list.Element) {
	e := el.Value.(*panelDiffCacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.bytes -= e.cost
}

// diffPanelMemoized returns the panel diff for an immutable prior/current
// entry pair, serving the global LRU when the pair (identities and both
// texts) matches a retained entry and computing via diffPanel otherwise.
// diffPanel itself stays uncached (it is the microbenchmark's baseline and
// the exact computation the cache must reproduce). Callers keep their
// Historical / prior / Mockup predicates before calling; this wrapper only
// keys on the two entry identities plus a fingerprint of both texts, so a
// reused entry ID with modified text misses instead of serving a stale diff.
func diffPanelMemoized(prior, cur Entry) *panelDiff {
	key := panelDiffCacheKeyFor(prior.ID, cur.ID, prior.Text, cur.Text)
	if d, ok := globalPanelDiffCache.get(key, prior.Text, cur.Text); ok {
		return d
	}
	d := diffPanel(prior.Text, cur.Text)
	globalPanelDiffCache.put(key, prior.Text, cur.Text, d)
	return d
}
