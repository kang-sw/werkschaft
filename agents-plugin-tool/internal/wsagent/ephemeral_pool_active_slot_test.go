package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEphemeralPoolActiveAccountSlot(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(harness, func(t *testing.T) {
			var active atomic.Value
			active.Store("a")
			// Slot directories are native absolute paths; the launch env carries
			// them filepath.Clean-ed ("/slots/a" would become `\slots\a` on Windows).
			slots := t.TempDir()
			slotDir := func(slot string) string { return filepath.Join(slots, slot) }
			backend := &fakeEphemeralBackend{}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{harness: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
				ActiveAccountSlotID: func(string) string { return active.Load().(string) },
				ResolveAccountSlot:  func(_, slot string) (string, error) { return slotDir(slot), nil }})
			defer pool.Close()
			call := func(slot string) {
				t.Helper()
				_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: harness, AccountSlotID: slot, Mode: BoundedRotation}, Prompt: "test"})
				if err != nil {
					t.Fatal(err)
				}
			}
			call("")
			call(" ")
			call("a")
			if backend.startCount() != 1 {
				t.Fatal("implicit and explicit active slot did not share key")
			}
			if err := pool.Reset(context.Background(), AcquireSpec{Harness: harness, Mode: BoundedRotation}); err != nil {
				t.Fatal(err)
			}
			backend.mu.Lock()
			first := backend.procs[0]
			backend.mu.Unlock()
			first.mu.Lock()
			resets := first.resets
			first.mu.Unlock()
			if resets != 1 {
				t.Fatalf("slot-less reset count = %d", resets)
			}
			call("override")
			backend.mu.Lock()
			specs := append([]StartSpec(nil), backend.specs...)
			backend.mu.Unlock()
			for i, slot := range []string{"a", "override"} {
				spec := specs[i]
				if spec.AccountSlotID != slot || spec.AccountConfigDir != slotDir(slot) {
					t.Fatalf("wrong slot: %+v", spec)
				}
				var env []string
				switch harness {
				case BackendClaude:
					env = claudeApplyAccountConfigDir(claudeWorkerEnv(spec.Env), spec.AccountConfigDir)
				case BackendCodex:
					env = codexEnv(spec)
				case BackendAgy:
					if agySlotHome(spec) != spec.AccountConfigDir || spec.ephemeralStateDir == "" {
						t.Fatal("ephemeral AGY lost named auth or isolated state")
					}
					args := agyLaunchArgs(nil, spec)
					if !slices.Equal(args, []string{"acp", "--gemini-dir", spec.ephemeralStateDir}) {
						t.Fatalf("ephemeral args = %v", args)
					}
					if got := envValues(agyEnv(spec), agyFileTokenStorageEnv, false); !slices.Equal(got, []string{"1"}) {
						t.Fatalf("ephemeral token storage = %v", got)
					}
					continue
				}
				name := "CLAUDE_CONFIG_DIR"
				if harness == BackendCodex {
					name = "CODEX_HOME"
				}
				if got := envValues(env, name, false); !slices.Equal(got, []string{slotDir(slot)}) {
					t.Fatalf("slot environment %s = %v, want %q", name, got, slotDir(slot))
				}
			}
			active.Store("b")
			if pool.InvalidateHarness(harness) != 2 {
				t.Fatal("idle workers not evicted")
			}
			call("")
			entered := make(chan struct{})
			finish := make(chan struct{})
			done := make(chan struct{})
			backend.mu.Lock()
			proc := backend.procs[len(backend.procs)-1]
			backend.mu.Unlock()
			proc.mu.Lock()
			proc.onSend = func(p *fakeEphemeralProcess, _ string) { close(entered); <-finish; p.events <- Event{TurnEnd: true} }
			proc.mu.Unlock()
			go func() {
				defer close(done)
				_, _ = pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: harness, Mode: BoundedRotation}, Prompt: "busy"})
			}()
			wstestutil.WaitSignal(t, "busy turn entered", entered)
			active.Store("c")
			pool.InvalidateHarness(harness)
			close(finish)
			wstestutil.WaitSignal(t, "busy turn finished", done)
			proc.mu.Lock()
			closed := proc.closed
			proc.mu.Unlock()
			if !closed {
				t.Fatal("invalidated busy worker retained")
			}
			call("")
			backend.mu.Lock()
			last := backend.specs[len(backend.specs)-1]
			backend.mu.Unlock()
			if last.AccountSlotID != "c" {
				t.Fatal(last.AccountSlotID)
			}
		})
	}
}

