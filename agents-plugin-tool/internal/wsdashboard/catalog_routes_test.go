package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscatalog"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func catalogTestDaemon(t *testing.T, lan bool) *Daemon {
	t.Helper()
	dir := t.TempDir()
	cfgHome := t.TempDir()
	d := startIndexedDaemon(t, dir, newPageFake(), time.Hour, func(o *DaemonOptions) {
		o.LAN = lan
		o.bindHost = "127.0.0.1"
		o.noGitBadge = true
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: cfgHome}}
	})
	waitFor(t, "daemon index loaded", func() bool {
		return d.index.Loaded()
	})
	return d
}

func catalogHTTPDo(t *testing.T, d *Daemon, method, path, origin, fetchSite, body string, lan bool) (int, http.Header, []byte) {
	t.Helper()
	r := authRequest(method, path, body)
	localHost := "127.0.0.1:" + strconv.Itoa(d.Endpoint().Port)
	if lan {
		lanHost := "192.168.7.20:" + strconv.Itoa(d.Endpoint().Port)
		r.Host = lanHost
		r.RemoteAddr = "192.168.7.30:50000"
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: readLANToken(t, d.dir)})
	} else {
		r.Host = localHost
		r.AddCookie(authCookie(t, d))
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if fetchSite != "" {
		r.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := authServe(d, r)
	return rec.Code, rec.Header(), rec.Body.Bytes()
}

func catalogFindEntry(inv wscatalog.Inventory, kind wscatalog.Kind, id string) (wscatalog.Entry, bool) {
	for _, e := range inv.Entries {
		if e.Kind == kind && e.ID == id {
			return e, true
		}
	}
	return wscatalog.Entry{}, false
}

func TestCatalogRoutesAuthorizationAndCurlBlock(t *testing.T) {
	d := catalogTestDaemon(t, true)
	ownOrigin := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)

	// Lazy initialization: starting daemon and handling unauthorized hits must not initialize resolver.
	for _, path := range []string{
		"/api/catalog",
		"/api/catalog/consent",
		"/api/catalog/revoke",
		"/api/catalog/refresh",
	} {
		method := http.MethodPost
		if path == "/api/catalog" {
			method = http.MethodGet
		}
		if code, _, _ := catalogHTTPDo(t, d, method, path, "http://192.168.7.20:"+strconv.Itoa(d.Endpoint().Port), "", `{}`, true); code != http.StatusNotFound {
			t.Fatalf("LAN %s %s = %d, want 404", method, path, code)
		}
		if code, _, _ := catalogHTTPDo(t, d, method, path, "https://foreign.example", "", `{}`, false); code != http.StatusForbidden {
			t.Fatalf("foreign origin %s %s = %d, want 403", method, path, code)
		}
		if code, _, _ := catalogHTTPDo(t, d, method, path, ownOrigin, "cross-site", `{}`, false); code != http.StatusForbidden {
			t.Fatalf("cross-site %s %s = %d, want 403", method, path, code)
		}
	}

	// Missing Origin on POST routes must be rejected even for local viewer.
	for _, path := range []string{"/api/catalog/consent", "/api/catalog/revoke", "/api/catalog/refresh"} {
		if code, _, _ := catalogHTTPDo(t, d, http.MethodPost, path, "", "", `{}`, false); code != http.StatusForbidden {
			t.Fatalf("missing origin POST %s = %d, want 403", path, code)
		}
	}

	// Wrong HTTP methods from trusted local viewer must be 405 with Allow header.
	wrongMethods := []struct {
		method    string
		path      string
		wantAllow string
	}{
		{http.MethodPost, "/api/catalog", "GET, HEAD"},
		{http.MethodGet, "/api/catalog/consent", "POST"},
		{http.MethodGet, "/api/catalog/revoke", "POST"},
		{http.MethodGet, "/api/catalog/refresh", "POST"},
	}
	for _, tc := range wrongMethods {
		code, hdr, _ := catalogHTTPDo(t, d, tc.method, tc.path, ownOrigin, "", "", false)
		if code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 405", tc.method, tc.path, code)
		}
		if got := hdr.Get("Allow"); got != tc.wantAllow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.wantAllow)
		}
	}

	// daemon.curl must forbid entire /api/catalog prefix for every method.
	for _, p := range []string{"/api/catalog", "/api/catalog/", "/api/catalog/consent", "/api/catalog/revoke", "/api/catalog/refresh"} {
		for _, m := range []string{"GET", "POST"} {
			body := ""
			if m == "POST" {
				body = "{}"
			}
			_, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: m, Path: p, Body: body})
			if dce, ok := IsDaemonControlError(err); !ok || dce.Code != "forbidden_path" {
				t.Fatalf("DaemonCurl(%s %s) = %v, want forbidden_path", m, p, err)
			}
		}
	}

	if d.catalog.Load() != nil {
		t.Fatal("catalog resolver must stay nil until an authorized call")
	}

	code, hdr, _ := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", "", "", "", false)
	if code != http.StatusOK {
		t.Fatalf("trusted GET /api/catalog = %d", code)
	}
	if cc := hdr.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", cc)
	}
}

