package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestMiniAssistantToolPolicy(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	allowed := strings.Fields(`doc do call workflow_manual workflow_state runtime.read config.get config.list config.resolve_agent playbook.read infra.read convention.read api.list project_tree rationale.query review.marker note.query compact git.status git.diff git.log git.merge_base git.merge_plan git.followups tickets.query tickets.template tickets.verify conv.board conv.history conv.read conv.workspace mailbox.send fs.read fs.list fs.grep fs.glob`)
	want := map[string]bool{}
	for _, name := range allowed {
		want[name] = true
	}
	for _, name := range fsReadToolNames {
		want[name] = true
	}
	entry := sessionEntry{scope: roleLead, companionRole: CompanionRoleMiniAssistant}
	for _, meta := range AllToolCatalogMetadata() {
		_, refusal := s.sessionToolAccess(meta.Name, "", entry)
		if got := miniAssistantAllowsTool(meta.Name); got != want[meta.Name] || (refusal == "") != want[meta.Name] {
			t.Errorf("%s: allows=%v refusal=%q", meta.Name, got, refusal)
		}
	}
	for _, name := range []string{"future.read", "future.write", "mailbox.recv", "git.commit", "agent.spawn", "playbook.render", "conv.search", "conv.sessions", "conv.reveal", "note.write", "fs.write", "config.set", "exec.run", "local.get"} {
		if _, refusal := s.sessionToolAccess(name, "", entry); refusal == "" {
			t.Errorf("admitted %s", name)
		}
	}
}

func miniMCPFixture(t *testing.T) (*Server, string, string) {
	t.Helper()
	s, ownerKey := doTestServer(t)
	key, err := NewAgentKeyStore().MintCompanionLead(s.root, CompanionRoleMiniAssistant)
	if err != nil {
		t.Fatal(err)
	}
	if err = NewAgentKeyStore().EnsureCompanionLead(s.root, key, CompanionRoleMiniAssistant); err != nil {
		t.Fatal(err)
	}
	s.env = newProcEnv(append(os.Environ(), wsagent.EnvHostedSession+"=1", wsagent.EnvHostedSessionKey+"="+key))
	s.conversation = wsmailbox.ReplyID(key)
	s.SetMiniOwnerLookup(func(id string) (string, bool) { return wsmailbox.ReplyID(ownerKey), id == s.mailboxReplyID(key) })
	return s, key, ownerKey
}

