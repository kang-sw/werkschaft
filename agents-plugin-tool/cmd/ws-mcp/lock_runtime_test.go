package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLockRuntimeConcurrentEntries(t *testing.T) {
	for i := 0; i < 8; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var diagnostic bytes.Buffer
			env := []string{"LOCK_RUNTIME_CALLER=" + dir}
			rt := lockRuntime{Dir: dir, Env: env, Stderr: &diagnostic}
			code := runLockCommand(context.Background(), []string{"--profile", "fixture", "--shell", "--cmd-file", "absent-command", "--"}, rt)
			if code != 2 || !strings.Contains(diagnostic.String(), filepath.Join(dir, "absent-command")) {
				t.Fatalf("code=%d diagnostic=%s", code, diagnostic.String())
			}
			if !reflect.DeepEqual(rt.Env, env) {
				t.Fatal("entry mutated caller environment")
			}
		})
	}
}

func TestLockRuntimeEmptyEnvironmentAndRelativePaths(t *testing.T) {
	dir := t.TempDir()
	rt := lockRuntime{Dir: dir, Env: []string{}}
	cmd := rt.command(context.Background(), filepath.Join(dir, "absent-program"))
	if cmd.Env == nil || len(cmd.Env) != 0 || cmd.Dir != dir {
		t.Fatalf("command inherited process context: env=%v dir=%q", cmd.Env, cmd.Dir)
	}
	if _, err := rt.home(); err == nil {
		t.Fatal("empty environment inherited process home")
	}
	path, err := rt.abs("work")
	if err != nil || path != filepath.Join(dir, "work") {
		t.Fatalf("relative path=%q err=%v", path, err)
	}
}

func TestLockRuntimeEnvironmentIsolation(t *testing.T) {
	for i := 0; i < 8; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			rt := lockRuntime{Dir: dir, Env: []string{"HOME=" + dir, "USERPROFILE=" + dir, "WS_CACHE_HOME=" + filepath.Join(dir, "cache"), "WS_CONFIG_HOME=" + filepath.Join(dir, "config")}}
			home, err := rt.home()
			if err != nil || home != dir {
				t.Fatalf("home=%q err=%v", home, err)
			}
			opts := rt.configOptions()
			if opts.CacheHome != filepath.Join(dir, "cache") || opts.ConfigHome != filepath.Join(dir, "config") {
				t.Fatalf("options escaped caller: %+v", opts)
			}
			if rt.getenv("PATH") != "" {
				t.Fatal("inherited host PATH")
			}
		})
	}
}

func TestLockRuntimeRejectsMissingDirectory(t *testing.T) {
	var diagnostic bytes.Buffer
	if code := runLockCommand(context.Background(), nil, lockRuntime{Env: []string{}, Stderr: &diagnostic}); code != 2 {
		t.Fatalf("code=%d", code)
	}
}

func init() {
	if len(os.Args) == 2 && os.Args[1] == "lock-runtime-payload" {
		cwd, _ := os.Getwd()
		fmt.Printf("RUNTIME %s %s\n", cwd, os.Getenv("LOCK_RUNTIME_VALUE"))
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}

func TestLockRuntimeConcurrentLocalStops(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type attempt struct {
		dir       string
		out, diag *controllerCapture
		input     *io.PipeWriter
		stops     chan os.Signal
		done      chan struct{}
		code      int
	}
	attempts := make([]*attempt, 2)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	for i := range attempts {
		dir := wstestutil.CanonicalTempDir(t)
		reader, writer := io.Pipe()
		a := &attempt{dir: dir, out: newControllerCapture(), diag: newControllerCapture(), input: writer, stops: make(chan os.Signal, 1), done: make(chan struct{})}
		attempts[i] = a
		t.Cleanup(func() { cancel(); writer.Close(); reader.Close(); wstestutil.WaitSignal(t, "runtime joined", a.done) })
		env := append(os.Environ(), "LOCK_RUNTIME_VALUE="+dir,
			"HOME="+dir, "USERPROFILE="+dir, "WS_CONFIG_HOME="+filepath.Join(dir, "config"),
			"XDG_CACHE_HOME="+filepath.Join(dir, "xdg"), "LOCALAPPDATA="+filepath.Join(dir, "local"),
			"TMPDIR="+dir, "TMP="+dir, "TEMP="+dir, "WS_CACHE_HOME="+filepath.Join(dir, "cache"))
		profileDir := filepath.Join(dir, ".werkschaft")
		if err := os.MkdirAll(profileDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profileDir, "sys_lock_profile.json"), []byte(fmt.Sprintf(`{"lanes":{"default":{"max_concurrent":%d}}}`, i+1)), 0600); err != nil {
			t.Fatal(err)
		}
		rt := lockRuntime{Dir: dir, Env: env, Stdin: reader, Stdout: a.out, Stderr: a.diag, Stops: a.stops}
		args := []string{"--domain", uuid.NewString(), "--lock-root", "locks", "--", self, "lock-runtime-payload"}
		go func() { a.code = runLockCommand(ctx, args, rt); close(a.done) }()
	}
	for _, a := range attempts {
		wstestutil.Wait(t, "caller payload entered", func() (bool, string) {
			s := a.out.String()
			return strings.Contains(s, "RUNTIME "+a.dir+" "+a.dir), s + " diagnostics=" + a.diag.String()
		})
	}
	attempts[0].stops <- os.Interrupt
	wstestutil.WaitSignal(t, "first caller stopped", attempts[0].done)
	select {
	case <-attempts[1].done:
		t.Fatalf("second caller stopped with first: %s", attempts[1].diag.String())
	default:
	}
	attempts[1].input.Close()
	wstestutil.WaitSignal(t, "second caller completed", attempts[1].done)
	if attempts[0].code == 0 || attempts[1].code != 0 {
		t.Fatalf("exit codes: %d %d", attempts[0].code, attempts[1].code)
	}
}

