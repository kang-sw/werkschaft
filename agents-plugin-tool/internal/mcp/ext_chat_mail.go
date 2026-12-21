package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
)

// extChatStringSlice decodes a JSON string-array argument. It is the one
// shape accepted for mail recipient lists: a real array of strings (empty
// allowed, meaning "clear" for edit fields).
func extChatStringSlice(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok {
		if list, isList := value.([]string); isList {
			out := make([]string, len(list))
			copy(out, list)
			return out, true
		}
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, text)
	}
	return out, true
}

// extChatMailMetaArg strictly decodes the optional mail_meta argument. Only
// the documented header fields are accepted; unknown keys (including raw
// body_html and caller-supplied identity fields) are rejected so nothing
// unvetted rides along into proposal payloads.
func extChatMailMetaArg(value any) (*wschat.MailMeta, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("mail_meta must be an object")
	}
	meta := &wschat.MailMeta{}
	for key, field := range obj {
		switch key {
		case "subject", "in_reply_to", "reply_thread_id":
			text, ok := field.(string)
			if !ok {
				return nil, fmt.Errorf("mail_meta.%s must be a string", key)
			}
			switch key {
			case "subject":
				meta.Subject = text
			case "in_reply_to":
				meta.InReplyTo = text
			case "reply_thread_id":
				meta.ReplyThreadID = text
			}
		case "to", "cc", "bcc":
			list, ok := extChatStringSlice(field)
			if !ok {
				return nil, fmt.Errorf("mail_meta.%s must be an array of strings", key)
			}
			switch key {
			case "to":
				meta.To = list
			case "cc":
				meta.CC = list
			case "bcc":
				meta.BCC = list
			}
		default:
			return nil, fmt.Errorf("mail_meta: unsupported field %s", key)
		}
	}
	return meta, nil
}

func extChatRevisionArg(args map[string]any) int64 {
	switch value := args["expected_revision"].(type) {
	case int:
		return int64(value)
	case int64:
		return value
	case float64:
		return int64(value)
	}
	return 0
}

// extChatMailViewJSON normalizes a linked-draft view so recipient and
// attachment lists are always JSON arrays (never null), matching the
// documented return shape.
func extChatMailViewJSON(view *wschat.LinkedMailDraftView) {
	if view.To == nil {
		view.To = []string{}
	}
	if view.CC == nil {
		view.CC = []string{}
	}
	if view.BCC == nil {
		view.BCC = []string{}
	}
	if view.Attachments == nil {
		view.Attachments = []wschat.MailDraftAttachmentRef{}
	}
}

