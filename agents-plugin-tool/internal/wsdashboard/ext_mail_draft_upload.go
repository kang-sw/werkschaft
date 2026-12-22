package wsdashboard

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Raw-body draft attachment upload: POST
// /api/ext/chat/mail/drafts/{draft_id}/attachments?plugin_id=...&
// workspace_id=...&expected_revision=...&filename=...
//
// The request body is the raw file bytes (no multipart, no JSON, no
// size cap); the MIME type comes from the Content-Type header with an
// application/octet-stream fallback, and the filename from the query
// (validated as a plain display name before any byte is consumed).
// The archive checks scope and expected_revision before reading the body
// and again when committing the private spool. A stale upload returns 409
// revision_conflict with current_revision and stores nothing. Success
// returns {draft} exactly like a content PATCH (the upload is a
// revision-checked attachment append with undo snapshot and the usual
// mail.draft.updated event). The route reuses extMailArchiveRoute:
// loopback viewer only, TrustedWrite same-origin for POST, and a
// per-method allowlist that answers 405 to anything but POST.

func (d *Daemon) handleExtMailDraftAttachmentUpload(w http.ResponseWriter, r *http.Request) {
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
	filename := r.URL.Query().Get("filename")
	if err := wsmailarchive.ValidateDraftAttachmentFilename(filename); err != nil {
		extChatError(w, extChatInvalid("invalid filename"))
		return
	}
	if r.Body == nil {
		extChatError(w, extChatInvalid("attachment body is required"))
		return
	}
	mime := strings.TrimSpace(r.Header.Get("Content-Type"))
	view, err := d.extChat.UploadMailDraftAttachment(r.Context(), pluginID, workspaceID, r.PathValue("draft_id"), expected, filename, mime, r.Body)
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": view})
}
