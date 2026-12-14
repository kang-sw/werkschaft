package wsrationalecache

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

const (
	// busyTimeoutMillis bounds how long one statement waits on another
	// handle's lock, so a query never stalls on a concurrent backfill chunk
	// for more than about two seconds before falling back to git.
	busyTimeoutMillis = 2000

	metaSchemaVersion = "schema_version"
	metaShallow       = "shallow_fingerprint"

	// maxCompleteTips bounds the per-HEAD fast-path hint table.
	maxCompleteTips = 256

	openRetryAttempts = 3
	openRetryDelay    = 25 * time.Millisecond
)

// errShallowChanged aborts a write whose caller read a shallow fingerprint
// that no longer matches the database (another handle invalidated it).
var errShallowChanged = errors.New("wsrationalecache: shallow boundary changed during sync")

// schemaDDL creates schema v1. commits holds raw immutable per-commit data
// only (3933); path_ids is the first-parent changed path list in git order,
// encoded as concatenated uvarint ids into paths. complete_tips is the per-HEAD
// known-complete hint (3932), valid only for its shallow fingerprint. leases
// holds the per-clone backfill lease row (3934).
var schemaDDL = []string{
	"CREATE TABLE IF NOT EXISTS paths (id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE)",
	"CREATE TABLE IF NOT EXISTS commits (oid TEXT PRIMARY KEY, author_date TEXT NOT NULL, committer_ts INTEGER NOT NULL, committer_tz TEXT NOT NULL, subject TEXT NOT NULL, body TEXT NOT NULL, path_ids BLOB NOT NULL)",
	"CREATE INDEX IF NOT EXISTS commits_committer_ts ON commits(committer_ts)",
	"CREATE TABLE IF NOT EXISTS complete_tips (head TEXT PRIMARY KEY, shallow TEXT NOT NULL, commit_count INTEGER NOT NULL, verified_at INTEGER NOT NULL)",
	"CREATE TABLE IF NOT EXISTS leases (name TEXT PRIMARY KEY, owner TEXT NOT NULL, expires_at INTEGER NOT NULL)",
}

// store is one open rationale-cache.db handle. SQLite coordinates writers
// across handles and processes (WAL, busy_timeout, BEGIN IMMEDIATE); writeMu
// only serializes this handle's writers. Never locking_mode=EXCLUSIVE: other
// worktrees' processes share the file.
type store struct {
	path    string
	db      *sql.DB
	writeMu sync.Mutex
}

// storeDSN applies busy_timeout and synchronous on every connection the pool
// opens, so a reconnect never silently drops them.
func storeDSN(path string) string {
	return wssqlite.FileURI(path) + fmt.Sprintf("?_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)", busyTimeoutMillis)
}

// openStore opens (creating when absent) <dir>/rationale-cache.db. The schema
// version is checked before journal_mode=WAL rewrites a rollback-mode header
// and rechecked inside the migration transaction.
func openStore(ctx context.Context, dir string) (*store, error) {
	if dir == "" {
		return nil, errors.New("wsrationalecache: empty project directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DBName)
	// Set the creation mode before SQLite opens the file. Do not pre-create
	// WAL sidecars: Windows must permit SQLite's concurrent shared handles.
	if runtime.GOOS != "windows" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", storeDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	s := &store{path: path, db: db}
	if err := s.init(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *store) init(ctx context.Context) error {
	version, err := readSchemaVersion(ctx, s.db)
	if err != nil {
		return fmt.Errorf("wsrationalecache: schema check: %w", err)
	}
	// auto_vacuum must precede the first table; on an existing database it is
	// a no-op. journal_mode=WAL persists in the file header.
	for _, stmt := range []string{"PRAGMA auto_vacuum=INCREMENTAL", "PRAGMA journal_mode=WAL"} {
		if err := retryBusy(ctx, func() error { _, err := s.db.ExecContext(ctx, stmt); return err }); err != nil {
			return fmt.Errorf("wsrationalecache: configure: %w", err)
		}
	}
	if version == SchemaVersion {
		return nil // current schema: opening writes nothing
	}
	if err := retryBusy(ctx, func() error { return s.migrate(ctx) }); err != nil {
		return fmt.Errorf("wsrationalecache: migrate: %w", err)
	}
	return nil
}

// readSchemaVersion returns the stored schema_version (0 when the database
// is new) and ErrNewerSchema when a newer binary wrote it.
func readSchemaVersion(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	var exists bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'meta')").Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", metaSchemaVersion).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	version, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid schema_version %q: %w", raw, err)
	}
	if version > SchemaVersion {
		return 0, fmt.Errorf("%w (%d, this binary reads %d)", ErrNewerSchema, version, SchemaVersion)
	}
	return version, nil
}

