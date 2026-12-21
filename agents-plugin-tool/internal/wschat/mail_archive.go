package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

var (
	// ErrMailArchiveUnavailable fails a mail batch closed when no live mail
	// archive is registered. The shared cache commit already happened, but
	// the upsert is not acknowledged, so supervisors must not advance sync
	// cursors past the batch; replay after fixing the archive is idempotent.
	ErrMailArchiveUnavailable = errors.New("wschat: mail archive unavailable")
	// ErrMailAttachmentUnavailable reports a regular attachment whose payload
	// cannot be archived yet (not cached in plugin-owned ext-blobs, not
	// streamed under a scoped sha256 reference, or oversize for the legacy
	// blob path). The batch is not acknowledged; retry after the adapter
	// caches/streams the payload or upgrades to mail_archive_stream.
	ErrMailAttachmentUnavailable = errors.New("wschat: mail attachment payload unavailable")
)

var _ wsext.BatchHook = (*mailArchiveSink)(nil)

// mailArchiveSink is the copy-on-upsert bridge from committed ext-cache
// batches into mail-archive.sqlite. It runs as a wsext.BatchHook: after the
// shared transaction commits, outside the CacheStore mutex, serialized per
// plugin, and before cache/upsert acknowledges the batch. It never calls
// adapters and never reenters CacheStore.Upsert; folder/user lookups use
// WithReadTx and blob reads use the plugin-scoped BlobStore.
//
// Retention contract: mail envelopes are copied on every accepted upsert.
// Explicit tombstones, deleted_at_ms payloads, and replace_snapshot
// absences only mark server_state=deleted_on_server (payload and FTS stay);
// DeletePluginData never reaches this hook, so uninstalls cannot erase the
// archive. Projector.Migrate replay at startup also never reaches this
// hook, so a user trim is never undone by migration replay.
type mailArchiveSink struct {
	cache   *wsext.CacheStore
	archive *wsmailarchive.Store
	blobs   *wsext.BlobStore
}

func newMailArchiveSink(cache *wsext.CacheStore, archive *wsmailarchive.Store, blobs *wsext.BlobStore) *mailArchiveSink {
	return &mailArchiveSink{cache: cache, archive: archive, blobs: blobs}
}

type mailFolderInfo struct {
	kind  string
	role  string
	found bool
}

type mailSenderInfo struct {
	name  string
	email string
}

// formatMailArchiveTime mirrors wsmailarchive's fixed-width UTC layout
// (lexical order == chronological order) for sent/deleted timestamps
// derived from millisecond fields.
func formatMailArchiveTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func mailMetaOf(data map[string]any) map[string]any {
	if obj, ok := data["mail_meta"].(map[string]any); ok {
		return obj
	}
	return nil
}

func (s *mailArchiveSink) folderInfo(ctx context.Context, plugin, workspace, conv string, folders map[string]mailFolderInfo) (mailFolderInfo, error) {
	cacheKey := workspace + "\x00" + conv
	if info, ok := folders[cacheKey]; ok {
		return info, nil
	}
	info := mailFolderInfo{}
	if s.cache != nil {
		err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			var kind, role string
			var tombstone int64
			err := tx.QueryRowContext(ctx,
				`SELECT kind, folder_role, tombstone FROM chat_conversations WHERE plugin_id = ? AND workspace_ext_id = ? AND conversation_ext_id = ?`,
				plugin, workspace, conv).Scan(&kind, &role, &tombstone)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			info = mailFolderInfo{kind: kind, role: role, found: true}
			return nil
		})
		if err != nil {
			return mailFolderInfo{}, err
		}
	}
	folders[cacheKey] = info
	return info, nil
}

