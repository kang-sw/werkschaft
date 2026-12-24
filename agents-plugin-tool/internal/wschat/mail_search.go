package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Federated mail search over the legacy ext-cache rows and the dedicated
// mail archive. The two stores are queried sequentially, each under its
// own lock/transaction — never nested, never ATTACHed — and merged in Go.
// Each side applies its own authorization filters in SQL before LIMIT, so
// denied hits cannot consume page slots or move cursors. The merged page
// uses the same canonical five-component tuple as legacy search:
// (sort_key, ext_msg_id, plugin_id, workspace_ext_id, conversation_ext_id)
// DESC, with sort_key the exact stored text (including seq), and the same
// JSON cursor encoding, so a cursor minted by one side paginates both.

type mailSearchCandidate struct {
	message           Message
	senderDisplayName string
	snippet           string
}

func candidateTuple(m Message) []string {
	return []string{m.SortKey, m.ExtMsgID, m.PluginID, m.WorkspaceExtID, m.ConversationExtID}
}

// candidateIdentity is the exact canonical five-tuple
// (sort_key, ext_msg_id, plugin_id, workspace_ext_id, conversation_ext_id)
// as a comparable array key — no separator joining, so embedded NULs or
// other bytes in IDs cannot alias distinct tuples. Components are
// compared byte-exact: both stores preserve adapter IDs verbatim
// (wsmailarchive keeps valid IDs untouched, see its identity contract),
// so a leading-space ID is a distinct principal from its trimmed
// counterpart and must never de-duplicate or borrow snippet/sender
// fields across that boundary; only an exact match may do so.
func candidateIdentity(m Message) [5]string {
	return [5]string{
		m.SortKey,
		m.ExtMsgID,
		m.PluginID,
		m.WorkspaceExtID,
		m.ConversationExtID,
	}
}

// mergeMailSearchCandidates de-duplicates by exact canonical five-tuple
// before truncation, preferring the archive copy of a mail message so its
// attachment references (blob SHA-256s / external links) survive. Chat IDs
// are unique only with conversation_ext_id (chat_messages UNIQUE includes
// it), so the same ext_msg_id in two conversations stays two hits; the
// archive copy replaces — and may borrow an empty snippet or sender
// display name from — only the legacy row with the identical tuple, never
// a different conversation's row. The result is in canonical tuple DESC
// order, truncated to limit; the returned cursor (when more distinct hits
// exist) is the last returned hit's tuple. Callers fetch limit+1 per store,
// which is sufficient: each store's own rows are five-tuple-distinct, so
// the merged distinct count reaches limit+1 whenever either side has a
// further hit.
func mergeMailSearchCandidates(legacy, archive []mailSearchCandidate, limit int) ([]mailSearchCandidate, string) {
	byTuple := map[[5]string]int{}
	merged := make([]mailSearchCandidate, 0, len(legacy)+len(archive))
	add := func(c mailSearchCandidate, prefer bool) {
		key := candidateIdentity(c.message)
		if idx, dup := byTuple[key]; dup {
			if prefer {
				merged[idx] = mailSearchCandidate{
					message:           c.message,
					senderDisplayName: firstNonEmpty(c.senderDisplayName, merged[idx].senderDisplayName),
					snippet:           firstNonEmpty(c.snippet, merged[idx].snippet),
				}
			}
			return
		}
		byTuple[key] = len(merged)
		merged = append(merged, c)
	}
	for _, c := range legacy {
		add(c, false)
	}
	for _, c := range archive {
		add(c, true)
	}
	slices.SortFunc(merged, func(a, b mailSearchCandidate) int {
		return slices.Compare(candidateTuple(b.message), candidateTuple(a.message))
	})
	nextCursor := ""
	if len(merged) > limit {
		last := merged[limit-1]
		raw, _ := json.Marshal(candidateTuple(last.message))
		nextCursor = string(raw)
		merged = merged[:limit]
	}
	return merged, nextCursor
}

// draftsFolderExclusion hides mail messages in a drafts-role folder from
// federated search. Unfinished drafts must not surface through search
// (human or agent); the dedicated mail drafts API owns that content. The
// archive side enforces the same rule on its folder_role column.
const draftsFolderExclusion = `NOT EXISTS (SELECT 1 FROM chat_conversations dc WHERE dc.plugin_id=r.plugin_id AND dc.workspace_ext_id=r.workspace_ext_id AND dc.conversation_ext_id=r.conversation_ext_id AND dc.kind='mail_folder' AND dc.folder_role='drafts')`

