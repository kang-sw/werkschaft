package wspiruntime

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSDKColdExtraction(t *testing.T) {
	opts, node := nodeFixture(t)
	st := NewManager(opts).Status()
	requireReady(t, st, node, false)

	names := []string{"pi-mux-host.mjs", "package.json", "NOTICES.txt", "quickjs.wasm", "photon_rs_bg.wasm"}
	files, err := os.ReadDir(st.InstallDir)
	if err != nil || len(files) != len(names) {
		t.Fatalf("SDK contents: %v, err=%v", files, err)
	}
	digest := sha256.New()
	for _, name := range names {
		// Derive the address from the shipped files independently of the
		// manager's cached manifest and extraction code.
		z, err := gzip.NewReader(bytes.NewReader(readFixture(t, "sdk/"+name+".gz")))
		if err != nil {
			t.Fatal(err)
		}
		want, err := io.ReadAll(io.LimitReader(z, 16<<20+1))
		z.Close()
		if err != nil {
			t.Fatal(err)
		}
		data := readFixture(t, filepath.Join(st.InstallDir, name))
		if len(want) > 16<<20 || !bytes.Equal(data, want) {
			t.Fatalf("extracted %s differs from shipped content", name)
		}
		fmt.Fprintf(digest, "%s\x00%x\n", name, sha256.Sum256(data))
		switch name {
		case "package.json":
			var pkg struct{ Name, Version, License string }
			if err := json.Unmarshal(data, &pkg); err != nil || pkg.Name != "@earendil-works/pi-coding-agent" ||
				pkg.Version != st.Version || pkg.License != "MIT" {
				t.Fatalf("invalid Pi SDK package metadata: %+v, %v", pkg, err)
			}
		case "NOTICES.txt":
			if !bytes.Contains(data, []byte("MIT License")) || !bytes.Contains(data, []byte("Mario Zechner")) {
				t.Error("missing Pi attribution")
			}
		case "pi-mux-host.mjs":
			if !bytes.Contains(data, []byte(strconv.Quote(wsharnessenv.WorkerMarker))) {
				t.Errorf("SDK host missing worker marker %q", wsharnessenv.WorkerMarker)
			}
			for _, marker := range []string{"--mux", "--stdio", "--pty", "--print", "--login", "WSLOGIN ",
				"ws-pi-login:", "WS_PI_LOGIN_ACTION", "prompt_cancel", "ws-pi-rpc-bridge", "builtin:ws-bridge",
				"after_provider_response", "quickjs.wasm", "photon_rs_bg.wasm"} {
				if !bytes.Contains(data, []byte(marker)) {
					t.Errorf("SDK host missing %q", marker)
				}
			}
			for _, key := range []string{"WS_MCP_SESSION_TOKEN", "WS_MCP_SESSION_URL"} {
				if bytes.Contains(data, []byte(key)) {
					t.Errorf("SDK still references %s", key)
				}
			}
		default:
			if !bytes.HasPrefix(data, []byte("\x00asm\x01\x00\x00\x00")) {
				t.Errorf("invalid WASM header in %s", name)
			}
		}
	}
	dir := filepath.Join(opts.CacheRoot, "runtimes", "pi-sdk", fmt.Sprintf("%x", digest.Sum(nil)))
	if st.InstallDir != dir {
		t.Fatalf("content address = %q, want %q", st.InstallDir, dir)
	}
	if got := NewManager(opts).Status(); got != st {
		t.Fatalf("restart changed SDK readiness: %+v", got)
	}
}

func TestSDKConcurrentColdManagers(t *testing.T) {
	opts, node := nodeFixture(t)
	probe := opts.Probe
	var probes atomic.Int32
	opts.Probe = func(ctx context.Context, path string, electron bool) (string, error) {
		probes.Add(1)
		return probe(ctx, path, electron)
	}
	managers := []*Manager{NewManager(opts), NewManager(opts)}
	start, done := make(chan struct{}), make(chan struct{})
	var results [8]RuntimeStatus
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = managers[i%len(managers)].Status()
		}()
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	close(start)
	wstestutil.WaitSignal(t, "cold SDK publication", done)
	requireReady(t, results[0], node, false)
	for _, st := range results {
		if st != results[0] {
			t.Fatalf("inconsistent readiness: %+v vs %+v", st, results[0])
		}
	}
	if n := probes.Load(); n != int32(len(managers)) {
		t.Errorf("got %d probes, want one per manager", n)
	}
	dir := results[0].InstallDir
	files, err := os.ReadDir(filepath.Dir(dir))
	if err != nil || len(files) != 1 || files[0].Name() != filepath.Base(dir) {
		t.Fatalf("expected one published SDK and no staging files: %v, %v", files, err)
	}
}

