package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const tenantHistoryFixtureDir = "testdata/tenant_history"
const tenantHistoryProducerSHA = "eb5ffe4b3bab52d4812417eb27990fd9733a2b4ae9e766dfc03198b83c9a3aa7"

type tenantHistoryBaseline struct {
	name, archive, source, binarySHA, archiveSHA, provenanceSHA string
	archiveBytes, memberCount                                   int
	replyIDs                                                    []string
}

// Provenance digests pin the complete compact JSON fixture objects, including
// build identity, archived-source hashes/commands/evidence, cases and member
// hashes. They attest frozen provenance, not execution of historical binaries.
var tenantHistoryBaselines = []tenantHistoryBaseline{
	{
		"release", "release_05511.tar.gz", "d5135abab00c747c5afaf47ad0e8e805f72bb402",
		"cb15ac4cb62c1899c9f42d7752030b31346eb1626407e9eb83be0cd5a8a4a6ee",
		"dc18cf8ef443692fa1df2813b4c428410501a7dc94bf9d76215acf517ec61ee9",
		"66fbd1f8ee98a5bee7603e093515b59264a3fd90cba7950fa5f7bbd5d9efba58",
		14834, 20,
		[]string{"sendmagazineprecutboneless", "cricketscaleconsultardently", "wrongdoerlanguagearmfulrepose",
			"deviationunethicaltrimesterfavorable", "elknegotiatemotivatethespian", "emotefondnesstanneryheat"},
	},
	{
		"development", "development_48e01392.tar.gz", "48e01392ad8160a6be1d502cbc17e05dd9a1a68a",
		"d35f33cf4ce92074febfe3a8cd54d0bc30907ed9b653a0e7f6910bbb59b37a75",
		"a6e758b45892e797b024a534afeaf9dc551c9cd0bd298232e47fb784a7ab5a84",
		"4e51375f33b57117e2c1a790b0a023b9cfa378507c0a839451c16db83bb03a51",
		15338, 26,
		[]string{"riverboatcavalryqualifiedcrabmeat", "contendhazilygainingcrayon", "crinklecoronercommencepassport",
			"visiblelumpinessplayoffcrested", "reaffirmdolphinovertlyultra", "superjetcarnivorehypnoticaspirin",
			"shrankhalveseducationliberty", "decoratorkleenexequivocalgiant"},
	},
}

type tenantHistoryMember struct {
	Path   string
	Bytes  int64
	SHA256 string
}

type tenantHistoryFixture struct {
	Baseline     string
	SourceCommit string `json:"source_commit"`
	BinarySHA    string `json:"producer_binary_sha256"`
	ArchiveSHA   string `json:"archive_sha256"`
	Archive      string
	ArchiveBytes int    `json:"archive_bytes"`
	GoVersion    string `json:"go_version"`
	Compiler     string
	GOOS         string
	GOARCH       string
	Cases        []json.RawMessage
	Members      []tenantHistoryMember
}

func readTenantHistoryFixture(t *testing.T, b tenantHistoryBaseline) tenantHistoryFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(tenantHistoryFixtureDir, "manifest.json"))
	tenantHistoryCheck(t, err)
	var manifest struct {
		Version  int `json:"format_version"`
		Producer struct{ Source, SHA256 string }
		Fixtures []json.RawMessage
	}
	tenantHistoryCheck(t, json.Unmarshal(raw, &manifest))
	if manifest.Version != 1 || len(manifest.Fixtures) != 2 || manifest.Producer.Source != "writer.go" || manifest.Producer.SHA256 != tenantHistoryProducerSHA {
		t.Fatal("frozen manifest format/producer/baseline set changed")
	}
	producer, err := os.ReadFile(filepath.Join(tenantHistoryFixtureDir, "writer.go"))
	tenantHistoryCheck(t, err)
	if tenantHistoryDigest(producer) != tenantHistoryProducerSHA {
		t.Fatal("historical producer source hash changed")
	}
	found := 0
	var fixture tenantHistoryFixture
	for _, raw := range manifest.Fixtures {
		var candidate tenantHistoryFixture
		tenantHistoryCheck(t, json.Unmarshal(raw, &candidate))
		if candidate.Baseline != b.name {
			continue
		}
		found++
		var compact bytes.Buffer
		tenantHistoryCheck(t, json.Compact(&compact, raw))
		if tenantHistoryDigest(compact.Bytes()) != b.provenanceSHA {
			t.Fatalf("%s frozen provenance changed", b.name)
		}
		fixture = candidate
	}
	if found != 1 || fixture.SourceCommit != b.source || fixture.BinarySHA != b.binarySHA ||
		fixture.ArchiveSHA != b.archiveSHA || fixture.Archive != b.archive || fixture.ArchiveBytes != b.archiveBytes ||
		fixture.GoVersion != "go1.23.12" || fixture.Compiler != "gc" || fixture.GOOS != "darwin" || fixture.GOARCH != "arm64" ||
		len(fixture.Cases) != len(b.replyIDs) || len(fixture.Members) != b.memberCount {
		t.Fatalf("%s baseline provenance mismatch: %+v", b.name, fixture)
	}
	return fixture
}

