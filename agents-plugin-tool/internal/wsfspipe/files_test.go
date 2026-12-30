package wsfspipe

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type filesTestFS struct {
	files     fstest.MapFS
	statNames []string
	denied    string
	entries   func(string) ([]Entry, error)
}

func (v *filesTestFS) Dir() string                             { return "." }
func (v *filesTestFS) Open(name string) (io.ReadCloser, error) { return v.files.Open(name) }
func (v *filesTestFS) Stat(name string) (fs.FileInfo, error) {
	v.statNames = append(v.statNames, name)
	if name == v.denied {
		return nil, fs.ErrPermission
	}
	return fs.Stat(v.files, name)
}
func (v *filesTestFS) ReadDir(name string) ([]Entry, error) {
	if v.entries != nil {
		return v.entries(name)
	}
	entries, err := fs.ReadDir(v.files, name)
	var out []Entry
	for _, entry := range entries {
		out = append(out, Entry{Name: entry.Name(), Type: entry.Type()})
	}
	return out, err
}

func filesTestCall(t *testing.T, vfs VFS, input string, args ...string) (string, int, error, []string) {
	t.Helper()
	if vfs == nil {
		vfs = &filesTestFS{}
	}
	var out bytes.Buffer
	b := &textTestBudget{}
	ctx := context.WithValue(context.Background(), commandTableKey{}, commandTable(coreBuiltins))
	status, err := coreBuiltins[args[0]](ctx, vfs, strings.NewReader(input), &out, io.Discard, b, args, nil)
	return out.String(), status, err, b.reasons
}

func TestPipeFilesPaths(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"basename", "/a/b.txt", ".txt"}, "b\n"},
		{[]string{"basename", "-as.txt", "/a/b.txt", "/c.txt/"}, "b\nc\n"},
		{[]string{"basename", "-a", "", "/", "a/../b", `a\b`}, "\n/\nb\na\\b\n"},
		{[]string{"basename", "b", "b"}, "b\n"},
		{[]string{"basename", "-z", "--", "-name"}, "-name\x00"},
		{[]string{"dirname", "", "/", "a", "/a/b///", "a/../b", `a\b`}, ".\n/\n.\n/a\na/..\n.\n"},
		{[]string{"dirname", "-z", "--", "-x"}, ".\x00"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out, status, err, _ := filesTestCall(t, nil, "", tc.args...)
			if err != nil || status != 0 || out != tc.want {
				t.Fatalf("status=%d err=%v out=%q want=%q", status, err, out, tc.want)
			}
		})
	}
}

func TestPipeFilesListStat(t *testing.T) {
	v := &filesTestFS{files: fstest.MapFS{
		"dir/a": {Data: []byte("abc")}, "dir/.dot": {Data: []byte("x")}, "dir/sub/b": {Data: []byte("z")},
	}}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"ls", "dir"}, "a\nsub\n"},
		{[]string{"ls", "-a1", "dir"}, ".dot\na\nsub\n"},
		{[]string{"ls", "-d", "dir"}, "dir\n"},
		{[]string{"stat", "-c", "%n %s %F %%", "dir/a"}, "dir/a 3 regular file %\n"},
		{[]string{"stat", "--format=%s", "dir/a", "dir/.dot"}, "3\n1\n"},
	} {
		out, status, err, _ := filesTestCall(t, v, "", tc.args...)
		if err != nil || status != 0 || out != tc.want {
			t.Fatalf("%v: status=%d err=%v out=%q", tc.args, status, err, out)
		}
	}
	out, status, err, _ := filesTestCall(t, v, "", "ls", "-l1", "dir/a")
	if err != nil || status != 0 || !strings.HasSuffix(out, " 3 dir/a\n") {
		t.Fatalf("long listing %q %d %v", out, status, err)
	}
	out, status, err, _ = filesTestCall(t, v, "", "stat", "dir/a")
	if err != nil || status != 0 || !strings.Contains(out, "Size: 3") {
		t.Fatalf("stat %q %d %v", out, status, err)
	}
}

