package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the process fake while exercising both of Claude's admission policies.
type strictClaudeTestBackend struct{ Backend }

func (strictClaudeTestBackend) strictSlotAdmission() bool {
	return ClaudeBackend{}.strictSlotAdmission()
}

func (strictClaudeTestBackend) slotTargetAuthPreflight(rec Record, slot, dir string) error {
	return ClaudeBackend{}.slotTargetAuthPreflight(rec, slot, dir)
}

func useStrictClaudeBackend(opts *Options) {
	reg := opts.Backends[BackendClaude]
	reg.Backend = strictClaudeTestBackend{reg.Backend}
	opts.Backends[BackendClaude] = reg
}

func claudeSlotPool(t *testing.T, r *Runner) (*EphemeralPool, *fakeEphemeralBackend) {
	t.Helper()
	backend := &fakeEphemeralBackend{}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendClaude: strictClaudeTestBackend{backend}},
		ScratchRoot: t.TempDir(), SweepInterval: -1,
		ActiveAccountSlotID: func(harness string) string {
			id, _ := r.opts.AccountSlots.ActiveSlotState(harness)
			return id
		},
		ResolveAccountSlot: r.ResolveEphemeralAccountSlot,
	})
	t.Cleanup(func() { _ = pool.Close() })
	return pool, backend
}

func TestEphemeralPoolClaudeSlotAdmission(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "environment-only")
	reg, named := compactionSlotRegistry(t, BackendClaude)
	r := &Runner{opts: Options{ExplicitHome: t.TempDir(), AccountSlots: reg, Backends: BuiltinBackendRegistrations()}}
	pool, backend := claudeSlotPool(t, r)
	call := func(slot string) error {
		_, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendClaude, AccountSlotID: slot, Mode: BoundedRotation}, Prompt: "work",
		})
		return err
	}
	for _, slot := range []string{"", " "} {
		if err := call(slot); err != nil {
			t.Fatal(err)
		}
	}
	if n := backend.startCount(); n != 1 {
		t.Fatalf("implicit launches = %d, want one warm process", n)
	}
	first := backend.specs[0]
	if first.AccountSlotID != wscred.DefaultAccountSlotID || first.AccountConfigDir != "" ||
		envValue(claudeWorkerEnv(first.Env), "CLAUDE_CODE_OAUTH_TOKEN") != "environment-only" {
		t.Fatal("implicit default lost the CLI credential environment")
	}
	if dir, err := r.ResolveEphemeralAccountSlot(BackendClaude, ""); err != nil || dir != "" {
		t.Fatalf("empty request with environment authentication = %q, %v", dir, err)
	}
	// A warm implicit process must never serve an explicit default request.
	if err := call("default"); !errors.Is(err, ErrEphemeralStartFailed) || !strings.Contains(err.Error(), claudeSlotUnauthenticated) {
		t.Fatalf("explicit default with no file = %v", err)
	}
	writeTestClaudeAuth(t, filepath.Join(r.opts.ExplicitHome, ".claude"), "valid")
	if err := call("default"); err != nil || backend.startCount() != 2 {
		t.Fatalf("authenticated explicit default starts = %d, err = %v", backend.startCount(), err)
	}
	if err := reg.SetActive(BackendClaude, "slot-next"); err != nil {
		t.Fatal(err)
	}
	writeExpiredClaudeAuth(t, named)
	if dir, err := r.ResolveEphemeralAccountSlot(BackendClaude, ""); err != nil || dir != "" {
		t.Fatalf("inherited default followed active slot: %q, %v", dir, err)
	}
	if err := call(""); !errors.Is(err, ErrEphemeralStartFailed) || !strings.Contains(err.Error(), claudeSlotUnauthenticated) {
		t.Fatalf("expired active slot = %v", err)
	}
	writeTestClaudeAuth(t, named, "restored")
	for _, slot := range []string{"", "slot-next"} {
		if err := call(slot); err != nil {
			t.Fatal(err)
		}
	}
	if backend.startCount() != 3 || backend.specs[2].AccountSlotID != "slot-next" || backend.specs[2].AccountConfigDir != named {
		t.Fatal("inherited and explicit named requests must share the admitted directory and process")
	}
}

func TestEphemeralPoolClaudeSlotOverride(t *testing.T) {
	reg, _ := compactionSlotRegistry(t, BackendClaude)
	r := &Runner{opts: Options{ExplicitHome: t.TempDir(), AccountSlots: reg, Backends: BuiltinBackendRegistrations(),
		SlotAuthPreflight: func(string, string) error { return os.ErrPermission },
	}}
	if _, err := r.ResolveEphemeralAccountSlot(BackendClaude, ""); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("empty resolver request bypassed override: %v", err)
	}
	pool, backend := claudeSlotPool(t, r)
	_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendClaude}, Prompt: "work"})
	if !errors.Is(err, os.ErrPermission) || backend.startCount() != 0 {
		t.Fatalf("implicit default bypassed override: starts=%d err=%v", backend.startCount(), err)
	}
}

func TestEphemeralPoolDefaultSlotKeys(t *testing.T) {
	pool := NewEphemeralPool(EphemeralPoolOptions{
		ActiveAccountSlotID: func(string) string { return wscred.DefaultAccountSlotID },
		ResolveAccountSlot:  func(string, string) (string, error) { return "", nil },
		SweepInterval:       -1,
	})
	defer pool.Close()
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC} {
		spec := AcquireSpec{Harness: harness}
		implicit := pool.resolveSlotKey(spec)
		spec.AccountSlotID = wscred.DefaultAccountSlotID
		explicit := pool.resolveSlotKey(spec)
		spec.implicitDefault = true
		pinned := pool.resolveSlotKey(spec)
		if implicit != pinned || (implicit != explicit) != (harness == BackendClaude) {
			t.Errorf("%s implicit=%+v pinned=%+v explicit=%+v", harness, implicit, pinned, explicit)
		}
	}
}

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
		states, err := filepath.Glob(filepath.Join(scratch, ephemeralNamespacePrefix+"*", "ws-ephemeral-state-*"))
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
	states, err := filepath.Glob(filepath.Join(scratch, ephemeralNamespacePrefix+"*", "ws-ephemeral-state-*"))
	if err != nil || len(states) != 0 {
		t.Fatalf("failed start left state dirs = %v, err %v", states, err)
	}
}
