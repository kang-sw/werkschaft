package wsext

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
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
