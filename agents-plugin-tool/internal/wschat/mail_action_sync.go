package wschat

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Post-RPC synchronization helpers for MailAction: the per-action
// -32601 degraded registry, the pre-RPC folder snapshot that bounds a
// folder_empty mirror, and the retirement of stale ext-cache source
// projections after a folder-changing action. None of these hold a
// cache transaction across an RPC: the registry is a short in-memory
// critical section, the snapshot is a paged ID-only archive read
// before the RPC, and cache retirement is one short WithTx after the
// archive mirror has succeeded.

// mailUnsupportedKey scopes one degraded action to the current
// adapter runtime: plugin + supervisor instance id + RPC method. The
// instance id comes from the supervisor snapshot, so an adapter
// restart (new instance) drops the flag and the action is probed
// again; the registry itself is in-memory on the Service, so a host
// restart resets it too. An empty instance (snapshot unavailable)
// still scopes by plugin+method for this Service lifetime.
type mailUnsupportedKey struct {
	plugin   string
	instance string
	method   string
}

// mailActionMethods lists every optional mail RPC whose per-action
// degraded state a folder listing can surface.
var mailActionMethods = []string{
	MethodMailMarkRead, MethodMailStar, MethodMailMove, MethodMailDelete,
	MethodMailSpam, MethodMailFolderCreate, MethodMailFolderEmpty,
}

// currentMailInstance returns the supervisor instance id for plugin,
// or "" when the snapshot is unavailable.
func (s *Service) currentMailInstance(plugin string) string {
	if s.runtime == nil {
		return ""
	}
	snap, ok := s.runtime.Snapshot(plugin)
	if !ok {
		return ""
	}
	return snap.InstanceID
}

// recordMailActionUnsupported remembers that the current adapter
// instance answered -32601 for method despite advertising its
// capability token. Other methods of the same plugin are unaffected.
func (s *Service) recordMailActionUnsupported(plugin, method string) {
	key := mailUnsupportedKey{plugin: plugin, instance: s.currentMailInstance(plugin), method: method}
	s.mailUnsupportedMu.Lock()
	defer s.mailUnsupportedMu.Unlock()
	if s.mailUnsupported == nil {
		s.mailUnsupported = map[mailUnsupportedKey]struct{}{}
	}
	// Drop flags recorded for a previous instance of this plugin so
	// the registry stays bounded to the live runtime.
	for k := range s.mailUnsupported {
		if k.plugin == plugin && k.instance != key.instance {
			delete(s.mailUnsupported, k)
		}
	}
	s.mailUnsupported[key] = struct{}{}
}

// mailActionUnsupportedFor reports whether the current adapter
// instance has already answered -32601 for method.
func (s *Service) mailActionUnsupportedFor(plugin, method string) bool {
	instance := s.currentMailInstance(plugin)
	s.mailUnsupportedMu.Lock()
	defer s.mailUnsupportedMu.Unlock()
	_, ok := s.mailUnsupported[mailUnsupportedKey{plugin: plugin, instance: instance, method: method}]
	return ok
}

// unsupportedMailActions returns the degraded method set for the
// current adapter instance of plugin, or nil when nothing is
// degraded. Folder listings surface it per folder row so the UI can
// hide only the affected control.
func (s *Service) unsupportedMailActions(plugin string) map[string]bool {
	s.mailUnsupportedMu.Lock()
	defer s.mailUnsupportedMu.Unlock()
	instance := s.currentMailInstance(plugin)
	var out map[string]bool
	for _, method := range mailActionMethods {
		if _, ok := s.mailUnsupported[mailUnsupportedKey{plugin: plugin, instance: instance, method: method}]; ok {
			if out == nil {
				out = map[string]bool{}
			}
			out[method] = true
		}
	}
	return out
}

// snapshotLiveFolderIDs pages the live archive IDs of one folder
// (ID-only keyset read, no bodies). MailAction captures this BEFORE
// the folder_empty RPC so the post-RPC archive mirror can empty
// exactly the rows the remote action targeted: rows the post-action
// sync merely brings in afterwards (post-action arrivals in
// trash/junk) were not emptied on the server by this action and must
// stay live.
func (s *Service) snapshotLiveFolderIDs(ctx context.Context, plugin, workspace, folder string) ([]string, error) {
	if s.mailArchive == nil {
		return []string{}, nil
	}
	ids := []string{}
	after := ""
	for {
		page, err := s.mailArchive.ListLiveMessageIDsInFolder(ctx, plugin, workspace, folder, after, mailSnapshotPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			return ids, nil
		}
		ids = append(ids, page...)
		after = page[len(page)-1]
		if len(page) < mailSnapshotPageSize {
			return ids, nil
		}
	}
}

const mailSnapshotPageSize = 500

