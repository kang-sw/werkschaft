package wswhiteboard

import (
	"container/list"
	"strings"
	"sync"
	"unsafe"
)

// Only PlainHTML's target-independent output is reusable. Keep live labels,
// statuses, anchors and dependency keys out of this process-wide LRU.
type referenceSummaryCache struct {
	mu                                   sync.Mutex
	entries                              map[string]*list.Element
	queue                                list.List
	maxEntries, maxBytes, maxSourceBytes int
	counts                               referenceSummaryCacheStats
}

type referenceSummaryCacheStats struct {
	Entries, Bytes                   int
	Hits, Misses, Evictions, Skipped uint64
}

type referenceSummaryEntry struct {
	source, summary string
}

const summaryEntryOverhead = int(unsafe.Sizeof(referenceSummaryEntry{})+unsafe.Sizeof(list.Element{})) + 128 // map bucket allowance

func (e referenceSummaryEntry) bytes() int {
	return summaryEntryOverhead + len(e.source) + len(e.summary)
}

// The 48-topic projection cycles through 528 distinct sources and misses
// on every pass at 512 slots. Allow room for point reads and larger bodies
// while limiting any one source to 1/32 of the total budget.
var referenceSummaries = newReferenceSummaryCache(768, 1<<20, 32<<10)

func newReferenceSummaryCache(maxEntries, maxBytes, maxSourceBytes int) *referenceSummaryCache {
	return &referenceSummaryCache{
		entries:    make(map[string]*list.Element),
		maxEntries: maxEntries, maxBytes: maxBytes, maxSourceBytes: maxSourceBytes,
	}
}

func (c *referenceSummaryCache) stats() referenceSummaryCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts
}

func (c *referenceSummaryCache) get(source string) string {
	if c.maxEntries <= 0 || c.maxBytes <= 0 || c.maxSourceBytes <= 0 || len(source) > c.maxSourceBytes {
		c.mu.Lock()
		c.counts.Misses++
		c.counts.Skipped++
		c.mu.Unlock()
		return uncachedReferenceSummary(source)
	}
	c.mu.Lock()
	if e := c.entries[source]; e != nil {
		c.queue.MoveToFront(e)
		c.counts.Hits++
		summary := e.Value.(referenceSummaryEntry).summary
		c.mu.Unlock()
		return summary
	}
	c.counts.Misses++
	c.mu.Unlock()

	// Parsing may be expensive and may itself access the reference plan cache.
	summary := uncachedReferenceSummary(source)
	entry := referenceSummaryEntry{source, summary}
	if entry.bytes() > c.maxBytes {
		c.mu.Lock()
		c.counts.Skipped++
		c.mu.Unlock()
		return summary
	}
	// Either string may be a short slice of a much larger backing store.
	entry.source = strings.Clone(source)
	entry.summary = strings.Clone(summary)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[source]; e != nil {
		c.queue.MoveToFront(e)
		return e.Value.(referenceSummaryEntry).summary
	}
	for c.counts.Entries >= c.maxEntries || c.counts.Bytes > c.maxBytes-entry.bytes() {
		e := c.queue.Back()
		old := c.queue.Remove(e).(referenceSummaryEntry)
		delete(c.entries, old.source)
		c.counts.Entries--
		c.counts.Bytes -= old.bytes()
		c.counts.Evictions++
	}
	c.entries[entry.source] = c.queue.PushFront(entry)
	c.counts.Entries++
	c.counts.Bytes += entry.bytes()
	return entry.summary
}
