package mcp

import (
	"container/list"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"
)

const (
	manifestPatternMaxEntries      = 256
	manifestPatternMaxBytes        = 4 << 20
	manifestPatternMaxLength       = 16384
	manifestPatternMaxExpandedCost = 65536
	manifestPatternCostCap         = manifestPatternMaxExpandedCost + 1
)

type manifestPatternEntry struct {
	key    string
	re     *regexp.Regexp
	charge int64
}

type manifestPatternFlight struct {
	done chan struct{}
	re   *regexp.Regexp
	err  error
}

// manifestPatternCache owns a bounded LRU of immutable regexps. Callers may
// retain evicted regexps, but must never mutate them (including calling Longest).
// Construct independent instances with newManifestPatternCache; the zero value
// is not usable. Configure compiler before the first use, never concurrently.
type manifestPatternCache struct {
	mu           sync.Mutex
	maxEntries   int
	maxBytes     int64
	items        map[string]*list.Element
	order        *list.List // most recently used first
	total        int64
	pending      map[string]*manifestPatternFlight
	pendingBytes int64
	compiler     func(string) (*regexp.Regexp, error)
}

func newManifestPatternCache(maxEntries int, maxBytes int64) *manifestPatternCache {
	if maxEntries <= 0 {
		maxEntries = manifestPatternMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = manifestPatternMaxBytes
	}
	return &manifestPatternCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		items:      make(map[string]*list.Element),
		order:      list.New(),
		pending:    make(map[string]*manifestPatternFlight),
		compiler:   regexp.Compile,
	}
}

var manifestPatterns = newManifestPatternCache(0, 0)

// compile keys by the exact final anchored expression. Admission only controls
// retention: invalid or oversized expressions use the compiler directly, keeping
// its diagnostics and accepted language intact. Errors are never cached.
func (c *manifestPatternCache) compile(finalAnchoredPattern string) (*regexp.Regexp, error) {
	var charge int64
	for {
		c.mu.Lock()
		if el := c.items[finalAnchoredPattern]; el != nil {
			c.order.MoveToFront(el)
			re := el.Value.(*manifestPatternEntry).re
			c.mu.Unlock()
			return re, nil
		}
		if flight := c.pending[finalAnchoredPattern]; flight != nil {
			c.mu.Unlock()
			<-flight.done
			return flight.re, flight.err
		}
		if charge == 0 {
			c.mu.Unlock()
			var admitted bool
			charge, admitted = manifestPatternCharge(finalAnchoredPattern)
			if !admitted || charge > c.maxBytes {
				return c.compiler(finalAnchoredPattern)
			}
			// Recheck hits and flights after admission work outside the mutex.
			continue
		}
		// Bound pending keys and reserved charges independently of the LRU.
		// At capacity, wait for one current compile outside the mutex and retry;
		// do not create an unbounded second intern table or duplicate a flight.
		if len(c.pending) >= c.maxEntries || charge > c.maxBytes-c.pendingBytes {
			var done <-chan struct{}
			for _, flight := range c.pending {
				done = flight.done
				break
			}
			c.mu.Unlock()
			<-done
			continue
		}
		// Clone before both publication and compilation: the regexp also retains
		// its expression, which must not pin a caller's larger backing string.
		key := strings.Clone(finalAnchoredPattern)
		flight := &manifestPatternFlight{done: make(chan struct{})}
		c.pending[key] = flight
		c.pendingBytes += charge
		c.mu.Unlock()

		re, err := c.compiler(key)

		c.mu.Lock()
		delete(c.pending, key)
		c.pendingBytes -= charge
		if err == nil {
			// Make room using tracked counters and O(1) LRU removals. Subtraction
			// avoids overflow even with a caller-supplied very large byte limit.
			for len(c.items) >= c.maxEntries || charge > c.maxBytes-c.total {
				back := c.order.Back()
				entry := back.Value.(*manifestPatternEntry)
				delete(c.items, entry.key)
				c.order.Remove(back)
				c.total -= entry.charge
			}
			c.items[key] = c.order.PushFront(&manifestPatternEntry{key: key, re: re, charge: charge})
			c.total += charge
		}
		flight.re, flight.err = re, err
		close(flight.done)
		c.mu.Unlock()
		return re, err
	}
}

