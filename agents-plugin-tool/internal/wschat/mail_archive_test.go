package wschat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

type mailArchiveTestEnv struct {
	cache   *wsext.CacheStore
	archive *wsmailarchive.Store
	blobs   *wsext.BlobStore
	dir     string
}

func newMailArchiveTestEnv(t *testing.T, withArchive bool) *mailArchiveTestEnv {
	t.Helper()
	ctx := context.Background()
	cacheDir := t.TempDir()
	cache, err := wsext.OpenCache(cacheDir, wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })

	archiveDir := t.TempDir()
	var archive *wsmailarchive.Store
	if withArchive {
		archive, err = wsmailarchive.Open(archiveDir, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = archive.Close() })
	}
	blobs, err := wsext.NewBlobStore(cacheDir, wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })

	if err := RegisterWithMailArchive(ctx, cache, nil, nil, nil, archive, blobs); err != nil {
		t.Fatal(err)
	}
	return &mailArchiveTestEnv{cache: cache, archive: archive, blobs: blobs, dir: archiveDir}
}

func mailConvRecord(convID, role string) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{
		Type: "chat.conversation",
		Key:  map[string]any{"workspace_id": "w", "conv_id": convID},
		Data: map[string]any{"kind": "mail_folder", "display_name": "Folder " + convID, "folder_role": role},
	}
}

func mailMessageRecord(convID, msgID string, extra map[string]any) wsext.CacheUpsertRecord {
	data := map[string]any{
		"ts_ms":     int64(1700000000000),
		"seq":       int64(1),
		"text_md":   "mail body",
		"mail_meta": map[string]any{"subject": "Quarterly report", "to": []any{"reader@example.invalid"}},
	}
	for k, v := range extra {
		data[k] = v
	}
	return wsext.CacheUpsertRecord{
		Type: "chat.message",
		Key:  map[string]any{"workspace_id": "w", "conv_id": convID, "ext_msg_id": msgID},
		Data: data,
	}
}

func upsertBatch(ctx context.Context, t *testing.T, cache *wsext.CacheStore, plugin string, records ...wsext.CacheUpsertRecord) {
	t.Helper()
	result, err := cache.Upsert(ctx, plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if len(result.Rejected) > 0 || result.Applied != len(records) {
		t.Fatalf("Upsert result=%+v want applied=%d", result, len(records))
	}
}

const mailTestPlugin = "mail-test"

func TestMailArchiveCopyOnUpsertAndFolderMove(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
	)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found {
		t.Fatalf("archived message found=%v err=%v", found, err)
	}
	if got.Subject != "Quarterly report" || got.FolderExtID != "inbox" || got.FolderRole != "inbox" {
		t.Fatalf("envelope = %+v", got)
	}
	if got.BodyHTMLSanitized != "" {
		t.Fatalf("raw HTML must never be stored as sanitized: %q", got.BodyHTMLSanitized)
	}
	if !strings.Contains(got.MailMetaJSON, "Quarterly report") {
		t.Fatalf("mail_meta_json = %q", got.MailMetaJSON)
	}

	// Folder move: same identity, new conv_id.
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("proj-a", "archive"),
		mailMessageRecord("proj-a", "m1", nil),
	)
	moved, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found || moved.FolderExtID != "proj-a" || moved.FolderRole != "archive" {
		t.Fatalf("moved envelope = %+v found=%v err=%v", moved, found, err)
	}
	inboxList, err := env.archive.ListMessages(ctx, mailTestPlugin, "w", "inbox", 10)
	if err != nil || len(inboxList) != 0 {
		t.Fatalf("inbox list after move = %+v err=%v", inboxList, err)
	}
}

func TestMailArchiveRetentionTombstoneSnapshotMoveAndUninstall(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
		mailMessageRecord("inbox", "m2", nil),
	)

	// Explicit tombstone: archive row retained and marked deleted_on_server.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.message", Tombstone: true,
		Key: map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "m1"},
	})
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found || got.ServerState != wsmailarchive.ServerStateDeleted || got.Subject != "Quarterly report" {
		t.Fatalf("tombstoned envelope = %+v found=%v err=%v", got, found, err)
	}

	// deleted_at_ms payload also marks deleted_on_server (payload retained).
	deletedPayload := mailMessageRecord("inbox", "m2", map[string]any{"deleted_at_ms": int64(1700000001000)})
	upsertBatch(ctx, t, env.cache, mailTestPlugin, deletedPayload)
	got2, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m2")
	if !found || got2.ServerState != wsmailarchive.ServerStateDeleted || got2.PlainFallback == "" {
		t.Fatalf("deleted_at envelope = %+v found=%v", got2, found)
	}

	// Revive m1, then a replace_snapshot that omits m1 sweeps it again.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailMessageRecord("inbox", "m1", nil))
	result, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{
		Mode:  wsext.CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "inbox"},
		Records: []wsext.CacheUpsertRecord{
			mailMessageRecord("inbox", "m2", nil),
			mailMessageRecord("inbox", "m3", nil),
		},
	})
	if err != nil || len(result.Rejected) > 0 {
		t.Fatalf("snapshot Upsert result=%+v err=%v", result, err)
	}
	got1, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || got1.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("snapshot-swept envelope = %+v found=%v", got1, found)
	}

	// Tombstone for a never-seen message captures an archive-only row.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.message", Tombstone: true,
		Key: map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "ghost"},
	})
	ghost, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "ghost")
	if err != nil || !found || ghost.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("ghost envelope = %+v found=%v err=%v", ghost, found, err)
	}

	// Uninstall purges the shared cache (and legacy blobs) but never the archive.
	if err := env.cache.DeletePluginData(ctx, mailTestPlugin); err != nil {
		t.Fatalf("DeletePluginData: %v", err)
	}
	if err := env.blobs.RemovePlugin(mailTestPlugin); err != nil {
		t.Fatalf("RemovePlugin: %v", err)
	}
	for _, id := range []string{"m1", "m2", "ghost"} {
		if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", id); err != nil || !found {
			t.Fatalf("post-uninstall %s found=%v err=%v", id, found, err)
		}
	}
}

