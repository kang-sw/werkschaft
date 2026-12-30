package mcp

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// ArchiveCounts reads a held projection or its bounded closed summary. A
// board change keeps its owner held while publishing the keyed notification.
func (src *DashboardSessionSource) ArchiveCounts(reg wsdashboard.Registration) (asks, acks int, known bool) {
	if src.store == nil || src.store.boards == nil {
		return
	}
	known = src.store.boards.peekHeldByReplyID(reg.ReplyID, func(board *wswhiteboard.BoardDB) {
		state, _, held := board.TopicMetadata()
		if state != nil {
			asks = state.OpenAskCountExcluding(held)
			acks = state.OpenAckCountExcluding(held)
		}
	})
	if !known {
		stores := src.store.boards
		dir := stores.boardDirForReplyID(reg.ReplyID)
		stores.mu.Lock()
		if entry := stores.closedMirrors[dir]; entry != nil {
			mirror := entry.Value.(whiteboardClosedEntry)
			asks, acks, known = mirror.asks, mirror.acks, true
			stores.closedLRU.MoveToBack(entry)
		}
		stores.mu.Unlock()
	}
	return
}
