package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wskey"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// sessionEntry associates a canonical repository root and a capability scope
// with an ephemeral session key minted by the session-bootstrap tool.
// cwd is the launch working directory recorded at mint time
// (sessionKeyRecord.HarnessCwd); empty means unknown, and consumers fail
// open rather than inventing one.
type sessionEntry struct {
	root          string
	scope         toolRole
	parent        string
	companionRole string
	cwd           string
}

// isTopLevelLead reports whether the entry is a top-level lead: lead scope with
// no parent. A worker's key is also lead-scoped but carries its lead's key as
// parent, as does a spawner-launched fork's. Plan allocation, the mailbox
// peer-lead stamp, the note read-only gate, and the notes cleanup warning
// share this test so they cannot drift apart.
func (e sessionEntry) isTopLevelLead() bool {
	return e.scope == roleLead && e.parent == ""
}

// sessionChild is one enumerated descendant of a queried key.
type sessionChild struct {
	key    string
	root   string
	scope  toolRole
	parent string
	depth  int
	live   bool
	note   string
}

// sessionKeyRecord is the identity payload stored in sessions.db's identity
// column (and legacy key.json; layout: session_layout.go): the session's
// identity and its small fields. It is versioned so the format can grow
// (render lineage, permission/capability metadata) without a migration;
// unknown future fields are simply ignored by older readers.
//
// Note: retired typed fields are not migrated. Old records carrying a field
// these structs no longer declare are silently ignored on read (Go's
// json.Unmarshal drops unknown fields).
type sessionKeyRecord struct {
	SchemaVersion int    `json:"schema_version"`
	Root          string `json:"root"`
	Scope         string `json:"scope"`
	Parent        string `json:"parent,omitempty"`
	// Overrides is the session-scope generic config overlay. Keys are item
	// identifiers; values are string-encoded config values. Added as an additive
	// field; existing records without it parse with a nil map.
	Overrides map[string]string `json:"overrides,omitempty"`
	// Note is a free-form one-line annotation on this child's own record,
	// surfaced and filtered (unnoted_only) by session.children. Its writer,
	// session.note, is retired; the field stays so records that already carry a
	// note keep reading back through session.children unchanged.
	Note string `json:"note,omitempty"`
	// ReviewTrackNudgeShown marks that the review-track config nudge (see
	// review_track_alarm.go) has already fired once for this session. Added as
	// an additive field; older records parse with the zero value (false), so
	// the nudge still fires on the first workflow_manual call after an
	// upgrade — the correct "not shown yet" behavior.
	ReviewTrackNudgeShown bool `json:"review_track_nudge_shown,omitempty"`
	// MailboxReplyOpened marks that this session has, at least once, sent
	// mail or performed an env-less mailbox.lookup_peers self-lookup,
	// opening its live-only reply-id return channel (mailbox core Decision
	// 11). Gates the piggyback wrapper's decision to check this session's
	// own reply-id queue at all, keeping a session that has never touched
	// mailbox at zero additional disk I/O (mailbox core Decision 1). Added
	// as an additive field; older records parse with the zero value
	// (false), the correct "never opened" default.
	MailboxReplyOpened bool `json:"mailbox_reply_opened,omitempty"`
	// HarnessSession and HarnessCwd are what the session's harness adapter
	// reported at its last top-lead login (the bootstrap tool's
	// harness_session and harness_cwd, recordHarnessSession): the harness's
	// own name for the conversation (a Claude session id, a Pi session file
	// path) and the working directory the harness runs in, which need not
	// be Root (Root is the canonical git root; the harness may run in a
	// folder below it, and resolves its sessions by that folder). Harness
	// is the harness that reported them. Together they are what resumes
	// the conversation in another process. Additive; a record from a login
	// that reported none has them empty.
	Harness        string `json:"harness,omitempty"`
	HarnessSession string `json:"harness_session,omitempty"`
	HarnessCwd     string `json:"harness_cwd,omitempty"`
	// CompanionRole marks daemon-managed companion sessions ("companion-body"
	// for Tier-1 embodied persona, "companion-work" for Tier-2 hidden work
	// brain). Empty for all ordinary sessions. T0 additive: older binaries
	// ignore unknown fields; new binaries treat absent field as "".
	CompanionRole string `json:"companion_role,omitempty"`
}

