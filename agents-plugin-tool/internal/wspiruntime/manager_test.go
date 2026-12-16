package wspiruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Neither lookup nor probe runs an executable, even with Desktop installed.
func nodeFixture(t *testing.T) (Options, string) {
	t.Helper()
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	node, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Options{
		CacheRoot: wstestutil.CanonicalTempDir(t),
		LookPath: func(name string) (string, error) {
			if name != "node" {
				t.Errorf("unexpected host lookup %q", name)
				return "", os.ErrNotExist
			}
			return node, nil
		},
		Probe: func(ctx context.Context, path string, electron bool) (string, error) {
			if path != node || electron {
				t.Errorf("unexpected probe %q, electron=%t", path, electron)
				return "", os.ErrInvalid
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Error("unbounded version probe")
			}
			return "22.19.0\n", nil
		},
	}, node
}

func fixtureHost(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake host.exe")
	if err := os.WriteFile(path, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireReady(t *testing.T, st RuntimeStatus, binary string, electron bool) {
	t.Helper()
	if !st.Installed || st.Installing || st.Error != "" || st.Version != "1.5.2" ||
		st.BinaryPath != binary || st.Electron != electron || !filepath.IsAbs(st.InstallDir) ||
		st.EntryPath != filepath.Join(st.InstallDir, "pi-mux-host.mjs") {
		t.Fatalf("readiness for %q (electron=%t): %+v", binary, electron, st)
	}
}

func requireUnavailable(t *testing.T, m *Manager, hints ...string) {
	t.Helper()
	st, err := m.Resolve()
	if err == nil || st.Error == "" || err.Error() != st.Error || st.Installed || st.Installing ||
		st.EntryPath != "" || st.BinaryPath != "" || st != m.Status() {
		t.Fatalf("expected unavailable runtime, got %+v, err=%v", st, err)
	}
	for _, hint := range hints {
		if !strings.Contains(st.Error, hint) {
			t.Errorf("missing %q in %q", hint, st.Error)
		}
	}
}

func TestNodeVersionFloor(t *testing.T) {
	for _, version := range []string{"v22.19.0", "22.19.1\n", "23.0.0", "24.22.2", "25.9.0"} {
		if !supportedNode(version) {
			t.Errorf("rejected supported Node %q", version)
		}
	}
	for _, version := range []string{"", "21.99.99", "v22.18.99", "22.19", "22.19.0.0",
		"22.19.-1", "22.19.0-rc.1", "022.19.0", "v23.01.0", "23.0.00", "23.0.4294967296",
		"Electron 45.3.2", "undefined", "22.19.0\n24.22.2", "24.22.2\x00"} {
		if supportedNode(version) {
			t.Errorf("accepted invalid Node %q", version)
		}
	}
}

func TestVersionProbeOutputBound(t *testing.T) {
	var output versionBuffer
	if _, err := output.Write([]byte("22.19.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write(make([]byte, 64)); err == nil {
		t.Error("accepted oversized version output split over two writes")
	}
}

func TestManagerRequiresValidatedHost(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		err           error
	}{
		{"below floor", "v22.18.9", nil},
		{"junk", "Node v25.9.0", nil},
		{"command failed", "25.9.0", errors.New("private probe diagnostics")},
		{"timeout", "25.9.0", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := nodeFixture(t)
			opts.Probe = func(context.Context, string, bool) (string, error) {
				return tc.version, tc.err
			}
			m := NewManager(opts)
			requireUnavailable(t, m, "Node", "22.19", "Desktop", "PATH")
			if strings.Contains(m.Status().Error, "private probe diagnostics") {
				t.Fatal("raw process error escaped into public status")
			}
		})
	}
}

func TestManagerNoImplicitHostOrStandaloneFallback(t *testing.T) {
	opts, node := nodeFixture(t)
	legacy := filepath.Join(opts.CacheRoot, "runtimes", "pi", "v1.5.2-"+runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "pi"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(legacy, name), []byte("legacy"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Match the former .ws-ready validation so an old install would have
	// passed its original availability check on each supported platform.
	legacyDigest := map[string]string{
		"darwin/arm64":  "56b5e194d485ced555667b8ba3276157a8272e9ecde9e001e428af80985bdd9b",
		"darwin/amd64":  "f997a088613514ac97d913aeea7642094d84fe6d46854ff7e64e2c12e536dc50",
		"linux/amd64":   "811c6f2c9e7aaee252b5404252e556fb713aa209c1f7f924226aa77d4ef70cb5",
		"linux/arm64":   "42805cd5615952fcbbfc9c56b04f8feb84395134952e169a6cdc8d7676975666",
		"windows/amd64": "e6adb8cb8c84eca14391ad24b363de9d2be98a89ca3ba3fdee1fa4de32b7f2e8",
		"windows/arm64": "e83404bc5a6003ac950683edd9b6cf499dac91ec890d8439a8c32528de534a77",
	}[runtime.GOOS+"/"+runtime.GOARCH]
	marker, err := json.Marshal(map[string]string{
		"version": "1.5.2", "goos": runtime.GOOS, "goarch": runtime.GOARCH, "sha256": legacyDigest,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, ".ws-ready"), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	// A valid legacy install cannot stand in for a missing SDK or host.
	sdk := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk")
	if err := os.WriteFile(sdk, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireUnavailable(t, NewManager(opts), "Pi SDK", "cache")
	if err := os.Remove(sdk); err != nil {
		t.Fatal(err)
	}
	requireReady(t, NewManager(opts).Status(), node, false)
	withoutNode := opts
	withoutNode.LookPath = nil
	requireUnavailable(t, NewManager(withoutNode), "22.19", "Desktop")
	opts.Probe = nil
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", node)
	requireUnavailable(t, NewManager(opts), "22.19", "Desktop")

	// Older daemons still use their own executable and readiness marker.
	if string(readFixture(t, filepath.Join(legacy, name))) != "legacy" ||
		string(readFixture(t, filepath.Join(legacy, ".ws-ready"))) != string(marker) {
		t.Fatal("SDK resolution modified the legacy install")
	}
}

func TestManagerRejectsUnusableHostBeforeProbe(t *testing.T) {
	opts, _ := nodeFixture(t)
	opts.Probe = func(context.Context, string, bool) (string, error) {
		t.Fatal("probed an unusable host")
		return "", os.ErrInvalid
	}
	paths := []string{"relative", opts.CacheRoot, filepath.Join(opts.CacheRoot, "missing")}
	if runtime.GOOS != "windows" {
		file := fixtureHost(t)
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, file)
	}
	for _, path := range paths {
		opts.LookPath = func(string) (string, error) { return path, nil }
		requireUnavailable(t, NewManager(opts), "22.19")
	}
}

func TestManagerHostReplacement(t *testing.T) {
	opts, _ := nodeFixture(t)
	path := fixtureHost(t)
	opts.LookPath = func(string) (string, error) { return path, nil }
	probes := 0
	opts.Probe = func(context.Context, string, bool) (string, error) {
		probes++
		switch probes {
		case 2:
			// A valid probe of the old file cannot authorize its replacement.
			if err := os.WriteFile(path, []byte("replaced during probe"), 0o700); err != nil {
				t.Fatal(err)
			}
		case 3:
			return "20.0.0", nil
		}
		return "24.22.2", nil
	}
	m := NewManager(opts)
	requireReady(t, m.Status(), path, false)
	if err := os.WriteFile(path, []byte("changed host"), 0o700); err != nil {
		t.Fatal(err)
	}
	requireUnavailable(t, m, "22.19")
	requireUnavailable(t, m, "22.19")
	m.Invalidate()
	requireReady(t, m.Status(), path, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	requireUnavailable(t, m, "22.19")
}

func TestManagerStatusAndLaunchCache(t *testing.T) {
	opts, node := nodeFixture(t)
	lookup, probe := opts.LookPath, opts.Probe
	lookups, probes := 0, 0
	available := false
	opts.LookPath = func(name string) (string, error) {
		lookups++
		if !available {
			return "", os.ErrNotExist
		}
		return lookup(name)
	}
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		probes++
		return probe(ctx, path, electron)
	}
	m := NewManager(opts)
	st := m.Status()
	available = true
	if st.Installed || st.Error == "" || m.Status() != st || lookups != 1 {
		t.Fatalf("negative cache: %+v, lookups=%d", st, lookups)
	}
	// Expire the cached failure without a wall-clock wait.
	m.expires = time.Time{}
	st = m.Status()
	requireReady(t, st, node, false)
	if m.Status() != st || lookups != 2 || probes != 1 {
		t.Fatalf("hot cache: lookups=%d, probes=%d", lookups, probes)
	}
	if got, err := m.Resolve(); err != nil || got != st || lookups != 3 || probes != 1 {
		t.Fatalf("launch with unchanged host: %+v err=%v lookups=%d probes=%d", got, err, lookups, probes)
	}
	m.Invalidate()
	if m.Status() != st || probes != 2 {
		t.Fatalf("Invalidate failed to refresh host, probes=%d", probes)
	}
	available = false
	requireUnavailable(t, m, "22.19")
	available = true
	if got, err := m.Resolve(); err != nil || got != st || m.Status() != st {
		t.Fatalf("launch did not refresh cached failure: %+v, %v", got, err)
	}
}

func TestDesktopPathPersistsBeforeFirstRequest(t *testing.T) {
	opts, node := nodeFixture(t)
	desktop := fixtureHost(t)
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", desktop)
	probe := opts.Probe
	desktopProbes := 0
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		if path == desktop && electron {
			desktopProbes++
			return "24.22.2", nil
		}
		return probe(ctx, path, electron)
	}
	NewManager(opts)
	root := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk")
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 1 || files[0].Name() != "electron-path" {
		t.Fatalf("expected only the validated Desktop hint before first use, got %v, %v", files, err)
	}
	if got := string(readFixture(t, filepath.Join(root, "electron-path"))); got != desktop {
		t.Fatalf("persisted Electron path = %q", got)
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	m := NewManager(opts)
	st := m.Status()
	requireReady(t, st, desktop, true)
	if desktopProbes != 2 {
		t.Fatalf("expected validation on startup and restart, got %d probes", desktopProbes)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 5 ||
		fields["installed"] != true || fields["installing"] != false || fields["binary_path"] != desktop ||
		fields["install_dir"] != st.InstallDir || fields["version"] != st.Version {
		t.Fatalf("unexpected account API readiness fields: %s (%v)", raw, err)
	}
	if err := os.Remove(desktop); err != nil {
		t.Fatal(err)
	}
	got, err := m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, node, false)
	requireReady(t, NewManager(opts).Status(), node, false)
}

func TestDaemonDesktopProbe(t *testing.T) {
	for _, scenario := range []string{"idle", "launch", "fallback", "expired failure", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			opts, node := nodeFixture(t)
			desktop := fixtureHost(t)
			t.Setenv(desktopBinaryEnv, desktop)
			entered, release := make(chan struct{}), make(chan struct{})
			probe := opts.Probe
			var calls atomic.Int32
			opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
				if path != desktop || !electron {
					return probe(ctx, path, electron)
				}
				if calls.Add(1) == 1 {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				if scenario == "fallback" || scenario == "expired failure" && calls.Load() == 1 {
					return "", os.ErrPermission
				}
				return "24.22.2", nil
			}
			m, stop := NewDaemonManager(opts)
			t.Cleanup(stop)
			wstestutil.WaitSignal(t, "Desktop version probe entered", entered)
			p := m.startup
			hint := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk", desktopPathFile)
			if _, err := os.Lstat(hint); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected Desktop hint before validation: %v", err)
			}
			if scenario == "shutdown" {
				stop()
				select {
				case <-p.done:
				default:
					t.Fatal("shutdown returned before joining the probe")
				}
				if _, err := os.Lstat(hint); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("canceled probe persisted a hint: %v", err)
				}
				return
			}
			if scenario == "expired failure" {
				close(release)
				wstestutil.WaitSignal(t, "failed startup probe", p.done)
				p.retryAfter = time.Time{}
				requireReady(t, m.Status(), desktop, true)
				return
			}
			if scenario == "idle" {
				close(release)
				wstestutil.WaitSignal(t, "idle Desktop hint persisted", p.done)
				if string(readFixture(t, hint)) != desktop {
					t.Fatal("incorrect Desktop hint")
				}
				t.Setenv(desktopBinaryEnv, "")
				requireReady(t, NewManager(opts).Status(), desktop, true)
				return
			}
			done := make(chan struct{})
			var st RuntimeStatus
			var err error
			go func() {
				defer close(done)
				st, err = m.Resolve()
			}()
			close(release)
			wstestutil.WaitSignal(t, "launch shared the startup probe", done)
			if err != nil || calls.Load() != 1 {
				t.Fatalf("launch err=%v, Desktop probe count=%d", err, calls.Load())
			}
			if scenario == "fallback" {
				requireReady(t, st, node, false)
			} else {
				requireReady(t, st, desktop, true)
			}
		})
	}
}