func TestCatalogSessionResolutionConsentRevokeAndRefusalParity(t *testing.T) {
	d := catalogTestDaemon(t, false)
	ownOrigin := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)

	repoRoot := t.TempDir()
	mcpDir := filepath.Join(repoRoot, ".werkschaft", "mcp")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(mcpDir, "demo-mcp.json")
	writeValidMCP := func() {
		raw := `{"transport":"stdio","command":"echo","args":["ok"],"env":{"API_KEY":"SUPER_SECRET_VALUE"}}`
		if err := os.WriteFile(mcpPath, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeValidMCP()

	if err := WriteRegistration(d.dir, Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       "catsess1",
		Project:       repoRoot,
		HeartbeatAt:   time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	d.index.Refresh()
	waitFor(t, "catsess1 indexed", func() bool {
		s, ok := d.index.Session("catsess1")
		return ok && s.Live
	})

	// Reject unknown session IDs and arbitrary caller paths masquerading as session_id.
	if code, _, _ := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=missing1", ownOrigin, "", "", false); code != http.StatusNotFound {
		t.Fatalf("unknown session_id GET = %d, want 404", code)
	}
	if code, _, _ := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id="+repoRoot, ownOrigin, "", "", false); code != http.StatusBadRequest {
		t.Fatalf("path session_id GET = %d, want 400", code)
	}

	// Global status without session_id must not expose repo-scoped MCP.
	code, _, body := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("global GET /api/catalog = %d: %s", code, body)
	}
	var globalInv catalogStatusResponse
	if err := json.Unmarshal(body, &globalInv); err != nil {
		t.Fatal(err)
	}
	if _, found := catalogFindEntry(globalInv.Inventory, wscatalog.MCP, "demo-mcp"); found {
		t.Fatal("global inventory without session_id exposed repo-scoped mcp")
	}

	// Session status exposes hash/consented/refusal without raw or env secrets, and creates neutral dir.
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=catsess1", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("session GET /api/catalog = %d: %s", code, body)
	}
	if strings.Contains(string(body), "SUPER_SECRET_VALUE") {
		t.Fatal("GET /api/catalog leaked env secret")
	}
	var sessInv catalogStatusResponse
	if err := json.Unmarshal(body, &sessInv); err != nil {
		t.Fatal(err)
	}
	entry, found := catalogFindEntry(sessInv.Inventory, wscatalog.MCP, "demo-mcp")
	if !found {
		t.Fatalf("expected demo-mcp in session inventory: %+v", sessInv.Entries)
	}
	if entry.Hash == "" || entry.Consented || entry.Refusal != "" {
		t.Fatalf("unexpected initial mcp entry: %+v", entry)
	}
	neutralDir := filepath.Join(d.dir, "catalog-cwd")
	if info, err := os.Stat(neutralDir); err != nil || !info.IsDir() {
		t.Fatalf("expected daemon neutral dir %s to exist: %v", neutralDir, err)
	}

	// Grant requires explicit trust_consent: true and matching expected_hash.
	for _, payload := range []string{
		fmt.Sprintf(`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":%q,"trust_consent":false}`, entry.Hash),
		`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":"","trust_consent":true}`,
		`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":"wronghash","trust_consent":true}`,
	} {
		code, _, _ := catalogHTTPDo(t, d, http.MethodPost, "/api/catalog/consent", ownOrigin, "", payload, false)
		if code < 400 || code >= 500 {
			t.Fatalf("invalid consent payload %s returned %d, want 4xx", payload, code)
		}
	}

	// Valid consent succeeds and persists receipt.
	consentPayload := fmt.Sprintf(`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":%q,"trust_consent":true}`, entry.Hash)
	code, _, body = catalogHTTPDo(t, d, http.MethodPost, "/api/catalog/consent", ownOrigin, "", consentPayload, false)
	if code != http.StatusOK {
		t.Fatalf("POST /api/catalog/consent = %d: %s", code, body)
	}
	if err := json.Unmarshal(body, &sessInv); err != nil {
		t.Fatal(err)
	}
	entry, found = catalogFindEntry(sessInv.Inventory, wscatalog.MCP, "demo-mcp")
	if !found || !entry.Consented {
		t.Fatalf("expected demo-mcp consented after grant: %+v", entry)
	}

	// Refusal parity: an unknown cwd key is refused by Status and Consent.
	badRaw := `{"command":"echo","cwd":"/outside/root"}`
	if err := os.WriteFile(mcpPath, []byte(badRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=catsess1", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("status on refused mcp = %d: %s", code, body)
	}
	if err := json.Unmarshal(body, &sessInv); err != nil {
		t.Fatal(err)
	}
	refusedEntry, found := catalogFindEntry(sessInv.Inventory, wscatalog.MCP, "demo-mcp")
	if !found || refusedEntry.Refusal == "" || refusedEntry.Consented {
		t.Fatalf("expected refusal and unconsented entry, got %+v", refusedEntry)
	}
	badGrantPayload := fmt.Sprintf(`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":%q,"trust_consent":true}`, refusedEntry.Hash)
	code, _, _ = catalogHTTPDo(t, d, http.MethodPost, "/api/catalog/consent", ownOrigin, "", badGrantPayload, false)
	if code != http.StatusConflict {
		t.Fatalf("consent on refused declaration = %d, want 409", code)
	}

	// Restore valid declaration and verify explicit revoke (all: true) revokes trust.
	writeValidMCP()
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=catsess1", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("status after restore = %d", code)
	}
	if err := json.Unmarshal(body, &sessInv); err != nil {
		t.Fatal(err)
	}
	restoredEntry, _ := catalogFindEntry(sessInv.Inventory, wscatalog.MCP, "demo-mcp")
	if !restoredEntry.Consented {
		t.Fatalf("expected restored original hash to retain prior receipt consent, got %+v", restoredEntry)
	}

	revokePayload := fmt.Sprintf(`{"session_id":"catsess1","kind":"mcp","id":"demo-mcp","expected_hash":%q,"trust_consent":true,"all":true}`, restoredEntry.Hash)
	code, _, body = catalogHTTPDo(t, d, http.MethodPost, "/api/catalog/revoke", ownOrigin, "", revokePayload, false)
	if code != http.StatusOK {
		t.Fatalf("POST /api/catalog/revoke = %d: %s", code, body)
	}
	if err := json.Unmarshal(body, &sessInv); err != nil {
		t.Fatal(err)
	}
	revokedEntry, _ := catalogFindEntry(sessInv.Inventory, wscatalog.MCP, "demo-mcp")
	if revokedEntry.Consented {
		t.Fatalf("expected demo-mcp unconsented after revoke, got %+v", revokedEntry)
	}
}