// sessionRecord is a session's whole record in memory: the identity payload
// plus its part columns (session_layout.go). A reader fills only the parts it
// asked for. The embedded sessionKeyRecord's fields flatten into one JSON
// object, which is exactly the legacy one-file record, so a legacy file still
// decodes into sessionRecord unchanged.
type sessionRecord struct {
	sessionKeyRecord
	// Agenda holds session-level mode-context blobs keyed by name
	// (agenda.json). Values are arbitrary JSON objects (typed enter-payloads
	// or freeform notes). Nil when empty. See session_state.go.
	Agenda map[string]json.RawMessage `json:"agenda,omitempty"`
	// Todos is the ordered step-level checklist for the session (todos.json).
	// Nil when empty. See session_state.go.
	Todos []todoItem `json:"todos,omitempty"`
	// Whiteboard decodes the legacy snapshot; board-aware loaders replace this
	// value with the held DB snapshot. The cache part stays available for
	// legacy import.
	Whiteboard *wswhiteboard.State `json:"whiteboard,omitempty"`
	// Presentation metadata supplied with the snapshot.
	boardDisplay *wswhiteboard.BoardDisplayProjection
	// boardIndex is non-nil only for an opt-in restore read
	// (boardReadIndex): the bounded metadata-only projection, with
	// Whiteboard left nil.
	boardIndex           *wswhiteboard.BoardIndex
	boardRevision        uint64
	boardInstance        uint64
	boardHeld            []int
	boardSnoozes         map[string]string // full reads only
	boardRubberStamps    map[string]string // standing quotes by topic key; full reads only
	boardStampedTopics   []string          // sorted topics stored as ON, masked or not; every board read
	boardUnavailable     bool
	boardMockups         map[string]string
	pendingMockupBundles []wswhiteboard.MockupBundle
}

// sessionRecordSchemaVersion is the identity payload's schema version.
// Version 1 was the legacy one-file record; version 2 is the split/SQLite
// identity layout.
const sessionRecordSchemaVersion = 2

// touchGuardWindow throttles touch() so a burst of keyed calls against the same
// session only issues one last_touched_at update per window, not one per call.
const touchGuardWindow = time.Hour

// sessionKeyFilenamePattern bounds valid session key strings (and legacy file
// paths). It is deliberately a safety guard (no separators, no dots, lowercase
// alnum + hyphen only), not an exact word-chain format check, so the store
// tolerates future key-format evolution while still rejecting traversal attempts
// like "../../etc/passwd" handed to lookup by an untrusted caller.
var sessionKeyFilenamePattern = regexp.MustCompile(`^[a-z0-9-]{1,128}$`)

// sessionStore maps ephemeral session keys to session entries in
// <cacheRoot>/sessions.db (layout: session_layout.go, schema: session_db.go),
// with on-demand read-through import from legacy directories while migration
// is incomplete. SQLite is the source of truth, not process memory: an unbound
// store or restarted server resolves a key from sessions.db, so session
// continuity does not depend on an in-memory registry. Every successful keyed
// resolution refreshes the row's last_touched_at activity mark (see touch,
// throttled to at most once per touchGuardWindow).
//
// The flat key-indexed table is required by the access pattern: a caller
// presents only the opaque key, never its root, so the store resolves from
// the key plus the globally-deterministic cache root.
type sessionStore struct {
	// pendingPrepare exists only on a private read-only mint evaluator, never
	// on a published store. It projects identity/config before the claim lock.
	pendingPrepare  *prepareMintIdentity
	boards          *WhiteboardStores
	boardRetirement *whiteboardRetirement

	// mu serializes multi-step override/lineage reads (getOverride,
	// lineageKeys, listOverrideKeys, and DashboardSessionSource) with callers
	// that inspect store state; per-key mutations and marker writes serialize
	// via lockSessionKey and sessionDB.mu.
	mu sync.Mutex

	// cacheHome is the caller process's WS_CACHE_HOME; empty means this
	// process's.
	cacheHome string

	// intake is the dashboard intake path's in-memory copy of each key's
	// identity (intakeCacheEntry). now is the store's clock (nil means
	// time.Now), a test seam.
	intake intakeCache
	now    func() time.Time

	// touchMu guards lastTouched independently of s.mu because touch() is
	// called both with and without s.mu held.
	sessionTouchGuard
	records *SessionRecordCaches
	// boardSidecar caches immutable marker classification for standalone
	// stores; shared stores use records.sidecar instead.
	boardSidecar boardSidecarCache
}

