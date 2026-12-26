package wsagent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// The live capability token of a worker stays in the daemon's memory and the
// worker's hello. What the daemon persists, in the record and in the holder's
// metadata, is an association nonce that never authenticates. Every credential
// here is synthetic or drawn for the test, and no failure message prints one.

const (
	capabilityEndpoint  = "http://127.0.0.1:1"
	syntheticPlaintext  = "synthetic-v0562-plaintext-capability"
	unissuedCapability  = "worker MCP rejoin: no capability token issued"
	restoredCapability  = "worker MCP rejoin: restored"
	refusedWorkerListOp = "list"
)

var capabilityBackends = []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC}

// failingDraw is a random source whose fail-th draw fails.
type failingDraw struct {
	mu   sync.Mutex
	n    int
	fail int
}

func (d *failingDraw) Read(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.n++; d.n == d.fail {
		return 0, errors.New("synthetic random source failure")
	}
	return rand.Read(p)
}

// startDrawing starts h's next runner with its secrets drawn from random (nil
// is the system source).
func startDrawing(h *leadHarness, random io.Reader) {
	h.t.Helper()
	h.runner = NewRunner(h.opts)
	h.runner.random = random
	h.runner.SetEndpoint(capabilityEndpoint)
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	h.t.Cleanup(h.runner.Close)
}

func capabilityHarness(t *testing.T, backend string) *leadHarness {
	t.Helper()
	if backend != BackendPiRPC {
		h, _ := newWorkerRecoveryHarness(t, backend)
		return h
	}
	h, pi := newPiRPCFixture(t, nil)
	answerPiOpen(h, pi)
	h.opts.ChildMail = h.recordChildMail(&reports{})
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", backend, "low"); err != nil {
		t.Fatal(err)
	}
	return h
}

// restartCapability closes the daemon, applies edit to what it left behind,
// and rejoins the worker under a new daemon.
func restartCapability(t *testing.T, h *leadHarness, id string, random io.Reader, edit func(*Record, *holderSession)) Record {
	t.Helper()
	rec := h.record(id)
	h.runner.Close()
	h.holders.restart()
	if edit != nil {
		meta, _ := heldSession(t, h, rec.HolderID)
		edit(&rec, &meta)
		raw, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		h.holders.set(func() { h.holders.holders[rec.HolderID].session = raw })
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
	}
	startDrawing(h, random)
	wait(t, "holder scan after restart", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, id, "the rejoined worker's replay")
	if got := h.record(id); got.HolderID != rec.HolderID || got.HostPID != rec.HostPID {
		t.Fatalf("rejoin kept holder=%v pid=%v, want both", got.HolderID == rec.HolderID, got.HostPID == rec.HostPID)
	}
	return h.record(id)
}

// heldSession is the metadata the daemon gave the holder, and the holder's
// child PID.
func heldSession(t *testing.T, h *leadHarness, holder string) (holderSession, int) {
	t.Helper()
	var raw []byte
	var pid int
	h.holders.set(func() { raw, pid = h.holders.holders[holder].session, h.holders.holders[holder].pid })
	var meta holderSession
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta, pid
}

// storedJSON is the conversation's record exactly as the daemon serialized it.
func storedJSON(t *testing.T, h *leadHarness, id string) []byte {
	t.Helper()
	if h.runner.meta != nil {
		snap, err := h.runner.meta.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if stored, ok := snap.Records[id]; ok {
			return stored.JSON
		}
	}
	return readEventually(t, "read the stored record", func() ([]byte, error) {
		return readRecordFile(wsdashboard.SessionDir(h.dir, id))
	})
}

// requireNoLiveSecret refuses any of secrets in the stored record or in the
// metadata of its holder.
func requireNoLiveSecret(t *testing.T, h *leadHarness, id, when string, secrets ...string) {
	t.Helper()
	stored := string(storedJSON(t, h, id))
	if holder := h.record(id).HolderID; holder != "" {
		h.holders.set(func() { stored += string(h.holders.holders[holder].session) })
	}
	for i, secret := range secrets {
		if secret == "" {
			t.Fatalf("%s: live secret #%d is empty", when, i)
		}
		if strings.Contains(stored, secret) {
			t.Fatalf("%s: the persisted state holds live secret #%d", when, i)
		}
	}
}

// requireAssociation checks that rec saves one nonce in both legacy fields and
// its holder the nonce's hash, and returns the nonce.
func requireAssociation(t *testing.T, h *leadHarness, rec Record) string {
	t.Helper()
	meta, _ := heldSession(t, h, rec.HolderID)
	if rec.Capability == "" || rec.MCPEnv[EnvPiToken] != rec.Capability || meta.Capability != capabilityHash(rec.Capability) {
		t.Fatalf("saved association=%v same in mcp_env=%v hash in holder=%v, want all",
			rec.Capability != "", rec.MCPEnv[EnvPiToken] == rec.Capability, meta.Capability == capabilityHash(rec.Capability))
	}
	return rec.Capability
}

