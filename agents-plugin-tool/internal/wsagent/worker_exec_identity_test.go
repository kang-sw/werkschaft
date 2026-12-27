package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// workerIdentityNames are the variables that make a nested ws-mcp a worker's.
var workerIdentityNames = []string{EnvPiToken, EnvPiEndpoint, EnvAgentSessionKey, wsharnessenv.WorkerMarker}

// inheritedWorkerIdentity is what a daemon or launcher started from another
// worker's exec job would carry. Every value is synthetic.
func inheritedWorkerIdentity() map[string]string {
	return map[string]string{
		EnvPiToken: "inherited-token", EnvPiEndpoint: "http://127.0.0.1:1",
		EnvAgentSessionKey: "inherited-key", wsharnessenv.WorkerMarker: "inherited-marker",
	}
}

func withWorkerIdentity(env []string) []string {
	out := append([]string(nil), env...)
	for name, value := range inheritedWorkerIdentity() {
		out = append(out, name+"="+value)
	}
	return out
}

// seedWorkerIdentity puts another worker's identity in the daemon's own
// environment and in its ws-mcp command.
func seedWorkerIdentity(opts *Options) {
	environ, command := opts.environ, opts.WSMCP
	opts.environ = func() []string { return withWorkerIdentity(environ()) }
	opts.WSMCP = func(root string) (MCPCommand, error) {
		cmd, err := command(root)
		env := maps.Clone(cmd.Env)
		if env == nil {
			env = map[string]string{}
		}
		maps.Copy(env, inheritedWorkerIdentity())
		cmd.Env = env
		return cmd, err
	}
}

// checkWorkerIdentity checks a harness process's environment: the marker only
// when dedicated, and never a credential. Failures name variables, not values.
func checkWorkerIdentity(t *testing.T, env map[string]string, dedicated bool) {
	t.Helper()
	if len(env) == 0 {
		t.Fatal("no harness environment recorded")
	}
	for _, name := range workerIdentityNames {
		value, set := env[name]
		if name == wsharnessenv.WorkerMarker && dedicated {
			if value != "1" {
				t.Errorf("dedicated worker harness: %s set=%v, want 1", name, set)
			}
		} else if set {
			t.Errorf("harness environment holds %s", name)
		}
	}
}

// TestWorkerExecMarkerRealLaunch starts each backend's real child without a
// holder: a dedicated worker is marked, a pool slot is not.
func TestWorkerExecMarkerRealLaunch(t *testing.T) {
	t.Parallel()
	for name, backend := range map[string]func(string) Backend{
		BackendClaude: func(exe string) Backend { return ClaudeBackend{Command: exe} },
		BackendCodex:  func(exe string) Backend { return CodexBackend{Command: exe} },
		BackendAgy:    func(exe string) Backend { return AgyBackend{Command: exe} },
		BackendPiRPC:  func(exe string) Backend { return PiRPCBackend{Command: exe} },
	} {
		for kind, ephemeral := range map[string]bool{"dedicated": false, "ephemeral": true} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				exe, out, outEnv := standin(t)
				spec := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
				spec.Root, spec.Dir = t.TempDir(), t.TempDir()
				if name != BackendAgy { // agy reads a named account's token file
					spec.AccountConfigDir = t.TempDir()
				}
				spec.PermissionLevel = PermissionReadOnly
				spec.Ephemeral = ephemeral
				if ephemeral {
					spec.ephemeralStateDir = t.TempDir()
				}
				spec.MCPSession = &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "tok"}
				spec.Env = withWorkerIdentity([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), outEnv, standinVersionEnv + "=" + codexWorkerSupportedVersion})

				// The stand-in never answers a handshake, so cancel once it has
				// recorded its environment.
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan struct{})
				go func() {
					defer close(done)
					proc, err := backend(exe).Start(ctx, spec)
					if err != nil && ctx.Err() == nil {
						t.Errorf("Start: %v", err)
					}
					if proc != nil {
						<-ctx.Done()
						_ = proc.Close()
					}
				}()
				t.Cleanup(func() { cancel(); <-done })
				checkWorkerIdentity(t, workerEnvMap(waitStandinEnv(t, out)), !ephemeral)
			})
		}
	}
}

// TestWorkerExecOneShotUnmarked: a one-shot child serves no worker, so it
// gets neither the marker nor an inherited identity.
func TestWorkerExecOneShotUnmarked(t *testing.T) {
	for _, name := range []string{BackendClaude, BackendPiRPC} {
		t.Run(name, func(t *testing.T) {
			exe, out, _ := standin(t)
			t.Setenv(standinOutEnv, out)
			t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
			for key, value := range inheritedWorkerIdentity() {
				t.Setenv(key, value)
			}
			reg := BuiltinBackendRegistrations()[name]
			if name == BackendClaude {
				reg.Backend = ClaudeBackend{Command: exe}
			} else {
				reg.Backend = PiRPCBackend{Command: exe}
			}
			if _, err := runOneShot(context.Background(), reg, name, "", "", "ping"); err != nil {
				t.Fatal(err)
			}
			checkWorkerIdentity(t, workerEnvMap(waitStandinEnv(t, out)), false)
		})
	}
}

