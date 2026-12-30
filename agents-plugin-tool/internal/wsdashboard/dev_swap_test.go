package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const devSwapRoute = "/api/dev/live-source/swap"

func writeSwapOverride(t *testing.T, home, raw string) {
	t.Helper()
	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

func TestDevSwapAllowed(t *testing.T) {
	home := t.TempDir()
	cfg := &ConfigBackend{Options: wsconfig.Options{ConfigHome: home}}
	for _, raw := range []string{"", "false", "true", "TRUE", " true "} {
		data, _ := json.Marshal(map[string]any{"overrides": map[string]string{"dashboard.dev_source_swap_enabled": raw}})
		writeSwapOverride(t, home, string(data))
		for _, version := range []string{"0.55.4-dev", "0.55.4", "0.55.4-canary.1", "0.55.4-dev.1"} {
			want := version == "0.55.4-dev" || raw == "true"
			got, reason := swapAllowed(version, cfg)
			if got != want || (got && reason != "") || (!got && reason != devSwapRefusal) {
				t.Errorf("version=%q override=%q: %v %q; want %v", version, raw, got, reason, want)
			}
		}
	}
	for _, raw := range []string{"{}", "{", `{"overrides":{"dashboard.dev_source_swap_enabled":true}}`} {
		writeSwapOverride(t, home, raw)
		if allowed, _ := swapAllowed("0.55.4", cfg); allowed {
			t.Errorf("invalid/unset config enabled swap: %s", raw)
		}
	}
	path := filepath.Join(home, "config.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	for _, backend := range []*ConfigBackend{nil, cfg} {
		if allowed, _ := swapAllowed("0.55.4", backend); allowed {
			t.Fatal("nil/missing config enabled release swap")
		}
		if allowed, _ := swapAllowed("0.55.4-dev", backend); !allowed {
			t.Fatal("dev build needs no config")
		}
	}
}

func makeSwapTree(t *testing.T, root string) string {
	t.Helper()
	for _, sub := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func swapBody(path string) string {
	raw, _ := json.Marshal(map[string]string{"path": path})
	return string(raw)
}

func TestDevSwapPathNormalizationAndCase(t *testing.T) {
	repo := t.TempDir()
	tool := makeSwapTree(t, filepath.Join(repo, "agents-plugin-tool"))
	real, err := filepath.EvalSymlinks(tool)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{repo, tool} {
		got, err := normalizeDevSource(input)
		if err != nil || got != real {
			t.Fatalf("normalize %s = %s, %v; want %s", input, got, err, real)
		}
	}
	// Plain paths and registered worktrees use the same normalization.
	plain := makeSwapTree(t, t.TempDir())
	if got, err := normalizeDevSource(plain); err != nil || !admittedDevSource(got, []string{plain}) {
		t.Fatalf("plain source = %q, %v", got, err)
	}
	old := foldWorkspacePaths
	foldWorkspacePaths = true
	t.Cleanup(func() { foldWorkspacePaths = old })
	if !devSourceWithin(strings.ToUpper(repo), strings.ToLower(tool)) {
		t.Fatal("Windows path identity refused a differently cased allowed root")
	}
	if devSourceWithin(repo, repo+"-outside") || devSourceWithin(tool, repo) {
		t.Fatal("path comparison admitted a sibling or parent")
	}
}

func TestDevSwapRouteGatesAndAdmission(t *testing.T) {
	home := t.TempDir()
	writeSwapOverride(t, home, `{"overrides":{"dashboard.dev_source_swap_enabled":"true"}}`)
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
		o.Version = "0.55.4"
		o.LAN = true
		o.Config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: home}}
	})
	t.Cleanup(func() { wsdevassets.Revert() })
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	lan := viewer{peer: "192.168.7.30:55000", host: "dev.example:29417", cookie: readLANToken(t, f.dir)}
	tool := makeSwapTree(t, filepath.Join(f.project, "agents-plugin-tool"))
	if w := serve(f.d, lan, http.MethodPost, devSwapRoute, swapBody(tool)); w.Code != 404 {
		t.Fatalf("LAN = %d %s", w.Code, w.Body.String())
	}
	if w := serve(f.d, local, http.MethodGet, devSwapRoute, ""); w.Code != 405 {
		t.Fatalf("GET = %d", w.Code)
	}
	for _, origin := range []string{"", "null"} {
		r := httptest.NewRequest(http.MethodPost, "http://"+local.host+devSwapRoute, strings.NewReader(swapBody(tool)))
		r.RemoteAddr = local.peer
		r.AddCookie(localhostTestCookie(t, f.d))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		f.d.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("Origin %q = %d", origin, w.Code)
		}
	}
	tok, revoke, err := f.d.screenshotAuth.mint(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	r := httptest.NewRequest(http.MethodPost, "http://"+local.host+devSwapRoute, strings.NewReader(swapBody(tool)))
	r.RemoteAddr = local.peer
	r.Header.Set("Origin", "http://"+local.host)
	r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: tok})
	w := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(w, r)
	if w.Code < 400 || f.d.screenshotRenderAuthenticated(r) {
		t.Fatalf("screenshot cookie POST admitted: %d", w.Code)
	}
	for _, body := range []string{"", "{", "null", "{}", `{"path":""}`, `{"path":"relative"}`, `{"path":"/","extra":1}`, swapBody(tool) + "{}", swapBody(tool) + strings.Repeat(" ", 4096)} {
		w := serve(f.d, local, http.MethodPost, devSwapRoute, body)
		if w.Code != 400 {
			t.Errorf("invalid body %.80q = %d %s", body, w.Code, w.Body.String())
		}
	}
	outside := makeSwapTree(t, t.TempDir())
	if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(outside)); w.Code != 403 {
		t.Fatalf("outside = %d %s", w.Code, w.Body.String())
	}
	if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(t.TempDir())); w.Code != 400 {
		t.Fatalf("missing assets = %d %s", w.Code, w.Body.String())
	}
	t.Run("symlink escape", func(t *testing.T) {
		link := filepath.Join(f.project, "escape")
		if err := os.Symlink(outside, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(link)); w.Code != 403 {
			t.Fatalf("symlink escape = %d %s", w.Code, w.Body.String())
		}
	})
	// Release config is read anew on every request, without a daemon restart.
	for _, enabled := range []bool{false, true, false} {
		raw, _ := json.Marshal(map[string]any{"overrides": map[string]string{"dashboard.dev_source_swap_enabled": "false"}})
		if enabled {
			raw = []byte(`{"overrides":{"dashboard.dev_source_swap_enabled":"true"}}`)
		}
		writeSwapOverride(t, home, string(raw))
		w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(tool))
		want := 403
		if enabled {
			want = 200
		}
		if w.Code != want || (!enabled && !strings.Contains(w.Body.String(), devSwapRefusal)) {
			t.Fatalf("override %v = %d %s", enabled, w.Code, w.Body.String())
		}
	}
}

