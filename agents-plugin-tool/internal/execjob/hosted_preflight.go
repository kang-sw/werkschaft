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
// It never creates or modifies the database or its sidecars. When stable
// WAL/SHM sidecars already exist it opens with mode=ro&readonly_shm=1 so
// committed WAL rows are visible without writing the SHM file, refusing if
// the sidecars cannot be read purely. A cleanly closed store has no sidecars;
// a plain mode=ro open would create them, so that no-WAL snapshot uses
// mode=ro&immutable=1 and relies on before/after file stamps. It validates
// schema and unresolved running holder associations, and fails uncertain on
// any change to the database or sidecars.
func PreflightHostedExecDB(ctx context.Context, dbPath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dbPath == "" {
		return errors.New("execjob: hosted exec preflight requires a database path")
	}
	before, err := captureHostedPreflightState(dbPath)
	if err != nil {
		return err
	}
	if !before.db.exists {
		if before.wal.exists || before.shm.exists || before.journal.exists {
			return errors.New("execjob: hosted exec store is uncertain: sidecar exists without a database")
		}
		return nil
	}
	if err := validateHostedPreflightState(before); err != nil {
		return err
	}

	opCtx, cancel := context.WithTimeout(ctx, hostedPreflightTimeout)
	defer cancel()
	uri := wssqlite.FileURI(dbPath) + "?mode=ro"
	if before.wal.exists {
		// validateHostedPreflightState already required WAL and SHM to exist
		// together. readonly_shm forbids opening or writing the SHM file, so
		// a pure reader refuses rather than creating or revising a sidecar.
		uri += "&readonly_shm=1"
	} else {
		// Neither sidecar is present and there is no WAL to ignore.
		// immutable avoids creating them; the after stamp check rejects a
		// racing writer that publishes sidecars or changes the DB.
		uri += "&immutable=1"
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	if _, err := db.ExecContext(opCtx, `PRAGMA query_only=ON`); err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if err := validateHostedPreflightSchema(opCtx, db); err != nil {
		return err
	}
	if err := validateHostedPreflightRows(opCtx, db); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		closed = true
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	closed = true

	after, err := captureHostedPreflightState(dbPath)
	if err != nil {
		return err
	}
	if !sameHostedPreflightState(before, after) {
		return errors.New("execjob: hosted exec store or sidecar changed while reading")
	}
	return nil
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
		return hostedPreflightPath{}, fmt.Errorf("execjob: hosted exec store path is unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return hostedPreflightPath{}, errors.New("execjob: hosted exec store path is unsafe: symbolic link")
	}
	if !info.Mode().IsRegular() {
		return hostedPreflightPath{}, errors.New("execjob: hosted exec store path is not a regular file")
	}
	stamp, err := wsstate.StatPath(path)
	if err != nil {
		return hostedPreflightPath{}, fmt.Errorf("execjob: hosted exec store path is unreadable: %w", err)
	}
	if stamp.ID == (wsstate.FileID{}) {
		return hostedPreflightPath{}, errors.New("execjob: hosted exec store file identity is unavailable")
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
		return errors.New("execjob: hosted exec store is uncertain: non-empty rollback journal cannot be inspected read-only")
	}
	if st.wal.exists != st.shm.exists {
		return errors.New("execjob: hosted exec store is uncertain: WAL and SHM sidecars must exist together")
	}
	if st.wal.exists && st.wal.stamp.Size > 0 && !st.shm.exists {
		return errors.New("execjob: hosted exec store is uncertain: non-empty WAL has no stable SHM sidecar")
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
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if version > hostedStoreSchemaVersion {
		return fmt.Errorf("execjob: hosted exec store has a newer schema version %d", version)
	}
	if version != hostedStoreSchemaVersion {
		return fmt.Errorf("execjob: hosted exec store has unsupported schema version %d", version)
	}
	var present int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'exec_jobs')`).Scan(&present); err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if present == 0 {
		return errors.New("execjob: hosted exec store is incomplete: missing exec_jobs table")
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(exec_jobs)`)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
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
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	for _, name := range hostedPreflightColumns {
		if !columns[name] {
			return fmt.Errorf("execjob: hosted exec store is incomplete: missing column %s", name)
		}
	}
	return nil
}

func validateHostedPreflightRows(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT state FROM exec_jobs`)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var state string
		if err := rows.Scan(&state); err != nil {
			return fmt.Errorf("execjob: hosted exec store row is unreadable: %w", err)
		}
		if err := validateHostedPreflightRow(state); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	return rows.Close()
}

func validateHostedPreflightRow(state string) error {
	switch state {
	case HostedRunning:
		return errors.New("execjob: hosted exec store has an unresolved running holder association")
	case HostedExited, HostedStopped, HostedFailed, HostedLost, HostedTimedOut:
		return nil
	default:
		return errors.New("execjob: hosted exec store has an unknown job state")
	}
}
