package wschat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Late cancellation after the adapter replies success must not strand
// the sent draft: Send completes its host-side commit under a shielded
// context and SendMailDraft settles under context.WithoutCancel.
func TestMailDraftSendLateCancelStillSettles(t *testing.T) {
	svc, runtime, _, _, _ := mailDraftFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		cancel() // caller goes away after the adapter has committed remotely
		params := in.(SendParams)
		return reply(out, SendResult{ExtMsgID: "srv-cancel", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	created, err := svc.CreateMailDraft(context.Background(), CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "send then cancel",
		To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: created.DraftID, ExpectedRevision: 1,
	})
	if err != nil || result.ExtMsgID != "srv-cancel" {
		t.Fatalf("cancelled send = %+v err=%v, want settled srv-cancel", result, err)
	}
	if _, err := svc.GetMailDraft(context.Background(), mailTestPlugin, "w", created.DraftID); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("settled draft get = %v, want not found", err)
	}
	alias, found, err := svc.MailDraftAliasByID(context.Background(), created.DraftID)
	if err != nil || !found || alias.Status != wsmailarchive.DraftAliasSent || alias.ResultExtMsgID != "srv-cancel" {
		t.Fatalf("alias = %+v found=%v err=%v, want sent srv-cancel", alias, found, err)
	}
	// Undo can never reverse a completed send: the draft is gone.
	if _, err := svc.UndoMailDraft(context.Background(), mailTestPlugin, "w", created.DraftID, 1); err == nil {
		t.Fatal("undo after settled send must fail")
	}
}

// A content edit that lands (through the archive store directly, as an
// out-of-process writer would) while the adapter RPC is in flight must
// not be settled away: the settle CAS targets only the sent revision,
// returns the committed result with a typed conflict, and leaves the
// newer draft untouched. The conscious retry at the fresh revision
// sends the fresh content under its own revision-bound client ID.
func TestMailDraftSendMidSendEditIsNotSettledAway(t *testing.T) {
	svc, runtime, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()

	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "v1 body",
		To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.DraftID

	var sentParams []SendParams
	edited := false
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		sentParams = append(sentParams, params)
		if !edited {
			edited = true
			// Bypass the service mutex deliberately: simulate a writer
			// that does not participate in the per-draft lock landing a newer
			// revision while the RPC is in flight.
			if _, err := archive.EditDraft(context.Background(), mailTestPlugin, "w", id, 1,
				wsmailarchive.DraftContentEdit{Body: strPtrForTest("v2 body")}); err != nil {
				return err
			}
			return reply(out, SendResult{ExtMsgID: "srv-v1", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
		}
		return reply(out, SendResult{ExtMsgID: "srv-v2", TsMs: 1700000002000, ClientMsgID: params.ClientMsgID})
	}

	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: 1,
	})
	var conflict *MailDraftRevisionConflictError
	if !errors.As(err, &conflict) || !errors.Is(err, ErrMailDraftRevisionConflict) || conflict.CurrentRevision != 2 {
		t.Fatalf("mid-send edit send err = %v, want typed conflict at 2", err)
	}
	if result.ExtMsgID != "srv-v1" || !strings.HasSuffix(result.ClientMsgID, "_r1") {
		t.Fatalf("mid-send edit result = %+v, want committed srv-v1/_r1", result)
	}
	survived, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id)
	if err != nil || survived.Revision != 2 || survived.Body != "v2 body" {
		t.Fatalf("newer draft must survive untouched: %+v err=%v", survived, err)
	}

	// Conscious retry at the fresh revision sends the fresh content
	// (new revision-bound key; no silent dedup against srv-v1).
	retry, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: 2,
	})
	if err != nil || retry.ExtMsgID != "srv-v2" {
		t.Fatalf("fresh-revision retry = %+v err=%v, want srv-v2", retry, err)
	}
	if len(sentParams) != 2 || sentParams[0].TextMD != "v1 body" || sentParams[1].TextMD != "v2 body" {
		t.Fatalf("adapter bodies = %q / %q, want v1 then v2", sentParams[0].TextMD, sentParams[1].TextMD)
	}
	if sentParams[0].ClientMsgID == sentParams[1].ClientMsgID || !strings.HasSuffix(sentParams[1].ClientMsgID, "_r2") {
		t.Fatalf("client IDs must be revision-bound and distinct: %q %q", sentParams[0].ClientMsgID, sentParams[1].ClientMsgID)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("fresh content settled get = %v, want not found", err)
	}
}

