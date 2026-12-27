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
	"slices"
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

	// maxOpenConns lets WAL readers (concurrent queries) proceed while one
	// backfill chunk holds a write transaction on another connection.
	// The writer gate admits one writer per store. Four covers one writer,
	// a few concurrent worktree queries, and a lease renewal without letting
	// a burst open unbounded file handles (Windows scans each). Two idle
	// connections keep the common writer+reader pair warm.
	maxOpenConns = 4
	maxIdleConns = 2

	// pathBatch bounds one path ID or commit OID lookup below SQLite's legacy
	// 999-variable limit.
	pathBatch = 500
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
	"CREATE TABLE IF NOT EXISTS commits (oid TEXT PRIMARY KEY, parent_count INTEGER NOT NULL, author_date TEXT NOT NULL, committer_ts INTEGER NOT NULL, committer_tz TEXT NOT NULL, subject TEXT NOT NULL, body TEXT NOT NULL, path_ids BLOB NOT NULL)",
	"CREATE INDEX IF NOT EXISTS commits_committer_ts ON commits(committer_ts)",
	"CREATE TABLE IF NOT EXISTS complete_tips (head TEXT PRIMARY KEY, shallow TEXT NOT NULL, commit_count INTEGER NOT NULL, verified_at INTEGER NOT NULL)",
	"CREATE TABLE IF NOT EXISTS leases (name TEXT PRIMARY KEY, owner TEXT NOT NULL, expires_at INTEGER NOT NULL)",
}

// store is one open rationale-cache-v3.db handle. SQLite coordinates writers
// across handles and processes (WAL, busy_timeout, BEGIN IMMEDIATE).
// Never use locking_mode=EXCLUSIVE as other worktrees share the file.
type store struct {
	path   string
	db     *sql.DB
	writer writerGate
}

type writeMode uint8

const (
	writerIdle writeMode = iota
	writeAuxiliary
	writeInline
	writeMaintenance
)

var errMaintenanceBusy = errors.New("wsrationalecache: maintenance insert in progress")

// writerGate serializes write transactions on one store. mu protects only
// admission, so a waiter can observe the owner without waiting for SQLite.
type writerGate struct {
	mu       sync.Mutex
	owner    writeMode
	released chan struct{} // allocated on first contention with this owner
}

func (g *writerGate) acquire(ctx context.Context, mode writeMode) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		g.mu.Lock()
		if g.owner == writerIdle {
			g.owner = mode
			g.mu.Unlock()
			if err := ctx.Err(); err != nil {
				g.release()
				return err
			}
			return nil
		}
		if mode == writeInline && g.owner == writeMaintenance {
			g.mu.Unlock()
			return errMaintenanceBusy
		}
		if g.released == nil {
			g.released = make(chan struct{})
		}
		released := g.released
		g.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-released:
			// Recheck the owner. Maintenance may have acquired the gate
			// while an inline flush was waiting for another inline flush.
		}
	}
}

func (g *writerGate) release() {
	g.mu.Lock()
	g.owner = writerIdle
	if g.released != nil {
		close(g.released)
		g.released = nil
	}
	g.mu.Unlock()
}

// storeDSN applies busy_timeout, synchronous, and journal_size_limit on every
// connection the pool opens, so a reconnect never silently drops them.
// journal_size_limit truncates the -wal file after a checkpoint that a reader
// pinned past the autocheckpoint mark (sibling stores use the same 64 MiB).
func storeDSN(path string) string {
	return wssqlite.FileURI(path) + fmt.Sprintf("?_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(67108864)", busyTimeoutMillis)
}

