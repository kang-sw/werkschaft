package wsmailarchive

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
)

// SourceFoldersByReply is the narrow pre-draft authorization lookup: the
// distinct folders (sorted, de-duplicated) holding every message of the
// threads a reply draft references. "Every message of the thread" means
// every message in the plugin/workspace whose resolved thread root (see
// thread_resolver.go) is the root of a supplied reference — explicit
// thread_root_id members, fallback replies linked through
// in_reply_to/References chains in any folder, ancestors of the named
// message, and explicit children of a root message that itself carries
// no thread_root_id.
//
// Fail-closed contract for the future draft consumers, which must check
// the agent_read_opt_in of EVERY returned folder:
//
//   - inReplyTo, when supplied, must resolve to an archived message in
//     scope; a missing parent is an error even when replyThreadID
//     resolves (the parent's folders could not be checked).
//   - replyThreadID, when supplied, must resolve to a thread: a
//     message with that ID, explicit members carrying it as
//     thread_root_id, or fallback members resolving to it (a
//     missing-parent root). Otherwise it is an error even when
//     inReplyTo resolves.
//   - A supplied reference that is blank after trimming (whitespace
//     only) is an error, never silently treated as unsupplied: the
//     caller named a parent/thread it believes exists, and ignoring it
//     would return folders for a thread the draft does not reference.
//   - Neither supplied is an error (unchanged).
//
// Membership is resolved in one linear pass: the linked fallback
// candidates of the whole workspace are streamed once into the temp
// fallback map (populateThreadFallbackMap), then a single
// threadIDExprSQL scan keeps the rows whose resolved thread ID is one
// of the referenced roots — the state held is the referenced threads'
// folders, and a denied folder holding any member — root, ancestor,
// explicit child, or fallback descendant — is always present.
func (s *Store) SourceFoldersByReply(ctx context.Context, pluginID, workspaceExtID, inReplyTo, replyThreadID string) ([]Folder, error) {
	if !validID(pluginID) || !validID(workspaceExtID) {
		return []Folder{}, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidThreadQuery)
	}
	if inReplyTo != "" && !validID(inReplyTo) {
		return []Folder{}, fmt.Errorf("%w: in_reply_to is blank", ErrInvalidThreadQuery)
	}
	if replyThreadID != "" && !validID(replyThreadID) {
		return []Folder{}, fmt.Errorf("%w: reply_thread_id is blank", ErrInvalidThreadQuery)
	}
	hasParent, hasThread := inReplyTo != "", replyThreadID != ""
	if !hasParent && !hasThread {
		return []Folder{}, fmt.Errorf("%w: in_reply_to or reply_thread_id is required", ErrInvalidThreadQuery)
	}
	out := []Folder{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		out = []Folder{}
		workspaceWhere, workspaceArgs := threadWorkspaceScope(pluginID, workspaceExtID)
		resolver, err := populateThreadFallbackMap(shielded, tx, pluginID, workspaceExtID,
			"mail_archive_messages m", workspaceWhere, workspaceArgs)
		if err != nil {
			return err
		}

		// Resolve each supplied reference before any folder can be
		// returned, so a missing input fails closed outright.
		targetsSet := map[string]bool{}
		addTarget := func(id string) {
			if validID(id) {
				targetsSet[id] = true
			}
		}
		threadMessageFound := false
		if hasParent {
			node, err := resolver.node(inReplyTo)
			if err != nil {
				return err
			}
			if !node.found {
				return fmt.Errorf("%w: in_reply_to %q does not resolve in scope", ErrInvalidThreadQuery, inReplyTo)
			}
			root, err := resolver.walk(inReplyTo, node)
			if err != nil {
				return err
			}
			addTarget(root)
		}
		if hasThread {
			addTarget(replyThreadID)
			node, err := resolver.node(replyThreadID)
			if err != nil {
				return err
			}
			if node.found {
				threadMessageFound = true
				root, err := resolver.walk(replyThreadID, node)
				if err != nil {
					return err
				}
				addTarget(root)
			}
		}
		if len(targetsSet) == 0 {
			return fmt.Errorf("%w: reply references do not resolve in scope", ErrInvalidThreadQuery)
		}
		targets := make([]string, 0, len(targetsSet))
		for target := range targetsSet {
			targets = append(targets, target)
		}
		sort.Strings(targets)

		// Every member of every target thread, workspace-wide, in one
		// linear threadIDExprSQL pass over the populated fallback map.
		memberArgs := append([]any{}, workspaceArgs...)
		for _, target := range targets {
			memberArgs = append(memberArgs, target)
		}
		rows, err := tx.QueryContext(shielded,
			`SELECT (`+threadIDExprSQL+`) AS tid, m.folder_ext_id
			FROM mail_archive_messages m
			WHERE `+workspaceWhere+` AND (`+threadIDExprSQL+`) IN (`+placeholders(len(targets))+`)`,
			memberArgs...)
		if err != nil {
			return err
		}
		folders := map[string]struct{}{}
		hits := map[string]bool{}
		for rows.Next() {
			var tid, folder string
			if err := rows.Scan(&tid, &folder); err != nil {
				rows.Close()
				return err
			}
			hits[tid] = true
			if validID(folder) {
				folders[folder] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}

		// replyThreadID fail-closed: supplied but neither a message,
		// explicit members, nor fallback members resolving to it.
		if hasThread && !threadMessageFound && !hits[replyThreadID] {
			return fmt.Errorf("%w: reply_thread_id %q does not resolve in scope", ErrInvalidThreadQuery, replyThreadID)
		}

		_, _ = tx.ExecContext(shielded, `DROP TABLE IF EXISTS `+threadFallbackMapTable)
		for folderExtID := range folders {
			out = append(out, Folder{PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtID: folderExtID})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].FolderExtID < out[j].FolderExtID })
		return nil
	})
	if err != nil {
		return []Folder{}, err
	}
	return out, nil
}
