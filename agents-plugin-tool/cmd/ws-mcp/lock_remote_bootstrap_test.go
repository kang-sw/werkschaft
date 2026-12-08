package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockBootstrapParsing(t *testing.T) {
	for _, osname := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			a := lockAsset(osname, arch)
			if !strings.Contains(a, osname+"-"+arch) || strings.HasSuffix(a, ".exe") != (osname == "windows") {
				t.Fatal(a)
			}
		}
	}
	for _, tc := range []struct{ hint, probe, os, arch string }{
		{"", "%OS% %PROCESSOR_ARCHITECTURE%\nLinux x86_64", "linux", "amd64"},
		{"", "Windows_NT AMD64", "windows", "amd64"},
		{"darwin", "Darwin arm64", "darwin", "arm64"},
	} {
		o, a, e := lockTarget(tc.hint, tc.probe)
		if e != nil || o != tc.os || a != tc.arch {
			t.Fatalf("%s %s %v", o, a, e)
		}
	}
	if _, _, e := lockTarget("", "FreeBSD riscv"); e == nil {
		t.Fatal("unsupported accepted")
	}
	h := strings.Repeat("ab", 32)
	for _, out := range []string{h + "  binary", h + " *binary", "SHA256 hash of binary:\r\n" + strings.ToUpper(h) + "\r\nCertUtil: completed"} {
		got, e := lockHashOutput(out)
		if e != nil || got != h {
			t.Fatalf("%s %v", got, e)
		}
	}
	if _, e := lockHashOutput("not a hash"); e == nil {
		t.Fatal("invalid hash accepted")
	}
	for _, hint := range []string{"bad", "windows-arm64"} {
		if _, e := wslockremote.ParseProfiles(fmt.Sprintf(`{"x":{"host":"host","remote_root":"/root","os_hint":%q}}`, hint)); e == nil {
			t.Fatal("invalid hint accepted")
		}
	}
}
func TestLockBootstrapDownload(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	body := []byte("fixture binary")
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	for _, mode := range []string{"good", "mismatch", "missing", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			asset := "ws-mcp-linux-amd64-" + mode
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/SHA256SUMS" {
					if mode == "missing" {
						fmt.Fprintln(w, digest+"  other")
						return
					}
					fmt.Fprintln(w, digest+"  "+asset)
					return
				}
				if mode == "mismatch" {
					fmt.Fprint(w, "bad")
					return
				}
				if mode == "oversized" {
					fmt.Fprint(w, strings.Repeat("x", 1025))
					return
				}
				w.Write(body)
			}))
			defer server.Close()
			t.Setenv("WS_MCP_RELEASE_BASE_URL", server.URL)
			base, e := lockReleaseBase()
			if e != nil {
				t.Fatal(e)
			}
			if mode == "oversized" {
				if _, e = lockFetch(context.Background(), base+"/"+asset, 1024); e == nil {
					t.Fatal("oversize accepted")
				}
				return
			}
			path, got, e := lockDownload(context.Background(), base, asset)
			if mode != "good" {
				if e == nil {
					t.Fatal("bad download accepted")
				}
				return
			}
			if e != nil || got != digest {
				t.Fatalf("%s %v", got, e)
			}
			if e = os.WriteFile(path, []byte("tampered"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, _, e = lockDownload(context.Background(), base, asset); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestLockBootstrapUnreleased(t *testing.T) {
	old := version
	version = "1.2.3-dev"
	defer func() { version = old }()
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote}})
	a := f.start(t, f.opts, lockRemoteControllerDeps{})
	a.wait(t, 2)
	if !strings.Contains(a.stderr.String(), "set remote_bin_path") {
		t.Fatal(a.stderr.String())
	}
}
func TestLockBootstrapPlatformCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	p := wslockremote.Profile{Host: "cache-fixture", User: "user", Port: 2222}
	lockWritePlatform(p, lockPlatformHint{"windows", "arm64"})
	if h := lockReadPlatform(p); h.OS != "windows" || h.Arch != "arm64" {
		t.Fatal(h)
	}
	if lockPlatformFile(p) == lockPlatformFile(wslockremote.Profile{Host: p.Host}) {
		t.Fatal("identity collision")
	}
	if e := os.WriteFile(lockPlatformFile(p), []byte("{bad"), 0600); e != nil {
		t.Fatal(e)
	}
	if h := lockReadPlatform(p); h.OS != "" {
		t.Fatal(h)
	}
}
func TestLockBootstrapEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses sh")
	}
	// Platform and binary caches otherwise live under the user's real cache on
	// macOS. Keep this end-to-end fixture independent from a prior run's
	// architecture hint or downloaded binary.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	old := version
	version = "0.55.3"
	defer func() { version = old }()
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint(bad), func(t *testing.T) {
			f := newControllerFixture(t)
			b, e := os.ReadFile(f.self)
			if e != nil {
				t.Fatal(e)
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(b))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/SHA256SUMS" {
					fmt.Fprintln(w, digest+"  "+lockAsset(runtime.GOOS, runtime.GOARCH))
					return
				}
				if r.URL.Path != "/"+lockAsset(runtime.GOOS, runtime.GOARCH) {
					t.Errorf("requested unexpected asset %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.Write(b)
			}))
			defer server.Close()
			t.Setenv("WS_MCP_RELEASE_BASE_URL", server.URL)
			home := t.TempDir()
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, OSHint: runtime.GOOS}})
			opts := f.opts
			opts.Remote.SCPProgram = f.self
			controllerPut(t, filepath.Join(f.work, "tree", "input"), "input")
			opts.Remote.Sync = []string{"tree"}
			opts.Env = append(opts.Env, "LOCK_BOOTSTRAP_HOME="+home, "LOCK_BOOTSTRAP_RELEASE="+version)
			if bad {
				opts.Env = append(opts.Env, "LOCK_BOOTSTRAP_BAD_HASH=1")
			}
			// The normal fixture writes tree/result, so sync its input directory.
			opts.Payload = []string{f.self, "remote-fixture", "exit", "0"}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			if bad {
				a.wait(t, 3)
				if !strings.Contains(a.stderr.String(), "remote checksum mismatch") {
					t.Fatal(a.stderr.String())
				}
				if _, e = os.Stat(filepath.Join(home, ".cache/werkschaft/ws-mcp", version, "ws-mcp")); !os.IsNotExist(e) {
					t.Fatal("installed unverified binary")
				}
				temps, _ := filepath.Glob(filepath.Join(home, ".cache/werkschaft/ws-mcp", version, "*.tmp-*"))
				if len(temps) != 0 {
					t.Fatalf("remote temps left: %v", temps)
				}
				return
			}
			a.wait(t, 0)
			before, e := os.ReadFile(f.counter)
			if e != nil {
				t.Fatal(e)
			}
			a = f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			after, e := os.ReadFile(f.counter)
			if e != nil {
				t.Fatal(e)
			}
			if len(bytes.Fields(after))-len(bytes.Fields(before)) != 1 {
				t.Fatalf("steady state connections before=%s after=%s", before, after)
			}
			p := wslockremote.Profile{Host: "host", RemoteRoot: f.remote, OSHint: runtime.GOOS}
			lockWritePlatform(p, lockPlatformHint{"windows", "arm64"})
			a = f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			priority, _ := os.ReadFile(f.counter)
			if len(bytes.Fields(priority))-len(bytes.Fields(after)) != 1 {
				t.Fatal("os_hint did not beat cache")
			}
			p.OSHint = ""
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
			lockWritePlatform(p, lockPlatformHint{runtime.GOOS, "wrong"})
			// Valid OS but wrong architecture is an invalid cache file, hence a miss.
			lockWritePlatform(p, lockPlatformHint{runtime.GOOS, map[string]string{"arm64": "amd64", "amd64": "arm64"}[runtime.GOARCH]})
			a = f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			h := lockReadPlatform(p)
			if h.OS != runtime.GOOS || h.Arch != runtime.GOARCH {
				t.Fatalf("mismatch not repaired: %+v", h)
			}
			repaired, _ := os.ReadFile(f.counter)
			if len(bytes.Fields(repaired))-len(bytes.Fields(priority)) != 6 {
				t.Fatalf("expected miss/probe/mkdir/hash/rename/retry; counter=%s", repaired)
			}
			a = f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			last, _ := os.ReadFile(f.counter)
			if len(bytes.Fields(last))-len(bytes.Fields(repaired)) != 1 {
				t.Fatal("cache did not beat probe")
			}

		})
	}
}
