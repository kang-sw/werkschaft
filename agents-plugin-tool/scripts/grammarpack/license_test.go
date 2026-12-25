package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// grammarSections splits the Grammar notices part of THIRD_PARTY_NOTICES into
// one section per grammar, keyed by name. A section runs from its header line
// to the separator that opens the next one.
func grammarSections(t *testing.T, notices []byte) map[string]string {
	t.Helper()
	text := string(notices)
	matches := grammarHeaderPattern.FindAllStringSubmatchIndex(text, -1)
	separator := "\n" + strings.Repeat("=", 76) + "\n"
	out := make(map[string]string, len(matches))
	for i, m := range matches {
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		name := text[m[2]:m[3]]
		if _, dup := out[name]; dup {
			t.Fatalf("THIRD_PARTY_NOTICES has two sections for %s", name)
		}
		out[name] = strings.TrimSuffix(text[m[0]:end], separator)
	}
	return out
}

// readArchive returns every archive entry by name and the names in order.
func readArchive(t *testing.T, archive []byte) (map[string][]byte, []string) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	var order []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			t.Fatalf("entry %q has type %q, want a regular file", hdr.Name, hdr.Typeflag)
		}
		if _, dup := files[hdr.Name]; dup {
			t.Fatalf("entry %q appears twice", hdr.Name)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[hdr.Name] = data
		order = append(order, hdr.Name)
	}
	return files, order
}

// whitespaceDefects reports what git diff --check would flag in text: a
// trailing space or tab, a carriage return, or blank lines at the end.
func whitespaceDefects(text []byte) []string {
	var out []string
	for i, line := range strings.Split(string(text), "\n") {
		if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") || strings.Contains(line, "\r") {
			out = append(out, "line "+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
		}
	}
	if !bytes.HasSuffix(text, []byte("\n")) || bytes.HasSuffix(text, []byte("\n\n")) {
		out = append(out, "file does not end in exactly one newline")
	}
	return out
}

