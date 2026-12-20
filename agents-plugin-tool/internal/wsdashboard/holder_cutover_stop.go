package wsdashboard

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// holderCutoverStopTimeout bounds the whole opt-in stop when the caller
// (the daemon start path under dashboard.lock) passes no deadline.
const holderCutoverStopTimeout = 2 * time.Minute

// stopPriorMinorHolders is the production opt-in (--cutover-stop-holders)
// stop routine run under dashboard.lock on a first crossing, before the
// fail-closed re-preflight and any minor-floor advancement. Legacy Python
// holder remains refuse as the non-modal unresolved class without any stop
// attempt; Go holders delegate to holderhub.StopPriorMinorHolders, which
// never issues Ack: retirement requires Ack already observed from the
// original consumer for every affected exit. Every failure is classified
// ErrCutoverRecordsUnresolved so a refused opt-in attempt never re-opens
// the confirmation modal.
func stopPriorMinorHolders(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	if dir == "" {
		return fmt.Errorf("%w: holder cutover stop requires a dashboard directory", ErrCutoverRecordsUnresolved)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, holderCutoverStopTimeout)
		defer cancel()
	}
	if err := wsholder.PreflightLegacyHolders(ctx, dir); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	if err := holderhub.StopPriorMinorHolders(ctx, dir); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	return nil
}
