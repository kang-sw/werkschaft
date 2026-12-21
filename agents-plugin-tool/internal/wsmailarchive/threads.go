package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Thread grouping, folder counts, and reply-source folder lookup over the
// local mail archive (Decision 2 of the mail-protocol ticket). This layer
// is archive-only: it depends on no adapter transport and on wschat only
// conceptually (the mail triage action shapes in triage.go mirror
// wschat/mail_protocol.go field-for-field without importing that package).
//
// Thread identity is deterministic and never subject-based:
//
//  1. A message with a stored thread_root_id belongs to that opaque root.
//  2. Otherwise the in_reply_to chain is walked (same plugin/workspace,
//     any folder, so multi-folder threads group together). Ingestion
//     already sets in_reply_to to the last mail_meta References entry
//     when no explicit parent was present; when that parent message is
//     not archived, earlier References entries are tried nearest-first.
//  3. A cycle resolves to the lexicographically smallest ID in the cycle
//     (the same answer from every starting message); a wholly missing
//     parent chain resolves to the nearest missing parent ID, and a
//     parentless message is its own root.
//
// Performance contract (bounded Go residency throughout):
//   - ListThreads groups explicit thread_root_id rows AND parentless/
//     no-References singleton rows directly in SQL (thread ID is the
//     stored root, else the message's own ID), aggregates, orders and
//     keyset-pages in SQL, and only then loads the representatives of
//     the returned page. Only linked fallback candidates (rows with
//     neither a root nor a provably empty parent set) are streamed — in
//     bounded batches — through the chain resolver into a TEMP mapping
//     table the same aggregate joins, so typical mail pays no resolver
//     calls and no per-message reads, and a large folder is never
//     copied, mapped, or sorted in Go.
//   - GetThreadMessages expands reverse chosen-parent edges from the
//     requested thread only (thread_resolver.go's member collector);
//     unrelated fallback rows are never loaded.
//   - Summaries never select body columns (plain_fallback, text_md,
//     body_html_sanitized, recipients, attachment lists).

var (
	// ErrInvalidThreadQuery rejects a thread/count/lookup query without an
	// exact plugin/workspace (and folder, where required) scope, an
	// unknown server_state/sort value, or an empty bulk selection.
	ErrInvalidThreadQuery = errors.New("wsmailarchive: invalid thread query")
	// ErrInvalidThreadCursor rejects a pagination cursor that is not the
	// canonical [sort_by, sort_dir, sort_value, thread_id] tuple for the
	// query's sort.
	ErrInvalidThreadCursor = errors.New("wsmailarchive: invalid thread cursor")
)

