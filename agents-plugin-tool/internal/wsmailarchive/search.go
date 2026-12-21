package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidSearchCursor reports a search cursor that is not the canonical
// five-component ordering tuple (sort_key_text, ext_msg_id, plugin_id,
// workspace_ext_id, folder_ext_id).
var ErrInvalidSearchCursor = errors.New("wsmailarchive: invalid search cursor")

// SearchQuery scopes one FTS5 search over mail_archive_messages.
//
// Folders is the explicit grant set: callers serving agent queries pass the
// (plugin_id, workspace_ext_id, folder_ext_id) tuples the user opted in, and
// rows outside those tuples are filtered in SQL before LIMIT. A non-nil but
// empty Folders slice is a deny-all grant and matches nothing. A nil Folders
// slice means "no tuple restriction" and only the PluginID/WorkspaceExtID/
// FolderExtID filters apply; that form is for the trusted store owner (the
// human mailbox UI), never for agent queries, which must always pass an
// explicit grant set (deny empty grants).
//
// Query is plain search text: whitespace-separated words become quoted FTS5
// phrases joined by implicit AND, matching wschat's legacy FTS behaviour.
// An empty query matches nothing. Cursor is the opaque JSON five-tuple
// returned as SearchPage.NextCursor; "" starts at the newest hit.
type SearchQuery struct {
	Folders        []Folder
	PluginID       string
	WorkspaceExtID string
	FolderExtID    string
	Query          string
	Limit          int
	Cursor         string
}

