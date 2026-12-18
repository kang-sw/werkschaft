package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func miniChatError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": message, "code": code, "message": message})
}

func miniChatResult(w http.ResponseWriter, state MiniChatState, err error) {
	if err != nil {
		if errors.Is(err, wsconfig.ErrDisabledHarness) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": err.Error(), "code": "disabled_harness", "message": err.Error(),
			})
			return
		}
		var unavailable *MiniChatUnavailable
		if errors.As(err, &unavailable) {
			status := http.StatusServiceUnavailable
			if unavailable.Code == "disabled_harness" {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]any{
				"error": unavailable.Message, "code": unavailable.Code,
				"harness": unavailable.Harness, "message": unavailable.Message, "unavailable": unavailable,
			})
			return
		}
		miniChatError(w, http.StatusBadRequest, "mini_request_failed", err.Error())
		return
	}
	if state.MiniReplyID != "" {
		state.IframeURL = "/s/" + state.MiniReplyID + "?frame=1&compact=1&hide_composer=1"
	}
	if state.AvailableHarnesses == nil {
		state.AvailableHarnesses = []string{}
	}
	writeJSON(w, http.StatusOK, state)
}

// miniChatOwner admits only an existing, open, ordinary hosted lead. The
// route's lead ID selects ownership; JSON never supplies a role or recipient.
func (d *Daemon) miniChatOwner(w http.ResponseWriter, r *http.Request, rid string) bool {
	if !ValidReplyID(rid) {
		miniChatError(w, http.StatusNotFound, "mini_owner_not_found", "lead session not found")
		return false
	}
	rec, ok := d.agentRecord(rid)
	if !ok {
		miniChatError(w, http.StatusNotFound, "mini_owner_not_found", "lead session not found")
		return false
	}
	if !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" || rec.ClosedAt != "" || rec.HandedOffAt != "" || d.isMiniSession(rid) {
		miniChatError(w, http.StatusForbidden, "mini_owner_refused", "mini-assistant owner must be an open ordinary lead")
		return false
	}
	return true
}

func miniChatBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		miniChatError(w, http.StatusBadRequest, "mini_invalid_json", err.Error())
		return false
	}
	// Refuse trailing data as well as unknown recipient/role/owner fields.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		miniChatError(w, http.StatusBadRequest, "mini_invalid_json", "expected one JSON object")
		return false
	}
	return true
}

func (d *Daemon) handleMiniChat(w http.ResponseWriter, r *http.Request, rid, op string) {
	want := http.MethodPost
	if op == "" || op == "/history" {
		want = http.MethodGet
	}
	switch op {
	case "", "/ensure", "/send", "/stop", "/reset", "/harness", "/history", "/digest":
	default:
		miniChatError(w, http.StatusNotFound, "mini_route_not_found", "unknown mini-chat operation")
		return
	}
	if r.Method != want {
		miniChatError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if want == http.MethodPost {
		local, own := TrustedWrite(r)
		if !local || !own {
			miniChatError(w, http.StatusForbidden, "mini_write_refused", "trusted same-origin request required")
			return
		}
	}
	if d.mini == nil {
		miniChatError(w, http.StatusServiceUnavailable, "mini_unavailable", "hosted mini-assistants are unavailable")
		return
	}
	if !d.miniChatOwner(w, r, rid) {
		return
	}
	ctx := r.Context()
	switch op {
	case "":
		st, err := d.mini.State(ctx, rid)
		miniChatResult(w, st, err)
	case "/ensure":
		st, err := d.mini.Ensure(ctx, rid)
		miniChatResult(w, st, err)
	case "/send":
		var body struct {
			Prompt string `json:"prompt"`
		}
		if !miniChatBody(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.Prompt) == "" {
			miniChatError(w, http.StatusBadRequest, "mini_empty_prompt", "prompt is required")
			return
		}
		st, err := d.mini.Send(ctx, rid, body.Prompt)
		miniChatResult(w, st, err)
	case "/reset":
		// Reuse owner teardown: it serializes with admission, closes the
		// conversation/process, and deletes the persisted mini binding.
		if err := d.mini.CloseForLead(ctx, rid); err != nil {
			miniChatResult(w, MiniChatState{}, err)
			return
		}
		st, err := d.mini.State(ctx, rid)
		miniChatResult(w, st, err)
	case "/stop":
		if err := d.mini.Stop(ctx, rid); err != nil {
			miniChatResult(w, MiniChatState{}, err)
			return
		}
		st, err := d.mini.State(ctx, rid)
		miniChatResult(w, st, err)
	case "/harness":
		var body struct {
			Harness  string `json:"harness"`
			Provider string `json:"provider,omitempty"`
			Model    string `json:"model,omitempty"`
			Effort   string `json:"effort,omitempty"`
		}
		if !miniChatBody(w, r, &body) {
			return
		}
		st, err := d.mini.SetHarness(ctx, rid, body.Harness, body.Provider, body.Model, body.Effort)
		miniChatResult(w, st, err)
	case "/history":
		st, err := d.mini.State(ctx, rid)
		if err != nil {
			miniChatResult(w, st, err)
			return
		}
		if st.MiniReplyID == "" {
			writeJSON(w, http.StatusOK, map[string]any{"mini_reply_id": "", "messages": []any{}})
			return
		}
		if err := d.mini.VerifyMiniOwnership(rid, st.MiniReplyID); err != nil {
			miniChatError(w, http.StatusForbidden, "mini_ownership_refused", "mini-assistant ownership mismatch")
			return
		}
		res, err := d.ConvHistory(ctx, ConvHistoryRequest{SessionID: st.MiniReplyID, AllowMiniOwner: rid})
		if err != nil {
			miniChatResult(w, MiniChatState{}, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mini_reply_id": st.MiniReplyID, "messages": res.Items, "has_more": res.HasMore})
	case "/digest":
		var body struct {
			Content string `json:"content"`
		}
		if !miniChatBody(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.Content) == "" {
			miniChatError(w, http.StatusBadRequest, "mini_empty_digest", "content is required")
			return
		}
		if d.miniDigest == nil {
			miniChatError(w, http.StatusServiceUnavailable, "mini_delivery_unavailable", "mailbox delivery is unavailable")
			return
		}
		sentAt, err := d.miniDigest(ctx, rid, body.Content)
		if err != nil {
			miniChatError(w, http.StatusBadGateway, "mini_delivery_failed", fmt.Sprintf("digest delivery failed: %v", err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": "id:" + rid, "sent_at": sentAt})
	}
}
