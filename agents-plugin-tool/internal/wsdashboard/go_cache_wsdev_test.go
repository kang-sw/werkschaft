//go:build wsdev

package wsdashboard

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgocache"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// devGoNow anchors fixture mtimes and the injected clock; it lies after the
// wall clock, so anything a test writes mid-pass looks old.
var devGoNow = time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)

func devGoHex(c string) string { return strings.Repeat(c, 64) }

type devGoFile struct {
	rel string
	age time.Duration
}

// writeDevGoCache writes 10-byte files aged against devGoNow, then ages the
// listed directories, so a file write cannot refresh them afterward.
func writeDevGoCache(t *testing.T, root string, files []devGoFile, dirs ...devGoFile) {
	t.Helper()
	for _, f := range files {
		path := filepath.Join(root, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
			t.Fatal(err)
		}
		setDevGoAge(t, path, f.age)
	}
	for _, d := range dirs {
		setDevGoAge(t, filepath.Join(root, filepath.FromSlash(d.rel)), d.age)
	}
}

func setDevGoAge(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := devGoNow.Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// writeDevGoReadme makes root a Go build cache by Go's own README marker.
func writeDevGoReadme(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	body := devGoCacheReadmeMark + ".\nRun \"go clean -cache\" if the directory is getting too large.\n"
	if err := os.WriteFile(filepath.Join(root, "README"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func devGoSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func devGoExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// devGoRemover is an injected eviction that records root-relative slash paths,
// fails or mutates on configured entries, and refuses anything outside fence,
// so no test can unlink a host cache.
type devGoRemover struct {
	t     *testing.T
	root  string
	fence string
	calls []string
	fail  func(rel string) error
	on    map[string]func()
}

func (r *devGoRemover) remove(path string) error {
	if !strings.HasPrefix(path, r.fence+string(filepath.Separator)) {
		r.t.Errorf("eviction outside the fixture: %s", path)
		return errors.New("outside fixture")
	}
	rel, _ := filepath.Rel(r.root, path)
	rel = filepath.ToSlash(rel)
	r.calls = append(r.calls, rel)
	if r.fail != nil {
		if err := r.fail(rel); err != nil {
			return err
		}
	}
	err := os.Remove(path)
	if f := r.on[rel]; f != nil {
		f()
	}
	return err
}

// newDevGoDaemon is a bare daemon for direct pass and loop calls; only the
// fields those touch are set.
func newDevGoDaemon(o devGoCacheOptions) (*Daemon, *bytes.Buffer) {
	var log bytes.Buffer
	d := &Daemon{stop: make(chan struct{}), log: &log}
	d.devGoCache = devGoCacheState{opts: o}
	return d, &log
}

func devGoFixedOptions(root string, r *devGoRemover) devGoCacheOptions {
	return devGoCacheOptions{
		root:     func() string { return root },
		now:      func() time.Time { return devGoNow },
		maxBytes: 1,
		protect:  time.Hour,
		remove:   r.remove,
	}
}

func TestDevGoCacheRootResolution(t *testing.T) {
	raw := t.TempDir()
	base := wstestutil.CanonicalTempDir(t)
	writeDevGoCache(t, base, []devGoFile{{"file", 0}})
	if err := os.Mkdir(filepath.Join(base, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	linked := os.Symlink(filepath.Join(base, "dir"), link) == nil
	for _, tc := range []struct {
		name, raw, root, skip string
		skipIf                bool
	}{
		{name: "empty", skip: "empty"},
		{name: "off", raw: "off", skip: "off"},
		{name: "relative", raw: filepath.Join("rel", "go-build"), skip: "relative path"},
		{name: "missing", raw: filepath.Join(base, "missing"), skip: "missing"},
		{name: "regular file", raw: filepath.Join(base, "file"), skip: "not a real directory"},
		{name: "symlinked root", raw: link, skip: "not a real directory", skipIf: !linked},
		{name: "path through a file", raw: filepath.Join(base, "file", "x"), skip: "inaccessible", skipIf: runtime.GOOS == "windows"},
		{name: "symlinked ancestors resolve", raw: raw, root: wstestutil.CanonicalPath(raw)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipIf {
				t.Skip("fixture unavailable on this platform")
			}
			root, skip := devGoCacheRoot(tc.raw)
			if root != tc.root || skip != tc.skip {
				t.Fatalf("devGoCacheRoot(%q) = %q, %q; want %q, %q", tc.raw, root, skip, tc.root, tc.skip)
			}
		})
	}
}

// TestDevGoCacheDefaultRootResolution runs whole passes on the production
// resolution path (no injected root) against fixture GOCACHE and user cache
// directories only.
func TestDevGoCacheDefaultRootResolution(t *testing.T) {
	for _, tc := range []struct {
		name    string
		gocache func(base string) string
		home    bool
		wantRaw func(base string) string
		skip    string
		removed int
	}{
		{name: "GOCACHE wins", gocache: func(base string) string { return filepath.Join(base, "gocache") },
			wantRaw: func(base string) string { return filepath.Join(base, "gocache") }, removed: 1},
		{name: "GOCACHE off", gocache: func(string) string { return "off" },
			wantRaw: func(string) string { return "off" }, skip: "off"},
		{name: "user cache dir default", home: true, skip: "missing", wantRaw: func(string) string {
			dir, err := os.UserCacheDir()
			if err != nil {
				return "user cache dir: " + err.Error()
			}
			return filepath.Join(dir, "go-build")
		}},
		{name: "no user cache dir", wantRaw: func(string) string { return "" }, skip: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			gocache := ""
			if tc.gocache != nil {
				gocache = tc.gocache(base)
			}
			t.Setenv("GOCACHE", gocache)
			home := ""
			if tc.home {
				home = filepath.Join(base, "home")
			}
			for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData", "home"} {
				t.Setenv(k, home)
			}
			cache := filepath.Join(base, "gocache")
			writeDevGoReadme(t, cache)
			writeDevGoCache(t, cache, []devGoFile{{"00/" + devGoHex("1") + "-a", 10 * time.Hour}})
			r := &devGoRemover{t: t, root: cache, fence: base}
			o := devGoFixedOptions("", r)
			o.root = nil
			d, _ := newDevGoDaemon(o)
			p := d.runDevGoCachePass()
			if want := tc.wantRaw(base); p.Raw != want {
				t.Fatalf("raw root = %q, want %q", p.Raw, want)
			}
			if tc.home && !strings.HasPrefix(p.Raw, base+string(filepath.Separator)) {
				t.Fatalf("default root %q escaped the fixture home", p.Raw)
			}
			if p.Skip != tc.skip || p.Err != nil || p.Stats.Removed != tc.removed {
				t.Fatalf("pass = %+v, want skip %q and %d removed", p, tc.skip, tc.removed)
			}
		})
	}
}

func TestDevGoCacheValidateRoot(t *testing.T) {
	bucket := func(t *testing.T, root, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(t *testing.T, root, name, body string) {
		t.Helper()
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	noHome := func() (string, error) { return "", errors.New("no home") }
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root, outside string)
		root  func(root string) string
		home  func(root string) func() (string, error)
		skip  string
	}{
		{name: "filesystem root", root: func(root string) string {
			return filepath.VolumeName(root) + string(filepath.Separator)
		}, skip: "filesystem root"},
		{name: "home directory", setup: func(t *testing.T, root, _ string) { writeDevGoReadme(t, root) },
			home: func(root string) func() (string, error) { return func() (string, error) { return root, nil } },
			skip: "home directory"},
		{name: "readme marker", setup: func(t *testing.T, root, _ string) { writeDevGoReadme(t, root) }},
		{name: "readme without marker", setup: func(t *testing.T, root, _ string) {
			write(t, root, "README", strings.Repeat("x", len(devGoCacheReadmeMark)+8))
		}, skip: "not a go build cache"},
		{name: "readme shorter than marker", setup: func(t *testing.T, root, _ string) {
			write(t, root, "README", devGoCacheReadmeMark[:10])
		}, skip: "not a go build cache"},
		{name: "readme symlink", setup: func(t *testing.T, root, outside string) {
			writeDevGoReadme(t, outside)
			bucket(t, root, "00")
			devGoSymlinkOrSkip(t, filepath.Join(outside, "README"), filepath.Join(root, "README"))
		}, skip: "not a go build cache"},
		{name: "trim.txt with hex bucket", setup: func(t *testing.T, root, _ string) {
			write(t, root, "trim.txt", "1700000000")
			bucket(t, root, "zz")
			bucket(t, root, "3f")
		}},
		{name: "trim.txt without hex bucket", setup: func(t *testing.T, root, _ string) {
			write(t, root, "trim.txt", "1700000000")
			bucket(t, root, "zz")
			bucket(t, root, "abc")
		}, skip: "not a go build cache"},
		{name: "trim.txt with linked bucket", setup: func(t *testing.T, root, outside string) {
			write(t, root, "trim.txt", "1700000000")
			bucket(t, outside, "00")
			devGoSymlinkOrSkip(t, filepath.Join(outside, "00"), filepath.Join(root, "00"))
		}, skip: "not a go build cache"},
		{name: "trim.txt directory", setup: func(t *testing.T, root, _ string) {
			bucket(t, root, "trim.txt")
			bucket(t, root, "00")
		}, skip: "not a go build cache"},
		{name: "empty directory", setup: func(t *testing.T, root, _ string) { bucket(t, root, "") },
			skip: "not a go build cache"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			root := filepath.Join(base, "cache")
			if tc.setup != nil {
				tc.setup(t, root, filepath.Join(base, "outside"))
			}
			if tc.root != nil {
				root = tc.root(root)
			}
			home := noHome
			if tc.home != nil {
				home = tc.home(root)
			}
			err := validateDevGoCacheRoot(root, home)
			var skip *devGoCacheSkip
			switch {
			case tc.skip == "" && err != nil:
				t.Fatalf("validate = %v, want accepted", err)
			case tc.skip != "" && (!errors.As(err, &skip) || skip.reason != tc.skip):
				t.Fatalf("validate = %v, want skip %q", err, tc.skip)
			}
		})
	}
}

// TestDevGoCacheTrimsRealCacheLayout runs passes over Go's on-disk layout:
// <2 hex>/<64 hex>-a|-d entries and cached executables at
// <2 hex>/<64 hex>-d/<binary>, whose use refreshes only the entry directory.
// Root files and every other shape are neither sized nor evicted, and entry
// directories are never removed.
func TestDevGoCacheTrimsRealCacheLayout(t *testing.T) {
	h := time.Hour
	a1, d2 := "00/"+devGoHex("1")+"-a", "00/"+devGoHex("2")+"-d"
	exStale, exRecent, exFresh := "ab/"+devGoHex("3")+"-d", "ab/"+devGoHex("4")+"-d", "ab/"+devGoHex("c")+"-d"
	files := []devGoFile{
		{a1, 10 * h}, {d2, 9 * h},
		{exStale + "/ws-mcp", 20 * h},
		{exRecent + "/bin", 20 * h},
		{exFresh + "/bin", 10 * time.Minute},
		{"cd/" + devGoHex("8") + "-d", 10 * time.Minute},
		// Never sized or evicted:
		{"trim.txt", 100 * h}, {"testexpire.txt", 100 * h}, {"stamp", 100 * h},
		{"ab/" + devGoHex("5") + "-d/sub/deep", 20 * h},
		{"ab/" + devGoHex("6") + "-a/x", 20 * h},
		{"ab/notentry", 20 * h},
		{"00/" + devGoHex("9") + "-x", 20 * h},
		{"00/" + devGoHex("b")[:63] + "-a", 20 * h},
		{"00/" + devGoHex("A") + "-a", 20 * h},
		{"zz/" + devGoHex("7") + "-a", 20 * h},
		{"fuzz/pkg/FuzzX/0123", 20 * h},
	}
	dirs := []devGoFile{{exStale, 8 * h}, {exRecent, 10 * time.Minute}, {exFresh, 20 * h}}
	for _, tc := range []struct {
		name      string
		refresh   bool
		wantCalls []string
		want      wsgocache.Stats
	}{
		{name: "stale entries and executables", wantCalls: []string{a1, d2, exStale + "/ws-mcp"},
			want: wsgocache.Stats{Before: 60, After: 30, Removed: 3}},
		{name: "executable parent refreshed mid-pass", refresh: true, wantCalls: []string{a1, d2},
			want: wsgocache.Stats{Before: 60, After: 40, Removed: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			root := filepath.Join(base, "cache")
			writeDevGoReadme(t, root)
			writeDevGoCache(t, root, files, dirs...)
			setDevGoAge(t, filepath.Join(root, "README"), 100*h)
			r := &devGoRemover{t: t, root: root, fence: root}
			if tc.refresh {
				r.on = map[string]func(){a1: func() { setDevGoAge(t, filepath.Join(root, filepath.FromSlash(exStale)), 0) }}
			}
			var observed []devGoCachePass
			o := devGoFixedOptions(root, r)
			o.passed = func(p devGoCachePass) { observed = append(observed, p) }
			d, log := newDevGoDaemon(o)
			p := d.runDevGoCachePass()
			if p.Skip != "" || p.Err != nil || p.Root != root || p.Stats != tc.want {
				t.Fatalf("pass = %+v, want root %q stats %+v", p, root, tc.want)
			}
			if len(observed) != 1 || !reflect.DeepEqual(observed[0], p) {
				t.Fatalf("passed observed %+v, want exactly %+v", observed, p)
			}
			if !reflect.DeepEqual(r.calls, tc.wantCalls) {
				t.Fatalf("evicted %q, want %q", r.calls, tc.wantCalls)
			}
			want := fmt.Sprintf("dashboard: go cache prune %s: %d -> %d bytes, removed %d, errors 0\n",
				root, tc.want.Before, tc.want.After, tc.want.Removed)
			if log.String() != want {
				t.Fatalf("log = %q, want %q", log.String(), want)
			}
			for _, rel := range []string{"README", "trim.txt", "testexpire.txt", "stamp", exStale, exRecent + "/bin", exFresh + "/bin"} {
				if !devGoExists(filepath.Join(root, filepath.FromSlash(rel))) {
					t.Errorf("%s was removed", rel)
				}
			}
		})
	}
}

// TestDevGoCachePassFailsClosed mutates the cache from inside the injected
// eviction and checks that swapped roots, swapped executable directories, and
// links fail closed with the error reported in the pass log.
func TestDevGoCachePassFailsClosed(t *testing.T) {
	h := time.Hour
	a1, a2, ex := "00/"+devGoHex("1")+"-a", "00/"+devGoHex("2")+"-a", "ab/"+devGoHex("3")+"-d"
	busy := &os.PathError{Op: "remove", Path: a2, Err: syscall.EBUSY}
	for _, tc := range []struct {
		name      string
		setup     func(t *testing.T, root, outside string)
		on        string
		mutate    func(t *testing.T, root, base string)
		fail      string
		wantCalls []string
		wantLog   string
	}{
		{name: "root swapped", on: a1, mutate: func(t *testing.T, root, base string) {
			if err := os.Rename(root, filepath.Join(base, "cache.old")); err != nil {
				t.Fatal(err)
			}
			writeDevGoReadme(t, root)
			writeDevGoCache(t, root, []devGoFile{{a2, 9 * h}})
		}, wantCalls: []string{a1}, wantLog: "40 -> 30 bytes, removed 1, errors 1: unsafe go cache directory"},
		{name: "executable directory swapped", on: ex + "/x", mutate: func(t *testing.T, root, _ string) {
			dir := filepath.Join(root, filepath.FromSlash(ex))
			if err := os.Rename(dir, dir+".old"); err != nil {
				t.Fatal(err)
			}
			writeDevGoCache(t, root, []devGoFile{{ex + "/y", 8 * h}}, devGoFile{ex, 8 * h})
		}, wantCalls: []string{a1, a2, ex + "/x"}, wantLog: "40 -> 10 bytes, removed 3, errors 1: unsafe go cache directory"},
		{name: "executable replaced by a symlink", on: a1, mutate: func(t *testing.T, root, base string) {
			x := filepath.Join(root, filepath.FromSlash(ex), "x")
			if err := os.Remove(x); err != nil {
				t.Fatal(err)
			}
			devGoSymlinkOrSkip(t, filepath.Join(base, "outside", "f"), x)
		}, wantCalls: []string{a1, a2, ex + "/y"}, wantLog: "40 -> 10 bytes, removed 3, errors 1: unsafe go cache entry"},
		{name: "linked bucket and entry directory are skipped", setup: func(t *testing.T, root, outside string) {
			writeDevGoCache(t, outside, []devGoFile{{"00/" + devGoHex("e") + "-a", 20 * h}, {"exe/bin", 20 * h}})
			devGoSymlinkOrSkip(t, filepath.Join(outside, "00"), filepath.Join(root, "ef"))
			devGoSymlinkOrSkip(t, filepath.Join(outside, "exe"), filepath.Join(root, "ab", devGoHex("d")+"-d"))
		}, wantCalls: []string{a1, a2, ex + "/x", ex + "/y"}, wantLog: "40 -> 0 bytes, removed 4, errors 0\n"},
		{name: "lock error", fail: a2, wantCalls: []string{a1, a2, ex + "/x", ex + "/y"},
			wantLog: "40 -> 10 bytes, removed 3, errors 1: " + busy.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			root, outside := filepath.Join(base, "cache"), filepath.Join(base, "outside")
			writeDevGoReadme(t, root)
			writeDevGoCache(t, root, []devGoFile{{a1, 10 * h}, {a2, 9 * h}, {ex + "/x", 20 * h}, {ex + "/y", 20 * h}},
				devGoFile{ex, 8 * h})
			writeDevGoCache(t, outside, []devGoFile{{"f", 20 * h}})
			if tc.setup != nil {
				tc.setup(t, root, outside)
			}
			r := &devGoRemover{t: t, root: root, fence: root}
			if tc.mutate != nil {
				r.on = map[string]func(){tc.on: func() { tc.mutate(t, root, base) }}
			}
			if tc.fail != "" {
				r.fail = func(rel string) error {
					if rel == tc.fail {
						return busy
					}
					return nil
				}
			}
			d, log := newDevGoDaemon(devGoFixedOptions(root, r))
			d.runDevGoCachePass()
			if !reflect.DeepEqual(r.calls, tc.wantCalls) {
				t.Fatalf("evicted %q, want %q", r.calls, tc.wantCalls)
			}
			prefix := "dashboard: go cache prune " + root + ": "
			if got := log.String(); !strings.HasPrefix(got, prefix+tc.wantLog) || strings.Count(got, "\n") != 1 {
				t.Fatalf("log = %q, want one line starting %q", got, prefix+tc.wantLog)
			}
			if !devGoExists(filepath.Join(outside, "f")) {
				t.Fatal("a pass removed a file outside the cache")
			}
		})
	}
}

// TestDevGoCachePassDiagnostics drives consecutive passes on one daemon: a
// skip reason logs only when it changes, a pass logs only when it removed
// entries or hit errors (multi-line errors fold to one line), and a stop
// mid-eviction reports what it removed.
func TestDevGoCachePassDiagnostics(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	cache, empty, plain := filepath.Join(base, "cache"), filepath.Join(base, "empty"), filepath.Join(base, "plain")
	writeDevGoReadme(t, cache)
	writeDevGoReadme(t, empty)
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	e1, e2 := "00/"+devGoHex("1")+"-a", "00/"+devGoHex("2")+"-a"
	entries := func(t *testing.T) { writeDevGoCache(t, cache, []devGoFile{{e1, 10 * time.Hour}, {e2, 9 * time.Hour}}) }
	var raw string
	var d *Daemon
	r := &devGoRemover{t: t, root: cache, fence: base}
	o := devGoFixedOptions("", r)
	o.root = func() string { return raw }
	var passes []devGoCachePass
	o.passed = func(p devGoCachePass) { passes = append(passes, p) }
	d, log := newDevGoDaemon(o)
	line := func(tail string) string { return "dashboard: go cache prune " + cache + ": " + tail + "\n" }
	for i, step := range []struct {
		raw   string
		setup func(t *testing.T)
		want  string
	}{
		{raw: "", want: "dashboard: go cache prune skipped: empty (\"\")\n"},
		{raw: ""},
		{raw: "off", want: "dashboard: go cache prune skipped: off (\"off\")\n"},
		{raw: empty},
		{raw: plain, want: fmt.Sprintf("dashboard: go cache prune skipped: not a go build cache (%q)\n", plain)},
		{raw: plain},
		{raw: cache, setup: func(t *testing.T) {
			entries(t)
			r.fail = func(rel string) error { return errors.New("locked " + rel) }
		}, want: line("20 -> 20 bytes, removed 0, errors 2: locked " + e1 + "; locked " + e2)},
		{raw: cache, setup: func(*testing.T) { r.fail = nil }, want: line("20 -> 0 bytes, removed 2, errors 0")},
		{raw: cache},
		{raw: "", want: "dashboard: go cache prune skipped: empty (\"\")\n"},
		{raw: cache, setup: func(t *testing.T) {
			entries(t)
			r.on = map[string]func(){e1: func() { close(d.stop) }}
		}, want: line("20 -> 10 bytes, removed 1, errors 0: go cache trim stopped")},
		{raw: cache},
	} {
		raw = step.raw
		if step.setup != nil {
			step.setup(t)
		}
		before := log.Len()
		p := d.runDevGoCachePass()
		if got := log.String()[before:]; got != step.want {
			t.Fatalf("step %d (%q): log %q, want %q (pass %+v)", i, step.raw, got, step.want, p)
		}
		if len(passes) != i+1 || !reflect.DeepEqual(passes[i], p) {
			t.Fatalf("step %d: passed observed %d passes", i, len(passes))
		}
	}
	if last := passes[len(passes)-1]; !errors.Is(last.Err, wsgocache.ErrStopped) || last.Stats != (wsgocache.Stats{}) {
		t.Fatalf("pass after stop = %+v, want a quiet ErrStopped", last)
	}
	if !devGoExists(filepath.Join(cache, filepath.FromSlash(e2))) {
		t.Fatal("eviction continued after stop")
	}
}

func TestDevGoCachePrepareGates(t *testing.T) {
	canonical := filepath.Join(t.TempDir(), dirName)
	root := func() string { return "" }
	for _, tc := range []struct {
		name  string
		dir   string
		opts  devGoCacheOptions
		start bool
	}{
		{name: "canonical state dir with injected root", dir: canonical, opts: devGoCacheOptions{root: root}, start: true},
		{name: "scratch state dir", dir: t.TempDir(), opts: devGoCacheOptions{root: root}},
		{name: "test binary never resolves the real cache", dir: canonical},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{stop: make(chan struct{})}
			d.prepareDevGoCache(tc.dir, tc.opts)
			if (d.devGoCache.done != nil) != tc.start {
				t.Fatalf("loop prepared = %v, want %v", d.devGoCache.done != nil, tc.start)
			}
			d.startDevGoCache()
			close(d.stop)
			d.waitDevGoCache()
		})
	}
}

