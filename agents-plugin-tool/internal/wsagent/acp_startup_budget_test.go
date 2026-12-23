package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestAgyEphemeralStartupRemainingBudget pins the deterministic core of
// the ephemeral handshake budget: inside a marked start every step
// (initialize, session, model/config/effort/mode controls) waits only the
// remaining launch budget, shrinking as earlier steps consume it, with no
// fixed 30s/2m per-step clip. Outside a marked start (non-ephemeral spec,
// no launch deadline, or a plain context such as Reset's) the fixed
// per-step limits apply unchanged.
func TestAgyEphemeralStartupRemainingBudget(t *testing.T) {
	t.Parallel()
	timing := (agyDialect{}).timing()
	launch := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	deadline := launch.Add(5 * time.Minute)

	ctx, cancel := ephemeralStartupContext(context.Background(), StartSpec{
		Ephemeral:                true,
		ephemeralStartupDeadline: deadline,
	})
	defer cancel()
	if got, ok := ctx.Deadline(); !ok || !got.Equal(deadline) {
		t.Fatalf("marked context deadline = %v, %v; want %v", got, ok, deadline)
	}

	// One entry per handshake step, in open() order, each evaluated at a
	// fixed later instant so the remaining budget strictly decreases.
	steps := []struct {
		name  string
		fixed time.Duration
		at    time.Duration // offset from launch
		want  time.Duration
	}{
		{"initialize", timing.init, 0, 5 * time.Minute},
		{"session", timing.session, 45 * time.Second, 255 * time.Second},
		{"model config", timing.control, 200 * time.Second, 100 * time.Second},
		{"effort config", timing.control, 260 * time.Second, 40 * time.Second},
		{"mode", timing.control, 290 * time.Second, 10 * time.Second},
		{"at deadline", timing.control, 5 * time.Minute, 0},
		{"past deadline", timing.control, 6 * time.Minute, 0},
	}
	for _, step := range steps {
		if got := ephemeralStartupTimeout(ctx, step.fixed, launch.Add(step.at)); got != step.want {
			t.Errorf("%s: remaining budget = %v, want %v (fixed clip %v)", step.name, got, step.want, step.fixed)
		}
	}

	// Unmarked contexts keep the fixed limits at every instant: a plain
	// context (Reset and later controls), a non-ephemeral spec carrying a
	// deadline, and an ephemeral spec without one.
	unmarked := []struct {
		name string
		ctx  context.Context
	}{
		{"background", context.Background()},
		{"non-ephemeral", mustNoDeadline(t, StartSpec{Ephemeral: false, ephemeralStartupDeadline: deadline})},
		{"ephemeral without deadline", mustNoDeadline(t, StartSpec{Ephemeral: true})},
	}
	for _, u := range unmarked {
		for _, fixed := range []time.Duration{timing.init, timing.session, timing.control} {
			if got := ephemeralStartupTimeout(u.ctx, fixed, launch); got != fixed {
				t.Errorf("%s: timeout = %v, want fixed %v", u.name, got, fixed)
			}
		}
	}
	if got := ephemeralStartupTimeout(nil, timing.control, launch); got != timing.control {
		t.Errorf("nil context: timeout = %v, want fixed %v", got, timing.control)
	}
}

func mustNoDeadline(t *testing.T, spec StartSpec) context.Context {
	t.Helper()
	ctx, cancel := ephemeralStartupContext(context.Background(), spec)
	t.Cleanup(cancel)
	if _, ok := ctx.Deadline(); ok {
		t.Fatalf("spec %+v derived a deadline context; want none", spec)
	}
	return ctx
}

// writeAgyStartupBudgetScript is a fake AGY ACP process answering every
// handshake method, logging each request line to logPath.
func writeAgyStartupBudgetScript(t *testing.T, logPath string) string {
	t.Helper()
	return writeFakeCLIScript(t, `
sess=0
while IFS= read -r line; do
  printf '%s\n' "$line" >> "`+logPath+`"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":"%s","result":{"protocolVersion":1,"agentInfo":{"version":"1.5.15"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      sess=$((sess + 1))
      printf '{"jsonrpc":"2.0","id":"%s","result":{"sessionId":"agy-s%d","modes":{"currentModeId":"plan","availableModes":[{"id":"default"},{"id":"plan"}]},"configOptions":[{"id":"model","currentValue":"pro","options":[{"value":"pro"},{"value":"flash"}]},{"id":"thought_level","currentValue":"high","options":[{"value":"low"},{"value":"high"}]}]}}\n' "$id" "$sess"
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":"%s","result":{"currentModeId":"default"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
  esac
done
`)
}