func TestPipeFilesMalformed(t *testing.T) {
	for _, args := range [][]string{
		{"ls", "-R"}, {"ls", "--bad"}, {"stat"}, {"stat", "-c"}, {"stat", "-c", "%", "a"}, {"stat", "-c", "%q", "a"},
		{"basename"}, {"basename", "a", "b", "c"}, {"basename", "-s"}, {"dirname"}, {"dirname", "-x"},
	} {
		out, status, err, _ := filesTestCall(t, &filesTestFS{}, "", args...)
		if status == 0 || err == nil || out != "" {
			t.Fatalf("%v accepted: %q %d %v", args, out, status, err)
		}
	}
	name := strings.Repeat("x", maxWordBytes+1)
	_, status, err, _ := filesTestCall(t, nil, "", "basename", name)
	if status == 0 || err == nil {
		t.Fatal("oversized argument accepted")
	}
}

func TestPipeFilesVisibilityAndGuard(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, name := range []string{"a", ".dot", "protected"} {
		pipeTestFile(t, dir, name, "data")
	}
	guard := &pipeTestGuard{
		hide: func(_, _ string, e fs.DirEntry) bool { return e.Name() == "protected" },
		path: func(name string) error {
			if filepath.Base(name) == "protected" {
				return fs.ErrPermission
			}
			return nil
		},
	}
	for _, tc := range []struct{ script, want string }{
		{"ls -a", ".dot\na\n"}, {"find . -type f", "./.dot\n./a\n"},
	} {
		result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: tc.script})
		if err != nil || result.ExitCode != 0 || result.Stdout != tc.want {
			t.Fatalf("%s: %+v %v", tc.script, result, err)
		}
	}
	for _, script := range []string{"stat protected", "ls -d protected", "find protected -maxdepth 0", "echo protected | xargs stat"} {
		result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: script})
		if err != nil || result.ExitCode == 0 || result.Stdout != "" {
			t.Fatalf("%s bypass: %+v %v", script, result, err)
		}
	}
}

func TestPipeFilesSymlinkListing(t *testing.T) {
	v := &filesTestFS{files: fstest.MapFS{"dir": {Mode: fs.ModeDir}}, entries: func(string) ([]Entry, error) { return []Entry{{Name: "link", Type: fs.ModeSymlink}}, nil }}
	out, status, err, _ := filesTestCall(t, v, "", "ls", "-l", "dir")
	if err != nil || status != 0 || out != "L--------- - link\n" || len(v.statNames) != 1 {
		t.Fatalf("link dereference: %q %d %v %v", out, status, err, v.statNames)
	}
}

func TestPipeFilesUnixBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslash is a Windows separator")
	}
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, `a\b`, "xyz")
	result := pipeShellRun(t, dir, `find . -type f -print0 | xargs -0 stat -c '%n %s'`)
	if result.ExitCode != 0 || result.Stdout != "./a\\b 3\n" {
		t.Fatalf("literal backslash: %+v", result)
	}
}

func TestPipeFilesLimitsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, name := range []string{"ls", "stat", "find", "basename", "dirname"} {
		var out bytes.Buffer
		_, err := coreBuiltins[name](ctx, &filesTestFS{}, strings.NewReader(""), &out, io.Discard, &textTestBudget{}, []string{name, "a"}, nil)
		if err == nil || out.Len() != 0 {
			t.Fatalf("%s ignored cancellation", name)
		}
	}
	b := &textTestBudget{}
	w := filesWork{entries: filesEntryLimit}
	if err := w.charge(context.Background(), b, "a"); err == nil || len(b.reasons) != 1 {
		t.Fatal("entry work limit missing")
	}
	for _, name := range []string{"..", ".", "a/b", "\x00"} {
		if _, err := filesChild(".", name); err == nil {
			t.Fatalf("invalid entry %q", name)
		}
	}
	info, err := fs.Stat(fstest.MapFS{"a": {Data: []byte("x")}}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := statFormat(strings.Repeat("%n", 32), strings.Repeat("a", maxWordBytes), info); err == nil {
		t.Fatal("stat repeated name expansion unbounded")
	}
}
