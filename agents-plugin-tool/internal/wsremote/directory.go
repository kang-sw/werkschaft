package wsremote

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsattach"
	"sort"
	"time"
)

// SessionDirectoryProvider reads cached daemon metadata without filesystem or
// process work. Implementations must be safe for concurrent readers.
type SessionDirectoryProvider interface {
	ListSessions() []SessionDirectoryEntry
	GetSession(replyID string) (SessionDirectoryEntry, bool)
}

type SessionDirectoryEntry struct {
	SubagentCount       int          `json:"subagent_count,omitempty"`
	BackgroundTaskCount int          `json:"background_task_count,omitempty"`
	WorkspaceKey        string       `json:"workspace_key,omitempty"`
	WorkspaceName       string       `json:"workspace_name,omitempty"`
	WorktreeKey         string       `json:"worktree_key,omitempty"`
	IsRoot              bool         `json:"is_root,omitempty"`
	IsPlainFolder       bool         `json:"is_plain_folder,omitempty"`
	SessionReplyID      string       `json:"session_reply_id"`
	RemoteWakeable      bool         `json:"remote_wakeable"`
	SessionLabel        string       `json:"session_label"`
	DirName             string       `json:"dir_name"`
	BranchName          string       `json:"branch_name"`
	Harness             string       `json:"harness"`
	Hosted              bool         `json:"hosted"`
	BindingMode         BindingMode  `json:"binding_mode"`
	DeliveryMode        SessionClass `json:"delivery_mode"`
	TurnState           string       `json:"turn_state"`
	Status              string       `json:"status"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

func FilterRemoteSessions(entries []SessionDirectoryEntry) []SessionDirectoryEntry {
	out := make([]SessionDirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.BindingMode == RemoteBound {
			out = append(out, entry)
		}
	}
	return out
}

// DiffSessionDirectories compares entries by reply ID. UpdatedAt is activity metadata, not a change signal. Input order never causes
// spurious updates; output is sorted for deterministic snapshots and clients.
func DiffSessionDirectories(before, after []SessionDirectoryEntry) (upsert []SessionDirectoryEntry, remove []string) {
	return diffDirectoryEntries(before, after, sameSessionDirectoryEntry)
}

func diffDirectoryEntries(before, after []SessionDirectoryEntry, same func(SessionDirectoryEntry, SessionDirectoryEntry) bool) (upsert []SessionDirectoryEntry, remove []string) {
	old := make(map[string]SessionDirectoryEntry, len(before))
	for _, entry := range before {
		old[entry.SessionReplyID] = entry
	}
	upsert, remove = []SessionDirectoryEntry{}, []string{}
	for _, entry := range after {
		if prior, ok := old[entry.SessionReplyID]; !ok || !same(prior, entry) {
			upsert = append(upsert, entry)
		}
		delete(old, entry.SessionReplyID)
	}
	for id := range old {
		remove = append(remove, id)
	}
	sort.Slice(upsert, func(i, j int) bool { return upsert[i].SessionReplyID < upsert[j].SessionReplyID })
	sort.Strings(remove)
	return
}

type MessageEnvelope struct {
	Attachments    []wsattach.Descriptor `json:"attachments,omitempty"`
	V              int                   `json:"v"`
	Type           string                `json:"type"`
	EventID        string                `json:"event_id"`
	ConvID         string                `json:"conv_id"`
	ConvKind       ConversationKind      `json:"conv_kind"`
	SessionReplyID string                `json:"session_reply_id"`
	RoomTitle      string                `json:"room_title"`
	Sender         string                `json:"sender"`
	Members        string                `json:"members"`
	Text           string                `json:"text"`
	TS             string                `json:"ts"`
}

type PushSubscription struct {
	Endpoint        string          `json:"endpoint"`
	P256DH          string          `json:"p256dh"`
	Auth            string          `json:"auth"`
	VAPIDPublicKey  string          `json:"vapid_public_key"`
	VAPIDPrivateJWK json.RawMessage `json:"vapid_private_jwk"`
}

func (PushSubscription) String() string     { return "PushSubscription{credentials redacted}" }
func (p PushSubscription) GoString() string { return p.String() }

type PushSubscribeEnvelope struct {
	V    int              `json:"v"`
	Type string           `json:"type"`
	Push PushSubscription `json:"push"`
	TS   string           `json:"ts"`
}

func (PushSubscribeEnvelope) String() string     { return "PushSubscribeEnvelope{credentials redacted}" }
func (p PushSubscribeEnvelope) GoString() string { return p.String() }

type PushUnsubscribeEnvelope struct {
	V    int    `json:"v"`
	Type string `json:"type"`
	TS   string `json:"ts"`
}

type ReplyEnvelope struct {
	Attachments    []wsattach.Descriptor `json:"attachments,omitempty"`
	V              int                   `json:"v"`
	Type           string                `json:"type"`
	EventID        string                `json:"event_id"`
	ConvID         string                `json:"conv_id"`
	Handle         string                `json:"handle"`
	SessionReplyID string                `json:"session_reply_id"`
	Text           string                `json:"text"`
	TS             string                `json:"ts"`
	Seq            int64                 `json:"seq,omitempty"`
}

type ReceiptEnvelope struct {
	V              int    `json:"v"`
	Type           string `json:"type"`
	EventID        string `json:"event_id"`
	OrigEventID    string `json:"orig_event_id"`
	ConvID         string `json:"conv_id"`
	SessionReplyID string `json:"session_reply_id"`
	Status         string `json:"status"`
	Reason         string `json:"reason"`
	TS             string `json:"ts"`
	Seq            int64  `json:"seq,omitempty"`
}

type TurnStatusEnvelope struct {
	SubagentCount       *int   `json:"subagent_count,omitempty"`
	BackgroundTaskCount *int   `json:"background_task_count,omitempty"`
	V                   int    `json:"v"`
	Type                string `json:"type"`
	EventID             string `json:"event_id"`
	ConvID              string `json:"conv_id"`
	SessionReplyID      string `json:"session_reply_id"`
	Status              string `json:"status"`
	TS                  string `json:"ts"`
	Seq                 int64  `json:"seq,omitempty"`
}

type SystemNoticeEnvelope struct {
	V              int    `json:"v"`
	Type           string `json:"type"`
	EventID        string `json:"event_id"`
	ConvID         string `json:"conv_id"`
	SessionReplyID string `json:"session_reply_id"`
	Text           string `json:"text"`
	TS             string `json:"ts"`
	Seq            int64  `json:"seq,omitempty"`
}

type DirectorySnapshotEnvelope struct {
	V       int                     `json:"v"`
	Type    string                  `json:"type"`
	Entries []SessionDirectoryEntry `json:"entries"`
	TS      string                  `json:"ts"`
}

type DirectoryDeltaEnvelope struct {
	V      int                     `json:"v"`
	Type   string                  `json:"type"`
	Upsert []SessionDirectoryEntry `json:"upsert"`
	Remove []string                `json:"remove"`
	TS     string                  `json:"ts"`
}

// Compare every semantic field, including future comparable additions.
func sameSessionDirectoryEntry(a, b SessionDirectoryEntry) bool {
	a.UpdatedAt, b.UpdatedAt = time.Time{}, time.Time{}
	return a == b
}

// Mesh peers project identity and labels only. SubagentCount,
// BackgroundTaskCount and busy/idle TurnState are activity telemetry; stopped
// remains significant so lifecycle transitions still publish immediately.
func sameMeshDirectoryEntry(a, b SessionDirectoryEntry) bool {
	a.SubagentCount, b.SubagentCount = 0, 0
	a.BackgroundTaskCount, b.BackgroundTaskCount = 0, 0
	if a.TurnState == "busy" || a.TurnState == "idle" {
		a.TurnState = ""
	}
	if b.TurnState == "busy" || b.TurnState == "idle" {
		b.TurnState = ""
	}
	return sameSessionDirectoryEntry(a, b)
}

func diffMeshDirectories(before, after []SessionDirectoryEntry) (upsert []SessionDirectoryEntry, remove []string) {
	return diffDirectoryEntries(before, after, sameMeshDirectoryEntry)
}
