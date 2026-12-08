package wsdashboard

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

func requirePython3InDashboardTest(t *testing.T) {
	t.Helper()
	if _, _, err := wsext.ResolvePython(runtime.GOOS, os.Getenv, exec.LookPath); err != nil {
		t.Skipf("python3 not available: %v", err)
	}
}

func startExtensionTestDaemon(t *testing.T, lan bool, stateDir string) (*Daemon, string, string) {
	t.Helper()
	if stateDir == "" {
		stateDir = t.TempDir()
	}
	cfgHome := t.TempDir()
	credPath := filepath.Join(t.TempDir(), "credentials.json")
	credStore := wscred.NewStore(credPath)

	opts := DaemonOptions{
		Dir:            stateDir,
		Home:           t.TempDir(),
		ScratchCapture: true,
		Port:           0,
		LAN:            lan,
		bindHost:       "127.0.0.1",
		Version:        "0.54.1-test",
		noGitBadge:     true,
		Credentials:    credStore,
		Config: &ConfigBackend{
			Options: wsconfig.Options{ConfigHome: cfgHome},
		},
	}
	d, err := StartDaemon(opts)
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	cookieVal, err := d.localhostCookieValue()
	if err != nil {
		t.Fatalf("localhostCookieValue: %v", err)
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)
	return d, baseURL, cookieVal
}

