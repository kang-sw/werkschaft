package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func telemetryStreamFixture(t *testing.T) *controllerFixture {
	t.Helper()
	f := newControllerFixture(t)
	inspectFixtureEnv(t, f)
	t.Setenv("LOCK_TELEMETRY_TEST_TICKS", "1")
	return f
}

func TestLockRemoteTelemetryStreamFramesAndCancellation(t *testing.T) {
	f := telemetryStreamFixture(t)
	log := filepath.Join(wstestutil.CanonicalTempDir(t), "ssh-argv")
	t.Setenv("LOCK_CONTROLLER_SSH_ARGV", log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	frames := make(chan wslockremote.TelemetryFrame, 4)
	var streamErr error
	go func() {
		streamErr = streamRemoteTelemetry(ctx, "build", wsdashboard.LockTelemetryCallbacks{Frame: func(frame wslockremote.TelemetryFrame) { frames <- frame }}, f.opts.Remote)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "telemetry stream joined", done)
	})
	for i := 1; i <= 2; i++ {
		frame := spikeResult(t, "stream telemetry callback", frames)
		if frame.SampledAt != time.Unix(1000, 0).Add(time.Duration(i)*remoteTelemetryInterval).UnixMilli() ||
			frame.OS != runtime.GOOS || string(frame.Lanes) != "{}" {
			t.Fatal(frame)
		}
	}
	argvBody, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(argvBody, &argv); err != nil {
		t.Fatal(err)
	}
	for _, arg := range argv {
		if arg == "-L" || arg == "-R" || arg == "-D" {
			t.Fatalf("port forwarding argument: %v", argv)
		}
	}
	for _, want := range []string{"-T", "BatchMode=yes", "ServerAliveInterval=20", "ServerAliveCountMax=3",
		"lock-remote-telemetry", "--nonce", "--interval", "1500ms"} {
		if !containsArg(argv, want) {
			t.Fatalf("missing %q in %v", want, argv)
		}
	}
	body, err := os.ReadFile(f.counter)
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Fields(string(body))
	if len(pids) != 1 {
		t.Fatalf("SSH children=%v", pids)
	}
	pid, err := strconv.Atoi(pids[0])
	if err != nil || !wsstate.ProcessAlive(pid) {
		t.Fatalf("SSH must be alive before cancellation: pid=%d err=%v", pid, err)
	}
	cancel()
	wstestutil.WaitSignal(t, "canceled SSH child waited", done)
	if !errors.Is(streamErr, context.Canceled) {
		t.Fatal(streamErr)
	}
	if wsstate.ProcessAlive(pid) {
		t.Fatalf("SSH child %d survived joined stream", pid)
	}
}

func containsArg(argv []string, want string) bool {
	for _, arg := range argv {
		if arg == want {
			return true
		}
	}
	return false
}

func TestLockRemoteTelemetryStreamUnsupported(t *testing.T) {
	for _, mode := range []string{"missing-command", "missing-feature"} {
		t.Run(mode, func(t *testing.T) {
			f := telemetryStreamFixture(t)
			if mode == "missing-command" {
				t.Setenv("LOCK_TELEMETRY_OLD", "1")
			} else {
				t.Setenv("LOCK_CONTROLLER_PROTOCOL", "old-worker-no-wave2a")
			}
			err := streamRemoteTelemetry(context.Background(), "build", wsdashboard.LockTelemetryCallbacks{Frame: func(wslockremote.TelemetryFrame) {
				t.Error("unsupported stream delivered a frame")
			}}, f.opts.Remote)
			if !errors.Is(err, wslockremote.ErrRemoteTelemetryUnsupported) {
				t.Fatal(err)
			}
			if mode == "missing-command" && (!strings.Contains(err.Error(), "unknown subcommand") || len(err.Error()) > 3000) {
				t.Fatalf("stderr not bounded and summarized: length=%d", len(err.Error()))
			}
			f.connections(t, 1)
		})
	}
}

func TestLockRemoteTelemetryStreamUnknownProfile(t *testing.T) {
	f := telemetryStreamFixture(t)
	link := &hostedExecLink{}
	for _, profile := range []string{"missing", "", "local", "../unsafe"} {
		err := link.StreamRemoteTelemetry(context.Background(), profile, wsdashboard.LockTelemetryCallbacks{Frame: func(wslockremote.TelemetryFrame) {}})
		if err == nil {
			t.Fatalf("accepted %q", profile)
		}
	}
	if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
		t.Fatalf("unknown profile opened SSH: %v", err)
	}
}

