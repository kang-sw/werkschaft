package main

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Expected composition of the committed runtime module for the Core98 pack.
const (
	wantRuntimeGoFiles  = 293
	wantRuntimeLexFiles = 89
	wantRuntimeLexBytes = 161884
)

// wantRewrittenRuntime are the upstream files that build only under
// -tags grammar_subset and so carry their //go:build line in a block comment.
var wantRewrittenRuntime = []string{
	"token_source_factory_subset_init.go",
	"z_subset_token_source_factory_authzed.go",
	"z_subset_token_source_factory_c_family.go",
	"z_subset_token_source_factory_java.go",
}

func committedRuntimeDir() string {
	return filepath.Join("..", "..", filepath.FromSlash(runtimeModuleDir))
}

func hasRuntimeFile(m *runtimeModule, rel string) bool {
	_, ok := m.files[rel]
	return ok
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func corePack(t *testing.T) (string, *pack) {
	t.Helper()
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	p, err := buildPack(dir, version, excludedGrammars)
	if err != nil {
		t.Fatal(err)
	}
	return dir, p
}

// TestGrammarRuntimeModuleCommitted pins the committed runtime module to the
// generator byte for byte and checks what it holds: only selected MIT runtime
// code, byte-identical except for the documented constraint wrap, with the
// module license and provenance.
func TestGrammarRuntimeModuleCommitted(t *testing.T) {
	dir, p := corePack(t)
	if err := verifyRuntimeModule(committedRuntimeDir(), p.runtime); err != nil {
		t.Fatal(err)
	}
	upstream := filepath.Join(dir, filepath.FromSlash(runtimeUpstreamDir))
	var goFiles, lexFiles, rewritten []string
	lexBytes := 0
	for _, c := range p.runtime.copies {
		orig, err := os.ReadFile(filepath.Join(upstream, filepath.FromSlash(c.path)))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case strings.HasSuffix(c.path, ".lexx"):
			lexFiles = append(lexFiles, c.path)
			lexBytes += len(c.data)
			if !bytes.Equal(c.data, orig) {
				t.Errorf("%s is not byte-identical to upstream", c.path)
			}
		case c.header != "":
			rewritten = append(rewritten, c.path)
			want := bytes.Replace(orig, []byte(c.header+"\n"), []byte("/* "+c.header+" */\n"), 1)
			if !bytes.Equal(c.data, want) || bytes.Equal(c.data, orig) || !bytes.HasPrefix(c.data, []byte("/* //go:build ")) {
				t.Errorf("%s is not upstream with only its //go:build line wrapped", c.path)
			}
			goFiles = append(goFiles, c.path)
		default:
			goFiles = append(goFiles, c.path)
			if !bytes.Equal(c.data, orig) {
				t.Errorf("%s is not byte-identical to upstream", c.path)
			}
		}
		if strings.HasSuffix(c.path, "_test.go") || strings.HasSuffix(c.path, ".bin") || strings.Contains(c.path, "testdata") {
			t.Errorf("runtime module copies %s", c.path)
		}
		for _, name := range forbiddenScanners {
			if strings.HasPrefix(c.path, name+"_") || strings.HasPrefix(c.path, runtimeLexDir+"/"+name+".") ||
				bytes.Contains(c.data, []byte("func "+runtimeSupportName(name)+"(")) {
				t.Errorf("runtime module carries %s of forbidden grammar %s", c.path, name)
			}
		}
	}
	if len(goFiles) != wantRuntimeGoFiles || len(lexFiles) != wantRuntimeLexFiles || lexBytes != wantRuntimeLexBytes {
		t.Errorf("runtime module has %d Go files and %d tables of %d bytes, want %d, %d, %d",
			len(goFiles), len(lexFiles), lexBytes, wantRuntimeGoFiles, wantRuntimeLexFiles, wantRuntimeLexBytes)
	}
	if !slices.Equal(rewritten, wantRewrittenRuntime) {
		t.Errorf("rewritten files = %v, want %v", rewritten, wantRewrittenRuntime)
	}
	for _, s := range p.scanners {
		declared := false
		for rel, data := range p.runtime.files {
			if strings.HasSuffix(rel, ".go") && bytes.Contains(data, []byte("\nfunc "+s.fn+"(")) {
				declared = true
				break
			}
		}
		if !declared {
			t.Errorf("runtime module lacks the %s scanner %s", s.name, s.fn)
		}
	}

	license, err := os.ReadFile(filepath.Join(dir, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.runtime.files[runtimeLicense], license) {
		t.Error("runtime LICENSE is not the module license verbatim")
	}
	if mod := string(p.runtime.files[runtimeGoMod]); !strings.Contains(mod, "\nmodule "+runtimeModulePath+"\n") ||
		!strings.Contains(mod, "\nrequire "+modulePath+" "+p.version+"\n") {
		t.Errorf("runtime go.mod = %q", mod)
	}
	if !strings.Contains(string(p.runtime.files[runtimeAttributes]), "\n*.lexx binary\n") {
		t.Error("runtime .gitattributes does not keep the tables binary")
	}
	raw := string(p.runtime.files[runtimeProvenance])
	// Compare word sequences so the wrapped prose still matches.
	provenance := strings.Join(strings.Fields(raw), " ")
	for _, needle := range []string{
		modulePath + " " + p.version,
		"https://" + modulePath + "/tree/" + p.version + "/" + runtimeUpstreamDir,
		"Copyright (c) 2026 Oscar Villavicencio",
		p.name,
		"go run ./scripts/grammarpack -embed internal/wscodeindex -runtime " + runtimeModuleDir,
		"/* //go:build <expr> */",
		sha256Hex(p.notices),
	} {
		if !strings.Contains(provenance, needle) {
			t.Errorf("PROVENANCE lacks %q", needle)
		}
	}
	for _, c := range p.runtime.copies {
		if !strings.Contains(raw, sha256Hex(c.data)+"  "+c.path+"\n") {
			t.Errorf("PROVENANCE lacks the hash of %s", c.path)
		}
		if c.header != "" && !strings.Contains(raw, sha256Hex(c.upstream)+"  "+c.path+" (upstream)\n") {
			t.Errorf("PROVENANCE lacks the upstream hash of %s", c.path)
		}
	}
	if d := whitespaceDefects(p.runtime.files[runtimeProvenance]); len(d) != 0 {
		t.Errorf("PROVENANCE whitespace defects: %v", d)
	}

	// The main module resolves the runtime module path to the committed copy.
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", runtimeModulePath).Output()
	if err != nil {
		t.Fatalf("go list -m %s: %v", runtimeModulePath, err)
	}
	got, err1 := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	abs, err := filepath.Abs(committedRuntimeDir())
	if err != nil {
		t.Fatal(err)
	}
	want, err2 := filepath.EvalSymlinks(abs)
	if err1 != nil || err2 != nil || got != want {
		t.Fatalf("go list -m %s = %q, want the committed %s", runtimeModulePath, out, runtimeModuleDir)
	}
}

// TestGrammarRuntimeVerifyFailsClosed checks that the committed-module check
// rejects a copyleft file, a missing LICENSE or PROVENANCE, drift, a stray
// file, and a missing table.
func TestGrammarRuntimeVerifyFailsClosed(t *testing.T) {
	dir, p := corePack(t)
	copyleft, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(runtimeUpstreamDir), "caddy_scanner.go"))
	if err != nil {
		t.Fatal(err)
	}
	fresh := func(t *testing.T) string {
		t.Helper()
		out := t.TempDir()
		if err := writeRuntimeModule(out, p.runtime); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if err := verifyRuntimeModule(fresh(t), p.runtime); err != nil {
		t.Fatalf("a freshly written module was rejected: %v", err)
	}
	cases := map[string]struct {
		mutate func(t *testing.T, dir string)
		want   string
	}{
		"copyleft file": {func(t *testing.T, dir string) {
			writeTree(t, dir, map[string]string{"caddy_scanner.go": string(copyleft)})
		}, "caddy_scanner.go carries SPDX-License-Identifier GPL-3.0"},
		"no LICENSE": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, runtimeLicense)); err != nil {
				t.Fatal(err)
			}
		}, "lacks LICENSE"},
		"no PROVENANCE": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, runtimeProvenance)); err != nil {
				t.Fatal(err)
			}
		}, "lacks PROVENANCE"},
		"drift": {func(t *testing.T, dir string) {
			writeTree(t, dir, map[string]string{"python_scanner.go": string(p.runtime.files["python_scanner.go"]) + "// edited\n"})
		}, "python_scanner.go differs"},
		"stray file": {func(t *testing.T, dir string) {
			writeTree(t, dir, map[string]string{"lex_exact/extra.lexx": "x"})
		}, "unexpected file lex_exact/extra.lexx"},
		"missing table": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "lex_exact", "python.lexx")); err != nil {
				t.Fatal(err)
			}
		}, "missing file lex_exact/python.lexx"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			out := fresh(t)
			tc.mutate(t, out)
			if err := verifyRuntimeModule(out, p.runtime); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestGrammarRuntimeWriteKeepsUnrelatedFiles checks that -runtime removes only