// TestGrammarPackAttributionPayload pins the whole attribution payload of
// the pack against the module's pinned audit data, read independently here:
// the archive holds exactly the blobs plus LICENSE, README, and
// THIRD_PARTY_NOTICES as flat regular files; LICENSE is the module license
// verbatim; THIRD_PARTY_NOTICES equals the committed and -out siblings and
// carries one complete section per grammar; README credits upstream and names
// the copyleft exclusions.
func TestGrammarPackAttributionPayload(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	p, err := buildPack(dir, version, excludedGrammars)
	if err != nil {
		t.Fatal(err)
	}
	moduleLicense, err := os.ReadFile(filepath.Join(dir, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(filepath.Join("..", "..", "internal", "wscodeindex", "THIRD_PARTY_NOTICES"))
	if err != nil {
		t.Fatal(err)
	}

	// The archive: exactly 98 blobs and the three flat attribution files.
	files, order := readArchive(t, p.archive)
	var bins, others []string
	for _, name := range order {
		if strings.HasSuffix(name, ".bin") {
			bins = append(bins, name)
		} else {
			others = append(others, name)
		}
	}
	if len(bins) != wantSelectedCount || len(files) != wantSelectedCount+3 {
		t.Fatalf("archive has %d blobs and %d entries, want %d and %d", len(bins), len(files), wantSelectedCount, wantSelectedCount+3)
	}
	if want := []string{"LICENSE", "README", "THIRD_PARTY_NOTICES"}; !slices.Equal(others, want) || !slices.Equal(attributionFiles, want) {
		t.Fatalf("attribution entries = %v, want %v", others, want)
	}
	if !slices.IsSorted(order) {
		t.Fatalf("archive entries are not sorted: %v", order)
	}
	if !bytes.Equal(files["LICENSE"], moduleLicense) {
		t.Error("archive LICENSE is not the module license verbatim")
	}
	if !bytes.Equal(files["THIRD_PARTY_NOTICES"], p.notices) || !bytes.Equal(p.notices, committed) {
		t.Error("archive THIRD_PARTY_NOTICES differs from the built or committed notices")
	}

	// -out writes the same bytes on every run, and its sibling notices equal
	// the archive's.
	var outs [2]map[string][]byte
	for i := range outs {
		out := t.TempDir()
		if err := run(dir, outputs{out: out}, excludedGrammars); err != nil {
			t.Fatal(err)
		}
		outs[i] = map[string][]byte{}
		for _, name := range []string{p.name, "SHA256SUMS", "THIRD_PARTY_NOTICES"} {
			data, err := os.ReadFile(filepath.Join(out, name))
			if err != nil {
				t.Fatal(err)
			}
			outs[i][name] = data
		}
	}
	for name, data := range outs[0] {
		if !bytes.Equal(data, outs[1][name]) {
			t.Errorf("two -out runs write different %s", name)
		}
	}
	if !bytes.Equal(outs[0]["THIRD_PARTY_NOTICES"], files["THIRD_PARTY_NOTICES"]) || !bytes.Equal(outs[0][p.name], p.archive) {
		t.Error("-out siblings differ from the archive contents")
	}

	for _, name := range []string{"README", "THIRD_PARTY_NOTICES"} {
		if defects := whitespaceDefects(files[name]); len(defects) != 0 {
			t.Errorf("%s has whitespace defects: %v", name, defects)
		}
	}

	// README: short, credits upstream, claims no authorship, names the
	// copyleft exclusions the audit records.
	readme := string(files["README"])
	if len(readme) > 2048 {
		t.Errorf("README is %d bytes; keep it short", len(readme))
	}
	flat := strings.Join(strings.Fields(readme), " ")
	for _, needle := range []string{
		p.name,
		"prebuilt mirror of 98 permissively licensed tree-sitter grammar blobs",
		"copied unmodified from grammars/grammar_blobs/ of github.com/odvcencio/gotreesitter " + version,
		"claims no authorship of the grammars or of the blobs",
		"Credit belongs to the authors of each upstream grammar",
		"THIRD_PARTY_NOTICES",
		"Apache-2.0, CC0-1.0, or MIT",
		"Copyleft grammars are excluded (caddy, disassembly, jq: GPL-3.0; nim: MPL-2.0)",
	} {
		if !strings.Contains(flat, needle) {
			t.Errorf("README lacks %q:\n%s", needle, readme)
		}
	}

	// THIRD_PARTY_NOTICES: the module license verbatim, then one section per
	// selected grammar rebuilt here from the audit and texts.
	notices := string(p.notices)
	if !strings.Contains(notices, string(moduleLicense)) {
		t.Error("THIRD_PARTY_NOTICES lacks the module MIT notice verbatim")
	}
	if strings.Contains(notices, "Copyright: ") {
		t.Error("THIRD_PARTY_NOTICES still prefixes copyright lines")
	}
	audit, err := loadLicenseAudit(filepath.Join(dir, "licenses", "grammars.json"))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]licenseEntry{}
	for _, e := range audit.Entries {
		byName[e.Name] = e
	}
	sections := grammarSections(t, p.notices)
	names := make([]string, 0, len(sections))
	for name := range sections {
		names = append(names, name)
	}
	sort.Strings(names)
	if !slices.Equal(names, p.names) {
		t.Fatalf("THIRD_PARTY_NOTICES sections = %v, want %v", names, p.names)
	}
	texts := map[string]string{}
	for _, name := range p.names {
		e := byName[name]
		sec := sections[name]
		text, ok := texts[e.SPDX]
		if !ok {
			raw, err := os.ReadFile(filepath.Join(dir, "licenses", "texts", permissiveLicenses[e.SPDX]))
			if err != nil {
				t.Fatal(err)
			}
			text = strings.TrimRight(string(raw), "\n")
			texts[e.SPDX] = text
		}
		var holders strings.Builder
		for _, h := range e.CopyrightHolders {
			holders.WriteString(h + "\n")
		}
		if len(e.CopyrightHolders) == 0 {
			holders.WriteString("No upstream copyright line is asserted for this grammar; see the audit note.\n")
		}
		for _, want := range []string{
			"Grammar: " + name + "\n",
			"\nRepository: " + e.Repo + "\n",
			"\nPinned commit: " + e.Ref + "\n",
			"\nLicense: " + e.SPDX + " (" + e.LicenseName + ")\n",
			"\nLicense source: " + e.LicenseFileURL + "\n",
			"\n\n" + holders.String() + "\n" + text + "\n",
		} {
			if !strings.Contains(sec, want) {
				t.Errorf("%s section lacks %q", name, want)
			}
		}
		if has := strings.Contains(sec, "\nAudit note: "+e.Note+"\n"); has != (e.Note != "") {
			t.Errorf("%s section audit note present=%v, audit has note=%v", name, has, e.Note != "")
		}
		if e.NoticeFile == "" {
			if strings.Contains(sec, "Upstream NOTICE") {
				t.Errorf("%s section reproduces a NOTICE the audit does not reference", name)
			}
			continue
		}
		notice, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(e.NoticeFile)))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"\nUpstream NOTICE: " + e.NoticeFileURL + " (reproduced below)\n",
			"\nUpstream NOTICE for " + name + " (" + e.NoticeFileURL + "):\n\n" + strings.TrimRight(string(notice), "\n") + "\n",
		} {
			if !strings.Contains(sec, want) {
				t.Errorf("%s section lacks its upstream NOTICE verbatim", name)
			}
		}
	}

	// Named cases from the pinned audit.
	if !strings.Contains(sections["elixir"], "Upstream NOTICE for elixir") {
		t.Error("elixir section lacks its upstream NOTICE")
	}
	for _, name := range []string{"erlang", "hcl", "ini"} {
		e := byName[name]
		if e.SPDX != "Apache-2.0" || e.NoticeFile != "" || len(e.CopyrightHolders) != 0 || strings.Contains(sections[name], "Upstream NOTICE") {
			t.Errorf("%s: want an Apache-2.0 section with no holder and no upstream NOTICE", name)
		}
	}
	for _, name := range []string{"authzed", "brightscript"} {
		e, sec := byName[name], sections[name]
		if e.SPDX != "MIT" || len(e.CopyrightHolders) != 0 || !strings.Contains(e.Note, "MIT is declared only in package.json/Cargo.toml") ||
			!strings.Contains(sec, "No upstream copyright line is asserted") || !strings.HasSuffix(e.LicenseFileURL, "/Cargo.toml") {
			t.Errorf("%s: want an MIT manifest declaration with its missing-holder note preserved", name)
		}
	}
	for _, name := range []string{"caddy", "disassembly", "jq", "nim"} {
		if e := byName[name]; e.Copyleft == nil || !*e.Copyleft {
			t.Errorf("audit no longer marks %s copyleft", name)
		}
		if _, ok := sections[name]; ok || files[name+".bin"] != nil {
			t.Errorf("copyleft %s reached the pack", name)
		}
	}
}

