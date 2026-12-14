package wsreview

import (
	"context"
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// CheckStampOrder checks duplicates before ancestry using the working-tree ledger,
// which may contain an uncommitted prefix stamp. Call ValidateEntry first.
// It never writes or locks; writers must use StampChecked to keep the check and
// append atomic. BootstrapWith deliberately bypasses this stamp-only guard.
//
// Order rules run against the 2-cursor state folded at tip = HEAD (see
// LedgerState): F is the effective frontier head, C the claimed head.
//   - exact duplicate within the active epoch: idempotent, nothing to check.
//   - block, routed: shape-only.
//   - bootstrap: head <= tip; must not regress F.
//   - claimed: base != head, base <= head, head <= tip; against C (when set)
//     superseded if head <= C, diverged unless C <= head, gap unless base <= C.
//   - pass, concern: head <= tip; a fix:<M> witness needs M <= tip and
//     head <= M; superseded if head <= F or an eligible clearing entry already
//     covers base..head; diverged unless F <= head; gap unless base <= F or
//     base <= C (a slice may start inside the claimed range).
func CheckStampOrder(ctx context.Context, runner wsgit.Runner, root string, e Entry) (duplicate bool, err error) {
	refuse := func(shape string, detail any) (bool, error) {
		hint := ""
		switch shape {
		case "superseded":
			hint = "The frontier already covers this head; drop this stamp. A claimed stamp is superseded when review.marker's claimed_head already covers its head; a clearing stamp when the frontier or an existing clearing entry covers its range."
		case "off-track":
			hint = "Stamp from the review-track checkout whose HEAD contains this head."
		case "gap":
			hint = "Re-run the sweep from the current frontier (review.marker shows it). A claimed stamp must start at or below review.marker's claimed_head; a clearing stamp at or below the frontier head or inside the claimed range."
		case "diverged":
			hint = "Re-run the sweep from the current frontier (review.marker shows it)."
		case "frontier-regressing bootstrap":
			hint = "Bootstrap at or after the frontier head."
		case "fix-witness-order":
			hint = "A fix:<M> witness names the repair merge M on the review track that contains the slice head; stamp it only after M merges at or after head."
		case "invalid-range":
			hint = "A claimed range needs base strictly before head on the review track; claim from review.marker's claimed_head to the track tip."
		case "unresolvable object":
			hint = "Make the object and ledger locally readable, then retry, or re-run the sweep from the current frontier (review.marker shows it)."
		}
		return false, fmt.Errorf("review.stamp refused: %s (%v); nothing written. %s Otherwise, only on the user's approval, record a debt-reset bootstrap: review.stamp(base: <frontier head>, head: <track tip>, verdict: \"bootstrap\", ref: \"debt-reset\").", shape, detail, hint)
	}
	raw, err := os.ReadFile(LedgerPath(root))
	if err != nil && !os.IsNotExist(err) {
		return refuse("unresolvable object", fmt.Errorf("read working-tree ledger: %w", err))
	}
	content := string(raw)
	for _, existing := range ledgerEpoch(ParseEntries(content)) {
		if existing == e {
			return true, nil
		}
	}
	if e.Verdict == VerdictBlock || e.Verdict == VerdictRouted {
		return false, nil
	}

	// Resolve all supplied objects even without a frontier. No network fetching
	// may turn an uninspectable stamp into an acceptance.
	fold, err := resolveLedgerFold(ctx, runner, root, content, "HEAD")
	if err != nil {
		return refuse("unresolvable object", err)
	}
	state, o := fold.state, fold.oracle
	if o == nil {
		// Claim-free ledger: the fold spent no Git; inspect the candidate now
		// with the frontier head as the graph's lower bound.
		lower := e.Base
		if state.Found {
			lower = state.EffectiveFrontier.Head
		}
		if o, err = newAncestryOracle(ctx, runner, root, "HEAD", lower); err != nil {
			return refuse("unresolvable object", err)
		}
		if state.Found {
			fold.frontier = o.resolve(state.EffectiveFrontier.Head)
			fold.claimed = fold.frontier
		}
	}
	o.ensureGraph()
	if o.graphErr != nil {
		return refuse("unresolvable object", o.graphErr)
	}
	resolve := func(raw string) (string, error) {
		if full := o.resolve(raw); full != "" {
			return full, nil
		}
		return "", fmt.Errorf("%s is not a locally readable commit", raw)
	}
	base, err := resolve(e.Base)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	head, err := resolve(e.Head)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	tip := o.tip
	// Every query reports inspection failures through o.err; a failed query
	// must refuse rather than read as a negative ancestry answer.
	var inspectErr error
	anc := func(x, y string) bool {
		v := o.isAncestor(x, y)
		if o.err != nil && inspectErr == nil {
			inspectErr = o.err
		}
		return v
	}
	cursor := func(found bool, written, resolved string) (string, error) {
		if !found || written == "" {
			return "", nil
		}
		if resolved == "" {
			return "", fmt.Errorf("ledger cursor %s is not a locally readable commit", written)
		}
		return resolved, nil
	}

	switch e.Verdict {
	case VerdictBootstrap:
		onTrack := anc(head, tip)
		if inspectErr != nil {
			return refuse("unresolvable object", inspectErr)
		}
		if !onTrack {
			return refuse("off-track", e.Head)
		}
		floor, err := cursor(state.Found, state.EffectiveFrontier.Head, fold.frontier)
		if err != nil {
			return refuse("unresolvable object", err)
		}
		if floor == "" {
			return false, nil
		}
		behind := anc(head, floor)
		if inspectErr != nil {
			return refuse("unresolvable object", inspectErr)
		}
		if behind && head != floor {
			return refuse("frontier-regressing bootstrap", e.Head)
		}
		return false, nil

	case VerdictClaimed:
		if base == head {
			return refuse("invalid-range", e.Base+".."+e.Head)
		}
		ordered := anc(base, head)
		onTrack := anc(head, tip)
		if inspectErr != nil {
			return refuse("unresolvable object", inspectErr)
		}
		if !ordered {
			return refuse("invalid-range", e.Base+".."+e.Head)
		}
		if !onTrack {
			return refuse("off-track", e.Head)
		}
		claimed, err := cursor(state.ClaimedHead != "", state.ClaimedHead, fold.claimed)
		if err != nil {
			return refuse("unresolvable object", err)
		}
		if claimed == "" {
			return false, nil
		}
		superseded := anc(head, claimed)
		extends := !superseded && anc(claimed, head)
		continuous := extends && anc(base, claimed)
		if inspectErr != nil {
			return refuse("unresolvable object", inspectErr)
		}
		switch {
		case superseded:
			return refuse("superseded", e.Head)
		case !extends:
			return refuse("diverged", e.Head)
		case !continuous:
			return refuse("gap", e.Base)
		}
		return false, nil
	}

	// pass, concern
	onTrack := anc(head, tip)
	if inspectErr != nil {
		return refuse("unresolvable object", inspectErr)
	}
	if !onTrack {
		return refuse("off-track", e.Head)
	}
	if m, ok := ParseFixWitness(e.Ref); ok {
		fix, err := resolve(m)
		if err != nil {
			return refuse("unresolvable object", err)
		}
		fixOnTrack := anc(fix, tip)
		ordered := fixOnTrack && anc(head, fix)
		if inspectErr != nil {
			return refuse("unresolvable object", inspectErr)
		}
		if !fixOnTrack {
			return refuse("off-track", e.Ref)
		}
		if !ordered {
			return refuse("fix-witness-order", e.Ref)
		}
	}
	floor, err := cursor(state.Found, state.EffectiveFrontier.Head, fold.frontier)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	claimed := ""
	if state.ClaimedHead != "" {
		claimed = fold.claimed
	}
	superseded := floor != "" && anc(head, floor)
	for _, c := range fold.clearing {
		if superseded {
			break
		}
		superseded = anc(c.base, base) && anc(head, c.head)
	}
	if inspectErr != nil {
		return refuse("unresolvable object", inspectErr)
	}
	if superseded {
		return refuse("superseded", e.Head)
	}
	if floor == "" {
		return false, nil
	}
	extends := anc(floor, head)
	if inspectErr != nil {
		return refuse("unresolvable object", inspectErr)
	}
	if !extends {
		return refuse("diverged", e.Head)
	}
	continuous := anc(base, floor) || (claimed != "" && anc(base, claimed))
	if inspectErr != nil {
		return refuse("unresolvable object", inspectErr)
	}
	if !continuous {
		return refuse("gap", e.Base)
	}
	return false, nil
}
