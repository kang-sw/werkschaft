package wschat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Human-only draft send. SendMailDraft is the single delegation point
// from a local draft to the adapter msg/send RPC: dashboard HTTP (and a
// future owner-approval path) call it; MCP never may. This file is the
// enforcement surface for that boundary — there is deliberately no AI
// variant.
//
// Serialization: the caller holds this draft's per-draft slot
// (acquireMailDraftLock, keyed by the exact draft ID) for the whole
// operation — same-draft mutations take the same slot, so no edit
// lands mid-send — but unrelated drafts proceed concurrently, and
// no database lock is held across the RPC: the draft-row read,
// attachment staging, Send and the settle are separate short
// store/cache transactions, and Send's own locks are released
// between its phases. Idempotency: ClientMsgID is derived
// deterministically from the draft ID AND the revision that was
// previewed/sent, so a retry after any failure — including a crash
// between the adapter send and the settle — at the same revision
// replays Send's committed-row dedup instead of sending twice. A retry
// at a newer revision is a new send of the newer content; it must never
// silently dedup against the older revision's send and then settle
// (delete) content that was never sent. External-link attachments have
// no msg/send channel: send fails closed (draft untouched) rather
// than silently dropping them.
//
// Settlement is revision-bound: the settle CAS always targets the exact
// revision that was sent, never a fresher revision read back after a
// conflict. If a writer outside the per-draft slot landed newer content
// mid-send, the settle conflicts, the committed result is returned
// with the typed conflict, and the newer draft stays untouched for a
// conscious retry. The settle runs under context.WithoutCancel: once
// the adapter has confirmed the send, a late caller cancellation must
// not strand the sent draft.
//
// Attachment routing: regular payloads within the legacy blob cap go
// through the capped shared BlobStore (the historical Chat path). A
// regular attachment the capped path cannot carry — above
// DefaultBlobMaxSizeBytes, or above a lower custom BlobStore cap — to
// an adapter negotiating mail_archive_stream is streamed from the
// archive into a private temporary file under the blob staging dir —
// the same path lifecycle as the inbound 1A staging (host-created 0600
// file, random name, adapter reads it during the RPC, host removes it
// when Send returns) — and referenced by its archive SHA-256, never by
// path, in permanent records. The same oversized attachment to an
// adapter without that capability fails before any adapter call with
// ErrMailDraftStreamUpgradeRequired (retryable by upgrading the
// adapter; the draft is untouched).
//
// Streamed-attachment authorization: the archive sink may transfer a
// draft-owned blob to the sent-message owner only under a private,
// per-Send mailDraftStreamAuth carried in the Send context. The holder
// is created here, starts disarmed, and is stripped from every context
// handed to the adapter runtime; Send arms it (binds it to the exact
// committed target message ID) only after the adapter replies, for the
// host upsert/reconcile that follows. Unsolicited adapter records —
// sync deliveries and echoes that arrive without this holder — can
// never adopt a draft's bytes by declaring its SHA-256, however the
// record is shaped.

const mailDraftClientMsgPrefix = "maildraft_"

// mailDraftStreamAuth is the private per-Send capability that authorizes
// the mail archive sink to transfer exactly the streamed attachments
// this Send staged from one precise draft to the one committed message
// this Send produced. It travels only in host-side contexts created by
// SendMailDraft/Send: it is stripped from contexts handed to the
// adapter runtime (see stripMailDraftStreamAuth) and stays disarmed
// until Send binds it to the returned/committed target message ID after
// the RPC. The sink grants nothing for a record that does not match
// plugin, workspace, conversation, client_msg_id, target ID, SHA-256
// and declared size exactly — an adapter echo or sync record carrying
// a draft's hash gains nothing from it.
type mailDraftStreamAuth struct {
	pluginID          string
	workspaceID       string
	conversationExtID string
	draftID           string
	clientMsgID       string
	entries           map[string]int64 // streamed SHA-256 -> authoritative size

	mu             sync.Mutex
	armed          bool
	targetExtMsgID string
}

type mailDraftStreamAuthContextKey struct{}