func (s *store) migrate(ctx context.Context) error {
	return s.write(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)"); err != nil {
			return err
		}
		version, err := readSchemaVersion(ctx, conn)
		if err != nil {
			return err
		}
		if version == SchemaVersion {
			return nil
		}
		for _, stmt := range schemaDDL {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		_, err = conn.ExecContext(ctx, "INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", metaSchemaVersion, strconv.Itoa(SchemaVersion))
		return err
	})
}

func (s *store) close() error { return s.db.Close() }

// write runs fn inside BEGIN IMMEDIATE on a pinned connection. Rollback uses
// a fresh context so a canceled caller never leaves the transaction open.
func (s *store) write(ctx context.Context, fn func(*sql.Conn) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := fn(conn); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

// read runs fn inside one deferred read transaction so every statement sees
// the same WAL snapshot.
func (s *store) read(ctx context.Context, fn func(*sql.Conn) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
	return fn(conn)
}

func metaValue(ctx context.Context, conn *sql.Conn, key string) (string, bool, error) {
	var v string
	err := conn.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// syncShallow makes the stored shallow fingerprint fp. When it differs, every
// commit, path, and complete tip is dropped in the same transaction: after a
// deepen or unshallow, the former boundary commits' --name-only lists change
// (a grafted root lists its whole tree). An unchanged fingerprint writes nothing.
func (s *store) syncShallow(ctx context.Context, fp string) error {
	var current string
	var found bool
	if err := s.read(ctx, func(conn *sql.Conn) error {
		var err error
		current, found, err = metaValue(ctx, conn, metaShallow)
		return err
	}); err != nil {
		return err
	}
	if found && current == fp {
		return nil
	}
	invalidated := false
	err := s.write(ctx, func(conn *sql.Conn) error {
		current, found, err := metaValue(ctx, conn, metaShallow)
		if err != nil {
			return err
		}
		if found && current == fp {
			return nil
		}
		for _, stmt := range []string{"DELETE FROM commits", "DELETE FROM paths", "DELETE FROM complete_tips"} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", metaShallow, fp); err != nil {
			return err
		}
		invalidated = found
		return nil
	})
	if err == nil && invalidated {
		// Return the freed pages; best effort and off the warm path.
		_, _ = s.db.ExecContext(ctx, "PRAGMA incremental_vacuum")
	}
	return err
}

// checkShallow reports whether the stored fingerprint is still fp inside a
// transaction.
func checkShallow(ctx context.Context, conn *sql.Conn, fp string) (bool, error) {
	current, found, err := metaValue(ctx, conn, metaShallow)
	return found && current == fp, err
}

// tipComplete reports whether head is a recorded complete tip for fp.
func (s *store) tipComplete(ctx context.Context, head, fp string) (bool, error) {
	var ok bool
	err := s.read(ctx, func(conn *sql.Conn) error {
		var err error
		ok, err = tipExists(ctx, conn, head, fp)
		return err
	})
	return ok, err
}

func tipExists(ctx context.Context, conn *sql.Conn, head, fp string) (bool, error) {
	var ok bool
	err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM complete_tips WHERE head = ? AND shallow = ?)", head, fp).Scan(&ok)
	return ok, err
}