func listStatus(t *testing.T, h *leadHarness, token string) int {
	t.Helper()
	code, _ := (&harness{t: t, runner: h.runner}).tokenCall(token, "agent.list", nil)
	return code
}

// requireLiveWorker checks the worker's live binding: its hello forwards with
// the token bound now, under the saved allowlist, and none of stale does.
func requireLiveWorker(t *testing.T, h *leadHarness, id string, stale map[string]string) string {
	t.Helper()
	rec, token := h.record(id), boundCapability(h.runner, id)
	hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
	if token == "" || !ok || hello.Env[EnvPiToken] != token || hello.Env[EnvPiEndpoint] != capabilityEndpoint {
		t.Fatalf("bound token=%v hello=%v with it=%v endpoint=%q", token != "", ok, hello.Env[EnvPiToken] == token, hello.Env[EnvPiEndpoint])
	}
	if hello.WorkerMCP != nil && hello.WorkerMCP.Credentials != nil {
		if got, endpoint, ok := hello.WorkerMCP.Credentials(id); !ok || got != token || endpoint != capabilityEndpoint {
			t.Fatalf("binding credentials ok=%v bound token=%v endpoint=%q", ok, got == token, endpoint)
		}
	}
	if code := listStatus(t, h, token); code != http.StatusOK {
		t.Fatalf("agent.list with the live token = %d", code)
	}
	code, body := (&harness{t: t, runner: h.runner}).tokenCall(token, refusedWorkerListOp, nil)
	requireRefused(t, code, body, refusedWorkerListOp, "pi.list")
	if _, allowlist, err := h.runner.tokenHolder(token); err != nil || allowlist == "" || allowlist != rec.MCPEnv[EnvAllowedTools] {
		t.Fatalf("bound allowlist = %q err=%v, want the saved %q", allowlist, err, rec.MCPEnv[EnvAllowedTools])
	}
	for name, value := range stale {
		if value == token {
			t.Fatalf("the live token is the %s", name)
		}
		if code := listStatus(t, h, value); code != http.StatusUnauthorized {
			t.Fatalf("agent.list with the %s = %d, want 401", name, code)
		}
	}
	return token
}

// requireUnissued checks a rejoined worker that got no token: nothing is
// bound, its ws route waits for a restart, and none of stale authenticates.
func requireUnissued(t *testing.T, h *leadHarness, id string, stale map[string]string) {
	t.Helper()
	c := h.runner.conv(id)
	var mcpStale bool
	c.do(func() { mcpStale = c.mcpStale })
	_, _, resolves := h.runner.ResolveMCPToken(h.record(id).MCPToken)
	logged := strings.Contains(h.log.String(), unissuedCapability)
	if bound := boundCapability(h.runner, id) != ""; bound || !mcpStale || resolves || !logged {
		t.Fatalf("bound=%v stale=%v resolves=%v logged=%v, want only stale and logged", bound, mcpStale, resolves, logged)
	}
	for name, value := range stale {
		if code := listStatus(t, h, value); code != http.StatusUnauthorized {
			t.Fatalf("agent.list with the %s = %d, want 401", name, code)
		}
	}
}

func TestWorkerCapabilityStartAndRejoin(t *testing.T) {
	t.Parallel()
	for _, backend := range capabilityBackends {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			h := capabilityHarness(t, backend)
			startDrawing(h, nil)
			id, _ := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			nonce := requireAssociation(t, h, h.record(id))
			first := boundCapability(h.runner, id)
			requireNoLiveSecret(t, h, id, "start", first)

			rec := restartCapability(t, h, id, nil, nil)
			if requireAssociation(t, h, rec) != nonce {
				t.Fatal("rejoin replaced the association")
			}
			second := requireLiveWorker(t, h, id, map[string]string{"association": nonce, "previous token": first})
			requireNoLiveSecret(t, h, id, "rejoin", first, second)

			restartCapability(t, h, id, nil, nil)
			third := requireLiveWorker(t, h, id, map[string]string{"association": nonce, "first token": first, "second token": second})
			requireNoLiveSecret(t, h, id, "second rejoin", first, second, third)
		})
	}
}