// its own stale outputs and refuses a directory that is not the module.
func TestGrammarRuntimeWriteKeepsUnrelatedFiles(t *testing.T) {
	m := &runtimeModule{files: map[string][]byte{
		runtimeGoMod:          []byte("// Code generated by scripts/grammarpack; DO NOT EDIT.\n\nmodule " + runtimeModulePath + "\n"),
		"a.go":                []byte("package grammarruntime\n"),
		"lex_exact/a.lexx":    []byte("a"),
		runtimeLicense:        []byte("MIT License\n"),
		runtimeProvenance:     []byte("p\n"),
		runtimeAttributes:     []byte("*.lexx binary\n"),
		"lex_exact/keep.lexx": []byte("k"),
	}}
	dir := t.TempDir()
	if err := writeRuntimeModule(dir, m); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"stale.go":          "package grammarruntime\n",
		"lex_exact/x.lexx":  "x",
		"NOTES.md":          "keep\n",
		"sub/inner.go":      "package sub\n",
		"lex_exact/x.other": "keep",
	})
	if err := writeRuntimeModule(dir, m); err != nil {
		t.Fatal(err)
	}
	got, err := runtimeFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := append(sortedFileNames(m.files), "NOTES.md", "sub/inner.go", "lex_exact/x.other")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("files after rewrite = %v, want %v", got, want)
	}

	other := t.TempDir()
	writeTree(t, other, map[string]string{"main.go": "package main\n"})
	if err := writeRuntimeModule(other, m); err == nil {
		t.Fatal("a directory that is not the runtime module was written")
	}
	if _, err := os.Stat(filepath.Join(other, "main.go")); err != nil {
		t.Fatalf("the refused directory lost a file: %v", err)
	}
}

