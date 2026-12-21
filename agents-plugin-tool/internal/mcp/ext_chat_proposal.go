package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kang-sw/devenv/internal/wschat"
)

// extChatProposalRefusal carries only a live RAM policy refusal across the
// service transaction; it never includes adapter or private target metadata.
type extChatProposalRefusal struct{ text string }

func (e *extChatProposalRefusal) Error() string { return e.text }

func (s *Server) handleExtChatProposal(ctx context.Context, id json.RawMessage, name string, args map[string]any, svc *wschat.Service) response {
	plugin, _ := args["plugin_id"].(string)
	workspace, _ := args["workspace_id"].(string)
	conversation, _ := args["conv_id"].(string)
	allowed, refusal := s.extChatReadAccess(name, plugin)
	if refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	denied := func() response { return toolErrorTextResponse(id, name+": conversation is inaccessible") }
	ok, err := svc.AuthorizedConversationAllowed(ctx, allowed, plugin, workspace, conversation)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if !ok {
		return denied()
	}
	if !extChatAdapterReady(svc, plugin) {
		return toolErrorTextResponse(id, name+": external chat adapter is unavailable")
	}
	mode, _ := args["mode"].(string)
	if mode == "" {
		mode = "draft"
	}
	target := wschat.ConversationTarget{WorkspaceID: workspace, ConversationExtID: conversation}
	input := wschat.CreateProposalInput{
		PluginID: plugin, WorkspaceID: workspace, ConversationExtID: conversation, Mode: mode,
		ProposerSessionKey: s.conversation, ProposerLabel: s.extChat.ExtChatSessionLabel(s.conversation),
		RequireAgentReadOptIn: true,
		BeforeCommit: func() error {
			if _, refusal := s.extChatReadAccess(name, plugin); refusal != "" {
				return &extChatProposalRefusal{text: refusal}
			}
			return nil
		},
	}
	switch name {
	case extChatMessageTool:
		textMD, _ := args["text_md"].(string)
		threadRootID, _ := args["thread_root_id"].(string)
		threadBroadcast, _ := args["thread_broadcast"].(bool)
		replyToExtMsgID, _ := args["reply_to_ext_msg_id"].(string)
		var mentions []wschat.Mention
		if value, ok := args["mentions"]; ok {
			raw, marshalErr := json.Marshal(value)
			if marshalErr != nil {
				return toolTextResponse(id, "", marshalErr)
			}
			if err := json.Unmarshal(raw, &mentions); err != nil {
				return toolTextResponse(id, "", err)
			}
		}
		// Optional mail headers travel on CreateProposalInput.MailMeta;
		// the service attaches them to the SendParams payload only
		// under its one live mail_folder decision (archived opt-in
		// folders included) and drops them for chat targets, so this
		// handler never enumerates conversations to guess the kind
		// (which omitted archived folders and could split the
		// attach/routing decisions).
		if value, ok := args["mail_meta"]; ok {
			parsed, parseErr := extChatMailMetaArg(value)
			if parseErr != nil {
				return toolTextResponse(id, "", parseErr)
			}
			input.MailMeta = parsed
		}
		focusMode, _ := args["focus_mode"].(string)
		input.FocusMode = focusMode
		input.Kind = "message"
		input.Payload, err = json.Marshal(wschat.SendParams{ConversationTarget: target, TextMD: textMD, ThreadRootID: threadRootID, ThreadBroadcast: threadBroadcast, ReplyToExtMsgID: replyToExtMsgID, Mentions: mentions})
	case extChatReactionTool:
		extMsgID, _ := args["ext_msg_id"].(string)
		emoji, _ := args["emoji"].(string)
		input.Kind = "reaction"
		input.Payload, err = json.Marshal(wschat.ReactParams{MessageTarget: wschat.MessageTarget{ConversationTarget: target, ExtMsgID: extMsgID}, Emoji: emoji, Action: "add"})
	default:
		return toolTextResponse(id, "", errors.New("unknown external chat tool"))
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	proposal, err := svc.CreateProposal(ctx, input)
	if errors.Is(err, wschat.ErrAgentReadNotOptedIn) {
		return denied()
	}
	var revoked *extChatProposalRefusal
	if errors.As(err, &revoked) {
		return toolErrorTextResponse(id, revoked.text)
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	receipt := map[string]string{"proposal_id": proposal.ProposalID, "mode": proposal.Mode, "status": proposal.Status}
	if proposal.DraftID != "" {
		// Mail alias (Decision 7): draft_id is additive; proposal_id stays
		// the stable alias with mode manual / status pending semantics.
		receipt["draft_id"] = proposal.DraftID
	}
	return toolJSONResponse(id, receipt, nil)
}
