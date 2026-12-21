package wschat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
)

// ErrAgentReadNotOptedIn hides inaccessible agent proposal targets.
var ErrAgentReadNotOptedIn = errors.New("conversation is not opted in for agent access")

type CreateProposalInput struct {
	RequireAgentReadOptIn bool `json:"-"`
	// BeforeCommit must use RAM only: the cache transaction lock is held.
	// For a mail_folder target the same hook is threaded into the mail
	// draft commit callback (CreateLinkedMailDraftInput.BeforeCommit)
	// as the live allowlist recheck; MCP supplies it there too.
	BeforeCommit func() error `json:"-"`
	// FocusMode is mail-only ("requested" | "background", default
	// requested): the tab posture of the linked draft created for a
	// mail_folder target. Ignored for chat targets.
	FocusMode string `json:"-"`
	// MailMeta carries optional mail headers (subject/to/cc/bcc/
	// in_reply_to/reply_thread_id) for a message proposal. It is
	// attached to the SendParams payload ONLY when the service's one
	// live mail_folder decision (in CreateProposal) routes the target
	// to a mail draft; for ordinary chat targets it is dropped and
	// never persisted in a chat_proposals payload. Callers embedding
	// MailMeta in the payload SendParams keep working for mail
	// targets only -- the same decision strips it for chat.
	MailMeta           *MailMeta       `json:"-"`
	PluginID           string          `json:"plugin_id"`
	WorkspaceID        string          `json:"workspace_id"`
	ConversationExtID  string          `json:"conversation_ext_id"`
	Kind               string          `json:"kind"`
	Mode               string          `json:"mode"`
	Payload            json.RawMessage `json:"payload"`
	ProposerSessionKey string          `json:"proposer_session_key"`
	ProposerLabel      string          `json:"proposer_label"`
}
type Proposal struct {
	ProposalID string `json:"proposal_id"`
	// DraftID is set only for the legacy mail alias (proposal_id ==
	// draft_id, mode "manual"): the local mail draft this alias
	// resolves to. Empty for chat proposals.
	DraftID            string          `json:"draft_id,omitempty"`
	PluginID           string          `json:"plugin_id"`
	WorkspaceExtID     string          `json:"workspace_ext_id"`
	ConversationExtID  string          `json:"conversation_ext_id"`
	Kind               string          `json:"kind"`
	Mode               string          `json:"mode"`
	Status             string          `json:"status"`
	ProposerSessionKey string          `json:"proposer_session_key"`
	ProposerLabel      string          `json:"proposer_label"`
	Payload            json.RawMessage `json:"payload"`
	ResultExtMsgID     string          `json:"result_ext_msg_id"`
	ErrorText          string          `json:"error_text"`
	CreatedAtMS        int64           `json:"created_at_ms"`
	UpdatedAtMS        int64           `json:"updated_at_ms"`
	ResolvedAtMS       int64           `json:"resolved_at_ms"`
}

const proposalColumns = `proposal_id,plugin_id,workspace_ext_id,conversation_ext_id,kind,mode,status,proposer_session_key,proposer_label,payload_json,result_ext_msg_id,error_text,created_at_ms,updated_at_ms,resolved_at_ms`

