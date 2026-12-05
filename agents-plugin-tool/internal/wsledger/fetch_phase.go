package wsledger

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type refSnapshotKey struct{}

// refSnapshot is scoped to one uninterrupted store lock. Successful ref
// mutations update it in gitRepo.run; it is never reused across lock release.
func (l *Ledger) refSnapshot(ctx context.Context) (context.Context, error) {
	out, err := l.git.run(ctx, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/tracker", "refs/heads/attach", "refs/heads/wiki", "refs/ledger")
	if err != nil {
		return ctx, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		oid, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok && oidRe.MatchString(oid) {
			refs[name] = oid
		}
	}
	if held, ok := ctx.Value(refSnapshotKey{}).(map[string]string); ok {
		clear(held)
		for name, oid := range refs {
			held[name] = oid
		}
		return ctx, nil
	}
	return context.WithValue(ctx, refSnapshotKey{}, refs), nil
}

func stageError(stage string, started time.Time, budget time.Duration, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w (elapsed %s, budget %s)", stage, err, time.Since(started).Round(time.Millisecond), budget)
}

type phaseBudgetKey struct{}
type budgets struct{ network, local time.Duration }

func phaseBudgets(ctx context.Context) budgets {
	if b, ok := ctx.Value(phaseBudgetKey{}).(budgets); ok {
		return b
	}
	return budgets{time.Minute, time.Minute}
}

// SyncWithTimeout gives every local step a fresh budget and independently
// bounds network commands. Neither phase can consume the other's time.
func (l *Ledger) SyncWithTimeout(ctx context.Context, networkBudget, localBudget time.Duration) (SyncReport, error) {
	return l.Sync(context.WithValue(ctx, phaseBudgetKey{}, budgets{networkBudget, localBudget}))
}
