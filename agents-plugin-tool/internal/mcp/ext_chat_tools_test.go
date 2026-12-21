package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsext"
)

type fakeExtChatHost struct {
	mu      sync.Mutex
	access  []string
	service *wschat.Service
}

func (f *fakeExtChatHost) ExtChatService() *wschat.Service { return f.service }
func (f *fakeExtChatHost) ExtChatAccess(string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.access)
}
func (f *fakeExtChatHost) ExtChatSessionLabel(id string) string                    { return id }
func (f *fakeExtChatHost) ExtChatPlugins([]string) []wsdashboard.ExtChatPluginInfo { return nil }
func (f *fakeExtChatHost) setAccess(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.access = slices.Clone(ids)
}

func extChatTestHost(t *testing.T) *fakeExtChatHost {
	t.Helper()
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := wschat.Register(context.Background(), cache, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	runtime := &extChatReadRuntime{snapshots: map[string]wsext.PluginSnapshot{"chat-test": {Enabled: true, Running: true, Capabilities: []string{"chat", "send", "reactions", "threads", "thread_broadcast", "quoted_replies", "mentions", "sync_backfill", "search_remote"}}}}
	return &fakeExtChatHost{access: []string{"chat-test"}, service: wschat.NewService(cache, runtime, nil, wschat.Options{})}
}
func extChatTestServer(t *testing.T, host *fakeExtChatHost, listed []string, rec wsagent.Record) *Server {
	t.Helper()
	rec.ReplyID = "lead-ext"
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: rec.ReplyID, ExtChat: host, ExtChatAccess: listed, RecordReader: newTestRecordReader(rec)})
	s.descriptorResolved = true
	s.descriptor = connectionDescriptor{callFallback: true}
	t.Cleanup(s.Close)
	return s
}
func extChatTestArgs(name string) map[string]any {
	args := map[string]any{"plugin_id": "chat-test", "workspace_id": "workspace", "conv_id": "private-channel"}
	switch name {
	case extChatListTool:
		delete(args, "conv_id")
	case extChatSearchTool:
		args["query"] = "private"
	case extChatMessageTool:
		args["text_md"] = "draft"
	case extChatReactionTool:
		args["ext_msg_id"] = "msg"
		args["emoji"] = ":ok:"
	case extChatMailListTool:
		delete(args, "conv_id")
		args["workspace_ext_id"] = args["workspace_id"]
		delete(args, "workspace_id")
	case extChatMailGetTool:
		args = map[string]any{"draft_id": "draft-x"}
	case extChatMailEditTool:
		args = map[string]any{"draft_id": "draft-x", "expected_revision": 1, "body": "edit"}
	}
	return args
}

var extChatTestNames = []string{extChatListTool, extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool, extChatMailListTool, extChatMailGetTool, extChatMailEditTool}

func isExtChatMailTestTool(name string) bool {
	return name == extChatMailListTool || name == extChatMailGetTool || name == extChatMailEditTool
}

func TestExtChatDiscoverySnapshotLiveEnableAndRevoke(t *testing.T) {
	host := extChatTestHost(t)
	host.setAccess()
	s := extChatTestServer(t, host, nil, wsagent.Record{Lead: true})
	ordinaryToolInventory(t, s)
	for _, name := range extChatTestNames {
		if listToolNames(t, s)[name] {
			t.Fatalf("empty snapshot listed %s", name)
		}
	}
	host.setAccess("chat-test")
	// Enabling grants by-name calls before a restart, without changing discovery.
	for _, wrapped := range []bool{false, true} {
		name, args := extChatListTool, extChatTestArgs(extChatListTool)
		if wrapped {
			name, args = "call", map[string]any{"tool": name, "arguments": args}
		}
		if txt, isErr := invokeCompanionTestTool(t, s, name, args); isErr || !strings.Contains(txt, `trusted="false"`) {
			t.Fatalf("enabled %s=%q %v", name, txt, isErr)
		}
	}
	if listToolNames(t, s)[extChatListTool] {
		t.Fatal("live enable changed snapshot")
	}
	listed := []string{"chat-test", "chat-test"}
	restarted := extChatTestServer(t, host, listed, wsagent.Record{Lead: true})
	ordinaryToolInventory(t, restarted)
	listed[0] = "mutated"
	for _, name := range extChatTestNames {
		if !listToolNames(t, restarted)[name] {
			t.Fatalf("restart missing %s", name)
		}
	}
	host.setAccess()
	for _, name := range extChatTestNames {
		for _, wrapped := range []bool{false, true} {
			tool, args := name, extChatTestArgs(name)
			if wrapped {
				tool, args = "call", map[string]any{"tool": name, "arguments": args}
			}
			if txt, isErr := invokeCompanionTestTool(t, restarted, tool, args); !isErr || !strings.Contains(txt, "permission denied") {
				t.Fatalf("revoke %s wrapped=%v: %q %v", name, wrapped, txt, isErr)
			}
		}
		if discoveryToolNames(restarted.callDiscoveryTools("", sessionEntry{scope: roleLead}, true))[name] {
			t.Fatalf("revoked discovery %s", name)
		}
	}
	// tools/list remains the start snapshot until process restart.
	if !listToolNames(t, restarted)[extChatListTool] {
		t.Fatal("revocation rewrote start snapshot")
	}
	agy, _ := hostedBackendConnection(t, wsagent.BackendAgy, wsagent.BuiltinBackendRegistrations())
	ordinaryToolInventory(t, agy)
	agy.extChat = host
	agy.extChatListed = []string{"chat-test"}
	for _, name := range extChatTestNames {
		if !agy.isDirectTool(agy.connectionDescriptor(), name) {
			t.Fatalf("agy missing direct %s", name)
		}
	}
}

