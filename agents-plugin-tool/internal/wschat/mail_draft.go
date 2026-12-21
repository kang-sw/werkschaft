package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Local mail drafts: the human (dashboard owner) surface plus the shared
// projections/errors the AI surface (mail_draft_ai.go) and the human send
// (mail_draft_send.go) build on. Drafts live only in the mail-archive
// store (wsmailarchive mail_drafts + its mail_draft_side companion); no
// chat_proposals row is ever created for a draft.
//
// Privacy: a human-started draft defaults unlinked (private). Only the
// owner-facing views in this file expose the linked session key, and no
// view ever exposes the undo stack or a filesystem path. Attachments are
// canonical archive references (SHA-256 of a scope-owned committed blob,
// or an external-link URL) — never raw paths.

// ErrMailDraftNotFound reports a draft absent in the named scope.
var ErrMailDraftNotFound = errors.New("wschat: mail draft not found")

// ErrMailDraftAccessDenied is the single fail-closed error for the AI
// draft surface: unlinked, foreign-session, revoked-source and
// plugin-disabled cases are intentionally indistinguishable.
var ErrMailDraftAccessDenied = errors.New("wschat: mail draft access denied")

// ErrMailDraftRevisionConflict is matched (errors.Is) by
// *MailDraftRevisionConflictError.
var ErrMailDraftRevisionConflict = errors.New("wschat: mail draft revision conflict")

// MailDraftRevisionConflictError carries the current revision for the
// caller's 409 handling. It is only produced for a caller already proven
// entitled to the draft (the owner, or the exactly linked AI session).
type MailDraftRevisionConflictError struct {
	DraftID          string
	CurrentRevision  int64
	ExpectedRevision int64
}

func (e *MailDraftRevisionConflictError) Error() string {
	return fmt.Sprintf("%s: draft %q at revision %d, expected %d",
		ErrMailDraftRevisionConflict, e.DraftID, e.CurrentRevision, e.ExpectedRevision)
}

func (e *MailDraftRevisionConflictError) Is(target error) bool {
	return target == ErrMailDraftRevisionConflict
}

// MailDraftAttachmentRef re-exports the archive-canonical attachment
// reference shape (scope-owned blob SHA-256 or external link, no paths).
type MailDraftAttachmentRef = wsmailarchive.DraftAttachmentRef

// MailDraftView is the owner-facing full draft projection. It never
// carries the undo stack. PendingAI.SessionKey is shown only here (the
// owner): the AI projection omits the session key entirely.
type MailDraftView struct {
	DraftID                 string                   `json:"draft_id"`
	PluginID                string                   `json:"plugin_id"`
	WorkspaceExtID          string                   `json:"workspace_ext_id"`
	Revision                int64                    `json:"revision"`
	Origin                  string                   `json:"origin"`
	AILinkedSessionKey      string                   `json:"ai_linked_session_key,omitempty"`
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
	PendingAI               *PendingAIDiff           `json:"pending_ai,omitempty"`
	HumanEdited             bool                     `json:"human_edited"`
	AIEdited                bool                     `json:"ai_edited"`
	LastEditedBy            string                   `json:"last_edited_by,omitempty"`
	AliasState              string                   `json:"alias_state"`
	CreatedAt               string                   `json:"created_at"`
	UpdatedAt               string                   `json:"updated_at"`
}

// MailDraftSummary is the bounded list projection: metadata and counts
// only — no body, no pending-diff text, no blob references, no session
// key. Lists hydrate nothing beyond the listed drafts' own rows.
type MailDraftSummary struct {
	DraftID                 string `json:"draft_id"`
	PluginID                string `json:"plugin_id"`
	WorkspaceExtID          string `json:"workspace_ext_id"`
	Revision                int64  `json:"revision"`
	Origin                  string `json:"origin"`
	TabOpen                 bool   `json:"tab_open"`
	HasNoticeDot            bool   `json:"has_notice_dot"`
	ReplyThreadID           string `json:"reply_thread_id,omitempty"`
	InReplyTo               string `json:"in_reply_to,omitempty"`
	SourceConversationExtID string `json:"source_conversation_ext_id,omitempty"`
	Subject                 string `json:"subject"`
	ToCount                 int    `json:"to_count"`
	CCCount                 int    `json:"cc_count"`
	BCCCount                int    `json:"bcc_count"`
	AttachmentCount         int    `json:"attachment_count"`
	HasPendingAI            bool   `json:"has_pending_ai"`
	RecipientChanged        bool   `json:"recipient_changed,omitempty"`
	HumanEdited             bool   `json:"human_edited"`
	AIEdited                bool   `json:"ai_edited"`
	UpdatedAt               string `json:"updated_at"`
}

