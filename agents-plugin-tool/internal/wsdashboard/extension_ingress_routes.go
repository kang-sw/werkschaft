package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	extensionIngressPrefix       = "/api/ext/"
	extensionWebhookMaxBodyBytes = 1 << 20 // 1 MiB body cap per (38)
)

// isExtensionIngressPath reports whether path belongs to the loopback-only
// extension ingress surface: /api/ext/<id>/webhook/<secret>/* or
// /api/ext/<id>/oauth/callback.
func isExtensionIngressPath(path string) bool {
	if !strings.HasPrefix(path, extensionIngressPrefix) {
		return false
	}
	rest := strings.TrimPrefix(path, extensionIngressPrefix)
	id, after, ok := strings.Cut(rest, "/")
	if !ok || id == "" {
		return false
	}
	return after == "oauth/callback" || strings.HasPrefix(after, "webhook/")
}

func (d *Daemon) registerExtensionIngressRoutes(mux *http.ServeMux) {
	mux.HandleFunc(extensionIngressPrefix, d.handleExtensionIngress)
}

func (d *Daemon) handleExtensionIngress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Loopback-only guard: non-loopback requests ALWAYS receive 404 in both
	// loopback and LAN modes so ingress endpoints are undiscoverable on LAN.
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, extensionIngressPrefix)
	pluginID, after, ok := strings.Cut(rest, "/")
	if !ok || validExtensionID(pluginID) != nil {
		http.NotFound(w, r)
		return
	}
	if after == "oauth/callback" {
		d.handleExtensionOAuthCallback(w, r, pluginID)
		return
	}
	if hookRest, isHook := strings.CutPrefix(after, "webhook/"); isHook {
		d.handleExtensionWebhook(w, r, pluginID, hookRest)
		return
	}
	http.NotFound(w, r)
}

func (d *Daemon) handleExtensionWebhook(w http.ResponseWriter, r *http.Request, pluginID, hookRest string) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.Header().Set("Allow", "POST, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	secret, subpath, hasSub := strings.Cut(hookRest, "/")
	if secret == "" {
		http.NotFound(w, r)
		return
	}
	forwardedPath := "/"
	if hasSub && subpath != "" {
		forwardedPath = "/" + subpath
	}

	if d.extSupervisor == nil {
		http.NotFound(w, r)
		return
	}
	spec, ok := d.extSupervisor.PluginSpec(pluginID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !spec.WebhookIngress {
		http.Error(w, "webhook ingress is not enabled by this extension manifest", http.StatusForbidden)
		return
	}
	snap, ok := d.extSupervisor.Snapshot(pluginID)
	if !ok || !snap.Enabled {
		http.Error(w, "extension is disabled", http.StatusForbidden)
		return
	}

	credStore := d.extensionCredStore()
	if credStore == nil {
		http.Error(w, "webhook credentials are unavailable", http.StatusServiceUnavailable)
		return
	}
	matched, err := credStore.VerifyExtensionPluginWebhookSecret(pluginID, secret)
	if err != nil {
		http.Error(w, "webhook verification failed", http.StatusInternalServerError)
		return
	}
	if !matched {
		http.Error(w, "invalid webhook secret", http.StatusForbidden)
		return
	}

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionWebhookMaxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "webhook request body exceeds 1 MiB limit", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}

	headers := make(map[string][]string, len(r.Header))
	for k, vals := range r.Header {
		// Never forward dashboard cookies into an extension adapter.
		if strings.EqualFold(k, "Cookie") {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		headers[k] = cp
	}

	params := wsext.HTTPRequestParams{
		Method:  r.Method,
		Path:    forwardedPath,
		Query:   r.URL.RawQuery,
		Headers: headers,
	}
	if utf8.Valid(rawBody) {
		text := string(rawBody)
		params.BodyText = &text
	} else {
		if d.extBlobs == nil {
			http.Error(w, "binary webhook staging is unavailable", http.StatusServiceUnavailable)
			return
		}
		meta, err := d.extBlobs.StageDirect(
			r.Context(),
			pluginID,
			"",
			r.Header.Get("Content-Type"),
			"",
			"webhook_body",
			rawBody,
		)
		if err != nil {
			http.Error(w, "failed to stage binary webhook body", http.StatusInternalServerError)
			return
		}
		params.BodyBlobID = meta.BlobID
		// Transient binary webhook input blobs are cleaned up once ext/http_request
		// finishes (whether it succeeds or fails) to prevent unbounded disk/SQLite growth.
		defer func(blobID string) {
			_ = d.extBlobs.DeleteBlob(context.Background(), pluginID, blobID)
		}(meta.BlobID)
	}

	res, err := d.extSupervisor.HTTPRequest(r.Context(), pluginID, params)
	if err != nil {
		switch {
		case errors.Is(err, wsext.ErrPluginNotFound):
			http.NotFound(w, r)
		case errors.Is(err, wsext.ErrPluginDisabled):
			http.Error(w, "extension is disabled", http.StatusForbidden)
		default:
			http.Error(w, "extension webhook handler failed", http.StatusBadGateway)
		}
		return
	}

	status := res.Status
	if status < 100 || status > 599 {
		status = http.StatusOK
	}
	for k, vals := range res.Headers {
		if isBlockedWebhookResponseHeader(k) {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(status)
	if res.BodyText != "" {
		_, _ = io.WriteString(w, res.BodyText)
	}
}

func isBlockedWebhookResponseHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "set-cookie", "connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailers", "transfer-encoding", "upgrade",
		"content-length", "access-control-allow-origin", "access-control-allow-credentials":
		return true
	default:
		return false
	}
}

func (d *Daemon) handleExtensionOAuthCallback(w http.ResponseWriter, r *http.Request, pluginID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if d.extSupervisor == nil {
		http.NotFound(w, r)
		return
	}
	snap, ok := d.extSupervisor.Snapshot(pluginID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !snap.Enabled {
		http.Error(w, "extension is disabled", http.StatusForbidden)
		return
	}

	res, err := d.extSupervisor.OAuthCallback(r.Context(), pluginID, r.URL.RawQuery)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, wsext.ErrPluginDisabled) {
			status = http.StatusForbidden
		}
		if wantsJSON(r) {
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeOAuthCallbackHTML(w, status, "Authentication failed", err.Error())
		return
	}
	if wantsJSON(r) {
		writeJSON(w, http.StatusOK, res)
		return
	}
	title := "Authentication updated"
	msg := res.Message
	switch res.Status {
	case wsext.AuthStatusAuthenticated:
		title = "Authentication complete"
		if msg == "" {
			msg = "You may close this tab and return to Settings."
		}
	case wsext.AuthStatusChallenge:
		title = "Additional verification required"
		if msg == "" {
			msg = "Return to Settings to complete the next authentication step."
		}
	case wsext.AuthStatusFailed:
		title = "Authentication failed"
		if msg == "" {
			msg = "Return to Settings and try again."
		}
	}
	writeOAuthCallbackHTML(w, http.StatusOK, title, msg)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
}

func writeOAuthCallbackHTML(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>%s</title>`+
		`<style>body{font-family:system-ui,-apple-system,sans-serif;background:#121316;color:#e6e8ec;display:grid;place-items:center;min-height:100vh;margin:0;padding:24px}`+
		`main{max-width:440px;background:#1c1e24;border-radius:14px;padding:24px 28px}h1{font-size:18px;margin:0 0 8px}p{font-size:14px;line-height:1.5;color:#a9b0bc;margin:0}</style>`+
		`</head><body><main><h1>%s</h1><p>%s</p></main></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}