func TestExtChatUnboundUnavailableAndForgedAuthority(t *testing.T) {
	t.Parallel()

	host := extChatTestHost(t)
	for _, tc := range []struct {
		name string
		opts ServerOptions
		want string
	}{
		{"unbound", ServerOptions{ExtChat: host, ExtChatAccess: []string{"chat-test"}}, "hosted lead"},
		{"nil host", ServerOptions{Conversation: "lead-ext", ExtChatAccess: []string{"chat-test"}}, "unavailable"},
		{"nil service", ServerOptions{Conversation: "lead-ext", ExtChat: &fakeExtChatHost{access: []string{"chat-test"}}, ExtChatAccess: []string{"chat-test"}}, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.Root = t.TempDir()
			s := NewServerWithOptions(tc.opts)
			defer s.Close()
			if txt, isErr := invokeCompanionTestTool(t, s, extChatGetTool, extChatTestArgs(extChatGetTool)); !isErr || !strings.Contains(txt, tc.want) {
				t.Fatalf("%q %v", txt, isErr)
			}
			if tc.opts.Conversation == "" && s.extChatListed != nil {
				t.Fatal("unbound adopted snapshot")
			}
		})
	}
	s := extChatTestServer(t, host, []string{"chat-test"}, wsagent.Record{Lead: true})
	for _, field := range []string{"include_unopted", "proposer_session_key", "proposer_label", "ext_chat_access", "agent_read_opt_in", "auth", "proposer"} {
		args := extChatTestArgs(extChatListTool)
		args[field] = "forged"
		if txt, isErr := invokeCompanionTestTool(t, s, extChatListTool, args); !isErr || !strings.Contains(txt, field) {
			t.Fatalf("forged %s=%q %v", field, txt, isErr)
		}
		if err := validateExtChatArguments(extChatListTool, args); err == nil {
			t.Fatalf("direct validation accepted %s", field)
		}
	}
	host.setAccess()
	forged := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Conversation: "lead-ext", ExtChat: host, Env: []string{"WS_EXT_CHAT_ACCESS=chat-test", "WS_MCP_EXT_CHAT_ACCESS=chat-test", "EXT_CHAT_ACCESS=chat-test"}})
	defer forged.Close()
	if txt, isErr := invokeCompanionTestTool(t, forged, extChatListTool, map[string]any{}); !isErr || !strings.Contains(txt, "permission denied") {
		t.Fatalf("forged env=%q %v", txt, isErr)
	}
}

func TestExtChatOrdinaryAndCompanionIntersection(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	for _, role := range []string{"", CompanionRoleWork, CompanionRoleBody} {
		for _, allowed := range []bool{false, true} {
			for _, optIn := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/allowed=%v/optin=%v", role, allowed, optIn), func(t *testing.T) {
					host := extChatTestHost(t)
					if !allowed {
						host.setAccess("other-plugin")
					}
					if err := host.service.UpdatePrefs(context.Background(), "chat-test", wschat.ConversationTarget{WorkspaceID: "workspace", ConversationExtID: "private-channel"}, wschat.PrefsPatch{AgentReadOptIn: &optIn}); err != nil {
						t.Fatal(err)
					}
					s := extChatTestServer(t, host, []string{"chat-test"}, wsagent.Record{Lead: true, CompanionRole: role})
					key := ""
					if role != "" {
						key = mintCompanionTestKey(t, s, s.root, role)
					}
					for _, name := range extChatTestNames {
						args := extChatTestArgs(name)
						if key != "" {
							args["session_key"] = key
						}
						if role == CompanionRoleBody {
							resp := invokeCompanionTestToolRaw(t, s, name, args)
							if resp.Error == nil || !strings.Contains(resp.Error.Message, "companion-body") {
								t.Fatalf("body admitted %s: %+v", name, resp)
							}
							continue
						}
						txt, isErr := invokeCompanionTestTool(t, s, name, args)
						// List has no target; an empty authorized result reveals no private rows.
						want := allowed && (optIn || name == extChatListTool) && role != CompanionRoleBody
						if isExtChatMailTestTool(name) {
							// This host has no mail archive, so linked-draft tools
							// must fail closed rather than succeed.
							want = false
						}
						if isErr == want {
							t.Fatalf("%s: %q error=%v wantAllowed=%v", name, txt, isErr, want)
						}
						if want {
							if name == extChatMessageTool || name == extChatReactionTool {
								var result map[string]string
								if err := json.Unmarshal([]byte(txt), &result); err != nil || result["proposal_id"] == "" || result["mode"] != "draft" || result["status"] != "draft_saved" || len(result) != 3 {
									t.Fatalf("proposal response=%q %v", txt, err)
								}
							} else if !strings.Contains(txt, `trusted="false"`) {
								t.Fatalf("authorized response=%q", txt)
							}
						}
						if !want && (strings.Contains(txt, "private-channel") || strings.Contains(txt, "workspace")) {
							t.Fatalf("private metadata leaked: %q", txt)
						}
						if isErr && strings.Contains(txt, "daemon.confirm") {
							t.Fatalf("spurious approval: %q", txt)
						}
					}
				})
			}
		}
	}
}