func (s *mailArchiveSink) senderInfo(ctx context.Context, plugin, workspace, senderExtID string, senders map[string]mailSenderInfo) (mailSenderInfo, error) {
	cacheKey := workspace + "\x00" + senderExtID
	if info, ok := senders[cacheKey]; ok {
		return info, nil
	}
	info := mailSenderInfo{}
	if s.cache != nil && senderExtID != "" {
		err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			var name, email string
			err := tx.QueryRowContext(ctx,
				`SELECT display_name, email FROM chat_users WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_user_id = ?`,
				plugin, workspace, senderExtID).Scan(&name, &email)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			info = mailSenderInfo{name: name, email: email}
			return nil
		})
		if err != nil {
			return mailSenderInfo{}, err
		}
	}
	senders[cacheKey] = info
	return info, nil
}

func (s *mailArchiveSink) AfterUpsertBatch(ctx context.Context, pluginID string, batch wsext.Batch) error {
	folders := map[string]mailFolderInfo{}
	senders := map[string]mailSenderInfo{}
	// Same-envelope metadata first: conversations/users in this batch
	// describe the messages that follow (and may also arrive out of order
	// in later batches, handled by the cache lookups below).
	for _, rec := range batch.Records {
		switch rec.Type {
		case "chat.conversation":
			conv := rec.Key["conv_id"]
			mapKey := rec.Key["workspace_id"] + "\x00" + conv
			if rec.Tombstone {
				folders[mapKey] = mailFolderInfo{}
				continue
			}
			folders[mapKey] = mailFolderInfo{kind: stringData(rec.Data["kind"]), role: stringData(rec.Data["folder_role"]), found: true}
		case "chat.user":
			senders[rec.Key["workspace_id"]+"\x00"+rec.Key["ext_user_id"]] = mailSenderInfo{name: stringData(rec.Data["display_name"]), email: stringData(rec.Data["email"])}
		}
	}

	for _, rec := range batch.Records {
		switch rec.Type {
		case "chat.conversation":
			if rec.Tombstone || stringData(rec.Data["kind"]) != "mail_folder" || s.archive == nil {
				continue
			}
			workspace, conv := rec.Key["workspace_id"], rec.Key["conv_id"]
			if err := s.archive.SetFolderRole(ctx, pluginID, workspace, conv, stringData(rec.Data["folder_role"])); err != nil {
				return fmt.Errorf("wschat: archive folder role %s/%s: %w", workspace, conv, err)
			}
			// A folder can be declared after its messages arrived; archive
			// any not-yet-archived projection rows for it (once, guarded by
			// an existence check on the archive side).
			if err := s.retroactiveFolder(ctx, pluginID, workspace, conv, senders); err != nil {
				return err
			}
		case "chat.message":
			if err := s.handleMessage(ctx, pluginID, rec, folders, senders); err != nil {
				return err
			}
		}
	}
	for _, rec := range batch.Absent {
		if rec.Type != "chat.message" {
			continue
		}
		if err := s.handleMessage(ctx, pluginID, rec, folders, senders); err != nil {
			return err
		}
	}
	return nil
}

