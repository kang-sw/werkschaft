package wsreview

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// LedgerState is the 2-cursor view of the review ledger evaluated at one tip
// commit: a release-safety frontier (EffectiveFrontier) that only contiguous
// clearing verdicts advance, and a trigger/partition cursor (ClaimedHead) that
// immediate-sweep claims advance as soon as a sweep starts.
//
// Fold contract (ResolveLedgerState). "x <= y" means x is an ancestor of, or
// equal to, y; every SHA is compared after local resolution.
//
//  1. Epoch: only entries from the latest bootstrap line (inclusive) onward
//     count; earlier lines are ignored (debt-reset semantics).
//  2. Legacy prefix: epoch entries before the first claimed entry or the first
//     entry whose Ref is a fix witness (ParseFixWitness) are folded exactly as
//     ParseFrontier does today, with no Git inspection: the last pass, concern,
//     or bootstrap line of the prefix seeds F, EffectiveFrontier, Found=true.
//     A claim-free epoch therefore resolves byte-identically to ParseFrontier
//     and spends zero Git subprocesses.
//  3. Eligibility at tip (suffix entries only): pass/concern e is eligible iff
//     e.Head <= tip and, when e.Ref is "fix:<M>", M <= tip. claimed c is
//     eligible iff c.Head <= tip. Unresolvable entry objects are ineligible.
//  4. Seeding without a prefix seed (decision (2885)): F = O, the Base of the
//     first eligible suffix claimed/pass/concern entry in file order, with
//     Found=false. With no eligible suffix entry either, a ledger that still
//     has a clearing/bootstrap line in the epoch falls back to that line's
//     ParseFrontier view (Found=true) so rewritten history keeps surfacing as
//     diverged rather than missing; otherwise Found=false and F="".
//  5. Frontier fold (fixed point, file order per pass, eligible suffix
//     pass/concern only): e advances when e.Base <= F, F <= e.Head, and
//     (e.Head != F or !Found); then F = e.Head, EffectiveFrontier = e,
//     Found = true.
//  6. PendingFixHeads: every fix witness M of an eligible suffix clearing entry
//     with e.Head <= F (Found only) where !(M <= F); sorted, unique, as written
//     (40-char lowercase). Found && len(PendingFixHeads)==0 is the only state
//     in which EffectiveFrontier.Head is a standalone releasable cut.
//  7. ClaimedHead fold: C = F, then fixed point over eligible suffix claimed
//     and clearing entries: x advances C when C == "" or (x.Base <= C,
//     C <= x.Head, x.Head != C). ClaimedHead = C (equal to the frontier head
//     when nothing extends past it).
//  8. OpenClaims: eligible suffix claimed entries in ledger order (exact
//     duplicates once) that are not closed. A claim c is closed when Found and
//     c.Head <= F; or an eligible clearing entry e covers it (e.Base <= c.Base
//     and c.Head <= e.Head); or a later block entry names the same slice
//     (same resolved Base and Head). A blocked slice stays under ClaimedHead
//     but out of OpenClaims, and keeps EffectiveFrontier pinned behind it.
type LedgerState struct {
	// EffectiveFrontier is the folded contiguous clearing frontier entry.
	EffectiveFrontier Entry
	// Found reports whether EffectiveFrontier is established.
	Found bool
	// ClaimedHead is the watermark trigger cursor: the high-water mark of
	// EffectiveFrontier and contiguous eligible claims.
	ClaimedHead string
	// OpenClaims are active (not cleared, covered, or blocked) claimed slices.
	OpenClaims []Entry
	// PendingFixHeads are fix:<M> witnesses not yet contained in the frontier.
	PendingFixHeads []string
}

// ResolveLedgerState folds ledger content at tip per the LedgerState contract,
// using local objects only (no fetch, no prompts, no optional locks). Ancestry
// queries are deduplicated per call and answered from one bounded commit graph
// read where possible, never one subprocess per entry pair. Once a call has
// verified a settled prefix of the epoch (settledCut, memoized per root), later
// calls fold only the entries after it, with the graph read bounded below by
// its head, so closed history does not grow the per-call cost. The memo is
// result-neutral: the fold contract below is unchanged.
//
// It returns an error only when tip cannot be resolved or Git inspection fails
// for a reason other than an unresolvable entry object or a negative ancestry
// answer. On error the returned state is the conservative ParseFrontier view
// of the in-order prefix before the first claimed or fix-witness entry (never
// advancing past an unverified claim or out-of-order clearing slice), so
// fail-open callers (status, advisories) may use it; stamp writers and
// fail-closed marker callers must still refuse.
func ResolveLedgerState(ctx context.Context, runner wsgit.Runner, root, content, tip string) (LedgerState, error) {
	fold, err := resolveLedgerFold(ctx, runner, root, content, tip)
	return fold.state, err
}

