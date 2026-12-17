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
	// Re-read identity, marker and policy parent from sessions.db in one probe,
	// bypassing every in-memory cache. A stale cache must never resurrect a
	// pruned credential.
	proof, result := s.sessions.boardSidecarProofIn(d, board, child)
	switch result {
	case boardSidecarProofValid:
	case boardSidecarProofMissing:
		// No durable credential row. Replacement is allowed only through the
		// unavailable-child path; never restore a missing row.
		return wsagent.ErrBoardSidecarUnavailable
	default:
		return errBoardExecutorBinding
	}
	if !s.validBoardExecutorLive(board, child, proof, rec) {
		return errBoardExecutorBinding
	}
	return nil
}

// Check the current live binding and ownership after the SQL proof. The runner
// may report a missing record while the durable SQL credential remains valid;
// that case must still allow unavailable-child replacement.
func (s *Server) validBoardExecutorLive(board, child string, proof boardSidecarProof, rec wsagent.Record) bool {
	if rec.WSKey != "" && proof.root != rec.Root {
		return false
	}
	lead, live := s.boardSidecarLead(board)
	if !live || lead.BoardSidecarKey != child || lead.Root != proof.root {
		return false
	}
	if rec.WSKey != "" && (rec.Parent == nil || lead.ReplyID != rec.Parent.ReplyID) {
		return false
	}
	return true
}

// Read both persisted identities afresh and check the current live binding.
func (s *Server) validBoardExecutorParent(d sessionDirs, board, child string, rec wsagent.Record) bool {
	proof, result := s.sessions.boardSidecarProofIn(d, board, child)
	return result == boardSidecarProofValid && s.validBoardExecutorLive(board, child, proof, rec)
}
