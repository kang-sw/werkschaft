package wschat

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// AI mail-draft surface (the future MCP leaf consumes these). Every
// operation is fail-closed and indistinguishable on denial
// (ErrMailDraftAccessDenied): the caller must present a nonblank session
// key that exactly equals the draft's stored link, a plugin that is both
// enabled (runtime snapshot) and allowed (caller allowlist, same helper
// as AuthorizedConversationAllowed), and — whenever the draft references
// source mail — agent_read_opt_in on EVERY folder holding any member of
// the referenced threads (SourceFoldersByReply, re-resolved at commit
// time inside the store transaction, so a moved/revoked thread denies).
//
// MCP shapes: ListLinkedMailDrafts takes session+allowlist with
// optional plugin/workspace filters; GetLinkedMailDraft and
// ProposeMailDraftEdit accept draft_id alone (PluginID/WorkspaceID
// empty) and resolve the scope from the session-restricted SQL
// by-id lookup, then run the RAM gates against the derived plugin.
// Supplied-but-blank source references deny like any other revoked
// source, on list (excluded) and on get/propose/create (denied).
//
// The session key is the trusted hosted session identity (the reply ID
// stored as ProposerSessionKey on Chat proposals); it is an identity
// check, never a credential, and it is never echoed back in AI views or
// SSE payloads.
//
// Authorization order mirrors CreateProposal's agent path: allowlist and
// snapshot checks are RAM-only and run before any draft content is read,
// so a denied caller spends no work and learns nothing.

// Focus modes for AI-created drafts (SSE + tab posture).
const (
	MailDraftFocusRequested  = "requested"
	MailDraftFocusBackground = "background"
)

// LinkedMailDraftView is the full AI-facing draft projection. It has no
// session-key field (never leak the link beyond the owner), no undo
// stack, and no pending-diff session key.
type LinkedMailDraftView struct {
	DraftID                 string                   `json:"draft_id"`
	PluginID                string                   `json:"plugin_id"`
	WorkspaceExtID          string                   `json:"workspace_ext_id"`
	Revision                int64                    `json:"revision"`
	Origin                  string                   `json:"origin"`
	TabOpen                 bool                     `json:"tab_open"`
	HasNoticeDot            bool                     `json:"has_notice_dot"`
	ReplyThreadID           string                   `json:"reply_thread_id,omitempty"`
	InReplyTo               string                   `json:"in_reply_to,omitempty"`
	SourceConversationExtID string                   `json:"source_conversation_ext_id,omitempty"`
	To                      []string                 `json:"to"`
	CC                      []string                 `json:"cc"`
	BCC                     []string                 `json:"bcc"`
	Subject                 string                   `json:"subject"`
	Body                    string                   `json:"body"`
	Attachments             []MailDraftAttachmentRef `json:"attachments"`
	HasPendingAI            bool                     `json:"has_pending_ai"`
	RecipientChanged        bool                     `json:"recipient_changed,omitempty"`
	HumanEdited             bool                     `json:"human_edited"`
	AIEdited                bool                     `json:"ai_edited"`
	CreatedAt               string                   `json:"created_at"`
	UpdatedAt               string                   `json:"updated_at"`
}

func linkedMailDraftView(ws wsmailarchive.DraftWithSide) (LinkedMailDraftView, error) {
	owner, err := mailDraftView(ws)
	if err != nil {
		return LinkedMailDraftView{}, err
	}
	out := LinkedMailDraftView{
		DraftID: owner.DraftID, PluginID: owner.PluginID, WorkspaceExtID: owner.WorkspaceExtID,
		Revision: owner.Revision, Origin: owner.Origin, TabOpen: owner.TabOpen,
		HasNoticeDot: owner.HasNoticeDot, ReplyThreadID: owner.ReplyThreadID, InReplyTo: owner.InReplyTo,
		SourceConversationExtID: owner.SourceConversationExtID,
		To:                      owner.To, CC: owner.CC, BCC: owner.BCC, Subject: owner.Subject, Body: owner.Body,
		Attachments: owner.Attachments, HumanEdited: owner.HumanEdited, AIEdited: owner.AIEdited,
		CreatedAt: owner.CreatedAt, UpdatedAt: owner.UpdatedAt,
	}
	if owner.PendingAI != nil {
		out.HasPendingAI = true
		out.RecipientChanged = owner.PendingAI.RecipientChanged
	}
	return out, nil
}

