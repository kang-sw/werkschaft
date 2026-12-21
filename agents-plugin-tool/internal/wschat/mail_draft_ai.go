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

// mailDraftSourceGranted checks agent_read_opt_in for the asserted source
// conversation (when present) and for EVERY folder SourceFoldersByReply
// returns for the reply references. Any resolution error, missing grant
// or store error denies (fail-closed, undistinguished).
func (s *Service) mailDraftSourceGranted(ctx context.Context, pluginID, workspaceID, inReplyTo, replyThreadID, sourceConversationExtID string) error {
	store, err := s.mailDraftStore()
	if err != nil {
		return errMailDraftDenied()
	}
	folders := map[string]struct{}{}
	if strings.TrimSpace(sourceConversationExtID) != "" {
		folders[sourceConversationExtID] = struct{}{}
	}
	if strings.TrimSpace(inReplyTo) != "" || strings.TrimSpace(replyThreadID) != "" {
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
	for _, folderID := range ids {
		allowed, err := s.AuthorizedConversationAllowed(ctx, []string{pluginID}, pluginID, workspaceID, folderID)
		if err != nil || !allowed {
			return errMailDraftDenied()
		}
	}
	return nil
}

// mailDraftFolderGrantsOK re-checks grants for an explicit folder ID list
// (used by the commit-time callback with transaction-resolved folders).
func (s *Service) mailDraftFolderGrantsOK(ctx context.Context, pluginID, workspaceID string, folderIDs []string) error {
	for _, folderID := range folderIDs {
		allowed, err := s.AuthorizedConversationAllowed(ctx, []string{pluginID}, pluginID, workspaceID, folderID)
		if err != nil || !allowed {
			return errMailDraftDenied()
		}
	}
	return nil
}

// CreateLinkedMailDraftInput creates an AI-origin draft linked to exactly
// SessionKey. FocusMode is "requested" (default) or "background".
type CreateLinkedMailDraftInput struct {
	AllowedPlugins          []string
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
	created, err := store.CreateAIDraft(ctx, wsmailarchive.NewDraft{
		PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID, AILinkedSessionKey: in.SessionKey,
		TabOpen: true, HasNoticeDot: focus == MailDraftFocusBackground,
		ReplyThreadID: in.ReplyThreadID, InReplyTo: in.InReplyTo,
		To: in.To, CC: in.CC, BCC: in.BCC, Subject: in.Subject, Body: in.Body,
		Attachments: in.Attachments, SourceConversationExtID: in.SourceConversationExtID,
	})
	if err != nil {
		if errors.Is(err, wsmailarchive.ErrInvalidDraft) {
			return CreateLinkedMailDraftResult{}, invalid(err.Error())
		}
		return CreateLinkedMailDraftResult{}, err
	}
	s.publishMailDraft(created, "mail.draft.created", focus)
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
type ListLinkedMailDraftsInput struct {
	AllowedPlugins []string
	PluginID       string
	WorkspaceID    string
	SessionKey     string
	Limit          int
}

// ListLinkedMailDrafts returns bounded metadata summaries for drafts
// linked to exactly SessionKey. Unlinked and foreign drafts are never
// read (the store filters in SQL).
func (s *Service) ListLinkedMailDrafts(ctx context.Context, in ListLinkedMailDraftsInput) ([]MailDraftSummary, error) {
	if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
		return nil, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return nil, errMailDraftDenied()
	}
	rows, err := store.ListDraftsWithSideBounded(ctx, in.PluginID, in.WorkspaceID, in.SessionKey, true, in.Limit)
	if err != nil {
		return nil, err
	}
	out := make([]MailDraftSummary, 0, len(rows))
	for _, row := range rows {
		summary, err := mailDraftSummary(row)
		if err != nil {
			return nil, err
		}
		out = append(out, summary)
	}
	return out, nil
}

// GetLinkedMailDraftInput identifies one AI-readable draft.
type GetLinkedMailDraftInput struct {
	AllowedPlugins []string
	PluginID       string
	WorkspaceID    string
	SessionKey     string
	DraftID        string
}

// GetLinkedMailDraft returns the full AI view only when the draft is
// linked to exactly SessionKey AND every current source folder still
// grants agent read. All denials are the same error.
func (s *Service) GetLinkedMailDraft(ctx context.Context, in GetLinkedMailDraftInput) (LinkedMailDraftView, error) {
	if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
		return LinkedMailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return LinkedMailDraftView{}, errMailDraftDenied()
	}
	got, found, err := store.GetLinkedDraftWithSide(ctx, in.PluginID, in.WorkspaceID, in.DraftID, in.SessionKey)
	if err != nil {
		return LinkedMailDraftView{}, err
	}
	if !found {
		return LinkedMailDraftView{}, errMailDraftDenied()
	}
	if err := s.mailDraftSourceGranted(ctx, in.PluginID, in.WorkspaceID, got.Draft.InReplyTo, got.Draft.ReplyThreadID, got.Side.SourceConversationExtID); err != nil {
		return LinkedMailDraftView{}, err
	}
	return linkedMailDraftView(got)
}

