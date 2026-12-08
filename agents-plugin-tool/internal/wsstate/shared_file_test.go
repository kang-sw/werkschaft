package wsstate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sharedCheckCounts(t *testing.T, before map[string]int64, op string, want int64) {
	t.Helper()
	after := FileIOCounters()
	if n := after["file_io_"+op] - before["file_io_"+op]; n != want {
		t.Fatalf("%s count = %d, want %d", op, n, want)
	}
	var sites int64
	for k, v := range after {
		if strings.HasPrefix(k, "file_io_site:") && strings.HasSuffix(k, ":"+op) {
			delta := v - before[k]
			if delta != 0 && !strings.Contains(k, "/shared_file_test.go:") && !strings.Contains(k, "/shared_file_windows_test.go:") {
				t.Fatalf("wrong caller: %s", k)
			}
			sites += delta
		}
	}
	if sites != want {
		t.Fatalf("site counts = %d, want %d", sites, want)
	}
}
func sharedAppend(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := OpenAppendShared(path, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
func sharedWrite(t *testing.T, f *os.File, s string) {
	t.Helper()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}
func TestSharedAppendReplace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	before := FileIOCounters()
	a := sharedAppend(t, src)
	b := sharedAppend(t, src)
	sharedCheckCounts(t, before, "open_file", 2)
	sharedWrite(t, a, "one\n")
	sharedWrite(t, b, "two\n")
	d := sharedAppend(t, dst)
	sharedWrite(t, d, "old\n")
	before = FileIOCounters()
	if err := ReplaceFileOnce(src, dst); err != nil {
		t.Fatal(err)
	}
	sharedCheckCounts(t, before, "atomic_replace", 1)
	sharedWrite(t, a, "three\n")
	fresh := sharedAppend(t, src)
	sharedWrite(t, fresh, "new\n")
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "one\ntwo\nthree\n" {
		t.Fatalf("dst = %q, %v", data, err)
	}
	data, err = os.ReadFile(src)
	if err != nil || string(data) != "new\n" {
		t.Fatalf("src = %q, %v", data, err)
	}
}
func TestSharedIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	f := sharedAppend(t, path)
	sharedWrite(t, f, "hello\n")
	a, err := StatHandle(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := StatPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == (FileID{}) || a.ID != b.ID || a.Size != 6 || b.Size != 6 || a.ModTime.IsZero() || b.ModTime.IsZero() {
		t.Fatalf("stamps: %+v %+v", a, b)
	}
	before := FileIOCounters()
	same, err := SameFileAsPath(f, path)
	if err != nil || !same {
		t.Fatalf("same=%v err=%v", same, err)
	}
	sharedCheckCounts(t, before, "stat", 1)
	sharedCheckCounts(t, before, "open", 0)
	replacement := filepath.Join(dir, "replacement")
	sharedAppend(t, replacement)
	if err := ReplaceFileOnce(replacement, path); err != nil {
		t.Fatal(err)
	}
	b, err = StatPath(path)
	if err != nil || b.ID == a.ID {
		t.Fatalf("replacement: %+v %v", b, err)
	}
	before = FileIOCounters()
	same, err = SameFileAsPath(f, path)
	if err != nil || same {
		t.Fatalf("replaced same=%v err=%v", same, err)
	}
	same, err = SameFileAsPath(f, filepath.Join(dir, "absent"))
	if err != nil || same {
		t.Fatalf("missing same=%v err=%v", same, err)
	}
	sharedCheckCounts(t, before, "stat", 2)
	sharedCheckCounts(t, before, "open", 0)
	_, err = StatPath(filepath.Join(dir, "missing", "file"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing stat: %v", err)
	}
}
func TestReadFileShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	before := FileIOCounters()
	data, err := ReadFileShared(path)
	if err != nil || string(data) != "hello" {
		t.Fatalf("read=%q %v", data, err)
	}
	_, err = ReadFileShared(path + ".missing")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	sharedCheckCounts(t, before, "read_file", 2)
	sharedCheckCounts(t, before, "open", 0)
}
