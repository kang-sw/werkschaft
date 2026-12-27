package wsgocache

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// trimNow anchors every fixture: mtimes are set relative to it, and it lies
// after the wall clock, so files a test creates mid-trim look old.
var trimNow = time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)

const trimProtect = time.Hour

type trimFile struct {
	rel  string
	size int
	age  time.Duration
}

func writeTrimFiles(t *testing.T, root string, files ...trimFile) {
	t.Helper()
	for _, f := range files {
		path := filepath.Join(root, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), f.size), 0o644); err != nil {
			t.Fatal(err)
		}
		setTrimAge(t, path, f.age)
	}
}

func setTrimAge(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := trimNow.Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func trimExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// trimRecorder is a RemoveFile that records root-relative slash paths, fails
// the configured entries without removing them, and runs a side effect right
// after removing the configured entry.
type trimRecorder struct {
	root  string
	calls []string
	fail  map[string]error
	on    map[string]func()
}

func (r *trimRecorder) remove(path string) error {
	rel, err := filepath.Rel(r.root, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	r.calls = append(r.calls, rel)
	if err, ok := r.fail[rel]; ok {
		return err
	}
	err = os.Remove(path)
	if f := r.on[rel]; f != nil {
		f()
	}
	return err
}

func trimOptions(maxBytes int64, r *trimRecorder) Options {
	return Options{MaxBytes: maxBytes, Protect: trimProtect, Now: trimNow, RemoveFile: r.remove}
}

func checkTrimStats(t *testing.T, got, want Stats) {
	t.Helper()
	if got != want {
		t.Fatalf("stats = %+v, want %+v", got, want)
	}
}

func checkTrimCalls(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RemoveFile calls = %q, want %q", got, want)
	}
}

func TestTrimTarget(t *testing.T) {
	for _, tc := range []struct{ max, want int64 }{
		{0, 0}, {5, 4}, {7, 5}, {15 << 30, 12 << 30}, {math.MaxInt64, 7378697629483820645},
	} {
		if got := Target(tc.max); got != tc.want {
			t.Errorf("Target(%d) = %d, want %d", tc.max, got, tc.want)
		}
	}
}

func TestTrimRefusesUnsafeSetupBeforeTraversal(t *testing.T) {
	refused := errors.New("validate refused")
	for _, tc := range []struct {
		name      string
		root      func(t *testing.T, base string) string
		opts      func(o *Options, stop chan struct{})
		wantErr   string
		target    error
		validated bool
	}{
		{name: "zero cap", opts: func(o *Options, _ chan struct{}) { o.MaxBytes = 0 }, wantErr: "invalid go cache trim limits"},
		{name: "negative protect", opts: func(o *Options, _ chan struct{}) { o.Protect = -1 }, wantErr: "invalid go cache trim limits"},
		{name: "relative root", root: func(*testing.T, string) string { return "cache" }, wantErr: "unsafe go cache directory"},
		{name: "unclean root", root: func(_ *testing.T, base string) string {
			return base + string(filepath.Separator) + "cache" + string(filepath.Separator) + "."
		}, wantErr: "unsafe go cache directory"},
		{name: "missing root", root: func(_ *testing.T, base string) string { return filepath.Join(base, "missing") }},
		{name: "root is a file", root: func(t *testing.T, base string) string {
			writeTrimFiles(t, base, trimFile{rel: "file", size: 1, age: 5 * time.Hour})
			return filepath.Join(base, "file")
		}, wantErr: "unsafe go cache directory"},
		{name: "root is a symlink", root: func(t *testing.T, base string) string {
			link := filepath.Join(base, "link")
			symlinkOrSkip(t, filepath.Join(base, "cache"), link)
			return link
		}, wantErr: "unsafe go cache directory"},
		{name: "stopped before start", opts: func(_ *Options, stop chan struct{}) { close(stop) }, target: ErrStopped},
		{name: "validate refusal", opts: func(o *Options, _ chan struct{}) {
			o.ValidateRoot = func(string) error { return refused }
		}, target: refused, validated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			cache := filepath.Join(base, "cache")
			writeTrimFiles(t, cache, trimFile{rel: "00/a", size: 10, age: 5 * time.Hour})
			root := cache
			if tc.root != nil {
				root = tc.root(t, base)
			}
			r := &trimRecorder{root: root}
			stop := make(chan struct{})
			opts := trimOptions(1, r)
			opts.Stop = stop
			if tc.opts != nil {
				tc.opts(&opts, stop)
			}
			validated := false
			if v := opts.ValidateRoot; v != nil {
				opts.ValidateRoot = func(got string) error {
					validated = got == root
					return v(got)
				}
			}
			st, err := Trim(root, opts)
			switch {
			case tc.target != nil:
				if !errors.Is(err, tc.target) {
					t.Fatalf("err = %v, want %v", err, tc.target)
				}
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			case err != nil:
				t.Fatalf("err = %v", err)
			}
			if validated != tc.validated {
				t.Fatalf("ValidateRoot called on root = %v, want %v", validated, tc.validated)
			}
			checkTrimStats(t, st, Stats{})
			checkTrimCalls(t, r.calls, nil)
			if !trimExists(filepath.Join(cache, "00", "a")) {
				t.Fatal("a refused trim removed an entry")
			}
		})
	}
}