func errMailDraftDenied() error { return fmt.Errorf("%w", ErrMailDraftAccessDenied) }

// mailDraftAIChecksRAM is the RAM-only first gate: nonblank exact session
// key form, plugin allowed by the caller's allowlist, plugin enabled in
// the runtime snapshot. No RPC (no ping), no content read.
func (s *Service) mailDraftAIChecksRAM(allowedPlugins []string, pluginID, sessionKey string) error {
	if strings.TrimSpace(sessionKey) == "" || sessionKey != strings.TrimSpace(sessionKey) {
		return errMailDraftDenied()
	}
	if strings.TrimSpace(pluginID) == "" {
		return errMailDraftDenied()
	}
	if len(authorizedPlugins(allowedPlugins, pluginID)) == 0 {
		return errMailDraftDenied()
	}
	if s.runtime == nil {
		return errMailDraftDenied()
	}
	snap, ok := s.runtime.Snapshot(pluginID)
	if !ok || !snap.Enabled {
		return errMailDraftDenied()
	}
	return nil
}

// mailDraftAISessionOK reports whether sessionKey has the exact
// trusted-session form (nonblank, no surrounding whitespace). It is
// the session half of the RAM gate, usable before the plugin is known
// (draft_id-alone lookups derive the plugin from the row afterwards).
func mailDraftAISessionOK(sessionKey string) bool {
	return strings.TrimSpace(sessionKey) != "" && sessionKey == strings.TrimSpace(sessionKey)
}

// mailDraftBlankSupplied reports a reference that was supplied but is
// blank after trimming. Such a reference can never be grant-checked,
// so any draft carrying one is denied rather than silently treated
// as referencing nothing.
func mailDraftBlankSupplied(ref string) bool {
	return ref != "" && strings.TrimSpace(ref) == ""
}

// mailDraftGrantChecker memoizes per-folder agent_read_opt_in verdicts
// for one AI operation. Folder grants are keyed by plugin+workspace+
// folder, so a list spanning many drafts sharing thread folders pays
// one cache read per distinct folder, never one per draft.
type mailDraftGrantChecker struct {
	svc  *Service
	memo map[[3]string]bool
}

func (s *Service) newMailDraftGrantChecker() *mailDraftGrantChecker {
	return &mailDraftGrantChecker{svc: s, memo: map[[3]string]bool{}}
}

func (c *mailDraftGrantChecker) folderAllowed(ctx context.Context, pluginID, workspaceID, folderID string) bool {
	key := [3]string{pluginID, workspaceID, folderID}
	if v, ok := c.memo[key]; ok {
		return v
	}
	allowed, err := c.svc.AuthorizedConversationAllowed(ctx, []string{pluginID}, pluginID, workspaceID, folderID)
	v := err == nil && allowed
	c.memo[key] = v
	return v
}

// foldersOK reports whether every listed folder currently grants
// agent read. Any error verdict denies (fail-closed).
func (c *mailDraftGrantChecker) foldersOK(ctx context.Context, pluginID, workspaceID string, folderIDs []string) bool {
	for _, folderID := range folderIDs {
		if !c.folderAllowed(ctx, pluginID, workspaceID, folderID) {
			return false
		}
	}
	return true
}

