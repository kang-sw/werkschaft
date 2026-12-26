package wsharnessupdate

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const testProxy = "http://user:hunter2@proxy.example:8080"

// testEnviron mixes the variables an update child may inherit with secrets
// and injection vectors it must not.
var testEnviron = []string{
	`SystemRoot=C:\Windows`,
	`Path=C:\evil\bin;C:\Windows`,
	`TEMP=C:\Users\u\AppData\Local\Temp`,
	`USERPROFILE=C:\Users\u`,
	`APPDATA=C:\Users\u\AppData\Roaming`,
	"https_proxy=" + testProxy,
	"GITHUB_TOKEN=ghp_abcdefghijklmnop1234",
	"ANTHROPIC_API_KEY=sk-ant-secret",
	`NODE_OPTIONS=--require C:\evil.js`,
	"npm_config_registry=https://registry.evil.example/",
	"WS_SESSION_KEY=frosting",
	`CLAUDE_CONFIG_DIR=C:\cfg`,
}

// fakeLaunch records each launch and plays back a scripted child.
type fakeLaunch struct {
	events *[]string
	calls  []command
	output []string
	exit   int
	err    error
	// wait blocks the child until its context ends, as a hung update does.
	wait     bool
	onLaunch func()
}

func (f *fakeLaunch) launch(ctx context.Context, c command, out io.Writer) (int, error) {
	*f.events = append(*f.events, "launch")
	f.calls = append(f.calls, c)
	for _, chunk := range f.output {
		if _, err := out.Write([]byte(chunk)); err != nil {
			return -1, err
		}
	}
	if f.onLaunch != nil {
		f.onLaunch()
	}
	if f.wait {
		<-ctx.Done()
		return -1, ctx.Err()
	}
	return f.exit, f.err
}

func newTestRunner(launch *fakeLaunch, resolveNode func() (string, error)) runner {
	if resolveNode == nil {
		resolveNode = func() (string, error) { return "", errors.New("node is not resolvable in this test") }
	}
	return runner{
		goos:        "windows",
		classify:    Classify,
		resolveNode: resolveNode,
		environ:     func() []string { return slices.Clone(testEnviron) },
		launch:      launch.launch,
		timeout:     UpdateTimeout,
	}
}

func recordPreflight(events *[]string, err error) func() error {
	return func() error {
		*events = append(*events, "preflight")
		return err
	}
}

// newNodeDir lays out a Node.js install: node.exe and its bundled npm.
func newNodeDir(t *testing.T, root string) (string, string) {
	t.Helper()
	node := writeFixture(t, filepath.Join(root, "node.exe"), "interpreter")
	npm := filepath.Join(root, "node_modules", "npm")
	writeManifest(t, npm, "npm", nil)
	cli := writeFixture(t, filepath.Join(npm, "bin", "npm-cli.js"), "js")
	return node, cli
}

func envValue(env []string, key string) (string, bool) {
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}

func assertMinimalEnv(t *testing.T, env []string, wantPath string) {
	t.Helper()
	for _, key := range []string{"GITHUB_TOKEN", "ANTHROPIC_API_KEY", "NODE_OPTIONS", "npm_config_registry", "WS_SESSION_KEY"} {
		if _, ok := envValue(env, key); ok {
			t.Errorf("child env inherits %s", key)
		}
	}
	paths := 0
	for _, entry := range env {
		if k, _, _ := strings.Cut(entry, "="); strings.EqualFold(k, "PATH") {
			paths++
		}
	}
	if got, _ := envValue(env, "PATH"); paths != 1 || got != wantPath {
		t.Errorf("child PATH = %q (%d entries), want only %q", got, paths, wantPath)
	}
	for _, key := range []string{"SystemRoot", "TEMP", "USERPROFILE", "APPDATA", "HTTPS_PROXY"} {
		if _, ok := envValue(env, key); !ok {
			t.Errorf("child env lacks %s", key)
		}
	}
}

const systemPath = `C:\Windows\System32;C:\Windows;C:\Windows\System32\Wbem`

func TestHarnessUpdateExecRefusesOffWindows(t *testing.T) {
	f := newClaudeNpm(t)
	for _, goos := range []string{"darwin", "linux"} {
		var events []string
		launch := &fakeLaunch{events: &events}
		r := newTestRunner(launch, nil)
		r.goos = goos
		res := r.run(context.Background(), "claude", f.shim, recordPreflight(&events, nil))
		if res.Code != CodeUnsupportedPlatform || res.Started || len(events) != 0 {
			t.Errorf("%s: run = %+v, events %v; want unsupported_platform without preflight or launch", goos, res, events)
		}
	}
	if def := defaultRunner(); def.goos != runtime.GOOS || def.timeout != UpdateTimeout {
		t.Errorf("defaultRunner goos %q timeout %s, want %q %s", def.goos, def.timeout, runtime.GOOS, UpdateTimeout)
	}
	if runtime.GOOS != "windows" {
		called := false
		res := Run(context.Background(), "claude", f.shim, func() error { called = true; return nil })
		if res.Code != CodeUnsupportedPlatform || res.Started || called {
			t.Errorf("Run on %s = %+v (preflight called %v), want unsupported_platform", runtime.GOOS, res, called)
		}
	}
}

