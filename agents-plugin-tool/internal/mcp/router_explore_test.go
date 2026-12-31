package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const routerReadTools = "code.symbols,fs.glob,fs.grep,fs.list,fs.read,git.diff,git.log,git.status,tickets.query,transcript.read,transcript.search"

type routerTestBinding struct {
	stubCallerBinding
	*fakeTranscriptHost
	childKey, leadID, root string
	retired                bool
}

func (b *routerTestBinding) IsRouterExplore(id string) bool {
	return !b.retired && id == wsmailbox.ReplyID(b.childKey)
}
func (b *routerTestBinding) RouterExploreActive(id, key string) bool {
	return b.IsRouterExplore(id) && key == b.childKey
}
func (b *routerTestBinding) RouterExploreRoot(id, key string) (string, bool) {
	return b.root, b.RouterExploreActive(id, key)
}
func (b *routerTestBinding) TranscriptResolveTargetFor(_ context.Context, id, key, target string) (string, error) {
	if !b.RouterExploreActive(id, key) || target != "id:"+b.leadID {
		return "", wsdashboard.ErrTranscriptNotOwned
	}
	return b.leadID, nil
}

func routerTestServer(t *testing.T, f *hostedKeyFixture, b *routerTestBinding, h wsdashboard.ProxyHello) *Server {
	t.Helper()
	env := os.Environ()
	for k, v := range h.Env {
		env = append(env, k+"="+v)
	}
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Env: env, Harness: h.Harness, Conversation: h.Conversation,
		RouterExplore: h.RouterExplore, CallerBinding: b, RecordReader: f.records, Transcript: b,
		ExecCutover: h.ExecCutover, NativeReadsRemoved: h.NativeReadsRemoved,
	})
	t.Cleanup(s.Close)
	return s
}

