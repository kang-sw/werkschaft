package mcp

import (
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// LockBoardIncarnation uses the registered board's in-memory admission gate.
func (src *DashboardSessionSource) LockBoardIncarnation(reg wsdashboard.Registration, token string) (func(), bool) {
	if src.store == nil || src.store.boards == nil {
		return nil, false
	}
	dir := src.store.boards.boardDirForReplyID(reg.ReplyID)
	if dir == "" {
		return nil, false
	}
	return wswhiteboard.LockBoardIncarnation(dir, token)
}

// The daemon finds this source by type assertion, so a signature drift would
// silently stop answer recording.
var _ wsdashboard.DashboardAnswerSource = (*DashboardSessionSource)(nil)

// RecordDashboardAnswer resolves the registered lead using the same identity
// checks as dashboard board reads before writing its answer-arrival marker.
func (src *DashboardSessionSource) RecordDashboardAnswer(reg wsdashboard.Registration, id string, at time.Time, items, topics []string) error {
	key, _, record, ok, err := src.lookupRecordMode(reg, boardReadNone, true, false)
	if err != nil {
		return err
	}
	if !ok {
		return wsdashboard.ErrDashboardAnswerIdentity
	}
	if src.store.boards == nil {
		return errWhiteboardOwner
	}
	return src.store.boards.use(record.Root, key, nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		return slot.board.RecordDashboardAnswer(id, at, items, topics)
	})
}