func TestCatalogLegacyExtensionsConsentAndNonMutation(t *testing.T) {
	d := catalogTestDaemon(t, false)
	ownOrigin := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)
	opts := d.companionOptions()
	paths, err := extensionPaths(opts)
	if err != nil {
		t.Fatal(err)
	}

	// 1) Installed legacy extension with .ws-install.json receipt.
	instDir := filepath.Join(paths.extensions, "inst-ext")
	if err := os.MkdirAll(filepath.Join(instDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instDir, "src", "main.py"), []byte("print('ok')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	instManifest := `{
  "id": "inst-ext",
  "name": "Installed Ext",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "src/main.py"
}`
	if err := os.WriteFile(filepath.Join(instDir, "ws-extension.json"), []byte(instManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	instReceipt := `{
  "kind": "extension",
  "source": "https://example.invalid/ext.zip",
  "sourceKind": "zip",
  "version": "1.0.0",
  "installedAt": "2026-12-06T00:00:00Z",
  "trust_consent": {
    "granted_at": "2026-12-06T00:00:00Z",
    "manifest_sha256": "` + strings.Repeat("a", 64) + `",
    "runtime": "python",
    "entrypoint": "src/main.py"
  }
}`
	receiptPath := filepath.Join(instDir, companionSidecarName)
	if err := os.WriteFile(receiptPath, []byte(instReceipt), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2) Locally registered extension whose folder name differs from manifest ID.
	localParent := t.TempDir()
	localDir := filepath.Join(localParent, "folder-name-differs")
	if err := os.MkdirAll(filepath.Join(localDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "src", "adapter.py"), []byte("print('local')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLocalManifest := func(desc, entrypoint string) {
		raw := fmt.Sprintf(`{
  "id": "local-dev-ext",
  "name": "Local Dev Ext",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": %q,
  "description": %q
}`, entrypoint, desc)
		if err := os.WriteFile(filepath.Join(localDir, "ws-extension.json"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeLocalManifest("initial description", "src/adapter.py")

	inspectOut, err := d.extensions.InspectLocal(opts, localDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.extensions.RegisterLocal(opts, localDir, true, inspectOut.ManifestSHA256); err != nil {
		t.Fatal(err)
	}

	localRegPath := filepath.Join(paths.home, localRegistryFileName)
	beforeReceipt, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeLocalReg, err := os.ReadFile(localRegPath)
	if err != nil {
		t.Fatal(err)
	}

	// Both legacy extensions should be discovered as consented without mutating existing stores.
	code, _, body := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("GET /api/catalog = %d: %s", code, body)
	}
	var inv catalogStatusResponse
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"inst-ext", "local-dev-ext"} {
		e, ok := catalogFindEntry(inv.Inventory, wscatalog.Extensions, id)
		if !ok || !e.Consented {
			t.Fatalf("expected legacy extension %q consented=true, found=%v entry=%+v errors=%v entries=%+v", id, ok, e, inv.Errors, inv.Entries)
		}
	}

	afterReceipt, _ := os.ReadFile(receiptPath)
	afterLocalReg, _ := os.ReadFile(localRegPath)
	if !bytes.Equal(beforeReceipt, afterReceipt) || !bytes.Equal(beforeLocalReg, afterLocalReg) {
		t.Fatal("catalog status mutated legacy extension stores")
	}

	// Changing only description (same runtime/entrypoint/command) preserves legacy consent.
	writeLocalManifest("updated benign description", "src/adapter.py")
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK || json.Unmarshal(body, &inv) != nil {
		t.Fatalf("GET /api/catalog after description edit failed: %d", code)
	}
	if e, ok := catalogFindEntry(inv.Inventory, wscatalog.Extensions, "local-dev-ext"); !ok || !e.Consented {
		t.Fatalf("changing non-exec description should keep legacy consent, got ok=%v entry=%+v", ok, e)
	}

	// Changing entrypoint breaks legacy consent immediately.
	writeLocalManifest("updated benign description", "src/evil.py")
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK || json.Unmarshal(body, &inv) != nil {
		t.Fatalf("GET /api/catalog after entrypoint edit failed: %d", code)
	}
	if e, ok := catalogFindEntry(inv.Inventory, wscatalog.Extensions, "local-dev-ext"); !ok || e.Consented {
		t.Fatalf("changing entrypoint should drop legacy consent, got ok=%v entry=%+v", ok, e)
	}

	// Unregistering via HTTP route must refresh initialized catalog without deadlocking.
	unregBody := `{"id":"local-dev-ext"}`
	code, _, body = catalogHTTPDo(t, d, http.MethodPost, "/api/extensions/local/unregister", ownOrigin, "", unregBody, false)
	if code != http.StatusOK {
		t.Fatalf("POST /api/extensions/local/unregister = %d: %s", code, body)
	}
	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK || json.Unmarshal(body, &inv) != nil {
		t.Fatalf("GET /api/catalog after unregister = %d", code)
	}
	if _, ok := catalogFindEntry(inv.Inventory, wscatalog.Extensions, "local-dev-ext"); ok {
		t.Fatal("unregistered local extension still present in catalog after unregister refresh")
	}

	// The inventory above is warm. Refresh must discover a new directory.
	newDir := filepath.Join(paths.extensions, "refresh-ext")
	if err := os.MkdirAll(filepath.Join(newDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "src", "main.py"), []byte("print('refreshed')"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "ws-extension.json"), []byte(strings.ReplaceAll(instManifest, "inst-ext", "refresh-ext")), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, _ = catalogHTTPDo(t, d, http.MethodPost, "/api/catalog/refresh", ownOrigin, "", `{}`, false)
	if code != http.StatusOK {
		t.Fatalf("POST /api/catalog/refresh = %d", code)
	}

	code, _, body = catalogHTTPDo(t, d, http.MethodGet, "/api/catalog", ownOrigin, "", "", false)
	if code != http.StatusOK || json.Unmarshal(body, &inv) != nil {
		t.Fatalf("GET refreshed catalog = %d: %s", code, body)
	}
	_, ok := catalogFindEntry(inv.Inventory, wscatalog.Extensions, "refresh-ext")
	if !ok {
		t.Fatalf("refresh did not publish the disk edit: %s", body)
	}
}

func TestCatalogLazyInitAndLifecycleDrop(t *testing.T) {
	d := catalogTestDaemon(t, false)
	ownOrigin := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)
	repoRoot := t.TempDir()

	if err := WriteRegistration(d.dir, Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       "livesess",
		Project:       repoRoot,
		HeartbeatAt:   time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	d.index.Refresh()
	waitFor(t, "livesess indexed live", func() bool {
		s, ok := d.index.Session("livesess")
		return ok && s.Live
	})

	if d.catalog.Load() != nil {
		t.Fatal("catalog resolver must remain uninitialized until first /api/catalog request")
	}

	code, _, body := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=livesess", ownOrigin, "", "", false)
	if code != http.StatusOK {
		t.Fatalf("GET /api/catalog?session_id=livesess = %d: %s", code, body)
	}
	res := d.catalog.Load()
	if res == nil || res.RootCount() != 1 {
		t.Fatalf("expected RootCount == 1 for live session, got res=%v count=%v", res, res.RootCount())
	}

	// Ending the last live session drops its per-root snapshot via sessionChanged -> syncCatalogLiveRoots.
	endedAt := time.Now().UTC().Format(time.RFC3339)
	if err := WriteRegistration(d.dir, Registration{
		SchemaVersion: registrationSchemaVersion,
		ReplyID:       "livesess",
		Project:       repoRoot,
		HeartbeatAt:   endedAt,
		EndedAt:       endedAt,
	}); err != nil {
		t.Fatal(err)
	}
	d.index.Reread("livesess")
	waitFor(t, "catalog root dropped after session end", func() bool {
		return res.RootCount() == 0
	})

	// Historical/ended session_id must be refused (404) and never recreate per-root cache.
	if code, _, _ := catalogHTTPDo(t, d, http.MethodGet, "/api/catalog?session_id=livesess", ownOrigin, "", "", false); code != http.StatusNotFound {
		t.Fatalf("ended session_id GET /api/catalog = %d, want 404", code)
	}
	if got := res.RootCount(); got != 0 {
		t.Fatalf("expected RootCount == 0 after ended session request, got %d", got)
	}
}
