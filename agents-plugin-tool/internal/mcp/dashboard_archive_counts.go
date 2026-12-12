package mcp

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// ArchiveCounts reads only an already-held board's open-item projection. A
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
	return
}
