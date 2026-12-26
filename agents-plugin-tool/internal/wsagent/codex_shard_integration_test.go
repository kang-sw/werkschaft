package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Run real runner admissions and CodexBackend handshakes. Only the holder
// pool and app-server are synthetic. No executable is launched or probed.
type codexShardHarness struct {
	*leadHarness
	host    *shardFakeHolders
	mailLog *reports
	home    string
}

func newCodexShardHarness(t *testing.T) *codexShardHarness {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	slots := wscred.NewAccountSlotRegistry(filepath.Join(home, wscred.AccountSlotsFileName))
	t.Cleanup(slots.Close)
	for _, id := range []string{"slot-a", "slot-b"} {
		dir := filepath.Join(home, id)
		writeTestCodexAuth(t, dir, "synthetic-"+id)
		t.Cleanup(func() { clearCodexSessionChoices(dir) })
		if _, err := slots.AddSlot(wscred.AccountSlot{ID: id, Harness: BackendCodex, Label: id, ConfigDir: dir, Managed: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := slots.SetActive(BackendCodex, "slot-a"); err != nil {
		t.Fatal(err)
	}

	h, fake := newCodexLeadHarness(t)
	f := &codexShardHarness{leadHarness: h, host: newShardFakeHolders(t), mailLog: &reports{}, home: home}
	h.holders, h.opts.Holders = f.host.fakeHolders, f.host
	h.opts.AccountSlots, h.opts.ExplicitHome = slots, home
	h.opts.ChildMail = f.mailLog.add
	reg := h.opts.Backends[BackendCodex]
	reg.Backend = CodexBackend{Command: fakeCodexCommand(t)}
	reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, true
	reg.WorkerProfile = AgentWorkerProfile(BackendCodex)
	h.opts.Backends[BackendCodex] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "synthetic-model", BackendCodex, "low"); err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCodexAppServerMultiplexer, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}

	// codexFake normally uses one fixed thread and an environment bearer.
	// Authenticate during open, before replying, just as an HTTP MCP client
	// would. Scope new thread and turn IDs to their virtual holders.
	f.host.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		switch method {
		case "thread/start", "thread/resume":
			auth, _ := jsonAt(params, "config", "mcp_servers", "ws", "http_headers", "Authorization").(string)
			token, bearer := strings.CutPrefix(auth, "Bearer ")
			hello, _, ok := h.runner.ResolveMCPToken(token)
			if !bearer || !ok || hello.OwnerPID <= 0 {
				return "", "invalid shard thread credentials", true
			}
			if hello.Env[EnvHostedSession] == "1" {
				row, err := wsdashboard.ReadRegistration(h.dir, hello.Conversation)
				if err != nil || row.HostPID != hello.OwnerPID {
					return "", "host PID unavailable at thread admission", true
				}
			}
			result, msg, ok := fake.answer(holder, method, params)
			if method == "thread/start" {
				result = strings.Replace(result, "codex-s1", "thread-"+holder, 1)
			}
			return result, msg, ok
		case "turn/start":
			turn := map[string]any{"id": "turn-" + holder, "status": "inProgress"}
			f.host.out(holder, codexSyntheticNotification("turn/started", map[string]any{"threadId": jsonAt(params, "threadId"), "turn": turn}))
			return jsonLine(map[string]any{"turn": turn}), "", true
		}
		return fake.answer(holder, method, params)
	}
	f.startRunner()
	return f
}

func (f *codexShardHarness) startRunner() {
	r := NewRunner(f.opts)
	f.runner = r
	r.shardVersions.probe = func(context.Context, []string, []string, string) string { return "codex-cli 0.177.1" }
	r.SetEndpoint(codexSyntheticEndpoint)
	r.Start(func(string, string) { f.notes.Add(1) })
	f.t.Cleanup(r.Close)
	f.t.Cleanup(f.host.drain)
	wstestutil.WaitSignal(f.t, "Codex shard runner rejoin", r.rejoined)
}

func (f *codexShardHarness) startLead(slot string) Record {
	f.t.Helper()
	id := f.lead(BackendCodex, LeadOptions{AccountSlotID: slot}).ID
	f.send(id, "lead work")
	return f.openTurn(id)
}

