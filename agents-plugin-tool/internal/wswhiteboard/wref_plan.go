package wswhiteboard

import (
	"container/list"
	"strings"
	"sync"
	"unsafe"
)

// Plans contain authored bytes and unresolved tokens only. Live targets are
// resolved separately for each caller, including callers sharing a cache hit.
type referencePlan struct {
	source string
	prefix string
	tokens []referencePlanToken
}

type referencePlanToken struct {
	token              ReferenceToken
	literal            string
	historicalEligible bool
}

func (p referencePlan) resolve(lookup ReferenceLookup) ReferenceText {
	r := ReferenceText{Source: p.source, prefix: p.prefix}
	if len(p.tokens) > 0 {
		r.refs = make([]Reference, len(p.tokens))
		for i, token := range p.tokens {
			if token.literal != "" {
				r.refs[i] = Reference{Label: token.literal, literal: true}
			} else {
				r.refs[i] = lookup.Resolve(token.token)
			}
		}
	}
	return r
}

func (p referencePlan) dependencyKey(lookup, historical ReferenceLookup) string {
	var b strings.Builder
	for _, token := range p.tokens {
		if token.literal != "" {
			continue
		}
		t := token.token
		refs := lookup
		if t.Valid && t.Kind == "e" {
			if _, ok := historical[referenceKey(t.Kind, t.ID)]; ok {
				refs = historical
			}
		}
		writeReferenceKey(&b, refs.Resolve(t))
	}
	return b.String()
}

func referenceDependencyKey(source string, lookup ReferenceLookup) string {
	if !strings.Contains(source, "<ws:wref") {
		return ""
	}
	return referencePlans.get(source).dependencyKey(lookup, nil)
}

// The lexical scanner intentionally differs from the Markdown boundary parser.
// Keep its eligibility on the plan so a key hit never has to scan again.
func (p *referencePlan) markHistoricalEligibility(source string) {
	var eligible map[string]bool
	for _, token := range p.tokens {
		if token.literal == "" && token.token.Valid && token.token.Kind == "e" {
			if eligible == nil {
				eligible = make(map[string]bool)
			}
			eligible[token.token.ID] = false
		}
	}
	if len(eligible) == 0 {
		return
	}
	remaining := len(eligible)
	scanReferenceEntryIDs(source, func(id string) bool {
		if found, needed := eligible[id]; needed && !found {
			eligible[id] = true
			remaining--
		}
		return remaining > 0
	})
	for i := range p.tokens {
		t := &p.tokens[i]
		t.historicalEligible = t.literal == "" && t.token.Valid && t.token.Kind == "e" && eligible[t.token.ID]
	}
}

type referencePlanEntry struct {
	key   string
	plan  *referencePlan
	bytes int
}

type referencePlanCacheStats struct {
	Entries, Bytes                           int
	Hits, Misses, Parses, Evictions, Skipped uint64
}

type referencePlanCache struct {
	mu                                   sync.Mutex
	entries                              map[string]*list.Element
	queue                                list.List
	maxEntries, maxBytes, maxSourceBytes int
	counts                               referencePlanCacheStats
}

func newReferencePlanCache(maxEntries, maxBytes, maxSourceBytes int) *referencePlanCache {
	return &referencePlanCache{
		entries:    make(map[string]*list.Element),
		maxEntries: maxEntries, maxBytes: maxBytes, maxSourceBytes: maxSourceBytes,
	}
}

var referencePlans = newReferencePlanCache(512, 8<<20, 256<<10)

func (c *referencePlanCache) stats() referencePlanCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts
}

func (c *referencePlanCache) get(source string) *referencePlan {
	c.mu.Lock()
	if e := c.entries[source]; e != nil {
		c.queue.MoveToFront(e)
		c.counts.Hits++
		plan := e.Value.(*referencePlanEntry).plan
		c.mu.Unlock()
		return plan
	}
	c.counts.Misses++
	c.counts.Parses++
	c.mu.Unlock()

	cacheable := c.maxEntries > 0 && c.maxBytes > 0 && len(source) <= c.maxSourceBytes
	if cacheable {
		// Clone before parsing: token/literal substrings must not keep a
		// caller's arbitrarily large backing string alive through a small key.
		source = strings.Clone(source)
	}
	p := buildReferencePlan(source, nil)
	p.markHistoricalEligibility(source)
	bytes := 0
	if cacheable {
		bytes = p.retainedBytes(source)
		cacheable = bytes <= c.maxBytes
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !cacheable {
		c.counts.Skipped++
		return &p
	}
	if e := c.entries[source]; e != nil {
		c.queue.MoveToFront(e)
		return e.Value.(*referencePlanEntry).plan
	}
	for c.counts.Entries >= c.maxEntries || c.counts.Bytes > c.maxBytes-bytes {
		e := c.queue.Back()
		old := e.Value.(*referencePlanEntry)
		delete(c.entries, old.key)
		c.queue.Remove(e)
		c.counts.Entries--
		c.counts.Bytes -= old.bytes
		c.counts.Evictions++
	}
	c.entries[source] = c.queue.PushFront(&referencePlanEntry{key: source, plan: &p, bytes: bytes})
	c.counts.Entries++
	c.counts.Bytes += bytes
	return &p
}

// Compact all variable backing stores before charging them. In particular,
// entity-decoded/trimmed token strings need not share the cloned key's storage,
// and a Builder or append can retain more capacity than its visible length.
func (p *referencePlan) retainedBytes(key string) int {
	p.source = strings.Clone(p.source)
	p.prefix = strings.Clone(p.prefix)
	tokens := make([]referencePlanToken, len(p.tokens))
	copy(tokens, p.tokens)
	p.tokens = tokens
	bytes := len(key) + len(p.source) + len(p.prefix) + cap(tokens)*int(unsafe.Sizeof(referencePlanToken{}))
	bytes += int(unsafe.Sizeof(referencePlan{})) + int(unsafe.Sizeof(referencePlanEntry{})) + int(unsafe.Sizeof(list.Element{})) + 128 // map bucket allowance
	for i := range p.tokens {
		t := &p.tokens[i].token
		t.Kind, t.ID = strings.Clone(t.Kind), strings.Clone(t.ID)
		t.Label, t.Panel = strings.Clone(t.Label), strings.Clone(t.Panel)
		bytes += len(t.Kind) + len(t.ID) + len(t.Label) + len(t.Panel)
		// Literal substrings still share the owned key; its full bytes are charged.
	}
	return bytes
}
