package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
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

// The immutable type-5 marker lives outside recordParts. Serialize issuance
// on the child alone and never replace an existing identity, even on retry.
func (s *sessionStore) writeBoardSidecarMarker(key, boardKey string) error {
	if !sessionKeyFilenamePattern.MatchString(key) || !sessionKeyFilenamePattern.MatchString(boardKey) || key == boardKey {
		return errSessionNotFound
	}
	d, err := s.dirs()
	if err != nil {
		return err
	}
	unlock, err := s.lockRecord(d, key)
	if err != nil {
		return errors.New("cannot lock whiteboard executor identity")
	}
	defer unlock()
	path := filepath.Join(d.keyDir(key), boardSidecarMarkerName)
	if _, err := wsstate.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("whiteboard executor identity already exists or is inaccessible")
	}
	data, err := json.Marshal(boardSidecarMarker{ChildKey: key, BoardKey: boardKey})
	if err != nil {
		return err
	}
	if err := s.writeFileAtomic(path, data); err != nil {
		// File errors may contain the newly minted credential.
		return errors.New("cannot write whiteboard executor identity")
	}
	s.boardSidecar.Store(key, boardExplorerCacheEntry{boardKey: boardKey, ok: true})
	return nil
}

// A malformed or unreadable marker restricts the child but grants nothing.
// Only immutable identity is cached. The current binding is always read live.
func (s *sessionStore) boardSidecarBoardKey(key string) (string, bool) {
	if cached, ok := s.boardSidecar.Load(key); ok {
		return cached.boardKey, cached.ok
	}
	return s.readBoardSidecarMarker(key, true)
}

// Enumeration can overlap another connection minting a child. Never
// memoize absence from a listing before that connection installs its marker.
func (s *sessionStore) readBoardSidecarMarker(key string, cacheAbsent bool) (string, bool) {
	d, err := s.dirs()
	if err != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return "", true
	}
	data, err := wsstate.ReadFileOnce(filepath.Join(d.keyDir(key), boardSidecarMarkerName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", true
	}
	entry := boardExplorerCacheEntry{ok: err == nil}
	if err == nil {
		var m boardSidecarMarker
		if json.Unmarshal(data, &m) == nil && m.ChildKey == key && sessionKeyFilenamePattern.MatchString(m.BoardKey) {
			entry.boardKey = m.BoardKey
		}
	}
	if entry.ok || cacheAbsent {
		s.boardSidecar.Store(key, entry)
	}
	return entry.boardKey, entry.ok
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
	boardKey, marked := s.sessions.boardSidecarBoardKey(key)
	if !marked || boardKey != entry.parent {
		return nil, false
	}
	parent, live, _ := s.sessions.inspect(boardKey)
	if !live || !parent.isTopLevelLead() || parent.companionRole != "" {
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
