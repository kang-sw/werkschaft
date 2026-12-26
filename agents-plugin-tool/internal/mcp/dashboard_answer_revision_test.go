package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestDashboardAnswerRevisionWritesResolvedBoard(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="topic"><wb:body>initial</wb:body></wb:topic><wb:topic name="other"><wb:body>initial</wb:body></wb:topic>`)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	at := time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC)
	before := hygieneRevision(t, f)
	if err := src.RecordDashboardAnswer(reg, "inbox-id", at, nil, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if hygieneRevision(t, f) == before {
		t.Fatal("answered topic was not stamped")
	}
	rec, err := f.s.sessions.readWhiteboard(f.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range rec.Whiteboard.Topics {
		for _, entry := range doc.Entries {
			if strings.HasPrefix(entry.Text, `Dashboard answer received: "inbox-id"`) {
				return
			}
		}
	}
	t.Fatal("answer marker missing from board")
}

// hygieneRevision reads the fixture board's dashboard-activity revision.
func hygieneRevision(t *testing.T, f *whiteboardFixture) (revision uint64) {
	t.Helper()
	if err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		revision = slot.board.HygieneRevision()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return revision
}
