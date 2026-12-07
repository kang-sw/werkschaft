package mcp

import (
	"fmt"
	"strings"
)

// SetMiniOwnerLookup installs the daemon's trusted, memory-only MiniManager
// lookup. Configure it before serving requests; caller arguments never set it.
func (s *Server) SetMiniOwnerLookup(fn func(string) (string, bool)) {
	s.miniOwnerLookup = fn
}

func miniAssistantAllowsTool(name string) bool {
	if isFSReadTool(name) {
		return true
	}
	switch name {
	case "doc", "do", "call", "workflow_manual", "workflow_state", "runtime.read",
		"config.get", "config.list", "config.resolve_agent", "playbook.read", "infra.read", "convention.read",
		"api.list", "project_tree", "rationale.query", "review.marker", "note.query", "compact",
		"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "git.followups",
		"tickets.query", "tickets.template", "tickets.verify",
		"conv.board", "conv.history", "conv.read", "conv.workspace", "mailbox.send":
		return true
	default:
		return false
	}
}

func (s *Server) miniMailboxGuard(key string, args map[string]any) error {
	deny := func() error {
		return fmt.Errorf("mailbox.send: mini-assistant may send only to its trusted owning lead, with scalar to and no cc or bcc")
	}
	if _, ok := args["cc"]; ok {
		return deny()
	}
	if _, ok := args["bcc"]; ok {
		return deny()
	}
	to, ok := args["to"].(string)
	if !ok || s.miniOwnerLookup == nil {
		return deny()
	}
	owner, found := s.miniOwnerLookup(s.mailboxReplyID(key))
	if !found || owner == "" || strings.TrimSpace(owner) != owner || strings.TrimSpace(to) != "id:"+owner {
		return deny()
	}
	return nil
}

// miniConvCaller admits only the live trusted hosted mini record. Guest
// requests retain the daemon's unlisted-session visibility rules.
func (s *Server) miniConvCaller() bool {
	if s.conversation == "" || s.recordReader == nil {
		return false
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	return ok && rec.Lead && rec.Parent == nil && rec.ClosedAt == "" && rec.CompanionRole == CompanionRoleMiniAssistant
}

func (s *Server) convGuestCaller() bool {
	return s.companionWorkConvCaller() || s.miniConvCaller()
}
