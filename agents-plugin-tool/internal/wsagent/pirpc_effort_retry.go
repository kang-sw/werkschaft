package wsagent

import (
	"errors"
)

// Pure retry-budget arithmetic for pi-rpc effort fallback (runner-owned
// state lives in runner_pi_effort.go). The budget is independent of the
// degeneration budget: at most piEffortMaxRetries transparent re-sends per
// logical turn, and an explicit supported-list jump is spent at most once.

// errPiPromptRevisionStale reports that a conditional prompt claim found a
// newer revision than the caller expected: another input was admitted (or
// the receipt was invalidated) between the retry decision and the write.
var errPiPromptRevisionStale = errors.New("pi-rpc backend: prompt revision changed")

const piEffortMaxRetries = 3

// piEffortRetryTarget picks the fallback level for one classified effort
// rejection from failure.level. With an explicit supported list (non-nil)
// it takes piFallbackEffort's nearest permitted level, but only once per
// logical turn: once that jump is spent, every later rejection — with or
// without a list — stops the retry. Without a list it steps one level
// down, bounded by the total retry budget. A level that does not differ
// from the rejected one (including off) never retries; a classified off
// failure still rides the event so the runner can surface the first
// error. available may be nil (unknown SDK levels).
func piEffortRetryTarget(failure *piEffortFailure, available []string, used int, explicitUsed bool) (string, bool) {
	if failure == nil || used < 0 || used >= piEffortMaxRetries {
		return "", false
	}
	level := canonicalPiEffortLevel(failure.level)
	if piEffortRank(level) < 0 || level == "off" {
		return "", false
	}
	if explicitUsed {
		return "", false
	}
	target, changed := piFallbackEffort(level, failure.supported, available)
	if !changed || target == level {
		return "", false
	}
	return target, true
}