// manifestPatternCharge uses expanded instructions + rune slots as admission
// cost units (not bytes). The estimate includes counted-repeat copies and choice
// instructions, two instructions per capture, and alternation branches. All
// arithmetic saturates before expansion; no simplified/expanded AST is retained.
//
// Estimated retained bytes = 512 + 2*key bytes + 256*instructions + 16*rune slots
// + 32*(maximum capture number + 1).
// The fixed allowance covers Regexp/Prog, entry, list/map and flight overhead;
// key bytes also allow capture-name storage. Instruction bytes allow spare slice
// capacity and ordinary and one-pass programs. Capture slots are charged even
// inside zero-count repeats, which disappear from the compiled program. Rune
// bytes allow class storage, one-pass branch tables, and copied literal prefixes.
// This deliberately overcharges retained Go data, rather than treating abstract
// expanded cost as bytes; temporary parsing/compilation and caller-held evicted
// regexps are outside the LRU's ownership budget.
func manifestPatternCharge(pattern string) (int64, bool) {
	if len(pattern) > manifestPatternMaxLength {
		return 0, false
	}
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return 0, false
	}
	size := manifestPatternExpandedSize(parsed)
	size.instructions = manifestPatternAdd(size.instructions, 2) // fail and match
	if manifestPatternAdd(size.instructions, size.runes) > manifestPatternMaxExpandedCost {
		return 0, false
	}
	return 512 + 2*int64(len(pattern)) + 256*size.instructions + 16*size.runes + 32*int64(parsed.MaxCap()+1), true
}

type manifestPatternSize struct {
	instructions int64
	runes        int64
}

func manifestPatternExpandedSize(re *syntax.Regexp) manifestPatternSize {
	switch re.Op {
	case syntax.OpConcat, syntax.OpAlternate:
		size := manifestPatternSize{}
		for _, sub := range re.Sub {
			child := manifestPatternExpandedSize(sub)
			size.instructions = manifestPatternAdd(size.instructions, child.instructions)
			size.runes = manifestPatternAdd(size.runes, child.runes)
		}
		if re.Op == syntax.OpAlternate {
			size.instructions = manifestPatternAdd(size.instructions, int64(len(re.Sub)-1))
		}
		if size.instructions == 0 {
			size.instructions = 1
		}
		return size
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest:
		size := manifestPatternExpandedSize(re.Sub[0])
		overhead := int64(1)
		if re.Op == syntax.OpCapture || re.Op == syntax.OpStar {
			overhead = 2 // capture open/close; nullable star becomes (child+)?
		}
		size.instructions = manifestPatternAdd(size.instructions, overhead)
		return size
	case syntax.OpRepeat:
		size := manifestPatternExpandedSize(re.Sub[0])
		copies, choices := int64(re.Max), int64(re.Max-re.Min)
		if re.Max < 0 {
			copies, choices = int64(re.Min)+1, 2
		}
		if copies == 0 {
			return manifestPatternSize{instructions: 1}
		}
		return manifestPatternSize{
			instructions: manifestPatternAdd(manifestPatternMultiply(size.instructions, copies), choices),
			runes:        manifestPatternMultiply(size.runes, copies),
		}
	case syntax.OpLiteral:
		n := int64(len(re.Rune))
		if n == 0 {
			return manifestPatternSize{instructions: 1}
		}
		return manifestPatternSize{instructions: n, runes: n}
	case syntax.OpCharClass:
		return manifestPatternSize{instructions: 1, runes: int64(len(re.Rune))}
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return manifestPatternSize{instructions: 1, runes: 4}
	default:
		return manifestPatternSize{instructions: 1}
	}
}

func manifestPatternAdd(a, b int64) int64 {
	if a+b >= manifestPatternCostCap {
		return manifestPatternCostCap
	}
	return a + b
}

func manifestPatternMultiply(a, b int64) int64 {
	if b != 0 && a > manifestPatternCostCap/b {
		return manifestPatternCostCap
	}
	return a * b
}
