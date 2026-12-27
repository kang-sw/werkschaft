package mcp

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// sessionDB owns one connection. The daemon keeps it under dashboard.lock.
// Unbound test stores open it for one operation without an identity cache.
type sessionDB struct {
	db   *sql.DB
	dirs sessionDirs

	// Publish completion only after the transaction with the final cursor
	// commits. Before then, missing keys may still require legacy import.
	complete atomic.Bool
	importMu sync.Mutex

	// Owned by the serialized cache GC loop, never by request handlers.
	gcActivity      int64
	gcKey           string
	gcProgress      bool
	gcRetryAt       time.Time
	gcMaintenanceAt time.Time
	gcDeleted       int
	gcProjects      sessionSideCursor
	gcHistory       sessionSideCursor

	// Serialize cache fills with write commits and invalidation. Never call
	// into a whiteboard or a session mutation callback while holding mu.
	mu                    sync.Mutex
	identity              map[string][]byte
	identityBytes         int
	identityHits          int64
	identityMisses        int64
	identityEvictions     int64
	identityInvalidations int64

	// Sidecar classification cache is shared by the owning SessionRecordCaches
	// or standalone sessionStore. Invalidation fences every cache through the
	// global generation counter as well as deleting this key when wired.
	sidecarCache        *boardSidecarCache
	sidecarRoot         string
	clearSidecarOnClose bool
}

// Each side store keeps at most one directory stream between bounded passes.
// The daemon joins the GC loop before closing the session database.
type sessionSideCursor struct {
	dir      *os.File
	project  string
	after    string
	progress bool
	retryAt  time.Time
}

func (c *sessionSideCursor) reset() {
	if c.dir != nil {
		_ = c.dir.Close()
	}
	*c = sessionSideCursor{}
}

func (d sessionDirs) cacheRoot() string { return filepath.Dir(d.sessions) }

// Identity contains the versioned sessionKeyRecord. Indexed projections are
// updated with it in the same statement. Payloads retain their JSON encoding
// so identity-only lookups can skip large or unrelated state.
const sessionSchemaSQL = `
CREATE TABLE session_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE sessions (
    key TEXT PRIMARY KEY,
    reply_id TEXT NOT NULL,
    parent TEXT NOT NULL DEFAULT '',
    policy_parent TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT '',
    root TEXT NOT NULL DEFAULT '',
    last_touched_at INTEGER NOT NULL,
    identity BLOB NOT NULL,
    agenda BLOB,
    todos BLOB,
    whiteboard BLOB,
    sublead BLOB,
    playbook BLOB,
    board_explorer BLOB,
    board_sidecar BLOB,
    prepare_state BLOB
);
CREATE INDEX sessions_reply ON sessions(reply_id, key);
CREATE INDEX sessions_parent ON sessions(parent, key);
CREATE INDEX sessions_policy ON sessions(policy_parent, key);
CREATE INDEX sessions_scope ON sessions(scope);
CREATE INDEX sessions_root ON sessions(root);
CREATE INDEX sessions_activity ON sessions(last_touched_at, key);
`
