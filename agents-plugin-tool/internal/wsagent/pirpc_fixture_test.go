package wsagent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

// The Go fixtures consume open separately, before recording ordinary RPCs.
// Retain only known flags. Prompts, session paths and MCP details are private.
type piFixtureOpen struct {
	Type, Cwd, AgentDir string
	Args                []string
	WSManagedCompaction bool
	ModelMetadata       *piModelMetadata
	MCP                 *struct{ URL, Token string }
}

func (o piFixtureOpen) valid(home string) bool {
	if o.Type != "open" || !filepath.IsAbs(o.Cwd) || !filepath.IsAbs(o.AgentDir) || o.AgentDir != home ||
		len(o.Args) < 2 || o.Args[0] != "--mode" || o.Args[1] != "rpc" {
		return false
	}
	if slices.Contains(o.Args, "--no-session") {
		return o.MCP == nil && slices.Contains(o.Args, "-nbt") && !slices.Contains(o.Args, "-e") &&
			!slices.Contains(o.Args, "--session") && !slices.Contains(o.Args, "--session-dir")
	}
	return o.MCP != nil && o.MCP.URL != "" && o.MCP.Token != "" &&
		slices.Contains(o.Args, "builtin:mcp") && slices.Contains(o.Args, "builtin:ws-bridge")
}

func (o piFixtureOpen) flags() []string {
	var flags []string
	for _, arg := range o.Args {
		switch arg {
		case "--no-session", "-nbt", "-ne", "--exclude-tools", "bash", "--session", "--session-dir":
			flags = append(flags, arg)
		}
	}
	return flags
}

// A probe or print call already closed stdin. Block on a private pipe until
// the parent kills the subprocess, independently of the host scheduler.
func piFixtureHang() {
	r, w, err := os.Pipe()
	if err != nil {
		os.Exit(2)
	}
	defer w.Close()
	defer r.Close()
	_, _ = io.Copy(io.Discard, r)
}

func piFixtureEnv() []string {
	var env []string
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		key := strings.ToUpper(name)
		// The dedicated-worker marker is the one ws launcher name a child may hold.
		if strings.HasPrefix(key, "WS_MCP_") && pair != wsharnessenv.WorkerMarker+"=1" || strings.HasPrefix(key, "WS_HOSTED_SESSION") ||
			key == "PI_OFFLINE" || key == "NODE_OPTIONS" || key == "ELECTRON_RUN_AS_NODE" ||
			key == "PI_SECRET_FLAG" || strings.Contains(pair, "must-not-leak") {
			os.Exit(2)
		}
		switch key {
		case "PI_CODING_AGENT_DIR", "PI_SKIP_VERSION_CHECK", "PI_TELEMETRY":
			env = append(env, pair)
		case "ANTHROPIC_API_KEY":
			if pair == "ANTHROPIC_API_KEY=kept-for-provider-auth" {
				env = append(env, pair)
			}
		}
	}
	return env
}

// Accept the test binary as a direct host or as an injected manager's
// executable for an extracted entry. Never run the JavaScript.
func piFixtureArgs(mode string) []string {
	args := os.Args[1:]
	if len(args) > 0 && filepath.IsAbs(args[0]) && filepath.Base(args[0]) == "pi-mux-host.mjs" {
		args = args[1:]
	}
	if len(args) == 0 || args[0] != mode {
		os.Exit(2)
	}
	return args
}

// The generic holder records every input. Consume the private first write
// here so neither its request history nor onInput can expose an open.
type piFixtureHolders struct {
	*shardFakeHolders
	mu     sync.Mutex
	opened map[string]piFixtureSession
}

func (f *piFixtureHolders) managedCompaction(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened[id].managed
}

type piFixtureSession struct {
	metadata *piModelMetadata
	managed  bool
	flags    []string
	auth     [sha256.Size]byte
}

func (f *piFixtureHolders) Input(id string, data []byte, eof bool) error {
	if len(data) == 0 {
		return f.fakeHolders.Input(id, data, eof)
	}
	f.mu.Lock()
	_, ready := f.opened[id]
	f.mu.Unlock()
	var req struct{ Type string }
	if json.Unmarshal(data, &req) != nil || req.Type == "" || (req.Type == "open") == ready {
		return errors.New("unexpected Pi frame order")
	}
	if ready {
		return f.fakeHolders.Input(id, data, eof)
	}
	spawn := f.spawned(id)
	key, shared := f.shardKeyFor(id)
	var open piFixtureOpen
	if json.Unmarshal(data, &open) != nil || !open.valid(spawn.Env["PI_CODING_AGENT_DIR"]) || open.MCP == nil ||
		!shared || key.Harness != BackendPiRPC || key.Profile == "" ||
		!slices.Equal(spawn.Argv, []string{fakeHarness("pi"), "--mux", shardRoleLead}) &&
			!slices.Equal(spawn.Argv, []string{fakeHarness("pi"), "--mux", shardRoleWorker}) ||
		!filepath.IsAbs(spawn.Cwd) || spawn.Cwd == open.Cwd || len(spawn.Input) != 0 {
		return errors.New("invalid Pi shard launch or private open")
	}
	for name, value := range spawn.Env {
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "WS_HOSTED_SESSION") || strings.HasPrefix(name, "WS_MCP_") ||
			name == "PI_OFFLINE" || strings.Contains(value, open.MCP.Token) || strings.Contains(value, open.MCP.URL) {
			return errors.New("private Pi session data in shard environment")
		}
	}
	f.mu.Lock()
	f.opened[id] = piFixtureSession{metadata: open.ModelMetadata, managed: open.WSManagedCompaction, flags: open.flags(), auth: piFixtureAuth(open.MCP.URL, open.MCP.Token)}
	f.mu.Unlock()
	return nil
}

func piFixtureAuth(url, token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(url + "\x00" + token))
}

func (f *piFixtureHolders) sessionFlags(t *testing.T, id string, record Record) []string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	got, ok := f.opened[id]
	if !ok || got.auth != piFixtureAuth(record.MCPURL, record.MCPToken) {
		t.Fatal("private Pi credentials differ from the holder recovery record")
	}
	return got.flags
}

func newPiRPCFixture(t *testing.T, mgr *wspiruntime.Manager) (*leadHarness, *piFixtureHolders) {
	t.Helper()
	h := newLeadHarness(t)
	f := &piFixtureHolders{shardFakeHolders: newShardFakeHolders(t), opened: make(map[string]piFixtureSession)}
	h.holders, h.opts.Holders = f.fakeHolders, f
	h.opts.ExplicitHome = t.TempDir()
	h.opts.PiRuntime = mgr
	reg := BuiltinBackendRegistrations()[BackendPiRPC]
	reg.Backend = PiRPCBackend{Command: fakeHarness("pi")}
	h.opts.Backends[BackendPiRPC] = reg
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}
	h.endpoint = "http://127.0.0.1:1"
	return h, f
}