func TestMiniAssistantMailboxGuard(t *testing.T) {
	s, key, owner := miniMCPFixture(t)
	destination := "id:" + s.mailboxReplyID(owner)
	cases := []map[string]any{
		{"to": "id:other"}, {"to": "name@worktree"}, {"to": "remote:peer"},
		{"to": "id:" + s.mailboxReplyID(key)}, {"to": "main"}, {"to": "lead"},
		{"to": destination + ",id:other"}, {"to": []any{destination, "id:other"}},
		{"to": []string{destination}}, {"to": map[string]any{"to": destination}}, {"to": 42}, {},
		{"to": []any{destination}}, {"to": []any{}}, {"to": nil},
		{"to": destination, "cc": nil}, {"to": destination, "cc": []any{}},
		{"to": destination, "bcc": nil}, {"to": destination, "bcc": []any{}},
		{"to": destination, "cc": ""}, {"to": destination, "cc": "id:other"},
		{"to": destination, "bcc": ""}, {"to": destination, "bcc": "id:other"},
		{"to": destination, "cc": []any{"id:other"}}, {"to": destination, "bcc": []any{"id:other"}},
		{"to": destination, "parent": owner}, {"to": destination, "companion_role": ""},
		{"to": destination, "session_key": owner},
	}
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	for i, args := range cases {
		args["content"] = "digest"
		for _, mode := range []string{"direct", "code"} {
			var failed bool
			var text string
			if mode == "direct" {
				text, failed = rigStudioCallTool(t, s, "mailbox.send", args)
			} else {
				raw, _ := json.Marshal(args)
				res := runDo(t, s, key, "return ws.mailbox.send("+string(raw)+");")
				text, failed = doResponseText(res), responseIsError(res)
			}
			if !failed {
				t.Fatalf("case %d %s succeeded: %s", i, mode, text)
			}
		}
	}
	for _, lookup := range []func(string) (string, bool){nil, func(string) (string, bool) { return "", false }, func(string) (string, bool) { return "other", true }} {
		s.SetMiniOwnerLookup(lookup)
		if _, failed := rigStudioCallTool(t, s, "mailbox.send", map[string]any{"to": destination, "content": "digest"}); !failed {
			t.Fatal("missing/mismatched ownership accepted")
		}
		if res := runDo(t, s, key, fmt.Sprintf("return ws.mailbox.send({to:%q,content:'digest'});", destination)); !responseIsError(res) {
			t.Fatal("Code Mode missing/mismatched ownership accepted")
		}
	}
	if _, found := replyEntryFor(t, key); found {
		t.Fatal("rejection opened mini reply channel")
	}
	if history, err := readMailboxHistory("", key); err != nil || len(history) != 0 {
		t.Fatalf("history mutated: %v %v", history, err)
	}
	select {
	case <-sub.Hard():
		t.Fatal("rejected mail woke mailbox")
	default:
	}
	reader := newCallTestServerWithEnv(s.root, s.environ())
	defer reader.Close()
	received := callToolWithKey(t, reader, 99, owner, "mailbox.recv", nil)
	if strings.Contains(received, "digest") {
		t.Fatalf("rejection enqueued: %s", received)
	}
	s.SetMiniOwnerLookup(func(id string) (string, bool) { return s.mailboxReplyID(owner), id == s.mailboxReplyID(key) })
	for _, mode := range []string{"direct", "code"} {
		if mode == "direct" {
			if text, failed := rigStudioCallTool(t, s, "mailbox.send", map[string]any{"to": "  " + destination + "  ", "content": "digest"}); failed {
				t.Fatal(text)
			}
		} else if res := runDo(t, s, key, fmt.Sprintf("return ws.mailbox.send({to:%q,content:'digest'});", destination)); responseIsError(res) {
			t.Fatal(doResponseText(res))
		}
	}
}

func TestMiniAssistantDirectAndCodeModeRefuseMutations(t *testing.T) {
	s, key, _ := miniMCPFixture(t)
	for _, name := range []string{"note.write", "git.commit", "mailbox.recv", "playbook.render", "conv.sessions", "conv.search", "conv.reveal", "fs.write", "config.set", "exec.run"} {
		if text, failed := rigStudioCallTool(t, s, name, map[string]any{}); !failed {
			t.Errorf("direct %s: %s", name, text)
		}
		if res := runDo(t, s, key, "return ws."+name+"({});"); !responseIsError(res) {
			t.Errorf("actual ws/do %s admitted: %s", name, doResponseText(res))
		}
		for _, opts := range []dispatchOptions{{preflight: true, doInner: true}, {doInner: true}} {
			raw, _ := json.Marshal(map[string]any{"name": name, "arguments": map[string]any{"session_key": key}})
			res := s.callToolInternal(context.Background(), request{ID: json.RawMessage("1"), Params: raw}, opts)
			if !responseIsError(res) {
				t.Errorf("inner %s preflight=%v admitted", name, opts.preflight)
			}
		}
	}
	if res := runDo(t, s, key, `return ws.git.status();`); responseIsError(res) {
		t.Fatal(doResponseText(res))
	}
}