func TestRouterExploreToolSurface(t *testing.T) {
	for _, mode := range []string{"worker", "hosted", "code"} {
		t.Run(mode, func(t *testing.T) {
			f := newHostedKeyFixture(t)
			b := &routerTestBinding{stubCallerBinding: stubCallerBinding{backend: wsagent.BackendClaude}, fakeTranscriptHost: newFakeTranscriptHost(), childKey: f.child, leadID: wsmailbox.ReplyID(f.hosted), root: f.root}
			h := wsdashboard.ProxyHello{Conversation: wsmailbox.ReplyID(f.child), Harness: wsagent.BackendClaude, ExecCutover: wsagent.BackendClaude, RouterExplore: true, Env: map[string]string{
				wsagent.EnvAgentSessionKey: f.child, wsagent.EnvAllowedTools: routerReadTools,
				wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
			}}
			switch mode {
			case "hosted":
				delete(h.Env, wsagent.EnvAgentSessionKey)
				h.Env[envHostedSession], h.Env[envHostedSessionKey] = "1", f.child
			case "code":
				// Force the code-mode filter to run even though the production narrow
				// allowlist would bypass it. A wider inherited allowlist cannot grant tools.
				base := NewServer(f.root, "test")
				t.Cleanup(base.Close)
				enableCatalogMode(t, base, f.hosted)
				h.Env[wsagent.EnvAllowedTools] = routerReadTools + ",do,call,mailbox.send,fs.write,exec.run,agent.spawn"
			}
			s := routerTestServer(t, f, b, h)
			if mode == "code" && (!s.codeModeEnabled() || s.codeModeBypassConnection()) {
				t.Fatal("code mode filtering did not run")
			}
			if names := sortedCatalogNames(listToolNames(t, s)); !slices.Equal(names, strings.Split(routerReadTools, ",")) {
				t.Fatalf("tools/list = %v", names)
			}
			if err := os.WriteFile(filepath.Join(f.root, "evidence.txt"), []byte("source evidence"), 0600); err != nil {
				t.Fatal(err)
			}
			if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": "evidence.txt"}); failed || !strings.Contains(text, "source evidence") {
				t.Fatalf("read: %s", text)
			}
			if text, failed := rigStudioCallTool(t, s, "git.status", map[string]any{}); failed {
				t.Fatalf("git.status: %s", text)
			}
			target := "id:" + b.leadID
			if text, failed := callTranscript(t, s, "transcript.search", map[string]any{"target": target, "query": "needle"}); failed || !strings.Contains(text, "needle found") {
				t.Fatalf("search: %s", text)
			}
			if text, failed := callTranscript(t, s, "transcript.read", map[string]any{"target": target, "source": "ring"}); failed || !strings.Contains(text, "verbatim body") {
				t.Fatalf("read: %s", text)
			}
			if b.lastSearch.CallerReplyID != h.Conversation || b.lastRead.CallerReplyID != h.Conversation || b.lastSearch.CallerWSKey != f.child || b.lastRead.CallerWSKey != f.child || b.lastSearch.TargetReplyID != b.leadID || b.lastRead.TargetReplyID != b.leadID {
				t.Fatal("lost authenticated caller or resolved target")
			}
			if text, failed := callTranscript(t, s, "transcript.read", map[string]any{"target": target, "source": "ring", "session_key": f.hosted}); !failed || !strings.Contains(text, transcriptNotOwnedRefusal("transcript.read")) {
				t.Fatal("accepted or disclosed substituted session key")
			}
			for _, name := range []string{"exec.run", "exec.shell", "fs.write", "fs.edit", "git.commit", "agent.spawn", "agent.grant", "mailbox.send", "mailbox.recv", "whiteboard.update", "call", "do"} {
				args := map[string]any{"path": "evidence.txt", "content": "unexpected", "to": target}
				if text, failed := rigStudioCallTool(t, s, name, args); !failed || !strings.Contains(text, "read-only exploration") {
					t.Errorf("%s escaped router gate: %s", name, text)
				}
				raw, err := json.Marshal(map[string]any{"name": name, "arguments": args})
				if err != nil {
					t.Fatal(err)
				}
				for _, opts := range []dispatchOptions{{preflight: true, doInner: true}, {doInner: true}, {callInner: true}} {
					resp := s.callToolInternal(context.Background(), request{ID: json.RawMessage("1"), Params: raw}, opts)
					if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "read-only exploration") {
						t.Errorf("inner %s escaped router gate", name)
					}
				}
			}
			if data, err := os.ReadFile(filepath.Join(f.root, "evidence.txt")); err != nil || string(data) != "source evidence" {
				t.Fatal("file changed")
			}
			if q, err := (wsmailbox.Paths{}).Store().ReplyQueue(b.leadID); err != nil || len(q) != 0 {
				t.Fatalf("unexpected owner mail: %d, %v", len(q), err)
			}
			// A request may have resolved its token just before eviction. Both the
			// established server and one constructed later must remain restricted.
			b.retired = true
			for _, stale := range []*Server{s, routerTestServer(t, f, b, h)} {
				if names := listToolNames(t, stale); len(names) != 0 {
					t.Fatalf("stale discovery: %v", names)
				}
				for _, name := range []string{"git.status", "fs.read", "transcript.read", "mailbox.send"} {
					if _, failed := rigStudioCallTool(t, stale, name, map[string]any{"path": "evidence.txt", "target": target, "source": "ring", "to": target, "content": "late"}); !failed {
						t.Errorf("stale server admitted %s", name)
					}
				}
			}
			if b.reads != 1 || b.searches != 1 {
				t.Fatal("unauthorized request reached transcript execution")
			}
		})
	}
}

func TestRouterExploreRejectsUnboundKey(t *testing.T) {
	f := newHostedKeyFixture(t)
	b := &routerTestBinding{childKey: f.child, root: f.root}
	for _, key := range []string{"", f.child, f.peer} {
		h := wsdashboard.ProxyHello{Conversation: wsmailbox.ReplyID(f.child), RouterExplore: true, Env: map[string]string{wsagent.EnvAgentSessionKey: key}}
		if key == f.child {
			h.Conversation = wsmailbox.ReplyID(f.peer)
		}
		s := routerTestServer(t, f, b, h)
		if len(listToolNames(t, s)) != 0 {
			t.Fatal("mismatched conversation exposed tools")
		}
		if _, failed := rigStudioCallTool(t, s, "fs.list", map[string]any{"path": ".", "session_key": f.child}); !failed {
			t.Fatal("argument repaired missing connection credentials")
		}
	}
}

