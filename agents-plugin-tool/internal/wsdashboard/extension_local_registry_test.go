package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func localRegistryWrite(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func localRegistryFixture(t *testing.T, id string) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	raw := []byte(fmt.Sprintf(`{"id":%q,"name":"Local test","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"src/adapter.py"}`, id))
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
	localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte("# source"))
	return dir, raw
}
func localRegistryStatus(t *testing.T, err error, status int) {
	t.Helper()
	var e *companionInstallError
	if !errors.As(err, &e) || e.status != status {
		t.Fatalf("got %v; want status %d", err, status)
	}
}
func TestExtensionLocalRegistryLifecycle(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, raw := localRegistryFixture(t, "local-test")
	s := &ExtensionStore{}
	inspected, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(home, "extensions-local.json")
	if _, err = os.Stat(registry); !os.IsNotExist(err) {
		t.Fatalf("inspect created registry: %v", err)
	}
	installed, exists, err := s.RegisterLocal(opts, dir, true, inspected.ManifestSHA256)
	if err != nil || exists || !installed.LocalDev {
		t.Fatalf("register: %+v %v %v", installed, exists, err)
	}
	if !ToExtensionPluginSpec(installed).TrustConsentValid {
		t.Fatal("consent not valid")
	}
	if _, err = os.Stat(filepath.Join(dir, ".ws-install.json")); !os.IsNotExist(err) {
		t.Fatal("source receipt written")
	}
	_, exists, err = s.RegisterLocal(opts, dir, true, inspected.ManifestSHA256)
	if err != nil || !exists {
		t.Fatalf("reregister %v %v", exists, err)
	}
	// Unregister never reads the developer source; malformed manifests remain removable.
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), []byte("broken"))
	shadowed, err := s.UnregisterLocal(opts, "local-test")
	if err != nil || shadowed {
		t.Fatalf("unregister %v %v", shadowed, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "src", "adapter.py"))
	if err != nil || string(got) != "# source" {
		t.Fatalf("source changed: %q %v", got, err)
	}
	_ = raw
	_, err = s.UnregisterLocal(opts, "local-test")
	localRegistryStatus(t, err, 404)
}
func TestExtensionLocalRegistryConsentAndLiveRefresh(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, raw := localRegistryFixture(t, "live-test")
	s := &ExtensionStore{}
	inspected, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.RegisterLocal(opts, dir, false, inspected.ManifestSHA256)
	localRegistryStatus(t, err, 400)
	for _, hash := range []string{"", "abc", strings.Repeat("g", 64), strings.Repeat("A", 64)} {
		_, _, err = s.RegisterLocal(opts, dir, true, hash)
		localRegistryStatus(t, err, 400)
	}
	_, _, err = s.RegisterLocal(opts, dir, true, strings.Repeat("0", 64))
	localRegistryStatus(t, err, 409)
	if _, err = os.Stat(filepath.Join(home, "extensions-local.json")); !os.IsNotExist(err) {
		t.Fatal("failed registration wrote registry")
	}
	installed, _, err := s.RegisterLocal(opts, dir, true, inspected.ManifestSHA256)
	if err != nil {
		t.Fatal(err)
	}
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), bytes.ReplaceAll(raw, []byte("1.0.0"), []byte("1.1.0")))
	m, spec, err := s.RefreshLocalSpec(opts, installed.ID)
	if err != nil || m.Version != "1.1.0" || !spec.TrustConsentValid {
		t.Fatalf("nonexecution refresh %+v %+v %v", m, spec, err)
	}
	localRegistryWrite(t, filepath.Join(dir, "src", "other.py"), []byte("# new"))
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), bytes.ReplaceAll(raw, []byte("src/adapter.py"), []byte("src/other.py")))
	_, spec, err = s.RefreshLocalSpec(opts, installed.ID)
	if err != nil || spec.TrustConsentValid {
		t.Fatalf("execution drift %+v %v", spec, err)
	}
	if err = os.Remove(filepath.Join(dir, extensionManifestName)); err != nil {
		t.Fatal(err)
	}
	_, err = s.RefreshLocalSpecForStart(opts, ToExtensionPluginSpec(installed))
	if !errors.Is(err, wsext.ErrPluginSpecInvalid) {
		t.Fatalf("missing source: %v", err)
	}
	if _, err = s.UnregisterLocal(opts, installed.ID); err != nil {
		t.Fatal(err)
	}
}
func TestExtensionLocalRegistryPathValidation(t *testing.T) {
	opts, _ := extensionTestOpts(t)
	paths, err := extensionPaths(opts)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := localRegistryFixture(t, "path-test")
	for _, bad := range []string{"", " \t ", "relative", "file:///tmp/foo", "https://example.com", "http://example.com", "a\x00b", filepath.Join(dir, "missing"), "//server/share", `\server\share`, dir + "\n", string([]byte{255}), strings.Repeat("a", 4097)} {
		if _, err = normalizeLocalExtensionDir(bad, paths); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{paths.extensions, paths.staging, filepath.Join(paths.extensions, "nested"), filepath.Join(paths.staging, "nested")} {
		if err = os.MkdirAll(bad, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err = normalizeLocalExtensionDir(bad, paths); err == nil {
			t.Errorf("accepted managed path %q", bad)
		}
	}
	if _, err = normalizeLocalExtensionDir(filepath.Join(dir, "src", "adapter.py"), paths); err == nil {
		t.Fatal("accepted regular source file")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err = os.Symlink(dir, alias); err != nil {
		t.Logf("symlink unavailable: %v", err)
		return
	}
	got, err := normalizeLocalExtensionDir(alias, paths)
	want, _ := filepath.EvalSymlinks(dir)
	if err != nil || got != want {
		t.Fatalf("canonical %q want %q: %v", got, want, err)
	}
}
func TestExtensionLocalRegistryRawRetentionReloadAndSchema(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "raw-test")
	s := &ExtensionStore{}
	out, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RegisterLocal(opts, dir, true, out.ManifestSHA256); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "extensions-local.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	_ = json.Unmarshal(raw, &top)
	var entries map[string]json.RawMessage
	_ = json.Unmarshal(top["extensions"], &entries)
	var entry map[string]json.RawMessage
	_ = json.Unmarshal(entries["raw-test"], &entry)
	entry["future_entry"] = json.RawMessage(`{"value":42}`)
	entries["raw-test"], _ = json.Marshal(entry)
	top["future_top"] = json.RawMessage(`[1,2,3]`)
	top["extensions"], _ = json.Marshal(entries)
	raw, _ = json.Marshal(top)
	localRegistryWrite(t, path, raw)
	// A loaded snapshot is memory-only; registration reloads external edits first.
	paths, _ := extensionPaths(opts)
	s.mu.Lock()
	cached, e := s.loadLocalRegistryLocked(paths, false)
	s.mu.Unlock()
	if e != nil || cached.top["future_top"] != nil {
		t.Fatalf("cache reread disk: %v", e)
	}
	if _, _, err = s.RegisterLocal(opts, dir, true, out.ManifestSHA256); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if !bytes.Contains(raw, []byte("future_top")) || !bytes.Contains(raw, []byte("future_entry")) {
		t.Fatalf("unknown fields lost: %s", raw)
	}
	_ = json.Unmarshal(raw, &top)
	top["schema_version"] = json.RawMessage("2")
	raw, _ = json.Marshal(top)
	localRegistryWrite(t, path, raw)
	_, _, err = s.RegisterLocal(opts, dir, true, out.ManifestSHA256)
	if !errors.Is(err, ErrLocalRegistryNewerSchema) {
		t.Fatalf("future write: %v", err)
	}
	localRegistryStatus(t, err, 409)
	_, err = s.UnregisterLocal(opts, "raw-test")
	if !errors.Is(err, ErrLocalRegistryNewerSchema) {
		t.Fatalf("future delete: %v", err)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, raw) {
		t.Fatal("newer schema overwritten")
	}
	temps, _ := filepath.Glob(filepath.Join(home, ".extensions-local-*.tmp"))
	if len(temps) != 0 {
		t.Fatalf("temporary files leaked: %v", temps)
	}
}
func TestExtensionLocalRegistryCollisionCapAndShadowUnregister(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "collision-test")
	s := &ExtensionStore{}
	out, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	installed, _, err := s.RegisterLocal(opts, dir, true, out.ManifestSHA256)
	if err != nil {
		t.Fatal(err)
	}
	authoritative := filepath.Join(home, "extensions", "COLLISION-TEST")
	localRegistryWrite(t, filepath.Join(authoritative, "keep"), []byte("marketplace"))
	_, err = s.InspectLocal(opts, dir)
	localRegistryStatus(t, err, 409)
	_, _, err = s.RegisterLocal(opts, dir, true, out.ManifestSHA256)
	localRegistryStatus(t, err, 409)
	shadowed, err := s.UnregisterLocal(opts, installed.ID)
	if err != nil || !shadowed {
		t.Fatalf("shadow unregister: %v %v", shadowed, err)
	}
	if got, err := os.ReadFile(filepath.Join(authoritative, "keep")); err != nil || string(got) != "marketplace" {
		t.Fatalf("authoritative directory modified: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dir, extensionManifestName)); err != nil {
		t.Fatal(err)
	}
	// Existing directories, including malformed hand-placed extensions, consume the cap.
	for i := 0; i < extensionMaxInstalled; i++ {
		if err = os.MkdirAll(filepath.Join(home, "extensions", fmt.Sprintf("extension-%02d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := localRegistryFixture(t, "over-cap")
	_, err = s.InspectLocal(opts, other)
	localRegistryStatus(t, err, 409)
}
func TestExtensionLocalRegistryPinnedReadBudget(t *testing.T) {
	dir, _ := localRegistryFixture(t, "pinned-test")
	for _, name := range []string{".git", ".venv", "node_modules"} {
		localRegistryWrite(t, filepath.Join(dir, name, "ignored"), []byte("unrelated"))
	}
	var opened []string
	open := func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		opened = append(opened, name)
		return openCompanionPackEntry(parent, name, directory)
	}
	m, hash, err := inspectLocalExtensionDir(open, dir, "")
	if err != nil || m.ID != "pinned-test" || len(hash) != 64 {
		t.Fatalf("inspect: %+v %s %v", m, hash, err)
	}
	want := []string{dir, extensionManifestName, "src", "adapter.py"}
	if fmt.Sprint(opened) != fmt.Sprint(want) {
		t.Fatalf("opens %v want %v", opened, want)
	}
	// Marketplace specs and stale local paths bypass file access, even with invalid opts.
	opts, _ := extensionTestOpts(t)
	s := &ExtensionStore{open: func(companionPackFile, string, bool) (companionPackFile, error) {
		t.Fatal("unexpected file open")
		return nil, nil
	}}
	original := wsext.PluginSpec{ID: "marketplace", Dir: "missing"}
	got, err := s.RefreshLocalSpecForStart(opts, original)
	if err != nil || got.ID != original.ID || s.localReg != nil {
		t.Fatalf("nonlocal refresh: %+v %v", got, err)
	}
	s.localReg = &localExtensionRegistry{entries: map[string]json.RawMessage{"marketplace": json.RawMessage(`{"id":"marketplace","source_dir":"different"}`)}}
	if _, err = s.RefreshLocalSpecForStart(opts, original); err != nil {
		t.Fatal(err)
	}
}
func TestExtensionLocalRegistryPinnedReferences(t *testing.T) {
	for _, kind := range []string{"manifest", "entrypoint", "exec", "panel", "segment"} {
		t.Run(kind, func(t *testing.T) {
			dir, raw := localRegistryFixture(t, "reference-test")
			outside := t.TempDir()
			target := filepath.Join(outside, "target")
			localRegistryWrite(t, target, []byte("outside"))
			var link string
			switch kind {
			case "manifest":
				localRegistryWrite(t, target, raw)
				link = filepath.Join(dir, extensionManifestName)
			case "entrypoint":
				link = filepath.Join(dir, "src", "adapter.py")
			case "segment":
				if err := os.RemoveAll(filepath.Join(dir, "src")); err != nil {
					t.Fatal(err)
				}
				target = outside
				link = filepath.Join(dir, "src")
			case "exec":
				raw = []byte(`{"id":"reference-test","name":"Exec","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":["bin/adapter"]}`)
				localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
				if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(dir, "bin", "adapter")
			case "panel":
				raw = bytes.Replace(raw, []byte(`"entrypoint":"src/adapter.py"`), []byte(`"entrypoint":"src/adapter.py","ui_panels":[{"id":"panel","title":"Panel","entry":"panel.html"}]`), 1)
				localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
				link = filepath.Join(dir, "panel.html")
			}
			_ = os.Remove(link)
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if _, _, err := inspectLocalExtensionDir(nil, dir, ""); err == nil {
				t.Fatalf("accepted symlink %s", kind)
			}
		})
	}
}
func TestExtensionLocalRegistryManifestFailures(t *testing.T) {
	for _, kind := range []string{"oversized", "malformed", "missing-entry", "wrong-id", "directory-entry"} {
		t.Run(kind, func(t *testing.T) {
			dir, _ := localRegistryFixture(t, "failure-test")
			expected := ""
			switch kind {
			case "oversized":
				localRegistryWrite(t, filepath.Join(dir, extensionManifestName), bytes.Repeat([]byte(" "), extensionManifestCap+1))
			case "malformed":
				localRegistryWrite(t, filepath.Join(dir, extensionManifestName), []byte("{}"))
			case "missing-entry":
				if err := os.Remove(filepath.Join(dir, "src", "adapter.py")); err != nil {
					t.Fatal(err)
				}
			case "wrong-id":
				expected = "different-id"
			case "directory-entry":
				if err := os.Remove(filepath.Join(dir, "src", "adapter.py")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(dir, "src", "adapter.py"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := inspectLocalExtensionDir(nil, dir, expected); err == nil {
				t.Fatal("accepted invalid manifest/reference")
			}
		})
	}
}
func TestExtensionLocalRegistryExecPanelsAndMixedCap(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "exec-local")
	raw := []byte(`{"id":"exec-local","name":"Exec local","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":["bin/run","--test"],"ui_panels":[{"id":"main","title":"Main","entry":"ui/index.html"}]}`)
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
	localRegistryWrite(t, filepath.Join(dir, "bin", "run"), []byte("executable"))
	localRegistryWrite(t, filepath.Join(dir, "ui", "index.html"), []byte("panel"))
	s := &ExtensionStore{}
	out, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RegisterLocal(opts, dir, true, out.ManifestSHA256); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < extensionMaxInstalled-1; i++ {
		if err = os.MkdirAll(filepath.Join(home, "extensions", fmt.Sprintf("mixed-%02d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Updating an existing registration at capacity does not consume another slot.
	if _, already, err := s.RegisterLocal(opts, dir, true, out.ManifestSHA256); err != nil || !already {
		t.Fatalf("update at cap: %v %v", already, err)
	}
	another, _ := localRegistryFixture(t, "mixed-overflow")
	_, err = s.InspectLocal(opts, another)
	localRegistryStatus(t, err, 409)
	if err = os.Remove(filepath.Join(dir, "ui", "index.html")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = inspectLocalExtensionDir(nil, dir, ""); err == nil {
		t.Fatal("missing panel accepted")
	}
	// Removal remains possible after the entire working tree disappears.
	if err = os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UnregisterLocal(opts, "exec-local"); err != nil {
		t.Fatal(err)
	}
}

func TestExtensionLocalRegistryUnrelatedRepoDirectories(t *testing.T) {
	opts, _ := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "repo-test")
	for _, name := range []string{".git", ".venv", "node_modules"} {
		localRegistryWrite(t, filepath.Join(dir, name, "keep"), []byte("unrelated"))
	}
	if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, ".venv", "broken")); err != nil {
		t.Logf("symlink unavailable: %v", err)
	}
	s := &ExtensionStore{}
	inspected, err := s.InspectLocal(opts, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RegisterLocal(opts, dir, true, inspected.ManifestSHA256); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UnregisterLocal(opts, "../invalid"); err == nil {
		t.Fatal("invalid ID accepted")
	} else {
		localRegistryStatus(t, err, 400)
	}
	spec := wsext.PluginSpec{ID: inspected.Manifest.ID, Dir: inspected.Path}
	if err = os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RefreshLocalSpec(opts, spec.ID); !errors.Is(err, wsext.ErrPluginSpecInvalid) {
		t.Fatalf("refresh deleted source: %v", err)
	}
	if _, err = s.RefreshLocalSpecForStart(opts, spec); !errors.Is(err, wsext.ErrPluginSpecInvalid) {
		t.Fatalf("start deleted source: %v", err)
	}
}
