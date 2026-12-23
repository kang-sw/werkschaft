package wsdashboard

import (
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

// Owner-facing local mail draft HTTP routes (ticket 261221, Decisions
// 4, 7, 8; additive /api/ext/chat/mail/drafts*). Every route reuses
// extMailArchiveRoute (loopback viewer, private/no-store, TrustedWrite
// for writes) and dispatches to the wschat.Service draft operations:
//
//   - Human-started drafts are private by default (no session link).
//     Link/unlink are explicit owner actions; the link value is the
//     stable, non-secret hosted session reply ID — the same identity
//     stored as ProposerSessionKey on Chat proposals and exposed via
//     ExtChatAccess — never an auth credential, and it is never derived
//     from request credentials here.
//   - Every mutation is revision-checked: the body (or, for DELETE, the
//     expected_revision query parameter) must carry expected_revision,
//     and a stale write fails 409 with current_revision without touching
//     the draft (see extMailError).
//   - Send is human-only: only this dashboard route invokes
//     Service.SendMailDraft (adapter msg/send). No MCP/agent tool can
//     send, and no request field accepts a server filesystem path —
//     attachments are canonical archive references (scope-owned blob
//     SHA-256 or external-link metadata) validated below.
//   - Responses are the Service owner projections: full views never
//     carry the undo stack, and list summaries never carry body text.

func (d *Daemon) registerExtMailDraftRoutes(mux *http.ServeMux) {
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/drafts", map[string]http.HandlerFunc{
		"GET": d.handleExtMailDrafts, "POST": d.handleExtMailDraftCreate,
	})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/drafts/{draft_id}", map[string]http.HandlerFunc{
		"GET": d.handleExtMailDraftGet, "PATCH": d.handleExtMailDraftPatch, "DELETE": d.handleExtMailDraftDelete,
	})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/drafts/{draft_id}/attachments", map[string]http.HandlerFunc{
		"POST": d.handleExtMailDraftAttachmentUpload,
	})
	for _, action := range []string{"link", "unlink", "apply-diff", "discard-diff", "undo", "send", "tab"} {
		d.extMailArchiveRoute(mux, "/api/ext/chat/mail/drafts/{draft_id}/"+action, map[string]http.HandlerFunc{
			"POST": d.handleExtMailDraftAction(action),
		})
	}
}

type extMailDraftCreateRequest struct {
	PluginID                string                          `json:"plugin_id"`
	WorkspaceID             string                          `json:"workspace_id"`
	SourceConversationExtID string                          `json:"source_conversation_ext_id,omitempty"`
	ReplyThreadID           string                          `json:"reply_thread_id,omitempty"`
	InReplyTo               string                          `json:"in_reply_to,omitempty"`
	To                      []string                        `json:"to,omitempty"`
	CC                      []string                        `json:"cc,omitempty"`
	BCC                     []string                        `json:"bcc,omitempty"`
	Subject                 string                          `json:"subject,omitempty"`
	Body                    string                          `json:"body,omitempty"`
	Attachments             []wschat.MailDraftAttachmentRef `json:"attachments,omitempty"`
	TabOpen                 *bool                           `json:"tab_open,omitempty"`
}

type extMailDraftPatchRequest struct {
	PluginID         string                           `json:"plugin_id"`
	WorkspaceID      string                           `json:"workspace_id"`
	ExpectedRevision *int64                           `json:"expected_revision"`
	Subject          *string                          `json:"subject,omitempty"`
	Body             *string                          `json:"body,omitempty"`
	To               *[]string                        `json:"to,omitempty"`
	CC               *[]string                        `json:"cc,omitempty"`
	BCC              *[]string                        `json:"bcc,omitempty"`
	ReplyThreadID    *string                          `json:"reply_thread_id,omitempty"`
	InReplyTo        *string                          `json:"in_reply_to,omitempty"`
	Attachments      *[]wschat.MailDraftAttachmentRef `json:"attachments,omitempty"`
	TabOpen          *bool                            `json:"tab_open,omitempty"`
}

type extMailDraftRevisionRequest struct {
	PluginID         string `json:"plugin_id"`
	WorkspaceID      string `json:"workspace_id"`
	ExpectedRevision *int64 `json:"expected_revision"`
}

type extMailDraftLinkRequest struct {
	PluginID         string `json:"plugin_id"`
	WorkspaceID      string `json:"workspace_id"`
	ExpectedRevision *int64 `json:"expected_revision"`
	SessionKey       string `json:"session_key"`
}

type extMailDraftTabRequest struct {
	PluginID         string `json:"plugin_id"`
	WorkspaceID      string `json:"workspace_id"`
	ExpectedRevision *int64 `json:"expected_revision"`
	TabOpen          *bool  `json:"tab_open"`
}

