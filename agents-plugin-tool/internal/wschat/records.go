package wschat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
)

// RecordTypes returns fresh definitions of the five adapter-owned chat schemas.
func RecordTypes() []wsext.RecordTypeSpec {
	return []wsext.RecordTypeSpec{
		{Name: "chat.workspace", KeyFields: []string{"workspace_id"}, SnapshotScopeFields: []string{"workspace_id"}, Columns: []string{"display_name", "icon_ext_ref", "icon_blob_id", "raw_meta_json"}, IndexedFields: []string{"display_name"}},
		{Name: "chat.conversation", KeyFields: []string{"workspace_id", "conv_id"}, SnapshotScopeFields: []string{"workspace_id"}, Columns: []string{"kind", "display_name", "parent_ext_id", "folder_role", "topic", "is_archived", "is_muted", "is_pinned", "last_activity_ts_ms", "last_read_ext_msg_id", "last_read_ts_ms", "unread_count", "unread_mention_count", "member_count", "raw_meta_json"}, IndexedFields: []string{"display_name", "topic"}},
		{Name: "chat.message", KeyFields: []string{"workspace_id", "conv_id", "ext_msg_id"}, SnapshotScopeFields: []string{"workspace_id", "conv_id"}, Columns: []string{"client_msg_id", "ts_ms", "seq", "sort_key", "msg_kind", "sender_ext_id", "thread_root_id", "thread_broadcast", "reply_to_ext_msg_id", "reply_preview", "text_md", "plain_fallback", "ext_tags_json", "mentions", "reactions", "attachments", "read_receipt", "mail_meta", "edited_ts_ms", "deleted_at_ms", "raw_meta_json"}, IndexedFields: []string{"plain_fallback", "text_md"}},
		{Name: "chat.user", KeyFields: []string{"workspace_id", "ext_user_id"}, SnapshotScopeFields: []string{"workspace_id"}, Columns: []string{"display_name", "handle", "email", "department", "title", "org_node_ext_id", "avatar_ext_ref", "avatar_blob_id", "is_bot", "is_self", "raw_meta_json"}, IndexedFields: []string{"display_name", "handle", "email", "department", "title"}},
		{Name: "chat.org_node", KeyFields: []string{"workspace_id", "org_node_ext_id"}, SnapshotScopeFields: []string{"workspace_id"}, Columns: []string{"parent_org_node_ext_id", "display_name", "sort_order", "member_count", "leader_ext_user_id", "raw_meta_json"}, IndexedFields: []string{"display_name"}},
	}
}

type RecordIdentity struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
}

