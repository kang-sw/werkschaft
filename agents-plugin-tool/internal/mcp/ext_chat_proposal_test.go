package mcp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type extChatProposalHost struct {
	*fakeExtChatHost
	label string
}

func (h *extChatProposalHost) ExtChatSessionLabel(string) string { return h.label }

type extChatProposalRuntime struct {
	*extChatReadRuntime
	snapshots      atomic.Int64
	atCapabilities func()
}

func (r *extChatProposalRuntime) Snapshot(plugin string) (wsext.PluginSnapshot, bool) {
	// Readiness is the first snapshot; payload validation is the second.
	if r.snapshots.Add(1) == 2 && r.atCapabilities != nil {
		r.atCapabilities()
	}
	return r.extChatReadRuntime.Snapshot(plugin)
}

type extChatProposalFixture struct {
	*extChatReadFixture
	rt     *extChatProposalRuntime
	host   *extChatProposalHost
	mu     sync.Mutex
	events []wschat.Proposal
}

func newExtChatProposalFixture(t *testing.T) *extChatProposalFixture {
	t.Helper()
	f := newExtChatReadFixture(t)
	f.runtime.snapshots["chat-a"] = wsext.PluginSnapshot{Enabled: true, Running: true, Capabilities: wschat.CapabilityNames()}
	rt := &extChatProposalRuntime{extChatReadRuntime: f.runtime}
	fixture := &extChatProposalFixture{extChatReadFixture: f, rt: rt}
	f.host.service = wschat.NewService(f.cache, rt, nil, wschat.Options{Publish: func(_ string, es []wsext.ProjectionEvent) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		for _, e := range es {
			if e.Kind == "proposal.created" {
				fixture.events = append(fixture.events, e.Payload.(wschat.Proposal))
			}
		}
	}})
	fixture.host = &extChatProposalHost{fakeExtChatHost: f.host.fakeExtChatHost, label: "Lead Session"}
	f.server.extChat = fixture.host
	return fixture
}
func (f *extChatProposalFixture) prefs(t *testing.T, opted, approval bool) {
	t.Helper()
	if err := f.host.service.UpdatePrefs(context.Background(), "chat-a", wschat.ConversationTarget{WorkspaceID: "w", ConversationExtID: "c"}, wschat.PrefsPatch{AgentReadOptIn: &opted, AllowApprovalMode: &approval}); err != nil {
		t.Fatal(err)
	}
}
func extChatProposalArgs(name string) map[string]any {
	args := map[string]any{"plugin_id": "chat-a", "workspace_id": "w", "conv_id": "c"}
	if name == extChatMessageTool {
		args["text_md"] = "Agent draft"
	} else {
		args["ext_msg_id"] = "msg"
		args["emoji"] = ":ok:"
	}
	return args
}
func (f *extChatProposalFixture) assertEmpty(t *testing.T) {
	t.Helper()
	var count int
	if err := f.cache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM chat_proposals").Scan(&count)
	}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if count != 0 || len(f.events) != 0 {
		t.Fatalf("phantom proposals: rows=%d events=%+v", count, f.events)
	}
}
func (f *extChatProposalFixture) proposals(t *testing.T) []wschat.Proposal {
	t.Helper()
	rows, err := f.host.service.Proposals(context.Background(), wschat.ProposalQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func TestExtChatProposalModesAndPolicy(t *testing.T) {
	t.Parallel()

	for _, name := range []string{extChatMessageTool, extChatReactionTool} {
		for _, policy := range []string{"draft default", "approval allowed", "approval missing", "approval false", "unopted approval"} {
			t.Run(name+"/"+policy, func(t *testing.T) {
				f := newExtChatProposalFixture(t)
				args := extChatProposalArgs(name)
				switch policy {
				case "draft default":
					f.prefs(t, true, false)
				case "approval allowed":
					f.prefs(t, true, true)
				case "approval missing":
					yes := true
					if err := f.host.service.UpdatePrefs(context.Background(), "chat-a", wschat.ConversationTarget{WorkspaceID: "w", ConversationExtID: "c"}, wschat.PrefsPatch{AgentReadOptIn: &yes}); err != nil {
						t.Fatal(err)
					}
				case "approval false":
					f.prefs(t, true, false)
				case "unopted approval":
					f.prefs(t, false, true)
				}
				if policy != "draft default" {
					args["mode"] = "approval"
				}
				txt, isErr := invokeCompanionTestTool(t, f.server, name, args)
				want := policy == "draft default" || policy == "approval allowed"
				if isErr == want {
					t.Fatalf("response=%q error=%v", txt, isErr)
				}
				if !want {
					f.assertEmpty(t)
					if policy == "unopted approval" {
						if txt != name+": conversation is inaccessible" {
							t.Fatalf("private policy disclosed: %q", txt)
						}
					} else if !strings.Contains(txt, "approval mode is not enabled for this conversation") {
						t.Fatalf("approval refusal=%q", txt)
					}
					return
				}
				var receipt map[string]string
				if err := json.Unmarshal([]byte(txt), &receipt); err != nil {
					t.Fatal(err)
				}
				status, mode := "draft_saved", "draft"
				if policy == "approval allowed" {
					status, mode = "awaiting_owner_approval", "approval"
				}
				if len(receipt) != 3 || receipt["proposal_id"] == "" || receipt["mode"] != mode || receipt["status"] != status {
					t.Fatalf("receipt=%v", receipt)
				}
				rows := f.proposals(t)
				if len(rows) != 1 || rows[0].Status != status {
					t.Fatalf("rows=%+v", rows)
				}
				if name == extChatReactionTool {
					var payload wschat.ReactParams
					if err := json.Unmarshal(rows[0].Payload, &payload); err != nil || payload.Action != "add" {
						t.Fatalf("reaction=%+v %v", payload, err)
					}
				}
				if len(f.rt.callList()) != 0 {
					t.Fatalf("proposal sent RPC: %v", f.rt.callList())
				}
				prefs, err := f.host.service.Prefs(context.Background(), "chat-a", wschat.ConversationTarget{WorkspaceID: "w", ConversationExtID: "c"})
				if err != nil || !prefs.AgentReadOptIn || prefs.AllowApprovalMode != (policy == "approval allowed") {
					t.Fatalf("proposal changed prefs: %+v %v", prefs, err)
				}
			})
		}
	}
	// Approval policy may be absent independently of an existing read opt-in.
	f := newExtChatProposalFixture(t)
	f.prefs(t, true, false)
	f.exec(t, "UPDATE chat_conversation_host_prefs SET allow_approval_mode=0")
	args := extChatProposalArgs(extChatMessageTool)
	args["mode"] = "approval"
	if txt, bad := invokeCompanionTestTool(t, f.server, extChatMessageTool, args); !bad || !strings.Contains(txt, "approval mode is not enabled") {
		t.Fatalf("approval=%q %v", txt, bad)
	}
	f.assertEmpty(t)
}
func TestExtChatProposalCapabilityAndLimitGates(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, tool, missing, want string
		extra                     map[string]any
		limits                    wsext.AdapterLimits
		stopped                   bool
	}{
		{"send", extChatMessageTool, "send", "send", nil, wsext.AdapterLimits{}, false},
		{"reactions", extChatReactionTool, "reactions", "reactions", nil, wsext.AdapterLimits{}, false},
		{"threads", extChatMessageTool, "threads", "threads", map[string]any{"thread_root_id": "root"}, wsext.AdapterLimits{}, false},
		{"broadcast", extChatMessageTool, "thread_broadcast", "thread_broadcast", map[string]any{"thread_root_id": "root", "thread_broadcast": true}, wsext.AdapterLimits{}, false},
		{"quote", extChatMessageTool, "quoted_replies", "quoted_replies", map[string]any{"reply_to_ext_msg_id": "original"}, wsext.AdapterLimits{}, false},
		{"mentions", extChatMessageTool, "mentions", "mentions", map[string]any{"mentions": []any{map[string]any{"ext_user_id": "user"}}}, wsext.AdapterLimits{}, false},
		{"max text", extChatMessageTool, "", "max_text_bytes", nil, wsext.AdapterLimits{MaxTextBytes: 2}, false},
		{"unsupported emoji", extChatReactionTool, "", "unsupported reaction", nil, wsext.AdapterLimits{SupportedReactions: []string{":different:"}}, false},
		{"pending message", extChatReactionTool, "", "committed ext_msg_id", map[string]any{"ext_msg_id": "pending:client"}, wsext.AdapterLimits{}, false},
		{"stopped message", extChatMessageTool, "", "external chat adapter is unavailable", nil, wsext.AdapterLimits{}, true},
		{"stopped reaction", extChatReactionTool, "", "external chat adapter is unavailable", nil, wsext.AdapterLimits{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newExtChatProposalFixture(t)
			f.prefs(t, true, true)
			snap := f.rt.snapshotsMapForTest()
			snap.Capabilities = slices.DeleteFunc(slices.Clone(snap.Capabilities), func(c string) bool { return c == tc.missing })
			snap.Limits = tc.limits
			if tc.stopped {
				snap.Running = false
				snap.Capabilities = nil
			}
			f.rt.extChatReadRuntime.snapshots["chat-a"] = snap
			args := extChatProposalArgs(tc.tool)
			for k, v := range tc.extra {
				args[k] = v
			}
			txt, bad := invokeCompanionTestTool(t, f.server, tc.tool, args)
			if !bad || !strings.Contains(txt, tc.want) {
				t.Fatalf("gate=%q error=%v", txt, bad)
			}
			f.assertEmpty(t)
			if len(f.rt.callList()) != 0 {
				t.Fatalf("gate invoked adapter: %v", f.rt.callList())
			}
		})
	}
	// Valid optional send fields survive the shared payload preparation.
	f := newExtChatProposalFixture(t)
	f.prefs(t, true, true)
	args := extChatProposalArgs(extChatMessageTool)
	args["thread_root_id"] = "root"
	args["thread_broadcast"] = true
	args["reply_to_ext_msg_id"] = "original"
	args["mentions"] = []any{map[string]any{"ext_user_id": "user", "display_name": "User", "offset": 0}}
	if txt, bad := invokeCompanionTestTool(t, f.server, extChatMessageTool, args); bad {
		t.Fatal(txt)
	}
	var p wschat.SendParams
	if err := json.Unmarshal(f.proposals(t)[0].Payload, &p); err != nil || p.ThreadRootID != "root" || !p.ThreadBroadcast || p.ReplyToExtMsgID != "original" || len(p.Mentions) != 1 {
		t.Fatalf("send fields=%+v %v", p, err)
	}
}
func (r *extChatProposalRuntime) snapshotsMapForTest() wsext.PluginSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.extChatReadRuntime.snapshots["chat-a"]
}
func TestExtChatProposalTrustedIdentityAndNoPrefTools(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	f := newExtChatProposalFixture(t)
	f.prefs(t, true, true)
	key, err := f.server.sessions.mint(f.server.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(tokenBytes[:])
	f.server.recordReader.(*testRecordReader).Set(wsagent.Record{ReplyID: f.server.conversation, Lead: true, WSKey: key, MCPToken: token})
	for _, name := range []string{extChatMessageTool, extChatReactionTool} {
		for _, field := range []string{"proposer_session_key", "proposer_label", "proposer", "agent_read_opt_in", "allow_approval_mode", "client_msg_id", "action", "attachments"} {
			args := extChatProposalArgs(name)
			args["session_key"] = key
			args[field] = "forged"
			txt, bad := invokeCompanionTestTool(t, f.server, name, args)
			if !bad || !strings.Contains(txt, field) {
				t.Fatalf("forgery %s: %q %v", field, txt, bad)
			}
			f.assertEmpty(t)
		}
	}
	for _, name := range []string{extChatMessageTool, extChatReactionTool} {
		args := extChatProposalArgs(name)
		args["session_key"] = key
		if txt, bad := invokeCompanionTestTool(t, f.server, name, args); bad {
			t.Fatal(txt)
		}
	}
	rows := f.proposals(t)
	f.mu.Lock()
	events := slices.Clone(f.events)
	f.mu.Unlock()
	if len(rows) != 2 || len(events) != 2 {
		t.Fatalf("identity rows=%d events=%d", len(rows), len(events))
	}
	for _, p := range append(rows, events...) {
		raw, _ := json.Marshal(p)
		if p.ProposerSessionKey != f.server.conversation || p.ProposerLabel != "Lead Session" || strings.Contains(string(raw), key) || strings.Contains(string(raw), token) {
			t.Fatalf("credential or forged proposer persisted: %s", raw)
		}
	}
	names := listToolNames(t, f.server)
	for name := range names {
		if strings.HasPrefix(name, "ext.chat.") && !slices.Contains(extChatTestNames, name) {
			t.Fatalf("host write tool listed: %s", name)
		}
	}
	for _, name := range []string{"ext.chat.update_prefs", "ext.chat.set_agent_read_opt_in", "ext.chat.set_allow_approval_mode", "ext.chat.send", "ext.chat.react", "ext.chat.approve_proposal"} {
		resp := invokeCompanionTestToolRaw(t, f.server, name, map[string]any{})
		if resp.Error == nil && !responseIsError(resp) {
			t.Fatalf("host write dispatched %s: %+v", name, resp)
		}
	}
}
func TestExtChatProposalConcurrentRevocation(t *testing.T) {
	t.Parallel()

	for _, grant := range []string{"session", "conversation"} {
		for _, name := range []string{extChatMessageTool, extChatReactionTool} {
			t.Run(grant+"/"+name, func(t *testing.T) {
				f := newExtChatProposalFixture(t)
				f.prefs(t, true, true)
				entered, release := make(chan struct{}), make(chan struct{})
				var releaseOnce sync.Once
				unblock := func() { releaseOnce.Do(func() { close(release) }) }
				f.rt.atCapabilities = func() { close(entered); <-release }
				var txt string
				var bad bool
				done := make(chan struct{})
				go func() {
					defer close(done)
					txt, bad = invokeCompanionTestTool(t, f.server, name, extChatProposalArgs(name))
				}()
				t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "proposal completes during cleanup", done) })
				wstestutil.WaitSignal(t, "proposal payload capability boundary", entered)
				if grant == "session" {
					f.host.setAccess()
				} else {
					f.prefs(t, false, true)
				}
				unblock()
				wstestutil.WaitSignal(t, "revoked proposal completes", done)
				want := "conversation is inaccessible"
				if grant == "session" {
					want = "permission denied"
				}
				if !bad || !strings.Contains(txt, want) {
					t.Fatalf("revoked response=%q %v", txt, bad)
				}
				f.assertEmpty(t)
				if len(f.rt.callList()) != 0 {
					t.Fatalf("revoked proposal RPCs=%v", f.rt.callList())
				}
			})
		}
	}
}
func TestExtChatProposalInteractiveAccessFileOperations(t *testing.T) {
	f := newExtChatProposalFixture(t)
	for _, enabled := range []bool{true, false} {
		if enabled {
			f.host.setAccess("chat-a")
		} else {
			f.host.setAccess()
		}
		before := wsstate.FileIOCounters()["file_io_total"]
		for i := 0; i < 100; i++ {
			refusal := f.server.extChatAccessRefusal(extChatMessageTool)
			allowed, readRefusal := f.server.extChatReadAccess(extChatMessageTool, "chat-a")
			if enabled && (refusal != "" || readRefusal != "" || !slices.Equal(allowed, []string{"chat-a"})) {
				t.Fatalf("live grant=%v %q %q", allowed, refusal, readRefusal)
			}
			if !enabled && (refusal == "" || readRefusal == "") {
				t.Fatal("revoked grant admitted")
			}
		}
		operations := wsstate.FileIOCounters()["file_io_total"] - before
		t.Logf("interactive extChatAccessRefusal + extChatReadAccess enabled=%v: 200 checks, %d file operations", enabled, operations)
		if operations != 0 {
			t.Fatal(fmt.Sprintf("RAM access checks touched %d files", operations))
		}
	}
}
