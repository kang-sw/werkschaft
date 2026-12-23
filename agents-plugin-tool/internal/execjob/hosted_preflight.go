package execjob

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	hostedPreflightDBName  = "exec-jobs.db"
	hostedPreflightTimeout = 30 * time.Second
)

// ErrCutoverRunning marks a hosted exec store that still holds running rows
// whose holders are unresolved. PreflightHostedExec stays strict and refuses
// with an error wrapping it; a cutover caller that has verified zero live
// prior-minor processes under its lock may classify that refusal as the
// recoverable case PlanHostedCutover stages and HostedCutoverPlan.Reconcile
// settles, instead of a permanent dead end.
var ErrCutoverRunning = errors.New("execjob: hosted exec store has an unresolved running holder association")

// ErrHostedCutoverCorrupt marks a deterministic corrupt or orphaned hosted
// exec store: sidecars without a database, a non-empty rollback journal,
// mismatched WAL/SHM sidecars, a symlink or non-regular store path, a
// malformed or unreadable database image, a newer/unsupported/incomplete
// schema, or an unknown row state. Only errors wrapping it may be
// quarantined-aside (see PlanHostedCutoverQuarantine), and only by a caller
// that has already verified zero live prior-minor processes under its lock.
var ErrHostedCutoverCorrupt = errors.New("execjob: hosted exec store is corrupt or orphaned")

// ErrHostedCutoverUncertain marks a store refusal that must never be
// quarantined: cancellation, a changed source or live-rate writer, an
// unreadable path, or any other transient IO uncertainty. A caller that
// sees it leaves the store untouched and retries staging later.
var ErrHostedCutoverUncertain = errors.New("execjob: hosted exec store is uncertain")

var hostedPreflightColumns = []string{"id", "state"}

// PreflightHostedExec verifies the hosted exec store under stateDir without
// creating or modifying the database or its sidecars. A missing database is
// empty; any uncertainty refuses.
func PreflightHostedExec(ctx context.Context, stateDir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if stateDir == "" {
		return errors.New("execjob: preflight requires a dashboard directory")
	}
	return PreflightHostedExecDB(ctx, filepath.Join(stateDir, hostedPreflightDBName))
}

// PreflightHostedExecDB is PreflightHostedExec over an explicit database path.
// It never creates or modifies the database or its sidecars. A store with
// running rows is refused with an error wrapping ErrCutoverRunning so a
// consented cutover caller can classify it as recoverable; every other
// uncertainty (future schema, unknown state, corrupt or changing store)
// refuses with its own error, never ErrCutoverRunning.
func PreflightHostedExecDB(ctx context.Context, dbPath string) error {
	running, _, err := scanHostedPreflightDB(ctx, dbPath)
	if err != nil {
		return err
	}
	if len(running) > 0 {
		return fmt.Errorf("%w: %d running job(s) remain", ErrCutoverRunning, len(running))
	}
	return nil
}

// scanHostedPreflightDB is the read-only scan both preflight and cutover
// planning share. It returns the ids of running rows sorted by id and
// whether the database exists at all. It never creates or modifies the
// database or its sidecars and never copies credentials into temporary
// files. Committed WAL pages are read through the wssqlite read-only
// synthetic VFS snapshot, which also detects source changes and rejects
// malformed, corrupt or incomplete WAL state. Before and after source
// stamps must stay identical so a racing writer or sidecar change fails
// uncertain. It validates schema and row states: running rows are staged,
// unknown states refuse.
func scanHostedPreflightDB(ctx context.Context, dbPath string) (running []string, exists bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if dbPath == "" {
		return nil, false, errors.New("execjob: hosted exec preflight requires a database path")
	}
	before, err := captureHostedPreflightState(dbPath)
	if err != nil {
		return nil, false, err
	}
	if !before.db.exists {
		if before.wal.exists || before.shm.exists || before.journal.exists {
			return nil, false, fmt.Errorf("%w: sidecar exists without a database", ErrHostedCutoverCorrupt)
		}
		return nil, false, nil
	}
	if err := validateHostedPreflightState(before); err != nil {
		return nil, true, err
	}

	opCtx, cancel := context.WithTimeout(ctx, hostedPreflightTimeout)
	defer cancel()
	snapshot, err := wssqlite.OpenReadOnlySnapshot(opCtx, dbPath)
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return nil, true, fmt.Errorf("%w: hosted exec store or sidecar changed while reading", ErrHostedCutoverUncertain)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, true, err
		}
		return nil, true, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = snapshot.Close()
		}
	}()
	db := snapshot.DB()
	if _, err := db.ExecContext(opCtx, `PRAGMA query_only=ON`); err != nil {
		return nil, true, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	if err := validateHostedPreflightSchema(opCtx, db); err != nil {
		return nil, true, err
	}
	running, err = collectHostedPreflightRunning(opCtx, db)
	if err != nil {
		return nil, true, err
	}
	if err := snapshot.Close(); err != nil {
		closed = true
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return nil, true, fmt.Errorf("%w: hosted exec store or sidecar changed while reading", ErrHostedCutoverUncertain)
		}
		return nil, true, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverUncertain, err)
	}
	closed = true

	after, err := captureHostedPreflightState(dbPath)
	if err != nil {
		return nil, true, err
	}
	if !sameHostedPreflightState(before, after) {
		return nil, true, fmt.Errorf("%w: hosted exec store or sidecar changed while reading", ErrHostedCutoverUncertain)
	}
	return running, true, nil
}

