package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
var _ wsext.BatchHookPendingClassifier = (*mailArchiveSink)(nil)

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

// BatchHookNeedsPendingReceipt opts in exactly the records whose
// post-commit archive work has no supervisor replay: live chat.message
// rows carrying a client_msg_id (host-synthesized sends and their
// authoritative echoes) that are mail — an explicit mail_meta payload or
// membership in a mail_folder conversation. The folder check reads
// through the caller's tx, so a folder declared anywhere in the same
// batch counts, and no other store is touched while the shared lock is
// held. Everything else (ordinary chat sends, incoming mail without a
// client_msg_id, tombstones, snapshot absences) returns false and pays
// no receipt cost; supervisors replay those batches themselves.
func (s *mailArchiveSink) BatchHookNeedsPendingReceipt(ctx context.Context, tx *sql.Tx, pluginID string, rec wsext.BatchRecord) bool {
	if rec.Type != "chat.message" || rec.Tombstone {
		return false
	}
	if stringData(rec.Data["client_msg_id"]) == "" {
		return false
	}
	if mailMetaOf(rec.Data) != nil {
		return true
	}
	workspace, conv := rec.Key["workspace_id"], rec.Key["conv_id"]
	if workspace == "" || conv == "" || tx == nil {
		return false
	}
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT kind FROM chat_conversations WHERE plugin_id = ? AND workspace_ext_id = ? AND conversation_ext_id = ? AND tombstone = 0`, pluginID, workspace, conv).Scan(&kind)
	return err == nil && kind == "mail_folder"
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

// mailMetaStringList reads a string-list field (today: references) from a
// normalized mail_meta object, dropping non-string and empty entries.
func mailMetaStringList(meta map[string]any, field string) []string {
	arr, ok := meta[field].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if text := stringData(item); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// strippedMailMetaJSON marshals mail_meta for the archive without the raw
// body_html: the sanitized body lives in its own column, and raw adapter
// HTML must never be retained inside archived metadata (Decision 3).
// references and is_unread are retained verbatim for thread grouping.
// A caller-supplied inline_cids mirror is untrusted and stripped here;
// the archive regenerates a trusted mirror from the actually imported
// attachment refs when the envelope is written.
func strippedMailMetaJSON(meta map[string]any) string {
	if meta == nil {
		return "{}"
	}
	clean := make(map[string]any, len(meta))
	for k, v := range meta {
		if k == "body_html" || k == "inline_cids" {
			continue
		}
		clean[k] = v
	}
	return jsonData(clean, "{}")
}

// reconcileCommittedMailArchive drives any pending post-commit archive
// work for one committed sent message before Service.Send may report
// success for it. A committed shared row alone is not completion: the
// cache wrote a durable intent receipt atomically with the row (before
// the hook ran), so if the archive hook failed after the shared commit
// (remote send succeeded, archive unavailable or its write failed) — or
// the process died during the hook — the receipt remains, and this
// reconciles it from the authoritative current shared-cache data under
// the same per-plugin batch lock the hook phase uses. While the original
// hook is still in flight, that lock makes this call wait and then
// re-check the receipt, so a concurrent retry cannot bypass a hook that
// is about to fail. It never reconciles from retry arguments, so newer
// shared contents win and a tombstoned or purged shared row is not
// resurrected. The replay is idempotent, and while it keeps failing the
// caller must keep withholding success (the remote send itself is never
// repeated: Send's committed-row shortcut returns before any adapter
// call).
//
// No receipt means no archive debt: the copy already landed (and may
// since have been deliberately trimmed by the user) or no hook is
// registered (legacy chat), so nothing is re-added. A receipt whose
// archive copy already lives in a different folder is superseded by that
// move and is cleared instead of rehoming a stale copy back.
func (s *Service) reconcileCommittedMailArchive(ctx context.Context, plugin, workspace, conv, extMsgID string) error {
	if s.cache == nil || extMsgID == "" {
		return nil
	}
	key := map[string]string{"workspace_id": workspace, "conv_id": conv, "ext_msg_id": extMsgID}
	pending, err := s.cache.HasPendingBatchHook(ctx, plugin, "chat.message", key)
	if err != nil {
		return fmt.Errorf("wschat: archive pending check %s/%s: %w", workspace, extMsgID, err)
	}
	if !pending {
		return nil
	}
	if s.opts.MailArchive != nil {
		msg, found, err := s.opts.MailArchive.GetMessage(ctx, plugin, workspace, extMsgID)
		if err != nil {
			return fmt.Errorf("wschat: archive lookup %s/%s: %w", workspace, extMsgID, err)
		}
		if found && msg.FolderExtID != "" && msg.FolderExtID != conv && !isDeletedPlaceholder(msg) {
			return s.cache.ClearPendingBatchHook(ctx, plugin, "chat.message", key)
		}
	}
	if _, err := s.cache.ReplayBatchHooksForRecord(ctx, plugin, "chat.message", key); err != nil {
		return fmt.Errorf("wschat: archive reconcile %s/%s: %w", workspace, extMsgID, err)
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
			if tombstone == 0 {
				info = mailFolderInfo{kind: kind, role: role, found: true}
			}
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
	// Messages first: a mail folder declared in the same batch already
	// contributed its kind/role via the seed map above, so its messages
	// archive (once) here; the retroactive scan in the conversation pass
	// below then skips those same-batch rows instead of importing their
	// attachments a second time. Any failure returns immediately — no
	// acknowledgement is silently skipped past a late-point error.
	for _, rec := range batch.Records {
		if rec.Type == "chat.message" {
			if err := s.handleMessage(ctx, pluginID, rec, folders, senders); err != nil {
				return err
			}
		}
	}
	for _, rec := range batch.Records {
		if rec.Type != "chat.conversation" || rec.Tombstone || stringData(rec.Data["kind"]) != "mail_folder" {
			continue
		}
		workspace, conv := rec.Key["workspace_id"], rec.Key["conv_id"]
		if s.archive == nil {
			return fmt.Errorf("%w: plugin %s mail folder %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, conv)
		}
		role := stringData(rec.Data["folder_role"])
		if err := s.archive.SetFolderRole(ctx, pluginID, workspace, conv, role); err != nil {
			return fmt.Errorf("wschat: archive folder role %s/%s: %w", workspace, conv, err)
		}
		if err := s.retroactiveFolder(ctx, pluginID, workspace, conv, role, senders); err != nil {
			return err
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
	if batch.Scope != nil {
		if err := s.reconcileSnapshotScope(ctx, pluginID, batch, folders); err != nil {
			return err
		}
	}
	return nil
}

const reconcileSnapshotPageSize = 256

// reconcileSnapshotScope marks live archive rows in a replace_snapshot
// chat.message scope that the snapshot did not list as deleted_on_server.
// batch.Absent alone cannot do this: it is computed from shared-cache live
// rows in the committing transaction, so replaying the same snapshot after
// a late hook failure (Absent already swept), or after a reinstall wiped
// the shared cache (archive-only rows), leaves omitted rows live forever.
// The authoritative listing is the union of SnapshotListedKeys (valid keys,
// including records rejected for data/projector validation) and applied
// Records keys. Work is bounded: live archive IDs are paged by keyset and
// only omissions are written; already-deleted rows rewrite nothing.
func (s *mailArchiveSink) reconcileSnapshotScope(ctx context.Context, pluginID string, batch wsext.Batch, folders map[string]mailFolderInfo) error {
	scope := batch.Scope
	if scope.Type != "chat.message" {
		return nil
	}
	workspace, folder := scope.Scope["workspace_id"], scope.Scope["conv_id"]
	if workspace == "" || folder == "" {
		return fmt.Errorf("wschat: chat.message snapshot scope missing workspace_id/conv_id")
	}
	info, err := s.folderInfo(ctx, pluginID, workspace, folder, folders)
	if err != nil {
		return fmt.Errorf("wschat: archive snapshot folder lookup %s/%s: %w", workspace, folder, err)
	}
	if info.found && info.kind != "mail_folder" {
		return nil
	}
	if s.archive == nil {
		if info.kind == "mail_folder" {
			return fmt.Errorf("%w: plugin %s mail folder %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, folder)
		}
		return nil
	}
	listed := map[string]struct{}{}
	addKey := func(key map[string]string) {
		if key["workspace_id"] == workspace && key["conv_id"] == folder && key["ext_msg_id"] != "" {
			listed[key["ext_msg_id"]] = struct{}{}
		}
	}
	for _, key := range batch.SnapshotListedKeys {
		addKey(key)
	}
	for _, rec := range batch.Records {
		if rec.Type == "chat.message" {
			addKey(rec.Key)
		}
	}
	at := time.Now().UTC()
	after := ""
	for {
		ids, err := s.archive.ListLiveMessageIDsInFolder(ctx, pluginID, workspace, folder, after, reconcileSnapshotPageSize)
		if err != nil {
			return fmt.Errorf("wschat: archive snapshot reconcile %s/%s: %w", workspace, folder, err)
		}
		if len(ids) == 0 {
			return nil
		}
		for _, id := range ids {
			after = id
			if _, present := listed[id]; present {
				continue
			}
			if err := s.archive.MarkMessageServerDeleted(ctx, pluginID, workspace, id, folder, at); err != nil {
				return fmt.Errorf("wschat: archive snapshot reconcile %s/%s: %w", workspace, id, err)
			}
		}
		if len(ids) < reconcileSnapshotPageSize {
			return nil
		}
	}
}

func (s *mailArchiveSink) handleMessage(ctx context.Context, pluginID string, rec wsext.BatchRecord, folders map[string]mailFolderInfo, senders map[string]mailSenderInfo) error {
	workspace, conv, msgID := rec.Key["workspace_id"], rec.Key["conv_id"], rec.Key["ext_msg_id"]
	info, err := s.folderInfo(ctx, pluginID, workspace, conv, folders)
	if err != nil {
		return fmt.Errorf("wschat: archive folder lookup %s/%s: %w", workspace, conv, err)
	}
	if rec.Tombstone && len(rec.RetainedTombstoneData) > 0 {
		// Pending-receipt replay of a tombstoned send: the receipt proves
		// this record was classified as mail when it was written, so the
		// retained payload archives as deleted_on_server even when the
		// folder declaration has since disappeared.
		return s.handleRetainedTombstone(ctx, pluginID, rec, info, senders)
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

// handleRetainedTombstone settles a pending mail-send receipt whose
// shared row was tombstoned (explicit tombstone or replace_snapshot
// sweep) before the retry replayed it. Ordinary tombstone handling
// would only mark the archive row deleted — but no real row exists yet,
// because the original send's archive hook failed, so the retained
// authoritative payload (body, mail_meta, attachments) would be lost
// when the replay then clears the receipt. Instead the retained payload
// is archived exactly once, already deleted_on_server, in a single
// PutMessage (via archiveMailMessage with the tombstone time normalized
// into deleted_at_ms). It is never published live. While the archive is
// unavailable this fails closed like any other pending mail work, so the
// receipt survives until a later retry can land the payload.
//
// A real archived copy wins over the retained payload: a copy that
// already landed (same folder) is only marked deleted, preserving its
// archived bytes without re-importing attachments, and a copy that has
// since moved to another folder is left untouched entirely — the
// retained payload addressed to the old folder must never rehome or
// overwrite it. An empty deleted placeholder (created by the tombstone
// batch itself) is not a real copy and is superseded by the payload.
func (s *mailArchiveSink) handleRetainedTombstone(ctx context.Context, pluginID string, rec wsext.BatchRecord, info mailFolderInfo, senders map[string]mailSenderInfo) error {
	workspace, conv, msgID := rec.Key["workspace_id"], rec.Key["conv_id"], rec.Key["ext_msg_id"]
	if s.archive == nil {
		return fmt.Errorf("%w: plugin %s message %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, msgID)
	}
	deletedMS := int64Data(rec.RetainedTombstoneData["deleted_at_ms"])
	if deletedMS <= 0 {
		deletedMS = rec.UpdatedAt
	}
	if deletedMS <= 0 {
		// No positive deletion time to normalize into deleted_at_ms:
		// fail closed (receipt retained) rather than risk publishing
		// the retained payload as a live archive row.
		return fmt.Errorf("wschat: archive retained tombstone %s/%s: missing deletion time", workspace, msgID)
	}
	existing, found, err := s.archive.GetMessage(ctx, pluginID, workspace, msgID)
	if err != nil {
		return fmt.Errorf("wschat: archive retained tombstone lookup %s/%s: %w", workspace, msgID, err)
	}
	if found && !isDeletedPlaceholder(existing) {
		if existing.FolderExtID != "" && existing.FolderExtID != conv {
			return nil
		}
		if err := s.archive.MarkMessageServerDeleted(ctx, pluginID, workspace, msgID, conv, time.UnixMilli(deletedMS).UTC()); err != nil {
			return fmt.Errorf("wschat: archive retained tombstone %s/%s: %w", workspace, msgID, err)
		}
		return nil
	}
	data := make(map[string]any, len(rec.RetainedTombstoneData)+1)
	for k, v := range rec.RetainedTombstoneData {
		data[k] = v
	}
	data["deleted_at_ms"] = deletedMS
	return s.archiveMailMessage(ctx, pluginID, rec.Key, data, info, senders, false)
}

func (s *mailArchiveSink) handleTombstone(ctx context.Context, pluginID, workspace, conv, msgID string, info mailFolderInfo, updatedAtMS int64) error {
	if s.archive == nil {
		if info.kind == "mail_folder" {
			return fmt.Errorf("%w: plugin %s message %s/%s", ErrMailArchiveUnavailable, pluginID, workspace, msgID)
		}
		return nil
	}
	existing, found, err := s.archive.GetMessage(ctx, pluginID, workspace, msgID)
	if err != nil {
		return fmt.Errorf("wschat: archive lookup %s/%s: %w", workspace, msgID, err)
	}
	at := time.UnixMilli(updatedAtMS).UTC()
	if found {
		if existing.FolderExtID != "" && existing.FolderExtID != conv {
			return nil
		}
		if err := s.archive.MarkMessageServerDeleted(ctx, pluginID, workspace, msgID, conv, at); err != nil {
			return fmt.Errorf("wschat: archive tombstone %s/%s: %w", workspace, msgID, err)
		}
		return nil
	}
	if !info.found || info.kind != "mail_folder" {
		return nil
	}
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
	refs, err := s.importAttachments(ctx, pluginID, owner, conv, stringData(data["client_msg_id"]), data["attachments"])
	if err != nil {
		return err
	}
	recipients := []string{}
	isStarred := false
	isUnread := false
	subject := ""
	inReplyTo := stringData(data["reply_to_ext_msg_id"])
	var references []string
	if meta != nil {
		subject = stringData(meta["subject"])
		if v, ok := meta["is_starred"].(bool); ok {
			isStarred = v
		}
		if v, ok := meta["is_unread"].(bool); ok {
			isUnread = v
		}
		if v := stringData(meta["in_reply_to"]); v != "" {
			inReplyTo = v
		}
		references = mailMetaStringList(meta, "references")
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
	if inReplyTo == "" && len(references) > 0 {
		// No explicit parent: the last References entry is the immediate
		// ancestor in the References chain (RFC 5322 §3.6.5).
		inReplyTo = references[len(references)-1]
	}
	var sizeBytes int64
	for _, ref := range refs {
		sizeBytes += ref.SizeBytes
	}
	serverDeletedAt := ""
	if deletedMS := int64Data(data["deleted_at_ms"]); deletedMS > 0 {
		serverDeletedAt = formatMailArchiveTime(time.UnixMilli(deletedMS).UTC())
	}
	// Adapter HTML is untrusted: sanitize on ingest (Decision 3) and
	// stamp the stripped metadata. Raw body_html never reaches the
	// archive in any column; the sanitized body and blocked-image list
	// are a pair generated together, so a replacement body always
	// replaces its blocked list (an empty list clears the old one).
	rawHTML := ""
	if meta != nil {
		rawHTML = stringData(meta["body_html"])
	}
	sanitizedHTML, blockedImages := SanitizeMailHTML(rawHTML)
	blockedImagesJSON := "[]"
	if len(blockedImages) > 0 {
		if encoded, err := json.Marshal(blockedImages); err == nil {
			blockedImagesJSON = string(encoded)
		}
	}
	// Thread grouping: an explicit top-level thread_root_id (adapter's
	// canonical field, set only when the adapter negotiated threads)
	// always wins. Legacy mail-only adapters and thread-only echoes may
	// carry the target solely as mail_meta.reply_thread_id, so fall back
	// to it when the top-level root is absent instead of archiving the
	// reply as a singleton.
	threadRootID := stringData(data["thread_root_id"])
	if threadRootID == "" && meta != nil {
		threadRootID = stringData(meta["reply_thread_id"])
	}
	msg := wsmailarchive.Message{
		PluginID: pluginID, WorkspaceExtID: workspace, ExtMsgID: msgID,
		FolderExtID: conv, FolderRole: info.role,
		ThreadRootID: threadRootID, InReplyTo: inReplyTo,
		SortKey: tsMS, SortKeyText: sortText,
		SentAt:      formatMailArchiveTime(time.UnixMilli(tsMS).UTC()),
		SenderExtID: stringData(data["sender_ext_id"]), SenderName: sender.name, SenderEmail: sender.email,
		Subject: subject, RecipientsText: strings.Join(recipients, ", "),
		PlainFallback: plainFallback, TextMD: textMD,
		BodyHTMLSanitized: sanitizedHTML,
		BlockedImagesJSON: blockedImagesJSON,
		MailMetaJSON:      strippedMailMetaJSON(meta),
		Attachments:       refs,
		SizeBytes:         sizeBytes,
		IsStarred:         isStarred,
		IsUnread:          isUnread,
		ServerDeletedAt:   serverDeletedAt,
	}
	if err := s.archive.PutMessage(ctx, msg); err != nil {
		return fmt.Errorf("wschat: archive message %s/%s: %w", workspace, msgID, err)
	}
	return nil
}