// TestDevGoCacheLoopTicksAndStops runs the loop on injected ticks: each
// receive is one pass, a closed tick channel parks until stop, and a stop
// already closed wins over a pending tick.
func TestDevGoCacheLoopTicksAndStops(t *testing.T) {
	newLoop := func(ticks chan time.Time) (*Daemon, chan devGoCachePass) {
		passes := make(chan devGoCachePass, 4)
		d, _ := newDevGoDaemon(devGoCacheOptions{
			root:   func() string { return "" },
			ticks:  ticks,
			passed: func(p devGoCachePass) { passes <- p },
		})
		d.devGoCache.done = make(chan struct{})
		return d, passes
	}
	t.Run("one pass per tick", func(t *testing.T) {
		ticks := make(chan time.Time, 1)
		d, passes := newLoop(ticks)
		go d.devGoCacheLoop()
		for i := 0; i < 2; i++ {
			ticks <- devGoNow
			p, ok := wstestutil.WaitSignalOr(t, "pass after tick", d.devGoCache.done, passes)
			if !ok || p.Skip != "empty" {
				t.Fatalf("tick %d: pass %+v, %v", i, p, ok)
			}
		}
		close(d.stop)
		wstestutil.WaitSignal(t, "loop exit on stop", d.devGoCache.done)
	})
	t.Run("closed ticks park until stop", func(t *testing.T) {
		ticks := make(chan time.Time)
		close(ticks)
		d, passes := newLoop(ticks)
		go d.devGoCacheLoop()
		close(d.stop)
		wstestutil.WaitSignal(t, "loop exit on stop", d.devGoCache.done)
		if len(passes) != 0 {
			t.Fatalf("closed tick channel ran %d passes", len(passes))
		}
	})
	t.Run("stop wins over a pending tick", func(t *testing.T) {
		ticks := make(chan time.Time, 1)
		ticks <- devGoNow
		d, passes := newLoop(ticks)
		close(d.stop)
		d.devGoCacheLoop()
		if len(passes) != 0 {
			t.Fatalf("a stopped loop ran %d passes", len(passes))
		}
	})
}