// ThreadQuery is one folder-scoped, filtered thread-list request. PluginID,
// WorkspaceExtID and FolderExtID are all required and compared byte-exact:
// summaries and detail never widen beyond the one named folder (thread
// root resolution may still walk parents archived in other folders).
//
// Filters are message-level predicates; thread summaries aggregate the
// matching messages and a thread appears only when at least one of its
// messages in this folder matches. Query is FTS free text (whitespace
// words are quoted phrases, as in Search); Sender and Subject are
// case-insensitive substrings (Sender covers sender name, email and ext
// ID). ServerState is "", "all" (default, retained deleted-on-server
// copies included), "live" or "deleted_on_server".
//
// AIAllowedOnly fail-closes inside the archive unless FolderAgentOptIn is
// also true: the archive stores no folder opt-in state, so the dashboard
// (which owns folder metadata) must assert the named folder's agent
// opt-in for this exact folder. AIAllowedOnly without the opt-in assertion
// returns an empty page; with it, the folder is the granted set and no
// further restriction applies. Without AIAllowedOnly the opt-in flag is
// ignored (the human mailbox view).
//
// SortBy is "date" (default; a thread's latest canonical sort key) or
// "size" (a thread's summed size_bytes); SortDir is "desc" (default) or
// "asc". Ties break on thread ID in the sort direction, so ordering is
// total and stable. Cursor is the opaque ThreadPage.NextCursor.
type ThreadQuery struct {
	PluginID         string `json:"plugin_id"`
	WorkspaceExtID   string `json:"workspace_ext_id"`
	FolderExtID      string `json:"folder_ext_id"`
	Query            string `json:"query,omitempty"`
	Sender           string `json:"sender,omitempty"`
	Subject          string `json:"subject,omitempty"`
	UnreadOnly       bool   `json:"unread_only,omitempty"`
	HasAttachment    bool   `json:"has_attachment,omitempty"`
	StarredOnly      bool   `json:"starred_only,omitempty"`
	AIAllowedOnly    bool   `json:"ai_allowed_only,omitempty"`
	FolderAgentOptIn bool   `json:"folder_agent_opt_in,omitempty"`
	ServerState      string `json:"server_state,omitempty"`
	SortBy           string `json:"sort_by,omitempty"`
	SortDir          string `json:"sort_dir,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Cursor           string `json:"cursor,omitempty"`
}

// ThreadSummary aggregates one thread's matching messages in the queried
// folder. Subject/Sender* describe the latest matching message (greatest
// canonical sort key, then message ID); LatestSentAt is the maximum
// sent_at among the matching messages.
type ThreadSummary struct {
	ThreadID          string `json:"thread_id"`
	MessageCount      int64  `json:"message_count"`
	UnreadCount       int64  `json:"unread_count"`
	TotalSizeBytes    int64  `json:"total_size_bytes"`
	HasAttachments    bool   `json:"has_attachments"`
	LatestSentAt      string `json:"latest_sent_at,omitempty"`
	LatestSortKeyText string `json:"latest_sort_key_text,omitempty"`
	Subject           string `json:"subject,omitempty"`
	SenderName        string `json:"sender_name,omitempty"`
	SenderEmail       string `json:"sender_email,omitempty"`
	SenderExtID       string `json:"sender_ext_id,omitempty"`
}

// ThreadPage is one bounded page of thread summaries plus the cursor that
// continues strictly after its last thread in the query's sort order.
type ThreadPage struct {
	Threads    []ThreadSummary `json:"threads"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

// FolderCounts is one folder's message counts plus the separate local
// draft count for the same plugin/workspace. DraftCount comes from a
// distinct SQL scope (mail_drafts), never from message rows: callers
// surface it only for the drafts-role folder (its messages, when any are
// archived in that folder, are counted in TotalCount like any folder).
// TotalCount/UnreadCount count every retained row in the folder,
// including deleted-on-server copies, matching the default
// server_state=all thread listing.
type FolderCounts struct {
	Folder      Folder `json:"folder"`
	TotalCount  int64  `json:"total_count"`
	UnreadCount int64  `json:"unread_count"`
	DraftCount  int64  `json:"draft_count"`
}

type normalizedThreadQuery struct {
	query     ThreadQuery
	sortBy    string // "date" | "size"
	sortDir   string // "asc" | "desc"
	limit     int
	denyAI    bool
	aiAllowed bool
}

func normalizeThreadQuery(q ThreadQuery, paged bool) (normalizedThreadQuery, error) {
	if !validID(q.PluginID) || !validID(q.WorkspaceExtID) || !validID(q.FolderExtID) {
		return normalizedThreadQuery{}, fmt.Errorf("%w: plugin_id, workspace_ext_id and folder_ext_id are required", ErrInvalidThreadQuery)
	}
	n := normalizedThreadQuery{query: q, sortBy: "date", sortDir: "desc", limit: defaultListLimit}
	switch q.ServerState {
	case "", "all", ServerStateLive, ServerStateDeleted:
	default:
		return normalizedThreadQuery{}, fmt.Errorf("%w: server_state %q must be all, %s or %s", ErrInvalidThreadQuery, q.ServerState, ServerStateLive, ServerStateDeleted)
	}
	if paged {
		if q.SortBy != "" {
			n.sortBy = q.SortBy
		}
		if n.sortBy != "date" && n.sortBy != "size" {
			return normalizedThreadQuery{}, fmt.Errorf("%w: sort_by %q must be date or size", ErrInvalidThreadQuery, q.SortBy)
		}
		if q.SortDir != "" {
			n.sortDir = q.SortDir
		}
		if n.sortDir != "asc" && n.sortDir != "desc" {
			return normalizedThreadQuery{}, fmt.Errorf("%w: sort_dir %q must be asc or desc", ErrInvalidThreadQuery, q.SortDir)
		}
		if q.Limit > 0 {
			n.limit = q.Limit
		}
		if n.limit > maxListLimit {
			n.limit = maxListLimit
		}
	}
	n.aiAllowed = q.AIAllowedOnly
	n.denyAI = q.AIAllowedOnly && !q.FolderAgentOptIn
	return n, nil
}

// threadCandidateWhere builds the message-level predicate shared by the
// summary aggregates, the representative lookup, and thread detail, so
// every layer sees exactly the same candidate set. The returned SQL uses
// alias m and, when Query is non-empty, requires the FTS join (already
// present in the caller's FROM clause when useFTS is true).
func threadCandidateWhere(q ThreadQuery) (where string, args []any, useFTS bool) {
	var sb strings.Builder
	sb.WriteString("m.plugin_id = ? AND m.workspace_ext_id = ? AND m.folder_ext_id = ?")
	args = append(args, q.PluginID, q.WorkspaceExtID, q.FolderExtID)
	terms := ""
	if strings.TrimSpace(q.Query) != "" {
		terms = ftsMatchQuery(q.Query)
	}
	if terms != "" {
		useFTS = true
		sb.WriteString(" AND mail_archive_fts MATCH ?")
		args = append(args, terms)
	}
	switch q.ServerState {
	case ServerStateLive, ServerStateDeleted:
		sb.WriteString(" AND m.server_state = ?")
		args = append(args, q.ServerState)
	}
	if q.UnreadOnly {
		sb.WriteString(" AND m.is_unread = 1")
	}
	if q.StarredOnly {
		sb.WriteString(" AND m.is_starred = 1")
	}
	if q.HasAttachment {
		sb.WriteString(" AND m.has_attachments = 1")
	}
	if q.Sender != "" {
		sb.WriteString(" AND (instr(lower(m.sender_name), lower(?)) > 0 OR instr(lower(m.sender_email), lower(?)) > 0 OR instr(lower(m.sender_ext_id), lower(?)) > 0)")
		args = append(args, q.Sender, q.Sender, q.Sender)
	}
	if q.Subject != "" {
		sb.WriteString(" AND instr(lower(m.subject), lower(?)) > 0")
		args = append(args, q.Subject)
	}
	return sb.String(), args, useFTS
}

func threadFromClause(useFTS bool) string {
	if useFTS {
		return "mail_archive_messages m JOIN mail_archive_fts ON mail_archive_fts.rowid = m.rowid"
	}
	return "mail_archive_messages m"
}

// sortValue is the primary ordering value of a summary under sortBy:
// the latest canonical sort key text for date, or the formatted total
// size for size (kept textual so cursors share one encoding).
func (s ThreadSummary) sortValue(sortBy string) string {
	if sortBy == "size" {
		return strconv.FormatInt(s.TotalSizeBytes, 10)
	}
	return s.LatestSortKeyText
}

type threadCursor struct {
	sortBy   string
	sortDir  string
	value    string
	threadID string
}

func parseThreadCursor(raw, sortBy, sortDir string) (threadCursor, error) {
	var values []any
	if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) != 4 {
		return threadCursor{}, ErrInvalidThreadCursor
	}
	parts := make([]string, 4)
	for i, value := range values {
		text, ok := value.(string)
		if !ok {
			return threadCursor{}, ErrInvalidThreadCursor
		}
		parts[i] = text
	}
	cursor := threadCursor{sortBy: parts[0], sortDir: parts[1], value: parts[2], threadID: parts[3]}
	if cursor.sortBy != sortBy || cursor.sortDir != sortDir || !validID(cursor.threadID) {
		return threadCursor{}, ErrInvalidThreadCursor
	}
	if sortBy == "size" {
		if _, err := strconv.ParseInt(cursor.value, 10, 64); err != nil {
			return threadCursor{}, ErrInvalidThreadCursor
		}
	} else if cursor.value == "" {
		return threadCursor{}, ErrInvalidThreadCursor
	}
	return cursor, nil
}

