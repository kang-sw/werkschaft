package wsfspipe

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeFindFilters(t *testing.T) {
	v := &filesTestFS{files: fstest.MapFS{"dir/a.txt": {}, "dir/.dot": {}, "dir/sub/b.txt": {}, "other/z": {}}}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"find", "dir", "-name", "*.txt", "-type", "f"}, "dir/a.txt\ndir/sub/b.txt\n"},
		{[]string{"find", "dir", "-maxdepth", "1", "-type", "d"}, "dir\ndir/sub\n"},
		{[]string{"find", "dir", "-maxdepth", "0"}, "dir\n"},
		{[]string{"find", "dir/a.txt", "other/z", "-print0"}, "dir/a.txt\x00other/z\x00"},
		{[]string{"find", "dir", "-name", ".*"}, "dir/.dot\n"},
		{[]string{"find", "--", "dir/a.txt"}, "dir/a.txt\n"},
	} {
		out, status, err, _ := filesTestCall(t, v, "", tc.args...)
		if err != nil || status != 0 || out != tc.want {
			t.Fatalf("%v: out=%q status=%d err=%v", tc.args, out, status, err)
		}
	}
	for _, args := range [][]string{{"find", "-exec", "echo"}, {"find", "-delete"}, {"find", "-L"}, {"find", "-name"}, {"find", "-name", "["}, {"find", "-type", "p"}, {"find", "-maxdepth", "-1"}, {"find", "-maxdepth", "99999999999999999"}, {"find", "-maxdepth"}} {
		out, status, err, _ := filesTestCall(t, v, "", args...)
		if err == nil || status == 0 || out != "" {
			t.Fatalf("malformed %v accepted: %q %d %v", args, out, status, err)
		}
	}
}

func TestPipeFindDeepAndWide(t *testing.T) {
	v := &filesTestFS{files: fstest.MapFS{".": {Mode: fs.ModeDir}}, entries: func(string) ([]Entry, error) { return []Entry{{Name: "d", Type: fs.ModeDir}}, nil }}
	out, status, err, reasons := filesTestCall(t, v, "", "find", ".", "-type", "f")
	if err == nil || status == 0 || out != "" || len(reasons) != 1 || reasons[0] != "files_depth_limit" {
		t.Fatalf("deep: %d %v %v", status, err, reasons)
	}
	_, status, err, reasons = filesTestCall(t, v, "", "find", ".", "-maxdepth", "2")
	if err != nil || status != 0 || len(reasons) != 0 {
		t.Fatalf("bounded depth: %d %v %v", status, err, reasons)
	}
	v.entries = func(string) ([]Entry, error) {
		return []Entry{{Name: strings.Repeat("x", maxWordBytes), Type: fs.ModeDir}}, nil
	}
	_, status, err, _ = filesTestCall(t, v, "", "find", ".")
	if err == nil || status == 0 {
		t.Fatal("path growth accepted")
	}
	v.entries = func(string) ([]Entry, error) {
		entries := make([]Entry, filesEntryLimit+1)
		for at := range entries {
			entries[at] = Entry{Name: "a"}
		}
		return entries, nil
	}
	_, status, err, reasons = filesTestCall(t, v, "", "find", ".")
	if err == nil || status == 0 || len(reasons) != 1 || reasons[0] != "files_traversal_limit" {
		t.Fatalf("wide traversal unbounded: %d %v %v", status, err, reasons)
	}
}

func TestPipeFindSymlinksAndEscapes(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "a", "data")
	pipeTestFile(t, outside, "secret", "hidden")
	pipeTestSymlink(t, dir, filepath.Join(dir, "loop"))
	pipeTestSymlink(t, filepath.Join(dir, "a"), filepath.Join(dir, "link"))
	pipeTestSymlink(t, outside, filepath.Join(dir, "escape"))
	guard := &pipeTestGuard{
		hide: func(_, _ string, e fs.DirEntry) bool { return e.Name() == "escape" },
		path: func(name string) error {
			if strings.Contains(name, string(filepath.Separator)+"escape") {
				return fs.ErrPermission
			}
			return nil
		},
	}
	for _, tc := range []struct{ script, want string }{
		{"find . -type l", "./link\n./loop\n"},
		{"find . -type f", "./a\n"},
		{"find loop -maxdepth 1 -type f", "loop/a\n"},
	} {
		result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: tc.script})
		if err != nil || result.ExitCode != 0 || result.Stdout != tc.want {
			t.Fatalf("%s: %+v %v", tc.script, result, err)
		}
	}
	for _, script := range []string{"find escape -maxdepth 0", "ls -d escape", "stat escape"} {
		result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: script})
		if err != nil || result.ExitCode == 0 || result.Stdout != "" {
			t.Fatalf("explicit escape: %s %+v %v", script, result, err)
		}
	}
}

func TestPipeFindXargsComposition(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "a.txt", "red\nblue\nred\n")
	pipeTestFile(t, dir, "b space.txt", "red\ngreen\n")
	result := pipeShellRun(t, dir, `find . -name '*.txt' -type f -print0 | xargs -0 grep -h red | sort | uniq -c`)
	if result.ExitCode != 0 || result.Stdout != "      3 red\n" {
		t.Fatalf("composed: %+v", result)
	}
}
