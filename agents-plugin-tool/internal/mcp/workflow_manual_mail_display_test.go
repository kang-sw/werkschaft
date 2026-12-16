package mcp

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestRecentMailTransportWrapperPreview(t *testing.T) {
	t.Parallel()

	for _, payload := range []string{
		"status: done\nclean: yes\nfindings: no regressions",
		"status: done\nclean: yes\nfindings: " + strings.Repeat("日本語🙂 checked ", 400),
	} {
		body := "Reply with mailbox.send(to: \"id:peer\").\n[subagent id:peer \"" + strings.Repeat("long worker label ", 100) + "\"] turn done\n\n" + payload
		recent := []mailboxHistoryRecord{{mailboxHistoryEntry: mailboxHistoryEntry{Direction: mailboxHistoryRecv, Counterparty: "id:peer", Body: body}, Name: "preview.json", Time: "2026-12-01T00:00:03Z"}}
		before := append([]mailboxHistoryRecord(nil), recent...)
		got := renderRecentMailRestoreSection(recent, 1)
		for _, want := range []string{"status: done", "clean: yes", "findings:", "body-sha=" + wscompact.MailBodyIdentity(body)} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "Reply with") || strings.Contains(got, "turn done") || !reflect.DeepEqual(before, recent) {
			t.Fatal("wrapper retained or raw records mutated", got)
		}
		if strings.Contains(got, "[truncated;") != (len(payload) > 1024) {
			t.Fatal("preview truncation notice mismatch", got)
		}
		_, entry, _ := strings.Cut(got, "## Recent Mail\n")
		entry, _, _ = strings.Cut(entry, "Call `mailbox.read")
		entry, _, _ = strings.Cut(entry, "</recent-mail>")
		if len(entry)+restoreRecentMailProjectionReserve > restoreRecentMailEntryMaxBytes {
			t.Fatalf("entry exceeded cap: %d", len(entry))
		}
		// A cleaned preview still matches a raw checkpoint mail and the later
		// triggering input on both restore projections, using the raw body hash.
		wake := wscompact.BuildDialog("", []wscompact.DialogItem{{Kind: wscompact.DialogWake, Cause: "mail", HistoryKey: "preview.json", Text: "mail from id:peer (2026-12-01T00:00:00Z):\n" + body}}, wscompact.DialogBytes)
		p := new(wscompact.MailProjection)
		first := p.Project("<ws-restore>\n" + got + "</ws-restore>\n" + wake)
		if strings.Count(first, "[mail-ref ") != 1 || p.Project(first) != first {
			t.Fatal("checkpoint projection failed", first)
		}
		final := p.Project(first + fmt.Sprintf("\nmail from id:peer (2026-12-01T00:00:00Z):\n%s\n", body))
		if strings.Count(final, "findings:") != 1 || strings.Count(final, "[mail-ref ") != 2 || !strings.Contains(final, body) || p.Project(final) != final {
			t.Fatal("final restore projection lost identity or raw live input", final)
		}
	}
}
