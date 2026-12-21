package wsmailarchive

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
)

// ReplyRef is one draft's source-thread reference pair: a parent message
// (in_reply_to) and/or a thread root (reply_thread_id). A field that is
// non-empty but blank after trimming is a supplied-but-invalid reference,
// never silently treated as unsupplied.
type ReplyRef struct {
	InReplyTo     string
	ReplyThreadID string
}

// SourceFoldersLookup is the per-reference result of a source-folder
// lookup. Resolved is false when the reference supplied does not resolve
// in scope (or is blank/invalid): callers must fail closed for that
// reference. Folders is only meaningful when Resolved is true.
type SourceFoldersLookup struct {
	Folders  []Folder
	Resolved bool
}

func (l SourceFoldersLookup) folderIDs() []string {
	ids := make([]string, 0, len(l.Folders))
	for _, f := range l.Folders {
		ids = append(ids, f.FolderExtID)
	}
	return ids
}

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
//     only) is an error, never silently treated as unsupplied.
//   - Neither supplied is an error (unchanged).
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
	if inReplyTo == "" && replyThreadID == "" {
		return []Folder{}, fmt.Errorf("%w: in_reply_to or reply_thread_id is required", ErrInvalidThreadQuery)
	}
	out := []Folder{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		lookups, err := sourceFoldersTx(shielded, tx, pluginID, workspaceExtID,
			[]ReplyRef{{InReplyTo: inReplyTo, ReplyThreadID: replyThreadID}})
		if err != nil {
			return err
		}
		if len(lookups) != 1 || !lookups[0].Resolved {
			return unresolvedReplyRefError(inReplyTo, replyThreadID)
		}
		out = lookups[0].Folders
		return nil
	})
	if err != nil {
		return []Folder{}, err
	}
	return out, nil
}

func unresolvedReplyRefError(inReplyTo, replyThreadID string) error {
	if inReplyTo != "" && replyThreadID != "" {
		return fmt.Errorf("%w: in_reply_to %q or reply_thread_id %q does not resolve in scope", ErrInvalidThreadQuery, inReplyTo, replyThreadID)
	}
	if inReplyTo != "" {
		return fmt.Errorf("%w: in_reply_to %q does not resolve in scope", ErrInvalidThreadQuery, inReplyTo)
	}
	return fmt.Errorf("%w: reply_thread_id %q does not resolve in scope", ErrInvalidThreadQuery, replyThreadID)
}

