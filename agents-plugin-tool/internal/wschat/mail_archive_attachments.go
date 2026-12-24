package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// retroPageSize bounds each shared-cache read transaction during the
// first-declaration retroactive folder scan.
const retroPageSize = 128

// isDeletedPlaceholder reports whether an archived row is the empty
// placeholder MarkMessageServerDeleted creates for a never-archived
// tombstone. A live projection row may still supersede such a placeholder;
// a row with real content (or a live row) is never re-imported.
func isDeletedPlaceholder(m wsmailarchive.Message) bool {
	return m.ServerState == wsmailarchive.ServerStateDeleted && m.Subject == "" && m.TextMD == "" && m.PlainFallback == "" && len(m.Attachments) == 0
}

// retroactiveFolder archives projection rows of a newly declared mail
// folder that predated the folder record (out-of-order metadata). It runs
// only for the first successful declaration, gated by the durable
// archive_meta marker (HasFolderRetroScan): rows archived before the
// declaration do not suppress it, a partial failure leaves no marker so a
// retry skips already-archived rows and resumes the missed ones, and after
// success ordinary folder refreshes never re-scan — trimmed rows stay
// trimmed and moved rows stay in their new folder.
//
// Rows are read in bounded keyset pages (ext_msg_id > last), each page in
// its own short shared-cache read transaction and processed outside the
// shared lock. Only committed live projection rows qualify: tombstoned
// rows (empty projections) and pending/failed sends are excluded. Rows
// already archived anywhere (same folder via mail_meta/same-batch, or a
// new folder after a move) are skipped, so nothing is imported twice and
// a stale row under this folder never rehomes a moved message.
func (s *mailArchiveSink) retroactiveFolder(ctx context.Context, pluginID, workspace, conv, role string, senders map[string]mailSenderInfo) error {
	if s.archive == nil || s.cache == nil {
		return nil
	}
	done, err := s.archive.HasFolderRetroScan(ctx, pluginID, workspace, conv)
	if err != nil {
		return fmt.Errorf("wschat: archive folder scan marker %s/%s: %w", workspace, conv, err)
	}
	if done {
		return nil
	}
	info := mailFolderInfo{kind: "mail_folder", role: role, found: true}
	after := ""
	for {
		type rowData struct {
			key  map[string]string
			data map[string]any
		}
		var rows []rowData
		err = s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			query := `SELECT ext_msg_id, ts_ms, seq, sort_key, sender_ext_id, thread_root_id, reply_to_ext_msg_id,
				text_md, plain_fallback, attachments_json, mail_meta_json, deleted_at_ms
				FROM chat_messages WHERE plugin_id = ? AND workspace_ext_id = ? AND conversation_ext_id = ?
				AND tombstone = 0 AND delivery_state = 'committed' AND ext_msg_id > ?
				ORDER BY ext_msg_id ASC LIMIT ?`
			sqlRows, err := tx.QueryContext(ctx, query, pluginID, workspace, conv, after, retroPageSize)
			if err != nil {
				return err
			}
			defer sqlRows.Close()
			for sqlRows.Next() {
				var msgID, sortKey, senderID, threadRoot, replyTo, textMD, plain, attachmentsJSON, mailMetaJSON string
				var tsMS, seq, deletedMS int64
				if err := sqlRows.Scan(&msgID, &tsMS, &seq, &sortKey, &senderID, &threadRoot, &replyTo,
					&textMD, &plain, &attachmentsJSON, &mailMetaJSON, &deletedMS); err != nil {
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
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			after = row.key["ext_msg_id"]
			existing, found, err := s.archive.GetMessage(ctx, pluginID, workspace, row.key["ext_msg_id"])
			if err != nil {
				return fmt.Errorf("wschat: archive retroactive lookup %s/%s: %w", workspace, row.key["ext_msg_id"], err)
			}
			if found && !isDeletedPlaceholder(existing) {
				continue
			}
			if err := s.archiveMailMessage(ctx, pluginID, row.key, row.data, info, senders, true); err != nil {
				return err
			}
		}
		if len(rows) < retroPageSize {
			break
		}
	}
	if err := s.archive.MarkFolderRetroScan(ctx, pluginID, workspace, conv); err != nil {
		return fmt.Errorf("wschat: archive folder scan marker %s/%s: %w", workspace, conv, err)
	}
	return nil
}

func isHTTPURL(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// validHTTPURL reports whether value is an http(s) URL with a nonempty
// hostname (rejecting e.g. "https://" and "https://:443").
func validHTTPURL(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return u.Hostname() != ""
}

// externalExplicitURL is the first nonempty explicit target, in order:
// url, external_url, then a string external_link carrying the link itself
// (bool-like "true"/"false" strings are flags, not sources).
func externalExplicitURL(obj map[string]any) string {
	for _, field := range []string{"url", "external_url"} {
		if trimmed := strings.TrimSpace(stringData(obj[field])); trimmed != "" {
			return trimmed
		}
	}
	if s, ok := obj["external_link"].(string); ok {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" && !strings.EqualFold(trimmed, "true") && !strings.EqualFold(trimmed, "false") {
			return trimmed
		}
	}
	return ""
}

// resolvedExternalURL falls back to ext_ref only for a complete legacy entry
// (ext_ref/filename/mime non-empty strings and size_bytes present), matching
// the pre-existing full-legacy payload shape. Callers gate on validHTTPURL
// where a valid target is required.
func resolvedExternalURL(obj map[string]any) string {
	if u := externalExplicitURL(obj); u != "" {
		return u
	}
	if legacyAttachmentComplete(obj) {
		return strings.TrimSpace(stringData(obj["ext_ref"]))
	}
	return ""
}

// externalLinkRelaxes reports whether external_link relaxes schema
// validation: bool true, or a string carrying a valid HTTP(S) URL. The
// string "true" never relaxes.
func externalLinkRelaxes(obj map[string]any) bool {
	switch v := obj["external_link"].(type) {
	case bool:
		return v
	case string:
		return validHTTPURL(v)
	}
	return false
}

// externalLinkOf is the archive-import routing flag (bool, or a nonempty
// string other than "false"); it does not imply schema relaxation.
func externalLinkOf(obj map[string]any) bool {
	switch v := obj["external_link"].(type) {
	case bool:
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		return trimmed != "" && !strings.EqualFold(trimmed, "false")
	}
	return false
}

// archivedLegacyRef returns the already-archived attachment reference for
// this exact owner when the same legacy blob (by blob_id, or by ext_ref
// when no blob_id is known) was imported by an earlier batch. Repeated
// metadata updates then reuse the archived bytes instead of re-streaming
// the legacy file — and succeed even if the ext-blobs file/metadata has
// since been removed — provided the owner reference still exists in the
// archive and the declared size/hash still match.
func (s *mailArchiveSink) archivedLegacyRef(ctx context.Context, owner wsmailarchive.Owner, blobID, extRef, filename, mime string, declaredSize int64, declaredSHA string) (wsmailarchive.AttachmentRef, bool, error) {
	if s.archive == nil {
		return wsmailarchive.AttachmentRef{}, false, nil
	}
	msg, found, err := s.archive.GetMessage(ctx, owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID)
	if err != nil {
		return wsmailarchive.AttachmentRef{}, false, fmt.Errorf("wschat: archive legacy reuse lookup %s: %w", owner.ExtMsgID, err)
	}
	if !found {
		return wsmailarchive.AttachmentRef{}, false, nil
	}
	for _, ref := range msg.Attachments {
		if ref.SHA256 == "" || ref.ExternalLink {
			continue
		}
		if blobID != "" {
			if ref.BlobID != blobID {
				continue
			}
		} else if extRef == "" || ref.ExtRef != extRef {
			continue
		}
		if declaredSize > 0 && declaredSize != ref.SizeBytes {
			continue
		}
		if declaredSHA != "" && declaredSHA != ref.SHA256 {
			continue
		}
		blob, owned, err := s.archive.LookupBlob(ctx, owner, ref.SHA256)
		if err != nil {
			return wsmailarchive.AttachmentRef{}, false, fmt.Errorf("wschat: archive legacy reuse blob %s: %w", ref.SHA256, err)
		}
		if !owned || blob.SizeBytes != ref.SizeBytes {
			continue
		}
		out := ref
		out.Filename = firstNonEmpty(filename, ref.Filename)
		out.MIME = firstNonEmpty(mime, blob.MIME)
		return out, true, nil
	}
	return wsmailarchive.AttachmentRef{}, false, nil
}

func (s *mailArchiveSink) importAttachments(ctx context.Context, pluginID string, owner wsmailarchive.Owner, convID, clientMsgID string, raw any) ([]wsmailarchive.AttachmentRef, error) {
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
		ref, err := s.importAttachment(ctx, pluginID, owner, convID, clientMsgID, obj)
		if err != nil {
			return nil, err
		}
		// Take content_id from the current object immediately (overriding
		// any token a reused archived ref carried in); normalization and
		// first-wins dedup happen once, at archive write.
		ref.ContentID = stringData(obj["content_id"])
		refs = append(refs, ref)
	}
	return refs, nil
}

