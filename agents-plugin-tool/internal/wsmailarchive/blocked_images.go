package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// BlockedImageURL resolves one blocked remote image of an exact owned
// message to the URL recorded in blocked_images_json by the sanitizer.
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

// SanitizedPairMaterialization is one guarded materialization of a
// sanitizer-produced (body_html_sanitized, blocked_images_json) pair for a
// pre-sanitizer row whose raw HTML survives only in mail_meta_json. The
// Expected fields are the exact stored mail_meta_json and
// blocked_images_json the caller read; the update applies only while both
// still match and body_html_sanitized is still empty, so a stale read can
// never overwrite a newer row. Owner must name a message (ext_msg_id set,
// draft_id empty), exactly as for BlockedImageURL.
type SanitizedPairMaterialization struct {
	Owner                     Owner
	ExpectedMailMetaJSON      string
	ExpectedBlockedImagesJSON string
	BodyHTMLSanitized         string
	BlockedImagesJSON         string
}

// MaterializeSanitizedPairs persists each sanitizer-produced pair in one
// transaction: one guarded UPDATE per item, setting only body_html_sanitized
// and blocked_images_json (mail_meta_json, updated_at, and every other
// column -- hence FTS, size, and ownership -- are untouched). It returns a
// slice aligned with items reporting whether each row was actually updated;
// a missing/cross-owner row or a row changed since the caller's read
// reports false rather than overwriting newer data. The caller does all
// sanitization before calling, so no work is repeated under the store lock.
// On error nothing is committed and the returned slice is nil.
func (s *Store) MaterializeSanitizedPairs(ctx context.Context, items []SanitizedPairMaterialization) ([]bool, error) {
	persisted := make([]bool, len(items))
	if len(items) == 0 {
		return persisted, nil
	}
	for _, item := range items {
		if item.Owner.DraftID != "" || !item.Owner.Valid() {
			return nil, ErrInvalidOwner
		}
		if !json.Valid([]byte(item.BlockedImagesJSON)) {
			return nil, fmt.Errorf("%w: blocked_images_json must be valid JSON", ErrInvalidMessage)
		}
	}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		// withTx replays fn on SQLITE_BUSY; reset so a replayed attempt
		// never reports rows an earlier rolled-back attempt touched.
		for i := range persisted {
			persisted[i] = false
		}
		for i, item := range items {
			res, err := tx.ExecContext(shielded,
				`UPDATE mail_archive_messages
				SET body_html_sanitized = ?, blocked_images_json = ?
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?
				  AND body_html_sanitized = '' AND mail_meta_json = ? AND blocked_images_json = ?`,
				item.BodyHTMLSanitized, item.BlockedImagesJSON,
				item.Owner.PluginID, item.Owner.WorkspaceExtID, item.Owner.ExtMsgID,
				item.ExpectedMailMetaJSON, item.ExpectedBlockedImagesJSON)
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			persisted[i] = affected == 1
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return persisted, nil
}
