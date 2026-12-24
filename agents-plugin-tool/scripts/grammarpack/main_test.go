package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestGrammarPackBuildDeterministicAndEmbedded(t *testing.T) {
	dir, version, err := locateModule("")
	if err != nil {
		t.Fatal(err)
	}
	first, err := buildPack(dir, version)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildPack(dir, version)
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

	gz, err := gzip.NewReader(bytes.NewReader(first.archive))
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
		if !bytes.Equal(data, first.blobs[hdr.Name[:len(hdr.Name)-len(".bin")]]) {
			t.Fatalf("entry %q differs from the module blob", hdr.Name)
		}
		names = append(names, hdr.Name)
	}
	if len(names) != 100 {
		t.Fatalf("archive has %d entries, want 100", len(names))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("archive entries are not sorted: %q before %q", names[i-1], names[i])
		}
	}
}

func TestGrammarPackLocateModuleNeedsVersion(t *testing.T) {
	if _, _, err := locateModule(t.TempDir()); err == nil {
		t.Fatal("an unversioned module dir was accepted")
	}
}