func TestDevSwapRouteRefreshAndRevert(t *testing.T) {
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
		o.Version = "0.55.4-dev"
		o.refreshInterval = time.Hour
		o.keepAlive = time.Hour
	})
	// The tree moves into the workspace before anything mounts it: Windows
	// retires watchers asynchronously, so a mounted root cannot be renamed
	// right after Revert.
	root, _ := copyLiveTree(t)
	tool := filepath.Join(f.project, "agents-plugin-tool")
	if err := os.Rename(root, tool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wsdevassets.Revert() })
	dash := func(name string) string { return filepath.Join(tool, devAssetDir, name) }
	editFile(t, dash("dashboard.tmpl"), `{{define "index"}}`, `{{define "index"}}<span>leaf-d-live-marker</span>`)
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	events := openSSE(t, f.base+"/events")
	embeddedID := nextDevAssetID(t, events)
	nextDevEvent(t, events, "region")
	before := wsdevassets.Current().Gen
	inputs := []string{f.project, tool}
	if runtime.GOOS == "windows" {
		inputs = append(inputs, strings.ToUpper(f.project))
	}
	for _, input := range inputs {
		w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(input))
		if w.Code != 200 {
			t.Fatalf("swap %s = %d %s", input, w.Code, w.Body.String())
		}
		var state map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		snap := wsdevassets.Current()
		if snap.Gen != before+1 || len(state) != 12 || state["held"] != false || state["hold_reason"] != "" || state["active"] != true || state["path"] != snap.Root.Dir() || state["generation"] != float64(snap.Gen) || state["epoch"] != float64(wsdevassets.CurrentStatus().Epoch) || state["build"] != "dev" || state["swap_allowed"] != true || state["swap_refusal"] != "" || state["ems_url"] != "/dev/ems" {
			t.Fatalf("swap status = %s", w.Body.String())
		}
		if _, present := state["last_error"]; !present {
			t.Fatal("missing last_error")
		}
		before = snap.Gen
		liveID := nextDevAssetID(t, events)
		if liveID == embeddedID || strings.HasPrefix(liveID, "dev-error-") {
			t.Fatalf("swap id = %s", liveID)
		}
		w = serve(f.d, local, http.MethodGet, "/?frame=1", "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "leaf-d-live-marker") || dataAssets(t, w.Body.String()) != liveID {
			t.Fatalf("swapped page = %d; marker=%v", w.Code, strings.Contains(w.Body.String(), "leaf-d-live-marker"))
		}
		status := serve(f.d, local, http.MethodGet, "/api/dev/live-source", "")
		var statusState map[string]any
		if err := json.Unmarshal(status.Body.Bytes(), &statusState); err != nil {
			t.Fatalf("status json = %s (%v)", status.Body.String(), err)
		}
		// POST and GET capture separate instants: every field but the
		// draining retiring count must agree, and retiring stays numeric.
		for _, m := range []map[string]any{state, statusState} {
			retiring, ok := m["retiring"].(float64)
			if !ok || retiring < 0 {
				t.Fatalf("retiring = %#v, want a non-negative number", m["retiring"])
			}
			delete(m, "retiring")
		}
		if !reflect.DeepEqual(state, statusState) {
			t.Fatalf("swap/status stable fields differ: %#v versus %#v", state, statusState)
		}
	}
	// A registered worktree (rather than only a workspace) is also admitted.
	worktree := t.TempDir()
	f.addSession(t, "swaptree", worktree, "swap")
	waitFor(t, "worktree in rail inventory", func() bool {
		_, trees, _ := f.d.settingsTargets()
		for _, tree := range trees {
			if admissionPathKey(tree.path) == admissionPathKey(worktree) {
				return true
			}
		}
		return false
	})
	worktreeTool := filepath.Join(worktree, "agents-plugin-tool")
	if err := os.CopyFS(worktreeTool, os.DirFS(tool)); err != nil {
		t.Fatal(err)
	}
	if got, err := normalizeDevSource(worktree); err != nil || !admittedDevSource(got, []string{worktreeTool}) || !admittedDevSource(got, f.d.devSourceRoots()) {
		t.Fatalf("worktree normalization/admission = %s, %v", got, err)
	}
	if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(worktree)); w.Code != 200 {
		t.Fatalf("worktree swap = %d %s", w.Code, w.Body.String())
	}
	liveID := nextDevAssetID(t, events)
	if liveID == embeddedID || strings.HasPrefix(liveID, "dev-error-") {
		t.Fatalf("worktree swap id = %s", liveID)
	}
	w := serve(f.d, local, http.MethodPost, "/dev/ems/revert", "")
	if w.Code != 303 || wsdevassets.Current().Root != nil {
		t.Fatalf("revert = %d", w.Code)
	}
	// Windows may deliver delayed CopyFS write notifications after the new
	// root's watcher is armed. Each revision emits an assets event even when
	// its content ID is unchanged; those live events can precede the revert.
	// Ignore only that known live ID, and require the next changed ID to be
	// exactly the original embedded ID, within one bounded event budget.
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("stream closed waiting for reverted assets")
			}
			if ev.name != "assets" {
				continue
			}
			var got assetsEvent
			if err := json.Unmarshal([]byte(ev.data), &got); err != nil {
				t.Fatal(err)
			}
			if got.ID == liveID {
				continue
			}
			if got.ID != embeddedID {
				t.Fatalf("revert id %s, want %s", got.ID, embeddedID)
			}
			return
		case <-timer.C:
			t.Fatalf("stream never reverted from %s to %s", liveID, embeddedID)
		}
	}
}

