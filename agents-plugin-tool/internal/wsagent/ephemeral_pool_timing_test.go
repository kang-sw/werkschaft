//go:build timing

package wsagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Compare warm pool turns with cold process startup on the same fake CLI.
func TestEphemeralPoolWarmTurnFasterThanColdRunOneShot(t *testing.T) {
	script := writeFakeCLIScript(t, `
# Simulate realistic CLI process startup / runtime initialization cost once per launch.
sleep 0.08
oneshot=0
for arg in "$@"; do
  if [ "$arg" = "text" ]; then
    oneshot=1
  fi
done
if [ "$oneshot" = "1" ]; then
  cat >/dev/null
  printf 'oneshot-reply\n'
  exit 0
fi
turn=0
while IFS= read -r line; do
  case "$line" in
    *'"content":"/clear"'*)
      printf '{"type":"system","subtype":"init","session_id":"s-clear","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear"]}\n'
      printf '{"type":"result","subtype":"success","is_error":false,"local_command":"clear","duration_api_ms":0,"result":""}\n'
      ;;
    *'"type":"user"'*)
      turn=$((turn + 1))
      printf '{"type":"system","subtype":"init","session_id":"s-warm","model":"haiku","tools":[],"mcp_servers":[],"plugins":[],"permissionMode":"dontAsk","slash_commands":["clear"]}\n'
      printf '{"type":"assistant","message":{"id":"m-%d","model":"haiku","content":[{"type":"text","text":"warm-%d"}]}}\n' "$turn" "$turn"
      printf '{"type":"result","subtype":"success","is_error":false,"result":"warm-%d"}\n' "$turn"
      ;;
  esac
done
`)
	reg := builtinRegistration(BackendClaude)
	reg.Backend = ClaudeBackend{Command: script}

	const samples = 3
	var coldTotal time.Duration
	for i := range samples {
		start := time.Now()
		reply, err := runOneShot(context.Background(), reg, BackendClaude, "haiku", "low", fmt.Sprintf("cold-%d", i))
		coldTotal += time.Since(start)
		if err != nil || reply != "oneshot-reply" {
			t.Fatalf("cold runOneShot %d = (%q, %v)", i, reply, err)
		}
	}
	coldAvg := coldTotal / samples

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: ClaudeBackend{Command: script}},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	// Warm bounded-rotation turns (companion reaction path).
	boundedSpec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: BoundedRotation, MaxTurns: 20}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: boundedSpec, Prompt: "prime", Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("prime bounded slot: %v", err)
	}
	var warmBoundedTotal time.Duration
	for i := range samples {
		start := time.Now()
		reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: boundedSpec, Prompt: fmt.Sprintf("warm-b-%d", i), Timeout: 5 * time.Second})
		warmBoundedTotal += time.Since(start)
		if err != nil || !strings.HasPrefix(reply, "warm-") {
			t.Fatalf("warm bounded turn %d = (%q, %v)", i, reply, err)
		}
	}
	warmBoundedAvg := warmBoundedTotal / samples

	// Warm pure one-shot turns with in-stream /clear (dynamic tier router path).
	oneShotSpec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: PureOneShot}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShotSpec, Prompt: "prime", Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("prime oneshot slot: %v", err)
	}
	var warmOneShotTotal time.Duration
	for i := range samples {
		start := time.Now()
		reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShotSpec, Prompt: fmt.Sprintf("warm-o-%d", i), Timeout: 5 * time.Second})
		warmOneShotTotal += time.Since(start)
		if err != nil || !strings.HasPrefix(reply, "warm-") {
			t.Fatalf("warm oneshot turn %d = (%q, %v)", i, reply, err)
		}
	}
	warmOneShotAvg := warmOneShotTotal / samples

	t.Logf("latency comparison (n=%d): cold RunOneShot=%v, warm BoundedRotation=%v, warm PureOneShot=%v", samples, coldAvg, warmBoundedAvg, warmOneShotAvg)
	if warmBoundedAvg >= coldAvg {
		t.Fatalf("warm BoundedRotation (%v) was not faster than cold RunOneShot (%v)", warmBoundedAvg, coldAvg)
	}
	if warmOneShotAvg >= coldAvg {
		t.Fatalf("warm PureOneShot (%v) was not faster than cold RunOneShot (%v)", warmOneShotAvg, coldAvg)
	}
}
