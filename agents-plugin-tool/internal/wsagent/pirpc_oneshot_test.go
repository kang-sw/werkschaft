package wsagent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	// pirpcOneShotStandinEnv names the directory the one-shot stand-in records
	// its argv, cwd and environment to; pirpcOneShotModeEnv picks its behaviour.
	pirpcOneShotStandinEnv = "WSAGENT_PIRPC_ONESHOT_OUT"
	pirpcOneShotModeEnv    = "WSAGENT_PIRPC_ONESHOT_MODE"
)

// pirpcOneShotStandin is the test binary acting as the SDK print host: it records how it
// was launched, reads the prompt from stdin, and answers on stdout (mode "":
// echo the prompt; "fail": a stderr message and exit 1; "hang": never
// answers).
func pirpcOneShotStandin(out string) {
	cwd, _ := os.Getwd()
	for name, body := range map[string]string{
		"args": strings.Join(piFixtureArgs("--print"), "\x00"),
		"cwd":  cwd,
		"env":  strings.Join(piFixtureEnv(), "\n"),
	} {
		if err := os.WriteFile(filepath.Join(out, name), []byte(body), 0o644); err != nil {
			os.Exit(2)
		}
	}
	switch os.Getenv(pirpcOneShotModeEnv) {
	case "hang":
		piFixtureHang()
	case "fail":
		_, _ = io.Copy(io.Discard, os.Stdin)
		_, _ = os.Stderr.WriteString("pi: no model configured\n")
		os.Exit(1)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	_, _ = os.Stdout.WriteString("  reply to: " + strings.TrimSpace(string(prompt)) + "\n\n")
	os.Exit(0)
}

// pirpcOneShotRegistration is the pi-rpc registration with the test binary
// as the Pi executable and the stand-in's record directory and mode set.
func pirpcOneShotRegistration(t *testing.T, mode string) (BackendRegistration, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	out := t.TempDir()
	t.Setenv(pirpcOneShotStandinEnv, out)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv(pirpcOneShotModeEnv, mode)
	reg := builtinRegistration(BackendPiRPC)
	reg.Backend = PiRPCBackend{Command: os.Args[0]}
	return reg, out
}

func readPiRPCOneShotRecord(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("stand-in recorded no %s: %v", name, err)
	}
	return string(raw)
}

func TestOneShotPiRPCIsRegistered(t *testing.T) {
	t.Parallel()
	if !HasOneShot(BackendPiRPC) {
		t.Fatal("pi-rpc declares no one-shot mode")
	}
	reg := builtinRegistration(BackendPiRPC)
	if reg.OneShot == nil || reg.OneShot.Args == nil || reg.OneShot.Env == nil {
		t.Fatalf("one-shot support = %+v", reg.OneShot)
	}
	clone := cloneBackendRegistration(reg)
	if clone.OneShot == nil || clone.OneShot == reg.OneShot {
		t.Fatalf("clone shares or drops OneShot: %p vs %p", clone.OneShot, reg.OneShot)
	}
}

func TestOneShotPiRPCArgsIsolation(t *testing.T) {
	t.Parallel()
	args := pirpcOneShotArgs("", "")
	want := []string{"-p", "--no-session", "-ne", "--no-mcp", "-nt", "-ns", "-np", "--no-themes", "-na", "-nc"}
	if !slices.Equal(args, want) {
		t.Fatalf("bare args = %q, want %q", args, want)
	}
	// Print mode takes the next non-flag argument as the message; the prompt
	// is on stdin, so -p must be followed by a flag and nothing may be bare.
	if !strings.HasPrefix(args[1], "-") {
		t.Errorf("-p is followed by %q", args[1])
	}
	for _, flag := range []string{"--mode", "rpc", "-e", "builtin:mcp", "--model", "--provider", "--thinking"} {
		if slices.Contains(args, flag) {
			t.Errorf("args %q carry %s", args, flag)
		}
	}
	reg := builtinRegistration(BackendPiRPC)
	if got := reg.OneShot.Args("", ""); !slices.Equal(got, want) {
		t.Errorf("registered args = %q", got)
	}
}

