package wschat

import (
	"context"
	"database/sql"
	"errors"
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