func TestWorkerCapabilityParkedRecord(t *testing.T) {
	t.Parallel()
	h, _, shardHost, _ := newRecycleAgyHarness(t, true)
	id, _ := recycleSpawnCompletedWorker(t, h, shardHost)
	nonce := h.record(id).Capability
	_, first, _ := recycleParkViaIdleStop(t, h, id)
	requireNoLiveSecret(t, h, id, "park", first)
	if code := listStatus(t, h, nonce); code != http.StatusUnauthorized {
		t.Fatalf("agent.list with the parked association = %d, want 401", code)
	}
	recycleRestart(t, h, id)
	second := boundCapability(h.runner, id)
	if second == first {
		t.Fatal("the restart after a park kept the old token")
	}
	requireNoLiveSecret(t, h, id, "restart after park", first, second)
}

// startSpyBackend fails every Start after noting the token it was given.
type startSpyBackend struct {
	Backend
	token *atomic.Value
}

func (b startSpyBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.token.Store(spec.WSMCP.Env[EnvPiToken])
	return nil, errors.New("synthetic start failure")
}

func TestWorkerCapabilityFailedStart(t *testing.T) {
	t.Parallel()
	h := capabilityHarness(t, BackendClaude)
	spy := startSpyBackend{Backend: h.opts.Backends[BackendClaude].Backend, token: &atomic.Value{}}
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = spy
	h.opts.Backends[BackendClaude] = reg
	startDrawing(h, nil)
	res, err := h.runner.AgentSpawn(LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config), AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	eventually(t, "the failed start settled", func() bool {
		rec := h.record(id)
		return rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnFailed
	})
	h.quiesce(id)
	token, _ := spy.token.Load().(string)
	requireNoLiveSecret(t, h, id, "failed start", token)
	if rec := h.record(id); rec.Capability != "" || rec.MCPEnv != nil || rec.MCPToken != "" || boundCapability(h.runner, id) != "" {
		t.Fatalf("failed start kept association=%v mcp_env=%v bearer=%v bound=%v",
			rec.Capability != "", rec.MCPEnv != nil, rec.MCPToken != "", boundCapability(h.runner, id) != "")
	}
	if code := listStatus(t, h, token); code != http.StatusUnauthorized {
		t.Fatalf("agent.list with the failed start's token = %d, want 401", code)
	}
}

// A start whose nonce or token draw fails runs without a token and saves no
// half of the pair. That worker still rejoins with its other ws tools.
func TestWorkerCapabilityStartDrawFailure(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]int{"nonce": 1, "token": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := capabilityHarness(t, BackendClaude)
			startDrawing(h, &failingDraw{fail: fail})
			id, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
			requireTokenless := func(when string) {
				t.Helper()
				rec := h.record(id)
				meta, _ := heldSession(t, h, rec.HolderID)
				if rec.Capability != "" || rec.MCPEnv == nil || rec.MCPEnv[EnvPiToken] != "" || meta.Capability != "" || boundCapability(h.runner, id) != "" {
					t.Fatalf("%s: association=%v mcp_env=%v with token=%v holder hash=%v bound=%v, want only mcp_env", when, rec.Capability != "",
						rec.MCPEnv != nil, rec.MCPEnv[EnvPiToken] != "", meta.Capability != "", boundCapability(h.runner, id) != "")
				}
			}
			requireTokenless("start")
			rec := restartCapability(t, h, id, nil, nil)
			requireTokenless("rejoin")
			hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
			if !ok || hello.Env[EnvPiToken] != "" || !strings.Contains(h.log.String(), restoredCapability) {
				t.Fatalf("tokenless rejoin resolves=%v with token=%v", ok, hello.Env[EnvPiToken] != "")
			}
		})
	}
}

func TestWorkerCapabilityRejoinDrawFailure(t *testing.T) {
	t.Parallel()
	for _, backend := range capabilityBackends {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			h := capabilityHarness(t, backend)
			startDrawing(h, nil)
			id, _ := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			nonce, first := h.record(id).Capability, boundCapability(h.runner, id)
			restartCapability(t, h, id, &failingDraw{fail: 1}, nil)
			requireUnissued(t, h, id, map[string]string{"association": nonce, "previous token": first})
			requireNoLiveSecret(t, h, id, "failed rejoin draw", first)
		})
	}
}

// A record without an association never falls back to the value its mcp_env
// still names.
func TestWorkerCapabilityEnvValueAlone(t *testing.T) {
	t.Parallel()
	h := capabilityHarness(t, BackendClaude)
	startDrawing(h, nil)
	id, _ := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	restartCapability(t, h, id, nil, func(rec *Record, meta *holderSession) {
		rec.Capability, rec.MCPEnv[EnvPiToken], meta.Capability = "", syntheticPlaintext, ""
	})
	requireUnissued(t, h, id, map[string]string{"saved environment value": syntheticPlaintext})
}

