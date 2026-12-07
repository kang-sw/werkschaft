package mcp

import (
	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (s *Server) sendRemoteAttachments(key string, entry sessionEntry, handle, content string) (wsremote.AttachSendResult, error) {
	if hook, ok := s.remotePeers.(wsremote.AttachPeerHooks); ok && wsattach.HasTags(content) {
		inbox, err := s.sessionInboxDir(key)
		if err != nil {
			return wsremote.AttachSendResult{}, err
		}
		layout, _, _, err := wsstate.NewManager(s.stateOptions()).Resolve(entry.root)
		if err != nil {
			return wsremote.AttachSendResult{}, err
		}
		// Authorize only path.generate's worktree artifact folders, not their
		// parent (which also holds session and agent metadata). Board mockups
		// are SQLite zip blobs served from memory, with no filesystem root;
		// their local source files are already covered by entry.root.
		return hook.SendReplyAttachments(wsremote.AttachSendRequest{SessionReplyID: s.mailboxReplyID(key), Handle: handle, Content: content, Roots: []string{entry.root, inbox, layout.ReviewDir, layout.ReportDir, layout.PromptDir}})
	}
	return wsremote.AttachSendResult{}, s.remotePeers.SendReply(s.mailboxReplyID(key), handle, content)
}

func addMailboxTransfer(result map[string]any, transfer wsremote.AttachSendResult) {
	if transfer.TransferID != "" {
		result["transfer_id"] = transfer.TransferID
	}
	if transfer.TransferStatus != "" {
		result["transfer_status"] = transfer.TransferStatus
	}
}

func mailboxTransferText(transfer wsremote.AttachSendResult) string {
	text := ""
	if transfer.TransferID != "" {
		text += "transfer_id: " + transfer.TransferID + "\n"
	}
	if transfer.TransferStatus != "" {
		text += "transfer_status: " + transfer.TransferStatus + "\n"
	}
	return text
}
