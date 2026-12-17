package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"hash/maphash"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	whiteboardExecuteTool      = "whiteboard.execute"
	whiteboardExecutorPlaybook = "whiteboard-executor"
	boardSidecarMarkerName     = "board-sidecar.json"
)

type boardSidecarMarker struct {
	ChildKey string `json:"child_key"`
	BoardKey string `json:"board_key"`
}

// The immutable type-5 marker lives in sessions.db's board_sidecar column.
// Production issuance commits the marker with the key claim; this test-only
// helper preserves the write-once check and never replaces an existing
// identity, even on retry.
func (s *sessionStore) writeBoardSidecarMarker(key, boardKey string) error {
	if !sessionKeyFilenamePattern.MatchString(key) || !sessionKeyFilenamePattern.MatchString(boardKey) || key == boardKey {
		return errSessionNotFound
	}
	d, err := s.dirs()
	if err != nil {
		return errors.New("cannot lock whiteboard executor identity")
	}
	data, err := json.Marshal(boardSidecarMarker{ChildKey: key, BoardKey: boardKey})
	if err != nil {
		return err
	}
	unlock := s.lockSessionKey(d, key)
	defer unlock()

	var written bool
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if err := db.ensureKey(key); err != nil {
			return err
		}
		var werr error
		written, werr = db.writeBoardSidecarOnce(key, data)
		return werr
	}); err != nil {
		if errors.Is(err, errSessionNotFound) {
			return errors.New("cannot write whiteboard executor identity")
		}
		return errors.New("cannot write whiteboard executor identity")
	}
	if !written {
		return errors.New("whiteboard executor identity already exists or is inaccessible")
	}
	s.invalidateBoardSidecar(key)
	return nil
}

// Issuers can be on other connections, including standalone stores with
// no shared record cache. Fence in-flight reads without retaining a map of
// retired keys. A hash collision only causes a cold lookup.
var (
	sidecarSeed        = maphash.MakeSeed()
	sidecarGenerations [4096]atomic.Uint64
)

func sidecarGeneration(key string) *atomic.Uint64 {
	return &sidecarGenerations[maphash.String(sidecarSeed, key)%uint64(len(sidecarGenerations))]
}

func (s *sessionStore) sidecarCacheFor(d sessionDirs) *boardSidecarCache {
	if s == nil {
		return nil
	}
	if s.records != nil {
		return &s.records.sidecar
	}
	return &s.boardSidecar
}

func (s *sessionStore) invalidateBoardSidecar(key string) {
	sidecarGeneration(key).Add(1)
	if s == nil {
		return
	}
	d, err := s.dirs()
	if err != nil {
		s.boardSidecar.clear()
		if s.records != nil {
			s.records.sidecar.clear()
		}
		return
	}
	cacheKey := sidecarCacheKey(d.cacheRoot(), key)
	s.boardSidecar.delete(cacheKey)
	if s.records != nil {
		s.records.sidecar.delete(cacheKey)
	}
}

// A malformed or unreadable marker restricts the child but grants nothing.
// Only immutable identity is cached. The current binding is always read live.
func (s *sessionStore) boardSidecarBoardKey(key string) (string, bool) {
	return s.readBoardSidecarMarker(key, true)
}

// Admission and recovery require fresh evidence even if the key was pruned.
// Other callers can probe an unpublished claim, so a marker miss alone is
// never sufficient to cache absence.
func (s *sessionStore) readBoardSidecarMarker(key string, useCache bool) (string, bool) {
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", true
	}
	if useCache {
		return s.lookupBoardSidecar(d, key, false)
	}
	return s.readBoardSidecarMarkerFresh(d, key)
}

type boardSidecarProof struct {
	root string
}

type boardSidecarProofResult int

const (
	boardSidecarProofInvalid boardSidecarProofResult = iota
	boardSidecarProofMissing
	boardSidecarProofValid
)

