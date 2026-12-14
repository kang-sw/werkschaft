package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardAuditSnapshotHeldReplyID(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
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

// The audit's second pass reads verbatim records in process: no MCP call, no
// board revision change and no lead seen-state mutation.
func TestWhiteboardAuditDetailsReadOnly(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="alpha" label="Alpha"><wb:add class="technical"><wb:title>Ship it?</wb:title></wb:add><wb:log>배포 완료 확인</wb:log></wb:topic>`)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)
	boards := f.s.sessions.boards
	_, version, err := boards.AuditSnapshot(f.root, f.replyID(), "alpha")
	if err != nil {
		t.Fatal(err)
	}
	dir := f.s.sessions.boards.boardDirForKey(f.key)
	deadline := func() time.Time {
		boards.mu.Lock()
		defer boards.mu.Unlock()
		return boards.slots[dir].due
	}
	held := deadline()
	if held.IsZero() {
		t.Fatal("held board has no idle deadline")
	}
	reqs := []wswhiteboard.AuditDetailRequest{{Kind: "topic_logs", ID: "Alpha"}, {Kind: "entry", ID: "e999"}}
	raw, next, err := boards.AuditDetails(f.root, f.replyID(), "alpha", reqs)
	if err != nil || next != version || !strings.Contains(string(raw), "배포 완료 확인") || !strings.Contains(string(raw), `"error":"not found"`) {
		t.Fatalf("details %s %q %v", raw, next, err)
	}
	if after := deadline(); !after.Equal(held) {
		t.Fatalf("audit details renewed the idle lease: %v -> %v", held, after)
	}
	if len(f.s.whiteboardSeen.sessions) != 0 {
		t.Fatal("audit details marked lead seen-state")
	}
	if _, _, err := boards.AuditDetails(f.root, "unheld", "", reqs); err == nil {
		t.Fatal("unheld board admitted")
	}
}