func (f *codexShardHarness) startWorker() Record {
	f.t.Helper()
	dir, err := os.MkdirTemp(f.root, "worker-")
	if err != nil {
		f.t.Fatal(err)
	}
	caller := verifiedLeadCaller(leadParent.ReplyID, f.root, BackendCodex, f.opts.Config)
	res, err := f.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "worker work", Tier: "codex.small", Authority: "workdir-write", Cwd: dir})
	if err != nil {
		f.t.Fatal(err)
	}
	rec := f.openTurn(agentID(res.Address))
	if !rec.TurnOpen || rec.workDir() != dir {
		f.t.Fatal("worker did not open in its requested directory")
	}
	return rec
}

func (f *codexShardHarness) openTurn(id string) Record {
	f.t.Helper()
	holder := f.holder(id)
	eventually(f.t, "Codex turn/start", func() bool { return len(f.host.acpInputs(holder, "turn/start")) == 1 })
	codexApplied(f.t, f.leadHarness, id, holder)
	rec := f.record(id)
	if !f.turnOpen(id) || rec.SessionID == "" || jsonAt(f.host.acpInputs(holder, "turn/start")[0], "threadId") != rec.SessionID {
		f.t.Fatal("turn not bound to recorded Codex thread")
	}
	return rec
}

func (f *codexShardHarness) checkThread(rec Record, method string) {
	f.t.Helper()
	holder := rec.HolderID
	key, ok := f.host.shardKeyFor(holder)
	if !ok || key.Harness != BackendCodex || key.Slot != rec.AccountSlotID || key.Profile == "" {
		f.t.Fatalf("wrong shard for %s: %+v", holder, key)
	}
	spawn := f.host.spawned(holder)
	if spawn.Cwd != f.home || spawn.Cwd == rec.workDir() || spawn.Env["CODEX_HOME"] != filepath.Join(f.home, key.Slot) || !slices.Contains(spawn.Argv, "thread_unload_delay_secs=0") {
		f.t.Fatalf("wrong host cwd, home or arguments on %s", holder)
	}
	for name := range spawn.Env {
		if strings.HasPrefix(name, "WS_HOSTED_") || name == EnvMCPSessionToken || name == EnvAgentSessionKey || name == wsharnessenv.WorkerToken {
			f.t.Fatalf("host inherited %s", name)
		}
	}
	if marker, set := spawn.Env[wsharnessenv.WorkerMarker]; set == rec.Lead || set && marker != "1" {
		f.t.Fatalf("wrong worker marker %q (set %v) on %s", marker, set, holder)
	}
	opens := f.host.acpInputs(holder, method)
	if len(opens) != 1 || jsonAt(opens[0], "cwd") != rec.workDir() {
		f.t.Fatalf("expected one %s in the conversation cwd on %s", method, holder)
	}
	server, _ := jsonAt(opens[0], "config", "mcp_servers", "ws").(map[string]any)
	headers, _ := server["http_headers"].(map[string]any)
	if _, legacy := server["bearer_token_env_var"]; legacy || server["url"] != rec.MCPURL || headers["Authorization"] != "Bearer "+rec.MCPToken {
		f.t.Fatalf("wrong %s MCP configuration on %s", method, holder)
	}
	if method == "thread/resume" && jsonAt(opens[0], "threadId") != rec.SessionID {
		f.t.Fatal("resume changed native thread")
	}
	f.checkHello(rec)
}

func (f *codexShardHarness) checkHello(rec Record) {
	f.t.Helper()
	hello, _, ok := f.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || rec.WSKey == "" || hello.Conversation != rec.ReplyID || hello.Cwd != rec.workDir() || hello.OwnerPID != rec.HostPID || rec.HostPID <= 0 {
		f.t.Fatalf("wrong MCP identity for %s", rec.HolderID)
	}
	if rec.Lead {
		if hello.Env[EnvHostedSession] != "1" || hello.Env[EnvHostedSessionKey] != rec.WSKey || hello.Env[EnvHostedSessionRow] != wsdashboard.RegistrationPath(f.dir, rec.ReplyID) {
			f.t.Fatal("missing hosted identity in lead hello")
		}
	} else if hello.Env[EnvAgentSessionKey] != rec.WSKey || hello.Env[EnvHostedSessionKey] != "" {
		f.t.Fatal("wrong worker hello or inherited hosted key")
	}
}