func TestDaemonCurlDevSwapBoundary(t *testing.T) {
	f := startPageFixture(t)
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		_, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: method, Path: devSwapRoute})
		if control, ok := IsDaemonControlError(err); !ok || control.Code != "forbidden_path" {
			t.Fatalf("%s swap = %v", method, err)
		}
	}
	if isDaemonCurlForbiddenPath("/dev/ems/revert") || isDaemonCurlForbiddenPath("/api/dev/live-source") {
		t.Fatal("recovery or status classified forbidden")
	}
	_, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: "/dev/ems/revert"})
	if control, ok := IsDaemonControlError(err); !ok || control.Code != "no_active_tab" {
		t.Fatalf("revert did not reach confirmation gate: %v", err)
	}
	status, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "GET", Path: "/api/dev/live-source"})
	if err != nil || status.Status != 200 {
		t.Fatalf("status curl = %#v, %v", status, err)
	}
}

func TestDevSwapAdmissionSymlinkIdentity(t *testing.T) {
	root := makeSwapTree(t, t.TempDir())
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	real, err := normalizeDevSource(alias)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if real != expected || !admittedDevSource(real, []string{alias}) || !admittedDevSource(real, []string{root}) {
		t.Fatal("dev source alias was not resolved and admitted")
	}
	if _, err := normalizeDevSource(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing dev source admitted")
	}
}