func TestLockRemoteTelemetryHelloCompatibility(t *testing.T) {
	hello := wslockremote.Control{Type: wslockremote.ControlHello, Version: wslockremote.ProtocolVersion,
		Release: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Features: []string{wslockremote.FeatureTelemetry}}
	for _, tc := range []struct {
		name        string
		profile     wslockremote.Profile
		hello       wslockremote.Control
		platform    lockPlatformHint
		miss, fail  bool
		unsupported bool
	}{
		{name: "matched", hello: hello},
		{name: "release", hello: func() wslockremote.Control { h := hello; h.Release = "0.0.1"; return h }(), miss: true, fail: true},
		{name: "platform", hello: hello, platform: lockPlatformHint{OS: "other"}, miss: true, fail: true},
		{name: "arch", hello: hello, platform: lockPlatformHint{Arch: "other"}, miss: true, fail: true},
		{name: "explicit-release", profile: wslockremote.Profile{RemoteBinPath: "/remote/ws-mcp"},
			hello: func() wslockremote.Control { h := hello; h.Release = "0.0.1"; return h }()},
		{name: "protocol", profile: wslockremote.Profile{RemoteBinPath: "/remote/ws-mcp"},
			hello: func() wslockremote.Control { h := hello; h.Version++; return h }(), fail: true},
		{name: "feature", profile: wslockremote.Profile{RemoteBinPath: "/remote/ws-mcp"},
			hello: func() wslockremote.Control { h := hello; h.Features = nil; return h }(), fail: true, unsupported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			miss, err := remoteTelemetryHello(tc.profile, lockControllerOptions{Remote: lockRemoteOptions{Platform: tc.platform}}, tc.hello)
			if miss != tc.miss || (err != nil) != tc.fail || errors.Is(err, wslockremote.ErrRemoteTelemetryUnsupported) != tc.unsupported {
				t.Fatalf("miss=%v error=%v", miss, err)
			}
		})
	}
}