// ledgerFoldItem is one suffix entry with its locally resolved objects ("" when
// unresolvable).
type ledgerFoldItem struct {
	entry      Entry
	base, head string
	fix        string // resolved fix witness M, clearing entries only
	fixRaw     string
	eligible   bool
}

func (it ledgerFoldItem) clearing() bool {
	return it.entry.Verdict == VerdictPass || it.entry.Verdict == VerdictConcern
}

// ledgerFold carries the resolved state plus what CheckStampOrder reuses: the
// oracle (nil for a claim-free epoch, which spends no Git), the eligible suffix
// clearing entries, and the resolved cursors.
type ledgerFold struct {
	state    LedgerState
	oracle   *ancestryOracle
	clearing []ledgerFoldItem
	// frontier/claimed are resolved OIDs; "" when unset or unresolvable.
	frontier string
	claimed  string
}

// legacyLedgerState is the ParseFrontier view of an epoch: its last clearing
// or bootstrap line.
func legacyLedgerState(epoch []Entry) LedgerState {
	for i := len(epoch) - 1; i >= 0; i-- {
		switch epoch[i].Verdict {
		case VerdictPass, VerdictConcern, VerdictBootstrap:
			return LedgerState{EffectiveFrontier: epoch[i], Found: true, ClaimedHead: epoch[i].Head}
		}
	}
	return LedgerState{}
}

// ledgerEpoch returns the entries from the latest bootstrap line onward.
func ledgerEpoch(entries []Entry) []Entry {
	start := 0
	for i, e := range entries {
		if e.Verdict == VerdictBootstrap {
			start = i
		}
	}
	return entries[start:]
}

// ledgerSuffixStart is the index of the first claimed entry or clearing entry
// carrying a fix witness; len(epoch) when the epoch is claim-free.
func ledgerSuffixStart(epoch []Entry) int {
	for i, e := range epoch {
		if e.Verdict == VerdictClaimed {
			return i
		}
		if e.Verdict == VerdictPass || e.Verdict == VerdictConcern {
			if _, ok := ParseFixWitness(e.Ref); ok {
				return i
			}
		}
	}
	return len(epoch)
}

func resolveLedgerFold(ctx context.Context, runner wsgit.Runner, root, content, tip string) (ledgerFold, error) {
	epoch := ledgerEpoch(ParseEntries(content))
	split := ledgerSuffixStart(epoch)
	if split == len(epoch) {
		// Legacy prefix covers the whole epoch: ParseFrontier view, no Git.
		return ledgerFold{state: legacyLedgerState(epoch)}, nil
	}
	seed := legacyLedgerState(epoch[:split])

	// A verified settled prefix (see settledCut) replaces the closed history
	// before it, so the graph lower bound tracks the latest settled head rather
	// than the epoch's first claim. The result is identical to the full fold.
	if cut, ok := settledCuts.lookup(root, epoch); ok {
		if fold, ok := resolveFromSettledCut(ctx, runner, root, epoch, tip, cut); ok {
			return fold, nil
		}
	}

	lowerRaw := epoch[split].Base
	if seed.Found {
		lowerRaw = seed.EffectiveFrontier.Head
	}
	o, err := newAncestryOracle(ctx, runner, root, tip, lowerRaw)
	if err != nil {
		return ledgerFold{state: seed}, err
	}
	items := resolveFoldItems(o, epoch[split:])
	if o.err != nil {
		return ledgerFold{state: seed}, o.err
	}
	start := foldStart{front: seed.EffectiveFrontier, found: seed.Found}
	if seed.Found {
		start.f = o.resolve(seed.EffectiveFrontier.Head)
	}
	fold := foldLedgerItems(o, epoch, items, start)
	if o.err != nil {
		return ledgerFold{state: seed}, o.err
	}
	rememberSettledCut(root, epoch, split, items, o, start, 0)
	return fold, nil
}

// foldStart is the state a fold's items fold onto: a Found frontier entry with
// its resolved head, or (found false) the (2885) implicit origin.
type foldStart struct {
	front Entry
	f     string // resolved front.Head
	found bool
}

// resolveFoldItems resolves suffix entries and their eligibility at o.tip.
// Inspection failures are left in o.err.
func resolveFoldItems(o *ancestryOracle, suffix []Entry) []ledgerFoldItem {
	items := make([]ledgerFoldItem, len(suffix))
	for i, e := range suffix {
		it := ledgerFoldItem{entry: e}
		switch e.Verdict {
		case VerdictClaimed, VerdictPass, VerdictConcern:
			it.base, it.head = o.resolve(e.Base), o.resolve(e.Head)
			it.eligible = it.base != "" && it.head != "" && o.isAncestor(it.head, o.tip)
			if it.clearing() {
				if m, ok := ParseFixWitness(e.Ref); ok {
					it.fixRaw, it.fix = m, o.resolve(m)
					it.eligible = it.eligible && it.fix != "" && o.isAncestor(it.fix, o.tip)
				}
			}
		}
		items[i] = it
	}
	return items
}

