package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestCompactionRestoreMailDedupAcrossCheckpointDialog(t *testing.T) {
	t.Parallel()
	const body = "single restored mail body 日本語"
	const stamp = "2026-12-09T00:00:00Z"
	h := newLeadHarness(t)
	h.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore cause=\"compaction\">\n<recent-mail>\n- id=history-1 from=id:peer at=%s\n  %s\n</recent-mail>\n</ws-restore>\n", stamp, body), nil
	}
	h.start()
	id, _ := h.runLead("task")
	at, _ := time.Parse(time.RFC3339, stamp)
	dialog := wscompact.BuildDialog("", []wscompact.DialogItem{{
		Kind: wscompact.DialogMail, Timestamp: at, HistoryKey: "history-1.json",
		Direction: "recv", Peer: "id:peer", Text: body,
	}}, wscompact.DialogBytes)
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Dialog: dialog})
	var delivered string
	c := h.runner.conv(id)
	c.do(func() { delivered = c.renderPendingNote(compactionRestoreMarker + checkpoint) })
	if strings.Count(delivered, body) != 1 || strings.Count(delivered, "[mail-ref ") != 1 || strings.Count(delivered, "[mail-body ") != 1 {
		t.Fatal("mail body must render once across assembled restore and checkpoint", delivered)
	}
	for _, want := range []string{"<ws-restore", "<recent-mail>", "<compaction-checkpoint", "<dialog>"} {
		if !strings.Contains(delivered, want) {
			t.Fatal("missing "+want, delivered)
		}
	}
}

// A compaction checkpoint omits <dialog> unless the mechanical fallback ran.
// Either way, held mail claimed after restore is delivered exactly once and
// the agenda notice appears only when a dialog follows the carried agenda.
func TestCompactionRestoreHeldMailOnceWithAndWithoutDialog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		withDialog bool
	}{{"summary-omits-dialog", false}, {"fallback-keeps-dialog", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLeadHarness(t)
			body := "held compaction mail 日本語 body"
			stamp := "2026-12-01T00:00:00Z"
			h.opts.RestoreBundle = func(_, _, key string, _ RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("<ws-restore cause=\"compaction\">\nYour ws session key is `%s`.\n<session-state>\n### agenda: work\nold agenda\n</session-state>\n<recent-mail>\n- id=history-1 from=id:peer at=%s\n  %s\n</recent-mail>\n</ws-restore>\n", key, stamp, body), nil
			}
			h.start()
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
			h.idle(id)
			c := h.runner.conv(id)
			in := wscompact.CheckpointInput{Lead: true, LiveStateOnly: true, Prose: []string{"", "", "", "summary work"}}
			if tc.withDialog {
				at, _ := time.Parse(time.RFC3339, stamp)
				in.Dialog = wscompact.BuildDialog("", []wscompact.DialogItem{
					{Kind: wscompact.DialogMail, Timestamp: at, HistoryKey: "history-1.json", Direction: "recv", Peer: "id:peer", Text: body},
				}, wscompact.DialogBytes)
			}
			c.doT(t, func(failf func(string, ...any)) {
				c.compactNote = compactionRestoreMarker + wscompact.BuildCheckpoint(in)
				h.mail.mu.Lock()
				h.mail.queued[c.rec.WSKey] = []ClaimedMail{{Text: "mail from id:peer (" + stamp + "):\n" + body, Sender: "peer"}}
				h.mail.mu.Unlock()
				c.kick()
				if len(h.userInputs(holder)) != 1 {
					failf("historical mail opened an input before unread delivery")
				}
				c.mailChanged()
			})
			eventually(t, "held mail delivered", func() bool { return len(h.userInputs(holder)) == 2 })
			got := h.userInputs(holder)[1]
			if n := strings.Count(got, body); n != 1 {
				t.Fatalf("body count=%d want 1 across delivered payload:\n%s", n, got)
			}
			const notice = "Agenda is carried state; the appended dialog contains newer activity."
			if strings.Contains(got, "<dialog>") != tc.withDialog || strings.Contains(got, notice) != tc.withDialog {
				t.Fatalf("dialog/notice presence want %v:\n%s", tc.withDialog, got)
			}
			for _, want := range []string{"<compaction-checkpoint", "summary work", "<recent-mail>", "at triggering-mail]"} {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q:\n%s", want, got)
				}
			}
			h.holders.out(holder, turnLines("sess-1", "u2", "handled")...)
			h.idle(id)
			c.doT(t, func(failf func(string, ...any)) {
				c.kick()
				if len(h.userInputs(holder)) != 2 {
					failf("held mail delivered more than once")
				}
			})
		})
	}
}
