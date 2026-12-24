package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Folder-scoped thread listing and detail over the local mail archive
// (Decision 2 of the mail-protocol ticket). Grouping is the archive's
// deterministic thread_root_id -> in_reply_to/references resolution; this
// layer only validates scope, asserts the folder agent opt-in for
// AI-allowed queries, and projects rows into a safe dashboard shape that
// never carries raw adapter HTML.

// MailThreadQuery is one folder-scoped thread request. PluginID,
// WorkspaceExtID and FolderExtID are required and byte-exact.
type MailThreadQuery struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	FolderExtID    string `json:"folder_ext_id"`
	Query          string `json:"query,omitempty"`
	Sender         string `json:"sender,omitempty"`
	To             string `json:"to,omitempty"`
	Cc             string `json:"cc,omitempty"`
	Participant    string `json:"participant,omitempty"`
	Subject        string `json:"subject,omitempty"`
	UnreadOnly     bool   `json:"unread_only,omitempty"`
	HasAttachment  bool   `json:"has_attachment,omitempty"`
	StarredOnly    bool   `json:"starred_only,omitempty"`
	AIAllowedOnly  bool   `json:"ai_allowed_only,omitempty"`
	ServerState    string `json:"server_state,omitempty"` // "", "all", "live", "deleted_on_server"
	SortBy         string `json:"sort_by,omitempty"`      // "", "date", "size"
	SortDir        string `json:"sort_dir,omitempty"`     // "", "asc", "desc"
	Limit          int    `json:"limit,omitempty"`
	Cursor         string `json:"cursor,omitempty"`
}

// MailThreadSummary aggregates one thread's matching messages in the
// queried folder (mirrors wsmailarchive.ThreadSummary plus its scope).
// LatestExtMsgID names the representative (ranked-latest) message,
// IsStarred is thread-any over the matching messages, and ServerState is
// "deleted_on_server" only when every matching message is deleted on
// the server, otherwise "live".
type MailThreadSummary struct {
	PluginID          string `json:"plugin_id"`
	WorkspaceExtID    string `json:"workspace_ext_id"`
	FolderExtID       string `json:"folder_ext_id"`
	ThreadID          string `json:"thread_id"`
	MessageCount      int64  `json:"message_count"`
	UnreadCount       int64  `json:"unread_count"`
	TotalSizeBytes    int64  `json:"total_size_bytes"`
	HasAttachments    bool   `json:"has_attachments"`
	IsStarred         bool   `json:"is_starred"`
	ServerState       string `json:"server_state"`
	LatestExtMsgID    string `json:"latest_ext_msg_id"`
	LatestSentAt      string `json:"latest_sent_at,omitempty"`
	LatestSortKeyText string `json:"latest_sort_key_text,omitempty"`
	Subject           string `json:"subject,omitempty"`
	SenderName        string `json:"sender_name,omitempty"`
	SenderEmail       string `json:"sender_email,omitempty"`
	SenderExtID       string `json:"sender_ext_id,omitempty"`
}

