package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
	_ "modernc.org/sqlite"
)

const (
	sessionDBName             = "sessions.db"
	sessionDBSchemaVersion    = 1
	sessionMetaSchemaVersion  = "schema_version"
	sessionMetaImportCursor   = "import_cursor"
	sessionMetaImportComplete = "import_complete"

	sessionDBExclusiveBusyMS  = 250
	sessionDBUnboundBusyMS    = 5000
	sessionDBJournalSizeLimit = 64 << 20
)

var (
	errSessionDBClosed      = errors.New("session db is closed")
	errSessionDBNewerSchema = errors.New("session db has a newer schema")
)

type sessionSchemaKind int

const (
	sessionSchemaEmpty sessionSchemaKind = iota
	sessionSchemaCurrent
	sessionSchemaNewer
)

// openSessionDB opens <cache>/sessions.db for d without scanning legacy
// directories or repairing/deleting an existing database file.
func openSessionDB(d sessionDirs, exclusive bool) (_ *sessionDB, retErr error) {
	if d.sessions == "" {
		return nil, errors.New("session store directory is empty")
	}
	cacheRoot := d.cacheRoot()
	if cacheRoot == "" {
		return nil, errors.New("session store cache root is empty")
	}
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create session cache root: %w", err)
	}
	dbPath := filepath.Join(cacheRoot, sessionDBName)
	if runtime.GOOS != "windows" {
		f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err == nil {
			if cerr := f.Close(); cerr != nil {
				return nil, cerr
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}

	sqlDB, err := sql.Open("sqlite", wssqlite.FileURI(dbPath)+"?_txlock=immediate")
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
	defer func() {
		if retErr != nil {
			_ = sqlDB.Close()
		}
	}()

	ctx := context.Background()
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	busyMS := sessionDBUnboundBusyMS
	if exclusive {
		busyMS = sessionDBExclusiveBusyMS
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", busyMS)); err != nil {
		return nil, err
	}
	if exclusive {
		// Set connection-local locking_mode=EXCLUSIVE before first WAL access
		// (classification reads sqlite_master) without modifying the file.
		if err := setSessionLockingExclusive(ctx, conn); err != nil {
			return nil, err
		}
	}

	// Inspect the schema read-only before any PRAGMA that modifies the header
	// so a newer-version file stays untouched.
	kind, err := classifySessionSchema(ctx, conn)
	if err != nil {
		return nil, err
	}
	if kind == sessionSchemaNewer {
		return nil, errSessionDBNewerSchema
	}

	var complete bool
	switch kind {
	case sessionSchemaEmpty:
		// Only probe existence on initial creation; never read directories here.
		legacyExists, err := legacyDirsExist(d)
		if err != nil {
			return nil, err
		}
		if err := ensureSessionAutoVacuum(ctx, conn); err != nil {
			return nil, err
		}
		if err := applySessionPragmas(ctx, conn, exclusive); err != nil {
			return nil, err
		}
		complete, err = initSessionSchema(ctx, conn, legacyExists)
		if err != nil {
			return nil, err
		}
		if exclusive {
			if err := claimSessionExclusiveLock(ctx, conn); err != nil {
				return nil, err
			}
		}
	case sessionSchemaCurrent:
		if err := applySessionPragmas(ctx, conn, exclusive); err != nil {
			return nil, err
		}
		if exclusive {
			if err := claimSessionExclusiveLock(ctx, conn); err != nil {
				return nil, err
			}
		}
		if err := upgradeSessionColumns(ctx, conn); err != nil {
			return nil, err
		}
		complete, err = readSessionImportComplete(ctx, conn)
		if err != nil {
			return nil, err
		}
	}

	sdb := &sessionDB{
		db:          sqlDB,
		dirs:        d,
		sidecarRoot: d.cacheRoot(),
	}
	sdb.complete.Store(complete)
	if exclusive {
		sdb.identity = make(map[string][]byte)
	}
	return sdb, nil
}

func (db *sessionDB) close() error {
	if db == nil || db.db == nil {
		return nil
	}
	db.gcProjects.reset()
	db.gcHistory.reset()
	if db.clearSidecarOnClose && db.sidecarCache != nil {
		db.sidecarCache.clear()
	}
	return db.db.Close()
}

// invalidateSidecar fences warm sidecar classifications for key. It may be
// called while db.mu is held; cache operations release their own lock before
// any SQL or filesystem work.
func (db *sessionDB) invalidateSidecar(key string) {
	sidecarGeneration(key).Add(1)
	if db != nil && db.sidecarCache != nil {
		db.sidecarCache.delete(sidecarCacheKey(db.sidecarRoot, key))
	}
}

// sessionAddedColumns lists, in creation order, the nullable columns added to
// version-1 databases after their first release. Older binaries name their
// columns explicitly, so an added column is invisible to them and the schema
// version stays 1.
var sessionAddedColumns = []struct{ name, alterSQL string }{
	{"board_sidecar", `ALTER TABLE sessions ADD COLUMN board_sidecar BLOB`},
	{"prepare_state", `ALTER TABLE sessions ADD COLUMN prepare_state BLOB`},
}

// upgradeSessionColumns adds any missing sessionAddedColumns to an existing
// version-1 database. The read-only fast path avoids taking a write
// transaction (BEGIN IMMEDIATE via _txlock=immediate) on every open once all
// columns exist; missing columns are rechecked inside one idempotent
// transaction before ALTER to cover a concurrent v1 upgrade race. The schema
// version, import cursor and completion marker are left untouched.
func upgradeSessionColumns(ctx context.Context, conn *sql.Conn) error {
	missing, err := missingSessionColumns(ctx, conn)
	if err != nil || len(missing) == 0 {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureSessionColumns(ctx, tx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// missingSessionColumns returns the ALTER statements for absent added columns.
func missingSessionColumns(ctx context.Context, q sessionDBQuerier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `PRAGMA table_info(sessions)`)
	if err != nil {
		return nil, err
	}
	present := make(map[string]bool)
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return nil, err
		}
		present[name] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	var missing []string
	for _, column := range sessionAddedColumns {
		if !present[column.name] {
			missing = append(missing, column.alterSQL)
		}
	}
	return missing, nil
}

func ensureSessionColumns(ctx context.Context, q sessionDBQuerier, exec sessionDBExecer) error {
	missing, err := missingSessionColumns(ctx, q)
	if err != nil {
		return err
	}
	for _, alterSQL := range missing {
		if _, err := exec.ExecContext(ctx, alterSQL); err != nil {
			return err
		}
	}
	return nil
}

type sessionDBQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func classifySessionSchema(ctx context.Context, q sessionDBQuerier) (sessionSchemaKind, error) {
	objects, err := sessionUserObjects(ctx, q)
	if err != nil {
		return 0, err
	}
	if len(objects) == 0 {
		return sessionSchemaEmpty, nil
	}
	if objects["session_meta"] != "table" {
		return 0, errors.New("sessions.db has unexpected schema: missing session_meta table")
	}
	var raw string
	err = q.QueryRowContext(ctx, `SELECT value FROM session_meta WHERE key = ?`, sessionMetaSchemaVersion).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("sessions.db missing schema_version")
	}
	if err != nil {
		return 0, err
	}
	version, perr := strconv.Atoi(raw)
	if perr != nil {
		return 0, fmt.Errorf("sessions.db invalid schema_version %q: %w", raw, perr)
	}
	if version > sessionDBSchemaVersion {
		return sessionSchemaNewer, fmt.Errorf("%w: got %d, supported %d", errSessionDBNewerSchema, version, sessionDBSchemaVersion)
	}
	if version < sessionDBSchemaVersion {
		return 0, fmt.Errorf("sessions.db unsupported schema_version %d (supported %d)", version, sessionDBSchemaVersion)
	}
	if objects["sessions"] != "table" {
		return 0, errors.New("sessions.db missing sessions table")
	}
	return sessionSchemaCurrent, nil
}

func sessionUserObjects(ctx context.Context, q sessionDBQuerier) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT type, name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite!_%' ESCAPE '!'`)
	if err != nil {
		return nil, err
	}
	objects := map[string]string{}
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		objects[name] = typ
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return objects, nil
}