// knownCompanionReplyIDs caches reply-ids known to belong to companion-body or
// companion-work sessions across all sessionStore instances in this process so
// mailbox.lookup_peers and dashboard contacts hide them without scanning disk.
var knownCompanionReplyIDs sync.Map

func (s *sessionStore) rememberCompanionRole(key, companionRole string) {
	if companionRole == "" || key == "" {
		return
	}
	knownCompanionReplyIDs.Store(wsmailbox.ReplyID(key), struct{}{})
}

func (s *sessionStore) isCompanionReplyID(replyID string) bool {
	return isKnownCompanionReplyID(replyID)
}

func isKnownCompanionReplyID(replyID string) bool {
	if replyID == "" {
		return false
	}
	_, ok := knownCompanionReplyIDs.Load(replyID)
	return ok
}

func newSessionStore() *sessionStore {
	return &sessionStore{}
}

// mint generates a unique session key and stores its identity in sessions.db.
//
// Uniqueness is claimed atomically in sessions.db (claimKey), checking any
// unimported legacy record paths while migration is incomplete so two callers
// generating the same candidate cannot both succeed — the loser retries with a
// fresh candidate. No legacy files are ever written.
func (s *sessionStore) mint(root string, scope toolRole, parent string) (string, error) {
	return s.mintWithPolicyParent(root, scope, parent, "")
}

// mintCwd is mint recording the launch working directory cwd in the new
// key's HarnessCwd. An empty or non-absolute cwd records nothing (unknown),
// exactly as mint does.
func (s *sessionStore) mintCwd(root string, scope toolRole, parent, cwd string) (string, error) {
	return s.mintWithPolicyParentCwd(root, scope, parent, "", cwd)
}

// mintWithPolicyParent is mint for a key that also inherits session-scope
// overrides from policyParent (session_policy_parent.go).
func (s *sessionStore) mintWithPolicyParent(root string, scope toolRole, parent, policyParent string) (string, error) {
	return s.mintWithCompanionRole(root, scope, parent, policyParent, "")
}

func (s *sessionStore) mintWithPolicyParentCwd(root string, scope toolRole, parent, policyParent, cwd string) (string, error) {
	return s.mintWithCompanionRoleCwd(root, scope, parent, policyParent, "", cwd)
}

// mintWithCompanionRole mints a key carrying an optional companion capability
// marker ("companion-body" or "companion-work").
func (s *sessionStore) mintWithCompanionRole(root string, scope toolRole, parent, policyParent, companionRole string) (string, error) {
	return s.mintSession(root, scope, parent, policyParent, companionRole, "")
}

func (s *sessionStore) mintWithCompanionRoleCwd(root string, scope toolRole, parent, policyParent, companionRole, cwd string) (string, error) {
	return s.mintSessionCwd(root, scope, parent, policyParent, companionRole, "", cwd)
}

// storedHarnessCwd normalizes a launch working directory for recording in
// HarnessCwd: cleaned, and empty unless absolute. An unknown, empty, or
// relative cwd stays empty (fail-open) rather than being synthesized.
func storedHarnessCwd(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	cwd = filepath.Clean(cwd)
	if !filepath.IsAbs(cwd) {
		return ""
	}
	return cwd
}

