package mcp

import (
	"errors"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Repeat spawn's overlay and tier walk without rendering another system
// prompt or loading its substitutions on every dispatch.
func (s *Server) resolveBoardExecutorRoute(resolve func(string) (string, error)) error {
	resources, err := s.resolveRsrcRoot("")
	if err != nil {
		return err
	}
	profile, err := s.callerPlaybookProfile(s.hostedSessionKey())
	if err != nil {
		return err
	}
	inline := inlinePlaybookRender{resolve: resolve, boardPlaybook: whiteboardExecutorPlaybook}
	pb, _, _, err := inline.loadPlaybook(whiteboardExecutorPlaybook, s.playbookHarness(), "", func(target string) (wsrsrc.LoadedPlaybook, error) {
		return wsrsrc.LoadFS(resources, whiteboardExecutorPlaybook, target, profile, nil)
	})
	if err != nil {
		return err
	}
	if pb.Meta.Kind == wsrsrc.KindInternal || inline.role != "worker" || inline.webResearchOnly {
		return errors.New("whiteboard executor requires the worker role")
	}
	return nil
}

var errBoardExecutorBinding = errors.New("whiteboard executor binding unavailable")

// The runner checks the original worker before calling. A missing or closed
// conversation can be replaced, but never gets its credential back.
func (s *Server) recoverBoardExecutorKey(board, child string, rec wsagent.Record) error {
	if child == board || !sessionKeyFilenamePattern.MatchString(board) || !sessionKeyFilenamePattern.MatchString(child) {
		return errBoardExecutorBinding
	}
	if rec.WSKey != "" && (!rec.BoardSidecarFor(board, child) || rec.ReplyID != wsmailbox.ReplyID(child) || !filepath.IsAbs(rec.Root)) {
		return errBoardExecutorBinding
	}
	d, err := s.sessions.dirs()
	if err != nil {
		return errBoardExecutorBinding
	}
	// Re-read identity from sessions.db, bypassing every in-memory cache. A
	// stale cache must never resurrect a pruned credential.
	entry, found, err := s.sessions.inspectFresh(d, child)
	if err != nil {
		return errBoardExecutorBinding
	}
	if !found {
		// No durable credential row (or proven legacy import). Replacement is
		// allowed only through the unavailable-child path.
		return wsagent.ErrBoardSidecarUnavailable
	}
	if entry.scope != roleLead || entry.parent != board || entry.companionRole != "" ||
		(rec.WSKey != "" && entry.root != rec.Root) {
		return errBoardExecutorBinding
	}
	owner, marked := s.sessions.readBoardSidecarMarkerFresh(d, child)
	if !marked || owner != board {
		return errBoardExecutorBinding
	}
	if policy, ok := s.sessions.policyParentOf(d, child); !ok || policy != board {
		return errBoardExecutorBinding
	}
	if !s.validBoardExecutorParent(d, board, child, rec) {
		return errBoardExecutorBinding
	}
	return nil
}

// Read both persisted identities afresh and check the current live binding.
func (s *Server) validBoardExecutorParent(d sessionDirs, board, child string, rec wsagent.Record) bool {
	if rec.Parent == nil {
		return false
	}
	if policy, ok := s.sessions.policyParentOf(d, child); !ok || policy != board {
		return false
	}
	parent, found, err := s.sessions.inspectFresh(d, board)
	if err != nil || !found || parent.scope != roleLead || parent.parent != "" ||
		parent.companionRole != "" || parent.root != rec.Root {
		return false
	}
	lead, live := s.boardSidecarLead(board)
	return live && lead.BoardSidecarKey == child && lead.ReplyID == rec.Parent.ReplyID && lead.Root == rec.Root
}
