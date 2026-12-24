package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrInvalidMessage rejects a message envelope without a complete
	// plugin/workspace/message/folder identity or with malformed JSON fields.
	ErrInvalidMessage = errors.New("wsmailarchive: invalid message")
	// ErrMessageNotFound reports an absent envelope in the named scope.
	ErrMessageNotFound = errors.New("wsmailarchive: message not found")
	// ErrMessageBlobMissing reports an attachment reference to a blob that is
	// not committed in the archive. The envelope write rolls back so no
	// incomplete reference is retained.
	ErrMessageBlobMissing = errors.New("wsmailarchive: message attachment blob is missing")
)

// ServerState values stored on mail_archive_messages.server_state.
const (
	ServerStateLive    = "live"
	ServerStateDeleted = "deleted_on_server"
)

// AttachmentRef is one archived attachment entry (attachments_json).
//
// A regular payload attachment carries SHA256 + SizeBytes computed from the
// streamed bytes; the hash is storage identity only and grants nothing by
// itself (reads resolve ownership through mail_message_blobs). An external
// large-file link sets ExternalLink and retains ExtRef/URL verbatim; it is
// never fetched. BlobID records legacy ext-blobs provenance when the payload
// was imported from a plugin-owned cached blob.
type AttachmentRef struct {
	Filename     string `json:"filename"`
	MIME         string `json:"mime"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256,omitempty"`
	ContentID    string `json:"content_id,omitempty"`
	ExtRef       string `json:"ext_ref,omitempty"`
	URL          string `json:"url,omitempty"`
	ExternalLink bool   `json:"external_link,omitempty"`
	BlobID       string `json:"blob_id,omitempty"`
}