func (s *sessionStore) mintSession(root string, scope toolRole, parent, policyParent, companionRole, sidecarOwner string) (string, error) {
	return s.mintSessionCwd(root, scope, parent, policyParent, companionRole, sidecarOwner, "")
}

func (s *sessionStore) mintSessionCwd(root string, scope toolRole, parent, policyParent, companionRole, sidecarOwner, cwd string) (string, error) {
	return s.mintSessionCwdWithPrepare(root, scope, parent, policyParent, companionRole, sidecarOwner, cwd, nil, "", true)
}

func (s *sessionStore) mintSessionCwdWithPrepare(root string, scope toolRole, parent, policyParent, companionRole, sidecarOwner, cwd string, evaluator *Server, profile string, confirm bool) (string, error) {
	d, err := s.dirs()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Root:          root,
		Scope:         string(scope),
		Parent:        parent,
		CompanionRole: companionRole,
		HarnessCwd:    storedHarnessCwd(cwd),
	})
	if err != nil {
		return "", err
	}

	const maxAttempts = 64
	for i := 0; i < maxAttempts; i++ {
		candidate, err := wskey.Generate()
		if err != nil {
			return "", err
		}
		claimed, err := s.claimSessionWithPrepare(d, candidate, payload, policyParent, sidecarOwner, evaluator, profile, confirm)
		if err != nil {
			return "", err
		}
		if claimed {
			if companionRole != "" {
				s.rememberCompanionRole(candidate, companionRole)
			}
			return candidate, nil
		}
		// rare collision; generate a fresh candidate and retry
	}
	return "", errors.New("mcp: could not mint a unique session key after many attempts")
}

// lookup returns the session entry for the given key and whether it was found.
// A malformed key (path-unsafe, or simply unknown) returns (zero, false), which
// callers translate into the unknown_session re-login contract.
//
// It reads only the identity column (partKey), never the other part columns.
func (s *sessionStore) lookup(key string) (sessionEntry, bool) {
	if pending := s.pendingPrepare; pending != nil && key == pending.key {
		return pending.entry, true
	}
	d, err := s.dirs()
	if err != nil {
		return sessionEntry{}, false
	}
	record, ok := s.readRecord(d, key, partKey)
	if !ok {
		return sessionEntry{}, false
	}
	s.touch(d, key)
	if record.CompanionRole != "" {
		s.rememberCompanionRole(key, record.CompanionRole)
	}
	return sessionEntry{
		root:          record.Root,
		scope:         toolRole(record.Scope),
		parent:        record.Parent,
		companionRole: record.CompanionRole,
		cwd:           record.HarnessCwd,
	}, true
}

// inspect is lookup without the activity touch, for a reader that is not a
// call (the live session's timer). transient reports a record that exists
// but could not be read this time (errSessionUnreadable), which is neither
// found nor gone.
func (s *sessionStore) inspect(key string) (entry sessionEntry, found, transient bool) {
	d, err := s.dirs()
	if err != nil {
		return sessionEntry{}, false, true
	}
	record, err := s.loadRecordWithBoard(d, key, partKey, nil, nil)
	if errors.Is(err, errSessionUnreadable) {
		return sessionEntry{}, false, true
	}
	if err != nil {
		return sessionEntry{}, false, false
	}
	if record.CompanionRole != "" {
		s.rememberCompanionRole(key, record.CompanionRole)
	}
	return sessionEntry{root: record.Root, scope: toolRole(record.Scope), parent: record.Parent, companionRole: record.CompanionRole, cwd: record.HarnessCwd}, true, false
}

// intakeRecheck is how long the intake cache trusts that a key still
// exists before it re-queries sessions.db: a removed key stops intake
// and its live session within this window.
const intakeRecheck = 10 * time.Second

// intakeCache holds, per key, the identity fields the dashboard intake path
// reads: root, scope, parent, and the mint-time cwd, which only mint writes
// (a later top-lead login may record a harness cwd; the cached entry then
// stays fail-open until recheck, as it already did for the other fields). The adapter's
// intake calls (about ten a second while a reply streams) and the live
// writer's activity check are served from it, so they skip full record
// reads; a key's existence is re-checked in sessions.db at most once per
// intakeRecheck. Only those two callers use it: every other keyed call's
// lookup reads through sessionDB directly, so revocation is never delayed
// there. Its zero value is ready.
type intakeCache struct {
	mu      sync.Mutex
	entries map[string]*intakeCacheEntry
}

