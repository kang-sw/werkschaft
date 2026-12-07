package wsattach

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestSnapshotImmutableCopy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.txt")
	original := []byte("snapshot me\n")
	writeTestFile(t, path, original)
	res, err := Resolve(path, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	dir := filepath.Join(root, "copies")
	snap, err := TakeSnapshot(res, dir)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, []byte("changed"))
	b, err := os.ReadFile(snap.Path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(original)
	if !bytes.Equal(b, original) || snap.SHA256 != hex.EncodeToString(hash[:]) || snap.Size != int64(len(original)) || snap.Mime != "text/plain" || snap.Kind != "file" || snap.Name != "source.txt" {
		t.Fatalf("snapshot %+v, data %q", snap, b)
	}
	if runtime.GOOS != "windows" {
		for _, tc := range []struct {
			path string
			mode os.FileMode
		}{{dir, 0700}, {snap.Path, 0600}} {
			info, err := os.Stat(tc.path)
			if err != nil || info.Mode().Perm() != tc.mode {
				t.Fatalf("permissions %s %v %v", tc.path, info, err)
			}
		}
	}
}
func TestSnapshotRejectsGrowthAndCleansPartial(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source")
	writeTestFile(t, path, nil)
	res, err := Resolve(path, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(MaxPlaintext + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	dir := filepath.Join(root, "copies")
	if _, err := TakeSnapshot(res, dir); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial snapshots: %v %v", entries, err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("fixture read error") }

type observingReader struct {
	data   *strings.Reader
	target string
	t      *testing.T
}

func (r observingReader) Read(b []byte) (int, error) {
	r.t.Helper()
	old, err := os.ReadFile(r.target)
	if err != nil || string(old) != "old" {
		r.t.Fatalf("partial destination exposed: %q %v", old, err)
	}
	return r.data.Read(b)
}
func TestStageAtomicRetryAndNames(t *testing.T) {
	inbox := t.TempDir()
	job := "job../../id"
	hash := sha256.Sum256([]byte(job))
	prefix := hex.EncodeToString(hash[:8]) + "-r1."
	for _, tc := range []struct{ name, mime, ext string }{{"a.foo", "image/png", "png"}, {"a.png", "image/jpeg", "jpg"}, {"a", "image/gif", "gif"}, {"a", "image/webp", "webp"}, {"../../A.TXT", "text/plain", "txt"}, {"a.longextension", "text/plain", "bin"}, {"a.É", "text/plain", "bin"}, {"a.SVG", "image/svg+xml", "svg"}} {
		p, err := Stage(inbox, job, 1, tc.name, tc.mime, strings.NewReader("old"))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(p) != prefix+tc.ext || filepath.Dir(p) != wsinbox.AttachmentsDir(inbox) || !wsinbox.StagedAttachmentName(filepath.Base(p)) {
			t.Fatalf("staged path %s", p)
		}
		p2, err := Stage(inbox, job, 1, tc.name, tc.mime, observingReader{strings.NewReader("new"), p, t})
		if err != nil || p2 != p {
			t.Fatal(p2, err)
		}
		data, err := os.ReadFile(p)
		if err != nil || string(data) != "new" {
			t.Fatalf("retry data %q %v", data, err)
		}
		if _, err := Stage(inbox, job, 1, tc.name, tc.mime, failingReader{}); err == nil {
			t.Fatal("accepted read error")
		}
		data, _ = os.ReadFile(p)
		if string(data) != "new" {
			t.Fatal("failed write damaged existing destination")
		}
	}
	for _, idx := range []int{0, 9} {
		if _, err := Stage(inbox, job, idx, "a", "text/plain", strings.NewReader("")); err == nil {
			t.Fatal("invalid index")
		}
	}
	entries, err := os.ReadDir(wsinbox.AttachmentsDir(inbox))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".remote-") {
			t.Fatal("leaked temp")
		}
	}
	if _, err := Stage(inbox, job, 2, "big", "text/plain", io.LimitReader(zeroReader{}, MaxPlaintext+1)); err == nil {
		t.Fatal("accepted oversized reader")
	}
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) { clear(b); return len(b), nil }
