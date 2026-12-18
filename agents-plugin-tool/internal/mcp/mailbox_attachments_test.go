package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type attachmentMailboxHooks struct {
	wsremote.PeerHooks
	request wsremote.AttachSendRequest
	calls   int
}

func (h *attachmentMailboxHooks) SendReplyAttachments(req wsremote.AttachSendRequest) (wsremote.AttachSendResult, error) {
	h.request = req
	h.calls++
	return wsremote.AttachSendResult{TransferID: "transfer-test", TransferStatus: "pending_approval"}, nil
}
func TestMailboxAttachmentHookRootsAndReceipt(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"text", "json", "fanout-json", "fanout-text"} {
		t.Run(format, func(t *testing.T) {
			f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
			_, admit := f.inbound(t, f.key, "dm", "event", wsremote.DirectMessage)
			hooks := &attachmentMailboxHooks{PeerHooks: f.remote}
			f.server.remotePeers = hooks
			body := `file <ws:attach path="report.md" name="report"/>`
			var target any = admit.Handle
			wireFormat := format
			if strings.HasPrefix(format, "fanout-") {
				target = []string{admit.Handle}
				wireFormat = strings.TrimPrefix(format, "fanout-")
			}
			receipt := callToolWithKey(t, f.server, 10, f.key, "mailbox.send", map[string]any{"to": target, "content": body, "format": wireFormat})
			if wireFormat == "json" {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(receipt), &parsed); err != nil {
					t.Fatal(err)
				}
				values := parsed
				if delivered, ok := parsed["delivered"].([]any); ok {
					values = delivered[0].(map[string]any)
				}
				if values["transfer_id"] != "transfer-test" || values["transfer_status"] != "pending_approval" {
					t.Fatalf("transfer fields: %v", values)
				}
			}
			for _, want := range []string{"transfer_id", "transfer-test", "transfer_status", "pending_approval", "your_reply_id"} {
				if !strings.Contains(receipt, want) {
					t.Fatalf("receipt missing %s: %s", want, receipt)
				}
			}
			layout, _, _, err := wsstate.NewManager(f.server.stateOptions()).Resolve(f.root)
			if err != nil {
				t.Fatal(err)
			}
			inbox, err := f.server.sessionInboxDir(f.key)
			if err != nil {
				t.Fatal(err)
			}
			entry, _ := f.server.lookupSession(f.key)
			want := []string{entry.root, inbox, layout.ReviewDir, layout.ReportDir, layout.PromptDir}
			if !reflect.DeepEqual(hooks.request.Roots, want) || hooks.request.SessionReplyID != f.server.mailboxReplyID(f.key) || hooks.request.Handle != admit.Handle || !strings.Contains(hooks.request.Content, body) {
				t.Fatalf("request: %+v want roots %v", hooks.request, want)
			}
			plain := callToolWithKey(t, f.server, 11, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": "plain reply"})
			if hooks.calls != 1 || strings.Contains(plain, "transfer_") {
				t.Fatalf("plain send changed: %s calls=%d", plain, hooks.calls)
			}
			fenced := callToolWithKey(t, f.server, 12, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": "`" + body + "`"})
			if hooks.calls != 1 || strings.Contains(fenced, "transfer_") {
				t.Fatalf("code span attached: %s", fenced)
			}
		})
	}
}

type legacyAttachmentHooks struct {
	wsremote.PeerHooks
	calls int
}

func (h *legacyAttachmentHooks) SendReply(session, handle, content string) error {
	h.calls++
	return h.PeerHooks.SendReply(session, handle, content)
}
func TestMailboxAttachmentWithoutOptionalHook(t *testing.T) {
	t.Parallel()
	f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
	_, admit := f.inbound(t, f.key, "dm", "legacy", wsremote.DirectMessage)
	hooks := &legacyAttachmentHooks{PeerHooks: f.remote}
	f.server.remotePeers = hooks
	result := callToolWithKey(t, f.server, 10, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": `<ws:attach path="report.md"/>`})
	if hooks.calls != 1 || !strings.HasPrefix(result, "sent to ") || strings.Contains(result, "transfer_") {
		t.Fatalf("legacy hook result %s calls %d", result, hooks.calls)
	}
}