type intakeCacheEntry struct {
	entry sessionEntry
	// checkedAt is when the key was last seen to exist (the store's clock).
	checkedAt time.Time
	// markAt is the row's last_touched_at as last known: from the last
	// recheck query, or when this cache last touched it. Zero is unknown,
	// which the next touching read treats as due.
	markAt time.Time
}

func (s *sessionStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// intakeLookup is lookup served from the intake cache, for dashboard.intake
// alone: its handler and its pass through the keyed gate. It keeps the
// record's activity mark fresh as lookup does, at most once per
// touchGuardWindow, deciding from the cached markAt so a warm call hits no
// SQLite update: an active session fed only by intake must not age out of
// retention.
func (s *sessionStore) intakeLookup(key string) (sessionEntry, bool) {
	entry, found, _ := s.intakeEntry(key, true)
	return entry, found
}

// intakeInspect is inspect served from the intake cache, for the live
// writer's activity check: no touch (a timer's read is not activity), and
// transient as inspect reports it.
func (s *sessionStore) intakeInspect(key string) (entry sessionEntry, found, transient bool) {
	return s.intakeEntry(key, false)
}

// intakeEntry resolves key through the intake cache. A key not cached is
// read from its record (inspect's answer) and cached when found; a cached
// key is served as is until intakeRecheck passed since it was last seen,
// and then its activity mark is checked in sessions.db: gone drops it (not
// found), present renews it, and a failed read (a transient error) keeps
// serving it and retries on the next call. touch marks the call as activity.
func (s *sessionStore) intakeEntry(key string, touch bool) (entry sessionEntry, found, transient bool) {
	now := s.clock()
	c := &s.intake
	c.mu.Lock()
	defer c.mu.Unlock()
	cached := c.entries[key]
	switch {
	case cached == nil:
		read, ok, unreadable := s.inspect(key)
		if !ok {
			return sessionEntry{}, false, unreadable
		}
		cached = &intakeCacheEntry{entry: read, checkedAt: now}
		if c.entries == nil {
			c.entries = map[string]*intakeCacheEntry{}
		}
		c.entries[key] = cached
	case now.Sub(cached.checkedAt) >= intakeRecheck:
		d, err := s.dirs()
		if err != nil {
			return cached.entry, true, false
		}
		mtime, present, ok := s.readActivityMark(d, key, false)
		if !ok {
			return cached.entry, true, false
		}
		if !present {
			delete(c.entries, key)
			return sessionEntry{}, false, false
		}
		cached.checkedAt, cached.markAt = now, mtime
	}
	if touch && now.Sub(cached.markAt) >= touchGuardWindow {
		if d, err := s.dirs(); err == nil {
			s.touch(d, key)
			cached.markAt = now
		}
	}
	return cached.entry, true, false
}

// readActivityMark reads key's last_touched_at from sessions.db (with
// read-through import when incomplete). When validateIdentity is true it also
// checks that identity parses, reusing any cached identity blob when present.
func (s *sessionStore) readActivityMark(d sessionDirs, key string, validateIdentity bool) (mtime time.Time, present, ok bool) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return time.Time{}, false, true
	}
	var lastTouchedNS int64
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		if err := db.ensureKey(key); err != nil {
			return err
		}
		ctx := context.Background()
		db.mu.Lock()
		defer db.mu.Unlock()

		if validateIdentity {
			var cachedID []byte
			if db.identity != nil {
				cachedID, _ = db.getIdentityLocked(key)
			}
			if cachedID != nil {
				if _, err := parseSessionIdentity(cachedID); err != nil {
					return err
				}
				err := db.db.QueryRowContext(ctx, `SELECT last_touched_at FROM sessions WHERE key = ?`, key).Scan(&lastTouchedNS)
				if errors.Is(err, sql.ErrNoRows) {
					db.invalidateLocked(key)
					return errSessionNotFound
				}
				return err
			}
			var idBlob []byte
			err := db.db.QueryRowContext(ctx, `SELECT last_touched_at, identity FROM sessions WHERE key = ?`, key).Scan(&lastTouchedNS, &idBlob)
			if errors.Is(err, sql.ErrNoRows) {
				return errSessionNotFound
			}
			if err != nil {
				return err
			}
			if _, err := parseSessionIdentity(idBlob); err != nil {
				return err
			}
			db.putIdentityLocked(key, idBlob)
			return nil
		}

		err := db.db.QueryRowContext(ctx, `SELECT last_touched_at FROM sessions WHERE key = ?`, key).Scan(&lastTouchedNS)
		if errors.Is(err, sql.ErrNoRows) {
			db.invalidateLocked(key)
			return errSessionNotFound
		}
		return err
	})
	switch {
	case err == nil:
		return time.Unix(0, lastTouchedNS), true, true
	case err == errSessionNotFound:
		return time.Time{}, false, true
	case isFutureSessionRecordVersionError(err) || errors.Is(err, errSessionDBNewerSchema):
		return time.Time{}, false, true
	default:
		return time.Time{}, false, false
	}
}