// TestDevGoCacheDaemonLifecycle starts a real daemon on a canonical state dir:
// the loop is prepared before Serve, runs a pass per injected tick, and Close
// stops an in-flight trim and joins the loop before returning.
func TestDevGoCacheDaemonLifecycle(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	cache := filepath.Join(base, "gocache")
	e1, e2, e3 := "00/"+devGoHex("1")+"-a", "00/"+devGoHex("2")+"-a", "00/"+devGoHex("3")+"-a"
	writeDevGoReadme(t, cache)
	writeDevGoCache(t, cache, []devGoFile{{e1, 10 * time.Hour}, {e2, 9 * time.Hour}})
	// Buffered: a tick send never blocks, and WaitSignalOr bounds each wait.
	ticks := make(chan time.Time, 1)
	passes := make(chan devGoCachePass, 2)
	entered := make(chan struct{})
	var stop <-chan struct{}
	r := &devGoRemover{t: t, root: cache, fence: cache, on: map[string]func(){e2: func() {
		close(entered)
		<-stop
	}}}
	o := devGoFixedOptions(cache, r)
	o.maxBytes = 15
	o.ticks = ticks
	o.passed = func(p devGoCachePass) { passes <- p }
	gc := DefaultCacheGCConfig()
	gc.Enabled = false
	d, err := StartDaemon(DaemonOptions{Dir: filepath.Join(base, dirName), Home: t.TempDir(), Version: "0.57.0",
		noGitBadge: true, CacheGC: &gc, devGoCache: o})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.devGoCache.done == nil {
		t.Fatal("the loop was not prepared on a canonical state dir")
	}
	stop = d.stop
	ticks <- devGoNow
	p, ok := wstestutil.WaitSignalOr(t, "first pass", d.devGoCache.done, passes)
	if !ok || p.Err != nil || p.Stats != (wsgocache.Stats{Before: 20, After: 10, Removed: 1}) {
		t.Fatalf("first pass = %+v, %v", p, ok)
	}
	writeDevGoCache(t, cache, []devGoFile{{e3, 8 * time.Hour}, {"00/" + devGoHex("4") + "-a", 7 * time.Hour}})
	ticks <- devGoNow
	wstestutil.WaitSignal(t, "second pass evicting", entered)
	d.Close()
	select {
	case <-d.devGoCache.done:
	default:
		t.Fatal("Close returned before the go cache loop ended")
	}
	p = <-passes
	if !errors.Is(p.Err, wsgocache.ErrStopped) || p.Stats.Removed != 1 {
		t.Fatalf("stopped pass = %+v", p)
	}
	if !reflect.DeepEqual(r.calls, []string{e1, e2}) || !devGoExists(filepath.Join(cache, filepath.FromSlash(e3))) {
		t.Fatalf("evicted %q; eviction must end at the stop", r.calls)
	}
}
