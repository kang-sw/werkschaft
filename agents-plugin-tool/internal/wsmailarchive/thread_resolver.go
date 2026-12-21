package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Fallback thread resolution over in_reply_to / References edges (the
// thread_root_id='' rows), shared by the thread list, thread detail and
// the reply-source folder lookup. Explicit thread_root_id rows and
// parentless singleton rows never reach this resolver in bulk: the
// folder-scoped thread list streams only its own linked fallback
// candidates through populateThreadFallbackMap (bounded batches) and
// then selects members in SQL via threadIDExprSQL, while the
// single-thread and reply-source lookups resolve membership with the
// targeted traversal in thread_membership.go (indexed explicit probes
// plus a reverse mention search that materializes only accepted
// members). Membership therefore never builds a workspace-wide map in
// Go or in a TEMP table for a scoped read.
//
// Resolution semantics (unchanged from the original chain walk):
//  1. a node with a valid stored thread_root_id resolves to it;
//  2. otherwise the first priority parent that exists in scope is
//     followed (in_reply_to, then References last-to-first);
//  3. a cycle resolves to the lexicographically smallest ID in it;
//  4. no existing parent resolves to the nearest candidate parent ID,
//     and a parentless node resolves to itself.
//
// Resolver caches are bounded: at the limit they are cleared wholesale
// (correctness never depends on cache residency, only speed does).

const threadResolverCacheLimit = 1024

// SQL predicates over alias m, mirroring the resolver's classification.
// A row is explicit when it carries a non-blank thread_root_id, a
// singleton when it carries neither a root, a parent, nor any References
// text the Go parser could turn into a parent (the SQL test is
// conservative: anything it cannot prove empty joins the linked set and
// the Go resolver makes the final call), and linked otherwise.
const (
	threadRefsTextSQL  = `COALESCE(CAST(json_extract(m.mail_meta_json, '$.references') AS TEXT), '')`
	threadExplicitSQL  = `trim(m.thread_root_id) <> ''`
	threadSingletonSQL = `(trim(m.thread_root_id) = '' AND m.in_reply_to = '' AND trim(` + threadRefsTextSQL + `) IN ('', '[]'))`
	threadLinkedSQL    = `(trim(m.thread_root_id) = '' AND NOT ` + threadSingletonSQL + `)`
)

// threadFallbackMapTable is the connection-local TEMP mapping used by
// ListThreads: ext_msg_id -> resolved thread ID for linked fallback
// candidates only. It lives and dies inside one store transaction on the
// single archive connection; it is never part of the durable v1 schema.
// Every reference is qualified with the temp schema (`temp.`) so a
// durable table that happens to share this name is never dropped,
// created over, joined against, or inserted into by accident.
const threadFallbackMapTable = "temp.mail_thread_fallback_map"

// threadFallbackBatchSize bounds one streamed batch of linked fallback
// candidates (and one temp-map insert chunk) in every caller.
const threadFallbackBatchSize = 256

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
	folderExtID  string
	threadRootID string
	inReplyTo    string
	references   []string
}

// threadResolver walks in_reply_to chains inside one transaction. Node
// lookups are cached (found or not) and fully resolved roots are cached
// for every ID on a walked path, so a query touching many replies of one
// long chain pays one indexed point lookup per distinct ancestor. Both
// caches are bounded (cleared wholesale at threadResolverCacheLimit).
type threadResolver struct {
	ctx            context.Context
	tx             *sql.Tx
	pluginID       string
	workspaceExtID string
	nodes          map[string]threadNode
	roots          map[string]string
	// nodeLookups counts point lookups actually issued to SQL (cache
	// misses). Tests use it to prove a scoped lookup pays no per-row
	// SQL for unrelated retained history.
	nodeLookups int
}

func newThreadResolver(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string) *threadResolver {
	return &threadResolver{
		ctx: ctx, tx: tx, pluginID: pluginID, workspaceExtID: workspaceExtID,
		nodes: map[string]threadNode{}, roots: map[string]string{},
	}
}

func (r *threadResolver) cacheNode(id string, node threadNode) {
	if len(r.nodes) >= threadResolverCacheLimit {
		clear(r.nodes)
	}
	r.nodes[id] = node
}

func (r *threadResolver) cacheRoot(id, root string) {
	if len(r.roots) >= threadResolverCacheLimit {
		clear(r.roots)
	}
	r.roots[id] = root
}

func (r *threadResolver) node(extMsgID string) (threadNode, error) {
	if cached, ok := r.nodes[extMsgID]; ok {
		return cached, nil
	}
	node := threadNode{}
	var refsText string
	r.nodeLookups++
	err := r.tx.QueryRowContext(r.ctx,
		`SELECT m.folder_ext_id, m.thread_root_id, m.in_reply_to,
			`+threadRefsTextSQL+`
		FROM mail_archive_messages m
		WHERE m.plugin_id = ? AND m.workspace_ext_id = ? AND m.ext_msg_id = ?`,
		r.pluginID, r.workspaceExtID, extMsgID).Scan(&node.folderExtID, &node.threadRootID, &node.inReplyTo, &refsText)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		r.cacheNode(extMsgID, node)
		return node, nil
	case err != nil:
		return node, err
	}
	node.found = true
	node.references = parseReferences(refsText)
	r.cacheNode(extMsgID, node)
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