func TestDesktopInvalidHintFallsBackToNode(t *testing.T) {
	opts, node := nodeFixture(t)
	desktop := fixtureHost(t)
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", desktop)
	probe := opts.Probe
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		if path == desktop && electron {
			return "21.5.0", nil
		}
		return probe(ctx, path, electron)
	}
	requireReady(t, NewManager(opts).Status(), node, false)
	hint := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk", "electron-path")
	if _, err := os.Stat(hint); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid Desktop path was persisted: %v", err)
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	if err := os.WriteFile(hint, []byte(desktop), 0o600); err != nil {
		t.Fatal(err)
	}
	// An executable can remain on disk after a Desktop update but fail
	// to run as Node. Fall back even when the path itself is valid.
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		if path == desktop && electron {
			return "", os.ErrPermission
		}
		return probe(ctx, path, electron)
	}
	requireReady(t, NewManager(opts).Status(), node, false)
	opts.Probe = probe
	for _, bad := range []string{"relative", desktop + "\n", strings.Repeat("a", 32769)} {
		if err := os.WriteFile(hint, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		requireReady(t, NewManager(opts).Status(), node, false)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(hint, []byte(desktop), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(hint, 0o666); err != nil {
			t.Fatal(err)
		}
		requireReady(t, NewManager(opts).Status(), node, false)
	}
}

func TestRuntimeEnv(t *testing.T) {
	keep := []string{"PATH=/tools", "PI_CODING_AGENT_DIR=/slot", "WS_PI_LOGIN_ACTION=login",
		"WS_PI_LOGIN_METHOD=oauth", "WS_PI_LOGIN_PROVIDER=openai", "CUSTOM=a=b"}
	input := slices.Clone(keep)
	for _, key := range []string{"WS_DESKTOP_ELECTRON_BINARY", "ELECTRON_RUN_AS_NODE", "electron_run_as_node",
		"ELECTRON_NO_ASAR", "PI_OFFLINE", "WS_HOSTED_SESSION", "Ws_Hosted_Session_Key", "WS_HOSTED_SESSION_ROW",
		"WS_MCP_SESSION_URL", "WS_MCP_SESSION_TOKEN", "ws_mcp_other", "Node_Options", "NODE_PATH",
		"NODE_CHANNEL_FD", "NODE_CHANNEL_SERIALIZATION_MODE", "NODE_ICU_DATA", "NODE_REPL_EXTERNAL_MODULE",
		"NODE_COMPILE_CACHE", "NODE_V8_COVERAGE", "NODE_REDIRECT_WARNINGS", "NODE_DEBUG", "NODE_DEBUG_NATIVE",
		"OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES", "LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT",
		"DYLD_INSERT_LIBRARIES"} {
		input = append(input, key+"=inherited")
	}
	for _, electron := range []bool{false, true} {
		want := slices.Clone(keep)
		if electron {
			want = append(want, "ELECTRON_RUN_AS_NODE=1")
		}
		st := RuntimeStatus{Electron: electron}
		if got := st.Env(input); !slices.Equal(got, want) || !slices.Equal(st.Env(got), want) {
			t.Errorf("electron=%t: env=%q, want %q", electron, got, want)
		}
	}
}

func TestDesktopFailedProbeCache(t *testing.T) {
	opts, node := nodeFixture(t)
	desktop := fixtureHost(t)
	t.Setenv(desktopBinaryEnv, desktop)
	base := opts.Probe
	broken := true
	desktopProbes, nodeProbes := 0, 0
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		if path == desktop && electron {
			desktopProbes++
			if broken {
				return "", os.ErrPermission
			}
			return "24.22.2", nil
		}
		if path == node && !electron {
			nodeProbes++
		}
		return base(ctx, path, electron)
	}
	// The ordinary constructor probes once and caches the failure.
	m := NewManager(opts)
	if desktopProbes != 1 {
		t.Fatalf("constructor Desktop probes = %d, want 1", desktopProbes)
	}
	requireReady(t, m.Status(), node, false)
	// A status refresh and repeated launches reuse the cached failure.
	m.expires = time.Time{}
	requireReady(t, m.Status(), node, false)
	got, err := m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, node, false)
	if desktopProbes != 1 || nodeProbes != 1 {
		t.Fatalf("unchanged fallback probed again: Desktop=%d Node=%d", desktopProbes, nodeProbes)
	}
	// A changed executable gets a fresh probe, and the valid host stays cached.
	broken = false
	if err := os.WriteFile(desktop, []byte("replacement desktop binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err = m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, desktop, true)
	got, err = m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, desktop, true)
	if desktopProbes != 2 {
		t.Fatalf("replacement Desktop probes = %d, want 2", desktopProbes)
	}
	// Invalidate clears the valid host and forces a fresh probe.
	broken = true
	m.Invalidate()
	requireReady(t, m.Status(), node, false)
	if desktopProbes != 3 {
		t.Fatalf("invalidation Desktop probes = %d, want 3", desktopProbes)
	}
	// Expire only the cached failure TTL to force another probe.
	m.mu.Lock()
	if len(m.failed) != 1 {
		m.mu.Unlock()
		t.Fatalf("failed Desktop cache = %d entries, want 1", len(m.failed))
	}
	m.failed[0].retryAfter = time.Time{}
	m.mu.Unlock()
	got, err = m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, node, false)
	if desktopProbes != 4 {
		t.Fatalf("expired failure Desktop probes = %d, want 4", desktopProbes)
	}
}

