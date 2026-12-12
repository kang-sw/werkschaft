package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

// RuntimeFetchPath stages signed runtime updates for same-user machine callers.
const RuntimeFetchPath = "/api/runtime/fetch"

type runtimeFetchRequest struct {
	Channel        string `json:"channel"`
	Into           string `json:"into"`
	ShellAPI       int    `json:"shell_api"`
	CurrentVersion string `json:"current_version,omitempty"`
	MCPProtocol    string `json:"mcp_protocol,omitempty"`
	ManifestURL    string `json:"manifest_url,omitempty"`
}

func (d *Daemon) handleRuntimeFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) || len(r.Header.Values("Origin")) > 0 || crossSiteFetch(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !d.endpointBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req runtimeFetchRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid runtime fetch request", http.StatusBadRequest)
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF || (req.Channel != "stable" && req.Channel != "canary") || !filepath.IsAbs(req.Into) || req.ShellAPI < 1 {
		http.Error(w, "invalid runtime fetch request", http.StatusBadRequest)
		return
	}
	if req.ManifestURL != "" {
		u, err := url.Parse(req.ManifestURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			http.Error(w, "manifest_url must be an absolute https URL", http.StatusBadRequest)
			return
		}
	}
	if req.MCPProtocol == "" {
		req.MCPProtocol = mcpframe.ProtocolVersion
	}
	// A daemon-wide gate also covers aliased destination paths. Cancellation
	// while queued must not start another fetch after the client has gone.
	d.runtimeFetchOnce.Do(func() { d.runtimeFetchGate = make(chan struct{}, 1) })
	select {
	case d.runtimeFetchGate <- struct{}{}:
		defer func() { <-d.runtimeFetchGate }()
	case <-r.Context().Done():
		return
	}
	if r.Context().Err() != nil {
		return
	}
	key, _ := wsruntimeupdate.ResolvePubkey("", os.Getenv)
	result := wsruntimeupdate.Fetch(r.Context(), wsruntimeupdate.Options{
		Channel: req.Channel, Into: req.Into, ShellAPI: req.ShellAPI,
		CurrentVersion: req.CurrentVersion, MCPProtocol: req.MCPProtocol,
		ManifestURL: req.ManifestURL, Pubkey: key, Platform: wsruntimeupdate.DefaultPlatform(),
	})
	// Match the CLI's --json line, including the trailing newline.
	data, _ := json.Marshal(result)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(data, byte(10)))
}