func withMailDraftStreamAuth(ctx context.Context, auth *mailDraftStreamAuth) context.Context {
	return context.WithValue(ctx, mailDraftStreamAuthContextKey{}, auth)
}

func mailDraftStreamAuthFrom(ctx context.Context) *mailDraftStreamAuth {
	if ctx == nil {
		return nil
	}
	auth, _ := ctx.Value(mailDraftStreamAuthContextKey{}).(*mailDraftStreamAuth)
	return auth
}

// mailDraftStreamAuthStripContext hides the auth holder from a context
// handed to the adapter runtime while preserving cancellation and all
// other values: the capability is never held over runtime calls.
type mailDraftStreamAuthStripContext struct{ context.Context }

func (c mailDraftStreamAuthStripContext) Value(key any) any {
	if _, ok := key.(mailDraftStreamAuthContextKey); ok {
		return nil
	}
	return c.Context.Value(key)
}

func stripMailDraftStreamAuth(ctx context.Context) context.Context {
	if mailDraftStreamAuthFrom(ctx) == nil {
		return ctx
	}
	return mailDraftStreamAuthStripContext{Context: ctx}
}

func (a *mailDraftStreamAuth) addStreamed(sha string, size int64) {
	if a.entries == nil {
		a.entries = map[string]int64{}
	}
	a.entries[sha] = size
}

// bind arms the holder for exactly one committed target message ID.
// Send calls it only after the adapter reply (or a committed echo /
// existing committed row) has identified the target.
func (a *mailDraftStreamAuth) bind(targetExtMsgID string) {
	if a == nil || targetExtMsgID == "" {
		return
	}
	a.mu.Lock()
	a.armed = true
	a.targetExtMsgID = targetExtMsgID
	a.mu.Unlock()
}

// usableFor reports whether this holder describes this exact Send call
// (same plugin, scope, conversation and revision-bound client identity).
func (a *mailDraftStreamAuth) usableFor(plugin string, p SendParams) bool {
	return a != nil && a.pluginID == plugin && a.workspaceID == p.WorkspaceID &&
		a.conversationExtID == p.ConversationExtID && a.clientMsgID != "" &&
		a.clientMsgID == p.ClientMsgID
}

