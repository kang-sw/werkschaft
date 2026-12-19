package wsdashboard

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
)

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
		return fmt.Errorf("holder cutover preflight: legacy holders: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := holderhub.PreflightGoHolders(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: Go holders: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := preflightHolderCutoverRecords(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: records: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := execjob.PreflightHostedExec(ctx, dir); err != nil {
		return fmt.Errorf("holder cutover preflight: hosted exec: %w", err)
	}
	return nil
}