func oversizedMailDraft(t *testing.T, svc *Service, archive *wsmailarchive.Store) (draftID string, revision int64, blob wsmailarchive.Blob) {
	t.Helper()
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Subject: "big",
		Body: "see attached", To: []string{"reader@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	size := wsext.DefaultBlobMaxSizeBytes + 1
	pattern := bytes.Repeat([]byte("0123456789abcdef-"), int(size/17)+1)[:size]
	blob, err = archive.PutBlob(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID},
		bytes.NewReader(pattern), "application/octet-stream", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", created.DraftID, 1, MailDraftEdit{
		Attachments: &[]MailDraftAttachmentRef{{SHA256: blob.SHA256, Filename: "big.bin", MIME: "application/octet-stream", SizeBytes: blob.SizeBytes}},
	})
	if err != nil {
		t.Fatalf("attach oversized: %v", err)
	}
	return created.DraftID, updated.Revision, blob
}

func mailoutStagingFiles(t *testing.T, svc *Service) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(svc.blobs.StagingDir(), "mailout_*.part"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// A canonical oversized (>25 MiB) regular attachment to a
// mail_archive_stream adapter travels as a private temporary file
// (streamed from the archive, verified by the fake adapter reading
// the path), never through the capped shared blob store and never as
// RPC bytes. Cleanup removes the temp file; permanent records carry
// the archive SHA-256 ref, not the path; the archived sent message
// keeps the draft blob's canonical ref.
func TestMailDraftSendOversizedStreamedAttachment(t *testing.T) {
	svc, runtime, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	id, revision, blob := oversizedMailDraft(t, svc, archive)

	var stagedPath string
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		if len(params.Attachments) != 1 {
			t.Fatalf("attachments = %d, want 1", len(params.Attachments))
		}
		a := params.Attachments[0]
		stagedPath = a.Path
		if a.BlobID != "" || a.SHA256 != blob.SHA256 || a.SizeBytes != blob.SizeBytes || a.Filename != "big.bin" {
			t.Errorf("streamed attachment identity = %+v, want sha ref without blob_id", a)
		}
		if filepath.Dir(a.Path) != svc.blobs.StagingDir() {
			t.Errorf("staged path %q not under blob staging dir %q", a.Path, svc.blobs.StagingDir())
		}
		f, err := os.Open(a.Path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != blob.SHA256 {
			t.Errorf("staged bytes sha = %s, want %s", got, blob.SHA256)
		}
		return reply(out, SendResult{ExtMsgID: "srv-big", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || result.ExtMsgID != "srv-big" {
		t.Fatalf("streamed send = %+v err=%v, want srv-big", result, err)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("staged temp file must be removed after send, stat err = %v", err)
	}
	if left := mailoutStagingFiles(t, svc); len(left) != 0 {
		t.Fatalf("staged temp files leaked: %v", left)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("streamed sent draft get = %v, want not found", err)
	}
	// The archived sent message preserves the canonical archive ref.
	msg, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-big")
	if err != nil || !found {
		t.Fatalf("archived sent message found=%v err=%v", found, err)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].SHA256 != blob.SHA256 ||
		msg.Attachments[0].SizeBytes != blob.SizeBytes || msg.Attachments[0].ExternalLink {
		t.Fatalf("archived attachments = %+v, want canonical sha ref", msg.Attachments)
	}
	// The shared-cache permanent record must not leak the temp path.
	var attachmentsJSON string
	err = cache.WithTx(ctx, func(txCtx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(txCtx,
			`SELECT attachments_json FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND ext_msg_id=?`,
			mailTestPlugin, "w", "sent", "srv-big").Scan(&attachmentsJSON)
	})
	if err != nil {
		t.Fatalf("read committed row: %v", err)
	}
	if strings.Contains(attachmentsJSON, "mailout_") || strings.Contains(attachmentsJSON, stagedPath) {
		t.Fatalf("permanent record leaked staging path: %s", attachmentsJSON)
	}
	if !strings.Contains(attachmentsJSON, blob.SHA256) {
		t.Fatalf("permanent record missing archive sha: %s", attachmentsJSON)
	}
	// Idempotent retry: side-row outcome, no second adapter send.
	again, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || again.ExtMsgID != "srv-big" {
		t.Fatalf("streamed retry = %+v err=%v, want srv-big", again, err)
	}
}

// The same oversized attachment to an adapter without
// mail_archive_stream fails closed before any adapter call with a
// retryable upgrade-required error; the draft stays untouched and a
// retry after the (simulated) upgrade succeeds over the stream path.
func TestMailDraftSendOversizedLegacyAdapterUpgradeRequired(t *testing.T) {
	svc, runtime, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	id, revision, _ := oversizedMailDraft(t, svc, archive)

	legacyCaps := []string{}
	for _, c := range CapabilityNames() {
		if c != wsext.CapabilityMailArchiveStream {
			legacyCaps = append(legacyCaps, c)
		}
	}
	runtime.snap.Capabilities = legacyCaps
	calls := 0
	runtime.handle = func(method string, in, out any) error {
		calls++
		params := in.(SendParams)
		return reply(out, SendResult{ExtMsgID: "srv-after-upgrade", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	_, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if !errors.Is(err, ErrMailDraftStreamUpgradeRequired) {
		t.Fatalf("legacy oversized send err = %v, want upgrade-required", err)
	}
	if calls != 0 {
		t.Fatalf("legacy oversized send reached adapter %d times, want 0", calls)
	}
	if intact, gerr := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); gerr != nil || intact.Revision != revision {
		t.Fatalf("draft must be untouched after upgrade-required: %+v err=%v", intact, gerr)
	}
	if left := mailoutStagingFiles(t, svc); len(left) != 0 {
		t.Fatalf("upgrade-required leaked staged files: %v", left)
	}

	runtime.snap.Capabilities = CapabilityNames()
	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || result.ExtMsgID != "srv-after-upgrade" {
		t.Fatalf("post-upgrade retry = %+v err=%v, want srv-after-upgrade", result, err)
	}
}

// Negotiated maxima still bind the streamed path: an adapter whose
// declared max_attachment_bytes is below the payload rejects it
// before any staging or adapter call.
func TestMailDraftSendOversizedStreamHonorsNegotiatedMax(t *testing.T) {
	svc, runtime, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	id, revision, _ := oversizedMailDraft(t, svc, archive)

	runtime.snap.Limits = wsext.AdapterLimits{MaxAttachmentBytes: wsext.DefaultBlobMaxSizeBytes}
	calls := 0
	runtime.handle = func(method string, in, out any) error {
		calls++
		return nil
	}
	_, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err == nil || !strings.Contains(err.Error(), "max_attachment_bytes") {
		t.Fatalf("over-max streamed send err = %v, want max_attachment_bytes rejection", err)
	}
	if calls != 0 {
		t.Fatalf("over-max streamed send reached adapter %d times, want 0", calls)
	}
	if left := mailoutStagingFiles(t, svc); len(left) != 0 {
		t.Fatalf("over-max send leaked staged files: %v", left)
	}
	if intact, gerr := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); gerr != nil || intact.Revision != revision {
		t.Fatalf("draft must be untouched after max rejection: %+v err=%v", intact, gerr)
	}
}

// A nil BlobStore fails closed with an explicit error instead of a
// nil-pointer panic in the attachment bridge.
func TestMailDraftSendNilBlobStoreFailsClosed(t *testing.T) {
	svc, runtime, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()

	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Body: "attach",
		To: []string{"r@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("x"), 100)
	blob, err := archive.PutBlob(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID},
		bytes.NewReader(payload), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", created.DraftID, 1, MailDraftEdit{
		Attachments: &[]MailDraftAttachmentRef{{SHA256: blob.SHA256, Filename: "a.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes}},
	})
	if err != nil {
		t.Fatal(err)
	}

	svc.blobs = nil
	runtime.handle = func(method string, in, out any) error {
		t.Errorf("adapter must not be called without a blob store")
		return nil
	}
	_, err = svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: created.DraftID, ExpectedRevision: updated.Revision,
	})
	if err == nil || !strings.Contains(err.Error(), "blob store unavailable") {
		t.Fatalf("nil-blob-store send err = %v, want fail-closed unavailable", err)
	}
	if intact, gerr := svc.GetMailDraft(ctx, mailTestPlugin, "w", created.DraftID); gerr != nil || intact.Revision != updated.Revision {
		t.Fatalf("draft must be untouched: %+v err=%v", intact, gerr)
	}
}

// commitDraftEcho lands an authoritative adapter echo for a streamed
// draft attachment directly in the shared cache, the way a sync/echo
// delivery would (no Send context, hence no draft authorization).
func commitDraftEcho(t *testing.T, cache *wsext.CacheStore, clientMsgID, extMsgID string, blob wsmailarchive.Blob, declaredSize int64) {
	t.Helper()
	echo := mailMessageRecord("sent", extMsgID, map[string]any{
		"client_msg_id": clientMsgID,
		"ts_ms":         int64(1700000001000),
		"attachments": []any{map[string]any{
			"ext_ref": "mailarchive:" + blob.SHA256, "sha256": blob.SHA256,
			"filename": "big.bin", "mime": "application/octet-stream", "size_bytes": declaredSize,
		}},
	})
	if _, err := cache.Upsert(context.Background(), mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{echo}}); err != nil && !errors.Is(err, ErrMailAttachmentUnavailable) {
		t.Errorf("echo upsert err = %v, want attachment-unavailable (row still commits)", err)
	}
}

// Lost RPC response with a committed echo: the echo's own hook ran
// without any draft authorization and correctly granted nothing; the
// Send echo path then binds this Send's authorization to the echo row
// and reconciles — the streamed draft blob transfers to exactly that
// message, the draft settles, and the adapter was called once.
func TestMailDraftSendLostResponseEchoReconcilesStreamedAttachment(t *testing.T) {
	svc, runtime, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	id, revision, blob := oversizedMailDraft(t, svc, archive)

	calls := 0
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		calls++
		params := in.(SendParams)
		commitDraftEcho(t, cache, params.ClientMsgID, "srv-echo", blob, blob.SizeBytes)
		return errors.New("response lost")
	}

	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || result.ExtMsgID != "srv-echo" {
		t.Fatalf("lost-response echo send = %+v err=%v, want srv-echo", result, err)
	}
	if calls != 1 {
		t.Fatalf("adapter sends = %d, want 1", calls)
	}
	msg, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-echo")
	if err != nil || !found || len(msg.Attachments) != 1 || msg.Attachments[0].SHA256 != blob.SHA256 || msg.Attachments[0].SizeBytes != blob.SizeBytes {
		t.Fatalf("archived echo = %+v found=%v err=%v, want streamed attachment", msg, found, err)
	}
	if owned, err := archive.BlobOwnedBy(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "srv-echo"}, blob.SHA256); err != nil || !owned {
		t.Fatalf("echo message must own the transferred blob: owned=%v err=%v", owned, err)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("settled draft get = %v, want not found", err)
	}
}

// An echo declaring a false size for the streamed draft blob fails
// the authorized reconcile BEFORE any grant: no message-owner
// reference is inserted, no envelope is archived, and the draft is
// left untouched at its revision for a conscious retry.
func TestMailDraftSendEchoFalseSizeGrantsNothing(t *testing.T) {
	svc, runtime, cache, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	id, revision, blob := oversizedMailDraft(t, svc, archive)

	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		commitDraftEcho(t, cache, params.ClientMsgID, "srv-echo-false", blob, blob.SizeBytes+1)
		return reply(out, SendResult{ExtMsgID: "srv-echo-false", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	_, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if !errors.Is(err, ErrMailAttachmentUnavailable) || !strings.Contains(err.Error(), "size_bytes") {
		t.Fatalf("false-size echo send err = %v, want size_bytes mismatch", err)
	}
	if owned, err := archive.BlobOwnedBy(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", ExtMsgID: "srv-echo-false"}, blob.SHA256); err != nil || owned {
		t.Fatalf("false-size echo must grant nothing: owned=%v err=%v", owned, err)
	}
	if _, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-echo-false"); err != nil || found {
		t.Fatalf("false-size echo archived: found=%v err=%v", found, err)
	}
	if intact, gerr := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); gerr != nil || intact.Revision != revision {
		t.Fatalf("draft must be untouched after false-size echo: %+v err=%v", intact, gerr)
	}
}

// Scoped retry against an existing committed row: the first attempt
// dies at the archive hook (sink archive unavailable), leaving the
// durable receipt and the unsettled draft. After reopening with a
// live archive, the same-revision SendMailDraft dedups the committed
// row (no second adapter send) and its fresh per-Send authorization
// reconciles the streamed attachment onto that exact message.
func TestMailDraftSendStreamedRetryAfterArchiveOutage(t *testing.T) {
	cacheDir, archiveDir := t.TempDir(), t.TempDir()
	ctx := context.Background()

	svc, runtime, cache, blobs, archive := openMailSendPhase(t, cacheDir, archiveDir, false)
	// The sink archive is down for this phase, so even the folder
	// declaration's hook fails closed — but its shared row still
	// commits, which is all ComposeTarget needs.
	if _, err := cache.Upsert(ctx, mailTestPlugin, wsext.CacheUpsertParams{Records: []wsext.CacheUpsertRecord{mailConvRecord("sent", "sent")}}); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("folder seed err = %v, want archive unavailable", err)
	}
	id, revision, blob := oversizedMailDraft(t, svc, archive)
	runtime.handle = func(_ string, in, out any) error {
		params := in.(SendParams)
		return reply(out, SendResult{ExtMsgID: "srv-retry", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}
	if _, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	}); !errors.Is(err, ErrMailArchiveUnavailable) {
		t.Fatalf("outage send err = %v, want archive unavailable", err)
	}
	if got := mailSendCalls(runtime); got != 1 {
		t.Fatalf("adapter sends during outage = %d, want 1", got)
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
	result, err := svc2.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || result.ExtMsgID != "srv-retry" {
		t.Fatalf("retry send = %+v err=%v, want srv-retry", result, err)
	}
	if got := mailSendCalls(runtime2); got != 0 {
		t.Fatalf("adapter re-sends on retry = %d, want 0", got)
	}
	msg, found, err := archive2.GetMessage(ctx, mailTestPlugin, "w", "srv-retry")
	if err != nil || !found || len(msg.Attachments) != 1 || msg.Attachments[0].SHA256 != blob.SHA256 || msg.Attachments[0].SizeBytes != blob.SizeBytes {
		t.Fatalf("archived retry = %+v found=%v err=%v, want streamed attachment", msg, found, err)
	}
	if _, err := svc2.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("settled retry draft get = %v, want not found", err)
	}
}