func TestMailArchiveFailsClosedWithoutArchive(t *testing.T) {
	env := newMailArchiveTestEnv(t, false)
	ctx := context.Background()

	// Non-mail chat keeps working.
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		wsext.CacheUpsertRecord{
			Type: "chat.conversation",
			Key:  map[string]any{"workspace_id": "w", "conv_id": "general"},
			Data: map[string]any{"kind": "channel_public", "display_name": "General"},
		},
		wsext.CacheUpsertRecord{
			Type: "chat.message",
			Key:  map[string]any{"workspace_id": "w", "conv_id": "general", "ext_msg_id": "c1"},
			Data: map[string]any{"ts_ms": int64(1700000000000), "text_md": "hello"},
		},
	)

	// Mail fails closed: upsert is not acknowledged.
	_, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
	}})
	if !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("mail upsert err = %v, want ErrMailArchiveUnavailable", err)
	}
}

func TestMailArchiveAttachmentImportLegacyAndExternal(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	payload := []byte("attachment-bytes")
	meta, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-1", "text/plain", "note.txt", wsext.BlobPurposeFull, payload)
	if err != nil {
		t.Fatalf("StageDirect: %v", err)
	}

	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", map[string]any{
			"attachments": []any{
				map[string]any{"ext_ref": "blob:" + meta.BlobID, "blob_id": meta.BlobID, "filename": "note.txt", "mime": "text/plain", "size_bytes": int64(len(payload))},
				map[string]any{"ext_ref": "https://files.example.invalid/big.zip", "filename": "big.zip", "mime": "application/zip", "size_bytes": int64(999), "external_link": true},
			},
		}),
	)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found {
		t.Fatalf("GetMessage found=%v err=%v", found, err)
	}
	if len(got.Attachments) != 2 {
		t.Fatalf("attachments = %+v", got.Attachments)
	}
	legacy := got.Attachments[0]
	if legacy.SHA256 != meta.SHA256 || legacy.SizeBytes != meta.SizeBytes {
		t.Fatalf("legacy ref = %+v want sha=%s size=%d", legacy, meta.SHA256, meta.SizeBytes)
	}
	// Streamed SHA is verified bytes, and ownership is scoped to this message.
	owner := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "m1"}
	blob, found, err := env.archive.LookupBlob(ctx, owner, legacy.SHA256)
	if err != nil || !found || blob.SizeBytes != int64(len(payload)) {
		t.Fatalf("LookupBlob owner = %+v found=%v err=%v", blob, found, err)
	}
	other := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "someone-else"}
	if _, found, err := env.archive.LookupBlob(ctx, other, legacy.SHA256); err != nil || found {
		t.Fatalf("LookupBlob other owner found=%v err=%v, want denial", found, err)
	}
	external := got.Attachments[1]
	if !external.ExternalLink || external.SHA256 != "" || external.ExtRef != "https://files.example.invalid/big.zip" {
		t.Fatalf("external ref = %+v", external)
	}
}

func TestMailArchiveMissingAndOversizeAttachmentFailClosed(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	missing := mailMessageRecord("inbox", "m-missing", map[string]any{
		"attachments": []any{
			map[string]any{"ext_ref": "mail:att-missing", "filename": "a.bin", "mime": "application/octet-stream", "size_bytes": int64(12)},
		},
	})
	_, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{missing}})
	if !errors.Is(err, ErrMailAttachmentUnavailable) {
		t.Fatalf("missing attachment err = %v", err)
	}
	if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-missing"); err != nil || found {
		t.Fatalf("failed ingest must retain no envelope: found=%v err=%v", found, err)
	}

	oversize := mailMessageRecord("inbox", "m-oversize", map[string]any{
		"attachments": []any{
			map[string]any{"ext_ref": "mail:att-big", "filename": "big.bin", "mime": "application/octet-stream", "size_bytes": int64(26 * 1024 * 1024)},
		},
	})
	_, err = env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{oversize}})
	if !errors.Is(err, ErrMailAttachmentUnavailable) || !strings.Contains(err.Error(), "mail_archive_stream") {
		t.Fatalf("oversize err = %v, want retryable adapter-upgrade error", err)
	}

	// Once the payload is cached under its full ext_ref, replay succeeds and
	// the streamed SHA/size are recorded.
	payload := []byte("now-cached")
	meta, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-missing", "application/octet-stream", "a.bin", wsext.BlobPurposeFull, payload)
	if err != nil {
		t.Fatalf("StageDirect: %v", err)
	}
	// Declared size must now match the cached bytes.
	replay := mailMessageRecord("inbox", "m-missing", map[string]any{
		"attachments": []any{
			map[string]any{"ext_ref": "mail:att-missing", "filename": "a.bin", "mime": "application/octet-stream", "size_bytes": int64(len(payload))},
		},
	})
	upsertBatch(ctx, t, env.cache, mailTestPlugin, replay)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-missing")
	if err != nil || !found || len(got.Attachments) != 1 || got.Attachments[0].SHA256 != meta.SHA256 {
		t.Fatalf("replayed envelope = %+v found=%v err=%v", got, found, err)
	}
}

