package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// recycleFakeAgents is a minimal mcp.AgentHost stub: mcpOptions only needs
// its non-nil presence to decide the legacy Agents grant.
type recycleFakeAgents struct{}

func (recycleFakeAgents) AgentSpawn(wsagent.AgentCaller, wsagent.AgentSpawnRequest) (wsagent.AgentSpawnResult, error) {
	return wsagent.AgentSpawnResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentSpawnPlaybook(wsagent.AgentCaller, wsagent.AgentPlaybookSpawnRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	return wsagent.AgentSpawnResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentSpawnBatch(wsagent.AgentCaller, wsagent.AgentBatchRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	return wsagent.AgentBatchResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentCollectionRelease(wsagent.AgentCaller, string) error {
	return errors.New("stub")
}
func (recycleFakeAgents) AgentInterrupt(wsagent.AgentCaller, string) (wsagent.AgentInterruptResult, error) {
	return wsagent.AgentInterruptResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentGrant(context.Context, wsagent.AgentCaller, wsagent.AgentGrantRequest) (wsagent.AgentGrantResult, error) {
	return wsagent.AgentGrantResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentRevoke(wsagent.AgentCaller, wsagent.AgentRevokeRequest) (wsagent.AgentRevokeResult, error) {
	return wsagent.AgentRevokeResult{}, errors.New("stub")
}
func (recycleFakeAgents) AgentList(wsagent.AgentCaller) []wsagent.AgentChild { return nil }
func (recycleFakeAgents) AgentTiers(wsagent.AgentCaller) (wsagent.AgentTiers, error) {
	return wsagent.AgentTiers{}, errors.New("stub")
}
func (recycleFakeAgents) Deliver(string, wsagent.Delivery) (wsagent.State, error) {
	return wsagent.State{}, errors.New("stub")
}
func (recycleFakeAgents) Watch(func(wsagent.State)) func() { return func() {} }
func (recycleFakeAgents) Lineage(string) (wsagent.State, error) {
	return wsagent.State{}, errors.New("stub")
}
func (recycleFakeAgents) Children(wsagent.ParentRef) []wsagent.State { return nil }
func (recycleFakeAgents) Transcript(string) ([]wslive.RingRecord, error) {
	return nil, errors.New("stub")
}

// recycleCmdBinding flips admission and the current forwarding credential
// atomically, standing in for a parked/reactivated runner entry.
type recycleCmdBinding struct {
	active   atomic.Bool
	credsOK  atomic.Bool
	token    atomic.Value // string
	endpoint string
}

func (b *recycleCmdBinding) binding() *wsdashboard.WorkerMCPBinding {
	return &wsdashboard.WorkerMCPBinding{
		Admit: func(conv string) func() {
			if !b.active.Load() || conv != "conv-1" {
				return nil
			}
			return func() {}
		},
		Credentials: func(conv string) (string, string, bool) {
			if !b.active.Load() || !b.credsOK.Load() || conv != "conv-1" {
				return "", "", false
			}
			token, _ := b.token.Load().(string)
			return token, b.endpoint, token != ""
		},
	}
}

type recycleCmdReply struct {
	text   string
	isErr  bool
	rpcErr string
}

func callRecycleCmdTool(t *testing.T, s *mcp.Server, id int, name string, args map[string]any) recycleCmdReply {
	t.Helper()
	params := map[string]any{"name": name, "arguments": args}
	if name == "fs.write" {
		params["_meta"] = map[string]string{mcpframe.ToolCallIDMeta: "recycle-cmd-write"}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	line := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + string(rawParams) + `}` + "\n")
	var out bytes.Buffer
	if err := s.ServeStdio(context.Background(), bytes.NewReader(line), &out); err != nil {
		t.Fatalf("ServeStdio(%s): %v", name, err)
	}
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &env); err != nil {
		t.Fatalf("unmarshal %s reply %q: %v", name, out.String(), err)
	}
	var text strings.Builder
	for _, part := range env.Result.Content {
		text.WriteString(part.Text)
	}
	reply := recycleCmdReply{text: text.String(), isErr: env.Result.IsError}
	if env.Error != nil {
		reply.rpcErr = env.Error.Message
		reply.isErr = true
	}
	return reply
}

// TestWorkerMCPRecycleMcpOptionsCachedServer builds the server exactly as
// the daemon does (proxyHost.mcpOptions) and proves one cached server
// rotates its forwarding credential per call, fails closed with no
// EnvPiToken snapshot to fall back on, and refuses every tool class with
// zero side effects while parked.
func TestWorkerMCPRecycleMcpOptionsCachedServer(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var auths []string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/by-token/list") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"conversations": []any{}})
	}))
	t.Cleanup(daemon.Close)
	hits := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), auths...)
	}

	host := &proxyHost{agents: recycleFakeAgents{}, logw: io.Discard}
	root := wstestutil.CanonicalTempDir(t)
	b := &recycleCmdBinding{endpoint: daemon.URL}
	b.active.Store(true)
	b.credsOK.Store(true)
	b.token.Store("cap-1")
	var recorded atomic.Int32
	fw := &wsfs.FileWriteSession{
		Root:      root,
		Authority: wsfs.AuthorityWorkdirWrite,
		Record: func(context.Context, wsfs.FileCall) error {
			recorded.Add(1)
			return nil
		},
	}
	binding := b.binding()
	// The b0a80a72 shape: a forwarding-bound hello whose Env snapshot has
	// NO EnvPiToken at all must still build a forwarding server.
	hello := wsdashboard.ProxyHello{
		Protocol:     wsdashboard.ProxyProtocol,
		Mode:         wsdashboard.ProxyModeMCP,
		Cwd:          root,
		ProjectRoot:  root,
		Env:          map[string]string{},
		Conversation: "conv-1",
		WorkerMCP:    binding,
		ExecCutover:  wsagent.BackendWerk,
		FileWrites:   fw,
	}
	opts := host.mcpOptions(hello)
	if opts.WorkerMCP != binding {
		t.Fatal("mcpOptions did not carry the exact WorkerMCP binding pointer")
	}
	if opts.Conversation != "conv-1" {
		t.Fatalf("mcpOptions Conversation = %q, want conv-1", opts.Conversation)
	}
	if opts.Agents != nil {
		t.Fatal("forwarding-bound server without EnvPiToken received the lead Agents handle")
	}
	// Contrast: an unbound legacy hello still receives the lead handle.
	legacy := hello
	legacy.WorkerMCP = nil
	legacy.Conversation = ""
	if got := host.mcpOptions(legacy).Agents; got == nil {
		t.Fatal("legacy unbound hello lost the lead Agents handle")
	}

	server := mcp.NewServerWithOptions(opts)
	t.Cleanup(func() { server.Close() })
	write := func(name string) recycleCmdReply {
		return callRecycleCmdTool(t, server, 1, "fs.write", map[string]any{"path": filepath.Join(root, name), "content": "x"})
	}
	login := callRecycleCmdTool(t, server, 9, "ferrule", map[string]any{"root": root})
	if login.isErr {
		t.Fatalf("ferrule login refused: %+v", login)
	}
	sessionKey := ""
	for _, line := range strings.Split(login.text, "\n") {
		if strings.HasPrefix(line, "session_key:") {
			sessionKey = strings.TrimSpace(strings.TrimPrefix(line, "session_key:"))
		}
	}
	if sessionKey == "" {
		t.Fatalf("ferrule reply carries no session_key: %+v", login)
	}
	piList := func() recycleCmdReply {
		return callRecycleCmdTool(t, server, 2, "pi.list", map[string]any{"session_key": sessionKey})
	}

	if reply := write("active.txt"); reply.isErr {
		t.Fatalf("active fs.write refused: %+v", reply)
	}
	if recorded.Load() != 1 {
		t.Fatalf("fs.write recorder = %d, want 1", recorded.Load())
	}
	if reply := piList(); reply.isErr {
		t.Fatalf("active pi.list refused: %+v", reply)
	}
	b.token.Store("cap-2")
	if reply := piList(); reply.isErr {
		t.Fatalf("rotated pi.list refused: %+v", reply)
	}
	if got := hits(); len(got) != 2 || got[0] != "Bearer cap-1" || got[1] != "Bearer cap-2" {
		t.Fatalf("forwarded Authorization sequence = %v, want [cap-1 cap-2] on the same server", got)
	}

	// Parked: local and forwarded calls refuse before any side effect.
	b.active.Store(false)
	recordedBefore, hitsBefore := recorded.Load(), len(hits())
	if reply := write("parked.txt"); !reply.isErr || !strings.Contains(reply.text+reply.rpcErr, "session parked") {
		t.Fatalf("parked fs.write = %+v, want parked refusal", reply)
	}
	if reply := piList(); !reply.isErr || !strings.Contains(reply.text+reply.rpcErr, "session parked") {
		t.Fatalf("parked pi.list = %+v, want parked refusal", reply)
	}
	if reply := callRecycleCmdTool(t, server, 3, "runtime.read", map[string]any{}); !reply.isErr || !strings.Contains(reply.text+reply.rpcErr, "session parked") {
		t.Fatalf("parked runtime.read = %+v, want parked refusal", reply)
	}
	if recorded.Load() != recordedBefore || len(hits()) != hitsBefore {
		t.Fatalf("parked calls had side effects (record %d->%d, hits %d->%d)", recordedBefore, recorded.Load(), hitsBefore, len(hits()))
	}
	if _, err := os.Stat(filepath.Join(root, "parked.txt")); !os.IsNotExist(err) {
		t.Fatal("parked fs.write left a file behind")
	}

	// Admitted but credentialless: fails closed, never the env snapshot
	// (which here holds no token at all).
	b.active.Store(true)
	b.credsOK.Store(false)
	if reply := piList(); !reply.isErr || !strings.Contains(reply.text+reply.rpcErr, "credentials unavailable") {
		t.Fatalf("credentialless pi.list = %+v, want credentials-unavailable refusal", reply)
	}
	if len(hits()) != hitsBefore {
		t.Fatalf("credentialless pi.list reached the daemon: %v", hits())
	}
	b.credsOK.Store(true)
	if reply := piList(); reply.isErr {
		t.Fatalf("restored pi.list refused: %+v", reply)
	}
	if got := hits(); got[len(got)-1] != "Bearer cap-2" {
		t.Fatalf("restored Authorization sequence = %v, want last Bearer cap-2", got)
	}
}

