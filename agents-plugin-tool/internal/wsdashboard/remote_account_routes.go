package wsdashboard

import (
	"errors"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wsremote"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Only protocol codes with a public meaning may cross the dashboard boundary.
func remoteAccountCode(code string) string {
	switch code {
	case "invalid_record", "unauthorized", "stale_request", "replayed_request", "unknown_issuer", "invalid_signature", "issuer_invalid", "unknown_subject", "account_mismatch", "revoked_subject", "subject_conflict", "token_conflict", "head_mismatch", "unclaimed", "already_claimed", "rate_limited", "unconfigured", "store_error", "invalid_body", "unknown_device", "host_mismatch", "slot_exists", "enrollment_expired", "sas_mismatch", "v2_required", "finish_setup_needed", "not_member", "subject_active", "not_approver", "move_not_available":
		return code
	}
	return "account_failed"
}

func remoteAccountTypedError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	status, code := 400, "account_failed"
	var member *wsremote.AccountMemberError
	if errors.As(err, &member) {
		remoteChatError(w, 409, "account_member", "leave the account first")
		return true
	}
	var leave *wsremote.AccountLeaveError
	var wire *wsremote.AccountHTTPError
	var local *account.Error
	switch {
	case errors.As(err, &leave):
		status, code = 409, "needs_approver_revoke"
	case errors.As(err, &wire):
		status = wire.StatusCode
		if status < 400 || status > 599 {
			status = 502
		}
		if wire.Protocol != nil {
			code = remoteAccountCode(wire.Protocol.Code)
		}
	case errors.As(err, &local):
		code = remoteAccountCode(local.Code)
		switch code {
		case "unauthorized", "unknown_issuer", "invalid_signature", "issuer_invalid", "host_mismatch", "not_approver":
			status = 403
		case "unknown_subject":
			status = 404
		case "subject_active", "not_member", "account_mismatch", "revoked_subject", "subject_conflict", "token_conflict", "head_mismatch", "unclaimed", "already_claimed", "slot_exists", "enrollment_expired", "finish_setup_needed", "move_not_available":
			status = 409
		}
	default:
		return false
	}
	remoteChatError(w, status, code, "account request failed")
	return true
}
func remoteAccountError(w http.ResponseWriter, err error) {
	if remoteAccountTypedError(w, err) {
		return
	}
	if errors.Is(err, wsremote.ErrSharedConfirmationRequired) {
		remoteChatError(w, 400, "confirmation_required", "shared worker confirmation required")
		return
	}
	var step *wsremote.DeployStepError
	if errors.As(err, &step) {
		code, status := remoteAccountCode(string(step.Code)), 502
		switch string(step.Code) {
		case "shared_probe_failed", "deploy_failed", "teardown_failed", "missing_node_toolchain", "oauth_timeout", "cancelled":
			code = string(step.Code)
		case "auth_required":
			code, status = "auth_required", 401
		case "multiple_accounts_select":
			accounts := step.Accounts
			if accounts == nil {
				accounts = []wsremote.DeployAccount{}
			}
			remoteChatErrorDetail(w, 409, "multiple_accounts_select", "select a Cloudflare account", map[string]any{"accounts": accounts})
			return
		}
		remoteChatError(w, status, code, "shared worker operation failed")
		return
	}
	if errors.Is(err, wsremote.ErrDeployRunning) {
		remoteChatError(w, 409, "deploy_running", "a Cloudflare deployment is already running")
		return
	}
	if remoteChatBridgeUnavailable(err) {
		remoteChatError(w, 503, "bridge_unavailable", "remote bridge is unavailable")
		return
	}
	remoteChatError(w, 400, "account_failed", "account request failed")
}