// MailDraftEvent is the metadata-only SSE payload for draft lifecycle
// events (mail.draft.created|updated|deleted). It carries the revision so
// dashboards can drop stale events, and never body content, recipients,
// attachment references, the session key, or any server path.
type MailDraftEvent struct {
	DraftID          string `json:"draft_id"`
	PluginID         string `json:"plugin_id"`
	WorkspaceExtID   string `json:"workspace_ext_id"`
	Revision         int64  `json:"revision"`
	Origin           string `json:"origin"`
	TabOpen          bool   `json:"tab_open"`
	HasNoticeDot     bool   `json:"has_notice_dot"`
	FocusMode        string `json:"focus_mode,omitempty"`
	HasPendingAI     bool   `json:"has_pending_ai,omitempty"`
	RecipientChanged bool   `json:"recipient_changed,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

func (s *Service) mailDraftStore() (*wsmailarchive.Store, error) {
	if s.mailArchive != nil {
		return s.mailArchive, nil
	}
	if s.opts.MailArchive != nil {
		return s.opts.MailArchive, nil
	}
	return nil, ErrMailArchiveUnavailable
}

func mapMailDraftErr(err error) error {
	if err == nil {
		return nil
	}
	var conflict *wsmailarchive.DraftRevisionConflict
	if errors.As(err, &conflict) {
		return &MailDraftRevisionConflictError{
			DraftID: conflict.DraftID, CurrentRevision: conflict.CurrentRevision, ExpectedRevision: conflict.ExpectedRevision,
		}
	}
	switch {
	case errors.Is(err, wsmailarchive.ErrDraftNotFound):
		return fmt.Errorf("%w", ErrMailDraftNotFound)
	case errors.Is(err, wsmailarchive.ErrDraftAccessDenied):
		return fmt.Errorf("%w", ErrMailDraftAccessDenied)
	case errors.Is(err, wsmailarchive.ErrInvalidDraft):
		return invalid(err.Error())
	default:
		return err
	}
}

func parseMailDraftRecipients(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, invalid("corrupt draft recipients")
	}
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

func parseMailDraftAttachments(d wsmailarchive.Draft) ([]MailDraftAttachmentRef, error) {
	if strings.TrimSpace(d.AttachmentsJSON) == "" {
		return []MailDraftAttachmentRef{}, nil
	}
	var out []MailDraftAttachmentRef
	if err := json.Unmarshal([]byte(d.AttachmentsJSON), &out); err != nil {
		return nil, invalid("corrupt draft attachments")
	}
	if out == nil {
		return []MailDraftAttachmentRef{}, nil
	}
	return out, nil
}

func parseMailDraftPending(d wsmailarchive.Draft) (*PendingAIDiff, error) {
	if strings.TrimSpace(d.PendingAIDiffJSON) == "" {
		return nil, nil
	}
	var p PendingAIDiff
	if err := json.Unmarshal([]byte(d.PendingAIDiffJSON), &p); err != nil {
		return nil, invalid("corrupt pending AI diff")
	}
	if p.ProposedTo == nil {
		p.ProposedTo = []string{}
	}
	if p.ProposedCC == nil {
		p.ProposedCC = []string{}
	}
	if p.ProposedBCC == nil {
		p.ProposedBCC = []string{}
	}
	return &p, nil
}

func mailDraftView(ws wsmailarchive.DraftWithSide) (MailDraftView, error) {
	d := ws.Draft
	to, err := parseMailDraftRecipients(d.ToJSON)
	if err != nil {
		return MailDraftView{}, err
	}
	cc, err := parseMailDraftRecipients(d.CcJSON)
	if err != nil {
		return MailDraftView{}, err
	}
	bcc, err := parseMailDraftRecipients(d.BccJSON)
	if err != nil {
		return MailDraftView{}, err
	}
	atts, err := parseMailDraftAttachments(d)
	if err != nil {
		return MailDraftView{}, err
	}
	pending, err := parseMailDraftPending(d)
	if err != nil {
		return MailDraftView{}, err
	}
	return MailDraftView{
		DraftID: d.DraftID, PluginID: d.PluginID, WorkspaceExtID: d.WorkspaceExtID,
		Revision: d.Revision, Origin: d.Origin, AILinkedSessionKey: d.AILinkedSessionKey,
		TabOpen: d.TabOpen, HasNoticeDot: d.HasNoticeDot,
		ReplyThreadID: d.ReplyThreadID, InReplyTo: d.InReplyTo,
		SourceConversationExtID: ws.Side.SourceConversationExtID,
		To:                      to, CC: cc, BCC: bcc, Subject: d.Subject, Body: d.Body,
		Attachments: atts, PendingAI: pending,
		HumanEdited: ws.Side.HumanEdited, AIEdited: ws.Side.AIEdited, LastEditedBy: ws.Side.LastEditedBy,
		AliasState: ws.Side.EffectiveAliasState(true),
		CreatedAt:  d.CreatedAt, UpdatedAt: d.UpdatedAt,
	}, nil
}

// mailDraftSummaryFromStore projects the store's lean DraftSummary.
// The summary path never parses body, undo-stack or pending-diff JSON:
// counts and pending flags were computed in SQL by the store.
func mailDraftSummaryFromStore(sum wsmailarchive.DraftSummary) MailDraftSummary {
	return MailDraftSummary{
		DraftID: sum.DraftID, PluginID: sum.PluginID, WorkspaceExtID: sum.WorkspaceExtID,
		Revision: sum.Revision, Origin: sum.Origin, TabOpen: sum.TabOpen, HasNoticeDot: sum.HasNoticeDot,
		ReplyThreadID: sum.ReplyThreadID, InReplyTo: sum.InReplyTo,
		SourceConversationExtID: sum.Side.SourceConversationExtID,
		Subject:                 sum.Subject, ToCount: sum.ToCount, CCCount: sum.CCCount, BCCCount: sum.BCCCount,
		AttachmentCount: sum.AttachmentCount, HasPendingAI: sum.HasPendingAI,
		RecipientChanged: sum.RecipientChanged, HumanEdited: sum.Side.HumanEdited, AIEdited: sum.Side.AIEdited,
		UpdatedAt: sum.UpdatedAt,
	}
}

func mailDraftEventOf(d wsmailarchive.Draft, pending *PendingAIDiff, focusMode string) MailDraftEvent {
	ev := MailDraftEvent{
		DraftID: d.DraftID, PluginID: d.PluginID, WorkspaceExtID: d.WorkspaceExtID,
		Revision: d.Revision, Origin: d.Origin, TabOpen: d.TabOpen, HasNoticeDot: d.HasNoticeDot,
		FocusMode: focusMode, UpdatedAt: d.UpdatedAt,
	}
	if pending != nil {
		ev.HasPendingAI = true
		ev.RecipientChanged = pending.RecipientChanged
	}
	return ev
}

func (s *Service) publishMailDraft(ws wsmailarchive.DraftWithSide, kind, focusMode string) {
	pending, err := parseMailDraftPending(ws.Draft)
	if err != nil {
		return
	}
	s.publish(ws.Draft.PluginID, kind, mailDraftEventOf(ws.Draft, pending, focusMode))
}

// CreateMailDraftInput creates a human draft. It defaults private
// (unlinked); TabOpen defaults to true when TabOpen is nil.
type CreateMailDraftInput struct {
	PluginID                string
	WorkspaceID             string
	SourceConversationExtID string
	ReplyThreadID           string
	InReplyTo               string
	To                      []string
	CC                      []string
	BCC                     []string
	Subject                 string
	Body                    string
	Attachments             []MailDraftAttachmentRef
	TabOpen                 *bool
}

func validateMailDraftScope(pluginID, workspaceID, draftID string) error {
	if strings.TrimSpace(pluginID) == "" || strings.TrimSpace(workspaceID) == "" {
		return invalid("plugin_id and workspace_id are required")
	}
	if draftID != "" && strings.TrimSpace(draftID) == "" {
		return invalid("draft_id is blank")
	}
	return nil
}

// CreateMailDraft creates a private-by-default human draft and publishes
// mail.draft.created (metadata only).
func (s *Service) CreateMailDraft(ctx context.Context, in CreateMailDraftInput) (MailDraftView, error) {
	if err := validateMailDraftScope(in.PluginID, in.WorkspaceID, ""); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	tabOpen := true
	if in.TabOpen != nil {
		tabOpen = *in.TabOpen
	}
	created, err := store.CreateDraftWithSide(ctx, wsmailarchive.NewDraft{
		PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID, Origin: "human",
		TabOpen: tabOpen, ReplyThreadID: in.ReplyThreadID, InReplyTo: in.InReplyTo,
		To: in.To, CC: in.CC, BCC: in.BCC, Subject: in.Subject, Body: in.Body,
		Attachments: in.Attachments, SourceConversationExtID: in.SourceConversationExtID,
	})
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(created, "mail.draft.created", "")
	return mailDraftView(created)
}

// GetMailDraft returns the full owner view of one draft.
func (s *Service) GetMailDraft(ctx context.Context, pluginID, workspaceID, draftID string) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	got, found, err := store.GetDraftWithSide(ctx, pluginID, workspaceID, draftID)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	if !found {
		return MailDraftView{}, fmt.Errorf("%w", ErrMailDraftNotFound)
	}
	return mailDraftView(got)
}

// ListMailDrafts returns bounded metadata summaries (newest first). The
// limit is clamped by the store; lists never hydrate bodies, pending
// diffs or blob references.
func (s *Service) ListMailDrafts(ctx context.Context, pluginID, workspaceID string, limit int) ([]MailDraftSummary, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, ""); err != nil {
		return nil, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return nil, err
	}
	rows, err := store.ListDraftSummariesBounded(ctx, pluginID, workspaceID, limit)
	if err != nil {
		return nil, mapMailDraftErr(err)
	}
	out := make([]MailDraftSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, mailDraftSummaryFromStore(row))
	}
	return out, nil
}

// MailDraftEdit is a human content patch (nil keeps, non-nil replaces;
// explicit empty slices clear recipients/attachments).
type MailDraftEdit struct {
	Subject       *string
	Body          *string
	To            *[]string
	CC            *[]string
	BCC           *[]string
	ReplyThreadID *string
	InReplyTo     *string
	Attachments   *[]MailDraftAttachmentRef
}

func (e MailDraftEdit) storeEdit() wsmailarchive.DraftContentEdit {
	return wsmailarchive.DraftContentEdit{
		Subject: e.Subject, Body: e.Body, To: e.To, CC: e.CC, BCC: e.BCC,
		ReplyThreadID: e.ReplyThreadID, InReplyTo: e.InReplyTo, Attachments: e.Attachments,
	}
}

// UpdateMailDraft applies a revision-checked human content edit.
func (s *Service) UpdateMailDraft(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64, edit MailDraftEdit) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.EditDraft(ctx, pluginID, workspaceID, draftID, expectedRevision, edit.storeEdit())
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// SetMailDraftTabOpen opens or closes a draft tab at the expected
// revision. Closing a tab only hides it; the draft remains in the drafts
// list until an explicit CAS delete.
func (s *Service) SetMailDraftTabOpen(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64, open bool) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.SetDraftTabOpen(ctx, pluginID, workspaceID, draftID, expectedRevision, open)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// LinkMailDraft attaches the draft to exactly sessionKey (owner action),
// clearing any pending AI diff made under the previous link.
func (s *Service) LinkMailDraft(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64, sessionKey string) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.LinkDraft(ctx, pluginID, workspaceID, draftID, expectedRevision, sessionKey)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// UnlinkMailDraft detaches the draft from its AI session, making it
// private again (owner action).
func (s *Service) UnlinkMailDraft(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.UnlinkDraft(ctx, pluginID, workspaceID, draftID, expectedRevision)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// ApplyMailDraftDiff lands the pending AI diff if its base revision is
// still current; a stale diff conflicts and changes nothing.
func (s *Service) ApplyMailDraftDiff(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.ApplyPendingDraftDiff(ctx, pluginID, workspaceID, draftID, expectedRevision)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// DiscardMailDraftDiff drops the pending AI diff without touching content.
func (s *Service) DiscardMailDraftDiff(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.DiscardPendingDraftDiff(ctx, pluginID, workspaceID, draftID, expectedRevision)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// UndoMailDraft restores the newest content snapshot at the expected
// revision. Links, tab state and sent items are never undone.
func (s *Service) UndoMailDraft(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, err := store.UndoDraft(ctx, pluginID, workspaceID, draftID, expectedRevision)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}

// DeleteMailDraft is the explicit, revision-checked permanent delete
// (distinct from closing a tab). It settles the legacy alias as dismissed.
func (s *Service) DeleteMailDraft(ctx context.Context, pluginID, workspaceID, draftID string, expectedRevision int64) error {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return err
	}
	defer release()
	if _, err := store.DeleteDraftWithSide(ctx, pluginID, workspaceID, draftID, expectedRevision); err != nil {
		return mapMailDraftErr(err)
	}
	s.publish(pluginID, "mail.draft.deleted", MailDraftEvent{
		DraftID: draftID, PluginID: pluginID, WorkspaceExtID: workspaceID, Revision: expectedRevision,
	})
	return nil
}

// MailDraftAliasInfo is the durable routing record the legacy proposal
// alias leaf consumes: proposal_id == draft_id resolves through this to
// the same local draft (mode "manual"), never to a chat_proposals row.
// Status is "pending" until a human action settles the draft (send ->
// "sent" with ResultExtMsgID, explicit delete -> "dismissed"). A draft
// deleted outside the service still resolves via EffectiveAliasState.
type MailDraftAliasInfo struct {
	ProposalID              string `json:"proposal_id"`
	DraftID                 string `json:"draft_id"`
	PluginID                string `json:"plugin_id"`
	WorkspaceExtID          string `json:"workspace_ext_id"`
	SourceConversationExtID string `json:"source_conversation_ext_id,omitempty"`
	Mode                    string `json:"mode"`
	Status                  string `json:"status"`
	DraftExists             bool   `json:"draft_exists"`
	ResultExtMsgID          string `json:"result_ext_msg_id,omitempty"`
	ClientMsgID             string `json:"client_msg_id,omitempty"`
	HumanEdited             bool   `json:"human_edited"`
	AIEdited                bool   `json:"ai_edited"`
}

// MailDraftAliasByID resolves the alias routing info for a draft ID.
// found=false means no draft (live or settled) ever had that ID.
func (s *Service) MailDraftAliasByID(ctx context.Context, draftID string) (MailDraftAliasInfo, bool, error) {
	if strings.TrimSpace(draftID) == "" {
		return MailDraftAliasInfo{}, false, nil
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftAliasInfo{}, false, err
	}
	side, found, err := store.LookupDraftSide(ctx, draftID)
	if err != nil {
		return MailDraftAliasInfo{}, false, mapMailDraftErr(err)
	}
	exists := false
	if found {
		exists, err = store.DraftExists(ctx, draftID)
		if err != nil {
			return MailDraftAliasInfo{}, false, mapMailDraftErr(err)
		}
	} else {
		// No side row: the draft may have been created through the raw
		// store API. Resolve from the row alone (pending synthesized).
		exists, err = store.DraftExists(ctx, draftID)
		if err != nil {
			return MailDraftAliasInfo{}, false, mapMailDraftErr(err)
		}
		if !exists {
			return MailDraftAliasInfo{}, false, nil
		}
		// Scope is unknown without a side row; report existence with an
		// empty scope rather than guessing. Service-created drafts (the
		// only alias issuers) always carry a side row.
		return MailDraftAliasInfo{
			ProposalID: draftID, DraftID: draftID, Mode: "manual",
			Status: wsmailarchive.DraftAliasPending, DraftExists: true,
		}, true, nil
	}
	return MailDraftAliasInfo{
		ProposalID: draftID, DraftID: draftID,
		PluginID: side.PluginID, WorkspaceExtID: side.WorkspaceExtID,
		SourceConversationExtID: side.SourceConversationExtID,
		Mode:                    "manual", Status: side.EffectiveAliasState(exists), DraftExists: exists,
		ResultExtMsgID: side.ResultExtMsgID, ClientMsgID: side.ClientMsgID,
		HumanEdited: side.HumanEdited, AIEdited: side.AIEdited,
	}, true, nil
}