func TestExtChatRecordAndScopedKeyRefusals(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	host := extChatTestHost(t)
	for _, rec := range []wsagent.Record{{}, {Lead: true, Parent: &wsagent.ParentRef{ReplyID: "parent"}}, {Lead: true, ClosedAt: "closed"}} {
		s := extChatTestServer(t, host, []string{"chat-test"}, rec)
		if listToolNames(t, s)[extChatListTool] {
			t.Fatalf("record listed: %+v", rec)
		}
		if txt, isErr := invokeCompanionTestTool(t, s, extChatListTool, map[string]any{}); !isErr {
			t.Fatalf("record admitted %+v: %q", rec, txt)
		}
	}
	s := extChatTestServer(t, host, []string{"chat-test"}, wsagent.Record{Lead: true})
	s.recordReader.(*testRecordReader).Delete("lead-ext")
	if listToolNames(t, s)[extChatListTool] || s.extChatAccessRefusal(extChatListTool) == "" {
		t.Fatal("missing record admitted")
	}
	s.recordReader.(*testRecordReader).Set(wsagent.Record{ReplyID: "lead-ext", Lead: true})
	for _, scope := range []toolRole{roleDelegate, roleLeaf} {
		key, err := s.sessions.mint(s.root, scope, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range extChatTestNames {
			args := extChatTestArgs(name)
			args["session_key"] = key
			if resp := invokeCompanionTestToolRaw(t, s, name, args); resp.Error == nil && !responseIsError(resp) {
				t.Fatalf("scoped key admitted: %+v", resp)
			}
		}
	}
}

func TestExtChatArgumentTypesAndWireSnapshot(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{extChatGetTool, map[string]any{"plugin_id": "chat-test"}},
		{extChatGetTool, map[string]any{"plugin_id": "chat-test", "workspace_id": "w", "conv_id": "c", "backfill": "yes"}},
		{extChatSearchTool, map[string]any{"query": "q", "limit": 1.5}},
		{extChatMessageTool, map[string]any{"plugin_id": "chat-test", "workspace_id": "w", "conv_id": "c", "text_md": "t", "mode": "send"}},
		// body is required on the mail draft edit tool (empty clears).
		{extChatMailEditTool, map[string]any{"draft_id": "draft-x", "expected_revision": 1}},
		// expected_revision must stay within the safe integer range (2^53-1).
		{extChatMailEditTool, map[string]any{"draft_id": "draft-x", "expected_revision": float64(int64(1) << 53), "body": "edit"}},
		// The linked-draft list filter is workspace_ext_id, not workspace_id.
		{extChatMailListTool, map[string]any{"workspace_id": "w"}},
	} {
		if err := validateExtChatArguments(tc.name, tc.args); err == nil {
			t.Fatalf("accepted invalid %s %v", tc.name, tc.args)
		}
	}
	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"ext_chat_access":["chat-test"]}`), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.ExtChatAccess != nil {
		t.Fatal("wire hello forged trusted snapshot")
	}
}

func TestExtChatSchemasFitCapAndSnapshotNormalization(t *testing.T) {
	host := extChatTestHost(t)
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Setenv(envNamespace, namespace)
		s := extChatTestServer(t, host, []string{"chat-test"}, wsagent.Record{Lead: true})
		for _, tool := range listedToolSizes(t, s) {
			if isExtChatTool(tool.name) {
				t.Logf("%s: %d B", tool.name, tool.size)
				if tool.size > toolSchemaByteCap {
					t.Errorf("%s schema %d exceeds %d B", tool.name, tool.size, toolSchemaByteCap)
				}
			}
		}
	}
	for _, ids := range [][]string{nil, {}, {""}, {"../invalid"}} {
		s := extChatTestServer(t, host, ids, wsagent.Record{Lead: true})
		if s.extChatListed != nil {
			t.Fatalf("invalid/empty snapshot: %v", s.extChatListed)
		}
	}
}
