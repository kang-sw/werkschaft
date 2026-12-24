package wsagent

import (
	"context"
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Per-window retry ceilings. Every class also shares the overall window cap,
// so alternating failure modes never exceed summaryFoldMaxAttemptsPerWindow.
const (
	summaryFoldMaxAttemptsPerWindow     = 5
	summaryFoldResponseStartMaxAttempts = 3
	summaryFoldInferenceMaxAttempts     = 2
	// summaryFoldFastRetryHeadroom covers up to four fast repairs or transient
	// retries plus their 15s of backoff in one pass.
	summaryFoldFastRetryHeadroom = 2 * time.Minute
)

// summaryRetryClass is one row of the per-window retry matrix. backoff[n-1]
// is the wait after the class's nth failure in the window, so the schedule
// restarts for each class and never indexes past max-1 entries.
type summaryRetryClass struct {
	index   int
	max     int
	backoff []time.Duration
}

var (
	summaryRetryRejected      = summaryRetryClass{0, summaryFoldMaxAttemptsPerWindow, nil}
	summaryRetryTransient     = summaryRetryClass{1, summaryFoldMaxAttemptsPerWindow, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}}
	summaryRetryResponseStart = summaryRetryClass{2, summaryFoldResponseStartMaxAttempts, []time.Duration{time.Second, 2 * time.Second}}
	summaryRetryInference     = summaryRetryClass{3, summaryFoldInferenceMaxAttempts, []time.Duration{2 * time.Second}}
)

// summaryRetryCounts tracks failures per retry class within one window.
type summaryRetryCounts [4]int

// next records a failed attempt and reports whether the window may try again
// and how long to wait first. attempts counts every attempt in this window.
// Context overflow, success and permanent failures never retry here.
func (c *summaryRetryCounts) next(ctx context.Context, class string, err error, attempts int) (time.Duration, bool) {
	var row summaryRetryClass
	switch {
	case summaryRejected(class):
		row = summaryRetryRejected
	case class == "phase1_timeout":
		row = summaryRetryResponseStart
	case class == "phase2_timeout":
		row = summaryRetryInference
	case class == "start_failed" || class == "turn_failed":
		if isPermanentSummaryError(ctx, err) {
			return 0, false
		}
		row = summaryRetryTransient
	default:
		return 0, false
	}
	c[row.index]++
	n := c[row.index]
	if n >= row.max || attempts >= summaryFoldMaxAttemptsPerWindow {
		return 0, false
	}
	if n-1 < len(row.backoff) {
		return row.backoff[n-1], true
	}
	return 0, true
}

// summaryFixedErrorCodes are the fixed diagnostic texts that pool, slot and
// account errors carry. They are the single source for both failure-detail
// logging and permanent-error classification: each names a deterministic
// refusal that a retry cannot clear.
var summaryFixedErrorCodes = map[string]bool{
	claudeSlotUnauthenticated: true,
	claudeSlotAuthUnreadable:  true,
	claudeSlotAuthCorrupt:     true,
	claudeSlotHomeUnresolved:  true,

	"codex_slot_home_unresolved": true,
	"codex_slot_unauthenticated": true,
	"codex_slot_auth_unreadable": true,
	"codex_slot_auth_corrupt":    true,

	"pirpc_slot_home_unresolved":          true,
	"pirpc_slot_unauthenticated":          true,
	"pirpc_slot_auth_unreadable":          true,
	"pirpc_slot_auth_corrupt":             true,
	"pirpc_slot_provider_unauthenticated": true,

	"account_slot_not_found":   true,
	"account_slot_unsupported": true,
	"slot_unauthenticated":     true,
}

// summaryErrorCode finds the first fixed code in err's chain by exact text,
// never by substring, so provider text cannot select a code.
func summaryErrorCode(err error) (string, bool) {
	for depth := 0; err != nil && depth < 16; depth++ {
		if text := err.Error(); summaryFixedErrorCodes[text] {
			return text, true
		}
		if multi, ok := err.(interface{ Unwrap() []error }); ok {
			for _, inner := range multi.Unwrap() {
				if code, ok := summaryErrorCode(inner); ok {
					return code, true
				}
			}
			return "", false
		}
		err = errors.Unwrap(err)
	}
	return "", false
}

// isPermanentSummaryError reports a failure that a retry of the same window
// cannot clear. A caller or fold context end is read from ctx, never from
// err: the per-attempt timeout sentinels wrap context.DeadlineExceeded too.
// Werk errors arrive after the Werk turn loop already applied its retries.
// The insufficient_budget, pass_limit and unavailable outcomes are classes
// that runSummaryFold returns before any retry decision; the budget sentinel
// is listed for completeness.
func isPermanentSummaryError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	if err == nil {
		return false
	}
	for _, sentinel := range []error{
		errSummarySuperseded, ErrEphemeralPoolClosed, wsconfig.ErrDisabledHarness,
		errEphemeralHarnessPolicy, errEphemeralUnknownHarness, errEphemeralInvalidSchema,
		errSummaryFoldBudget, errWerkSummaryUnavailable,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	if werk.IsTurnError(err) {
		return true
	}
	_, fixed := summaryErrorCode(err)
	return fixed
}

// summaryFoldSleep waits d or until ctx ends, returning ctx.Err() then.
func summaryFoldSleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil || d <= 0 {
		return err
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
