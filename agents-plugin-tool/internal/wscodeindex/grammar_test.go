package wscodeindex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

const grammarModulePath = "github.com/odvcencio/gotreesitter"

// pinnedGrammarModule returns the pinned module's directory and version from
// the local module cache; the tests never download.
func pinnedGrammarModule(t *testing.T) (string, string) {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}\t{{.Version}}", grammarModulePath).Output()
	if err != nil {
		t.Fatalf("go list -m %s: %v", grammarModulePath, err)
	}
	dir, version, ok := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if !ok || dir == "" {
		t.Fatalf("go list -m %s returned %q", grammarModulePath, out)
	}
	return dir, version
}

func pinnedGrammarBlob(t *testing.T, moduleDir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(moduleDir, "grammars", "grammar_blobs", name+".bin"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func embeddedGrammarSums(t *testing.T) grammarSums {
	t.Helper()
	sums, err := parseGrammarSums(grammarSumsFile)
	if err != nil {
		t.Fatal(err)
	}
	return sums
}

func parseClean(t *testing.T, lang *gotreesitter.Language, src string) {
	t.Helper()
	tree, err := gotreesitter.NewParser(lang).Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	if root := tree.RootNode(); root == nil || root.HasError() {
		t.Fatalf("parse of %q has errors", src)
	}
}

func TestGrammarPackSumsMatchPinnedModule(t *testing.T) {
	moduleDir, version := pinnedGrammarModule(t)
	if version != grammarModuleVersion {
		t.Fatalf("go.mod pins %s %s, generated sums are for %s; rerun scripts/grammarpack -embed", grammarModulePath, version, grammarModuleVersion)
	}
	sums := embeddedGrammarSums(t)
	// scripts/grammarpack pins the exact selection and pack digest byte for
	// byte; here the embedded set must be the Core98 selection.
	if len(sums.blobs) != grammarPackCount {
		t.Fatalf("SHA256SUMS lists %d grammars, want %d", len(sums.blobs), grammarPackCount)
	}
	for _, name := range excludedGrammarNames {
		if _, ok := sums.blobs[name]; ok {
			t.Errorf("SHA256SUMS lists excluded grammar %s", name)
		}
	}
	for name, want := range sums.blobs {
		if got := sha256.Sum256(pinnedGrammarBlob(t, moduleDir, name)); got != want {
			t.Errorf("%s.bin digest %s differs from SHA256SUMS", name, hex.EncodeToString(got[:]))
		}
	}
	// The pack's LICENSE is the module license and its THIRD_PARTY_NOTICES is
	// the committed sibling, byte for byte; scripts/grammarpack pins README.
	if len(sums.files) != len(grammarAttributionFiles) {
		t.Fatalf("SHA256SUMS lists %d attribution files, want %d", len(sums.files), len(grammarAttributionFiles))
	}
	for name, data := range pinnedAttribution(t, moduleDir) {
		if got := sha256.Sum256(data); got != sums.files[name] {
			t.Errorf("%s digest %s differs from SHA256SUMS", name, hex.EncodeToString(got[:]))
		}
	}
	if !strings.HasPrefix(grammarReleaseURL, "https://") || !strings.HasSuffix(grammarReleaseURL, "/grammar-assets-gotreesitter-v0.59.0/gotreesitter-core98-v0.59.0.tar.gz") {
		t.Fatalf("release URL %q does not name the pinned asset", grammarReleaseURL)
	}
}

func TestGrammarPackNameDetection(t *testing.T) {
	sums := embeddedGrammarSums(t)
	cases := map[string]string{
		"a/b/main.go":        "go",
		`c:\x\mod.ts`:        "typescript",
		"web/app.tsx":        "tsx",
		"lib/index.mjs":      "javascript",
		"tool.py":            "python",
		"Makefile":           "make",
		"go.mod":             "gomod",
		"include/x.h":        "cpp",
		"include/X.H":        "cpp",
		"src/x.c":            "c",
		"Caddyfile":          "",
		"site.caddyfile":     "",
		"prog.dis":           "",
		"core.dump":          "",
		"notes.unknownext":   "",
		".gitignore-nomatch": "",
		"noext":              "",
	}
	for p, want := range cases {
		if got := grammarName(p); got != want {
			t.Errorf("grammarName(%q) = %q, want %q", p, got, want)
		}
	}
	for _, table := range []map[string]string{grammarFilenames, grammarExtensions, grammarLinguistExtensions} {
		for key, name := range table {
			if _, ok := sums.blobs[name]; !ok {
				t.Errorf("detection key %q maps to %q outside Core98", key, name)
			}
		}
	}
}

func TestGrammarPackLocalDirOverride(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "python.bin"), pinnedGrammarBlob(t, moduleDir, "python"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "javascript.bin"), []byte("not a grammar"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := newGrammarLoader()
	defer l.close()
	// Keep the production loader off the network: no path here may download.
	rt := &refusingTransport{}
	l.client = httpsOnlyClient(&http.Client{Transport: rt})
	ctx := context.Background()
	opts := Options{LocalDir: local, CacheRoot: t.TempDir()}

	lang, status, err := l.language(ctx, opts, "python")
	if err != nil || status != "" || lang == nil {
		t.Fatalf("python from local dir: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	parseClean(t, lang, "def f(x):\n    if x:\n        return 1\n    return 2\n")
	if again, _, _ := l.language(ctx, opts, "python"); again != lang {
		t.Fatal("second lookup did not reuse the cached language")
	}

	lang, status, err = l.language(ctx, opts, "javascript")
	if lang != nil || status != grammarPartial || !errors.Is(err, errGrammarDigest) {
		t.Fatalf("tampered local blob: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	if notes := l.grammarNotes(opts); len(notes) != 1 || !strings.Contains(notes[0], "javascript") {
		t.Fatalf("notes = %q", notes)
	}
	l.mu.Lock()
	fetches := len(l.fetches)
	l.mu.Unlock()
	if fetches != 0 || rt.calls.Load() != 0 {
		t.Fatal("a local digest mismatch must not fall through to a download")
	}

	if _, status, err = l.language(ctx, Options{Disabled: true, LocalDir: local}, "python"); status != grammarOffline || !errors.Is(err, errGrammarDisabled) {
		t.Fatalf("disabled: status=%q err=%v", status, err)
	}
}

// pinnedAttribution returns the attribution files whose bytes live outside
// the pack: the module LICENSE and the committed THIRD_PARTY_NOTICES.
func pinnedAttribution(t *testing.T, moduleDir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for name, path := range map[string]string{
		"LICENSE":             filepath.Join(moduleDir, "LICENSE"),
		"THIRD_PARTY_NOTICES": "THIRD_PARTY_NOTICES",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = data
	}
	return out
}

// buildTestGrammarPack writes a flat tar.gz of the pinned Core98 blobs and
// attribution files, with a stand-in README whose digest it records in sums.
func buildTestGrammarPack(t *testing.T, moduleDir string, sums *grammarSums) ([]byte, map[string][]byte) {
	t.Helper()
	files := pinnedAttribution(t, moduleDir)
	files["README"] = []byte("test README\n")
	sums.files = maps.Clone(sums.files)
	sums.files["README"] = sha256.Sum256(files["README"])
	names := slices.Clone(grammarAttributionFiles)
	blobs := make([]string, 0, len(sums.blobs))
	for name := range sums.blobs {
		blobs = append(blobs, name+".bin")
	}
	sort.Strings(blobs)
	names = append(names, blobs...)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		data := files[name]
		if blob, ok := strings.CutSuffix(name, ".bin"); ok {
			data = pinnedGrammarBlob(t, moduleDir, blob)
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), files
}

func TestGrammarPackInstallOverTLS(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	sums := embeddedGrammarSums(t)
	archive, files := buildTestGrammarPack(t, moduleDir, &sums)
	sums.pack = sha256.Sum256(archive)
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	l := newGrammarLoaderWith(sums, nil, srv.Client(), srv.URL+"/pack.tar.gz")
	defer l.close()
	cacheRoot := t.TempDir()
	opts := Options{CacheRoot: cacheRoot}
	ctx := context.Background()

	lang, status, err := l.language(ctx, opts, "go")
	if lang != nil || status != grammarDownloading || !errors.Is(err, errGrammarDownloading) {
		t.Fatalf("cold lookup: lang=%v status=%q err=%v", lang != nil, status, err)
	}
	var lastErr error
	wstestutil.Wait(t, "grammar pack published", func() (bool, string) {
		lang, status, lastErr = l.language(ctx, opts, "go")
		return lang != nil, status
	})
	if status != "" || lastErr != nil {
		t.Fatalf("ready lookup: status=%q err=%v", status, lastErr)
	}
	parseClean(t, lang, "package p\n\nfunc F() int { return 1 }\n")
	if n := requests.Load(); n != 1 {
		t.Fatalf("pack requested %d times, want 1", n)
	}
	entries, err := os.ReadDir(grammarCacheDir(cacheRoot))
	if err != nil || len(entries) != len(sums.blobs)+len(grammarAttributionFiles) {
		t.Fatalf("published dir has %d entries (err %v), want %d", len(entries), err, len(sums.blobs)+len(grammarAttributionFiles))
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(grammarCacheDir(cacheRoot), name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("published %s differs from the pack entry (err %v)", name, err)
		}
	}
	siblings, err := os.ReadDir(filepath.Dir(grammarCacheDir(cacheRoot)))
	if err != nil || len(siblings) != 1 {
		t.Fatalf("grammars dir keeps temporary entries: %v (err %v)", siblings, err)
	}
}

// grammarPackCount is the size of the Core98 selection: the module's
// upstream core100 list minus excludedGrammarNames, with no backfill.
const grammarPackCount = 98

// excludedGrammarNames are the GPL-3.0 grammars scripts/grammarpack drops.
var excludedGrammarNames = []string{"caddy", "disassembly"}

// forbiddenScannerNames must never be registered: the excluded GPL-3.0
// grammars and nim, whose runtime scanner is an MPL-2.0 port.
var forbiddenScannerNames = []string{"caddy", "disassembly", "nim"}

// TestGrammarScannerRegistrationSelectedOnly checks that the lean import
// registers exactly the generated selected scanners and nothing else.
func TestGrammarScannerRegistrationSelectedOnly(t *testing.T) {
	sums := embeddedGrammarSums(t)
	if len(grammarScannerNames) == 0 {
		t.Fatal("no scanner registrations generated; the guard would be vacuous")
	}
	for _, name := range []string{"python", "typescript", "tsx", "javascript"} {
		if !slices.Contains(grammarScannerNames, name) {
			t.Errorf("generated registrations miss %s", name)
		}
	}
	if !slices.IsSorted(grammarScannerNames) || len(slices.Compact(slices.Clone(grammarScannerNames))) != len(grammarScannerNames) {
		t.Error("grammarScannerNames is not sorted and unique")
	}
	for _, name := range grammarScannerNames {
		if _, ok := sums.blobs[name]; !ok {
			t.Errorf("scanner registered for %s, which is not in the Core98 pack", name)
		}
		if grammarruntime.LookupExternalScanner(name) == nil {
			t.Errorf("no external scanner registered for %s", name)
		}
	}
	for _, name := range forbiddenScannerNames {
		if slices.Contains(grammarScannerNames, name) {
			t.Errorf("generated registrations include forbidden %s", name)
		}
		if grammarruntime.LookupExternalScanner(name) != nil {
			t.Errorf("external scanner registered for forbidden %s", name)
		}
	}
}

// TestGrammarScannerRegistrationSourceGuard keeps every runtime scanner
// registration in the generated file and limits that file to one direct
// Register<X>Support call per listed grammar, in list order.
func TestGrammarScannerRegistrationSourceGuard(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]bool{"RegisterBuiltinScanners": true, "RegisterExternalScanner": true, "RegisterExternalLexStates": true}
	for _, name := range forbiddenScannerNames {
		forbidden[runtimeSupportFunc(name)] = true
	}
	var generated []string
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "grammarruntime" {
				return true
			}
			name := sel.Sel.Name
			switch {
			case forbidden[name]:
				t.Errorf("%s references grammarruntime.%s", file, name)
			case strings.HasPrefix(name, "Register") && strings.HasSuffix(name, "Support"):
				if file != "grammar_scanners_gen.go" {
					t.Errorf("%s registers grammarruntime.%s outside the generated file", file, name)
				}
				generated = append(generated, name)
			}
			return true
		})
	}
	want := make([]string, len(grammarScannerNames))
	for i, name := range grammarScannerNames {
		want[i] = runtimeSupportFunc(name)
	}
	if !slices.Equal(generated, want) {
		t.Fatalf("scanner registrations = %v, want %v", generated, want)
	}
}

// runtimeSupportFunc names the runtime's per-grammar registration function.
func runtimeSupportFunc(name string) string {
	return "Register" + strings.ToUpper(name[:1]) + name[1:] + "Support"
}

// grammarRuntimePath is the local runtime module scripts/grammarpack generates
// from the selected part of the upstream grammars/runtime package.
const grammarRuntimePath = grammarModulePath + "/grammars/wsruntime"

// TestGrammarPackLeanImports keeps the aggregate grammar catalog, which embeds
// every blob, and the upstream grammars/runtime package, which compiles every
// scanner including the copyleft ports, out of the dependency graphs of this
// package, its tests, and ws-mcp. They link only the local runtime module,
// whose committed copy must compile every file without tags, carry the module
// license and provenance, and hold no forbidden scanner or non-MIT file;
// scripts/grammarpack pins it to the generator byte for byte.
func TestGrammarPackLeanImports(t *testing.T) {
	for _, target := range [][]string{{"-test", "."}, {filepath.Join("..", "..", "cmd", "ws-mcp")}} {
		out, err := exec.Command("go", append([]string{"list", "-deps"}, target...)...).Output()
		if err != nil {
			t.Fatalf("go list -deps %v: %v", target, err)
		}
		deps := map[string]bool{}
		for _, line := range strings.Split(string(out), "\n") {
			dep, _, _ := strings.Cut(strings.TrimSpace(line), " ")
			deps[dep] = true
		}
		if deps[grammarModulePath+"/grammars"] {
			t.Errorf("%v imports the aggregate grammars package", target)
		}
		for dep := range deps {
			if strings.HasPrefix(dep, grammarModulePath+"/grammars/") && dep != grammarRuntimePath &&
				!strings.HasPrefix(dep, grammarModulePath+"/grammars/internal/") {
				t.Errorf("%v imports grammar package %s", target, dep)
			}
		}
		if !deps[grammarRuntimePath] {
			t.Fatalf("%v does not use %s; the guard would be vacuous", target, grammarRuntimePath)
		}
	}

	out, err := exec.Command("go", "list", "-f",
		"{{.Module.Replace.Path}}\t{{.Dir}}\t{{len .IgnoredGoFiles}}\t{{len .TestGoFiles}}\t{{len .XTestGoFiles}}", grammarRuntimePath).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", grammarRuntimePath, err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), "\t")
	if len(fields) != 5 || fields[0] != "./third_party/gotreesitter-runtime" {
		t.Fatalf("%s is not replaced by the committed module: %q", grammarRuntimePath, out)
	}
	if fields[2] != "0" || fields[3] != "0" || fields[4] != "0" {
		t.Errorf("%s has files a build without tags ignores, or tests: %q", grammarRuntimePath, out)
	}
	dir := fields[1]
	for _, name := range []string{"LICENSE", "PROVENANCE"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Errorf("runtime module lacks %s: %v", name, err)
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("runtime module Go files: %v %v", files, err)
	}
	spdx := regexp.MustCompile(`SPDX-License-Identifier:\s*(\S+)`)
	for _, file := range files {
		base := filepath.Base(file)
		for _, name := range forbiddenScannerNames {
			if strings.HasPrefix(base, name+"_") {
				t.Errorf("runtime module carries %s of forbidden grammar %s", base, name)
			}
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range spdx.FindAllSubmatch(data, -1) {
			if string(m[1]) != "MIT" {
				t.Errorf("runtime module file %s is licensed %s", base, m[1])
			}
		}
	}
}