func TestMailArchiveReplayAfterSharedCommitFailure(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	// Force the shared transaction to abort after validation; the archive
	// hook must not run, and replay after dropping the trigger succeeds.
	failTrigger := `CREATE TRIGGER mail_archive_test_fail BEFORE INSERT ON ext_records BEGIN SELECT RAISE(ABORT, 'forced shared failure'); END`
	if err := env.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, failTrigger)
		return err
	}); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	record := mailMessageRecord("inbox", "m1", nil)
	if _, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{record}}); err == nil {
		t.Fatalf("forced shared failure must error")
	}
	if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1"); err != nil || found {
		t.Fatalf("archive must stay empty on shared failure: found=%v err=%v", found, err)
	}
	if err := env.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DROP TRIGGER mail_archive_test_fail`)
		return err
	}); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, record)
	if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1"); err != nil || !found {
		t.Fatalf("replayed envelope found=%v err=%v", found, err)
	}
}

func TestMailArchiveReplayAfterArchiveFailure(t *testing.T) {
	ctx := context.Background()
	cacheDir := t.TempDir()
	cache, err := wsext.OpenCache(cacheDir, wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	blobs, err := wsext.NewBlobStore(cacheDir, wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })

	archiveDir := t.TempDir()
	archive, err := wsmailarchive.Open(archiveDir, "")
	if err != nil {
		t.Fatal(err)
	}
	sink := newMailArchiveSink(cache, archive, blobs)
	for _, spec := range RecordTypes() {
		if err := cache.RegisterRecordType(spec); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.RegisterProjector(ctx, NewProjector(nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	cache.RegisterBatchHook(sink)

	upsertBatch(ctx, t, cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	// Close the archive: the shared commit lands but the acknowledgement is
	// withheld, and no envelope is visible.
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	record := mailMessageRecord("inbox", "m1", nil)
	if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{record}}); err == nil {
		t.Fatalf("closed archive must fail the batch")
	}

	// Repair the archive and replay the identical batch: idempotent success.
	reopened, err := wsmailarchive.Open(archiveDir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	sink.archive = reopened
	upsertBatch(ctx, t, cache, mailTestPlugin, record)
	got, found, err := reopened.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found || got.Subject != "Quarterly report" {
		t.Fatalf("replayed envelope = %+v found=%v err=%v", got, found, err)
	}
	// Replay again: still one row, no duplication.
	upsertBatch(ctx, t, cache, mailTestPlugin, record)
	list, err := reopened.ListMessages(ctx, mailTestPlugin, "w", "inbox", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("idempotent replay list = %+v err=%v", list, err)
	}
}

func TestMailArchiveOutOfOrderFolderMetadata(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	// Message with mail_meta arrives before its folder is declared.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailMessageRecord("inbox", "m1", nil))
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if err != nil || !found {
		t.Fatalf("envelope before folder declaration found=%v err=%v", found, err)
	}
	if got.FolderRole != "" {
		t.Fatalf("role before declaration = %q", got.FolderRole)
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))
	got, _, _ = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if got.FolderRole != "inbox" {
		t.Fatalf("role after declaration = %q", got.FolderRole)
	}

	// Plain chat message in a folder that later becomes a mail folder is
	// retroactively archived.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.conversation",
		Key:  map[string]any{"workspace_id": "w", "conv_id": "later"},
		Data: map[string]any{"kind": "channel_public", "display_name": "Later"},
	}, wsext.CacheUpsertRecord{
		Type: "chat.message",
		Key:  map[string]any{"workspace_id": "w", "conv_id": "later", "ext_msg_id": "mx"},
		Data: map[string]any{"ts_ms": int64(1700000000000), "text_md": "early text"},
	})
	if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "mx"); err != nil || found {
		t.Fatalf("mx must not be archived as chat: found=%v err=%v", found, err)
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("later", "archive"))
	gotX, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "mx")
	if err != nil || !found || gotX.FolderRole != "archive" || gotX.PlainFallback == "" {
		t.Fatalf("retroactively archived mx = %+v found=%v err=%v", gotX, found, err)
	}
}

func TestMailArchiveNonMailChatUntouched(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		wsext.CacheUpsertRecord{
			Type: "chat.conversation",
			Key:  map[string]any{"workspace_id": "w", "conv_id": "general"},
			Data: map[string]any{"kind": "channel_public", "display_name": "General"},
		},
		wsext.CacheUpsertRecord{
			Type: "chat.message",
			Key:  map[string]any{"workspace_id": "w", "conv_id": "general", "ext_msg_id": "c1"},
			Data: map[string]any{"ts_ms": int64(1700000000000), "text_md": "hello"},
		},
	)
	if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "c1"); err != nil || found {
		t.Fatalf("chat message must not be archived: found=%v err=%v", found, err)
	}
	list, err := env.archive.ListMessages(ctx, mailTestPlugin, "w", "general", 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("chat folder archive list = %+v err=%v", list, err)
	}
}

func plainChatMessageRecord(convID, msgID string, extra map[string]any) wsext.CacheUpsertRecord {
	data := map[string]any{"ts_ms": int64(1700000000000), "seq": int64(1), "text_md": "chat text"}
	for k, v := range extra {
		data[k] = v
	}
	return wsext.CacheUpsertRecord{
		Type: "chat.message",
		Key:  map[string]any{"workspace_id": "w", "conv_id": convID, "ext_msg_id": msgID},
		Data: data,
	}
}

func plainConvRecord(convID string) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{
		Type: "chat.conversation",
		Key:  map[string]any{"workspace_id": "w", "conv_id": convID},
		Data: map[string]any{"kind": "channel_public", "display_name": "Chat " + convID},
	}
}

func TestMailArchiveSnapshotReplayAfterLateFailure(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
		mailMessageRecord("inbox", "m2", nil),
	)
	params := wsext.CacheUpsertParams{
		Mode:  wsext.CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "inbox"},
		Records: []wsext.CacheUpsertRecord{
			mailMessageRecord("inbox", "m2", nil),
			mailMessageRecord("inbox", "m3", map[string]any{
				"attachments": []any{
					map[string]any{"ext_ref": "mail:att-snap", "filename": "s.bin", "mime": "application/octet-stream", "size_bytes": int64(4)},
				},
			}),
		},
	}
	// Late-point failure: m3's attachment is missing, so the hook fails
	// after m2 archived but before the swept m1 could be marked. The
	// shared snapshot committed (m1 tombstoned there); replaying it must
	// still mark the archive-only omission via scope reconciliation —
	// Absent is empty on replay.
	if _, err := env.cache.Upsert(ctx, mailTestPlugin, params); !errors.Is(err, ErrMailAttachmentUnavailable) {
		t.Fatalf("snapshot with missing attachment err = %v", err)
	}
	m1, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || m1.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("m1 before replay = %+v found=%v, want still live (late failure withheld marking)", m1, found)
	}
	if _, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-snap", "application/octet-stream", "s.bin", wsext.BlobPurposeFull, []byte("snap")); err != nil {
		t.Fatalf("StageDirect: %v", err)
	}
	result, err := env.cache.Upsert(ctx, mailTestPlugin, params)
	if err != nil || len(result.Rejected) != 0 || result.Applied != 2 {
		t.Fatalf("snapshot replay result=%+v err=%v", result, err)
	}
	m1, found, _ = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || m1.ServerState != wsmailarchive.ServerStateDeleted || m1.Subject != "Quarterly report" {
		t.Fatalf("m1 after replay = %+v found=%v, want deleted_on_server retained", m1, found)
	}
	if _, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m3"); !found {
		t.Fatalf("m3 must be archived after replay")
	}
}

func TestMailArchiveSnapshotAfterReinstallMarksArchiveOnlyRows(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
		mailMessageRecord("inbox", "m2", nil),
	)
	if err := env.cache.DeletePluginData(ctx, mailTestPlugin); err != nil {
		t.Fatalf("DeletePluginData: %v", err)
	}
	if err := env.blobs.RemovePlugin(mailTestPlugin); err != nil {
		t.Fatalf("RemovePlugin: %v", err)
	}
	// Fresh snapshot after reinstall lists only m2. No Absent can be
	// computed (shared cache was wiped); scope reconciliation must mark
	// the archive-only m1 deleted_on_server without erasing it.
	result, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{
		Mode:  wsext.CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "inbox"},
		Records: []wsext.CacheUpsertRecord{
			mailConvRecord("inbox", "inbox"),
			mailMessageRecord("inbox", "m2", nil),
		},
	})
	if err != nil || len(result.Rejected) != 0 {
		t.Fatalf("post-reinstall snapshot result=%+v err=%v", result, err)
	}
	m1, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || m1.ServerState != wsmailarchive.ServerStateDeleted || m1.Subject != "Quarterly report" {
		t.Fatalf("archive-only m1 = %+v found=%v, want deleted_on_server retained", m1, found)
	}
	m2, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m2")
	if !found || m2.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("listed m2 = %+v found=%v, want live", m2, found)
	}
}

func TestMailArchiveSnapshotRejectedListedKeyStaysLive(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
		mailMessageRecord("inbox", "m2", nil),
	)
	// m1 is listed with a valid key but invalid data: rejected by the
	// shared cache, yet present in the snapshot listing. Reconciliation
	// must not mark it deleted.
	result, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{
		Mode:  wsext.CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "inbox"},
		Records: []wsext.CacheUpsertRecord{
			mailMessageRecord("inbox", "m2", nil),
			{
				Type: "chat.message",
				Key:  map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "m1"},
				Data: map[string]any{"unknown_column": "bad"},
			},
		},
	})
	if err != nil || result.Applied != 1 || len(result.Rejected) != 1 {
		t.Fatalf("snapshot result=%+v err=%v, want applied=1 rejected=1", result, err)
	}
	m1, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || m1.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("rejected-but-listed m1 = %+v found=%v, want live", m1, found)
	}
}

func TestMailArchiveLateTombstoneDoesNotDeleteMovedMessage(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
	)
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("proj-a", "archive"),
		mailMessageRecord("proj-a", "m1", nil),
	)
	tombstone := func(conv string) wsext.CacheUpsertRecord {
		return wsext.CacheUpsertRecord{
			Type:      "chat.message",
			Tombstone: true,
			Key:       map[string]any{"workspace_id": "w", "conv_id": conv, "ext_msg_id": "m1"},
		}
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, tombstone("inbox"))
	got, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || got.ServerState != wsmailarchive.ServerStateLive || got.FolderExtID != "proj-a" {
		t.Fatalf("late prior-folder tombstone = %+v found=%v, want live in proj-a", got, found)
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, tombstone("proj-a"))
	got, found, _ = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("current-folder tombstone = %+v found=%v, want deleted_on_server", got, found)
	}
}

func TestMailArchiveUnknownTombstoneWritesNothing(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, plainConvRecord("general"))
	tombstone := func(conv, msg string) wsext.CacheUpsertRecord {
		return wsext.CacheUpsertRecord{
			Type:      "chat.message",
			Tombstone: true,
			Key:       map[string]any{"workspace_id": "w", "conv_id": conv, "ext_msg_id": msg},
		}
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin, tombstone("general", "ghost-chat"))
	upsertBatch(ctx, t, env.cache, mailTestPlugin, tombstone("never-declared", "ghost-unknown"))
	for _, id := range []string{"ghost-chat", "ghost-unknown"} {
		if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", id); err != nil || found {
			t.Fatalf("unknown Chat tombstone %s wrote archive row: found=%v err=%v", id, found, err)
		}
	}
}

func TestMailArchiveDeletedAtPayloadPreservesContent(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m1", nil),
	)
	// Fresh snapshot-mode payload carrying only the delete marker: the
	// server omits body/meta, which must not wipe the archived copy.
	result, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{
		Mode:  wsext.CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "chat.message", "workspace_id": "w", "conv_id": "inbox"},
		Records: []wsext.CacheUpsertRecord{
			{
				Type: "chat.message",
				Key:  map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "m1"},
				Data: map[string]any{"ts_ms": int64(1700000000000), "deleted_at_ms": int64(1700000001000)},
			},
		},
	})
	if err != nil || len(result.Rejected) != 0 {
		t.Fatalf("deleted snapshot result=%+v err=%v", result, err)
	}
	got, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m1")
	if !found || got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("deleted_at envelope = %+v found=%v", got, found)
	}
	if got.Subject != "Quarterly report" || got.TextMD == "" {
		t.Fatalf("deleted_at payload wiped archived content: %+v", got)
	}
}

func TestMailArchiveRetroactivePartialFailureResumes(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		plainConvRecord("later"),
		plainChatMessageRecord("later", "a-first", nil),
		plainChatMessageRecord("later", "b-second", map[string]any{
			"attachments": []any{
				map[string]any{"ext_ref": "mail:att-retro", "filename": "b.bin", "mime": "application/octet-stream", "size_bytes": int64(5)},
			},
		}),
	)
	// First declaration fails partway (b-second's payload missing): the
	// batch is not acknowledged and no scan marker is recorded.
	if _, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{mailConvRecord("later", "archive")}}); err == nil {
		t.Fatalf("retroactive declaration with missing attachment must fail")
	}
	first, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "a-first")
	if !found {
		t.Fatalf("a-first must be archived before the failure point")
	}
	if _, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "b-second"); found {
		t.Fatalf("b-second must not be archived while its payload is missing")
	}
	meta, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-retro", "application/octet-stream", "b.bin", wsext.BlobPurposeFull, []byte("retro"))
	if err != nil {
		t.Fatalf("StageDirect: %v", err)
	}
	// Retry resumes the missed row without rewriting a-first.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("later", "archive"))
	again, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "a-first")
	if !found || again.UpdatedAt != first.UpdatedAt {
		t.Fatalf("a-first rewritten on retry: first=%+v again=%+v", first, again)
	}
	second, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "b-second")
	if !found || second.FolderRole != "archive" || len(second.Attachments) != 1 || second.Attachments[0].SHA256 != meta.SHA256 {
		t.Fatalf("b-second after retry = %+v found=%v", second, found)
	}
	// Move b-second to inbox, then refresh the old folder's metadata:
	// the durable scan marker prevents rehoming it back.
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "b-second", nil),
	)
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("later", "archive"))
	moved, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "b-second")
	if !found || moved.FolderExtID != "inbox" {
		t.Fatalf("ordinary folder refresh rehomed moved row: %+v found=%v", moved, found)
	}
}

func TestMailArchiveRetroactiveSkipsMovedTombstonedPending(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		plainConvRecord("later2"),
		plainChatMessageRecord("later2", "m-live", nil),
		plainChatMessageRecord("later2", "m-pend", nil),
		plainChatMessageRecord("later2", "m-tomb", nil),
		plainChatMessageRecord("later2", "mx", nil),
	)
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type:      "chat.message",
		Tombstone: true,
		Key:       map[string]any{"workspace_id": "w", "conv_id": "later2", "ext_msg_id": "m-tomb"},
	})
	if err := env.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE chat_messages SET delivery_state='sending' WHERE plugin_id=? AND workspace_ext_id='w' AND conversation_ext_id='later2' AND ext_msg_id='m-pend'`, mailTestPlugin)
		return err
	}); err != nil {
		t.Fatalf("mark pending: %v", err)
	}
	// mx moves into the mail inbox (archived there) before later2 is
	// declared a mail folder.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailMessageRecord("inbox", "mx", nil))
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("later2", "archive"))

	mx, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "mx")
	if !found || mx.FolderExtID != "inbox" {
		t.Fatalf("moved mx rehomed by retroactive scan: %+v found=%v", mx, found)
	}
	live, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-live")
	if !found || live.FolderExtID != "later2" || live.FolderRole != "archive" {
		t.Fatalf("retroactively archived m-live = %+v found=%v", live, found)
	}
	for _, id := range []string{"m-tomb", "m-pend"} {
		if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", id); err != nil || found {
			t.Fatalf("%s must be excluded from retroactive scan: found=%v err=%v", id, found, err)
		}
	}
}

