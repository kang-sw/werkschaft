package wsext

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// CacheDBName is the sibling SQLite database file in the daemon state dir.
	CacheDBName = "ext-cache.sqlite"

	// CacheSchemaVersion is the ext-cache.sqlite schema version this binary reads/writes.
	CacheSchemaVersion = 1

	// CacheOpenRetryBound bounds waiting for a draining predecessor daemon to
	// release locking_mode=EXCLUSIVE.
	CacheOpenRetryBound = 2 * time.Second

	// CacheCheckpointIdle is the quiet period before a background WAL checkpoint.
	CacheCheckpointIdle = 30 * time.Second

	// CacheCheckpointMaxDelay caps how long sustained writes may defer a WAL
	// checkpoint before one runs regardless of idle resets.
	CacheCheckpointMaxDelay = 5 * time.Minute

	defaultSearchLimit = 50
	maxSearchLimit     = 200
)

var (
	recordTypeNameRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	recordFieldRe    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)
)

// RecordTypeSpec registers one consumer-owned record schema in CacheStore.
// Domain schemas (e.g. chat conversations/messages) are registered by their
// owning modules; wsext itself remains domain-neutral.
type RecordTypeSpec struct {
	Name                string
	KeyFields           []string
	Columns             []string
	IndexedFields       []string
	SnapshotScopeFields []string
}

type compiledRecordType struct {
	spec          RecordTypeSpec
	keySet        map[string]struct{}
	colSet        map[string]struct{}
	indexedFields []string
}

// CachedRecord is one stored record returned by Search, GetRecord, or ListRecords.
type CachedRecord struct {
	RowID     int64          `json:"rowid"`
	PluginID  string         `json:"plugin_id"`
	Type      string         `json:"type"`
	Key       map[string]any `json:"key"`
	Data      map[string]any `json:"data"`
	Tombstone bool           `json:"tombstone,omitempty"`
	UpdatedAt int64          `json:"updated_at"`
}

// SearchRequest queries registered records through FTS5 and/or field filters.
type SearchRequest struct {
	PluginID   string
	RecordType string
	Query      string
	Filters    map[string]any
	Limit      int
	Cursor     string
}

// SearchResponse is returned by CacheStore.Search.
type SearchResponse struct {
	Records    []CachedRecord `json:"records"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// BlobMeta is persisted in ext-cache.sqlite's ext_blobs table. Original
// filenames live strictly in SQLite metadata and never appear on disk paths.
type BlobMeta struct {
	BlobID    string `json:"blob_id"`
	PluginID  string `json:"plugin_id"`
	ExtRef    string `json:"ext_ref,omitempty"`
	Mime      string `json:"mime"`
	Filename  string `json:"filename,omitempty"`
	Purpose   string `json:"purpose,omitempty"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt int64  `json:"created_at"`
}

// CacheOptions configures OpenCache.
type CacheOptions struct {
	Now            func() time.Time
	Logf           func(format string, args ...any)
	CheckpointIdle time.Duration // negative disables background idle checkpoints
}

type cursorKey struct {
	pluginID string
	scope    string
}

// CacheStore is the single daemon-held SQLite WAL+FTS5 store for extensions
// (<daemon state dir>/ext-cache.sqlite).
type CacheStore struct {
	dir  string
	path string
	db   *sql.DB
	opts CacheOptions

	mu              sync.Mutex
	closed          bool
	checkpointTimer *time.Timer
	firstDirtyAt    time.Time
	projectors      []RecordProjector
	batchHooks      []BatchHook
	batchMu         sync.Mutex
	batchLocks      map[string]*sync.Mutex
	types           map[string]*compiledRecordType
	cursors         map[cursorKey]string
}

// OpenCache opens or creates dir/ext-cache.sqlite with a single held EXCLUSIVE
// WAL connection and refuses databases with a newer meta.schema_version.
func OpenCache(dir string, opts CacheOptions) (*CacheStore, error) {
	return openCache(dir, opts, nil)
}