func TestOneShotPiRPCArgsModelAndEffort(t *testing.T) {
	t.Parallel()
	base := pirpcOneShotArgs("", "")
	for _, tc := range []struct {
		model, effort string
		extra         []string
	}{
		{"gpt-5", "", []string{"--model", "gpt-5"}},
		{"  gpt-5  ", "  ", []string{"--model", "gpt-5"}},
		{"openai/gpt-5", "", []string{"--provider", "openai", "--model", "gpt-5"}},
		// A nested id splits on the first slash only.
		{"openrouter/anthropic/claude-3.7-sonnet", "HIGH", []string{"--provider", "openrouter", "--model", "anthropic/claude-3.7-sonnet", "--thinking", "high"}},
		{"", "medium", []string{"--thinking", "medium"}},
		{"m", "none", []string{"--model", "m", "--thinking", "off"}},
		{"m", "xhigh", []string{"--model", "m", "--thinking", "xhigh"}},
		{"", "   ", nil},
	} {
		got := pirpcOneShotArgs(tc.model, tc.effort)
		want := append(slices.Clone(base), tc.extra...)
		if !slices.Equal(got, want) {
			t.Errorf("args(%q, %q) = %q, want %q", tc.model, tc.effort, got, want)
		}
	}
}

func TestOneShotPiRPCRoundTripThroughMockExecutable(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, out := pirpcOneShotRegistration(t, "")
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", home)
	t.Setenv("PI_SECRET_FLAG", "leaks")
	t.Setenv("PI_OFFLINE", "1")
	t.Setenv("NODE_OPTIONS", "must-not-leak")
	t.Setenv("WS_HOSTED_SESSION", "must-not-leak")
	t.Setenv("WS_MCP_SESSION_TOKEN", "wsmcp-token-must-not-leak")
	t.Setenv("WS_MCP_HARNESS", "must-be-dropped")
	t.Setenv("WS_MCP_PI_TOKEN", "pi-token-must-not-leak")
	t.Setenv("ANTHROPIC_API_KEY", "kept-for-provider-auth")

	got, err := runOneShot(context.Background(), reg, BackendPiRPC, "openrouter/anthropic/claude-3.7-sonnet", "high", "say hi\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != "reply to: say hi" {
		t.Errorf("reply = %q, want the trimmed stdout", got)
	}

	args := strings.Split(readPiRPCOneShotRecord(t, out, "args"), "\x00")
	if want := append([]string{"--print"}, pirpcOneShotArgs("openrouter/anthropic/claude-3.7-sonnet", "high")...); !slices.Equal(args, want) {
		t.Errorf("argv = %q, want %q", args, want)
	}
	if cwd := readPiRPCOneShotRecord(t, out, "cwd"); wstestutil.CanonicalPath(cwd) != wstestutil.CanonicalPath(os.TempDir()) {
		t.Errorf("cwd = %q, want the neutral temp dir", cwd)
	}
	env := strings.Split(readPiRPCOneShotRecord(t, out, "env"), "\n")
	has := func(kv string) bool { return slices.Contains(env, kv) }
	for _, kv := range []string{"PI_CODING_AGENT_DIR=" + filepath.Clean(home), "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0"} {
		if !has(kv) {
			t.Errorf("child env lacks %s", kv)
		}
	}
	if !has("ANTHROPIC_API_KEY=kept-for-provider-auth") {
		t.Error("child env lost the provider credential the call authenticates with")
	}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "WS_MCP") || name == "PI_SECRET_FLAG" || strings.Contains(kv, "must-not-leak") {
			t.Errorf("child env carries %s", name)
		}
	}
}

// With no host PI_CODING_AGENT_DIR the default home is bound explicitly.
func TestOneShotPiRPCBindsDefaultHomeWhenUnset(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, out := pirpcOneShotRegistration(t, "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	if err := os.Unsetenv("PI_CODING_AGENT_DIR"); err != nil {
		t.Fatal(err)
	}
	if _, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi"); err != nil {
		t.Fatal(err)
	}
	want := "PI_CODING_AGENT_DIR=" + normalizePiRPCHomeKey("")
	if want == "PI_CODING_AGENT_DIR=" {
		t.Skip("no default Pi home resolves on this host")
	}
	if env := strings.Split(readPiRPCOneShotRecord(t, out, "env"), "\n"); !slices.Contains(env, want) {
		t.Errorf("child env lacks %s", want)
	}
}