func TestMiniAssistantConvGuest(t *testing.T) {
	host := &fakePeekHost{fakeConvHost: &fakeConvHost{}, target: wsdashboard.ConvPeekTarget{SessionID: "lead-a", Status: "active"}}
	s, key := companionPeekServer(t, host, wsagent.Record{Lead: true, CompanionRole: CompanionRoleMiniAssistant}, CompanionRoleMiniAssistant)
	ordinaryToolInventory(t, s)
	for _, name := range []string{convBoardTool, convWorkspaceTool, convHistoryTool, convReadTool} {
		if refusal := s.convAccessRefusal(name); refusal != "" {
			t.Fatal(refusal)
		}
	}
	if _, failed := invokeCompanionTestTool(t, s, convHistoryTool, map[string]any{"session_key": key, "session_id": "lead-a"}); failed {
		t.Fatal("guest history refused")
	}
	if !host.lastHistory.CallerCompanion || len(host.access) != 0 {
		t.Fatal("guest admission must preserve privacy without opt-in mutation")
	}
	if _, failed := invokeCompanionTestTool(t, s, convReadTool, map[string]any{"session_key": key, "session_id": "lead-a", "entry_id": "entry"}); failed {
		t.Fatal("guest read refused")
	}
	if !host.lastRead.CallerCompanion {
		t.Fatal("lost guest visibility")
	}
}

func TestMiniTierCatalogResidentResolution(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	calls := 0
	c := s.NewMiniTierCatalog(func(string) string { calls++; return "offline" })
	c.Refresh(key, "claude")
	count := calls
	for i := 0; i < 10; i++ {
		if _, err := c.Resolve(context.Background(), "", "claude", key); err == nil {
			t.Fatal("offline harness accepted")
		}
		c.AvailableHarnesses()
	}
	if calls != count {
		t.Fatal("resident reads probed availability")
	}
	if _, err := c.Resolve(context.Background(), "codex", "claude", "unknown-key"); err == nil {
		t.Fatal("cold key accepted")
	}
	c.mu.Lock()
	c.leads[key] = miniTierSnapshot{lead: "claude", tiers: map[string]miniTierEntry{"claude": {tier: wsagent.MiniResolvedTier{Harness: "claude", Model: "small-model"}}, "codex": {why: "unconfigured"}}}
	c.harnesses = []string{"claude"}
	c.mu.Unlock()
	got, err := c.Resolve(context.Background(), "", "claude", key)
	if err != nil || got.Harness != "claude" || got.Model != "small-model" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = c.Resolve(context.Background(), "codex", "claude", key); err == nil {
		t.Fatal("explicit unavailable harness fell back")
	}
	list := c.AvailableHarnesses()
	list[0] = "forged"
	if !reflect.DeepEqual(c.AvailableHarnesses(), []string{"claude"}) {
		t.Fatal("caller mutated cache")
	}
}

