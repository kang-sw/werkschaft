package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// useDownloads points the dump save at a fresh folder for one test.
func useDownloads(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Downloads")
	old := frontendDumpDownloads
	frontendDumpDownloads = func() (string, error) { return dir, nil }
	t.Cleanup(func() { frontendDumpDownloads = old })
	return dir
}

func TestFrontendDumpSaveWritesToDownloads(t *testing.T) {
	dir := useDownloads(t)
	f := startPageFixture(t)
	zip := append([]byte("PK\x03\x04"), bytes.Repeat([]byte{9}, 2048)...)
	name := "werkschaft-frontend-dump-20261129-103456.zip"
	code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?save=1&name="+name, f.base, "same-origin", zip)
	if code != http.StatusOK {
		t.Fatalf("POST save = %d: %s", code, raw)
	}
	var got struct {
		Path  string `json:"path"`
		Name  string `json:"name"`
		Bytes int    `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Path != filepath.Join(dir, name) || got.Name != name || got.Bytes != len(zip) {
		t.Fatalf("reply = %+v", got)
	}
	disk, err := os.ReadFile(got.Path)
	if err != nil || !bytes.Equal(disk, zip) {
		t.Fatalf("file on disk: err=%v, %d bytes", err, len(disk))
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(got.Path); info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	}
	// Saving never fills the in-memory echo slot.
	if f.d.frontendDump.held() {
		t.Error("a disk save must not hold the dump in RAM")
	}

	// A taken name is never overwritten: the next save gets " (1)", then " (2)".
	for i, want := range []string{"werkschaft-frontend-dump-20261129-103456 (1).zip", "werkschaft-frontend-dump-20261129-103456 (2).zip"} {
		code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?save=1&name="+name, f.base, "same-origin", append(zip, byte(i)))
		if code != http.StatusOK || !strings.Contains(raw, `"name":"`+want+`"`) {
			t.Fatalf("repeat %d = %d %s", i, code, raw)
		}
	}
	if again, _ := os.ReadFile(filepath.Join(dir, name)); !bytes.Equal(again, zip) {
		t.Error("the first dump was overwritten")
	}
}

func TestFrontendDumpSaveNamesAreNeverTraversal(t *testing.T) {
	dir := useDownloads(t)
	f := startPageFixture(t)
	zip := []byte("PK\x03\x04data")
	for _, name := range []string{"../../evil.zip", "..%2F..%2Fevil.zip", "a/b.zip", "C%3A%5Cevil.zip", "evil.zip"} {
		code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?save=1&name="+name, f.base, "same-origin", zip)
		if code != http.StatusOK || !strings.Contains(raw, `"name":"werkschaft-frontend-dump-`) {
			t.Fatalf("name %q = %d %s", name, code, raw)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !frontendDumpNameRE.MatchString(strings.Split(e.Name(), " (")[0]+".zip") && !frontendDumpNameRE.MatchString(e.Name()) {
			t.Errorf("unexpected file %q in Downloads", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.zip")); err == nil {
		t.Error("a name escaped the Downloads folder")
	}
}

func TestFrontendDumpSaveGuards(t *testing.T) {
	dir := useDownloads(t)
	f := startPageFixture(t)
	zip := []byte("PK\x03\x04data")
	url := f.base + frontendDumpRoute + "?save=1"
	for _, origin := range []string{"", "null", "http://evil.example"} {
		if code, _ := fdumpPost(t, url, origin, "same-origin", zip); code != http.StatusForbidden {
			t.Errorf("Origin %q = %d, want 403", origin, code)
		}
	}
	if code, _ := fdumpPost(t, url, f.base, "cross-site", zip); code != http.StatusForbidden {
		t.Errorf("cross-site = %d, want 403", code)
	}
	if code, _ := fdumpPost(t, url, f.base, "same-origin", []byte("not a zip")); code != http.StatusBadRequest {
		t.Errorf("non-zip = %d, want 400", code)
	}
	remote := httptest.NewRequest(http.MethodPost, frontendDumpRoute+"?save=1", bytes.NewReader(zip))
	remote.RemoteAddr = "203.0.113.9:54321"
	remote.Header.Set("Origin", f.base)
	remote.Header.Set("Content-Type", "application/zip")
	rec := httptest.NewRecorder()
	f.d.handleFrontendDump(rec, remote)
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-local caller = %d, want 404 (the page then falls back to a client download)", rec.Code)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a refused request wrote %d file(s)", len(entries))
	}
	oversize := httptest.NewRequest(http.MethodPost, frontendDumpRoute+"?save=1", strings.NewReader("PK\x03\x04"))
	oversize.RemoteAddr = "127.0.0.1:4242"
	oversize.Host = "127.0.0.1"
	oversize.Header.Set("Origin", "http://127.0.0.1")
	oversize.Header.Set("Content-Type", "application/zip")
	oversize.ContentLength = frontendDumpMaxBytes + 1
	rec = httptest.NewRecorder()
	f.d.handleFrontendDump(rec, oversize)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize = %d, want 413", rec.Code)
	}
}

func TestFrontendDumpSaveReportsRealFailures(t *testing.T) {
	f := startPageFixture(t)
	zip := []byte("PK\x03\x04data")
	// The Downloads path is a regular file: nothing can be created in it.
	blocker := filepath.Join(t.TempDir(), "Downloads")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := frontendDumpDownloads
	frontendDumpDownloads = func() (string, error) { return blocker, nil }
	t.Cleanup(func() { frontendDumpDownloads = old })
	code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?save=1", f.base, "same-origin", zip)
	if code != http.StatusInternalServerError || strings.Contains(raw, `"path"`) || strings.Contains(raw, blocker) || strings.Contains(raw, "Downloads") {
		t.Fatalf("unwritable folder = %d %s, want a 500 without a path", code, raw)
	}
	frontendDumpDownloads = func() (string, error) { return "", os.ErrNotExist }
	if code, _ := fdumpPost(t, f.base+frontendDumpRoute+"?save=1", f.base, "same-origin", zip); code != http.StatusInternalServerError {
		t.Errorf("no Downloads folder = %d, want 500", code)
	}
}

func TestSaveFrontendDumpCreatesFolderAndBoundsSuffixes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "Downloads")
	name := "werkschaft-frontend-dump-20261129-103456.zip"
	path, err := saveFrontendDump(dir, name, []byte("PK\x03\x04a"))
	if err != nil || path != filepath.Join(dir, name) {
		t.Fatalf("first save = %q, %v", path, err)
	}
	for n := 1; n <= frontendDumpSuffixMax; n++ {
		if _, err := saveFrontendDump(dir, name, []byte("PK\x03\x04")); err != nil {
			t.Fatalf("save %d: %v", n, err)
		}
	}
	if _, err := saveFrontendDump(dir, name, []byte("PK\x03\x04")); err == nil {
		t.Error("the suffix search must be bounded")
	}
}

// A dangling symlink at the dump's name is never written through: O_EXCL refuses to follow it, so the
// save moves on to the next free name and the link's target stays absent.
func TestSaveFrontendDumpRefusesDanglingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim.txt")
	name := "werkschaft-frontend-dump-20261129-103456.zip"
	if err := os.Symlink(victim, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	path, err := saveFrontendDump(dir, name, []byte("PK\x03\x04data"))
	if err != nil || filepath.Base(path) != "werkschaft-frontend-dump-20261129-103456 (1).zip" {
		t.Fatalf("save = %q, %v", path, err)
	}
	if _, err := os.Lstat(victim); err == nil {
		t.Error("the save followed a dangling symlink and created its target")
	}
}