func TestSDKVerificationIO(t *testing.T) {
	opts, node := nodeFixture(t)
	m := NewManager(opts)
	opens := make(map[string]int)
	m.openAsset = func(path string) (*os.File, error) {
		opens[filepath.Base(path)]++
		return os.Open(path)
	}
	st := m.Status()
	requireReady(t, st, node, false)
	check := func(phase string, want map[string]int) {
		t.Helper()
		if !maps.Equal(opens, want) {
			t.Fatalf("%s asset opens = %v, want %v", phase, opens, want)
		}
		clear(opens)
	}
	all := map[string]int{sdkEntry: 1, "package.json": 1, "NOTICES.txt": 1, "quickjs.wasm": 1, "photon_rs_bg.wasm": 1}
	check("cold", all)

	launch := func() {
		t.Helper()
		start, done := make(chan struct{}), make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if got, err := m.Resolve(); err != nil || got != st {
					t.Errorf("resolve: %+v, %v", got, err)
				}
			}()
		}
		close(start)
		go func() { wg.Wait(); close(done) }()
		wstestutil.WaitSignal(t, "eight Pi admissions", done)
	}
	launch()
	check("eight warm launches", nil)
	m.expires = time.Time{}
	if m.Status() != st {
		t.Fatal("expired status lost readiness")
	}
	check("expired status", nil)

	// Replace one file with another inode of identical size, mode and mtime.
	path := filepath.Join(st.InstallDir, "package.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	want := readFixture(t, path)
	bad := bytes.Clone(want)
	bad[0] ^= 1
	tmp := path + ".replacement"
	if err := os.WriteFile(tmp, bad, info.Mode()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(st.InstallDir, "quickjs.wasm")); err != nil {
		t.Fatal(err)
	}
	launch()
	check("changed and missing file repairs", map[string]int{"package.json": 2, "quickjs.wasm": 1})
	if !bytes.Equal(readFixture(t, path), want) {
		t.Fatal("same-size replacement survived repair")
	}
	m.Invalidate()
	requireReady(t, m.Status(), node, false)
	check("explicit invalidation", all)
}

func TestSDKRejectsChangeDuringVerification(t *testing.T) {
	opts, node := nodeFixture(t)
	m := NewManager(opts)
	st := m.Status()
	requireReady(t, st, node, false)
	m.Invalidate()
	m.openAsset = func(path string) (*os.File, error) {
		if filepath.Base(path) == "package.json" {
			// The entry was verified first. A later stat must not bless
			// the replacement using the old file's digest.
			if err := os.Remove(st.EntryPath); err != nil {
				t.Fatal(err)
			}
		}
		return os.Open(path)
	}
	requireUnavailable(t, m, "changed during verification")
	m.openAsset = os.Open
	if got, err := m.Resolve(); got != st || err != nil {
		t.Fatalf("retry: %+v, %v", got, err)
	}
}

func TestSDKWarmSymlinkRepair(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires Windows privileges")
	}
	opts, node := nodeFixture(t)
	m := NewManager(opts)
	st := m.Status()
	requireReady(t, st, node, false)
	outside := filepath.Join(opts.CacheRoot, "original")
	if err := os.Rename(st.EntryPath, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, st.EntryPath); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Resolve(); err != nil || got != st {
		t.Fatalf("repair symlink: %+v, %v", got, err)
	}
	info, err := os.Lstat(st.EntryPath)
	if err != nil || !info.Mode().IsRegular() || !bytes.Equal(readFixture(t, st.EntryPath), readFixture(t, outside)) {
		t.Fatalf("SDK entry was redirected: %v, %v", info, err)
	}
}

