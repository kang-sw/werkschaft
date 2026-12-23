package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The narrow LoadReplyEntry projection must print exactly what the old
// full-registry replyPrint printed for the same entry: "-" when the
// registry did not read, nil Contacts as "null", empty Contacts as "{}",
// then the queue length. boardPrintWithSweep folds that print through
// boardMemoBase, so its output must equal boardMemoBase over replyPrint.

func TestDashboardReplyBoardPrintMatchesReplyPrint(t *testing.T) {
	setupMailboxTestEnv(t)
	const replyID = "dashboard-reply-entry"
	env := func(content string) wsmailbox.Envelope { return wsmailbox.Envelope{Content: content} }
	contact := wsmailbox.Contact{LastExchange: "2026-12-23T09:00:00Z", Harness: "pi"}
	cases := []struct {
		name     string
		full     wsmailbox.ReplyStore
		entry    wsmailbox.ReplyEntry
		queueLen int
		ok       bool
		want     string
	}{
		{
			name:     "nil contacts",
			full:     wsmailbox.ReplyStore{Entries: map[string]wsmailbox.ReplyEntry{replyID: {LastSeen: "2026-12-23T09:00:00Z"}}, Queues: map[string][]wsmailbox.Envelope{replyID: {env("a"), env("b")}}},
			entry:    wsmailbox.ReplyEntry{LastSeen: "2026-12-23T09:00:00Z"},
			queueLen: 2, ok: true, want: "null\x002",
		},
		{
			name:     "empty contacts",
			full:     wsmailbox.ReplyStore{Entries: map[string]wsmailbox.ReplyEntry{replyID: {Contacts: map[string]wsmailbox.Contact{}}}},
			entry:    wsmailbox.ReplyEntry{Contacts: map[string]wsmailbox.Contact{}},
			queueLen: 0, ok: true, want: "{}\x000",
		},
		{
			name:     "one contact",
			full:     wsmailbox.ReplyStore{Entries: map[string]wsmailbox.ReplyEntry{replyID: {Contacts: map[string]wsmailbox.Contact{"id:peer": contact}}}, Queues: map[string][]wsmailbox.Envelope{replyID: {env("a")}}},
			entry:    wsmailbox.ReplyEntry{Contacts: map[string]wsmailbox.Contact{"id:peer": contact}},
			queueLen: 1, ok: true,
			want: `{"id:peer":{"last_exchange":"2026-12-23T09:00:00Z","harness":"pi"}}` + "\x001",
		},
		{
			name:     "missing entry",
			full:     wsmailbox.ReplyStore{Entries: map[string]wsmailbox.ReplyEntry{}},
			entry:    wsmailbox.ReplyEntry{},
			queueLen: 0, ok: true, want: "null\x000",
		},
		{
			name:     "unreadable",
			full:     wsmailbox.ReplyStore{Entries: map[string]wsmailbox.ReplyEntry{replyID: {Contacts: map[string]wsmailbox.Contact{"id:peer": contact}}}},
			entry:    wsmailbox.ReplyEntry{Contacts: map[string]wsmailbox.Contact{"id:peer": contact}},
			queueLen: 5, ok: false, want: "-",
		},
	}
	const key = "dashboard-reply-entry-test-key"
	record := sessionRecord{}
	record.Root = t.TempDir()
	record.Whiteboard = &wswhiteboard.State{}
	const ticketPrint = "\x00tickets\x00ready\x00-\x00tickets\x00todo\x00-"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyPrint(tc.full, tc.ok, replyID); got != tc.want {
				t.Fatalf("replyPrint = %q; want exact %q", got, tc.want)
			}
			if tc.ok {
				snap := wsmailbox.SessionMailSnapshot{Contacts: tc.entry.Contacts, ReplyQueueLen: tc.queueLen}
				if got := formatSessionMailPrint(snap, false); got != tc.want {
					t.Fatalf("formatSessionMailPrint = %q; want exact %q", got, tc.want)
				}
			}
			var buf strings.Builder
			boardPrintWithSweep(&buf, key, record, replyID, tc.entry, tc.queueLen, tc.ok, nil)
			wantBoard := "\x00board\x00" + boardMemoBase(key, record, "", nil, tc.want) + ticketPrint
			if buf.String() != wantBoard {
				t.Fatalf("boardPrintWithSweep = %q; want %q", buf.String(), wantBoard)
			}
		})
	}
	// Nil and empty contacts must not fold to the same board fingerprint.
	var nilBuf, emptyBuf strings.Builder
	boardPrintWithSweep(&nilBuf, key, record, replyID, wsmailbox.ReplyEntry{}, 0, true, nil)
	boardPrintWithSweep(&emptyBuf, key, record, replyID, wsmailbox.ReplyEntry{Contacts: map[string]wsmailbox.Contact{}}, 0, true, nil)
	if nilBuf.String() == emptyBuf.String() {
		t.Fatal("nil and empty contacts folded identically")
	}
}

