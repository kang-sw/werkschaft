package wspathenv

import (
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFallbackPath(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		dirs       []string
		want       string
	}{
		{"minimal", "/usr/bin:/bin", []string{"/opt/homebrew/bin", "/usr/local/bin"}, "/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin"},
		{"precedence", "/opt/homebrew/bin:/usr/bin", []string{"/opt/homebrew/bin", "/usr/local/bin"}, "/opt/homebrew/bin:/usr/bin:/usr/local/bin"},
		{"clean", "/usr/local/bin/:/opt/homebrew/bin/:/bin", []string{"/opt/homebrew/bin", "/usr/local/bin"}, "/usr/local/bin/:/opt/homebrew/bin/:/bin"},
		{"absent", "/bin", nil, "/bin"},
		{"partial", "/bin", []string{"/usr/local/bin"}, "/bin:/usr/local/bin"},
		{"empty", "", []string{"/opt/homebrew/bin"}, "/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin"},
		{"empty absent", "", nil, "/usr/bin:/bin:/usr/sbin:/sbin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fallbackPath(tc.path, tc.dirs); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFallbackEnvironment(t *testing.T) {
	for _, env := range [][]string{nil, {"K=value"}, {"PATH=", "K=value"}, {"PATH=/bin", "K=value"}} {
		before := append([]string(nil), env...)
		got := appendFallback(env, []string{"/opt/homebrew/bin"})
		wantPath := "/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin"
		if len(env) > 0 && env[0] == "PATH=/bin" {
			wantPath = "/bin:/opt/homebrew/bin"
		}
		found := false
		for _, kv := range got {
			if kv == "PATH="+wantPath {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing PATH in %q", got)
		}
		if !reflect.DeepEqual(env, before) {
			t.Fatal("input mutated")
		}
		if twice := appendFallback(got, []string{"/opt/homebrew/bin"}); !reflect.DeepEqual(got, twice) {
			t.Fatal("not idempotent")
		}
	}
}

func TestFallbackDirectoryCache(t *testing.T) {
	for _, present := range []bool{false, true} {
		var calls atomic.Int32
		dirs := cachedDirs(func(dir string) bool {
			calls.Add(1)
			return present && dir == "/opt/homebrew/bin"
		})
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 10; j++ {
					got := dirs()
					if present && (len(got) != 1 || got[0] != "/opt/homebrew/bin") {
						t.Error(got)
					}
					if !present && len(got) != 0 {
						t.Error(got)
					}
				}
			}()
		}
		wg.Wait()
		if got := calls.Load(); got != 2 {
			t.Fatalf("directory probes = %d, want 2", got)
		}
	}
}

func TestDarwinFallbackPlatform(t *testing.T) {
	env := []string{"PATH=/bin", "K=value"}
	got := DarwinFallback(env)
	if runtime.GOOS != "darwin" && !reflect.DeepEqual(got, env) {
		t.Fatal("changed non-Darwin environment")
	}
	if runtime.GOOS == "darwin" && !reflect.DeepEqual(got, appendFallback(env, fallbackDirs())) {
		t.Fatal(got)
	}
}