func TestDesktopFailedProbeReprobeOnFileChange(t *testing.T) {
	for _, tc := range []string{"size", "identity", "mode"} {
		t.Run(tc, func(t *testing.T) {
			if tc == "mode" && runtime.GOOS == "windows" {
				t.Skip("executable mode bits are not used on Windows")
			}
			opts, node := nodeFixture(t)
			desktop := fixtureHost(t)
			t.Setenv(desktopBinaryEnv, desktop)
			base := opts.Probe
			broken := true
			probes := 0
			opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
				if path == desktop && electron {
					probes++
					if broken {
						return "", os.ErrPermission
					}
					return "24.22.2", nil
				}
				return base(ctx, path, electron)
			}
			m := NewManager(opts)
			got, err := m.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			requireReady(t, got, node, false)
			if probes != 1 {
				t.Fatalf("initial Desktop probes = %d, want 1", probes)
			}
			broken = false
			switch tc {
			case "size":
				if err := os.WriteFile(desktop, []byte("replacement desktop binary"), 0o700); err != nil {
					t.Fatal(err)
				}
			case "identity":
				info, err := os.Stat(desktop)
				if err != nil {
					t.Fatal(err)
				}
				replacement := desktop + ".new"
				if err := os.WriteFile(replacement, []byte("fixture"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(replacement, desktop); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(desktop, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			got, err = m.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			requireReady(t, got, desktop, true)
			if probes != 2 {
				t.Fatalf("%s change Desktop probes = %d, want 2", tc, probes)
			}
		})
	}
}

func TestDesktopFailedProbeMultipleCandidates(t *testing.T) {
	opts, node := nodeFixture(t)
	desktopEnv := fixtureHost(t)
	desktopPersisted := fixtureHost(t)
	t.Setenv(desktopBinaryEnv, desktopEnv)
	root := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, desktopPathFile), []byte(desktopPersisted), 0o600); err != nil {
		t.Fatal(err)
	}
	base := opts.Probe
	broken := map[string]bool{desktopEnv: true, desktopPersisted: true}
	probes := map[string]int{}
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		if electron {
			probes[path]++
			if broken[path] {
				return "", os.ErrPermission
			}
			return "24.22.2", nil
		}
		return base(ctx, path, electron)
	}
	m := NewManager(opts)
	if probes[desktopEnv] != 1 {
		t.Fatalf("constructor env Desktop probes = %d, want 1", probes[desktopEnv])
	}
	requireReady(t, m.Status(), node, false)
	if probes[desktopEnv] != 1 || probes[desktopPersisted] != 1 {
		t.Fatalf("candidate probes = %v, want one each", probes)
	}
	// Repeat Resolve and refresh do not reprobe either unchanged broken binary.
	if _, err := m.Resolve(); err != nil {
		t.Fatal(err)
	}
	m.expires = time.Time{}
	requireReady(t, m.Status(), node, false)
	if probes[desktopEnv] != 1 || probes[desktopPersisted] != 1 {
		t.Fatalf("repeat candidate probes = %v, want one each", probes)
	}
	// Replacing the persisted binary reprobes it and selects Desktop.
	broken[desktopPersisted] = false
	if err := os.WriteFile(desktopPersisted, []byte("replacement persisted binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, got, desktopPersisted, true)
	if _, err := m.Resolve(); err != nil {
		t.Fatal(err)
	}
	if probes[desktopPersisted] != 2 {
		t.Fatalf("replacement persisted probes = %d, want 2", probes[desktopPersisted])
	}
	// Memory stays bounded as the environment path changes across broken files.
	for i := 0; i < 4; i++ {
		next := fixtureHost(t)
		broken[next] = true
		t.Setenv(desktopBinaryEnv, next)
		if _, err := m.Resolve(); err != nil {
			t.Fatal(err)
		}
		if probes[next] != 1 {
			t.Fatalf("new candidate %q probes = %d, want 1", next, probes[next])
		}
		m.mu.Lock()
		n := len(m.failed)
		m.mu.Unlock()
		if n > maxDesktopFailures {
			t.Fatalf("failed Desktop cache grew to %d entries", n)
		}
	}
}

func TestDaemonDesktopFailedProbeCache(t *testing.T) {
	t.Run("unchanged fallback", func(t *testing.T) {
		opts, node := nodeFixture(t)
		desktop := fixtureHost(t)
		t.Setenv(desktopBinaryEnv, desktop)
		base := opts.Probe
		var probes atomic.Int32
		opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
			if path == desktop && electron {
				probes.Add(1)
				return "", os.ErrPermission
			}
			return base(ctx, path, electron)
		}
		m, stop := NewDaemonManager(opts)
		t.Cleanup(stop)
		p := m.startup
		if p == nil {
			t.Fatal("missing startup probe")
		}
		wstestutil.WaitSignal(t, "failed Desktop startup probe", p.done)
		if probes.Load() != 1 {
			t.Fatalf("startup Desktop probes = %d, want 1", probes.Load())
		}
		hint := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk", desktopPathFile)
		if _, err := os.Lstat(hint); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed startup probe persisted a hint: %v", err)
		}
		got, err := m.Resolve()
		if err != nil {
			t.Fatal(err)
		}
		requireReady(t, got, node, false)
		m.expires = time.Time{}
		requireReady(t, m.Status(), node, false)
		if _, err := m.Resolve(); err != nil {
			t.Fatal(err)
		}
		if probes.Load() != 1 {
			t.Fatalf("repeat Resolve/Status reprobed failed Desktop: %d", probes.Load())
		}
		m.mu.Lock()
		if len(m.failed) != 1 {
			m.mu.Unlock()
			t.Fatalf("failed Desktop cache = %d entries, want 1", len(m.failed))
		}
		m.failed[0].retryAfter = time.Time{}
		m.mu.Unlock()
		if _, err := m.Resolve(); err != nil {
			t.Fatal(err)
		}
		if probes.Load() != 2 {
			t.Fatalf("expired failure Desktop probes = %d, want 2", probes.Load())
		}
	})
	t.Run("invalidated startup probe", func(t *testing.T) {
		opts, _ := nodeFixture(t)
		desktop := fixtureHost(t)
		t.Setenv(desktopBinaryEnv, desktop)
		base := opts.Probe
		entered := make(chan struct{})
		var probes atomic.Int32
		var valid atomic.Bool
		opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
			if path == desktop && electron {
				if probes.Add(1) == 1 {
					close(entered)
					<-ctx.Done()
					return "", ctx.Err()
				}
				if !valid.Load() {
					return "", os.ErrPermission
				}
				return "24.22.2", nil
			}
			return base(ctx, path, electron)
		}
		m, stop := NewDaemonManager(opts)
		t.Cleanup(stop)
		p := m.startup
		wstestutil.WaitSignal(t, "Desktop startup probe entered", entered)
		m.Invalidate()
		select {
		case <-p.done:
		default:
			t.Fatal("Invalidate returned before joining the startup probe")
		}
		hint := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk", desktopPathFile)
		if _, err := os.Lstat(hint); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalidated startup probe persisted a hint: %v", err)
		}
		if len(m.failed) != 0 {
			t.Fatalf("invalidated startup probe cached a failure: %d", len(m.failed))
		}
		valid.Store(true)
		got, err := m.Resolve()
		if err != nil {
			t.Fatal(err)
		}
		requireReady(t, got, desktop, true)
		if probes.Load() != 2 {
			t.Fatalf("post-invalidation Desktop probes = %d, want 2", probes.Load())
		}
	})
}
