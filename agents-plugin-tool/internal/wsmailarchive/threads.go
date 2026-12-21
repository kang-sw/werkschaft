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
// Performance contract: summaries never select body columns
// (plain_fallback, text_md, body_html_sanitized, recipients, attachment
// lists). Messages carrying thread_root_id are aggregated in SQL
// (GROUP BY the thread index); only thread_root_id='' candidates are
// walked in Go, through indexed point lookups cached per query so each
// distinct ancestor is fetched once however long shared chains are.
// Detail loads full Message rows for the single requested thread only.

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

// parseReferences decodes the mail_meta References value extracted in SQL
// (json_extract CAST AS TEXT): normally a JSON array of opaque IDs. A
// bare string (a single reference, or an RFC-style space-separated list)
// splits on whitespace; array scalars are stringified. Entries keep
// their stored order; blank entries drop.
func parseReferences(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var items []any
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return nil
		}
		out := make([]string, 0, len(items))
		for _, item := range items {
			if text, ok := item.(string); ok {
				if validID(text) {
					out = append(out, text)
				}
			}
		}
		return out
	}
	if unquoted, err := strconv.Unquote(raw); err == nil {
		raw = unquoted
	}
	var out []string
	for _, text := range strings.Fields(raw) {
		if validID(text) {
			out = append(out, text)
		}
	}
	return out
}

type threadNode struct {
	found        bool
	threadRootID string
	inReplyTo    string
	references   []string
}

// threadResolver walks in_reply_to chains inside one transaction. Node
// lookups are cached (found or not) and fully resolved roots are cached
// for every ID on a walked path, so a query touching many replies of one
// long chain pays one indexed point lookup per distinct ancestor.
type threadResolver struct {
	ctx            context.Context
	tx             *sql.Tx
	pluginID       string
	workspaceExtID string
	nodes          map[string]threadNode
	roots          map[string]string
}

func newThreadResolver(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string) *threadResolver {
	return &threadResolver{
		ctx: ctx, tx: tx, pluginID: pluginID, workspaceExtID: workspaceExtID,
		nodes: map[string]threadNode{}, roots: map[string]string{},
	}
}

const threadNodeColumns = `thread_root_id, in_reply_to,
	COALESCE(CAST(json_extract(mail_meta_json, '$.references') AS TEXT), '')`

