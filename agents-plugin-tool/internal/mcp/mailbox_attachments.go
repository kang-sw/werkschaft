package mcp

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsfs"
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
		roots := []string{entry.root, inbox, layout.ReviewDir, layout.ReportDir, layout.PromptDir}
		// The scratchpad outbox is appended last so entry.root stays Roots[0].
		// Residual risk: a swap of outbox to a symlink after this check and
		// before Resolve re-resolves its roots is not re-verified; Resolve's
		// deny list, .git, single-link and size checks still apply.
		if outbox := s.verifiedOutboxRoot(); outbox != "" {
			roots = append(roots, outbox)
		}
		return hook.SendReplyAttachments(wsremote.AttachSendRequest{SessionReplyID: s.mailboxReplyID(key), Handle: handle, Content: content, Roots: roots})
	}
	return wsremote.AttachSendResult{}, s.remotePeers.SendReply(s.mailboxReplyID(key), handle, content)
}

// verifiedOutboxRoot returns <SessionDir>/outbox only when it already exists as
// an ordinary directory inside the scratchpad boundary. An unbound session or
// a missing outbox is silent; an existing but refused one logs one daemon-side
// line and is omitted. It never creates the folder.
func (s *Server) verifiedOutboxRoot() string {
	if s.fileWrites == nil {
		return ""
	}
	scratch := s.fileWrites.Scratch
	session := scratch.SessionDir()
	if session == "" {
		return ""
	}
	outbox := filepath.Join(session, "outbox")
	info, err := os.Lstat(outbox)
	if err != nil {
		if !os.IsNotExist(err) {
			s.outboxRefused(outbox, err)
		}
		return ""
	}
	if !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		s.outboxRefused(outbox, fmt.Errorf("not an ordinary directory"))
		return ""
	}
	if err := wsfs.CheckScratchBoundary(scratch.CacheRoot, outbox); err != nil {
		s.outboxRefused(outbox, err)
		return ""
	}
	return outbox
}

func (s *Server) outboxRefused(outbox string, err error) {
	if s.diag != nil {
		fmt.Fprintf(s.diag, "ws-mcp: remote attach outbox %q refused: %q\n", outbox, err.Error())
	}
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
