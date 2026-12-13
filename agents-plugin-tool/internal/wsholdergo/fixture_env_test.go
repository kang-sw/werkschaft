package wsholdergo

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

var isolatedTestHome string

func runIsolatedTests(run func() int) int {
	// Preserve build caches for integration fixtures that compile a holder binary.
	out, err := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "env", "-json", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		panic(fmt.Sprintf("resolve Go caches: %v", err))
	}
	var caches map[string]string
	if err := json.Unmarshal(out, &caches); err != nil {
		panic(err)
	}
	for key, value := range caches {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	home, err := os.MkdirTemp("", "wsholdergo-test-home-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		panic(err)
	}
	isolatedTestHome = home
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if (strings.HasPrefix(key, "WS_") || strings.HasPrefix(key, "WERKSCHAFT_")) && !testControlEnv(key) {
			if err := os.Unsetenv(key); err != nil {
				panic(err)
			}
		}
	}
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_CACHE_HOME": filepath.Join(home, "xdg-cache"),
		"WS_CACHE_HOME":  filepath.Join(home, "cache"),
	} {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	return run()
}

func testControlEnv(key string) bool {
	switch key {
	case "WS_HOLDER_TEST_BINARY", "WS_HOLDER_MEASURE_FDS", "WS_HOLDER_STOP_GUARDIAN", "WS_HOLDER_LINUX_FIXTURE", "WS_HOLDER_LINUX_SCENARIO", "WS_HOLDER_FD_LIMIT_HELPER", "WS_HOLDER_FREE_FDS", "WS_HOLDER_JOB_FIXTURE", "WS_HOLDER_JOB_FIXTURE_OWNER", "WS_HOLDER_JOB_FIXTURE_MODE":
		return true
	}
	return false
}

func TestDefaultCacheIsolation(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "WS_CACHE_HOME"} {
		got := os.Getenv(key)
		rel, err := filepath.Rel(isolatedTestHome, got)
		if got == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			t.Fatalf("%s escaped test home: %q (%v)", key, got, err)
		}
	}
	root, err := wsstate.CacheRoot(wsstate.Options{})
	if err != nil || root != filepath.Join(isolatedTestHome, "cache") {
		t.Fatalf("default cache root = %q, %v", root, err)
	}
	for _, kind := range []holderType{holderCore, holderPTY} {
		dir, err := discoveryDirForKind("", kind)
		want := filepath.Join(root, "dashboard", "holders-go")
		if kind == holderPTY {
			want = filepath.Join(want, "pty")
		}
		if err != nil || dir != want {
			t.Fatalf("default discovery = %q, %v; want %q", dir, err, want)
		}
	}
}
