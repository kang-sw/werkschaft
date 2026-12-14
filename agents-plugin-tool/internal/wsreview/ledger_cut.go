package wsreview

import (
	"container/list"
	"context"
	"crypto/sha256"
	"io"
	"sync"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Settled-cut memo bounds. A root keeps a few distinct epochs (the working-tree
// ledger and committed ledger blobs read at older tips); each resolve probes a
// few candidate prefixes, latest first.
const (
	settledCutRoots    = 64
	settledCutsPerRoot = 4
	settledCutTries    = 4
)

// settledCut is a verified fold checkpoint for the epoch prefix epoch[:n]
// (identified by digest). Folding that prefix alone, at any tip containing
// head, yields Found with EffectiveFrontier front at head, ClaimedHead head,
// no open claims and no pending fix heads, and every claimed/clearing object
// of the prefix (base, head, fix witness) is an ancestor of head. Ancestry
// between commit objects never changes, so the facts stay true for every later
// call whose epoch starts with the same entries.
//
// Resolving the whole epoch from a cut is identical to the full fold whenever
// (a) head <= tip and (b) every eligible clearing entry after the cut has
// head <= its base:
//   - (a) makes every prefix entry eligible, as when the cut was verified.
//   - (b) keeps every later clearing entry inert while the frontier is below
//     head, so the full fold first reproduces the prefix fold exactly,
//     reaching head with entry front. A later entry needs base <= F, hence
//     head <= F, and before then F is a prefix head (<= head).
//   - From then on prefix entries are inert. They cannot advance the frontier
//     or the claimed cursor, since their heads are <= head <= F. A claim they
//     would close is already closed by the frontier. Their fix witnesses are
//     <= F, so none is pending. A clearing entry they would supersede is
//     already superseded by F.
//   - The remaining passes visit the later entries in the same file order as
//     a fold seeded at the cut.
//
// When either check fails, the caller runs the full fold, so its results,
// fallbacks, and errors keep their exact shape. resolve-canary-version.py
// therefore needs no mirror: the memo is an optimization only.
type settledCut struct {
	n      int
	digest [sha256.Size]byte
	head   string // resolved OID
	front  Entry
}

// settledCutCache is a process-wide LRU of settled cuts per root. It holds
// at most settledCutRoots x settledCutsPerRoot small records and is safe for
// concurrent use.
type settledCutCache struct {
	mu    sync.Mutex
	lru   *list.List // *settledCutRoot, most recently used first
	roots map[string]*list.Element
}

type settledCutRoot struct {
	root string
	cuts []settledCut // most recently stored first
}

var settledCuts = &settledCutCache{lru: list.New(), roots: map[string]*list.Element{}}

func epochDigest(entries []Entry) [sha256.Size]byte {
	h := sha256.New()
	for _, e := range entries {
		_, _ = io.WriteString(h, formatEntry(e))
	}
	var d [sha256.Size]byte
	h.Sum(d[:0])
	return d
}

// lookup returns the longest cached cut that is a prefix of epoch.
func (c *settledCutCache) lookup(root string, epoch []Entry) (settledCut, bool) {
	c.mu.Lock()
	var cuts []settledCut
	if el, ok := c.roots[root]; ok {
		c.lru.MoveToFront(el)
		cuts = append(cuts, el.Value.(*settledCutRoot).cuts...)
	}
	c.mu.Unlock()

	var best settledCut
	found := false
	for _, cut := range cuts {
		if cut.n > len(epoch) || (found && cut.n <= best.n) {
			continue
		}
		if epochDigest(epoch[:cut.n]) == cut.digest {
			best, found = cut, true
		}
	}
	return best, found
}

// store records cut for epoch, dropping cached cuts that it extends.
func (c *settledCutCache) store(root string, epoch []Entry, cut settledCut) {
	c.mu.Lock()
	var cuts []settledCut
	if el, ok := c.roots[root]; ok {
		c.lru.MoveToFront(el)
		cuts = el.Value.(*settledCutRoot).cuts
	}
	c.mu.Unlock()

	kept := []settledCut{cut}
	for _, old := range cuts {
		if old.n == cut.n && old.digest == cut.digest {
			continue
		}
		if old.n < cut.n && epochDigest(epoch[:old.n]) == old.digest {
			continue // superseded by the longer cut of the same epoch
		}
		if len(kept) < settledCutsPerRoot {
			kept = append(kept, old)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.roots[root]; ok {
		el.Value.(*settledCutRoot).cuts = kept
		c.lru.MoveToFront(el)
		return
	}
	c.roots[root] = c.lru.PushFront(&settledCutRoot{root: root, cuts: kept})
	for c.lru.Len() > settledCutRoots {
		oldest := c.lru.Back()
		c.lru.Remove(oldest)
		delete(c.roots, oldest.Value.(*settledCutRoot).root)
	}
}

// forget drops every cut cached for root.
func (c *settledCutCache) forget(root string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.roots[root]; ok {
		c.lru.Remove(el)
		delete(c.roots, root)
	}
}

// resolveFromSettledCut folds epoch[cut.n:] onto cut at tip. ok is false when
// the cut does not apply at this tip (see settledCut) or Git inspection failed;
// the caller then runs the full fold.
func resolveFromSettledCut(ctx context.Context, runner wsgit.Runner, root string, epoch []Entry, tip string, cut settledCut) (ledgerFold, bool) {
	o, err := newAncestryOracle(ctx, runner, root, tip, cut.head)
	if err != nil {
		return ledgerFold{}, false
	}
	head := o.resolve(cut.head)
	if head == "" || !o.isAncestor(head, o.tip) || o.err != nil {
		return ledgerFold{}, false
	}
	items := resolveFoldItems(o, epoch[cut.n:])
	if o.err != nil {
		return ledgerFold{}, false
	}
	for _, it := range items {
		if it.eligible && it.clearing() && !o.isAncestor(head, it.base) {
			return ledgerFold{}, false
		}
	}
	start := foldStart{front: cut.front, f: head, found: true}
	fold := foldLedgerItems(o, epoch, items, start)
	if o.err != nil {
		return ledgerFold{}, false
	}
	rememberSettledCut(root, epoch, cut.n, items, o, start, cut.n)
	return fold, true
}

// rememberSettledCut probes up to settledCutTries prefixes ending at a clearing
// entry, latest first, and caches the longest settled one past have. items are
// epoch[at:] resolved by o, and start is what they fold onto. It reads only
// through o and leaves o.err as it found it.
func rememberSettledCut(root string, epoch []Entry, at int, items []ledgerFoldItem, o *ancestryOracle, start foldStart, have int) {
	saved := o.err
	defer func() { o.err = saved }()
	tries := 0
	for i := len(items) - 1; i >= 0 && tries < settledCutTries; i-- {
		if !items[i].clearing() {
			continue
		}
		n := at + i + 1
		if n <= have {
			return
		}
		tries++
		if cut, ok := settledCutOf(o, epoch, items[:i+1], start); ok {
			cut.n, cut.digest = n, epochDigest(epoch[:n])
			settledCuts.store(root, epoch, cut)
			return
		}
	}
}

// settledCutOf verifies that folding items onto start settles (see settledCut).
func settledCutOf(o *ancestryOracle, epoch []Entry, items []ledgerFoldItem, start foldStart) (settledCut, bool) {
	o.err = nil
	fold := foldLedgerItems(o, epoch, items, start)
	st, head := fold.state, fold.frontier
	if o.err != nil || !st.Found || head == "" || fold.claimed != head || len(st.OpenClaims) != 0 || len(st.PendingFixHeads) != 0 {
		return settledCut{}, false
	}
	for _, it := range items {
		switch it.entry.Verdict {
		case VerdictClaimed, VerdictPass, VerdictConcern:
		default:
			continue
		}
		if !it.eligible || !o.isAncestor(it.base, head) || !o.isAncestor(it.head, head) {
			return settledCut{}, false
		}
		if it.fixRaw != "" && !o.isAncestor(it.fix, head) {
			return settledCut{}, false
		}
	}
	if o.err != nil {
		return settledCut{}, false
	}
	return settledCut{head: head, front: st.EffectiveFrontier}, true
}
