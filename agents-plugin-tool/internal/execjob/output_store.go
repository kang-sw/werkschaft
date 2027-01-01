package execjob

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const hostedExecOutputName = "exec-output.db"

// ColdStoreOptions supplies a clock and optional diagnostic sink.
type ColdStoreOptions struct {
	Now  func() time.Time
	Logf func(format string, args ...any)
}

// SQLiteColdOutputStore holds one persistent connection for lazy cold history.
type SQLiteColdOutputStore struct {
	mu     sync.Mutex
	db     *sql.DB
	path   string
	opts   ColdStoreOptions
	closed bool

	coldBytes      atomic.Int64
	coldBytesValid bool // Protected by mu after open; false keeps the zero fallback.
}

var _ ColdOutputStore = (*SQLiteColdOutputStore)(nil)
var _ coldOutputInventory = (*SQLiteColdOutputStore)(nil)

const coldMetaColumns = `job_id, start_byte, first_byte, end_byte, out_start, out_end, err_start, err_end, line_start, line_count, out_line_start, out_line_count, err_line_start, err_line_count, jumps, pinned_head, created_at, last_access_at, compressed_size, size`
const coldSchema = `CREATE TABLE IF NOT EXISTS exec_output_chunks (
 job_id TEXT NOT NULL, start_byte INTEGER NOT NULL,
 first_byte INTEGER NOT NULL, end_byte INTEGER NOT NULL,
 out_start INTEGER NOT NULL, out_end INTEGER NOT NULL,
 err_start INTEGER NOT NULL, err_end INTEGER NOT NULL,
 line_start INTEGER NOT NULL, line_count INTEGER NOT NULL,
 out_line_start INTEGER NOT NULL, out_line_count INTEGER NOT NULL,
 err_line_start INTEGER NOT NULL, err_line_count INTEGER NOT NULL,
 jumps BLOB, pinned_head INTEGER NOT NULL, created_at INTEGER NOT NULL,
 last_access_at INTEGER NOT NULL, compressed_size INTEGER NOT NULL,
 size INTEGER NOT NULL, payload BLOB NOT NULL, PRIMARY KEY(job_id,start_byte))`