func TestMailArchiveLegacyThumbnailRejectedReuseAndExternalString(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	thumb, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-thumb", "image/png", "t.png", wsext.BlobPurposeThumbnail, []byte("thumb"))
	if err != nil {
		t.Fatalf("StageDirect thumb: %v", err)
	}
	_, err = env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{
		mailMessageRecord("inbox", "m-thumb", map[string]any{
			"attachments": []any{
				map[string]any{"ext_ref": "blob:" + thumb.BlobID, "blob_id": thumb.BlobID, "filename": "t.png", "mime": "image/png", "size_bytes": int64(5)},
			},
		}),
	}})
	if !errors.Is(err, ErrMailAttachmentUnavailable) {
		t.Fatalf("thumbnail legacy import err = %v, want ErrMailAttachmentUnavailable", err)
	}
	if _, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-thumb"); found {
		t.Fatalf("thumbnail import must retain no envelope")
	}

	// external_link carrying the actual URL as a string.
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailMessageRecord("inbox", "m-ext", map[string]any{
			"attachments": []any{
				map[string]any{"ext_ref": "mail:big1", "filename": "big.zip", "mime": "application/zip", "size_bytes": int64(999), "external_link": "https://files.example.invalid/big.zip"},
			},
		}),
	)
	ext, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-ext")
	if !found || len(ext.Attachments) != 1 || !ext.Attachments[0].ExternalLink || ext.Attachments[0].URL != "https://files.example.invalid/big.zip" {
		t.Fatalf("external string-link ref = %+v found=%v", ext.Attachments, found)
	}

	// Legacy full import, then the ext-blobs payload is deleted: a later
	// metadata update reuses the already-archived reference.
	full, err := env.blobs.StageDirect(ctx, mailTestPlugin, "mail:att-reuse", "text/plain", "r.txt", wsext.BlobPurposeFull, []byte("reuse-me"))
	if err != nil {
		t.Fatalf("StageDirect full: %v", err)
	}
	att := []any{
		map[string]any{"ext_ref": "blob:" + full.BlobID, "blob_id": full.BlobID, "filename": "r.txt", "mime": "text/plain", "size_bytes": full.SizeBytes},
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailMessageRecord("inbox", "m-reuse", map[string]any{"attachments": att}),
	)
	if err := env.blobs.DeleteBlob(ctx, mailTestPlugin, full.BlobID); err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailMessageRecord("inbox", "m-reuse", map[string]any{
			"attachments": att,
			"mail_meta":   map[string]any{"subject": "Quarterly report", "is_starred": true},
		}),
	)
	reused, found, _ := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-reuse")
	if !found || !reused.IsStarred || len(reused.Attachments) != 1 || reused.Attachments[0].SHA256 != full.SHA256 {
		t.Fatalf("reused legacy envelope = %+v found=%v", reused, found)
	}
}

