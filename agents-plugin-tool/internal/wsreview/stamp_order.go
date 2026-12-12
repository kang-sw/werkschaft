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
func CheckStampOrder(ctx context.Context, runner wsgit.Runner, root string, e Entry) (duplicate bool, err error) {
	refuse := func(shape string, detail any) (bool, error) {
		hint := ""
		switch shape {
		case "superseded":
			hint = "The frontier already covers this head; drop this stamp."
		case "off-track":
			hint = "Stamp from the review-track checkout whose HEAD contains this head."
		case "gap", "diverged":
			hint = "Re-run the sweep from the current frontier (review.marker shows it)."
		case "frontier-regressing bootstrap":
			hint = "Bootstrap at or after the frontier head."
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
	for _, existing := range ParseEntries(content) {
		if existing == e {
			return true, nil
		}
	}
	if e.Verdict == VerdictBlock || e.Verdict == VerdictRouted {
		return false, nil
	}
	// Resolve all supplied objects even without a frontier. No network fetching
	// may turn an uninspectable clearing stamp into an acceptance.
	base, err := ResolveCommitLocal(ctx, runner, root, e.Base)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	head, err := ResolveCommitLocal(ctx, runner, root, e.Head)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	tip, err := ResolveCommitLocal(ctx, runner, root, "HEAD")
	if err != nil {
		return refuse("unresolvable object", err)
	}
	onTrack, err := IsAncestorLocal(ctx, runner, root, head, tip)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	if !onTrack {
		return refuse("off-track", e.Head)
	}
	frontier, found := ParseFrontier(content)
	if !found {
		return false, nil
	}
	floor, err := ResolveCommitLocal(ctx, runner, root, frontier.Head)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	behind, err := IsAncestorLocal(ctx, runner, root, head, floor)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	if e.Verdict == VerdictBootstrap {
		if behind && head != floor {
			return refuse("frontier-regressing bootstrap", e.Head)
		}
		return false, nil
	}
	if behind {
		return refuse("superseded", e.Head)
	}
	extends, err := IsAncestorLocal(ctx, runner, root, floor, head)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	if !extends {
		return refuse("diverged", e.Head)
	}
	continuous, err := IsAncestorLocal(ctx, runner, root, base, floor)
	if err != nil {
		return refuse("unresolvable object", err)
	}
	if !continuous {
		return refuse("gap", e.Base)
	}
	return false, nil
}