// boardSidecarProof validates fresh SQL evidence for an admitted executor:
// the previously claimed immutable marker, matching policy parent, and both
// child and board identities rooted together. Runner records and live binding
// are checked by callers outside the SQL lock.
func (s *sessionStore) boardSidecarProof(boardKey, childKey string) (boardSidecarProof, boardSidecarProofResult) {
	d, err := s.dirs()
	if err != nil {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	return s.boardSidecarProofIn(d, boardKey, childKey)
}

func (s *sessionStore) boardSidecarProofIn(d sessionDirs, boardKey, childKey string) (boardSidecarProof, boardSidecarProofResult) {
	if boardKey == "" || childKey == "" || boardKey == childKey ||
		!sessionKeyFilenamePattern.MatchString(boardKey) || !sessionKeyFilenamePattern.MatchString(childKey) {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	var (
		childIdentity, parentIdentity []byte
		childPolicy                   string
		marker                        []byte
		markerIsNull                  bool
		childExists, parentExists     bool
	)
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if err := db.ensureKey(childKey); err != nil {
			return err
		}
		if err := db.ensureKey(boardKey); err != nil {
			return err
		}
		db.mu.Lock()
		defer db.mu.Unlock()
		rows, err := db.db.QueryContext(context.Background(),
			`SELECT key, identity, policy_parent, board_sidecar, board_sidecar IS NULL FROM sessions WHERE key IN (?, ?)`,
			childKey, boardKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key, policy string
			var identity, raw []byte
			var isNull bool
			if err := rows.Scan(&key, &identity, &policy, &raw, &isNull); err != nil {
				return err
			}
			switch key {
			case childKey:
				childExists = true
				childIdentity = append([]byte(nil), identity...)
				childPolicy = policy
				markerIsNull = isNull
				if !isNull {
					marker = append([]byte(nil), raw...)
				}
			case boardKey:
				parentExists = true
				parentIdentity = append([]byte(nil), identity...)
			}
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	if err != nil {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	if !childExists {
		return boardSidecarProof{}, boardSidecarProofMissing
	}
	if !parentExists {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	child, err := parseSessionIdentity(childIdentity)
	if err != nil {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	parent, err := parseSessionIdentity(parentIdentity)
	if err != nil {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	if child.Root == "" || child.Root != parent.Root ||
		child.Scope != string(roleLead) || child.Parent != boardKey || child.CompanionRole != "" ||
		parent.Scope != string(roleLead) || parent.Parent != "" || parent.CompanionRole != "" {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	if strings.TrimSpace(childPolicy) != boardKey {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	owner, marked := decodeBoardSidecarMarker(childKey, marker)
	if markerIsNull || !marked || owner != boardKey {
		return boardSidecarProof{}, boardSidecarProofInvalid
	}
	return boardSidecarProof{root: child.Root}, boardSidecarProofValid
}

// decodeBoardSidecarMarker returns marked=true for both a valid and a
// malformed stored marker, and false only for SQL NULL (absence).
func decodeBoardSidecarMarker(key string, data []byte) (string, bool) {
	var m boardSidecarMarker
	if json.Unmarshal(data, &m) != nil || m.ChildKey != key ||
		!sessionKeyFilenamePattern.MatchString(m.BoardKey) || m.BoardKey == key {
		return "", true
	}
	return m.BoardKey, true
}

func (s *sessionStore) readBoardSidecarMarkerFresh(d sessionDirs, key string) (string, bool) {
	var boardKey string
	var marked bool
	err := s.withSessionDB(d, func(db *sessionDB) error {
		raw, exists, isNull, qerr := db.readBoardSidecarColumn(key, true)
		if qerr != nil {
			boardKey, marked = "", true
			return nil
		}
		if !exists || isNull {
			boardKey, marked = "", false
			return nil
		}
		boardKey, marked = decodeBoardSidecarMarker(key, raw)
		return nil
	})
	if err != nil {
		return "", true
	}
	return boardKey, marked
}

// lookupBoardSidecar uses the bounded generation-safe classification cache.
// The listing already read the child record; a row that vanished during that
// walk stays private (marked=true) rather than caching absence.
func (s *sessionStore) lookupBoardSidecar(d sessionDirs, key string, listing bool) (string, bool) {
	var boardKey string
	var marked bool
	err := s.withSessionDB(d, func(db *sessionDB) error {
		boardKey, marked = s.lookupBoardSidecarDB(d, db, key, listing)
		return nil
	})
	if err != nil {
		return "", true
	}
	return boardKey, marked
}

func (s *sessionStore) lookupBoardSidecarDB(d sessionDirs, db *sessionDB, key string, listing bool) (string, bool) {
	gen := sidecarGeneration(key).Load()
	cache := s.sidecarCacheFor(d)
	cacheKey := sidecarCacheKey(d.cacheRoot(), key)
	if hit, ok := cache.load(cacheKey, gen); ok {
		return hit.boardKey, hit.marked
	}
	raw, exists, isNull, err := db.readBoardSidecarColumn(key, true)
	if err != nil {
		return "", true
	}
	if !exists {
		if listing {
			return "", true
		}
		return "", false
	}
	entry := boardSidecarCacheEntry{generation: gen}
	if !isNull {
		entry.boardKey, entry.marked = decodeBoardSidecarMarker(key, raw)
	}
	cache.store(cacheKey, entry)
	return entry.boardKey, entry.marked
}

// inspectFresh reads key's identity straight from sessions.db, bypassing the
// in-memory identity cache so a pruned credential cannot be resurrected.
func (s *sessionStore) inspectFresh(d sessionDirs, key string) (sessionEntry, bool, error) {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return sessionEntry{}, false, nil
	}
	var entry sessionEntry
	var found bool
	err := s.withSessionDB(d, func(db *sessionDB) error {
		if err := db.ensureKey(key); err != nil {
			return err
		}
		raw, exists, qerr := db.readIdentityColumn(key)
		if qerr != nil || !exists {
			return qerr
		}
		record, perr := parseSessionIdentity(raw)
		if perr != nil {
			return perr
		}
		entry = sessionEntry{
			root:          record.Root,
			scope:         toolRole(record.Scope),
			parent:        record.Parent,
			companionRole: record.CompanionRole,
		}
		found = true
		return nil
	})
	if err != nil {
		return sessionEntry{}, false, err
	}
	return entry, found, nil
}

func (s *Server) boardSidecarLead(key string) (wsagent.Record, bool) {
	reader := s.agentRecordReader()
	if reader == nil || key == "" {
		return wsagent.Record{}, false
	}
	rec, ok := reader.RecordByReplyID(wsmailbox.ReplyID(key))
	if !ok || rec.WSKey != key || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" ||
		rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.RetiredNonRecoverable || rec.CloneIncomplete || !rec.BoardSidecarEnabled {
		return wsagent.Record{}, false
	}
	// Card-bound subordinates can have a parentless lead record.
	if host, ok := reader.(interface{ IsChild(string) bool }); ok && host.IsChild(wsmailbox.ReplyID(key)) {
		return wsagent.Record{}, false
	}
	return rec, true
}

func (s *Server) boardSidecarEnabled(key string) bool {
	_, ok := s.boardSidecarLead(key)
	return ok
}

func (s *Server) boardExecuteAllowed(key string, entry sessionEntry) bool {
	return entry.isTopLevelLead() && entry.companionRole == "" && key != "" && key == s.hostedSessionKey() &&
		(s.conversation == "" || s.conversation == wsmailbox.ReplyID(key)) && s.agents != nil && s.boardSidecarEnabled(key)
}

// Worker calls require a live child as well as a live binding. The
// creator checks the binding alone before the child record is published.
func (s *Server) boardSidecarFor(key string, entry sessionEntry) (*subleadBoard, bool) {
	if s.routerExplore {
		live, ok := s.routerExploreSession()
		if !ok || s.routerBoard == nil || entry != live || key != s.connectionSessionKey() {
			return nil, false
		}
		return &subleadBoard{callerKey: key, boardKey: live.parent, sidecar: true}, true
	}
	board, ok := s.boundBoardSidecar(key, entry)
	if !ok {
		return nil, false
	}
	rec, ok := s.agentRecordReader().RecordByReplyID(wsmailbox.ReplyID(key))
	if !ok || !rec.BoardSidecarFor(board.boardKey, key) || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
		return nil, false
	}
	return board, true
}

func (s *Server) boundBoardSidecar(key string, entry sessionEntry) (*subleadBoard, bool) {
	if key == "" || entry.scope != roleLead || entry.parent == "" || entry.companionRole != "" || key == entry.parent {
		return nil, false
	}
	boardKey := entry.parent
	proof, result := s.sessions.boardSidecarProof(boardKey, key)
	if result != boardSidecarProofValid || entry.root != proof.root {
		return nil, false
	}
	lead, ok := s.boardSidecarLead(boardKey)
	if !ok || lead.BoardSidecarKey != key {
		return nil, false
	}
	return &subleadBoard{callerKey: key, boardKey: boardKey, sidecar: true}, true
}

// A lead can normally supply a descendant key. Only an authenticated MCP
// worker connection may exercise the executor's authority.
func (s *Server) boardSidecarCaller(key string) bool {
	return key != "" && s.conversation == wsmailbox.ReplyID(key) && s.connectionSessionKey() == key && s.readOnlyAuthority()
}

func isBoardSidecarTool(name string) bool {
	return slices.Contains(wsagent.BoardSidecarWSTools, name)
}

func isRawBoardTool(name string) bool {
	return isWhiteboardTool(name) || name == whiteboardLoadTool
}

func (s *Server) rawBoardHidden(key string, entry sessionEntry) bool {
	if hosted := s.hostedSessionKey(); hosted != "" && hosted != key && s.boardSidecarEnabled(hosted) {
		return true
	}
	return entry.isTopLevelLead() && s.boardSidecarEnabled(key)
}

// boardDiscovery is the live part of the tool catalog key. Revocation must
// also invalidate cached executor and nested explorer catalogs.
type boardDiscovery struct {
	Execute, HideRaw, SidecarMarked, Sidecar, NestedExplore bool
	ExplorerMarked, Explorer                                bool
}

func (s *Server) boardDiscoveryFor(key string, entry sessionEntry) boardDiscovery {
	var access boardDiscovery
	if key == "" {
		return access
	}
	if s.routerBoard != nil {
		access.SidecarMarked = true
		_, access.Sidecar = s.boardSidecarFor(key, entry)
		return access
	}
	access.HideRaw = s.rawBoardHidden(key, entry)
	switch {
	case entry.isTopLevelLead():
		access.Execute = access.HideRaw && (s.boardExecuteAllowed(key, entry) || s.connectionDescriptor().leadRender && entry.companionRole == "")
	case entry.scope == roleLead && entry.parent != "":
		_, access.SidecarMarked = s.sessions.boardSidecarBoardKey(key)
		if access.SidecarMarked && s.boardSidecarCaller(key) {
			_, access.Sidecar = s.boardSidecarFor(key, entry)
			access.NestedExplore = access.Sidecar && s.sidecarExplorerRunner() != nil
		}
	case entry.scope == roleLeaf && entry.parent != "":
		_, access.ExplorerMarked = s.sessions.boardExplorerBoardKey(key)
		if access.ExplorerMarked {
			_, access.Explorer = s.boardExplorerFor(key, entry)
		}
	}
	return access
}

func (a boardDiscovery) visible(name string) bool {
	switch {
	case name == whiteboardExecuteTool:
		return a.Execute
	case a.HideRaw && isRawBoardTool(name):
		return false
	case a.SidecarMarked:
		return a.Sidecar && isBoardSidecarTool(name) && (name != whiteboardExploreTool || a.NestedExplore)
	case a.ExplorerMarked:
		return a.Explorer && (isBoardExplorerTool(name) || name == "do" || name == "doc" || name == "call")
	default:
		return name != whiteboardReadReferencedTool
	}
}

// A storage error can include the owner's session directory. Redact the
// borrowed key without changing response shape, images or error status.
func redactBoardKey(resp *response, key string) {
	if key == "" {
		return
	}
	clean := func(text string) string { return strings.ReplaceAll(text, key, "[redacted]") }
	if resp.Error != nil {
		resp.Error.Message = clean(resp.Error.Message)
	}
	result, _ := resp.Result.(map[string]any)
	switch blocks := result["content"].(type) {
	case []map[string]string:
		for _, block := range blocks {
			if block["type"] == "text" {
				block["text"] = clean(block["text"])
			}
		}
	case []contentBlock:
		for i := range blocks {
			if blocks[i].Type == "text" {
				blocks[i].Text = clean(blocks[i].Text)
			}
		}
	}
}
