package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Legacy mail proposal alias (ticket Decisions 4, 7, 8).
//
// ext.chat.propose_message historically created a chat_proposals row for
// every target. For a target that is a live mail_folder conversation
// (detected from the ext-cache conversation row's kind — the same live
// scope the MCP handler already authorized against), CreateProposal
// instead creates a linked AI mail draft in the mail archive and returns
// a Proposal whose ProposalID == DraftID (mode "manual", status
// "pending"). No chat_proposals row is ever created for a mail alias, so
// the alias never appears in the Chat proposal tray (Proposals lists
// chat_proposals only) and no raw draft body or session key is published
// on any proposal.* event: alias lifecycle events are the metadata-only
// mail.draft.* events emitted by the draft operations themselves.
//
// Resolution is deliberately narrow: only an id that is NOT a
// chat_proposals row and IS a known AI-origin draft (live, or settled
// through its durable side row) resolves through the alias. Human-origin
// (private-by-default) drafts and unknown ids keep the exact legacy
// not-found behaviour. A settled alias stays resolvable durably:
// approve-after-send is idempotent through the side row, dismiss/edit
// after settle report the settled status instead of touching content.
//
// MCP integration (caller side, unchanged here): the MCP handler already
// passes CreateProposalInput.BeforeCommit as a live RAM recheck of the
// session allowlist; the alias path threads it into the draft commit
// callback (see CreateLinkedMailDraftInput.BeforeCommit) and maps any
// denial to ErrAgentReadNotOptedIn so MCP failures stay
// indistinguishable ("conversation is inaccessible"). The MCP receipt
// should additionally surface draft_id (== proposal_id) additively; the
// Proposal returned here already carries it in DraftID.
//
// HTTP integration (legacy human path): the dashboard proposal endpoints
// (PATCH / approve / dismiss on a proposal id) call EditProposal /
// ApproveProposal / DismissProposal below. For an alias id, approve
// delegates to the SAME human-only SendMailDraft operation the mail
// draft send route uses — MCP can never trigger it, and an "approval"
// mode request never auto-sends. New callers should prefer the mail
// draft HTTP routes with draft_id directly.

// mailProposalFromDraft synthesizes the legacy Proposal projection of a
// mail alias. It never carries the linked session key (the draft link
// may have moved since issuance) and the payload is the SendParams the
// legacy owner endpoints shape (body + mail headers), never archive
// paths, attachment references or the undo stack.
func mailProposalFromDraft(info MailDraftAliasInfo, view *MailDraftView) (Proposal, error) {
	p := Proposal{
		ProposalID: info.ProposalID, DraftID: info.DraftID,
		PluginID: info.PluginID, WorkspaceExtID: info.WorkspaceExtID,
		ConversationExtID: info.SourceConversationExtID,
		Kind:              "message", Mode: "manual", Status: info.Status,
		ResultExtMsgID: info.ResultExtMsgID,
	}
	if view == nil {
		p.Payload = json.RawMessage(`{}`)
		return p, nil
	}
	p.ConversationExtID = view.SourceConversationExtID
	if p.ConversationExtID == "" {
		p.ConversationExtID = info.SourceConversationExtID
	}
	p.CreatedAtMS = mailTimeToMS(view.CreatedAt)
	p.UpdatedAtMS = mailTimeToMS(view.UpdatedAt)
	if info.Status == wsmailarchive.DraftAliasSent || info.Status == wsmailarchive.DraftAliasDismissed {
		p.ResolvedAtMS = p.UpdatedAtMS
	}
	mailMeta := &MailMeta{
		Subject: view.Subject, To: view.To, CC: view.CC, BCC: view.BCC,
		InReplyTo: view.InReplyTo, ReplyThreadID: view.ReplyThreadID,
	}
	payload, err := json.Marshal(SendParams{
		ConversationTarget: ConversationTarget{WorkspaceID: p.WorkspaceExtID, ConversationExtID: p.ConversationExtID},
		ClientMsgID:        info.ClientMsgID,
		TextMD:             view.Body,
		ThreadRootID:       view.ReplyThreadID,
		ReplyToExtMsgID:    view.InReplyTo,
		MailMeta:           mailMeta,
	})
	if err != nil {
		return Proposal{}, err
	}
	p.Payload = payload
	return p, nil
}

