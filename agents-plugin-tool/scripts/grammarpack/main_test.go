package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// Expected Core98 composition (Owner decisions (7522)=a and (7523)=a).
const wantSelectedCount = 98

var wantLicenseCounts = map[string]int{"MIT": 93, "Apache-2.0": 3, "CC0-1.0": 2}

// forbiddenScanners must never be generated: the GPL-3.0 exclusions and nim,
// whose runtime scanner is an MPL-2.0 port.
var forbiddenScanners = []string{"caddy", "disassembly", "nim"}

// expectedNames derives the selected set from the module's upstream list and
// an exclusion list, independently of buildPack.
func expectedNames(t *testing.T, moduleDir string, exclude []string) []string {
	t.Helper()
	names, err := stringSliceVar(filepath.Join(moduleDir, "grammars", "core100_languages.go"), "core100LanguageNames")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != upstreamSetCount {
		t.Fatalf("module lists %d upstream names, want %d", len(names), upstreamSetCount)
	}
	var out []string
	for _, name := range names {
		if !slices.Contains(exclude, name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// archiveEntries returns the archive's entry names in order and checks each
// entry is a flat, metadata-free regular file holding its pack bytes.
func archiveEntries(t *testing.T, p *pack) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(p.archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg || hdr.ModTime.Unix() != 0 || hdr.Uid != 0 || hdr.Gid != 0 || hdr.Mode != 0o644 || hdr.Uname != "" || hdr.Format != tar.FormatUSTAR {
			t.Fatalf("entry %q carries host metadata: %+v", hdr.Name, hdr)
		}
		if hdr.Name == "" || strings.ContainsAny(hdr.Name, `/\`) || hdr.Name == "." || hdr.Name == ".." {
			t.Fatalf("entry %q is not a flat file name", hdr.Name)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if want := p.entryData(hdr.Name); len(want) == 0 || !bytes.Equal(data, want) {
			t.Fatalf("entry %q differs from its pack bytes", hdr.Name)
		}
		names = append(names, hdr.Name)
	}
	return names
}

// expectedEntries is the archive's entry list for the selected names: the
// three attribution files, then one .bin per grammar, all sorted.
func expectedEntries(names []string) []string {
	out := []string{"LICENSE", "README", "THIRD_PARTY_NOTICES"}
	for _, name := range names {
		out = append(out, name+".bin")
	}
	return out
}

// expectedSums renders the SHA256SUMS the selected names must produce: the
// module blobs, the module LICENSE, the pack README and notices, the archive.
func expectedSums(t *testing.T, moduleDir string, p *pack, names []string) string {
	t.Helper()
	var b strings.Builder
	line := func(data []byte, name string) {
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, name := range names {
		line(read(filepath.Join(moduleDir, "grammars", "grammar_blobs", name+".bin")), name+".bin")
	}
	line(read(filepath.Join(moduleDir, "LICENSE")), "LICENSE")
	line(p.attribution["README"], "README")
	line(p.notices, "THIRD_PARTY_NOTICES")
	line(p.archive, p.name)
	return b.String()
}

// noticeRows returns the grammar column of the notices table, in order.
func noticeRows(t *testing.T, notices []byte) []string {
	t.Helper()
	row := regexp.MustCompile(`(?m)^\| ([a-z0-9_]+) \| `)
	var out []string
	for _, m := range row.FindAllSubmatch(notices, -1) {
		if name := string(m[1]); name != "grammar" { // header row
			out = append(out, name)
		}
	}
	return out
}

func scannerNames(p *pack) []string {
	out := make([]string, len(p.scanners))
	for i, s := range p.scanners {
		out[i] = s.name
	}
	return out
}

func TestGrammarPackBuildDeterministicAndEmbedded(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	first, err := buildPack(dir, version, excludedGrammars)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildPack(dir, version, excludedGrammars)
	if err != nil {
		t.Fatal(err)
	}
	for what, pair := range map[string][2][]byte{
		"archive":                 {first.archive, second.archive},
		"SHA256SUMS":              {first.sums, second.sums},
		"THIRD_PARTY_NOTICES":     {first.notices, second.notices},
		"grammar_names_gen.go":    {first.gen, second.gen},
		"grammar_scanners_gen.go": {first.scanGen, second.scanGen},
	} {
		if !bytes.Equal(pair[0], pair[1]) {
			t.Errorf("two builds from the same module produce different %s", what)
		}
	}
	if !maps.EqualFunc(first.runtime.files, second.runtime.files, bytes.Equal) {
		t.Error("two builds from the same module produce different runtime modules")
	}
	embed := filepath.Join("..", "..", "internal", "wscodeindex")
	for name, want := range map[string][]byte{
		"SHA256SUMS":              first.sums,
		"THIRD_PARTY_NOTICES":     first.notices,
		"grammar_names_gen.go":    first.gen,
		"grammar_scanners_gen.go": first.scanGen,
	} {
		got, err := os.ReadFile(filepath.Join(embed, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run go run ./scripts/grammarpack -embed internal/wscodeindex", name)
		}
	}

	want := expectedNames(t, dir, excludedGrammars)
	if len(want) != wantSelectedCount || !slices.Equal(first.names, want) {
		t.Fatalf("pack names = %v (%d), want %v (%d)", first.names, len(first.names), want, wantSelectedCount)
	}
	if wantName := "gotreesitter-core98-" + version + ".tar.gz"; first.name != wantName {
		t.Fatalf("pack name = %s, want %s", first.name, wantName)
	}
	if got := archiveEntries(t, first); !slices.Equal(got, expectedEntries(want)) {
		t.Fatalf("archive entries = %v, want %v", got, expectedEntries(want))
	}
	if got := string(first.sums); got != expectedSums(t, dir, first, want) {
		t.Fatalf("SHA256SUMS does not list exactly the selected blobs and the archive:\n%s", got)
	}
	if got := licenseCounts(first.licenses); !maps.Equal(got, wantLicenseCounts) {
		t.Fatalf("license counts = %v, want %v", got, wantLicenseCounts)
	}
	if got := noticeRows(t, first.notices); !slices.Equal(got, want) {
		t.Fatalf("THIRD_PARTY_NOTICES table rows = %v, want %v", got, want)
	}
	for _, needle := range []string{
		"Copyright (c) 2026 Oscar Villavicencio", // module license
		"Upstream NOTICE for elixir (https://",   // available upstream notice
	} {
		if !bytes.Contains(first.notices, []byte(needle)) {
			t.Errorf("THIRD_PARTY_NOTICES lacks %q", needle)
		}
	}
	scanners := scannerNames(first)
	if len(scanners) == 0 || !slices.IsSorted(scanners) {
		t.Fatalf("scanner registrations = %v", scanners)
	}
	for _, name := range scanners {
		if !slices.Contains(want, name) {
			t.Errorf("scanner registration for nonselected %s", name)
		}
	}
	for _, name := range forbiddenScanners {
		if slices.Contains(scanners, name) || bytes.Contains(first.scanGen, []byte(runtimeSupportName(name))) {
			t.Errorf("scanner registration for forbidden %s", name)
		}
	}
	for _, name := range []string{"python", "typescript", "tsx", "javascript"} {
		if !slices.Contains(scanners, name) {
			t.Errorf("scanner registration for %s is missing", name)
		}
	}
}

func runtimeSupportName(name string) string {
	return "Register" + strings.ToUpper(name[:1]) + name[1:] + "Support"
}

// TestGrammarPackSubsetExcludesEverywhere builds without one more grammar and
// checks that it vanishes from every output, including the detection maps, the
// scanner registrations, the notices, and -extract, while the result stays
// deterministic and renames the pack.
func TestGrammarPackSubsetExcludesEverywhere(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	const extra = "fennel" // CC0-1.0 grammar with a runtime scanner
	exclude := append(slices.Clone(excludedGrammars), extra)
	p, err := buildPack(dir, version, exclude)
	if err != nil {
		t.Fatal(err)
	}
	reordered := slices.Clone(exclude)
	slices.Reverse(reordered)
	again, err := buildPack(dir, version, reordered)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.archive, again.archive) || !bytes.Equal(p.sums, again.sums) || !bytes.Equal(p.gen, again.gen) ||
		!bytes.Equal(p.scanGen, again.scanGen) || !bytes.Equal(p.notices, again.notices) {
		t.Fatal("exclusion order changed the outputs")
	}
	base, err := buildPack(dir, version, excludedGrammars)
	if err != nil {
		t.Fatal(err)
	}

	want := expectedNames(t, dir, exclude)
	if len(want) != upstreamSetCount-len(exclude) || !slices.Equal(p.names, want) {
		t.Fatalf("pack names = %v, want %v", p.names, want)
	}
	if wantName := "gotreesitter-core97-" + version + ".tar.gz"; p.name != wantName {
		t.Fatalf("pack name = %s, want %s", p.name, wantName)
	}
	if got := archiveEntries(t, p); !slices.Equal(got, expectedEntries(want)) {
		t.Fatalf("archive entries = %v, want %v", got, expectedEntries(want))
	}
	if got := string(p.sums); got != expectedSums(t, dir, p, want) {
		t.Fatalf("subset SHA256SUMS:\n%s", got)
	}
	if got := noticeRows(t, p.notices); !slices.Equal(got, want) {
		t.Fatalf("subset notice rows = %v", got)
	}
	if bytes.Equal(p.archive, base.archive) || bytes.Equal(p.sums, base.sums) {
		t.Fatal("the subset pack equals the base pack")
	}
	value := regexp.MustCompile(`:\s+"` + extra + `",`)
	switch {
	case !value.Match(base.gen) || !slices.Contains(scannerNames(base), extra) || !slices.Contains(noticeRows(t, base.notices), extra):
		t.Fatalf("the base pack never routes to %s; the subset check is vacuous", extra)
	case value.Match(p.gen):
		t.Errorf("detection maps still route files to %s", extra)
	case slices.Contains(scannerNames(p), extra) || bytes.Contains(p.scanGen, []byte(runtimeSupportName(extra))):
		t.Errorf("scanner registrations keep %s", extra)
	}
	if _, ok := p.blobs[extra]; ok || bytes.Contains(p.sums, []byte(" "+extra+".bin\n")) {
		t.Errorf("blobs or SHA256SUMS keep %s", extra)
	}
	if grammarSections(t, p.notices)[extra] != "" || !bytes.Contains(p.attribution["README"], []byte(p.name)) {
		t.Errorf("subset notices keep %s, or the README does not name %s", extra, p.name)
	}

	out, embedDir, extract, runtimeDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := run(dir, outputs{out: out, embed: embedDir, extract: extract, runtime: runtimeDir}, exclude); err != nil {
		t.Fatal(err)
	}
	if err := verifyRuntimeModule(runtimeDir, p.runtime); err != nil {
		t.Errorf("-runtime output: %v", err)
	}
	if hasRuntimeFile(base.runtime, extra+"_lex_exact_gen.go") == hasRuntimeFile(p.runtime, extra+"_lex_exact_gen.go") {
		t.Errorf("the runtime module does not follow the exclusion of %s", extra)
	}
	entries, err := os.ReadDir(extract)
	if err != nil {
		t.Fatal(err)
	}
	var extracted []string
	// -extract stays blob-only: it feeds code_index.grammar_local_dir.
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".bin")
		if !ok {
			t.Fatalf("unexpected extracted file %s", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(extract, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, p.blobs[name]) {
			t.Fatalf("extracted %s differs from the module blob", e.Name())
		}
		extracted = append(extracted, name)
	}
	if !slices.Equal(extracted, want) {
		t.Fatalf("extracted = %v, want %v", extracted, want)
	}
	for file, wantBytes := range map[string][]byte{
		filepath.Join(out, p.name):                         p.archive,
		filepath.Join(out, "SHA256SUMS"):                   p.sums,
		filepath.Join(out, "THIRD_PARTY_NOTICES"):          p.notices,
		filepath.Join(embedDir, "SHA256SUMS"):              p.sums,
		filepath.Join(embedDir, "THIRD_PARTY_NOTICES"):     p.notices,
		filepath.Join(embedDir, "grammar_names_gen.go"):    p.gen,
		filepath.Join(embedDir, "grammar_scanners_gen.go"): p.scanGen,
	} {
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, wantBytes) {
			t.Errorf("%s differs from the built subset", file)
		}
	}
}

func TestGrammarPackRejectsBadExclusions(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	all := expectedNames(t, dir, nil)
	for name, exclude := range map[string][]string{
		"unknown":   {"caddy", "not_a_grammar"},
		"duplicate": {"caddy", "caddy"},
		"all":       all,
	} {
		if _, err := buildPack(dir, version, exclude); err == nil {
			t.Errorf("%s exclusion was accepted", name)
		}
	}
}

// TestGrammarPackRejectsNonPermissiveSelection checks that the full upstream
// list, or a list keeping either GPL-3.0 grammar, fails the license audit.
func TestGrammarPackRejectsNonPermissiveSelection(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	for name, exclude := range map[string][]string{
		"full":        nil,
		"caddy":       {"disassembly"},
		"disassembly": {"caddy"},
	} {
		_, err := buildPack(dir, version, exclude)
		if err == nil || !strings.Contains(err.Error(), `"GPL-3.0" is not an allowlisted permissive license`) {
			t.Errorf("%s selection: err = %v, want a GPL-3.0 license audit failure", name, err)
		}
	}
}

func TestGrammarPackLicenseAuditFailsClosed(t *testing.T) {
	no, yes := false, true
	good := licenseEntry{
		Name: "g", Repo: "https://github.com/o/tree-sitter-g", Ref: strings.Repeat("a", 40), SPDX: "MIT",
		LicenseName: "MIT License", CopyrightHolders: []string{"Copyright (c) 2024 O"},
		LicenseFileURL: "https://github.com/o/tree-sitter-g/blob/" + strings.Repeat("a", 40) + "/LICENSE", Copyleft: &no,
	}
	if _, err := checkLicenses(&licenseAudit{Entries: []licenseEntry{good}}, []string{"g"}); err != nil {
		t.Fatalf("valid entry rejected: %v", err)
	}
	cases := map[string]func(e *licenseEntry){
		"gpl":           func(e *licenseEntry) { e.SPDX = "GPL-3.0" },
		"mpl":           func(e *licenseEntry) { e.SPDX = "MPL-2.0" },
		"unknown":       func(e *licenseEntry) { e.SPDX = "NOASSERTION" },
		"empty":         func(e *licenseEntry) { e.SPDX = "" },
		"compound":      func(e *licenseEntry) { e.SPDX = "Apache-2.0 OR MIT" },
		"lowercase":     func(e *licenseEntry) { e.SPDX = "mit" },
		"copyleft":      func(e *licenseEntry) { e.Copyleft = &yes },
		"copyleft-nil":  func(e *licenseEntry) { e.Copyleft = nil },
		"no-name":       func(e *licenseEntry) { e.LicenseName = " " },
		"unpinned-repo": func(e *licenseEntry) { e.Ref = "main" },
		"http-repo":     func(e *licenseEntry) { e.Repo = "http://github.com/o/tree-sitter-g" },
		"unpinned-file": func(e *licenseEntry) { e.LicenseFileURL = "https://github.com/o/tree-sitter-g/blob/main/LICENSE" },
		"silent-holder": func(e *licenseEntry) { e.CopyrightHolders = nil },
		"blank-holder":  func(e *licenseEntry) { e.CopyrightHolders = []string{" "} },
		"half-notice":   func(e *licenseEntry) { e.NoticeFile = "licenses/notices/g-NOTICE.txt" },
		"escape-notice": func(e *licenseEntry) {
			e.NoticeFile, e.NoticeFileURL = "../NOTICE", "https://github.com/o/tree-sitter-g/blob/"+e.Ref+"/NOTICE"
		},
	}
	for name, mutate := range cases {
		e := good
		mutate(&e)
		if _, err := checkLicenses(&licenseAudit{Entries: []licenseEntry{e}}, []string{"g"}); err == nil {
			t.Errorf("%s entry was accepted", name)
		}
	}
	if _, err := checkLicenses(&licenseAudit{Entries: []licenseEntry{good}}, []string{"g", "missing"}); err == nil {
		t.Error("a selected grammar without an audit entry was accepted")
	}
	if _, err := checkLicenses(&licenseAudit{Entries: []licenseEntry{good, good}}, []string{"g"}); err == nil {
		t.Error("a duplicate audit entry was accepted")
	}

	dir := t.TempDir()
	for name, body := range map[string]string{
		"unknown-field": `{"entry_count": 1, "entries": [{"name": "g", "spdx": "MIT", "extra": 1}]}`,
		"count":         `{"entry_count": 2, "entries": [{"name": "g", "spdx": "MIT"}]}`,
		"trailing":      `{"entry_count": 0, "entries": []} {}`,
	} {
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadLicenseAudit(path); err == nil {
			t.Errorf("%s audit file was accepted", name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "LICENSE"), []byte("Apache License\nVersion 2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkModuleLicense(dir); err == nil {
		t.Error("a non-MIT module license was accepted")
	}
}

// TestGrammarPackScannerAuditRejectsNonPermissive runs the scanner audit on
// the pinned runtime: GPL-3.0 and MPL-2.0 scanner ports are rejected even if
// selected, and a permissive scanner passes.
func TestGrammarPackScannerAuditRejectsNonPermissive(t *testing.T) {
	dir, _, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	runtimeDir := filepath.Join(dir, "grammars", "runtime")
	regs, err := scannerRegistrations(runtimeDir, []string{"python", "go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(regs) != 1 || regs[0] != (scannerReg{name: "python", fn: "RegisterPythonSupport"}) {
		t.Fatalf("registrations = %+v", regs)
	}
	for name, spdx := range map[string]string{"caddy": "GPL-3.0", "disassembly": "GPL-3.0", "nim": "MPL-2.0"} {
		_, err := scannerRegistrations(runtimeDir, []string{"python", name})
		if err == nil || !strings.Contains(err.Error(), name+"_scanner.go (SPDX "+spdx+")") {
			t.Errorf("%s: err = %v, want a %s scanner source rejection", name, err, spdx)
		}
	}
}

// TestGrammarPackScannerAuditSyntheticRuntime checks the audit's shape rules
// and transitive source tracing on a minimal runtime package.
func TestGrammarPackScannerAuditSyntheticRuntime(t *testing.T) {
	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	base := map[string]string{
		"registry.go": "package grammarruntime\n\nfunc RegisterExternalScanner(string, any) {}\nfunc RegisterExternalLexStates(string, [][]bool) {}\n",
		"builtin.go":  "package grammarruntime\n\nfunc RegisterBuiltinScanners() {\n\tRegisterOkSupport()\n\tRegisterBadSupport()\n}\n",
		"ok.go":       "package grammarruntime\n\ntype OkScanner struct{}\n\nfunc (OkScanner) Scan() { okHelper() }\nfunc okHelper() {}\n\nfunc RegisterOkSupport() {\n\tRegisterExternalScanner(\"ok\", OkScanner{})\n\tRegisterExternalLexStates(\"ok\", nil)\n}\n",
		"bad.go":      "package grammarruntime\n\ntype BadScanner struct{}\n\nfunc (BadScanner) Scan() { copiedHelper() }\n\nfunc RegisterBadSupport() {\n\tRegisterExternalScanner(\"bad\", BadScanner{})\n}\n",
		"copied.go":   "// SPDX-License-Identifier: GPL-3.0\n\npackage grammarruntime\n\nfunc copiedHelper() {}\n",
	}
	dir := write(t, base)
	regs, err := scannerRegistrations(dir, []string{"ok", "other"})
	if err != nil || len(regs) != 1 || regs[0].fn != "RegisterOkSupport" {
		t.Fatalf("permissive selection: regs=%+v err=%v", regs, err)
	}
	if _, err := scannerRegistrations(dir, []string{"ok", "bad"}); err == nil || !strings.Contains(err.Error(), "copied.go (SPDX GPL-3.0)") {
		t.Fatalf("a scanner method reaching a GPL-3.0 helper was accepted: %v", err)
	}
	for name, body := range map[string]string{
		"two-grammars": "package grammarruntime\n\ntype OkScanner struct{}\n\nfunc RegisterOkSupport() {\n\tRegisterExternalScanner(\"ok\", OkScanner{})\n\tRegisterExternalLexStates(\"other\", nil)\n}\n",
		"extra-call":   "package grammarruntime\n\ntype OkScanner struct{}\n\nfunc sideEffect() {}\n\nfunc RegisterOkSupport() {\n\tRegisterExternalScanner(\"ok\", OkScanner{})\n\tsideEffect()\n}\n",
		"lex-first":    "package grammarruntime\n\ntype OkScanner struct{}\n\nfunc RegisterOkSupport() {\n\tRegisterExternalLexStates(\"ok\", nil)\n\tRegisterExternalScanner(\"ok\", OkScanner{})\n}\n",
	} {
		files := maps.Clone(base)
		files["ok.go"] = body
		if _, err := scannerRegistrations(write(t, files), []string{"ok"}); err == nil {
			t.Errorf("%s registration shape was accepted", name)
		}
	}
	files := maps.Clone(base)
	files["dup.go"] = "package grammarruntime\n\nfunc RegisterOk2Support() {\n\tRegisterExternalScanner(\"ok\", OkScanner{})\n}\n"
	files["builtin.go"] = "package grammarruntime\n\nfunc RegisterBuiltinScanners() {\n\tRegisterOkSupport()\n\tRegisterOk2Support()\n}\n"
	if _, err := scannerRegistrations(write(t, files), []string{"ok"}); err == nil {
		t.Error("two registrations of one grammar were accepted")
	}
}

func TestGrammarPackLocateModuleNeedsVersion(t *testing.T) {
	if _, _, err := locateModule(t.TempDir()); err == nil {
		t.Fatal("an unversioned module dir was accepted")
	}
}