// syntheticRuntime is a minimal upstream module with the runtime constraint
// shapes the generator must handle.
var syntheticRuntime = map[string]string{
	"LICENSE":                  "MIT License\n\nCopyright (c) 2026 Synthetic Author\n",
	"go.mod":                   "module " + modulePath + "\n\ngo 1.22.0\n",
	"grammars/runtime/base.go": "package grammarruntime\n\nfunc Base() {}\n",
	"grammars/runtime/ok_lex_exact_gen.go": "//go:build !grammar_subset || grammar_subset_ok\n\npackage grammarruntime\n\n" +
		"import _ \"embed\"\n\n//go:embed lex_exact/ok.lexx\nvar okLex []byte\n",
	"grammars/runtime/ok_scanner.go":    "//go:build !grammar_subset || grammar_subset_ok\n\npackage grammarruntime\n\nfunc RegisterOkSupport() {}\n",
	"grammars/runtime/other_scanner.go": "//go:build !grammar_subset || grammar_subset_other\n\npackage grammarruntime\n\nfunc RegisterOtherSupport() {}\n",
	"grammars/runtime/init_subset.go":   "//go:build grammar_subset\n\n// Header note.\n\npackage grammarruntime\n\nfunc initTokens() {}\n",
	"grammars/runtime/init_full.go":     "//go:build !grammar_subset\n\npackage grammarruntime\n\nfunc initTokens() {}\n",
	"grammars/runtime/gpl_scanner.go": "//go:build (!grammar_subset || grammar_subset_ok) && !gotreesitter_no_copyleft\n\n" +
		"// SPDX-License-Identifier: GPL-3.0\n\npackage grammarruntime\n\nfunc gpl() {}\n",
	"grammars/runtime/gpl_stub.go":          "//go:build (!grammar_subset || grammar_subset_ok) && gotreesitter_no_copyleft\n\npackage grammarruntime\n\nfunc gpl() {}\n",
	"grammars/runtime/ok_test.go":           "package grammarruntime\n",
	"grammars/runtime/lex_exact/ok.lexx":    "ok\r\n",
	"grammars/runtime/lex_exact/other.lexx": "other",
	"grammars/runtime/testdata/x.bin":       "bin",
}

