package wschat

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// openMailSendPhase opens (or reopens) the ext-cache and mail-archive
// stores on the given directories with the copy-on-upsert hook registered.
// sinkWithArchive=false registers the hook with a nil archive, simulating
// an unavailable archive: mail upserts commit to the shared cache but the
// post-commit hook fails closed.
func openMailSendPhase(t *testing.T, cacheDir, archiveDir string, sinkWithArchive bool) (*Service, *serviceRuntime, *wsext.CacheStore, *wsext.BlobStore, *wsmailarchive.Store) {
	t.Helper()
	ctx := context.Background()
	cache, err := wsext.OpenCache(cacheDir, wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	archive, err := wsmailarchive.Open(archiveDir, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	blobs, err := wsext.NewBlobStore(cacheDir, wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	sinkArchive := archive
	if !sinkWithArchive {
		sinkArchive = nil
	}
	if err := RegisterWithMailArchive(ctx, cache, nil, nil, nil, sinkArchive, blobs); err != nil {
		t.Fatal(err)
	}
	runtime := &serviceRuntime{snap: wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: CapabilityNames()}}
	svc := NewService(cache, runtime, blobs, Options{
		Now:         func() time.Time { return time.UnixMilli(1700000000000) },
		MailArchive: archive,
	})
	return svc, runtime, cache, blobs, archive
}

func mailSendCalls(r *serviceRuntime) int {
	n := 0
	for _, method := range r.calls {
		if method == MethodMsgSend {
			n++
		}
	}
	return n
}

func mailSendParams(clientID, text string) SendParams {
	return SendParams{
		ConversationTarget: ConversationTarget{WorkspaceID: "w", ConversationExtID: "sent"},
		ClientMsgID:        clientID,
		TextMD:             text,
		MailMeta:           &MailMeta{Subject: "Sent subject", To: []string{"reader@example.invalid"}},
	}
}

// Remote success -> failed archive -> still-failing same-id retry ->
// archive recovery across a full reopen -> same-id success with the
// original contents archived and exactly one adapter send.
func TestMailSendArchiveFailureRetryReconcilesAfterReopen(t *testing.T) {
	cacheDir, archiveDir := t.TempDir(), t.TempDir()
	ctx := context.Background()

	svc, runtime, cache, blobs, archive := openMailSendPhase(t, cacheDir, archiveDir, false)
	runtime.handle = func(_ string, in, out any) error {
		return reply(out, SendResult{ExtMsgID: "srv-1", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
	}
	params := mailSendParams("c-retry-1", "original sent body")
	if _, err := svc.Send(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("first send err = %v, want archive unavailable", err)
	}
	if got := mailSendCalls(runtime); got != 1 {
		t.Fatalf("adapter sends = %d, want 1", got)
	}
	if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-1"); err != nil || found {
		t.Fatalf("archived during outage: found=%v err=%v", found, err)
	}

	// Still-failing retry: must not report success, must not re-send.
	if _, err := svc.Send(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("retry during outage err = %v, want archive unavailable", err)
	}
	if got := mailSendCalls(runtime); got != 1 {
		t.Fatalf("adapter sends after retry = %d, want 1", got)
	}

	// Reopen both stores; the pending receipt is durable in ext-cache.
	blobs.Close()
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	svc2, runtime2, _, _, archive2 := openMailSendPhase(t, cacheDir, archiveDir, true)
	runtime2.handle = func(_ string, _, _ any) error {
		return errors.New("adapter must not be re-sent")
	}
	retry := mailSendParams("c-retry-1", "retry text must not overwrite")
	result, err := svc2.Send(ctx, mailTestPlugin, retry)
	if err != nil {
		t.Fatalf("recovery retry: %v", err)
	}
	if result.ExtMsgID != "srv-1" || result.ClientMsgID != "c-retry-1" {
		t.Fatalf("recovery result = %+v", result)
	}
	if got := mailSendCalls(runtime2); got != 0 {
		t.Fatalf("adapter re-sends on recovery = %d, want 0", got)
	}
	got, found, err := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-1")
	if err != nil || !found {
		t.Fatalf("archived after recovery: found=%v err=%v", found, err)
	}
	if got.Subject != "Sent subject" || got.TextMD != "original sent body" || got.FolderExtID != "sent" {
		t.Fatalf("archived envelope = %+v, want original contents", got)
	}

	// A further same-id retry is a plain success and rewrites nothing.
	again, err := svc2.Send(ctx, mailTestPlugin, retry)
	if err != nil || again.ExtMsgID != "srv-1" {
		t.Fatalf("post-recovery retry = %+v err=%v", again, err)
	}
	if got := mailSendCalls(runtime2); got != 0 {
		t.Fatalf("adapter sends after post-recovery retry = %d, want 0", got)
	}
	againMsg, _, _ := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-1")
	if againMsg.UpdatedAt != got.UpdatedAt {
		t.Fatalf("archive rewritten by post-recovery retry: %q -> %q", got.UpdatedAt, againMsg.UpdatedAt)
	}
}

// Echo-authoritative paths (lost RPC response, and RPC success whose
// UpsertIf predicate yields to the echo) must not report mail-send success
// while the echo's archive hook failure is still pending; the same-id
// retry after recovery archives the echo's authoritative contents.
func TestMailSendEchoArchiveFailureBlocksSuccess(t *testing.T) {
	for _, lostResponse := range []bool{true, false} {
		name := "predicate-skip"
		if lostResponse {
			name = "lost-response"
		}
		t.Run(name, func(t *testing.T) {
			cacheDir, archiveDir := t.TempDir(), t.TempDir()
			ctx := context.Background()
			svc, runtime, cache, blobs, archive := openMailSendPhase(t, cacheDir, archiveDir, false)

			echoUpsert := func() {
				echo := mailMessageRecord("sent", "srv-echo", map[string]any{
					"text_md":       "authoritative echo body",
					"client_msg_id": "c-echo-1",
					"ts_ms":         int64(1700000001000),
				})
				if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{echo}}); !errors.Is(err, ErrMailArchiveUnavailable) {
					t.Fatalf("echo upsert err = %v, want archive unavailable", err)
				}
			}
			runtime.handle = func(_ string, in, out any) error {
				echoUpsert()
				if lostResponse {
					return errors.New("response lost")
				}
				return reply(out, SendResult{ExtMsgID: "srv-echo", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
			}

			result, err := svc.Send(ctx, mailTestPlugin, mailSendParams("c-echo-1", "outbound attempt body"))
			if !errors.Is(err, ErrMailArchiveUnavailable) {
				t.Fatalf("send err = %v, want archive unavailable not success", err)
			}
			if result.ExtMsgID != "srv-echo" {
				t.Fatalf("send result = %+v, want echo identity srv-echo", result)
			}
			if got := mailSendCalls(runtime); got != 1 {
				t.Fatalf("adapter sends = %d, want 1", got)
			}
			msg, ok, err := svc.Message(ctx, mailTestPlugin, "w", "sent", "srv-echo")
			if err != nil || !ok || msg.DeliveryState != "committed" {
				t.Fatalf("echo row = %+v ok=%v err=%v, want committed not failed", msg, ok, err)
			}
			if _, found, _ := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-echo"); found {
				t.Fatal("echo archived during outage")
			}

			blobs.Close()
			if err := cache.Close(); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			svc2, runtime2, _, _, archive2 := openMailSendPhase(t, cacheDir, archiveDir, true)
			runtime2.handle = func(_ string, _, _ any) error {
				return errors.New("adapter must not be re-sent")
			}
			retryResult, err := svc2.Send(ctx, mailTestPlugin, mailSendParams("c-echo-1", "retry attempt body"))
			if err != nil {
				t.Fatalf("recovery retry: %v", err)
			}
			if retryResult.ExtMsgID != "srv-echo" || mailSendCalls(runtime2) != 0 {
				t.Fatalf("recovery result = %+v sends=%d", retryResult, mailSendCalls(runtime2))
			}
			got, found, err := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-echo")
			if err != nil || !found {
				t.Fatalf("echo archived after recovery: found=%v err=%v", found, err)
			}
			if got.TextMD != "authoritative echo body" {
				t.Fatalf("archived text = %q, want authoritative echo contents", got.TextMD)
			}
		})
	}
}

// A successfully archived sent copy that the user explicitly trims must
// not be resurrected by a later same-id retry.
func TestMailSendRetryDoesNotReaddAfterTrim(t *testing.T) {
	cacheDir, archiveDir := t.TempDir(), t.TempDir()
	ctx := context.Background()
	svc, runtime, _, _, archive := openMailSendPhase(t, cacheDir, archiveDir, true)
	runtime.handle = func(_ string, in, out any) error {
		return reply(out, SendResult{ExtMsgID: "srv-trim", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
	}
	params := mailSendParams("c-trim-1", "trim me later")
	if _, err := svc.Send(ctx, mailTestPlugin, params); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-trim"); err != nil || !found {
		t.Fatalf("archived after send: found=%v err=%v", found, err)
	}

	trimmed, err := archive.Trim(ctx, wsmailarchive.MailArchiveTrimRequest{
		PluginID: mailTestPlugin, WorkspaceExtID: "w", FolderExtIDs: []string{"sent"},
	})
	if err != nil {
		t.Fatalf("trim: %v", err)
	}
	if trimmed.DeletedMessages != 1 {
		t.Fatalf("trimmed = %+v, want 1 deleted", trimmed)
	}
	if _, found, _ := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-trim"); found {
		t.Fatal("trimmed copy still present")
	}

	result, err := svc.Send(ctx, mailTestPlugin, params)
	if err != nil {
		t.Fatalf("retry after trim: %v", err)
	}
	if result.ExtMsgID != "srv-trim" {
		t.Fatalf("retry result = %+v", result)
	}
	if got := mailSendCalls(runtime); got != 1 {
		t.Fatalf("adapter sends = %d, want 1", got)
	}
	if _, found, _ := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-trim"); found {
		t.Fatal("retry resurrected trimmed copy")
	}
}

func countPendingReceiptMeta(t *testing.T, cache *wsext.CacheStore) int {
	t.Helper()
	ctx := context.Background()
	var n int
	err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM meta WHERE key LIKE 'batch\_hook\_pending:%' ESCAPE '\'`).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Ordinary (non-mail) chat sends never create pending receipts: the
// classifier opts in only mail sends/echoes, so plain chat keeps the
// receipt-free fast path even when a hook is registered.
func TestMailSendOrdinaryChatCreatesNoPendingReceipt(t *testing.T) {
	ctx := context.Background()
	svc, runtime, cache, _, archive := openMailSendPhase(t, t.TempDir(), t.TempDir(), true)
	runtime.handle = func(_ string, in, out any) error {
		return reply(out, SendResult{ExtMsgID: "srv-chat-1", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
	}
	params := SendParams{
		ConversationTarget: ConversationTarget{WorkspaceID: "w", ConversationExtID: "general"},
		ClientMsgID:        "c-chat-1",
		TextMD:             "plain chat body",
	}
	if _, err := svc.Send(ctx, mailTestPlugin, params); err != nil {
		t.Fatalf("ordinary chat send: %v", err)
	}
	key := map[string]string{"workspace_id": "w", "conv_id": "general", "ext_msg_id": "srv-chat-1"}
	pending, err := cache.HasPendingBatchHook(ctx, mailTestPlugin, "chat.message", key)
	if err != nil || pending {
		t.Fatalf("pending for ordinary chat = %v err=%v, want false", pending, err)
	}
	if got := countPendingReceiptMeta(t, cache); got != 0 {
		t.Fatalf("pending receipt rows after ordinary chat = %d, want 0", got)
	}
	if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-chat-1"); err != nil || found {
		t.Fatalf("ordinary chat archived: found=%v err=%v, want untouched", found, err)
	}
	// Same-id retry stays a plain success with no receipt work.
	if _, err := svc.Send(ctx, mailTestPlugin, params); err != nil {
		t.Fatalf("ordinary chat retry: %v", err)
	}
	if got := countPendingReceiptMeta(t, cache); got != 0 {
		t.Fatalf("pending receipt rows after ordinary retry = %d, want 0", got)
	}
}

// A mail-folder send without mail_meta is still opted in via the folder
// declaration (read through the committing tx): when the archive is
// unavailable the pre-commit intent receipt is left behind for the
// same-id retry to reconcile.
func TestMailSendFolderOnlyMailCreatesPendingReceipt(t *testing.T) {
	ctx := context.Background()
	svc, runtime, cache, _, _ := openMailSendPhase(t, t.TempDir(), t.TempDir(), false)

	// Folder declaration commits (projector row) even though the archive
	// hook fails closed with a nil archive.
	if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{mailConvRecord("sent", "sent")}}); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("folder declaration err = %v, want archive unavailable", err)
	}
	runtime.handle = func(_ string, in, out any) error {
		return reply(out, SendResult{ExtMsgID: "srv-folder-1", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
	}
	params := SendParams{
		ConversationTarget: ConversationTarget{WorkspaceID: "w", ConversationExtID: "sent"},
		ClientMsgID:        "c-folder-1",
		TextMD:             "folder-only mail body",
	}
	if _, err := svc.Send(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("folder-only mail send err = %v, want archive unavailable", err)
	}
	key := map[string]string{"workspace_id": "w", "conv_id": "sent", "ext_msg_id": "srv-folder-1"}
	pending, err := cache.HasPendingBatchHook(ctx, mailTestPlugin, "chat.message", key)
	if err != nil || !pending {
		t.Fatalf("pending for folder-only mail = %v err=%v, want true", pending, err)
	}
	if got := countPendingReceiptMeta(t, cache); got != 1 {
		t.Fatalf("pending receipt rows = %d, want 1 (folder declaration itself creates none)", got)
	}
}

// Remote Sent success -> archive failure -> server tombstone (or
// replace_snapshot omission) -> still-failing same-id retry -> full
// reopen -> same-id retry: the retained authoritative payload must land
// in the archive exactly once as deleted_on_server (never live), with
// the pending receipt held through the outage and cleared only after
// the payload archives. The folder-only variant additionally drops the
// folder declaration before the replay: the receipt was classified as
// mail at write time, so the payload must still survive.
func TestMailSendTombstonedRetryArchivesRetainedPayload(t *testing.T) {
	for _, tc := range []struct {
		name       string
		interrupt  string
		folderOnly bool
	}{
		{name: "explicit-tombstone", interrupt: "tombstone"},
		{name: "replace-snapshot-omission", interrupt: "snapshot"},
		{name: "folder-only-missing-folder", interrupt: "tombstone-drop-folder", folderOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			cacheDir, archiveDir := t.TempDir(), t.TempDir()
			svc, runtime, cache, blobs, archive := openMailSendPhase(t, cacheDir, archiveDir, false)

			// Declared live mail folder (commits despite the outage hook).
			if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{mailConvRecord("sent", "sent")}}); !errors.Is(err, ErrMailArchiveUnavailable) {
				t.Fatalf("folder declaration err = %v, want archive unavailable", err)
			}
			payload := []byte("tombstoned-sent attachment payload")
			meta, err := blobs.StageDirect(ctx, mailTestPlugin, "mail:att-tomb-1", "text/plain", "note.txt", wsext.BlobPurposeFull, payload)
			if err != nil {
				t.Fatalf("StageDirect: %v", err)
			}
			const origText = "original tombstoned body"
			var params SendParams
			if tc.folderOnly {
				params = SendParams{
					ConversationTarget: ConversationTarget{WorkspaceID: "w", ConversationExtID: "sent"},
					ClientMsgID:        "c-tomb-1",
					TextMD:             origText,
				}
			} else {
				params = mailSendParams("c-tomb-1", origText)
			}
			params.Attachments = []OutboundAttachment{{BlobID: meta.BlobID}}
			runtime.handle = func(_ string, in, out any) error {
				return reply(out, SendResult{ExtMsgID: "srv-tomb-1", TsMs: 1700000001000, ClientMsgID: in.(SendParams).ClientMsgID})
			}
			if _, err := svc.Send(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailArchiveUnavailable) {
				t.Fatalf("first send err = %v, want archive unavailable", err)
			}
			if got := mailSendCalls(runtime); got != 1 {
				t.Fatalf("adapter sends = %d, want 1", got)
			}
			pendingKey := map[string]string{"workspace_id": "w", "conv_id": "sent", "ext_msg_id": "srv-tomb-1"}
			assertPending := func(want bool) {
				t.Helper()
				pending, err := cache.HasPendingBatchHook(ctx, mailTestPlugin, "chat.message", pendingKey)
				if err != nil || pending != want {
					t.Fatalf("pending = %v err=%v, want %v", pending, err, want)
				}
			}
			assertPending(true)
			if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-tomb-1"); err != nil || found {
				t.Fatalf("archived during outage: found=%v err=%v", found, err)
			}

			// Server-side removal lands before any retry, while the
			// archive hook is still unavailable.
			tombstoneMsg := wsext.CacheUpsertRecord{
				Type: "chat.message", Tombstone: true,
				Key: map[string]any{"workspace_id": "w", "conv_id": "sent", "ext_msg_id": "srv-tomb-1"},
			}
			switch tc.interrupt {
			case "tombstone":
				if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{tombstoneMsg}}); !errors.Is(err, ErrMailArchiveUnavailable) {
					t.Fatalf("tombstone err = %v, want archive unavailable", err)
				}
			case "snapshot":
				if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{
					Mode:  wsext.CacheUpsertModeReplaceSnapshot,
					Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "sent"},
					Records: []wsext.CacheUpsertRecord{
						mailMessageRecord("sent", "srv-other", nil),
					},
				}); !errors.Is(err, ErrMailArchiveUnavailable) {
					t.Fatalf("snapshot err = %v, want archive unavailable", err)
				}
			case "tombstone-drop-folder":
				if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{{
					Type: "chat.conversation", Tombstone: true,
					Key: map[string]any{"workspace_id": "w", "conv_id": "sent"},
				}}}); err != nil {
					t.Fatalf("folder tombstone err = %v, want nil (non-message records are not archive-gated)", err)
				}
				if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{tombstoneMsg}}); err != nil {
					t.Fatalf("tombstone err = %v, want nil (folder declaration gone, archive hook no-ops)", err)
				}
			}
			assertPending(true)

			// The committed chat row id survives and ext_records keeps
			// the retained payload under the tombstone.
			var tombstoneUpdatedAt, tombstoneFlag int64
			var dataJSON string
			err = cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT updated_at, tombstone, data_json FROM ext_records WHERE plugin_id = ? AND record_type = 'chat.message' AND key_json LIKE ?`, mailTestPlugin, `%"srv-tomb-1"%`).Scan(&tombstoneUpdatedAt, &tombstoneFlag, &dataJSON)
			})
			if err != nil {
				t.Fatalf("read tombstoned shared row: %v", err)
			}
			if tombstoneFlag != 1 || tombstoneUpdatedAt <= 0 {
				t.Fatalf("shared row tombstone=%d updated_at=%d, want tombstoned with positive time", tombstoneFlag, tombstoneUpdatedAt)
			}
			if !strings.Contains(dataJSON, origText) {
				t.Fatalf("retained data_json = %q, want original body", dataJSON)
			}

			// Retry during the outage: no success, no adapter re-send,
			// receipt retained, nothing archived.
			if _, err := svc.Send(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailArchiveUnavailable) {
				t.Fatalf("retry during outage err = %v, want archive unavailable", err)
			}
			if got := mailSendCalls(runtime); got != 1 {
				t.Fatalf("adapter sends after outage retry = %d, want 1", got)
			}
			assertPending(true)
			if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-tomb-1"); err != nil || found {
				t.Fatalf("archived during outage retry: found=%v err=%v", found, err)
			}

			// Reopen both stores; the pending receipt is durable.
			blobs.Close()
			if err := cache.Close(); err != nil {
				t.Fatal(err)
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			svc2, runtime2, cache2, _, archive2 := openMailSendPhase(t, cacheDir, archiveDir, true)
			runtime2.handle = func(_ string, _, _ any) error {
				return errors.New("adapter must not be re-sent")
			}
			result, err := svc2.Send(ctx, mailTestPlugin, params)
			if err != nil {
				t.Fatalf("recovery retry: %v", err)
			}
			if result.ExtMsgID != "srv-tomb-1" || mailSendCalls(runtime2) != 0 {
				t.Fatalf("recovery result = %+v sends=%d, want srv-tomb-1 with no re-send", result, mailSendCalls(runtime2))
			}

			got, found, err := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-tomb-1")
			if err != nil || !found {
				t.Fatalf("archived after recovery: found=%v err=%v", found, err)
			}
			if got.ServerState != wsmailarchive.ServerStateDeleted ||
				got.TextMD != origText || got.FolderExtID != "sent" {
				t.Fatalf("archived envelope = %+v, want deleted retained payload in sent folder", got)
			}
			if want := formatMailArchiveTime(time.UnixMilli(tombstoneUpdatedAt).UTC()); got.ServerDeletedAt != want {
				t.Fatalf("server_deleted_at = %q, want tombstone time %q", got.ServerDeletedAt, want)
			}
			if !tc.folderOnly && got.Subject != "Sent subject" {
				t.Fatalf("subject = %q, want retained mail_meta subject", got.Subject)
			}
			if len(got.Attachments) != 1 || got.Attachments[0].SHA256 != meta.SHA256 || got.Attachments[0].SizeBytes != int64(len(payload)) {
				t.Fatalf("attachments = %+v, want retained legacy attachment", got.Attachments)
			}

			// Attachment ownership is scoped to the recovered message:
			// its exact owner may stream the bytes, another owner may not.
			owner := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "srv-tomb-1"}
			blobMeta, rc, err := archive2.OpenBlob(ctx, owner, meta.SHA256)
			if err != nil {
				t.Fatalf("OpenBlob exact owner: %v", err)
			}
			blobBytes, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("read archived attachment: %v", err)
			}
			if string(blobBytes) != string(payload) || blobMeta.SizeBytes != int64(len(payload)) {
				t.Fatalf("archived attachment = %q meta=%+v, want original payload", blobBytes, blobMeta)
			}
			other := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "someone-else"}
			if _, found, err := archive2.LookupBlob(ctx, other, meta.SHA256); err != nil || found {
				t.Fatalf("LookupBlob other owner found=%v err=%v, want denial", found, err)
			}

			// FTS keeps the deleted-on-server payload searchable.
			page, err := archive2.Search(ctx, wsmailarchive.SearchQuery{
				Folders: []wsmailarchive.Folder{{PluginID: mailTestPlugin, WorkspaceExtID: "w", FolderExtID: "sent"}},
				Query:   "tombstoned",
			})
			if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "srv-tomb-1" || page.Hits[0].ServerState != wsmailarchive.ServerStateDeleted {
				t.Fatalf("FTS search hits = %+v err=%v, want the deleted retained payload", page.Hits, err)
			}

			// Receipt cleared only now, after the payload landed.
			pending, err := cache2.HasPendingBatchHook(ctx, mailTestPlugin, "chat.message", pendingKey)
			if err != nil || pending {
				t.Fatalf("pending after recovery = %v err=%v, want false", pending, err)
			}
			if got := countPendingReceiptMeta(t, cache2); got != 0 {
				t.Fatalf("pending receipt rows after recovery = %d, want 0", got)
			}

			// A further same-id retry is a plain success and rewrites nothing.
			if _, err := svc2.Send(ctx, mailTestPlugin, params); err != nil {
				t.Fatalf("post-recovery retry: %v", err)
			}
			if got := mailSendCalls(runtime2); got != 0 {
				t.Fatalf("adapter sends after post-recovery retry = %d, want 0", got)
			}
			againMsg, _, _ := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-tomb-1")
			if againMsg.UpdatedAt != got.UpdatedAt {
				t.Fatalf("archive rewritten by post-recovery retry: %q -> %q", got.UpdatedAt, againMsg.UpdatedAt)
			}
		})
	}
}
