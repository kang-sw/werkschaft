package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// expectedNames derives the selected set from the module's Core100 input and
// an exclusion list, independently of buildPack.
func expectedNames(t *testing.T, moduleDir string, exclude []string) []string {
	t.Helper()
	names, err := stringSliceVar(filepath.Join(moduleDir, "grammars", "core100_languages.go"), "core100LanguageNames")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != core100Count {
		t.Fatalf("module lists %d Core100 names, want %d", len(names), core100Count)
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
// entry is a metadata-free copy of its module blob.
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
		if hdr.Typeflag != tar.TypeReg || hdr.ModTime.Unix() != 0 || hdr.Uid != 0 || hdr.Gid != 0 || hdr.Mode != 0o644 || hdr.Uname != "" {
			t.Fatalf("entry %q carries host metadata: %+v", hdr.Name, hdr)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		name, ok := strings.CutSuffix(hdr.Name, ".bin")
		if !ok || !bytes.Equal(data, p.blobs[name]) {
			t.Fatalf("entry %q differs from the module blob", hdr.Name)
		}
		names = append(names, name)
	}
	return names
}

// expectedSums renders the SHA256SUMS the selected names must produce.
func expectedSums(t *testing.T, moduleDir, version string, names []string, archive []byte) string {
	t.Helper()
	var b strings.Builder
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(moduleDir, "grammars", "grammar_blobs", name+".bin"))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s.bin\n", hex.EncodeToString(sum[:]), name)
	}
	sum := sha256.Sum256(archive)
	fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), archiveName(version))
	return b.String()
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
	if !bytes.Equal(first.archive, second.archive) || !bytes.Equal(first.sums, second.sums) || !bytes.Equal(first.gen, second.gen) {
		t.Fatal("two builds from the same module differ")
	}
	embed := filepath.Join("..", "..", "internal", "wscodeindex")
	for name, want := range map[string][]byte{"SHA256SUMS": first.sums, "grammar_names_gen.go": first.gen} {
		got, err := os.ReadFile(filepath.Join(embed, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run go run ./scripts/grammarpack -embed internal/wscodeindex", name)
		}
	}

	want := expectedNames(t, dir, excludedGrammars)
	if !slices.Equal(first.names, want) {
		t.Fatalf("pack names = %v, want %v", first.names, want)
	}
	if got := archiveEntries(t, first); !slices.Equal(got, want) {
		t.Fatalf("archive entries = %v, want %v", got, want)
	}
	if got := string(first.sums); got != expectedSums(t, dir, version, want, first.archive) {
		t.Fatalf("SHA256SUMS does not list exactly the selected blobs and the archive:\n%s", got)
	}
}

// TestGrammarPackSubsetExcludesEverywhere builds without two grammars and
// checks that they vanish from every output, including the detection maps
// and -extract, while the result stays deterministic.
func TestGrammarPackSubsetExcludesEverywhere(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	exclude := []string{"disassembly", "caddy"}
	p, err := buildPack(dir, version, exclude)
	if err != nil {
		t.Fatal(err)
	}
	reordered, err := buildPack(dir, version, []string{"caddy", "disassembly"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.archive, reordered.archive) || !bytes.Equal(p.sums, reordered.sums) || !bytes.Equal(p.gen, reordered.gen) {
		t.Fatal("exclusion order changed the outputs")
	}
	full, err := buildPack(dir, version, nil)
	if err != nil {
		t.Fatal(err)
	}

	want := expectedNames(t, dir, exclude)
	if len(want) != core100Count-len(exclude) {
		t.Fatalf("expected %d names, derived %d", core100Count-len(exclude), len(want))
	}
	if !slices.Equal(p.names, want) {
		t.Fatalf("pack names = %v, want %v", p.names, want)
	}
	if got := archiveEntries(t, p); !slices.Equal(got, want) {
		t.Fatalf("archive entries = %v, want %v", got, want)
	}
	if got := string(p.sums); got != expectedSums(t, dir, version, want, p.archive) {
		t.Fatalf("subset SHA256SUMS:\n%s", got)
	}
	if bytes.Equal(p.archive, full.archive) || bytes.Equal(p.sums, full.sums) {
		t.Fatal("the subset pack equals the full pack")
	}
	for _, name := range exclude {
		if _, ok := p.blobs[name]; ok {
			t.Errorf("blobs keep %s", name)
		}
		if bytes.Contains(p.sums, []byte(" "+name+".bin\n")) {
			t.Errorf("SHA256SUMS lists %s", name)
		}
		value := regexp.MustCompile(`:\s+"` + name + `",`)
		if value.Match(p.gen) {
			t.Errorf("detection maps still route files to %s", name)
		}
		if !value.Match(full.gen) {
			t.Errorf("full detection maps never route to %s; the subset check is vacuous", name)
		}
	}

	out, embedDir, extract := t.TempDir(), t.TempDir(), t.TempDir()
	if err := run(dir, out, embedDir, extract, exclude); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(extract)
	if err != nil {
		t.Fatal(err)
	}
	var extracted []string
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
		filepath.Join(out, archiveName(version)):        p.archive,
		filepath.Join(out, "SHA256SUMS"):                p.sums,
		filepath.Join(embedDir, "SHA256SUMS"):           p.sums,
		filepath.Join(embedDir, "grammar_names_gen.go"): p.gen,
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

func TestGrammarPackLocateModuleNeedsVersion(t *testing.T) {
	if _, _, err := locateModule(t.TempDir()); err == nil {
		t.Fatal("an unversioned module dir was accepted")
	}
}