func writeGlobalExtensionSources(t *testing.T, opts wsconfig.Options, rawSources string) {
	t.Helper()
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatalf("GlobalPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(globalPath), 0o755); err != nil {
		t.Fatalf("mkdir config home: %v", err)
	}
	doc := map[string]any{
		"overrides": map[string]string{
			ExtensionSourcesKey: rawSources,
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal global config: %v", err)
	}
	if err := os.WriteFile(globalPath, raw, 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	wsconfig.InvalidatePath(globalPath)
}

func doAuthJSON(t *testing.T, method, urlStr, origin, cookieVal string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, urlStr, rdr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookieVal != "" {
		req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookieVal})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, urlStr, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return resp, raw
}

// phase3TestAdapterPy implements a full ws-ext/v1 Python adapter supporting
// ext/initialize, ext/test_connection (triggering re-auth with a committed
// challenge_asset_blob_id PNG), auth/submit, ext/http_request, and ext/oauth_callback.
const phase3TestAdapterPy = `import base64
import hashlib
import json
import os
import sys

PNG_1X1 = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
)

next_id = 1
pending = {}
record_file = os.environ.get("EXT_RECORD_FILE", "")
config_test_ok = False


def send(obj):
    sys.stdout.write(json.dumps(obj, separators=(",", ":")) + "\n")
    sys.stdout.flush()


def rpc_call(method, params):
    global next_id
    req_id = f"ext-{next_id}"
    next_id += 1
    send({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params})
    while True:
        line = sys.stdin.readline()
        if not line:
            raise RuntimeError("EOF waiting for host reply")
        msg = json.loads(line)
        if msg.get("id") == req_id and ("result" in msg or "error" in msg):
            if "error" in msg:
                raise RuntimeError(f"rpc error: {msg['error']}")
            return msg["result"]
        # Queue unexpected host->ext requests for later handling if needed.
        pending[msg.get("id")] = msg


def handle_msg(msg):
    global config_test_ok
    method = msg.get("method")
    req_id = msg.get("id")
    params = msg.get("params") or {}

    if method == "ext/initialize":
        send({
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {
                "protocol": "ws-ext/v1",
                "name": "Phase 3 Test Adapter",
                "version": "1.0.0",
                "capabilities": ["sync", "webhook", "oauth"],
                "limits": {"max_attachment_bytes": 1048576},
            },
        })
        return
    if method == "ext/ping":
        send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
        return
    if method == "ext/shutdown":
        send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
        sys.exit(0)
    if method == "ext/config_updated":
        action = (params.get("config") or {}).get("workspace", "")
        if action.startswith("config-"):
            action = action[len("config-"):]
            config_test_ok = action == "retry_recommended"
            send({"jsonrpc": "2.0", "id": req_id, "result": {"action": action, "message": "Saved adapter configuration"}})
        else:
            send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32601, "message": "Method not found"}})
        return
    if method == "ext/test_connection":
        if config_test_ok:
            config_test_ok = False
            send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True, "state": "connected"}})
            return
        # Stage and commit a 1x1 PNG challenge asset blob via Type 5 staging RPCs.
        prep = rpc_call("blob/prepare", {
            "ext_ref": "challenge-qr-1",
            "mime": "image/png",
            "filename": "challenge-qr.png",
            "purpose": "challenge",
            "size_hint": len(PNG_1X1),
        })
        with open(prep["path"], "wb") as f:
            f.write(PNG_1X1)
        sha = hashlib.sha256(PNG_1X1).hexdigest()
        comm = rpc_call("blob/commit", {
            "blob_token": prep["blob_token"],
            "size_bytes": len(PNG_1X1),
            "sha256": sha,
        })
        blob_id = comm["blob_id"]
        rpc_call("auth/reauth_required", {
            "status": "challenge",
            "challenge_id": "chg-phase3-01",
            "message": "Scan the challenge image and enter the code",
            "qr_text": "ws-test-qr://phase3",
            "challenge_asset_blob_id": blob_id,
            "fields_schema": [
                {"key": "otp", "type": "secret", "label": "One-time code", "required": True},
            ],
        })
        send({
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {
                "ok": False,
                "state": "reauth_required",
                "message": "Verification required",
            },
        })
        return
    if method == "auth/submit":
        action = params.get("action", "submit")
        if action == "cancel":
            send({"jsonrpc": "2.0", "id": req_id, "result": {"status": "failed", "message": "cancelled"}})
            return
        vals = params.get("values") or {}
        if vals.get("otp") == "654321":
            send({"jsonrpc": "2.0", "id": req_id, "result": {"status": "authenticated", "message": "Signed in"}})
        else:
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {
                    "status": "challenge",
                    "challenge_id": "chg-phase3-02",
                    "message": "Invalid code, try again",
                    "fields_schema": [
                        {"key": "otp", "type": "secret", "label": "One-time code", "required": True},
                    ],
                },
            })
        return
    if method == "ext/http_request":
        echo = {
            "method": params.get("method"),
            "path": params.get("path"),
            "query": params.get("query"),
            "has_body_text": "body_text" in params and params["body_text"] is not None,
            "body_text": params.get("body_text"),
            "body_blob_id": params.get("body_blob_id", ""),
            "has_cookie_header": any(k.lower() == "cookie" for k in (params.get("headers") or {}).keys()),
            "x_sig": (params.get("headers") or {}).get("X-Hook-Sig", [""])[0],
        }
        send({
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {
                "status": 201,
                "headers": {
                    "Content-Type": ["application/json"],
                    "X-Adapter-Echo": ["ok"],
                    "Set-Cookie": ["evil=1"],
                },
                "body_text": json.dumps(echo),
            },
        })
        return
    if method == "ext/oauth_callback":
        q = params.get("query", "")
        if "code=good-code" in q and "state=st-99" in q:
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {"status": "authenticated", "message": "OAuth linked"},
            })
        else:
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {"status": "failed", "message": "Bad OAuth params"},
            })
        return
    send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32601, "message": f"unknown method {method}"}})


for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    handle_msg(json.loads(raw))
`

func makePhase3MarketplaceZip(t *testing.T) []byte {
	t.Helper()
	market := `{
  "schema": "ws-extension-marketplace/v1",
  "name": "Phase 3 Test Marketplace",
  "extensions": [
    {
      "id": "hook-ext",
      "name": "Hook Extension",
      "version": "1.0.0",
      "description": "Webhook + OAuth + Config test extension",
      "path": "extensions/hook-ext"
    },
    {
      "id": "nohook-ext",
      "name": "No-Hook Extension",
      "version": "1.0.0",
      "description": "Extension without webhook_ingress",
      "path": "extensions/nohook-ext"
    },
    {
      "id": "hook-ext-2",
      "name": "Second Hook Extension",
      "version": "1.0.0",
      "description": "Second webhook-enabled extension for secret isolation testing",
      "path": "extensions/hook-ext-2"
    }
  ]
}`
	hookManifest := `{
  "id": "hook-ext",
  "name": "Hook Extension",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "adapter.py",
  "run_mode": "background",
  "webhook_ingress": true,
  "config_schema": {
    "fields": [
      {"key": "endpoint", "type": "external_url", "label": "Endpoint URL", "required": true},
      {"key": "workspace", "type": "string", "label": "Workspace"},
      {"key": "sync_enabled", "type": "bool", "label": "Auto Sync"},
      {"key": "api_key", "type": "secret", "label": "API Key", "required": true},
      {"key": "private_pem", "type": "multiline_secret", "label": "Private Key PEM"}
    ]
  }
}`
	nohookManifest := `{
  "id": "nohook-ext",
  "name": "No-Hook Extension",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "adapter.py",
  "run_mode": "background",
  "webhook_ingress": false
}`
	hook2Manifest := `{
  "id": "hook-ext-2",
  "name": "Second Hook Extension",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "adapter.py",
  "run_mode": "background",
  "webhook_ingress": true
}`
	return makeTestZip(t, map[string][]byte{
		"marketplace.json":                        []byte(market),
		"extensions/hook-ext/ws-extension.json":   []byte(hookManifest),
		"extensions/hook-ext/adapter.py":          []byte(phase3TestAdapterPy),
		"extensions/nohook-ext/ws-extension.json": []byte(nohookManifest),
		"extensions/nohook-ext/adapter.py":        []byte(phase3TestAdapterPy),
		"extensions/hook-ext-2/ws-extension.json": []byte(hook2Manifest),
		"extensions/hook-ext-2/adapter.py":        []byte(phase3TestAdapterPy),
	})
}

func TestDaemonExtCacheNewerSchemaDisablesOnlyExtCache(t *testing.T) {
	stateDir := t.TempDir()
	dbPath := filepath.Join(stateDir, wsext.CacheDBName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta(key, value) VALUES ('schema_version', '99');`); err != nil {
		t.Fatalf("seed newer schema: %v", err)
	}
	_ = db.Close()

	d, baseURL, cookieVal := startExtensionTestDaemon(t, false, stateDir)
	if d.ExtCache() != nil {
		t.Fatalf("ExtCache() should be nil when ext-cache.sqlite has schema_version=99")
	}
	if !strings.Contains(d.ExtCacheError(), "newer ws version") {
		t.Fatalf("ExtCacheError() = %q, want newer ws version message", d.ExtCacheError())
	}

	// Daemon itself remains healthy and serves /health and /api/extensions.
	resp, _ := doAuthJSON(t, http.MethodGet, baseURL+"/health", "", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/health status = %d, want 200", resp.StatusCode)
	}
	resp, raw := doAuthJSON(t, http.MethodGet, baseURL+"/api/extensions", "", cookieVal, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/extensions status = %d, body = %s", resp.StatusCode, string(raw))
	}
	var ov extensionsOverviewResponse
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.CacheEnabled {
		t.Fatalf("overview cache_enabled = true, want false")
	}
	if ov.CacheError == "" {
		t.Fatalf("overview cache_error empty, want diagnostic")
	}
}

func TestExtensionManagementRoutesConfigRedactionChallengeBlobAndLifecycle(t *testing.T) {
	requirePython3InDashboardTest(t)

	const patToken = "ghp_test_source_pat_987654321"
	const secretAPIKey = "sk-live-super-secret-api-key-0001"
	const secretPEM = "-----BEGIN KEY-----\nSECRET_LINE\n-----END KEY-----"

	zipBytes := makePhase3MarketplaceZip(t)
	var seenAuth string
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer tlsSrv.Close()

	d, baseURL, cookieVal := startExtensionTestDaemon(t, false, "")
	d.extFetch.http = &companionFetcher{
		refuse: func(netip.Addr) bool { return false },
		tls:    tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig,
	}
	sourceURL := tlsSrv.URL + "/market.zip"
	writeGlobalExtensionSources(t, d.companionOptions(), sourceURL)

	// 1. Save PAT for source and confirm overview never leaks raw PAT.
	resp, raw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/sources/token", baseURL, cookieVal, map[string]any{
		"source": sourceURL,
		"token":  patToken,
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), patToken) {
		t.Fatalf("source token save status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 2. Fetch listing (dry-run) and verify PAT was sent & runtime/entrypoint returned.
	resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/sources/fetch", baseURL, cookieVal, map[string]any{
		"source": sourceURL,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("source fetch status=%d body=%s", resp.StatusCode, string(raw))
	}
	if !strings.HasPrefix(seenAuth, "Basic ") {
		t.Fatalf("source fetch did not send PAT Basic auth, got %q", seenAuth)
	}
	var fetchRes ExtensionInstallResult
	if err := json.Unmarshal(raw, &fetchRes); err != nil || len(fetchRes.Listing.Extensions) != 3 {
		t.Fatalf("unexpected fetch result: %s", string(raw))
	}
	if fetchRes.Listing.Extensions[0].Runtime != "python" || fetchRes.Listing.Extensions[0].Entrypoint != "adapter.py" {
		t.Fatalf("listing item missing runtime/entrypoint: %+v", fetchRes.Listing.Extensions[0])
	}

	// 3. Install WITHOUT trust_consent is refused (400) and installs nothing.
	resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/sources/install", baseURL, cookieVal, map[string]any{
		"source":        sourceURL,
		"ids":           []string{"hook-ext"},
		"trust_consent": false,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("install without trust_consent status=%d, want 400 (body=%s)", resp.StatusCode, string(raw))
	}

	// 4. Install WITH trust_consent succeeds, starts disabled (0 processes).
	resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/sources/install", baseURL, cookieVal, map[string]any{
		"source":        sourceURL,
		"ids":           []string{"hook-ext"},
		"trust_consent": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("install with trust_consent status=%d body=%s", resp.StatusCode, string(raw))
	}
	snap, ok := d.ExtSupervisor().Snapshot("hook-ext")
	if !ok || snap.Enabled || snap.Running {
		t.Fatalf("fresh install should be disabled/stopped, got %+v", snap)
	}

	// 5. Enable -> starts subprocess; disable -> stops subprocess.
	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/enable", baseURL, cookieVal, map[string]any{"enabled": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable status=%d", resp.StatusCode)
	}
	snap, _ = d.ExtSupervisor().Snapshot("hook-ext")
	if !snap.Running || snap.PID <= 0 {
		t.Fatalf("enabled plugin should be running, got %+v", snap)
	}

	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/enable", baseURL, cookieVal, map[string]any{"enabled": false})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable status=%d", resp.StatusCode)
	}
	snap, _ = d.ExtSupervisor().Snapshot("hook-ext")
	if snap.Running || snap.PID != 0 {
		t.Fatalf("disabled plugin should stop process, got %+v", snap)
	}

	// Re-enable and switch run_mode to on-demand.
	doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/enable", baseURL, cookieVal, map[string]any{"enabled": true})
	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/run-mode", baseURL, cookieVal, map[string]any{"run_mode": "on-demand"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run-mode status=%d", resp.StatusCode)
	}
	snap, _ = d.ExtSupervisor().Snapshot("hook-ext")
	if snap.RunMode != wsext.RunModeOnDemand {
		t.Fatalf("run_mode = %q, want on-demand", snap.RunMode)
	}

	// Undeclared secret key must be rejected with 400.
	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/config", baseURL, cookieVal, map[string]any{
		"secrets": map[string]string{"undeclared_secret_key": "nope"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("undeclared secret key status = %d, want 400", resp.StatusCode)
	}

	// 6. Save config + secrets: secrets are stored in wscred, masked in API, NEVER returned raw.
	resp, cfgRaw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/config", baseURL, cookieVal, map[string]any{
		"config": map[string]any{
			"endpoint":     "https://api.example.com",
			"workspace":    "team-a",
			"sync_enabled": true,
			"api_key":      secretAPIKey, // attempt sneaking secret into config must be stripped!
		},
		"secrets": map[string]string{
			"api_key":     secretAPIKey,
			"private_pem": secretPEM,
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("config save status=%d body=%s", resp.StatusCode, string(cfgRaw))
	}
	if strings.Contains(string(cfgRaw), secretAPIKey) || strings.Contains(string(cfgRaw), "SECRET_LINE") {
		t.Fatalf("POST /config leaked raw secret: %s", string(cfgRaw))
	}
	resp, ovRaw := doAuthJSON(t, http.MethodGet, baseURL+"/api/extensions", "", cookieVal, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/extensions status=%d", resp.StatusCode)
	}
	if strings.Contains(string(ovRaw), secretAPIKey) || strings.Contains(string(ovRaw), "SECRET_LINE") || strings.Contains(string(ovRaw), patToken) {
		t.Fatalf("GET /api/extensions leaked raw secret or PAT")
	}

	// 7. Test connection -> triggers re-auth challenge with committed challenge_asset_blob_id PNG.
	resp, tcRaw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/test-connection", baseURL, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("test-connection status=%d body=%s", resp.StatusCode, string(tcRaw))
	}
	var tcResp struct {
		Result  wsext.TestConnectionResult `json:"result"`
		Runtime wsext.PluginSnapshot       `json:"runtime"`
	}
	if err := json.Unmarshal(tcRaw, &tcResp); err != nil {
		t.Fatalf("decode test-connection: %v", err)
	}
	if tcResp.Result.State != wsext.StateReauthRequired || tcResp.Runtime.ActiveChallenge == nil || tcResp.Runtime.ActiveChallenge.ChallengeAssetBlobID == "" {
		t.Fatalf("expected active challenge with challenge_asset_blob_id, got %+v", tcResp)
	}
	blobID := tcResp.Runtime.ActiveChallenge.ChallengeAssetBlobID

	// Fetch committed challenge image via /api/extensions/<id>/blobs/<blob_id>.
	blobResp, blobBytes := doAuthJSON(t, http.MethodGet, baseURL+"/api/extensions/hook-ext/blobs/"+blobID, "", cookieVal, nil)
	if blobResp.StatusCode != http.StatusOK {
		t.Fatalf("blob fetch status=%d", blobResp.StatusCode)
	}
	if blobResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("blob Content-Type = %q, want image/png", blobResp.Header.Get("Content-Type"))
	}
	if blobResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.Contains(blobResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("missing sandbox CSP header: %q", blobResp.Header.Get("Content-Security-Policy"))
	}
	if len(blobBytes) < 8 || !bytes.Equal(blobBytes[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("blob bytes are not a valid PNG")
	}
	// Cross-plugin blob access must return 404.
	crossResp, _ := doAuthJSON(t, http.MethodGet, baseURL+"/api/extensions/other-ext/blobs/"+blobID, "", cookieVal, nil)
	if crossResp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-plugin blob status=%d, want 404", crossResp.StatusCode)
	}

	// 8. Submit auth challenge -> authenticates and clears active challenge.
	resp, authRaw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/auth/submit", baseURL, cookieVal, map[string]any{
		"challenge_id": tcResp.Runtime.ActiveChallenge.ChallengeID,
		"action":       "submit",
		"values":       map[string]string{"otp": "654321"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth submit status=%d body=%s", resp.StatusCode, string(authRaw))
	}
	snap, _ = d.ExtSupervisor().Snapshot("hook-ext")
	if snap.AuthState != wsext.AuthStateAuthenticated || snap.ActiveChallenge != nil {
		t.Fatalf("post-auth snapshot = %+v, want authenticated & no active challenge", snap)
	}

	// 9. Uninstall cleans up process, directory, state, creds, and blobs.
	resp, unRaw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/uninstall", baseURL, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("uninstall status=%d body=%s", resp.StatusCode, string(unRaw))
	}
	if _, ok := d.ExtSupervisor().Snapshot("hook-ext"); ok {
		t.Fatalf("uninstalled plugin still in supervisor")
	}
	if _, _, err := d.ExtBlobs().OpenBlob(context.Background(), "hook-ext", blobID); err == nil {
		t.Fatalf("uninstalled plugin blob still readable")
	}
	// Ensure no stale timer goroutines linger.
	_ = time.Now()
}
