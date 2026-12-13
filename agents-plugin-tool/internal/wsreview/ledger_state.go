package wsreview

import (
	"context"
	"fmt"
	"os"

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
// read where possible, never one subprocess per entry pair.
//
// It returns an error only when tip cannot be resolved or Git inspection fails
// for a reason other than an unresolvable entry object or a negative ancestry
// answer. On error the returned state is still the legacy ParseFrontier view of
// the epoch, so fail-open callers (status, marker, advisories) may use it;
// stamp writers must refuse instead.
func ResolveLedgerState(ctx context.Context, runner wsgit.Runner, root, content, tip string) (LedgerState, error) {
	// Spine placeholder: legacy single-cursor view until the fold lands.
	entry, found := ParseFrontier(content)
	state := LedgerState{EffectiveFrontier: entry, Found: found}
	if found {
		state.ClaimedHead = entry.Head
	}
	return state, nil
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