func TestLockRuntimeProxyAliases(t *testing.T) {
	rt := lockRuntime{Env: []string{"http_proxy=http://lower", "https_proxy=http://secure", "no_proxy=example.test"}}
	cfg := rt.proxyConfig()
	if cfg.HTTPProxy != "http://lower" || cfg.HTTPSProxy != "http://secure" || cfg.NoProxy != "example.test" {
		t.Fatalf("config=%+v", cfg)
	}
	// Uppercase takes precedence on case-sensitive platforms, matching httpproxy.FromEnvironment.
	if runtime.GOOS != "windows" {
		rt.Env = append(rt.Env, "HTTP_PROXY=http://upper", "HTTPS_PROXY=http://upper-secure", "NO_PROXY=upper.test")
		cfg = rt.proxyConfig()
		if cfg.HTTPProxy != "http://upper" || cfg.HTTPSProxy != "http://upper-secure" || cfg.NoProxy != "upper.test" {
			t.Fatalf("config=%+v", cfg)
		}
	}
}

type lockRuntimePanicContext struct{ context.Context }

func (lockRuntimePanicContext) Done() <-chan struct{} { panic("injected\ncontroller panic") }

func TestLockRuntimeEntryRecoversPanic(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var diagnostic bytes.Buffer
	// Context cancellation is wired before StartDomain; this panic cannot launch
	// the deliberately missing payload executable.
	rt := lockRuntime{Dir: dir, Env: []string{}, Stderr: &diagnostic}
	args := []string{"--lock-root", "locks", "--profile-file", "missing-profile", "--", filepath.Join(dir, "never-launched")}
	code := runLockCommand(lockRuntimePanicContext{context.Background()}, args, rt)
	if code != 3 {
		t.Fatalf("code=%d diagnostic=%s", code, diagnostic.String())
	}
	want := "ws-mcp lock: controller panic: injected controller panic"
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(diagnostic.String()), "\n") {
		if line == want {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("missing sanitized panic diagnostic: %q", diagnostic.String())
	}
}

func TestLockRuntimeLegacyChildEnvironmentDoesNotSelectMetadata(t *testing.T) {
	// Legacy options may capture child env before configuration/cache/release
	// overrides change. Only explicit Runtime opts into complete metadata isolation.
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "ambient-cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "ambient-config"))
	t.Setenv("WS_MCP_RELEASE_BASE_URL", "https://ambient.invalid")
	opts := lockControllerOptions{Env: []string{"PATH=child-only", "WS_CACHE_HOME=stale-cache", "WS_CONFIG_HOME=stale-config", "WS_MCP_RELEASE_BASE_URL=https://stale.invalid"}}
	rt := opts.lockRuntime()
	if rt.getenv("WS_CACHE_HOME") != os.Getenv("WS_CACHE_HOME") || rt.getenv("WS_CONFIG_HOME") != os.Getenv("WS_CONFIG_HOME") || rt.getenv("WS_MCP_RELEASE_BASE_URL") != "https://ambient.invalid" {
		t.Fatalf("legacy metadata used child env: %v", rt.Env)
	}
	child := opts.childRuntime()
	if child.getenv("PATH") != "child-only" || child.getenv("WS_MCP_RELEASE_BASE_URL") != "https://stale.invalid" {
		t.Fatalf("child environment changed: %v", child.Env)
	}
	explicit := lockRuntime{Dir: t.TempDir(), Env: []string{"WS_MCP_RELEASE_BASE_URL=https://explicit.invalid"}}
	opts.Runtime = &explicit
	if opts.lockRuntime().getenv("WS_MCP_RELEASE_BASE_URL") != "https://explicit.invalid" {
		t.Fatal("explicit runtime inherited metadata")
	}
}
