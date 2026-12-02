package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWhiteboardAuditSnapshotHeldReplyID(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="alpha" label="Alpha"><wb:log>Done</wb:log></wb:topic>`)
	boards := f.s.sessions.boards
	raw, version, err := boards.AuditSnapshot(f.root, f.replyID(), "alpha")
	if err != nil || version == "" || !json.Valid(raw) || !strings.Contains(string(raw), "Done") {
		t.Fatalf("audit %s %q %v", raw, version, err)
	}
	if _, _, err := boards.AuditSnapshot(f.root, f.key, "alpha"); err == nil {
		t.Fatal("session key mistaken for readable reply-id")
	}
	f.update(t, `<wb:topic name="alpha"><wb:log>Follow-up</wb:log></wb:topic>`)
	if _, next, err := boards.AuditSnapshot(f.root, f.replyID(), ""); err != nil || next == version {
		t.Fatal("version did not change", next, err)
	}
	// No held slot means no opening/importing/creating a board as an audit effect.
	if _, _, err := boards.AuditSnapshot(f.root, "unheld", "alpha"); err == nil {
		t.Fatal("unheld board admitted")
	}
}