func extMailDraftCheckScope(w http.ResponseWriter, pluginID, workspaceID string) bool {
	if err := wsext.ValidatePluginID(pluginID); err != nil {
		extChatError(w, extChatInvalid("invalid plugin_id"))
		return false
	}
	if strings.TrimSpace(workspaceID) == "" {
		extChatError(w, extChatInvalid("workspace_id is required"))
		return false
	}
	return true
}

func extMailDraftExpectedRevision(w http.ResponseWriter, expected *int64) (int64, bool) {
	if expected == nil || *expected < 1 {
		extChatError(w, extChatInvalid("expected_revision is required and must be positive"))
		return 0, false
	}
	return *expected, true
}

// extMailDraftValidateAttachments enforces the canonical reference
// shape at the HTTP boundary: exactly one payload identity per ref
// (scope-owned SHA-256 blob XOR an external-link URL), never a path.
// Strict decoding already rejects unknown fields such as "path".
func extMailDraftValidateAttachments(w http.ResponseWriter, refs []wschat.MailDraftAttachmentRef) bool {
	for _, ref := range refs {
		if ref.SizeBytes < 0 {
			extChatError(w, extChatInvalid("attachment size_bytes must not be negative"))
			return false
		}
		if ref.ExternalLink {
			if ref.SHA256 != "" || strings.TrimSpace(ref.URL) == "" {
				extChatError(w, extChatInvalid("external-link attachments require url and no sha256"))
				return false
			}
		} else if strings.TrimSpace(ref.SHA256) == "" || ref.URL != "" {
			extChatError(w, extChatInvalid("blob attachments require sha256 and no url"))
			return false
		}
		if strings.ContainsAny(ref.Filename, "\r\n") || strings.ContainsAny(ref.URL, "\r\n") {
			extChatError(w, extChatInvalid("attachment fields must not contain newlines"))
			return false
		}
	}
	return true
}

// extMailDraftValidateSessionKey accepts exactly the hosted session
// reply ID: a nonblank, whitespace-trimmed identity token. It is an
// identity check, never a credential — values are stored byte-exact so
// the AI surface can require an exact session match.
func extMailDraftValidateSessionKey(w http.ResponseWriter, key string) bool {
	if strings.TrimSpace(key) == "" || key != strings.TrimSpace(key) || len(key) > 512 ||
		strings.IndexFunc(key, unicode.IsControl) >= 0 {
		extChatError(w, extChatInvalid("session_key must be a hosted session reply ID (nonblank, no surrounding whitespace)"))
		return false
	}
	return true
}

func (d *Daemon) handleExtMailDraftCreate(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	var req extMailDraftCreateRequest
	if !extChatDecode(w, r, &req) {
		return
	}
	if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
		return
	}
	if !extMailDraftValidateAttachments(w, req.Attachments) {
		return
	}
	view, err := d.extChat.CreateMailDraft(r.Context(), wschat.CreateMailDraftInput{
		PluginID: req.PluginID, WorkspaceID: req.WorkspaceID,
		SourceConversationExtID: req.SourceConversationExtID,
		ReplyThreadID:           req.ReplyThreadID, InReplyTo: req.InReplyTo,
		To: req.To, CC: req.CC, BCC: req.BCC, Subject: req.Subject, Body: req.Body,
		Attachments: req.Attachments, TabOpen: req.TabOpen,
	})
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"draft": view})
}

func (d *Daemon) handleExtMailDrafts(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	pluginID, workspaceID, ok := extMailScopeQuery(w, r)
	if !ok {
		return
	}
	limit, err := extChatInt(r, "limit", 50, 200)
	if err != nil {
		extChatError(w, err)
		return
	}
	drafts, err := d.extChat.ListMailDrafts(r.Context(), pluginID, workspaceID, limit)
	if err != nil {
		d.extMailError(w, err)
		return
	}
	if drafts == nil {
		drafts = []wschat.MailDraftSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (d *Daemon) handleExtMailDraftGet(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	pluginID, workspaceID, ok := extMailScopeQuery(w, r)
	if !ok {
		return
	}
	view, err := d.extChat.GetMailDraft(r.Context(), pluginID, workspaceID, r.PathValue("draft_id"))
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": view})
}

func (d *Daemon) handleExtMailDraftPatch(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	var req extMailDraftPatchRequest
	if !extChatDecode(w, r, &req) {
		return
	}
	if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
		return
	}
	expected, ok := extMailDraftExpectedRevision(w, req.ExpectedRevision)
	if !ok {
		return
	}
	draftID := r.PathValue("draft_id")
	content := req.Subject != nil || req.Body != nil || req.To != nil || req.CC != nil || req.BCC != nil ||
		req.ReplyThreadID != nil || req.InReplyTo != nil || req.Attachments != nil
	if req.TabOpen != nil && content {
		extChatError(w, extChatInvalid("tab_open must be patched separately from draft content"))
		return
	}
	if req.TabOpen != nil {
		view, err := d.extChat.SetMailDraftTabOpen(r.Context(), req.PluginID, req.WorkspaceID, draftID, expected, *req.TabOpen)
		if err != nil {
			d.extMailError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"draft": view})
		return
	}
	if !content {
		extChatError(w, extChatInvalid("no draft changes supplied"))
		return
	}
	if req.Attachments != nil && !extMailDraftValidateAttachments(w, *req.Attachments) {
		return
	}
	view, err := d.extChat.UpdateMailDraft(r.Context(), req.PluginID, req.WorkspaceID, draftID, expected, wschat.MailDraftEdit{
		Subject: req.Subject, Body: req.Body, To: req.To, CC: req.CC, BCC: req.BCC,
		ReplyThreadID: req.ReplyThreadID, InReplyTo: req.InReplyTo, Attachments: req.Attachments,
	})
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": view})
}

