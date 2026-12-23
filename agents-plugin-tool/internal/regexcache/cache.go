// Package regexcache provides a bounded, process-wide cache of compiled
// regular expressions.
//
// Callers key the cache by their final, post-transform pattern string (for
// example after regexp.QuoteMeta or a "(?i)" prefix), so differently
// transformed patterns never collide. A *regexp.Regexp returned by Compile
// is shared between callers: *regexp.Regexp values are safe for concurrent
// use, but callers must never mutate one (in particular, never call
// Longest), because sharing is the point of the cache.
//
// Compile errors are never cached, so the exact error from regexp.Compile
// is preserved on every failing call. Patterns that exceed the per-entry
// admission limits are compiled without admission on every call, preserving
// regexp.Compile semantics for them as well.
package regexcache

import (
	"container/list"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"
)

// Default limits for the process-wide cache behind Compile. The byte limit
// bounds the sum of per-entry charges, where an entry's charge is its
// pattern length plus a conservative estimate of its expanded program cost
// (see expandedCost).
const (
	DefaultMaxEntries = 256
	DefaultMaxBytes   = 128 << 10
)

// Per-entry admission limits. A pattern longer than maxPatternBytes, or
// whose expanded cost exceeds maxExpandedCost, is compiled on every call
// without being admitted to the cache.
const (
	maxPatternBytes = 2048
	maxExpandedCost = 2048
	costCap         = maxExpandedCost + 1
)

type entry struct {
	key    string
	re     *regexp.Regexp
	charge int64
}

// Cache is a bounded LRU cache of compiled regular expressions. The zero
// value is not usable; construct one with New.
type Cache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	items      map[string]*list.Element
	order      *list.List // front is most recently used
	total      int64
}

// New returns a Cache holding at most maxEntries entries and maxBytes of
// total per-entry charge. A non-positive limit selects the corresponding
// default (DefaultMaxEntries or DefaultMaxBytes).
func New(maxEntries int, maxBytes int64) *Cache {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	return &Cache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		items:      make(map[string]*list.Element),
		order:      list.New(),
	}
}

// Compile returns the cached compiled form of pattern, compiling and
// caching it on a miss when the pattern is admissible. Errors from
// regexp.Compile are returned unchanged and are never cached.
func (c *Cache) Compile(pattern string) (*regexp.Regexp, error) {
	if re, ok := c.lookup(pattern); ok {
		return re, nil
	}
	if len(pattern) > maxPatternBytes {
		return regexp.Compile(pattern)
	}
	cost, admitted := admissionCost(pattern)
	if !admitted {
		return regexp.Compile(pattern)
	}
	charge := int64(len(pattern)) + cost
	if charge > c.maxBytes {
		return regexp.Compile(pattern)
	}
	// Clone before compiling an admitted entry so neither the map key nor
	// the compiled expression retains a large backing array the caller
	// sliced the pattern from.
	cloned := strings.Clone(pattern)
	re, err := regexp.Compile(cloned)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[cloned]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*entry).re, nil
	}
	el := c.order.PushFront(&entry{key: cloned, re: re, charge: charge})
	c.items[cloned] = el
	c.total += charge
	c.evictLocked()
	return re, nil
}

func (c *Cache) lookup(pattern string) (*regexp.Regexp, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[pattern]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*entry).re, true
}

// evictLocked removes least-recently-used entries until the entry and byte
// limits hold again. Each removal is O(1); the loop only runs for entries
// this insert actually overflowed by.
func (c *Cache) evictLocked() {
	for len(c.items) > c.maxEntries || c.total > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			return
		}
		ent := back.Value.(*entry)
		c.order.Remove(back)
		delete(c.items, ent.key)
		c.total -= ent.charge
	}
}

// admissionCost estimates the expanded program cost of pattern and reports
// whether it is within the per-entry limit. A pattern that does not parse
// is not admitted; the caller falls through to regexp.Compile so the exact
// compile error is preserved.
func admissionCost(pattern string) (int64, bool) {
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return 0, false
	}
	cost := expandedCost(parsed)
	if cost > maxExpandedCost {
		return 0, false
	}
	return cost, true
}

// expandedCost conservatively estimates how many program instructions a
// pattern expands to. Counted repeats multiply their child's cost (nested
// repeats therefore multiply transitively), character classes charge per
// rune range so wide Unicode classes count for more than their short
// spelling, and fold-case literals charge per folded rune. The result
// saturates at costCap so adversarial counts cannot overflow it.
func expandedCost(re *syntax.Regexp) int64 {
	switch re.Op {
	case syntax.OpConcat, syntax.OpAlternate:
		var total int64
		for _, sub := range re.Sub {
			total = addCost(total, expandedCost(sub))
		}
		return total
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest:
		if len(re.Sub) == 0 {
			return 1
		}
		return addCost(1, expandedCost(re.Sub[0]))
	case syntax.OpRepeat:
		if len(re.Sub) == 0 {
			return 1
		}
		factor := int64(re.Max)
		if re.Max < 0 {
			// Unbounded above: Min copies plus one looping copy.
			factor = int64(re.Min) + 1
		}
		if factor <= 0 {
			factor = 1
		}
		return mulCost(factor, expandedCost(re.Sub[0]))
	case syntax.OpLiteral:
		per := int64(1)
		if re.Flags&syntax.FoldCase != 0 {
			per = 4
		}
		n := int64(len(re.Rune)) * per
		if n < 1 {
			n = 1
		}
		return saturateCost(n)
	case syntax.OpCharClass:
		ranges := int64(len(re.Rune) / 2)
		return saturateCost(1 + 4*ranges)
	default:
		return 1
	}
}

func saturateCost(n int64) int64 {
	if n > costCap {
		return costCap
	}
	return n
}

func addCost(a, b int64) int64 {
	if a >= costCap || b >= costCap || a+b >= costCap {
		return costCap
	}
	return a + b
}

func mulCost(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return saturateCost(a * b)
	}
	if a > costCap/b {
		return costCap
	}
	return saturateCost(a * b)
}

// defaultCache is the process-wide cache behind the package-level Compile.
var defaultCache = New(DefaultMaxEntries, DefaultMaxBytes)

// Compile compiles pattern through the process-wide bounded cache. See the
// package documentation for the sharing and admission rules.
func Compile(pattern string) (*regexp.Regexp, error) {
	return defaultCache.Compile(pattern)
}
