package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// Targeted thread membership for single-thread reads and reply-source
// authorization. Unlike the folder-scoped thread list (which must
// group every linked row in its folder), these lookups name a small
// set of target thread IDs, so membership is resolved backwards from
// the targets instead of materializing a workspace-wide fallback map:
//
//  1. Explicit members come from one indexed probe per target batch
//     (idx_mail_arch_thread on plugin/workspace/thread_root_id) —
//     never a per-member query.
//  2. A target that is itself a message (singleton, parentless,
//     cycle-minimum, or a linked root) is one UNIQUE-index point probe
//     plus its chain walk; every node on that walk shares the root.
//  3. Fallback (linked) members are found by reverse search: a
//     frontier of already-accepted members (plus the virtual target
//     IDs, for missing-parent and explicit-root terminals) is expanded
//     to linked rows that mention a frontier ID as a candidate parent.
//     Each mentioned candidate is confirmed by its forward walk, and
//     confirmed paths accept every visited node. Completeness follows
//     the forward chain: every member's chain ends at an explicit
//     member, at the target message itself, or at a terminal naming
//     the target, and each step backwards mentions its successor, so
//     level-by-level expansion from those seeds reaches every member
//     while children of a target message whose own root is a different
//     thread are rejected by the forward walk.
//  4. The reverse search is capped at threadMembershipMaxReverse-
//     Frontiers frontier batches. Each batch costs one scan of the
//     linked rows in SQLite (mention edges have no index), so a deep
//     in_reply_to-only chain would otherwise pay one scan per hop
//     under the archive mutex (quadratic in chain length). When the
//     cap is hit with frontier work remaining, membership is instead
//     completed by ONE forward keyset pass over linked metadata:
//     every linked row is forward-walked through the bounded
//     resolver caches and only rows resolving to a target (plus their
//     walked paths) are retained. Shallow/sparse threads finish
//     inside the cap and keep the cheap reverse-only path.
//
// Only accepted members are retained (id -> resolved root + folder);
// candidate rows are processed in bounded keyset batches and dropped.
// The mention search has no index to seek (there is deliberately no
// schema column for in_reply_to/References edges), so SQLite scans the
// linked rows of the one plugin/workspace scope per frontier batch
// and returns only rows mentioning the frontier. That in-engine scan
// is the irreducible cost of fallback discovery without a schema
// change; it never returns unrelated rows to Go, never inserts an
// unrelated row into a TEMP table (this path creates none), and
// selects no body columns. The forward completion pass likewise
// selects linked metadata only, streams it in bounded keyset pages,
// and retains only matching IDs/folders. The counters on
// threadMembership let tests pin these bounds: mention candidates and
// point lookups stay proportional to the matching thread on the
// shallow reverse path, while a deep/broad thread pays at most the
// capped frontier scans plus one forward pass (forwardRows), never
// one scan per hop.

const threadMembershipFrontierBatch = 64

// threadMembershipMaxReverseFrontiers caps reverse frontier batches.
// Deep or broad traversals past the cap complete via the single
// forward pass in resolveThreadMembership instead of one linked-
// history scan per frontier batch/hop.
const threadMembershipMaxReverseFrontiers = 4

type threadMembership struct {
	rootByID   map[string]string
	folderByID map[string]string
	// Bound instrumentation (asserted by tests, unused in production):
	// SQL statements issued per phase, frontier batches expanded in
	// reverse, and rows each phase returned to Go.
	explicitQueries    int
	mentionQueries     int
	frontierExpansions int
	candidateRows      int
	forwardQueries     int
	forwardRows        int
}