// OpenColdOutputStore refuses newer schemas before any write. Only confirmed
// corruption permits quarantine; ordinary I/O and lock failures preserve history.
func OpenColdOutputStore(path string, opts ColdStoreOptions) (*SQLiteColdOutputStore, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		db, err := openColdDB(path)
		if err == nil {
			s := &SQLiteColdOutputStore{db: db, path: path, opts: opts}
			// Seed before a writer can enqueue restored-output deletions.
			s.seedColdBytes()
			return s, nil
		}
		var se *sqlite.Error
		corrupt := errors.As(err, &se) && (se.Code()&255 == sqlite3.SQLITE_CORRUPT || se.Code()&255 == sqlite3.SQLITE_NOTADB)
		if !corrupt || attempt != 0 {
			return nil, err
		}
		if err := quarantineColdDB(path); err != nil {
			return nil, err
		}
		opts.Logf("quarantined corrupt cold output store %s", path)
	}
	return nil, fmt.Errorf("cold output store recreation failed")
}
func openColdDB(path string) (_ *sql.DB, err error) {
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	ctx := context.Background()
	var version int
	if err = hostedSQLiteRetry(ctx, func() error { return db.QueryRow(`PRAGMA user_version`).Scan(&version) }); err != nil {
		return nil, err
	}
	if version > 1 {
		return nil, fmt.Errorf("cold output schema %d is newer than 1", version)
	}
	for _, stmt := range []string{`PRAGMA auto_vacuum=INCREMENTAL`, `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=NORMAL`, `PRAGMA busy_timeout=5000`, `PRAGMA journal_size_limit=67108864`} {
		if err = hostedSQLiteRetry(ctx, func() error { _, e := db.Exec(stmt); return e }); err != nil {
			return nil, err
		}
	}
	if version == 0 {
		err = hostedSQLiteRetry(ctx, func() error {
			tx, e := db.Begin()
			if e != nil {
				return e
			}
			defer tx.Rollback()
			if _, e = tx.Exec(coldSchema); e != nil {
				return e
			}
			if _, e = tx.Exec(`PRAGMA user_version=1`); e != nil {
				return e
			}
			return tx.Commit()
		})
		if err != nil {
			return nil, err
		}
	}
	// Force a schema read while corruption recovery is still available.
	var count int
	err = db.QueryRow(`SELECT count(*) FROM pragma_table_info('exec_output_chunks')`).Scan(&count)
	if err != nil {
		return nil, err
	}
	if count != 21 {
		return nil, fmt.Errorf("invalid cold output schema: %d columns", count)
	}
	return db, nil
}
func quarantineColdDB(path string) error {
	// Clear old quarantine sidecars first, then move this generation's sidecars
	// before its main file. Never reopen a new DB beside an old WAL.
	for _, suffix := range []string{"-wal", "-shm", ""} {
		dst := path + ".corrupt" + suffix
		if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(path+suffix, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
func (s *SQLiteColdOutputStore) transaction(fn func(*sql.Tx, *coldByteDelta) error) error {
	if s.closed {
		return ErrHostedStoreClosed
	}
	return hostedSQLiteRetry(context.Background(), func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Each retry starts over; rolled-back mutations must never be published.
		delta := coldByteDelta{valid: s.coldBytesValid}
		if err := fn(tx, &delta); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.publishColdBytes(delta)
		return nil
	})
}
func (s *SQLiteColdOutputStore) PutChunks(chunks []ColdChunk) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		now := s.opts.Now().UnixMilli()
		columns := strings.Split(coldMetaColumns+", payload", ", ")
		updates := make([]string, 0, len(columns))
		for _, c := range columns {
			if c != "job_id" && c != "start_byte" && c != "created_at" {
				updates = append(updates, c+"=excluded."+c)
			}
		}
		query := `INSERT INTO exec_output_chunks (` + coldMetaColumns + `, payload) VALUES (` + strings.TrimSuffix(strings.Repeat("?,", 21), ",") + `) ON CONFLICT(job_id,start_byte) DO UPDATE SET ` + strings.Join(updates, ",")
		for _, c := range chunks {
			payload, err := encodeChunkPayload(c.Records)
			if err != nil {
				return err
			}
			m := c.Meta
			if m.CreatedAt == 0 {
				m.CreatedAt = now
			}
			delta.bytes += m.Size - delta.size(tx, `job_id=? AND start_byte=?`, m.Job, m.Start)
			_, err = tx.Exec(query, m.Job, m.Start, m.First[0], m.End[0], m.First[1], m.End[1], m.First[2], m.End[2], m.LineStart[0], m.LineCount[0], m.LineStart[1], m.LineCount[1], m.LineStart[2], m.LineCount[2], encodeChunkJumps(m.Jumps), m.PinnedHead, m.CreatedAt, now, len(payload), m.Size, payload)
			if err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *SQLiteColdOutputStore) DeleteChunk(key ChunkKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		return deleteColdChunks(tx, delta, `job_id=? AND start_byte=?`, key.Job, key.Start)
	})
}
func (s *SQLiteColdOutputStore) DeleteJobs(jobs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		for _, j := range jobs {
			if err := deleteColdChunks(tx, delta, `job_id=?`, j); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *SQLiteColdOutputStore) TouchJobs(jobs []string, at int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		for _, j := range jobs {
			if _, err := tx.Exec(`UPDATE exec_output_chunks SET last_access_at=? WHERE job_id=?`, at, j); err != nil {
				return err
			}
		}
		return nil
	})
}
func scanColdMeta(scan func(...any) error, payload *[]byte) (ChunkMeta, error) {
	var m ChunkMeta
	var jumps []byte
	args := []any{&m.Job, &m.Start, &m.First[0], &m.End[0], &m.First[1], &m.End[1], &m.First[2], &m.End[2], &m.LineStart[0], &m.LineCount[0], &m.LineStart[1], &m.LineCount[1], &m.LineStart[2], &m.LineCount[2], &jumps, &m.PinnedHead, &m.CreatedAt, &m.LastAccessAt, &m.CompressedSize, &m.Size}
	if payload != nil {
		args = append(args, payload)
	}
	if err := scan(args...); err != nil {
		return m, err
	}
	var err error
	m.Jumps, err = decodeChunkJumps(jumps)
	return m, err
}
func (s *SQLiteColdOutputStore) ChunkMetas(job string) ([]ChunkMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrHostedStoreClosed
	}
	var out []ChunkMeta
	err := hostedSQLiteRetry(context.Background(), func() error {
		out = nil
		rows, err := s.db.Query(`SELECT `+coldMetaColumns+` FROM exec_output_chunks WHERE job_id=? ORDER BY start_byte`, job)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, e := scanColdMeta(rows.Scan, nil)
			if e != nil {
				return e
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}
func (s *SQLiteColdOutputStore) LoadChunk(key ChunkKey) (ColdChunk, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ColdChunk{}, false, ErrHostedStoreClosed
	}
	var m ChunkMeta
	var payload []byte
	err := hostedSQLiteRetry(context.Background(), func() error {
		var e error
		m, e = scanColdMeta(s.db.QueryRow(`SELECT `+coldMetaColumns+`, payload FROM exec_output_chunks WHERE job_id=? AND start_byte=?`, key.Job, key.Start).Scan, &payload)
		return e
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ColdChunk{}, false, nil
	}
	if err != nil {
		return ColdChunk{}, false, err
	}
	records, err := decodeChunkPayload(payload)
	if err != nil {
		return ColdChunk{}, false, err
	}
	return ColdChunk{Meta: m, Records: records}, true, nil
}

// Estimates size deletion batches; only physical footprint decides when to stop.
type coldCandidate struct {
	key           ChunkKey
	access, bytes int64
	whole         bool
}

func (s *SQLiteColdOutputStore) gcCandidates(p ColdGCPolicy) ([]coldCandidate, error) {
	rows, err := s.db.Query(`SELECT job_id, MAX(last_access_at), SUM(compressed_size+256) FROM exec_output_chunks GROUP BY job_id ORDER BY MAX(last_access_at), job_id`)
	if err != nil {
		return nil, err
	}
	var terminal []coldCandidate
	for rows.Next() {
		var c coldCandidate
		c.whole = true
		if err := rows.Scan(&c.key.Job, &c.access, &c.bytes); err != nil {
			rows.Close()
			return nil, err
		}
		if _, running := p.Running[c.key.Job]; !running {
			terminal = append(terminal, c)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	rows, err = s.db.Query(`SELECT c.job_id,c.start_byte,c.compressed_size+256 FROM exec_output_chunks c JOIN (SELECT job_id, MAX(last_access_at) AS accessed FROM exec_output_chunks GROUP BY job_id) j ON c.job_id=j.job_id WHERE c.pinned_head=0 ORDER BY j.accessed,c.job_id,c.start_byte`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c coldCandidate
		if err := rows.Scan(&c.key.Job, &c.key.Start, &c.bytes); err != nil {
			return nil, err
		}
		if _, running := p.Running[c.key.Job]; running {
			terminal = append(terminal, c)
		}
	}
	return terminal, rows.Err()
}
func (s *SQLiteColdOutputStore) footprint() (int64, error) {
	// Consume incremental_vacuum's rows: SQLite yields once per freed page.
	for _, q := range []string{`PRAGMA incremental_vacuum`, `PRAGMA wal_checkpoint(TRUNCATE)`} {
		rows, err := s.db.Query(q)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			if strings.Contains(q, "checkpoint") {
				var busy, log, done int
				if err := rows.Scan(&busy, &log, &done); err != nil {
					rows.Close()
					return 0, err
				}
				if busy != 0 {
					rows.Close()
					return 0, fmt.Errorf("cold output checkpoint busy")
				}
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return 0, err
		}
	}
	var pages, size int64
	if err := s.db.QueryRow(`PRAGMA page_count`).Scan(&pages); err != nil {
		return 0, err
	}
	if err := s.db.QueryRow(`PRAGMA page_size`).Scan(&size); err != nil {
		return 0, err
	}
	footprint := pages * size
	if st, err := os.Stat(s.path + "-wal"); err == nil {
		footprint += st.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	return footprint, nil
}
func (s *SQLiteColdOutputStore) GC(p ColdGCPolicy) (ColdGCResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result ColdGCResult
	if s.closed {
		return result, ErrHostedStoreClosed
	}
	if p.Now.IsZero() {
		p.Now = s.opts.Now()
	}
	rows, err := s.db.Query(`SELECT job_id,MAX(last_access_at) FROM exec_output_chunks GROUP BY job_id ORDER BY job_id`)
	if err != nil {
		return result, err
	}
	var drop []string
	for rows.Next() {
		var job string
		var at int64
		if err := rows.Scan(&job, &at); err != nil {
			rows.Close()
			return result, err
		}
		_, live := p.Live[job]
		_, running := p.Running[job]
		if (p.Live != nil && !live) || (p.TTL > 0 && !running && at < p.Now.Add(-p.TTL).UnixMilli()) {
			drop = append(drop, job)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return result, err
	}
	err = s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
		for _, job := range drop {
			if e := deleteColdChunks(tx, delta, `job_id=?`, job); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	result.DroppedJobs = append(result.DroppedJobs, drop...)
	result.Footprint, err = s.footprint()
	if err != nil {
		return result, err
	}
	if p.Cap > 0 && result.Footprint > p.Cap {
		target := p.LowWater
		if target <= 0 || target > p.Cap {
			target = p.Cap * 9 / 10
		}
		candidates, e := s.gcCandidates(p)
		if e != nil {
			return result, e
		}
		// Bound physical measurements. A final batch consumes all remaining
		// eligible rows if fragmentation defeated the prior byte estimates.
		for pass := 0; pass < 32 && result.Footprint > target && len(candidates) > 0; pass++ {
			count := 0
			var estimate int64
			for count < len(candidates) && (estimate < result.Footprint-target || pass == 31) {
				estimate += max(candidates[count].bytes, 1)
				count++
			}
			batch := candidates[:count]
			err = s.transaction(func(tx *sql.Tx, delta *coldByteDelta) error {
				for _, c := range batch {
					var e error
					if c.whole {
						e = deleteColdChunks(tx, delta, `job_id=?`, c.key.Job)
					} else {
						e = deleteColdChunks(tx, delta, `job_id=? AND start_byte=?`, c.key.Job, c.key.Start)
					}
					if e != nil {
						return e
					}
				}
				return nil
			})
			if err != nil {
				return result, err
			}
			for _, c := range batch {
				if c.whole {
					result.DroppedJobs = append(result.DroppedJobs, c.key.Job)
				} else {
					result.DroppedChunks = append(result.DroppedChunks, c.key)
				}
			}
			candidates = candidates[count:]
			result.Footprint, err = s.footprint()
			if err != nil {
				return result, err
			}
		}
	}
	result.Footprint, err = s.footprint()
	result.OverCap = p.Cap > 0 && result.Footprint > p.Cap
	if result.OverCap {
		s.opts.Logf("cold output store remains over cap: %d > %d", result.Footprint, p.Cap)
	}
	return result, err
}
func (s *SQLiteColdOutputStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.db.Close()
}