// SourceFoldersByReplyBatch resolves many reply references in one
// plugin/workspace scope with a single fallback-map population and a
// single membership scan, returning one lookup per reference in input
// order. A reference that does not resolve (missing parent/thread, or
// blank after trimming) yields Resolved=false for that entry only —
// the batch itself does not fail — so list paths can exclude the
// affected draft without denying unrelated drafts. Infrastructure
// errors (query failures) abort the batch.
func (s *Store) SourceFoldersByReplyBatch(ctx context.Context, pluginID, workspaceExtID string, refs []ReplyRef) ([]SourceFoldersLookup, error) {
	if !validID(pluginID) || !validID(workspaceExtID) {
		return nil, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidThreadQuery)
	}
	out := make([]SourceFoldersLookup, len(refs))
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		lookups, err := sourceFoldersTx(shielded, tx, pluginID, workspaceExtID, refs)
		if err != nil {
			return err
		}
		out = lookups
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// sourceFoldersTx is the shared resolve core bound to an existing
// transaction (used by the public lookups and by draft commit-time
// checks inside a mutation transaction). It populates the thread
// fallback map once, resolves every reference's target roots, then
// keeps each folder holding a member of any referenced thread; per
// reference it reports only that reference's folders. The temp
// fallback map is dropped before returning.
func sourceFoldersTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string, refs []ReplyRef) ([]SourceFoldersLookup, error) {
	lookups := make([]SourceFoldersLookup, len(refs))
	for i := range lookups {
		lookups[i].Folders = []Folder{}
	}
	if len(refs) == 0 {
		return lookups, nil
	}
	workspaceWhere, workspaceArgs := threadWorkspaceScope(pluginID, workspaceExtID)
	resolver, err := populateThreadFallbackMap(ctx, tx, pluginID, workspaceExtID,
		"mail_archive_messages m", workspaceWhere, workspaceArgs)
	if err != nil {
		return nil, err
	}
	dropped := false
	dropTemp := func() {
		if dropped {
			return
		}
		dropped = true
		_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+threadFallbackMapTable)
	}
	defer dropTemp()

	type refState struct {
		targets           map[string]struct{}
		hasThread         bool
		threadMessageSeen bool
	}
	states := make([]refState, len(refs))
	unionTargets := map[string]struct{}{}
	for i, ref := range refs {
		// A nil target set marks the reference failed (blank/invalid,
		// unsupplied, or unresolvable); addTarget lazily creates it.
		states[i] = refState{hasThread: ref.ReplyThreadID != ""}
		// Blank-after-trim and wholly-unsupplied references never resolve.
		if (ref.InReplyTo != "" && !validID(ref.InReplyTo)) ||
			(ref.ReplyThreadID != "" && !validID(ref.ReplyThreadID)) ||
			(ref.InReplyTo == "" && ref.ReplyThreadID == "") {
			continue
		}
		addTarget := func(id string) {
			if validID(id) {
				if states[i].targets == nil {
					states[i].targets = map[string]struct{}{}
				}
				states[i].targets[id] = struct{}{}
				unionTargets[id] = struct{}{}
			}
		}
		unresolved := false
		if ref.InReplyTo != "" {
			node, err := resolver.node(ref.InReplyTo)
			if err != nil {
				return nil, err
			}
			if !node.found {
				unresolved = true
			} else {
				root, err := resolver.walk(ref.InReplyTo, node)
				if err != nil {
					return nil, err
				}
				addTarget(root)
			}
		}
		if ref.ReplyThreadID != "" {
			addTarget(ref.ReplyThreadID)
			node, err := resolver.node(ref.ReplyThreadID)
			if err != nil {
				return nil, err
			}
			if node.found {
				states[i].threadMessageSeen = true
				root, err := resolver.walk(ref.ReplyThreadID, node)
				if err != nil {
					return nil, err
				}
				addTarget(root)
			}
		}
		if len(states[i].targets) == 0 {
			unresolved = true
		}
		if unresolved {
			states[i].targets = nil // marks the reference failed below
		}
	}

	// One membership scan for every target root across all references.
	foldersByThread := map[string]map[string]struct{}{}
	hits := map[string]bool{}
	if len(unionTargets) > 0 {
		targets := make([]string, 0, len(unionTargets))
		for target := range unionTargets {
			targets = append(targets, target)
		}
		sort.Strings(targets)
		memberArgs := append([]any{}, workspaceArgs...)
		for _, target := range targets {
			memberArgs = append(memberArgs, target)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT (`+threadIDExprSQL+`) AS tid, m.folder_ext_id
			FROM mail_archive_messages m
			WHERE `+workspaceWhere+` AND (`+threadIDExprSQL+`) IN (`+placeholders(len(targets))+`)`,
			memberArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tid, folder string
			if err := rows.Scan(&tid, &folder); err != nil {
				rows.Close()
				return nil, err
			}
			hits[tid] = true
			if validID(folder) {
				set := foldersByThread[tid]
				if set == nil {
					set = map[string]struct{}{}
					foldersByThread[tid] = set
				}
				set[folder] = struct{}{}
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

	for i, ref := range refs {
		st := states[i]
		if st.targets == nil {
			continue
		}
		// replyThreadID fail-closed: supplied but neither a message,
		// explicit members, nor fallback members resolving to it.
		if st.hasThread && !st.threadMessageSeen && !hits[ref.ReplyThreadID] {
			continue
		}
		folderSet := map[string]struct{}{}
		for tid := range st.targets {
			for folder := range foldersByThread[tid] {
				folderSet[folder] = struct{}{}
			}
		}
		folders := make([]Folder, 0, len(folderSet))
		for folderExtID := range folderSet {
			folders = append(folders, Folder{PluginID: pluginID, WorkspaceExtID: workspaceExtID, FolderExtID: folderExtID})
		}
		sort.Slice(folders, func(a, b int) bool { return folders[a].FolderExtID < folders[b].FolderExtID })
		lookups[i].Folders = folders
		lookups[i].Resolved = true
	}
	return lookups, nil
}
