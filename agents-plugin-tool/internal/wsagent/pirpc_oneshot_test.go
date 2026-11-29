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
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	// pirpcOneShotStandinEnv names the directory the one-shot stand-in records
	// its argv, cwd and environment to; pirpcOneShotModeEnv picks its behaviour.
	pirpcOneShotStandinEnv = "WSAGENT_PIRPC_ONESHOT_OUT"
	pirpcOneShotModeEnv    = "WSAGENT_PIRPC_ONESHOT_MODE"
)

// pirpcOneShotStandin is the test binary acting as `pi -p`: it records how it
// was launched, reads the prompt from stdin, and answers on stdout (mode "":
// echo the prompt; "fail": a stderr message and exit 1; "hang": never
// answers).
func pirpcOneShotStandin(out string) {
	cwd, _ := os.Getwd()
	for name, body := range map[string]string{
		"args": strings.Join(os.Args[1:], "\x00"),
		"cwd":  cwd,
		"env":  strings.Join(os.Environ(), "\n"),
	} {
		if err := os.WriteFile(filepath.Join(out, name), []byte(body), 0o644); err != nil {
			os.Exit(2)
		}
	}
	switch os.Getenv(pirpcOneShotModeEnv) {
	case "hang":
		time.Sleep(time.Minute)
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
	out := t.TempDir()
	t.Setenv(pirpcOneShotStandinEnv, out)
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
	reg, out := pirpcOneShotRegistration(t, "")
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", home)
	t.Setenv("PI_SECRET_FLAG", "leaks")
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
	if want := pirpcOneShotArgs("openrouter/anthropic/claude-3.7-sonnet", "high"); !slices.Equal(args, want) {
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
	env := pirpcOneShotEnv([]string{
		"PATH=/bin", "PI_CODING_AGENT_DIR=/host/pi", "PI_OTHER=1", "WS_MCP_SESSION_TOKEN=secret", "WS_MCP_HARNESS=x", "HOME=/h",
	})
	for _, want := range []string{"PATH=/bin", "HOME=/h", "PI_CODING_AGENT_DIR=" + filepath.Clean("/host/pi"), "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0"} {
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

func TestOneShotPiRPCFailureCarriesTheCLIsMessage(t *testing.T) {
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
	reg, _ := pirpcOneShotRegistration(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runOneShot(ctx, reg, BackendPiRPC, "", "", "hi")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the hung process held the call for %v", took)
	}
}

func TestOneShotPiRPCMissingExecutableFailsCleanly(t *testing.T) {
	reg := builtinRegistration(BackendPiRPC)
	reg.Backend = PiRPCBackend{Command: filepath.Join(t.TempDir(), "no-such-pi")}
	if _, err := runOneShot(context.Background(), reg, BackendPiRPC, "", "", "hi"); err == nil {
		t.Fatal("a missing executable returned no error")
	}
}