// authorizedMailFolders pre-queries the explicit (plugin, workspace,
// folder) tuples an agent session may read: chat_conversation_host_prefs
// rows with agent_read_opt_in=1 for the session plugin allowlist, narrowed
// by the query's workspace/conversation filters, minus workspace- and
// conversation-tombstoned scopes. An empty result is a deny-all grant;
// callers must not fall back to an unscoped archive search. Returned
// components are the prefs IDs byte-exact, matching the archive store's
// verbatim identity contract: a leading-space prefs ID grants only that
// exact folder and no trimmed counterpart.
func (s *Store) authorizedMailFolders(ctx context.Context, plugins []string, workspace, conversation string) ([]wsmailarchive.Folder, error) {
	folders := []wsmailarchive.Folder{}
	if len(plugins) == 0 {
		return folders, nil
	}
	where, args := authorizedScopeWhere(plugins, workspace, conversation)
	where += ` AND r.agent_read_opt_in=1 AND ` + authorizedConversationVisible
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		folders = []wsmailarchive.Folder{}
		rows, err := tx.QueryContext(ctx, `SELECT r.plugin_id,r.workspace_ext_id,r.conversation_ext_id FROM chat_conversation_host_prefs r WHERE `+where+` ORDER BY r.plugin_id,r.workspace_ext_id,r.conversation_ext_id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f wsmailarchive.Folder
			if err := rows.Scan(&f.PluginID, &f.WorkspaceExtID, &f.FolderExtID); err != nil {
				return err
			}
			folders = append(folders, f)
		}
		return rows.Err()
	})
	return folders, err
}

// archiveSearchCandidates runs the archive side of a federated search and
// converts hits to candidates. allowed, when non-nil, is a defence-in-depth
// re-check: parents whose archive hits must belong to an explicit grant
// set drop anything outside it, so a denied folder can never leak through
// a duplicate row even if the store query were widened later.
func (s *Store) archiveSearchCandidates(ctx context.Context, q wsmailarchive.SearchQuery, allowed map[wsmailarchive.Folder]bool) ([]mailSearchCandidate, error) {
	page, err := s.mailArchive.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	candidates := make([]mailSearchCandidate, 0, len(page.Hits))
	for _, hit := range page.Hits {
		if allowed != nil && !allowed[hitFolder(hit)] {
			continue
		}
		candidates = append(candidates, archiveCandidate(hit))
	}
	return candidates, nil
}

func hitFolder(m wsmailarchive.Message) wsmailarchive.Folder {
	return wsmailarchive.Folder{
		PluginID:       m.PluginID,
		WorkspaceExtID: m.WorkspaceExtID,
		FolderExtID:    m.FolderExtID,
	}
}

func archiveCandidate(m wsmailarchive.Message) mailSearchCandidate {
	message := messageFromArchive(m)
	return mailSearchCandidate{
		message:           message,
		senderDisplayName: message.SenderDisplayName,
		snippet:           message.PlainFallback,
	}
}

// messageFromArchive projects one archive envelope back to the public
// chat Message shape. Fields the archive does not store (client id,
// mentions, reactions, reply preview, read receipt, raw meta) keep the
// legacy column defaults; the retained MailMetaJSON restores subject and
// recipients through archiveMailMeta (which drops any raw body_html and
// takes is_starred/is_unread from the authoritative archive columns),
// while attachment references come from the archive copy so
// SHA-256/blob references resolve. A deleted-on-server archive copy is
// readable retained mail: DeletedAtMS records the server deletion and
// Archived marks the provenance, but Tombstone stays false.
func messageFromArchive(m wsmailarchive.Message) Message {
	sortText := m.CanonicalSortKeyText()
	tsMS := m.SortKey
	if tsMS == 0 {
		if prefix, _, ok := strings.Cut(sortText, ":"); ok {
			if n, err := strconv.ParseInt(prefix, 10, 64); err == nil {
				tsMS = n
			}
		}
	}
	if tsMS == 0 {
		tsMS = parseArchiveTimeMS(m.SentAt)
	}
	var seq int64
	if idx := strings.LastIndex(sortText, ":"); idx >= 0 {
		if n, err := strconv.ParseInt(sortText[idx+1:], 10, 64); err == nil {
			seq = n
		}
	}
	meta := archiveMailMeta(m)
	message := Message{
		RecordIdentity:    RecordIdentity{PluginID: m.PluginID, WorkspaceExtID: m.WorkspaceExtID},
		ConversationExtID: m.FolderExtID,
		ExtMsgID:          m.ExtMsgID,
		DeliveryState:     "committed",
		TSMS:              tsMS,
		Seq:               seq,
		SortKey:           sortText,
		MsgKind:           "user",
		SenderExtID:       m.SenderExtID,
		SenderDisplayName: m.SenderName,
		ThreadRootID:      m.ThreadRootID,
		ReplyToExtMsgID:   m.InReplyTo,
		TextMD:            m.TextMD,
		PlainFallback:     m.PlainFallback,
		Mentions:          []Mention{},
		Reactions:         []Reaction{},
		Attachments:       archiveAttachments(m),
		AttachmentNames:   m.AttachmentNames,
		MailMeta:          meta,
		DeletedAtMS:       parseArchiveTimeMS(m.ServerDeletedAt),
		Tombstone:         false,
		UpdatedAtMS:       firstNonZeroMS(parseArchiveTimeMS(m.UpdatedAt), parseArchiveTimeMS(m.ArchivedAt)),
		Archived:          true,
	}
	if meta != nil {
		message.MailSubject = meta.Subject
	}
	return message
}

func archiveAttachments(m wsmailarchive.Message) []Attachment {
	attachments := make([]Attachment, 0, len(m.Attachments))
	for _, ref := range m.Attachments {
		attachments = append(attachments, Attachment{
			ExtRef:       ref.ExtRef,
			Filename:     ref.Filename,
			Mime:         ref.MIME,
			SizeBytes:    ref.SizeBytes,
			BlobID:       ref.BlobID,
			SHA256:       ref.SHA256,
			ContentID:    ref.ContentID,
			ExternalLink: ref.ExternalLink,
			URL:          ref.URL,
		})
	}
	return attachments
}

// archiveMailMeta projects the retained mail_meta payload back to the
// public MailMeta shape. Two stale-payload hazards are neutralized here:
//
//   - is_starred/is_unread: BulkTriage updates only the archive columns,
//     so the ingest-time payload flags are stale after a toggle. The
//     columns are authoritative and overwrite (never OR with) the payload.
//   - body_html: rows archived before ingest stripping retain the raw
//     adapter HTML in MailMetaJSON. It is dropped unconditionally — the
//     sanitized body lives in its own column and search never loads it
//     (wsmailarchive searchColumns blanks it), so the mere presence of a
//     raw body is kept only as a boolean mail signal (hadBodyHTML) that
//     keeps an otherwise-empty meta non-nil, without exposing the HTML.
//
// Rows without recipient arrays fall back to the flat recipients text. A row
// with any array does not, because its text also names Cc and Bcc addresses.
func archiveMailMeta(m wsmailarchive.Message) *MailMeta {
	var meta MailMeta
	raw := strings.TrimSpace(m.MailMetaJSON)
	if raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &meta); err != nil {
			meta = MailMeta{}
		}
	}
	hadBodyHTML := meta.BodyHTML != ""
	meta.BodyHTML = ""
	if meta.Subject == "" {
		meta.Subject = m.Subject
	}
	if len(meta.To) == 0 && m.RecipientsText != "" && !hasRecipientArrays(raw) {
		meta.To = strings.Split(m.RecipientsText, ", ")
	}
	if meta.To == nil {
		meta.To = []string{}
	}
	if meta.InReplyTo == "" {
		meta.InReplyTo = m.InReplyTo
	}
	meta.IsStarred = m.IsStarred
	meta.IsUnread = m.IsUnread
	if meta.Subject == "" && len(meta.To) == 0 && len(meta.CC) == 0 && len(meta.BCC) == 0 &&
		meta.InReplyTo == "" && len(meta.References) == 0 && meta.ReplyThreadID == "" &&
		!meta.IsStarred && !meta.IsUnread && !hadBodyHTML {
		return nil
	}
	return &meta
}

// hasRecipientArrays reports whether the retained mail_meta stores recipients
// by role. It matches the json_type gate of the thread list's recipient filters.
func hasRecipientArrays(raw string) bool {
	var meta map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &meta) != nil {
		return false
	}
	for _, field := range []string{"to", "cc", "bcc"} {
		if value := meta[field]; len(value) > 0 && value[0] == '[' {
			return true
		}
	}
	return false
}

func parseArchiveTimeMS(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func firstNonZeroMS(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

// searchFederated is Store.Search with a mail archive attached: legacy
// live rows from ext-cache plus retained archive rows (including mail the
// server deleted and plugins since uninstalled), merged by exact canonical
// five-tuple with the archive copy preferred on a match. The archive side
// is scoped by the human query's plugin/workspace/conversation filters; no
// agent opt-in applies
// to the human mailbox owner. The two stores are read sequentially, each
// transaction closed before the next begins.
func (s *Store) searchFederated(ctx context.Context, q SearchQuery, terms string, cursor []string, limit int) (SearchPage, error) {
	page := SearchPage{Hits: []SearchHit{}}
	query, args := legacySearchQuery(q, terms, cursor, true)
	args = append(args, limit+1)
	var legacy []mailSearchCandidate
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		messages, err := readRows[Message](ctx, tx, query, args...)
		if err != nil {
			return err
		}
		legacy = make([]mailSearchCandidate, 0, len(messages))
		for _, m := range messages {
			legacy = append(legacy, mailSearchCandidate{message: m, snippet: m.PlainFallback})
		}
		return nil
	})
	if err != nil {
		return page, err
	}
	archiveQuery := wsmailarchive.SearchQuery{
		PluginID:       q.PluginID,
		WorkspaceExtID: q.WorkspaceID,
		FolderExtID:    q.ConversationExtID,
		Query:          q.Query,
		Limit:          limit + 1,
		Cursor:         q.Cursor,
	}
	archive, err := s.archiveSearchCandidates(ctx, archiveQuery, nil)
	if err != nil {
		return page, err
	}
	merged, nextCursor := mergeMailSearchCandidates(legacy, archive, limit)
	page.NextCursor = nextCursor
	for _, c := range merged {
		page.Hits = append(page.Hits, SearchHit{Message: c.message, Snippet: c.snippet})
	}
	return page, nil
}

// authorizedSearchFederated is AuthorizedSearch with a mail archive
// attached. Allowed (plugin, workspace, folder) tuples are pre-queried
// from agent_read_opt_in prefs (fail-closed: empty grants short-circuit
// the archive side entirely) and passed to the archive as explicit grant
// tuples, applied before LIMIT; the legacy side re-checks the same prefs
// join in its own snapshot. Archive hits are re-checked against the grant
// set after conversion, so a duplicate row in a denied folder can never
// leak a denied copy in place of an allowed one.
func (s *Store) authorizedSearchFederated(ctx context.Context, q AuthorizedSearchQuery, plugins []string, terms string, cursor []string, limit int) (AuthorizedSearchPage, error) {
	page := AuthorizedSearchPage{Hits: []AuthorizedSearchHit{}}
	folders, err := s.authorizedMailFolders(ctx, plugins, q.WorkspaceID, q.ConversationExtID)
	if err != nil {
		return page, err
	}
	var archive []mailSearchCandidate
	if len(folders) > 0 {
		allowed := make(map[wsmailarchive.Folder]bool, len(folders))
		for _, f := range folders {
			allowed[f] = true
		}
		archiveQuery := wsmailarchive.SearchQuery{
			Folders: folders,
			Query:   q.Query,
			Limit:   limit + 1,
			Cursor:  q.Cursor,
		}
		archive, err = s.archiveSearchCandidates(ctx, archiveQuery, allowed)
		if err != nil {
			return page, err
		}
	}
	query, args := authorizedLegacySearchQuery(q, plugins, terms, cursor, true)
	args = append(args, limit+1)
	var legacy []mailSearchCandidate
	err = s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		messages, err := readRows[AuthorizedMessage](ctx, tx, query, args...)
		if err != nil {
			return err
		}
		legacy = make([]mailSearchCandidate, 0, len(messages))
		for _, m := range messages {
			legacy = append(legacy, mailSearchCandidate{message: m.Message, senderDisplayName: m.SenderDisplayName, snippet: m.PlainFallback})
		}
		return nil
	})
	if err != nil {
		return page, err
	}
	merged, nextCursor := mergeMailSearchCandidates(legacy, archive, limit)
	page.NextCursor = nextCursor
	for _, c := range merged {
		page.Hits = append(page.Hits, AuthorizedSearchHit{
			AuthorizedMessage: AuthorizedMessage{Message: c.message, SenderDisplayName: c.senderDisplayName},
			Snippet:           c.snippet,
		})
	}
	return page, nil
}