// authorize reports whether ctx's holder grants the streamed transfer
// for one attachment of one record. expectedSize is the host-staged
// authoritative size. sizeMismatch means the holder otherwise matches
// this exact Send but the record declared a false size: the sink must
// fail BEFORE any grant. A zero declared size (omitted) is tolerated
// like the legacy owned-blob path — the authoritative size comes from
// the holder/store, never from the record.
func (a *mailDraftStreamAuth) authorize(pluginID string, owner wsmailarchive.Owner, conversationExtID, clientMsgID, sha string, declaredSize int64) (expectedSize int64, granted bool, sizeMismatch bool) {
	if a == nil {
		return 0, false, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.armed || a.targetExtMsgID == "" || owner.ExtMsgID != a.targetExtMsgID ||
		pluginID != a.pluginID || owner.PluginID != a.pluginID ||
		owner.WorkspaceExtID != a.workspaceID ||
		conversationExtID != a.conversationExtID || clientMsgID != a.clientMsgID {
		return 0, false, false
	}
	want, ok := a.entries[sha]
	if !ok {
		return 0, false, false
	}
	if declaredSize != 0 && declaredSize != want {
		return want, false, true
	}
	return want, true, false
}

// isAttachmentTooLarge reports a capped-BlobStore too-large rejection
// (an upfront size_hint refusal from Prepare, or the equivalent commit
// guard), as opposed to any other staging failure.
func isAttachmentTooLarge(err error) bool {
	ext, ok := wsext.ParseExtError(err)
	return ok && ext.Code == wsext.ErrCodeAttachmentTooLarge
}

// ErrMailDraftStreamUpgradeRequired reports an oversized regular draft
// attachment whose adapter cannot receive it: the legacy blob path is
// capped at DefaultBlobMaxSizeBytes and the adapter did not negotiate
// mail_archive_stream. The failure is retryable — upgrade the adapter
// (or remove/shrink the attachment) and resend; no adapter call was
// made and the draft is untouched at its revision.
var ErrMailDraftStreamUpgradeRequired = errors.New("wschat: mail_archive_stream adapter upgrade required for oversized draft attachment")

// SendMailDraftInput identifies the draft and the revision the dashboard
// previewed; a mismatch is a typed conflict before anything is sent.
type SendMailDraftInput struct {
	PluginID         string
	WorkspaceID      string
	DraftID          string
	ExpectedRevision int64
}

// SendMailDraftResult is the committed send outcome.
type SendMailDraftResult struct {
	DraftID     string `json:"draft_id"`
	ClientMsgID string `json:"client_msg_id"`
	ExtMsgID    string `json:"ext_msg_id"`
	TSMS        int64  `json:"ts_ms,omitempty"`
	Seq         int64  `json:"seq,omitempty"`
}

// mailDraftClientMsgID binds the adapter idempotency key to the exact
// draft revision being sent. Same revision => same key => Send dedups
// a retry against the committed row. Newer revision => new key => the
// newer content is actually sent instead of being silently dropped
// behind the older revision's dedup hit.
func mailDraftClientMsgID(draftID string, revision int64) string {
	return fmt.Sprintf("%s%s_r%d", mailDraftClientMsgPrefix, draftID, revision)
}

// stageMailDraftAttachment bridges one archive-owned blob into the
// wsext blob store through its streaming stage/commit path, returning
// the canonical outbound reference. The archive reader is copied to the
// blob store's private staging file — no caller paths are accepted or
// returned, and bytes are never held whole in memory.
func (s *Service) stageMailDraftAttachment(ctx context.Context, pluginID string, owner wsmailarchive.Owner, ref MailDraftAttachmentRef, adapterMaxBytes int64) (OutboundAttachment, error) {
	if s.blobs == nil {
		return OutboundAttachment{}, invalid("blob store unavailable")
	}
	blob, reader, err := s.optsMailArchiveStore().OpenBlob(ctx, owner, ref.SHA256)
	if err != nil {
		return OutboundAttachment{}, err
	}
	defer reader.Close()
	filename := ref.Filename
	if filename == "" {
		filename = "attachment-" + ref.SHA256[:12]
	}
	mime := ref.MIME
	if mime == "" {
		mime = blob.MIME
	}
	prepared, err := s.blobs.Prepare(pluginID, wsext.BlobPrepareParams{
		ExtRef: "maildraft:" + ref.SHA256, Mime: mime, SizeHint: blob.SizeBytes,
		Filename: filename, Purpose: wsext.BlobPurposeFull,
	}, adapterMaxBytes)
	if err != nil {
		return OutboundAttachment{}, err
	}
	abort := func() { _ = s.blobs.Abort(pluginID, wsext.BlobAbortParams{BlobToken: prepared.BlobToken}) }
	file, err := os.OpenFile(prepared.Path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		abort()
		return OutboundAttachment{}, err
	}
	written, copyErr := io.Copy(file, io.LimitReader(reader, blob.SizeBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		abort()
		return OutboundAttachment{}, copyErr
	}
	if closeErr != nil {
		abort()
		return OutboundAttachment{}, closeErr
	}
	if written != blob.SizeBytes {
		abort()
		return OutboundAttachment{}, fmt.Errorf("mail draft attachment %s changed size while staging", ref.SHA256[:12])
	}
	committed, err := s.blobs.Commit(ctx, pluginID, wsext.BlobCommitParams{
		BlobToken: prepared.BlobToken, SHA256: blob.SHA256, SizeBytes: blob.SizeBytes,
	})
	if err != nil {
		return OutboundAttachment{}, err
	}
	return OutboundAttachment{BlobID: committed.BlobID}, nil
}

// stageMailDraftAttachmentStreamed stages one oversized archive-owned
// blob for a mail_archive_stream adapter as a private temporary file
// under the blob staging directory, streaming the archive reader into
// it (bytes are never held whole in memory and never travel in RPC
// frames). The returned attachment carries the staging Path for the
// duration of the msg/send RPC plus the canonical archive SHA-256;
// the caller must os.Remove the Path when Send returns (success or
// failure). The file name is random — it contains no filename, draft
// ID or hash segment — and the Path never enters permanent records
// (see sendData). Size and SHA-256 are verified against the archive
// blob metadata while streaming; any mismatch removes the temp file
// and fails closed with the draft untouched.
func (s *Service) stageMailDraftAttachmentStreamed(ctx context.Context, owner wsmailarchive.Owner, ref MailDraftAttachmentRef) (OutboundAttachment, error) {
	if s.blobs == nil {
		return OutboundAttachment{}, invalid("blob store unavailable")
	}
	blob, reader, err := s.optsMailArchiveStore().OpenBlob(ctx, owner, ref.SHA256)
	if err != nil {
		return OutboundAttachment{}, err
	}
	defer reader.Close()
	filename := ref.Filename
	if filename == "" {
		filename = "attachment-" + ref.SHA256[:12]
	}
	mime := ref.MIME
	if mime == "" {
		mime = blob.MIME
	}
	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return OutboundAttachment{}, err
	}
	stagePath := filepath.Join(s.blobs.StagingDir(), "mailout_"+hex.EncodeToString(tokenBytes[:])+".part")
	file, err := os.OpenFile(stagePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return OutboundAttachment{}, err
	}
	cleanup := func() { _ = os.Remove(stagePath) }
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(reader, blob.SizeBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		cleanup()
		return OutboundAttachment{}, copyErr
	}
	if closeErr != nil {
		cleanup()
		return OutboundAttachment{}, closeErr
	}
	if written != blob.SizeBytes || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), blob.SHA256) {
		cleanup()
		return OutboundAttachment{}, fmt.Errorf("mail draft attachment %s changed while staging", ref.SHA256[:12])
	}
	return OutboundAttachment{
		Path: stagePath, Filename: filename, MIME: mime, SizeBytes: blob.SizeBytes,
		SHA256: blob.SHA256, streamStaged: true,
	}, nil
}