func TestPiRPCOneShotEnvKeepsHostHomeAndDropsWSVariables(t *testing.T) {
	t.Parallel()
	env := pirpcOneShotEnv([]string{
		"PATH=/bin", "PI_CODING_AGENT_DIR=/host/pi", "PI_OTHER=1", "WS_MCP_SESSION_TOKEN=secret", "WS_MCP_HARNESS=x", "HOME=/h",
	})
	// The host's value passes through verbatim (no filepath.Clean, which would
	// rewrite "/host/pi" to "\host\pi" on Windows).
	for _, want := range []string{"PATH=/bin", "HOME=/h", "PI_CODING_AGENT_DIR=/host/pi", "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0"} {
		if !slices.Contains(env, want) {
			t.Errorf("env %q lacks %s", env, want)
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "WS_") || strings.HasPrefix(kv, "PI_OTHER") {
			t.Errorf("env carries %s", kv)
		}
	}
}

func oneShotChildHome(t *testing.T, out string) string {
	t.Helper()
	home, found := "", false
	for _, kv := range strings.Split(readPiRPCOneShotRecord(t, out, "env"), "\n") {
		if v, ok := strings.CutPrefix(kv, "PI_CODING_AGENT_DIR="); ok {
			home, found = v, true
		}
	}
	if !found {
		t.Fatal("child env carries no PI_CODING_AGENT_DIR")
	}
	return home
}

// A backend bound to an account slot points the one-shot child at the slot's
// home, over the host's.
func TestOneShotPiRPCBoundBackendUsesActiveSlotHome(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, out := pirpcOneShotRegistration(t, "")
	hostHome, slotHome := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", hostHome)
	reg.Backend = PiRPCBackend{Command: os.Args[0], ResolveHome: func() string { return slotHome }}

	if _, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi"); err != nil {
		t.Fatal(err)
	}
	if got, want := oneShotChildHome(t, out), filepath.Clean(slotHome); got != want {
		t.Errorf("child PI_CODING_AGENT_DIR = %q, want the slot's %q", got, want)
	}
	env := strings.Split(readPiRPCOneShotRecord(t, out, "env"), "\n")
	count := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "PI_CODING_AGENT_DIR=") {
			count++
		}
	}
	if count != 1 {
		t.Errorf("child env carries %d PI_CODING_AGENT_DIR entries, want 1", count)
	}
}

// Without a slot resolver, or with a slot that resolves to no home, the host's
// home stays.
func TestOneShotPiRPCUnboundBackendKeepsHostHome(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	for name, resolve := range map[string]func() string{
		"nil resolver":   nil,
		"empty resolver": func() string { return "  " },
	} {
		t.Run(name, func(t *testing.T) {
			reg, out := pirpcOneShotRegistration(t, "")
			hostHome := t.TempDir()
			t.Setenv("PI_CODING_AGENT_DIR", hostHome)
			reg.Backend = PiRPCBackend{Command: os.Args[0], ResolveHome: resolve}
			if _, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi"); err != nil {
				t.Fatal(err)
			}
			if got, want := oneShotChildHome(t, out), filepath.Clean(hostHome); got != want {
				t.Errorf("child PI_CODING_AGENT_DIR = %q, want the host's %q", got, want)
			}
		})
	}
}

func TestPiRPCBindOneShotEnvReplacesOnlyTheHomeEntry(t *testing.T) {
	t.Parallel()
	b := PiRPCBackend{ResolveHome: func() string { return "/slot/pi" }}
	got := b.bindOneShotEnv([]string{"A=1", "PI_CODING_AGENT_DIR=/host/pi", "PI_CODING_AGENT_DIR_X=keep", "B=2"})
	want := []string{"A=1", "PI_CODING_AGENT_DIR_X=keep", "B=2", "PI_CODING_AGENT_DIR=" + filepath.Clean("/slot/pi")}
	if !slices.Equal(got, want) {
		t.Errorf("bound env = %q, want %q", got, want)
	}
}

