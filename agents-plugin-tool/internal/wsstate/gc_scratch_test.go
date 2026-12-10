package wsstate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestGCScratchRootLink(t *testing.T) {
	for _, junction := range []bool{false, true} {
		t.Run(map[bool]string{false: "symlink", true: "junction"}[junction], func(t *testing.T) {
			if junction && runtime.GOOS != "windows" {
				t.Skip("Windows junction")
			}
			root, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			path := filepath.Join(outside, "abc")
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(path, "data")
			if err := os.WriteFile(target, []byte("precious"), 0600); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(-10 * 24 * time.Hour)
			if err := os.Chtimes(target, at, at); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			if junction {
				if out, err := exec.Command("cmd", "/c", "mklink", "/J", ScratchRootDir(root), outside).CombinedOutput(); err != nil {
					t.Skipf("junction unavailable: %v %s", err, out)
				}
			} else if err := os.Symlink(outside, ScratchRootDir(root)); err != nil {
				t.Skip(err)
			}
			SetScratchOccupancy("abc", 123)
			t.Cleanup(func() { ForgetScratchOccupancy("abc") })
			res := GCScratch(root, ScratchGCOptions{})
			if res.Entries != 0 || res.Bytes != 0 {
				t.Fatalf("removed %+v", res)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "precious" {
				t.Fatalf("outside changed %q %v", data, err)
			}
			if n, ok := ScratchOccupancy("abc"); !ok || n != 123 {
				t.Fatalf("occupancy changed %d %v", n, ok)
			}
		})
	}
}

func TestGCScratch(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                               string
		age, ttl                           time.Duration
		live, child, uncertain, stop, keep bool
	}{
		{"expired", 8 * 24 * time.Hour, 0, false, false, false, false, false},
		{"recent", 6 * 24 * time.Hour, 0, false, false, false, false, true},
		{"grace", time.Hour, time.Minute, false, false, false, false, true},
		{"rootlive", 8 * 24 * time.Hour, 0, true, false, false, false, true},
		{"childlive", 8 * 24 * time.Hour, 0, false, true, false, false, true},
		{"uncertain", 8 * 24 * time.Hour, 0, false, false, true, false, true},
		{"stopped", 8 * 24 * time.Hour, 0, false, false, false, true, true},
		{"Invalid-name", 8 * 24 * time.Hour, 0, false, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			id := tc.name
			ForgetScratchOccupancy(id)
			t.Cleanup(func() { ForgetScratchOccupancy(id) })
			path := filepath.Join(ScratchRootDir(root), id)
			if err := os.MkdirAll(path, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "data"), []byte("hello"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.child {
				if err := os.MkdirAll(filepath.Join(path, "agents", "child"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			at := now.Add(-tc.age)
			if err := filepath.Walk(path, func(p string, _ os.FileInfo, e error) error {
				if e != nil {
					return e
				}
				return os.Chtimes(p, at, at)
			}); err != nil {
				t.Fatal(err)
			}
			res := GCScratch(root, ScratchGCOptions{Now: func() time.Time { return now }, TTL: tc.ttl, LiveUncertain: tc.uncertain, Stop: func() bool { return tc.stop }, Live: func(s string) bool { return tc.live && s == id || tc.child && s == "child" }})
			_, err := os.Lstat(path)
			if (err == nil) != tc.keep {
				t.Fatalf("present=%v want %v", err == nil, tc.keep)
			}
			n, ok := ScratchOccupancy(id)
			if !tc.keep {
				if res.Entries != 1 || res.Bytes != 5 || ok {
					t.Fatalf("result=%+v cache=%d,%v", res, n, ok)
				}
			} else if ValidScratchSegment(id) && !tc.stop {
				if !ok || n != 5 {
					t.Fatalf("cache=%d,%v", n, ok)
				}
			}
		})
	}
}

func TestGCScratchStaleOccupancy(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "absent"}[absent], func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			if !absent {
				if err := os.Mkdir(ScratchRootDir(root), 0755); err != nil {
					t.Fatal(err)
				}
			}
			SetScratchOccupancy("stale", 42)
			t.Cleanup(func() { ForgetScratchOccupancy("stale") })
			GCScratch(root, ScratchGCOptions{})
			if _, ok := ScratchOccupancy("stale"); ok {
				t.Fatal("stale occupancy retained")
			}
		})
	}
}

func TestGCScratchSymlink(t *testing.T) {
	root, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	target := filepath.Join(outside, "precious")
	if err := os.WriteFile(target, make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ScratchRootDir(root), "linked")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(path, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	ForgetScratchOccupancy("linked")
	t.Cleanup(func() { ForgetScratchOccupancy("linked") })
	now := info.ModTime().Add(9 * 24 * time.Hour)
	at := now.Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	res := GCScratch(root, ScratchGCOptions{Now: func() time.Time { return now }})
	if res.Entries != 1 || res.Bytes != info.Size() {
		t.Fatalf("result=%+v want link bytes %d", res, info.Size())
	}
	if body, err := os.ReadFile(target); err != nil || len(body) != 4096 {
		t.Fatalf("outside target damaged: %v", err)
	}
}