func TestHarnessUpdateExecNpmClaudeResolvedNode(t *testing.T) {
	f := newClaudeNpm(t)
	node, cli := newNodeDir(t, filepath.Join(wstestutil.CanonicalTempDir(t), "nodejs"))
	var events []string
	launch := &fakeLaunch{events: &events}
	r := newTestRunner(launch, func() (string, error) { return node, nil })
	res := r.run(context.Background(), "claude", f.shim, recordPreflight(&events, nil))
	if !res.OK() || !res.Started || res.ExitCode != 0 || res.Channel != ChannelNPM {
		t.Fatalf("run = %+v, want started success on npm", res)
	}
	if !slices.Equal(events, []string{"preflight", "launch"}) {
		t.Errorf("events = %v, want preflight immediately before launch", events)
	}
	c := launch.calls[0]
	want := []string{node, cli, "i", "-g", "--prefix", f.prefix, claudePkg + "@latest"}
	if c.Path != node || !slices.Equal(c.Args, want) || c.Dir != f.prefix {
		t.Errorf("command = %+v, want path %q args %q dir %q", c, node, want, f.prefix)
	}
	assertMinimalEnv(t, c.Env, filepath.Dir(node)+";"+systemPath)
	if _, ok := envValue(c.Env, "CLAUDE_CONFIG_DIR"); ok {
		t.Error("npm child env inherits CLAUDE_CONFIG_DIR")
	}
}

func TestHarnessUpdateExecNpmCodexPrefersPrefixNodeAndNpm(t *testing.T) {
	f := newCodexNpm(t)
	writeManifest(t, filepath.Join(f.prefix, "node_modules", "npm"), "npm", nil)
	cli := writeFixture(t, filepath.Join(f.prefix, "node_modules", "npm", "bin", "npm-cli.js"), "js")
	var events []string
	launch := &fakeLaunch{events: &events}
	resolved := false
	r := newTestRunner(launch, func() (string, error) { resolved = true; return "", errors.New("unused") })
	res := r.run(context.Background(), "codex", f.shim, recordPreflight(&events, nil))
	if !res.OK() || resolved {
		t.Fatalf("run = %+v (resolveNode called %v), want success from the prefix node", res, resolved)
	}
	want := []string{f.node, cli, "i", "-g", "--prefix", f.prefix, codexPkg + "@latest"}
	if c := launch.calls[0]; c.Path != f.node || !slices.Equal(c.Args, want) {
		t.Errorf("command = %+v, want args %q", c, want)
	}
}

func TestHarnessUpdateExecNativeClaude(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	var events []string
	launch := &fakeLaunch{events: &events}
	res := newTestRunner(launch, nil).run(context.Background(), "claude", exe, recordPreflight(&events, nil))
	if !res.OK() || res.Channel != ChannelClaudeNative {
		t.Fatalf("run = %+v, want native success", res)
	}
	c := launch.calls[0]
	if c.Path != exe || !slices.Equal(c.Args, []string{exe, "update"}) || c.Dir != filepath.Dir(exe) {
		t.Errorf("command = %+v, want [%q update] in its directory", c, exe)
	}
	assertMinimalEnv(t, c.Env, systemPath)
	if v, _ := envValue(c.Env, "CLAUDE_CONFIG_DIR"); v != `C:\cfg` {
		t.Errorf("native child CLAUDE_CONFIG_DIR = %q, want the daemon's", v)
	}
}

