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
	BeforeCommit       func() error    `json:"-"`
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
	ProposalID         string          `json:"proposal_id"`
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
	payload, err := s.proposalPayload(ctx, in)
	if err != nil {
		return Proposal{}, err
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
func (s *Service) Proposal(ctx context.Context, id string) (Proposal, error) {
	var p Proposal
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		p, err = scanProposal(tx.QueryRowContext(ctx, `SELECT `+proposalColumns+` FROM chat_proposals WHERE proposal_id=?`, id))
		return err
	})
	return p, err
}

type ProposalQuery struct{ PluginID, WorkspaceID, ConversationExtID, Status string }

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
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.Proposal(ctx, id)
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
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.Proposal(ctx, id)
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
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	p, err := s.Proposal(ctx, id)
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
