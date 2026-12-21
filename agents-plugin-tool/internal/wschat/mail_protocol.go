package wschat

const (
	MethodMailMarkRead     = "mail/mark_read"
	MethodMailStar         = "mail/star"
	MethodMailMove         = "mail/move"
	MethodMailDelete       = "mail/delete"
	MethodMailSpam         = "mail/spam"
	MethodMailFolderCreate = "mail/folder_create"
	MethodMailFolderEmpty  = "mail/folder_empty"
)

// MailActionParams carries only the fields for the selected method.
// Explicit false is meaningful for each toggle and for soft deletion.
type MailActionParams struct {
	WorkspaceID       string   `json:"workspace_id"`
	FolderExtID       string   `json:"folder_ext_id,omitempty"`
	ExtMsgIDs         []string `json:"ext_msg_ids,omitempty"`
	Unread            *bool    `json:"unread,omitempty"`
	Starred           *bool    `json:"starred,omitempty"`
	TargetFolderExtID string   `json:"target_folder_ext_id,omitempty"`
	Permanent         *bool    `json:"permanent,omitempty"`
	IsSpam            *bool    `json:"is_spam,omitempty"`
	Name              string   `json:"name,omitempty"`
	ParentExtID       string   `json:"parent_ext_id,omitempty"`
}

// MailActionResult identifies a newly created folder or the server's
// destination for a move. Message IDs keep their identity across folders.
type MailActionResult struct {
	FolderExtID string `json:"folder_ext_id,omitempty"`
}

type BlockedImage struct {
	ID          string `json:"id"`
	OriginalURL string `json:"original_url"`
	Alt         string `json:"alt,omitempty"`
}

// PendingAIDiff is the proposed replacement against BaseRevision. Empty
// recipients must survive a round trip so removals remain visible.
type PendingAIDiff struct {
	BaseRevision     int64    `json:"base_revision"`
	SessionKey       string   `json:"session_key"`
	Summary          string   `json:"summary,omitempty"`
	ProposedTo       []string `json:"proposed_to"`
	ProposedCC       []string `json:"proposed_cc"`
	ProposedBCC      []string `json:"proposed_bcc"`
	ProposedSubject  string   `json:"proposed_subject"`
	ProposedBody     string   `json:"proposed_body"`
	RecipientChanged bool     `json:"recipient_changed"`
	CreatedAt        string   `json:"created_at"`
}