func legacyDirsExist(d sessionDirs) (bool, error) {
	for _, dir := range []string{d.sessions, d.legacy} {
		if dir == "" {
			continue
		}
		_, err := wsstate.Stat(dir)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

func ensureSessionAutoVacuum(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, `PRAGMA auto_vacuum=INCREMENTAL`); err != nil {
		return err
	}
	var mode int
	if err := conn.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err != nil {
		return err
	}
	if mode != 2 {
		if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
			return err
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err != nil {
			return err
		}
		if mode != 2 {
			return fmt.Errorf("sessions.db auto_vacuum is %d, want 2", mode)
		}
	}
	return nil
}

func setSessionLockingExclusive(ctx context.Context, conn *sql.Conn) error {
	var lockMode string
	if err := conn.QueryRowContext(ctx, `PRAGMA locking_mode=EXCLUSIVE`).Scan(&lockMode); err != nil {
		return err
	}
	if !strings.EqualFold(lockMode, "exclusive") {
		return fmt.Errorf("sessions.db locking_mode is %q, not exclusive", lockMode)
	}
	return nil
}

func claimSessionExclusiveLock(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `ROLLBACK`); err != nil {
		return err
	}
	return nil
}

// applySessionPragmas keeps locking_mode=EXCLUSIVE ahead of journal_mode=WAL
// so an exclusive daemon handle retains its WAL index in memory without -shm.
func applySessionPragmas(ctx context.Context, conn *sql.Conn, exclusive bool) error {
	if exclusive {
		if err := setSessionLockingExclusive(ctx, conn); err != nil {
			return err
		}
	}
	var mode string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode=WAL`).Scan(&mode); err != nil {
		return err
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("sessions.db journal_mode is %q, not wal", mode)
	}
	for _, stmt := range []string{
		`PRAGMA synchronous=NORMAL`,
		fmt.Sprintf("PRAGMA journal_size_limit=%d", sessionDBJournalSizeLimit),
	} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func initSessionSchema(ctx context.Context, conn *sql.Conn, legacyExists bool) (bool, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	kind, err := classifySessionSchema(ctx, tx)
	if err != nil {
		return false, err
	}
	if kind == sessionSchemaNewer {
		return false, errSessionDBNewerSchema
	}
	var complete bool
	if kind == sessionSchemaCurrent {
		if err := ensureSessionColumns(ctx, tx, tx); err != nil {
			return false, err
		}
		complete, err = readSessionImportComplete(ctx, tx)
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return complete, nil
	}

	if _, err := tx.ExecContext(ctx, sessionSchemaSQL); err != nil {
		return false, err
	}
	complete = !legacyExists
	importCompleteVal := "0"
	if complete {
		importCompleteVal = "1"
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO session_meta (key, value) VALUES (?, ?), (?, ''), (?, ?)`,
		sessionMetaSchemaVersion, strconv.Itoa(sessionDBSchemaVersion),
		sessionMetaImportCursor,
		sessionMetaImportComplete, importCompleteVal,
	); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return complete, nil
}

func readSessionImportComplete(ctx context.Context, q sessionDBQuerier) (bool, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM session_meta WHERE key = ?`, sessionMetaImportComplete).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch raw {
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("sessions.db invalid %s value %q", sessionMetaImportComplete, raw)
	}
}

func canonicalSessionCacheRoot(cacheRoot string) (string, error) {
	if strings.TrimSpace(cacheRoot) == "" {
		return "", errors.New("session store cache root is empty")
	}
	return wsstate.CacheRoot(wsstate.Options{CacheHome: cacheRoot})
}

func canonicalSessionDirsRoot(d sessionDirs) (string, error) {
	if d.sessions == "" {
		return "", errors.New("session store directory is empty")
	}
	return canonicalSessionCacheRoot(d.cacheRoot())
}
