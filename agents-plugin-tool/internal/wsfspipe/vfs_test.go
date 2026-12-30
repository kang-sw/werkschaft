package wsfspipe

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type pipeTestGuard struct {
	path   func(string) error
	opened func(*os.File, fs.FileInfo) (string, error)
	hide   func(string, string, fs.DirEntry) bool
}

func (g *pipeTestGuard) CheckPath(path string) error {
	if g.path != nil {
		return g.path(path)
	}
	return nil
}

func (g *pipeTestGuard) CheckOpened(f *os.File, info fs.FileInfo) (string, error) {
	if g.opened != nil {
		return g.opened(f, info)
	}
	return f.Name(), nil
}

func (g *pipeTestGuard) HideEntry(dir, opened string, entry fs.DirEntry) bool {
	return g.hide != nil && g.hide(dir, opened, entry)
}

func pipeTestInvocation(t *testing.T, dir string, guard *pipeTestGuard, report func(string)) *invocation {
	t.Helper()
	i, err := newInvocation(context.Background(), Options{Dir: dir, Guard: guard, Report: report})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { i.finish(0) })
	return i
}

func pipeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func pipeTestSymlink(t *testing.T, old, new string) {
	t.Helper()
	if err := os.Symlink(old, new); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink fixture requires host privilege: %v", err)
		}
		t.Fatal(err)
	}
}

func TestPipeVFSAdmission(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	file := pipeTestFile(t, dir, "file", "x")
	var nilGuard *pipeTestGuard
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"missing_guard", Options{Dir: dir}},
		{"nil_guard", Options{Dir: dir, Guard: nilGuard}},
		{"relative", Options{Dir: "relative", Guard: &pipeTestGuard{}}},
		{"empty", Options{Guard: &pipeTestGuard{}}},
		{"file_cwd", Options{Dir: file, Guard: &pipeTestGuard{}}},
		{"missing_cwd", Options{Dir: filepath.Join(dir, "absent"), Guard: &pipeTestGuard{}}},
		{"nul_cwd", Options{Dir: dir + string(rune(0)), Guard: &pipeTestGuard{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if i, err := newInvocation(context.Background(), tc.opts); err == nil {
				i.finish(0)
				t.Fatal("admitted invalid cwd/guard")
			}
		})
	}
	for _, phase := range []string{"path", "opened"} {
		t.Run(phase, func(t *testing.T) {
			sentinel := errors.New("private admission detail")
			g := &pipeTestGuard{}
			if phase == "path" {
				g.path = func(string) error { return sentinel }
			} else {
				g.opened = func(*os.File, fs.FileInfo) (string, error) { return "", sentinel }
			}
			if i, err := newInvocation(context.Background(), Options{Dir: dir, Guard: g}); err == nil {
				i.finish(0)
				t.Fatal("admitted refused cwd")
			} else if strings.Contains(err.Error(), "private") {
				t.Fatal("guard detail escaped")
			}
		})
	}
}

func TestPipeVFSOpenedChecksAndPreStat(t *testing.T) {
	for _, operation := range []string{"open", "stat", "readdir", "cd"} {
		t.Run(operation, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "file", "private content")
			g := &pipeTestGuard{}
			var reportCount atomic.Int32
			i := pipeTestInvocation(t, dir, g, func(string) { reportCount.Add(1) })
			var paths []string
			g.path = func(path string) error {
				paths = append(paths, path)
				return errors.New("private guard detail")
			}
			var err error
			switch operation {
			case "open":
				_, err = i.vfs.Open("missing")
			case "stat":
				_, err = i.vfs.Stat("missing")
			case "readdir":
				_, err = i.vfs.ReadDir("missing")
			case "cd":
				_, err = changeDir(i.vfs, "missing")
			}
			if !errors.Is(err, errGuardDenied) || len(paths) != 1 {
				t.Fatalf("pre-stat guard not authoritative: %v %v", paths, err)
			}
			if result := i.finish(0); result.ExitCode == 0 || reportCount.Load() != 0 {
				t.Fatalf("refusal lost or duplicate report: %+v reports=%d", result, reportCount.Load())
			}
		})
	}
	for _, operation := range []string{"open", "stat", "readdir", "cd"} {
		t.Run("opened_"+operation, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			file := pipeTestFile(t, dir, "file", "private")
			g := &pipeTestGuard{}
			i := pipeTestInvocation(t, dir, g, nil)
			var opened int
			g.opened = func(*os.File, fs.FileInfo) (string, error) {
				opened++
				return "", errors.New("secret opened identity")
			}
			var err error
			switch operation {
			case "open":
				_, err = i.vfs.Open(file)
			case "stat":
				_, err = i.vfs.Stat(file)
			case "readdir":
				_, err = i.vfs.ReadDir(dir)
			case "cd":
				_, err = changeDir(i.vfs, dir)
			}
			if !errors.Is(err, errGuardDenied) || opened != 1 {
				t.Fatalf("unverified use: %d %v", opened, err)
			}
			if result := i.finish(0); result.ExitCode == 0 || result.Stdout != "" {
				t.Fatalf("opened refusal lost: %+v", result)
			}
		})
	}
}

