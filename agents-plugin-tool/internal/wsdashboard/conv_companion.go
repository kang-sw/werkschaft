package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Companion-work (Brain) conversation access: the Brain reads the user's
// sessions as a guest. It never sees an unlisted session — every companion
// session registers unlisted, the Brain included — and its read-only peeks
// (ConvPeekTarget, ConvBoard) also refuse archived (hidden) sessions. Every
// refusal says "not found", so a refused session's existence never leaks.

// convCompanionRefusal refuses a companion-work read of sessionID unless the
// in-memory index lists it.
func (d *Daemon) convCompanionRefusal(sessionID string) error {
	if d == nil || d.index == nil {
		return fmt.Errorf("session %q not found", sessionID)
	}
	if s, ok := d.index.Session(sessionID); !ok || s.Unlisted || d.isMiniSession(sessionID) {
		return fmt.Errorf("session %q not found", sessionID)
	}
	return nil
}

// ConvPeekTarget is the listed, visible session a read-only peek reads.
type ConvPeekTarget struct {
	SessionID string `json:"session_id"`
	Label     string `json:"label,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Status    string `json:"status"`
	HasBoard  bool   `json:"has_board,omitempty"`
	OpenAsks  int    `json:"open_asks,omitempty"`
}

// ConvPeekTarget resolves sessionID for a read-only peek from memory: it
// refuses an unknown, unlisted (companion), or archived (hidden) session.
func (d *Daemon) ConvPeekTarget(ctx context.Context, sessionID string) (ConvPeekTarget, error) {
	_ = ctx
	s, err := d.convPeekSession(sessionID)
	if err != nil {
		return ConvPeekTarget{}, err
	}
	snap, hasSnap := d.agentRecord(s.ReplyID)
	t := ConvPeekTarget{
		SessionID: s.ReplyID,
		Label:     s.Label,
		Workspace: normalizeWorkspace(s.Project),
		Status:    classifyConvStatus(s, snap, hasSnap),
		HasBoard:  s.HasBoard,
		OpenAsks:  openAskCount(s),
	}
	if t.Workspace == "" && hasSnap {
		t.Workspace = normalizeWorkspace(snap.Root)
	}
	return t, nil
}

func (d *Daemon) convPeekSession(sessionID string) (Session, error) {
	sessionID = strings.TrimSpace(sessionID)
	if !ValidReplyID(sessionID) {
		return Session{}, fmt.Errorf("invalid session_id %q", sessionID)
	}
	if d == nil || d.index == nil {
		return Session{}, errors.New("session index is unavailable")
	}
	s, ok := d.index.Session(sessionID)
	if !ok || s.Unlisted || s.Hidden || s.Lifecycle == SessionArchived || d.isMiniSession(sessionID) {
		return Session{}, fmt.Errorf("session %q not found", sessionID)
	}
	return s, nil
}

// BoardQuerySource answers a read-only query over a session's whiteboard in
// the board query grammar, rendered as text. ok is false when the session has
// no board; problems lists payload errors. The read must not renew the
// board's idle lease or write anything.
type BoardQuerySource interface {
	QueryBoard(reg Registration, payload any) (text string, ok bool, problems []string, err error)
}

var errBoardReadsUnavailable = errors.New("board reads are unavailable in this daemon")

// QueryBoard forwards a board peek to the configured source (the daemon's
// source is always this wrapper); an agent conversation has no board.
func (s agentSessions) QueryBoard(reg Registration, payload any) (string, bool, []string, error) {
	if reg.Agent {
		return "", false, nil, nil
	}
	if bs, ok := s.inner.(BoardQuerySource); ok {
		return bs.QueryBoard(reg, payload)
	}
	return "", false, nil, errBoardReadsUnavailable
}

// ConvBoardRequest configures Daemon.ConvBoard.
type ConvBoardRequest struct {
	SessionID string
	// Payload is the optional board query (topic, ids, status, text, depth,
	// ...); nil reads the default overview.
	Payload any
}

// ConvBoardResponse is a read-only board peek.
type ConvBoardResponse struct {
	ConvPeekTarget
	// OpenAskIDs excludes daemon-held (user-deferred) asks.
	OpenAskIDs []string `json:"open_ask_ids,omitempty"`
	Board      string   `json:"board,omitempty"`
}

// ConvBoardProblems reports a board query payload the grammar refused.
type ConvBoardProblems struct{ Problems []string }

func (e *ConvBoardProblems) Error() string {
	return "invalid board query: " + strings.Join(e.Problems, "; ")
}

// ConvBoard peeks a listed, visible session's whiteboard: its topics, panels,
// log, and open asks. It never writes or answers anything on the board.
func (d *Daemon) ConvBoard(ctx context.Context, req ConvBoardRequest) (ConvBoardResponse, error) {
	t, err := d.ConvPeekTarget(ctx, req.SessionID)
	if err != nil {
		return ConvBoardResponse{}, err
	}
	if err := d.index.hydratePending(t.SessionID); err != nil {
		return ConvBoardResponse{}, err
	}
	// Re-resolve visibility and board metadata after the targeted read.
	t, err = d.ConvPeekTarget(ctx, t.SessionID)
	if err != nil {
		return ConvBoardResponse{}, err
	}
	res := ConvBoardResponse{ConvPeekTarget: t}
	if s, ok := d.index.Session(t.SessionID); ok {
		// Held asks are user-deferred; the companion never surfaces them.
		res.OpenAskIDs = strings.Fields(s.OpenUnheldAskIDs)
		if !s.HasBoard {
			return res, nil
		}
		src, has := d.source.(BoardQuerySource)
		if !has {
			return res, errBoardReadsUnavailable
		}
		payload := req.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		text, found, problems, err := src.QueryBoard(s.Registration, payload)
		if err != nil {
			return res, err
		}
		if len(problems) > 0 {
			return res, &ConvBoardProblems{Problems: problems}
		}
		if found {
			res.Board = text
		}
	}
	return res, nil
}