type MailThreadPage struct {
	Threads    []MailThreadSummary `json:"threads"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

// MailThreadMessage is the safe detail projection of one archived message.
// BodyHTMLSanitized is sanitizer output only; MailMeta never carries raw
// body_html (see archiveMailMeta) and IsStarred/IsUnread are the archive
// columns BulkTriage maintains, not the stale ingest-time payload flags.
type MailThreadMessage struct {
	PluginID          string         `json:"plugin_id"`
	WorkspaceExtID    string         `json:"workspace_ext_id"`
	FolderExtID       string         `json:"folder_ext_id"`
	FolderRole        string         `json:"folder_role,omitempty"`
	ExtMsgID          string         `json:"ext_msg_id"`
	ThreadRootID      string         `json:"thread_root_id"`
	InReplyTo         string         `json:"in_reply_to,omitempty"`
	SentAt            string         `json:"sent_at"`
	SortKeyText       string         `json:"sort_key_text"`
	SenderExtID       string         `json:"sender_ext_id,omitempty"`
	SenderName        string         `json:"sender_name,omitempty"`
	SenderEmail       string         `json:"sender_email,omitempty"`
	Subject           string         `json:"subject,omitempty"`
	Recipients        []string       `json:"recipients"`
	TextMD            string         `json:"text_md,omitempty"`
	PlainFallback     string         `json:"plain_fallback,omitempty"`
	BodyHTMLSanitized string         `json:"body_html_sanitized,omitempty"`
	BlockedImages     []BlockedImage `json:"blocked_images"`
	MailMeta          *MailMeta      `json:"mail_meta,omitempty"`
	Attachments       []Attachment   `json:"attachments"`
	AttachmentNames   string         `json:"attachment_names,omitempty"`
	HasAttachments    bool           `json:"has_attachments"`
	SizeBytes         int64          `json:"size_bytes"`
	IsStarred         bool           `json:"is_starred"`
	IsUnread          bool           `json:"is_unread"`
	ServerState       string         `json:"server_state"`
	ServerDeletedAt   string         `json:"server_deleted_at,omitempty"`
}

// MailThreadDetail is one thread's messages in conversation (oldest-first)
// order. An unknown thread yields an empty Messages slice, not an error.
type MailThreadDetail struct {
	ThreadID       string              `json:"thread_id"`
	PluginID       string              `json:"plugin_id"`
	WorkspaceExtID string              `json:"workspace_ext_id"`
	FolderExtID    string              `json:"folder_ext_id"`
	Messages       []MailThreadMessage `json:"messages"`
}

// mailFolderAgentOptIn reports the host-pref opt-in of one exact mail
// folder, fail-closed (missing folder, missing prefs row, tombstoned
// workspace or cache all read as false).
func (s *Service) mailFolderAgentOptIn(ctx context.Context, plugin, workspace, folder string) (bool, error) {
	if s.cache == nil {
		return false, nil
	}
	optIn := false
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT p.agent_read_opt_in FROM chat_conversation_host_prefs p JOIN chat_conversations r ON r.plugin_id=p.plugin_id AND r.workspace_ext_id=p.workspace_ext_id AND r.conversation_ext_id=p.conversation_ext_id AND r.kind='mail_folder' AND r.tombstone=0 WHERE p.plugin_id=? AND p.workspace_ext_id=? AND p.conversation_ext_id=? AND `+workspaceVisible,
			plugin, workspace, folder).Scan(&optIn)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return optIn, err
}

func (s *Service) mailThreadArchiveQuery(ctx context.Context, q MailThreadQuery) (wsmailarchive.ThreadQuery, error) {
	if !validMailID(q.PluginID) || !validMailID(q.WorkspaceExtID) || !validMailID(q.FolderExtID) {
		return wsmailarchive.ThreadQuery{}, invalid("plugin_id, workspace_ext_id and folder_ext_id are required")
	}
	switch q.ServerState {
	case "", "all", wsmailarchive.ServerStateLive, wsmailarchive.ServerStateDeleted:
	default:
		return wsmailarchive.ThreadQuery{}, invalid("invalid server_state")
	}
	switch q.SortBy {
	case "", "date", "size":
	default:
		return wsmailarchive.ThreadQuery{}, invalid("invalid sort_by")
	}
	switch q.SortDir {
	case "", "asc", "desc":
	default:
		return wsmailarchive.ThreadQuery{}, invalid("invalid sort_dir")
	}
	if err := wsext.ValidatePluginID(q.PluginID); err != nil {
		return wsmailarchive.ThreadQuery{}, invalid(err.Error())
	}
	if s.mailArchive == nil {
		return wsmailarchive.ThreadQuery{}, ErrMailArchiveUnavailable
	}
	tq := wsmailarchive.ThreadQuery{
		PluginID: q.PluginID, WorkspaceExtID: q.WorkspaceExtID, FolderExtID: q.FolderExtID,
		Query: q.Query, Sender: q.Sender,
		To: q.To, Cc: q.Cc, Participant: q.Participant,
		Subject:    q.Subject,
		UnreadOnly: q.UnreadOnly, HasAttachment: q.HasAttachment, StarredOnly: q.StarredOnly,
		AIAllowedOnly: q.AIAllowedOnly, ServerState: q.ServerState,
		SortBy: q.SortBy, SortDir: q.SortDir, Limit: q.Limit, Cursor: q.Cursor,
	}
	if q.AIAllowedOnly {
		optIn, err := s.mailFolderAgentOptIn(ctx, q.PluginID, q.WorkspaceExtID, q.FolderExtID)
		if err != nil {
			return wsmailarchive.ThreadQuery{}, err
		}
		tq.FolderAgentOptIn = optIn
	}
	return tq, nil
}