func mailTimeToMS(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			return 0
		}
	}
	return t.UnixMilli()
}

// mailAliasLookup resolves id as a known mail alias. known=false means
// the id is not an alias (unknown, a human-origin draft, or a draft
// without a service side row) and the caller must keep legacy behaviour.
// chatErr is the original chat_proposals miss to return in that case.
func (s *Service) mailAliasLookup(ctx context.Context, id string, chatErr error) (MailDraftAliasInfo, *MailDraftView, bool, error) {
	info, found, err := s.MailDraftAliasByID(ctx, id)
	if err != nil {
		if errors.Is(err, ErrMailArchiveUnavailable) {
			// Archive unavailable: a known alias cannot be proven or
			// disproven. Preserve the legacy miss for every non-mail
			// id (old chat calls must not require a working archive),
			// and surface the outage only for draft-shaped ids
			// (archive draft ids are bare UUIDs; chat proposal ids
			// issued here are proposal_<uuid>).
			if _, perr := uuid.Parse(id); perr != nil {
				return MailDraftAliasInfo{}, nil, false, chatErr
			}
			return MailDraftAliasInfo{}, nil, false, err
		}
		return MailDraftAliasInfo{}, nil, false, err
	}
	if !found || info.PluginID == "" {
		return MailDraftAliasInfo{}, nil, false, chatErr
	}
	if !info.DraftExists {
		// Settled (sent or explicitly deleted) drafts resolve durably
		// through the side row alone.
		return info, nil, true, nil
	}
	view, err := s.GetMailDraft(ctx, info.PluginID, info.WorkspaceExtID, id)
	if err != nil {
		if errors.Is(err, ErrMailDraftNotFound) {
			return info, nil, true, nil
		}
		return MailDraftAliasInfo{}, nil, false, err
	}
	if view.Origin != "ai" {
		// Narrowing: private human drafts were never issued as legacy
		// proposal aliases and must not resolve (or leak) here.
		return MailDraftAliasInfo{}, nil, false, chatErr
	}
	return info, &view, true, nil
}