// Ingested folder IDs are stored byte-exact through the sink: " inbox"
// and "inbox" stay distinct archive folders, and a tombstone addressed
// to the plain folder never marks the spaced-folder row deleted.
func TestMailArchiveSpacedFolderIngestExact(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord(" inbox", "inbox"),
		mailMessageRecord(" inbox", "m-space", nil),
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m-plain", nil),
	)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-space")
	if err != nil || !found || got.FolderExtID != " inbox" {
		t.Fatalf("spaced ingest = %+v found=%v err=%v, want folder %q", got, found, err, " inbox")
	}
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-plain")
	if err != nil || !found || got.FolderExtID != "inbox" {
		t.Fatalf("plain ingest = %+v found=%v err=%v, want folder inbox", got, found, err)
	}

	// Tombstone addressed to the plain folder: spaced row is untouched.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.message", Tombstone: true,
		Key: map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "m-space"},
	})
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-space")
	if err != nil || !found || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("plain-folder tombstone touched spaced row: %+v found=%v err=%v", got, found, err)
	}

	// Tombstone addressed to the exact spaced folder marks it deleted.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.message", Tombstone: true,
		Key: map[string]any{"workspace_id": "w", "conv_id": " inbox", "ext_msg_id": "m-space"},
	})
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-space")
	if err != nil || !found || got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("spaced-folder tombstone = %+v found=%v err=%v, want deleted_on_server", got, found, err)
	}
}