func (s *mailArchiveSink) handleMessage(ctx context.Context, pluginID string, rec wsext.BatchRecord, folders map[string]mailFolderInfo, senders map[string]mailSenderInfo) error {
	workspace, conv, msgID := rec.Key["workspace_id"], rec.Key["conv_id"], rec.Key["ext_msg_id"]
	info, err := s.folderInfo(ctx, pluginID, workspace, conv, folders)
	if err != nil {
		return fmt.Errorf("wschat: archive folder lookup %s/%s: %w", workspace, conv, err)
	}
	if rec.Tombstone {
		return s.handleTombstone(ctx, pluginID, workspace, conv, msgID, info, rec.UpdatedAt)
	}
	// Mail detection: an explicit mail_meta payload, or membership in a
	// mail_folder conversation (including same-envelope and out-of-order
	// folder declarations). Everything else is plain chat and untouched.
	if mailMetaOf(rec.Data) == nil && info.kind != "mail_folder" {
		return nil
	}
	if s.archive == nil {
		return fmt.Errorf("%w: plugin %s message %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, msgID)
	}
	if err := s.archiveMailMessage(ctx, pluginID, rec.Key, rec.Data, info, senders, false); err != nil {
		return err
	}
	return nil
}

func (s *mailArchiveSink) handleTombstone(ctx context.Context, pluginID, workspace, conv, msgID string, info mailFolderInfo, updatedAtMS int64) error {
	if s.archive == nil {
		if info.kind == "mail_folder" {
			return fmt.Errorf("%w: plugin %s message %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, msgID)
		}
		return nil
	}
	archived := false
	if _, found, err := s.archive.GetMessage(ctx, pluginID, workspace, msgID); err != nil {
		return fmt.Errorf("wschat: archive lookup %s/%s: %w", workspace, msgID, err)
	} else {
		archived = found
	}
	// A known non-mail folder with no archive row is plain chat: skip.
	// Unknown folders still capture an archive-only deleted placeholder so
	// an out-of-order tombstone is never lost.
	if info.found && info.kind != "mail_folder" && !archived {
		return nil
	}
	at := time.UnixMilli(updatedAtMS).UTC()
	if err := s.archive.MarkMessageServerDeleted(ctx, pluginID, workspace, msgID, conv, at); err != nil {
		return fmt.Errorf("wschat: archive tombstone %s/%s: %w", workspace, msgID, err)
	}
	return nil
}

// archiveMailMessage maps one merged (or retroactive projection) message
// payload to an archive envelope and commits it. Attachment payloads are
// imported/streamed first; any failure leaves no envelope behind.
func (s *mailArchiveSink) archiveMailMessage(ctx context.Context, pluginID string, key map[string]string, data map[string]any, info mailFolderInfo, senders map[string]mailSenderInfo, projectedText bool) error {
	normalized, err := normalizedData(data)
	if err != nil {
		return fmt.Errorf("wschat: archive message %s/%s: %w", key["workspace_id"], key["ext_msg_id"], err)
	}
	data = normalized
	workspace, conv, msgID := key["workspace_id"], key["conv_id"], key["ext_msg_id"]
	owner := wsmailarchive.Owner{PluginID: pluginID, WorkspaceExtID: workspace, ExtMsgID: msgID}
	if !owner.Valid() {
		return fmt.Errorf("%w: invalid mail identity %s/%s/%s", ErrMailArchiveUnavailable, pluginID, workspace, msgID)
	}
	meta := mailMetaOf(data)
	tsMS := int64Data(data["ts_ms"])
	sortText := stringData(data["sort_key"])
	if sortText == "" {
		sortText = SynthesizeSortKey(tsMS, int64Data(data["seq"]))
	}
	sender, err := s.senderInfo(ctx, pluginID, workspace, stringData(data["sender_ext_id"]), senders)
	if err != nil {
		return fmt.Errorf("wschat: archive sender lookup %s: %w", stringData(data["sender_ext_id"]), err)
	}
	textMD, plainFallback := stringData(data["text_md"]), stringData(data["plain_fallback"])
	if !projectedText {
		textMD, plainFallback, _ = projectedMessageText(data)
	}
	refs, err := s.importAttachments(ctx, pluginID, owner, data["attachments"])
	if err != nil {
		return err
	}
	recipients := []string{}
	isStarred := false
	subject := ""
	inReplyTo := stringData(data["reply_to_ext_msg_id"])
	if meta != nil {
		subject = stringData(meta["subject"])
		if v, ok := meta["is_starred"].(bool); ok {
			isStarred = v
		}
		if v := stringData(meta["in_reply_to"]); v != "" {
			inReplyTo = v
		}
		for _, field := range []string{"to", "cc", "bcc"} {
			if arr, ok := meta[field].([]any); ok {
				for _, item := range arr {
					if text := stringData(item); text != "" {
						recipients = append(recipients, text)
					}
				}
			}
		}
	}
	var sizeBytes int64
	for _, ref := range refs {
		sizeBytes += ref.SizeBytes
	}
	serverDeletedAt := ""
	if deletedMS := int64Data(data["deleted_at_ms"]); deletedMS > 0 {
		serverDeletedAt = formatMailArchiveTime(time.UnixMilli(deletedMS).UTC())
	}
	msg := wsmailarchive.Message{
		PluginID: pluginID, WorkspaceExtID: workspace, ExtMsgID: msgID,
		FolderExtID: conv, FolderRole: info.role,
		ThreadRootID: stringData(data["thread_root_id"]), InReplyTo: inReplyTo,
		SortKey: tsMS, SortKeyText: sortText,
		SentAt:      formatMailArchiveTime(time.UnixMilli(tsMS).UTC()),
		SenderExtID: stringData(data["sender_ext_id"]), SenderName: sender.name, SenderEmail: sender.email,
		Subject: subject, RecipientsText: strings.Join(recipients, ", "),
		PlainFallback: plainFallback, TextMD: textMD,
		// No sanitizer runs in this leaf: raw adapter HTML (mail_meta.body_html,
		// retained verbatim inside MailMetaJSON below) is never copied into
		// the sanitized column.
		BodyHTMLSanitized: "",
		BlockedImagesJSON: "[]",
		MailMetaJSON:      jsonData(meta, "{}"),
		Attachments:       refs,
		SizeBytes:         sizeBytes,
		IsStarred:         isStarred,
		ServerDeletedAt:   serverDeletedAt,
	}
	if err := s.archive.PutMessage(ctx, msg); err != nil {
		return fmt.Errorf("wschat: archive message %s/%s: %w", workspace, msgID, err)
	}
	return nil
}

// retroactiveFolder archives projection rows of a newly declared mail folder
// that predated the folder record (out-of-order metadata). It is guarded by
// an archive existence check, so repeat conversation upserts stay O(1)-ish
// once the folder has any archived row. Projection text fields are already
// normalized, and tombstoned/deleted rows are marked deleted_on_server.
func (s *mailArchiveSink) retroactiveFolder(ctx context.Context, pluginID, workspace, conv string, senders map[string]mailSenderInfo) error {
	existing, err := s.archive.ListMessages(ctx, pluginID, workspace, conv, 1)
	if err != nil {
		return fmt.Errorf("wschat: archive folder scan %s/%s: %w", workspace, conv, err)
	}
	if len(existing) > 0 || s.cache == nil {
		return nil
	}
	type rowData struct {
		key  map[string]string
		data map[string]any
	}
	var rows []rowData
	err = s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		query := `SELECT ext_msg_id, ts_ms, seq, sort_key, sender_ext_id, thread_root_id, reply_to_ext_msg_id,
			text_md, plain_fallback, attachments_json, mail_meta_json, deleted_at_ms, tombstone, updated_at_ms
			FROM chat_messages WHERE plugin_id = ? AND workspace_ext_id = ? AND conversation_ext_id = ?
			ORDER BY sort_key, ext_msg_id`
		sqlRows, err := tx.QueryContext(ctx, query, pluginID, workspace, conv)
		if err != nil {
			return err
		}
		defer sqlRows.Close()
		for sqlRows.Next() {
			var msgID, sortKey, senderID, threadRoot, replyTo, textMD, plain, attachmentsJSON, mailMetaJSON string
			var tsMS, seq, deletedMS, updatedMS int64
			var tombstone int64
			if err := sqlRows.Scan(&msgID, &tsMS, &seq, &sortKey, &senderID, &threadRoot, &replyTo,
				&textMD, &plain, &attachmentsJSON, &mailMetaJSON, &deletedMS, &tombstone, &updatedMS); err != nil {
				return err
			}
			data := map[string]any{
				"ts_ms": tsMS, "seq": seq, "sort_key": sortKey, "sender_ext_id": senderID,
				"thread_root_id": threadRoot, "reply_to_ext_msg_id": replyTo,
				"text_md": textMD, "plain_fallback": plain, "deleted_at_ms": deletedMS,
			}
			if strings.TrimSpace(attachmentsJSON) != "" {
				var decoded any
				if err := json.Unmarshal([]byte(attachmentsJSON), &decoded); err == nil {
					data["attachments"] = decoded
				}
			}
			if strings.TrimSpace(mailMetaJSON) != "" {
				var decoded any
				if err := json.Unmarshal([]byte(mailMetaJSON), &decoded); err == nil {
					data["mail_meta"] = decoded
				}
			}
			if tombstone != 0 && deletedMS == 0 {
				data["deleted_at_ms"] = updatedMS
			}
			rows = append(rows, rowData{
				key:  map[string]string{"workspace_id": workspace, "conv_id": conv, "ext_msg_id": msgID},
				data: data,
			})
		}
		return sqlRows.Err()
	})
	if err != nil {
		return fmt.Errorf("wschat: archive retroactive folder %s/%s: %w", workspace, conv, err)
	}
	info := mailFolderInfo{kind: "mail_folder", found: true}
	// Folder role is re-read by the caller via SetFolderRole before rows are
	// archived; resolve it lazily from the conversation row.
	if roleInfo, err := s.folderInfo(ctx, pluginID, workspace, conv, map[string]mailFolderInfo{}); err == nil {
		info.role = roleInfo.role
	}
	for _, row := range rows {
		if err := s.archiveMailMessage(ctx, pluginID, row.key, row.data, info, senders, true); err != nil {
			return err
		}
	}
	return nil
}