// UnmarshalJSON drops a non-string content_id instead of failing the whole
// row: pre-validation rows may carry one, and the new typed field must not
// make them unreadable.
func (r *AttachmentRef) UnmarshalJSON(data []byte) error {
	type Alias AttachmentRef
	aux := struct {
		*Alias
		ContentID json.RawMessage `json:"content_id,omitempty"`
	}{Alias: (*Alias)(r)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	r.ContentID = ""
	if len(aux.ContentID) > 0 {
		var s string
		if err := json.Unmarshal(aux.ContentID, &s); err == nil {
			r.ContentID = s
		}
	}
	return nil
}

// Message is one mail_archive_messages row (a copy-on-upsert envelope).
//
// BodyHTMLSanitized holds sanitized HTML only; callers must never place raw
// adapter HTML there (sanitization is a separate service's job). Raw
// mail_meta data belongs in MailMetaJSON. ServerDeletedAt non-empty marks
// the row deleted_on_server (the payload and FTS entry are retained); empty
// means live and a live upsert revives a previously deleted row.
type Message struct {
	PluginID          string          `json:"plugin_id"`
	WorkspaceExtID    string          `json:"workspace_ext_id"`
	ExtMsgID          string          `json:"ext_msg_id"`
	FolderExtID       string          `json:"folder_ext_id"`
	FolderRole        string          `json:"folder_role,omitempty"`
	ThreadRootID      string          `json:"thread_root_id,omitempty"`
	InReplyTo         string          `json:"in_reply_to,omitempty"`
	SortKey           int64           `json:"sort_key"`
	SortKeyText       string          `json:"sort_key_text,omitempty"`
	SentAt            string          `json:"sent_at"`
	SenderExtID       string          `json:"sender_ext_id,omitempty"`
	SenderName        string          `json:"sender_name,omitempty"`
	SenderEmail       string          `json:"sender_email,omitempty"`
	Subject           string          `json:"subject,omitempty"`
	RecipientsText    string          `json:"recipients_text,omitempty"`
	PlainFallback     string          `json:"plain_fallback,omitempty"`
	TextMD            string          `json:"text_md,omitempty"`
	BodyHTMLSanitized string          `json:"body_html_sanitized,omitempty"`
	BlockedImagesJSON string          `json:"blocked_images_json,omitempty"`
	MailMetaJSON      string          `json:"mail_meta_json,omitempty"`
	Attachments       []AttachmentRef `json:"attachments,omitempty"`
	AttachmentNames   string          `json:"attachment_names,omitempty"`
	HasAttachments    bool            `json:"has_attachments"`
	SizeBytes         int64           `json:"size_bytes"`
	IsStarred         bool            `json:"is_starred"`
	IsUnread          bool            `json:"is_unread"`
	ServerState       string          `json:"server_state"`
	ServerDeletedAt   string          `json:"server_deleted_at,omitempty"`
	ArchivedAt        string          `json:"archived_at,omitempty"`
	UpdatedAt         string          `json:"updated_at,omitempty"`
}

// Owner projects the message into a blob Owner (same plugin/workspace scope).
func (m Message) Owner() Owner {
	return Owner{PluginID: m.PluginID, WorkspaceExtID: m.WorkspaceExtID, ExtMsgID: m.ExtMsgID}
}

const messageColumns = `plugin_id, workspace_ext_id, ext_msg_id, folder_ext_id, folder_role,
	thread_root_id, in_reply_to, sort_key, sort_key_text, sent_at, sender_ext_id,
	sender_name, sender_email, subject, recipients_text, plain_fallback, text_md,
	body_html_sanitized, blocked_images_json, mail_meta_json, attachments_json,
	attachment_names, has_attachments, size_bytes, is_starred, is_unread,
	server_state, server_deleted_at, archived_at, updated_at`

const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

func normalizeMessage(m Message) (Message, error) {
	// IDs are opaque: validity is the only TrimSpace use (see identity.go).
	// Valid IDs are stored byte-exact; surrounding whitespace distinguishes
	// principals rather than being normalised away.
	if !m.Owner().Valid() || !validID(m.FolderExtID) {
		return Message{}, fmt.Errorf("%w: plugin_id, workspace_ext_id, ext_msg_id and folder_ext_id are required", ErrInvalidMessage)
	}
	// SortKeyText is a cursor component: blank text falls back to the
	// synthesised key downstream, valid text is preserved verbatim.
	if !validID(m.SortKeyText) {
		m.SortKeyText = ""
	}
	m.BlockedImagesJSON = strings.TrimSpace(m.BlockedImagesJSON)
	if m.BlockedImagesJSON == "" {
		m.BlockedImagesJSON = "[]"
	}
	m.MailMetaJSON = strings.TrimSpace(m.MailMetaJSON)
	if m.MailMetaJSON == "" {
		m.MailMetaJSON = "{}"
	}
	for field, raw := range map[string]string{"blocked_images_json": m.BlockedImagesJSON, "mail_meta_json": m.MailMetaJSON} {
		if !json.Valid([]byte(raw)) {
			return Message{}, fmt.Errorf("%w: %s must be valid JSON", ErrInvalidMessage, field)
		}
	}
	refs := make([]AttachmentRef, 0, len(m.Attachments))
	var totalSize int64
	names := make([]string, 0, len(m.Attachments))
	for _, ref := range m.Attachments {
		ref.Filename = strings.TrimSpace(ref.Filename)
		ref.MIME = strings.TrimSpace(ref.MIME)
		ref.URL = strings.TrimSpace(ref.URL)
		// ExtRef/BlobID are opaque IDs: preserved byte-exact (validity
		// only). Only the SHA-256 digest is canonicalised (lowercase hex).
		ref.SHA256 = strings.ToLower(strings.TrimSpace(ref.SHA256))
		if ref.SizeBytes < 0 {
			return Message{}, fmt.Errorf("%w: attachment %q has negative size_bytes", ErrInvalidMessage, ref.Filename)
		}
		if ref.SHA256 != "" && !isSHA256Hex(ref.SHA256) {
			return Message{}, fmt.Errorf("%w: attachment %q has malformed sha256 %q", ErrInvalidMessage, ref.Filename, ref.SHA256)
		}
		// Multiple filenames may share identical bytes (same SHA-256): every
		// attachment entry is retained verbatim. Deduplication applies only
		// to the physical mail_message_blobs references inserted by
		// PutMessage, never to the attachment list itself.
		refs = append(refs, ref)
		totalSize += ref.SizeBytes
		if ref.Filename != "" {
			names = append(names, ref.Filename)
		}
	}
	// The single normalize+dedup pass for ContentID tokens (first-wins).
	// The inline_cids mirror is stamped later, in PutMessage after the
	// deleted-content merge, so a "{}" placeholder stays a placeholder
	// until retained metadata has been restored.
	settleInlineCIDTokens(refs, map[string]struct{}{})
	m.Attachments = refs
	m.HasAttachments = len(refs) > 0
	if m.SizeBytes == 0 && totalSize > 0 {
		m.SizeBytes = totalSize
	}
	if strings.TrimSpace(m.AttachmentNames) == "" {
		m.AttachmentNames = strings.Join(names, "\n")
	}
	return m, nil
}

// PutMessage copy-on-upserts one envelope by (plugin_id, workspace_ext_id,
// ext_msg_id) — the identity is stable across folder moves, so a move only
// updates folder_ext_id. archived_at is preserved from the first write;
// every other column follows the latest envelope. Attachment blob
// references are replaced atomically with the envelope: each referenced
// SHA-256 must name a blob reference held by this exact owner (committed
// via PutBlob for this plugin/workspace/message) or the whole write rolls
// back (ErrMessageBlobMissing), so a visible envelope never retains an
// incomplete reference and knowledge of a hash alone — for a blob owned by
// another account/message, or trimmed after the caller's lookup — grants
// nothing. Checking the owner reference inside this transaction (not mere
// mail_blobs existence) closes the cross-account and trim races.
//
// A deleted-on-server write (ServerDeletedAt set) whose payload omits
// previously archived content preserves that content: empty incoming
// subject/body/sender/recipient/thread/mail-meta/attachment fields (and a
// "{}" mail_meta placeholder) fall back to the existing row, and existing
// attachment references are retained. Retention is the archive's purpose;
// a server delete notice that carries no body must never wipe the copy.
func (s *Store) PutMessage(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	serverState := ServerStateLive
	if m.ServerDeletedAt != "" {
		serverState = ServerStateDeleted
	}
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		now := formatArchiveTime(s.nowUTC())
		sentAt := strings.TrimSpace(m.SentAt)

		// Existing-row merge for deleted payloads that omit content. This
		// runs before blob-owner checks so preserved attachment references
		// are verified like incoming ones.
		var existing Message
		var existingFound bool
		existingRow := tx.QueryRowContext(shielded,
			`SELECT `+messageColumns+` FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			m.PluginID, m.WorkspaceExtID, m.ExtMsgID)
		merged, scanErr := scanMessageRow(existingRow)
		switch {
		case scanErr == nil:
			existing, existingFound = merged, true
		case errors.Is(scanErr, sql.ErrNoRows):
		default:
			return scanErr
		}
		if existingFound && m.ServerDeletedAt != "" {
			m = preserveDeletedContent(m, existing)
			if sentAt == "" && existing.SentAt != "" {
				sentAt = existing.SentAt
			}
		}
		if sentAt == "" {
			sentAt = now
		}
		// Stamp the mirror once, from the final (possibly retained) refs.
		m.MailMetaJSON = stampInlineCIDMirror(m.MailMetaJSON, m.Attachments)
		attachmentsJSON, err := json.Marshal(m.Attachments)
		if err != nil {
			return fmt.Errorf("%w: marshal attachments: %v", ErrInvalidMessage, err)
		}

		// Exact-owner reference check, deduplicated by physical SHA-256:
		// several attachment entries may share one blob, but the owner
		// must hold that blob's reference.
		seenSHA := map[string]struct{}{}
		distinctSHAs := make([]string, 0, len(m.Attachments))
		for _, ref := range m.Attachments {
			if ref.SHA256 == "" {
				continue
			}
			if _, dup := seenSHA[ref.SHA256]; dup {
				continue
			}
			seenSHA[ref.SHA256] = struct{}{}
			distinctSHAs = append(distinctSHAs, ref.SHA256)
		}
		for _, sha256Value := range distinctSHAs {
			var owned int
			err := tx.QueryRowContext(shielded,
				`SELECT EXISTS(SELECT 1 FROM mail_message_blobs
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ? AND sha256 = ?)`,
				m.PluginID, m.WorkspaceExtID, m.ExtMsgID, sha256Value).Scan(&owned)
			if err != nil {
				return err
			}
			if owned == 0 {
				return fmt.Errorf("%w: sha256 %s is not committed for exact owner %s/%s/%s", ErrMessageBlobMissing, sha256Value, m.PluginID, m.WorkspaceExtID, m.ExtMsgID)
			}
		}
		if _, err := tx.ExecContext(shielded, `
			INSERT INTO mail_archive_messages(`+messageColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(plugin_id, workspace_ext_id, ext_msg_id) DO UPDATE SET
				folder_ext_id = excluded.folder_ext_id,
				folder_role = excluded.folder_role,
				thread_root_id = excluded.thread_root_id,
				in_reply_to = excluded.in_reply_to,
				sort_key = excluded.sort_key,
				sort_key_text = excluded.sort_key_text,
				sent_at = excluded.sent_at,
				sender_ext_id = excluded.sender_ext_id,
				sender_name = excluded.sender_name,
				sender_email = excluded.sender_email,
				subject = excluded.subject,
				recipients_text = excluded.recipients_text,
				plain_fallback = excluded.plain_fallback,
				text_md = excluded.text_md,
				body_html_sanitized = excluded.body_html_sanitized,
				blocked_images_json = excluded.blocked_images_json,
				mail_meta_json = excluded.mail_meta_json,
				attachments_json = excluded.attachments_json,
				attachment_names = excluded.attachment_names,
				has_attachments = excluded.has_attachments,
				size_bytes = excluded.size_bytes,
				is_starred = excluded.is_starred,
				is_unread = excluded.is_unread,
				server_state = excluded.server_state,
				server_deleted_at = excluded.server_deleted_at,
				updated_at = excluded.updated_at`,
			m.PluginID, m.WorkspaceExtID, m.ExtMsgID, m.FolderExtID, m.FolderRole,
			m.ThreadRootID, m.InReplyTo, m.SortKey, m.SortKeyText, sentAt, m.SenderExtID,
			m.SenderName, m.SenderEmail, m.Subject, m.RecipientsText, m.PlainFallback, m.TextMD,
			m.BodyHTMLSanitized, m.BlockedImagesJSON, m.MailMetaJSON, string(attachmentsJSON),
			m.AttachmentNames, boolToInt(m.HasAttachments), m.SizeBytes, boolToInt(m.IsStarred),
			boolToInt(m.IsUnread), serverState, m.ServerDeletedAt, now, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(shielded,
			`DELETE FROM mail_message_blobs WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			m.PluginID, m.WorkspaceExtID, m.ExtMsgID); err != nil {
			return err
		}
		// Physical references only: one mail_message_blobs row per distinct
		// SHA-256, however many attachment entries share its bytes.
		for _, sha256Value := range distinctSHAs {
			if _, err := tx.ExecContext(shielded,
				`INSERT INTO mail_message_blobs(plugin_id, workspace_ext_id, ext_msg_id, sha256) VALUES (?, ?, ?, ?)`,
				m.PluginID, m.WorkspaceExtID, m.ExtMsgID, sha256Value); err != nil {
				return err
			}
		}
		return nil
	})
}

// preserveDeletedContent fills empty content fields of a deleted-on-server
// write from the existing archived row. Identity/location fields (folder,
// sort keys, flags, timestamps) always follow the incoming envelope; only
// payload-bearing fields the delete notice omitted are retained.
func preserveDeletedContent(m, existing Message) Message {
	if strings.TrimSpace(m.FolderRole) == "" {
		m.FolderRole = existing.FolderRole
	}
	if strings.TrimSpace(m.ThreadRootID) == "" {
		m.ThreadRootID = existing.ThreadRootID
	}
	if strings.TrimSpace(m.InReplyTo) == "" {
		m.InReplyTo = existing.InReplyTo
	}
	if strings.TrimSpace(m.SenderExtID) == "" {
		m.SenderExtID = existing.SenderExtID
	}
	if strings.TrimSpace(m.SenderName) == "" {
		m.SenderName = existing.SenderName
	}
	if strings.TrimSpace(m.SenderEmail) == "" {
		m.SenderEmail = existing.SenderEmail
	}
	if strings.TrimSpace(m.Subject) == "" {
		m.Subject = existing.Subject
	}
	if strings.TrimSpace(m.RecipientsText) == "" {
		m.RecipientsText = existing.RecipientsText
	}
	if strings.TrimSpace(m.PlainFallback) == "" {
		m.PlainFallback = existing.PlainFallback
	}
	if strings.TrimSpace(m.TextMD) == "" {
		m.TextMD = existing.TextMD
	}
	// BodyHTMLSanitized and BlockedImagesJSON are a pair generated from
	// one source body: retain or replace them together. An omitted body
	// (empty sanitized HTML) retains the archived pair; a supplied
	// replacement body always wins, and its blocked list — even an empty
	// "[]" — clears the previous one instead of resurrecting stale
	// blocked images that no longer exist in the new body.
	if strings.TrimSpace(m.BodyHTMLSanitized) == "" {
		m.BodyHTMLSanitized = existing.BodyHTMLSanitized
		if existing.BlockedImagesJSON != "" && existing.BlockedImagesJSON != "[]" {
			m.BlockedImagesJSON = existing.BlockedImagesJSON
		}
	}
	if meta := strings.TrimSpace(m.MailMetaJSON); meta == "" || meta == "{}" {
		if existing.MailMetaJSON != "" && existing.MailMetaJSON != "{}" {
			m.MailMetaJSON = existing.MailMetaJSON
		}
	}
	if len(m.Attachments) == 0 && len(existing.Attachments) > 0 {
		m.Attachments = existing.Attachments
		m.AttachmentNames = existing.AttachmentNames
		m.HasAttachments = true
		if m.SizeBytes == 0 {
			m.SizeBytes = existing.SizeBytes
		}
	} else if strings.TrimSpace(m.AttachmentNames) == "" {
		m.AttachmentNames = existing.AttachmentNames
	}
	return m
}

// MarkMessageServerDeleted records a server-side absence (explicit
// tombstone, deleted_at_ms, or replace_snapshot sweep) without erasing the
// archived envelope: only server_state/server_deleted_at/updated_at change,
// so the payload and FTS content stay searchable. A message never archived
// gets a placeholder row (folderExtID may be empty) so a later out-of-order
// live upsert revives it in place; callers that must not create placeholders
// for unknown tombstones gate on their own folder/owner knowledge before
// calling.
//
// Folder guard: when folderExtID is non-empty and the archived row lives in
// a different folder, the call is a no-op — a late tombstone addressed to a
// prior folder must never mark a message that has since moved (and is live
// in its new folder) as deleted. A row already deleted_on_server is likewise
// left untouched, so replayed tombstones/snapshots rewrite nothing.
func (s *Store) MarkMessageServerDeleted(ctx context.Context, pluginID, workspaceExtID, extMsgID, folderExtID string, at time.Time) error {
	if !validID(pluginID) || !validID(workspaceExtID) || !validID(extMsgID) {
		return fmt.Errorf("%w: plugin_id, workspace_ext_id and ext_msg_id are required", ErrInvalidMessage)
	}
	// A blank folder guard means "no folder addressed"; a valid guard ID
	// is compared byte-exact below.
	if !validID(folderExtID) {
		folderExtID = ""
	}
	deletedAt := formatArchiveTime(at.UTC())
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var existingFolder, existingState string
		err := tx.QueryRowContext(shielded, `
			SELECT folder_ext_id, server_state FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			pluginID, workspaceExtID, extMsgID).Scan(&existingFolder, &existingState)
		switch {
		case err == nil:
			if existingState == ServerStateDeleted {
				return nil
			}
			if folderExtID != "" && existingFolder != "" && existingFolder != folderExtID {
				return nil
			}
			_, err = tx.ExecContext(shielded, `
				UPDATE mail_archive_messages
				SET server_state = ?, server_deleted_at = ?, updated_at = ?
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ? AND server_state != ?`,
				ServerStateDeleted, deletedAt, deletedAt, pluginID, workspaceExtID, extMsgID, ServerStateDeleted)
			return err
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(shielded, `
				INSERT INTO mail_archive_messages(`+messageColumns+`)
				VALUES (?, ?, ?, ?, '', '', '', 0, '', ?, '', '', '', '', '', '', '', '', '[]', '{}', '[]', '', 0, 0, 0, 0, ?, ?, ?, ?)`,
				pluginID, workspaceExtID, extMsgID, folderExtID, deletedAt,
				ServerStateDeleted, deletedAt, deletedAt, deletedAt)
			return err
		default:
			return err
		}
	})
}

// folderRoleBatchSize bounds one SetFolderRole statement batch: the
// differing rowids are sought and updated in batches of at most this many
// rows, never as one unbounded folder-wide UPDATE.
const folderRoleBatchSize = 500

// SetFolderRole updates folder_role for archived messages in one folder
// whose role actually differs. It runs when a mail_folder conversation
// arrives after some of its messages were already archived (out-of-order
// metadata); repeated conversation upserts with an unchanged role rewrite
// no rows (and no updated_at), keeping folder refreshes cheap and free of
// archive churn. Indexed columns keep their values, so FTS content is
// unchanged.
//
// Differing rows are found through idx_mail_arch_folder_role with two
// separate range seeks (folder_role < target, then folder_role > target:
// SQLite cannot seek a != predicate), each returning at most
// folderRoleBatchSize rowids in index order. An unchanged folder costs two
// index probes regardless of retained history size; a genuine change
// updates only differing rows, batch by batch. Scope and folder equalities
// are byte-exact, so other accounts/folders (including the drafts folder
// and its rows) are never retargeted, and rows already carrying the target
// role keep their updated_at. All batches run in one transaction, so the
// role move is atomic with respect to concurrent archive writes.
func (s *Store) SetFolderRole(ctx context.Context, pluginID, workspaceExtID, folderExtID, folderRole string) error {
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		now := formatArchiveTime(s.nowUTC())
		for _, op := range []string{"<", ">"} {
			for {
				batch, err := queryFolderRoleBatchTx(shielded, tx, pluginID, workspaceExtID, folderExtID, folderRole, op)
				if err != nil {
					return err
				}
				if len(batch) == 0 {
					break
				}
				args := make([]any, 0, len(batch)+2)
				args = append(args, folderRole, now)
				for _, rowID := range batch {
					args = append(args, rowID)
				}
				if _, err := tx.ExecContext(shielded,
					`UPDATE mail_archive_messages SET folder_role = ?, updated_at = ? WHERE rowid IN (`+placeholders(len(batch))+`)`,
					args...); err != nil {
					return err
				}
				// Updated rows now carry the target role, so they leave the
				// range; a short batch means the range is drained.
				if len(batch) < folderRoleBatchSize {
					break
				}
			}
		}
		return nil
	})
}

