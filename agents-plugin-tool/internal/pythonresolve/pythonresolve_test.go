package pythonresolve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestResolveCustomLookPathDoesNotScanHost(t *testing.T) {
	var asked []string
	_, _, err := Resolve("darwin", func(key string) string {
		if key == "PATH" {
			return t.TempDir()
		}
		return ""
	}, func(name string) (string, error) {
		asked = append(asked, name)
		return "", os.ErrNotExist
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "no Python >= 3.10 interpreter found") {
		t.Fatalf("Resolve with missing custom lookup = %v, want a clear version error", err)
	}
	if len(asked) != 1 || asked[0] != "python3" {
		t.Fatalf("custom lookup calls = %v, want only python3", asked)
	}
}

func TestProbePythonCachesByFileMetadata(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "python3")
	if err := os.WriteFile(path, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	values := make(map[probeCacheKey]probeCacheValue)
	var mu sync.Mutex
	calls := 0
	probe := func(got string, prefix []string) (bool, error) {
		calls++
		if got != path {
			t.Fatalf("path = %q, want %q", got, path)
		}
		return true, nil
	}
	check := func(prefix []string, want int) {
		t.Helper()
		ok, err := probePythonCached(path, prefix, values, &mu, probe)
		if !ok || err != nil || calls != want {
			t.Fatalf("probe = %v, %v; calls = %d, want %d", ok, err, calls, want)
		}
	}
	check(nil, 1)
	check(nil, 1)
	check([]string{"-3"}, 2)
	check([]string{"-3"}, 2)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Change size alone, then mtime alone, to exercise both key fields.
	if err := os.WriteFile(path, []byte("longer fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(nil, 3)
	check(nil, 3)
	mtime := info.ModTime().Add(time.Hour)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	check(nil, 4)
	check(nil, 4)
}

func TestProbePythonCacheErrors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		wantCalls int
	}{
		{"ordinary", errors.New("probe failed"), 1},
		{"timeout", fmt.Errorf("probe timed out: %w", context.DeadlineExceeded), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "python3")
			if err := os.WriteFile(path, nil, 0o700); err != nil {
				t.Fatal(err)
			}
			values := make(map[probeCacheKey]probeCacheValue)
			var mu sync.Mutex
			calls := 0
			probe := func(string, []string) (bool, error) { calls++; return false, tc.err }
			for range 2 {
				ok, err := probePythonCached(path, nil, values, &mu, probe)
				if ok || !errors.Is(err, tc.err) {
					t.Fatalf("probe = %v, %v; want false, %v", ok, err, tc.err)
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestProbePythonSubprocess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	path := filepath.Join(t.TempDir(), "python3")
	// Exercise prefix forwarding and version parsing across the subprocess boundary.
	script := `#!/bin/sh
[ "$1" = '-3' ] && [ "$2" = '-c' ] || exit 1
printf '3\n10\n'
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// Subprocess cold-start on loaded CI runners can exceed the 3s production
	// probe timeout; this tests prefix forwarding and output parsing, not latency.
	ok, err := probePythonWithTimeout(path, []string{"-3"}, time.Until(wstestutil.Deadline(t, 0)))
	if !ok || err != nil {
		t.Fatalf("probePythonWithTimeout = %v, %v; want true, nil", ok, err)
	}
}

func TestProbePythonTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell shim")
	}
	path := filepath.Join(t.TempDir(), "python3")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := probePython(path, nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("probePython timeout error = %v, want bounded timeout", err)
	}
}

func TestResolveWithDeadline(t *testing.T) {
	timeout := fmt.Errorf("wrapped probe timeout: %w", context.DeadlineExceeded)
	broken := errors.New("broken interpreter")
	for _, tc := range []struct {
		name     string
		results  map[string][]error
		old      map[string]bool
		missing  bool
		override bool
		expired  bool
		want     string
		calls    string
	}{
		{name: "timeout recovery", results: map[string][]error{"python3": {timeout, nil}}, want: "python3", calls: "python3,py,python,python3"},
		{name: "later candidate wins first pass", results: map[string][]error{"python3": {timeout}, "py": {nil}}, want: "py", calls: "python3,py"},
		{name: "retry order and launcher prefix", results: map[string][]error{"python3": {timeout, broken}, "py": {timeout, nil}}, want: "py", calls: "python3,py,python,python3,py"},
		{name: "retry each timeout once", results: map[string][]error{"python3": {timeout, timeout}, "py": {timeout, timeout}, "python": {timeout, timeout}}, calls: "python3,py,python,python3,py,python"},
		{name: "missing", missing: true},
		{name: "old", old: map[string]bool{"python3": true, "py": true, "python": true}, calls: "python3,py,python"},
		{name: "broken", calls: "python3,py,python"},
		{name: "override", override: true, want: "configured-python"},
		{name: "expired deadline", expired: true, results: map[string][]error{"python3": {timeout}}, calls: "python3,py,python"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, lookups []string
			counts := map[string]int{}
			getenv := func(key string) string {
				if key == Env && tc.override {
					return "configured-python"
				}
				return ""
			}
			lookup := func(name string) (string, error) {
				lookups = append(lookups, name)
				if tc.missing {
					return "", os.ErrNotExist
				}
				return name, nil
			}
			probe := func(path string, prefix []string) (bool, error) {
				calls = append(calls, path)
				wantPrefix := ""
				if path == "py" {
					wantPrefix = "-3"
				}
				if strings.Join(prefix, ",") != wantPrefix {
					t.Fatalf("prefix for %s = %v, want %q", path, prefix, wantPrefix)
				}
				n := counts[path]
				counts[path]++
				if tc.old[path] {
					return false, nil
				}
				if results := tc.results[path]; n < len(results) {
					return results[n] == nil, results[n]
				}
				return false, broken
			}
			deadline := wstestutil.WaitDeadline(t)
			if tc.expired {
				deadline = time.Time{}
			}
			path, prefix, err := resolveWithDeadline("windows", getenv, lookup, probe, deadline)
			if path != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("resolve = %q, %v, %v; want %q", path, prefix, err, tc.want)
			}
			if tc.want == "" && !strings.Contains(err.Error(), "no Python >= 3.10 interpreter found") {
				t.Fatalf("missing discovery error: %v", err)
			}
			wantPrefix := ""
			if tc.want == "py" {
				wantPrefix = "-3"
			}
			if strings.Join(prefix, ",") != wantPrefix {
				t.Fatalf("result prefix = %v, want %q", prefix, wantPrefix)
			}
			if got := strings.Join(calls, ","); got != tc.calls {
				t.Fatalf("probe calls = %q, want %q", got, tc.calls)
			}
			wantLookups := "python3,py,python"
			if tc.override {
				wantLookups = ""
			}
			if got := strings.Join(lookups, ","); got != wantLookups {
				t.Fatalf("lookup calls = %q, want %q", got, wantLookups)
			}
		})
	}
}
