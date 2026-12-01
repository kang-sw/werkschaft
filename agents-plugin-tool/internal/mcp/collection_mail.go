package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

func (s *Server) collectionMail(senderKey, recipient string) *wsagent.CollectionMailHold {
	// Forwarding connections have the authenticated caller binding in the
	// daemon, even when their agent tools have no direct runner handle.
	if runner, ok := s.callerBinding.(interface {
		CollectionMail(string, string) *wsagent.CollectionMailHold
	}); ok {
		return runner.CollectionMail(senderKey, recipient)
	}
	return nil
}

func mailQueueHold(hold *wsagent.CollectionMailHold) wsmailbox.QueueHold {
	if hold == nil {
		return nil
	}
	return hold
}

func (s *Server) wakeMailbox(sessionKey, root string) {
	wswake.Mailbox.Wake()
	if s.live.host == nil {
		s.dashboardMailNudge(sessionKey, root)
	}
}

func (s *Server) withCollectionState(state, key string) string {
	if runner, ok := s.callerBinding.(interface{ CollectionRestoreState(string) string }); ok {
		if section := runner.CollectionRestoreState(s.mailboxReplyID(key)); section != "" {
			return state + "\n\n" + section
		}
	}
	return state
}
