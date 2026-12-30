package wsauditstore

import (
	"container/list"
	"time"
)

// Both read caches evict by last use. Each keeps its keys in a list, most
// recently used first, so a full cache takes its victim from the back instead
// of scanning the map. Every method runs under pageCaches.mu.

type cachedPage struct {
	page  EventPage
	bytes int
	use   *list.Element // in pageCaches.pageUse, holding the pageKey
}

type cachedSegment struct {
	*pageSegment
	use     *list.Element // in pageCaches.segmentUse, holding the pageSegmentKey
	lastUse time.Time
}

func (c *pageCaches) touchPage(key pageKey) (EventPage, bool) {
	v, ok := c.pages[key]
	if ok {
		c.pageUse.MoveToFront(v.use)
	}
	return v.page, ok
}

// putPage evicts until p, charged n bytes, fits. n must be within the byte cap.
func (c *pageCaches) putPage(key pageKey, p EventPage, n int) {
	c.dropPage(key)
	for len(c.pages) >= pageCacheEntries || c.pageBytes+n > pageCacheBytes {
		c.dropPage(c.pageUse.Back().Value.(pageKey))
	}
	if c.pages == nil {
		c.pages = make(map[pageKey]cachedPage)
	}
	c.pages[key] = cachedPage{page: p, bytes: n, use: c.pageUse.PushFront(key)}
	c.pageBytes += n
}

func (c *pageCaches) dropPage(key pageKey) {
	if v, ok := c.pages[key]; ok {
		delete(c.pages, key)
		c.pageUse.Remove(v.use)
		c.pageBytes -= v.bytes
	}
}

func (c *pageCaches) touchSegment(key pageSegmentKey, now func() time.Time) *pageSegment {
	v, ok := c.segments[key]
	if !ok {
		return nil
	}
	c.segmentUse.MoveToFront(v.use)
	v.lastUse = cacheTime(now)
	c.segments[key] = v
	return v.pageSegment
}

// putSegment evicts until seg fits in total bytes. seg must be within total.
func (c *pageCaches) putSegment(key pageSegmentKey, seg *pageSegment, total int, now func() time.Time) {
	c.dropSegment(key)
	for len(c.segments) >= segmentCacheEntries || c.segmentBytes+seg.bytes > total {
		c.dropSegment(c.segmentUse.Back().Value.(pageSegmentKey))
	}
	if c.segments == nil {
		c.segments = make(map[pageSegmentKey]cachedSegment)
	}
	c.segments[key] = cachedSegment{pageSegment: seg, use: c.segmentUse.PushFront(key), lastUse: cacheTime(now)}
	c.segmentBytes += seg.bytes
}

func (c *pageCaches) dropSegment(key pageSegmentKey) {
	if v, ok := c.segments[key]; ok {
		delete(c.segments, key)
		c.segmentUse.Remove(v.use)
		c.segmentBytes -= v.bytes
	}
}

const segmentCacheIdleTTL = 15 * time.Minute

// cacheTime also supports zero-valued caches in fixtures.
func cacheTime(now func() time.Time) time.Time {
	if now != nil {
		return now()
	}
	return time.Now()
}

// trimSegments stops at the first recent entry: last-use order is already
// maintained by hits and inserts. The caller holds pageCaches.mu.
func (c *pageCaches) trimSegments(now time.Time) {
	for back := c.segmentUse.Back(); back != nil; back = c.segmentUse.Back() {
		key := back.Value.(pageSegmentKey)
		if now.Sub(c.segments[key].lastUse) < segmentCacheIdleTTL {
			break
		}
		c.dropSegment(key)
	}
}
