// Package wsmailarchive owns the daemon's dedicated local Mail database.
package wsmailarchive

import "strings"

// Folder is the complete scope of a backfill cursor or an agent read grant.
//
// Identity contract: every identifier in this package (plugin, workspace,
// folder, message, draft, and backfill cursor values) is an opaque byte
// string stored and compared verbatim. A valid ID is any non-blank value
// (strings.TrimSpace(id) != ""), including one surrounded by spaces;
// surrounding whitespace is part of the identity, never stripped. Trimming
// a valid ID here would alias two distinct principals (for example an
// opted-in " folder" and a denied "folder") and widen grants or retarget
// deletes/trim. Non-ID fields (timestamps, JSON payloads, display text,
// digests) keep their own canonicalisation at their own sites.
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

// validID reports whether id is a usable opaque identifier: non-blank
// after trimming, with the original bytes preserved exactly.
func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func (o Owner) Valid() bool {
	return validID(o.PluginID) && validID(o.WorkspaceExtID) &&
		((o.ExtMsgID == "" && validID(o.DraftID)) ||
			(o.DraftID == "" && validID(o.ExtMsgID)))
}

const ChunkSize = 128 << 10

// Blob describes a committed payload. SizeBytes and SHA256 come from the
// stream, even when the sender provided expectations.
type Blob struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIME      string `json:"mime"`
}