// createMailProposal routes a normalized message proposal targeting a
// live mail_folder to a linked AI mail draft and returns the alias
// Proposal. payload is the proposalPayload-normalized SendParams JSON.
func (s *Service) createMailProposal(ctx context.Context, in CreateProposalInput, payload json.RawMessage) (Proposal, error) {
	var sp SendParams
	if err := json.Unmarshal(payload, &sp); err != nil {
		return Proposal{}, invalid("invalid message proposal")
	}
	if len(sp.Attachments) > 0 {
		return Proposal{}, invalid("mail proposals do not carry attachments; use the mail composer")
	}
	if sp.ThreadBroadcast {
		return Proposal{}, invalid("thread_broadcast is not supported for mail proposals")
	}
	if !mailDraftAISessionOK(in.ProposerSessionKey) {
		if in.RequireAgentReadOptIn {
			return Proposal{}, ErrAgentReadNotOptedIn
		}
		return Proposal{}, invalid("proposer session is required for mail proposals")
	}
	if _, err := s.mailDraftStore(); err != nil {
		return Proposal{}, err
	}
	if in.Mode == "approval" {
		// Preserve the legacy approval-mode gate at create time; the
		// alias itself is still manual/pending and never auto-sends.
		err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return approvalAllowed(ctx, tx, Proposal{
				Mode: "approval", PluginID: in.PluginID,
				WorkspaceExtID: in.WorkspaceID, ConversationExtID: in.ConversationExtID,
			})
		})
		if err != nil {
			return Proposal{}, err
		}
	}
	meta := sp.MailMeta
	if meta == nil {
		meta = &MailMeta{}
	}
	inReplyTo := meta.InReplyTo
	if inReplyTo == "" {
		inReplyTo = sp.ReplyToExtMsgID
	}
	replyThreadID := meta.ReplyThreadID
	if replyThreadID == "" {
		replyThreadID = sp.ThreadRootID
	}
	var hook func(pluginID string) error
	if in.BeforeCommit != nil {
		beforeCommit := in.BeforeCommit
		hook = func(string) error { return beforeCommit() }
	}
	created, err := s.CreateLinkedMailDraft(ctx, CreateLinkedMailDraftInput{
		AllowedPlugins:          []string{in.PluginID},
		BeforeCommit:            hook,
		PluginID:                in.PluginID,
		WorkspaceID:             in.WorkspaceID,
		SessionKey:              in.ProposerSessionKey,
		SourceConversationExtID: in.ConversationExtID,
		ReplyThreadID:           replyThreadID,
		InReplyTo:               inReplyTo,
		To:                      meta.To,
		CC:                      meta.CC,
		BCC:                     meta.BCC,
		Subject:                 meta.Subject,
		Body:                    sp.TextMD,
		FocusMode:               in.FocusMode,
	})
	if err != nil {
		if errors.Is(err, ErrMailDraftAccessDenied) {
			if in.RequireAgentReadOptIn {
				return Proposal{}, ErrAgentReadNotOptedIn
			}
			return Proposal{}, err
		}
		return Proposal{}, err
	}
	p, err := mailProposalFromDraft(MailDraftAliasInfo{
		ProposalID: created.Draft.DraftID, DraftID: created.Draft.DraftID,
		PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID,
		SourceConversationExtID: in.ConversationExtID,
		Mode:                    "manual", Status: wsmailarchive.DraftAliasPending, DraftExists: true,
	}, &MailDraftView{
		SourceConversationExtID: in.ConversationExtID,
		Subject:                 created.Draft.Subject, Body: created.Draft.Body,
		To: created.Draft.To, CC: created.Draft.CC, BCC: created.Draft.BCC,
		InReplyTo: created.Draft.InReplyTo, ReplyThreadID: created.Draft.ReplyThreadID,
		CreatedAt: created.Draft.CreatedAt, UpdatedAt: created.Draft.UpdatedAt,
	})
	if err != nil {
		return Proposal{}, err
	}
	// The alias payload echoes the normalized legacy SendParams (the
	// caller's own authored content), with any client_msg_id the
	// normalizer assigned retained for parity with chat proposals.
	p.Payload = payload
	return p, nil
}

func (s *Service) editMailAlias(ctx context.Context, info MailDraftAliasInfo, view *MailDraftView, payload json.RawMessage) (Proposal, error) {
	if info.Status != wsmailarchive.DraftAliasPending || view == nil {
		p, err := mailProposalFromDraft(info, view)
		if err != nil {
			return Proposal{}, err
		}
		return p, invalid("proposal already resolved")
	}
	var next SendParams
	if err := json.Unmarshal(payload, &next); err != nil {
		return Proposal{}, invalid("invalid proposal payload")
	}
	if len(next.Attachments) > 0 {
		return Proposal{}, invalid("mail proposals do not carry attachments; use the mail composer")
	}
	edit := MailDraftEdit{Body: &next.TextMD}
	if next.MailMeta != nil {
		edit.Subject = &next.MailMeta.Subject
		edit.To = &next.MailMeta.To
		edit.CC = &next.MailMeta.CC
		edit.BCC = &next.MailMeta.BCC
		edit.InReplyTo = &next.MailMeta.InReplyTo
		edit.ReplyThreadID = &next.MailMeta.ReplyThreadID
	} else {
		// Text-only legacy edits keep the draft's existing headers.
		if next.ReplyToExtMsgID != "" {
			edit.InReplyTo = &next.ReplyToExtMsgID
		}
		if next.ThreadRootID != "" {
			edit.ReplyThreadID = &next.ThreadRootID
		}
	}
	updated, err := s.UpdateMailDraft(ctx, info.PluginID, info.WorkspaceExtID, info.DraftID, view.Revision, edit)
	if err != nil {
		return Proposal{}, err
	}
	after, _, err := s.MailDraftAliasByID(ctx, info.DraftID)
	if err != nil {
		return Proposal{}, err
	}
	return mailProposalFromDraft(after, &updated)
}