func TestLockRemoteTelemetryStreamBootstrapRetry(t *testing.T) {
	f := telemetryStreamFixture(t)
	old := version
	version = "0.55.3"
	defer func() { version = old }()
	t.Setenv("HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCK_BOOTSTRAP_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("LOCK_BOOTSTRAP_RELEASE", version)
	binary, err := os.ReadFile(f.self)
	if err != nil {
		t.Fatal(err)
	}
	release := wstestutil.CanonicalTempDir(t)
	asset := lockAsset(runtime.GOOS, runtime.GOARCH)
	controllerPut(t, filepath.Join(release, asset), string(binary))
	controllerPut(t, filepath.Join(release, "SHA256SUMS"), fmt.Sprintf("%x  %s\n", sha256.Sum256(binary), asset))
	// A file release avoids adding any listening sockets to the fixture.
	t.Setenv("WS_MCP_RELEASE_BASE_URL", telemetryReleaseFileURL(release))
	p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, OSHint: runtime.GOOS}
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
	// A known platform with a missing worker forces the initial failed attempt
	// even on Windows, where an unknown cache root bootstraps immediately.
	lockWritePlatform(p, lockPlatformHint{OS: runtime.GOOS, Arch: runtime.GOARCH, CacheRoot: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	remote := f.opts.Remote
	// The SSH helper accepts controller -T argv, not the argv emitted by
	// a real sftp -S client. Use its batch-upload sibling on every platform.
	remote.SFTPProgram, remote.SCPProgram = f.self, f.self
	upload := filepath.Join(t.TempDir(), "upload")
	t.Setenv("LOCK_CONTROLLER_FAKE_SFTP", "1")
	t.Setenv("LOCK_CONTROLLER_UPLOAD", upload)
	count := 0
	err = streamRemoteTelemetry(ctx, "build", wsdashboard.LockTelemetryCallbacks{Frame: func(wslockremote.TelemetryFrame) {
		count++
		cancel()
	}}, remote)
	if !errors.Is(err, context.Canceled) || count == 0 {
		t.Fatalf("frames=%d err=%v", count, err)
	}
	if runtime.GOOS == "windows" {
		if uploaded, err := os.ReadFile(upload); err != nil || len(uploaded) == 0 {
			t.Fatalf("SFTP bootstrap upload=%q err=%v", uploaded, err)
		}
	}
	// Initial missing command, probe, mkdir, hash, install, successful retry.
	f.connections(t, 6)
	hint := lockReadPlatform(p)
	if hint.OS != runtime.GOOS || hint.Arch != runtime.GOARCH {
		t.Fatalf("bootstrap platform=%+v", hint)
	}
}

func TestTelemetryWindowsCachedBinary(t *testing.T) {
	old := version
	version = "1.2.3"
	defer func() { version = old }()
	for _, mode := range []string{"cached", "empty", "stale"} {
		t.Run(mode, func(t *testing.T) {
			f := telemetryStreamFixture(t)
			// UserCacheDir uses HOME on macOS, XDG_CACHE_HOME on Linux, and
			// LOCALAPPDATA on Windows. Isolate all three between cache modes.
			t.Setenv("HOME", wstestutil.CanonicalTempDir(t))
			t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
			t.Setenv("LOCALAPPDATA", wstestutil.CanonicalTempDir(t))
			t.Setenv("LOCK_BOOTSTRAP_WINDOWS", "1")
			t.Setenv("LOCK_BOOTSTRAP_RELEASE", version)
			log := filepath.Join(wstestutil.CanonicalTempDir(t), "commands")
			t.Setenv("LOCK_BOOTSTRAP_WINDOWS_LOG", log)
			body := []byte("Windows worker fixture")
			digest := fmt.Sprintf("%x", sha256.Sum256(body))
			t.Setenv("LOCK_BOOTSTRAP_WINDOWS_DIGEST", digest)
			release := wstestutil.CanonicalTempDir(t)
			controllerPut(t, filepath.Join(release, "ws-mcp-windows-amd64.exe"), string(body))
			controllerPut(t, filepath.Join(release, "SHA256SUMS"), digest+"  ws-mcp-windows-amd64.exe\n")
			t.Setenv("WS_MCP_RELEASE_BASE_URL", telemetryReleaseFileURL(release))
			p := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, OSHint: "windows"}
			hint := lockPlatformHint{OS: "windows", Arch: "amd64", CacheRoot: "C:\\Users\\Build User\\AppData\\Local"}
			if mode == "cached" {
				lockWritePlatform(p, hint)
			}
			if mode == "stale" {
				lockWritePlatform(p, lockPlatformHint{OS: "linux", Arch: "amd64"})
			}
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": p})
			remote := f.opts.Remote
			remote.SFTPProgram, remote.SCPProgram = f.self, f.self
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			count := 0
			err := streamRemoteTelemetry(ctx, "build", wsdashboard.LockTelemetryCallbacks{Frame: func(wslockremote.TelemetryFrame) { count++; cancel() }}, remote)
			if !errors.Is(err, context.Canceled) || count == 0 {
				t.Fatalf("frames=%d err=%v", count, err)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			var argv []string
			if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[len(lines)-1], "TELEMETRY ")), &argv); err != nil {
				t.Fatalf("%s: %v", data, err)
			}
			if len(argv) != 6 || argv[0] != lockCachePathForPlatform(hint) || argv[1] != "lock-remote-telemetry" || argv[2] != "--nonce" || argv[4] != "--interval" || argv[5] != "1500ms" {
				t.Fatalf("argv=%v", argv)
			}
			if mode == "cached" && len(lines) != 1 {
				t.Fatalf("cached hit bootstrapped: %s", data)
			}
			if mode != "cached" && (!strings.Contains(string(data), "Move-Item") || !strings.Contains(string(data), "put ")) {
				t.Fatalf("bootstrap did not precede telemetry: %s", data)
			}
		})
	}
}

func telemetryReleaseFileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func TestTelemetryReleaseFileURL(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"C:/Users/runner/release mirror", "file:///C:/Users/runner/release%20mirror"},
		{"/tmp/release mirror", "file:///tmp/release%20mirror"},
	} {
		if got := telemetryReleaseFileURL(tc.path); got != tc.want {
			t.Errorf("file URL for %q=%q want=%q", tc.path, got, tc.want)
		}
	}
}

func TestLockRemoteTelemetryStreamIdentityFingerprint(t *testing.T) {
	for _, mode := range []string{"legacy", "spoof"} {
		t.Run(mode, func(t *testing.T) {
			f := telemetryStreamFixture(t)
			profile := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self}
			opts := f.opts
			opts.Remote.Binary = f.self
			opts.Env = append(opts.Env, "LOCK_TELEMETRY_IDENTITY_FIXTURE="+mode)
			frames := make(chan wslockremote.TelemetryFrame, 1)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			done := make(chan struct{})
			var streamErr error
			go func() {
				_, streamErr = attemptRemoteTelemetry(ctx, profile, opts, wsdashboard.LockTelemetryCallbacks{Frame: func(frame wslockremote.TelemetryFrame) { frames <- frame }})
				close(done)
			}()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "identity stream joined", done) })
			frame := spikeResult(t, "identity stream frame", frames)
			if frame.SampledAt != 7 || frame.ProfileFingerprint != profile.IdentityFingerprint() {
				t.Fatalf("frame=%+v", frame)
			}
			if mode == "legacy" && (frame.QueueID != "" || frame.DeclaredLanes != nil) {
				t.Fatal(frame)
			}
			if mode == "spoof" && frame.QueueID != "fixture-queue" {
				t.Fatal(frame)
			}
			cancel()
			wstestutil.WaitSignal(t, "identity stream canceled", done)
			if !errors.Is(streamErr, context.Canceled) {
				t.Fatal(streamErr)
			}
		})
	}
}