// mailDraftSourceGranted checks agent_read_opt_in for the asserted source
// conversation (when present) and for EVERY folder SourceFoldersByReply
// returns for the reply references. Any resolution error, missing grant,
// supplied-but-blank reference or store error denies (fail-closed,
// undistinguished).
func (s *Service) mailDraftSourceGranted(ctx context.Context, pluginID, workspaceID, inReplyTo, replyThreadID, sourceConversationExtID string) error {
	if mailDraftBlankSupplied(inReplyTo) || mailDraftBlankSupplied(replyThreadID) || mailDraftBlankSupplied(sourceConversationExtID) {
		return errMailDraftDenied()
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return errMailDraftDenied()
	}
	folders := map[string]struct{}{}
	if sourceConversationExtID != "" {
		folders[sourceConversationExtID] = struct{}{}
	}
	if inReplyTo != "" || replyThreadID != "" {
		resolved, err := store.SourceFoldersByReply(ctx, pluginID, workspaceID, inReplyTo, replyThreadID)
		if err != nil {
			return errMailDraftDenied()
		}
		for _, folder := range resolved {
			folders[folder.FolderExtID] = struct{}{}
		}
	}
	ids := make([]string, 0, len(folders))
	for id := range folders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	checker := s.newMailDraftGrantChecker()
	if !checker.foldersOK(ctx, pluginID, workspaceID, ids) {
		return errMailDraftDenied()
	}
	return nil
}

// mailDraftFolderGrantsOK re-checks grants for an explicit folder ID list
// (used by the commit-time callback with transaction-resolved folders).
func (s *Service) mailDraftFolderGrantsOK(ctx context.Context, pluginID, workspaceID string, folderIDs []string) error {
	checker := s.newMailDraftGrantChecker()
	if !checker.foldersOK(ctx, pluginID, workspaceID, folderIDs) {
		return errMailDraftDenied()
	}
	return nil
}

// mailDraftCommitCheck builds the trusted RAM commit callback shared
// by AI create and edit: at commit time (inside the archive
// transaction, with transaction-resolved source folders) it re-checks
// the live session form, plugin allowlist and enabled snapshot, then
// every folder's current agent_read_opt_in. Lock order inside the
// callback is archive (already held by the store transaction) ->
// ext-cache read -> RAM snapshot; it never takes the per-draft lock and
// never calls back into the archive store, so it cannot invert
// against paths that hold the cache lock (batch hooks run outside
// the cache mutex by contract).
//
// beforeCommit, when non-nil, is the caller's trusted RAM-only live
// recheck (the CreateProposalInput.BeforeCommit pattern): MCP passes
// a closure that re-reads the LIVE session allowlist at commit time,
// closing the window in which AllowedPlugins (a caller snapshot) was
// captured. It receives the plugin being committed (known in this
// closure, and to the store via the transaction-resolved folders)
// and must use RAM only — no file I/O, no archive/cache calls. Any
// error it returns denies indistinguishably (ErrMailDraftAccessDenied);
// the hook's own error text is never propagated to callers.
func (s *Service) mailDraftCommitCheck(ctx context.Context, allowedPlugins []string, pluginID, workspaceID, sessionKey string, beforeCommit func(pluginID string) error) wsmailarchive.DraftCommitCheck {
	return func(sourceFolderIDs []string) error {
		if err := s.mailDraftAIChecksRAM(allowedPlugins, pluginID, sessionKey); err != nil {
			return err
		}
		if beforeCommit != nil {
			if err := beforeCommit(pluginID); err != nil {
				return errMailDraftDenied()
			}
		}
		return s.mailDraftFolderGrantsOK(ctx, pluginID, workspaceID, sourceFolderIDs)
	}
}

// mailDraftStillLinked re-verifies at return time that the draft
// read earlier in this operation is still linked to exactly
// sessionKey at the revision that was read. Anything else (unlinked,
// relinked away, edited, deleted) denies, indistinguishably.
func (s *Service) mailDraftStillLinked(ctx context.Context, store *wsmailarchive.Store, draftID, sessionKey string, revision int64) error {
	revs, err := store.LinkedDraftRevisions(ctx, sessionKey, []string{draftID})
	if err != nil {
		return errMailDraftDenied()
	}
	if rev, ok := revs[draftID]; !ok || rev != revision {
		return errMailDraftDenied()
	}
	return nil
}

