package wschat

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	MethodMsgSend             = "msg/send"
	MethodMsgEdit             = "msg/edit"
	MethodMsgDelete           = "msg/delete"
	MethodMsgReact            = "msg/react"
	MethodMsgMarkRead         = "msg/mark_read"
	MethodUsersGet            = "users/get"
	MethodUsersSearch         = "users/search"
	MethodOrgTree             = "org/tree"
	MethodConversationMembers = "conversation/members"
	MethodConversationOpenDM  = "conversation/open_dm"
	MethodSearchRemote        = "search/remote"
)

// Runtime is the supervisor seam. Core RPCs retain the supervisor's dedup and
// lifecycle behavior rather than creating another transport or SQLite handle.
type Runtime interface {
	Call(context.Context, string, string, any, any) error
	Snapshot(string) (wsext.PluginSnapshot, bool)
	SyncNow(context.Context, string, string, ...string) error
	HistoryFetch(context.Context, string, wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error)
	BlobFetch(context.Context, string, string, string) (wsext.BlobFetchResult, error)
}

// ConversationTarget is shared by chat RPCs; workspace_id is additive in v1.
type ConversationTarget struct {
	WorkspaceID       string `json:"workspace_id,omitempty"`
	ConversationExtID string `json:"conversation_ext_id"`
}
type MessageTarget struct {
	ConversationTarget
	ExtMsgID string `json:"ext_msg_id"`
}
type OutboundAttachment struct {
	BlobID    string `json:"blob_id"`
	Path      string `json:"path"`
	Filename  string `json:"filename"`
	MIME      string `json:"mime"`
	SizeBytes int64  `json:"size_bytes"`
	// SHA256 is set only for streamed mail attachments (see
	// stageMailDraftAttachmentStreamed): the canonical archive identity the
	// adapter echoes back in its chat.message record. Legacy blob
	// attachments leave it empty.
	SHA256 string `json:"sha256,omitempty"`
	// streamStaged marks an attachment whose Path was staged by the host
	// itself for a mail_archive_stream adapter. It is unexported so no
	// caller-supplied SendParams can smuggle a raw filesystem path past
	// prepareSend's BlobID resolution.
	streamStaged bool
}
type SendParams struct {
	ConversationTarget
	ClientMsgID     string               `json:"client_msg_id"`
	TextMD          string               `json:"text_md"`
	ThreadRootID    string               `json:"thread_root_id,omitempty"`
	ThreadBroadcast bool                 `json:"thread_broadcast,omitempty"`
	ReplyToExtMsgID string               `json:"reply_to_ext_msg_id,omitempty"`
	Mentions        []Mention            `json:"mentions,omitempty"`
	Attachments     []OutboundAttachment `json:"attachments,omitempty"`
	MailMeta        *MailMeta            `json:"mail_meta,omitempty"`
}
type SendResult struct {
	ExtMsgID    string `json:"ext_msg_id"`
	TsMs        int64  `json:"ts_ms"`
	Seq         int64  `json:"seq"`
	SortKey     string `json:"sort_key,omitempty"`
	ClientMsgID string `json:"client_msg_id"`
}
type EditParams struct {
	MessageTarget
	TextMD   string    `json:"text_md"`
	Mentions []Mention `json:"mentions"`
}
type EditResult struct {
	ExtMsgID   string `json:"ext_msg_id"`
	EditedTsMs int64  `json:"edited_ts_ms"`
}
type DeleteResult struct {
	ExtMsgID    string `json:"ext_msg_id"`
	DeletedAtMs int64  `json:"deleted_at_ms"`
}
type ReactParams struct {
	MessageTarget
	Emoji  string `json:"emoji"`
	Action string `json:"action"`
}
type ReactResult struct {
	ExtMsgID  string     `json:"ext_msg_id"`
	Reactions []Reaction `json:"reactions"`
}
type MarkReadParams struct {
	ConversationTarget
	UpToExtMsgID string `json:"up_to_ext_msg_id"`
	UpToTsMs     int64  `json:"up_to_ts_ms"`
}
type MarkReadResult struct {
	LastReadExtMsgID   string `json:"last_read_ext_msg_id"`
	LastReadTsMs       int64  `json:"last_read_ts_ms"`
	UnreadCount        int64  `json:"unread_count"`
	UnreadMentionCount int64  `json:"unread_mention_count"`
}
type UsersGetParams struct {
	WorkspaceID string   `json:"workspace_id,omitempty"`
	ExtUserIDs  []string `json:"ext_user_ids"`
}