type Workspace struct {
	RecordIdentity
	DisplayName string `json:"display_name"`
	IconExtRef  string `json:"icon_ext_ref"`
	IconBlobID  string `json:"icon_blob_id"`
	RawMetaJSON string `json:"raw_meta_json"`
	Tombstone   bool   `json:"tombstone"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
}

type Conversation struct {
	LastMessagePreview    string `json:"last_message_preview,omitempty"`
	LastMessageSenderName string `json:"last_message_sender_name,omitempty"`
	LastMessageTSMS       int64  `json:"last_message_ts_ms,omitempty"`
	RecordIdentity
	ConversationExtID     string `json:"conversation_ext_id"`
	Kind                  string `json:"kind"`
	DisplayName           string `json:"display_name"`
	ParentExtID           string `json:"parent_ext_id"`
	FolderRole            string `json:"folder_role"`
	Topic                 string `json:"topic"`
	IsArchived            bool   `json:"is_archived"`
	IsMuted               bool   `json:"is_muted"`
	IsPinned              bool   `json:"is_pinned"`
	LastActivityTSMS      int64  `json:"last_activity_ts_ms"`
	LastReadExtMsgID      string `json:"last_read_ext_msg_id"`
	LastReadTSMS          int64  `json:"last_read_ts_ms"`
	UnreadCount           int64  `json:"unread_count"`
	UnreadMentionCount    int64  `json:"unread_mention_count"`
	MemberCount           int64  `json:"member_count"`
	RawMetaJSON           string `json:"raw_meta_json"`
	Tombstone             bool   `json:"tombstone"`
	UpdatedAtMS           int64  `json:"updated_at_ms"`
	AgentReadOptIn        bool   `json:"agent_read_opt_in"`
	AllowApprovalMode     bool   `json:"allow_approval_mode"`
	LocalLastReadExtMsgID string `json:"local_last_read_ext_msg_id"`
	LocalLastReadTSMS     int64  `json:"local_last_read_ts_ms"`
	PinnedLocal           bool   `json:"pinned_local"`
}

type Message struct {
	SenderDisplayName  string `json:"sender_display_name,omitempty"`
	SenderAvatarBlobID string `json:"sender_avatar_blob_id,omitempty"`
	// SenderAvatarExtRef is set only by Store.Messages.
	SenderAvatarExtRef string `json:"sender_avatar_ext_ref,omitempty"`
	SenderIsSelf       bool   `json:"sender_is_self,omitempty"`
	RecordIdentity
	ConversationExtID string        `json:"conversation_ext_id"`
	ExtMsgID          string        `json:"ext_msg_id"`
	ClientMsgID       string        `json:"client_msg_id"`
	DeliveryState     string        `json:"delivery_state"`
	DeliveryError     string        `json:"delivery_error"`
	TSMS              int64         `json:"ts_ms"`
	Seq               int64         `json:"seq"`
	SortKey           string        `json:"sort_key"`
	MsgKind           string        `json:"msg_kind"`
	SenderExtID       string        `json:"sender_ext_id"`
	ThreadRootID      string        `json:"thread_root_id"`
	ThreadBroadcast   bool          `json:"thread_broadcast"`
	ReplyToExtMsgID   string        `json:"reply_to_ext_msg_id"`
	ReplyPreview      *ReplyPreview `json:"reply_preview"`
	TextMD            string        `json:"text_md"`
	PlainFallback     string        `json:"plain_fallback"`
	ExtTagsJSON       string        `json:"ext_tags_json"`
	Mentions          []Mention     `json:"mentions"`
	Reactions         []Reaction    `json:"reactions"`
	Attachments       []Attachment  `json:"attachments"`
	AttachmentNames   string        `json:"attachment_names"`
	ReadReceipt       *ReadReceipt  `json:"read_receipt"`
	MailMeta          *MailMeta     `json:"mail_meta"`
	MailSubject       string        `json:"mail_subject"`
	EditedTSMS        int64         `json:"edited_ts_ms"`
	DeletedAtMS       int64         `json:"deleted_at_ms"`
	RawMetaJSON       string        `json:"raw_meta_json"`
	Tombstone         bool          `json:"tombstone"`
	// Archived marks a search hit served from the dedicated mail archive
	// (mail-archive.sqlite) rather than a live ext-cache row, e.g. mail
	// the server has since deleted. Content is the retained archive copy.
	Archived    bool  `json:"archived,omitempty"`
	UpdatedAtMS int64 `json:"updated_at_ms"`
}

type User struct {
	RecordIdentity
	ExtUserID    string `json:"ext_user_id"`
	DisplayName  string `json:"display_name"`
	Handle       string `json:"handle"`
	Email        string `json:"email"`
	Department   string `json:"department"`
	Title        string `json:"title"`
	OrgNodeExtID string `json:"org_node_ext_id"`
	AvatarExtRef string `json:"avatar_ext_ref"`
	AvatarBlobID string `json:"avatar_blob_id"`
	IsBot        bool   `json:"is_bot"`
	IsSelf       bool   `json:"is_self"`
	RawMetaJSON  string `json:"raw_meta_json"`
	Tombstone    bool   `json:"tombstone"`
	UpdatedAtMS  int64  `json:"updated_at_ms"`
}

type OrgNode struct {
	RecordIdentity
	OrgNodeExtID       string `json:"org_node_ext_id"`
	ParentOrgNodeExtID string `json:"parent_org_node_ext_id"`
	DisplayName        string `json:"display_name"`
	SortOrder          int64  `json:"sort_order"`
	MemberCount        int64  `json:"member_count"`
	LeaderExtUserID    string `json:"leader_ext_user_id"`
	RawMetaJSON        string `json:"raw_meta_json"`
	Tombstone          bool   `json:"tombstone"`
	UpdatedAtMS        int64  `json:"updated_at_ms"`
}

type ReplyPreview struct {
	SenderName string `json:"sender_name"`
	Snippet    string `json:"snippet"`
}

type Mention struct {
	ExtUserID   string `json:"ext_user_id"`
	DisplayName string `json:"display_name,omitempty"`
	Offset      *int   `json:"offset,omitempty"`
}

type Reaction struct {
	Emoji         string `json:"emoji"`
	Count         int64  `json:"count"`
	ReactedBySelf bool   `json:"reacted_by_self"`
}

type Attachment struct {
	ExtRef      string `json:"ext_ref"`
	Filename    string `json:"filename"`
	Mime        string `json:"mime"`
	SizeBytes   int64  `json:"size_bytes"`
	ThumbExtRef string `json:"thumb_ext_ref,omitempty"`
	BlobID      string `json:"blob_id,omitempty"`
	// SHA256 is the archive storage identity for streamed/cached payloads.
	// It is never an access credential on its own.
	SHA256    string `json:"sha256,omitempty"`
	ContentID string `json:"content_id,omitempty"`
	// ExternalLink marks an external large-file download link retained
	// verbatim (never fetched by the daemon).
	ExternalLink bool   `json:"external_link,omitempty"`
	URL          string `json:"url,omitempty"`
}

// UnmarshalJSON tolerates adapter/legacy forms without failing the row:
// a string external_link (the link itself, or a bool-like string) folds to
// the typed bool, and non-string content_id/external_url values are dropped
// rather than making pre-validation rows unreadable. URL resolution follows
// url > external_url > string external_link; marshaling stays canonical.
func (a *Attachment) UnmarshalJSON(data []byte) error {
	type Alias Attachment
	aux := struct {
		*Alias
		ContentID    json.RawMessage `json:"content_id,omitempty"`
		ExternalLink json.RawMessage `json:"external_link,omitempty"`
		ExternalURL  json.RawMessage `json:"external_url,omitempty"`
	}{Alias: (*Alias)(a)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	rawString := func(raw json.RawMessage) string {
		var s string
		if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}
	a.ContentID = rawString(aux.ContentID)
	externalURL := strings.TrimSpace(rawString(aux.ExternalURL))
	stringLink := ""
	a.ExternalLink = false
	if len(aux.ExternalLink) > 0 && string(aux.ExternalLink) != "null" {
		var b bool
		if err := json.Unmarshal(aux.ExternalLink, &b); err == nil {
			a.ExternalLink = b
		} else {
			var probe string
			if err := json.Unmarshal(aux.ExternalLink, &probe); err != nil {
				return fmt.Errorf("external_link must be a boolean or string")
			}
			trimmed := strings.TrimSpace(probe)
			a.ExternalLink = trimmed != "" && !strings.EqualFold(trimmed, "false")
			if trimmed != "" && !strings.EqualFold(trimmed, "true") && !strings.EqualFold(trimmed, "false") {
				stringLink = trimmed
			}
		}
	}
	if a.URL == "" {
		switch {
		case externalURL != "":
			a.URL = externalURL
		case stringLink != "" && validHTTPURL(stringLink):
			a.URL = stringLink
		}
	}
	return nil
}

type ReadReceipt struct {
	ReadCount    int64    `json:"read_count"`
	UnreadCount  int64    `json:"unread_count"`
	ReadByExtIDs []string `json:"read_by_ext_ids"`
}

type MailMeta struct {
	Subject       string   `json:"subject"`
	To            []string `json:"to"`
	CC            []string `json:"cc,omitempty"`
	BCC           []string `json:"bcc,omitempty"`
	InReplyTo     string   `json:"in_reply_to,omitempty"`
	IsStarred     bool     `json:"is_starred"`
	IsUnread      bool     `json:"is_unread,omitempty"`
	References    []string `json:"references,omitempty"`
	ReplyThreadID string   `json:"reply_thread_id,omitempty"`
	// BodyHTML is raw adapter HTML. It is never trusted as sanitized;
	// only a sanitizer may populate an archive's body_html_sanitized.
	BodyHTML string `json:"body_html,omitempty"`
}