type hostedPreflightPath struct {
	exists bool
	stamp  wsstate.FileStamp
}

type hostedPreflightState struct {
	db      hostedPreflightPath
	wal     hostedPreflightPath
	shm     hostedPreflightPath
	journal hostedPreflightPath
}

func statHostedPreflightRegular(path string) (hostedPreflightPath, error) {
	info, err := wsstate.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hostedPreflightPath{}, nil
	}
	if err != nil {
		return hostedPreflightPath{}, fmt.Errorf("%w: execjob: hosted exec store path is unreadable: %w", ErrHostedCutoverUncertain, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return hostedPreflightPath{}, fmt.Errorf("%w: execjob: hosted exec store path is unsafe: symbolic link", ErrHostedCutoverCorrupt)
	}
	if !info.Mode().IsRegular() {
		return hostedPreflightPath{}, fmt.Errorf("%w: execjob: hosted exec store path is not a regular file", ErrHostedCutoverCorrupt)
	}
	stamp, err := wsstate.StatPath(path)
	if err != nil {
		return hostedPreflightPath{}, fmt.Errorf("%w: execjob: hosted exec store path is unreadable: %w", ErrHostedCutoverUncertain, err)
	}
	if stamp.ID == (wsstate.FileID{}) {
		return hostedPreflightPath{}, fmt.Errorf("%w: execjob: hosted exec store file identity is unavailable", ErrHostedCutoverUncertain)
	}
	return hostedPreflightPath{exists: true, stamp: stamp}, nil
}

func captureHostedPreflightState(dbPath string) (hostedPreflightState, error) {
	var st hostedPreflightState
	var err error
	if st.db, err = statHostedPreflightRegular(dbPath); err != nil {
		return st, err
	}
	if st.wal, err = statHostedPreflightRegular(dbPath + "-wal"); err != nil {
		return st, err
	}
	if st.shm, err = statHostedPreflightRegular(dbPath + "-shm"); err != nil {
		return st, err
	}
	if st.journal, err = statHostedPreflightRegular(dbPath + "-journal"); err != nil {
		return st, err
	}
	return st, nil
}

func validateHostedPreflightState(st hostedPreflightState) error {
	if st.journal.exists && st.journal.stamp.Size > 0 {
		return fmt.Errorf("%w: non-empty rollback journal cannot be inspected read-only", ErrHostedCutoverCorrupt)
	}
	if st.wal.exists != st.shm.exists {
		return fmt.Errorf("%w: WAL and SHM sidecars must exist together", ErrHostedCutoverCorrupt)
	}
	if st.wal.exists && st.wal.stamp.Size > 0 && !st.shm.exists {
		return fmt.Errorf("%w: non-empty WAL has no stable SHM sidecar", ErrHostedCutoverCorrupt)
	}
	return nil
}

func sameHostedPreflightPath(a, b hostedPreflightPath) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	return a.stamp.ID == b.stamp.ID && a.stamp.Size == b.stamp.Size && a.stamp.ModTime.Equal(b.stamp.ModTime)
}

func sameHostedPreflightState(a, b hostedPreflightState) bool {
	return sameHostedPreflightPath(a.db, b.db) &&
		sameHostedPreflightPath(a.wal, b.wal) &&
		sameHostedPreflightPath(a.shm, b.shm) &&
		sameHostedPreflightPath(a.journal, b.journal)
}

func validateHostedPreflightSchema(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	if version > hostedStoreSchemaVersion {
		return fmt.Errorf("%w: execjob: hosted exec store has a newer schema version %d", ErrHostedCutoverCorrupt, version)
	}
	if version != hostedStoreSchemaVersion {
		return fmt.Errorf("%w: execjob: hosted exec store has unsupported schema version %d", ErrHostedCutoverCorrupt, version)
	}
	var present int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'exec_jobs')`).Scan(&present); err != nil {
		return fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	if present == 0 {
		return fmt.Errorf("%w: execjob: hosted exec store is incomplete: missing exec_jobs table", ErrHostedCutoverCorrupt)
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(exec_jobs)`)
	if err != nil {
		return fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	defer rows.Close()
	columns := make(map[string]bool)
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverUncertain, err)
	}
	for _, name := range hostedPreflightColumns {
		if !columns[name] {
			return fmt.Errorf("%w: execjob: hosted exec store is incomplete: missing column %s", ErrHostedCutoverCorrupt, name)
		}
	}
	return nil
}

// collectHostedPreflightRunning returns the ids of running rows, sorted by
// id. Terminal states pass; any other state refuses as unknown. A corrupt
// or unreadable row refuses as unreadable.
func collectHostedPreflightRunning(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, state FROM exec_jobs ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	defer rows.Close()
	var running []string
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			return nil, fmt.Errorf("%w: execjob: hosted exec store row is unreadable: %w", ErrHostedCutoverCorrupt, err)
		}
		switch state {
		case HostedRunning:
			running = append(running, id)
		case HostedExited, HostedStopped, HostedFailed, HostedLost, HostedTimedOut:
		default:
			return nil, fmt.Errorf("%w: execjob: hosted exec store has an unknown job state", ErrHostedCutoverCorrupt)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverCorrupt, err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("%w: execjob: hosted exec store is unreadable: %w", ErrHostedCutoverUncertain, err)
	}
	return running, nil
}