// ProposeMailDraftEditInput is one AI edit proposal. ExpectedRevision is
// the revision the proposal was computed against; it is rechecked
// atomically with the session link at commit.
type ProposeMailDraftEditInput struct {
	AllowedPlugins   []string
	PluginID         string
	WorkspaceID      string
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

// ProposeMailDraftEdit commits one AI proposal. Pre-checks (link via the
// SQL-filtered read, source-folder grants) run before the transaction;
// the store then rechecks link+revision atomically and re-resolves the
// source folders inside the transaction, and the commit callback
// rechecks enabled/allowed (RAM) plus per-folder grants for the
// transaction-resolved folders — the CreateProposal BeforeCommit pattern.
// A same-session stale revision surfaces as a typed conflict carrying the
// current revision; every other denial is uniform.
func (s *Service) ProposeMailDraftEdit(ctx context.Context, in ProposeMailDraftEditInput) (ProposeMailDraftEditResult, error) {
	if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return ProposeMailDraftEditResult{}, errMailDraftDenied()
	}
	pre, found, err := store.GetLinkedDraftWithSide(ctx, in.PluginID, in.WorkspaceID, in.DraftID, in.SessionKey)
	if err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	if !found {
		return ProposeMailDraftEditResult{}, errMailDraftDenied()
	}
	if err := s.mailDraftSourceGranted(ctx, in.PluginID, in.WorkspaceID, pre.Draft.InReplyTo, pre.Draft.ReplyThreadID, pre.Side.SourceConversationExtID); err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	sourceConversation := pre.Side.SourceConversationExtID

	s.mailDraftMu.Lock()
	defer s.mailDraftMu.Unlock()
	updated, directFill, err := store.ProposeDraftEdit(ctx, in.PluginID, in.WorkspaceID, in.DraftID, in.SessionKey, in.ExpectedRevision,
		wsmailarchive.DraftAIProposal{
			Summary: in.Summary, Subject: in.Subject, Body: in.Body,
			To: in.To, CC: in.CC, BCC: in.BCC,
		},
		func(sourceFolderIDs []string) error {
			// Commit-time recheck (inside the archive transaction; this
			// callback reads only RAM + the ext-cache grant prefs).
			if err := s.mailDraftAIChecksRAM(in.AllowedPlugins, in.PluginID, in.SessionKey); err != nil {
				return err
			}
			if err := s.mailDraftFolderGrantsOK(ctx, in.PluginID, in.WorkspaceID, sourceFolderIDs); err != nil {
				return err
			}
			if strings.TrimSpace(sourceConversation) != "" {
				return s.mailDraftFolderGrantsOK(ctx, in.PluginID, in.WorkspaceID, []string{sourceConversation})
			}
			return nil
		})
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
	view, err := linkedMailDraftView(updated)
	if err != nil {
		return ProposeMailDraftEditResult{}, err
	}
	return ProposeMailDraftEditResult{Draft: view, DirectFill: directFill}, nil
}