func TestPipeVFSReadStatAndMissing(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "hello")
	g := &pipeTestGuard{}
	i := pipeTestInvocation(t, dir, g, nil)
	var checked atomic.Int32
	g.opened = func(f *os.File, info fs.FileInfo) (string, error) {
		checked.Add(1)
		return f.Name(), nil
	}
	r, err := i.vfs.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(r)
	if err != nil || string(content) != "hello" {
		t.Fatalf("read: %q %v", content, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := i.vfs.Stat("file")
	if err != nil || info.Size() != 5 {
		t.Fatalf("stat: %v %v", info, err)
	}
	if checked.Load() != 2 {
		t.Fatalf("missing opened checks: %d", checked.Load())
	}
	if _, err := i.vfs.Stat("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing error: %v", err)
	}
	if result := i.finish(0); result.ExitCode != 0 {
		t.Fatalf("ordinary missing stat poisoned invocation: %+v", result)
	}
}

func TestPipeVFSRawSymlinkParent(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(outside, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, root, "data", "lexical")
	pipeTestFile(t, outside, "data", "physical")
	pipeTestSymlink(t, sub, filepath.Join(root, "link"))
	// Use an independent OS open of the exact uncleaned spelling as the
	// handle oracle. Win32 resolves '..' lexically before following the link;
	// Unix resolves it relative to the symlink target.
	raw := filepath.FromSlash("link/../data")
	expected := root + string(os.PathSeparator) + raw
	reference, err := os.Open(expected)
	if err != nil {
		t.Fatal(err)
	}
	defer reference.Close()
	referenceInfo, err := reference.Stat()
	if err != nil {
		t.Fatal(err)
	}
	want := "physical"
	if runtime.GOOS == "windows" {
		want = "lexical"
	}
	referenceContent, err := io.ReadAll(reference)
	if err != nil || string(referenceContent) != want {
		t.Fatalf("raw OS open: %q want %q: %v", referenceContent, want, err)
	}
	g := &pipeTestGuard{}
	i := pipeTestInvocation(t, root, g, nil)
	var checked string
	var opened bool
	g.path = func(path string) error { checked = path; return nil }
	g.opened = func(f *os.File, info fs.FileInfo) (string, error) {
		opened = true
		if !os.SameFile(referenceInfo, info) {
			return "", fs.ErrPermission
		}
		return f.Name(), nil
	}
	r, err := i.vfs.Open("link/../data")
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(content) != want {
		t.Fatalf("cleaned before OS open: %q want %q: %v", content, want, err)
	}
	if checked != expected || !opened {
		t.Fatalf("raw path or opened check lost: %q want %q, opened=%v", checked, expected, opened)
	}
}

func TestPipeVFSSymlinkOpenedRefusal(t *testing.T) {
	for _, operation := range []string{"open", "stat", "readdir", "cd"} {
		t.Run(operation, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			outside := wstestutil.CanonicalTempDir(t)
			target := pipeTestFile(t, outside, "data", "private")
			if operation == "readdir" || operation == "cd" {
				target = outside
			}
			pipeTestSymlink(t, target, filepath.Join(root, "link"))
			g := &pipeTestGuard{}
			i := pipeTestInvocation(t, root, g, nil)
			g.opened = func(f *os.File, info fs.FileInfo) (string, error) {
				physical, err := filepath.EvalSymlinks(f.Name())
				if err != nil {
					return "", err
				}
				if physical == target {
					return "", fs.ErrPermission
				}
				return physical, nil
			}
			var err error
			switch operation {
			case "open":
				_, err = i.vfs.Open("link")
			case "stat":
				_, err = i.vfs.Stat("link")
			case "readdir":
				_, err = i.vfs.ReadDir("link")
			case "cd":
				_, err = changeDir(i.vfs, "link")
			}
			if !errors.Is(err, errGuardDenied) {
				t.Fatalf("symlink escape: %v", err)
			}
			if result := i.finish(0); result.ExitCode == 0 {
				t.Fatalf("symlink refusal erased: %+v", result)
			}
		})
	}
}