func encodeThreadCursor(sortBy, sortDir string, s ThreadSummary) string {
	encoded, _ := json.Marshal([]string{sortBy, sortDir, s.sortValue(sortBy), s.ThreadID})
	return string(encoded)
}

// threadIDExprSQL is the SQL thread identity of one candidate row:
// the stored root for explicit rows, the message's own ID for
// singletons, and the pre-resolved TEMP mapping for linked fallback
// rows. Mixing is exact: a fallback reply resolving to an explicit
// root (or to a singleton in this folder) lands in that thread's SQL
// group and merges by GROUP BY.
const threadIDExprSQL = `(CASE WHEN ` + threadExplicitSQL + ` THEN m.thread_root_id WHEN ` + threadSingletonSQL +
	` THEN m.ext_msg_id ELSE (SELECT fm.thread_id FROM ` + threadFallbackMapTable + ` fm WHERE fm.ext_msg_id = m.ext_msg_id) END)`

// ListThreads returns one bounded page of thread summaries for the exact
// folder scope and filters in q, ordered by the query's stable sort. The
// aggregate, ordering, keyset predicate and LIMIT all run in SQL; Go
// holds at most the returned page (plus one probe row) and one bounded
// batch of linked fallback candidates at a time.
func (s *Store) ListThreads(ctx context.Context, q ThreadQuery) (ThreadPage, error) {
	page := ThreadPage{Threads: []ThreadSummary{}}
	n, err := normalizeThreadQuery(q, true)
	if err != nil {
		return page, err
	}
	if n.denyAI {
		return page, nil
	}
	var cursor *threadCursor
	if q.Cursor != "" {
		parsed, err := parseThreadCursor(q.Cursor, n.sortBy, n.sortDir)
		if err != nil {
			return page, err
		}
		cursor = &parsed
	}
	where, args, useFTS := threadCandidateWhere(q)
	from := threadFromClause(useFTS)

	var pageSummaries []ThreadSummary
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		// Reset per-attempt outputs: withTx may replay fn on SQLITE_BUSY.
		page.NextCursor = ""
		pageSummaries = nil

		// Linked fallback candidates only: stream-resolve them into
		// the TEMP map the aggregate below joins. Typical folders
		// (explicit roots / singletons) stream zero rows here.
		if _, err := populateThreadFallbackMap(shielded, tx, q.PluginID, q.WorkspaceExtID, from, where, args); err != nil {
			return err
		}

		var sb strings.Builder
		queryArgs := append([]any{}, args...)
		sb.WriteString(`SELECT tid, message_count, unread_count, total_size, has_attachments, max_eff, max_sent FROM (
			SELECT ` + threadIDExprSQL + ` AS tid, COUNT(*) AS message_count,
				COALESCE(SUM(m.is_unread), 0) AS unread_count,
				COALESCE(SUM(m.size_bytes), 0) AS total_size,
				COALESCE(MAX(m.has_attachments), 0) AS has_attachments,
				MAX(` + effectiveSortKeySQL + `) AS max_eff, MAX(m.sent_at) AS max_sent
			FROM ` + from + ` WHERE ` + where + `
			GROUP BY tid
		) WHERE tid IS NOT NULL`)
		if cursor != nil {
			valueColumn := "max_eff"
			var valueArg any = cursor.value
			if n.sortBy == "size" {
				valueColumn = "total_size"
				sizeValue, _ := strconv.ParseInt(cursor.value, 10, 64)
				valueArg = sizeValue
			}
			op := "<"
			if n.sortDir == "asc" {
				op = ">"
			}
			sb.WriteString(" AND (" + valueColumn + " " + op + " ? OR (" + valueColumn + " = ? AND tid " + op + " ?))")
			queryArgs = append(queryArgs, valueArg, valueArg, cursor.threadID)
		}
		dir := "DESC"
		if n.sortDir == "asc" {
			dir = "ASC"
		}
		if n.sortBy == "size" {
			sb.WriteString(" ORDER BY total_size " + dir + ", tid " + dir)
		} else {
			sb.WriteString(" ORDER BY max_eff " + dir + ", tid " + dir)
		}
		sb.WriteString(" LIMIT ?")
		queryArgs = append(queryArgs, n.limit+1)

		rows, err := tx.QueryContext(shielded, sb.String(), queryArgs...)
		if err != nil {
			return err
		}
		var summaries []ThreadSummary
		for rows.Next() {
			var summary ThreadSummary
			var hasAttach int64
			if err := rows.Scan(&summary.ThreadID, &summary.MessageCount, &summary.UnreadCount,
				&summary.TotalSizeBytes, &hasAttach, &summary.LatestSortKeyText, &summary.LatestSentAt); err != nil {
				rows.Close()
				return err
			}
			summary.HasAttachments = hasAttach != 0
			summaries = append(summaries, summary)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}

		hasExtra := len(summaries) > n.limit
		if hasExtra {
			summaries = summaries[:n.limit]
		}
		for i := range summaries {
			if err := fillThreadRepresentative(shielded, tx, from, where, args, &summaries[i]); err != nil {
				return err
			}
		}
		pageSummaries = summaries
		if hasExtra && len(pageSummaries) > 0 {
			page.NextCursor = encodeThreadCursor(n.sortBy, n.sortDir, pageSummaries[len(pageSummaries)-1])
		}
		// The TEMP map is transaction-scoped scratch; drop it before
		// commit so no connection-local state outlives the query.
		_, _ = tx.ExecContext(shielded, `DROP TABLE IF EXISTS `+threadFallbackMapTable)
		return nil
	})
	if err != nil {
		return ThreadPage{Threads: []ThreadSummary{}}, err
	}
	page.Threads = pageSummaries
	if page.Threads == nil {
		page.Threads = []ThreadSummary{}
	}
	return page, nil
}

