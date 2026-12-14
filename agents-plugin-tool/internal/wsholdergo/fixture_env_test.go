package wsholdergo

import (
	"context"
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
	if os.Getenv("GOCACHE") == "" || os.Getenv("GOMODCACHE") == "" {
		goBin := ""
		if goroot := runtime.GOROOT(); goroot != "" {
			goBin = filepath.Join(goroot, "bin", "go")
		} else if found, err := exec.LookPath("go"); err == nil {
			goBin = found
		}
		if goBin != "" {
			out, err := exec.Command(goBin, "env", "-json", "GOCACHE", "GOMODCACHE").Output()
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
	case "WS_TEST_WAIT_TIMEOUT", "WS_HOLDER_TEST_BINARY", "WS_HOLDER_MEASURE_FDS", "WS_HOLDER_STOP_GUARDIAN", "WS_HOLDER_LINUX_FIXTURE", "WS_HOLDER_LINUX_SCENARIO", "WS_HOLDER_FD_LIMIT_HELPER", "WS_HOLDER_FREE_FDS", "WS_HOLDER_JOB_FIXTURE", "WS_HOLDER_JOB_FIXTURE_OWNER", "WS_HOLDER_JOB_FIXTURE_MODE":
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
	// No implicit default: an empty root must never resolve to the shared
	// <cacheRoot>/dashboard/holders-go namespace, even inside the isolated home.
	for _, kind := range []holderType{holderCore, holderPTY} {
		if dir, err := discoveryDirForKind("", kind); err == nil || dir != "" {
			t.Fatalf("empty %s discovery root resolved %q, %v; want fail-closed refusal", kind, dir, err)
		}
	}
	if _, err := Discover(context.Background(), DiscoveryOptions{}); err == nil {
		t.Fatal("Discover with an empty cache root succeeded")
	}
	if _, err := EnsureHolder(context.Background(), EnsureOptions{Executable: ExecutableIdentity{Path: filepath.Join(root, "ws-mcp"), Hash: strings.Repeat("a", 64)}}); err == nil {
		t.Fatal("EnsureHolder with an empty cache root succeeded")
	}
}

func TestControlEnvPreservesTestWaitTimeout(t *testing.T) {
	if !testControlEnv("WS_TEST_WAIT_TIMEOUT") {
		t.Fatal(`testControlEnv("WS_TEST_WAIT_TIMEOUT") = false, want true`)
	}
	if testControlEnv("WS_UNRELATED_SCRUB_CHECK") {
		t.Fatal(`testControlEnv("WS_UNRELATED_SCRUB_CHECK") = true, want false`)
	}
}
