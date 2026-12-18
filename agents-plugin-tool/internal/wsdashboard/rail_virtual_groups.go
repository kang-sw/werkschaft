package wsdashboard

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

// The session rail's virtual groups: named groups of root sessions that are
// independent of physical workspaces, worktrees, and branches. They are
// presentation metadata only and live in their own T0 SQLite database file,
// virtual_groups.sqlite, beside the dashboard state so older binaries ignore
// it cleanly and retain it without data loss. The rail layout store and its
// metadata tables are never touched.

const (
	railVirtualGroupsFileName      = "virtual_groups.sqlite"
	railVirtualGroupsSchemaVersion = 1
	railVirtualGroupNameMaxRunes   = 28
)

// Stable refusal codes for POST /rail/virtual-groups. The route maps each to
// an HTTP status; rail-virtual-groups.ts maps them to localized strings.
const (
	vgUnknown    = "unknown"
	vgEnded      = "ended"
	vgChild      = "child"
	vgUnadmitted = "unadmitted"
	vgGroup      = "group"
	vgName       = "name"
	vgDuplicate  = "duplicate"
	vgConfirm    = "confirm"
	vgInvalid    = "invalid"
	vgRetry      = "retry"
	vgStore      = "store"
	vgSelf       = "self"
	vgNotApplied = "not_applied"
)

var errRailVirtualGroupsNewer = errors.New("virtual groups store has a newer schema_version")
var errRailVirtualGroupsClosed = errors.New("virtual groups store is closed")

// railVirtualGroup is one named group in display order.
type railVirtualGroup struct {
	ID       string
	Name     string
	Position int
	Members  []string // reply IDs in display order
}

// railVirtualGroupsDoc is the immutable in-memory working set. Unknown
// groups and members loaded from the database stay in the document and are
// written back unchanged, so a newer daemon's additive state survives.
type railVirtualGroupsDoc struct {
	Groups []*railVirtualGroup
	// orphans preserves members whose group_id is not in virtual_groups until
	// an authoritative prune or explicit cleanup; they are written back as-is.
	orphans map[string][]string
	gen     uint64
}

func (d *railVirtualGroupsDoc) clone() *railVirtualGroupsDoc {
	if d == nil {
		return &railVirtualGroupsDoc{}
	}
	out := &railVirtualGroupsDoc{gen: d.gen, Groups: make([]*railVirtualGroup, len(d.Groups))}
	if len(d.orphans) > 0 {
		out.orphans = make(map[string][]string, len(d.orphans))
		for k, v := range d.orphans {
			out.orphans[k] = append([]string(nil), v...)
		}
	}
	for i, g := range d.Groups {
		if g == nil {
			continue
		}
		out.Groups[i] = &railVirtualGroup{ID: g.ID, Name: g.Name, Position: g.Position, Members: append([]string(nil), g.Members...)}
	}
	return out
}