func (d *Daemon) handleExtMailDraftDelete(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	pluginID, workspaceID, ok := extMailScopeQuery(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("expected_revision")
	expected, err := strconv.ParseInt(raw, 10, 64)
	if raw == "" || err != nil || expected < 1 {
		extChatError(w, extChatInvalid("expected_revision query parameter is required and must be positive"))
		return
	}
	draftID := r.PathValue("draft_id")
	if err := d.extChat.DeleteMailDraft(r.Context(), pluginID, workspaceID, draftID, expected); err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "draft_id": draftID})
}

func (d *Daemon) handleExtMailDraftAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.extMailServiceReady(w) {
			return
		}
		draftID := r.PathValue("draft_id")
		ctx := r.Context()
		switch action {
		case "link":
			var req extMailDraftLinkRequest
			if !extChatDecode(w, r, &req) {
				return
			}
			if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
				return
			}
			expected, ok := extMailDraftExpectedRevision(w, req.ExpectedRevision)
			if !ok || !extMailDraftValidateSessionKey(w, req.SessionKey) {
				return
			}
			view, err := d.extChat.LinkMailDraft(ctx, req.PluginID, req.WorkspaceID, draftID, expected, req.SessionKey)
			d.extMailDraftActionResult(w, view, err)
		case "tab":
			var req extMailDraftTabRequest
			if !extChatDecode(w, r, &req) {
				return
			}
			if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
				return
			}
			expected, ok := extMailDraftExpectedRevision(w, req.ExpectedRevision)
			if !ok {
				return
			}
			if req.TabOpen == nil {
				extChatError(w, extChatInvalid("tab_open is required"))
				return
			}
			view, err := d.extChat.SetMailDraftTabOpen(ctx, req.PluginID, req.WorkspaceID, draftID, expected, *req.TabOpen)
			d.extMailDraftActionResult(w, view, err)
		case "send":
			var req extMailDraftRevisionRequest
			if !extChatDecode(w, r, &req) {
				return
			}
			if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
				return
			}
			expected, ok := extMailDraftExpectedRevision(w, req.ExpectedRevision)
			if !ok {
				return
			}
			// Human-only: this owner route is the sole send trigger.
			result, err := d.extChat.SendMailDraft(ctx, wschat.SendMailDraftInput{
				PluginID: req.PluginID, WorkspaceID: req.WorkspaceID, DraftID: draftID, ExpectedRevision: expected,
			})
			if err != nil {
				d.extMailError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		default:
			var req extMailDraftRevisionRequest
			if !extChatDecode(w, r, &req) {
				return
			}
			if !extMailDraftCheckScope(w, req.PluginID, req.WorkspaceID) {
				return
			}
			expected, ok := extMailDraftExpectedRevision(w, req.ExpectedRevision)
			if !ok {
				return
			}
			var view wschat.MailDraftView
			var err error
			switch action {
			case "unlink":
				view, err = d.extChat.UnlinkMailDraft(ctx, req.PluginID, req.WorkspaceID, draftID, expected)
			case "apply-diff":
				view, err = d.extChat.ApplyMailDraftDiff(ctx, req.PluginID, req.WorkspaceID, draftID, expected)
			case "discard-diff":
				view, err = d.extChat.DiscardMailDraftDiff(ctx, req.PluginID, req.WorkspaceID, draftID, expected)
			case "undo":
				view, err = d.extChat.UndoMailDraft(ctx, req.PluginID, req.WorkspaceID, draftID, expected)
			default:
				extChatError(w, extChatInvalid("unknown mail draft action"))
				return
			}
			d.extMailDraftActionResult(w, view, err)
		}
	}
}

func (d *Daemon) extMailDraftActionResult(w http.ResponseWriter, view wschat.MailDraftView, err error) {
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": view})
}