// A BlobStore configured with a lower custom cap (1 MiB here) rejects
// a 2 MiB attachment at Prepare even though it is below the 25 MiB
// default: a stream-capable adapter receives it through the streamed
// fallback instead, with the same private staging lifecycle and
// archive transfer as oversized sends.
func TestMailDraftSendLowerBlobCapFallsBackToStream(t *testing.T) {
	svc, runtime, archive := lowerCapMailDraftFixture(t, true)
	ctx := context.Background()
	id, revision, blob := lowerCapMailDraft(t, svc, archive)

	var stagedPath string
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		if len(params.Attachments) != 1 {
			t.Errorf("attachments = %d, want 1", len(params.Attachments))
			return nil
		}
		a := params.Attachments[0]
		stagedPath = a.Path
		if a.BlobID != "" || a.SHA256 != blob.SHA256 || a.SizeBytes != blob.SizeBytes {
			t.Errorf("fallback attachment = %+v, want streamed sha ref without blob_id", a)
		}
		f, err := os.Open(a.Path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != blob.SHA256 {
			t.Errorf("fallback staged sha = %s, want %s", got, blob.SHA256)
		}
		return reply(out, SendResult{ExtMsgID: "srv-lowcap", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}

	result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err != nil || result.ExtMsgID != "srv-lowcap" {
		t.Fatalf("lower-cap fallback send = %+v err=%v, want srv-lowcap", result, err)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("fallback temp file must be removed after send, stat err = %v", err)
	}
	msg, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", "srv-lowcap")
	if err != nil || !found || len(msg.Attachments) != 1 || msg.Attachments[0].SHA256 != blob.SHA256 {
		t.Fatalf("archived fallback = %+v found=%v err=%v, want streamed attachment", msg, found, err)
	}
	if _, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("fallback settled draft get = %v, want not found", err)
	}
}

// The same lower-cap attachment to an adapter without
// mail_archive_stream keeps the explicit too-large rejection before
// any adapter call; the draft stays untouched.
func TestMailDraftSendLowerBlobCapLegacyAdapterFailsClosed(t *testing.T) {
	svc, runtime, archive := lowerCapMailDraftFixture(t, false)
	ctx := context.Background()
	id, revision, _ := lowerCapMailDraft(t, svc, archive)

	calls := 0
	runtime.handle = func(method string, in, out any) error {
		calls++
		return nil
	}
	_, err := svc.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: id, ExpectedRevision: revision,
	})
	if err == nil || !strings.Contains(err.Error(), "ATTACHMENT_TOO_LARGE") {
		t.Fatalf("lower-cap legacy send err = %v, want ATTACHMENT_TOO_LARGE", err)
	}
	if calls != 0 {
		t.Fatalf("lower-cap legacy send reached adapter %d times, want 0", calls)
	}
	if left := mailoutStagingFiles(t, svc); len(left) != 0 {
		t.Fatalf("lower-cap legacy send leaked staged files: %v", left)
	}
	if intact, gerr := svc.GetMailDraft(ctx, mailTestPlugin, "w", id); gerr != nil || intact.Revision != revision {
		t.Fatalf("draft must be untouched after lower-cap rejection: %+v err=%v", intact, gerr)
	}
}