func TestHarnessUpdateExecManualOutsideAllowlist(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	claude := newClaudeNpm(t)
	foreign := filepath.Join(root, "foreign")
	writeFixture(t, filepath.Join(foreign, "claude.cmd"), "@ECHO off\r\n")
	writeManifest(t, filepath.Join(foreign, "node_modules", "@anthropic-ai", "claude-code"), "claude-code-fork", nil)
	bareNode := writeFixture(t, filepath.Join(root, "bare-node", "node.exe"), "interpreter")
	nodeCmd := writeFixture(t, filepath.Join(root, "shim-node", "node.cmd"), "@ECHO off")
	cases := []struct {
		name, harness, path string
		classify            func(platform, name, binaryPath string) Install
		resolveNode         func() (string, error)
	}{
		{name: "agy", harness: "agy", path: writeFixture(t, filepath.Join(root, "agy", "agy.exe"), "exe")},
		{name: "unknown harness", harness: "gemini", path: claude.shim},
		{name: "unknown path", harness: "claude", path: writeFixture(t, filepath.Join(root, "tools", "claude.exe"), "exe")},
		{name: "winget", harness: "codex", path: writeFixture(t, filepath.Join(root, "Microsoft", "WinGet", "Links", "codex.exe"), "exe")},
		{name: "unverified npm package", harness: "claude", path: filepath.Join(foreign, "claude.cmd")},
		{name: "missing binary", harness: "claude", path: filepath.Join(root, "missing", ".local", "bin", "claude.exe")},
		{name: "npm without node", harness: "claude", path: claude.shim},
		{name: "node without npm-cli", harness: "claude", path: claude.shim, resolveNode: func() (string, error) { return bareNode, nil }},
		{name: "resolved node is not node.exe", harness: "claude", path: claude.shim, resolveNode: func() (string, error) { return nodeCmd, nil }},
		{name: "tampered npm argv", harness: "claude", path: claude.shim, classify: func(string, string, string) Install {
			return Install{Channel: ChannelNPM, Argv: []string{"npm", "i", "-g", "evil@latest"}}
		}},
		{name: "tampered native argv", harness: "claude", path: claude.shim, classify: func(string, string, string) Install {
			return Install{Channel: ChannelClaudeNative, Argv: []string{claude.exe, "update"}}
		}},
		{name: "allowlisted argv on a foreign channel", harness: "claude", path: claude.shim, classify: func(string, string, string) Install {
			return Install{Channel: ChannelWinget, Argv: []string{"npm", "i", "-g", claudePkg + "@latest"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			launch := &fakeLaunch{events: &events}
			r := newTestRunner(launch, tc.resolveNode)
			if tc.classify != nil {
				r.classify = tc.classify
			}
			res := r.run(context.Background(), tc.harness, tc.path, recordPreflight(&events, nil))
			if res.Code != CodeManualUpdateRequired || res.Started || len(events) != 0 || res.Err == nil {
				t.Errorf("run = %+v, events %v; want manual_update_required before preflight", res, events)
			}
		})
	}
}

func TestHarnessUpdateExecPreflightLocked(t *testing.T) {
	f := newClaudeNpm(t)
	node, _ := newNodeDir(t, filepath.Join(wstestutil.CanonicalTempDir(t), "nodejs"))
	locked := errors.New("pids 42 hold claude.exe")
	var events []string
	launch := &fakeLaunch{events: &events}
	res := newTestRunner(launch, func() (string, error) { return node, nil }).
		run(context.Background(), "claude", f.shim, recordPreflight(&events, locked))
	if res.Code != CodeBinaryLocked || !errors.Is(res.Err, locked) || res.Started || !slices.Equal(events, []string{"preflight"}) {
		t.Errorf("run = %+v, events %v; want binary_locked carrying the preflight error, no launch", res, events)
	}

	events = nil
	res = newTestRunner(launch, func() (string, error) { return node, nil }).run(context.Background(), "claude", f.shim, nil)
	if res.Code != CodeUpdateFailed || res.Started || len(events) != 0 {
		t.Errorf("run without preflight = %+v, want refusal before launch", res)
	}
}

func TestHarnessUpdateExecFailureMapping(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	cases := []struct {
		name     string
		output   []string
		exit     int
		err      error
		wantCode string
	}{
		{name: "success", output: []string{"changed 1 package\n"}},
		{name: "success with EPERM warning", output: []string{"npm warn cleanup EPERM\n"}},
		{name: "npm EBUSY", output: []string{"npm error code EBUSY\n"}, exit: 1, wantCode: CodeBinaryLocked},
		{name: "npm EPERM", output: []string{"npm error code EPERM\nnpm error errno -4048\n"}, exit: 2, wantCode: CodeBinaryLocked},
		{name: "busy split across writes", output: []string{"Error: resource bu", "sy or LOCKED, unlink"}, exit: 1, wantCode: CodeBinaryLocked},
		{name: "sharing violation", output: []string{"The process cannot access the file because it is being used by another process.\r\n"}, exit: 1, wantCode: CodeBinaryLocked},
		{name: "lock in launch error", exit: -1, err: errors.New("open claude.exe: sharing violation"), wantCode: CodeBinaryLocked},
		{name: "other exit", output: []string{"npm error code E404\n"}, exit: 1, wantCode: CodeUpdateFailed},
		{name: "start failure", exit: -1, err: errors.New("exec: file not found"), wantCode: CodeUpdateFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			launch := &fakeLaunch{events: &events, output: tc.output, exit: tc.exit, err: tc.err}
			res := newTestRunner(launch, nil).run(context.Background(), "claude", exe, recordPreflight(&events, nil))
			if res.Code != tc.wantCode || !res.Started || res.ExitCode != tc.exit || res.TimedOut {
				t.Errorf("run = %+v, want code %q exit %d", res, tc.wantCode, tc.exit)
			}
			if want := strings.Join(tc.output, ""); res.Output != want || res.OutputTruncated {
				t.Errorf("output = %q (truncated %v), want %q", res.Output, res.OutputTruncated, want)
			}
		})
	}
}

func TestHarnessUpdateExecTimeout(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	var events []string
	launch := &fakeLaunch{events: &events, output: []string{"npm error code EBUSY\n"}, wait: true}
	r := newTestRunner(launch, nil)
	r.timeout = time.Nanosecond
	res := r.run(context.Background(), "claude", exe, recordPreflight(&events, nil))
	if res.Code != CodeUpdateFailed || !res.TimedOut || !res.Started || res.ExitCode != -1 || res.Output == "" {
		t.Errorf("run = %+v, want update_failed timed_out with output", res)
	}
}

func TestHarnessUpdateExecCancel(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var events []string
	launch := &fakeLaunch{events: &events, wait: true, onLaunch: cancel}
	res := newTestRunner(launch, nil).run(ctx, "claude", exe, recordPreflight(&events, nil))
	if res.Code != CodeUpdateFailed || res.TimedOut || !res.Started || !errors.Is(res.Err, context.Canceled) {
		t.Errorf("run canceled mid-update = %+v, want update_failed without timed_out", res)
	}

	events = nil
	res = newTestRunner(launch, nil).run(ctx, "claude", exe, recordPreflight(&events, nil))
	if res.Code != CodeUpdateFailed || res.Started || len(events) != 0 {
		t.Errorf("run with canceled context = %+v, events %v; want refusal before preflight", res, events)
	}
}

func TestHarnessUpdateExecOutputTail(t *testing.T) {
	head := strings.Repeat("a", 3*OutputTailLimit)
	// "€" is three bytes, so the ring edge lands inside a rune.
	body := strings.Repeat("€", OutputTailLimit/3+1)
	chunks := []string{
		head,
		"proxy " + testProxy + " token ghp_abcdefghijklmnop1234\n",
		body,
		"bad \xff\xfe bytes\n",
		"tail-marker",
	}
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	var events []string
	launch := &fakeLaunch{events: &events, output: chunks, exit: 1}
	r := newTestRunner(launch, nil)
	res := r.run(context.Background(), "claude", exe, recordPreflight(&events, nil))
	if res.Code != CodeUpdateFailed || res.ExitCode != 1 {
		t.Fatalf("run = %+v, want update_failed exit 1", res)
	}
	if len(res.Output) > OutputTailLimit || !utf8.ValidString(res.Output) || !res.OutputTruncated {
		t.Errorf("output %d bytes valid %v truncated %v; want <= %d valid UTF-8 truncated", len(res.Output), utf8.ValidString(res.Output), res.OutputTruncated, OutputTailLimit)
	}
	if !strings.HasSuffix(res.Output, "bad \uFFFD bytes\ntail-marker") || strings.Contains(res.Output, "aaaa") {
		t.Errorf("output tail does not end with the replaced invalid bytes and marker")
	}

	// Within the slack the secrets are still whole, so redaction masks them.
	events = nil
	launch.output = []string{strings.Repeat("x", OutputTailLimit), "proxy " + testProxy + " token ghp_abcdefghijklmnop1234\n", "done"}
	res = r.run(context.Background(), "claude", exe, recordPreflight(&events, nil))
	for _, secret := range []string{"hunter2", "ghp_abcdefghijklmnop1234"} {
		if strings.Contains(res.Output, secret) {
			t.Errorf("output leaks %q", secret)
		}
	}
	if len(res.Output) > OutputTailLimit || !strings.HasSuffix(res.Output, "\ndone") {
		t.Errorf("redacted output %d bytes, want <= %d ending in the last line", len(res.Output), OutputTailLimit)
	}

	var tail outputTail
	if _, err := tail.Write([]byte("short \xe2\x82")); err != nil {
		t.Fatal(err)
	}
	if got, cut := tail.text(nil); got != "short \uFFFD" || cut {
		t.Errorf("short tail = %q (cut %v), want the partial rune replaced", got, cut)
	}
}