// Runner.RunOneShot dispatches through the runner's slot-bound backend, which
// the package-level RunOneShot (the unbound builtin) never sees.
func TestRunnerRunOneShotBindsTheSlotsHome(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, out := pirpcOneShotRegistration(t, "")
	hostHome, slotHome := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", hostHome)
	bound := reg
	bound.Backend = PiRPCBackend{Command: os.Args[0], ResolveHome: func() string { return slotHome }}
	runner := &Runner{opts: Options{Backends: map[string]BackendRegistration{BackendPiRPC: bound}}}

	if !runner.HasOneShot(BackendPiRPC) {
		t.Fatal("runner reports no pi-rpc one-shot")
	}
	if runner.HasOneShot("no-such-harness") {
		t.Error("runner reports a one-shot for an unknown harness")
	}
	got, err := runner.RunOneShot(context.Background(), BackendPiRPC, "", "", "say hi")
	if err != nil {
		t.Fatal(err)
	}
	if got != "reply to: say hi" {
		t.Errorf("reply = %q", got)
	}
	if home, want := oneShotChildHome(t, out), filepath.Clean(slotHome); home != want {
		t.Errorf("child PI_CODING_AGENT_DIR = %q, want the slot's %q", home, want)
	}

	// A nil runner and a harness the runner does not run fall back to builtin.
	var nilRunner *Runner
	if !nilRunner.HasOneShot(BackendPiRPC) {
		t.Error("nil runner lost the builtin one-shot")
	}
}

func TestOneShotErrorDetailScrubsAndTruncatesOnARuneBoundary(t *testing.T) {
	t.Parallel()
	secret := "sk-ant-api03-" + strings.Repeat("A1b2C3d4", 6)
	if got := oneShotErrorDetail([]byte("401 invalid key " + secret + "\n")); strings.Contains(got, secret) {
		t.Errorf("detail leaks the credential: %q", got)
	}
	// 3-byte runes straddle the 200-byte cut (200 is not a multiple of 3).
	long := oneShotErrorDetail([]byte(strings.Repeat("한", 100)))
	if !utf8.ValidString(long) {
		t.Errorf("detail is not valid UTF-8: %q", long)
	}
	if len(long) > 200 || len(long) < 198 {
		t.Errorf("detail length = %d, want 198..200", len(long))
	}
	if got := oneShotErrorDetail([]byte("  short  \n")); got != "short" {
		t.Errorf("short detail = %q", got)
	}
}

func TestOneShotPiRPCFailureCarriesTheCLIsMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, _ := pirpcOneShotRegistration(t, "fail")
	_, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi")
	if err == nil {
		t.Fatal("a failed run returned no error")
	}
	if !strings.Contains(err.Error(), "no model configured") || !strings.Contains(err.Error(), "exit status 1") {
		t.Errorf("err = %v, want the exit status and the CLI's stderr", err)
	}
}

func TestOneShotPiRPCContextEndKillsTheProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	reg, out := pirpcOneShotRegistration(t, "hang")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := runOneShot(ctx, reg, BackendPiRPC, "", "", "hi")
		result <- err
	}()
	wstestutil.Wait(t, "print host started", func() (bool, string) {
		_, err := os.Stat(filepath.Join(out, "args"))
		return err == nil, "waiting for print arguments"
	})
	cancel()
	err, _ := wstestutil.WaitSignalOr(t, "cancelled print host exit", nil, result)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled print: %v", err)
	}
}

func TestOneShotPiRPCMissingExecutableFailsCleanly(t *testing.T) {
	t.Parallel()
	reg := builtinRegistration(BackendPiRPC)
	reg.Backend = PiRPCBackend{Command: filepath.Join(t.TempDir(), "no-such-pi")}
	if _, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi"); err == nil {
		t.Fatal("a missing executable returned no error")
	}
}