func TestRouterExploreMailFanout(t *testing.T) {
	f := newFanOutFixture(t)
	b := &routerTestBinding{childKey: f.daveKey}
	s := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", CallerBinding: b})
	t.Cleanup(s.Close)
	if text, failed := rigStudioCallTool(t, s, "mailbox.send", map[string]any{"session_key": f.daveKey, "to": "alice@worktree", "content": "forged"}); !failed || !strings.Contains(text, "private") {
		t.Fatal("ordinary connection used a private key")
	}
	if text, failed := rigStudioCallTool(t, s, "mailbox.send", map[string]any{"session_key": f.leadKey, "to": f.daveAddr, "content": "scalar"}); !failed || !strings.Contains(text, "do not accept mail") {
		t.Fatalf("scalar send: %s", text)
	}
	receipt := callToolWithKey(t, s, 1, f.leadKey, "mailbox.send", map[string]any{"to": []any{f.daveAddr, "alice@worktree"}, "content": "independent"})
	if !strings.Contains(receipt, "sent to 1 of 2 recipients") || !strings.Contains(receipt, "failed "+f.daveAddr) || !strings.Contains(receipt, "delivered alice@worktree") {
		t.Fatalf("fanout: %s", receipt)
	}
	if q, err := (wsmailbox.Paths{}).Store().ReplyQueue(wsmailbox.ReplyID(f.daveKey)); err != nil || len(q) != 0 {
		t.Fatalf("silent queue: %d, %v", len(q), err)
	}
	if q := recvEnvelopes(t, f.alice, 2, f.aliceKey); len(q) != 1 || !strings.Contains(q[0].Content, "independent") {
		t.Fatalf("ordinary recipient: %+v", q)
	}
}

type routerExplorePool struct{}

func (routerExplorePool) SupportsHarness(string) bool { return true }
func (routerExplorePool) Execute(context.Context, wsagent.EphemeralRequest) (string, error) {
	return `{"route":"explore_new","confidence":"high","mixed":false,"lead_delivery":"follow_up"}`, nil
}