func TestDevSwapPooledWorktrees(t *testing.T) {
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) { o.Version = "0.55.4-dev" })
	t.Cleanup(func() { wsdevassets.Revert() })
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	pool := filepath.Join(filepath.Dir(f.project), ".ws-worktrees", filepath.Base(f.project))
	t.Cleanup(func() { os.RemoveAll(pool) })
	pooled := filepath.Join(pool, "feature")
	makeSwapTree(t, filepath.Join(pooled, "agents-plugin-tool"))
	for i := 0; i < 2; i++ {
		before := wsdevassets.Current().Gen
		w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(pooled))
		if w.Code != 200 || wsdevassets.Current().Gen != before+1 {
			t.Fatalf("pooled swap = %d %s", w.Code, w.Body.String())
		}
	}
	outside := makeSwapTree(t, t.TempDir())
	// An adjacent repository's pool must never be admitted.
	other := filepath.Join(filepath.Dir(pool), filepath.Base(f.project)+"-unregistered")
	t.Cleanup(func() { os.RemoveAll(other) })
	unregistered := makeSwapTree(t, filepath.Join(other, "feature", "agents-plugin-tool"))
	if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(unregistered)); w.Code != 403 {
		t.Fatalf("unregistered pool = %d %s", w.Code, w.Body.String())
	}
	t.Run("symlink escape", func(t *testing.T) {
		link := filepath.Join(pooled, "escape")
		if err := os.Symlink(outside, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		if w := serve(f.d, local, http.MethodPost, devSwapRoute, swapBody(link)); w.Code != 403 {
			t.Fatalf("pool symlink escape = %d %s", w.Code, w.Body.String())
		}
	})
	if w := serve(f.d, local, http.MethodPost, "/dev/ems/revert", ""); w.Code != 303 || wsdevassets.Current().Root != nil {
		t.Fatalf("pooled revert = %d %s", w.Code, w.Body.String())
	}
}

// Exercise the Python helper through the real HTTP access guard. Only endpoint
// discovery is substituted, so an unauthenticated status GET cannot pass.
func TestDevLiveSourceCLIStatusAuthentication(t *testing.T) {
	python := holderPython(t)
	f := startPageFixture(t, func(o *DaemonOptions) { o.Version = "0.55.4-dev" })
	response, err := http.Get(f.base + "/api/dev/live-source")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", response.StatusCode)
	}
	script, err := filepath.Abs("../../../scripts/dev.py")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := json.Marshal(f.d.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-B", "-c", `
import contextlib, importlib.util, io, json, sys
from types import SimpleNamespace
spec = importlib.util.spec_from_file_location("dev", sys.argv[1])
dev = importlib.util.module_from_spec(spec)
spec.loader.exec_module(dev)
endpoint = json.loads(sys.argv[2])
dev.load_launcher = lambda: SimpleNamespace(
    proxy_daemon_dir=lambda env: None,
    read_daemon_endpoint=lambda directory: endpoint,
)
stdout = io.StringIO()
with contextlib.redirect_stdout(stdout):
    result = dev.main(["live-source", "status"])
assert result == 0, stdout.getvalue()
for field in ("active", "path", "generation", "build", "swap_allowed", "last_error"):
    assert field + ":" in stdout.getvalue(), stdout.getvalue()
endpoint["token"] = "invalid-token"
stderr = io.StringIO()
with contextlib.redirect_stderr(stderr):
    result = dev.main(["live-source", "status"])
assert result == 1 and "HTTP 401" in stderr.getvalue(), stderr.getvalue()
print("CLI status through real access guard: PASS")
`, script, string(endpoint))
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("CLI status authentication: %v", err)
	}
}

func TestDevSwapNormalizeAssetDirectories(t *testing.T) {
	for _, scenario := range []string{"direct", "single child", "ambiguous", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			want := ""
			switch scenario {
			case "direct":
				want = makeSwapTree(t, root)
				makeSwapTree(t, filepath.Join(root, "also-matches"))
			case "single child":
				want = makeSwapTree(t, filepath.Join(root, "custom-package"))
				if err := os.Mkdir(filepath.Join(root, "unrelated"), 0755); err != nil {
					t.Fatal(err)
				}
			case "ambiguous":
				makeSwapTree(t, filepath.Join(root, "first"))
				makeSwapTree(t, filepath.Join(root, "second"))
			}
			got, err := normalizeDevSource(root)
			if want == "" {
				message := "source path must contain the asset directories"
				if scenario == "ambiguous" {
					message = "ambiguous"
				}
				if err == nil || !strings.Contains(err.Error(), message) || got != "" {
					t.Fatalf("normalize = %q, %v; want %q error", got, err, message)
				}
				return
			}
			want, resolveErr := filepath.EvalSymlinks(want)
			if resolveErr != nil {
				t.Fatal(resolveErr)
			}
			if err != nil || got != want {
				t.Fatalf("normalize = %q, %v; want %q", got, err, want)
			}
		})
	}
}