// v0562Record and v0562Session are the persisted fields v0.56.2 reads to
// recover a worker, under the names it reads them by.
type v0562Record struct {
	Backend    string            `json:"backend"`
	ReplyID    string            `json:"reply_id"`
	Root       string            `json:"root"`
	Cwd        string            `json:"cwd"`
	HostPID    int               `json:"host_pid"`
	Capability string            `json:"capability_secret"`
	MCPEnv     map[string]string `json:"mcp_env"`
}

type v0562Session struct {
	Kind       string `json:"kind"`
	Backend    string `json:"backend"`
	ReplyID    string `json:"reply_id"`
	Cwd        string `json:"cwd"`
	Capability string `json:"capability"`
}

func v0562Hash(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// v0562Owns is v0.56.2's workerHolderMatches.
func v0562Owns(rec v0562Record, meta v0562Session, pid int) bool {
	dir := rec.Cwd
	if dir == "" {
		dir = rec.Root
	}
	return meta.Kind == "agent-worker" && meta.Backend == rec.Backend && meta.ReplyID == rec.ReplyID && meta.Cwd == dir &&
		meta.Capability == v0562Hash(rec.Capability) && rec.HostPID > 0 && pid == rec.HostPID
}

// v0562Restore is v0.56.2's restoreToken: it registers the saved value itself.
func v0562Restore(rec v0562Record) map[string]workerToken {
	if rec.Capability == "" {
		return nil
	}
	return map[string]workerToken{rec.Capability: {rec.ReplyID, rec.MCPEnv[EnvAllowedTools]}}
}

// v0562Forward is v0.56.2's workerForward over the saved environment, which
// that version handed to the rejoined worker unchanged.
func v0562Forward(rec v0562Record) (token, endpoint string, ok bool) {
	token = strings.TrimSpace(rec.MCPEnv["WS_MCP_PI_TOKEN"])
	endpoint = strings.TrimRight(strings.TrimSpace(rec.MCPEnv["WS_MCP_PI_ENDPOINT"]), "/")
	return token, endpoint, token != "" && endpoint != ""
}

// A downgrade to v0.56.2 still owns the worker, and its forwarding still
// authenticates: both legacy fields hold the one value it registers.
func TestWorkerCapabilityDowngradeSkew(t *testing.T) {
	t.Parallel()
	for _, backend := range capabilityBackends {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			h := capabilityHarness(t, backend)
			startDrawing(h, nil)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			restartCapability(t, h, id, nil, nil)
			live := boundCapability(h.runner, id)

			var rec v0562Record
			if err := json.Unmarshal(storedJSON(t, h, id), &rec); err != nil {
				t.Fatal(err)
			}
			var raw []byte
			var pid int
			h.holders.set(func() { raw, pid = h.holders.holders[holder].session, h.holders.holders[holder].pid })
			var meta v0562Session
			if err := json.Unmarshal(raw, &meta); err != nil {
				t.Fatal(err)
			}
			foreign := meta
			foreign.Capability = v0562Hash(syntheticPlaintext)
			if !v0562Owns(rec, meta, pid) || v0562Owns(rec, foreign, pid) || v0562Owns(rec, meta, pid+1) {
				t.Fatal("v0.56.2 ownership no longer tells this worker's holder from a foreign one")
			}
			token, endpoint, ok := v0562Forward(rec)
			bound, known := v0562Restore(rec)[token]
			if !ok || !known || bound.id != id || endpoint != capabilityEndpoint ||
				bound.allowedTools == "" || bound.allowedTools != h.record(id).MCPEnv[EnvAllowedTools] {
				t.Fatalf("v0.56.2 forwarding ok=%v registered=%v this worker=%v endpoint=%q allowlist=%q", ok, known, bound.id == id, endpoint, bound.allowedTools)
			}
			if token == live {
				t.Fatal("the downgrade read this daemon's live token from the record")
			}
		})
	}
}

// An upgrade from v0.56.2 finds the plaintext token in both fields and its
// hash in the holder. It keeps the worker and stops honouring that token.
func TestWorkerCapabilityUpgradeSkew(t *testing.T) {
	t.Parallel()
	for _, backend := range capabilityBackends {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			h := capabilityHarness(t, backend)
			startDrawing(h, nil)
			id, _ := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			restartCapability(t, h, id, nil, func(rec *Record, meta *holderSession) {
				rec.Capability, rec.MCPEnv[EnvPiToken] = syntheticPlaintext, syntheticPlaintext
				meta.Capability = v0562Hash(syntheticPlaintext)
			})
			live := requireLiveWorker(t, h, id, map[string]string{"v0.56.2 token": syntheticPlaintext})
			requireNoLiveSecret(t, h, id, "upgrade", live)
		})
	}
}