// beforeLoadCursors lets tests expire either startup budget on a single open.
func openCache(dir string, opts CacheOptions, beforeLoadCursors func(context.Context, time.Time) (context.Context, time.Time)) (*CacheStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("wsext cache: empty state directory")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CheckpointIdle == 0 {
		opts.CheckpointIdle = CacheCheckpointIdle
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(absDir, CacheDBName)
	if err := makePrivate(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	s := &CacheStore{
		dir:   absDir,
		path:  path,
		db:    db,
		opts:  opts,
		types: map[string]*compiledRecordType{},
	}

	ctx, cancel := context.WithTimeout(context.Background(), wssqlite.OpenInitializationBound)
	defer cancel()
	retry := wssqlite.RetryPolicy{BusyUntil: time.Now().Add(CacheOpenRetryBound), IsBusy: isSQLiteBusy}

	for _, stmt := range []string{
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA wal_autocheckpoint=1000`,
		`PRAGMA busy_timeout=100`,
		`PRAGMA foreign_keys=ON`,
	} {
		if err := retry.Do(ctx, func(ctx context.Context) error {
			_, err := db.ExecContext(ctx, stmt)
			return err
		}); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("wsext cache %s: %s: %w", path, stmt, err)
		}
	}
	if err := retry.Do(ctx, s.migrate); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsext cache %s: migrate: %w", path, err)
	}
	if beforeLoadCursors != nil {
		ctx, retry.BusyUntil = beforeLoadCursors(ctx, retry.BusyUntil)
	}
	if err := retry.Do(ctx, s.loadCursorsIntoMemory); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsext cache %s: load cursors: %w", path, err)
	}
	return s, nil
}

// Path returns the ext-cache.sqlite path.
func (s *CacheStore) Path() string { return s.path }

// Dir returns the state directory holding ext-cache.sqlite.
func (s *CacheStore) Dir() string { return s.dir }

var cacheSchema = []string{
	`CREATE TABLE IF NOT EXISTS sync_cursors (
		plugin_id TEXT NOT NULL,
		scope TEXT NOT NULL,
		cursor TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY(plugin_id, scope)
	)`,
	`CREATE TABLE IF NOT EXISTS ext_records (
		rowid INTEGER PRIMARY KEY AUTOINCREMENT,
		plugin_id TEXT NOT NULL,
		record_type TEXT NOT NULL,
		record_key TEXT NOT NULL,
		key_json TEXT NOT NULL,
		data_json TEXT NOT NULL,
		tombstone INTEGER NOT NULL DEFAULT 0,
		indexed_text TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL,
		UNIQUE(plugin_id, record_type, record_key)
	)`,
	`CREATE INDEX IF NOT EXISTS ext_records_plugin_type_live ON ext_records(plugin_id, record_type, tombstone)`,
	`CREATE INDEX IF NOT EXISTS ext_records_plugin_type_updated ON ext_records(plugin_id, record_type, updated_at DESC, rowid DESC)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS ext_records_fts USING fts5(
		indexed_text,
		content='ext_records',
		content_rowid='rowid',
		tokenize='unicode61'
	)`,
	`CREATE TRIGGER IF NOT EXISTS ext_records_ai AFTER INSERT ON ext_records BEGIN
		INSERT INTO ext_records_fts(rowid, indexed_text) VALUES (new.rowid, new.indexed_text);
	END`,
	`CREATE TRIGGER IF NOT EXISTS ext_records_ad AFTER DELETE ON ext_records BEGIN
		INSERT INTO ext_records_fts(ext_records_fts, rowid, indexed_text) VALUES ('delete', old.rowid, old.indexed_text);
	END`,
	`CREATE TRIGGER IF NOT EXISTS ext_records_au AFTER UPDATE ON ext_records BEGIN
		INSERT INTO ext_records_fts(ext_records_fts, rowid, indexed_text) VALUES ('delete', old.rowid, old.indexed_text);
		INSERT INTO ext_records_fts(rowid, indexed_text) VALUES (new.rowid, new.indexed_text);
	END`,
	`CREATE TABLE IF NOT EXISTS ext_blobs (
		blob_id TEXT PRIMARY KEY,
		plugin_id TEXT NOT NULL,
		ext_ref TEXT NOT NULL DEFAULT '',
		mime TEXT NOT NULL DEFAULT '',
		filename TEXT NOT NULL DEFAULT '',
		purpose TEXT NOT NULL DEFAULT '',
		sha256 TEXT NOT NULL,
		size_bytes INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS ext_blobs_plugin ON ext_blobs(plugin_id, created_at DESC)`,
}

func (s *CacheStore) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return err
	}
	var raw string
	switch err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&raw); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	default:
		var version int
		if _, err := fmt.Sscan(raw, &version); err != nil {
			return fmt.Errorf("invalid schema_version %q", raw)
		}
		if version > CacheSchemaVersion {
			return fmt.Errorf("%w (%d, this binary reads %d)", ErrCacheNewerSchema, version, CacheSchemaVersion)
		}
	}
	for _, stmt := range cacheSchema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES('schema_version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprint(CacheSchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *CacheStore) loadCursorsIntoMemory(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT plugin_id, scope, cursor FROM sync_cursors`)
	if err != nil {
		return err
	}
	defer rows.Close()
	cursors := make(map[cursorKey]string)
	for rows.Next() {
		var pid, scope, cursor string
		if err := rows.Scan(&pid, &scope, &cursor); err != nil {
			return err
		}
		cursors[cursorKey{pluginID: pid, scope: scope}] = cursor
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.cursors = cursors
	return nil
}

// Close stops the idle checkpoint timer, folds the WAL, and releases the DB handle.
func (s *CacheStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.checkpointTimer != nil {
		s.checkpointTimer.Stop()
		s.checkpointTimer = nil
	}
	cpErr := s.checkpointLocked(context.Background())
	if err := s.db.Close(); err != nil {
		return err
	}
	if cpErr != nil && s.opts.Logf != nil {
		s.opts.Logf("wsext cache %s: checkpoint on close: %v", s.path, cpErr)
	}
	return nil
}

// Checkpoint folds the WAL into the main database file immediately.
func (s *CacheStore) Checkpoint(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	return s.checkpointLocked(ctx)
}

func (s *CacheStore) checkpointLocked(ctx context.Context) error {
	driverCtx, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(driverCtx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if err == nil {
		s.firstDirtyAt = time.Time{}
	}
	return err
}

func (s *CacheStore) scheduleCheckpointLocked() {
	if s.opts.CheckpointIdle < 0 || s.closed {
		return
	}
	now := s.opts.Now()
	if s.firstDirtyAt.IsZero() {
		s.firstDirtyAt = now
	}
	delay := s.opts.CheckpointIdle
	if remaining := CacheCheckpointMaxDelay - now.Sub(s.firstDirtyAt); remaining < delay {
		if remaining <= 0 {
			delay = 10 * time.Millisecond
		} else {
			delay = remaining
		}
	}
	if s.checkpointTimer != nil {
		s.checkpointTimer.Reset(delay)
		return
	}
	s.checkpointTimer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return
		}
		if err := s.checkpointLocked(context.Background()); err != nil && s.opts.Logf != nil {
			s.opts.Logf("wsext cache %s: idle checkpoint: %v", s.path, err)
		}
	})
}

// RegisterRecordType registers a consumer record type in memory.
func (s *CacheStore) RegisterRecordType(spec RecordTypeSpec) error {
	compiled, err := compileRecordTypeSpec(spec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	if _, exists := s.types[compiled.spec.Name]; exists {
		return fmt.Errorf("wsext cache: record type %q is already registered", compiled.spec.Name)
	}
	s.types[compiled.spec.Name] = compiled
	return nil
}

func compileRecordTypeSpec(spec RecordTypeSpec) (*compiledRecordType, error) {
	if !recordTypeNameRe.MatchString(spec.Name) {
		return nil, fmt.Errorf("invalid record type name %q", spec.Name)
	}
	if len(spec.KeyFields) == 0 {
		return nil, fmt.Errorf("record type %q requires at least one key field", spec.Name)
	}
	keySet := make(map[string]struct{}, len(spec.KeyFields))
	for _, k := range spec.KeyFields {
		if !recordFieldRe.MatchString(k) {
			return nil, fmt.Errorf("record type %q: invalid key field %q", spec.Name, k)
		}
		if _, dup := keySet[k]; dup {
			return nil, fmt.Errorf("record type %q: duplicate key field %q", spec.Name, k)
		}
		keySet[k] = struct{}{}
	}
	var colSet map[string]struct{}
	if len(spec.Columns) > 0 {
		colSet = make(map[string]struct{}, len(spec.Columns))
		for _, c := range spec.Columns {
			if !recordFieldRe.MatchString(c) {
				return nil, fmt.Errorf("record type %q: invalid column %q", spec.Name, c)
			}
			if _, dup := colSet[c]; dup {
				return nil, fmt.Errorf("record type %q: duplicate column %q", spec.Name, c)
			}
			colSet[c] = struct{}{}
		}
	}
	indexed := make([]string, 0, len(spec.IndexedFields))
	idxSeen := make(map[string]struct{}, len(spec.IndexedFields))
	for _, f := range spec.IndexedFields {
		if !recordFieldRe.MatchString(f) {
			return nil, fmt.Errorf("record type %q: invalid indexed field %q", spec.Name, f)
		}
		if _, dup := idxSeen[f]; dup {
			return nil, fmt.Errorf("record type %q: duplicate indexed field %q", spec.Name, f)
		}
		if colSet != nil {
			_, inCol := colSet[f]
			_, inKey := keySet[f]
			if !inCol && !inKey {
				return nil, fmt.Errorf("record type %q: indexed field %q is not in columns or key_fields", spec.Name, f)
			}
		}
		idxSeen[f] = struct{}{}
		indexed = append(indexed, f)
	}
	if len(spec.SnapshotScopeFields) > 0 {
		if len(spec.SnapshotScopeFields) > len(spec.KeyFields) {
			return nil, fmt.Errorf("record type %q: snapshot scope exceeds key fields", spec.Name)
		}
		for i, sf := range spec.SnapshotScopeFields {
			if sf != spec.KeyFields[i] {
				return nil, fmt.Errorf("record type %q: snapshot scope must be a prefix of key fields", spec.Name)
			}
		}
	}
	cp := RecordTypeSpec{
		Name:                spec.Name,
		KeyFields:           slices.Clone(spec.KeyFields),
		Columns:             slices.Clone(spec.Columns),
		IndexedFields:       slices.Clone(indexed),
		SnapshotScopeFields: slices.Clone(spec.SnapshotScopeFields),
	}
	return &compiledRecordType{
		spec:          cp,
		keySet:        keySet,
		colSet:        colSet,
		indexedFields: cp.IndexedFields,
	}, nil
}

// Upsert applies a cache/upsert envelope for pluginID. Unregistered types and
// invalid records reject only those records in result.Rejected while valid
// records in the same batch commit atomically.
func (s *CacheStore) Upsert(ctx context.Context, pluginID string, params CacheUpsertParams) (CacheUpsertResult, error) {
	return s.UpsertIf(ctx, pluginID, params, nil)
}

// UpsertIf applies an envelope only when predicate is true in the same locked
// transaction. Use the supplied shielded context for predicate SQL. The
// predicate must not reenter CacheStore and may be replayed on SQLITE_BUSY.
// This lets an RPC reply yield to a concurrently committed adapter echo
// without splitting the check and write.
func (s *CacheStore) UpsertIf(ctx context.Context, pluginID string, params CacheUpsertParams, predicate func(context.Context, *sql.Tx) (bool, error)) (CacheUpsertResult, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return CacheUpsertResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	mode := params.Mode
	if mode == "" {
		mode = CacheUpsertModeDelta
	}
	if mode != CacheUpsertModeDelta && mode != CacheUpsertModeReplaceSnapshot {
		return CacheUpsertResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: fmt.Sprintf("unsupported cache/upsert mode %q", mode)}
	}
	if mode == CacheUpsertModeDelta && len(params.Scope) > 0 {
		return CacheUpsertResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "scope is only allowed when mode is replace_snapshot"}
	}

	// Batch hooks (e.g. mail archiving) must finish before this call
	// acknowledges the batch, and must observe one plugin's commits in
	// order. When hooks are registered, serialize same-plugin upserts
	// end-to-end (transaction + post-commit hook phase); the shared mutex
	// itself is released before hooks run so heavy blob streaming never
	// blocks other plugins and hooks may read the cache.
	pluginLock, hooks := s.batchHookLock(pluginID)
	classifiers := pendingClassifiers(hooks)
	pluginLockHeld := false
	unlockPlugin := func() {
		if pluginLockHeld {
			pluginLock.Unlock()
			pluginLockHeld = false
		}
	}
	if pluginLock != nil {
		pluginLock.Lock()
		pluginLockHeld = true
		defer unlockPlugin()
	}
	s.mu.Lock()
	var committed bool
	var events [][]ProjectionEvent
	var batch Batch
	// Pending intent receipts written inside the committing transaction
	// (see cache_hooks.go). pendingKeys is reset on every cacheRetry
	// attempt; committedPendingKeys snapshots the attempt that committed.
	var pendingKeys []string
	var committedPendingKeys []string
	if s.closed {
		s.mu.Unlock()
		return CacheUpsertResult{}, ErrCacheClosed
	}

	var scopeSpec *compiledRecordType
	var scopePrefix map[string]string
	if mode == CacheUpsertModeReplaceSnapshot && len(params.Scope) > 0 {
		var err error
		scopeSpec, scopePrefix, err = s.validateSnapshotScopeLocked(params.Scope)
		if err != nil {
			s.mu.Unlock()
			return CacheUpsertResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
		}
	}

	nowMs := s.opts.Now().UTC().UnixMilli()
	res := CacheUpsertResult{Rejected: []CacheUpsertRejection{}}

	err := cacheRetry(ctx, func(ctx context.Context) error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		res.Applied = 0
		res.Rejected = res.Rejected[:0]
		events = make([][]ProjectionEvent, len(s.projectors))
		batch = Batch{}
		pendingKeys = pendingKeys[:0]
		if scopeSpec != nil {
			scopeCopy := make(map[string]string, len(scopePrefix))
			for k, v := range scopePrefix {
				scopeCopy[k] = v
			}
			batch.Scope = &SnapshotScope{Type: scopeSpec.spec.Name, Scope: scopeCopy}
		}
		if predicate != nil {
			apply, err := predicate(ctx, tx)
			if err != nil {
				return err
			}
			if !apply {
				return nil
			}
		}
		seenSnapshotKeys := map[string]struct{}{}

		for i, rec := range params.Records {
			spec, ok := s.types[rec.Type]
			if !ok {
				res.Rejected = append(res.Rejected, CacheUpsertRejection{
					Index:   i,
					Code:    JSONRPCInvalidParams,
					Message: fmt.Sprintf("unregistered record type %q", rec.Type),
				})
				continue
			}
			normKey, keyCanon, keyJSON, err := validateAndEncodeKey(spec, rec.Key)
			if err != nil {
				res.Rejected = append(res.Rejected, CacheUpsertRejection{
					Index:   i,
					Code:    JSONRPCInvalidParams,
					Message: err.Error(),
				})
				continue
			}
			// A listed, valid key is present even when its replacement data is rejected.
			if scopeSpec != nil && rec.Type == scopeSpec.spec.Name && keyMatchesScope(normKey, scopePrefix) {
				seenSnapshotKeys[keyCanon] = struct{}{}
				if len(hooks) > 0 {
					batch.SnapshotListedKeys = append(batch.SnapshotListedKeys, cloneStringMap(normKey))
				}
			}

			if !rec.Tombstone {
				if err := validateRecordData(spec, rec.Data); err != nil {
					res.Rejected = append(res.Rejected, CacheUpsertRejection{
						Index:   i,
						Code:    JSONRPCInvalidParams,
						Message: err.Error(),
					})
					continue
				}
			}

			if rec.Tombstone {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO ext_records(plugin_id, record_type, record_key, key_json, data_json, tombstone, indexed_text, updated_at)
					VALUES(?, ?, ?, ?, '{}', 1, '', ?)
					ON CONFLICT(plugin_id, record_type, record_key) DO UPDATE SET
						tombstone = 1,
						indexed_text = '',
						updated_at = excluded.updated_at
				`, pluginID, rec.Type, keyCanon, keyJSON, nowMs); err != nil {
					return err
				}
				for j, projector := range s.projectors {
					batchEvts, err := projector.OnTombstone(ctx, tx, pluginID, rec.Type, normKey, nowMs)
					if err != nil {
						return err
					}
					events[j] = append(events[j], batchEvts...)
				}
				if len(hooks) > 0 {
					batch.Records = append(batch.Records, BatchRecord{Type: rec.Type, Key: cloneStringMap(normKey), Tombstone: true, UpdatedAt: nowMs})
				}
				res.Applied++
				continue
			}

			mergedData := map[string]any{}
			if mode == CacheUpsertModeDelta {
				var prevDataJSON string
				var prevTombstone int
				qErr := tx.QueryRowContext(ctx, `
					SELECT data_json, tombstone FROM ext_records
					WHERE plugin_id = ? AND record_type = ? AND record_key = ?
				`, pluginID, rec.Type, keyCanon).Scan(&prevDataJSON, &prevTombstone)
				if qErr == nil && prevTombstone == 0 && prevDataJSON != "" {
					if prevMap, decErr := decodeJSONObjectWithNumbers([]byte(prevDataJSON)); decErr == nil {
						mergedData = prevMap
					}
				} else if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
					return qErr
				}
			}
			for k, v := range rec.Data {
				// Whole-field replacement semantics (e.g. reactions[] replaces whole array).
				mergedData[k] = v
			}

			var validationErr error
			for _, projector := range s.projectors {
				if validationErr = projector.Validate(rec.Type, normKey, mergedData); validationErr != nil {
					break
				}
			}
			if validationErr != nil {
				res.Rejected = append(res.Rejected, CacheUpsertRejection{Index: i, Code: JSONRPCInvalidParams, Message: validationErr.Error()})
				continue
			}
			dataBytes, err := json.Marshal(mergedData)
			if err != nil {
				res.Rejected = append(res.Rejected, CacheUpsertRejection{
					Index:   i,
					Code:    JSONRPCInvalidParams,
					Message: "record data is not JSON-serializable",
				})
				continue
			}
			indexedText := buildIndexedText(spec.indexedFields, normKey, mergedData)

			if _, err := tx.ExecContext(ctx, `
				INSERT INTO ext_records(plugin_id, record_type, record_key, key_json, data_json, tombstone, indexed_text, updated_at)
				VALUES(?, ?, ?, ?, ?, 0, ?, ?)
				ON CONFLICT(plugin_id, record_type, record_key) DO UPDATE SET
					key_json = excluded.key_json,
					data_json = excluded.data_json,
					tombstone = 0,
					indexed_text = excluded.indexed_text,
					updated_at = excluded.updated_at
			`, pluginID, rec.Type, keyCanon, keyJSON, string(dataBytes), indexedText, nowMs); err != nil {
				return err
			}
			for j, projector := range s.projectors {
				batchEvts, err := projector.OnUpsert(ctx, tx, pluginID, ProjectedRecord{Type: rec.Type, Key: normKey, Data: mergedData, UpdatedAt: nowMs})
				if err != nil {
					return err
				}
				events[j] = append(events[j], batchEvts...)
			}
			if len(hooks) > 0 {
				batch.Records = append(batch.Records, BatchRecord{Type: rec.Type, Key: cloneStringMap(normKey), Data: cloneBatchData(mergedData), UpdatedAt: nowMs})
			}
			res.Applied++
		}

		if scopeSpec != nil {
			rows, err := tx.QueryContext(ctx, `
				SELECT rowid, record_key, key_json FROM ext_records
				WHERE plugin_id = ? AND record_type = ? AND tombstone = 0
			`, pluginID, scopeSpec.spec.Name)
			if err != nil {
				return err
			}
			type sweptRecord struct {
				rowID int64
				key   map[string]string
			}
			var toTombstone []sweptRecord
			for rows.Next() {
				var rowID int64
				var recKey, kJSON string
				if err := rows.Scan(&rowID, &recKey, &kJSON); err != nil {
					rows.Close()
					return err
				}
				if _, listed := seenSnapshotKeys[recKey]; listed {
					continue
				}
				rowKeyObj, decErr := decodeJSONObjectWithNumbers([]byte(kJSON))
				if decErr != nil {
					continue
				}
				if rawKeyMatchesScope(rowKeyObj, scopePrefix) {
					norm, _, _, err := validateAndEncodeKey(scopeSpec, rowKeyObj)
					if err != nil {
						rows.Close()
						return err
					}
					toTombstone = append(toTombstone, sweptRecord{rowID, norm})
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()

			for _, swept := range toTombstone {
				if _, err := tx.ExecContext(ctx, `
					UPDATE ext_records SET tombstone = 1, indexed_text = '', updated_at = ? WHERE rowid = ?
				`, nowMs, swept.rowID); err != nil {
					return err
				}
				for j, projector := range s.projectors {
					batchEvts, err := projector.OnTombstone(ctx, tx, pluginID, scopeSpec.spec.Name, swept.key, nowMs)
					if err != nil {
						return err
					}
					events[j] = append(events[j], batchEvts...)
				}
				if len(hooks) > 0 {
					batch.Absent = append(batch.Absent, BatchRecord{Type: scopeSpec.spec.Name, Key: cloneStringMap(swept.key), Tombstone: true, UpdatedAt: nowMs})
				}
			}
		}

		// Write durable pending intent receipts for records a hook opted
		// in, inside this same transaction and before commit, so the
		// intent and the records themselves become durable atomically.
		// Classifiers run here — after every record (and any same-batch
		// folder declaration) is applied — but they may only classify
		// from the record and this tx; hook work itself stays post-commit
		// and outside the shared mutex. Records no hook opts in (ordinary
		// chat, incoming sync, swept absences) pay no receipt cost.
		if len(classifiers) > 0 && len(batch.Records) > 0 {
			seenPending := make(map[string]struct{})
			for _, rec := range batch.Records {
				optIn := false
				for _, classifier := range classifiers {
					if classifier.BatchHookNeedsPendingReceipt(ctx, tx, pluginID, rec) {
						optIn = true
						break
					}
				}
				if !optIn {
					continue
				}
				// Re-derive the canonical key from the normalized key
				// fields the batch record carries.
				spec := s.types[rec.Type]
				anyKey := make(map[string]any, len(rec.Key))
				for k, v := range rec.Key {
					anyKey[k] = v
				}
				_, canon, _, err := validateAndEncodeKey(spec, anyKey)
				if err != nil {
					return err
				}
				metaKey, err := insertPendingReceiptTx(ctx, tx, pluginID, rec.Type, canon, nowMs)
				if err != nil {
					return err
				}
				if _, dup := seenPending[metaKey]; !dup {
					seenPending[metaKey] = struct{}{}
					pendingKeys = append(pendingKeys, metaKey)
				}
			}
		}

		err = tx.Commit()
		committed = err == nil
		return err
	})
	if err != nil {
		s.mu.Unlock()
		return CacheUpsertResult{}, err
	}
	if !committed {
		s.mu.Unlock()
		return res, nil
	}
	if res.Applied > 0 || scopeSpec != nil {
		s.scheduleCheckpointLocked()
	}
	projectors := append([]RecordProjector(nil), s.projectors...)
	committedEvents := events
	committedBatch := batch
	committedPendingKeys = append([]string(nil), pendingKeys...)
	s.mu.Unlock()
	// Post-commit batch hooks run before this call acknowledges the batch:
	// a hook failure withholds the acknowledgement (supervisors must not
	// advance sync cursors past it), while the shared records stay
	// committed and replaying the batch re-runs the hook idempotently.
	// AfterCommit events publish only after hooks succeed; event consumers
	// may read the shared connection, which is unlocked by now.
	for _, hook := range hooks {
		if err := hook.AfterUpsertBatch(ctx, pluginID, committedBatch); err != nil {
			// Opted-in records already carry durable intent receipts
			// committed atomically with the records above, so withholding
			// the acknowledgement is all that is needed here: a crash or a
			// later same-key retry reconciles from those receipts instead
			// of mistaking the committed shared row for completed hook
			// work. The per-plugin batch lock is still held, serializing
			// this hook phase with concurrent same-plugin callers.
			return CacheUpsertResult{}, fmt.Errorf("wsext cache: post-commit batch hook: %w", err)
		}
	}
	if len(committedPendingKeys) > 0 {
		// All hooks succeeded, so the intent receipts written pre-commit
		// are fulfilled. Clear exactly those keys — never a batch-wide
		// existence scan — shielded from cancellation, and surface any
		// failure instead of acknowledging past a stale receipt. The
		// per-plugin batch lock is still held: a concurrent replay either
		// waits for this clear or observes the cleared state.
		if err := s.clearPendingMetaKeys(ctx, committedPendingKeys); err != nil {
			return CacheUpsertResult{}, fmt.Errorf("wsext cache: clear pending batch-hook receipt: %w", err)
		}
	}
	unlockPlugin()
	for i, batchEvts := range committedEvents {
		if len(batchEvts) > 0 {
			projectors[i].AfterCommit(pluginID, batchEvts)
		}
	}
	return res, nil
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneBatchData(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (s *CacheStore) validateSnapshotScopeLocked(scope map[string]any) (*compiledRecordType, map[string]string, error) {
	rawType, ok := scope["type"]
	if !ok {
		return nil, nil, errors.New("replace_snapshot scope requires type")
	}
	typeName, ok := rawType.(string)
	if !ok || strings.TrimSpace(typeName) == "" {
		return nil, nil, errors.New("replace_snapshot scope type must be a non-empty string")
	}
	spec, ok := s.types[typeName]
	if !ok {
		return nil, nil, fmt.Errorf("replace_snapshot scope references unregistered record type %q", typeName)
	}
	prefix := make(map[string]string, len(scope)-1)
	for k, v := range scope {
		if k == "type" {
			continue
		}
		sv, err := canonicalScalarString(v)
		if err != nil {
			return nil, nil, fmt.Errorf("replace_snapshot scope field %q: %w", k, err)
		}
		prefix[k] = sv
	}
	if len(prefix) == 0 {
		return nil, nil, errors.New("replace_snapshot scope requires at least one key-prefix field")
	}
	if len(spec.spec.SnapshotScopeFields) > 0 {
		if len(prefix) != len(spec.spec.SnapshotScopeFields) {
			return nil, nil, fmt.Errorf("replace_snapshot scope for %q requires exact prefix fields %v", typeName, spec.spec.SnapshotScopeFields)
		}
		for _, f := range spec.spec.SnapshotScopeFields {
			if _, has := prefix[f]; !has {
				return nil, nil, fmt.Errorf("replace_snapshot scope for %q missing prefix field %q", typeName, f)
			}
		}
		return spec, prefix, nil
	}
	if len(prefix) > len(spec.spec.KeyFields) {
		return nil, nil, fmt.Errorf("replace_snapshot scope for %q has too many fields", typeName)
	}
	for i := 0; i < len(prefix); i++ {
		f := spec.spec.KeyFields[i]
		if _, has := prefix[f]; !has {
			return nil, nil, fmt.Errorf("replace_snapshot scope for %q must be a prefix of key fields %v", typeName, spec.spec.KeyFields)
		}
	}
	return spec, prefix, nil
}

// Search performs Go-internal FTS5 full-text search and/or structured filtering
// over live records of a registered record type.
func (s *CacheStore) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return SearchResponse{}, ErrCacheClosed
	}
	spec, ok := s.types[req.RecordType]
	if !ok {
		return SearchResponse{}, fmt.Errorf("wsext cache: unregistered record type %q", req.RecordType)
	}
	if req.PluginID != "" {
		if err := ValidatePluginID(req.PluginID); err != nil {
			return SearchResponse{}, err
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	var cursorRowID int64
	if req.Cursor != "" {
		v, err := strconv.ParseInt(req.Cursor, 10, 64)
		if err != nil || v <= 0 {
			return SearchResponse{}, fmt.Errorf("wsext cache: invalid search cursor %q", req.Cursor)
		}
		cursorRowID = v
	}

	// Validate filter field names against registered key/column fields to prevent
	// invalid JSON path expressions.
	filterNames := make([]string, 0, len(req.Filters))
	for k := range req.Filters {
		if !recordFieldRe.MatchString(k) {
			return SearchResponse{}, fmt.Errorf("wsext cache: invalid filter field %q", k)
		}
		_, inKey := spec.keySet[k]
		_, inCol := spec.colSet[k]
		if !inKey && spec.colSet != nil && !inCol {
			return SearchResponse{}, fmt.Errorf("wsext cache: unknown filter field %q for record type %q", k, req.RecordType)
		}
		filterNames = append(filterNames, k)
	}
	slices.Sort(filterNames)

	var sb strings.Builder
	args := make([]any, 0, 8)
	ftsQuery := buildFTS5Query(req.Query)
	if ftsQuery != "" {
		sb.WriteString(`SELECT r.rowid, r.plugin_id, r.record_type, r.key_json, r.data_json, r.tombstone, r.updated_at
			FROM ext_records r
			JOIN ext_records_fts f ON f.rowid = r.rowid
			WHERE f.ext_records_fts MATCH ? AND r.record_type = ? AND r.tombstone = 0`)
		args = append(args, ftsQuery, req.RecordType)
	} else {
		sb.WriteString(`SELECT r.rowid, r.plugin_id, r.record_type, r.key_json, r.data_json, r.tombstone, r.updated_at
			FROM ext_records r
			WHERE r.record_type = ? AND r.tombstone = 0`)
		args = append(args, req.RecordType)
	}

	if req.PluginID != "" {
		sb.WriteString(` AND r.plugin_id = ?`)
		args = append(args, req.PluginID)
	}
	if cursorRowID > 0 {
		sb.WriteString(` AND r.rowid < ?`)
		args = append(args, cursorRowID)
	}
	for _, k := range filterNames {
		val := req.Filters[k]
		if _, inKey := spec.keySet[k]; inKey {
			sv, err := canonicalScalarString(val)
			if err != nil {
				return SearchResponse{}, fmt.Errorf("filter %q: %w", k, err)
			}
			sb.WriteString(fmt.Sprintf(` AND CAST(json_extract(r.key_json, '$.%s') AS TEXT) = ?`, k))
			args = append(args, sv)
		} else {
			sv, err := filterScalarArg(val)
			if err != nil {
				return SearchResponse{}, fmt.Errorf("filter %q: %w", k, err)
			}
			sb.WriteString(fmt.Sprintf(` AND json_extract(r.data_json, '$.%s') = ?`, k))
			args = append(args, sv)
		}
	}
	sb.WriteString(` ORDER BY r.rowid DESC LIMIT ?`)
	args = append(args, limit+1)

	driverCtx, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return SearchResponse{}, err
	}
	rows, err := s.db.QueryContext(driverCtx, sb.String(), args...)
	if err != nil {
		return SearchResponse{}, err
	}
	defer rows.Close()

	records := make([]CachedRecord, 0, limit)
	for rows.Next() {
		rec, err := scanCachedRecord(rows)
		if err != nil {
			return SearchResponse{}, err
		}
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return SearchResponse{}, err
	}
	var nextCursor string
	if len(records) > limit {
		records = records[:limit]
		nextCursor = strconv.FormatInt(records[len(records)-1].RowID, 10)
	}
	return SearchResponse{Records: records, NextCursor: nextCursor}, nil
}

// GetRecord loads a single record by exact key (including tombstoned rows).
func (s *CacheStore) GetRecord(ctx context.Context, pluginID, recordType string, key map[string]any) (CachedRecord, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return CachedRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return CachedRecord{}, false, ErrCacheClosed
	}
	spec, ok := s.types[recordType]
	if !ok {
		return CachedRecord{}, false, fmt.Errorf("wsext cache: unregistered record type %q", recordType)
	}
	_, keyCanon, _, err := validateAndEncodeKey(spec, key)
	if err != nil {
		return CachedRecord{}, false, err
	}
	driverCtx, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return CachedRecord{}, false, err
	}
	row := s.db.QueryRowContext(driverCtx, `
		SELECT rowid, plugin_id, record_type, key_json, data_json, tombstone, updated_at
		FROM ext_records
		WHERE plugin_id = ? AND record_type = ? AND record_key = ?
	`, pluginID, recordType, keyCanon)
	var rec CachedRecord
	var kJSON, dJSON string
	var tomb int
	if err := row.Scan(&rec.RowID, &rec.PluginID, &rec.Type, &kJSON, &dJSON, &tomb, &rec.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CachedRecord{}, false, nil
		}
		return CachedRecord{}, false, err
	}
	rec.Tombstone = tomb != 0
	rec.Key, _ = decodeJSONObjectWithNumbers([]byte(kJSON))
	rec.Data, _ = decodeJSONObjectWithNumbers([]byte(dJSON))
	return rec, true, nil
}

// SaveCursor persists an adapter-opaque sync cursor in sync_cursors. Unchanged
// values skip the SQLite write (performance.md Rule 2).
func (s *CacheStore) SaveCursor(ctx context.Context, pluginID string, params SyncCursorSaveParams) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if err := validateCursorScope(params.Scope); err != nil {
		return &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if !utf8.ValidString(params.Cursor) || len(params.Cursor) > MaxCursorBytes {
		return &RPCError{Code: JSONRPCInvalidParams, Message: fmt.Sprintf("cursor must be valid UTF-8 and at most %d bytes", MaxCursorBytes)}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	ck := cursorKey{pluginID: pluginID, scope: params.Scope}
	if existing, ok := s.cursors[ck]; ok && existing == params.Cursor {
		return nil
	}
	nowMs := s.opts.Now().UTC().UnixMilli()
	if err := cacheRetry(ctx, func(ctx context.Context) error {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO sync_cursors(plugin_id, scope, cursor, updated_at)
			VALUES(?, ?, ?, ?)
			ON CONFLICT(plugin_id, scope) DO UPDATE SET
				cursor = excluded.cursor,
				updated_at = excluded.updated_at
		`, pluginID, params.Scope, params.Cursor, nowMs)
		return err
	}); err != nil {
		return err
	}
	s.cursors[ck] = params.Cursor
	s.scheduleCheckpointLocked()
	return nil
}

// LoadCursor reads a persisted sync cursor strictly from memory (hydrated once
// on OpenCache, zero file I/O per call).
func (s *CacheStore) LoadCursor(pluginID string, params SyncCursorLoadParams) (SyncCursorLoadResult, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return SyncCursorLoadResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if err := validateCursorScope(params.Scope); err != nil {
		return SyncCursorLoadResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return SyncCursorLoadResult{}, ErrCacheClosed
	}
	ck := cursorKey{pluginID: pluginID, scope: params.Scope}
	val, ok := s.cursors[ck]
	if !ok {
		return SyncCursorLoadResult{Cursor: nil}, nil
	}
	cp := val
	return SyncCursorLoadResult{Cursor: &cp}, nil
}

// RecordBlobMeta records committed Type 5 blob metadata (including original
// filename) in SQLite.
func (s *CacheStore) RecordBlobMeta(ctx context.Context, meta BlobMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	if err := cacheRetry(ctx, func(ctx context.Context) error {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO ext_blobs(blob_id, plugin_id, ext_ref, mime, filename, purpose, sha256, size_bytes, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(blob_id) DO UPDATE SET
				ext_ref = excluded.ext_ref,
				mime = excluded.mime,
				filename = excluded.filename,
				purpose = excluded.purpose,
				sha256 = excluded.sha256,
				size_bytes = excluded.size_bytes
		`, meta.BlobID, meta.PluginID, meta.ExtRef, meta.Mime, meta.Filename, meta.Purpose, meta.SHA256, meta.SizeBytes, meta.CreatedAt)
		return err
	}); err != nil {
		return err
	}
	s.scheduleCheckpointLocked()
	return nil
}

// GetBlobMeta retrieves persisted metadata for blobID scoped to pluginID.
func (s *CacheStore) GetBlobMeta(ctx context.Context, pluginID, blobID string) (BlobMeta, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return BlobMeta{}, false, ErrCacheClosed
	}
	driverCtx, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return BlobMeta{}, false, err
	}
	var m BlobMeta
	err = s.db.QueryRowContext(driverCtx, `
		SELECT blob_id, plugin_id, ext_ref, mime, filename, purpose, sha256, size_bytes, created_at
		FROM ext_blobs
		WHERE plugin_id = ? AND blob_id = ?
	`, pluginID, blobID).Scan(&m.BlobID, &m.PluginID, &m.ExtRef, &m.Mime, &m.Filename, &m.Purpose, &m.SHA256, &m.SizeBytes, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BlobMeta{}, false, nil
	}
	if err != nil {
		return BlobMeta{}, false, err
	}
	return m, true, nil
}

// GetBlobMetaByExtRef returns the newest full-payload blob metadata for one
// plugin-owned ext_ref. Only purpose 'full' (or the empty legacy default)
// qualifies: a thumbnail/avatar/challenge fetched later under the same ref
// must never shadow the full payload (mail legacy import consumes this
// resolution). Ext refs are adapter-chosen and may be re-fetched; created_at
// (then blob_id) makes the choice deterministic. Scope is the plugin:
// another plugin's cached blob under the same ref is invisible.
func (s *CacheStore) GetBlobMetaByExtRef(ctx context.Context, pluginID, extRef string) (BlobMeta, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return BlobMeta{}, false, ErrCacheClosed
	}
	driverCtx, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return BlobMeta{}, false, err
	}
	var m BlobMeta
	err = s.db.QueryRowContext(driverCtx, `
		SELECT blob_id, plugin_id, ext_ref, mime, filename, purpose, sha256, size_bytes, created_at
		FROM ext_blobs
		WHERE plugin_id = ? AND ext_ref = ? AND (purpose = '' OR purpose = 'full')
		ORDER BY created_at DESC, blob_id DESC
		LIMIT 1
	`, pluginID, extRef).Scan(&m.BlobID, &m.PluginID, &m.ExtRef, &m.Mime, &m.Filename, &m.Purpose, &m.SHA256, &m.SizeBytes, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BlobMeta{}, false, nil
	}
	if err != nil {
		return BlobMeta{}, false, err
	}
	return m, true, nil
}

// DeleteBlobMeta removes a single committed blob metadata row scoped to pluginID.
func (s *CacheStore) DeleteBlobMeta(ctx context.Context, pluginID, blobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	if err := cacheRetry(ctx, func(ctx context.Context) error {
		_, err := s.db.ExecContext(ctx, `DELETE FROM ext_blobs WHERE plugin_id = ? AND blob_id = ?`, pluginID, blobID)
		return err
	}); err != nil {
		return err
	}
	s.scheduleCheckpointLocked()
	return nil
}

// DeletePluginData removes all cached records, cursors, and blob metadata for
// pluginID (called during uninstall).
func (s *CacheStore) DeletePluginData(ctx context.Context, pluginID string) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return err
	}
	// Serialize with any in-flight hook phase for this plugin (lock order:
	// per-plugin batch lock before s.mu, as in UpsertIf) so a hook cannot
	// recreate a receipt after the purge below.
	if pluginLock, _ := s.batchHookLock(pluginID); pluginLock != nil {
		pluginLock.Lock()
		defer pluginLock.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	err := s.withTxLocked(ctx, false, func(ctx context.Context, tx *sql.Tx) error {
		for _, stmt := range []string{
			`DELETE FROM ext_records WHERE plugin_id = ?`,
			`DELETE FROM sync_cursors WHERE plugin_id = ?`,
			`DELETE FROM ext_blobs WHERE plugin_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, pluginID); err != nil {
				return err
			}
		}
		// Pending hook receipts are keyed by digest, so purge this
		// plugin's rows by the plugin recorded inside each receipt
		// instead of orphaning them on uninstall (see cache_hooks.go).
		if err := deletePendingReceiptsForPluginTx(ctx, tx, pluginID); err != nil {
			return err
		}
		for _, projector := range s.projectors {
			if err := projector.OnDeletePlugin(ctx, tx, pluginID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for k := range s.cursors {
		if k.pluginID == pluginID {
			delete(s.cursors, k)
		}
	}
	s.scheduleCheckpointLocked()
	return nil
}

func validateCursorScope(scope string) error {
	if strings.TrimSpace(scope) == "" {
		return errors.New("sync cursor scope must be non-empty")
	}
	if !utf8.ValidString(scope) || len(scope) > MaxCursorScopeBytes {
		return fmt.Errorf("sync cursor scope must be valid UTF-8 and at most %d bytes", MaxCursorScopeBytes)
	}
	return nil
}

func validateAndEncodeKey(spec *compiledRecordType, key map[string]any) (map[string]string, string, string, error) {
	if len(key) == 0 {
		return nil, "", "", errors.New("record key must be a non-empty object")
	}
	for k := range key {
		if _, ok := spec.keySet[k]; !ok {
			return nil, "", "", fmt.Errorf("unexpected key field %q for record type %q", k, spec.spec.Name)
		}
	}
	norm := make(map[string]string, len(spec.spec.KeyFields))
	parts := make([]string, 0, len(spec.spec.KeyFields))
	for _, f := range spec.spec.KeyFields {
		v, ok := key[f]
		if !ok {
			return nil, "", "", fmt.Errorf("missing required key field %q for record type %q", f, spec.spec.Name)
		}
		sv, err := canonicalScalarString(v)
		if err != nil {
			return nil, "", "", fmt.Errorf("key field %q: %w", f, err)
		}
		norm[f] = sv
		parts = append(parts, fmt.Sprintf("%d:%s", len(sv), sv))
	}
	keyBytes, err := json.Marshal(norm)
	if err != nil {
		return nil, "", "", errors.New("record key is not JSON-serializable")
	}
	return norm, strings.Join(parts, "|"), string(keyBytes), nil
}

func validateRecordData(spec *compiledRecordType, data map[string]any) error {
	if spec.colSet == nil {
		return nil
	}
	for k := range data {
		if _, ok := spec.colSet[k]; !ok {
			return fmt.Errorf("unknown column %q for record type %q", k, spec.spec.Name)
		}
	}
	return nil
}

func canonicalScalarString(v any) (string, error) {
	switch t := v.(type) {
	case string:
		if t == "" || !utf8.ValidString(t) {
			return "", errors.New("must be a non-empty valid UTF-8 string")
		}
		return t, nil
	case json.Number:
		s := t.String()
		if s == "" {
			return "", errors.New("empty number")
		}
		return s, nil
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), nil
	case int:
		return strconv.Itoa(t), nil
	case int64:
		return strconv.FormatInt(t, 10), nil
	case bool:
		return strconv.FormatBool(t), nil
	default:
		return "", errors.New("must be a scalar string, number, or boolean")
	}
}

func filterScalarArg(v any) (any, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case bool:
		if t {
			return int64(1), nil
		}
		return int64(0), nil
	case int:
		return int64(t), nil
	case int64:
		return t, nil
	case float64:
		return t, nil
	case json.Number:
		if iv, err := t.Int64(); err == nil {
			return iv, nil
		}
		if fv, err := t.Float64(); err == nil {
			return fv, nil
		}
		return t.String(), nil
	default:
		return nil, errors.New("filter value must be scalar")
	}
}

func keyMatchesScope(normKey map[string]string, scopePrefix map[string]string) bool {
	for k, want := range scopePrefix {
		if normKey[k] != want {
			return false
		}
	}
	return true
}

func rawKeyMatchesScope(rawKey map[string]any, scopePrefix map[string]string) bool {
	for k, want := range scopePrefix {
		v, ok := rawKey[k]
		if !ok {
			return false
		}
		sv, err := canonicalScalarString(v)
		if err != nil || sv != want {
			return false
		}
	}
	return true
}

func buildIndexedText(fields []string, normKey map[string]string, data map[string]any) string {
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		if v, ok := data[f]; ok && v != nil {
			if s := stringifyIndexValue(v); s != "" {
				parts = append(parts, s)
				continue
			}
		}
		if kv, ok := normKey[f]; ok && kv != "" {
			parts = append(parts, kv)
		}
	}
	return strings.Join(parts, "\n")
}

func stringifyIndexValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case bool:
		return strconv.FormatBool(t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s := stringifyIndexValue(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// buildFTS5Query splits a user query into safe quoted FTS5 terms (implicit AND)
// so punctuation or FTS operators in arbitrary text never cause syntax errors.
func buildFTS5Query(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	terms := make([]string, 0, len(fields))
	for _, tok := range fields {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		terms = append(terms, `"`+escaped+`"`)
	}
	return strings.Join(terms, " ")
}

func decodeJSONObjectWithNumbers(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func scanCachedRecord(rows *sql.Rows) (CachedRecord, error) {
	var rec CachedRecord
	var kJSON, dJSON string
	var tomb int
	if err := rows.Scan(&rec.RowID, &rec.PluginID, &rec.Type, &kJSON, &dJSON, &tomb, &rec.UpdatedAt); err != nil {
		return CachedRecord{}, err
	}
	rec.Tombstone = tomb != 0
	rec.Key, _ = decodeJSONObjectWithNumbers([]byte(kJSON))
	rec.Data, _ = decodeJSONObjectWithNumbers([]byte(dJSON))
	return rec, nil
}

const cacheRetryAttempts = 8

func cacheRetry(ctx context.Context, fn func(context.Context) error) error {
	return wssqlite.RetryPolicy{
		BusyUntil:   time.Now().Add(CacheOpenRetryBound),
		IsBusy:      isSQLiteBusy,
		MaxAttempts: cacheRetryAttempts,
	}.Do(ctx, fn)
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		primary := sqliteErr.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}