func TestGrammarPackWrapText(t *testing.T) {
	long := strings.Repeat("x", 90)
	got := wrapText("alpha beta  gamma\n"+long+" delta", 12)
	if want := "alpha beta\ngamma\n" + long + "\ndelta\n"; got != want {
		t.Fatalf("wrapText = %q, want %q", got, want)
	}
	for _, line := range strings.Split(strings.TrimSuffix(wrapText(strings.Repeat("word ", 40), 20), "\n"), "\n") {
		if len(line) > 20 || strings.HasSuffix(line, " ") {
			t.Fatalf("wrapped line %q exceeds the width or ends in a space", line)
		}
	}
	if got := joinOr([]string{"A"}); got != "A" {
		t.Fatalf("joinOr one = %q", got)
	}
	if got := joinOr([]string{"A", "B"}); got != "A or B" {
		t.Fatalf("joinOr two = %q", got)
	}
}

// TestGrammarPackWhitespaceDefects keeps the defect check itself honest.
func TestGrammarPackWhitespaceDefects(t *testing.T) {
	for name, text := range map[string]string{
		"trailing space": "a \nb\n",
		"trailing tab":   "a\t\n",
		"carriage":       "a\r\n",
		"blank at end":   "a\n\n",
		"no newline":     "a",
	} {
		if len(whitespaceDefects([]byte(text))) == 0 {
			t.Errorf("%s was not flagged", name)
		}
	}
	if d := whitespaceDefects([]byte("a\n\n  b\n")); len(d) != 0 {
		t.Errorf("clean text flagged: %v", d)
	}
}