func lowerCapMailDraftFixture(t *testing.T, stream bool) (*Service, *serviceRuntime, *wsmailarchive.Store) {
	t.Helper()
	ctx := context.Background()
	cacheDir := t.TempDir()
	cache, err := wsext.OpenCache(cacheDir, wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	archive, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	blobs, err := wsext.NewBlobStore(cacheDir, wsext.BlobStoreOptions{Cache: cache, MaxSizeBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	if err := RegisterWithMailArchive(ctx, cache, nil, nil, nil, archive, blobs); err != nil {
		t.Fatal(err)
	}
	caps := CapabilityNames()
	if !stream {
		legacy := caps[:0]
		for _, c := range caps {
			if c != wsext.CapabilityMailArchiveStream {
				legacy = append(legacy, c)
			}
		}
		caps = legacy
	}
	runtime := &serviceRuntime{snap: wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: caps}}
	svc := NewService(cache, runtime, blobs, Options{
		Now:         func() time.Time { return time.UnixMilli(1700000000000) },
		MailArchive: archive,
	})
	upsertBatch(ctx, t, cache, mailTestPlugin, mailConvRecord("sent", "sent"))
	return svc, runtime, archive
}

func lowerCapMailDraft(t *testing.T, svc *Service, archive *wsmailarchive.Store) (string, int64, wsmailarchive.Blob) {
	t.Helper()
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Subject: "two mib",
		Body: "see attached", To: []string{"reader@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	size := int64(2 << 20) // above the fixture's 1 MiB BlobStore cap, below the 25 MiB default
	pattern := bytes.Repeat([]byte("0123456789abcdef-"), int(size/17)+1)[:size]
	blob, err := archive.PutBlob(ctx, wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID},
		bytes.NewReader(pattern), "application/octet-stream", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.UpdateMailDraft(ctx, mailTestPlugin, "w", created.DraftID, 1, MailDraftEdit{
		Attachments: &[]MailDraftAttachmentRef{{SHA256: blob.SHA256, Filename: "two-mib.bin", MIME: "application/octet-stream", SizeBytes: blob.SizeBytes}},
	})
	if err != nil {
		t.Fatalf("attach lower-cap payload: %v", err)
	}
	return created.DraftID, updated.Revision, blob
}

// R1: a thread-only draft reply (ReplyThreadID set, no InReplyTo) must
// reach the adapter with the canonical top-level ThreadRootID when the
// adapter negotiated threads, and must archive under that root
// immediately even when the adapter returns a plain send result without
// repairing/echoing the root. Without the threads capability the
// top-level field stays empty (validateSend gates it on threads, so a
// legacy mail-only adapter must not fail the send), MailMeta still
// carries the target, and the archive fallback groups the sent record.
func TestMailDraftSendThreadRootCapsGateAndArchiveFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		threads bool
		wantTop string
	}{
		{"with threads", true, "rt-thread-1"},
		{"without threads", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, runtime, _, archive, _ := mailDraftFixture(t)
			ctx := context.Background()
			if !tc.threads {
				caps := []string{}
				for _, c := range CapabilityNames() {
					if c != "threads" {
						caps = append(caps, c)
					}
				}
				runtime.snap.Capabilities = caps
			}
			var sent []SendParams
			runtime.handle = func(method string, in, out any) error {
				if method != MethodMsgSend {
					return nil
				}
				params := in.(SendParams)
				sent = append(sent, params)
				return reply(out, SendResult{ExtMsgID: "srv-thread-1", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
			}
			created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
				PluginID: mailTestPlugin, WorkspaceID: "w", Body: "thread reply",
				To: []string{"r@example.invalid"}, ReplyThreadID: "rt-thread-1",
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := svc.SendMailDraft(ctx, SendMailDraftInput{
				PluginID: mailTestPlugin, WorkspaceID: "w", DraftID: created.DraftID, ExpectedRevision: 1,
			})
			if err != nil {
				t.Fatalf("send (%s): %v", tc.name, err)
			}
			if len(sent) != 1 {
				t.Fatalf("adapter sends = %d, want 1", len(sent))
			}
			if sent[0].ThreadRootID != tc.wantTop {
				t.Fatalf("outbound ThreadRootID=%q, want %q", sent[0].ThreadRootID, tc.wantTop)
			}
			if sent[0].MailMeta == nil || sent[0].MailMeta.ReplyThreadID != "rt-thread-1" {
				t.Fatalf("outbound MailMeta.ReplyThreadID = %+v, want rt-thread-1", sent[0].MailMeta)
			}
			got, found, err := archive.GetMessage(ctx, mailTestPlugin, "w", result.ExtMsgID)
			if err != nil || !found {
				t.Fatalf("archived sent message found=%v err=%v", found, err)
			}
			if got.ThreadRootID != "rt-thread-1" {
				t.Fatalf("archived ThreadRootID=%q, want rt-thread-1 (immediate grouping)", got.ThreadRootID)
			}
			page, err := svc.MailThreads(ctx, MailThreadQuery{PluginID: mailTestPlugin, WorkspaceExtID: "w", FolderExtID: got.FolderExtID})
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Threads) != 1 || page.Threads[0].ThreadID != "rt-thread-1" || page.Threads[0].MessageCount != 1 {
				t.Fatalf("immediate threads = %+v, want one rt-thread-1 thread with the sent reply", page.Threads)
			}
		})
	}
}

// R1 legacy path: a mail proposal created with only a top-level
// thread_root_id maps that target into the linked draft, and legacy
// human approval (ApproveProposal -> SendMailDraft) must preserve it
// both outbound and in the immediately archived record.
func TestMailProposalLegacyApprovalPreservesThreadRoot(t *testing.T) {
	svc, runtime, _ := mailProposalFixture(t)
	ctx := context.Background()
	// The reply thread must resolve in the archive (fail-closed source
	// check): seed root rt-1 in the opted-in inbox (and sent).
	seedMailDraftSource(t, svc.mailArchive, "inbox")

	payload, err := json.Marshal(SendParams{
		TextMD:       "legacy thread reply",
		ThreadRootID: "rt-1",
		MailMeta:     &MailMeta{Subject: "Legacy", To: []string{"reader@example.invalid"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := createMailAlias(t, svc, mailAliasInput(payload))

	var sent []SendParams
	runtime.handle = func(method string, in, out any) error {
		if method != MethodMsgSend {
			return nil
		}
		params := in.(SendParams)
		sent = append(sent, params)
		return reply(out, SendResult{ExtMsgID: "srv-legacy", TsMs: 1700000001000, ClientMsgID: params.ClientMsgID})
	}
	approved, err := svc.ApproveProposal(ctx, p.ProposalID)
	if err != nil || approved.Status != "sent" || approved.ResultExtMsgID != "srv-legacy" {
		t.Fatalf("legacy approve = %+v err=%v", approved, err)
	}
	if len(sent) != 1 || sent[0].ThreadRootID != "rt-1" || sent[0].MailMeta == nil || sent[0].MailMeta.ReplyThreadID != "rt-1" {
		t.Fatalf("legacy outbound = %+v, want ThreadRootID and MailMeta.ReplyThreadID rt-1", sent)
	}
	got, found, err := svc.mailArchive.GetMessage(ctx, mailTestPlugin, "w", "srv-legacy")
	if err != nil || !found {
		t.Fatalf("legacy archived message found=%v err=%v", found, err)
	}
	if got.ThreadRootID != "rt-1" {
		t.Fatalf("legacy archived ThreadRootID=%q, want rt-1", got.ThreadRootID)
	}
}