// Invoked only after the common local viewer, origin and bridge gates.
func (d *Daemon) handleRemoteAccount(w http.ResponseWriter, r *http.Request, b *wsremote.Bridge, path string) {
	method := http.MethodPost
	switch path {
	case "status", "enrollments":
		method = http.MethodGet
	case "deploy", "finish-setup", "join", "approve", "revoke", "affected", "sync", "leave", "delete-shared-worker", "recertify", "move", "legacy-relay/delete":
	default:
		remoteChatError(w, 404, "not_found", "unknown account route")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		remoteChatError(w, 405, "method_not_allowed", "method not allowed")
		return
	}
	m := b.Account()
	var err error
	switch path {
	case "status":
		writeJSON(w, 200, struct {
			wsremote.AccountStatus
			SharedDeploy wsremote.CFDeployStatus `json:"shared_deploy"`
		}{m.Status(), b.SharedCFDeployStatus()})
		return
	case "move", "legacy-relay/delete":
		d.handleRemoteAccountMove(w, r, b, path)
		return
	case "deploy", "finish-setup":
		var req struct {
			AccountID string `json:"account_id"`
			HostLabel string `json:"host_label"`
		}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		var view wsremote.CFDeployStatus
		if path == "deploy" {
			view, err = b.StartSharedCFDeploy(req.AccountID, req.HostLabel)
		} else {
			view, err = b.FinishSharedCFSetup(req.AccountID, req.HostLabel)
		}
		if err == nil {
			writeJSON(w, 200, map[string]any{"job_id": view.JobID, "state": view.State})
			return
		}
	case "join":
		var req struct {
			RelayURL       string `json:"relay_url"`
			BootstrapToken string `json:"bootstrap_token"`
			HostLabel      string `json:"host_label"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		if req.HostLabel == "" {
			view := b.ServeStatus()
			req.HostLabel = view.HostName
			if req.HostLabel == "" {
				req.HostLabel = view.HostID
			}
		}
		err = m.DirectURL(r.Context(), req.RelayURL, req.BootstrapToken, req.HostLabel)
	case "enrollments":
		var rows []wsremote.AccountPendingEnrollment
		rows, err = m.PendingEnrollments(r.Context())
		if err == nil {
			// Deliberately copy public fields: embedding Enrollment would expose token_hash.
			type publicEnrollment struct {
				EnrollmentID string    `json:"enrollment_id"`
				ExpiresAt    time.Time `json:"expires_at"`
				AccountID    string    `json:"account_id"`
				HostID       string    `json:"host_id"`
				HostLabel    string    `json:"host_label"`
				X25519Pub    string    `json:"x25519_pub"`
				Ed25519Pub   string    `json:"ed25519_pub"`
				SAS          string    `json:"sas"`
			}
			out := []publicEnrollment{}
			for _, p := range rows {
				out = append(out, publicEnrollment{p.EnrollmentID, p.ExpiresAt, p.AccountID, p.HostID, p.HostLabel, p.X25519Pub, p.Ed25519Pub, p.SAS})
			}
			writeJSON(w, 200, map[string]any{"enrollments": out})
			return
		}
	case "approve":
		var req struct {
			EnrollmentID string `json:"enrollment_id"`
			SAS          string `json:"sas"`
			Approver     *bool  `json:"approver"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		err = m.Approve(r.Context(), req.EnrollmentID, req.Approver, req.SAS)
	case "revoke", "affected":
		var req struct {
			Ed25519Pub  string `json:"ed25519_pub"`
			Mode        string `json:"mode"`
			SinceLogSeq uint64 `json:"since_log_seq"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		if path == "affected" {
			writeJSON(w, 200, map[string]any{"subjects": m.Affected(req.Ed25519Pub, req.Mode, req.SinceLogSeq)})
			return
		}
		err = m.Revoke(r.Context(), req.Ed25519Pub, req.Mode, req.SinceLogSeq)
	case "recertify":
		var req struct {
			Ed25519Pub string `json:"ed25519_pub"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		var status wsremote.AccountStatus
		status, err = m.Recertify(r.Context(), req.Ed25519Pub)
		if err == nil {
			writeJSON(w, 200, status)
			return
		}
	case "sync":
		var req struct{}
		if !remoteChatBody(w, r, &req, true) {
			return
		}
		err = m.Sync(r.Context())
	case "leave":
		var req struct {
			Force bool `json:"force"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		var result wsremote.AccountLeaveResult
		result, err = m.Leave(r.Context(), req.Force)
		if err == nil {
			writeJSON(w, 200, result)
			return
		}
	case "delete-shared-worker":
		var req struct {
			Confirm string `json:"confirm"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		if req.Confirm != "ws-remote-relay" {
			remoteChatError(w, 400, "confirmation_required", "shared worker confirmation required")
			return
		}
		err = b.DeleteSharedWorker(r.Context(), req.Confirm)
		if err == nil {
			writeJSON(w, 200, map[string]bool{"deleted": true})
			return
		}
	}
	if err != nil {
		remoteAccountError(w, err)
		return
	}
	writeJSON(w, 200, m.Status())
}