// queryFolderRoleBatchTx returns at most folderRoleBatchSize rowids in the
// exact (plugin, workspace, folder) scope whose folder_role compares op
// ("<" or ">", internal constants only) to role, in covering-index order.
// idx_mail_arch_folder_role serves the scope equalities plus the role range
// as a seek (pinned by TestSetFolderRoleRangeQueryPlanUsesCoveringIndex).
func queryFolderRoleBatchTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, folderExtID, role, op string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT rowid FROM mail_archive_messages
		WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ? AND folder_role `+op+` ?
		ORDER BY folder_role ASC, rowid ASC LIMIT ?`,
		pluginID, workspaceExtID, folderExtID, role, folderRoleBatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var rowID int64
		if err := rows.Scan(&rowID); err != nil {
			return nil, err
		}
		out = append(out, rowID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// folderRetroScanMetaKey is the durable archive_meta key recording that the
// one-time retroactive folder scan for (plugin, workspace, folder) has
// completed successfully. The marker is independent of which rows happen to
// be archived: messages archived before the folder declaration (via
// mail_meta) do not suppress the scan, a failed scan leaves no marker so a
// retry resumes the missed rows (already-archived rows are skipped by the
// caller), and after success ordinary folder refreshes never re-scan — so
// trimmed rows are never resurrected and moved rows are never rehomed by a
// stale projection row.
func folderRetroScanMetaKey(pluginID, workspaceExtID, folderExtID string) string {
	encoded, _ := json.Marshal([]string{"mail_retro_folder_scan_done", pluginID, workspaceExtID, folderExtID})
	return string(encoded)
}

// HasFolderRetroScan reports whether the retroactive folder scan for this
// folder has completed successfully in a previous batch.
func (s *Store) HasFolderRetroScan(ctx context.Context, pluginID, workspaceExtID, folderExtID string) (bool, error) {
	var done bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var value string
		err := tx.QueryRowContext(shielded,
			`SELECT value FROM mail_archive_meta WHERE key = ?`,
			folderRetroScanMetaKey(pluginID, workspaceExtID, folderExtID)).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		done = value != ""
		return nil
	})
	if err != nil {
		return false, err
	}
	return done, nil
}

// MarkFolderRetroScan durably records successful completion of the
// retroactive folder scan. Callers invoke it only after every page of the
// scan has been processed without error.
func (s *Store) MarkFolderRetroScan(ctx context.Context, pluginID, workspaceExtID, folderExtID string) error {
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(shielded, `
			INSERT INTO mail_archive_meta(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			folderRetroScanMetaKey(pluginID, workspaceExtID, folderExtID), formatArchiveTime(s.nowUTC()))
		return err
	})
}