func TestPipeVFSReadDirFiltering(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, name := range []string{"z", "protected", "a", "escape"} {
		pipeTestFile(t, dir, name, "")
	}
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	g := &pipeTestGuard{}
	i := pipeTestInvocation(t, dir, g, nil)
	g.opened = func(f *os.File, info fs.FileInfo) (string, error) { return "verified-directory", nil }
	var skipped, hidden int
	g.hide = func(raw, opened string, entry fs.DirEntry) bool {
		if raw != dir || opened != "verified-directory" {
			t.Errorf("wrong directory identities: %q %q", raw, opened)
		}
		switch entry.Name() {
		case "protected":
			hidden++
			return true
		case "escape":
			skipped++
			return true
		}
		return false
	}
	entries, err := i.vfs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Name: "a"}, {Name: "d", Type: fs.ModeDir}, {Name: "z"}}
	if !reflect.DeepEqual(entries, want) || skipped != 1 || hidden != 1 {
		t.Fatalf("entries=%+v skips=%d hidden=%d", entries, skipped, hidden)
	}
	if i.input != 0 || i.dirBytes == 0 {
		t.Fatalf("directory accounting: content=%d metadata=%d", i.input, i.dirBytes)
	}
	if result := i.finish(0); result.ExitCode != 0 {
		t.Fatalf("hidden entries failed enumeration: %+v", result)
	}
}

func TestPipeVFSChangeDirIndependent(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, dir, "data", "root")
	pipeTestFile(t, sub, "data", "child")
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
	child, err := changeDir(i.vfs, "sub")
	if err != nil {
		t.Fatal(err)
	}
	if i.vfs.Dir() != dir || child.Dir() != sub {
		t.Fatalf("cwd mutation: %q %q", i.vfs.Dir(), child.Dir())
	}
	for _, tc := range []struct {
		v    VFS
		want string
	}{{child, "child"}, {i.vfs, "root"}} {
		r, err := tc.v.Open("data")
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(got) != tc.want {
			t.Fatalf("scoped cwd read: %q %v", got, err)
		}
	}
	if i.input != len("rootchild") {
		t.Fatalf("child budget not shared: %d", i.input)
	}
	if _, err := changeDir(child, "data"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("cd accepted file: %v", err)
	}
}

func TestPipeVFSNormalizeWindowsPath(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"/c/work/link/../file", "C:/work/link/../file"},
		{"/Z", "Z:/"},
		{"/d/", "D:/"},
		{"c:\\work\\link\\..\\file", "C:/work/link/../file"},
		{"c:relative", "C:relative"},
		{"//server/share/link/../file", "//server/share/link/../file"},
		{"/ordinary/path", "/ordinary/path"},
		{"relative/link/../file", "relative/link/../file"},
	} {
		if got := normalizeWindowsPath(tc.raw); got != tc.want {
			t.Errorf("%q -> %q want %q", tc.raw, got, tc.want)
		}
	}
}

func TestPipeVFSConcurrentAccess(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "hello")
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
	var wg sync.WaitGroup
	for n := 0; n < 12; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 4; n++ {
				r, err := i.vfs.Open("file")
				if err != nil {
					t.Error(err)
					return
				}
				data, err := io.ReadAll(r)
				r.Close()
				if err != nil || string(data) != "hello" {
					t.Errorf("read %q %v", data, err)
					return
				}
				if _, err := i.vfs.Stat("file"); err != nil {
					t.Error(err)
					return
				}
				if _, err := i.vfs.ReadDir("."); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "concurrent filesystem stages joined", done)
	if i.input != 12*4*5 {
		t.Fatalf("lost read accounting: %d", i.input)
	}
	if result := i.finish(0); result.ExitCode != 0 {
		t.Fatalf("concurrent access failed: %+v", result)
	}
}

func TestPipeVFSNativeWindowsPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("native Windows path adapter")
	}
	for _, tc := range []struct{ raw, want string }{
		{"/c/work/link/../file", "C:\\work\\link\\..\\file"},
		{"/Z", "Z:\\"},
		{"c:\\work\\link\\..\\file", "c:\\work\\link\\..\\file"},
		{"c:/work/link/../file", "c:\\work\\link\\..\\file"},
		{"c:relative", "c:relative"},
		{"//server/share/link/../file", "\\\\server\\share\\link\\..\\file"},
		{"relative/link/../file", "relative\\link\\..\\file"},
	} {
		if got := NativePath(tc.raw); got != tc.want {
			t.Errorf("%q -> %q want %q", tc.raw, got, tc.want)
		}
	}
}
