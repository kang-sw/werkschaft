package mcp

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wsagent"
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

// The runner checked the original credential and parent before calling.
// A missing key is recoverable while its immutable marker survives. Never
// repair a conflicting identity or a transient read.
func (s *Server) recoverBoardExecutorKey(board, child string, rec wsagent.Record) error {
	unavailable := errors.New("whiteboard executor binding unavailable")
	entry, found, transient := s.sessions.inspect(child)
	if transient || child == board {
		return unavailable
	}
	// When the key disappeared the entire directory may have expired.
	// A warm marker cache cannot authorize recreating an unmarked key.
	var owner string
	var marked bool
	if found {
		owner, marked = s.sessions.boardSidecarBoardKey(child)
	} else {
		owner, marked = s.sessions.readBoardSidecarMarker(child, false)
	}
	if !found && !marked {
		return wsagent.ErrBoardSidecarUnavailable
	}
	if !marked || owner != board {
		return unavailable
	}
	if found {
		if entry.scope != roleLead || entry.parent != board || entry.companionRole != "" {
			return unavailable
		}
	} else if rec.WSKey != "" && rec.ClosedAt == "" && !rec.RetiredNonRecoverable {
		keys := &AgentKeyStore{store: s.sessions}
		if err := keys.EnsurePlaybookChild(rec.Root, child, *rec.PlaybookCredential); err != nil {
			return unavailable
		}
	}
	return nil
}