func syntheticPack() *pack {
	return &pack{version: "v0.1.0", name: "gotreesitter-core1-v0.1.0.tar.gz", names: []string{"ok"},
		notices: []byte("notices\n"), scanners: []scannerReg{{name: "ok", fn: "RegisterOkSupport"}}}
}

func TestGrammarRuntimeSyntheticSelection(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, syntheticRuntime)
	m, err := buildRuntimeModule(root, syntheticPack())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitattributes", "LICENSE", "PROVENANCE", "base.go", "go.mod", "gpl_stub.go", "init_subset.go",
		"lex_exact/ok.lexx", "ok_lex_exact_gen.go", "ok_scanner.go"}
	if got := sortedFileNames(m.files); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	for _, rel := range []string{"base.go", "ok_scanner.go", "ok_lex_exact_gen.go", "lex_exact/ok.lexx"} {
		if string(m.files[rel]) != syntheticRuntime["grammars/runtime/"+rel] {
			t.Errorf("%s is not byte-identical", rel)
		}
	}
	for rel, line := range map[string]string{"init_subset.go": "//go:build grammar_subset", "gpl_stub.go": strings.SplitN(syntheticRuntime["grammars/runtime/gpl_stub.go"], "\n", 2)[0]} {
		orig := syntheticRuntime["grammars/runtime/"+rel]
		if got, want := string(m.files[rel]), "/* "+line+" */"+strings.TrimPrefix(orig, line); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
		ctx := selectionContext("linux", "amd64", nil)
		if ok, err := matchBytes(ctx, rel, m.files[rel]); err != nil || !ok {
			t.Errorf("%s does not build without tags: %v", rel, err)
		}
	}
	if !strings.Contains(string(m.files[runtimeProvenance]), "Copyright (c) 2026 Synthetic Author") {
		t.Error("PROVENANCE does not credit the module license holder")
	}
	if string(m.files[runtimeGoMod]) != "// Code generated by scripts/grammarpack; DO NOT EDIT.\n\nmodule "+runtimeModulePath+"\n\ngo 1.22.0\n\nrequire "+modulePath+" v0.1.0\n" {
		t.Errorf("go.mod = %q", m.files[runtimeGoMod])
	}
	again, err := buildRuntimeModule(root, syntheticPack())
	if err != nil || !maps.EqualFunc(m.files, again.files, bytes.Equal) {
		t.Fatalf("the synthetic runtime is not deterministic: %v", err)
	}
}