func TestTrimEvictsOldestFirstToTarget(t *testing.T) {
	h := time.Hour
	for _, tc := range []struct {
		name      string
		files     []trimFile
		max       int64
		wantCalls []string
		want      Stats
	}{
		{
			name:  "under cap is a no-op",
			files: []trimFile{{"00/a", 10, 5 * h}, {"01/b", 10, 4 * h}},
			max:   20,
			want:  Stats{Before: 20, After: 20},
		},
		{
			name: "oldest first down to eighty percent, sentinels sized but kept",
			files: []trimFile{
				{"00/a", 10, 10 * h}, {"01/b", 10, 9 * h}, {"00/c", 10, 8 * h}, {"00/d", 10, 30 * time.Minute},
				{"README", 10, 100 * h}, {"trim.txt", 10, 100 * h},
			},
			max:       50,
			wantCalls: []string{"00/a", "01/b"},
			want:      Stats{Before: 60, After: 40, Removed: 2},
		},
		{
			name:      "protect window boundary is inclusive",
			files:     []trimFile{{"00/at", 10, trimProtect}, {"00/before", 10, trimProtect + time.Second}},
			max:       1,
			wantCalls: []string{"00/before"},
			want:      Stats{Before: 20, After: 10, Removed: 1},
		},
		{
			name:      "mtime ties break by path",
			files:     []trimFile{{"01/a", 10, 5 * h}, {"00/z", 10, 5 * h}},
			max:       15,
			wantCalls: []string{"00/z"},
			want:      Stats{Before: 20, After: 10, Removed: 1},
		},
		{
			name:  "protected entries may stay over cap",
			files: []trimFile{{"00/a", 10, 10 * time.Minute}},
			max:   5,
			want:  Stats{Before: 10, After: 10},
		},
		{
			name: "only top-level README and trim.txt are sentinels",
			files: []trimFile{
				{"README", 10, 6 * h}, {"trim.txt", 10, 6 * h}, {"00/README", 10, 5 * h}, {"stamp", 10, 4 * h},
			},
			max:       1,
			wantCalls: []string{"00/README", "stamp"},
			want:      Stats{Before: 40, After: 20, Removed: 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			writeTrimFiles(t, root, tc.files...)
			r := &trimRecorder{root: root}
			st, err := Trim(root, trimOptions(tc.max, r))
			if err != nil {
				t.Fatal(err)
			}
			checkTrimStats(t, st, tc.want)
			checkTrimCalls(t, r.calls, tc.wantCalls)
			for _, f := range tc.files {
				removed := false
				for _, c := range tc.wantCalls {
					removed = removed || c == f.rel
				}
				if present := trimExists(filepath.Join(root, filepath.FromSlash(f.rel))); present == removed {
					t.Errorf("%s present = %v, want %v", f.rel, present, !removed)
				}
			}
		})
	}
}