func (f *codexShardHarness) endTurn(rec Record, info string) {
	turn := map[string]any{"id": "turn-" + rec.HolderID, "status": "completed", "items": []any{map[string]any{"type": "agentMessage", "id": "reply", "text": "done " + rec.HolderID}}}
	if info != "" {
		turn["status"] = "failed"
		turn["error"] = map[string]any{"message": "synthetic " + info, "codexErrorInfo": info}
	}
	f.host.out(rec.HolderID, codexSyntheticNotification("turn/completed", map[string]any{"threadId": rec.SessionID, "turn": turn}))
}

func TestCodexShardRunnerLeadWorker(t *testing.T) {
	f := newCodexShardHarness(t)
	lead, worker := f.startLead("slot-a"), f.startWorker()
	lead2, worker2 := f.startLead("slot-a"), f.startWorker()
	for _, rec := range []Record{lead, worker, lead2, worker2} {
		f.checkThread(rec, "thread/start")
	}
	launches := f.host.launches()
	if len(launches) != 4 || launches[0].key != launches[2].key || launches[1].key != launches[3].key || launches[0].key.Profile == launches[1].key.Profile {
		t.Fatal("shard keys did not split by role alone")
	}
	if lead.HostPID == worker.HostPID || lead.HostPID != lead2.HostPID || worker.HostPID != worker2.HostPID || lead.HolderID == lead2.HolderID || worker.HolderID == worker2.HolderID {
		t.Fatal("shards were not shared per role through distinct holders")
	}
	if lead.SessionID == worker.SessionID || lead.MCPToken == worker.MCPToken || lead.workDir() == worker.workDir() {
		t.Fatal("lead and worker must have distinct threads, bearers and working directories")
	}
	f.endTurn(lead, "")
	f.idle(lead.ReplyID)
	if !f.turnOpen(worker.ReplyID) {
		t.Fatal("lead completion settled its sibling")
	}
	f.endTurn(worker, "")
	eventually(t, "worker completed", func() bool { return len(f.mailLog.lead()) == 1 })
	if got := ringTexts(f.ring(lead.ReplyID), wslive.RingReply); !slices.Equal(got, []string{"done " + lead.HolderID}) {
		t.Fatalf("lead replies %q", got)
	}
	if !strings.Contains(f.mailLog.lead()[0].env.Content, "done "+worker.HolderID) {
		t.Fatal("worker result did not reach parent")
	}
}

func TestCodexShardRunnerWorkerSteerEcho(t *testing.T) {
	f := newCodexShardHarness(t)
	worker := f.startWorker()
	holder := worker.HolderID
	const prose = "Check authorization: denied on staging"
	const steered = "(parent) " + prose
	eventually(t, "the worker mailbox watch", func() bool { return f.mail.watched(worker.WSKey) })
	f.mail.deliverFrom(worker.WSKey, leadParent.ReplyID, prose)
	eventually(t, "the Codex worker steer write", func() bool {
		return len(f.host.acpInputs(holder, "turn/steer")) == 1
	})
	calls := f.host.acpInputs(holder, "turn/steer")
	var req struct {
		Input []struct{ Type, Text string } `json:"input"`
	}
	if len(calls) != 1 || json.Unmarshal(calls[0], &req) != nil || len(req.Input) != 1 ||
		req.Input[0].Type != "text" || req.Input[0].Text != steered {
		t.Fatalf("worker steer input = %s, want %q", calls, steered)
	}
	eventually(t, "the persisted worker steer", func() bool {
		rec, err := f.readRecord(worker.ReplyID)
		return err == nil && len(rec.Steered) == 1 && rec.Steered[0].Text == steered
	})
	f.host.out(holder, codexSyntheticNotification("item/started", map[string]any{
		"threadId": worker.SessionID,
		"turnId":   "turn-" + holder,
		"item": map[string]any{
			"id": "steered-user", "type": "userMessage",
			"content": []any{map[string]any{"type": "text", "text": steered}},
		},
	}))
	eventually(t, "the worker steer taken once unaltered", func() bool {
		rec, err := f.readRecord(worker.ReplyID)
		return err == nil && rec.SteerAnswers == 1 && len(rec.Steered) == 0 &&
			rec.Drained == rec.Sends && len(rec.Reports) == 0
	})
	if calls := f.host.acpInputs(holder, "turn/steer"); len(calls) != 1 {
		t.Fatalf("worker steer writes = %d, want 1", len(calls))
	}
	if starts := f.host.acpInputs(holder, "turn/start"); len(starts) != 1 {
		t.Fatalf("worker turns = %d, want 1", len(starts))
	}
}