func (s *Service) dismissMailAlias(ctx context.Context, info MailDraftAliasInfo, view *MailDraftView) (Proposal, error) {
	if info.Status != wsmailarchive.DraftAliasPending || view == nil {
		p, err := mailProposalFromDraft(info, view)
		if err != nil {
			return Proposal{}, err
		}
		return p, invalid("proposal already resolved")
	}
	if err := s.DeleteMailDraft(ctx, info.PluginID, info.WorkspaceExtID, info.DraftID, view.Revision); err != nil {
		return Proposal{}, err
	}
	after, found, err := s.MailDraftAliasByID(ctx, info.DraftID)
	if err != nil {
		return Proposal{}, err
	}
	if !found {
		after = info
		after.Status = wsmailarchive.DraftAliasDismissed
		after.DraftExists = false
	}
	p, err := mailProposalFromDraft(after, nil)
	if err != nil {
		return Proposal{}, err
	}
	p.ResolvedAtMS = s.opts.Now().UnixMilli()
	p.UpdatedAtMS = p.ResolvedAtMS
	return p, nil
}

// approveMailAlias is the legacy human approval path for a mail alias.
// It delegates to the same human-only SendMailDraft operation as the
// mail draft send route; no MCP path reaches it. A failed adapter send
// leaves the draft pending and untouched (retryable, like a failed
// chat proposal); a successful send settles durably through the draft
// side row, so a retry returns the original result idempotently.
func (s *Service) approveMailAlias(ctx context.Context, info MailDraftAliasInfo, view *MailDraftView) (Proposal, error) {
	if info.Status == wsmailarchive.DraftAliasSent {
		return mailProposalFromDraft(info, view)
	}
	if info.Status != wsmailarchive.DraftAliasPending || view == nil {
		p, err := mailProposalFromDraft(info, view)
		if err != nil {
			return Proposal{}, err
		}
		return p, invalid("proposal already resolved")
	}
	result, err := s.SendMailDraft(ctx, SendMailDraftInput{
		PluginID: info.PluginID, WorkspaceID: info.WorkspaceExtID,
		DraftID: info.DraftID, ExpectedRevision: view.Revision,
	})
	if err != nil {
		// A racing human edit surfaces as a typed revision conflict;
		// anything else leaves the draft pending for a later retry.
		p, perr := mailProposalFromDraft(info, view)
		if perr != nil {
			return Proposal{}, perr
		}
		p.ErrorText = err.Error()
		return p, err
	}
	after, found, aerr := s.MailDraftAliasByID(ctx, info.DraftID)
	if aerr != nil {
		return Proposal{}, aerr
	}
	if !found {
		after = info
		after.Status = wsmailarchive.DraftAliasSent
		after.DraftExists = false
		after.ResultExtMsgID = result.ExtMsgID
		after.ClientMsgID = result.ClientMsgID
	}
	p, err := mailProposalFromDraft(after, nil)
	if err != nil {
		return Proposal{}, err
	}
	p.ResultExtMsgID = result.ExtMsgID
	p.ResolvedAtMS = s.opts.Now().UnixMilli()
	p.UpdatedAtMS = p.ResolvedAtMS
	return p, nil
}
