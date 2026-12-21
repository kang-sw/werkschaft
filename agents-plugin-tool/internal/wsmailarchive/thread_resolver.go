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
// parentless singleton rows never reach this resolver in bulk: the list
// query groups them in SQL, detail/source lookups only walk edges that
// are linked (by chosen-parent ancestry) to the requested thread.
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
const threadFallbackMapTable = "mail_thread_fallback_map"

// threadFallbackBatchSize bounds one streamed batch of linked fallback
// candidates (and one temp-map insert chunk) in ListThreads.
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

// walk follows chosen parents from startID. With fullPath=false it may
// shortcut through the resolved-root cache (the ListThreads bulk
// resolver); with fullPath=true it always enumerates every real node on
// the walked path (thread members are exactly the nodes whose own walk
// ends at the same root, terminal explicit node included). The returned
// visited slice holds the real nodes the walk proved share the root.
func (r *threadResolver) walk(startID string, start threadNode, fullPath bool) (string, []string, error) {
	if !fullPath {
		if root, ok := r.roots[startID]; ok {
			return root, []string{startID}, nil
		}
	}
	var path []string
	index := map[string]int{}
	curID, cur := startID, start
	var root string
	var visited []string
walk:
	for {
		switch {
		case validID(cur.threadRootID):
			root = cur.threadRootID
			visited = append(append([]string{}, path...), curID)
			break walk
		case indexOf(index, curID) >= 0:
			root = minID(path[index[curID]:])
			visited = path
			break walk
		}
		if !fullPath {
			if cached, ok := r.roots[curID]; ok {
				root = cached
				visited = path
				break walk
			}
		}
		index[curID] = len(path)
		path = append(path, curID)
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
			visited = path
			break walk
		}
	}
	for _, id := range visited {
		r.cacheRoot(id, root)
	}
	return root, visited, nil
}

