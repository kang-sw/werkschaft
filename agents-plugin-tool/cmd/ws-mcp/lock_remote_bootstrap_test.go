package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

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
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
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
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
	p := wslockremote.Profile{Host: "cache-fixture", User: "user", Port: 2222}
	lockWritePlatform(p, lockPlatformHint{OS: "windows", Arch: "arm64"})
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
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("HOME", wstestutil.CanonicalTempDir(t))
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
			home := wstestutil.CanonicalTempDir(t)
			t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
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
			lockWritePlatform(p, lockPlatformHint{OS: "windows", Arch: "arm64"})
			a = f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			priority, _ := os.ReadFile(f.counter)
			if len(bytes.Fields(priority))-len(bytes.Fields(after)) != 1 {
				t.Fatal("os_hint did not beat cache")
			}
			p.OSHint = ""
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
			lockWritePlatform(p, lockPlatformHint{OS: runtime.GOOS, Arch: "wrong"})
			// Valid OS but wrong architecture is an invalid cache file, hence a miss.
			lockWritePlatform(p, lockPlatformHint{OS: runtime.GOOS, Arch: map[string]string{"arm64": "amd64", "amd64": "arm64"}[runtime.GOARCH]})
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

func decodePowerShellTest(command string) (string, error) {
	fields := strings.Fields(command)
	if len(fields) != 5 || strings.Join(fields[:4], " ") != "powershell -NoProfile -NonInteractive -EncodedCommand" {
		return "", fmt.Errorf("invalid PowerShell argv")
	}
	b, err := base64.StdEncoding.DecodeString(fields[4])
	if err != nil || len(b)%2 != 0 {
		return "", fmt.Errorf("invalid UTF-16LE command")
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units)), nil
}
func TestWindowsRemoteCommand(t *testing.T) {
	plain := formatWindowsRemoteCommand("C:\\cache\\ws-mcp.exe", "lock-remote-worker", "--nonce", "012345")
	if len(plain) != 4 || plain[0] != "C:\\cache\\ws-mcp.exe" {
		t.Fatal(plain)
	}
	for _, bin := range []string{"C:\\Build User\\worker.exe", "C:\\a'b\\worker.exe", "C:\\a&b\\worker.exe", "C:\\%TEMP%\\worker.exe", "C:\\é\\worker.exe", ""} {
		args := formatWindowsRemoteCommand(bin, "--value", "a'; $x & b")
		script, err := decodePowerShellTest(strings.Join(args, " "))
		if err != nil || script != "& "+psSingleQuote(bin)+" '--value' 'a''; $x & b'; exit $LASTEXITCODE" {
			t.Fatalf("%q: %s %v", bin, script, err)
		}
	}
	if got := encodePowerShellCommand("😀"); got != "PdgA3g==" {
		t.Fatalf("surrogate pair encoding: %s", got)
	}
}
func TestWindowsProbeAndBootstrapCommands(t *testing.T) {
	probe, err := decodePowerShellTest(windowsProbeCommand())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$ErrorActionPreference = 'Stop'", "PROCESSOR_ARCHITEW6432", "PROCESSOR_ARCHITECTURE", "LOCALAPPDATA", "GetFolderPath('LocalApplicationData')", "WINDOWS_NT ", "WS_LOCALAPPDATA="} {
		if !strings.Contains(probe, want) {
			t.Fatalf("probe lacks %s: %s", want, probe)
		}
	}
	path := "C:\\Build User\\a'b"
	mkdir, err := decodePowerShellTest(windowsBootstrapMkdir(path))
	if err != nil || !strings.Contains(mkdir, "$ErrorActionPreference = 'Stop'") || !strings.Contains(mkdir, "[System.IO.Directory]::CreateDirectory('C:\\Build User\\a''b') | Out-Null") {
		t.Fatalf("mkdir %s: %v", mkdir, err)
	}
	for _, command := range []string{windowsBootstrapHash(path), windowsBootstrapInstall(path, path+"2"), windowsBootstrapCleanup(path)} {
		script, err := decodePowerShellTest(command)
		if err != nil || !strings.Contains(script, "$ErrorActionPreference = 'Stop'") || !strings.Contains(script, "-LiteralPath 'C:\\Build User\\a''b'") {
			t.Fatalf("%s: %v", script, err)
		}
		for _, bad := range []string{"%LOCALAPPDATA%", "cmd.exe", ">nul", "if not exist", "move /Y", "del /Q"} {
			if strings.Contains(script, bad) {
				t.Fatalf("shell-specific token %s", script)
			}
		}
	}
	root := "C:\\Users\\Build User\\AppData\\Local"
	if got, err := parseWindowsProbeCacheRoot("WINDOWS_NT AMD64\r\n WS_LOCALAPPDATA= " + root + " \r\n"); err != nil || got != root {
		t.Fatalf("%s %v", got, err)
	}
	for _, bad := range []string{"", "relative", "\\\\server\\share", "%LOCALAPPDATA%", "C:\\%USER%\\cache"} {
		if _, err := parseWindowsProbeCacheRoot("WS_LOCALAPPDATA=" + bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := parseWindowsProbeCacheRoot("WINDOWS_NT AMD64"); err == nil {
		t.Fatal("missing root accepted")
	}
	dir, target := windowsBootstrapCachePaths(root+"\\", "1.2.3")
	if dir != root+"\\werkschaft\\ws-mcp\\1.2.3" || target != dir+"\\ws-mcp.exe" {
		t.Fatalf("%s %s", dir, target)
	}
	if lockCachePath("windows") != "" {
		t.Fatal("unresolved Windows path returned")
	}
}
func TestLockBootstrapWindowsCachePreparation(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
	p := wslockremote.Profile{Host: "cache-fixture", OSHint: "windows"}
	root := "C:\\Users\\Build User\\AppData\\Local"
	h := lockPlatformHint{OS: "windows", Arch: "arm64", CacheRoot: root}
	lockWritePlatform(p, h)
	if got := lockReadPlatform(p); got != h {
		t.Fatalf("%+v", got)
	}
	var remote lockRemoteOptions
	if prepareLockRemoteAttemptBinary(p, &remote) || remote.Platform != h || remote.Binary != lockCachePathForPlatform(h) {
		t.Fatalf("%+v", remote)
	}
	for _, bad := range []string{"", "%LOCALAPPDATA%", "relative", "\\\\server\\share"} {
		lockWritePlatform(p, lockPlatformHint{OS: "windows", Arch: "arm64", CacheRoot: bad})
		if got := lockReadPlatform(p); got.CacheRoot != "" || got.Arch != "arm64" {
			t.Fatalf("%+v", got)
		}
		remote = lockRemoteOptions{}
		if !prepareLockRemoteAttemptBinary(p, &remote) || strings.Contains(remote.Binary, "%") {
			t.Fatalf("%+v", remote)
		}
	}
	p.OSHint = "linux"
	remote = lockRemoteOptions{}
	if prepareLockRemoteAttemptBinary(p, &remote) || remote.Platform.OS != "linux" || remote.Platform.Arch != "" {
		t.Fatalf("%+v", remote)
	}
	p.RemoteBinPath = "explicit"
	if prepareLockRemoteAttemptBinary(p, &remote) {
		t.Fatal("explicit binary bootstrapped")
	}
}

// The Windows bootstrap fixture decodes commands instead of requiring a
// Windows shell on the controller. Its SFTP sibling records the batch upload.
func init() {
	if os.Getenv("LOCK_BOOTSTRAP_WINDOWS") != "1" || len(os.Args) < 2 {
		return
	}
	log := os.Getenv("LOCK_BOOTSTRAP_WINDOWS_LOG")
	appendLog := func(text string) {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(90)
		}
		fmt.Fprintln(f, text)
		f.Close()
	}
	switch os.Args[1] {
	case "-O":
		appendLog("UNEXPECTED_SCP")
		os.Exit(91)
	case "-b":
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(92)
		}
		appendLog(string(b))
		os.Exit(0)
	case "-T":
		args := os.Args[1:]
		for len(args) > 0 && args[0] != "--" {
			args = args[1:]
		}
		if len(args) > 4 && args[3] == "lock-remote-telemetry" {
			body, _ := json.Marshal(args[2:])
			appendLog("TELEMETRY " + string(body))
			nonce, err := wslockremote.ParseNonce(args[5])
			if err != nil {
				os.Exit(96)
			}
			c := wslockremote.NewConn(os.Stdin, os.Stdout, nonce, wslockremote.ConnOptions{})
			if c.Start(context.Background()) != nil {
				os.Exit(97)
			}
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlHello, Version: wslockremote.ProtocolVersion, Release: os.Getenv("LOCK_BOOTSTRAP_RELEASE"), OS: "windows", Arch: "amd64", Features: []string{wslockremote.FeatureTelemetry}})
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry, Telemetry: &wslockremote.TelemetryFrame{OS: "windows"}})
			<-c.Done()
			os.Exit(0)
		}
		if len(args) != 3 {
			os.Exit(93)
		}
		command := args[2]
		if command == "uname -sm" {
			appendLog(command)
			if os.Getenv("LOCK_BOOTSTRAP_WINDOWS_PROBE") == "mingw" {
				fmt.Fprintln(os.Stdout, "MINGW64_NT x86_64")
				os.Exit(0)
			}
			os.Exit(1)
		}
		script, err := decodePowerShellTest(command)
		if err != nil {
			os.Exit(94)
		}
		appendLog(script)
		switch {
		case strings.Contains(script, "WS_LOCALAPPDATA="):
			fmt.Fprintln(os.Stdout, "WINDOWS_NT AMD64\nWS_LOCALAPPDATA=C:\\Users\\Build User\\AppData\\Local")
		case strings.Contains(script, "Get-FileHash"):
			fmt.Fprintln(os.Stdout, os.Getenv("LOCK_BOOTSTRAP_WINDOWS_DIGEST"))
		case strings.Contains(script, "[System.IO.Directory]::CreateDirectory"), strings.Contains(script, "Move-Item"), strings.Contains(script, "Remove-Item"):
		default:
			os.Exit(95)
		}
		os.Exit(0)
	}
}
func TestLockBootstrapWindowsEndToEnd(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
	t.Setenv("HOME", wstestutil.CanonicalTempDir(t))
	old := version
	version = "1.2.3"
	defer func() { version = old }()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("Windows worker fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SHA256SUMS" {
			fmt.Fprintln(w, digest+"  ws-mcp-windows-amd64.exe")
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	t.Setenv("WS_MCP_RELEASE_BASE_URL", server.URL)
	for _, probe := range []string{"windows", "fail", "mingw"} {
		t.Run(probe, func(t *testing.T) {
			log := filepath.Join(wstestutil.CanonicalTempDir(t), "commands")
			p := wslockremote.Profile{Host: "host"}
			if probe == "windows" {
				p.OSHint = "windows"
			}
			opts := lockControllerOptions{Stderr: io.Discard, Env: append(os.Environ(), "LOCK_BOOTSTRAP_WINDOWS=1", "LOCK_BOOTSTRAP_WINDOWS_LOG="+log, "LOCK_BOOTSTRAP_WINDOWS_PROBE="+probe, "LOCK_BOOTSTRAP_WINDOWS_DIGEST="+digest), Remote: lockRemoteOptions{SSHProgram: self, SFTPProgram: self, SCPProgram: self}}
			if err := bootstrapLockRemote(tunnelTestContext(t), &opts, p); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"UNEXPECTED_SCP", "%LOCALAPPDATA%"} {
				if bytes.Contains(b, []byte(bad)) {
					t.Fatalf("unexpected %s: %s", bad, b)
				}
			}
			if !bytes.Contains(b, []byte("/C:/Users/Build User/AppData/Local/werkschaft/ws-mcp/")) || !bytes.Contains(b, []byte("put ")) {
				t.Fatalf("missing normalized SFTP upload: %s", b)
			}
			if probe != "windows" && !bytes.Contains(b, []byte("uname -sm")) {
				t.Fatal("fallback not exercised")
			}
			h := lockReadPlatform(p)
			if h.CacheRoot != "C:\\Users\\Build User\\AppData\\Local" || h.Arch != "amd64" || opts.Remote.Binary != lockCachePathForPlatform(h) {
				t.Fatalf("%+v binary=%s", h, opts.Remote.Binary)
			}
			raw, err := os.ReadFile(lockPlatformFile(p))
			var persisted lockPlatformHint
			if err != nil || json.Unmarshal(raw, &persisted) != nil || persisted != h {
				t.Fatalf("cache %s %v", raw, err)
			}
		})
	}
}
