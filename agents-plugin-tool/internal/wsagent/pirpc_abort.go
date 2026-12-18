package wsagent

import "strings"

const (
	piAbortObserved = "observed"
	piAbortReplay   = "replay_exact_fallback"
)

// piAbortEvidence is copied before mapping a line so asynchronous consumers
// see the same dispatch and replay evidence as the mapper.
type piAbortEvidence struct {
	observed, replay bool
}

// piReattachedCut ties the replay window to the original restored request.
// The mapper never dereferences the runner's request.
type piReattachedCut struct {
	request  *compactRequest
	afterSeq uint64
}

// piAbortAttribution is shared by turn settlement, cut acknowledgement and
// audit capture. Evidence belongs to the line's turn. Only the two Pi
// diagnostics can stand in for a dispatch lost across reattachment.
func piAbortAttribution(diagnostic string, observed, replay bool) string {
	text := strings.TrimSpace(diagnostic)
	if text == "" {
		return ""
	}
	// Degeneration settlement is a failure, never an abort/compaction-cut
	// cancellation even when the abort ladder also flagged the harness abort.
	if strings.EqualFold(text, degenerationAbortedError) {
		return ""
	}
	exact := strings.EqualFold(text, "Request aborted") || strings.EqualFold(text, "This operation was aborted")
	switch {
	case observed && (exact || compactCutCancellation(text)):
		return piAbortObserved
	case replay && exact:
		return piAbortReplay
	default:
		return ""
	}
}
