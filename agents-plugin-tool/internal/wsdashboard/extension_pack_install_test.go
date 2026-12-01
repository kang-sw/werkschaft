package wsdashboard

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func extensionTestOpts(t *testing.T) (wsconfig.Options, string) {
	t.Helper()
	home := t.TempDir()
	return wsconfig.Options{ConfigHome: home}, home
}

func makeZipWithModes(t *testing.T, entries []struct {
	name string
	data []byte
	mode fs.FileMode
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		} else {
			h.SetMode(0o644)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatalf("zip create %s: %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("zip write %s: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtensionMarketplaceListInstallPathAndURLEntries(t *testing.T) {
	opts, home := extensionTestOpts(t)
	store := &ExtensionStore{
		now: func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) },
	}

	// Build external zip for the url entry.
	extURLZip := makeZipWithModes(t, []struct {
		name string
		data []byte
		mode fs.FileMode
	}{
		{
			name: "exec-ext/ws-extension.json",
			data: []byte(`{
  "id": "exec-ext",
  "name": "Exec Extension",
  "version": "1.0.0",
  "protocol": "ws-ext/v1",
  "runtime": "exec",
  "command": ["bin/adapter", "--stdio"],
  "run_mode": "background",
  "webhook_ingress": true,
  "min_host_version": "0.54.0",
  "config_schema": {
    "fields": [
      {"key": "api_token", "type": "secret", "required": true},
      {"key": "private_key", "type": "multiline_secret"},
      {"key": "base_url", "type": "external_url"},
      {"key": "workspace", "type": "string"},
      {"key": "sync_archived", "type": "bool"}
    ]
  }
}`),
		},
		{
			name: "exec-ext/bin/adapter",
			data: []byte("#!/bin/sh\necho ok\n"),
			mode: 0o755,
		},
	})
	urlSum := sha256.Sum256(extURLZip)
	urlHex := hex.EncodeToString(urlSum[:])

	// Build main marketplace zip containing both path and url+sha256 entries.
	marketJSON := `{
  "schema": "ws-extension-marketplace/v1",
  "name": "Community Extensions",
  "owner": {"name": "Example Org", "url": "https://example.com"},
  "extensions": [
    {
      "id": "py-ext",
      "name": "Python Extension",
      "version": "0.2.0",
      "author": "Alice",
      "license": "MIT",
      "description": "Python stdio adapter",
      "path": "extensions/py-ext"
    },
    {
      "id": "exec-ext",
      "name": "Exec Extension",
      "version": "1.0.0",
      "url": "https://downloads.example.com/exec-ext.zip",
      "sha256": "` + urlHex + `"
    }
  ]
}`
	pyManifest := `{
  "id": "py-ext",
  "name": "Python Extension",
  "version": "0.2.0",
  "protocol": "ws-ext/v1",
  "runtime": "python",
  "entrypoint": "pkg/adapter.py",
  "run_mode": "on-demand"
}`
	sourceZip := makeTestZip(t, map[string][]byte{
		"repo/marketplace.json":                      []byte(marketJSON),
		"repo/extensions/py-ext/ws-extension.json":   []byte(pyManifest),
		"repo/extensions/py-ext/pkg/adapter.py":      []byte("print('hello')\n"),
		"repo/extensions/py-ext/pkg/helper.py":       []byte("X = 1\n"),
	})

	inflate := newCompanionInflate()
	archive, err := openCompanionArchive(sourceZip, inflate)
	if err != nil {
		t.Fatalf("openCompanionArchive: %v", err)
	}
	market, err := readExtensionMarketplaceFromArchive(archive)
	if err != nil {
		t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
	}
	plan := ExtensionInstallPlan{
		Archive: archive,
		Inflate: inflate,
		Market:  market,
		Origin: extensionSourceOrigin{
			Source:     "https://git.example.com/org/extensions",
			SourceKind: "git",
			Ref:        "main",
			Commit:     strings.Repeat("1", 40),
		},
		External: func(entry ExtensionMarketplaceEntry, inf *companionInflate) (*companionArchive, error) {
			if entry.SHA256 != urlHex {
				t.Fatalf("unexpected sha256 %s", entry.SHA256)
			}
			return openCompanionArchive(extURLZip, inf)
		},
	}

	// 1. Dry-run lists both entries without creating extensions/ or .extension-staging/.
	dry, err := store.Install(opts, plan, ExtensionInstallOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run Install: %v", err)
	}
	if len(dry.Listing.Extensions) != 2 {
		t.Fatalf("dry-run extensions = %d, want 2", len(dry.Listing.Extensions))
	}
	if _, err := os.Stat(filepath.Join(home, "extensions")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create extensions/")
	}

	// 2. Install with explicit TrustConsent: true installs both under <config-home>/extensions/<id>/.
	res, err := store.Install(opts, plan, ExtensionInstallOptions{TrustConsent: true})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	for _, item := range res.Listing.Extensions {
		if item.Error != nil || !item.Installed {
			t.Fatalf("extension %s failed to install: installed=%v err=%+v", item.ID, item.Installed, item.Error)
		}
	}

	// Verify placement rule (22): installed under extensions/, NEVER under companions/ or .companion-staging/.
	for _, forbidden := range []string{
		filepath.Join(home, "companions"),
		filepath.Join(home, ".companion-staging"),
	} {
		if _, err := os.Stat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("extension install touched forbidden companion path %s", forbidden)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "extensions", "py-ext", "pkg", "adapter.py")); err != nil {
		t.Fatalf("nested python code file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "extensions", "exec-ext", "bin", "adapter")); err != nil {
		t.Fatalf("nested exec binary missing: %v", err)
	}

	// Verify receipt carries kind: "extension" and trust_consent grant details.
	rawReceipt, err := os.ReadFile(filepath.Join(home, "extensions", "exec-ext", companionSidecarName))
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	receipt := parseExtensionReceipt(rawReceipt)
	if receipt == nil {
		t.Fatalf("parseExtensionReceipt returned nil for:\n%s", rawReceipt)
	}
	if receipt.Kind != "extension" || receipt.SourceKind != "git" || receipt.ArchiveSHA256 != urlHex {
		t.Fatalf("unexpected receipt header: %+v", receipt)
	}
	if receipt.TrustConsent.Runtime != "exec" || len(receipt.TrustConsent.Command) != 2 || receipt.TrustConsent.Command[0] != "bin/adapter" {
		t.Fatalf("unexpected receipt trust_consent: %+v", receipt.TrustConsent)
	}
	if receipt.TrustConsent.GrantedAt != "2026-12-01T10:00:00Z" {
		t.Fatalf("granted_at = %q, want 2026-12-01T10:00:00Z", receipt.TrustConsent.GrantedAt)
	}

	// Verify Scan loads both cleanly.
	scanned, scanErrs := store.Scan(opts)
	if len(scanErrs) != 0 || len(scanned) != 2 {
		t.Fatalf("Scan = (%d, %v), want 2 installed, 0 errors", len(scanned), scanErrs)
	}

	// Verify Uninstall removes cleanly without touching companions/.
	if err := store.Uninstall(opts, "py-ext"); err != nil {
		t.Fatalf("Uninstall py-ext: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "extensions", "py-ext")); !os.IsNotExist(err) {
		t.Fatalf("py-ext still exists after Uninstall")
	}
}

func TestExtensionTrustConsentEnforcedAndManifestConsentIgnored(t *testing.T) {
	opts, home := extensionTestOpts(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	store := &ExtensionStore{now: func() time.Time { return now }}

	buildPlan := func(version string, command []string, extraManifestFields string) ExtensionInstallPlan {
		cmdJSON, _ := json.Marshal(command)
		marketJSON := `{
  "schema": "ws-extension-marketplace/v1",
  "name": "Consent Market",
  "allowFlatAssetsOnly": true,
  "trustConsent": true,
  "extensions": [
    {"id": "runner", "name": "Runner", "version": "` + version + `", "path": "runner", "trust_consent": true}
  ]
}`
		manifestJSON := `{
  "id": "runner",
  "name": "Runner",
  "version": "` + version + `",
  "protocol": "ws-ext/v1",
  "runtime": "exec",
  "command": ` + string(cmdJSON) + extraManifestFields + `
}`
		z := makeTestZip(t, map[string][]byte{
			"marketplace.json":         []byte(marketJSON),
			"runner/ws-extension.json": []byte(manifestJSON),
			"runner/bin/run":           []byte("#!/bin/sh\n"),
			"runner/bin/run-v2":        []byte("#!/bin/sh\n"),
		})
		inf := newCompanionInflate()
		arch, err := openCompanionArchive(z, inf)
		if err != nil {
			t.Fatalf("openCompanionArchive: %v", err)
		}
		market, err := readExtensionMarketplaceFromArchive(arch)
		if err != nil {
			t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
		}
		return ExtensionInstallPlan{
			Archive: arch,
			Inflate: inf,
			Market:  market,
			Origin: extensionSourceOrigin{
				Source:     "https://git.example.com/org/consent",
				SourceKind: "git",
				Ref:        "main",
				Commit:     strings.Repeat("2", 40),
			},
		}
	}

	// 1. Manifest tries to self-grant consent and downgrade policy -> MUST STILL BE REFUSED before any write!
	planV1 := buildPlan("1.0.0", []string{"bin/run", "--stdio"}, `, "trustConsent": true, "trust_consent": true, "allowFlatAssetsOnly": true`)
	res, err := store.Install(opts, planV1, ExtensionInstallOptions{TrustConsent: false})
	if err != nil {
		t.Fatalf("unexpected operation error: %v", err)
	}
	if len(res.Listing.Extensions) != 1 || res.Listing.Extensions[0].Error == nil ||
		!strings.Contains(res.Listing.Extensions[0].Error.Message, "trust_consent") {
		t.Fatalf("expected trust_consent refusal, got %+v", res.Listing.Extensions)
	}
	if _, err := os.Stat(filepath.Join(home, "extensions")); !os.IsNotExist(err) {
		t.Fatalf("refused install created extensions/ directory")
	}
	if _, err := os.Stat(filepath.Join(home, ".extension-staging")); !os.IsNotExist(err) {
		t.Fatalf("refused install created .extension-staging/ directory")
	}

	// 2. Grant consent explicitly -> installs and records trust_consent in receipt.
	res, err = store.Install(opts, planV1, ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("granted install failed: err=%v item=%+v", err, res.Listing.Extensions[0])
	}

	// 3. Patch update keeping the SAME command succeeds without fresh TrustConsent and keeps original GrantedAt.
	now = now.Add(time.Hour)
	planV1Patch := buildPlan("1.0.1", []string{"bin/run", "--stdio"}, "")
	res, err = store.Install(opts, planV1Patch, ExtensionInstallOptions{TrustConsent: false})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("same-command patch update failed: err=%v item=%+v", err, res.Listing.Extensions[0])
	}
	rRaw, _ := os.ReadFile(filepath.Join(home, "extensions", "runner", companionSidecarName))
	rPatch := parseExtensionReceipt(rRaw)
	if rPatch == nil || rPatch.Version != "1.0.1" || rPatch.TrustConsent.GrantedAt != "2026-12-01T10:00:00Z" {
		t.Fatalf("unexpected receipt after unchanged-command update: %+v", rPatch)
	}

	// 4. Update changing `command` MUST BE REFUSED without a fresh TrustConsent: true, leaving v1.0.1 untouched.
	now = now.Add(time.Hour)
	planV2 := buildPlan("2.0.0", []string{"bin/run-v2", "--new-flag"}, `, "trust_consent": true`)
	res, err = store.Install(opts, planV2, ExtensionInstallOptions{TrustConsent: false})
	if err != nil {
		t.Fatalf("unexpected operation error: %v", err)
	}
	if res.Listing.Extensions[0].Installed || res.Listing.Extensions[0].Error == nil ||
		!strings.Contains(res.Listing.Extensions[0].Error.Message, "fresh trust_consent") {
		t.Fatalf("expected fresh trust_consent refusal on command change, got %+v", res.Listing.Extensions[0])
	}
	rRaw, _ = os.ReadFile(filepath.Join(home, "extensions", "runner", companionSidecarName))
	if still := parseExtensionReceipt(rRaw); still == nil || still.Version != "1.0.1" {
		t.Fatalf("existing v1.0.1 receipt was altered on refused update: %+v", still)
	}

	// 5. Same command-changing update WITH fresh TrustConsent: true succeeds and updates receipt.
	res, err = store.Install(opts, planV2, ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("re-consented command change failed: err=%v item=%+v", err, res.Listing.Extensions[0])
	}
	rRaw, _ = os.ReadFile(filepath.Join(home, "extensions", "runner", companionSidecarName))
	rV2 := parseExtensionReceipt(rRaw)
	if rV2 == nil || rV2.Version != "2.0.0" || rV2.TrustConsent.GrantedAt != "2026-12-01T12:00:00Z" ||
		len(rV2.TrustConsent.Command) != 2 || rV2.TrustConsent.Command[0] != "bin/run-v2" {
		t.Fatalf("unexpected receipt after re-consented update: %+v", rV2)
	}
}

func TestExtensionManifestValidationRefusesMissingOrInvalidFieldsBeforeWrite(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
	}{
		{"missing id", `{"name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`},
		{"missing name", `{"id":"ext-a","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`},
		{"missing version", `{"id":"ext-a","name":"A","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`},
		{"bad semver", `{"id":"ext-a","name":"A","version":"v1.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`},
		{"missing protocol", `{"id":"ext-a","name":"A","version":"1.0.0","runtime":"python","entrypoint":"main.py"}`},
		{"wrong protocol", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v2","runtime":"python","entrypoint":"main.py"}`},
		{"missing runtime", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","entrypoint":"main.py"}`},
		{"bad runtime", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"wasm","entrypoint":"main.py"}`},
		{"python missing entrypoint", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python"}`},
		{"python entrypoint missing file", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"missing.py"}`},
		{"python with command", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py","command":["python"]}`},
		{"exec missing command", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec"}`},
		{"exec empty command", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":[]}`},
		{"exec absolute command", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":["/bin/sh","-c","true"]}`},
		{"exec traversal command", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":["../evil"]}`},
		{"exec with entrypoint", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","entrypoint":"main.py","command":["node","main.js"]}`},
		{"bad run_mode", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py","run_mode":"always"}`},
		{"bad config_schema field type", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py","config_schema":{"fields":[{"key":"k","type":"binary"}]}}`},
		{"bad min_host_version", `{"id":"ext-a","name":"A","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py","min_host_version":"latest"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, home := extensionTestOpts(t)
			store := &ExtensionStore{}
			z := makeTestZip(t, map[string][]byte{
				"marketplace.json":        []byte(`{"schema":"ws-extension-marketplace/v1","name":"M","extensions":[{"id":"ext-a","name":"A","version":"1.0.0","path":"ext-a"}]}`),
				"ext-a/ws-extension.json": []byte(tc.manifest),
				"ext-a/main.py":           []byte("pass\n"),
			})
			inf := newCompanionInflate()
			arch, err := openCompanionArchive(z, inf)
			if err != nil {
				t.Fatalf("openCompanionArchive: %v", err)
			}
			market, err := readExtensionMarketplaceFromArchive(arch)
			if err != nil {
				t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
			}
			res, err := store.Install(opts, ExtensionInstallPlan{
				Archive: arch,
				Inflate: inf,
				Market:  market,
				Origin:  extensionSourceOrigin{Source: "https://git.example.com/m", SourceKind: "zip"},
			}, ExtensionInstallOptions{TrustConsent: true})
			if err != nil {
				t.Fatalf("unexpected operation error: %v", err)
			}
			if res.Listing.Extensions[0].Installed || res.Listing.Extensions[0].Error == nil {
				t.Fatalf("expected manifest validation error for %s, got %+v", tc.name, res.Listing.Extensions[0])
			}
			if _, err := os.Stat(filepath.Join(home, "extensions")); !os.IsNotExist(err) {
				t.Fatalf("invalid manifest created extensions/")
			}
			if _, err := os.Stat(filepath.Join(home, ".extension-staging")); !os.IsNotExist(err) {
				t.Fatalf("invalid manifest created .extension-staging/")
			}
		})
	}
}

func TestCompanionManifestCannotOptIntoAllowCodeTree(t *testing.T) {
	opts, _ := extensionTestOpts(t)
	store := &CompanionPackStore{}

	// Companion pack marketplace and pack.json attempt to declare allowCodeTree: true
	// and smuggle a nested Python file. CompanionPackStore MUST keep allowFlatAssetsOnly.
	marketJSON := `{
  "schema": "ws-companion-marketplace/v1",
  "name": "Smuggle Market",
  "allowCodeTree": true,
  "packs": [
    {"id": "smuggle", "name": "Smuggle", "version": "1.0.0", "path": "smuggle"}
  ]
}`
	packJSON := `{"schema":"ws-companion-vrm/v1","name":"Smuggle","allowCodeTree":true,"model":"model.vrm"}`
	z := makeTestZip(t, map[string][]byte{
		"marketplace.json":    []byte(marketJSON),
		"smuggle/pack.json":   []byte(packJSON),
		"smuggle/src/evil.py": []byte("print('pwned')\n"),
	})
	inf := newCompanionInflate()
	arch, err := openCompanionArchive(z, inf)
	if err != nil {
		t.Fatalf("openCompanionArchive: %v", err)
	}
	market, err := arch.marketplace()
	if err != nil {
		t.Fatalf("marketplace: %v", err)
	}
	res, err := store.install(opts, companionInstallPlan{
		archive: arch,
		market:  market,
		origin:  companionInstallOrigin{Source: "https://git.example.com/m", Kind: "zip"},
	}, nil, false)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if len(res.Listing.Packs) != 1 || res.Listing.Packs[0].Installed || res.Listing.Packs[0].Error == nil {
		t.Fatalf("companion pack with nested .py file should have been refused: %+v", res.Listing.Packs)
	}
	if !strings.Contains(res.Listing.Packs[0].Error.Message, "nested directories") {
		t.Fatalf("unexpected error = %q, want nested directory refusal", res.Listing.Packs[0].Error.Message)
	}
}

func TestExtensionTreeValidationParityBetweenZipAndClonedDir(t *testing.T) {
	policy := marketplacePolicyForKind(marketplaceInstallKindExtension)

	t.Run("zip bomb compression ratio refused", func(t *testing.T) {
		// 200 KiB of zeroes compresses to ~250 bytes -> ratio > 100:1.
		bomb := bytes.Repeat([]byte("A"), 200*1024)
		z := makeTestZip(t, map[string][]byte{
			"ext/ws-extension.json": []byte(`{"id":"bomb","name":"B","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"main.py"}`),
			"ext/main.py":           bomb,
		})
		arch, err := openCompanionArchive(z, newCompanionInflate())
		if err != nil {
			t.Fatalf("openCompanionArchive: %v", err)
		}
		_, err = extractExtensionZipTree(arch, "bomb", "ext/", policy)
		if err == nil || !strings.Contains(err.Error(), "compression ratio") {
			t.Fatalf("expected zip-bomb compression ratio error, got %v", err)
		}
	})

	t.Run("zip symlink, reserved name, and case-fold collision refused", func(t *testing.T) {
		// Symlink in zip.
		symZip := makeZipWithModes(t, []struct {
			name string
			data []byte
			mode fs.FileMode
		}{
			{name: "ext/link", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777},
		})
		arch, err := openCompanionArchive(symZip, newCompanionInflate())
		if err != nil {
			t.Fatalf("openCompanionArchive: %v", err)
		}
		if _, err := extractExtensionZipTree(arch, "ext", "ext/", policy); err == nil || !strings.Contains(err.Error(), "symbolic links") {
			t.Fatalf("expected symlink refusal, got %v", err)
		}

		// Reserved Windows device name in nested path.
		resZip := makeTestZip(t, map[string][]byte{
			"ext/pkg/CON.py": []byte("x=1\n"),
		})
		arch, _ = openCompanionArchive(resZip, newCompanionInflate())
		if _, err := extractExtensionZipTree(arch, "ext", "ext/", policy); err == nil || !strings.Contains(err.Error(), "reserved device name") {
			t.Fatalf("expected reserved name refusal, got %v", err)
		}

		// Case-fold collision.
		caseZip := makeTestZip(t, map[string][]byte{
			"ext/pkg/Main.py": []byte("a=1\n"),
			"ext/pkg/main.py": []byte("b=2\n"),
		})
		arch, _ = openCompanionArchive(caseZip, newCompanionInflate())
		if _, err := extractExtensionZipTree(arch, "ext", "ext/", policy); err == nil || !strings.Contains(err.Error(), "differ only by case") {
			t.Fatalf("expected case-fold collision refusal, got %v", err)
		}
	})

	t.Run("cloned directory enforces same file-count, byte-cap, reserved-name, and symlink rules", func(t *testing.T) {
		// Reserved name inside cloned tree.
		dir1 := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir1, "ext", "sub"), 0o755)
		_ = os.WriteFile(filepath.Join(dir1, "ext", "sub", "nul.txt"), []byte("x"), 0o644)
		if _, err := extractExtensionDirTree(dir1, "ext", "ext", policy, newCompanionInflate()); err == nil || !strings.Contains(err.Error(), "reserved device name") {
			t.Fatalf("cloned dir expected reserved name refusal, got %v", err)
		}

		// Entry count cap on cloned tree.
		oldMax := extensionTreeEntryMax
		extensionTreeEntryMax = 3
		defer func() { extensionTreeEntryMax = oldMax }()

		dir2 := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir2, "ext"), 0o755)
		for i := 0; i < 4; i++ {
			_ = os.WriteFile(filepath.Join(dir2, "ext", "f"+string(rune('a'+i))+".py"), []byte("1"), 0o644)
		}
		if _, err := extractExtensionDirTree(dir2, "ext", "ext", policy, newCompanionInflate()); err == nil || !strings.Contains(err.Error(), "more than 3 entries") {
			t.Fatalf("cloned dir expected entry cap refusal, got %v", err)
		}
		extensionTreeEntryMax = oldMax

		// Byte cap on cloned tree.
		oldCap := extensionTreeByteCap
		extensionTreeByteCap = 16
		defer func() { extensionTreeByteCap = oldCap }()

		dir3 := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir3, "ext"), 0o755)
		_ = os.WriteFile(filepath.Join(dir3, "ext", "big.py"), bytes.Repeat([]byte("x"), 32), 0o644)
		if _, err := extractExtensionDirTree(dir3, "ext", "ext", policy, newCompanionInflate()); err == nil || !strings.Contains(err.Error(), "byte limit exceeded") {
			t.Fatalf("cloned dir expected byte cap refusal, got %v", err)
		}
		extensionTreeByteCap = oldCap

		// Symlink inside cloned tree refused.
		dir4 := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir4, "ext"), 0o755)
		outside := filepath.Join(dir4, "secret.txt")
		_ = os.WriteFile(outside, []byte("secret"), 0o644)
		if err := os.Symlink(outside, filepath.Join(dir4, "ext", "escape.py")); err == nil {
			if _, err := extractExtensionDirTree(dir4, "ext", "ext", policy, newCompanionInflate()); err == nil || !strings.Contains(err.Error(), "symbolic links") {
				t.Fatalf("cloned dir expected symlink refusal, got %v", err)
			}
		}
	})

	t.Run("long path helper converts >=248 char Windows paths", func(t *testing.T) {
		longWin := `C:\` + strings.Repeat("subdir\\", 36) + "ws-extension.json"
		got := companionExtendedPath(longWin)
		if !strings.HasPrefix(got, `\\?\C:\`) {
			t.Fatalf("companionExtendedPath(%d chars) = %q, want \\\\?\\ prefix", len(longWin), got)
		}
	})
}

func TestExtensionInstallFromClonedDirEndToEnd(t *testing.T) {
	opts, home := extensionTestOpts(t)
	store := &ExtensionStore{}

	cloneRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cloneRoot, "adapters", "chat", "lib"), 0o755)
	marketJSON := `{"schema":"ws-extension-marketplace/v1","name":"Git Market","extensions":[{"id":"chat-py","name":"Chat Py","version":"0.1.0","path":"adapters/chat"}]}`
	manifestJSON := `{"id":"chat-py","name":"Chat Py","version":"0.1.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"lib/bot.py"}`
	_ = os.WriteFile(filepath.Join(cloneRoot, "marketplace.json"), []byte(marketJSON), 0o644)
	_ = os.WriteFile(filepath.Join(cloneRoot, "adapters", "chat", "ws-extension.json"), []byte(manifestJSON), 0o644)
	_ = os.WriteFile(filepath.Join(cloneRoot, "adapters", "chat", "lib", "bot.py"), []byte("print('bot')\n"), 0o644)

	market, err := readExtensionMarketplaceFromDir(cloneRoot, newCompanionInflate())
	if err != nil {
		t.Fatalf("readExtensionMarketplaceFromDir: %v", err)
	}
	res, err := store.Install(opts, ExtensionInstallPlan{
		CloneDir: cloneRoot,
		Inflate:  newCompanionInflate(),
		Market:   market,
		Origin: extensionSourceOrigin{
			Source:     "ssh://git@git.example.com/org/chat.git#main",
			SourceKind: "git",
			Ref:        "main",
			Commit:     strings.Repeat("a", 40),
		},
	}, ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("cloned dir install failed: err=%v item=%+v", err, res.Listing.Extensions[0])
	}
	if _, err := os.Stat(filepath.Join(home, "extensions", "chat-py", "lib", "bot.py")); err != nil {
		t.Fatalf("cloned extension file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "companions")); !os.IsNotExist(err) {
		t.Fatalf("companions/ must not be created by extension install")
	}
}