// TestTrimRechecksBeforeEachRemoval mutates the tree from inside RemoveFile,
// after the scan snapshot, and checks which later candidates still reach
// RemoveFile: refreshed, vanished, replaced, and swapped entries, parents, and
// roots fail closed or count as gone.
func TestTrimRechecksBeforeEachRemoval(t *testing.T) {
	type env struct {
		root, base, outside string
		stop                chan struct{}
	}
	busy := &os.PathError{Op: "remove", Path: "01/b", Err: syscall.EBUSY}
	gone := &os.PathError{Op: "remove", Path: "01/b", Err: syscall.ENOENT}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name      string
		on        string
		mutate    func(t *testing.T, e env)
		fail      map[string]error
		wantCalls []string
		want      Stats
		wantErr   string
		stopped   bool
	}{
		{name: "refreshed entry is skipped", on: "00/a", mutate: func(t *testing.T, e env) {
			setTrimAge(t, filepath.Join(e.root, "01", "b"), 0)
		}, wantCalls: []string{"00/a", "01/c", "02/d"}, want: Stats{Before: 40, After: 10, Removed: 3}},
		{name: "vanished entry counts as gone", on: "00/a", mutate: func(t *testing.T, e env) {
			must(t, os.Remove(filepath.Join(e.root, "01", "b")))
		}, wantCalls: []string{"00/a", "01/c", "02/d"}, want: Stats{Before: 40, After: 0, Removed: 3}},
		{name: "entry replaced by a symlink fails closed", on: "00/a", mutate: func(t *testing.T, e env) {
			b := filepath.Join(e.root, "01", "b")
			must(t, os.Remove(b))
			symlinkOrSkip(t, filepath.Join(e.outside, "f"), b)
		}, wantCalls: []string{"00/a", "01/c", "02/d"}, want: Stats{Before: 40, After: 10, Removed: 3, Errors: 1}, wantErr: "unsafe go cache entry"},
		{name: "entry replaced by a directory fails closed", on: "00/a", mutate: func(t *testing.T, e env) {
			b := filepath.Join(e.root, "01", "b")
			must(t, os.Remove(b))
			must(t, os.Mkdir(b, 0o755))
		}, wantCalls: []string{"00/a", "01/c", "02/d"}, want: Stats{Before: 40, After: 10, Removed: 3, Errors: 1}, wantErr: "unsafe go cache entry"},
		{name: "parent swapped after verification", on: "01/b", mutate: func(t *testing.T, e env) {
			must(t, os.Rename(filepath.Join(e.root, "01"), filepath.Join(e.root, "01.old")))
			writeTrimFiles(t, e.root, trimFile{"01/c", 10, 3 * time.Hour})
		}, wantCalls: []string{"00/a", "01/b", "02/d"}, want: Stats{Before: 40, After: 10, Removed: 3, Errors: 1}, wantErr: "unsafe go cache directory"},
		{name: "parent symlinked outside before confinement", on: "00/a", mutate: func(t *testing.T, e env) {
			moved := filepath.Join(e.outside, "01")
			must(t, os.Rename(filepath.Join(e.root, "01"), moved))
			symlinkOrSkip(t, moved, filepath.Join(e.root, "01"))
		}, wantCalls: []string{"00/a", "02/d"}, want: Stats{Before: 40, After: 20, Removed: 2, Errors: 1}, wantErr: "unsafe go cache directory"},
		{name: "parent vanished before confinement", on: "00/a", mutate: func(t *testing.T, e env) {
			must(t, os.RemoveAll(filepath.Join(e.root, "01")))
		}, wantCalls: []string{"00/a", "02/d"}, want: Stats{Before: 40, After: 0, Removed: 2}},
		{name: "parent vanished after verification", on: "01/b", mutate: func(t *testing.T, e env) {
			must(t, os.RemoveAll(filepath.Join(e.root, "01")))
		}, wantCalls: []string{"00/a", "01/b", "02/d"}, want: Stats{Before: 40, After: 0, Removed: 3}},
		{name: "root swapped stops eviction", on: "00/a", mutate: func(t *testing.T, e env) {
			must(t, os.Rename(e.root, filepath.Join(e.base, "cache.old")))
			writeTrimFiles(t, e.root, trimFile{"01/b", 10, 4 * time.Hour}, trimFile{"02/d", 10, 2 * time.Hour})
		}, wantCalls: []string{"00/a"}, want: Stats{Before: 40, After: 30, Removed: 1, Errors: 1}, wantErr: "unsafe go cache directory"},
		{name: "root replaced by a symlink stops eviction", on: "01/b", mutate: func(t *testing.T, e env) {
			old := filepath.Join(e.base, "cache.old")
			must(t, os.Rename(e.root, old))
			symlinkOrSkip(t, old, e.root)
		}, wantCalls: []string{"00/a", "01/b"}, want: Stats{Before: 40, After: 20, Removed: 2, Errors: 1}, wantErr: "unsafe go cache directory"},
		{name: "root vanished ends quietly", on: "01/b", mutate: func(t *testing.T, e env) {
			must(t, os.Rename(e.root, filepath.Join(e.base, "cache.old")))
		}, wantCalls: []string{"00/a", "01/b"}, want: Stats{Before: 40, After: 20, Removed: 2}},
		{name: "stop aborts eviction", on: "00/a", mutate: func(_ *testing.T, e env) { close(e.stop) },
			wantCalls: []string{"00/a"}, want: Stats{Before: 40, After: 30, Removed: 1}, stopped: true},
		{name: "lock error is tolerated", fail: map[string]error{"01/b": busy},
			wantCalls: []string{"00/a", "01/b", "01/c", "02/d"}, want: Stats{Before: 40, After: 10, Removed: 3, Errors: 1}, wantErr: busy.Error()},
		{name: "not-exist from RemoveFile counts as gone", fail: map[string]error{"01/b": gone},
			wantCalls: []string{"00/a", "01/b", "01/c", "02/d"}, want: Stats{Before: 40, After: 0, Removed: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			e := env{root: filepath.Join(base, "cache"), base: base, outside: filepath.Join(base, "outside"), stop: make(chan struct{})}
			writeTrimFiles(t, e.root,
				trimFile{"00/a", 10, 5 * time.Hour}, trimFile{"01/b", 10, 4 * time.Hour},
				trimFile{"01/c", 10, 3 * time.Hour}, trimFile{"02/d", 10, 2 * time.Hour})
			writeTrimFiles(t, e.outside, trimFile{"f", 10, 10 * time.Hour})
			r := &trimRecorder{root: e.root, fail: tc.fail}
			if tc.mutate != nil {
				r.on = map[string]func(){tc.on: func() { tc.mutate(t, e) }}
			}
			opts := trimOptions(10, r)
			opts.Stop = e.stop
			st, err := Trim(e.root, opts)
			switch {
			case tc.stopped:
				if !errors.Is(err, ErrStopped) {
					t.Fatalf("err = %v, want ErrStopped", err)
				}
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			case err != nil:
				t.Fatalf("err = %v", err)
			}
			checkTrimStats(t, st, tc.want)
			checkTrimCalls(t, r.calls, tc.wantCalls)
			if !trimExists(filepath.Join(e.outside, "f")) {
				t.Fatal("trim removed a file outside the cache")
			}
		})
	}
}

