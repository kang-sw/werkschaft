package mcp

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"io"
	"testing"
)

func TestArchiveCountsHeldBoardProjection(t *testing.T) {
	t.Parallel()

	boards := NewWhiteboardStores(t.TempDir(), io.Discard)
	t.Cleanup(func() { boards.Close() })
	key := "archive-count-key"
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key)}
	src := &DashboardSessionSource{store: &sessionStore{boards: boards}}
	if _, _, known := src.ArchiveCounts(reg); known {
		t.Fatal("unopened board reported known")
	}
	state := &wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 1, Class: wswhiteboard.ClassPolicy, Status: wswhiteboard.StatusOpen}, {ID: 2, Class: wswhiteboard.ClassCheck, Status: wswhiteboard.StatusOpen}}}
	if err := boards.use(t.TempDir(), key, state, false, func(*whiteboardSlot) error { return nil }); err != nil {
		t.Fatal(err)
	}
	asks, acks, known := src.ArchiveCounts(reg)
	if !known || asks != 2 || acks != 0 {
		t.Fatalf("%d %d %v", asks, acks, known)
	}
}
