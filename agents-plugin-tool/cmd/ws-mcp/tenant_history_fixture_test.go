package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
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

// tenantHistoryRawRecords reads authoritative record bytes without opening the
// metadata store writable, applying schema, or creating sidecars.
func tenantHistoryRawRecords(t *testing.T, root string) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	err := wsmeta.VisitHolderRecords(context.Background(), root, func(replyID string, raw json.RawMessage) error {
		if _, duplicate := out[replyID]; duplicate {
			return fmt.Errorf("duplicate authoritative record %s", replyID)
		}
		out[replyID] = append(json.RawMessage(nil), raw...)
		return nil
	})
	tenantHistoryCheck(t, err)
	return out
}

// projectSettledTenantHistory builds a fresh dashboard root for the settled
// records of a frozen baseline. It copies only the settled raw record bytes
// into compatible metadata and the unchanged original session files. The
// extracted frozen fixture, including the unresolved record and session, is
// never rewritten or deleted.
func projectSettledTenantHistory(t *testing.T, baseline tenantHistoryBaseline, fixture tenantHistoryFixture, sourceRoot string) (string, map[string]json.RawMessage) {
	t.Helper()
	settled := tenantHistorySettledCases(baseline)
	source := tenantHistoryRawRecords(t, sourceRoot)
	if len(source) != len(baseline.replyIDs) {
		t.Fatalf("source metadata records = %d, want %d", len(source), len(baseline.replyIDs))
	}
	for _, replyID := range baseline.replyIDs {
		if _, ok := source[replyID]; !ok {
			t.Fatalf("source metadata record %s missing", replyID)
		}
	}
	root := t.TempDir()
	sourceStore, err := wsmeta.Open(root, wsmeta.Options{CheckpointIdle: -1})
	tenantHistoryCheck(t, err)
	_, err = sourceStore.Cutover(context.Background(), wsmeta.CutoverOptions{})
	tenantHistoryCheck(t, err)
	for _, s := range settled {
		tenantHistoryCheck(t, sourceStore.PutRecord(context.Background(), s.replyID, "fixture-session-generation", source[s.replyID]))
	}
	tenantHistoryCheck(t, sourceStore.Close())
	for _, s := range settled {
		copyTenantHistoryTree(t, filepath.Join(sourceRoot, "sessions", s.replyID), filepath.Join(root, "sessions", s.replyID))
	}
	got := tenantHistoryRawRecords(t, root)
	if len(got) != len(settled) {
		t.Fatalf("projected metadata records = %d, want %d settled", len(got), len(settled))
	}
	for _, s := range settled {
		if !bytes.Equal(got[s.replyID], source[s.replyID]) {
			t.Fatalf("projected raw record %s changed while projecting", s.replyID)
		}
	}
	return root, source
}

func copyTenantHistoryTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, file)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsafe source fixture member %s", file)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o600)
	})
	tenantHistoryCheck(t, err)
}

func settledTenantHistoryFixture(baseline tenantHistoryBaseline, fixture tenantHistoryFixture) tenantHistoryFixture {
	settledIDs := map[string]bool{}
	for _, s := range tenantHistorySettledCases(baseline) {
		settledIDs[s.replyID] = true
	}
	out := fixture
	out.Members = nil
	for _, m := range fixture.Members {
		if m.Path == "metadata.sqlite" {
			out.Members = append(out.Members, m)
			continue
		}
		parts := strings.Split(m.Path, "/")
		if len(parts) >= 3 && parts[0] == "sessions" && settledIDs[parts[1]] {
			out.Members = append(out.Members, m)
		}
	}
	return out
}