// MailThreads returns one bounded, filtered page of thread summaries for
// the exact folder in q. AIAllowedOnly asserts the folder's agent opt-in
// fail-closed: without it the archive returns an empty page.
func (s *Service) MailThreads(ctx context.Context, q MailThreadQuery) (MailThreadPage, error) {
	page := MailThreadPage{Threads: []MailThreadSummary{}}
	tq, err := s.mailThreadArchiveQuery(ctx, q)
	if err != nil {
		return page, err
	}
	archivePage, err := s.mailArchive.ListThreads(ctx, tq)
	if err != nil {
		return page, err
	}
	for _, t := range archivePage.Threads {
		page.Threads = append(page.Threads, MailThreadSummary{
			PluginID: q.PluginID, WorkspaceExtID: q.WorkspaceExtID, FolderExtID: q.FolderExtID,
			ThreadID: t.ThreadID, MessageCount: t.MessageCount, UnreadCount: t.UnreadCount,
			TotalSizeBytes: t.TotalSizeBytes, HasAttachments: t.HasAttachments,
			IsStarred: t.IsStarred, ServerState: t.ServerState, LatestExtMsgID: t.LatestExtMsgID,
			LatestSentAt: t.LatestSentAt, LatestSortKeyText: t.LatestSortKeyText,
			Subject: t.Subject, SenderName: t.SenderName, SenderEmail: t.SenderEmail, SenderExtID: t.SenderExtID,
		})
	}
	page.NextCursor = archivePage.NextCursor
	return page, nil
}

// MailThread returns the safe detail projection of one thread within the
// exact folder/filters of q, oldest first.
func (s *Service) MailThread(ctx context.Context, q MailThreadQuery, threadID string) (MailThreadDetail, error) {
	detail := MailThreadDetail{
		ThreadID: threadID, PluginID: q.PluginID, WorkspaceExtID: q.WorkspaceExtID, FolderExtID: q.FolderExtID,
		Messages: []MailThreadMessage{},
	}
	if !validMailID(threadID) {
		return detail, invalid("thread_id is required")
	}
	tq, err := s.mailThreadArchiveQuery(ctx, q)
	if err != nil {
		return detail, err
	}
	msgs, err := s.mailArchive.GetThreadMessages(ctx, tq, threadID)
	if err != nil {
		return detail, err
	}
	// Pre-sanitizer rows are sanitized on read inside
	// mailThreadMessageFromArchive; collect the pairs that newly produced
	// blocked images so they can be materialized in one transaction below.
	// Normal rows produce no candidate and trigger no write.
	type pendingPair struct {
		index int
		item  wsmailarchive.SanitizedPairMaterialization
	}
	var pending []pendingPair
	for _, m := range msgs {
		message, pair, materialize := mailThreadMessageFromArchive(m, threadID)
		if materialize {
			pending = append(pending, pendingPair{index: len(detail.Messages), item: pair})
		}
		detail.Messages = append(detail.Messages, message)
	}
	if len(pending) > 0 {
		items := make([]wsmailarchive.SanitizedPairMaterialization, len(pending))
		for i, p := range pending {
			items[i] = p.item
		}
		persisted, err := s.mailArchive.MaterializeSanitizedPairs(ctx, items)
		// A failed or lost-race materialization must not publish image
		// IDs the proxy cannot resolve (BlockedImageURL reads only the
		// stored list): drop those entries from the projection while
		// keeping the sanitized message itself readable. The inert
		// placeholders stay in the HTML; without a stored entry the
		// frontend offers no opt-in for them.
		for i, p := range pending {
			if err != nil || i >= len(persisted) || !persisted[i] {
				detail.Messages[p.index].BlockedImages = []BlockedImage{}
			}
		}
	}
	return detail, nil
}