func (r *threadResolver) node(extMsgID string) (threadNode, error) {
	if cached, ok := r.nodes[extMsgID]; ok {
		return cached, nil
	}
	node := threadNode{}
	var refsText string
	err := r.tx.QueryRowContext(r.ctx,
		`SELECT `+threadNodeColumns+` FROM mail_archive_messages
		WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
		r.pluginID, r.workspaceExtID, extMsgID).Scan(&node.threadRootID, &node.inReplyTo, &refsText)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		r.nodes[extMsgID] = node
		return node, nil
	case err != nil:
		return node, err
	}
	node.found = true
	node.references = parseReferences(refsText)
	r.nodes[extMsgID] = node
	return node, nil
}

// priorityParents lists a node's candidate parents nearest-first:
// in_reply_to, then References from last to first (the last entry is the
// immediate ancestor when in_reply_to was synthesized from it at ingest),
// de-duplicated byte-exact and excluding the node itself.
func priorityParents(node threadNode, selfID string) []string {
	var out []string
	seen := map[string]struct{}{}
	add := func(id string) {
		if !validID(id) || id == selfID {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	add(node.inReplyTo)
	for i := len(node.references) - 1; i >= 0; i-- {
		add(node.references[i])
	}
	return out
}

// resolve returns the thread root for startID (whose node the caller may
// already hold from a candidate scan). Every ID on the walked path is
// cached with the same root: the parent function is deterministic, and
// the cycle rule below gives cycle members and their feeders one answer.
func (r *threadResolver) resolve(startID string, start threadNode) (string, error) {
	if root, ok := r.roots[startID]; ok {
		return root, nil
	}
	var path []string
	index := map[string]int{}
	curID, cur := startID, start
	var root string
walk:
	for {
		switch {
		case validID(cur.threadRootID):
			root = cur.threadRootID
			break walk
		case indexOf(index, curID) >= 0:
			root = minID(path[index[curID]:])
			break walk
		}
		if cached, ok := r.roots[curID]; ok {
			root = cached
			break walk
		}
		index[curID] = len(path)
		path = append(path, curID)
		candidates := priorityParents(cur, curID)
		foundNext := false
		for _, candidate := range candidates {
			next, err := r.node(candidate)
			if err != nil {
				return "", err
			}
			if next.found {
				curID, cur, foundNext = candidate, next, true
				break
			}
		}
		if !foundNext {
			if len(candidates) > 0 {
				// Nearest missing parent is the root: siblings naming
				// the same missing parent group together.
				root = candidates[0]
			} else {
				root = curID
			}
			break walk
		}
	}
	for _, id := range path {
		r.roots[id] = root
	}
	return root, nil
}

func indexOf(index map[string]int, id string) int {
	if at, ok := index[id]; ok {
		return at
	}
	return -1
}

func minID(ids []string) string {
	min := ids[0]
	for _, id := range ids[1:] {
		if id < min {
			min = id
		}
	}
	return min
}

type threadAggregate struct {
	summary  ThreadSummary
	maxEff   string // greatest canonical sort key among candidate rows
	repEff   string // sort key of the representative (latest) slow row
	repExtID string
	fast     bool // has thread_root_id rows aggregated in SQL
}

func (a *threadAggregate) addSlow(eff, extID, sentAt, subject, senderName, senderEmail, senderExtID string, unread, size, hasAttach int64) {
	a.summary.MessageCount++
	a.summary.UnreadCount += unread
	a.summary.TotalSizeBytes += size
	if hasAttach != 0 {
		a.summary.HasAttachments = true
	}
	if eff > a.maxEff {
		a.maxEff = eff
	}
	if sentAt > a.summary.LatestSentAt {
		a.summary.LatestSentAt = sentAt
	}
	if eff > a.repEff || (eff == a.repEff && extID > a.repExtID) {
		a.repEff, a.repExtID = eff, extID
		a.summary.Subject = subject
		a.summary.SenderName = senderName
		a.summary.SenderEmail = senderEmail
		a.summary.SenderExtID = senderExtID
	}
}

func aggregateOf(aggregates map[string]*threadAggregate, root string) *threadAggregate {
	agg, ok := aggregates[root]
	if !ok {
		agg = &threadAggregate{summary: ThreadSummary{ThreadID: root}}
		aggregates[root] = agg
	}
	return agg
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

// compareThreadOrder orders two (sort value, thread ID) pairs in the
// query's direction: negative when a comes first. Size values compare
// numerically; date values compare as canonical sort-key text.
func compareThreadOrder(sortBy, sortDir, aValue, aID, bValue, bID string) int {
	cmp := 0
	if sortBy == "size" {
		ai, _ := strconv.ParseInt(aValue, 10, 64)
		bi, _ := strconv.ParseInt(bValue, 10, 64)
		switch {
		case ai < bi:
			cmp = -1
		case ai > bi:
			cmp = 1
		}
	} else {
		cmp = strings.Compare(aValue, bValue)
	}
	if cmp == 0 {
		cmp = strings.Compare(aID, bID)
	}
	if sortDir == "asc" {
		return cmp
	}
	return -cmp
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

// ListThreads returns one bounded page of thread summaries for the exact
// folder scope and filters in q, ordered by the query's stable sort. The
// summary scan reads only lightweight envelope columns; full bodies are
// loaded solely by GetThreadMessages for one thread.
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
	var aggregates map[string]*threadAggregate
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		// Reset per-attempt outputs: withTx may replay fn on SQLITE_BUSY.
		page.NextCursor = ""
		aggregates = map[string]*threadAggregate{}

		// Fast path: rows carrying thread_root_id aggregate in SQL.
		fastArgs := append([]any{}, args...)
		fastQuery := `SELECT m.thread_root_id, COUNT(*), COALESCE(SUM(m.is_unread), 0),
			COALESCE(SUM(m.size_bytes), 0), COALESCE(MAX(m.has_attachments), 0),
			MAX(` + effectiveSortKeySQL + `), MAX(m.sent_at)
			FROM ` + from + ` WHERE ` + where + ` AND m.thread_root_id <> ''
			GROUP BY m.thread_root_id`
		fastRows, err := tx.QueryContext(shielded, fastQuery, fastArgs...)
		if err != nil {
			return err
		}
		for fastRows.Next() {
			agg := &threadAggregate{fast: true}
			var hasAttach int64
			if err := fastRows.Scan(&agg.summary.ThreadID, &agg.summary.MessageCount,
				&agg.summary.UnreadCount, &agg.summary.TotalSizeBytes, &hasAttach,
				&agg.maxEff, &agg.summary.LatestSentAt); err != nil {
				fastRows.Close()
				return err
			}
			agg.summary.HasAttachments = hasAttach != 0
			aggregates[agg.summary.ThreadID] = agg
		}
		if err := fastRows.Err(); err != nil {
			fastRows.Close()
			return err
		}
		fastRows.Close()

		// Slow path: thread_root_id='' candidates resolve by chain walk.
		slowQuery := `SELECT m.ext_msg_id, m.in_reply_to,
			COALESCE(CAST(json_extract(m.mail_meta_json, '$.references') AS TEXT), ''),
			m.is_unread, m.size_bytes, m.has_attachments, ` + effectiveSortKeySQL + `,
			m.sent_at, m.subject, m.sender_name, m.sender_email, m.sender_ext_id
			FROM ` + from + ` WHERE ` + where + ` AND m.thread_root_id = ''`
		slowRows, err := tx.QueryContext(shielded, slowQuery, args...)
		if err != nil {
			return err
		}
		resolver := newThreadResolver(shielded, tx, q.PluginID, q.WorkspaceExtID)
		type slowRow struct {
			node                                                              threadNode
			extID, eff, sentAt, subject, senderName, senderEmail, senderExtID string
			unread, size, hasAttach                                           int64
		}
		var slows []slowRow
		for slowRows.Next() {
			var row slowRow
			var refsText string
			if err := slowRows.Scan(&row.extID, &row.node.inReplyTo, &refsText, &row.unread,
				&row.size, &row.hasAttach, &row.eff, &row.sentAt, &row.subject,
				&row.senderName, &row.senderEmail, &row.senderExtID); err != nil {
				slowRows.Close()
				return err
			}
			row.node.references = parseReferences(refsText)
			slows = append(slows, row)
		}
		if err := slowRows.Err(); err != nil {
			slowRows.Close()
			return err
		}
		slowRows.Close()
		for _, row := range slows {
			root, err := resolver.resolve(row.extID, row.node)
			if err != nil {
				return err
			}
			aggregateOf(aggregates, root).addSlow(row.eff, row.extID, row.sentAt,
				row.subject, row.senderName, row.senderEmail, row.senderExtID,
				row.unread, row.size, row.hasAttach)
		}

		// Merge aggregates, order totally, and cut the requested page.
		ordered := make([]*threadAggregate, 0, len(aggregates))
		for _, agg := range aggregates {
			agg.summary.LatestSortKeyText = agg.maxEff
			ordered = append(ordered, agg)
		}
		sort.Slice(ordered, func(i, j int) bool {
			a, b := ordered[i].summary, ordered[j].summary
			return compareThreadOrder(n.sortBy, n.sortDir,
				a.sortValue(n.sortBy), a.ThreadID, b.sortValue(n.sortBy), b.ThreadID) < 0
		})
		start := 0
		if cursor != nil {
			start = len(ordered)
			for i, agg := range ordered {
				sv := agg.summary.sortValue(n.sortBy)
				if compareThreadOrder(n.sortBy, n.sortDir, sv, agg.summary.ThreadID, cursor.value, cursor.threadID) > 0 {
					start = i
					break
				}
			}
		}
		end := min(start+n.limit, len(ordered))
		pageSummaries = make([]ThreadSummary, 0, end-start)
		for _, agg := range ordered[start:end] {
			if agg.fast {
				if err := fillFastRepresentative(shielded, tx, q, from, where, args, agg); err != nil {
					return err
				}
			}
			pageSummaries = append(pageSummaries, agg.summary)
		}
		if end < len(ordered) && len(pageSummaries) > 0 {
			page.NextCursor = encodeThreadCursor(n.sortBy, n.sortDir, pageSummaries[len(pageSummaries)-1])
		}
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

// fillFastRepresentative loads the latest fast-path (thread_root_id)
// candidate of one page thread and keeps whichever representative —
// fast or slow — is latest by (canonical sort key, message ID).
func fillFastRepresentative(ctx context.Context, tx *sql.Tx, q ThreadQuery, from, where string, args []any, agg *threadAggregate) error {
	repArgs := append(append([]any{}, args...), agg.summary.ThreadID)
	var eff, extID, sentAt, subject, senderName, senderEmail, senderExtID string
	err := tx.QueryRowContext(ctx,
		`SELECT `+effectiveSortKeySQL+`, m.ext_msg_id, m.sent_at, m.subject, m.sender_name, m.sender_email, m.sender_ext_id
		FROM `+from+` WHERE `+where+` AND m.thread_root_id = ?
		ORDER BY `+effectiveSortKeySQL+` DESC, m.ext_msg_id DESC LIMIT 1`,
		repArgs...).Scan(&eff, &extID, &sentAt, &subject, &senderName, &senderEmail, &senderExtID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if eff > agg.repEff || (eff == agg.repEff && extID > agg.repExtID) {
		agg.repEff, agg.repExtID = eff, extID
		agg.summary.Subject = subject
		agg.summary.SenderName = senderName
		agg.summary.SenderEmail = senderEmail
		agg.summary.SenderExtID = senderExtID
	}
	return nil
}

// GetThreadMessages returns the full Message rows of one thread within
// the exact requested scope (same filters as ListThreads), oldest first
// by (canonical sort key, message ID) — conversation reading order,
// independent of the list sort. An unknown thread, or an AIAllowedOnly
// query without the folder opt-in assertion, returns an empty slice.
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
		var ids []string

		fastArgs := append(append([]any{}, args...), threadID)
		fastRows, err := tx.QueryContext(shielded,
			`SELECT m.ext_msg_id FROM `+from+` WHERE `+where+` AND m.thread_root_id = ?`,
			fastArgs...)
		if err != nil {
			return err
		}
		for fastRows.Next() {
			var id string
			if err := fastRows.Scan(&id); err != nil {
				fastRows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := fastRows.Err(); err != nil {
			fastRows.Close()
			return err
		}
		fastRows.Close()

		slowRows, err := tx.QueryContext(shielded,
			`SELECT m.ext_msg_id, m.in_reply_to,
				COALESCE(CAST(json_extract(m.mail_meta_json, '$.references') AS TEXT), '')
			FROM `+from+` WHERE `+where+` AND m.thread_root_id = ''`, args...)
		if err != nil {
			return err
		}
		type slowRef struct {
			node  threadNode
			extID string
		}
		var slows []slowRef
		for slowRows.Next() {
			var row slowRef
			var refsText string
			if err := slowRows.Scan(&row.extID, &row.node.inReplyTo, &refsText); err != nil {
				slowRows.Close()
				return err
			}
			row.node.references = parseReferences(refsText)
			slows = append(slows, row)
		}
		if err := slowRows.Err(); err != nil {
			slowRows.Close()
			return err
		}
		slowRows.Close()
		resolver := newThreadResolver(shielded, tx, q.PluginID, q.WorkspaceExtID)
		for _, row := range slows {
			root, err := resolver.resolve(row.extID, row.node)
			if err != nil {
				return err
			}
			if root == threadID {
				ids = append(ids, row.extID)
			}
		}

		seen := map[string]struct{}{}
		unique := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
		for start := 0; start < len(unique); start += folderRoleBatchSize {
			end := min(start+folderRoleBatchSize, len(unique))
			batch := unique[start:end]
			fetchArgs := make([]any, 0, len(batch)+2)
			fetchArgs = append(fetchArgs, q.PluginID, q.WorkspaceExtID)
			for _, id := range batch {
				fetchArgs = append(fetchArgs, id)
			}
			rows, err := tx.QueryContext(shielded,
				`SELECT `+messageColumns+` FROM mail_archive_messages
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id IN (`+placeholders(len(batch))+`)`,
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
			rows.Close()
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

// SourceFoldersByReply is the narrow pre-draft authorization lookup: the
// distinct folders (sorted, de-duplicated) holding the source messages a
// reply draft references, found by indexed point/range seeks only — the
// exact in_reply_to message, the exact reply_thread_id message, and
// every folder holding messages whose stored thread_root_id equals
// reply_thread_id or the thread_root_id stored on either of those
// messages. It deliberately does not walk in_reply_to chains across
// folders (that reverse expansion has no index and would widen with
// scope size); callers performing per-folder agent opt-in checks must
// fail closed on an empty result and check every returned folder.
func (s *Store) SourceFoldersByReply(ctx context.Context, pluginID, workspaceExtID, inReplyTo, replyThreadID string) ([]Folder, error) {
	if !validID(pluginID) || !validID(workspaceExtID) {
		return []Folder{}, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidThreadQuery)
	}
	hasParent, hasThread := validID(inReplyTo), validID(replyThreadID)
	if !hasParent && !hasThread {
		return []Folder{}, fmt.Errorf("%w: in_reply_to or reply_thread_id is required", ErrInvalidThreadQuery)
	}
	out := []Folder{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		out = []Folder{}
		folders := map[string]Folder{}
		roots := map[string]struct{}{}
		addFolder := func(folderExtID string) {
			if !validID(folderExtID) {
				return
			}
			folders[folderExtID] = Folder{PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtID: folderExtID}
		}
		lookupMessage := func(extMsgID string) error {
			var folderExtID, threadRootID string
			err := tx.QueryRowContext(shielded,
				`SELECT folder_ext_id, thread_root_id FROM mail_archive_messages
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
				pluginID, workspaceExtID, extMsgID).Scan(&folderExtID, &threadRootID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			addFolder(folderExtID)
			if validID(threadRootID) {
				roots[threadRootID] = struct{}{}
			}
			return nil
		}
		if hasParent {
			if err := lookupMessage(inReplyTo); err != nil {
				return err
			}
		}
		if hasThread {
			roots[replyThreadID] = struct{}{}
			if err := lookupMessage(replyThreadID); err != nil {
				return err
			}
		}
		for root := range roots {
			rows, err := tx.QueryContext(shielded,
				`SELECT DISTINCT folder_ext_id FROM mail_archive_messages
				WHERE plugin_id = ? AND workspace_ext_id = ? AND thread_root_id = ?`,
				pluginID, workspaceExtID, root)
			if err != nil {
				return err
			}
			for rows.Next() {
				var folderExtID string
				if err := rows.Scan(&folderExtID); err != nil {
					rows.Close()
					return err
				}
				addFolder(folderExtID)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}
		for _, folder := range folders {
			out = append(out, folder)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].FolderExtID < out[j].FolderExtID })
		return nil
	})
	if err != nil {
		return []Folder{}, err
	}
	return out, nil
}