// Use the real runner, session store and resolved HTTP hello. Only the model
// decision and the external process are fixtures.
func TestRouterExplorePrivateSession(t *testing.T) {
	f := newExecuteInputLead(t)
	f.host.SetUserRouter(routerExplorePool{}, nil)
	lead := wsmailbox.ReplyID(f.key)
	if _, err := f.host.SetUserMessagePreRouter(lead, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	entry := wsinbox.Entry{User: true, Parts: []string{"Where is the entry point?"}}
	route := f.host.ClassifyPageInput(ctx, lead, entry)
	if route == nil || !route.Admit(wsinbox.Record{Name: "question.json", Entry: entry}) {
		t.Fatal("exploration unavailable")
	}
	route.Start()
	var start mcpResearchStart
	wstestutil.Wait(t, "exploration launch", func() (bool, string) {
		select {
		case start = <-f.backend.started:
			return true, ""
		default:
			for _, card := range f.host.RouterHistory(lead).Cards {
				if card.Status == "failed" {
					t.Fatalf("exploration launch failed: %s", card.Answer)
				}
			}
			return false, "waiting for backend"
		}
	})
	wstestutil.WaitSignal(t, "explorer received input", start.proc.inputSent)
	session := start.spec.MCPSession
	session.Started(nil, 123)
	h, void, ok := f.host.ResolveMCPToken(session.Token)
	key := h.Env[wsagent.EnvAgentSessionKey]
	if !ok || !h.RouterExplore || !wsagent.IsRouterExploreKey(key) || h.Conversation != wsmailbox.ReplyID(key) ||
		sessionKeyFilenamePattern.MatchString(key) || sessionKeyPattern.MatchString(key) {
		t.Fatal("expected a token-bound key outside both ordinary key grammars")
	}
	// Even a server with the same environment cannot adopt the identity.
	connect := func(id string, pinned bool) *Server {
		s := NewServerWithOptions(ServerOptions{
			Root: t.TempDir(), Version: "test", Env: append(os.Environ(), EnvFromMap(h.Env)...),
			Conversation: id, RouterExplore: pinned, Harness: h.Harness, ExecCutover: h.ExecCutover,
			CallerBinding: f.host.Runner, RecordReader: f.host.Runner, Transcript: newFakeTranscriptHost(),
		})
		t.Cleanup(s.Close)
		return s
	}
	checkAbsent := func() {
		t.Helper()
		keys := NewAgentKeyStore()
		d, err := keys.store.dirs()
		if err != nil {
			t.Fatal(err)
		}
		if _, found := keys.Root(key); found || keys.Ensure(f.root, key) == nil {
			t.Fatal("ordinary store accepted private identity")
		}
		if _, found := keys.store.policyParentOf(d, key); found {
			t.Fatal("private key acquired policy lineage")
		}
		for _, path := range []string{d.keyDir(key), d.legacyPath(key), wsdashboard.SessionDir(f.dir, h.Conversation)} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("private session left a store entry: %v", err)
			}
		}
		if _, found, err := f.db.Record(ctx, h.Conversation); found || err != nil {
			t.Fatalf("unexpected dashboard record: present=%v err=%v", found, err)
		}
	}
	deny := func(s *Server) {
		t.Helper()
		if _, ok := s.lookupSession(key); ok {
			t.Fatal("independent or retired connection adopted the key")
		}
		if _, failed := rigStudioCallTool(t, s, "git.status", map[string]any{"session_key": key}); !failed {
			t.Fatal("independent or retired server used the raw key")
		}
		for _, tool := range routerLeadReadNames {
			routerLeadReadCall(t, s, f.key, tool, map[string]any{}, true)
		}
	}
	checkAbsent()
	s := connect(h.Conversation, true)
	// The live runner also provides owning-Lead reads and the plain
	// explorer's one Lead hand-off.
	wantCatalog := append(strings.Split(routerReadTools, ","), "whiteboard.query", "agenda.list", "agent.list", wsagent.RouterEscalateTool)
	slices.Sort(wantCatalog)
	if names := sortedCatalogNames(listToolNames(t, s)); !slices.Equal(names, wantCatalog) {
		t.Fatalf("explorer catalog: %v", names)
	}
	for _, tool := range s.filteredTools() {
		data, err := json.Marshal(tool["inputSchema"])
		if err != nil || strings.Contains(string(data), "session_key") {
			t.Fatalf("%s requested a private key", tool["name"])
		}
	}
	if err := os.WriteFile(filepath.Join(f.root, "answer.txt"), []byte("runner root"), 0600); err != nil {
		t.Fatal(err)
	}
	if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": "answer.txt"}); failed || !strings.Contains(text, "runner root") {
		t.Fatalf("implicit private root: %s", text)
	}
	if text, failed := rigStudioCallTool(t, s, "git.status", map[string]any{"session_key": key}); failed {
		t.Fatalf("explicit connection key: %s", text)
	}
	if _, ok := s.lookupSession(f.key); ok {
		t.Fatal("private server fell through to stored identity")
	}
	if owner, ok := f.host.RouterExploreLead(h.Conversation, key); !ok || owner != lead {
		t.Fatalf("live explorer owner = %q, %v; want %s", owner, ok, lead)
	}
	if _, ok := f.host.RouterExploreLead(h.Conversation, f.key); ok {
		t.Fatal("owner lookup accepted the Lead's key")
	}
	revokedRead := routerAttachmentRealRead(t, s, f.dir, lead, wsmailbox.ReplyID("router-attachment-peer"))
	deny(connect("", false))
	deny(connect(lead, false))
	projection := connect(h.Conversation, false)
	if len(listToolNames(t, projection)) != 0 {
		t.Fatal("unauthenticated launch projection exposed tools")
	}
	deny(projection)
	checkAbsent()
	f.restart(t)
	wstestutil.WaitSignal(t, "old token void", void)
	deny(s)
	revokedRead()
	deny(connect(h.Conversation, true))
	deny(connect("", false))
	if _, _, ok := f.host.ResolveMCPToken(session.Token); ok {
		t.Fatal("successor restored bearer")
	}
	checkAbsent()
}