func isHTTPURL(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func externalLinkOf(obj map[string]any) bool {
	switch v := obj["external_link"].(type) {
	case bool:
		return v
	case string:
		return strings.TrimSpace(v) != ""
	}
	return false
}

func (s *mailArchiveSink) importAttachments(ctx context.Context, pluginID string, owner wsmailarchive.Owner, raw any) ([]wsmailarchive.AttachmentRef, error) {
	if raw == nil {
		return nil, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: attachments must be an array", ErrMailAttachmentUnavailable)
	}
	refs := make([]wsmailarchive.AttachmentRef, 0, len(arr))
	for _, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: attachment is not an object", ErrMailAttachmentUnavailable)
		}
		ref, err := s.importAttachment(ctx, pluginID, owner, obj)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func (s *mailArchiveSink) importAttachment(ctx context.Context, pluginID string, owner wsmailarchive.Owner, obj map[string]any) (wsmailarchive.AttachmentRef, error) {
	filename := stringData(obj["filename"])
	mime := stringData(obj["mime"])
	declaredSize := int64Data(obj["size_bytes"])
	extRef := stringData(obj["ext_ref"])
	blobID := stringData(obj["blob_id"])
	declaredSHA := strings.ToLower(strings.TrimSpace(stringData(obj["sha256"])))
	url := firstNonEmpty(stringData(obj["url"]), stringData(obj["external_url"]))

	// External large-file links: retained verbatim, never crawled/downloaded.
	if externalLinkOf(obj) || url != "" || isHTTPURL(extRef) {
		return wsmailarchive.AttachmentRef{
			Filename: filename, MIME: mime, SizeBytes: declaredSize,
			ExtRef: extRef, URL: firstNonEmpty(url, extRef),
			ExternalLink: true, BlobID: blobID,
		}, nil
	}

	// Legacy cached payloads: an explicit blob_id, a "blob:<id>" ext_ref, a
	// bare blob_id in ext_ref, or a full ext_ref the plugin already cached
	// in its scoped ext-blobs. The bytes are streamed once and verified
	// (size + SHA-256) by PutBlob; a hash is never taken as authority.
	legacyID := blobID
	if legacyID == "" && strings.HasPrefix(extRef, "blob:") {
		legacyID = strings.TrimSpace(strings.TrimPrefix(extRef, "blob:"))
	}
	if legacyID == "" && wsext.ValidateBlobID(extRef) == nil {
		legacyID = extRef
	}
	if legacyID != "" {
		if s.blobs == nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q references blob %s but the legacy blob store is unavailable", ErrMailAttachmentUnavailable, filename, legacyID)
		}
		meta, path, err := s.blobs.OpenBlob(ctx, pluginID, legacyID)
		if err != nil {
			return wsmailarchive.AttachmentRef{}, s.unavailableAttachment(filename, extRef, declaredSize, err)
		}
		return s.importLegacyFile(ctx, owner, meta, path, filename, mime, extRef, declaredSize, declaredSHA)
	}

	// Streamed references: require an existing scoped ownership record with
	// accurate metadata; a bare hash grants nothing.
	if declaredSHA != "" {
		if s.archive == nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: mail archive unavailable", ErrMailArchiveUnavailable)
		}
		blob, found, err := s.archive.LookupBlob(ctx, owner, declaredSHA)
		if err != nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("wschat: archive blob lookup %s: %w", declaredSHA, err)
		}
		if !found {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q sha256 %s is not owned in scope %s/%s/%s; stream-commit it first", ErrMailAttachmentUnavailable, filename, declaredSHA, owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID)
		}
		if declaredSize > 0 && declaredSize != blob.SizeBytes {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q size_bytes %d does not match archived blob size %d", ErrMailAttachmentUnavailable, filename, declaredSize, blob.SizeBytes)
		}
		return wsmailarchive.AttachmentRef{
			Filename: filename, MIME: firstNonEmpty(mime, blob.MIME), SizeBytes: blob.SizeBytes,
			SHA256: blob.SHA256, ExtRef: extRef, BlobID: blobID,
		}, nil
	}

	// Already-cached full ext_ref from plugin-owned ext-blobs.
	if extRef != "" && s.blobs != nil {
		if meta, path, err := s.blobs.LookupByExtRef(ctx, pluginID, extRef); err == nil {
			return s.importLegacyFile(ctx, owner, meta, path, filename, mime, extRef, declaredSize, declaredSHA)
		}
	}

	return wsmailarchive.AttachmentRef{}, s.unavailableAttachment(filename, extRef, declaredSize, nil)
}