// foldLedgerItems runs contract steps 4-8 over items onto start. epoch backs
// the rewritten-history fallback. Callers check o.err afterwards.
func foldLedgerItems(o *ancestryOracle, epoch []Entry, items []ledgerFoldItem, start foldStart) ledgerFold {
	fold := ledgerFold{oracle: o}

	// Seeding: the start frontier, else the (2885) implicit origin.
	var (
		f       string // resolved frontier cursor
		fRaw    string
		found   bool
		front   Entry
		haveCur bool
	)
	if start.found {
		front, found, haveCur = start.front, true, true
		fRaw, f = front.Head, start.f
	} else {
		for _, it := range items {
			if it.eligible {
				fRaw, f, haveCur = it.entry.Base, it.base, true
				break
			}
		}
		if !haveCur {
			// Rewritten-history fallback: keep the last clearing line visible
			// (diverged, not missing) when nothing in the suffix is eligible.
			legacy := legacyLedgerState(epoch)
			fold.state = legacy
			if legacy.Found {
				fold.frontier = o.resolve(legacy.EffectiveFrontier.Head)
				fold.claimed = fold.frontier
			}
			return fold
		}
	}

	// Frontier fold: fixed point in file order; advanced entries are consumed.
	consumed := make([]bool, len(items))
	for changed := true; changed; {
		changed = false
		for i, it := range items {
			if consumed[i] || !it.eligible || !it.clearing() {
				continue
			}
			if o.isAncestor(it.base, f) && o.isAncestor(f, it.head) && (it.head != f || !found) {
				f, fRaw, front, found = it.head, it.entry.Head, it.entry, true
				consumed[i], changed = true, true
			}
		}
	}

	for _, it := range items {
		if it.eligible && it.clearing() {
			fold.clearing = append(fold.clearing, it)
		}
	}

	// PendingFixHeads.
	var pending []string
	if found {
		for _, it := range fold.clearing {
			if it.fix != "" && o.isAncestor(it.head, f) && !o.isAncestor(it.fix, f) {
				pending = append(pending, it.fixRaw)
			}
		}
		slices.Sort(pending)
		pending = slices.Compact(pending)
	}

	// ClaimedHead fold over eligible claims and clearing entries.
	c, cRaw := f, fRaw
	used := make([]bool, len(items))
	for changed := true; changed; {
		changed = false
		for i, it := range items {
			if used[i] || !it.eligible {
				continue
			}
			// c is "" only when the seed head is unresolvable.
			if c == "" || (o.isAncestor(it.base, c) && o.isAncestor(c, it.head) && it.head != c) {
				c, cRaw = it.head, it.entry.Head
				used[i], changed = true, true
			}
		}
	}

	// OpenClaims.
	var open []Entry
	seen := map[Entry]bool{}
	for i, it := range items {
		if it.entry.Verdict != VerdictClaimed || !it.eligible || seen[it.entry] {
			continue
		}
		seen[it.entry] = true
		if !fold.claimClosed(items, i, f, found) {
			open = append(open, it.entry)
		}
	}

	if !found {
		front = Entry{}
	}
	fold.state = LedgerState{
		EffectiveFrontier: front,
		Found:             found,
		ClaimedHead:       cRaw,
		OpenClaims:        open,
		PendingFixHeads:   pending,
	}
	if found {
		fold.frontier = f
	}
	fold.claimed = c
	return fold
}

// claimClosed reports whether the claim at items[i] is cleared by the
// frontier, covered by an eligible clearing entry, or blocked by a later block
// line naming the same slice.
func (fold *ledgerFold) claimClosed(items []ledgerFoldItem, i int, f string, found bool) bool {
	o, c := fold.oracle, items[i]
	if found && o.isAncestor(c.head, f) {
		return true
	}
	for _, e := range fold.clearing {
		if o.isAncestor(e.base, c.base) && o.isAncestor(c.head, e.head) {
			return true
		}
	}
	for _, b := range items[i+1:] {
		if b.entry.Verdict != VerdictBlock {
			continue
		}
		if b.entry.Base == c.entry.Base && b.entry.Head == c.entry.Head {
			return true
		}
		if bb, bh := o.resolve(b.entry.Base), o.resolve(b.entry.Head); bb != "" && bb == c.base && bh == c.head {
			return true
		}
	}
	return false
}

// ReadLedgerState reads the working-tree ledger at LedgerPath(root) and
// resolves it at tip. A missing ledger file is the zero state with no error.
func ReadLedgerState(ctx context.Context, runner wsgit.Runner, root, tip string) (LedgerState, error) {
	raw, err := os.ReadFile(LedgerPath(root))
	if os.IsNotExist(err) {
		return LedgerState{}, nil
	}
	if err != nil {
		return LedgerState{}, fmt.Errorf("read review ledger %s: %w", LedgerPath(root), err)
	}
	return ResolveLedgerState(ctx, runner, root, string(raw), tip)
}