func (s *mailArchiveSink) importAttachment(ctx context.Context, pluginID string, owner wsmailarchive.Owner, convID, clientMsgID string, obj map[string]any) (wsmailarchive.AttachmentRef, error) {
	filename := stringData(obj["filename"])
	mime := stringData(obj["mime"])
	declaredSize := int64Data(obj["size_bytes"])
	extRef := stringData(obj["ext_ref"])
	blobID := stringData(obj["blob_id"])
	declaredSHA := strings.ToLower(strings.TrimSpace(stringData(obj["sha256"])))
	if declaredSHA == "" && strings.HasPrefix(extRef, "mailarchive:") {
		// Host-synthesized streamed sends (and adapters echoing them)
		// name the canonical archive blob by ext_ref alone.
		declaredSHA = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(extRef, "mailarchive:")))
	}
	// External large-file links: retained verbatim, never crawled/downloaded.
	// A relaxing flag (bool true / valid-URL string) requires a valid resolved
	// target. Unflagged entries keep the previous routing: any explicit
	// url/external_url, a routing string flag, or an HTTP(S)-prefixed ext_ref
	// imports as an external ref with the target verbatim (ext_ref fallback).
	explicitURL := externalExplicitURL(obj)
	if externalLinkRelaxes(obj) {
		resolvedURL := resolvedExternalURL(obj)
		if !validHTTPURL(resolvedURL) {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q external_link requires a valid http(s) URL", ErrMailAttachmentUnavailable, filename)
		}
		return wsmailarchive.AttachmentRef{
			Filename: filename, MIME: mime, SizeBytes: declaredSize,
			ExtRef: extRef, URL: resolvedURL,
			ExternalLink: true, BlobID: blobID,
		}, nil
	}
	if externalLinkOf(obj) || explicitURL != "" || isHTTPURL(extRef) {
		return wsmailarchive.AttachmentRef{
			Filename: filename, MIME: mime, SizeBytes: declaredSize,
			ExtRef: extRef, URL: firstNonEmpty(explicitURL, extRef),
			ExternalLink: true, BlobID: blobID,
		}, nil
	}

	// Legacy cached payloads: an explicit blob_id, a "blob:<id>" ext_ref, a
	// bare blob_id in ext_ref, or a full ext_ref the plugin already cached
	// in its scoped ext-blobs. The bytes are streamed once and verified
	// (size + SHA-256) by PutBlob; a hash is never taken as authority.
	legacyID := blobID
	if legacyID == "" && strings.HasPrefix(extRef, "blob:") {
		// Blob IDs are opaque: the extracted ID is compared byte-exact
		// against archived references (stream validation rejects IDs
		// outside the blob-ID alphabet downstream).
		legacyID = strings.TrimPrefix(extRef, "blob:")
	}
	if legacyID == "" && wsext.ValidateBlobID(extRef) == nil {
		legacyID = extRef
	}
	if legacyID != "" {
		if ref, reused, err := s.archivedLegacyRef(ctx, owner, legacyID, extRef, filename, mime, declaredSize, declaredSHA); err != nil {
			return wsmailarchive.AttachmentRef{}, err
		} else if reused {
			return ref, nil
		}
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
	// accurate metadata; a bare hash grants nothing. A draft-owned blob
	// additionally transfers only under the private per-Send authorization
	// for this exact committed message (see mailDraftStreamAuth):
	// unsolicited adapter records declaring a draft's SHA-256 — by sha256
	// field or mailarchive: ext_ref, at any declared size — grant nothing.
	if declaredSHA != "" {
		if s.archive == nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: mail archive unavailable", ErrMailArchiveUnavailable)
		}
		blob, found, err := s.archive.LookupBlob(ctx, owner, declaredSHA)
		if err != nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("wschat: archive blob lookup %s: %w", declaredSHA, err)
		}
		if !found {
			// Streamed draft send: transfer the reference only when
			// this Send's armed authorization names this exact record
			// (plugin/workspace/conversation/client_msg_id/target)
			// and this exact staged SHA-256. Size is validated
			// BEFORE the grant (here and again inside the store
			// transaction): a false declared size fails closed with
			// no message-owner reference inserted.
			auth := mailDraftStreamAuthFrom(ctx)
			expectedSize, granted, sizeMismatch := auth.authorize(pluginID, owner, convID, clientMsgID, declaredSHA, declaredSize)
			if sizeMismatch {
				return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q size_bytes %d does not match staged draft blob size %d", ErrMailAttachmentUnavailable, filename, declaredSize, expectedSize)
			}
			if !granted {
				return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q sha256 %s is not owned in scope %s/%s/%s; stream-commit it first", ErrMailAttachmentUnavailable, filename, declaredSHA, owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID)
			}
			draftOwner := wsmailarchive.Owner{PluginID: auth.pluginID, WorkspaceExtID: auth.workspaceID, DraftID: auth.draftID}
			blob, reused, reuseErr := s.archive.ReuseDraftBlobForMessage(ctx, owner, draftOwner, declaredSHA, expectedSize)
			if reuseErr != nil {
				return wsmailarchive.AttachmentRef{}, fmt.Errorf("wschat: archive draft blob reuse %s: %w", declaredSHA, reuseErr)
			}
			if !reused {
				return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q sha256 %s is not owned in scope %s/%s/%s; stream-commit it first", ErrMailAttachmentUnavailable, filename, declaredSHA, owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID)
			}
			return wsmailarchive.AttachmentRef{
				Filename: filename, MIME: firstNonEmpty(mime, blob.MIME), SizeBytes: blob.SizeBytes,
				SHA256: blob.SHA256, ExtRef: extRef, BlobID: blobID,
			}, nil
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
	if ref, reused, err := s.archivedLegacyRef(ctx, owner, "", extRef, filename, mime, declaredSize, declaredSHA); err != nil {
		return wsmailarchive.AttachmentRef{}, err
	} else if reused {
		return ref, nil
	}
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
	if meta.Purpose != "" && meta.Purpose != wsext.BlobPurposeFull {
		return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q cached blob purpose %q is not a full payload", ErrMailAttachmentUnavailable, filename, meta.Purpose)
	}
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
	if s.archive != nil && expectedSHA != "" {
		blob, owned, err := s.archive.LookupBlob(ctx, owner, expectedSHA)
		if err != nil {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("wschat: archive legacy reuse blob %s: %w", expectedSHA, err)
		}
		if owned && blob.SizeBytes == meta.SizeBytes {
			return wsmailarchive.AttachmentRef{
				Filename: firstNonEmpty(filename, meta.Filename), MIME: firstNonEmpty(mime, blob.MIME), SizeBytes: blob.SizeBytes,
				SHA256: blob.SHA256, ExtRef: extRef, BlobID: meta.BlobID,
			}, nil
		}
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
