package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// setupSentinelHomeEndpoint starts a local HTTP server, writes its endpoint
// into an isolated sentinel HOME directory, and sets HOME, USERPROFILE, and
// WS_CACHE_HOME for the current serial test. It closes the server and asserts
// zero wake POSTs via t.Cleanup so fixture cleanup and joins run first.
func setupSentinelHomeEndpoint(t *testing.T) string {
	t.Helper()
	var posts atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(func() {
		server.Close()
		if got := posts.Load(); got != 0 {
			t.Fatalf("sentinel HOME received %d wake posts", got)
		}
	})
	port := server.Listener.Addr().(*net.TCPAddr).Port
	home := t.TempDir()
	dir, err := wsdashboard.Dir(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(wsdashboard.Endpoint{Port: port, Token: "sentinel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("WS_CACHE_HOME", "")
	return home
}

func TestLockLocalWakeIsolation(t *testing.T) {
	home := setupSentinelHomeEndpoint(t)
	t.Run("local-helper", func(t *testing.T) {
		a := startLocalLockAttempt(t, t.TempDir(), 0, "0", lockControllerHooks{})
		a.wait(t, 0, wslock.OutcomePass)
	})
	t.Run("cache-stripped", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		out, stderr := newControllerCapture(), newControllerCapture()
		opts := isolatedLockOptions(t, lockControllerOptions{Domain: uuid.NewString(), Lane: "isolation", LockRoot: root, ProfileFile: filepath.Join(root, "absent"), Executable: self, Env: []string{}, Payload: []string{self, "lock-p1-exit", "0"}, Stdout: out, Stderr: stderr})
		opts.Runtime.Env = slices.DeleteFunc(opts.Runtime.Env, func(entry string) bool { return testEnvKey(entry) == "WS_CACHE_HOME" })
		want := filepath.Join(opts.Runtime.getenv("HOME"), ".cache", wsstate.DefaultCacheDirName)
		if got := opts.Runtime.cacheHome(); got != want || got == filepath.Join(home, ".cache", wsstate.DefaultCacheDirName) {
			t.Fatalf("fallback cache=%q want=%q", got, want)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		code := runLockControllerCore(ctx, opts, nil, lockControllerHooks{})
		if code != 0 {
			t.Fatalf("code=%d stderr=%s", code, stderr.String())
		}
	})
}

func TestLockOptionsIsolation(t *testing.T) {
	rt := processLockRuntime()
	rt.Executable = "fixture-executable"
	rt.HostedInHolder = true
	rt.Stdin = strings.NewReader("fixture input")
	rt.Stdout = newControllerCapture()
	rt.Stderr = newControllerCapture()
	rt.Stops = make(chan os.Signal)
	rt.Env = append(rt.Env, "LOCK_FAKE_SSH=fixture", "WS_MCP_RELEASE_BASE_URL=https://fixture.invalid")
	opts := lockControllerOptions{Runtime: &rt, Env: []string{}, Executable: "child-executable", Cwd: t.TempDir(), Payload: []string{"fixture", "argument"}}
	got := isolatedLockOptions(t, opts)
	if got.Runtime == &rt {
		t.Fatal("helper reused input runtime")
	}
	actual, want := *got.Runtime, rt
	actual.Env, want.Env = nil, nil
	if !reflect.DeepEqual(actual, want) {
		t.Fatalf("runtime metadata changed: got=%+v want=%+v", actual, want)
	}
	unchanged := got
	unchanged.Runtime = opts.Runtime
	if !reflect.DeepEqual(unchanged, opts) {
		t.Fatal("controller fixture metadata changed")
	}
	if child := got.childRuntime(); child.Env == nil || len(child.Env) != 0 {
		t.Fatalf("empty child environment changed: %v", child.Env)
	}
	for _, key := range []string{"PATH", "GOCACHE", "GOMODCACHE", "LOCK_FAKE_SSH", "WS_MCP_RELEASE_BASE_URL"} {
		if got.Runtime.getenv(key) != rt.getenv(key) {
			t.Fatalf("%s changed", key)
		}
	}
	for key := range lockTestHomes("unused") {
		if got.Runtime.getenv(key) == "" || got.Runtime.getenv(key) == rt.getenv(key) {
			t.Fatalf("%s was not isolated", key)
		}
	}
}