func (s *Service) optsMailArchiveStore() *wsmailarchive.Store {
	if s.mailArchive != nil {
		return s.mailArchive
	}
	return s.opts.MailArchive
}

// sweepStaleMailoutStaging removes mailout_*.part temp files left by a
// crashed earlier attempt (the BlobStore sweeper only tracks its own
// prepare/commit slots). Callers invoke it through
// Service.mailoutSweepOnce, so it runs exactly once per Service
// lifetime — before the first draft staging in this process — and
// never rescans on later sends: a rescan could delete a concurrent
// send's live staged file, and this call's own staged files are
// removed by its deferred cleanup on every return path. This
// mirrors the 1A staging startup sweep for the outbound temp path.
func (s *Service) sweepStaleMailoutStaging() {
	if s.blobs == nil {
		return
	}
	matches, err := filepath.Glob(filepath.Join(s.blobs.StagingDir(), "mailout_*.part"))
	if err != nil {
		return
	}
	for _, p := range matches {
		_ = os.Remove(p)
	}
}

// SendMailDraft sends one draft through ComposeTarget + Send and settles
// it (CAS delete + alias sent) on success. On adapter failure the draft
// is returned untouched at its revision for a later retry.
func (s *Service) SendMailDraft(ctx context.Context, in SendMailDraftInput) (SendMailDraftResult, error) {
	if err := validateMailDraftScope(in.PluginID, in.WorkspaceID, in.DraftID); err != nil {
		return SendMailDraftResult{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return SendMailDraftResult{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, in.DraftID)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	defer release()

	got, found, err := store.GetDraftWithSide(ctx, in.PluginID, in.WorkspaceID, in.DraftID)
	if err != nil {
		return SendMailDraftResult{}, mapMailDraftErr(err)
	}
	if !found {
		// A settled (already sent) draft resolves idempotently through
		// its side row: a dashboard retry after a lost response learns
		// the original outcome instead of a bare not-found.
		if side, ok, lerr := store.LookupDraftSide(ctx, in.DraftID); lerr == nil && ok &&
			side.EffectiveAliasState(false) == wsmailarchive.DraftAliasSent &&
			side.PluginID == in.PluginID && side.WorkspaceExtID == in.WorkspaceID {
			return SendMailDraftResult{
				DraftID: in.DraftID, ClientMsgID: side.ClientMsgID, ExtMsgID: side.ResultExtMsgID,
			}, nil
		}
		return SendMailDraftResult{}, fmt.Errorf("%w", ErrMailDraftNotFound)
	}
	if got.Draft.Revision != in.ExpectedRevision {
		return SendMailDraftResult{}, &MailDraftRevisionConflictError{
			DraftID: in.DraftID, CurrentRevision: got.Draft.Revision, ExpectedRevision: in.ExpectedRevision,
		}
	}
	if got.Side.AliasState == wsmailarchive.DraftAliasSent {
		return SendMailDraftResult{
			DraftID: in.DraftID, ClientMsgID: got.Side.ClientMsgID, ExtMsgID: got.Side.ResultExtMsgID,
		}, nil
	}

	atts, err := parseMailDraftAttachments(got.Draft)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	for _, ref := range atts {
		if ref.ExternalLink {
			return SendMailDraftResult{}, invalid("draft has external-link attachments that cannot be sent yet; remove them first")
		}
	}
	to, err := parseMailDraftRecipients(got.Draft.ToJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	cc, err := parseMailDraftRecipients(got.Draft.CcJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	bcc, err := parseMailDraftRecipients(got.Draft.BccJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}

	target, err := s.ComposeTarget(ctx, in.PluginID, ConversationTarget{
		WorkspaceID: in.WorkspaceID, ConversationExtID: got.Side.SourceConversationExtID,
	})
	if err != nil {
		return SendMailDraftResult{}, err
	}
	caps, limits, err := s.capabilities(ctx, in.PluginID)
	if err != nil {
		return SendMailDraftResult{}, err
	}

	params := SendParams{
		ConversationTarget: target,
		ClientMsgID:        mailDraftClientMsgID(in.DraftID, got.Draft.Revision),
		TextMD:             got.Draft.Body,
		MailMeta: &MailMeta{
			Subject: got.Draft.Subject, To: to, CC: cc, BCC: bcc,
			InReplyTo: got.Draft.InReplyTo, ReplyThreadID: got.Draft.ReplyThreadID,
		},
	}
	// Populate the canonical top-level thread field too, but only when the
	// adapter negotiated threads: validateSend gates thread_root_id on
	// that capability, so setting it for a legacy mail-only adapter would
	// fail the send. MailMeta.ReplyThreadID is always retained above, and
	// the archive sink falls back to it when no top-level root is present,
	// so grouping survives either way (R1).
	if caps["threads"] {
		params.ThreadRootID = got.Draft.ReplyThreadID
	}
	// Streamed staging files are removed when SendMailDraft returns,
	// whatever the outcome: the adapter reads them only during the
	// synchronous msg/send RPC, and permanent records reference the
	// archive SHA-256 instead (see sendData + the archive sink's
	// draft-blob reuse), so no retry needs the temp file.
	var stagedPaths []string
	defer func() {
		for _, p := range stagedPaths {
			_ = os.Remove(p)
		}
	}()
	// Once per Service lifetime, before any staging in this process
	// (see sweepStaleMailoutStaging): concurrent sends for other
	// drafts stage their own files only after this completes, and
	// later sends never rescan, so live staged files are safe.
	s.mailoutSweepOnce.Do(s.sweepStaleMailoutStaging)
	// Private per-Send streamed-attachment authorization: created here,
	// disarmed, and stripped from every runtime-bound context by Send.
	// Entries are added only for attachments this call actually stages
	// through the streamed path, at their authoritative archive sizes.
	streamAuth := &mailDraftStreamAuth{
		pluginID: in.PluginID, workspaceID: in.WorkspaceID,
		conversationExtID: target.ConversationExtID, draftID: in.DraftID,
		clientMsgID: params.ClientMsgID, entries: map[string]int64{},
	}
	for _, ref := range atts {
		blob, owned, err := store.LookupBlob(ctx, got.Draft.Owner(), ref.SHA256)
		if err != nil {
			return SendMailDraftResult{}, err
		}
		if !owned {
			return SendMailDraftResult{}, invalid("draft attachment is no longer owned by the draft")
		}
		if limits.MaxAttachmentBytes > 0 && blob.SizeBytes > limits.MaxAttachmentBytes {
			return SendMailDraftResult{}, invalid("draft attachment exceeds max_attachment_bytes")
		}
		if blob.SizeBytes > wsext.DefaultBlobMaxSizeBytes {
			// Oversized for the capped shared blob path. Only a
			// mail_archive_stream adapter may receive it, via a
			// private temporary file; negotiated maxima above
			// still apply. Older adapters fail closed before any
			// adapter call (retryable upgrade-required).
			if !caps[wsext.CapabilityMailArchiveStream] {
				return SendMailDraftResult{}, fmt.Errorf("%w: attachment %q is %d bytes (legacy limit %d) and the adapter does not negotiate mail_archive_stream", ErrMailDraftStreamUpgradeRequired, ref.Filename, blob.SizeBytes, wsext.DefaultBlobMaxSizeBytes)
			}
			staged, err := s.stageMailDraftAttachmentStreamed(ctx, got.Draft.Owner(), ref)
			if err != nil {
				return SendMailDraftResult{}, err
			}
			stagedPaths = append(stagedPaths, staged.Path)
			streamAuth.addStreamed(staged.SHA256, staged.SizeBytes)
			params.Attachments = append(params.Attachments, staged)
			continue
		}
		staged, err := s.stageMailDraftAttachment(ctx, in.PluginID, got.Draft.Owner(), ref, limits.MaxAttachmentBytes)
		if err != nil {
			// A lower custom BlobStore cap (below the negotiated
			// adapter maximum, already enforced above) rejects
			// Prepare upfront: a stream-capable adapter receives
			// the same bytes through the streamed path instead.
			// Legacy adapters keep the explicit too-large error.
			// Chat/general Send never takes this branch.
			if !caps[wsext.CapabilityMailArchiveStream] || !isAttachmentTooLarge(err) {
				return SendMailDraftResult{}, err
			}
			streamed, serr := s.stageMailDraftAttachmentStreamed(ctx, got.Draft.Owner(), ref)
			if serr != nil {
				return SendMailDraftResult{}, serr
			}
			stagedPaths = append(stagedPaths, streamed.Path)
			streamAuth.addStreamed(streamed.SHA256, streamed.SizeBytes)
			params.Attachments = append(params.Attachments, streamed)
			continue
		}
		params.Attachments = append(params.Attachments, staged)
	}

	result, err := s.Send(withMailDraftStreamAuth(ctx, streamAuth), in.PluginID, params)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	out := SendMailDraftResult{
		DraftID: in.DraftID, ClientMsgID: params.ClientMsgID,
		ExtMsgID: result.ExtMsgID, TSMS: result.TsMs, Seq: result.Seq,
	}
	// Settle atomically (CAS delete + alias sent) at the exact revision
	// that was sent. The remote send has succeeded, so the settle runs
	// under context.WithoutCancel — a late caller cancellation must not
	// strand the sent draft. On conflict the mail is already sent at
	// the expected revision: return the committed result with the typed
	// conflict and leave the (newer) draft untouched. NEVER settle
	// against a fresher revision read back here — that would delete
	// content that was never sent. A retry at the same revision dedups
	// in Send (same revision-bound ClientMsgID) and settles; a retry at
	// the fresh revision sends the fresh content under its own key.
	if _, err := store.SettleDraftSent(context.WithoutCancel(ctx), in.PluginID, in.WorkspaceID, in.DraftID, got.Draft.Revision, params.ClientMsgID, result.ExtMsgID); err != nil {
		return out, mapMailDraftErr(err)
	}
	s.publish(in.PluginID, "mail.draft.deleted", MailDraftEvent{
		DraftID: in.DraftID, PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID,
		Revision: in.ExpectedRevision, Origin: got.Draft.Origin,
	})
	return out, nil
}