func TestDashboardLoadRepliesNarrowEntryAndUnreadable(t *testing.T) {
	src := &DashboardSessionSource{}
	t.Run("seeded", func(t *testing.T) {
		setupMailboxTestEnv(t)
		const replyID = "dashboard-load-replies"
		want := wsmailbox.ReplyEntry{
			LastSeen: "2026-12-23T09:00:00Z",
			Contacts: map[string]wsmailbox.Contact{"id:peer": {LastExchange: "2026-12-23T09:00:00Z"}},
		}
		if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(s *wsmailbox.ReplyStore) error {
			s.Entries = map[string]wsmailbox.ReplyEntry{replyID: want}
			s.Queues = map[string][]wsmailbox.Envelope{replyID: {{Content: "a"}, {Content: "b"}}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		entry, queueLen, ok := src.loadReplies(replyID)
		if !ok || queueLen != 2 || entry.LastSeen != want.LastSeen || len(entry.Contacts) != 1 {
			t.Fatalf("loadReplies = %+v, %d, %v; want seeded entry, 2, true", entry, queueLen, ok)
		}
	})
	t.Run("unreadable cache root", func(t *testing.T) {
		setupMailboxTestEnv(t)
		blocker := filepath.Join(t.TempDir(), "cache-is-a-file")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WS_CACHE_HOME", blocker)
		entry, queueLen, ok := src.loadReplies("dashboard-load-replies")
		if ok || queueLen != 0 || entry.Contacts != nil || entry.LastSeen != "" {
			t.Fatalf("unreadable loadReplies = %+v, %d, %v; want zero, 0, false", entry, queueLen, ok)
		}
	})
}

// mailboxPanel's replies seam: an injected reader wins, a nil reader falls
// back to the store's narrow LoadReplyEntry, and an unreadable store shows
// zero unread with no contact rows (history still renders).
func TestWhiteboardMailboxPanelReplyFallback(t *testing.T) {
	history := func() ([]mailboxHistoryRecord, error) {
		return []mailboxHistoryRecord{{
			mailboxHistoryEntry: mailboxHistoryEntry{Direction: mailboxHistorySent, Counterparty: "id:peerx"},
			Time:                "2026-12-23T09:00:00Z", Title: "hello", Name: "sent0001",
		}}, nil
	}
	replyEntry := wsmailbox.ReplyEntry{Contacts: map[string]wsmailbox.Contact{
		"id:peerx": {LastExchange: "2026-12-23T09:00:00Z"},
	}}
	panelRows := func(t *testing.T, in whiteboardPanelInput) (count string, labels []string) {
		t.Helper()
		panel, ok := mailboxPanel(in)
		if !ok {
			t.Fatal("mailbox panel missing")
		}
		for _, row := range panel.Rows {
			labels = append(labels, row.Label)
		}
		return panel.Count, labels
	}
	base := whiteboardPanelInput{sessionKey: "dashboard-reply-entry-key", replyID: "replyentrypanel", lang: "en", history: history}

	t.Run("injected reader", func(t *testing.T) {
		setupMailboxTestEnv(t)
		in := base
		in.replies = func(string) (wsmailbox.ReplyEntry, int, bool) { return replyEntry, 3, true }
		count, labels := panelRows(t, in)
		if !strings.Contains(count, "3") || labels[0] != "id:replyentrypanel" || !containsLabel(labels, "id:peerx") {
			t.Fatalf("injected panel count=%q labels=%v", count, labels)
		}
		in.replies = func(string) (wsmailbox.ReplyEntry, int, bool) { return wsmailbox.ReplyEntry{}, 0, false }
		count, labels = panelRows(t, in)
		if !strings.Contains(count, "0") || containsLabel(labels, "id:peerx") {
			t.Fatalf("unreadable injected panel count=%q labels=%v; want 0 unread, no contacts", count, labels)
		}
	})
	t.Run("default store fallback", func(t *testing.T) {
		setupMailboxTestEnv(t)
		if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(s *wsmailbox.ReplyStore) error {
			s.Entries = map[string]wsmailbox.ReplyEntry{"replyentrypanel": replyEntry}
			s.Queues = map[string][]wsmailbox.Envelope{"replyentrypanel": {{Content: "a"}, {Content: "b"}}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		count, labels := panelRows(t, base) // replies nil: narrow store read
		if !strings.Contains(count, "2") || !containsLabel(labels, "id:peerx") {
			t.Fatalf("fallback panel count=%q labels=%v; want 2 unread + contact", count, labels)
		}
	})
	t.Run("default store unreadable", func(t *testing.T) {
		setupMailboxTestEnv(t)
		blocker := filepath.Join(t.TempDir(), "cache-is-a-file")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WS_CACHE_HOME", blocker)
		count, labels := panelRows(t, base)
		if !strings.Contains(count, "0") || containsLabel(labels, "id:peerx") {
			t.Fatalf("unreadable fallback panel count=%q labels=%v; want 0 unread, no contacts", count, labels)
		}
	})
}

func containsLabel(labels []string, want string) bool {
	for _, label := range labels {
		if label == want {
			return true
		}
	}
	return false
}