func (d *railVirtualGroupsDoc) groupByID(id string) *railVirtualGroup {
	for _, g := range d.Groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

func (d *railVirtualGroupsDoc) memberGroup(rid string) *railVirtualGroup {
	for _, g := range d.Groups {
		for _, id := range g.Members {
			if id == rid {
				return g
			}
		}
	}
	return nil
}

func (d *railVirtualGroupsDoc) normalize() {
	for i, g := range d.Groups {
		if g == nil {
			continue
		}
		if g.Position == 0 && i > 0 {
			g.Position = i
		}
		// Duplicate member IDs are not created by this daemon; keep the first
		// occurrence if a hand-edited file repeated one.
		seen := map[string]bool{}
		kept := g.Members[:0]
		for _, id := range g.Members {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			kept = append(kept, id)
		}
		g.Members = kept
	}
	sort.SliceStable(d.Groups, func(i, j int) bool {
		a, b := d.Groups[i], d.Groups[j]
		if a == nil || b == nil {
			return a != nil
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.ID < b.ID
	})
	for i, g := range d.Groups {
		if g != nil {
			g.Position = i
		}
	}
}

// railVirtualGroupsStore holds virtual_groups.sqlite open with one connection
// and the active working set in RAM. Reads (rail render, SSE stamp) never
// touch disk; only a changed op commits one WAL transaction.
type railVirtualGroupsStore struct {
	path string
	db   *sql.DB

	mu     sync.Mutex
	doc    *railVirtualGroupsDoc
	gen    uint64
	err    error
	closed bool
	now    func() time.Time
}

// openRailVirtualGroupsStore opens (creating if missing) the separate T0
// virtual groups database in dir. A newer schema is never overwritten: the
// store loads as empty and refuses every mutation with errRailVirtualGroupsNewer.
func openRailVirtualGroupsStore(dir string) *railVirtualGroupsStore {
	s := &railVirtualGroupsStore{doc: &railVirtualGroupsDoc{}, now: time.Now}
	if strings.TrimSpace(dir) == "" {
		s.err = errors.New("virtual groups: empty state directory")
		return s
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		s.err = err
		return s
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		s.err = err
		return s
	}
	dbPath := filepath.Join(absDir, railVirtualGroupsFileName)
	f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		s.err = err
		return s
	}
	_ = f.Close()
	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	if err != nil {
		s.err = err
		return s
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	s.path, s.db = dbPath, db
	ctx, cancel := context.WithTimeout(context.Background(), wssqlite.OpenInitializationBound)
	defer cancel()
	retry := wssqlite.RetryPolicy{BusyUntil: time.Now().Add(5 * time.Second), IsBusy: isCompanionSQLiteBusy}
	for _, stmt := range []string{
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA busy_timeout=100`,
	} {
		if err := retry.Do(ctx, func(ctx context.Context) error {
			_, err := db.ExecContext(ctx, stmt)
			return err
		}); err != nil {
			_ = db.Close()
			s.db = nil
			s.err = fmt.Errorf("virtual groups %s: %s: %w", dbPath, stmt, err)
			return s
		}
	}
	if err := retry.Do(ctx, s.openLocked); err != nil {
		_ = db.Close()
		s.db = nil
		s.err = err
		if errors.Is(err, errRailVirtualGroupsNewer) {
			// Keep the store usable for reads (empty) and refusing mutations.
			s.doc = &railVirtualGroupsDoc{}
		}
	}
	return s
}

// openLocked checks the schema guard and loads the active working set. It is
// called once during open before any concurrent access.
func (s *railVirtualGroupsStore) openLocked(ctx context.Context) error {
	db := s.db
	// Inspect existing schema before creating anything: a newer database must
	// not be altered at all.
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name IN ('virtual_groups_meta','virtual_groups','virtual_group_members')`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	hasMeta, hasGroups, hasMembers := false, false, false
	for _, name := range tables {
		switch name {
		case "virtual_groups_meta":
			hasMeta = true
		case "virtual_groups":
			hasGroups = true
		case "virtual_group_members":
			hasMembers = true
		}
	}
	if hasMeta {
		var raw string
		err := db.QueryRowContext(ctx, `SELECT value FROM virtual_groups_meta WHERE key = 'schema_version'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			var version int
			if _, scanErr := fmt.Sscan(raw, &version); scanErr != nil {
				return fmt.Errorf("invalid virtual groups schema_version %q", raw)
			}
			if version > railVirtualGroupsSchemaVersion {
				return fmt.Errorf("%w (%d, binary supports %d)", errRailVirtualGroupsNewer, version, railVirtualGroupsSchemaVersion)
			}
		}
	} else if hasGroups || hasMembers {
		// Unknown pre-versioned shape: never overwrite it.
		return fmt.Errorf("%w (missing schema_version)", errRailVirtualGroupsNewer)
	}
	if err := s.migrateLocked(ctx); err != nil {
		return err
	}
	return s.loadLocked(ctx)
}

func (s *railVirtualGroupsStore) migrateLocked(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS virtual_groups_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS virtual_groups (id TEXT PRIMARY KEY, name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS virtual_group_members (rid TEXT PRIMARY KEY, group_id TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX IF NOT EXISTS idx_virtual_group_members_group ON virtual_group_members(group_id, position)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO virtual_groups_meta(key, value) VALUES('schema_version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprint(railVirtualGroupsSchemaVersion)); err != nil {
		return err
	}
	// Seed the persisted generation on first creation only; later opens keep it.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO virtual_groups_meta(key, value) VALUES('gen', ?)`, fmt.Sprint(max(time.Now().UnixMicro(), int64(1)))); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *railVirtualGroupsStore) loadLocked(ctx context.Context) error {
	doc := &railVirtualGroupsDoc{}
	groupRows, err := s.db.QueryContext(ctx, `SELECT id, name, position FROM virtual_groups ORDER BY position ASC, id ASC`)
	if err != nil {
		return err
	}
	byID := map[string]*railVirtualGroup{}
	for groupRows.Next() {
		g := &railVirtualGroup{}
		if err := groupRows.Scan(&g.ID, &g.Name, &g.Position); err != nil {
			groupRows.Close()
			return err
		}
		doc.Groups = append(doc.Groups, g)
		byID[g.ID] = g
	}
	if err := groupRows.Err(); err != nil {
		groupRows.Close()
		return err
	}
	groupRows.Close()
	memberRows, err := s.db.QueryContext(ctx, `SELECT rid, group_id, position FROM virtual_group_members ORDER BY group_id ASC, position ASC, rid ASC`)
	if err != nil {
		return err
	}
	for memberRows.Next() {
		var rid, groupID string
		var pos int
		if err := memberRows.Scan(&rid, &groupID, &pos); err != nil {
			memberRows.Close()
			return err
		}
		// Preserve members whose group is unknown until a loaded-index prune
		// or an explicit group delete; keep them in a synthetic holder so a
		// write never drops them.
		if g := byID[groupID]; g != nil {
			g.Members = append(g.Members, rid)
		} else {
			orphan := byID["\x00"+groupID]
			if orphan == nil {
				orphan = &railVirtualGroup{ID: groupID}
				byID["\x00"+groupID] = orphan
			}
			orphan.Members = append(orphan.Members, rid)
		}
	}
	if err := memberRows.Err(); err != nil {
		memberRows.Close()
		return err
	}
	memberRows.Close()
	doc.orphans = map[string][]string{}
	for key, g := range byID {
		if strings.HasPrefix(key, "\x00") {
			doc.orphans[g.ID] = g.Members
		}
	}
	doc.normalize()
	var rawGen string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM virtual_groups_meta WHERE key = 'gen'`).Scan(&rawGen); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var gen int64
	if rawGen != "" {
		if _, err := fmt.Sscan(rawGen, &gen); err != nil {
			return fmt.Errorf("invalid virtual groups gen %q", rawGen)
		}
	}
	if gen < 1 {
		gen = max(time.Now().UnixMicro(), int64(1))
	}
	doc.gen = uint64(gen)
	s.doc, s.gen = doc, uint64(gen)
	return nil
}

// railVirtualGroupsSnapshot is an immutable read of the active working set.
type railVirtualGroupsSnapshot struct {
	Groups []*railVirtualGroup
	Gen    uint64
	Err    error
}

func (s *railVirtualGroupsStore) current() railVirtualGroupsSnapshot {
	if s == nil {
		return railVirtualGroupsSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return railVirtualGroupsSnapshot{Gen: s.gen, Err: s.err}
	}
	return railVirtualGroupsSnapshot{Groups: s.doc.Groups, Gen: s.gen}
}

// generation is the in-memory generation included in the rail source stamp.
func (s *railVirtualGroupsStore) generation() uint64 {
	return s.current().Gen
}

// close checkpoints and releases the held SQLite connection.
func (s *railVirtualGroupsStore) close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	db := s.db
	s.db = nil
	s.mu.Unlock()
	if db == nil {
		return nil
	}
	_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return db.Close()
}

// railVirtualGroupsRequest is the route body. Ops: create, rename, delete,
// reorder, assign, move, unassign.
type railVirtualGroupsRequest struct {
	Op      string `json:"op"`
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	RID     string `json:"rid,omitempty"`
	Group   string `json:"group,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

type railVirtualGroupsAnswer struct {
	Reason  string
	Changed bool
	Gen     uint64
}

// railVirtualSessionKind classifies a session row for assignment eligibility.
type railVirtualSessionKind int

const (
	railVirtualUnknown railVirtualSessionKind = iota
	railVirtualEligible
	railVirtualChild
	railVirtualEnded
	railVirtualUnadmitted
)

// railVirtualFacts is the live rail evidence assignment ops validate against:
// eligibility uses physical nesting and workspace/worktree admission, not the
// base rail facts alone.
type railVirtualFacts struct {
	kinds map[string]railVirtualSessionKind
}

func (f railVirtualFacts) kind(id string) railVirtualSessionKind {
	if f.kinds == nil {
		return railVirtualUnknown
	}
	if k, ok := f.kinds[id]; ok {
		return k
	}
	return railVirtualUnknown
}

func (f railVirtualFacts) known(id string) bool {
	if f.kinds == nil {
		return false
	}
	_, ok := f.kinds[id]
	return ok
}

func validVirtualGroupName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > railVirtualGroupNameMaxRunes || !utf8.ValidString(name) {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return name, true
}

func (d *railVirtualGroupsDoc) nameTaken(name, exceptID string) bool {
	for _, g := range d.Groups {
		if g == nil || g.ID == exceptID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(g.Name), name) {
			return true
		}
	}
	return false
}

func newVirtualGroupID(doc *railVirtualGroupsDoc) string {
	for attempt := 0; attempt < 16; attempt++ {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			id := "vg-" + hex.EncodeToString(b[:])
			if doc.groupByID(id) == nil {
				return id
			}
		}
	}
	// Fallback that still yields a stable, unique ID; collisions are avoided
	// with a suffix loop.
	base := fmt.Sprintf("vg-%x", time.Now().UnixNano())
	id := base
	for n := 1; doc.groupByID(id) != nil; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func (d *railVirtualGroupsDoc) removeMember(rid string) bool {
	for _, g := range d.Groups {
		if g == nil {
			continue
		}
		for i, id := range g.Members {
			if id == rid {
				g.Members = append(g.Members[:i], g.Members[i+1:]...)
				return true
			}
		}
	}
	if d.orphans != nil {
		for gid, ids := range d.orphans {
			for i, id := range ids {
				if id == rid {
					d.orphans[gid] = append(ids[:i], ids[i+1:]...)
					return true
				}
			}
		}
	}
	return false
}

// apply runs one op against the active working set. Validation failures
// return a reason and change nothing. A changed state commits one WAL
// transaction and increments the persisted generation; unchanged state writes
// nothing.
func (s *railVirtualGroupsStore) apply(req railVirtualGroupsRequest, facts railVirtualFacts, loaded bool, retain func(string) bool) (railVirtualGroupsAnswer, error) {
	if s == nil {
		return railVirtualGroupsAnswer{Reason: vgStore}, errors.New("no virtual groups store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return railVirtualGroupsAnswer{Reason: vgStore, Gen: s.gen}, errRailVirtualGroupsClosed
	}
	if s.err != nil {
		gen := s.gen
		if errors.Is(s.err, errRailVirtualGroupsNewer) {
			return railVirtualGroupsAnswer{Reason: vgStore, Gen: gen}, s.err
		}
		return railVirtualGroupsAnswer{Reason: vgStore, Gen: gen}, s.err
	}
	if s.db == nil {
		return railVirtualGroupsAnswer{Reason: vgStore, Gen: s.gen}, errors.New("virtual groups store is not open")
	}
	before := s.doc
	next := before.clone()
	if reason := applyRailVirtualGroupsOp(next, req, facts, loaded); reason != "" {
		return railVirtualGroupsAnswer{Reason: reason, Gen: s.gen}, nil
	}
	if loaded {
		pruneRailVirtualGroups(next, facts, retain)
	}
	next.normalize()
	if railVirtualGroupsEqual(before, next) {
		return railVirtualGroupsAnswer{Gen: s.gen}, nil
	}
	nextGen := uint64(s.now().UnixMicro())
	if nextGen <= s.gen {
		nextGen = s.gen + 1
	}
	if err := s.writeLocked(before, next, nextGen); err != nil {
		return railVirtualGroupsAnswer{Reason: vgStore, Gen: s.gen}, err
	}
	next.gen = nextGen
	s.doc, s.gen = next, nextGen
	return railVirtualGroupsAnswer{Changed: true, Gen: nextGen}, nil
}

func applyRailVirtualGroupsOp(doc *railVirtualGroupsDoc, req railVirtualGroupsRequest, facts railVirtualFacts, loaded bool) string {
	switch req.Op {
	case "create":
		name, ok := validVirtualGroupName(req.Name)
		if !ok {
			return vgName
		}
		if doc.nameTaken(name, "") {
			return vgDuplicate
		}
		doc.Groups = append(doc.Groups, &railVirtualGroup{ID: newVirtualGroupID(doc), Name: name, Position: len(doc.Groups)})
		return ""
	case "rename":
		g := doc.groupByID(req.ID)
		if g == nil {
			return vgGroup
		}
		name, ok := validVirtualGroupName(req.Name)
		if !ok {
			return vgName
		}
		if doc.nameTaken(name, g.ID) {
			return vgDuplicate
		}
		g.Name = name
		return ""
	case "delete":
		g := doc.groupByID(req.ID)
		if g == nil {
			return vgGroup
		}
		if len(g.Members) > 0 && !req.Confirm {
			return vgConfirm
		}
		for i, x := range doc.Groups {
			if x != nil && x.ID == g.ID {
				doc.Groups = append(doc.Groups[:i], doc.Groups[i+1:]...)
				break
			}
		}
		if doc.orphans != nil {
			delete(doc.orphans, g.ID)
		}
		return ""
	case "reorder":
		g := doc.groupByID(req.ID)
		if g == nil {
			return vgGroup
		}
		ref, after, given, ok := req.place()
		if !ok {
			return vgInvalid
		}
		if !given {
			return vgInvalid
		}
		t := doc.groupByID(ref)
		if t == nil {
			return vgGroup
		}
		if ref == g.ID {
			return vgSelf
		}
		ids := make([]string, 0, len(doc.Groups))
		for _, x := range doc.Groups {
			if x != nil {
				ids = append(ids, x.ID)
			}
		}
		ids = moveStringBeforeAfter(ids, g.ID, ref, after)
		byID := map[string]*railVirtualGroup{}
		for _, x := range doc.Groups {
			if x != nil {
				byID[x.ID] = x
			}
		}
		ordered := make([]*railVirtualGroup, 0, len(doc.Groups))
		for _, id := range ids {
			if x := byID[id]; x != nil {
				x.Position = len(ordered)
				ordered = append(ordered, x)
			}
		}
		doc.Groups = ordered
		return ""
	case "assign", "move":
		g := doc.groupByID(req.Group)
		if g == nil {
			return vgGroup
		}
		if req.RID == "" {
			return vgInvalid
		}
		switch facts.kind(req.RID) {
		case railVirtualEligible:
		case railVirtualChild:
			return vgChild
		case railVirtualEnded:
			return vgEnded
		case railVirtualUnadmitted:
			return vgUnadmitted
		default:
			if !loaded {
				return vgRetry
			}
			return vgUnknown
		}
		if req.Op == "move" {
			ref, after, given, ok := req.place()
			if !ok {
				return vgInvalid
			}
			if given {
				if ref == req.RID {
					return vgSelf
				}
				found := false
				for _, id := range g.Members {
					if id == ref {
						found = true
						break
					}
				}
				if !found {
					if doc.memberGroup(ref) != nil {
						return vgGroup
					}
					return vgUnknown
				}
			}
			old := doc.memberGroup(req.RID)
			if old == g {
				members := append([]string(nil), g.Members...)
				if given {
					members = moveStringBeforeAfter(members, req.RID, ref, after)
				} else {
					members = append(removeString(members, req.RID), req.RID)
				}
				g.Members = members
				return ""
			}
			doc.removeMember(req.RID)
			if given {
				g.Members = insertStringBeforeAfter(g.Members, req.RID, ref, after)
			} else {
				g.Members = append(g.Members, req.RID)
			}
			return ""
		}
		if old := doc.memberGroup(req.RID); old == g {
			return ""
		}
		doc.removeMember(req.RID)
		g.Members = append(g.Members, req.RID)
		return ""
	case "unassign":
		if req.RID == "" {
			return vgInvalid
		}
		if doc.removeMember(req.RID) {
			return ""
		}
		switch facts.kind(req.RID) {
		case railVirtualEligible, railVirtualChild, railVirtualEnded:
			return ""
		case railVirtualUnadmitted:
			return vgUnadmitted
		default:
			if !loaded {
				return vgRetry
			}
			return vgUnknown
		}
	default:
		return vgInvalid
	}
}

func (r railVirtualGroupsRequest) place() (ref string, after, given, ok bool) {
	switch {
	case r.Before != "" && r.After != "":
		return "", false, false, false
	case r.After != "":
		return r.After, true, true, true
	case r.Before != "":
		return r.Before, false, true, true
	}
	return "", false, false, true
}

func removeString(ids []string, target string) []string {
	for i, id := range ids {
		if id == target {
			return append(ids[:i], ids[i+1:]...)
		}
	}
	return ids
}

func moveStringBeforeAfter(ids []string, id, ref string, after bool) []string {
	ids = removeString(ids, id)
	return insertStringBeforeAfter(ids, id, ref, after)
}

func insertStringBeforeAfter(ids []string, id, ref string, after bool) []string {
	at := len(ids)
	for i, x := range ids {
		if x == ref {
			at = i
			if after {
				at++
			}
			break
		}
	}
	ids = append(ids, "")
	copy(ids[at+1:], ids[at:])
	ids[at] = id
	return ids
}

func pruneRailVirtualGroups(doc *railVirtualGroupsDoc, facts railVirtualFacts, retain func(string) bool) {
	known := func(rid string) bool {
		return facts.known(rid) || (retain != nil && retain(rid))
	}
	for _, g := range doc.Groups {
		if g == nil {
			continue
		}
		kept := g.Members[:0]
		for _, rid := range g.Members {
			if known(rid) {
				kept = append(kept, rid)
			}
		}
		g.Members = kept
	}
	if doc.orphans != nil {
		for gid, ids := range doc.orphans {
			kept := ids[:0]
			for _, rid := range ids {
				if known(rid) {
					kept = append(kept, rid)
				}
			}
			if len(kept) == 0 {
				delete(doc.orphans, gid)
			} else {
				doc.orphans[gid] = kept
			}
		}
	}
}

func railVirtualGroupsEqual(a, b *railVirtualGroupsDoc) bool {
	if len(a.Groups) != len(b.Groups) {
		return false
	}
	for i := range a.Groups {
		x, y := a.Groups[i], b.Groups[i]
		if x == nil || y == nil {
			if x != y {
				return false
			}
			continue
		}
		if x.ID != y.ID || x.Name != y.Name || x.Position != y.Position || len(x.Members) != len(y.Members) {
			return false
		}
		for j := range x.Members {
			if x.Members[j] != y.Members[j] {
				return false
			}
		}
	}
	if len(a.orphans) != len(b.orphans) {
		return false
	}
	for gid, ids := range a.orphans {
		other := b.orphans[gid]
		if len(other) != len(ids) {
			return false
		}
		for i := range ids {
			if ids[i] != other[i] {
				return false
			}
		}
	}
	return true
}

// writeLocked commits one WAL transaction with the changed groups, members,
// and generation. Unknown columns are left untouched by upserts; only rows
// removed by the op/prune are deleted.
func (s *railVirtualGroupsStore) writeLocked(before, after *railVirtualGroupsDoc, nextGen uint64) error {
	ctx, err := wssqlite.DriverContext(context.Background())
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO virtual_groups_meta(key, value) VALUES('gen', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprint(nextGen)); err != nil {
		return err
	}
	for _, g := range after.Groups {
		if g == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO virtual_groups(id, name, position) VALUES(?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, position = excluded.position`, g.ID, g.Name, g.Position); err != nil {
			return err
		}
		for pos, rid := range g.Members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO virtual_group_members(rid, group_id, position) VALUES(?, ?, ?) ON CONFLICT(rid) DO UPDATE SET group_id = excluded.group_id, position = excluded.position`, rid, g.ID, pos); err != nil {
				return err
			}
		}
	}
	// Delete removed groups.
	for _, g := range before.Groups {
		if g != nil && after.groupByID(g.ID) == nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM virtual_groups WHERE id = ?`, g.ID); err != nil {
				return err
			}
		}
	}
	// Delete members that are no longer present anywhere in the new state.
	keepMembers := map[string]bool{}
	for _, g := range after.Groups {
		if g == nil {
			continue
		}
		for _, rid := range g.Members {
			keepMembers[rid] = true
		}
	}
	// Orphan members (unknown group reference) are preserved when unchanged;
	// prune removes them when loaded, so write their retained state too.
	for _, ids := range after.orphans {
		for _, rid := range ids {
			keepMembers[rid] = true
		}
	}
	for _, g := range before.Groups {
		if g == nil {
			continue
		}
		for _, rid := range g.Members {
			if !keepMembers[rid] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM virtual_group_members WHERE rid = ?`, rid); err != nil {
					return err
				}
			}
		}
	}
	for gid, ids := range before.orphans {
		for _, rid := range ids {
			if !keepMembers[rid] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM virtual_group_members WHERE rid = ? AND group_id = ?`, rid, gid); err != nil {
					return err
				}
			}
		}
	}
	// Orphan members retained by an unchanged write stay in their original
	// group; write them explicitly in case their position row needs repair.
	for gid, ids := range after.orphans {
		for pos, rid := range ids {
			if _, err := tx.ExecContext(ctx, `INSERT INTO virtual_group_members(rid, group_id, position) VALUES(?, ?, ?) ON CONFLICT(rid) DO UPDATE SET group_id = excluded.group_id, position = excluded.position`, rid, gid, pos); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// withOrphans attaches preserved members whose group_id is unknown to the
// document for a later read (used by tests and diagnostics).
func (d *railVirtualGroupsDoc) withOrphans() map[string][]string {
	if d == nil || d.orphans == nil {
		return map[string][]string{}
	}
	out := make(map[string][]string, len(d.orphans))
	for k, v := range d.orphans {
		out[k] = append([]string(nil), v...)
	}
	return out
}
