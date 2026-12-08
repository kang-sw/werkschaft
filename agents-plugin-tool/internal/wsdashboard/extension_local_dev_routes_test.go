package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func localDevHTTP(t *testing.T, base, cookie, route string, body any, status int) []byte {
	t.Helper()
	resp, raw := doAuthJSON(t, http.MethodPost, base+extensionsRoutePrefix+route, base, cookie, body)
	if resp.StatusCode != status {
		t.Fatalf("POST %s status=%d want=%d: %s", route, resp.StatusCode, status, raw)
	}
	return raw
}

func localDevInspectHTTP(t *testing.T, base, cookie, dir string) LocalExtensionInspectResult {
	t.Helper()
	raw := localDevHTTP(t, base, cookie, "/local/inspect", map[string]any{"path": dir}, http.StatusOK)
	var out LocalExtensionInspectResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func localDevRegisterHTTP(t *testing.T, base, cookie, dir string) extensionItemView {
	t.Helper()
	out := localDevInspectHTTP(t, base, cookie, dir)
	raw := localDevHTTP(t, base, cookie, "/local/register", map[string]any{"path": out.Path, "trust_consent": true, "expected_manifest_sha256": out.ManifestSHA256}, http.StatusOK)
	var result struct {
		Extension extensionItemView `json:"extension"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Extension.LocalDev || !result.Extension.TrustValid || result.Extension.LocalDir != out.Path {
		t.Fatalf("registration view: %+v", result)
	}
	return result.Extension
}

func localDevSourceSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files[rel] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func localDevAssertRunning(t *testing.T, d *Daemon, id string) wsext.PluginSnapshot {
	t.Helper()
	var snap wsext.PluginSnapshot
	wstestutil.Wait(t, "local adapter initialized with live PID", func() (bool, string) {
		snap, _ = d.extSupervisor.Snapshot(id)
		return snap.Running && snap.PID > 0 && wsstate.ProcessAlive(snap.PID), fmt.Sprintf("%+v", snap)
	})
	return snap
}

func localDevAssertEditError(t *testing.T, d *Daemon, id string) {
	t.Helper()
	snap, ok := d.extSupervisor.Snapshot(id)
	if !ok || snap.Running || snap.Status != "error" || snap.CrashCount != 0 || snap.ManualRestartRequired || snap.RetryAfterMs != 0 {
		t.Fatalf("edit failure entered crash policy: %+v", snap)
	}
}

func localDevAssertRemoved(t *testing.T, d *Daemon, id string, pids ...int) {
	t.Helper()
	for _, pid := range pids {
		wstestutil.Wait(t, "removed adapter process exited", func() (bool, string) {
			return !wsstate.ProcessAlive(pid), fmt.Sprintf("PID %d remains alive", pid)
		})
	}
	t.Helper()
	if _, exists := d.extSupervisor.Snapshot(id); exists {
		t.Fatal("removed adapter remains supervised")
	}
	if _, exists, err := d.extState.Get(id); err != nil || exists {
		t.Fatalf("state remains: %v %v", exists, err)
	}
	secrets, err := d.extensionCredStore().ExtensionPluginConfigSecrets(id)
	if err != nil || len(secrets) != 0 {
		t.Fatalf("credentials remain: %v", err)
	}
	fresh := (&ExtensionStore{}).scanAll(d.companionOptions())
	for _, ext := range append(fresh.Installed, fresh.ShadowedLocal...) {
		if ext.ID == id {
			t.Fatalf("registration remains: %+v", ext)
		}
	}
	// Reopen state independently to catch a memory-only deletion.
	state, err := wsext.OpenStateStore(d.companionOptions())
	if err != nil {
		t.Fatal(err)
	}
	if _, exists, err := state.Get(id); err != nil || exists {
		t.Fatalf("persisted state remains: %v %v", exists, err)
	}
}

func TestExtensionLocalDevHTTPPythonLifecycle(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, base, cookie := startExtensionTestDaemon(t, false, "")
	const id = "local-live"
	dir, raw := localRegistryFixture(t, id)
	localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte(phase3TestAdapterPy))
	localRegistryWrite(t, filepath.Join(dir, "src", "next.py"), []byte(phase3TestAdapterPy))
	localRegistryWrite(t, filepath.Join(dir, ".git", "keep"), []byte("repository"))
	localRegistryWrite(t, filepath.Join(dir, "ui", "index.html"), []byte("<p>panel</p>"))
	raw = bytes.Replace(raw, []byte(`"entrypoint":"src/adapter.py"`), []byte(`"entrypoint":"src/adapter.py","config_schema":{"fields":[{"key":"workspace","type":"string"},{"key":"api_key","type":"secret"}]},"ui_panels":[{"id":"main","title":"Main","entry":"ui/index.html"}]`), 1)
	manifestPath := filepath.Join(dir, extensionManifestName)
	localRegistryWrite(t, manifestPath, raw)
	out := localDevInspectHTTP(t, base, cookie, dir)
	for _, req := range []map[string]any{
		{"path": dir, "trust_consent": false, "expected_manifest_sha256": out.ManifestSHA256},
		{"path": dir, "trust_consent": true},
		{"path": dir, "trust_consent": true, "expected_manifest_sha256": "malformed"},
	} {
		localDevHTTP(t, base, cookie, "/local/register", req, http.StatusBadRequest)
	}
	localDevHTTP(t, base, cookie, "/local/register", map[string]any{"path": dir, "trust_consent": true, "expected_manifest_sha256": strings.Repeat("0", 64)}, http.StatusConflict)
	item := localDevRegisterHTTP(t, base, cookie, dir)
	instance := item.State.InstanceID
	if instance == "" || item.State.Enabled {
		t.Fatalf("fresh registration state: %+v", item.State)
	}
	localDevHTTP(t, base, cookie, "/"+id+"/config", map[string]any{"config": map[string]any{"workspace": "saved"}, "secrets": map[string]string{"api_key": "local-secret-123"}}, http.StatusOK)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	// Execution edits require consent before either restart or enable can launch.
	raw = bytes.ReplaceAll(raw, []byte("src/adapter.py"), []byte("src/next.py"))
	localRegistryWrite(t, manifestPath, raw)
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusForbidden)
	localDevAssertEditError(t, d, id)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": false}, http.StatusOK)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusForbidden)
	persisted, err := wsext.OpenStateStore(d.companionOptions())
	if err != nil {
		t.Fatal(err)
	}
	if st, _, err := persisted.Get(id); err != nil || st.Enabled {
		t.Fatalf("refused enable persisted true: %+v %v", st, err)
	}
	localDevRegisterHTTP(t, base, cookie, dir)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	snap := localDevAssertRunning(t, d, id)
	st, _, err := d.extState.Get(id)
	secrets, secErr := d.extensionCredStore().ExtensionPluginConfigSecrets(id)
	if err != nil || secErr != nil || snap.InstanceID != instance || st.Config["workspace"] != "saved" || secrets["api_key"].Reveal() != "local-secret-123" {
		t.Fatalf("re-consent lost instance/config/secret: %+v %v %v", st, err, secErr)
	}
	panelRaw := localDevHTTP(t, base, cookie, "/"+id+"/panels/main/session", map[string]any{}, http.StatusOK)
	var grant struct {
		Cap string `json:"cap"`
	}
	if err := json.Unmarshal(panelRaw, &grant); err != nil {
		t.Fatal(err)
	}
	// Non-execution fields refresh without re-consent, and restart revokes capabilities.
	raw = bytes.Replace(raw, []byte(`"version":"1.0.0"`), []byte(`"version":"1.0.1","description":"Edited live"`), 1)
	raw = bytes.Replace(raw, []byte(`"key":"api_key","type":"secret"`), []byte(`"key":"api_key","type":"secret"},{"key":"new_secret","type":"secret"`), 1)
	raw = bytes.Replace(raw, []byte(`"title":"Main"`), []byte(`"title":"Edited panel"`), 1)
	localRegistryWrite(t, manifestPath, raw)
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	if _, valid := d.extPanels.lookup(grant.Cap); valid {
		t.Fatal("restart retained panel token")
	}
	spec, _ := d.extSupervisor.PluginSpec(id)
	if !spec.TrustConsentValid || !slices.Contains(spec.SecretConfigKeys, "new_secret") {
		t.Fatalf("spec did not refresh: %+v", spec)
	}
	ext, found := d.findInstalledExtension(id)
	if !found || ext.Manifest.Description != "Edited live" || ext.Manifest.UIPanels[0].Title != "Edited panel" {
		t.Fatalf("manifest did not refresh: %+v", ext)
	}
	localRegistryWrite(t, manifestPath, []byte("{broken"))
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusBadRequest)
	localDevAssertEditError(t, d, id)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": false}, http.StatusOK)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusBadRequest)
	if st, _, _ := d.extState.Get(id); st.Enabled {
		t.Fatal("invalid-source enable persisted true")
	}
	localRegistryWrite(t, manifestPath, raw)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	// Repairing an enabled adapter recovers directly on the next restart.
	localRegistryWrite(t, manifestPath, []byte("{}"))
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusBadRequest)
	localRegistryWrite(t, manifestPath, raw)
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	before := localDevSourceSnapshot(t, dir)
	stoppedSnap, _ := d.extSupervisor.Snapshot(id)
	localDevHTTP(t, base, cookie, "/local/unregister", map[string]any{"id": id}, http.StatusOK)
	localDevAssertRemoved(t, d, id, stoppedSnap.PID)
	if after := localDevSourceSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("unregister modified source files")
	}
	// Existing uninstall delegates to metadata removal with the same safety invariant.
	localDevRegisterHTTP(t, base, cookie, dir)
	localDevHTTP(t, base, cookie, "/"+id+"/config", map[string]any{"config": map[string]any{"workspace": "again"}, "secrets": map[string]string{"api_key": "again-secret"}}, http.StatusOK)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	stoppedSnap, _ = d.extSupervisor.Snapshot(id)
	localDevHTTP(t, base, cookie, "/"+id+"/uninstall", map[string]any{}, http.StatusOK)
	localDevAssertRemoved(t, d, id, stoppedSnap.PID)
	if after := localDevSourceSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("uninstall modified source files")
	}
	localDevRegisterHTTP(t, base, cookie, dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	resp, overview := doAuthJSON(t, http.MethodGet, base+extensionsRoutePrefix, "", cookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("overview: %s", overview)
	}
	var ov extensionsOverviewResponse
	if err := json.Unmarshal(overview, &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Extensions) != 1 || ov.Extensions[0].LocalError == "" || ov.Extensions[0].TrustValid {
		t.Fatalf("broken registration hidden: %+v", ov)
	}
	localDevHTTP(t, base, cookie, "/local/unregister", map[string]any{"id": id}, http.StatusOK)
	localDevAssertRemoved(t, d, id)
}

func TestExtensionLocalDevShadowUnregisterPreservesMarketplace(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, base, cookie := startExtensionTestDaemon(t, false, "")
	const id = "shared-id"
	dir, _ := localRegistryFixture(t, id)
	localRegistryWrite(t, filepath.Join(dir, "ui", "index.html"), []byte("local"))
	reg := registerLocalDevFixture(t, &d.extensions, d.companionOptions(), dir)
	// Simulate an older daemon installing the same ID without reading the local registry.
	oldOpts, oldHome := extensionTestOpts(t)
	old := &ExtensionStore{}
	res, err := old.Install(oldOpts, localDevMarketplacePlan(t, id), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("older install: %+v %v", res, err)
	}
	paths, err := extensionPaths(d.companionOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.extensions, 0700); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(paths.extensions, id)
	if err := os.Rename(filepath.Join(oldHome, extensionDirName, id), managed); err != nil {
		t.Fatal(err)
	}
	localRegistryWrite(t, filepath.Join(managed, "ui", "index.html"), []byte("marketplace"))
	resp, raw := doAuthJSON(t, http.MethodGet, base+extensionsRoutePrefix, "", cookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("overview: %s", raw)
	}
	var ov extensionsOverviewResponse
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Extensions) != 2 {
		t.Fatalf("collision cards: %+v", ov)
	}
	var shadow extensionItemView
	for _, item := range ov.Extensions {
		if item.LocalDev {
			shadow = item
		}
	}
	if shadow.ID != id || shadow.Receipt != nil || shadow.TrustValid || shadow.LocalDir != reg.Dir || !strings.Contains(shadow.LocalError, "shadowed") {
		t.Fatalf("shadow card: %+v", shadow)
	}
	if shadow.State.Enabled || shadow.State.InstanceID != "" || len(shadow.State.Config) != 0 || shadow.State.EffectiveRunMode != wsext.RunModeBackground || shadow.Runtime.Running || shadow.Runtime.InstanceID != "" || shadow.Runtime.PID != 0 || shadow.Auth.PluginID != id || len(shadow.Auth.ConfigSecrets) != 0 {
		t.Fatalf("shadow card inherited authority state: %+v", shadow)
	}
	spec, exists := d.extSupervisor.PluginSpec(id)
	if !exists || spec.Dir != managed {
		t.Fatalf("supervisor registered local shadow: %+v", spec)
	}
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	beforeSnap := localDevAssertRunning(t, d, id)
	if _, err := d.extSupervisor.SetConfig(id, map[string]any{"workspace": "authoritative"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.extensionCredStore().SetExtensionPluginConfigSecret(id, "api_key", wscred.NewSecret("authoritative-secret")); err != nil {
		t.Fatal(err)
	}
	grant, err := d.extPanels.issue(id, "main", "ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	// Overview must remain isolated even after the authoritative extension has private state.
	ov = d.buildExtensionsOverview()
	for _, item := range ov.Extensions {
		if item.LocalDev && (item.State.InstanceID != "" || len(item.State.Config) != 0 || item.Auth.HasRuntimeSession || len(item.Auth.ConfigSecrets) != 0 || item.Runtime.PID != 0) {
			t.Fatalf("shadow leaked authority: %+v", item)
		}
	}
	got, err := d.extensions.ReadPanelFile(d.companionOptions(), id, "ui/index.html", 100)
	if err != nil || string(got) != "marketplace" {
		t.Fatalf("panel precedence %q: %v", got, err)
	}
	stateBefore, err := os.ReadFile(d.extState.Path())
	if err != nil {
		t.Fatal(err)
	}
	credsBefore, err := os.ReadFile(d.extensionCredStore().Path())
	if err != nil {
		t.Fatal(err)
	}
	filesBefore := localDevSourceSnapshot(t, managed)
	localDevHTTP(t, base, cookie, "/local/unregister", map[string]any{"id": id}, http.StatusOK)
	afterSnap := localDevAssertRunning(t, d, id)
	if beforeSnap.PID != afterSnap.PID || beforeSnap.InstanceID != afterSnap.InstanceID {
		t.Fatalf("shadow unregister restarted marketplace: before=%+v after=%+v", beforeSnap, afterSnap)
	}
	if _, valid := d.extPanels.lookup(grant.cap); !valid {
		t.Fatal("shadow unregister revoked marketplace panel")
	}
	stateAfter, err := os.ReadFile(d.extState.Path())
	if err != nil || !bytes.Equal(stateBefore, stateAfter) {
		t.Fatalf("shadow unregister changed state: %v", err)
	}
	credsAfter, err := os.ReadFile(d.extensionCredStore().Path())
	if err != nil || !bytes.Equal(credsBefore, credsAfter) {
		t.Fatalf("shadow unregister changed credential bytes: %v", err)
	}
	secrets, err := d.extensionCredStore().ExtensionPluginConfigSecrets(id)
	if err != nil || secrets["api_key"].Reveal() != "authoritative-secret" {
		t.Fatal("shadow unregister changed credentials")
	}
	if !reflect.DeepEqual(filesBefore, localDevSourceSnapshot(t, managed)) {
		t.Fatal("shadow unregister changed marketplace files")
	}
	fresh := (&ExtensionStore{}).scanAll(d.companionOptions())
	if len(fresh.Installed) != 1 || fresh.Installed[0].LocalDev || len(fresh.ShadowedLocal) != 0 {
		t.Fatalf("unregister removed wrong entry: %+v", fresh)
	}
	localDevHTTP(t, base, cookie, "/local/register", map[string]any{"path": dir, "trust_consent": true, "expected_manifest_sha256": strings.Repeat("0", 64)}, http.StatusConflict)
}

func TestExtensionLocalDevHTTPGuardsAndUnregisterWithoutSupervisor(t *testing.T) {
	opts, _ := extensionTestOpts(t)
	cred := wscred.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	d := &Daemon{config: &ConfigBackend{Options: opts}, credentials: cred, extensions: ExtensionStore{CredStore: cred}}
	mux := http.NewServeMux()
	d.registerExtensionRoutes(mux)
	for _, route := range []string{"inspect", "register", "unregister"} {
		for _, tc := range []struct {
			method, origin, remote, body string
			status                       int
		}{
			{http.MethodGet, "http://127.0.0.1:8080", "127.0.0.1:1234", `{}`, http.StatusMethodNotAllowed},
			{http.MethodPost, "https://evil.example", "127.0.0.1:1234", `{}`, http.StatusForbidden},
			{http.MethodPost, "http://127.0.0.1:8080", "192.0.2.10:1234", `{}`, http.StatusNotFound},
			{http.MethodPost, "http://127.0.0.1:8080", "127.0.0.1:1234", `{broken`, http.StatusBadRequest},
			{http.MethodPost, "http://127.0.0.1:8080", "127.0.0.1:1234", strings.Repeat("x", extensionAPIReadLimit+1), http.StatusBadRequest},
		} {
			req := httptest.NewRequest(tc.method, "http://127.0.0.1:8080/api/extensions/local/"+route, strings.NewReader(tc.body))
			req.RemoteAddr = tc.remote
			req.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("%s %s: %d want=%d %s", tc.method, route, rec.Code, tc.status, rec.Body.String())
			}
		}
	}
	dir, _ := localRegistryFixture(t, "no-supervisor")
	registerLocalDevFixture(t, &d.extensions, opts, dir)
	state, err := wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.EnsurePlugin("no-supervisor", true); err != nil {
		t.Fatal(err)
	}
	if _, err := cred.SetExtensionPluginConfigSecret("no-supervisor", "token", wscred.NewSecret("saved")); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/extensions/local/unregister", strings.NewReader(`{"id":"no-supervisor"}`))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unregister: %d %s", rec.Code, rec.Body.String())
	}
	state, err = wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := state.Get("no-supervisor"); err != nil || found {
		t.Fatalf("state remains without supervisor: %v %v", found, err)
	}
	secrets, err := cred.ExtensionPluginConfigSecrets("no-supervisor")
	if err != nil || len(secrets) != 0 {
		t.Fatalf("secrets remain without supervisor: %v", err)
	}
}

func TestExtensionLocalDevUnregisterReplacementSerialization(t *testing.T) {
	runCase := func(t *testing.T, id string, replacementOp string, setupReplacement func(t *testing.T, d *Daemon, base, cookie string, postJSON func(string, any) (int, []byte, error)) func() error) {
		t.Helper()
		d, base, cookie := startExtensionTestDaemon(t, false, "")
		dir, raw := localRegistryFixture(t, id)
		raw = bytes.Replace(raw, []byte(`"version":"1.0.0"`), []byte(`"version":"1.0.0","config_schema":{"fields":[{"key":"workspace","type":"string","label":"Workspace"},{"key":"api_key","type":"secret","label":"API Key"}]}`), 1)
		localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
		localDevRegisterHTTP(t, base, cookie, dir)
		localDevHTTP(t, base, cookie, "/"+id+"/config", map[string]any{
			"config":  map[string]any{"workspace": "before-unregister"},
			"secrets": map[string]string{"api_key": "old-secret-val"},
		}, http.StatusOK)

		postJSON := func(route string, payload any) (int, []byte, error) {
			b, err := json.Marshal(payload)
			if err != nil {
				return 0, nil, err
			}
			req, err := http.NewRequest(http.MethodPost, base+extensionsRoutePrefix+route, bytes.NewReader(b))
			if err != nil {
				return 0, nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", base)
			req.AddCookie(&http.Cookie{Name: "ws_dashboard_localhost", Value: cookie})
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return 0, nil, err
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			return resp.StatusCode, body, err
		}

		runReplacement := setupReplacement(t, d, base, cookie, postJSON)

		afterMetaRemoved := make(chan struct{})
		releaseUnregister := make(chan struct{})
		replacementWaiting := make(chan struct{})
		var waitingOnce bool
		var waitingMu sync.Mutex

		d.extTestAfterLocalUnregister = func(unregID string) {
			if unregID == id {
				close(afterMetaRemoved)
				<-releaseUnregister
			}
		}
		d.extTestBeforeLifecycleLock = func(op string) {
			if op == replacementOp {
				waitingMu.Lock()
				if !waitingOnce {
					waitingOnce = true
					close(replacementWaiting)
				}
				waitingMu.Unlock()
			}
		}

		unregErr := make(chan error, 1)
		go func() {
			code, body, err := postJSON("/local/unregister", map[string]any{"id": id})
			if err != nil {
				unregErr <- err
				return
			}
			if code != http.StatusOK {
				unregErr <- fmt.Errorf("unregister status=%d body=%s", code, body)
				return
			}
			unregErr <- nil
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		select {
		case <-afterMetaRemoved:
		case <-ctx.Done():
			t.Fatal("timed out waiting for unregister to remove local registry entry")
		}

		replaceErr := make(chan error, 1)
		go func() {
			replaceErr <- runReplacement()
		}()

		select {
		case <-replacementWaiting:
		case <-ctx.Done():
			close(releaseUnregister)
			t.Fatalf("timed out waiting for replacement %s to reach lifecycle lock", replacementOp)
		}

		// Replacement must not complete while unregister is still mid-teardown.
		select {
		case err := <-replaceErr:
			close(releaseUnregister)
			t.Fatalf("replacement %s completed before unregister teardown finished (err=%v)", replacementOp, err)
		default:
		}

		close(releaseUnregister)

		select {
		case err := <-unregErr:
			if err != nil {
				t.Fatalf("unregister failed: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for unregister completion")
		}
		select {
		case err := <-replaceErr:
			if err != nil {
				t.Fatalf("replacement %s failed: %v", replacementOp, err)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for replacement %s completion", replacementOp)
		}

		d.extTestAfterLocalUnregister = nil
		d.extTestBeforeLifecycleLock = nil

		// Replacement must retain supervisor registration, state, and credentials.
		if _, exists := d.extSupervisor.Snapshot(id); !exists {
			t.Fatalf("replacement %s lost supervisor registration after unregister completed", replacementOp)
		}
		localDevHTTP(t, base, cookie, "/"+id+"/config", map[string]any{
			"config":  map[string]any{"workspace": "after-replacement"},
			"secrets": map[string]string{"api_key": "new-secret-val"},
		}, http.StatusOK)
		st, found, err := d.extState.Get(id)
		if err != nil || !found || st.Config["workspace"] != "after-replacement" {
			t.Fatalf("replacement state lost: found=%v err=%v st=%+v", found, err, st)
		}
		secrets, err := d.extensionCredStore().ExtensionPluginConfigSecrets(id)
		if err != nil || secrets["api_key"].Reveal() != "new-secret-val" {
			t.Fatalf("replacement credentials lost: err=%v secrets=%v", err, secrets)
		}
	}

	t.Run("local_register_replacement", func(t *testing.T) {
		const id = "race-local-ext"
		runCase(t, id, "local_register", func(t *testing.T, _ *Daemon, base, cookie string, postJSON func(string, any) (int, []byte, error)) func() error {
			newDir, raw := localRegistryFixture(t, id)
			raw = bytes.Replace(raw, []byte(`"version":"1.0.0"`), []byte(`"version":"2.0.0","config_schema":{"fields":[{"key":"workspace","type":"string","label":"Workspace"},{"key":"api_key","type":"secret","label":"API Key"}]}`), 1)
			localRegistryWrite(t, filepath.Join(newDir, extensionManifestName), raw)
			inspected := localDevInspectHTTP(t, base, cookie, newDir)
			return func() error {
				code, body, err := postJSON("/local/register", map[string]any{
					"path":                     inspected.Path,
					"trust_consent":            true,
					"expected_manifest_sha256": inspected.ManifestSHA256,
				})
				if err != nil {
					return err
				}
				if code != http.StatusOK {
					return fmt.Errorf("local/register status=%d body=%s", code, body)
				}
				return nil
			}
		})
	})

	t.Run("marketplace_install_replacement", func(t *testing.T) {
		const id = "hook-ext"
		runCase(t, id, "source_install", func(t *testing.T, d *Daemon, base, cookie string, postJSON func(string, any) (int, []byte, error)) func() error {
			zipBytes := makePhase3MarketplaceZip(t)
			tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write(zipBytes)
			}))
			t.Cleanup(tlsSrv.Close)
			d.extFetch.http = &companionFetcher{
				refuse: func(netip.Addr) bool { return false },
				tls:    tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig,
			}
			sourceURL := tlsSrv.URL + "/market.zip"
			writeGlobalExtensionSources(t, d.companionOptions(), sourceURL)
			return func() error {
				code, body, err := postJSON("/sources/install", map[string]any{
					"source":        sourceURL,
					"ids":           []string{id},
					"trust_consent": true,
				})
				if err != nil {
					return err
				}
				if code != http.StatusOK {
					return fmt.Errorf("sources/install status=%d body=%s", code, body)
				}
				var res ExtensionInstallResult
				if err := json.Unmarshal(body, &res); err != nil {
					return err
				}
				for _, item := range res.Listing.Extensions {
					if item.ID == id && item.Installed {
						return nil
					}
				}
				return fmt.Errorf("marketplace replacement not installed: %s", body)
			}
		})
	})
}

func TestExtensionLocalDevUnregisterEnableSerialization(t *testing.T) {
	postExtJSON := func(base, cookie, route string, payload any) (int, []byte, error) {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequest(http.MethodPost, base+extensionsRoutePrefix+route, bytes.NewReader(b))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookie})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, body, err
	}

	assertCleanRemoval := func(t *testing.T, d *Daemon, id string) {
		t.Helper()
		localDevAssertRemoved(t, d, id)
		d.extChatNamesMu.RLock()
		_, remembered := d.extChatNames[id]
		d.extChatNamesMu.RUnlock()
		if remembered {
			t.Fatalf("unregistered local extension %q remained in extChatNames", id)
		}
	}

	runConcurrentUnregisterVsToggle := func(t *testing.T, id string, enable bool, wantOp string) {
		t.Helper()
		requirePython3InDashboardTest(t)
		d, base, cookie := startExtensionTestDaemon(t, false, "")
		dir, _ := localRegistryFixture(t, id)
		localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte(phase3TestAdapterPy))
		localDevRegisterHTTP(t, base, cookie, dir)
		if !enable {
			localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
			localDevAssertRunning(t, d, id)
		}

		afterMetaRemoved := make(chan struct{})
		releaseUnregister := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseUnregister) }) }
		toggleWaiting := make(chan struct{})
		var waitingOnce sync.Once
		var wg sync.WaitGroup

		t.Cleanup(func() {
			d.extTestAfterLocalUnregister = nil
			d.extTestBeforeLifecycleLock = nil
			release()
			wg.Wait()
		})

		d.extTestAfterLocalUnregister = func(unregID string) {
			if unregID == id {
				close(afterMetaRemoved)
				<-releaseUnregister
			}
		}
		d.extTestBeforeLifecycleLock = func(op string) {
			if op == wantOp {
				waitingOnce.Do(func() { close(toggleWaiting) })
			}
		}

		unregErr := make(chan error, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body, err := postExtJSON(base, cookie, "/local/unregister", map[string]any{"id": id})
			if err != nil {
				unregErr <- err
				return
			}
			if code != http.StatusOK {
				unregErr <- fmt.Errorf("unregister status=%d body=%s", code, body)
				return
			}
			unregErr <- nil
		}()

		wstestutil.WaitSignal(t, "unregister to remove local registry entry", afterMetaRemoved)

		type toggleResult struct {
			status int
			body   []byte
			err    error
		}
		toggleDone := make(chan toggleResult, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body, err := postExtJSON(base, cookie, "/"+id+"/enable", map[string]any{"enabled": enable})
			toggleDone <- toggleResult{status: code, body: body, err: err}
		}()

		wstestutil.WaitSignal(t, wantOp+" to reach lifecycle lock", toggleWaiting)

		select {
		case res := <-toggleDone:
			t.Fatalf("%s completed before unregister teardown finished: status=%d body=%s err=%v", wantOp, res.status, res.body, res.err)
		default:
		}

		release()

		deadline := wstestutil.Deadline(t, 0)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()

		select {
		case err := <-unregErr:
			if err != nil {
				t.Fatalf("unregister failed: %v", err)
			}
		case <-timer.C:
			t.Fatal("timed out waiting for unregister completion")
		}
		select {
		case res := <-toggleDone:
			if res.err != nil {
				t.Fatalf("%s request failed: %v", wantOp, res.err)
			}
			if res.status != http.StatusNotFound {
				t.Fatalf("%s status=%d want=404 body=%s", wantOp, res.status, res.body)
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %s completion", wantOp)
		}

		assertCleanRemoval(t, d, id)
	}

	t.Run("enable_while_unregister_mid_teardown", func(t *testing.T) {
		runConcurrentUnregisterVsToggle(t, "enable-race-local", true, "enable")
	})

	t.Run("disable_while_unregister_mid_teardown", func(t *testing.T) {
		runConcurrentUnregisterVsToggle(t, "disable-race-local", false, "disable")
	})

	t.Run("enable_wait_running_releases_lifecycle_lock", func(t *testing.T) {
		requirePython3InDashboardTest(t)
		d, base, cookie := startExtensionTestDaemon(t, false, "")
		const id = "enable-wait-local"
		dir, _ := localRegistryFixture(t, id)
		localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte(phase3TestAdapterPy))
		localDevRegisterHTTP(t, base, cookie, dir)

		enteredWait := make(chan struct{})
		var enteredOnce sync.Once
		releaseWait := make(chan struct{})
		var releaseWaitOnce sync.Once
		release := func() { releaseWaitOnce.Do(func() { close(releaseWait) }) }
		var wg sync.WaitGroup

		t.Cleanup(func() {
			d.extTestBeforeEnableWait = nil
			release()
			wg.Wait()
		})

		d.extTestBeforeEnableWait = func(waitID string) {
			if waitID == id {
				enteredOnce.Do(func() { close(enteredWait) })
				<-releaseWait
			}
		}

		type enableResult struct {
			status int
			err    error
		}
		enableDone := make(chan enableResult, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _, err := postExtJSON(base, cookie, "/"+id+"/enable", map[string]any{"enabled": true})
			enableDone <- enableResult{status: code, err: err}
		}()

		wstestutil.WaitSignal(t, "enable to reach WaitRunning gate", enteredWait)

		unregErr := make(chan error, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body, err := postExtJSON(base, cookie, "/local/unregister", map[string]any{"id": id})
			if err != nil {
				unregErr <- err
				return
			}
			if code != http.StatusOK {
				unregErr <- fmt.Errorf("unregister status=%d body=%s", code, body)
				return
			}
			unregErr <- nil
		}()

		deadline := wstestutil.Deadline(t, 0)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()

		// Local unregister must acquire d.extLifecycleMu and complete while enable is still gated before WaitRunning.
		select {
		case err := <-unregErr:
			if err != nil {
				t.Fatalf("unregister during WaitRunning failed: %v", err)
			}
		case <-timer.C:
			t.Fatal("timed out waiting for unregister to acquire lifecycle lock while enable is gated before WaitRunning")
		}

		select {
		case res := <-enableDone:
			t.Fatalf("enable completed while still gated before WaitRunning: %+v", res)
		default:
		}

		release()

		select {
		case res := <-enableDone:
			if res.err != nil {
				t.Fatalf("enable request error: %v", res.err)
			}
		case <-timer.C:
			t.Fatal("timed out waiting for enable request completion")
		}

		assertCleanRemoval(t, d, id)
	})
}

func TestExtensionConfigApplyHTTP(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, base, cookie := startExtensionTestDaemon(t, false, "")
	const id = "config-live"
	dir, _ := localRegistryFixture(t, id)
	localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte(phase3TestAdapterPy))
	localDevRegisterHTTP(t, base, cookie, dir)
	save := func(workspace string) struct {
		ConfigApply wsext.ConfigApplyOutcome `json:"config_apply"`
		Runtime     wsext.PluginSnapshot     `json:"runtime"`
	} {
		t.Helper()
		resp, raw := doAuthJSON(t, http.MethodPost, base+"/api/extensions/"+id+"/config", base, cookie, map[string]any{"config": map[string]any{"workspace": workspace}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("save status %d: %s", resp.StatusCode, raw)
		}
		var out struct {
			ConfigApply wsext.ConfigApplyOutcome `json:"config_apply"`
			Runtime     wsext.PluginSnapshot     `json:"runtime"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := save("saved"); out.ConfigApply.Action != "not_running" || out.Runtime.Running {
		t.Fatalf("stopped %+v", out)
	}
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	localDevAssertRunning(t, d, id)
	for _, action := range []string{"applied", "restart_required", "retry_recommended", "reauth_required", "invalid", "legacy"} {
		workspace := "config-" + action
		want := action
		if action == "invalid" {
			want = "restart_required"
		}
		if action == "legacy" {
			workspace = "saved"
			want = "restarted"
		}
		out := save(workspace)
		if out.ConfigApply.Action != want {
			t.Fatalf("%s: %+v", action, out)
		}
		if out.Runtime.ConfigRestartRequired != (want == "restart_required") {
			t.Fatalf("hint %s: %+v", action, out)
		}
		if action == "legacy" && (!out.ConfigApply.Fallback || !out.ConfigApply.Restarted) {
			t.Fatalf("fallback %+v", out)
		}
	}
}