func scanProposal(row interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	var payload string
	err := row.Scan(&p.ProposalID, &p.PluginID, &p.WorkspaceExtID, &p.ConversationExtID, &p.Kind, &p.Mode, &p.Status, &p.ProposerSessionKey, &p.ProposerLabel, &payload, &p.ResultExtMsgID, &p.ErrorText, &p.CreatedAtMS, &p.UpdatedAtMS, &p.ResolvedAtMS)
	p.Payload = json.RawMessage(payload)
	return p, err
}
func (s *Service) proposalPayload(ctx context.Context, in CreateProposalInput) (json.RawMessage, error) {
	target := ConversationTarget{in.WorkspaceID, in.ConversationExtID}
	if err := validateTarget(target); err != nil {
		return nil, err
	}
	if in.Mode != "draft" && in.Mode != "approval" {
		return nil, invalid("proposal mode must be draft or approval")
	}
	switch in.Kind {
	case "message":
		var p SendParams
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return nil, invalid("invalid message proposal")
		}
		p.ConversationTarget = target
		if p.ClientMsgID == "" {
			p.ClientMsgID = "cmsg_" + uuid.NewString()
		}
		if _, err := s.prepareSend(ctx, in.PluginID, &p); err != nil {
			return nil, err
		}
		return json.Marshal(p)
	case "reaction":
		var p ReactParams
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return nil, invalid("invalid reaction proposal")
		}
		p.ConversationTarget = target
		c, l, err := s.capabilities(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}
		if err = validateReact(p, c, l); err != nil {
			return nil, err
		}
		return json.Marshal(p)
	default:
		return nil, invalid("proposal kind must be message or reaction")
	}
}
func approvalAllowed(ctx context.Context, tx *sql.Tx, p Proposal) error {
	if p.Mode != "approval" {
		return nil
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT allow_approval_mode FROM chat_conversation_host_prefs WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=?`, p.PluginID, p.WorkspaceExtID, p.ConversationExtID).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !allowed {
		return invalid("approval mode is not enabled for this conversation")
	}
	return err
}
func (s *Service) CreateProposal(ctx context.Context, in CreateProposalInput) (Proposal, error) {
	if in.RequireAgentReadOptIn {
		if err := validateTarget(ConversationTarget{in.WorkspaceID, in.ConversationExtID}); err != nil {
			return Proposal{}, err
		}
		if in.PluginID == "" {
			return Proposal{}, invalid("plugin_id is required")
		}
		allowed, err := s.AuthorizedConversationAllowed(ctx, []string{in.PluginID}, in.PluginID, in.WorkspaceID, in.ConversationExtID)
		if err != nil {
			return Proposal{}, err
		}
		if !allowed {
			return Proposal{}, ErrAgentReadNotOptedIn
		}
	}
	if in.Mode == "" {
		in.Mode = "draft"
	}
	// The one live isMail decision for this proposal: a single
	// mailFolderRole lookup (ext-cache conversation kind; archived
	// opt-in folders still count, matching AuthorizedConversationAllowed)
	// decides both routing and mail-header attachment, so the two can
	// never split. MailMeta attaches to the SendParams payload ONLY
	// under this decision and BEFORE proposalPayload validates it
	// (prepareSend); for chat targets any mail_meta is stripped so it
	// can never persist in a chat_proposals payload. A payload that
	// does not decode as SendParams is left untouched for
	// proposalPayload to reject exactly as before.
	isMail := false
	if in.Kind == "message" {
		_, mail, merr := s.mailFolderRole(ctx, in.PluginID, in.WorkspaceID, in.ConversationExtID)
		if merr != nil {
			return Proposal{}, merr
		}
		isMail = mail
		var sp SendParams
		if err := json.Unmarshal(in.Payload, &sp); err == nil {
			if isMail {
				if in.MailMeta != nil {
					sp.MailMeta = in.MailMeta
				}
			} else {
				sp.MailMeta = nil
				in.MailMeta = nil
			}
			if raw, merr := json.Marshal(sp); merr == nil {
				in.Payload = raw
			}
		}
	}
	payload, err := s.proposalPayload(ctx, in)
	if err != nil {
		return Proposal{}, err
	}
	// Mail alias routing: a message proposal whose live target is a
	// mail_folder creates a linked AI mail draft instead of a
	// chat_proposals row (see mail_proposal.go), reusing the same
	// isMail decision above. Non-mail chat proposals never touch the
	// mail archive.
	if in.Kind == "message" && isMail {
		return s.createMailProposal(ctx, in, payload)
	}
	now := s.opts.Now().UnixMilli()
	p := Proposal{ProposalID: "proposal_" + uuid.NewString(), PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID, ConversationExtID: in.ConversationExtID, Kind: in.Kind, Mode: in.Mode, Status: "draft_saved", ProposerSessionKey: in.ProposerSessionKey, ProposerLabel: in.ProposerLabel, Payload: payload, CreatedAtMS: now, UpdatedAtMS: now}
	if p.Mode == "approval" {
		p.Status = "awaiting_owner_approval"
	}
	err = s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if in.RequireAgentReadOptIn {
			allowed, err := authorizedConversationAllowedTx(ctx, tx, []string{in.PluginID}, in.PluginID, in.WorkspaceID, in.ConversationExtID)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrAgentReadNotOptedIn
			}
		}
		if in.BeforeCommit != nil {
			if err := in.BeforeCommit(); err != nil {
				return err
			}
		}
		if err := approvalAllowed(ctx, tx, p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_proposals(`+proposalColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.ProposalID, p.PluginID, p.WorkspaceExtID, p.ConversationExtID, p.Kind, p.Mode, p.Status, p.ProposerSessionKey, p.ProposerLabel, string(p.Payload), "", "", now, now, 0)
		return err
	})
	if err == nil {
		s.publish(p.PluginID, "proposal.created", p)
	}
	return p, err
}

