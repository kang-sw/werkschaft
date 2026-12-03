package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
)

func TestExtensionStoreUpdatePreservesInstanceIDAndUninstallDropsState(t *testing.T) {
	cfgHome := t.TempDir()
	cacheHome := t.TempDir()
	opts := wsconfig.Options{ConfigHome: cfgHome, CacheHome: cacheHome}
	credPath, err := wscred.DefaultPath(cacheHome)
	if err != nil {
		t.Fatalf("wscred.DefaultPath: %v", err)
	}
	credStore := wscred.NewStore(credPath)
	if _, err := credStore.SetExtensionPluginConfigSecret("chat-alpha", "api_token", wscred.NewSecret("alpha-secret-value")); err != nil {
		t.Fatal(err)
	}
	if _, err := credStore.SaveExtensionPluginRuntimeSession("chat-alpha", map[string]any{"tok": "alpha-sess"}); err != nil {
		t.Fatal(err)
	}
	if _, err := credStore.SetExtensionPluginConfigSecret("chat-keep", "api_token", wscred.NewSecret("keep-secret-value")); err != nil {
		t.Fatal(err)
	}
	store := &ExtensionStore{}

	stateStore, err := wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatalf("OpenStateStore: %v", err)
	}
	ps, changed, err := stateStore.EnsurePlugin("chat-alpha", true)
	if err != nil || !changed || ps.InstanceID == "" {
		t.Fatalf("EnsurePlugin = (%+v, %v, %v)", ps, changed, err)
	}
	origID := ps.InstanceID
	if _, _, err := stateStore.EnsurePlugin("chat-keep", true); err != nil {
		t.Fatal(err)
	}

	// Build a valid extension zip with secret + non-secret config fields.
	manifest := `{
  "id": "chat-alpha",
  "name": "Chat Alpha",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "adapter.py",
  "run_mode": "background",
  "config_schema": {
    "fields": [
      {"key": "server_url", "type": "external_url"},
      {"key": "api_token", "type": "secret"},
      {"key": "cookie", "type": "multiline_secret"}
    ]
  }
}`
	plan := buildTestExtensionZipPlan(t, "chat-alpha", "1.0.0", manifest, map[string]string{
		"adapter.py": "print('v1')\n",
	})
	res, err := store.Install(opts, plan, ExtensionInstallOptions{TrustConsent: true})
	if err != nil || len(res.Installed) != 1 {
		t.Fatalf("Install v1 = (%+v, %v)", res, err)
	}

	spec := ToExtensionPluginSpec(res.Installed[0])
	if !spec.TrustConsentValid || spec.Runtime != wsext.RuntimePython || len(spec.SecretConfigKeys) != 2 {
		t.Fatalf("ToExtensionPluginSpec = %+v", spec)
	}

	// Update to 1.1.0 must keep instance_id intact in extensions-state.json.
	manifest2 := `{
  "id": "chat-alpha",
  "name": "Chat Alpha",
  "version": "1.1.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "adapter.py",
  "run_mode": "background"
}`
	plan2 := buildTestExtensionZipPlan(t, "chat-alpha", "1.1.0", manifest2, map[string]string{
		"adapter.py": "print('v2')\n",
	})
	if _, err := store.Install(opts, plan2, ExtensionInstallOptions{}); err != nil {
		t.Fatalf("Install v2: %v", err)
	}
	reopened, err := wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	psAfterUpdate, ok, err := reopened.Get("chat-alpha")
	if err != nil || !ok || psAfterUpdate.InstanceID != origID {
		t.Fatalf("after update state = (%+v, %v, %v), want instance_id %s", psAfterUpdate, ok, err, origID)
	}

	// Uninstall must drop chat-alpha from extensions-state.json AND wscred while preserving chat-keep.
	if err := store.Uninstall(opts, "chat-alpha"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	// A subsequent write through the original long-lived StateStore must reload
	// from disk and NEVER resurrect chat-alpha!
	if _, _, err := stateStore.SetEnabled("chat-keep", false); err != nil {
		t.Fatalf("long-lived StateStore write after Uninstall: %v", err)
	}
	reopened2, err := wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := reopened2.Get("chat-alpha"); err != nil || ok {
		t.Fatalf("chat-alpha resurrected or remained in extensions-state.json after Uninstall: ok=%v err=%v", ok, err)
	}
	if psKeep, ok, err := reopened2.Get("chat-keep"); err != nil || !ok || psKeep.Enabled {
		t.Fatalf("chat-keep state = (%+v, %v, %v)", psKeep, ok, err)
	}
	reopenedCred := wscred.NewStore(credPath)
	alphaSec, err := reopenedCred.ExtensionPluginConfigSecrets("chat-alpha")
	if err != nil || len(alphaSec) != 0 {
		t.Fatalf("chat-alpha secrets remained after Uninstall: %v %v", len(alphaSec), err)
	}
	alphaSess, err := reopenedCred.ExtensionPluginRuntimeSession("chat-alpha")
	if err != nil || len(alphaSess) != 0 {
		t.Fatalf("chat-alpha runtime_session remained after Uninstall: %#v %v", alphaSess, err)
	}
	keepSec, err := reopenedCred.ExtensionPluginConfigSecrets("chat-keep")
	if err != nil || keepSec["api_token"].Reveal() != "keep-secret-value" {
		t.Fatalf("chat-keep secrets damaged by Uninstall: %v", err)
	}
}

func buildTestExtensionZipPlan(t *testing.T, id, version, manifest string, files map[string]string) ExtensionInstallPlan {
	t.Helper()
	entries := map[string][]byte{
		"marketplace.json":                  []byte(`{"schema":"ws-extension-marketplace/v1","name":"Test Market","extensions":[{"id":"` + id + `","name":"Test","version":"` + version + `","path":"ext/` + id + `"}]}`),
		"ext/" + id + "/ws-extension.json": []byte(manifest),
	}
	for k, v := range files {
		entries["ext/"+id+"/"+k] = []byte(v)
	}
	raw := makeTestZip(t, entries)
	inflate := newCompanionInflate()
	arch, err := openCompanionArchive(raw, inflate)
	if err != nil {
		t.Fatalf("openCompanionArchive: %v", err)
	}
	market, err := readExtensionMarketplaceFromArchive(arch)
	if err != nil {
		t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
	}
	return ExtensionInstallPlan{
		Archive: arch,
		Inflate: inflate,
		Market:  market,
		Origin:  extensionSourceOrigin{Source: "https://git.example.invalid/org/market", SourceKind: "zip"},
	}
}
