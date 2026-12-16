package wsagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCodexShardVersion(t *testing.T) {
	for input, want := range map[string]bool{
		"codex-cli 0.177.1\r\n": true, "codex-cli 0.177.1+local": true, "0.178.0": true,
		"codex-cli 1.0.0": true, "codex-cli 0.177.0": false, "codex-cli 0.177.1-beta": false,
		"codex-cli 0.177": false, "wrapper 1.2.3": false, "codex-cli unknown": false, "": false,
		"error\ncodex-cli 0.178.0": false,
	} {
		if codexShardVersionOK(input) != want {
			t.Errorf("version %q: want %v", input, want)
		}
	}
}

func TestCodexShardVersionWrapperCache(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "codex.cmd")
	argv := []string{fakeCodexCommand(t), filepath.Join(dir, "adapter.js")}
	write := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(shim, "shim")
	write(argv[1], "script")
	var log bytes.Buffer
	probes := 0
	output := "private-unparseable-output"
	cache := shardVersionCache{probe: func(_ context.Context, actual, _ []string, _ string) string {
		if !slices.Equal(actual, argv) {
			t.Fatal("wrapper missing from probe")
		}
		probes++
		return output
	}}
	check := func(want bool) {
		t.Helper()
		stamp, valid := codexShardIdentity(argv, shim)
		got, err := cache.supportsCodexShard(context.Background(), argv, nil, dir, stamp, valid, &log)
		if err != nil || got != want {
			t.Fatalf("supported = %v, %v", got, err)
		}
	}
	check(false)
	check(false)
	if probes != 1 || strings.Count(log.String(), codexShardMinimum) != 1 || strings.Contains(log.String(), output) {
		t.Fatal("version warning missing, repeated, or disclosed probe output")
	}
	write(argv[1], "new script")
	output = "codex-cli 0.180.0"
	check(true)
	check(true)
	write(shim, "new shim")
	output = "codex-cli 0.176.0"
	check(false)
	if probes != 3 || strings.Count(log.String(), codexShardMinimum) != 2 {
		t.Fatal("shim or script replacement did not invalidate the cached version")
	}
	for i := range 2 * maxShardVersions {
		_, err := cache.supportsCodexShard(context.Background(), argv, nil, dir, fmt.Sprint(i), true, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(cache.entries) != maxShardVersions || len(cache.completed) != maxShardVersions {
		t.Fatal("version cache exceeded its bound")
	}
}

func TestCodexShardVersionConcurrentCancel(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var calls atomic.Int32
	entered := make(chan struct{})
	cache := shardVersionCache{probe: func(ctx context.Context, _, _ []string, _ string) string {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			return ""
		}
		return "codex-cli 0.177.1"
	}}
	type result struct {
		ok   bool
		err  error
		done chan struct{}
	}
	start := func(ctx context.Context) *result {
		res := &result{done: make(chan struct{})}
		go func() {
			defer close(res.done)
			res.ok, res.err = cache.supportsCodexShard(ctx, []string{"fixture"}, nil, "", "same", true, nil)
		}()
		t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "version call stopped", res.done) })
		return res
	}
	owner, stop := context.WithCancel(ctx)
	defer stop()
	first := start(owner)
	wstestutil.WaitSignal(t, "version probe entered", entered)
	waiter, leave := context.WithCancel(ctx)
	defer leave()
	joined := &foldJoinContext{Context: waiter, waiting: make(chan struct{})}
	second := start(joined)
	wstestutil.WaitSignal(t, "waiter joined probe", joined.waiting)
	leave()
	wstestutil.WaitSignal(t, "waiter canceled", second.done)
	if !errors.Is(second.err, context.Canceled) || calls.Load() != 1 {
		t.Fatal("canceled waiter started another probe")
	}
	retry := &foldJoinContext{Context: ctx, waiting: make(chan struct{})}
	third := start(retry)
	wstestutil.WaitSignal(t, "another slot joined probe", retry.waiting)
	stop()
	wstestutil.WaitSignal(t, "probe owner canceled", first.done)
	wstestutil.WaitSignal(t, "survivor reprobed", third.done)
	if !errors.Is(first.err, context.Canceled) || !third.ok || third.err != nil || calls.Load() != 2 {
		t.Fatal("owner cancellation poisoned version cache")
	}
}

// The stand-in records its launch and emits no version. That must leave
// the dedicated command intact, including its private environment.
func TestCodexShardVersionProbeFallback(t *testing.T) {
	exe, out, marker := standin(t)
	host := newShardFakeHolders(t)
	t.Cleanup(host.drain)
	spec := StartSpec{
		Root: t.TempDir(), AccountConfigDir: t.TempDir(),
		Env:        []string{marker, "Ws_Hosted_Session_Key=fixture", "pWd=fixture"},
		Holder:     &holderChild{host: host, shardEnabled: true, shardVersions: &shardVersionCache{}},
		MCPSession: &MCPSession{Token: "fixture"},
	}
	script := filepath.Join(out, "script.js")
	if err := os.WriteFile(script, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, script, "app-server")
	cmd.Dir, cmd.Env = spec.Root, codexEnv(spec)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	release, err := prepareCodexShard(ctx, spec, cmd, script)
	if release != nil {
		release()
	}
	if err != nil || release != nil || cmd.Dir != spec.Root || !slices.Contains(cmd.Env, EnvMCPSessionToken+"=fixture") || !slices.Equal(cmd.Args, []string{exe, script, "app-server"}) {
		t.Fatalf("invalid version changed dedicated command: %v", err)
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if read("args") != script+"\x00--version" || sameDir(read("cwd"), spec.Root) || strings.Contains(read("env"), "=fixture") {
		t.Fatal("version probe used wrong argv, cwd or session environment")
	}
}
