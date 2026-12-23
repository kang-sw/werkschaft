package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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

// validHTTPURL reports whether value is an actual http:// or https:// URL
// with a host. Unlike isHTTPURL (a bare scheme-prefix sniff), it rejects
// scheme-only strings ("https://"), whitespace/control tricks, and every
// non-HTTP(S) scheme (javascript:, file:, protocol-relative, ...).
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
	return u.Host != ""
}

// externalExplicitURL resolves the explicit external-link target from the
// stated sources, in order: url, external_url, then a string
// external_link carrying the link itself. A bool-like string
// external_link ("true"/"false") is a flag, not a URL source, and is
// skipped. ext_ref is deliberately NOT a source here: it is only a
// legacy rescue (see importAttachment) when the full legacy fields are
// present. The first non-empty source wins, so schema validation and
// archive import always judge the same resolved target.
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

// normalizeMailContentID defensively normalizes one adapter-supplied
// content_id: trim outer whitespace, strip an optional leading "cid:"
// (case-insensitive) and enclosing "<...>" in any order, then keep only
// 1..256-byte tokens over [A-Za-z0-9._%+\-@=]. Anything else yields ""
// and is silently dropped rather than failing ingest. This mirrors the
// cid: alphabet normalized by normalizeMailInlineRef in mail_html.go.
func normalizeMailContentID(raw string) string {
	s := strings.TrimSpace(raw)
	for range 2 {
		if len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		if len(s) >= len("cid:") && strings.EqualFold(s[:len("cid:")], "cid:") {
			s = strings.TrimSpace(s[len("cid:"):])
			continue
		}
		break
	}
	if len(s) == 0 || len(s) > 256 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '%' || c == '+' || c == '-' || c == '@' || c == '='
		if !ok {
			return ""
		}
	}
	return s
}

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
	objs := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: attachment is not an object", ErrMailAttachmentUnavailable)
		}
		ref, err := s.importAttachment(ctx, pluginID, owner, convID, clientMsgID, obj)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
		objs = append(objs, obj)
	}
	// Derive ContentIDs only after every ref is imported, from the
	// adapter object that produced it. This deliberately overrides any
	// token a reused archived ref carried in: a legacy reuse whose new
	// object omits (or invalidates) content_id stores no token, never a
	// stale one. Exact duplicates settle first-wins in attachments[]
	// order; refs without an owned SHA-256 (external links) never carry
	// a token. Invalid strings are silently dropped, not an error.
	seenContentIDs := map[string]struct{}{}
	for i := range refs {
		refs[i].ContentID = ""
		if refs[i].SHA256 == "" {
			continue
		}
		token := normalizeMailContentID(stringData(objs[i]["content_id"]))
		if token == "" {
			continue
		}
		if _, dup := seenContentIDs[token]; dup {
			continue
		}
		seenContentIDs[token] = struct{}{}
		refs[i].ContentID = token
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
	// The target must be an actual valid HTTP(S) URL resolved from the
	// stated sources (url, external_url, string external_link). The one
	// legacy rescue: a full legacy entry (ext_ref, filename, mime and
	// size_bytes all present, as pre-relaxation adapters sent) whose
	// ext_ref itself is the HTTP(S) URL and which carries no explicit
	// URL. Link-only entries get no ext_ref rescue.
	explicitURL := externalExplicitURL(obj)
	_, sizePresent := obj["size_bytes"]
	legacyComplete := extRef != "" && filename != "" && mime != "" && sizePresent && obj["size_bytes"] != nil
	if externalLinkOf(obj) || explicitURL != "" || isHTTPURL(extRef) {
		resolvedURL := explicitURL
		if resolvedURL == "" && legacyComplete && validHTTPURL(extRef) {
			resolvedURL = strings.TrimSpace(extRef)
		}
		if !validHTTPURL(resolvedURL) {
			return wsmailarchive.AttachmentRef{}, fmt.Errorf("%w: attachment %q external_link requires a valid http(s) URL", ErrMailAttachmentUnavailable, filename)
		}
		return wsmailarchive.AttachmentRef{
			Filename: filename, MIME: mime, SizeBytes: declaredSize,
			ExtRef: extRef, URL: resolvedURL,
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
