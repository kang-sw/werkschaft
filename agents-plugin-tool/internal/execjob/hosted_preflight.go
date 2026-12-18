package execjob

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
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
// It never creates or modifies the database or its sidecars. A non-empty live
// WAL cannot be opened read-only without modernc SQLite rewriting the SHM
// read-mark, so the committed database and WAL bytes are streamed into an
// isolated private temporary snapshot, recovered and queried there, and
// removed; source stamps must stay identical before, during and after the
// copy. An empty or absent WAL uses mode=ro&immutable=1 directly on the source
// so no sidecar is created and the before/after stamp check rejects a racing
// writer. It validates schema and unresolved running holder associations, and
// fails uncertain on any change to the database or sidecars.
func PreflightHostedExecDB(ctx context.Context, dbPath string) (retErr error) {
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
	openPath := dbPath
	snapshotDir := ""
	defer func() {
		if snapshotDir == "" {
			return
		}
		if err := os.RemoveAll(snapshotDir); err != nil {
			cleanupErr := fmt.Errorf("execjob: hosted exec store temporary snapshot cleanup failed: %w", err)
			if retErr == nil {
				retErr = cleanupErr
			} else {
				retErr = errors.Join(retErr, cleanupErr)
			}
		}
	}()
	if before.wal.exists && before.wal.stamp.Size > 0 {
		snapshotDir, err = os.MkdirTemp("", "ws-execjob-preflight-")
		if err != nil {
			return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
		}
		openPath = filepath.Join(snapshotDir, hostedPreflightDBName)
		if err := copyHostedPreflightSnapshot(opCtx, dbPath, before, openPath); err != nil {
			return err
		}
		copied, err := captureHostedPreflightState(dbPath)
		if err != nil {
			return err
		}
		if !sameHostedPreflightState(before, copied) {
			return errors.New("execjob: hosted exec store or sidecar changed while reading")
		}
	}

	uri := wssqlite.FileURI(openPath)
	if snapshotDir != "" {
		// The snapshot is private and disposable: read-write recovery lets
		// SQLite rebuild its SHM and replay the copied committed WAL frames.
		uri += "?mode=rw"
	} else {
		// No non-empty WAL to replay. immutable avoids creating sidecars; the
		// after stamp check rejects a racing writer that publishes sidecars or
		// changes the database.
		uri += "?mode=ro&immutable=1"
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

// copyHostedPreflightSnapshot streams the source database and WAL into an
// isolated private snapshot without buffering whole files in memory. It fails
// closed when the source bytes differ from the captured stamps at any point.
func copyHostedPreflightSnapshot(ctx context.Context, dbPath string, before hostedPreflightState, openPath string) error {
	if err := copyHostedPreflightFile(ctx, dbPath, openPath, before.db.stamp); err != nil {
		return err
	}
	return copyHostedPreflightFile(ctx, dbPath+"-wal", openPath+"-wal", before.wal.stamp)
}

func copyHostedPreflightFile(ctx context.Context, srcPath, dstPath string, expected wsstate.FileStamp) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	src, err := wsstate.OpenReadShared(srcPath)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	defer src.Close()
	openStamp, err := wsstate.StatHandle(src)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if !sameHostedPreflightStamp(openStamp, expected) {
		return errors.New("execjob: hosted exec store or sidecar changed while reading")
	}
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	buf := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			_ = dst.Close()
			return err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if written+int64(n) > expected.Size {
				_ = dst.Close()
				return errors.New("execjob: hosted exec store or sidecar changed while reading")
			}
			if _, err := dst.Write(buf[:n]); err != nil {
				_ = dst.Close()
				return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
			}
			written += int64(n)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_ = dst.Close()
			return fmt.Errorf("execjob: hosted exec store is unreadable: %w", readErr)
		}
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if written != expected.Size {
		return errors.New("execjob: hosted exec store or sidecar changed while reading")
	}
	closeStamp, err := wsstate.StatHandle(src)
	if err != nil {
		return fmt.Errorf("execjob: hosted exec store is unreadable: %w", err)
	}
	if !sameHostedPreflightStamp(closeStamp, expected) {
		return errors.New("execjob: hosted exec store or sidecar changed while reading")
	}
	return nil
}

func sameHostedPreflightStamp(a, b wsstate.FileStamp) bool {
	if a.ID == (wsstate.FileID{}) || b.ID == (wsstate.FileID{}) {
		return false
	}
	return a.ID == b.ID && a.Size == b.Size && a.ModTime.Equal(b.ModTime)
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