func tenantHistoryDigest(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func extractTenantHistory(t *testing.T, b tenantHistoryBaseline, fixture tenantHistoryFixture) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(tenantHistoryFixtureDir, b.archive))
	tenantHistoryCheck(t, err)
	if len(raw) != b.archiveBytes || tenantHistoryDigest(raw) != b.archiveSHA {
		t.Fatalf("%s frozen archive hash/size changed", b.name)
	}
	root := t.TempDir()
	z, err := gzip.NewReader(bytes.NewReader(raw))
	tenantHistoryCheck(t, err)
	defer func() { tenantHistoryCheck(t, z.Close()) }()
	// Independently bounded expansion, with no trust in tar sizes or paths.
	expanded := &io.LimitedReader{R: z, N: (2 << 20) + 1}
	reader := tar.NewReader(expanded)
	members := make(map[string]tenantHistoryMember, len(fixture.Members))
	for _, m := range fixture.Members {
		if _, exists := members[m.Path]; exists {
			t.Fatalf("duplicate manifest member %q", m.Path)
		}
		members[m.Path] = m
	}
	seen := map[string]bool{}
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		tenantHistoryCheck(t, err)
		name := h.Name
		// Reject Windows drive/UNC paths too, even on POSIX. Only regular,
		// slash-separated relative paths are allowed; never follow links.
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") ||
			path.Clean(name) != name || h.Typeflag != tar.TypeReg || seen[name] || len(seen) >= 64 {
			t.Fatalf("unsafe/duplicate archive member %q (type %d)", name, h.Typeflag)
		}
		m, ok := members[name]
		if !ok || h.Size != m.Bytes || h.Size < 0 || h.Size > 1<<20 {
			t.Fatalf("unexpected archive member/size %q: %d", name, h.Size)
		}
		content, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
		tenantHistoryCheck(t, err)
		if int64(len(content)) != m.Bytes || tenantHistoryDigest(content) != m.SHA256 {
			t.Fatalf("archive member hash/size changed: %s", name)
		}
		dest := filepath.Join(root, filepath.FromSlash(name))
		tenantHistoryCheck(t, os.MkdirAll(filepath.Dir(dest), 0700))
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		tenantHistoryCheck(t, err)
		_, writeErr := f.Write(content)
		closeErr := f.Close()
		tenantHistoryCheck(t, writeErr)
		tenantHistoryCheck(t, closeErr)
		seen[name] = true
	}
	// Drain through the gzip trailer so a corrupt checksum cannot hide behind
	// tar's end-of-archive marker.
	_, err = io.Copy(io.Discard, expanded)
	tenantHistoryCheck(t, err)
	if expanded.N == 0 {
		t.Fatal("archive expansion exceeded 2 MiB")
	}
	if len(seen) != b.memberCount {
		t.Fatalf("extracted %d files, want %d", len(seen), b.memberCount)
	}
	verifyTenantHistoryFiles(t, root, fixture)
	return root
}

func verifyTenantHistoryFiles(t *testing.T, root string, fixture tenantHistoryFixture) {
	t.Helper()
	want := map[string]bool{}
	for _, m := range fixture.Members {
		want[m.Path] = true
		if m.Path == "metadata.sqlite" {
			// SQLite may checkpoint/change headers. Logical records are asserted
			// independently before/after both opens instead of hashing DB pages.
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(m.Path)))
		tenantHistoryCheck(t, err)
		if int64(len(raw)) != m.Bytes || tenantHistoryDigest(raw) != m.SHA256 {
			t.Fatalf("current history reader rewrote/deleted frozen data: %s", m.Path)
		}
	}
	got := map[string]bool{}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		got[filepath.ToSlash(rel)] = true
		return nil
	})
	tenantHistoryCheck(t, err)
	// Called after Close: no WAL bookkeeping, extra agent.json, discovery
	// namespace, duplicate ring files or new tenant association may survive.
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("history reader changed file membership:\ngot: %v\nwant: %v", got, want)
	}
}