// handleExtChatMail serves the session-linked local mail draft tools.
// Identity is always the trusted hosted session (s.conversation, the reply
// ID bound at connection time); caller-supplied session_key or proposer
// fields are never consulted. Every access decision funnels through
// extChatReadAccess at call time, at the service commit, and again on the
// returned rows, and every denial after the hosted-lead gate collapses to
// one indistinguishable text so draft existence, ownership and folder
// opt-in state never leak.
func (s *Server) handleExtChatMail(ctx context.Context, id json.RawMessage, name string, args map[string]any, svc *wschat.Service) response {
	deniedText := name + ": mail draft is inaccessible"
	denied := func() response { return toolErrorTextResponse(id, deniedText) }
	// liveAccess resolves the current RAM allowlist. Hosted-lead and
	// host-availability refusals keep their specific text (parity with the
	// other ext.chat tools); an inaccessible plugin collapses to the
	// indistinguishable mail denial.
	liveAccess := func(plugin string) ([]string, string) {
		allowed, refusal := s.extChatReadAccess(name, plugin)
		if refusal == "" {
			return allowed, ""
		}
		if strings.Contains(refusal, "inaccessible") {
			return nil, deniedText
		}
		return nil, refusal
	}
	// recheck re-derives access for one concrete plugin ID taken from a
	// returned row; any refusal denies the whole result.
	recheck := func(pluginID string) string {
		_, refusal := liveAccess(pluginID)
		return refusal
	}
	beforeCommit := func(pluginID string) error {
		if _, refusal := s.extChatReadAccess(name, pluginID); refusal != "" {
			return errors.New(refusal)
		}
		return nil
	}
	sessionKey := s.conversation

	switch name {
	case extChatMailListTool:
		pluginFilter, _ := args["plugin_id"].(string)
		workspaceFilter, _ := args["workspace_id"].(string)
		allowed, refusal := liveAccess(pluginFilter)
		if refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		drafts, err := svc.ListLinkedMailDrafts(ctx, wschat.ListLinkedMailDraftsInput{
			AllowedPlugins: allowed,
			BeforeCommit:   beforeCommit,
			PluginID:       pluginFilter,
			WorkspaceID:    workspaceFilter,
			SessionKey:     sessionKey,
		})
		if errors.Is(err, wschat.ErrMailDraftAccessDenied) {
			return denied()
		}
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		seen := map[string]bool{}
		for _, draft := range drafts {
			if seen[draft.PluginID] {
				continue
			}
			seen[draft.PluginID] = true
			if refusal := recheck(draft.PluginID); refusal != "" {
				return toolErrorTextResponse(id, refusal)
			}
		}
		if drafts == nil {
			drafts = []wschat.MailDraftSummary{}
		}
		return toolJSONResponse(id, map[string]any{"drafts": drafts}, nil)
	case extChatMailGetTool:
		allowed, refusal := liveAccess("")
		if refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		draftID, _ := args["draft_id"].(string)
		view, err := svc.GetLinkedMailDraft(ctx, wschat.GetLinkedMailDraftInput{
			AllowedPlugins: allowed,
			BeforeCommit:   beforeCommit,
			SessionKey:     sessionKey,
			DraftID:        draftID,
		})
		if errors.Is(err, wschat.ErrMailDraftAccessDenied) {
			return denied()
		}
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if refusal := recheck(view.PluginID); refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		extChatMailViewJSON(&view)
		return toolJSONResponse(id, view, nil)
	case extChatMailEditTool:
		allowed, refusal := liveAccess("")
		if refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		draftID, _ := args["draft_id"].(string)
		input := wschat.ProposeMailDraftEditInput{
			AllowedPlugins:   allowed,
			BeforeCommit:     beforeCommit,
			SessionKey:       sessionKey,
			DraftID:          draftID,
			ExpectedRevision: extChatRevisionArg(args),
		}
		if value, ok := args["summary"]; ok {
			input.Summary, _ = value.(string)
		}
		if value, ok := args["subject"]; ok {
			text, _ := value.(string)
			input.Subject = &text
		}
		if value, ok := args["body"]; ok {
			text, _ := value.(string)
			input.Body = &text
		}
		for _, field := range []string{"to", "cc", "bcc"} {
			value, present := args[field]
			if !present {
				continue
			}
			list, ok := extChatStringSlice(value)
			if !ok {
				return toolTextResponse(id, "", fmt.Errorf("%s must be an array of strings", field))
			}
			switch field {
			case "to":
				input.To = &list
			case "cc":
				input.CC = &list
			case "bcc":
				input.BCC = &list
			}
		}
		result, err := svc.ProposeMailDraftEdit(ctx, input)
		var conflict *wschat.MailDraftRevisionConflictError
		if errors.As(err, &conflict) {
			// Authorized same-session conflict: the service only surfaces
			// this after link and source-folder checks pass, so carrying
			// the current revision is safe and lets the caller re-read.
			raw, marshalErr := json.Marshal(map[string]any{
				"error":             "revision_conflict",
				"draft_id":          conflict.DraftID,
				"current_revision":  conflict.CurrentRevision,
				"expected_revision": conflict.ExpectedRevision,
			})
			if marshalErr != nil {
				return toolTextResponse(id, "", marshalErr)
			}
			return toolErrorTextResponse(id, name+": "+string(raw))
		}
		if errors.Is(err, wschat.ErrMailDraftAccessDenied) {
			return denied()
		}
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if refusal := recheck(result.Draft.PluginID); refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		extChatMailViewJSON(&result.Draft)
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, "", errors.New("unknown external chat tool"))
}