// CreateLinkedMailDraftInput creates an AI-origin draft linked to exactly
// SessionKey. FocusMode is "requested" (default) or "background".
type CreateLinkedMailDraftInput struct {
	AllowedPlugins []string
	// BeforeCommit is an optional trusted RAM-only live recheck invoked
	// inside the archive transaction (see mailDraftCommitCheck). MCP
	// supplies the live session-allowlist check here; nil keeps only
	// the AllowedPlugins snapshot + snapshot/folder-grant rechecks.
	BeforeCommit            func(pluginID string) error
	PluginID                string
	WorkspaceID             string
	SessionKey              string
	SourceConversationExtID string
	ReplyThreadID           string
	InReplyTo               string
	To                      []string
	CC                      []string
	BCC                     []string
	Subject                 string
	Body                    string
	Attachments             []MailDraftAttachmentRef
	FocusMode               string
}

// CreateLinkedMailDraftResult carries the created draft plus the legacy
// alias (ProposalID == DraftID, mode "manual", status pending) the
// proposal-response leaf returns additively. No Chat row is created.
type CreateLinkedMailDraftResult struct {
	Draft      LinkedMailDraftView `json:"draft"`
	ProposalID string              `json:"proposal_id"`
	Mode       string              `json:"mode"`
	Status     string              `json:"status"`
	FocusMode  string              `json:"focus_mode"`
}

// CreateLinkedMailDraft creates a linked AI draft after the RAM gates
// and per-source-folder grants, then publishes metadata-only
// mail.draft.created carrying the focus mode and new revision.
func (s *Service) CreateLinkedMailDraft(ctx context.Context, in CreateLinkedMailDraftInput) (CreateLinkedMailDraftResult, error) {
	if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
		return CreateLinkedMailDraftResult{}, err
	}
	focus := in.FocusMode
	if focus == "" {
		focus = MailDraftFocusRequested
	}
	if focus != MailDraftFocusRequested && focus != MailDraftFocusBackground {
		return CreateLinkedMailDraftResult{}, invalid("focus_mode must be requested or background")
	}
	if err := s.mailDraftSourceGranted(ctx, in.PluginID, in.WorkspaceID, in.InReplyTo, in.ReplyThreadID, in.SourceConversationExtID); err != nil {
		return CreateLinkedMailDraftResult{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return CreateLinkedMailDraftResult{}, errMailDraftDenied()
	}
	// The commit callback re-checks the live RAM gates and grants for
	// the folders resolved inside the create transaction, closing the
	// window between the pre-check above and the insert.
	created, err := store.CreateAIDraftChecked(ctx, wsmailarchive.NewDraft{
		PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID, AILinkedSessionKey: in.SessionKey,
		TabOpen: true, HasNoticeDot: focus == MailDraftFocusBackground,
		ReplyThreadID: in.ReplyThreadID, InReplyTo: in.InReplyTo,
		To: in.To, CC: in.CC, BCC: in.BCC, Subject: in.Subject, Body: in.Body,
		Attachments: in.Attachments, SourceConversationExtID: in.SourceConversationExtID,
	}, s.mailDraftCommitCheck(ctx, in.AllowedPlugins, in.PluginID, in.WorkspaceID, in.SessionKey, in.BeforeCommit))
	if err != nil {
		if errors.Is(err, ErrMailDraftAccessDenied) {
			return CreateLinkedMailDraftResult{}, errMailDraftDenied()
		}
		if errors.Is(err, wsmailarchive.ErrDraftAccessDenied) {
			return CreateLinkedMailDraftResult{}, errMailDraftDenied()
		}
		if errors.Is(err, wsmailarchive.ErrInvalidDraft) {
			return CreateLinkedMailDraftResult{}, invalid(err.Error())
		}
		return CreateLinkedMailDraftResult{}, err
	}
	s.publishMailDraft(created, "mail.draft.created", focus)
	if err := s.mailDraftStillLinked(ctx, store, created.Draft.DraftID, in.SessionKey, created.Draft.Revision); err != nil {
		return CreateLinkedMailDraftResult{}, err
	}
	view, err := linkedMailDraftView(created)
	if err != nil {
		return CreateLinkedMailDraftResult{}, err
	}
	return CreateLinkedMailDraftResult{
		Draft: view, ProposalID: created.Draft.DraftID, Mode: "manual",
		Status: wsmailarchive.DraftAliasPending, FocusMode: focus,
	}, nil
}