func (f *codexShardHarness) replacement(old Record, method string) Record {
	f.t.Helper()
	eventually(f.t, "replacement thread admitted", func() bool {
		rec, err := f.readRecord(old.ReplyID)
		return err == nil && rec.HolderID != "" && rec.HolderID != old.HolderID && rec.SessionID != "" && rec.MCPHolder == rec.HolderID
	})
	f.quiesce(old.ReplyID)
	rec := f.record(old.ReplyID)
	f.checkThread(rec, method)
	if rec.WSKey != old.WSKey || rec.MCPToken == old.MCPToken || (rec.SessionID == old.SessionID) != (method == "thread/resume") {
		f.t.Fatalf("unexpected identity after %s", method)
	}
	if _, _, ok := f.runner.ResolveMCPToken(old.MCPToken); ok {
		f.t.Fatal("retired holder token still resolves")
	}
	return rec
}

func TestCodexShardRunnerSlotSwitch(t *testing.T) {
	for _, mode := range []string{"manual", "preflight_fallback", "pending_after_quota"} {
		t.Run(mode, func(t *testing.T) {
			f := newCodexShardHarness(t)
			a, b := f.startLead("slot-a"), f.startLead("slot-b")
			f.checkThread(a, "thread/start")
			f.checkThread(b, "thread/start")
			if a.HostPID == b.HostPID || a.AccountSlotID != "slot-a" || b.AccountSlotID != "slot-b" {
				t.Fatal("two Codex homes did not get separate hosts")
			}
			id := a.ReplyID
			method := "thread/start"
			if mode == "pending_after_quota" {
				if _, err := f.runner.QueueConversationAccountSlot(id, "slot-b"); err != nil {
					t.Fatal(err)
				}
				f.endTurn(a, "usageLimitExceeded")
				codexApplied(t, f.leadHarness, id, a.HolderID)
				paused := f.record(id)
				if fail := f.state(id).Failure; fail == nil || fail.Kind != wslive.NoticeUsageLimit || f.turnOpen(id) {
					t.Fatal("quota notice did not pause the lead")
				}
				if paused.AccountSlotID != "slot-a" || paused.PendingAccountSlotID != "slot-b" || paused.HolderID != a.HolderID || paused.HostPID != a.HostPID || len(f.host.launches()) != 2 || len(f.host.acpInputs(a.HolderID, "turn/start")) != 1 {
					t.Fatal("quota notice switched slots, changed the pending choice or replayed the turn")
				}
				f.checkHello(a)
				f.sendCommand(id, "clear", "")
			} else {
				f.endTurn(a, "")
				f.idle(id)
				writeTestCodexRollout(t, filepath.Join(f.home, "slot-a"), a.SessionID)
				want := "restarted_2a"
				if mode == "preflight_fallback" {
					if err := os.Remove(filepath.Join(f.home, "slot-b", "auth.json")); err != nil {
						t.Fatal(err)
					}
					want = "rotated_2b"
				} else {
					method = "thread/resume"
				}
				result, err := f.runner.SwitchConversationAccountSlotNow(id, "slot-b")
				if err != nil || result.Mode != want {
					t.Fatalf("manual switch = %s, %v, want %s", result.Mode, err, want)
				}
			}
			moved := f.replacement(a, method)
			if moved.AccountSlotID != "slot-b" || moved.PendingAccountSlotID != "" || moved.HostPID != b.HostPID || moved.MCPToken == b.MCPToken || len(f.host.launches()) != 3 {
				t.Fatal("lead did not move to the existing slot B shard")
			}
			if mode == "manual" {
				// Even an authenticated native resume can fail on first use.
				// The fallback must rotate only this thread on the target shard.
				f.send(id, "verify resumed session")
				f.openTurn(id)
				f.endTurn(moved, "unauthorized")
				fresh := f.replacement(moved, "thread/start")
				if fresh.HostPID != b.HostPID || fresh.AccountSlotID != "slot-b" {
					t.Fatal("post-resume rejection left slot B's shard")
				}
			}
			f.checkHello(b)
			if !f.turnOpen(b.ReplyID) {
				t.Fatal("switch disturbed slot B's in-flight turn")
			}
		})
	}
}
