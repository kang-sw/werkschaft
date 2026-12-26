package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type piFallbackSource struct{ key string }

func (s piFallbackSource) Credential(_ context.Context, req wscred.Request) (wscred.Credential, error) {
	if req.Provider != wscred.ProviderOpenRouter || s.key == "" {
		return wscred.Credential{}, wscred.ErrNotConfigured
	}
	return wscred.Credential{Provider: req.Provider, Secret: wscred.NewSecret(s.key)}, nil
}

func TestPiRPCFallbackOpenFrameAndLaunchIsolation(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	home := t.TempDir()
	spec := StartSpec{Ephemeral: true, AccountConfigDir: home, Env: []string{"PATH=/native/bin"}}
	b := PiRPCBackend{Command: fakeHarness("pi"), credentials: piFallbackSource{"fallback-sentinel"}}
	var profile string
	for _, key := range []string{"", "fallback-sentinel", "rotated-sentinel"} {
		b.credentials = piFallbackSource{key}
		frame, err := pirpcOpenLineWithMetadata(spec, home, nil, b.openRouterFallbackSecret(ctx))
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(frame, &data); err != nil {
			t.Fatal(err)
		}
		got, present := data["openRouterFallbackKey"]
		if key == "" && present || key != "" && got != key {
			t.Fatal("incorrect private fallback field")
		}
		cmd, err := b.launchCommand(ctx, spec, home)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range append(cmd.Env, cmd.Args...) {
			if strings.Contains(value, "sentinel") || strings.Contains(value, "--api-key") {
				t.Fatal("fallback leaked to process metadata")
			}
		}
		next := pirpcShardProfile(shardRoleWorker, cmd, home)
		if profile != "" && profile != next {
			t.Fatal("fallback changed shard profile")
		}
		if pirpcShardProfile(shardRoleLead, cmd, home) == next {
			t.Fatal("lead and worker shared a profile for equal argv and environment")
		}
		profile = next
	}
}

func TestPiRPCFallbackSlotPreflight(t *testing.T) {
	for _, auth := range []string{"missing", "{}", `{"anthropic":{"type":"api_key","key":"native"}}`} {
		t.Run(auth, func(t *testing.T) {
			home := t.TempDir()
			if auth != "missing" {
				if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(auth), 0600); err != nil {
					t.Fatal(err)
				}
			}
			b := PiRPCBackend{credentials: piFallbackSource{"shared-key"}}
			if err := b.slotAuthPreflight(home); err != nil {
				t.Fatal(err)
			}
			for _, provider := range []string{"openrouter", "openai", "anthropic"} {
				err := b.slotTargetAuthPreflight(Record{Provider: provider}, "", home)
				want := provider == "openrouter" || provider == "anthropic" && auth != "missing" && auth != "{}"
				if (err == nil) != want {
					t.Fatalf("provider %s: err=%v want success=%v", provider, err, want)
				}
			}
			if err := b.slotTargetAuthPreflight(Record{Model: "openrouter/vendor/model"}, "", home); err != nil {
				t.Fatal(err)
			}
			if auth != "missing" && auth != "{}" {
				return
			}
			if err := (PiRPCBackend{}).slotAuthPreflight(home); err == nil {
				t.Fatal("native-only preflight accepted empty auth")
			}
		})
	}
}

func TestPiRPCFallbackRedactsMappedAndExitDiagnostics(t *testing.T) {
	const key = `secret-with-quote"and-slash\sentinel`
	encoded, _ := json.Marshal(key)
	line := []byte(`{"type":"response","id":"req","command":"get_state","success":false,"error":` + string(encoded) + `}`)
	m := newPiRPCMapper("session", "", true)
	m.fallbackKey = key
	p := newStreamProcess(m, pirpcProtocol{})
	p.waiters["req"] = make(chan controlAnswer, 1)
	p.feed(line, 0, false)
	reply := <-p.waiters["req"]
	if strings.Contains(reply.err, key) || !strings.Contains(reply.err, "[REDACTED]") {
		t.Fatalf("unredacted mapped diagnostic: %q", reply.err)
	}
	p.child = &piFallbackChild{}
	_, _ = p.stderr.Write([]byte("diagnostic " + key))
	p.finish(errors.New("exit " + key))
	ev := <-p.events
	if ev.Fatal == nil || strings.Contains(ev.Fatal.Error(), key) || !strings.Contains(ev.Fatal.Error(), "[REDACTED]") {
		t.Fatalf("unredacted exit: %v", ev.Fatal)
	}
	_, adapter := m.newAudit("audit")
	if a := adapter.(*pirpcAudit); len(a.secrets) != 1 || a.secrets[0] != key {
		t.Fatal("audit fallback redaction not installed")
	}
}

type piFallbackChild struct{}

func (*piFallbackChild) name() string         { return "pi" }
func (*piFallbackChild) write([]byte) error   { return nil }
func (*piFallbackChild) kill()                {}
func (*piFallbackChild) stop(<-chan struct{}) {}

// Probe errors can originate from older or faulty hosts. Scrub them again in
// Go even though the bundled host already scrubs every private channel.
func TestPiRPCFallbackProbeRedactsHostError(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pirpcStandinLogEnv, filepath.Join(t.TempDir(), "probe.jsonl"))
	const key = "fallback-probe-secret"
	t.Setenv(pirpcStandinModelsErrEnv, "provider rejected "+key)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	_, _, err = probePiRPCChoices(ctx, wspiruntime.RuntimeStatus{BinaryPath: exe}, t.TempDir(), wscred.NewSecret(key))
	if err == nil || strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("probe error=%v", err)
	}
}
