package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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

// extChatMaxSafeRevision is the largest expected_revision accepted from
// a JSON caller: 2^53-1, the largest integer every JSON number consumer
// in the chain can represent exactly. Larger float64 values would lose
// precision or overflow the int64 cast.
const extChatMaxSafeRevision = int64(1)<<53 - 1

func extChatRevisionArg(args map[string]any) (int64, bool) {
	switch value := args["expected_revision"].(type) {
	case int:
		if value < 1 || int64(value) > extChatMaxSafeRevision {
			return 0, false
		}
		return int64(value), true
	case int64:
		if value < 1 || value > extChatMaxSafeRevision {
			return 0, false
		}
		return value, true
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 1 || value > float64(extChatMaxSafeRevision) || value != math.Trunc(value) {
			return 0, false
		}
		return int64(value), true
	}
	return 0, false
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
		workspaceFilter, _ := args["workspace_ext_id"].(string)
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
		revision, revisionOK := extChatRevisionArg(args)
		if !revisionOK {
			return toolTextResponse(id, "", fmt.Errorf("expected_revision must be a positive safe integer"))
		}
		// body is REQUIRED (an empty string clears the body); every other
		// edit field keeps presence semantics (omit = unchanged).
		bodyText, bodyOK := args["body"].(string)
		if !bodyOK {
			return toolTextResponse(id, "", fmt.Errorf("body is required and must be a string"))
		}
		input := wschat.ProposeMailDraftEditInput{
			AllowedPlugins:   allowed,
			BeforeCommit:     beforeCommit,
			SessionKey:       sessionKey,
			DraftID:          draftID,
			ExpectedRevision: revision,
			Body:             &bodyText,
		}
		if value, ok := args["summary"]; ok {
			input.Summary, _ = value.(string)
		}
		if value, ok := args["subject"]; ok {
			text, _ := value.(string)
			input.Subject = &text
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
			// The store compares revisions before its grant callback runs,
			// so a conflict can surface even when access has just been
			// revoked (plugin access, unlink, or source opt-out). Re-read
			// through GetLinkedMailDraft -- the same live BeforeCommit
			// permission check and scope (allowed plugins, caller session)
			// -- BEFORE disclosing any revision. A revoked caller gets
			// the same indistinguishable denial as every other failure,
			// never the conflict JSON.
			view, getErr := svc.GetLinkedMailDraft(ctx, wschat.GetLinkedMailDraftInput{
				AllowedPlugins: allowed,
				BeforeCommit:   beforeCommit,
				SessionKey:     sessionKey,
				DraftID:        draftID,
			})
			if errors.Is(getErr, wschat.ErrMailDraftAccessDenied) {
				return denied()
			}
			if getErr != nil {
				return toolTextResponse(id, "", getErr)
			}
			if refusal := recheck(view.PluginID); refusal != "" {
				return toolErrorTextResponse(id, refusal)
			}
			raw, marshalErr := json.Marshal(map[string]any{
				"error":             "revision_conflict",
				"draft_id":          conflict.DraftID,
				"current_revision":  conflict.CurrentRevision,
				"expected_revision": conflict.ExpectedRevision,
			})
			if marshalErr != nil {
				return toolTextResponse(id, "", marshalErr)
			}
			return toolErrorTextResponse(id, string(raw))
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