// ListLinkedMailDraftsInput scopes an AI draft list to one session.
// PluginID and WorkspaceID are optional filters: empty PluginID lists
// across every allowed+enabled plugin, empty WorkspaceID across every
// workspace; a supplied filter narrows (never widens) the listing.
type ListLinkedMailDraftsInput struct {
	AllowedPlugins []string
	// BeforeCommit is an optional trusted RAM-only live recheck (see
	// CreateLinkedMailDraftInput.BeforeCommit). When set, it runs for
	// every listed plugin after filtering, immediately before the
	// summaries are returned, so MCP can re-verify the LIVE session
	// allowlist at return time; any error denies the whole list
	// indistinguishably.
	BeforeCommit func(pluginID string) error
	PluginID     string // optional
	WorkspaceID  string // optional
	SessionKey   string
	Limit        int
}

// ListLinkedMailDrafts returns bounded metadata summaries for drafts
// linked to exactly SessionKey. Unlinked and foreign drafts are never
// read (the store filters in SQL), and a draft is listed only while
// every current source folder still grants agent read: revoked,
// moved-away, unresolved or supplied-but-blank source references
// exclude the draft (never an error, never a metadata leak). The
// listing runs on lean store summaries — no body, undo stack or
// pending-diff text is ever hydrated — and source folders for all
// listed drafts resolve in one batch scan per plugin/workspace
// scope, with per-folder grant verdicts memoized for the call.
// Finally, drafts still linked at the revision read are re-verified
// before returning.
func (s *Service) ListLinkedMailDrafts(ctx context.Context, in ListLinkedMailDraftsInput) ([]MailDraftSummary, error) {
	if !mailDraftAISessionOK(in.SessionKey) {
		return nil, errMailDraftDenied()
	}
	var plugins []string
	if in.PluginID != "" {
		if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
			return nil, err
		}
		plugins = []string{in.PluginID}
	} else {
		allowed := authorizedPlugins(in.AllowedPlugins, "")
		if len(allowed) == 0 || s.runtime == nil {
			return nil, errMailDraftDenied()
		}
		for _, pluginID := range allowed {
			if snap, ok := s.runtime.Snapshot(pluginID); ok && snap.Enabled {
				plugins = append(plugins, pluginID)
			}
		}
		if len(plugins) == 0 {
			return []MailDraftSummary{}, nil
		}
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return nil, errMailDraftDenied()
	}
	limit := in.Limit
	if limit <= 0 {
		limit = wsmailarchive.DefaultDraftListLimit
	}
	if limit > wsmailarchive.MaxDraftListLimit {
		limit = wsmailarchive.MaxDraftListLimit
	}
	rows := []wsmailarchive.DraftSummary{}
	for _, pluginID := range plugins {
		page, err := store.ListLinkedDraftSummaries(ctx, in.SessionKey, pluginID, in.WorkspaceID, limit)
		if err != nil {
			return nil, err
		}
		rows = append(rows, page...)
	}
	if len(plugins) > 1 {
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].UpdatedAt != rows[j].UpdatedAt {
				return rows[i].UpdatedAt > rows[j].UpdatedAt
			}
			return rows[i].DraftID < rows[j].DraftID
		})
		if len(rows) > limit {
			rows = rows[:limit]
		}
	}
	kept, err := s.filterLinkedSummariesBySourceGrants(ctx, store, rows)
	if err != nil {
		return nil, err
	}
	// Re-verify the link at return time: a draft unlinked or edited
	// after the summary query must not be listed.
	if len(kept) > 0 {
		ids := make([]string, 0, len(kept))
		for _, row := range kept {
			ids = append(ids, row.DraftID)
		}
		revs, err := store.LinkedDraftRevisions(ctx, in.SessionKey, ids)
		if err != nil {
			return nil, errMailDraftDenied()
		}
		still := kept[:0]
		for _, row := range kept {
			if rev, ok := revs[row.DraftID]; ok && rev == row.Revision {
				still = append(still, row)
			}
		}
		kept = still
	}
	if in.BeforeCommit != nil {
		for _, pluginID := range plugins {
			if err := in.BeforeCommit(pluginID); err != nil {
				return nil, errMailDraftDenied()
			}
		}
	}
	out := make([]MailDraftSummary, 0, len(kept))
	for _, row := range kept {
		out = append(out, mailDraftSummaryFromStore(row))
	}
	return out, nil
}