// A real hosted mini turn settles with PostChildMail installed. Joining
// the runner establishes that no deferred child mail can post after assertions.
func TestMiniAssistantPureLookupHasNoOwnerMailOrHolds(t *testing.T) {
	s, _ := doTestServer(t)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	backend := &batchTestBackend{procs: make(chan batchTestProcess, 4)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = backend
	var childMails atomic.Int32
	r := wsagent.NewRunner(wsagent.Options{
		Dir:      dir,
		Keys:     NewAgentKeyStore(),
		LeadKeys: NewAgentKeyStore(),
		Holders:  lifecycleHolders{},
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *wsagent.CollectionMailHold) error {
			childMails.Add(1)
			return PostChildMail(recipient, env, hold)
		},
	})
	r.Start(nil)
	t.Cleanup(r.Close)
	ownerState, err := r.CreateLead(wsagent.BackendClaude, s.root, wsagent.LeadOptions{Model: "fixture-small"})
	if err != nil {
		t.Fatal(err)
	}
	owner := ownerState.ID
	mailbox := (wsmailbox.Paths{}).Store()
	before, err := mailbox.LoadReply()
	if err != nil || len(before.Queues[owner]) != 0 {
		t.Fatalf("owner queue was not empty before lookup: %+v %v", before.Queues[owner], err)
	}
	st, err := r.CreateLead(wsagent.BackendClaude, s.root, wsagent.LeadOptions{CompanionRole: CompanionRoleMiniAssistant, MiniOwnerReplyID: owner, Model: "fixture-small"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Send(st.ID, "Look up the current branch; do not send a digest."); err != nil {
		t.Fatal(err)
	}
	proc := backend.next(t)
	backend.finish(proc.proc, "The branch is ready for review.")
	wstestutil.Wait(t, "mini lookup settles", func() (bool, string) {
		state, err := r.Get(st.ID)
		return err == nil && state.Status == wsagent.StatusIdle && !state.Holding, fmt.Sprintf("%+v %v", state, err)
	})
	rec, ok := r.RecordByReplyID(st.ID)
	if !ok || rec.Parent != nil || rec.TurnOpen || rec.LastTurn != nil || len(rec.Reports) != 0 {
		t.Fatalf("mini entered report/quota path: %+v", rec)
	}
	if held := r.CollectionRestoreState(owner); held != "" {
		t.Fatalf("owner collection holds: %s", held)
	}
	r.Close()
	if childMails.Load() != 0 {
		t.Fatalf("mini posted %d child mails", childMails.Load())
	}
	// Read the raw store, including held messages, rather than matching report
	// wording or consuming a filtered mailbox view. No source may post anything.
	after, err := mailbox.LoadReply()
	if err != nil || len(after.Queues[owner]) != 0 {
		t.Fatalf("lookup posted owner mail: %+v %v", after.Queues[owner], err)
	}
	ownerRecord, ok := r.RecordByReplyID(owner)
	if !ok || ownerRecord.TurnOpen || ownerRecord.LastTurn != nil || len(ownerRecord.Reports) != 0 || r.CollectionRestoreState(owner) != "" {
		t.Fatalf("lookup left owning lead quota/collection holds: %+v", ownerRecord)
	}
}

func TestMiniTierCatalogCanonicalPrecedenceRefreshAndNoIO(t *testing.T) {
	s, key := doTestServer(t)
	opts := s.sessionConfigOptions(key)
	for _, h := range []string{"claude", "codex"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "small", h, h+"-small", h, "low"); err != nil {
			t.Fatal(err)
		}
	}
	probes := 0
	catalog := s.NewMiniTierCatalog(func(h string) string {
		probes++
		if h == "claude" || h == "codex" {
			return ""
		}
		return "offline"
	})
	catalog.Refresh(key, "claude")
	for _, tc := range []struct{ explicit, want string }{{"", "claude"}, {"codex", "codex"}} {
		got, err := catalog.Resolve(context.Background(), tc.explicit, "claude", key)
		canonical, e := s.resolveAgentTier(tc.want+".small", tc.want, key, "claude")
		if err != nil || e != nil || got.Harness != canonical.Backend || got.Model != canonical.Model || got.Effort != canonical.Effort {
			t.Fatalf("%+v: %+v %v canonical=%+v %v", tc, got, err, canonical, e)
		}
	}
	for _, h := range []string{"unknown", "pi"} {
		_, err := catalog.Resolve(context.Background(), h, "claude", key)
		var unavailable *wsagent.MiniUnavailableError
		if !errors.As(err, &unavailable) || unavailable.Harness != h {
			t.Fatalf("%s: %v", h, err)
		}
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "small", "claude", "changed-model", "claude", "high"); err != nil {
		t.Fatal(err)
	}
	beforeProbes := probes
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 100; i++ {
		got, err := catalog.Resolve(context.Background(), "", "claude", key)
		if err != nil || got.Model != "claude-small" {
			t.Fatalf("read refreshed implicitly: %+v %v", got, err)
		}
		catalog.AvailableHarnesses()
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("resident reads touched files: %d", delta)
	}
	if probes != beforeProbes {
		t.Fatal("resident reads refreshed availability")
	}
	catalog.Refresh(key, "claude")
	got, err := catalog.Resolve(context.Background(), "", "claude", key)
	if err != nil || got.Model != "changed-model" || got.Effort != "high" {
		t.Fatalf("explicit refresh: %+v %v", got, err)
	}
	// Bare-small routing must never redirect the exact harness.small lookup.
	// Dotted names are parsed before aliases (TierGraph.Resolve), and
	// ParseTierAliases rejects dotted alias names.
	setRouting(t, s, `{"bare":{"small":"codex.small"}}`)
	catalog.Refresh(key, "claude")
	if got, err := catalog.Resolve(context.Background(), "", "claude", key); err != nil || got.Harness != "claude" || got.Model != "changed-model" {
		t.Fatalf("bare routing redirected exact harness: %+v %v", got, err)
	}
	t.Log("Resolve + AvailableHarnesses: 100 queries, 0 wrapper file operations; Linux fixture, not Windows syscall measurement")
}

// Only the opt-in and trusted ownership source are fixture adapters. The
// conversation index, registration/ring reader, and privacy guards are real.
type miniPrivacyConvHost struct{ *wsdashboard.Daemon }

func (miniPrivacyConvHost) ConvHistoryAccess(string) bool { return true }

type miniPrivacyOwner struct {
	wsdashboard.MiniAssistant
	id, owner string
}

func (m miniPrivacyOwner) IsMiniSession(id string) bool { return id == m.id }
func (m miniPrivacyOwner) VerifyMiniOwnership(owner, id string) error {
	if id == m.id && owner == m.owner {
		return nil
	}
	return errors.New("ownership mismatch")
}

func TestMiniAssistantRealDaemonPrivacyFromMCP(t *testing.T) {
	setupMailboxTestEnv(t)
	dir := filepath.Join(t.TempDir(), "dashboard")
	const target = "miniprivate0001"
	const owner = "minileadowner01"
	// Deliberately listed: the trusted mini marker must enforce privacy even
	// when a stale registration does not yet reflect the unlisted projection.
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: target, Hosted: true, Project: dir, Harness: "claude", RegisteredAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(wsdashboard.SessionDir(dir, target)), []wslive.RingEntry{{Kind: "user", Text: "private mini lookup"}}); err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "test", Sessions: NewDashboardSessionSource(), OnAgentsReady: func(d *wsdashboard.Daemon) { d.SetMiniAssistant(miniPrivacyOwner{id: target, owner: owner}, nil) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Close() })
	wstestutil.WaitSignal(t, "privacy daemon initial refresh", daemon.InitialRefreshDone())
	// Positive control proves the target and indexed transcript really exist.
	history, err := daemon.ConvHistory(context.Background(), wsdashboard.ConvHistoryRequest{SessionID: target, AllowMiniOwner: owner})
	if err != nil {
		t.Fatalf("owner adapter positive control: %v", err)
	}
	raw, _ := json.Marshal(history)
	if !strings.Contains(string(raw), "private mini lookup") {
		t.Fatalf("positive control lacks transcript: %s", raw)
	}
	for _, caller := range []struct{ name, role string }{{"other-lead", ""}, {"other-mini", CompanionRoleMiniAssistant}, {"ordinary", ""}} {
		t.Run(caller.name, func(t *testing.T) {
			root := t.TempDir()
			rec := wsagent.Record{ReplyID: "otherlead00001", Lead: true, CompanionRole: caller.role}
			server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Conversation: rec.ReplyID, Conv: miniPrivacyConvHost{daemon}, ConvHistoryAccess: true, RecordReader: newTestRecordReader(rec)})
			t.Cleanup(server.Close)
			server.descriptorResolved = true
			server.descriptor = connectionDescriptor{callFallback: true}
			key := mintCompanionTestKey(t, server, root, caller.role)
			for _, name := range []string{convHistoryTool, convReadTool} {
				args := map[string]any{"session_key": key, "session_id": target}
				if name == convReadTool {
					args["entry_id"] = "0"
				}
				if text, failed := rigStudioCallTool(t, server, name, args); !failed || !strings.Contains(text, "not found") {
					t.Fatalf("%s: %v %s", name, failed, text)
				}
				payload, _ := json.Marshal(args)
				res := runDo(t, server, key, "return ws."+name+"("+string(payload)+");")
				if !responseIsError(res) || !strings.Contains(doResponseText(res), "not found") {
					t.Fatalf("Code Mode %s: %s", name, doResponseText(res))
				}
			}
		})
	}
}

