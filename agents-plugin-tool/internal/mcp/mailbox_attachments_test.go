package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

// TestMailboxAttachmentScratchOutboxRoot drives mailbox.send and resolves the
// captured roots with the real wsattach.Resolve: <SessionDir>/outbox is the
// sixth root only when it already exists as an ordinary directory inside the
// scratch boundary; an existing refused outbox logs one daemon-side line.
func TestMailboxAttachmentScratchOutboxRoot(t *testing.T) {
	t.Parallel()
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, target, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	still := filepath.Join("renders", "still.png")
	// staged writes a nested outbox render beside scratch internals that must
	// stay outside the roots.
	staged := func(t *testing.T, _, session string) {
		for _, p := range []string{filepath.Join("outbox", still), "root.txt", filepath.Join("do-out", "spill.json"), filepath.Join("agents", "outboxchild", "handoff.md")} {
			write(t, filepath.Join(session, p))
		}
	}
	for _, tc := range []struct {
		name          string
		bind          string // "" (no file-write session), "disabled" or "bound"
		setup         func(t *testing.T, cache, session string)
		admit, refuse bool
	}{
		{name: "unbound", setup: staged},
		{name: "disabled", bind: "disabled", setup: staged},
		{name: "missing", bind: "bound", setup: func(t *testing.T, _, session string) { write(t, filepath.Join(session, "root.txt")) }},
		{name: "real", bind: "bound", setup: staged, admit: true},
		{name: "non-directory", bind: "bound", refuse: true, setup: func(t *testing.T, _, session string) { write(t, filepath.Join(session, "outbox")) }},
		{name: "symlink external", bind: "bound", refuse: true, setup: func(t *testing.T, _, session string) {
			external := t.TempDir()
			write(t, filepath.Join(external, still))
			link(t, external, filepath.Join(session, "outbox"))
		}},
		{name: "symlink sibling", bind: "bound", refuse: true, setup: func(t *testing.T, _, session string) {
			sibling := filepath.Join(session, "do-out")
			write(t, filepath.Join(sibling, still))
			link(t, sibling, filepath.Join(session, "outbox"))
		}},
		{name: "symlink other session", bind: "bound", refuse: true, setup: func(t *testing.T, cache, session string) {
			other := filepath.Join(cache, "scratch", "othersession", "outbox")
			write(t, filepath.Join(other, still))
			link(t, other, filepath.Join(session, "outbox"))
		}},
		// outbox itself is a real directory; only CheckScratchBoundary sees
		// the linked session ancestor.
		{name: "linked ancestor", bind: "bound", refuse: true, setup: func(t *testing.T, cache, session string) {
			elsewhere := filepath.Join(cache, "elsewhere")
			write(t, filepath.Join(elsewhere, "outbox", still))
			link(t, elsewhere, session)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
			_, admit := f.inbound(t, f.key, "dm", "event", wsremote.DirectMessage)
			hooks := &attachmentMailboxHooks{PeerHooks: f.remote}
			var diag bytes.Buffer
			f.server.remotePeers, f.server.diag = hooks, &diag
			cache := wstestutil.CanonicalTempDir(t)
			scratch := wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "outboxlead", ReplyID: "outboxchild"}
			session := scratch.SessionDir()
			outbox := filepath.Join(session, "outbox")
			tc.setup(t, cache, session)
			switch tc.bind {
			case "disabled":
				f.server.fileWrites = &FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
			case "bound":
				f.server.fileWrites = &FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite, Scratch: scratch}
			}
			probe := filepath.Join(outbox, still)
			callToolWithKey(t, f.server, 10, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": fmt.Sprintf("<ws:attach path=%q/>", filepath.ToSlash(probe))})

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
			if tc.admit {
				want = append(want, outbox)
			}
			if hooks.calls != 1 || !reflect.DeepEqual(hooks.request.Roots, want) {
				t.Fatalf("calls %d roots %v, want %v", hooks.calls, hooks.request.Roots, want)
			}
			wantDiag := 0
			if tc.refuse {
				wantDiag = 1
			}
			if got := strings.Count(diag.String(), "remote attach outbox"); got != wantDiag {
				t.Fatalf("outbox diagnostics %d, want %d: %q", got, wantDiag, diag.String())
			}
			if _, err := os.Lstat(outbox); tc.name == "missing" && !os.IsNotExist(err) {
				t.Fatalf("send created the outbox: %v", err)
			}

			refused := func(path, reason string) {
				t.Helper()
				r, err := wsattach.Resolve(path, hooks.request.Roots)
				if err == nil {
					_ = r.Close()
					t.Fatalf("resolved %s", path)
				}
				var rejected *wsattach.Error
				if !errors.As(err, &rejected) || rejected.Code != "attachment_rejected" || !strings.Contains(rejected.Detail, reason) {
					t.Fatalf("error = %v, want %q", err, reason)
				}
			}
			if !tc.admit {
				// A missing or non-directory outbox leaves no file to open.
				reason := "outside the allowed folders"
				if tc.name == "missing" || tc.name == "non-directory" {
					reason = "not a regular file"
				}
				refused(probe, reason)
				return
			}
			r, err := wsattach.Resolve(probe, hooks.request.Roots)
			if err != nil {
				t.Fatalf("nested outbox file: %v", err)
			}
			_ = r.Close()
			sep := string(filepath.Separator)
			for _, p := range []string{filepath.Join(session, "root.txt"), filepath.Join(session, "do-out", "spill.json"), filepath.Join(session, "agents", "outboxchild", "handoff.md"), outbox + sep + ".." + sep + "do-out" + sep + "spill.json"} {
				refused(p, "outside the allowed folders")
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