// resolve returns the thread root for startID (whose node the caller may
// already hold from a candidate scan).
func (r *threadResolver) resolve(startID string, start threadNode) (string, error) {
	root, _, err := r.walk(startID, start, false)
	return root, err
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

// potentialChild is one message that names parentID in in_reply_to or in
// References (the SQL predicate is a conservative superset of the Go
// parser; membership is decided by resolving the child, never by the
// SQL match alone).
type potentialChild struct {
	id     string
	folder string
	node   threadNode
}

// threadRefsContainSQL mirrors parseReferences as a superset predicate
// over alias m for one candidate parent ID (two placeholders).
const threadRefsContainSQL = `((EXISTS (SELECT 1 FROM json_each(CASE WHEN json_type(m.mail_meta_json, '$.references') = 'array' THEN json_extract(m.mail_meta_json, '$.references') ELSE '[]' END) AS je WHERE je.type = 'text' AND je.value = ?)) OR (json_type(m.mail_meta_json, '$.references') = 'text' AND instr(` + threadRefsTextSQL + `, ?) > 0))`

// potentialChildren returns every message in scope whose in_reply_to or
// References name parentID. Rows are fully collected and closed before
// returning, so callers may run resolver point lookups afterwards on the
// same transaction. The result is bounded by the parent's reply degree,
// not by folder or workspace size (SQLite's scan stays inside the
// engine; only matching children reach Go).
func (r *threadResolver) potentialChildren(parentID string) ([]potentialChild, error) {
	rows, err := r.tx.QueryContext(r.ctx,
		`SELECT m.ext_msg_id, m.folder_ext_id, m.thread_root_id, m.in_reply_to,
			`+threadRefsTextSQL+`
		FROM mail_archive_messages m
		WHERE m.plugin_id = ? AND m.workspace_ext_id = ?
			AND (m.in_reply_to = ? OR `+threadRefsContainSQL+`)`,
		r.pluginID, r.workspaceExtID, parentID, parentID, parentID)
	if err != nil {
		return nil, err
	}
	var out []potentialChild
	for rows.Next() {
		var child potentialChild
		var refsText string
		if err := rows.Scan(&child.id, &child.folder, &child.node.threadRootID, &child.node.inReplyTo, &refsText); err != nil {
			rows.Close()
			return nil, err
		}
		child.node.found = true
		child.node.folderExtID = child.folder
		child.node.references = parseReferences(refsText)
		out = append(out, child)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, child := range out {
		r.cacheNode(child.id, child.node)
	}
	return out, nil
}

// threadMemberCollector expands a set of target thread roots to every
// message (any folder, same plugin/workspace) whose resolved root is a
// target, walking reverse chosen-parent edges from the targets. It is
// the shared engine of GetThreadMessages (return the members that match
// the folder/filter scope) and SourceFoldersByReply (return the folders
// of all members). State is bounded by the referenced threads' own size,
// never by the containing folder's.
type threadMemberCollector struct {
	resolver  *threadResolver
	targets   map[string]bool
	members   map[string]struct{}
	folders   map[string]struct{}
	queue     []string
	queued    map[string]struct{}
	targetHit map[string]bool
}

func newThreadMemberCollector(resolver *threadResolver, targets ...string) *threadMemberCollector {
	c := &threadMemberCollector{
		resolver:  resolver,
		targets:   map[string]bool{},
		members:   map[string]struct{}{},
		folders:   map[string]struct{}{},
		queued:    map[string]struct{}{},
		targetHit: map[string]bool{},
	}
	for _, target := range targets {
		if validID(target) {
			c.targets[target] = true
		}
	}
	return c
}

func (c *threadMemberCollector) enqueue(id string) {
	if id == "" {
		return
	}
	if _, ok := c.queued[id]; ok {
		return
	}
	c.queued[id] = struct{}{}
	c.queue = append(c.queue, id)
}

func (c *threadMemberCollector) addMember(id, folder string) {
	if id == "" {
		return
	}
	c.members[id] = struct{}{}
	c.enqueue(id)
	if validID(folder) {
		c.folders[folder] = struct{}{}
	}
}

// seedExplicitMembers adds every message carrying thread_root_id equal to
// target (any folder in scope) and streams their folders. Pure map work
// per row, so it is safe while the cursor is open.
func (c *threadMemberCollector) seedExplicitMembers(target string) error {
	r := c.resolver
	rows, err := r.tx.QueryContext(r.ctx,
		`SELECT ext_msg_id, folder_ext_id FROM mail_archive_messages
		WHERE plugin_id = ? AND workspace_ext_id = ? AND thread_root_id = ?`,
		r.pluginID, r.workspaceExtID, target)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, folder string
		if err := rows.Scan(&id, &folder); err != nil {
			return err
		}
		c.addMember(id, folder)
		c.targetHit[target] = true
	}
	return rows.Err()
}

// seedTargetNodes adds, for every target, the message carrying the
// target ID itself (and its ancestors) when that message resolves to a
// target. This covers a root message that carries no thread_root_id
// of its own while explicit children point at it: the children seed
// the target, but the root message joins only through its own ID.
func (c *threadMemberCollector) seedTargetNodes() error {
	for target := range c.targets {
		node, err := c.resolver.node(target)
		if err != nil {
			return err
		}
		if !node.found {
			continue
		}
		if _, err := c.seedFromNode(target, node); err != nil {
			return err
		}
	}
	return nil
}

// seedFromNode walks start's chosen-parent chain and, when its root is a
// collector target, adds every node on the chain as a member (ancestors
// share the root, so their folders belong to the thread too). It returns
// the resolved root either way.
func (c *threadMemberCollector) seedFromNode(id string, node threadNode) (string, error) {
	root, visited, err := c.resolver.walk(id, node, true)
	if err != nil {
		return "", err
	}
	if !c.targets[root] {
		return root, nil
	}
	for _, memberID := range visited {
		memberNode, err := c.resolver.node(memberID)
		if err != nil {
			return "", err
		}
		if memberNode.found {
			c.addMember(memberID, memberNode.folderExtID)
		}
	}
	c.targetHit[root] = true
	return root, nil
}

// expand enqueues every target as a (possibly virtual) frontier — a
// missing-parent root has no message of its own, so reverse edges are
// discovered from the ID itself — then walks reverse chosen-parent
// edges: a potential child joins only when its own resolution lands on
// a target, and only members expand further (a non-member's descendants
// resolve through it to its other root).
func (c *threadMemberCollector) expand() error {
	for target := range c.targets {
		c.enqueue(target)
	}
	for head := 0; head < len(c.queue); head++ {
		parentID := c.queue[head]
		children, err := c.resolver.potentialChildren(parentID)
		if err != nil {
			return err
		}
		for _, child := range children {
			if _, isMember := c.members[child.id]; isMember {
				if validID(child.folder) {
					c.folders[child.folder] = struct{}{}
				}
				continue
			}
			root, err := c.resolver.resolve(child.id, child.node)
			if err != nil {
				return err
			}
			if !c.targets[root] {
				continue
			}
			c.addMember(child.id, child.folder)
			c.targetHit[root] = true
		}
	}
	return nil
}

// populateThreadFallbackMap streams the linked fallback candidates of
// one ListThreads query (same FROM/WHERE scope, linked predicate only)
// in bounded ext-keyset batches, resolves each, and stores the mapping
// in the TEMP table. Explicit and singleton candidates never appear
// here: ListThreads groups those in SQL, so typical mail (adapter roots
// or parentless rows) pays no resolver calls and no per-message reads.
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
