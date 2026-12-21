// Package wsmailarchive owns the daemon's dedicated local Mail database.
package wsmailarchive

import "strings"

// Folder is the complete scope of a backfill cursor or an agent read grant.
type Folder struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	FolderExtID    string `json:"folder_ext_id"`
}

// Owner identifies a message across folder moves, or a local draft.
// A digest identifies bytes. Only a reference held by this owner grants access.
type Owner struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	ExtMsgID       string `json:"ext_msg_id,omitempty"`
	DraftID        string `json:"draft_id,omitempty"`
}

func (o Owner) Valid() bool {
	return strings.TrimSpace(o.PluginID) != "" && strings.TrimSpace(o.WorkspaceExtID) != "" &&
		((o.ExtMsgID == "" && strings.TrimSpace(o.DraftID) != "") ||
			(o.DraftID == "" && strings.TrimSpace(o.ExtMsgID) != ""))
}

const ChunkSize = 128 << 10

// Blob describes a committed payload. SizeBytes and SHA256 come from the
// stream, even when the sender provided expectations.
type Blob struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIME      string `json:"mime"`
}