// filterLinkedSummariesBySourceGrants keeps only summaries whose
// every current source folder grants agent read. Drafts are grouped
// by plugin/workspace scope; each group resolves all of its distinct
// reply references in one batch scan, and folder verdicts are
// memoized across the whole call.
func (s *Service) filterLinkedSummariesBySourceGrants(ctx context.Context, store *wsmailarchive.Store, rows []wsmailarchive.DraftSummary) ([]wsmailarchive.DraftSummary, error) {
	checker := s.newMailDraftGrantChecker()
	keep := make([]bool, len(rows))
	type scopeKey struct{ pluginID, workspaceID string }
	groups := map[scopeKey][]int{} // row indices per scope
	var scopes []scopeKey
	for i, row := range rows {
		key := scopeKey{row.PluginID, row.WorkspaceExtID}
		if _, seen := groups[key]; !seen {
			scopes = append(scopes, key)
		}
		groups[key] = append(groups[key], i)
	}
	for _, scope := range scopes {
		idxs := groups[scope]
		// Distinct reply references in this scope, one batch scan.
		refIndex := map[wsmailarchive.ReplyRef]int{}
		var refs []wsmailarchive.ReplyRef
		rowRef := make([]int, len(idxs)) // per-row ref index, -1 = no refs
		for j, i := range idxs {
			row := rows[i]
			rowRef[j] = -1
			if mailDraftBlankSupplied(row.InReplyTo) || mailDraftBlankSupplied(row.ReplyThreadID) ||
				mailDraftBlankSupplied(row.Side.SourceConversationExtID) {
				continue // keep[i] stays false
			}
			if row.InReplyTo != "" || row.ReplyThreadID != "" {
				ref := wsmailarchive.ReplyRef{InReplyTo: row.InReplyTo, ReplyThreadID: row.ReplyThreadID}
				if at, ok := refIndex[ref]; ok {
					rowRef[j] = at
				} else {
					refIndex[ref] = len(refs)
					rowRef[j] = len(refs)
					refs = append(refs, ref)
				}
			}
		}
		var lookups []wsmailarchive.SourceFoldersLookup
		if len(refs) > 0 {
			var err error
			lookups, err = store.SourceFoldersByReplyBatch(ctx, scope.pluginID, scope.workspaceID, refs)
			if err != nil {
				return nil, err
			}
		}
		for j, i := range idxs {
			row := rows[i]
			if mailDraftBlankSupplied(row.InReplyTo) || mailDraftBlankSupplied(row.ReplyThreadID) ||
				mailDraftBlankSupplied(row.Side.SourceConversationExtID) {
				continue
			}
			folders := []string{}
			if row.Side.SourceConversationExtID != "" {
				folders = append(folders, row.Side.SourceConversationExtID)
			}
			if rowRef[j] >= 0 {
				lookup := lookups[rowRef[j]]
				if !lookup.Resolved {
					continue
				}
				for _, f := range lookup.Folders {
					folders = append(folders, f.FolderExtID)
				}
			}
			keep[i] = checker.foldersOK(ctx, scope.pluginID, scope.workspaceID, folders)
		}
	}
	out := make([]wsmailarchive.DraftSummary, 0, len(rows))
	for i, row := range rows {
		if keep[i] {
			out = append(out, row)
		}
	}
	return out, nil
}

// GetLinkedMailDraftInput identifies one AI-readable draft.
// PluginID and WorkspaceID are optional filters: when both are
// supplied the scoped SQL lookup is used (prior shape); when either
// is empty the draft is resolved by draft_id alone through the
// session-restricted SQL lookup and any supplied filter must match
// the row's scope. MCP get-by-id uses the all-empty form.
type GetLinkedMailDraftInput struct {
	AllowedPlugins []string
	// BeforeCommit is an optional trusted RAM-only live recheck (see
	// CreateLinkedMailDraftInput.BeforeCommit). When set, it runs with
	// the resolved draft's plugin immediately before the view is
	// returned, so MCP can re-verify the LIVE session allowlist at
	// return time; any error denies indistinguishably.
	BeforeCommit func(pluginID string) error
	PluginID     string // optional
	WorkspaceID  string // optional
	SessionKey   string
	DraftID      string
}