func TestGrammarRuntimeSyntheticFailsClosed(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		pack  func(p *pack)
		want  string
	}{
		"mpl file": {files: map[string]string{"grammars/runtime/mpl.go": "//go:build !grammar_subset || grammar_subset_ok\n\n// SPDX-License-Identifier: MPL-2.0\n\npackage grammarruntime\n"},
			want: "mpl.go carries SPDX-License-Identifier MPL-2.0"},
		"apache file": {files: map[string]string{"grammars/runtime/base.go": "// SPDX-License-Identifier: Apache-2.0\n\npackage grammarruntime\n"},
			want: "base.go carries SPDX-License-Identifier Apache-2.0"},
		"platform tag": {files: map[string]string{"grammars/runtime/plat.go": "//go:build linux || !grammar_subset\n\npackage grammarruntime\n"},
			want: `tag "linux" outside the grammar subset tags`},
		"release tag": {files: map[string]string{"grammars/runtime/rel.go": "//go:build go1.24\n\npackage grammarruntime\n"},
			want: `tag "go1.24" outside`},
		"platform file": {files: map[string]string{"grammars/runtime/plat_windows.go": "package grammarruntime\n"},
			want: "plat_windows.go: selection depends on the target platform"},
		"plus build": {files: map[string]string{"grammars/runtime/old.go": "// +build !grammar_subset\n\npackage grammarruntime\n"},
			want: "legacy // +build"},
		"escaping embed": {files: map[string]string{"grammars/runtime/esc.go": "package grammarruntime\n\nimport _ \"embed\"\n\n//go:embed ../../LICENSE\nvar x string\n"},
			want: `embed "../../LICENSE" is not a lex_exact table`},
		"unselected embed": {files: map[string]string{"grammars/runtime/cross.go": "//go:build !grammar_subset || grammar_subset_ok\n\npackage grammarruntime\n\nimport _ \"embed\"\n\n//go:embed lex_exact/other.lexx\nvar x []byte\n"},
			want: `embed "lex_exact/other.lexx" is not a selected grammar's table`},
		"cgo": {files: map[string]string{"grammars/runtime/c.go": "package grammarruntime\n\nimport \"C\"\n"},
			want: "c.go uses cgo"},
		"assembly": {files: map[string]string{"grammars/runtime/asm_amd64.s": "TEXT ·f(SB),0,$0\n"},
			want: "unexpected upstream runtime entry asm_amd64.s"},
		"missing registration": {pack: func(p *pack) { p.scanners = append(p.scanners, scannerReg{name: "other", fn: "RegisterOtherSupport"}) },
			want: "RegisterOtherSupport is not in the runtime subset"},
		"missing table": {files: map[string]string{"grammars/runtime/lex_exact/ok.lexx": ""},
			want: "lex_exact/ok.lexx is empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			files := maps.Clone(syntheticRuntime)
			maps.Copy(files, tc.files)
			writeTree(t, root, files)
			p := syntheticPack()
			if tc.pack != nil {
				tc.pack(p)
			}
			if _, err := buildRuntimeModule(root, p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	t.Run("symlinked table", func(t *testing.T) {
		root := t.TempDir()
		files := maps.Clone(syntheticRuntime)
		delete(files, "grammars/runtime/lex_exact/ok.lexx")
		writeTree(t, root, files)
		if err := os.Symlink(filepath.Join(root, "LICENSE"), filepath.Join(root, "grammars", "runtime", "lex_exact", "ok.lexx")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := buildRuntimeModule(root, syntheticPack()); err == nil || !strings.Contains(err.Error(), "lex_exact/ok.lexx is not a regular file") {
			t.Fatalf("err = %v, want a symlinked table rejection", err)
		}
	})
}