// spawnIdentityWorker spawns a worker of backend and returns its holder.
func spawnIdentityWorker(t *testing.T, h *leadHarness, backend string) string {
	t.Helper()
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "synthetic-model", backend, "low"); err != nil {
		t.Fatal(err)
	}
	caller := verifiedLeadCaller(leadParent.ReplyID, h.root, backend, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: backend + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	return h.holder(agentID(res.Address))
}

// TestWorkerExecMarkerHeldLaunch spawns workers through the runner with
// sharing off: each gets a harness of its own under a holder.
func TestWorkerExecMarkerHeldLaunch(t *testing.T) {
	t.Parallel()
	t.Run(BackendClaude, func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		seedWorkerIdentity(&h.opts)
		h.startAt("http://127.0.0.1:1")
		checkWorkerIdentity(t, h.holders.spawned(spawnIdentityWorker(t, h, BackendClaude)).Env, true)
	})
	t.Run(BackendCodex, func(t *testing.T) {
		t.Parallel()
		h, _ := newCodexLeadHarness(t)
		reg := h.opts.Backends[BackendCodex]
		reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, true
		reg.WorkerProfile = AgentWorkerProfile(BackendCodex)
		h.opts.Backends[BackendCodex] = reg
		seedWorkerIdentity(&h.opts)
		h.startAt(codexSyntheticEndpoint)
		checkWorkerIdentity(t, h.holders.spawned(spawnIdentityWorker(t, h, BackendCodex)).Env, true)
	})
	t.Run(BackendAgy, func(t *testing.T) {
		t.Parallel()
		h, _, host, _ := newAgyShardHarness(t, false, seedWorkerIdentity)
		_, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		if len(host.launches()) != 0 {
			t.Fatal("the worker shared a host")
		}
		checkWorkerIdentity(t, host.spawned(holder).Env, true)
	})
}

// environSwitch adds a worker identity to the daemon's environment once on is
// set, so one runner launches both before and after.
func environSwitch(opts *Options, on *atomic.Bool) {
	environ := opts.environ
	opts.environ = func() []string {
		if on.Load() {
			return withWorkerIdentity(environ())
		}
		return environ()
	}
}

// checkRoleSplit checks two leads and two workers, the second of each launched
// by a daemon carrying a worker identity: each role shares one shard key, the
// roles never do, and the launch environment is the same within a role.
func checkRoleSplit(t *testing.T, host *shardFakeHolders, leads, workers [2]string) {
	t.Helper()
	var keys []wsholder.ShardKey
	for _, holders := range [][2]string{leads, workers} {
		first, ok := host.shardKeyFor(holders[0])
		second, ok2 := host.shardKeyFor(holders[1])
		if !ok || !ok2 || holders[0] == holders[1] || first != second {
			t.Fatalf("conversations of one role do not share a host: %v %v", ok, ok2)
		}
		if !maps.Equal(host.spawned(holders[0]).Env, host.spawned(holders[1]).Env) {
			t.Error("an inherited worker identity changed a shared launch environment")
		}
		keys = append(keys, first)
	}
	if keys[0].Profile == keys[1].Profile {
		t.Fatal("lead and worker share a shard pool")
	}
}

// checkNoSessionCredential fails if env holds a session or capability token.
func checkNoSessionCredential(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{EnvMCPSessionToken, EnvPiToken, EnvAgentSessionKey, wsharnessenv.WorkerToken} {
		if _, set := env[name]; set {
			t.Errorf("shared host environment holds %s", name)
		}
	}
}