// fillThreadRepresentative loads the latest candidate message of one
// returned page thread — explicit rows for the root, the singleton row
// itself, and linked fallback rows mapped to it in the TEMP table —
// latest by (canonical sort key, message ID), matching the summary's
// Subject/Sender* contract.
func fillThreadRepresentative(ctx context.Context, tx *sql.Tx, from, where string, args []any, summary *ThreadSummary) error {
	repArgs := append(append([]any{}, args...), summary.ThreadID, summary.ThreadID, summary.ThreadID)
	var eff, repSentAt string
	err := tx.QueryRowContext(ctx,
		`SELECT `+effectiveSortKeySQL+`, m.sent_at, m.subject, m.sender_name, m.sender_email, m.sender_ext_id
		FROM `+from+` WHERE `+where+` AND (
			(`+threadExplicitSQL+` AND m.thread_root_id = ?)
			OR (`+threadSingletonSQL+` AND m.ext_msg_id = ?)
			OR EXISTS (SELECT 1 FROM `+threadFallbackMapTable+` fm WHERE fm.ext_msg_id = m.ext_msg_id AND fm.thread_id = ?)
		)
		ORDER BY `+effectiveSortKeySQL+` DESC, m.ext_msg_id DESC LIMIT 1`,
		repArgs...).Scan(&eff, &repSentAt, &summary.Subject, &summary.SenderName, &summary.SenderEmail, &summary.SenderExtID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// GetThreadMessages returns the full Message rows of one thread within
// the exact requested scope (same filters as ListThreads), oldest first
// by (canonical sort key, message ID) — conversation reading order,
// independent of the list sort. An unknown thread, or an AIAllowedOnly
// query without the folder opt-in assertion, returns an empty slice.
//
// Membership is expanded from the requested thread only: explicit
// thread_root_id rows, the thread's own seed node and its ancestors,
// and reverse chosen-parent edges for fallback replies anchored at any
// of those (including the virtual missing-parent root). Unrelated
// fallback rows in the folder are never loaded or resolved; full bodies
// are fetched solely for member messages matching the scope filters.
func (s *Store) GetThreadMessages(ctx context.Context, q ThreadQuery, threadID string) ([]Message, error) {
	if !validID(threadID) {
		return []Message{}, fmt.Errorf("%w: thread_id is required", ErrInvalidThreadQuery)
	}
	n, err := normalizeThreadQuery(q, false)
	if err != nil {
		return []Message{}, err
	}
	if n.denyAI {
		return []Message{}, nil
	}
	where, args, useFTS := threadCandidateWhere(q)
	from := threadFromClause(useFTS)

	out := []Message{}
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		out = []Message{}
		resolver := newThreadResolver(shielded, tx, q.PluginID, q.WorkspaceExtID)
		collector := newThreadMemberCollector(resolver, threadID)
		// Explicit members anywhere in the workspace seed the reverse
		// walk (their fallback descendants may live in this folder).
		if err := collector.seedExplicitMembers(threadID); err != nil {
			return err
		}
		// The thread's own message, when one carries this ID, plus its
		// ancestors: they share its root (itself, a cycle minimum, a
		// missing parent, or an explicit ancestor root). A root
		// message carrying no thread_root_id joins through this too.
		if err := collector.seedTargetNodes(); err != nil {
			return err
		}
		// Reverse chosen-parent expansion, virtual frontier included:
		// finds fallback descendants of every member and, for a
		// missing-parent root, the orphans naming it directly.
		if err := collector.expand(); err != nil {
			return err
		}

		memberIDs := make([]string, 0, len(collector.members))
		for id := range collector.members {
			memberIDs = append(memberIDs, id)
		}
		sort.Strings(memberIDs)
		for start := 0; start < len(memberIDs); start += folderRoleBatchSize {
			end := min(start+folderRoleBatchSize, len(memberIDs))
			batch := memberIDs[start:end]
			fetchArgs := append([]any{}, args...)
			for _, id := range batch {
				fetchArgs = append(fetchArgs, id)
			}
			rows, err := tx.QueryContext(shielded,
				`SELECT `+messageColumns+` FROM `+from+`
				WHERE `+where+` AND m.ext_msg_id IN (`+placeholders(len(batch))+`)`,
				fetchArgs...)
			if err != nil {
				return err
			}
			for rows.Next() {
				m, err := scanMessageRow(rows)
				if err != nil {
					rows.Close()
					return err
				}
				out = append(out, m)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		sort.Slice(out, func(i, j int) bool {
			a, b := out[i].CanonicalSortKeyText(), out[j].CanonicalSortKeyText()
			if a != b {
				return a < b
			}
			return out[i].ExtMsgID < out[j].ExtMsgID
		})
		return nil
	})
	if err != nil {
		return []Message{}, err
	}
	return out, nil
}

// FolderCounts returns the message/unread counts of one exact folder and,
// in a separate SQL scope, the local mail_drafts count of the same
// plugin/workspace. See FolderCounts for the surface contract.
func (s *Store) FolderCounts(ctx context.Context, folder Folder) (FolderCounts, error) {
	if !validID(folder.PluginID) || !validID(folder.WorkspaceExtID) || !validID(folder.FolderExtID) {
		return FolderCounts{}, fmt.Errorf("%w: plugin_id, workspace_ext_id and folder_ext_id are required", ErrInvalidThreadQuery)
	}
	counts := FolderCounts{Folder: folder}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*), COALESCE(SUM(is_unread), 0) FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ?`,
			folder.PluginID, folder.WorkspaceExtID, folder.FolderExtID).Scan(
			&counts.TotalCount, &counts.UnreadCount); err != nil {
			return err
		}
		return tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_drafts WHERE plugin_id = ? AND workspace_ext_id = ?`,
			folder.PluginID, folder.WorkspaceExtID).Scan(&counts.DraftCount)
	})
	if err != nil {
		return FolderCounts{}, err
	}
	return counts, nil
}