// Proposal resolves a chat proposal id, or a known mail alias id
// (proposal_id == draft_id) to its alias projection (see
// mail_proposal.go). Unknown ids keep the chat_proposals miss.
func (s *Service) Proposal(ctx context.Context, id string) (Proposal, error) {
	p, err := s.chatProposalOnly(ctx, id)
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	info, view, known, aerr := s.mailAliasLookup(ctx, id, err)
	if !known {
		if aerr != nil {
			return Proposal{}, aerr
		}
		return p, err
	}
	return mailProposalFromDraft(info, view)
}

// chatProposalOnly is the original chat_proposals lookup, used by the
// legacy mutators so alias resolution happens exactly once at their
// entry points.
func (s *Service) chatProposalOnly(ctx context.Context, id string) (Proposal, error) {
	var p Proposal
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		p, err = scanProposal(tx.QueryRowContext(ctx, `SELECT `+proposalColumns+` FROM chat_proposals WHERE proposal_id=?`, id))
		return err
	})
	return p, err
}

type ProposalQuery struct{ PluginID, WorkspaceID, ConversationExtID, Status string }

// Proposals lists chat proposals only. Mail aliases (draft-backed,
// proposal_id == draft_id) deliberately never appear here: they live
// in the Mail draft surface, and surfacing a raw draft payload or any
// linked-session metadata in the Chat tray would break the privacy
// boundary. Alias ids resolve only through Proposal/Edit/Dismiss/
// Approve by exact id (mail_proposal.go).
func (s *Service) Proposals(ctx context.Context, q ProposalQuery) ([]Proposal, error) {
	out := []Proposal{}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		out = out[:0]
		rows, err := tx.QueryContext(ctx, `SELECT `+proposalColumns+` FROM chat_proposals r WHERE (?='' OR plugin_id=?) AND (?='' OR workspace_ext_id=?) AND (?='' OR conversation_ext_id=?) AND (?='' OR status=?) AND `+workspaceVisible+` ORDER BY created_at_ms DESC,proposal_id`, q.PluginID, q.PluginID, q.WorkspaceID, q.WorkspaceID, q.ConversationExtID, q.ConversationExtID, q.Status, q.Status)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanProposal(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}
func pendingProposal(p Proposal) bool {
	return p.Status == "draft_saved" || p.Status == "awaiting_owner_approval" || p.Status == "failed"
}

func (s *Service) EditProposal(ctx context.Context, id string, payload json.RawMessage) (Proposal, error) {
	if _, err := s.chatProposalOnly(ctx, id); errors.Is(err, sql.ErrNoRows) {
		info, view, known, aerr := s.mailAliasLookup(ctx, id, err)
		if !known {
			if aerr != nil {
				return Proposal{}, aerr
			}
			return Proposal{}, err
		}
		return s.editMailAlias(ctx, info, view, payload)
	} else if err != nil {
		return Proposal{}, err
	}
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.chatProposalOnly(ctx, id)
	if err != nil {
		return p, err
	}
	if !pendingProposal(p) {
		return p, invalid("proposal already resolved")
	}
	// Retain the original send ID across owner edits and retries.
	if p.Kind == "message" {
		var old, next SendParams
		if err = json.Unmarshal(p.Payload, &old); err != nil {
			return p, err
		}
		if err = json.Unmarshal(payload, &next); err != nil {
			return p, invalid("invalid proposal payload")
		}
		next.ClientMsgID = old.ClientMsgID
		payload, err = json.Marshal(next)
		if err != nil {
			return p, err
		}
	}
	normalized, err := s.proposalPayload(ctx, CreateProposalInput{PluginID: p.PluginID, WorkspaceID: p.WorkspaceExtID, ConversationExtID: p.ConversationExtID, Kind: p.Kind, Mode: p.Mode, Payload: payload})
	if err != nil {
		return p, err
	}
	p.Payload = normalized
	p.UpdatedAtMS = s.opts.Now().UnixMilli()
	err = s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := approvalAllowed(ctx, tx, p); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE chat_proposals SET payload_json=?,updated_at_ms=? WHERE proposal_id=?`, string(p.Payload), p.UpdatedAtMS, id)
		return err
	})
	if err == nil {
		s.publish(p.PluginID, "proposal.updated", p)
	}
	return p, err
}
func (s *Service) DismissProposal(ctx context.Context, id string) (Proposal, error) {
	if _, err := s.chatProposalOnly(ctx, id); errors.Is(err, sql.ErrNoRows) {
		info, view, known, aerr := s.mailAliasLookup(ctx, id, err)
		if !known {
			if aerr != nil {
				return Proposal{}, aerr
			}
			return Proposal{}, err
		}
		return s.dismissMailAlias(ctx, info, view)
	} else if err != nil {
		return Proposal{}, err
	}
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.chatProposalOnly(ctx, id)
	if err != nil {
		return p, err
	}
	if !pendingProposal(p) {
		return p, invalid("proposal already resolved")
	}
	p.Status = "dismissed"
	p.UpdatedAtMS = s.opts.Now().UnixMilli()
	p.ResolvedAtMS = p.UpdatedAtMS
	err = s.saveProposalResult(ctx, p)
	if err == nil {
		s.publish(p.PluginID, "proposal.updated", p)
	}
	return p, err
}
func (s *Service) saveProposalResult(ctx context.Context, p Proposal) error {
	return s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE chat_proposals SET status=?,result_ext_msg_id=?,error_text=?,updated_at_ms=?,resolved_at_ms=? WHERE proposal_id=?`, p.Status, p.ResultExtMsgID, p.ErrorText, p.UpdatedAtMS, p.ResolvedAtMS, p.ProposalID)
		return err
	})
}