func TestSDKLaunchRepairsStaleAssets(t *testing.T) {
	opts, node := nodeFixture(t)
	m := NewManager(opts)
	st := m.Status()
	requireReady(t, st, node, false)
	original := make(map[string][]byte)
	for _, name := range []string{"pi-mux-host.mjs", "package.json", "NOTICES.txt", "quickjs.wasm", "photon_rs_bg.wasm"} {
		path := filepath.Join(st.InstallDir, name)
		data := readFixture(t, path)
		original[path] = bytes.Clone(data)
		if name == "pi-mux-host.mjs" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		data[len(data)/2] ^= 1 // same size, different digest
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(m.Status().EntryPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hot status unexpectedly re-extracted the entry: %v", err)
	}
	if got, err := m.Resolve(); err != nil || got != st {
		t.Fatalf("launch repair: %+v, %v", got, err)
	}
	for path, want := range original {
		if !bytes.Equal(readFixture(t, path), want) {
			t.Errorf("failed to restore %s", path)
		}
	}

	entry := original[st.EntryPath]
	entry[0] ^= 1
	if err := os.WriteFile(st.EntryPath, entry, 0o600); err != nil {
		t.Fatal(err)
	}
	entry[0] ^= 1
	if got := NewManager(opts).Status(); got != st || !bytes.Equal(readFixture(t, st.EntryPath), entry) {
		t.Fatalf("restart did not restore same-size corrupt host script: %+v", got)
	}
}

func TestSDKUnusableCache(t *testing.T) {
	opts, node := nodeFixture(t)
	root := filepath.Join(opts.CacheRoot, "runtimes")
	if err := os.WriteFile(root, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(opts)
	requireUnavailable(t, m, "Pi SDK", "cache")
	requireUnavailable(t, NewManager(opts), "Pi SDK", "cache")
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	st, err := m.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	requireReady(t, st, node, false)
	// A present script alone cannot make a broken WASM dependency usable.
	wasm := filepath.Join(st.InstallDir, "quickjs.wasm")
	if err := os.Remove(wasm); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(wasm, 0o700); err != nil {
		t.Fatal(err)
	}
	requireUnavailable(t, m, "Pi SDK", "cache")
	if err := os.Remove(wasm); err != nil {
		t.Fatal(err)
	}
	m.Invalidate()
	requireReady(t, m.Status(), node, false)
}

func TestSDKRefusesRedirectedCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires Windows privileges")
	}
	opts, _ := nodeFixture(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(opts.CacheRoot, "runtimes")); err != nil {
		t.Fatal(err)
	}
	requireUnavailable(t, NewManager(opts), "Pi SDK")
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatalf("redirected cache was modified: %v, %v", files, err)
	}
}

func TestLoginBridgeSourceContract(t *testing.T) {
	src := string(readFixture(t, "pi_login_bridge.mjs"))
	for _, needle := range []string{
		"WSLOGIN ", "prompt_cancel", "await rt.listCredentials()", "providers: await credentials(rt)",
		"type: \"done\"", "type: \"hello\"", "WS_PI_LOGIN_ACTION", "WS_PI_LOGIN_PROVIDER",
		"WS_PI_LOGIN_METHOD", "AbortController", "signal.aborted", "ctx.ui.input", "ctx.ui.notify",
		"ws-pi-login:", "process.env.PI_CODING_AGENT_DIR", "getDeviceId: deviceId",
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("login bridge missing %q", needle)
		}
	}
	for _, banned := range []string{"writeFile", "appendFile", "node:fs", "createWriteStream", "WS_MCP_"} {
		if strings.Contains(src, banned) {
			t.Errorf("login bridge must not contain %q", banned)
		}
	}
	// Waiting inside session_start prevents RPC from starting to read input.
	if !strings.Contains(src, "pi.on(\"session_start\", (_ev, ctx) => {") || !strings.Contains(src, "setTimeout(") {
		t.Error("login bridge must defer work from synchronous session_start")
	}
}

func TestSDKBridgeSourceContract(t *testing.T) {
	bridge := string(readFixture(t, "pirpc_bridge.mjs"))
	for _, marker := range []string{"createBridge(agentDir, { url, token })", "ws-pi-rpc-bridge", "initialize",
		"entry.name !== \"ws\"", "registerMcpServer", "after_provider_response", "provider_response",
		"429", "529", "retry-after"} {
		if !strings.Contains(bridge, marker) {
			t.Errorf("MCP bridge missing %q", marker)
		}
	}
	if strings.Contains(bridge, "process.env") {
		t.Error("MCP bridge must receive credentials exclusively through private open")
	}
	// The one JS copy of the marker must match the Go refusal check.
	host := string(readFixture(t, "../../scripts/pi-sdk-poc/pi-mux-host.mjs"))
	if want := fmt.Sprintf("const workerMarker = %q;", wsharnessenv.WorkerMarker); !strings.Contains(host, want) {
		t.Errorf("pi-mux-host.mjs missing %q", want)
	}
	for _, path := range []string{"pi_login_bridge.mjs", "pirpc_bridge.mjs",
		"../../scripts/pi-sdk-poc/pi-mux-host.mjs", "../../scripts/pi-sdk-poc/rpc-session.mjs"} {
		src := string(readFixture(t, path))
		for _, banned := range []string{"process.chdir(", "WS_MCP_SESSION_TOKEN", "WS_MCP_SESSION_URL", "PI_OFFLINE"} {
			if strings.Contains(src, banned) {
				t.Errorf("%s contains %q", path, banned)
			}
		}
	}
}