func TestTrimSkipsLinksAndFilteredEntries(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(base, "cache")
	outside := filepath.Join(base, "outside")
	writeTrimFiles(t, root,
		trimFile{"00/a", 10, 5 * time.Hour}, trimFile{"00/keep", 10, 6 * time.Hour}, trimFile{"skip/b", 10, 7 * time.Hour})
	writeTrimFiles(t, outside, trimFile{"f", 10, 10 * time.Hour}, trimFile{"dir/g", 10, 10 * time.Hour})
	symlinkOrSkip(t, filepath.Join(outside, "f"), filepath.Join(root, "00", "flink"))
	symlinkOrSkip(t, filepath.Join(outside, "dir"), filepath.Join(root, "dlink"))
	r := &trimRecorder{root: root}
	opts := trimOptions(1, r)
	var seen []string
	opts.Include = func(path string, isDir bool) bool {
		rel, _ := filepath.Rel(root, path)
		seen = append(seen, filepath.ToSlash(rel))
		return !(isDir && rel == "skip") && filepath.Base(path) != "keep"
	}
	st, err := Trim(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	checkTrimStats(t, st, Stats{Before: 10, After: 0, Removed: 1})
	checkTrimCalls(t, r.calls, []string{"00/a"})
	for _, rel := range seen {
		if rel == "." || strings.Contains(rel, "link") || strings.HasPrefix(rel, "skip/") {
			t.Errorf("Include saw %q (root, links, and rejected directories are never passed)", rel)
		}
	}
	for _, rel := range []string{"00/keep", "skip/b", "00/flink", "dlink"} {
		if !trimExists(filepath.Join(root, filepath.FromSlash(rel))) {
			t.Errorf("%s was removed", rel)
		}
	}
	for _, rel := range []string{"f", "dir/g"} {
		if !trimExists(filepath.Join(outside, filepath.FromSlash(rel))) {
			t.Errorf("outside %s was removed", rel)
		}
	}
}

// TestTrimParentMtimeProtectsCachedExecutables covers the cached-executable
// layout: a use refreshes only the entry directory, so a file sorts and is
// protected by the later of its own and its parent's mtime, and refreshed
// parents are rechecked before each removal. Directories are never removed.
func TestTrimParentMtimeProtectsCachedExecutables(t *testing.T) {
	h := time.Hour
	for _, tc := range []struct {
		name      string
		parent    bool
		max       int64
		refresh   bool
		wantCalls []string
	}{
		{name: "later mtime sorts and protects", parent: true, max: 25, wantCalls: []string{"ex/old/bin", "00/f"}},
		{name: "parent refreshed mid-pass", parent: true, max: 1, refresh: true, wantCalls: []string{"ex/old/bin", "00/f"}},
		{name: "without the hook only file mtimes count", max: 1,
			wantCalls: []string{"ex/mid/bin", "ex/new/bin", "ex/old/bin", "00/f"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			writeTrimFiles(t, root, trimFile{"ex/old/bin", 10, 10 * h}, trimFile{"ex/new/bin", 10, 10 * h},
				trimFile{"ex/mid/bin", 10, 10 * h}, trimFile{"00/f", 10, 4 * h})
			for dir, age := range map[string]time.Duration{"old": 10 * h, "new": 10 * time.Minute, "mid": 3 * h} {
				setTrimAge(t, filepath.Join(root, "ex", dir), age)
			}
			r := &trimRecorder{root: root}
			if tc.refresh {
				r.on = map[string]func(){"ex/old/bin": func() { setTrimAge(t, filepath.Join(root, "ex", "mid"), 0) }}
			}
			opts := trimOptions(tc.max, r)
			if tc.parent {
				opts.ParentMtime = func(path string) bool {
					return filepath.Base(filepath.Dir(filepath.Dir(path))) == "ex"
				}
			}
			if _, err := Trim(root, opts); err != nil {
				t.Fatal(err)
			}
			checkTrimCalls(t, r.calls, tc.wantCalls)
			for _, dir := range []string{"old", "new", "mid"} {
				if !trimExists(filepath.Join(root, "ex", dir)) {
					t.Fatalf("entry directory %s was removed", dir)
				}
			}
		})
	}
}

func TestTrimConfineDirHook(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	writeTrimFiles(t, root, trimFile{"00/a", 10, 5 * time.Hour}, trimFile{"01/b", 10, 4 * time.Hour},
		trimFile{"01/c", 10, 3 * time.Hour}, trimFile{"02/d", 10, 2 * time.Hour}, trimFile{"02/e", 10, time.Hour + time.Minute})
	r := &trimRecorder{root: root}
	opts := trimOptions(1, r)
	confined := map[string]int{}
	opts.ConfineDir = func(gotRoot, resolved, dir string) (FileID, error) {
		if gotRoot != root || resolved != root {
			t.Errorf("ConfineDir root = %q, resolved = %q, want %q", gotRoot, resolved, root)
		}
		name := filepath.Base(dir)
		confined[name]++
		switch name {
		case "01":
			return FileID{}, &os.PathError{Op: "lstat", Path: dir, Err: syscall.ENOENT}
		case "02":
			return FileID{}, errors.New("refused 02")
		}
		_, id, err := LstatIdentity(dir)
		return id, err
	}
	st, err := Trim(root, opts)
	if err == nil || !strings.Contains(err.Error(), "refused 02") {
		t.Fatalf("err = %v, want the ConfineDir refusal", err)
	}
	checkTrimStats(t, st, Stats{Before: 50, After: 20, Removed: 1, Errors: 1})
	checkTrimCalls(t, r.calls, []string{"00/a"})
	// Verified and unsafe directories are decided once; a not-exist answer is
	// per candidate.
	if want := map[string]int{"00": 1, "01": 2, "02": 1}; !reflect.DeepEqual(confined, want) {
		t.Fatalf("ConfineDir calls = %v, want %v", confined, want)
	}
}

func TestTrimBoundsReportedErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		distinct bool
		check    func(t *testing.T, msg string)
	}{
		{name: "distinct errors are capped", distinct: true, check: func(t *testing.T, msg string) {
			if n := strings.Count(msg, "locked "); n != maxReportedErrors {
				t.Errorf("reported %d errors, want %d", n, maxReportedErrors)
			}
			if !strings.Contains(msg, "4 additional go cache errors omitted") {
				t.Errorf("missing omitted count: %q", msg)
			}
		}},
		{name: "identical errors collapse", check: func(t *testing.T, msg string) {
			if msg != "locked" {
				t.Errorf("err = %q, want one collapsed message", msg)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			r := &trimRecorder{root: root, fail: map[string]error{}}
			for i := 0; i < 20; i++ {
				rel := fmt.Sprintf("00/f%02d", i)
				writeTrimFiles(t, root, trimFile{rel, 1, 5*time.Hour + time.Duration(i)*time.Minute})
				r.fail[rel] = errors.New("locked")
				if tc.distinct {
					r.fail[rel] = errors.New("locked " + rel)
				}
			}
			st, err := Trim(root, trimOptions(1, r))
			if err == nil {
				t.Fatal("want the joined removal errors")
			}
			checkTrimStats(t, st, Stats{Before: 20, After: 20, Errors: 20})
			tc.check(t, err.Error())
		})
	}
}

func TestTrimCountsTraversalErrors(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX directory permissions enforced for this user")
	}
	root := wstestutil.CanonicalTempDir(t)
	writeTrimFiles(t, root, trimFile{"00/a", 10, 5 * time.Hour}, trimFile{"01/b", 10, 5 * time.Hour})
	locked := filepath.Join(root, "01")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	r := &trimRecorder{root: root}
	st, err := Trim(root, trimOptions(1, r))
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v, want the unreadable directory", err)
	}
	checkTrimStats(t, st, Stats{Before: 10, After: 0, Removed: 1, Errors: 1})
	checkTrimCalls(t, r.calls, []string{"00/a"})
}