// SearchPage is one bounded page of search hits plus the cursor that
// continues strictly after its last hit in canonical tuple order.
type SearchPage struct {
	Hits       []Message `json:"hits"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// CanonicalSortKeyText returns the exact chat cursor text for this message:
// the stored sort_key_text when present (it carries the adapter's full
// ordering text, including the seq component an INTEGER cannot represent),
// otherwise the same "%020d:%020d" synthesis wschat applies to legacy rows
// with ts_ms=<sort_key> and seq=0. Search ordering and cursors always use
// this value so archive hits sort and paginate identically to live rows.
func (m Message) CanonicalSortKeyText() string {
	if text := strings.TrimSpace(m.SortKeyText); text != "" {
		return text
	}
	return fmt.Sprintf("%020d:%020d", max(m.SortKey, 0), 0)
}

// effectiveSortKeySQL mirrors CanonicalSortKeyText in SQL so ordering and
// the cursor predicate compare the same value the cursor carries.
const effectiveSortKeySQL = `CASE WHEN m.sort_key_text <> '' THEN m.sort_key_text ELSE printf('%020d:%020d', max(m.sort_key, 0), 0) END`

// searchColumns mirrors messageColumns order (scanMessageRow's contract) but
// is m.-qualified for the FTS join and replaces body_html_sanitized with ”
// so a search never materialises the cold sanitized-HTML body: hits carry
// envelope metadata, plain fallback and text, and callers that need the
// full envelope re-read it by identity (GetMessage). Chunk rows are never
// selected by search.
const searchColumns = `m.plugin_id, m.workspace_ext_id, m.ext_msg_id, m.folder_ext_id, m.folder_role,
	m.thread_root_id, m.in_reply_to, m.sort_key, m.sort_key_text, m.sent_at, m.sender_ext_id,
	m.sender_name, m.sender_email, m.subject, m.recipients_text, m.plain_fallback, m.text_md,
	'', m.blocked_images_json, m.mail_meta_json, m.attachments_json,
	m.attachment_names, m.has_attachments, m.size_bytes, m.is_starred, m.is_unread,
	m.server_state, m.server_deleted_at, m.archived_at, m.updated_at`

// ftsMatchQuery quotes each whitespace-separated word as an FTS5 phrase,
// the same construction wschat uses for the legacy chat index, so one
// user query means the same thing on both stores.
func ftsMatchQuery(query string) string {
	words := strings.Fields(query)
	for i, word := range words {
		words[i] = `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

// cleanFolders normalises an explicit grant set: trims components, drops
// incomplete tuples, and de-duplicates while preserving order.
func cleanFolders(folders []Folder) []Folder {
	out := make([]Folder, 0, len(folders))
	seen := make(map[Folder]struct{}, len(folders))
	for _, f := range folders {
		f.PluginID = strings.TrimSpace(f.PluginID)
		f.WorkspaceExtID = strings.TrimSpace(f.WorkspaceExtID)
		f.FolderExtID = strings.TrimSpace(f.FolderExtID)
		if f.PluginID == "" || f.WorkspaceExtID == "" || f.FolderExtID == "" {
			continue
		}
		if _, dup := seen[f]; dup {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func parseSearchCursor(raw string) ([]string, error) {
	var values []any
	if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) != 5 {
		return nil, ErrInvalidSearchCursor
	}
	result := make([]string, 5)
	for i, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, ErrInvalidSearchCursor
		}
		result[i] = text
	}
	return result, nil
}

// Search runs one FTS5 MATCH over the archive (subject, sender name/email,
// recipients, plain body and attachment names), restricted in SQL — before
// LIMIT — to the query's grant tuples and filters. Both live and
// deleted-on-server rows are searchable (retention is the archive's
// purpose); local mail drafts live in mail_drafts and are never returned,
// and rows in a 'drafts' folder role are excluded. Hits are ordered by the
// canonical tuple (sort_key_text, ext_msg_id, plugin_id, workspace_ext_id,
// folder_ext_id) DESC and bounded to [1, maxListLimit] rows (limit <= 0
// means defaultListLimit); the (limit+1)-th row only decides NextCursor.
func (s *Store) Search(ctx context.Context, q SearchQuery) (SearchPage, error) {
	page := SearchPage{Hits: []Message{}}
	terms := ftsMatchQuery(q.Query)
	if terms == "" {
		return page, nil
	}
	var folders []Folder
	if q.Folders != nil {
		folders = cleanFolders(q.Folders)
		if len(folders) == 0 {
			// Deny empty grants: no SQL runs, no rows can leak.
			return page, nil
		}
	}
	var cursor []string
	if q.Cursor != "" {
		var err error
		cursor, err = parseSearchCursor(q.Cursor)
		if err != nil {
			return page, err
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	var sb strings.Builder
	sb.WriteString(`SELECT ` + searchColumns + ` FROM mail_archive_messages m
		JOIN mail_archive_fts ON mail_archive_fts.rowid = m.rowid
		WHERE mail_archive_fts MATCH ? AND m.folder_role <> 'drafts'`)
	args := []any{terms}
	if folders != nil {
		// One JSON parameter carries the whole grant set: an OR chain of
		// per-tuple ANDs exceeds SQLite's expression-depth limit (and, at
		// wider sets, its variable limit) long before a user can opt in to
		// a thousand folders. cleanFolders de-duplicated the tuples, so
		// EXISTS matches a granted row at most once and never widens the
		// grant set.
		grants := make([][]string, 0, len(folders))
		for _, folder := range folders {
			grants = append(grants, []string{folder.PluginID, folder.WorkspaceExtID, folder.FolderExtID})
		}
		grantsJSON, err := json.Marshal(grants)
		if err != nil {
			return page, err
		}
		sb.WriteString(` AND EXISTS (SELECT 1 FROM json_each(?) AS g WHERE json_extract(g.value, '$[0]') = m.plugin_id AND json_extract(g.value, '$[1]') = m.workspace_ext_id AND json_extract(g.value, '$[2]') = m.folder_ext_id)`)
		args = append(args, string(grantsJSON))
	}
	for _, filter := range []struct{ column, value string }{
		{"plugin_id", strings.TrimSpace(q.PluginID)},
		{"workspace_ext_id", strings.TrimSpace(q.WorkspaceExtID)},
		{"folder_ext_id", strings.TrimSpace(q.FolderExtID)},
	} {
		if filter.value != "" {
			sb.WriteString(" AND m." + filter.column + " = ?")
			args = append(args, filter.value)
		}
	}
	if cursor != nil {
		sb.WriteString(" AND (" + effectiveSortKeySQL + ", m.ext_msg_id, m.plugin_id, m.workspace_ext_id, m.folder_ext_id) < (?, ?, ?, ?, ?)")
		for _, value := range cursor {
			args = append(args, value)
		}
	}
	sb.WriteString(" ORDER BY " + effectiveSortKeySQL + " DESC, m.ext_msg_id DESC, m.plugin_id DESC, m.workspace_ext_id DESC, m.folder_ext_id DESC LIMIT ?")
	args = append(args, limit+1)

	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		page = SearchPage{Hits: []Message{}}
		rows, err := tx.QueryContext(shielded, sb.String(), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		hits := []Message{}
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return err
			}
			hits = append(hits, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(hits) > limit {
			hits = hits[:limit]
			last := hits[len(hits)-1]
			tuple, _ := json.Marshal([]string{
				last.CanonicalSortKeyText(), last.ExtMsgID,
				last.PluginID, last.WorkspaceExtID, last.FolderExtID,
			})
			page.NextCursor = string(tuple)
		}
		page.Hits = hits
		return nil
	})
	if err != nil {
		return SearchPage{Hits: []Message{}}, err
	}
	return page, nil
}
