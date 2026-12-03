package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWhiteboardAuditVersion(t *testing.T) {
	f := newWhiteboardFixture(t)
	boards := f.s.sessions.boards
	for _, args := range [][2]string{{f.root, "unheld"}, {"", f.replyID()}, {f.root, ""}} {
		if got := boards.AuditVersion(args[0], args[1]); got != "" {
			t.Fatalf("unheld version = %q", got)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, filepath.FromSlash(whiteboardDirRel), "unheld")); !os.IsNotExist(err) {
		t.Fatalf("peek created an unheld board: %v", err)
	}
	f.update(t, `<wb:topic name="alpha" label="Alpha"><wb:log>One</wb:log></wb:topic>`)
	dir := whiteboardBoardDir(f.root, f.key)
	boards.mu.Lock()
	slot := boards.slots[dir]
	due := slot.due
	boards.mu.Unlock()
	slot.mu.Lock()
	want := fmt.Sprintf("%d:%d", slot.board.Instance(), slot.board.Revision())
	slot.mu.Unlock()
	first := boards.AuditVersion(f.root, f.replyID())
	if first != want {
		t.Fatalf("version = %q, want %q", first, want)
	}
	boards.mu.Lock()
	after := slot.due
	boards.mu.Unlock()
	if !after.Equal(due) {
		t.Fatalf("peek renewed lease: %v -> %v", due, after)
	}
	f.update(t, `<wb:topic name="alpha"><wb:log>Two</wb:log></wb:topic>`)
	second := boards.AuditVersion(f.root, f.replyID())
	if second == first || strings.Split(second, ":")[0] != strings.Split(first, ":")[0] {
		t.Fatalf("mutation version = %q, before %q", second, first)
	}
	// Expire synchronously at a known boundary instead of waiting for a timer.
	boards.mu.Lock()
	slot.timer.Stop()
	slot.due = time.Time{}
	boards.mu.Unlock()
	boards.expire(dir, slot)
	if got := boards.AuditVersion(f.root, f.replyID()); got != "" {
		t.Fatalf("expired board version = %q", got)
	}
	// A normal board reader reopens it; the fingerprint must distinguish this
	// instance even if its persisted revision is unchanged.
	if err := boards.use(f.root, f.key, nil, true, func(*whiteboardSlot) error { return nil }); err != nil {
		t.Fatal(err)
	}
	third := boards.AuditVersion(f.root, f.replyID())
	if third == "" || strings.Split(third, ":")[0] == strings.Split(second, ":")[0] {
		t.Fatalf("reopened version = %q, before %q", third, second)
	}
}