type telemetryHelloCall struct {
	fingerprint string
	queueID     string
	lanes       map[string]wslockremote.DeclaredLane
}

func TestLockRemoteTelemetryHelloIdentityImmediate(t *testing.T) {
	f := telemetryStreamFixture(t)
	profile := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self}
	opts := f.opts
	opts.Remote.Binary = f.self
	opts.Env = append(opts.Env, "LOCK_TELEMETRY_IDENTITY_FIXTURE=hello")
	hellos := make(chan telemetryHelloCall, 1)
	frames := make(chan wslockremote.TelemetryFrame, 1)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done := make(chan struct{})
	var streamErr error
	go func() {
		_, streamErr = attemptRemoteTelemetry(ctx, profile, opts, wsdashboard.LockTelemetryCallbacks{
			Hello: func(fingerprint, queueID string, lanes map[string]wslockremote.DeclaredLane) {
				hellos <- telemetryHelloCall{fingerprint, queueID, lanes}
			},
			Frame: func(frame wslockremote.TelemetryFrame) { frames <- frame },
		})
		close(done)
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "hello stream joined", done) })
	hello := spikeResult(t, "immediate hello identity", hellos)
	wantLanes := map[string]wslock.DeclaredLane{"default": {Capacity: 4, BaseCapacity: 2}}
	if hello.fingerprint != profile.IdentityFingerprint() || hello.queueID != "fixture-queue" || !reflect.DeepEqual(hello.lanes, wantLanes) {
		t.Fatalf("hello=%+v want fp=%s lanes=%+v", hello, profile.IdentityFingerprint(), wantLanes)
	}
	// The hello-only fixture never emits a tick; cancellation is the barrier
	// proving no synthetic frame followed the identity.
	cancel()
	wstestutil.WaitSignal(t, "hello stream canceled", done)
	if !errors.Is(streamErr, context.Canceled) {
		t.Fatal(streamErr)
	}
	if len(frames) != 0 {
		t.Fatalf("hello-only stream delivered %d frame(s)", len(frames))
	}
}

func TestLockRemoteTelemetryHelloInvalidAndLegacy(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		wantErr string
	}{
		{mode: "legacy"},
		{mode: "empty-queue"},
		{mode: "invalid-hello", wantErr: "protocol mismatch"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := telemetryStreamFixture(t)
			profile := wslockremote.Profile{Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self}
			opts := f.opts
			opts.Remote.Binary = f.self
			opts.Env = append(opts.Env, "LOCK_TELEMETRY_IDENTITY_FIXTURE="+tc.mode)
			helloCalls := 0
			frames := make(chan wslockremote.TelemetryFrame, 1)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			done := make(chan struct{})
			var streamErr error
			callbacks := wsdashboard.LockTelemetryCallbacks{
				Hello: func(string, string, map[string]wslockremote.DeclaredLane) { helloCalls++ },
				Frame: func(frame wslockremote.TelemetryFrame) { frames <- frame },
			}
			go func() {
				_, streamErr = attemptRemoteTelemetry(ctx, profile, opts, callbacks)
				close(done)
			}()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "identity callback stream joined", done) })
			if tc.wantErr != "" {
				wstestutil.WaitSignal(t, "invalid hello rejected", done)
				if streamErr == nil || !strings.Contains(streamErr.Error(), tc.wantErr) {
					t.Fatalf("error=%v", streamErr)
				}
				if helloCalls != 0 || len(frames) != 0 {
					t.Fatalf("rejected hello delivered callbacks: hello=%d frames=%d", helloCalls, len(frames))
				}
				return
			}
			frame := spikeResult(t, "legacy frame still sampled", frames)
			if frame.SampledAt != 7 || frame.ProfileFingerprint != profile.IdentityFingerprint() {
				t.Fatalf("frame=%+v", frame)
			}
			cancel()
			wstestutil.WaitSignal(t, "invalid/legacy stream canceled", done)
			if !errors.Is(streamErr, context.Canceled) {
				t.Fatal(streamErr)
			}
			if helloCalls != 0 {
				t.Fatalf("invalid/legacy hello invoked identity callback %d times", helloCalls)
			}
		})
	}
}
