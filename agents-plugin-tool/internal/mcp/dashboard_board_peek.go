package mcp

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.BoardQuerySource = (*DashboardSessionSource)(nil)

// QueryBoard answers the Companion Brain's read-only board peek (conv.board):
// the session's board, read without renewing its idle lease, queried in the
// whiteboard.query grammar without user-hold annotations. It writes nothing.
func (src *DashboardSessionSource) QueryBoard(reg wsdashboard.Registration, payload any) (string, bool, []string, error) {
	_, _, record, ok, err := src.lookupRecordMode(reg, boardReadFull, false, false)
	if err != nil {
		return "", false, nil, err
	}
	if !ok || record.Whiteboard == nil {
		return "", false, nil, nil
	}
	result, problems := wswhiteboard.Query(record.Whiteboard, payload)
	if len(problems) > 0 {
		return "", true, problems, nil
	}
	return wswhiteboard.FormatQuery(result), true, nil, nil
}