// resolveLinkedDraftForAI resolves the draft an AI get/propose may
// act on and its effective scope. The session form is checked first;
// when a plugin is supplied the RAM gates run before any content
// read, otherwise the session-restricted by-id lookup runs first and
// the RAM gates check the derived plugin before anything is
// returned. Every denial is the same error.
func (s *Service) resolveLinkedDraftForAI(ctx context.Context, allowedPlugins []string, pluginID, workspaceID, sessionKey, draftID string) (wsmailarchive.DraftWithSide, string, string, error) {
	if !mailDraftAISessionOK(sessionKey) {
		return wsmailarchive.DraftWithSide{}, "", "", errMailDraftDenied()
	}
	if pluginID != "" {
		if err := s.mailDraftAIChecksRAM(allowedPlugins, pluginID, sessionKey); err != nil {
			return wsmailarchive.DraftWithSide{}, "", "", err
		}
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return wsmailarchive.DraftWithSide{}, "", "", errMailDraftDenied()
	}
	var got wsmailarchive.DraftWithSide
	var found bool
	if pluginID != "" && workspaceID != "" {
		got, found, err = store.GetLinkedDraftWithSide(ctx, pluginID, workspaceID, draftID, sessionKey)
	} else {
		got, found, err = store.GetLinkedDraftByIDWithSide(ctx, draftID, sessionKey)
	}
	if err != nil {
		return wsmailarchive.DraftWithSide{}, "", "", err
	}
	if !found {
		return wsmailarchive.DraftWithSide{}, "", "", errMailDraftDenied()
	}
	if pluginID != "" && got.Draft.PluginID != pluginID {
		return wsmailarchive.DraftWithSide{}, "", "", errMailDraftDenied()
	}
	if workspaceID != "" && got.Draft.WorkspaceExtID != workspaceID {
		return wsmailarchive.DraftWithSide{}, "", "", errMailDraftDenied()
	}
	if pluginID == "" {
		if err := s.mailDraftAIChecksRAM(allowedPlugins, got.Draft.PluginID, sessionKey); err != nil {
			return wsmailarchive.DraftWithSide{}, "", "", err
		}
	}
	return got, got.Draft.PluginID, got.Draft.WorkspaceExtID, nil
}

// GetLinkedMailDraft returns the full AI view only when the draft is
// linked to exactly SessionKey AND every current source folder still
// grants agent read. All denials are the same error.
func (s *Service) GetLinkedMailDraft(ctx context.Context, in GetLinkedMailDraftInput) (LinkedMailDraftView, error) {
	got, pluginID, workspaceID, err := s.resolveLinkedDraftForAI(ctx, in.AllowedPlugins, in.PluginID, in.WorkspaceID, in.SessionKey, in.DraftID)
	if err != nil {
		return LinkedMailDraftView{}, err
	}
	if err := s.mailDraftSourceGranted(ctx, pluginID, workspaceID, got.Draft.InReplyTo, got.Draft.ReplyThreadID, got.Side.SourceConversationExtID); err != nil {
		return LinkedMailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return LinkedMailDraftView{}, errMailDraftDenied()
	}
	if err := s.mailDraftStillLinked(ctx, store, in.DraftID, in.SessionKey, got.Draft.Revision); err != nil {
		return LinkedMailDraftView{}, err
	}
	if in.BeforeCommit != nil {
		if err := in.BeforeCommit(pluginID); err != nil {
			return LinkedMailDraftView{}, errMailDraftDenied()
		}
	}
	return linkedMailDraftView(got)
}