// missing returns the OIDs of order absent from the cache, in order's
// (rev-list, newest-first) order. It reads only the OID index.
func (s *store) missing(ctx context.Context, order []string) ([]string, error) {
	var found []bool
	err := s.read(ctx, func(conn *sql.Conn) error {
		var err error
		found, _, err = presentOIDs(ctx, conn, order)
		return err
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for i, ok := range found {
		if !ok {
			out = append(out, order[i])
		}
	}
	return out, nil
}

// presentOIDs marks which of order's OIDs the snapshot holds.
func presentOIDs(ctx context.Context, conn *sql.Conn, order []string) (found []bool, count int, err error) {
	pos := orderIndex(order)
	found = make([]bool, len(order))
	rows, err := conn.QueryContext(ctx, "SELECT oid FROM commits")
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var oid string
	for rows.Next() {
		if err := rows.Scan(&oid); err != nil {
			return nil, 0, err
		}
		if i, ok := pos[oid]; ok && !found[i] {
			found[i] = true
			count++
		}
	}
	return found, count, rows.Err()
}

func orderIndex(order []string) map[string]int {
	pos := make(map[string]int, len(order))
	for i, oid := range order {
		pos[oid] = i
	}
	return pos
}

// fetchAndInsert feeds oids to `git log --no-walk=sorted --stdin` (never argv:
// the Windows command line caps near 32 KB) in one git process, parses the
// records, and commits every chunk commits in its own write transaction, so
// progress survives cancellation. fp is the shallow fingerprint the caller
// synced; a chunk aborts with errShallowChanged if another handle changed it.
func (s *store) fetchAndInsert(ctx context.Context, runner wsgit.StdinStreamRunner, root, fp string, oids []string, chunk int) error {
	if len(oids) == 0 {
		return nil
	}
	if chunk <= 0 {
		chunk = defaultChunkSize
	}
	var input strings.Builder
	input.Grow(len(oids) * (len(oids[0]) + 1))
	for _, oid := range oids {
		input.WriteString(oid)
		input.WriteByte('\n')
	}
	args := append([]string{"log", "--no-walk=sorted", "--stdin"}, wsrationale.CommitLogArgs()...)
	batch := make([]wsrationale.Commit, 0, min(chunk, len(oids)))
	err := runner.StreamGitStdin(ctx, root, strings.NewReader(input.String()), func(rd io.Reader) error {
		return wsrationale.ParseCommitLog(rd, func(c wsrationale.Commit) error {
			batch = append(batch, c)
			if len(batch) < chunk {
				return nil
			}
			err := s.insert(ctx, fp, batch)
			batch = batch[:0]
			return err
		})
	}, args...)
	if err != nil {
		return err
	}
	return s.insert(ctx, fp, batch)
}

// insert writes one chunk. Rows are immutable per OID (given the shallow
// fingerprint), so INSERT OR IGNORE is an idempotent upsert that concurrent
// worktrees never conflict on and that rewrites nothing already present.
func (s *store) insert(ctx context.Context, fp string, batch []wsrationale.Commit) error {
	if len(batch) == 0 {
		return nil
	}
	return s.write(ctx, func(conn *sql.Conn) error {
		if ok, err := checkShallow(ctx, conn, fp); err != nil {
			return err
		} else if !ok {
			return errShallowChanged
		}
		selPath, err := conn.PrepareContext(ctx, "SELECT id FROM paths WHERE path = ?")
		if err != nil {
			return err
		}
		defer selPath.Close()
		insPath, err := conn.PrepareContext(ctx, "INSERT INTO paths(path) VALUES(?)")
		if err != nil {
			return err
		}
		defer insPath.Close()
		insCommit, err := conn.PrepareContext(ctx, "INSERT OR IGNORE INTO commits(oid, author_date, committer_ts, committer_tz, subject, body, path_ids) VALUES(?, ?, ?, ?, ?, ?, ?)")
		if err != nil {
			return err
		}
		defer insCommit.Close()
		ids := map[string]int64{}
		var enc []byte
		for _, c := range batch {
			enc = enc[:0]
			for _, p := range c.Paths {
				id, ok := ids[p]
				if !ok {
					err := selPath.QueryRowContext(ctx, p).Scan(&id)
					if errors.Is(err, sql.ErrNoRows) {
						res, insErr := insPath.ExecContext(ctx, p)
						if insErr != nil {
							return insErr
						}
						id, err = res.LastInsertId()
					}
					if err != nil {
						return err
					}
					ids[p] = id
				}
				enc = binary.AppendUvarint(enc, uint64(id))
			}
			if _, err := insCommit.ExecContext(ctx, c.Hash, c.Date, c.CommitterUnix, c.CommitterTZ, c.Subject, c.Body, append([]byte{}, enc...)); err != nil {
				return err
			}
		}
		return nil
	})
}

// load returns the cached commits of order (rev-list order) whose committer
// timestamp is >= sinceUnix (all when sinceUnix <= 0), from one snapshot.
// viaTip says head was a known-complete tip: completeness is then trusted
// from the tip row (rows are only deleted together with every tip) and
// rechecked only for unfiltered loads. Otherwise every OID of order must be
// present in the snapshot. ok=false means not servable now.
func (s *store) load(ctx context.Context, order []string, head, fp string, viaTip bool, sinceUnix int64) (out []wsrationale.Commit, ok bool, err error) {
	err = s.read(ctx, func(conn *sql.Conn) error {
		if same, err := checkShallow(ctx, conn, fp); err != nil || !same {
			return err
		}
		if viaTip {
			if exists, err := tipExists(ctx, conn, head, fp); err != nil || !exists {
				return err
			}
		} else {
			_, count, err := presentOIDs(ctx, conn, order)
			if err != nil || count != len(order) {
				return err
			}
		}
		dict, err := loadPaths(ctx, conn)
		if err != nil {
			return err
		}
		pos := orderIndex(order)
		slots := make([]wsrationale.Commit, len(order))
		filled := make([]bool, len(order))
		query := "SELECT oid, author_date, committer_ts, committer_tz, subject, body, path_ids FROM commits"
		var args []any
		if sinceUnix > 0 {
			query += " WHERE committer_ts >= ?"
			args = append(args, sinceUnix)
		}
		rows, err := conn.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c wsrationale.Commit
			var ids []byte
			if err := rows.Scan(&c.Hash, &c.Date, &c.CommitterUnix, &c.CommitterTZ, &c.Subject, &c.Body, &ids); err != nil {
				return err
			}
			i, wanted := pos[c.Hash]
			if !wanted {
				continue // reachable only from another worktree's HEAD
			}
			if c.Paths, err = decodePaths(ids, dict); err != nil {
				return err
			}
			slots[i], filled[i] = c, true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out = make([]wsrationale.Commit, 0, len(order))
		for i := range slots {
			if filled[i] {
				out = append(out, slots[i])
			} else if sinceUnix <= 0 {
				out = nil
				return nil // a row vanished: not servable
			}
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return nil, false, err
	}
	return out, true, nil
}

func loadPaths(ctx context.Context, conn *sql.Conn) (map[uint64]string, error) {
	rows, err := conn.QueryContext(ctx, "SELECT id, path FROM paths")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dict := map[uint64]string{}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		dict[uint64(id)] = p
	}
	return dict, rows.Err()
}

func decodePaths(ids []byte, dict map[uint64]string) ([]string, error) {
	var out []string
	for len(ids) > 0 {
		id, n := binary.Uvarint(ids)
		if n <= 0 {
			return nil, errors.New("wsrationalecache: corrupt path_ids")
		}
		p, ok := dict[id]
		if !ok {
			return nil, fmt.Errorf("wsrationalecache: unknown path id %d", id)
		}
		out = append(out, p)
		ids = ids[n:]
	}
	return out, nil
}

// recordTip marks head complete for fp and keeps only the newest
// maxCompleteTips hints. It writes nothing when fp went stale.
func (s *store) recordTip(ctx context.Context, head, fp string, count int, now time.Time) error {
	return s.write(ctx, func(conn *sql.Conn) error {
		if ok, err := checkShallow(ctx, conn, fp); err != nil || !ok {
			return err
		}
		if _, err := conn.ExecContext(ctx, "INSERT OR REPLACE INTO complete_tips(head, shallow, commit_count, verified_at) VALUES(?, ?, ?, ?)", head, fp, count, now.Unix()); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "DELETE FROM complete_tips WHERE head IN (SELECT head FROM complete_tips ORDER BY verified_at DESC, head LIMIT -1 OFFSET ?)", maxCompleteTips)
		return err
	})
}

// dropTip forgets a tip whose rows turned out incomplete.
func (s *store) dropTip(ctx context.Context, head string) error {
	return s.write(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, "DELETE FROM complete_tips WHERE head = ?", head)
		return err
	})
}

// retryBusy retries open-time steps a few times when another handle holds a
// lock past busy_timeout (for example two processes creating the file).
func retryBusy(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < openRetryAttempts; attempt++ {
		if err = fn(); !isBusy(err) {
			return err
		}
		timer := time.NewTimer(openRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		primary := se.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}