// A slot directory reaches the harness env trimmed and filepath.Clean-ed, so
// the value is the native spelling on every OS.
func TestAccountConfigDirEnvIsNativeClean(t *testing.T) {
	t.Parallel()
	raw := filepath.Join(t.TempDir(), "slots") + "/./a/"
	want := []string{filepath.Clean(raw)}
	if got := envValues(claudeApplyAccountConfigDir(nil, " "+raw+" "), "CLAUDE_CONFIG_DIR", false); !slices.Equal(got, want) {
		t.Fatalf("CLAUDE_CONFIG_DIR = %v, want %v", got, want)
	}
	if got := envValues(codexEnv(StartSpec{AccountConfigDir: " " + raw + " "}), "CODEX_HOME", false); !slices.Equal(got, want) {
		t.Fatalf("CODEX_HOME = %v, want %v", got, want)
	}
}

// This pool integration uses the real AgyBackend.Start and a synthetic ACP
// executable that refuses session/new unless the isolated token and env arrive.
func TestEphemeralPoolAgyNamedSlotAuthAndCleanup(t *testing.T) {
	t.Parallel()
	home, files := agySlotFixture(t)
	script := writeFakeCLIScript(t, `
if [ "$1" != "acp" ] || [ "$2" != "--gemini-dir" ] || [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" != "1" ]; then exit 41; fi
state=$3
if [ "$(cat "$state/antigravity-cli/antigravity-oauth-token")" != "synthetic-slot-token" ]; then exit 42; fi
if [ -e "$state/antigravity-cli/brain" ] || [ -e "$state/config" ]; then exit 43; fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":"%s","result":{"protocolVersion":1}}
' "$id" ;;
    *'"method":"session/new"'*)
      mkdir -p "$state/antigravity-cli/brain/ephemeral"
      printf 'synthetic-refreshed-token' > "$state/antigravity-cli/antigravity-oauth-token"
      printf '{"jsonrpc":"2.0","id":"%s","result":{"sessionId":"ephemeral"}}
' "$id" ;;
    *'"method":"session/set_mode"'*) printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id" ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ephemeral","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"authenticated"}}}}
'
      printf '{"jsonrpc":"2.0","id":"%s","result":{"stopReason":"end_turn"}}
' "$id" ;;
  esac
done
`)
	scratch := t.TempDir()
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendAgy: AgyBackend{Command: script}},
		ScratchRoot: scratch, SweepInterval: -1,
		ActiveAccountSlotID: func(string) string { return "named" },
		ResolveAccountSlot: func(_, slot string) (string, error) {
			if slot != "named" {
				t.Errorf("resolved slot = %q", slot)
			}
			return home, nil
		},
	})
	t.Cleanup(func() { _ = pool.Close() })
	for _, cleanup := range []string{"invalidate", "close"} {
		reply, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendAgy, Mode: BoundedRotation}, Prompt: "test",
		})
		if err != nil || reply != "authenticated" {
			t.Fatalf("named call = (%q, %v)", reply, err)
		}
		states, err := filepath.Glob(filepath.Join(scratch, "ws-ephemeral-state-*"))
		if err != nil || len(states) != 1 {
			t.Fatalf("state dirs = %v, err %v", states, err)
		}
		if _, err := os.Stat(filepath.Join(states[0], "antigravity-cli", "brain", "ephemeral")); err != nil {
			t.Fatal(err)
		}
		checkAgySlotFixture(t, home, files)
		if cleanup == "invalidate" {
			if got := pool.InvalidateHarness(BackendAgy); got != 1 {
				t.Fatalf("evictions = %d", got)
			}
		} else if err := pool.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(states[0]); !os.IsNotExist(err) {
			t.Fatalf("state retained after %s: %v", cleanup, err)
		}
		checkAgySlotFixture(t, home, files)
	}
}

func TestEphemeralPoolAgyNamedSlotAuthFailureCleanup(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendAgy: AgyBackend{}},
		ScratchRoot: scratch, SweepInterval: -1,
		ActiveAccountSlotID: func(string) string { return "missing-auth" },
		ResolveAccountSlot:  func(_, _ string) (string, error) { return t.TempDir(), nil },
	})
	t.Cleanup(func() { _ = pool.Close() })
	_, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: AcquireSpec{Harness: BackendAgy, Mode: BoundedRotation}, Prompt: "test",
	})
	if err == nil || !strings.Contains(err.Error(), "read named account token") {
		t.Fatalf("error = %v", err)
	}
	states, err := filepath.Glob(filepath.Join(scratch, "ws-ephemeral-state-*"))
	if err != nil || len(states) != 0 {
		t.Fatalf("failed start left state dirs = %v, err %v", states, err)
	}
}