// openStore opens (creating when absent) <dir>/rationale-cache-v3.db. The schema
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
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	s := &store{path: path, db: db}
	if err := s.init(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// init runs on one pinned connection: auto_vacuum is connection state until
// the first table creates the file's header, so the pragma, the WAL switch,
// and the migration must share a connection now that the pool holds several.
func (s *store) init(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	version, err := readSchemaVersion(ctx, conn)
	if err != nil {
		return fmt.Errorf("wsrationalecache: schema check: %w", err)
	}
	// auto_vacuum must precede the first table; on an existing database it is
	// a no-op. journal_mode=WAL persists in the file header.
	for _, stmt := range []string{"PRAGMA auto_vacuum=INCREMENTAL", "PRAGMA journal_mode=WAL"} {
		if err := retryBusy(ctx, func() error { _, err := conn.ExecContext(ctx, stmt); return err }); err != nil {
			return fmt.Errorf("wsrationalecache: configure: %w", err)
		}
	}
	if version == SchemaVersion {
		return nil // current schema: opening writes nothing
	}
	if err := retryBusy(ctx, func() error { return s.migrate(ctx, conn) }); err != nil {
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

func (s *store) migrate(ctx context.Context, conn *sql.Conn) error {
	if err := s.writer.acquire(ctx, writeAuxiliary); err != nil {
		return err
	}
	defer s.writer.release()
	return writeTx(ctx, conn, func(conn *sql.Conn) error {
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

func (s *store) write(ctx context.Context, fn func(*sql.Conn) error) error {
	return s.writeWithMode(ctx, writeAuxiliary, fn)
}

// writeWithMode runs fn inside BEGIN IMMEDIATE on a pinned connection.
// Readers use other pooled connections and see the last committed WAL snapshot.
func (s *store) writeWithMode(ctx context.Context, mode writeMode, fn func(*sql.Conn) error) error {
	if err := s.writer.acquire(ctx, mode); err != nil {
		return err
	}
	defer s.writer.release()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return writeTx(ctx, conn, fn)
}

// writeTx runs fn inside BEGIN IMMEDIATE on conn with the writer gate held.
// Rollback uses a fresh context so a canceled caller never leaves the
// transaction open.
func writeTx(ctx context.Context, conn *sql.Conn, fn func(*sql.Conn) error) error {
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
// (rev-list, newest-first) order. pos is orderIndex(order), built once by the
// caller. It reads only the OID index.
func (s *store) missing(ctx context.Context, order []string, pos map[string]int) ([]string, error) {
	found := make([]bool, len(order))
	err := s.read(ctx, func(conn *sql.Conn) error {
		return scanOIDs(ctx, conn, pos, func(oid []byte) {
			found[pos[string(oid)]] = true
		})
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for i, ok := range found {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if !ok {
			out = append(out, order[i])
		}
	}
	return out, nil
}

// countPresent counts the snapshot's rows whose OID is in pos (OID is the
// primary key, so each counts once).
func countPresent(ctx context.Context, conn *sql.Conn, pos map[string]int) (int, error) {
	n := 0
	err := scanOIDs(ctx, conn, pos, func([]byte) { n++ })
	return n, err
}

// windowSQL looks up a nonempty batch by schema v1's TEXT PRIMARY KEY.
// Pin that index so a selective date estimate cannot switch the query to a
// committer_ts range scan across other worktrees.
func windowSQL(columns string, n int, filter bool) string {
	q := "SELECT " + columns + " FROM commits INDEXED BY sqlite_autoindex_commits_1 WHERE oid IN (?" + strings.Repeat(",?", n-1) + ")"
	if filter {
		q += " AND committer_ts >= ?"
	}
	return q
}

// scanOIDs probes each distinct window OID once. The caller's transaction
// covers all batches, including when recordTip rechecks coverage.
func scanOIDs(ctx context.Context, conn *sql.Conn, pos map[string]int, fn func([]byte)) error {
	args := make([]any, 0, min(pathBatch, len(pos)))
	for oid := range pos {
		if len(args)%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		args = append(args, oid)
		if len(args) == pathBatch {
			if err := scanOIDBatch(ctx, conn, args, fn); err != nil {
				return err
			}
			args = args[:0]
		}
	}
	if len(args) > 0 {
		return scanOIDBatch(ctx, conn, args, fn)
	}
	return nil
}

// The OID bytes are valid only during fn.
func scanOIDBatch(ctx context.Context, conn *sql.Conn, args []any, fn func([]byte)) error {
	rows, err := conn.QueryContext(ctx, windowSQL("oid", len(args), false), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var oid sql.RawBytes
	for row := 0; rows.Next(); row++ {
		if row%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if err := rows.Scan(&oid); err != nil {
			return err
		}
		fn(oid)
	}
	return rows.Err()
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
// synced. A chunk aborts with errShallowChanged if another handle changed it,
// errResetBusy during reset, or ErrRepoTooLarge after terminal cleanup.
// Inline chunks also yield to a maintenance insert with errMaintenanceBusy.
func (m *Manager) fetchAndInsert(ctx context.Context, h *handle, mode writeMode, runner wsgit.StdinStreamRunner, root, fp string, oids []string, chunk int) error {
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
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		return m.withInsertGate(ctx, h, func() error {
			return h.st.insertWithMode(ctx, mode, fp, batch)
		})
	}
	err := runner.StreamGitStdin(ctx, root, strings.NewReader(input.String()), func(rd io.Reader) error {
		return wsrationale.ParseCommitLog(rd, func(c wsrationale.Commit) error {
			batch = append(batch, c)
			if len(batch) < chunk {
				return nil
			}
			err := flush()
			batch = batch[:0]
			return err
		})
	}, args...)
	if err != nil {
		return err
	}
	return flush()
}

func (s *store) insert(ctx context.Context, fp string, batch []wsrationale.Commit) error {
	return s.insertWithMode(ctx, writeAuxiliary, fp, batch)
}

// insertWithMode writes one chunk. Rows are immutable per OID (given the
// shallow fingerprint), so concurrent worktrees can use INSERT OR IGNORE
// without rewriting existing rows.
func (s *store) insertWithMode(ctx context.Context, mode writeMode, fp string, batch []wsrationale.Commit) error {
	if len(batch) == 0 {
		return nil
	}
	return s.writeWithMode(ctx, mode, func(conn *sql.Conn) error {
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
		insCommit, err := conn.PrepareContext(ctx, "INSERT OR IGNORE INTO commits(oid, parent_count, author_date, committer_ts, committer_tz, subject, body, path_ids) VALUES(?, ?, ?, ?, ?, ?, ?, ?)")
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
			if _, err := insCommit.ExecContext(ctx, c.Hash, c.ParentCount, c.Date, c.CommitterUnix, c.CommitterTZ, c.Subject, c.Body, append([]byte{}, enc...)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Both bounds trigger Git fallback without invalidating a complete tip.
var (
	errLoadBound = errors.New("wsrationalecache: decoded payload limit exceeded")
	errPageBound = errors.New("wsrationalecache: live page limit exceeded")
)

type loadBudget struct {
	maxBytes, bytes int64
}

func (b *loadBudget) add(n int64) error {
	b.bytes += n
	if b.maxBytes > 0 && b.bytes > b.maxBytes {
		return errLoadBound
	}
	return nil
}

func (b *loadBudget) row(c wsrationale.Commit, ids []byte) error {
	return b.add(int64(len(c.Hash)+len(c.Date)+len(c.CommitterTZ)+len(c.Subject)+len(c.Body)+len(ids)) + 8)
}

// load returns the cached commits of st.order (rev-list order) from one
// snapshot: all of them, or with filter only those whose committer timestamp
// is >= sinceUnix. st.complete says st.head was a known-complete tip:
// completeness is then trusted from the tip row (rows are only deleted together
// with every tip). Otherwise every OID of st.order must be present in the
// snapshot. The unfiltered load verifies the result count, so only a
// filtered load probes the OID index for it. Only gaps return false with
// a nil error. Budget refusals retain their distinct sentinels.
func (s *store) load(ctx context.Context, st headState, filter bool, sinceUnix int64) (out []wsrationale.Commit, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	budget := &loadBudget{maxBytes: st.maxDBBytes}
	err = s.read(ctx, func(conn *sql.Conn) error {
		if st.maxDBBytes > 0 {
			live, _, err := snapshotPageBytes(ctx, conn)
			if err != nil {
				return err
			}
			if live > st.maxDBBytes {
				return errPageBound
			}
		}
		if st.truncatedAt > 0 && len(st.order) == 0 {
			return nil
		}
		if same, err := checkShallow(ctx, conn, st.fp); err != nil || !same {
			return err
		}
		if st.complete {
			if exists, err := tipExists(ctx, conn, st.head, st.fp); err != nil || !exists {
				return err
			}
		}
		if !filter {
			var err error
			out, ok, err = loadAll(ctx, conn, st.order, st.pos, budget)
			return err
		}
		if !st.complete {
			n, err := countPresent(ctx, conn, st.pos)
			if err != nil || n != len(st.order) {
				return err
			}
		}
		var err error
		if out, err = loadSince(ctx, conn, st.order, st.pos, sinceUnix, budget); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return nil, false, err
	}
	return out, true, nil
}

// loadByOIDs returns the commits of oids, in that order, from one snapshot.
// pos is orderIndex(oids) without duplicates. ok is false with a nil error
// when the shallow fingerprint is not fp or any OID is absent. Budget
// refusals retain their distinct sentinels.
func (s *store) loadByOIDs(ctx context.Context, fp string, oids []string, pos map[string]int, maxDBBytes int64) (out []wsrationale.Commit, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	err = s.read(ctx, func(conn *sql.Conn) error {
		if maxDBBytes > 0 {
			live, _, err := snapshotPageBytes(ctx, conn)
			if err != nil {
				return err
			}
			if live > maxDBBytes {
				return errPageBound
			}
		}
		if same, err := checkShallow(ctx, conn, fp); err != nil || !same {
			return err
		}
		var err error
		out, ok, err = loadAll(ctx, conn, oids, pos, &loadBudget{maxBytes: maxDBBytes})
		return err
	})
	if err != nil || !ok {
		return nil, false, err
	}
	return out, true, nil
}

const commitColumns = "oid, parent_count, author_date, committer_ts, committer_tz, subject, body, path_ids"

// scanCommits streams commit rows; ids is the raw path_ids blob (a copy).
func scanCommits(ctx context.Context, conn *sql.Conn, query string, args []any, fn func(c wsrationale.Commit, ids []byte) error) error {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for row := 0; rows.Next(); row++ {
		if row%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var c wsrationale.Commit
		var ids []byte
		if err := rows.Scan(&c.Hash, &c.ParentCount, &c.Date, &c.CommitterUnix, &c.CommitterTZ, &c.Subject, &c.Body, &ids); err != nil {
			return err
		}
		if err := fn(c, ids); err != nil {
			return err
		}
	}
	return rows.Err()
}

// loadAll proves coverage from the payload rows themselves.
func loadAll(ctx context.Context, conn *sql.Conn, order []string, pos map[string]int, budget *loadBudget) ([]wsrationale.Commit, bool, error) {
	out, err := loadWindow(ctx, conn, order, pos, false, 0, budget)
	if err != nil || len(out) != len(order) {
		return nil, false, err
	}
	return out, true, nil
}

func loadSince(ctx context.Context, conn *sql.Conn, order []string, pos map[string]int, sinceUnix int64, budget *loadBudget) ([]wsrationale.Commit, error) {
	return loadWindow(ctx, conn, order, pos, true, sinceUnix, budget)
}

type matchedRow struct {
	c   wsrationale.Commit
	ids []byte
}

// loadWindow visits consecutive rev-list batches, so only the current batch
// needs ordering and pending path blobs. Reuse resolved paths across batches.
func loadWindow(ctx context.Context, conn *sql.Conn, order []string, pos map[string]int, filter bool, sinceUnix int64, budget *loadBudget) ([]wsrationale.Commit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A repeated OID could otherwise point into a different batch.
	if len(pos) != len(order) {
		return nil, errors.New("wsrationalecache: duplicate rev-list OID")
	}
	capacity := 0
	if !filter {
		capacity = len(order)
	}
	out := make([]wsrationale.Commit, 0, capacity)
	dict := map[uint64]string{}
	matched := make([]matchedRow, min(pathBatch, len(order)))
	args := make([]any, 0, len(matched)+1)
	base := 0
	for batch := range slices.Chunk(order, pathBatch) {
		matched = matched[:len(batch)]
		args = args[:0]
		for i, oid := range batch {
			if i%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			args = append(args, oid)
		}
		if filter {
			args = append(args, sinceUnix)
		}
		query := windowSQL(commitColumns, len(batch), filter)
		err := scanCommits(ctx, conn, query, args, func(c wsrationale.Commit, ids []byte) error {
			if err := budget.row(c, ids); err != nil {
				return err
			}
			matched[pos[c.Hash]-base] = matchedRow{c: c, ids: ids}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := matchedPaths(ctx, conn, matched, dict, budget); err != nil {
			return nil, err
		}
		for k, r := range matched {
			if k%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			if r.c.Hash == "" {
				continue // filtered out or absent
			}
			if r.c.Paths, err = decodePaths(ctx, r.ids, dict, budget); err != nil {
				return nil, err
			}
			out = append(out, r.c)
		}
		clear(matched)
		base += len(batch)
	}
	return out, nil
}

// matchedPaths only resolves IDs referenced by this window. Even an
// unfiltered window may be a small fraction of the clone's path dictionary.
func matchedPaths(ctx context.Context, conn *sql.Conn, matched []matchedRow, dict map[uint64]string, budget *loadBudget) error {
	var want []uint64
	for k, r := range matched {
		if k%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for ids, k := r.ids, 0; len(ids) > 0; k++ {
			if k%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			id, n := binary.Uvarint(ids)
			if n <= 0 {
				return errors.New("wsrationalecache: corrupt path_ids")
			}
			ids = ids[n:]
			if _, seen := dict[id]; !seen {
				if err := budget.add(8); err != nil {
					return err
				}
				dict[id] = ""
				want = append(want, id)
			}
		}
	}
	args := make([]any, 0, min(pathBatch, len(want)))
	for batch := range slices.Chunk(want, pathBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		args = args[:0]
		// Remove the deduplication markers before reading so decodePaths
		// still reports any missing ID.
		for _, id := range batch {
			delete(dict, id)
			args = append(args, int64(id))
		}
		q := "SELECT id, path FROM paths WHERE id IN (?" + strings.Repeat(",?", len(batch)-1) + ")"
		if err := readPaths(ctx, conn, budget, dict, q, args...); err != nil {
			return err
		}
	}
	return nil
}

func readPaths(ctx context.Context, conn *sql.Conn, budget *loadBudget, dict map[uint64]string, query string, args ...any) error {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for row := 0; rows.Next(); row++ {
		if row%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return err
		}
		if err := budget.add(int64(len(p)) + 8); err != nil {
			return err
		}
		dict[uint64(id)] = p
	}
	return rows.Err()
}

func decodePaths(ctx context.Context, ids []byte, dict map[uint64]string, budget *loadBudget) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Each uvarint ends at its one byte below 0x80.
	count := 0
	for _, b := range ids {
		if b < 0x80 {
			count++
		}
	}
	out := make([]string, 0, count)
	for k := 0; len(ids) > 0; k++ {
		if k%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if err := budget.add(8); err != nil {
			return nil, err
		}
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
// maxCompleteTips hints. It writes nothing when fp went stale or when any
// commit in pos is missing from the write transaction's snapshot (for example
// if a concurrent trim deleted rows before this write began).
func (s *store) recordTip(ctx context.Context, head, fp string, pos map[string]int, now time.Time) error {
	return s.write(ctx, func(conn *sql.Conn) error {
		if ok, err := checkShallow(ctx, conn, fp); err != nil || !ok {
			return err
		}
		n, err := countPresent(ctx, conn, pos)
		if err != nil {
			return err
		}
		if n != len(pos) {
			return nil
		}
		if _, err := conn.ExecContext(ctx, "INSERT OR REPLACE INTO complete_tips(head, shallow, commit_count, verified_at) VALUES(?, ?, ?, ?)", head, fp, len(pos), now.Unix()); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, "DELETE FROM complete_tips WHERE head IN (SELECT head FROM complete_tips ORDER BY verified_at DESC, head LIMIT -1 OFFSET ?)", maxCompleteTips)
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
