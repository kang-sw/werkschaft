package wsdashboard

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// ErrCutoverHoldersActive reports identified active prior-minor Go holder
// children (see holderhub.ErrCutoverHoldersActive). It is the only cutover
// refusal class that may surface an interactive confirmation prompt.
var ErrCutoverHoldersActive = holderhub.ErrCutoverHoldersActive

// ErrCutoverRecordsUnresolved reports a non-modal cutover refusal: record-only
// legacy remains, unresolved durable records, hosted-exec rows, missing
// durable consumption proof, or any other preflight failure that is not
// identified active holder work. It must never wrap ErrCutoverHoldersActive;
// post-stop and opt-in conversions drop the active chain (see
// asCutoverRecordsUnresolved) so a refused opt-in attempt cannot re-open the
// confirmation prompt.
var ErrCutoverRecordsUnresolved = errors.New("unresolved cutover records remain")

// CutoverReason maps a classified cutover refusal to the stable starter JSON
// reason string, or "" for non-cutover errors. Unresolved takes precedence
// so an error carrying both sentinels (which production classification never
// constructs) still fails closed without a modal.
func CutoverReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrCutoverRecordsUnresolved) {
		return "cutover_records_unresolved"
	}
	if errors.Is(err, ErrCutoverHoldersActive) {
		return "cutover_holders_active"
	}
	return ""
}

// classifyCutoverError preserves an already-classified cutover error and
// otherwise wraps err as the non-modal unresolved class. Identified active
// holder work (holderhub.ErrCutoverHoldersActive) is the only error this
// leaves in the holders-active class, together with the recoverable
// hosted-exec running rows (execjob.ErrCutoverRunning): both are the
// consent-requesting dead-holder cases, never a permanent dead end.
func classifyCutoverError(err error) error {
	if err == nil || errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) {
		return err
	}
	// A typed diagnostic already carries its reason; preserve it (and its
	// sub_reason/survivors/quarantine fields) instead of re-wrapping it
	// into a bare unresolved chain that would lose the diagnostic.
	var diag *CutoverError
	if errors.As(err, &diag) && diag.Reason != "" {
		return err
	}
	if errors.Is(err, execjob.ErrCutoverRunning) {
		return fmt.Errorf("%w: %w", ErrCutoverHoldersActive, err)
	}
	return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
}

// asCutoverRecordsUnresolved converts any cutover failure (including still-
// active holder work found after an opt-in stop attempt) to the unresolved
// class without retaining the holders-active chain: the original error is
// kept as text only. Callers must pass a non-nil err.
func asCutoverRecordsUnresolved(err error) error {
	if errors.Is(err, ErrCutoverRecordsUnresolved) && !errors.Is(err, ErrCutoverHoldersActive) {
		return err
	}
	// Preserve typed diagnostic fields (sub_reason, survivors,
	// quarantine_path, floor) while severing the holders-active chain:
	// the converted error keeps the original message as text only, so
	// it can never re-open the confirmation modal, yet
	// ExtractCutoverDiagnostic still recovers the ladder's evidence.
	var diag *CutoverError
	if errors.As(err, &diag) {
		return &CutoverError{
			Reason:         "cutover_records_unresolved",
			SubReason:      diag.SubReason,
			Survivors:      diag.Survivors,
			QuarantinePath: diag.QuarantinePath,
			Floor:          diag.Floor,
			Err:            fmt.Errorf("%v", err),
		}
	}
	return fmt.Errorf("%w: %v", ErrCutoverRecordsUnresolved, err)
}

// preflightHolderCutover is the complete read-only cutover preflight. It is
// called both before predecessor replacement and again as the authoritative
// recheck under dashboard.lock. It never opens a writable store, attaches a
// virtual child, reclaims/stops/drains a holder, or acknowledges a result.
func preflightHolderCutover(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("holder cutover preflight: empty dashboard directory")
	}
	if err := wsholder.PreflightLegacyHolders(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: legacy holders: %w", classifyCutoverError(err))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := holderhub.PreflightGoHolders(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: Go holders: %w", classifyCutoverError(err))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := preflightHolderCutoverRecords(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: records: %w", classifyCutoverError(err))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := execjob.PreflightHostedExec(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: hosted exec: %w", classifyCutoverError(err))
	}
	return nil
}