// retireStaleMailCacheProjections tombstones the ext-cache
// (chat_messages) projections of moved mail in every mail folder
// except keepFolder (the effective destination; "" retires in all
// mail folders, for permanent delete and folder-empty). The archive
// is the retained copy and is never touched here.
//
// Why: a folder move's authoritative delta (old-folder tombstone +
// destination upsert) usually arrives via sync, but when it has not
// landed yet the stale cache row still sits in the source folder.
// Federated search/get then serves the message under the SOURCE
// folder's authorization — including a previously agent-opted-in
// folder — even though the archive (and the server) now own it in
// the destination, which may be agent-denied. Retiring the source
// projection through the cache makes the legacy side match the
// archive: the archive side already scopes by the destination
// folder, so moved mail surfaces only under its new folder's grant.
// When the authoritative delta HAS landed, the source row is
// already tombstoned and this is a no-op. The tombstone mirrors the
// projector's OnTombstone field clearing (in one short WithTx, never
// held across an RPC) so no body text survives in the projection.
func (s *Service) retireStaleMailCacheProjections(ctx context.Context, plugin, workspace string, ids []string, keepFolder string) error {
	if s.cache == nil || len(ids) == 0 {
		return nil
	}
	nowMS := time.Now().UnixMilli()
	if s.opts.Now != nil {
		nowMS = s.opts.Now().UnixMilli()
	}
	return s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for start := 0; start < len(ids); start += mailRetireBatchSize {
			end := min(start+mailRetireBatchSize, len(ids))
			batch := ids[start:end]
			args := make([]any, 0, len(batch)+4)
			args = append(args, nowMS, plugin, workspace)
			args = append(args, predAny(batch)...)
			args = append(args, keepFolder, keepFolder)
			_, err := tx.ExecContext(ctx, `
				UPDATE chat_messages
				SET tombstone = 1, updated_at_ms = ?,
					plain_fallback = '', text_md = '', mail_subject = '',
					attachment_names = '', ext_tags_json = ''
				WHERE plugin_id = ? AND workspace_ext_id = ? AND tombstone = 0
					AND ext_msg_id IN (`+sqlPlaceholders(len(batch))+`)
					AND (? = '' OR conversation_ext_id <> ?)
					AND EXISTS (SELECT 1 FROM chat_conversations c
						WHERE c.plugin_id = chat_messages.plugin_id
							AND c.workspace_ext_id = chat_messages.workspace_ext_id
							AND c.conversation_ext_id = chat_messages.conversation_ext_id
							AND c.kind = 'mail_folder')`,
				args...)
			if err != nil {
				return fmt.Errorf("wschat: retire stale mail cache projection: %w", err)
			}
		}
		return nil
	})
}

const mailRetireBatchSize = 500

func predAny(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func sqlPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// plannedMailDest returns the destination folder a triage plan will
// assign, or "" for actions with no destination (toggles, permanent
// delete).
func plannedMailDest(req *wsmailarchive.TriageRequest) string {
	if req == nil {
		return ""
	}
	switch req.Action {
	case wsmailarchive.TriageMove:
		return req.TargetFolderExtID
	case wsmailarchive.TriageDelete:
		if req.Permanent != nil && *req.Permanent {
			return ""
		}
		return req.TrashFolderExtID
	case wsmailarchive.TriageSpam:
		if req.IsSpam != nil && *req.IsSpam {
			return req.JunkFolderExtID
		}
		return req.TargetFolderExtID
	}
	return ""
}

// retargetMailTriage rewrites a folder-changing triage plan onto the
// server-assigned destination folder, preserving the action family
// the plan already selected (move stays a move-family mapping via
// mailMoveTriage; soft delete stays a soft delete into the effective
// trash folder; spam/un-spam keep their direction). ReviveDeleted is
// preserved so a row tombstoned in its source folder by the sync
// that preceded the mirror is still claimed back live.
func retargetMailTriage(req wsmailarchive.TriageRequest, target, role string) *wsmailarchive.TriageRequest {
	revive := req.ReviveDeleted
	switch req.Action {
	case wsmailarchive.TriageMove:
		out := mailMoveTriage(req, target, role)
		out.ReviveDeleted = revive
		return out
	case wsmailarchive.TriageDelete:
		// Only soft delete retargets; permanent delete has no dest.
		req.TrashFolderExtID = target
		req.ReviveDeleted = revive
		out := req
		return &out
	case wsmailarchive.TriageSpam:
		if req.IsSpam != nil && *req.IsSpam {
			req.JunkFolderExtID = target
		} else {
			req.TargetFolderExtID = target
			req.TargetFolderRole = role
		}
		req.ReviveDeleted = revive
		out := req
		return &out
	}
	out := req
	return &out
}