// threadPathNode is one existing message visited by a chain walk, in
// walk order. Every visited node shares the walk's resolved root, so
// a targeted membership lookup may accept the whole path at once
// (including folders) without re-probing those rows.
type threadPathNode struct {
	id   string
	node threadNode
}

// walk follows chosen parents from startID, shortcutting through the
// resolved-root cache, and caches the root for every node on the walked
// path once it is known.
func (r *threadResolver) walk(startID string, start threadNode) (string, error) {
	root, _, err := r.walkPath(startID, start)
	return root, err
}

// walkPath is walk plus the visited existing nodes. The visited slice
// ends at the terminal node (explicit root, missing-parent node,
// parentless node, the cached node that short-circuited the walk, or
// the last cycle node reached before the repeat was detected); cycle
// members are each visited exactly once before the repeat.
func (r *threadResolver) walkPath(startID string, start threadNode) (string, []threadPathNode, error) {
	if root, ok := r.roots[startID]; ok {
		return root, []threadPathNode{{id: startID, node: start}}, nil
	}
	var path []string
	var visited []threadPathNode
	index := map[string]int{}
	curID, cur := startID, start
	var root string
walk:
	for {
		switch {
		case validID(cur.threadRootID):
			root = cur.threadRootID
			path = append(path, curID)
			visited = append(visited, threadPathNode{id: curID, node: cur})
			break walk
		case indexOf(index, curID) >= 0:
			root = minID(path[index[curID]:])
			break walk
		}
		if cached, ok := r.roots[curID]; ok {
			root = cached
			visited = append(visited, threadPathNode{id: curID, node: cur})
			break walk
		}
		index[curID] = len(path)
		path = append(path, curID)
		visited = append(visited, threadPathNode{id: curID, node: cur})
		candidates := priorityParents(cur, curID)
		foundNext := false
		for _, candidate := range candidates {
			next, err := r.node(candidate)
			if err != nil {
				return "", nil, err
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
		r.cacheRoot(id, root)
	}
	return root, visited, nil
}

// resolve returns the thread root for startID (whose node the caller may
// already hold from a candidate scan).
func (r *threadResolver) resolve(startID string, start threadNode) (string, error) {
	return r.walk(startID, start)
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

// populateThreadFallbackMap streams the linked fallback candidates of
// one caller query (its FROM/WHERE scope, linked predicate only) in
// bounded ext-keyset batches, resolves each, and stores the mapping in
// the temp.-qualified TEMP table. Explicit and singleton candidates
// never appear here: callers classify those in SQL, so typical mail
// (adapter roots or parentless rows) pays no resolver calls and no
// per-message reads. The caller drops the temp table (qualified)
// before its transaction commits.
func populateThreadFallbackMap(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, from, where string, args []any) (*threadResolver, error) {
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+threadFallbackMapTable); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`CREATE TEMP TABLE `+threadFallbackMapTable+` (ext_msg_id TEXT PRIMARY KEY, thread_id TEXT NOT NULL)`); err != nil {
		return nil, err
	}
	resolver := newThreadResolver(ctx, tx, pluginID, workspaceExtID)
	cursor := ""
	for {
		batchArgs := make([]any, 0, len(args)+2)
		batchArgs = append(batchArgs, args...)
		batchArgs = append(batchArgs, cursor)
		query := `SELECT m.ext_msg_id, m.folder_ext_id, m.thread_root_id, m.in_reply_to,
			` + threadRefsTextSQL + `
			FROM ` + from + ` WHERE ` + where + ` AND ` + threadLinkedSQL + `
			AND m.ext_msg_id > ?
			ORDER BY m.ext_msg_id ASC LIMIT ?`
		batchArgs = append(batchArgs, threadFallbackBatchSize)
		rows, err := tx.QueryContext(ctx, query, batchArgs...)
		if err != nil {
			return nil, err
		}
		type batchRow struct {
			id   string
			node threadNode
		}
		var batch []batchRow
		for rows.Next() {
			var row batchRow
			var refsText string
			if err := rows.Scan(&row.id, &row.node.folderExtID, &row.node.threadRootID, &row.node.inReplyTo, &refsText); err != nil {
				rows.Close()
				return nil, err
			}
			row.node.found = true
			row.node.references = parseReferences(refsText)
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		cursor = batch[len(batch)-1].id
		for _, row := range batch {
			resolver.cacheNode(row.id, row.node)
		}
		// Resolve and insert in bounded chunks (rows are closed above,
		// so resolver point lookups and inserts share the tx safely).
		for start := 0; start < len(batch); start += threadFallbackBatchSize {
			end := min(start+threadFallbackBatchSize, len(batch))
			var sb strings.Builder
			sb.WriteString(`INSERT INTO ` + threadFallbackMapTable + ` (ext_msg_id, thread_id) VALUES `)
			insertArgs := make([]any, 0, 2*(end-start))
			for i, row := range batch[start:end] {
				root, err := resolver.resolve(row.id, row.node)
				if err != nil {
					return nil, err
				}
				if i > 0 {
					sb.WriteString(", ")
				}
				sb.WriteString("(?, ?)")
				insertArgs = append(insertArgs, row.id, root)
			}
			if _, err := tx.ExecContext(ctx, sb.String(), insertArgs...); err != nil {
				return nil, fmt.Errorf("wsmailarchive: store fallback thread map: %w", err)
			}
		}
		if len(batch) < threadFallbackBatchSize {
			break
		}
	}
	return resolver, nil
}