// recordMtime returns key's last_touched_at from sessions.db and whether the
// record exists and parses. Unlike lookup it never touches the record: an
// inspection read (such as worktree.list reporting a lease holder) must not
// fabricate activity on the keys it reports.
func (s *sessionStore) recordMtime(key string) (time.Time, bool) {
	d, err := s.dirs()
	if err != nil {
		return time.Time{}, false
	}
	mtime, present, ok := s.readActivityMark(d, key, true)
	if !ok || !present {
		return time.Time{}, false
	}
	return mtime, true
}

// children returns the descendants of parentKey from sessions.db (merging
// unimported legacy identities once per traversal while import is incomplete),
// ordered deterministically (depth, then key). maxDepth bounds the walk:
// maxDepth >= 1 returns that many levels; maxDepth <= 0 returns the full
// subtree. The queried key itself is not included. A cycle guard prevents
// infinite loops on malformed parent edges.
//
// parentKey's own record is checked first, so an unknown key answers empty
// without scanning legacy directories. Only parentKey is touched (outside
// withSessionDB), and each distinct child root is statted once.
func (s *sessionStore) children(parentKey string, maxDepth int) ([]sessionChild, error) {
	d, err := s.dirs()
	if err != nil {
		return nil, err
	}
	if !sessionKeyFilenamePattern.MatchString(parentKey) {
		return []sessionChild{}, nil
	}

	var parentFound bool
	children := []sessionChild{}
	err = s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		if _, err := db.readParts(parentKey, partKey, nil); err != nil {
			if err == errSessionNotFound {
				return nil
			}
			return err
		}
		parentFound = true

		legacyMap, err := db.legacyChildren()
		if err != nil {
			return err
		}

		type queued struct {
			key   string
			depth int
		}
		queue := []queued{{key: parentKey, depth: 0}}
		visited := map[string]bool{parentKey: true}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			if maxDepth >= 1 && current.depth == maxDepth {
				continue
			}
			dbKids, err := db.childrenOf(current.key)
			if err != nil {
				return err
			}
			candidates := dbKids
			if legacyKids := legacyMap[current.key]; len(legacyKids) > 0 {
				candidates = make([]string, 0, len(dbKids)+len(legacyKids))
				candidates = append(candidates, dbKids...)
				for _, k := range legacyKids {
					if !slices.Contains(dbKids, k) {
						candidates = append(candidates, k)
					}
				}
			}
			for _, childKey := range candidates {
				if visited[childKey] {
					continue
				}
				record, err := db.readParts(childKey, partKey, nil)
				if err != nil {
					if err == errSessionNotFound {
						continue
					}
					return err
				}
				if record.Parent != current.key {
					continue
				}
				visited[childKey] = true
				// Omit the private executor subtree, including predecessors after
				// a rebind. A malformed marker also stays hidden.
				if toolRole(record.Scope) == roleLead {
					if _, marked := s.lookupBoardSidecarDB(d, db, childKey, true); marked {
						continue
					}
				}
				childDepth := current.depth + 1
				children = append(children, sessionChild{
					key:    childKey,
					root:   record.Root,
					scope:  toolRole(record.Scope),
					parent: record.Parent,
					depth:  childDepth,
					note:   record.Note,
				})
				queue = append(queue, queued{key: childKey, depth: childDepth})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !parentFound {
		return []sessionChild{}, nil
	}

	// Touch only parentKey's own record: this is a read of parentKey's activity,
	// not of every other session visited while walking its subtree.
	s.touch(d, parentKey)

	rootLive := map[string]bool{}
	live := func(root string) bool {
		if v, ok := rootLive[root]; ok {
			return v
		}
		_, err := wsstate.Stat(root)
		rootLive[root] = err == nil
		return err == nil
	}
	for i := range children {
		children[i].live = live(children[i].root)
	}

	sort.Slice(children, func(i, j int) bool {
		if children[i].depth != children[j].depth {
			return children[i].depth < children[j].depth
		}
		return children[i].key < children[j].key
	})
	return children, nil
}

// setReviewTrackNudgeShown marks the review-track config nudge as already
// fired for targetKey's own session record via mutateRecord on partKey. Called
// by the workflow_manual wiring sites (review_track_alarm.go) immediately after
// a non-empty nudge is injected, so a later same-session call does not repeat
// it.
func (s *sessionStore) setReviewTrackNudgeShown(targetKey string) error {
	return s.mutateRecord(targetKey, partKey, func(r *sessionRecord) error {
		r.ReviewTrackNudgeShown = true
		return nil
	})
}

// getOverride returns the Overrides entry for the given item key in the session
// record identified by sessionKey. When that record holds no entry for the item,
// the lookup walks the record's Parent chain and returns the nearest ancestor's
// entry, so a value a lead tunes for its session reaches the workers and
// delegates it spawns; a key's own entry always wins. Returns ("", false) when
// the session is not found, the key is path-unsafe, or no record on the chain
// holds the item.
//
// Only sessionKey's own record is touched: ancestors are read without
// refreshing their last_touched_at, because touching every ancestor on each
// child read would keep an idle lead record looking live to retention. The walk
// stops at the first unreadable link (missing or malformed parent) and at a
// revisited key, so a corrupt parent cycle terminates.
//
// s.mu is held for the duration of the read.
func (s *sessionStore) getOverride(sessionKey, itemKey string) (string, bool) {
	if pending := s.pendingPrepare; pending != nil && sessionKey == pending.key {
		if pending.configParent == "" {
			return "", false
		}
		return pending.source.getOverride(pending.configParent, itemKey)
	}
	d, err := s.dirs()
	if err != nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.readRecord(d, sessionKey, partKey)
	if !ok {
		return "", false
	}
	s.touch(d, sessionKey)
	var value string
	found := false
	s.walkLineage(d, sessionKey, record, func(r sessionRecord) bool {
		value, found = r.Overrides[itemKey]
		return found
	})
	return value, found
}

// ownOverride returns the Overrides entry for itemKey held by sessionKey's own
// record only. Unlike getOverride it never walks the Parent chain and never
// touches the record, so a caller can tell an own entry from an inherited one
// and restore exactly what the session held.
func (s *sessionStore) ownOverride(sessionKey, itemKey string) (string, bool) {
	d, err := s.dirs()
	if err != nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.readRecord(d, sessionKey, partKey)
	if !ok {
		return "", false
	}
	value, found := record.Overrides[itemKey]
	return value, found
}

// walkLineage visits record (the already-read record of key) and then each
// readable ancestor along its Parent chain, nearest first, until visit returns
// true, a link is unreadable, or a key repeats. It never touches a record. The
// caller holds s.mu.
func (s *sessionStore) walkLineage(d sessionDirs, key string, record sessionRecord, visit func(sessionRecord) bool) {
	seen := map[string]struct{}{key: {}}
	for {
		if visit(record) {
			return
		}
		parent := record.Parent
		if parent == "" {
			parent, _ = s.policyParentOf(d, key)
		}
		if parent == "" {
			return
		}
		if _, dup := seen[parent]; dup {
			return
		}
		seen[parent] = struct{}{}
		next, ok := s.readRecord(d, parent, partKey)
		if !ok {
			return
		}
		key, record = parent, next
	}
}

// isAncestor reports whether candidate is a proper ancestor of descendant
// along the lineage walkLineage follows: each record's Parent, else its
// policy parent (the lead or worker that spawned a parentless agent key).
// worktree.release uses it so a lead can release a worktree its spawned
// agent leased; it reads records without touching them and stops at an
// unreadable link or a cycle.
func (s *sessionStore) isAncestor(candidate, descendant string) bool {
	candidate, descendant = strings.TrimSpace(candidate), strings.TrimSpace(descendant)
	if candidate == "" || descendant == "" || candidate == descendant {
		return false
	}
	return slices.Contains(s.lineageKeys(descendant), candidate)
}

// lineageKeys returns the proper ancestors of key along the lineage
// walkLineage follows, nearest first: each record's Parent, else its policy
// parent. Like isAncestor it names the first unreadable link (a pruned
// parent) before stopping, and it reads records without touching them. It
// returns nil for an empty or unknown key.
func (s *sessionStore) lineageKeys(key string) []string {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	d, err := s.dirs()
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lineageKeysLocked(d, key)
}

// lineageKeysLocked shares the same ancestry rules with source checks inside
// a board mutation. The caller holds s.mu and supplies a trimmed, nonempty key.
func (s *sessionStore) lineageKeysLocked(d sessionDirs, key string) []string {
	record, ok := s.readRecord(d, key, partKey)
	if !ok {
		return nil
	}
	var keys []string
	current := key
	s.walkLineage(d, key, record, func(r sessionRecord) bool {
		parent := r.Parent
		if parent == "" {
			parent, _ = s.policyParentOf(d, current)
		}
		if parent == "" {
			return true
		}
		keys = append(keys, parent)
		current = parent
		return false
	})
	return keys
}

// listOverrideKeys returns all item keys present in the Overrides map of the
// session record identified by sessionKey or of any readable ancestor on its
// Parent chain (the same lineage getOverride resolves through). Returns nil
// when the session is not found or no record on the chain holds an override.
func (s *sessionStore) listOverrideKeys(sessionKey string) []string {
	d, err := s.dirs()
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.readRecord(d, sessionKey, partKey)
	if !ok {
		return nil
	}
	s.touch(d, sessionKey)
	set := map[string]struct{}{}
	s.walkLineage(d, sessionKey, record, func(r sessionRecord) bool {
		for k := range r.Overrides {
			set[k] = struct{}{}
		}
		return false
	})
	if len(set) == 0 {
		return nil
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	return keys
}

// setOverride writes an Overrides entry for the given item key/value into the
// session record identified by sessionKey via mutateRecord on partKey. Returns
// an error if the session key is not found or the write fails.
func (s *sessionStore) setOverride(sessionKey, itemKey, value string) error {
	return s.mutateRecord(sessionKey, partKey, func(r *sessionRecord) error {
		if r.Overrides == nil {
			r.Overrides = map[string]string{}
		}
		r.Overrides[itemKey] = value
		return nil
	})
}

// deleteOverride removes an Overrides entry for the given item key from the
// session record identified by sessionKey via mutateRecord on partKey. Returns
// an error if the session key is not found. Removing an absent item key (or a
// session with no Overrides map) is a no-op, not an error, and writes nothing.
func (s *sessionStore) deleteOverride(sessionKey, itemKey string) error {
	return s.mutateRecord(sessionKey, partKey, func(r *sessionRecord) error {
		if _, present := r.Overrides[itemKey]; !present {
			return errRecordUnchanged
		}
		delete(r.Overrides, itemKey)
		return nil
	})
}
