package execjob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

// hostedCutoverLostError is the stored error of a running job settled as
// lost because its holder is gone and left no exit status. It is the same
// settlement Hosted applies when a gone holder leaves no exit copy
// (endFromExitCopy), so a reconciled row reads exactly like a lost row the
// normal lifecycle wrote.
const hostedCutoverLostError = "exec job worker is no longer active: its holder is gone and left no exit status"

// HostedCutoverPlan is a read-only staging of the running rows in one
// hosted exec store. PlanHostedCutover builds it without creating or
// modifying the database; HostedCutoverPlan.Reconcile applies it. The
// caller owns the ordering contract: plan during the consented cutover
// preflight (verified zero live prior-minor processes, under the startup
// lock), and reconcile only after the minor floor commit, still under
// that lock and still before anything is published. Reconcile on a zero
// plan fails closed.
type HostedCutoverPlan struct {
	dir     string
	dbPath  string
	planned bool
	exists  bool
	running []string
}

// RunningIDs returns the staged running job ids, sorted. The slice is a
// copy; mutating it does not change the plan.
func (p HostedCutoverPlan) RunningIDs() []string {
	if len(p.running) == 0 {
		return nil
	}
	out := make([]string, len(p.running))
	copy(out, p.running)
	return out
}

// PlanHostedCutover stages the running rows of the hosted exec store under
// dir for cutover reconciliation. It is read-only with exactly the guards
// PreflightHostedExec applies: a missing database stages nothing, sidecars
// without a database, non-empty rollback journals, mismatched WAL/SHM
// sidecars, a newer or unsupported schema, unknown row states and corrupt
// or changing stores all refuse, and the store's files are unchanged
// afterwards. Unlike preflight, staged running rows are not an error here:
// they are the plan's payload. PreflightHostedExec still refuses them with
// ErrCutoverRunning for a caller that has not consented to reconcile.
func PlanHostedCutover(ctx context.Context, dir string) (HostedCutoverPlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return HostedCutoverPlan{}, err
	}
	if dir == "" {
		return HostedCutoverPlan{}, errors.New("execjob: hosted cutover plan requires a dashboard directory")
	}
	dbPath := filepath.Join(dir, hostedPreflightDBName)
	running, exists, err := scanHostedPreflightDB(ctx, dbPath)
	if err != nil {
		return HostedCutoverPlan{}, err
	}
	return HostedCutoverPlan{dir: dir, dbPath: dbPath, planned: true, exists: exists, running: running}, nil
}

// Reconcile settles every staged running row as HostedLost through the
// store's existing persistence, mirroring the lifecycle settlement a gone
// holder with no exit copy receives: the row ends now, its error says the
// holder is gone with no exit status, and a job that owes its owner a
// completion notice (Notify) gets NoticePending so the next Hosted.Start
// delivers it through the normal notice path. Nothing else changes: exit
// code and signal evidence, the remote cleanup state (no acknowledgement
// is ever fabricated), preview tails and every unrelated field are
// preserved as loaded. Rows that are already terminal are left untouched,
// so reconciling a partially applied plan again — after a crash between
// rows, or a second Reconcile of the same plan — finishes only the rows
// still running and never re-settles, re-pends or re-times a settled row.
//
// Reconcile must only be called under the caller's startup lock, after
// the floor commit, with zero live prior-minor processes verified; the
// plan itself guarantees nothing about liveness. A plan that staged no
// running rows is a no-op and never opens (or creates) the store. Any
// store failure — a missing staged row, an unknown state, a write error —
// fails closed with an error; rows already settled in this call stay
// settled, and replanning and reconciling again completes the rest.
func (p HostedCutoverPlan) Reconcile(ctx context.Context, logw io.Writer) error {
	if !p.planned {
		return errors.New("execjob: hosted cutover reconcile requires a planned cutover")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(p.running) == 0 {
		return nil
	}
	// OpenHostedStore creates a missing database; a staged plan whose
	// store vanished must fail closed instead of reconciling a fresh
	// empty store.
	st, err := statHostedPreflightRegular(p.dbPath)
	if err != nil {
		return err
	}
	if !st.exists {
		return errors.New("execjob: hosted cutover reconcile: hosted exec store is missing")
	}
	store, err := OpenHostedStore(p.dbPath)
	if err != nil {
		return fmt.Errorf("execjob: hosted cutover reconcile open store: %w", err)
	}
	err = reconcileHostedCutoverRows(ctx, store, p.running, logw, time.Now())
	closeErr := store.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return fmt.Errorf("execjob: hosted cutover reconcile close store: %w", closeErr)
	}
	return nil
}

// reconcileHostedCutoverRows is Reconcile over an already-open lazy store;
// it loads metadata once and settles each staged id in order with one
// PutMeta per running row (one WAL commit each, preview tails untouched).
// now stamps the settlement time. The first failure stops the sweep and
// returns its error.
func reconcileHostedCutoverRows(ctx context.Context, store LazyHostedStore, ids []string, logw io.Writer, now time.Time) error {
	if logw == nil {
		logw = io.Discard
	}
	rows, err := store.LoadMeta()
	if err != nil {
		return fmt.Errorf("execjob: hosted cutover reconcile load jobs: %w", err)
	}
	byID := make(map[string]HostedJobRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, ok := byID[id]
		if !ok {
			return fmt.Errorf("execjob: hosted cutover reconcile: staged job %s is missing from the store", id)
		}
		switch row.State {
		case HostedRunning:
		case HostedExited, HostedStopped, HostedFailed, HostedLost, HostedTimedOut:
			fmt.Fprintf(logw, "hosted exec cutover: job %s already %s; left unchanged\n", id, row.State)
			continue
		default:
			return fmt.Errorf("execjob: hosted cutover reconcile: job %s has unknown state %q", id, row.State)
		}
		endedAt := now.UnixMilli()
		if row.StartedAt > 0 && endedAt < row.StartedAt {
			endedAt = row.StartedAt
		}
		row.State = HostedLost
		row.Error = hostedCutoverLostError
		row.EndedAt = endedAt
		// Mirror endAtLocked: only a job that owes a notice gets one
		// pending, and only from the none state. RemoteCleanupState,
		// ExitCode and Signal are deliberately not touched: no cleanup
		// acknowledgement is fabricated and exit evidence stands.
		if row.Notify && row.Notice == NoticeNone {
			row.Notice = NoticePending
		}
		if err := store.PutMeta(row); err != nil {
			return fmt.Errorf("execjob: hosted cutover reconcile job %s: %w", id, err)
		}
		fmt.Fprintf(logw, "hosted exec cutover: job %s reconciled as lost; owner notice pending=%t\n", id, row.Notice == NoticePending)
	}
	return nil
}