// TestWorkerMCPRecycleLiveGrantRevokeSameSession reuses the real external
// worker fixture: one persistent HTTP MCP session observes live command
// and file-path grants appear and disappear without reconnecting.
func TestWorkerMCPRecycleLiveGrantRevokeSameSession(t *testing.T) {
	probeCmd := grantableProbeCommand(t)
	outside, readExe, readArgs, _, readWant := outsideReadProbe(t)

	fx := newExternalGrantFixture(t, wsagent.BackendClaude, true, nil)
	spawned, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
		Tier:      wsagent.BackendClaude + ".small",
		Prompt:    "recycle grant probe",
		Authority: string(wsagent.PermissionReadOnly),
	})
	if err != nil {
		t.Fatalf("AgentSpawn: %v", err)
	}
	spec := fx.waitStart()
	if spec.MCPSession == nil || spec.MCPSession.Token == "" {
		t.Fatalf("worker missing MCPSession: %+v", spec.MCPSession)
	}
	workerKey := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
	if workerKey == "" {
		t.Fatal("worker missing WS_MCP_AGENT_SESSION_KEY")
	}
	client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
	client.initialize()

	runProbe := func() externalMCPToolReply {
		return client.callTool("exec.run", map[string]any{"session_key": workerKey, "exe": probeCmd})
	}
	if reply := runProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("ungranted command = %+v, want denial", reply)
	}
	cmdGrant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
		Address: spawned.Address, ExtraCommands: []string{probeCmd}, Note: "recycle live command probe",
	})
	if err != nil {
		t.Fatalf("AgentGrant(extra_commands): %v", err)
	}
	if reply := runProbe(); reply.IsError || !strings.Contains(reply.Text, "status: exited 0") {
		t.Fatalf("granted command on same session = %+v, want success", reply)
	}
	if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{Address: spawned.Address, GrantID: cmdGrant.Grant.ID}); err != nil {
		t.Fatalf("AgentRevoke(command grant): %v", err)
	}
	if reply := runProbe(); !reply.IsError || !strings.Contains(reply.Text, "not an allowed read command") {
		t.Fatalf("revoked command on same session = %+v, want denial", reply)
	}

	runOutside := func() externalMCPToolReply {
		return client.callTool("exec.run", map[string]any{
			"session_key": workerKey, "exe": readExe, "args": readArgs, "cwd": outside,
		})
	}
	if reply := runOutside(); !reply.IsError {
		t.Fatalf("ungranted outside read unexpectedly succeeded: %+v", reply)
	}
	pathGrant, err := fx.runner.AgentGrant(context.Background(), fx.parent, wsagent.AgentGrantRequest{
		Address:    spawned.Address,
		ExtraPaths: []wsagent.GrantPath{{Path: outside, Access: wsagent.GrantAccessRead}},
		Note:       "recycle live path probe",
	})
	if err != nil {
		t.Fatalf("AgentGrant(extra_paths): %v", err)
	}
	if reply := runOutside(); reply.IsError || !strings.Contains(reply.Text, readWant) {
		t.Fatalf("granted outside read on same session = %+v, want %q", reply, readWant)
	}
	if _, err := fx.runner.AgentRevoke(fx.parent, wsagent.AgentRevokeRequest{Address: spawned.Address, GrantID: pathGrant.Grant.ID}); err != nil {
		t.Fatalf("AgentRevoke(path grant): %v", err)
	}
	if reply := runOutside(); !reply.IsError {
		t.Fatalf("revoked outside read on same session unexpectedly succeeded: %+v", reply)
	}
}
