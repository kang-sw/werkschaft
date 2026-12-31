package wsdashboard

import (
	"container/list"
	"html/template"
	"strings"
	"sync"
)

const (
	streamingReplyCacheEntries = 32
	streamingReplyCacheBytes   = 2 << 20
	// Reserve the full per-session payload budget for each retained memo:
	// at most 16 MiB of payload, plus cloned session IDs and bounded metadata.
	streamingReplyCacheSessions        = 8
	streamingReplyCacheSessionKeyBytes = 8 << 10
	// Reserve both copies of the key (entry and map), the list element,
	// string headers, and map bucket slack in addition to string payloads.
	streamingReplyEntryOverhead = 512
)

// Only the fixed served-page renderer opts in. Arbitrary TextTargets and
// replyRender callbacks have no cacheable identity.
type streamingReplyContext struct {
	cache       *entryCache
	generation  uint64
	lang, theme string
}

// Every string is compared exactly, then cloned only when retained. In
// particular a segment or session ID must not pin its source's backing string.
type streamingReplyKey struct {
	text, salt, root, replyID, references, lang, theme string
	generation                                         uint64
	policy                                             string
}

func (k streamingReplyKey) bytes() int {
	return streamingReplyEntryOverhead + len(k.text) + len(k.salt) + len(k.root) + len(k.replyID) + len(k.references) + len(k.lang) + len(k.theme) + len(k.policy)
}

func (k streamingReplyKey) clone() streamingReplyKey {
	k.text, k.salt = strings.Clone(k.text), strings.Clone(k.salt)
	k.root, k.replyID = strings.Clone(k.root), strings.Clone(k.replyID)
	k.references = strings.Clone(k.references)
	k.lang, k.theme = strings.Clone(k.lang), strings.Clone(k.theme)
	k.policy = strings.Clone(k.policy)
	return k
}

type streamingReplyEntry struct {
	key  streamingReplyKey
	html template.HTML
	size int
}

// A memo belongs to one active session. Its values contain only immutable
// strings, never page/projection pointers or callbacks. Builds run off-lock,
// like the finished-entry cache; concurrent misses may build the same value.
type streamingReplyMemo struct {
	mu      sync.Mutex
	order   list.List
	byKey   map[streamingReplyKey]*list.Element
	bytes   int
	retired bool
}

func (c *entryCache) streamingSession(replyID string) *streamingReplyMemo {
	if c == nil || len(replyID) > streamingReplyCacheSessionKeyBytes {
		return &streamingReplyMemo{retired: true}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := c.streaming[replyID]; m != nil {
		for i, id := range c.streamingOrder {
			if id == replyID {
				copy(c.streamingOrder[1:i+1], c.streamingOrder[:i])
				c.streamingOrder[0] = id
				break
			}
		}
		return m
	}
	for len(c.streamingOrder) >= streamingReplyCacheSessions || c.streamingKeyBytes+len(replyID) > streamingReplyCacheSessionKeyBytes {
		c.forgetStreamingLocked(c.streamingOrder[len(c.streamingOrder)-1])
	}
	if c.streaming == nil {
		c.streaming = make(map[string]*streamingReplyMemo)
	}
	if c.streamingOrder == nil {
		c.streamingOrder = make([]string, 0, streamingReplyCacheSessions)
	}
	id := strings.Clone(replyID)
	m := &streamingReplyMemo{byKey: make(map[streamingReplyKey]*list.Element)}
	c.streaming[id] = m
	c.streamingOrder = append(c.streamingOrder, "")
	copy(c.streamingOrder[1:], c.streamingOrder[:len(c.streamingOrder)-1])
	c.streamingOrder[0] = id
	c.streamingKeyBytes += len(id)
	return m
}

// forgetStreamingLocked requires c.mu. Lock ordering is c.mu then m.mu; memo
// operations never acquire c.mu. Retire before admitting a replacement so old
// closures and off-lock builds cannot hit or repopulate an evicted memo.
func (c *entryCache) forgetStreamingLocked(replyID string) {
	m := c.streaming[replyID]
	if m == nil {
		return
	}
	m.retire()
	delete(c.streaming, replyID)
	c.streamingKeyBytes -= len(replyID)
	for i, id := range c.streamingOrder {
		if id == replyID {
			copy(c.streamingOrder[i:], c.streamingOrder[i+1:])
			last := len(c.streamingOrder) - 1
			c.streamingOrder[last] = ""
			c.streamingOrder = c.streamingOrder[:last]
			break
		}
	}
}

// Retirement also disables old render closures, so an in-flight view cannot
// repopulate or hit the memo after reply end or session removal.
func (m *streamingReplyMemo) retire() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retired = true
	m.byKey = nil
	m.order.Init()
	m.bytes = 0
}

func (c *entryCache) endStreaming(replyID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.forgetStreamingLocked(replyID)
	c.mu.Unlock()
}

// build is invoked only on a miss and is never retained. Counting here gives
// tests/benchmarks a local deterministic seam for actual Markdown builds.
func (c *entryCache) renderStreaming(m *streamingReplyMemo, key streamingReplyKey, build func() template.HTML) template.HTML {
	if c == nil || m == nil {
		return build()
	}
	m.mu.Lock()
	if !m.retired {
		if el := m.byKey[key]; el != nil {
			m.order.MoveToFront(el)
			html := el.Value.(*streamingReplyEntry).html
			m.mu.Unlock()
			return html
		}
	}
	m.mu.Unlock()
	c.streamingBuilds.Add(1)
	html := build()
	size := key.bytes() + len(html)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.retired || size > streamingReplyCacheBytes {
		return html
	}
	if el := m.byKey[key]; el != nil {
		m.order.MoveToFront(el)
		return html
	}
	for m.order.Len() >= streamingReplyCacheEntries || m.bytes+size > streamingReplyCacheBytes {
		el := m.order.Back()
		entry := el.Value.(*streamingReplyEntry)
		delete(m.byKey, entry.key)
		m.order.Remove(el)
		m.bytes -= entry.size
	}
	key = key.clone()
	entry := &streamingReplyEntry{key: key, html: template.HTML(strings.Clone(string(html))), size: size}
	m.byKey[key] = m.order.PushFront(entry)
	m.bytes += size
	return html
}

func (c *entryCache) streamingBuildCount() int { return int(c.streamingBuilds.Load()) }

// streamingSize reports the retained entries and accounted bytes for tests.
func (c *entryCache) streamingSize(replyID string) (int, int) {
	c.mu.Lock()
	m := c.streaming[replyID]
	c.mu.Unlock()
	if m == nil {
		return 0, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.order.Len(), m.bytes
}

// streamingSessionSize reports aggregate retained memos and cloned ID bytes.
func (c *entryCache) streamingSessionSize() (int, int) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.streaming), c.streamingKeyBytes
}