// verifyProjectedTenantHistorySessions checks the exact unchanged session file
// membership and bytes after daemon startup, recovery, replay and restart. It
// also proves the unresolved session and any new agent/holder artifact were
// not introduced into the settled projection.
func verifyProjectedTenantHistorySessions(t *testing.T, root string, baseline tenantHistoryBaseline, fixture tenantHistoryFixture) {
	t.Helper()
	settledFixture := settledTenantHistoryFixture(baseline, fixture)
	want := map[string]tenantHistoryMember{}
	for _, m := range settledFixture.Members {
		if m.Path == "metadata.sqlite" {
			continue
		}
		want[m.Path] = m
	}
	got := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "sessions"), func(file string, entry fs.DirEntry, err error) error {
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
	wantSet := map[string]bool{}
	for rel := range want {
		wantSet[rel] = true
	}
	if !reflect.DeepEqual(got, wantSet) {
		t.Fatalf("projected session file membership changed:\ngot:  %v\nwant: %v", got, wantSet)
	}
	for rel, m := range want {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		tenantHistoryCheck(t, err)
		if int64(len(raw)) != m.Bytes || tenantHistoryDigest(raw) != m.SHA256 {
			t.Fatalf("projected session file changed: %s", rel)
		}
	}
	settledIDs := map[string]bool{}
	for _, s := range tenantHistorySettledCases(baseline) {
		settledIDs[s.replyID] = true
	}
	for _, replyID := range baseline.replyIDs {
		if settledIDs[replyID] {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "sessions", replyID)); !os.IsNotExist(err) {
			t.Fatalf("unsettled session %s leaked into settled projection: %v", replyID, err)
		}
	}
}

// tenantHistoryAllowedExtra reports whether an unexpected fixture entry is the
// empty Windows cold-journal pre-creation allowed for WAL metadata stores.
func tenantHistoryAllowedExtra(goos, rel string, info fs.FileInfo) bool {
	return goos == "windows" && rel == "metadata.sqlite-journal" &&
		info != nil && info.Mode().IsRegular() && info.Size() == 0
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
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "metadata.sqlite-journal" && !want[rel] {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !tenantHistoryAllowedExtra(runtime.GOOS, rel, info) {
				t.Fatalf("unexpected fixture entry %s (mode=%v size=%d)", rel, info.Mode(), info.Size())
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		got[rel] = true
		return nil
	})
	tenantHistoryCheck(t, err)
	// Called after Close: no WAL bookkeeping, extra agent.json, discovery
	// namespace, duplicate ring files or new tenant association may survive.
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("history reader changed file membership:\ngot: %v\nwant: %v", got, want)
	}
}

func TestTenantHistoryAllowedExtraJournalRule(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "empty")
	tenantHistoryCheck(t, os.WriteFile(empty, nil, 0o600))
	nonEmpty := filepath.Join(root, "nonempty")
	tenantHistoryCheck(t, os.WriteFile(nonEmpty, []byte("x"), 0o600))
	dir := filepath.Join(root, "dir")
	tenantHistoryCheck(t, os.Mkdir(dir, 0o700))
	stat := func(path string) fs.FileInfo {
		info, err := os.Stat(path)
		tenantHistoryCheck(t, err)
		return info
	}
	emptyInfo := stat(empty)
	if !tenantHistoryAllowedExtra("windows", "metadata.sqlite-journal", emptyInfo) {
		t.Fatal("windows zero-byte regular journal should be allowed")
	}
	for _, tc := range []struct {
		name, goos, rel string
		info            fs.FileInfo
	}{
		{"non-windows", "darwin", "metadata.sqlite-journal", emptyInfo},
		{"non-empty", "windows", "metadata.sqlite-journal", stat(nonEmpty)},
		{"directory", "windows", "metadata.sqlite-journal", stat(dir)},
		{"other-extra", "windows", "metadata.sqlite", emptyInfo},
		{"missing-info", "windows", "metadata.sqlite-journal", nil},
	} {
		if tenantHistoryAllowedExtra(tc.goos, tc.rel, tc.info) {
			t.Fatalf("%s unexpectedly allowed", tc.name)
		}
	}
}
