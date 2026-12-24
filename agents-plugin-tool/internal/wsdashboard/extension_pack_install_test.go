package wsdashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
)

func extensionTestOpts(t *testing.T) (wsconfig.Options, string) {
	t.Helper()
	home := t.TempDir()
	cache := t.TempDir()
	return wsconfig.Options{ConfigHome: home, CacheHome: cache}, home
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
		"repo/marketplace.json":                    []byte(marketJSON),
		"repo/extensions/py-ext/ws-extension.json": []byte(pyManifest),
		"repo/extensions/py-ext/pkg/adapter.py":    []byte("print('hello')\n"),
		"repo/extensions/py-ext/pkg/helper.py":     []byte("X = 1\n"),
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

func registerLocalDevFixture(t *testing.T, s *ExtensionStore, opts wsconfig.Options, dir string) InstalledExtension {
	t.Helper()
	out, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	ext, _, err := s.RegisterLocal(opts, dir, true, out.ManifestSHA256)
	if err != nil {
		t.Fatal(err)
	}
	return ext
}

func localDevMarketplacePlan(t *testing.T, id string) ExtensionInstallPlan {
	t.Helper()
	_, raw := localRegistryFixture(t, id)
	archive, err := openCompanionArchive(makeTestZip(t, map[string][]byte{
		"marketplace.json":      []byte(fmt.Sprintf(`{"schema":"ws-extension-marketplace/v1","name":"Test","extensions":[{"id":%q,"name":"Test","version":"1.0.0","path":"ext"}]}`, id)),
		"ext/ws-extension.json": raw,
		"ext/src/adapter.py":    []byte(phase3TestAdapterPy),
	}), newCompanionInflate())
	if err != nil {
		t.Fatal(err)
	}
	market, err := readExtensionMarketplaceFromArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	return ExtensionInstallPlan{Archive: archive, Market: market, Origin: extensionSourceOrigin{Source: "https://example.invalid/extensions.zip", SourceKind: "zip"}}
}

func TestExtensionLocalDevScanDowngradeAndPrecedence(t *testing.T) {
	opts, home := extensionTestOpts(t)
	s := &ExtensionStore{}
	for _, id := range []string{"restored", "colliding"} {
		dir, _ := localRegistryFixture(t, id)
		registerLocalDevFixture(t, s, opts, dir)
	}
	registryPath := filepath.Join(home, localRegistryFileName)
	before, err := os.ReadFile(registryPath)
	if err != nil {
		t.Fatal(err)
	}
	// The pre-local-dev scanner opens only extensions/: no registry or stub directories.
	oldScan := func() []string {
		entries, err := os.ReadDir(filepath.Join(home, extensionDirName))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, entry := range entries {
			if entry.IsDir() && validExtensionID(entry.Name()) == nil {
				raw, err := os.ReadFile(filepath.Join(home, extensionDirName, entry.Name(), extensionManifestName))
				if err == nil {
					if _, err := validateExtensionManifest(raw, entry.Name(), nil); err == nil {
						ids = append(ids, entry.Name())
					}
				}
			}
		}
		return ids
	}
	if got := oldScan(); len(got) != 0 {
		t.Fatalf("downgrade sees local registrations: %v", got)
	}
	if got := (&ExtensionStore{}).scanAll(opts); len(got.Installed) != 2 || len(got.Errors) != 0 {
		t.Fatalf("re-upgrade without extensions/: %+v", got)
	}
	// Simulate an older installer creating a colliding directory during downgrade.
	_, raw := localRegistryFixture(t, "colliding")
	localRegistryWrite(t, filepath.Join(home, extensionDirName, "colliding", extensionManifestName), raw)
	if got := oldScan(); len(got) != 1 || got[0] != "colliding" {
		t.Fatalf("downgrade directory scan: %v", got)
	}
	res := (&ExtensionStore{}).scanAll(opts)
	if len(res.Installed) != 2 || len(res.ShadowedLocal) != 1 || len(res.Errors) != 0 {
		t.Fatalf("re-upgrade collision: %+v", res)
	}
	if res.Installed[0].LocalDev || res.Installed[0].ID != "colliding" || !res.Installed[1].LocalDev || res.Installed[1].ID != "restored" {
		t.Fatalf("directory precedence: %+v", res.Installed)
	}
	shadow := res.ShadowedLocal[0]
	if !shadow.LocalDev || shadow.Receipt != nil || !strings.Contains(shadow.LocalError, "shadowed") {
		t.Fatalf("shadowed local: %+v", shadow)
	}
	after, err := os.ReadFile(registryPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("downgrade/re-upgrade modified registry: %v", err)
	}
	// Even a malformed hand-placed case-folded directory must block the local source.
	if err := os.Rename(filepath.Join(home, extensionDirName, "colliding"), filepath.Join(home, extensionDirName, "COLLIDING")); err != nil {
		t.Fatal(err)
	}
	res = (&ExtensionStore{}).scanAll(opts)
	if len(res.ShadowedLocal) != 1 || len(res.Installed) != 1 || res.Installed[0].ID != "restored" {
		t.Fatalf("case-folded malformed directory failed open: %+v", res)
	}
}

func TestExtensionLocalDevScanErrorsAndUnusedIO(t *testing.T) {
	opts, home := extensionTestOpts(t)
	var opens []string
	s := &ExtensionStore{open: func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		opens = append(opens, name)
		return openCompanionPackEntry(parent, name, directory)
	}}
	for i := 0; i < 2; i++ {
		if res := s.scanAll(opts); len(res.Installed) != 0 || len(res.Errors) != 0 {
			t.Fatalf("empty scan: %+v", res)
		}
	}
	if len(opens) != 2 {
		t.Fatalf("unused scan added directory walks: %v", opens)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unused scan created files: %v %v", entries, err)
	}
	res, err := s.Install(opts, localDevMarketplacePlan(t, "market"), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("install marketplace: %+v %v", res, err)
	}
	localRegistryWrite(t, filepath.Join(home, localRegistryFileName), []byte("{broken"))
	scan := (&ExtensionStore{}).scanAll(opts)
	if len(scan.Installed) != 1 || len(scan.Errors) != 1 || scan.Errors[0].Path != localRegistryFileName {
		t.Fatalf("corrupt registry dropped marketplace: %+v", scan)
	}
	if err := os.Remove(filepath.Join(home, localRegistryFileName)); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []string{"manifest", "reference", "missing", "symlink-target"} {
		t.Run(failure, func(t *testing.T) {
			opts, _ := extensionTestOpts(t)
			dir, _ := localRegistryFixture(t, "broken")
			s := &ExtensionStore{}
			registerLocalDevFixture(t, s, opts, dir)
			switch failure {
			case "manifest":
				localRegistryWrite(t, filepath.Join(dir, extensionManifestName), []byte("{}"))
			case "reference":
				if err := os.Remove(filepath.Join(dir, "src", "adapter.py")); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
			case "symlink-target":
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				target, _ := localRegistryFixture(t, "broken")
				if err := os.Symlink(target, dir); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			scan := s.scanAll(opts)
			if len(scan.Installed) != 1 || len(scan.Errors) != 1 || scan.Installed[0].LocalError == "" || scan.Installed[0].Receipt != nil || ToExtensionPluginSpec(scan.Installed[0]).TrustConsentValid {
				t.Fatalf("broken entry hidden or trusted: %+v", scan)
			}
		})
	}
}

func TestExtensionLocalDevMarketplaceCollisionAndCombinedCap(t *testing.T) {
	opts, home := extensionTestOpts(t)
	s := &ExtensionStore{}
	dir, _ := localRegistryFixture(t, "local-id")
	registerLocalDevFixture(t, s, opts, dir)
	res, err := s.Install(opts, localDevMarketplacePlan(t, "local-id"), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || res.Listing.Extensions[0].Error == nil || !strings.Contains(res.Listing.Extensions[0].Error.Message, "local development") {
		t.Fatalf("marketplace replaced local registration: %+v %v", res, err)
	}
	for i := 0; i < extensionMaxInstalled-2; i++ {
		if err := os.MkdirAll(filepath.Join(home, extensionDirName, fmt.Sprintf("manual-%02d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	res, err = s.Install(opts, localDevMarketplacePlan(t, "last-slot"), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("last slot: %+v %v", res, err)
	}
	res, err = s.Install(opts, localDevMarketplacePlan(t, "over-cap"), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || res.Listing.Extensions[0].Error == nil || !strings.Contains(res.Listing.Extensions[0].Error.Message, "limit") {
		t.Fatalf("marketplace cap: %+v %v", res, err)
	}
	another, _ := localRegistryFixture(t, "over-cap")
	_, _, err = s.RegisterLocal(opts, another, true, strings.Repeat("0", 64))
	localRegistryStatus(t, err, 409)
	collision, _ := localRegistryFixture(t, "last-slot")
	_, _, err = s.RegisterLocal(opts, collision, true, strings.Repeat("0", 64))
	localRegistryStatus(t, err, 409)
	// Uninstall must leave a shadowed local row behind when deleting the directory.
	localRegistryWrite(t, filepath.Join(home, extensionDirName, "local-id", "keep"), []byte("manual"))
	if err := s.Uninstall(opts, "local-id"); err == nil {
		t.Fatal("hand-made directory uninstalled")
	} else {
		localRegistryStatus(t, err, 409)
	}
	if len(s.scanAll(opts).ShadowedLocal) != 1 {
		t.Fatal("uninstall dropped shadowed row")
	}
}

func TestExtensionLocalDevRemoteSourcesRemainStrict(t *testing.T) {
	f := &extensionFetcher{runGit: func(context.Context, []string, ...string) ([]byte, error) {
		t.Fatal("refused source reached git")
		return nil, nil
	}}
	for _, raw := range []string{"file:///tmp/adapter", "http://example.com/adapter", "/tmp/adapter", `C:\source\adapter`} {
		if _, err := parseExtensionSource(raw); err == nil {
			t.Errorf("parse accepted %q", raw)
		}
		u, _ := url.Parse(raw)
		scheme := ""
		if u != nil {
			scheme = u.Scheme
		}
		if _, err := f.cloneGitSource(context.Background(), extensionSource{scheme: scheme, url: raw}, "", "", newCompanionInflate()); !errors.Is(err, errExtensionGitSchemeRefused) {
			t.Errorf("clone accepted %q: %v", raw, err)
		}
	}
}

func TestExtensionLocalDevUninstallDirectoryBeforeRegistry(t *testing.T) {
	opts, home := extensionTestOpts(t)
	s := &ExtensionStore{}
	dir, _ := localRegistryFixture(t, "same-id")
	registerLocalDevFixture(t, s, opts, dir)
	otherOpts, otherHome := extensionTestOpts(t)
	res, err := (&ExtensionStore{}).Install(otherOpts, localDevMarketplacePlan(t, "same-id"), ExtensionInstallOptions{TrustConsent: true})
	if err != nil || !res.Listing.Extensions[0].Installed {
		t.Fatalf("install: %+v %v", res, err)
	}
	if err := os.MkdirAll(filepath.Join(home, extensionDirName), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(otherHome, extensionDirName, "same-id"), filepath.Join(home, extensionDirName, "SAME-ID")); err != nil {
		t.Fatal(err)
	}
	registryBefore, err := os.ReadFile(filepath.Join(home, localRegistryFileName))
	if err != nil {
		t.Fatal(err)
	}
	state, err := wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.EnsurePlugin("same-id", true); err != nil {
		t.Fatal(err)
	}
	cred := wscred.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if _, err := cred.SetExtensionPluginConfigSecret("same-id", "token", wscred.NewSecret("marketplace-secret")); err != nil {
		t.Fatal(err)
	}
	s.CredStore = cred
	if err := s.Uninstall(opts, "same-id"); err != nil {
		t.Fatal(err)
	}
	state, err = wsext.OpenStateStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := state.Get("same-id"); err != nil || found {
		t.Fatalf("case-folded uninstall kept state: %v %v", found, err)
	}
	if secrets, err := cred.ExtensionPluginConfigSecrets("same-id"); err != nil || len(secrets) != 0 {
		t.Fatalf("case-folded uninstall kept credentials: %v", err)
	}

	registryAfter, err := os.ReadFile(filepath.Join(home, localRegistryFileName))
	if err != nil || !bytes.Equal(registryBefore, registryAfter) {
		t.Fatal("directory uninstall changed shadowed registry")
	}
	if _, err := os.Stat(filepath.Join(home, extensionDirName, "SAME-ID")); !os.IsNotExist(err) {
		t.Fatalf("directory remains: %v", err)
	}
	if scan := s.scanAll(opts); len(scan.Installed) != 1 || !scan.Installed[0].LocalDev || len(scan.ShadowedLocal) != 0 {
		t.Fatalf("local registration not restored: %+v", scan)
	}
	// Local-only uninstall must never enter any filesystem mutation path for the source.
	s.rename = func(string, string) error { t.Fatal("local uninstall called rename"); return nil }
	s.removeAll = func(string) error { t.Fatal("local uninstall called removeTree"); return nil }
	before := localDevSourceSnapshot(t, dir)
	if err := s.Uninstall(opts, "same-id"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, localDevSourceSnapshot(t, dir)) {
		t.Fatal("local uninstall changed source")
	}
}

func TestExtensionLocalDevBeforeStartLoadsRegistryOnce(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "pre-scan")
	ext := registerLocalDevFixture(t, &ExtensionStore{}, opts, dir)
	fresh := &ExtensionStore{}
	if next, err := fresh.RefreshLocalSpecForStart(opts, ToExtensionPluginSpec(ext)); err != nil || !next.TrustConsentValid {
		t.Fatalf("pre-scan refresh: %+v %v", next, err)
	}
	if err := os.Remove(filepath.Join(dir, extensionManifestName)); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.RefreshLocalSpecForStart(opts, ToExtensionPluginSpec(ext)); !errors.Is(err, wsext.ErrPluginSpecInvalid) || strings.Count(err.Error(), wsext.ErrPluginSpecInvalid.Error()) != 1 {
		t.Fatalf("invalid-source wrapping: %v", err)
	}
	market := &ExtensionStore{}
	spec := wsext.PluginSpec{ID: "market", Dir: "managed"}
	if _, err := market.RefreshLocalSpecForStart(opts, spec); err != nil {
		t.Fatal(err)
	}
	localRegistryWrite(t, filepath.Join(home, localRegistryFileName), []byte("invalid"))
	if _, err := market.RefreshLocalSpecForStart(opts, spec); err != nil {
		t.Fatalf("marketplace start reread cached registry: %v", err)
	}
}