// TestWorkerExecSharedHostRoleSplit: each shared host runs leads and workers
// in separate shards, and only the worker shard is marked. Pi takes its role
// as a host argument and sets the marker itself after its own scrub.
func TestWorkerExecSharedHostRoleSplit(t *testing.T) {
	t.Run(BackendCodex, func(t *testing.T) {
		f := newCodexShardHarness(t)
		f.runner.Close()
		var on atomic.Bool
		environSwitch(&f.opts, &on)
		f.startRunner()
		var leads, workers [2]string
		for i := range leads {
			on.Store(i == 1)
			leads[i] = f.startLead("slot-a").HolderID
			workers[i] = f.startWorker().HolderID
		}
		checkRoleSplit(t, f.host, leads, workers)
		for i := range leads {
			checkWorkerIdentity(t, f.host.spawned(leads[i]).Env, false)
			checkWorkerIdentity(t, f.host.spawned(workers[i]).Env, true)
			checkNoSessionCredential(t, f.host.spawned(leads[i]).Env)
			checkNoSessionCredential(t, f.host.spawned(workers[i]).Env)
		}
	})
	t.Run(BackendAgy, func(t *testing.T) {
		var on atomic.Bool
		h, acp, host, _ := newAgyShardHarness(t, true, func(opts *Options) { environSwitch(opts, &on) })
		var leads, workers [2]string
		for i := range leads {
			on.Store(i == 1)
			lead := h.lead(BackendAgy, LeadOptions{}).ID
			acp.replyID = lead
			h.send(lead, "lead work")
			leads[i] = h.holder(lead)
			_, workers[i] = spawnAgyShardWorker(t, h, leadParent.ReplyID)
		}
		checkRoleSplit(t, host, leads, workers)
		for i := range leads {
			checkWorkerIdentity(t, host.spawned(leads[i]).Env, false)
			checkWorkerIdentity(t, host.spawned(workers[i]).Env, true)
			checkNoSessionCredential(t, host.spawned(leads[i]).Env)
			checkNoSessionCredential(t, host.spawned(workers[i]).Env)
		}
	})
	t.Run(BackendPiRPC, func(t *testing.T) {
		var on atomic.Bool
		h, pi := newPiRPCFixture(t, nil)
		environSwitch(&h.opts, &on)
		answerPiOpen(h, pi)
		h.start()
		var leads, workers [2]string
		for i := range leads {
			on.Store(i == 1)
			lead := h.lead(BackendPiRPC, LeadOptions{}).ID
			h.send(lead, "lead work")
			leads[i] = h.holder(lead)
			workers[i] = spawnIdentityWorker(t, h, BackendPiRPC)
		}
		checkRoleSplit(t, pi.shardFakeHolders, leads, workers)
		for role, holders := range map[string][2]string{shardRoleLead: leads, shardRoleWorker: workers} {
			for _, holder := range holders {
				spec := pi.spawned(holder)
				if i := slices.Index(spec.Argv, "--mux"); i < 0 || i+1 >= len(spec.Argv) || spec.Argv[i+1] != role {
					t.Errorf("%s shard does not pass --mux %s", role, role)
				}
				for name := range spec.Env {
					if strings.HasPrefix(strings.ToUpper(name), "WS_MCP_") {
						t.Errorf("%s shard spawn environment holds %s", role, name)
					}
				}
			}
		}
	})
}

// answerPiOpen answers the requests a Pi session makes before its first turn.
func answerPiOpen(h *leadHarness, pi *piFixtureHolders) {
	data := map[string]string{
		"get_state":                     `{"sessionId":"pi-synthetic","wsManagedCompaction":%t,"autoCompactionEnabled":false,"isStreaming":false,"isCompacting":false}`,
		"get_available_models":          `{"models":[]}`,
		"get_available_thinking_levels": `{"levels":["low","high"]}`,
		"get_session_stats":             `{"sessionId":"pi-synthetic","tokens":{"total":1},"cost":0}`,
		"prompt":                        `{}`,
	}
	h.holders.onInput = func(id string, input []byte, _ bool) {
		for _, line := range strings.Split(strings.TrimSpace(string(input)), "\n") {
			var req struct{ ID, Type string }
			if json.Unmarshal([]byte(line), &req) != nil || data[req.Type] == "" {
				continue
			}
			body := data[req.Type]
			if req.Type == "get_state" { // confirm the compaction policy the open asked for
				body = fmt.Sprintf(body, pi.managedCompaction(id))
			}
			h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"`+req.Type+`","success":true,"data":`+body+`}`)
		}
	}
}

// TestWorkerExecLeadMCPEnvBlank: a lead launched by a daemon that inherited a
// worker identity hands none of it to its harness, and blanks each name in its
// ws-mcp environment so the lead keeps its runner.
func TestWorkerExecLeadMCPEnvBlank(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(*testing.T) (*leadHarness, func(string)){
		BackendClaude: func(t *testing.T) (*leadHarness, func(string)) {
			return newLeadHarness(t), nil
		},
		BackendCodex: func(t *testing.T) (*leadHarness, func(string)) {
			h, _ := newCodexLeadHarness(t)
			h.endpoint = codexSyntheticEndpoint
			return h, nil
		},
		BackendAgy: func(t *testing.T) (*leadHarness, func(string)) {
			h, f := newAgyLeadHarness(t)
			return h, func(id string) { f.replyID = id }
		},
		BackendPiRPC: func(t *testing.T) (*leadHarness, func(string)) {
			h, pi := newPiRPCFixture(t, nil)
			answerPiOpen(h, pi)
			return h, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, created := start(t)
			seedWorkerIdentity(&h.opts)
			if h.endpoint == "" {
				h.endpoint = "http://127.0.0.1:1"
			}
			h.start()
			id := h.lead(name, LeadOptions{}).ID
			if created != nil {
				created(id)
			}
			h.send(id, "work")
			checkWorkerIdentity(t, h.holders.spawned(h.holder(id)).Env, false)
			hello, _, ok := h.runner.ResolveMCPToken(h.record(id).MCPToken)
			if !ok {
				t.Fatal("the lead's MCP connection did not resolve")
			}
			for _, name := range workerIdentityNames {
				if value, set := hello.Env[name]; !set || value != "" {
					t.Errorf("lead ws-mcp environment: %s set=%v blank=%v, want set and blank", name, set, value == "")
				}
			}
		})
	}
}