func (m *threadMembership) memberIDs() []string {
	ids := make([]string, 0, len(m.rootByID))
	for id := range m.rootByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// explicitThreadMembersQuery is the indexed explicit-members probe for
// one batch of targets (alias m, exact opaque IDs).
func explicitThreadMembersQuery(pluginID, workspaceExtID string, targets []string) (string, []any) {
	args := make([]any, 0, len(targets)+2)
	args = append(args, pluginID, workspaceExtID)
	for _, target := range targets {
		args = append(args, target)
	}
	query := `SELECT m.ext_msg_id, m.thread_root_id, m.folder_ext_id
		FROM mail_archive_messages m
		WHERE m.plugin_id = ? AND m.workspace_ext_id = ? AND ` + threadExplicitSQL + `
		AND m.thread_root_id IN (` + placeholders(len(targets)) + `)`
	return query, args
}

// threadMentionQuery returns one keyset page of linked rows mentioning
// any frontier ID. The mention predicate is a conservative superset
// of "frontier ID is a candidate parent": exact for in_reply_to and
// for JSON-array References (json_each values are exact opaque
// strings), plus a substring test over the raw References text for
// the non-array forms (whose whitespace-split fields the Go parser
// reads exactly); array References skip instr() entirely because
// json_each already matched them exactly (json_type is tested once
// per row, not once per frontier ID). Callers re-check the parsed
// candidate list byte-exactly, so superset hits (substring, object
// members, non-string scalars) never become members. Placeholder
// order is plugin, workspace, cursor (ext_msg_id > ?), frontier
// lists, then the caller appends the LIMIT argument.
func threadMentionQuery(pluginID, workspaceExtID string, frontier []string, cursor string) (string, []any) {
	args := make([]any, 0, 3+3*len(frontier)+1)
	args = append(args, pluginID, workspaceExtID, cursor)
	for _, id := range frontier {
		args = append(args, id)
	}
	for _, id := range frontier {
		args = append(args, id)
	}
	var sb strings.Builder
	sb.WriteString(`SELECT m.ext_msg_id, m.folder_ext_id, m.thread_root_id, m.in_reply_to,
		` + threadRefsTextSQL + `
		FROM mail_archive_messages m
		WHERE m.plugin_id = ? AND m.workspace_ext_id = ? AND ` + threadLinkedSQL + `
		AND m.ext_msg_id > ? AND (m.in_reply_to IN (` + placeholders(len(frontier)) + `)
		OR EXISTS (SELECT 1 FROM json_each(m.mail_meta_json, '$.references') je WHERE je.value IN (` + placeholders(len(frontier)) + `))`)
	sb.WriteString(` OR (COALESCE(json_type(m.mail_meta_json, '$.references'), '') <> 'array' AND (`)
	for i, id := range frontier {
		if i > 0 {
			sb.WriteString(` OR `)
		}
		sb.WriteString(`instr(` + threadRefsTextSQL + `, ?) > 0`)
		args = append(args, id)
	}
	sb.WriteString(`))`)
	sb.WriteString(`)
		ORDER BY m.ext_msg_id ASC LIMIT ?`)
	return sb.String(), args
}

func mentionsFrontier(node threadNode, selfID string, frontier map[string]struct{}) bool {
	for _, parent := range priorityParents(node, selfID) {
		if _, ok := frontier[parent]; ok {
			return true
		}
	}
	return false
}

// resolveThreadMembership returns every member of the given target
// thread roots in the one plugin/workspace scope, across all folders,
// under the deterministic resolution semantics of thread_resolver.go.
func resolveThreadMembership(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string, targets []string, resolver *threadResolver) (*threadMembership, error) {
	m := &threadMembership{
		rootByID:   map[string]string{},
		folderByID: map[string]string{},
	}
	targetSet := map[string]struct{}{}
	unique := make([]string, 0, len(targets))
	for _, target := range targets {
		if !validID(target) {
			continue
		}
		if _, dup := targetSet[target]; dup {
			continue
		}
		targetSet[target] = struct{}{}
		unique = append(unique, target)
	}
	if len(unique) == 0 {
		return m, nil
	}
	sort.Strings(unique)

	var queue []string
	queued := map[string]struct{}{}
	enqueue := func(id string) {
		if _, ok := queued[id]; ok {
			return
		}
		queued[id] = struct{}{}
		queue = append(queue, id)
	}
	accept := func(id, root, folder string) bool {
		if _, exists := m.rootByID[id]; exists {
			return false
		}
		m.rootByID[id] = root
		m.folderByID[id] = folder
		return true
	}
	// Virtual targets seed the mention search: terminal members name
	// the target itself (missing parent, explicit root string).
	for _, target := range unique {
		enqueue(target)
	}

	// Explicit members: one indexed probe per target batch.
	for start := 0; start < len(unique); start += threadFallbackBatchSize {
		end := min(start+threadFallbackBatchSize, len(unique))
		query, args := explicitThreadMembersQuery(pluginID, workspaceExtID, unique[start:end])
		m.explicitQueries++
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, root, folder string
			if err := rows.Scan(&id, &root, &folder); err != nil {
				rows.Close()
				return nil, err
			}
			if _, ok := targetSet[root]; !ok {
				continue
			}
			if accept(id, root, folder) {
				enqueue(id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}

	// Target-as-message probes (singleton / parentless / cycle-min /
	// linked root): one point lookup per target; the whole walked
	// path shares the root and is accepted at once.
	for _, target := range unique {
		node, err := resolver.node(target)
		if err != nil {
			return nil, err
		}
		if !node.found {
			continue
		}
		root, visited, err := resolver.walkPath(target, node)
		if err != nil {
			return nil, err
		}
		if _, ok := targetSet[root]; !ok {
			continue
		}
		for _, step := range visited {
			if accept(step.id, root, step.node.folderExtID) {
				enqueue(step.id)
			}
		}
	}

	// No linked rows in scope: no fallback members can exist.
	var linkedOne int
	err := tx.QueryRowContext(ctx,
		`SELECT 1 FROM mail_archive_messages m
		WHERE m.plugin_id = ? AND m.workspace_ext_id = ? AND `+threadLinkedSQL+` LIMIT 1`,
		pluginID, workspaceExtID).Scan(&linkedOne)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}

	// Reverse mention search over the accepted frontier, capped at
	// threadMembershipMaxReverseFrontiers batches: each batch scans
	// linked history in SQLite, so deep chains must not pay per hop.
	head := 0
	for head < len(queue) {
		if m.frontierExpansions >= threadMembershipMaxReverseFrontiers {
			break
		}
		m.frontierExpansions++
		end := min(head+threadMembershipFrontierBatch, len(queue))
		frontier := queue[head:end]
		head = end
		frontierSet := make(map[string]struct{}, len(frontier))
		for _, id := range frontier {
			frontierSet[id] = struct{}{}
		}
		cursor := ""
		for {
			query, args := threadMentionQuery(pluginID, workspaceExtID, frontier, cursor)
			args = append(args, threadFallbackBatchSize)
			m.mentionQueries++
			rows, err := tx.QueryContext(ctx, query, args...)
			if err != nil {
				return nil, err
			}
			type candidateRow struct {
				id   string
				node threadNode
			}
			var batch []candidateRow
			for rows.Next() {
				var row candidateRow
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
			m.candidateRows += len(batch)
			if len(batch) == 0 {
				break
			}
			cursor = batch[len(batch)-1].id
			for _, row := range batch {
				if _, accepted := m.rootByID[row.id]; accepted {
					continue
				}
				if !mentionsFrontier(row.node, row.id, frontierSet) {
					continue
				}
				root, visited, err := resolver.walkPath(row.id, row.node)
				if err != nil {
					return nil, err
				}
				if _, ok := targetSet[root]; !ok {
					continue
				}
				if accept(row.id, root, row.node.folderExtID) {
					enqueue(row.id)
				}
				for _, step := range visited {
					if accept(step.id, root, step.node.folderExtID) {
						enqueue(step.id)
					}
				}
			}
			if len(batch) < threadFallbackBatchSize {
				break
			}
		}
	}

	// Cap reached with frontier work remaining: complete membership
	// in ONE forward pass over linked metadata. Stream linked rows in
	// bounded keyset pages (no body columns, no TEMP map), cache each
	// page's nodes in the bounded resolver, forward-walk every row,
	// and retain only rows whose resolved root is a target (plus their
	// walked paths). Unrelated rows are dropped page by page.
	if head < len(queue) {
		cursor := ""
		for {
			query := `SELECT m.ext_msg_id, m.folder_ext_id, m.thread_root_id, m.in_reply_to,
				` + threadRefsTextSQL + `
				FROM mail_archive_messages m
				WHERE m.plugin_id = ? AND m.workspace_ext_id = ? AND ` + threadLinkedSQL + `
				AND m.ext_msg_id > ?
				ORDER BY m.ext_msg_id ASC LIMIT ?`
			m.forwardQueries++
			rows, err := tx.QueryContext(ctx, query, pluginID, workspaceExtID, cursor, threadFallbackBatchSize)
			if err != nil {
				return nil, err
			}
			type forwardRow struct {
				id   string
				node threadNode
			}
			var batch []forwardRow
			for rows.Next() {
				var row forwardRow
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
			m.forwardRows += len(batch)
			if len(batch) == 0 {
				break
			}
			cursor = batch[len(batch)-1].id
			for _, row := range batch {
				resolver.cacheNode(row.id, row.node)
			}
			for _, row := range batch {
				if _, accepted := m.rootByID[row.id]; accepted {
					continue
				}
				root, visited, err := resolver.walkPath(row.id, row.node)
				if err != nil {
					return nil, err
				}
				if _, ok := targetSet[root]; !ok {
					continue
				}
				accept(row.id, root, row.node.folderExtID)
				for _, step := range visited {
					accept(step.id, root, step.node.folderExtID)
				}
			}
			if len(batch) < threadFallbackBatchSize {
				break
			}
		}
	}
	return m, nil
}