// TestMailArchiveHTMLIngestionSanitizesAndPropagatesMeta covers Decision 3
// ingestion: raw body_html is sanitized into its own column and stripped
// from archived metadata, external images become blocked placeholders,
// mail_meta.is_unread propagates, and the last References entry supplies
// the parent when no in_reply_to (or reply_to_ext_msg_id) is present.
func TestMailArchiveHTMLIngestionSanitizesAndPropagatesMeta(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	htmlMeta := map[string]any{
		"subject":    "HTML report",
		"to":         []any{"reader@example.invalid"},
		"is_unread":  true,
		"references": []any{"root@example.invalid", "parent@example.invalid"},
		"body_html":  `<p>hi</p><script>alert(1)</script><img src="https://tracker.example.invalid/pixel.gif" alt="px" onerror="alert(2)"><img src="cid:inline@example.invalid" alt="inline">`,
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m-html", map[string]any{"mail_meta": htmlMeta}),
	)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-html")
	if err != nil || !found {
		t.Fatalf("archived found=%v err=%v", found, err)
	}
	if !got.IsUnread {
		t.Fatalf("is_unread not propagated: %+v", got)
	}
	if got.InReplyTo != "parent@example.invalid" {
		t.Fatalf("in_reply_to fallback = %q, want last reference parent@example.invalid", got.InReplyTo)
	}
	for _, want := range []string{
		"<p>hi</p>",
		`data-blocked-src="https://tracker.example.invalid/pixel.gif"`,
		`data-blocked-image-id="img-1"`,
		`src="cid:inline@example.invalid"`,
	} {
		if !strings.Contains(got.BodyHTMLSanitized, want) {
			t.Fatalf("body_html_sanitized %q missing %q", got.BodyHTMLSanitized, want)
		}
	}
	for _, unwanted := range []string{"<script", "alert(1)", "alert(2)", "onerror", ` src="https://tracker`} {
		if strings.Contains(got.BodyHTMLSanitized, unwanted) {
			t.Fatalf("body_html_sanitized %q still contains %q", got.BodyHTMLSanitized, unwanted)
		}
	}
	var blocked []BlockedImage
	if err := json.Unmarshal([]byte(got.BlockedImagesJSON), &blocked); err != nil {
		t.Fatalf("blocked_images_json %q: %v", got.BlockedImagesJSON, err)
	}
	if len(blocked) != 1 || blocked[0].ID != "img-1" || blocked[0].OriginalURL != "https://tracker.example.invalid/pixel.gif" || blocked[0].Alt != "px" {
		t.Fatalf("blocked = %+v", blocked)
	}
	// Raw HTML must not survive anywhere in archived metadata; references
	// and is_unread are retained for thread grouping.
	for _, unwanted := range []string{"body_html", "<script>", "alert(1)", "tracker.example.invalid/pixel.gif"} {
		if strings.Contains(got.MailMetaJSON, unwanted) {
			t.Fatalf("mail_meta_json %q still contains raw %q", got.MailMetaJSON, unwanted)
		}
	}
	for _, want := range []string{`"parent@example.invalid"`, `"root@example.invalid"`, `"is_unread":true`} {
		if !strings.Contains(got.MailMetaJSON, want) {
			t.Fatalf("mail_meta_json %q missing %q", got.MailMetaJSON, want)
		}
	}

	// An explicit in_reply_to wins over the References fallback.
	directMeta := map[string]any{
		"subject":     "Direct reply",
		"to":          []any{"reader@example.invalid"},
		"in_reply_to": "direct@example.invalid",
		"references":  []any{"root@example.invalid", "parent@example.invalid"},
		"body_html":   `<p>plain</p>`,
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailMessageRecord("inbox", "m-direct", map[string]any{"mail_meta": directMeta}),
	)
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-direct")
	if err != nil || !found {
		t.Fatalf("direct archived found=%v err=%v", found, err)
	}
	if got.InReplyTo != "direct@example.invalid" {
		t.Fatalf("in_reply_to = %q, want explicit direct@example.invalid", got.InReplyTo)
	}
	if got.BodyHTMLSanitized != "<p>plain</p>" || got.BlockedImagesJSON != "[]" {
		t.Fatalf("direct body sanitized=%q blocked=%q", got.BodyHTMLSanitized, got.BlockedImagesJSON)
	}

	// Tombstone retains the archived sanitized body and blocked list.
	upsertBatch(ctx, t, env.cache, mailTestPlugin, wsext.CacheUpsertRecord{
		Type: "chat.message", Tombstone: true,
		Key: map[string]any{"workspace_id": "w", "conv_id": "inbox", "ext_msg_id": "m-html"},
	})
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-html")
	if err != nil || !found {
		t.Fatalf("tombstoned found=%v err=%v", found, err)
	}
	if got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("server_state = %q, want deleted_on_server", got.ServerState)
	}
	if !strings.Contains(got.BodyHTMLSanitized, "data-blocked-src=") || !strings.Contains(got.BlockedImagesJSON, "pixel.gif") {
		t.Fatalf("tombstone wiped HTML pair: sanitized=%q blocked=%q", got.BodyHTMLSanitized, got.BlockedImagesJSON)
	}

	// A live replacement body replaces the pair: the blocked list clears.
	replacedMeta := map[string]any{
		"subject":    "HTML report",
		"to":         []any{"reader@example.invalid"},
		"is_unread":  false,
		"references": []any{"root@example.invalid", "parent@example.invalid"},
		"body_html":  `<p>replaced</p>`,
	}
	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailMessageRecord("inbox", "m-html", map[string]any{"mail_meta": replacedMeta}),
	)
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-html")
	if err != nil || !found {
		t.Fatalf("replaced found=%v err=%v", found, err)
	}
	if got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("server_state after replacement = %q, want live", got.ServerState)
	}
	if got.BodyHTMLSanitized != "<p>replaced</p>" {
		t.Fatalf("body after replacement = %q", got.BodyHTMLSanitized)
	}
	if got.BlockedImagesJSON != "[]" {
		t.Fatalf("blocked after replacement = %q, want [] cleared", got.BlockedImagesJSON)
	}
	if got.IsUnread {
		t.Fatalf("is_unread after replacement = true, want false")
	}
	if got.InReplyTo != "parent@example.invalid" {
		t.Fatalf("in_reply_to after replacement = %q, want references fallback", got.InReplyTo)
	}
}

