package wschat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
			// that does not participate in mailDraftMu landing a newer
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