// TestAgyEphemeralStartupDeadlineHandshakeAndReset runs the full fake
// handshake (initialize, session/new, model + effort config, mode) under
// a launch deadline, then proves the retained spec carries no deadline
// and Reset reopens cleanly on the fixed limits.
func TestAgyEphemeralStartupDeadlineHandshakeAndReset(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "requests.log")
	script := writeAgyStartupBudgetScript(t, logPath)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	proc, err := (AgyBackend{Command: script}).Start(ctx, StartSpec{
		Cwd:                      dir,
		Ephemeral:                true,
		ephemeralStateDir:        filepath.Join(dir, "state"),
		Model:                    "flash",
		Effort:                   "low",
		ephemeralStartupDeadline: wstestutil.WaitDeadline(t),
	})
	if err != nil {
		t.Fatalf("AgyBackend.Start under launch deadline: %v", err)
	}
	defer proc.Close()

	acp, ok := proc.(*acpProcess)
	if !ok {
		t.Fatalf("process type %T, want *acpProcess", proc)
	}
	if !acp.ephemeralSpec.ephemeralStartupDeadline.IsZero() {
		t.Fatalf("retained ephemeralSpec deadline = %v, want zero (Reset must not reuse the start budget)",
			acp.ephemeralSpec.ephemeralStartupDeadline)
	}
	resetCtx, cancelReset := wstestutil.WaitContext(t)
	defer cancelReset()
	if err := acp.Reset(resetCtx); err != nil {
		t.Fatalf("Reset after deadline-bounded start: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	for _, method := range []string{
		`"method":"initialize"`,
		`"method":"session/new"`,
		`"method":"session/set_config_option"`,
		`"method":"session/set_mode"`,
		`"method":"session/close"`,
	} {
		if !strings.Contains(log, method) {
			t.Errorf("request log missing %s; log:\n%s", method, log)
		}
	}
	if n := strings.Count(log, `"method":"session/new"`); n != 2 {
		t.Errorf("session/new count = %d, want 2 (start + Reset); log:\n%s", n, log)
	}
}

// TestAgyEphemeralStartupDeadlinePastStopsInitialize proves an already
// expired launch deadline bounds the first handshake step instead of
// falling back to the fixed initialize limit (the fake would answer at
// once, so an unbounded start would succeed).
func TestAgyEphemeralStartupDeadlinePastStopsInitialize(t *testing.T) {
	dir := t.TempDir()
	script := writeAgyStartupBudgetScript(t, filepath.Join(dir, "requests.log"))

	_, err := (AgyBackend{Command: script}).Start(context.Background(), StartSpec{
		Cwd:                      dir,
		Ephemeral:                true,
		ephemeralStateDir:        filepath.Join(dir, "state"),
		Model:                    "flash",
		Effort:                   "low",
		ephemeralStartupDeadline: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Start with past launch deadline error = %v, want context.DeadlineExceeded", err)
	}
}

// TestAgyStartupDeadlineIgnoredWhenNotEphemeral proves the launch
// deadline is scoped to ephemeral starts: a non-ephemeral start carrying
// the same (past) deadline value keeps its fixed limits and succeeds.
func TestAgyStartupDeadlineIgnoredWhenNotEphemeral(t *testing.T) {
	dir := t.TempDir()
	script := writeAgyStartupBudgetScript(t, filepath.Join(dir, "requests.log"))

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	proc, err := (AgyBackend{Command: script}).Start(ctx, StartSpec{
		Cwd:                      dir,
		WebResearchOnly:          true,
		ephemeralStartupDeadline: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("non-ephemeral Start with past deadline field: %v", err)
	}
	defer proc.Close()
}
