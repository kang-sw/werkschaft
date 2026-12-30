package wsfspipe

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeVFSWindowsDevicePaths(t *testing.T) {
	for _, path := range []string{
		"C:/NUL", "C:/CON.txt", "C:/aux ", "C:/COM1", "C:/LPT9.txt",
		"C:/COM¹", "C:/file:stream", "//./pipe/name", "//?/GLOBALROOT/Device/x",
		"/??/C:/secret", "//server/share/PRN",
	} {
		if err := platformPathError(path); err == nil {
			t.Errorf("allowed device/stream path %q", path)
		}
	}
	for _, path := range []string{"C:/file", "C:/normal/sub", "//server/share/file"} {
		if err := platformPathError(path); err != nil {
			t.Errorf("rejected normal path %q", path)
		}
	}
}

func TestPipeVFSWindowsShellDriveAdmission(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "data", "hello")
	slash := filepath.ToSlash(dir)
	if len(slash) < 3 || slash[1] != ':' {
		t.Skip("fixture resides on UNC path")
	}
	shellDir := "/" + strings.ToLower(slash[:1]) + slash[2:]
	i, err := newInvocation(context.Background(), Options{Dir: shellDir, Guard: &pipeTestGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	defer i.finish(0)
	r, err := i.vfs.Open(shellDir + "/data")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	content, err := io.ReadAll(r)
	if err != nil || string(content) != "hello" {
		t.Fatalf("drive normalization: %q %v", content, err)
	}
	if _, err := i.vfs.Stat("C:relative"); err == nil {
		t.Fatal("drive-relative path admitted")
	}
	child, err := changeDir(i.vfs, shellDir)
	if err != nil || filepath.VolumeName(child.Dir()) == "" {
		t.Fatalf("cd drive normalization: %v %v", child, err)
	}
	if info, err := i.vfs.Stat(shellDir + "/data"); err != nil || info.Mode()&os.ModeType != 0 {
		t.Fatalf("stat drive normalization: %v %v", info, err)
	}
}

func TestPipeVFSWindowsNativeCwd(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := pipeTestFile(t, sub, "data", "hello")
	for _, cwd := range []string{dir, filepath.ToSlash(dir)} {
		t.Run(cwd, func(t *testing.T) {
			g := &pipeTestGuard{}
			i := pipeTestInvocation(t, cwd, g, nil)
			if i.vfs.Dir() != dir {
				t.Fatalf("native cwd: %q want %q", i.vfs.Dir(), dir)
			}
			var checked string
			g.path = func(path string) error { checked = path; return nil }
			r, err := i.vfs.Open("sub/data")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			content, err := io.ReadAll(r)
			if err != nil || string(content) != "hello" || checked != file {
				t.Fatalf("native relative open: %q %v path=%q want %q", content, err, checked, file)
			}
			for _, raw := range []string{"sub/link/../data", filepath.ToSlash(dir) + "/sub/link/../data"} {
				got, err := i.vfs.(*guardedVFS).absolute(raw)
				want := sub + "\\link\\..\\data"
				if err != nil || got != want {
					t.Fatalf("raw segments: %q want %q: %v", got, want, err)
				}
			}
			for _, raw := range []string{"C:relative", "/relative", "\\relative"} {
				if _, err := i.vfs.Stat(raw); err == nil {
					t.Fatalf("host-dependent path admitted: %q", raw)
				}
			}
		})
	}
}