// ListLiveMessageIDsInFolder returns one bounded keyset page of live
// (server_state='live') message IDs in a folder, ascending by ext_msg_id
// strictly after afterID ("" starts at the beginning). Snapshot
// reconciliation pages through these IDs to mark omissions deleted without
// ever loading envelopes or scanning the whole folder at once; already
// deleted rows are excluded so replayed reconciliations rewrite nothing.
func (s *Store) ListLiveMessageIDsInFolder(ctx context.Context, pluginID, workspaceExtID, folderExtID, afterID string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	out := []string{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(shielded, `
			SELECT ext_msg_id FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ?
				AND server_state = ? AND ext_msg_id > ?
			ORDER BY ext_msg_id ASC LIMIT ?`,
			pluginID, workspaceExtID, folderExtID, ServerStateLive, afterID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func scanMessageRow(row interface{ Scan(dest ...any) error }) (Message, error) {
	var m Message
	var hasAttachments, isStarred, isUnread int64
	var attachmentsJSON string
	err := row.Scan(&m.PluginID, &m.WorkspaceExtID, &m.ExtMsgID, &m.FolderExtID, &m.FolderRole,
		&m.ThreadRootID, &m.InReplyTo, &m.SortKey, &m.SortKeyText, &m.SentAt, &m.SenderExtID,
		&m.SenderName, &m.SenderEmail, &m.Subject, &m.RecipientsText, &m.PlainFallback, &m.TextMD,
		&m.BodyHTMLSanitized, &m.BlockedImagesJSON, &m.MailMetaJSON, &attachmentsJSON,
		&m.AttachmentNames, &hasAttachments, &m.SizeBytes, &isStarred, &isUnread,
		&m.ServerState, &m.ServerDeletedAt, &m.ArchivedAt, &m.UpdatedAt)
	if err != nil {
		return m, err
	}
	m.HasAttachments = hasAttachments != 0
	m.IsStarred = isStarred != 0
	m.IsUnread = isUnread != 0
	m.Attachments = []AttachmentRef{}
	if strings.TrimSpace(attachmentsJSON) != "" {
		if err := json.Unmarshal([]byte(attachmentsJSON), &m.Attachments); err != nil {
			return m, fmt.Errorf("wsmailarchive: decode attachments_json for %s/%s: %w", m.PluginID, m.ExtMsgID, err)
		}
		if m.Attachments == nil {
			m.Attachments = []AttachmentRef{}
		}
		// Recover ContentIDs an older binary's trim dropped, from the mirror.
		m.Attachments = recoverInlineCIDs(m.MailMetaJSON, m.Attachments)
	}
	return m, nil
}

// GetMessage reads one envelope by its stable (plugin, workspace, message)
// identity, across folder moves.
func (s *Store) GetMessage(ctx context.Context, pluginID, workspaceExtID, extMsgID string) (Message, bool, error) {
	var out Message
	var found bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(shielded,
			`SELECT `+messageColumns+` FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			pluginID, workspaceExtID, extMsgID)
		m, err := scanMessageRow(row)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out, found = m, true
		return nil
	})
	if err != nil {
		return Message{}, false, err
	}
	return out, found, nil
}

// ListMessages returns one folder's envelopes newest-first (exact chat
// cursor text order), bounded to [1, 1000] rows (limit <= 0 means 100). An
// empty folderExtID lists every folder in the workspace scope.
func (s *Store) ListMessages(ctx context.Context, pluginID, workspaceExtID, folderExtID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	out := []Message{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(shielded,
			`SELECT `+messageColumns+` FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND (? = '' OR folder_ext_id = ?)
			ORDER BY sort_key_text DESC, ext_msg_id DESC LIMIT ?`,
			pluginID, workspaceExtID, folderExtID, folderExtID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return err
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
