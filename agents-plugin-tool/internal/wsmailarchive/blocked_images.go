package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// BlockedImageURL resolves one blocked remote image of an exact owned
// message to the URL recorded at ingest in blocked_images_json.
//
// The query selects only that column for the exact
// (plugin_id, workspace_ext_id, ext_msg_id) row, so repeated remote-image
// loads never hydrate the message body or any other column, and no lock is
// held by the caller afterwards (the transaction ends before this returns).
// Ownership is the row identity itself: a missing row, a cross-owner row, a
// message with no matching image_id, a blank stored URL, and a malformed
// stored list all report found=false indistinguishably. Owner must name a
// message (ext_msg_id set, draft_id empty); a draft or blank identity is
// ErrInvalidOwner. imageID is matched byte-exact against the stored entry
// ids (the img-N ids minted by the mail HTML sanitizer); callers validate
// its shape before calling. JSON parsing happens after the transaction
// commits, outside the store lock.
func (s *Store) BlockedImageURL(ctx context.Context, owner Owner, imageID string) (string, bool, error) {
	if owner.DraftID != "" || !owner.Valid() {
		return "", false, ErrInvalidOwner
	}
	var raw string
	var rowFound bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(shielded,
			`SELECT blocked_images_json FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
			owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID)
		if err := row.Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		rowFound = true
		return nil
	})
	if err != nil {
		return "", false, err
	}
	if !rowFound {
		return "", false, nil
	}
	var entries []struct {
		ID          string `json:"id"`
		OriginalURL string `json:"original_url"`
	}
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return "", false, nil
	}
	for _, entry := range entries {
		if entry.ID != imageID {
			continue
		}
		url := strings.TrimSpace(entry.OriginalURL)
		if url == "" {
			return "", false, nil
		}
		return url, true, nil
	}
	return "", false, nil
}