func (s *mailArchiveSink) unavailableAttachment(filename, extRef string, declaredSize int64, cause error) error {
	hint := "regular attachment payload is not cached; cache it via blob/fetch or stream it with mail_archive_stream"
	if declaredSize > wsext.DefaultBlobMaxSizeBytes {
		hint = "oversize regular attachment requires an adapter mail_archive_stream upgrade; the legacy blob path is capped and cannot carry it"
	}
	if cause != nil {
		return fmt.Errorf("%w: attachment %q (ext_ref=%q size_bytes=%d): %s: %v", ErrMailAttachmentUnavailable, filename, extRef, declaredSize, hint, cause)
	}
	return fmt.Errorf("%w: attachment %q (ext_ref=%q size_bytes=%d): %s", ErrMailAttachmentUnavailable, filename, extRef, declaredSize, hint)
}

func (s *mailArchiveSink) importLegacyFile(ctx context.Context, owner wsmailarchive.Owner, meta wsext.BlobMeta, path, filename, mime, extRef string, declaredSize int64, declaredSHA string) (wsmailarchive.AttachmentRef, error) {
	if declaredSize > 0 && declaredSize != meta.SizeBytes {
		return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q size_bytes %d does not match cached blob size %d", ErrMailAttachmentUnavailable, filename, declaredSize, meta.SizeBytes)
	}
	expectedSHA := strings.ToLower(strings.TrimSpace(meta.SHA256))
	if declaredSHA != "" {
		if expectedSHA != "" && declaredSHA != expectedSHA {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q sha256 does not match cached blob metadata", ErrMailAttachmentUnavailable, filename)
		}
		expectedSHA = declaredSHA
	}
	file, err := os.Open(path)
	if err != nil {
		return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q cached blob unreadable: %v", ErrMailAttachmentUnavailable, filename, err)
	}
	defer file.Close()
	expectedSize := meta.SizeBytes
	blob, err := s.archive.PutBlob(ctx, owner, file, firstNonEmpty(mime, meta.Mime), &expectedSize, expectedSHA)
	if err != nil {
		return wsmailarchive.AttachmentRef{}, fmt.Errorf("wschat: archive attachment %q: %w", filename, err)
	}
	return wsmailarchive.AttachmentRef{
		Filename: firstNonEmpty(filename, meta.Filename), MIME: blob.MIME, SizeBytes: blob.SizeBytes,
		SHA256: blob.SHA256, ExtRef: extRef, BlobID: meta.BlobID,
	}, nil
}
