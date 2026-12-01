package mcp

import (
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.BoardCloseSource = (*DashboardSessionSource)(nil)

// UserCloseBoardTopic uses the held board and publishes its revision without
// invoking changed: that callback also pokes the agent nudge scheduler. The
// HTTP caller refreshes presentation and stages the no-wake next-turn notice.
func (src *DashboardSessionSource) UserCloseBoardTopic(reg wsdashboard.Registration, topic, incarnation string) (wswhiteboard.UserCloseResult, bool, error) {
	if src.store.boards == nil {
		return wswhiteboard.UserCloseResult{}, false, errWhiteboardOwner
	}
	dir := filepath.Join(reg.Project, filepath.FromSlash(whiteboardDirRel), reg.ReplyID)
	var result wswhiteboard.UserCloseResult
	var hasBoard bool
	err := src.store.boards.useDirectoryQuiet(dir, reg.Project, "", nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		hasBoard = true
		var err error
		result, err = slot.board.UserCloseTopic(topic, incarnation, time.Now())
		return err
	})
	return result, hasBoard, err
}