// UserProfile is an adapter record (workspace_id key), distinct from SQL views.
type UserProfile struct {
	WorkspaceID  string `json:"workspace_id"`
	ExtUserID    string `json:"ext_user_id"`
	DisplayName  string `json:"display_name"`
	Handle       string `json:"handle,omitempty"`
	Email        string `json:"email,omitempty"`
	Department   string `json:"department,omitempty"`
	Title        string `json:"title,omitempty"`
	OrgNodeExtID string `json:"org_node_ext_id,omitempty"`
	AvatarExtRef string `json:"avatar_ext_ref,omitempty"`
	AvatarBlobID string `json:"avatar_blob_id,omitempty"`
	IsBot        bool   `json:"is_bot"`
	IsSelf       bool   `json:"is_self"`
	RawMetaJSON  string `json:"raw_meta_json,omitempty"`
}
type UsersGetResult struct {
	Users      []UserProfile `json:"users"`
	MissingIDs []string      `json:"missing_ids"`
}
type UsersSearchParams struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	Query       string `json:"query"`
	Department  string `json:"department,omitempty"`
	Limit       int    `json:"limit"`
	Cursor      string `json:"cursor,omitempty"`
}
type UsersSearchResult struct {
	Users      []UserProfile `json:"users"`
	NextCursor *string       `json:"next_cursor"`
}
type OrgTreeParams struct {
	WorkspaceID      string `json:"workspace_id,omitempty"`
	RootOrgNodeExtID string `json:"root_org_node_ext_id,omitempty"`
	IncludeMembers   bool   `json:"include_members"`
}
type OrgNodeRecord struct {
	WorkspaceID        string `json:"workspace_id"`
	OrgNodeExtID       string `json:"org_node_ext_id"`
	ParentOrgNodeExtID string `json:"parent_org_node_ext_id,omitempty"`
	DisplayName        string `json:"display_name"`
	SortOrder          int64  `json:"sort_order"`
	MemberCount        int64  `json:"member_count"`
	LeaderExtUserID    string `json:"leader_ext_user_id,omitempty"`
	RawMetaJSON        string `json:"raw_meta_json,omitempty"`
}
type OrgTreeResult struct {
	Nodes    []OrgNodeRecord `json:"nodes"`
	Users    []UserProfile   `json:"users,omitempty"`
	Snapshot bool            `json:"snapshot"`
}
type MembersParams struct {
	ConversationTarget
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}
type Member struct {
	ExtUserID  string `json:"ext_user_id"`
	Role       string `json:"role"`
	JoinedAtMs int64  `json:"joined_at_ms"`
}
type MembersResult struct {
	Members    []Member      `json:"members"`
	Users      []UserProfile `json:"users,omitempty"`
	TotalCount int64         `json:"total_count"`
	NextCursor *string       `json:"next_cursor"`
}
type OpenDMParams struct {
	WorkspaceID string   `json:"workspace_id,omitempty"`
	ExtUserIDs  []string `json:"ext_user_ids"`
}
type ConversationRecord struct {
	WorkspaceID      string `json:"workspace_id"`
	ConvID           string `json:"conv_id"`
	Kind             string `json:"kind"`
	DisplayName      string `json:"display_name"`
	LastActivityTsMs int64  `json:"last_activity_ts_ms"`
	MemberCount      int64  `json:"member_count"`
}
type OpenDMResult struct {
	Conversation ConversationRecord `json:"conversation"`
}
type RemoteSearchParams struct {
	WorkspaceID       string `json:"workspace_id,omitempty"`
	ConversationExtID string `json:"conversation_ext_id,omitempty"`
	Query             string `json:"query"`
	Domain            string `json:"domain"`
	Limit             int    `json:"limit"`
	Cursor            string `json:"cursor,omitempty"`
}
type RemoteHit struct {
	WorkspaceID string         `json:"workspace_id"`
	ConvID      string         `json:"conv_id"`
	ExtMsgID    string         `json:"ext_msg_id"`
	TsMs        int64          `json:"ts_ms"`
	SenderExtID string         `json:"sender_ext_id,omitempty"`
	Snippet     string         `json:"snippet"`
	Message     map[string]any `json:"message,omitempty"`
}
type RemoteSearchResult struct {
	Hits       []RemoteHit `json:"hits"`
	NextCursor *string     `json:"next_cursor"`
}