// ProposeMailDraftEditInput is one AI edit proposal. ExpectedRevision is
// the revision the proposal was computed against; it is rechecked
// atomically with the session link at commit. PluginID/WorkspaceID
// are optional filters (see GetLinkedMailDraftInput).
type ProposeMailDraftEditInput struct {
	AllowedPlugins []string
	// BeforeCommit is an optional trusted RAM-only live recheck invoked
	// inside the archive transaction (see mailDraftCommitCheck). MCP
	// supplies the live session-allowlist check here.
	BeforeCommit     func(pluginID string) error
	PluginID         string // optional
	WorkspaceID      string // optional
	SessionKey       string
	DraftID          string
	ExpectedRevision int64
	Summary          string
	Subject          *string
	Body             *string
	To               *[]string
	CC               *[]string
	BCC              *[]string
}

// ProposeMailDraftEditResult reports whether the proposal filled the
// draft immediately (untouched) or attached a pending diff, plus the
// post-commit AI view (revision bumped either way).
type ProposeMailDraftEditResult struct {
	Draft      LinkedMailDraftView `json:"draft"`
	DirectFill bool                `json:"direct_fill"`
}

// ProposeMailDraftEdit commits one AI proposal. PluginID/WorkspaceID
// are optional filters with the same semantics as
// GetLinkedMailDraftInput (MCP propose-by-id passes neither).
// Pre-checks (link via the SQL-filtered read, source-folder grants)
// run before the transaction; the store then rechecks link+revision
// atomically and re-resolves the source folders — thread folders and
// the source-conversation folder from the in-transaction side row —
// and the commit callback rechecks enabled/allowed (RAM) plus
// per-folder grants for the transaction-resolved folders — the
// CreateProposal BeforeCommit pattern. A same-session stale revision
// surfaces as a typed conflict carrying the current revision; every
// other denial is uniform.
func (s *Service) ProposeMailDraftEdit(ctx context.Context, in ProposeMailDraftEditInput) (ProposeMailDraftEditResult, error) {
	pre, pluginID, workspaceID, err := s.resolveLinkedDraftForAI(ctx, in.AllowedPlugins, in.PluginID, in.WorkspaceID, in.SessionKey, in.DraftID)
	if err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	if err := s.mailDraftSourceGranted(ctx, pluginID, workspaceID, pre.Draft.InReplyTo, pre.Draft.ReplyThreadID, pre.Side.SourceConversationExtID); err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return ProposeMailDraftEditResult{}, errMailDraftDenied()
	}

	release, err := s.acquireMailDraftLock(ctx, in.DraftID)
	if err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	defer release()
	updated, directFill, err := store.ProposeDraftEdit(ctx, pluginID, workspaceID, in.DraftID, in.SessionKey, in.ExpectedRevision,
		wsmailarchive.DraftAIProposal{
			Summary: in.Summary, Subject: in.Subject, Body: in.Body,
			To: in.To, CC: in.CC, BCC: in.BCC,
		},
		s.mailDraftCommitCheck(ctx, in.AllowedPlugins, pluginID, workspaceID, in.SessionKey, in.BeforeCommit))
	if err != nil {
		if errors.Is(err, ErrMailDraftAccessDenied) {
			return ProposeMailDraftEditResult{}, errMailDraftDenied()
		}
		var conflict *wsmailarchive.DraftRevisionConflict
		if errors.As(err, &conflict) {
			return ProposeMailDraftEditResult{}, &MailDraftRevisionConflictError{
				DraftID: conflict.DraftID, CurrentRevision: conflict.CurrentRevision, ExpectedRevision: conflict.ExpectedRevision,
			}
		}
		if errors.Is(err, wsmailarchive.ErrDraftAccessDenied) || errors.Is(err, wsmailarchive.ErrDraftNotFound) {
			return ProposeMailDraftEditResult{}, errMailDraftDenied()
		}
		return ProposeMailDraftEditResult{}, err
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	// The edit committed under the link; re-verify it at return time so
	// a post-commit unlink cannot leak the resulting view.
	if err := s.mailDraftStillLinked(ctx, store, in.DraftID, in.SessionKey, updated.Draft.Revision); err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	view, err := linkedMailDraftView(updated)
	if err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	return ProposeMailDraftEditResult{Draft: view, DirectFill: directFill}, nil
}