func parseBlockedImages(raw string) []BlockedImage {
	out := []BlockedImage{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []BlockedImage{}
	}
	return out
}

// rawBodyHTMLFromMetaJSON extracts the retained raw body_html of a
// pre-sanitizer archive row. The value is only ever fed to
// SanitizeMailHTML; it never reaches a response.
func rawBodyHTMLFromMetaJSON(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var meta struct {
		BodyHTML string `json:"body_html"`
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return ""
	}
	return meta.BodyHTML
}

// mailThreadMessageFromArchive projects one archived row. The third
// return reports whether the on-read sanitizer fallback newly produced
// blocked images for a pre-sanitizer row; when it does, the second return
// carries the exact guarded materialization (expected stored
// mail_meta_json/blocked_images_json plus the sanitizer-produced pair) for
// the caller to persist in one transaction. It is the sole producer of
// candidates, built from the same sanitizer output that fills the
// projection, so persisting never re-runs the sanitizer.
func mailThreadMessageFromArchive(m wsmailarchive.Message, threadID string) (MailThreadMessage, wsmailarchive.SanitizedPairMaterialization, bool) {
	meta := archiveMailMeta(m)
	// Both ingest and legacy thread reads store only sanitizer output.
	// Raw HTML retained in older mail_meta_json is never projected.
	sanitized := m.BodyHTMLSanitized
	blocked := parseBlockedImages(m.BlockedImagesJSON)
	var pair wsmailarchive.SanitizedPairMaterialization
	materialize := false
	if sanitized == "" {
		if raw := rawBodyHTMLFromMetaJSON(m.MailMetaJSON); raw != "" {
			sanitized, blocked = SanitizeMailHTML(raw)
			if len(blocked) > 0 {
				if encoded, err := json.Marshal(blocked); err == nil {
					pair = wsmailarchive.SanitizedPairMaterialization{
						Owner:                     m.Owner(),
						ExpectedMailMetaJSON:      m.MailMetaJSON,
						ExpectedBlockedImagesJSON: m.BlockedImagesJSON,
						BodyHTMLSanitized:         sanitized,
						BlockedImagesJSON:         string(encoded),
					}
					materialize = true
				}
			}
		}
	}
	recipients := []string{}
	if meta != nil && len(meta.To) > 0 {
		recipients = meta.To
	} else if m.RecipientsText != "" {
		recipients = strings.Split(m.RecipientsText, ", ")
	}
	threadRoot := m.ThreadRootID
	if threadRoot == "" {
		threadRoot = threadID
	}
	subject := m.Subject
	if meta != nil && meta.Subject != "" {
		subject = meta.Subject
	}
	return MailThreadMessage{
		PluginID: m.PluginID, WorkspaceExtID: m.WorkspaceExtID,
		FolderExtID: m.FolderExtID, FolderRole: m.FolderRole,
		ExtMsgID: m.ExtMsgID, ThreadRootID: threadRoot, InReplyTo: m.InReplyTo,
		SentAt: m.SentAt, SortKeyText: m.CanonicalSortKeyText(),
		SenderExtID: m.SenderExtID, SenderName: m.SenderName, SenderEmail: m.SenderEmail,
		Subject: subject, Recipients: recipients,
		TextMD: m.TextMD, PlainFallback: m.PlainFallback,
		BodyHTMLSanitized: sanitized,
		BlockedImages:     blocked,
		MailMeta:          meta,
		Attachments:       archiveAttachments(m),
		AttachmentNames:   m.AttachmentNames,
		HasAttachments:    m.HasAttachments,
		SizeBytes:         m.SizeBytes,
		IsStarred:         m.IsStarred,
		IsUnread:          m.IsUnread,
		ServerState:       m.ServerState,
		ServerDeletedAt:   m.ServerDeletedAt,
	}, pair, materialize
}