// ApproveProposal is the explicit owner-send seam; it is never called by
// CreateProposal. The mutex serializes competing approvals through RPC completion.
func (s *Service) ApproveProposal(ctx context.Context, id string) (Proposal, error) {
	if _, err := s.chatProposalOnly(ctx, id); errors.Is(err, sql.ErrNoRows) {
		info, view, known, aerr := s.mailAliasLookup(ctx, id, err)
		if !known {
			if aerr != nil {
				return Proposal{}, aerr
			}
			return Proposal{}, err
		}
		return s.approveMailAlias(ctx, info, view)
	} else if err != nil {
		return Proposal{}, err
	}
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.chatProposalOnly(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Status == "sent" {
		return p, nil
	}
	if !pendingProposal(p) {
		return p, invalid("proposal already resolved")
	}
	err = s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error { return approvalAllowed(ctx, tx, p) })
	if err != nil {
		return p, err
	}
	switch p.Kind {
	case "message":
		var request SendParams
		if err = json.Unmarshal(p.Payload, &request); err == nil {
			var result SendResult
			result, err = s.Send(ctx, p.PluginID, request)
			p.ResultExtMsgID = result.ExtMsgID
		}
	case "reaction":
		var request ReactParams
		if err = json.Unmarshal(p.Payload, &request); err == nil {
			var result ReactResult
			result, err = s.React(ctx, p.PluginID, request)
			p.ResultExtMsgID = result.ExtMsgID
		}
	default:
		err = invalid("invalid proposal kind")
	}
	p.UpdatedAtMS = s.opts.Now().UnixMilli()
	p.ErrorText = ""
	if err == nil {
		p.Status = "sent"
		p.ResolvedAtMS = p.UpdatedAtMS
	} else {
		p.Status = "failed"
		p.ErrorText = err.Error()
	}
	saveErr := s.saveProposalResult(ctx, p)
	if saveErr == nil {
		s.publish(p.PluginID, "proposal.updated", p)
	}
	return p, errors.Join(err, saveErr)
}