func TestMiniAssistantStateBuiltinsFailClosedBeforeAllocation(t *testing.T) {
	s, key, _ := miniMCPFixture(t)
	caller, ok := s.lookupSession(key)
	if !ok {
		t.Fatal("mini key missing")
	}
	bridge := &doStateBridge{server: s, callerKey: key, caller: caller}
	if got := bridge.Authority(); got != (wsdo.StateAuthority{}) {
		t.Fatalf("mini state authority: %+v", got)
	}
	scripts := []string{
		`ws.local.get("k")`, `ws.local.keys()`, `ws.local.set("k",1)`, `ws.local.del("k")`, `ws.local.clear()`,
		`ws.global.get("k")`, `ws.global.getWithRev("k")`, `ws.global.keys()`, `ws.global.set("k",1)`, `ws.global.del("k")`, `ws.global.update("k",()=>1)`,
	}
	for _, script := range scripts {
		res := runDo(t, s, key, "return "+script+";")
		if !responseIsError(res) || !strings.Contains(doResponseText(res), "state authority does not permit") {
			t.Fatalf("%s: %s", script, doResponseText(res))
		}
	}
	// The host boundary must independently refuse even if a script adapter is
	// replaced or bypassed. None of these calls may resolve the clone directory.
	for _, scope := range []string{wsdo.StateScopeLocal, wsdo.StateScopeGlobal} {
		if _, _, _, err := bridge.Get(context.Background(), scope, "k"); err == nil {
			t.Fatal("Get admitted")
		}
		if _, err := bridge.Keys(context.Background(), scope, ""); err == nil {
			t.Fatal("Keys admitted")
		}
		if _, err := bridge.Set(context.Background(), scope, "k", "1", nil); err == nil {
			t.Fatal("Set admitted")
		}
		if _, err := bridge.Delete(context.Background(), scope, "k", nil); err == nil {
			t.Fatal("Delete admitted")
		}
		if _, err := bridge.Clear(context.Background(), scope); err == nil {
			t.Fatal("Clear admitted")
		}
	}
	if bridge.dirDone || bridge.store != nil {
		t.Fatal("denied state operation resolved storage")
	}
	assertNoDoStateDB(t, s)
}

func TestMiniAssistantStateRestrictionPreservesOrdinaryAndWork(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	for _, tc := range []struct {
		role string
		want wsdo.StateAuthority
	}{
		{"", wsdo.StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true, GlobalWrite: true}},
		{CompanionRoleWork, wsdo.StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true}},
		{CompanionRoleBody, wsdo.StateAuthority{LocalRead: true, GlobalRead: true}},
	} {
		if got := s.doStateAuthority(sessionEntry{scope: roleLead, companionRole: tc.role}); got != tc.want {
			t.Fatalf("%q: %+v != %+v", tc.role, got, tc.want)
		}
	}
	// Exercise the unchanged ordinary/work paths against the same real store.
	doValue(t, runDo(t, s, key, `ws.global.set("shared",7); ws.local.set("mine",3); return ws.local.get("mine");`))
	work := mintCompanionTestKey(t, s, s.root, CompanionRoleWork)
	got := doValue(t, runDo(t, s, work, `ws.local.set("work",9); return [ws.global.get("shared"),ws.local.get("work")];`))
	if !reflect.DeepEqual(got, []any{float64(7), float64(9)}) {
		t.Fatalf("work state changed: %+v", got)
	}
}
