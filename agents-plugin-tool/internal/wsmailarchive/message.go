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
	ExtRef       string `json:"ext_ref,omitempty"`
	URL          string `json:"url,omitempty"`
	ExternalLink bool   `json:"external_link,omitempty"`
	BlobID       string `json:"blob_id,omitempty"`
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
	m.PluginID = strings.TrimSpace(m.PluginID)
	m.WorkspaceExtID = strings.TrimSpace(m.WorkspaceExtID)
	m.ExtMsgID = strings.TrimSpace(m.ExtMsgID)
	m.FolderExtID = strings.TrimSpace(m.FolderExtID)
	if !m.Owner().Valid() || m.FolderExtID == "" {
		return Message{}, fmt.Errorf("%w: plugin_id, workspace_ext_id, ext_msg_id and folder_ext_id are required", ErrInvalidMessage)
	}
	m.SortKeyText = strings.TrimSpace(m.SortKeyText)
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
	seenSHA := map[string]struct{}{}
	var totalSize int64
	names := make([]string, 0, len(m.Attachments))
	for _, ref := range m.Attachments {
		ref.Filename = strings.TrimSpace(ref.Filename)
		ref.MIME = strings.TrimSpace(ref.MIME)
		ref.ExtRef = strings.TrimSpace(ref.ExtRef)
		ref.URL = strings.TrimSpace(ref.URL)
		ref.BlobID = strings.TrimSpace(ref.BlobID)
		ref.SHA256 = strings.ToLower(strings.TrimSpace(ref.SHA256))
		if ref.SizeBytes < 0 {
			return Message{}, fmt.Errorf("%w: attachment %q has negative size_bytes", ErrInvalidMessage, ref.Filename)
		}
		if ref.SHA256 != "" {
			if !isSHA256Hex(ref.SHA256) {
				return Message{}, fmt.Errorf("%w: attachment %q has malformed sha256 %q", ErrInvalidMessage, ref.Filename, ref.SHA256)
			}
			if _, dup := seenSHA[ref.SHA256]; dup {
				continue
			}
			seenSHA[ref.SHA256] = struct{}{}
		}
		refs = append(refs, ref)
		totalSize += ref.SizeBytes
		if ref.Filename != "" {
			names = append(names, ref.Filename)
		}
	}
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
// SHA-256 must name a committed blob or the whole write rolls back
// (ErrMessageBlobMissing), so a visible envelope never retains an
// incomplete reference.
func (s *Store) PutMessage(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	attachmentsJSON, err := json.Marshal(m.Attachments)
	if err != nil {
		return fmt.Errorf("%w: marshal attachments: %v", ErrInvalidMessage, err)
	}
	serverState := ServerStateLive
	if m.ServerDeletedAt != "" {
		serverState = ServerStateDeleted
	}
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		now := formatArchiveTime(s.nowUTC())
		sentAt := strings.TrimSpace(m.SentAt)
		if sentAt == "" {
			sentAt = now
		}
		for _, ref := range m.Attachments {
			if ref.SHA256 == "" {
				continue
			}
			var exists int
			err := tx.QueryRowContext(shielded,
				`SELECT EXISTS(SELECT 1 FROM mail_blobs WHERE sha256 = ?)`, ref.SHA256).Scan(&exists)
			if err != nil {
				return err
			}
			if exists == 0 {
				return fmt.Errorf("%w: sha256 %s (attachment %q)", ErrMessageBlobMissing, ref.SHA256, ref.Filename)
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
		for _, ref := range m.Attachments {
			if ref.SHA256 == "" {
				continue
			}
			if _, err := tx.ExecContext(shielded,
				`INSERT INTO mail_message_blobs(plugin_id, workspace_ext_id, ext_msg_id, sha256) VALUES (?, ?, ?, ?)`,
				m.PluginID, m.WorkspaceExtID, m.ExtMsgID, ref.SHA256); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkMessageServerDeleted records a server-side absence (explicit
// tombstone, deleted_at_ms, or replace_snapshot sweep) without erasing the
// archived envelope: only server_state/server_deleted_at/updated_at change,
// so the payload and FTS content stay searchable. A message never archived
// gets a placeholder row (folderExtID may be empty) so a later out-of-order
// live upsert revives it in place.
func (s *Store) MarkMessageServerDeleted(ctx context.Context, pluginID, workspaceExtID, extMsgID, folderExtID string, at time.Time) error {
	pluginID = strings.TrimSpace(pluginID)
	workspaceExtID = strings.TrimSpace(workspaceExtID)
	extMsgID = strings.TrimSpace(extMsgID)
	folderExtID = strings.TrimSpace(folderExtID)
	if pluginID == "" || workspaceExtID == "" || extMsgID == "" {
		return fmt.Errorf("%w: plugin_id, workspace_ext_id and ext_msg_id are required", ErrInvalidMessage)
	}
	deletedAt := formatArchiveTime(at.UTC())
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(shielded, `
			UPDATE mail_archive_messages
			SET server_state = ?, server_deleted_at = ?, updated_at = ?
			WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			ServerStateDeleted, deletedAt, deletedAt, pluginID, workspaceExtID, extMsgID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		_, err = tx.ExecContext(shielded, `
			INSERT INTO mail_archive_messages(`+messageColumns+`)
			VALUES (?, ?, ?, ?, '', '', '', 0, '', ?, '', '', '', '', '', '', '', '', '[]', '{}', '[]', '', 0, 0, 0, 0, ?, ?, ?, ?)`,
			pluginID, workspaceExtID, extMsgID, folderExtID, deletedAt,
			ServerStateDeleted, deletedAt, deletedAt, deletedAt)
		return err
	})
}

// SetFolderRole updates folder_role for every archived message in one
// folder. It runs when a mail_folder conversation arrives after some of its
// messages were already archived (out-of-order metadata); indexed columns
// keep their values, so FTS content is unchanged.
func (s *Store) SetFolderRole(ctx context.Context, pluginID, workspaceExtID, folderExtID, folderRole string) error {
	return s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(shielded, `
			UPDATE mail_archive_messages SET folder_role = ?, updated_at = ?
			WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ?`,
			folderRole, formatArchiveTime(s.nowUTC()), pluginID, workspaceExtID, folderExtID)
		return err
	})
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