// An unsolicited adapter record must never adopt a private draft's
// archived bytes merely by declaring the draft blob's SHA-256 in the
// same plugin/workspace scope — whether shaped as sha256 + a
// mailarchive: ext_ref, as the ext_ref alone, at a false declared
// size, or aimed at a blob retained only by a draft's undo stack.
// Every claim fails closed (ErrMailAttachmentUnavailable), archives
// no envelope, and leaves no message-owner reference behind.
func TestMailArchiveUntrustedRecordCannotAdoptDraftBlob(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()
	upsertBatch(ctx, t, env.cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))

	makeDraftBlob := func(label string, undoOnly bool) (wsmailarchive.Blob, wsmailarchive.Owner) {
		t.Helper()
		created, err := env.archive.CreateDraftWithSide(ctx, wsmailarchive.NewDraft{
			PluginID: mailTestPlugin, WorkspaceExtID: "w", Body: "private draft " + label,
		})
		if err != nil {
			t.Fatal(err)
		}
		owner := created.Draft.Owner()
		blob, err := env.archive.PutBlob(ctx, owner, bytes.NewReader([]byte("private-bytes-"+label)), "text/plain", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		ref := wsmailarchive.DraftAttachmentRef{SHA256: blob.SHA256, Filename: "secret.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes}
		updated, err := env.archive.EditDraft(ctx, mailTestPlugin, "w", created.Draft.DraftID, 1, wsmailarchive.DraftContentEdit{Attachments: &[]wsmailarchive.DraftAttachmentRef{ref}})
		if err != nil {
			t.Fatal(err)
		}
		if undoOnly {
			if _, err := env.archive.EditDraft(ctx, mailTestPlugin, "w", created.Draft.DraftID, updated.Draft.Revision, wsmailarchive.DraftContentEdit{Attachments: &[]wsmailarchive.DraftAttachmentRef{}}); err != nil {
				t.Fatal(err)
			}
		}
		return blob, owner
	}

	claim := func(msgID string, blob wsmailarchive.Blob, obj map[string]any) {
		t.Helper()
		_, err := env.cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{
			mailMessageRecord("inbox", msgID, map[string]any{"attachments": []any{obj}}),
		}})
		if !errors.Is(err, ErrMailAttachmentUnavailable) {
			t.Fatalf("claim %s err = %v, want ErrMailAttachmentUnavailable", msgID, err)
		}
		owned, err := env.archive.BlobOwnedBy(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: msgID}, blob.SHA256)
		if err != nil || owned {
			t.Fatalf("claim %s left a message-owner grant: owned=%v err=%v", msgID, owned, err)
		}
		if _, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", msgID); err != nil || found {
			t.Fatalf("claim %s archived an envelope: found=%v err=%v", msgID, found, err)
		}
	}

	blob, draftOwner := makeDraftBlob("current", false)
	if owned, err := env.archive.BlobOwnedBy(ctx, draftOwner, blob.SHA256); err != nil || !owned {
		t.Fatalf("sanity: draft must own its blob: owned=%v err=%v", owned, err)
	}
	base := func() map[string]any { return map[string]any{"filename": "secret.txt", "mime": "text/plain"} }

	// sha256 field + mailarchive: ext_ref, correct size.
	obj := base()
	obj["ext_ref"], obj["sha256"], obj["size_bytes"] = "mailarchive:"+blob.SHA256, blob.SHA256, blob.SizeBytes
	claim("m-claim-sha", blob, obj)

	// mailarchive: ext_ref alone (no sha256 field), correct size.
	obj = base()
	obj["ext_ref"], obj["size_bytes"] = "mailarchive:"+blob.SHA256, blob.SizeBytes
	claim("m-claim-extref", blob, obj)

	// sha256 + ext_ref with a false declared size.
	obj = base()
	obj["ext_ref"], obj["sha256"], obj["size_bytes"] = "mailarchive:"+blob.SHA256, blob.SHA256, blob.SizeBytes+1
	claim("m-claim-size", blob, obj)

	// A blob retained only by a draft's undo stack (no longer a current
	// attachment of any draft) cannot be claimed either.
	undoBlob, _ := makeDraftBlob("undo-only", true)
	obj = base()
	obj["ext_ref"], obj["sha256"], obj["size_bytes"] = "mailarchive:"+undoBlob.SHA256, undoBlob.SHA256, undoBlob.SizeBytes
	claim("m-claim-undo", undoBlob, obj)
}

