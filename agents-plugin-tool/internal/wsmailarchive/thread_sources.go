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
//   - Neither supplied is an error (unchanged).
//
// Expansion walks reverse chosen-parent edges from the referenced
// threads only (thread_resolver.go's member collector), so the state
// held is bounded by the referenced threads, and a denied folder
// holding any member — root, ancestor, explicit child, or fallback
// descendant — is always present in the result.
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
		resolver := newThreadResolver(shielded, tx, pluginID, workspaceExtID)

		// Resolve each supplied reference before any folder can be
		// returned, so a missing input fails closed outright.
		type seed struct {
			id   string
			node threadNode
		}
		var seeds []seed
		var targets []string
		threadMessageFound := false
		if hasParent {
			node, err := resolver.node(inReplyTo)
			if err != nil {
				return err
			}
			if !node.found {
				return fmt.Errorf("%w: in_reply_to %q does not resolve in scope", ErrInvalidThreadQuery, inReplyTo)
			}
			root, _, err := resolver.walk(inReplyTo, node, true)
			if err != nil {
				return err
			}
			targets = append(targets, root)
			seeds = append(seeds, seed{id: inReplyTo, node: node})
		}
		if hasThread {
			targets = append(targets, replyThreadID)
			node, err := resolver.node(replyThreadID)
			if err != nil {
				return err
			}
			if node.found {
				threadMessageFound = true
				root, _, err := resolver.walk(replyThreadID, node, true)
				if err != nil {
					return err
				}
				targets = append(targets, root)
				seeds = append(seeds, seed{id: replyThreadID, node: node})
			}
		}

		collector := newThreadMemberCollector(resolver, targets...)
		// Explicit members of every target (covers explicit children
		// of a root that carries no thread_root_id of its own: the
		// root's resolved root is the target they carry).
		for target := range collector.targets {
			if err := collector.seedExplicitMembers(target); err != nil {
				return err
			}
		}
		for _, sd := range seeds {
			if _, err := collector.seedFromNode(sd.id, sd.node); err != nil {
				return err
			}
		}
		// A target may name a root message that carries no
		// thread_root_id (explicit children point at it); seed every
		// target's own message so its folder is included too.
		if err := collector.seedTargetNodes(); err != nil {
			return err
		}
		if err := collector.expand(); err != nil {
			return err
		}

		// replyThreadID fail-closed: supplied but neither a message,
		// explicit members, nor fallback members resolving to it.
		if hasThread && !threadMessageFound && !collector.targetHit[replyThreadID] {
			return fmt.Errorf("%w: reply_thread_id %q does not resolve in scope", ErrInvalidThreadQuery, replyThreadID)
		}

		for folderExtID := range collector.folders {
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
