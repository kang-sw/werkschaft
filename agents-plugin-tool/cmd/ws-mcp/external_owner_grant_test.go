package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// external_owner_grant_test.go drives an Owner-approved directory grant end
// to end through the daemon's real HTTP MCP surface: a hosted top-level
// explicit workdir-write lead calls agent.grant from ws/do for its child, the
// pending Owner card is answered on the runner, and both the lead's and the
// child's existing MCP sessions write, edit and run in the approved
// directory until the trusted revoke removes that reach again.

// ownerGrantDoAsync posts one ws/do call off the test goroutine, because an
// out-of-reach agent.grant (or a lead's outside write) blocks on a card.
// Cleanup cancels the request (which withdraws a still-pending card) and
// joins the goroutine.
func ownerGrantDoAsync(t *testing.T, c *externalWorkerMCPClient, key, code string) <-chan externalMCPToolReply {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.nextID.Add(1), "method": "tools/call",
		"params": map[string]any{"name": "do", "arguments": map[string]any{"session_key": key, "code": code}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done, out := make(chan struct{}), make(chan externalMCPToolReply, 1)
	go func() {
		defer close(done)
		out <- ownerGrantPost(ctx, c, payload)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "pending ws/do request ended", done)
	})
	return out
}

// ownerGrantPost is externalWorkerMCPClient.callTool without testing.T, so
// it may run on a helper goroutine; transport failures become RPCErr.
func ownerGrantPost(ctx context.Context, c *externalWorkerMCPClient, payload []byte) externalMCPToolReply {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, strings.NewReader(string(payload)))
	if err != nil {
		return externalMCPToolReply{IsError: true, RPCErr: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return externalMCPToolReply{IsError: true, RPCErr: err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		return externalMCPToolReply{IsError: true, RPCErr: fmt.Sprintf("status %d: %s %v", resp.StatusCode, raw, err)}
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
	if err := json.Unmarshal(raw, &env); err != nil {
		return externalMCPToolReply{IsError: true, RPCErr: fmt.Sprintf("unmarshal: %v: %s", err, raw)}
	}
	if env.Error != nil {
		return externalMCPToolReply{IsError: true, RPCErr: env.Error.Message}
	}
	var text strings.Builder
	for _, part := range env.Result.Content {
		text.WriteString(part.Text)
	}
	return externalMCPToolReply{Text: text.String(), IsError: env.Result.IsError}
}

// ownerGrantReply receives one finished async ws/do call (no other signal).
func ownerGrantReply(t *testing.T, out <-chan externalMCPToolReply) externalMCPToolReply {
	t.Helper()
	reply, _ := wstestutil.WaitSignalOr(t, "pending ws/do reply", nil, out)
	return reply
}

// ownerGrantCard waits for exactly one pending card with id prefix on lead:
// "grant-" for the Owner grant, "fswrite-" for the one-shot outside write.
func ownerGrantCard(t *testing.T, runner *wsagent.Runner, lead, prefix string) wsagent.ApprovalRequest {
	t.Helper()
	var cards []wsagent.ApprovalRequest
	wstestutil.Wait(t, prefix+" approval card", func() (bool, string) {
		st, err := runner.Get(lead)
		cards = cards[:0]
		for _, a := range st.Approvals {
			if strings.HasPrefix(a.ID, prefix) {
				cards = append(cards, a)
			}
		}
		return err == nil && len(cards) == 1, fmt.Sprintf("cards=%+v err=%v", cards, err)
	})
	return cards[0]
}

// TestExternalOwnerGrantLeadDoGrantWritesAndRevokes: a denied card mutates
// nothing; an allowed card gives the lead an Owner grant and the child its
// grant, and both unchanged MCP sessions ws/fs.write, ws/fs.edit and
// exec.shell in the approved directory; the trusted revoke removes the lead
// grant, cascades to the child and takes that reach away on the same sessions.
func TestExternalOwnerGrantLeadDoGrantWritesAndRevokes(t *testing.T) {
	backend := wsagent.BackendClaude
	fx := newExternalGrantFixture(t, backend, true, nil, true)
	lead, err := fx.runner.CreateLead(backend, fx.root, wsagent.LeadOptions{PermissionLevel: wsagent.PermissionWorkdirWrite})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.runner.Send(lead.ID, "start"); err != nil {
		t.Fatal(err)
	}
	leadSpec := fx.waitStart()
	wstestutil.Wait(t, "lead process installed", func() (bool, string) {
		st, err := fx.runner.Get(lead.ID)
		return err == nil && st.Process, fmt.Sprintf("state=%+v err=%v", st, err)
	})
	cfg := wsconfig.Options{ConfigHome: os.Getenv("WS_CONFIG_HOME"), CacheHome: os.Getenv("WS_CACHE_HOME")}
	spawned, err := fx.runner.AgentSpawn(wsagent.LeadCaller(lead.ID, fx.root, backend, cfg), wsagent.AgentSpawnRequest{
		Tier: backend + ".small", Prompt: "sandbox work", Authority: string(wsagent.PermissionWorkdirWrite),
	})
	if err != nil {
		t.Fatal(err)
	}
	childSpec := fx.waitStart()

	type session struct {
		name, key, token string
		client           *externalWorkerMCPClient
		hello            wsdashboard.ProxyHello
	}
	var sessions []*session
	for _, s := range []struct {
		name string
		spec wsagent.StartSpec
		env  string
	}{{"lead", leadSpec, wsagent.EnvHostedSessionKey}, {"child", childSpec, wsagent.EnvAgentSessionKey}} {
		hello, _, ok := fx.runner.ResolveMCPToken(s.spec.MCPSession.Token)
		if !ok || hello.FileWrites == nil {
			t.Fatalf("%s has no live MCP file binding", s.name)
		}
		key := hello.Env[s.env]
		if key == "" {
			key = s.spec.WSMCP.Env[s.env]
		}
		client := newExternalWorkerMCPClient(t, fx.mcpURL(), s.spec.MCPSession.Token)
		client.initialize()
		sessions = append(sessions, &session{name: s.name, key: key, token: s.spec.MCPSession.Token, client: client, hello: hello})
	}
	leadSession := sessions[0]

	outside := wstestutil.CanonicalTempDir(t)
	// work writes, edits and reads back a file in the approved directory
	// through ws/do on the session's own MCP connection.
	workCode := func(s *session) string {
		target := filepath.ToSlash(filepath.Join(outside, s.name+".txt"))
		return fmt.Sprintf(`ws.fs.write({path:%q,content:"hello %s"});
ws.fs.edit({path:%q,edits:[{oldText:"hello",newText:"bye"}]});
const r = ws.exec.shell({cmd:"cat %s.txt",cwd:%q});
return typeof r === "string" ? r : JSON.stringify(r);`, target, s.name, target, s.name, filepath.ToSlash(outside))
	}
	// work runs workCode on s. The child's calls go straight through; the
	// lead's raise one card (prefix) answered with allow: out of reach the
	// unchanged (2680)=a one-shot outside-write card (denied), in reach the
	// exec.shell card every lead exec.shell asks (allowed).
	work := func(s *session, prefix string, allow bool) externalMCPToolReply {
		t.Helper()
		if s != leadSession {
			return s.client.callTool("do", map[string]any{"session_key": s.key, "code": workCode(s)})
		}
		pending := ownerGrantDoAsync(t, s.client, s.key, workCode(s))
		card := ownerGrantCard(t, fx.runner, lead.ID, prefix)
		if _, err := fx.runner.AnswerApproval(lead.ID, card.ID, allow, ""); err != nil {
			t.Fatal(err)
		}
		return ownerGrantReply(t, pending)
	}
	assertNoReach := func(when string) {
		t.Helper()
		for _, s := range sessions {
			reply := work(s, "fswrite-", false)
			if !reply.IsError {
				t.Fatalf("%s: %s worked outside its reach: %+v", when, s.name, reply)
			}
			if _, err := os.Stat(filepath.Join(outside, s.name+".txt")); !os.IsNotExist(err) {
				t.Fatalf("%s: %s left a file outside its reach: %v", when, s.name, err)
			}
		}
	}
	grants := func(id string) []wsagent.AgentGrantView {
		st, err := fx.runner.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		return st.CapabilityGrants
	}
	grantCode := fmt.Sprintf(`return ws.agent.grant({address:%q,extra_paths:[{path:%q,access:"write"}],note:"sandbox"});`, spawned.Address, filepath.ToSlash(outside))
	childID := strings.TrimPrefix(spawned.Address, "id:")
	if wsagent.AgentAddress(childID) != spawned.Address {
		t.Fatalf("unexpected child address %q", spawned.Address)
	}

	assertNoReach("before any grant")

	denied := ownerGrantDoAsync(t, leadSession.client, leadSession.key, grantCode)
	card := ownerGrantCard(t, fx.runner, lead.ID, "grant-")
	if _, err := fx.runner.AnswerApproval(lead.ID, card.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if reply := ownerGrantReply(t, denied); !reply.IsError || !strings.Contains(reply.Text+reply.RPCErr, "denied") {
		t.Fatalf("denied agent.grant = %+v", reply)
	}
	if g := grants(lead.ID); len(g) != 0 {
		t.Fatalf("deny mutated the lead: %+v", g)
	}
	if g := grants(childID); len(g) != 0 {
		t.Fatalf("deny mutated the child: %+v", g)
	}
	assertNoReach("after deny")

	allowed := ownerGrantDoAsync(t, leadSession.client, leadSession.key, grantCode)
	card = ownerGrantCard(t, fx.runner, lead.ID, "grant-")
	var input struct {
		Child       string   `json:"child"`
		Directories []string `json:"directories"`
	}
	if err := json.Unmarshal(card.Input, &input); err != nil || input.Child != spawned.Address || len(input.Directories) != 1 || input.Directories[0] != outside {
		t.Fatalf("card input %s (%v), want child %s and directory %s", card.Input, err, spawned.Address, outside)
	}
	if _, err := fx.runner.AnswerApproval(lead.ID, card.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if reply := ownerGrantReply(t, allowed); reply.IsError {
		t.Fatalf("allowed agent.grant = %+v", reply)
	}
	leadGrants := grants(lead.ID)
	if len(leadGrants) != 1 || leadGrants[0].By != "owner" || len(leadGrants[0].Paths) != 1 ||
		leadGrants[0].Paths[0].Path != outside || leadGrants[0].Paths[0].Access != wsagent.GrantAccessWrite {
		t.Fatalf("lead grants = %+v", leadGrants)
	}
	if g := grants(childID); len(g) != 1 || g[0].By != wsagent.AgentAddress(lead.ID) || len(g[0].Paths) != 1 || g[0].Paths[0].Path != outside {
		t.Fatalf("child grants = %+v", g)
	}

	for _, s := range sessions {
		reply := work(s, "exec-", true)
		if reply.IsError || !strings.Contains(reply.Text, "bye "+s.name) {
			t.Fatalf("%s granted work = %+v", s.name, reply)
		}
		if data, err := os.ReadFile(filepath.Join(outside, s.name+".txt")); err != nil || string(data) != "bye "+s.name {
			t.Fatalf("%s file = %q, %v", s.name, data, err)
		}
		hello, _, ok := fx.runner.ResolveMCPToken(s.token)
		if !ok || hello.FileWrites != s.hello.FileWrites {
			t.Fatalf("%s live MCP binding changed across the grant", s.name)
		}
		if err := os.Remove(filepath.Join(outside, s.name+".txt")); err != nil {
			t.Fatal(err)
		}
	}

	st, err := fx.runner.RevokeOwnerGrant(lead.ID, leadGrants[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.CapabilityGrants) != 0 {
		t.Fatalf("revoked lead grants = %+v", st.CapabilityGrants)
	}
	wstestutil.Wait(t, "child grant cascaded away", func() (bool, string) {
		g := grants(childID)
		return len(g) == 0, fmt.Sprintf("child grants=%+v", g)
	})
	assertNoReach("after revoke")
	for _, s := range sessions {
		if hello, _, ok := fx.runner.ResolveMCPToken(s.token); !ok || hello.FileWrites != s.hello.FileWrites {
			t.Fatalf("%s live MCP binding changed across the revoke", s.name)
		}
	}
	if got := fx.daemon.ProxySessions(); got != len(sessions) {
		t.Fatalf("proxy sessions = %d, want %d unchanged connections", got, len(sessions))
	}
}