// R1: a reply that carries its thread target only as
// mail_meta.reply_thread_id (legacy mail-only adapters cannot send the
// capability-gated top-level thread_root_id, and echoes may not repair
// it) must archive under that root instead of as a singleton, while an
// explicit top-level thread_root_id always wins over the metadata.
func TestMailArchiveThreadRootFallbackAndExplicitPrecedence(t *testing.T) {
	env := newMailArchiveTestEnv(t, true)
	ctx := context.Background()

	upsertBatch(ctx, t, env.cache, mailTestPlugin,
		mailConvRecord("inbox", "inbox"),
		mailMessageRecord("inbox", "m-meta-only", map[string]any{
			"mail_meta": map[string]any{"subject": "meta only", "to": []any{"reader@example.invalid"}, "reply_thread_id": "rt-fallback"},
		}),
		mailMessageRecord("inbox", "m-explicit", map[string]any{
			"thread_root_id": "explicit-root",
			"mail_meta":      map[string]any{"subject": "explicit", "to": []any{"reader@example.invalid"}, "reply_thread_id": "rt-meta"},
		}),
	)
	got, found, err := env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-meta-only")
	if err != nil || !found {
		t.Fatalf("meta-only message found=%v err=%v", found, err)
	}
	if got.ThreadRootID != "rt-fallback" {
		t.Fatalf("meta-only ThreadRootID=%q, want rt-fallback (mail_meta fallback)", got.ThreadRootID)
	}
	got, found, err = env.archive.GetMessage(ctx, mailTestPlugin, "w", "m-explicit")
	if err != nil || !found {
		t.Fatalf("explicit message found=%v err=%v", found, err)
	}
	if got.ThreadRootID != "explicit-root" {
		t.Fatalf("explicit ThreadRootID=%q, want explicit-root (top-level wins)", got.ThreadRootID)
	}
}
