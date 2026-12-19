package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type batchTestProcess struct {
	key, token string
	proc       *lifecycleProcess
}

type batchTestBackend struct {
	lifecycleBackend
	procs chan batchTestProcess
}

func (b *batchTestBackend) Start(ctx context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	p, err := b.lifecycleBackend.Start(ctx, spec)
	if err == nil {
		b.procs <- batchTestProcess{key: spec.WSMCP.Env[wsagent.EnvAgentSessionKey], token: spec.WSMCP.Env[wsagent.EnvPiToken], proc: p.(*lifecycleProcess)}
	}
	return p, err
}

func (b *batchTestBackend) next(t *testing.T) batchTestProcess {
	t.Helper()
	var p batchTestProcess
	wstestutil.Wait(t, "batch process start", func() (bool, string) {
		select {
		case p = <-b.procs:
			return true, ""
		default:
			return false, "no process started"
		}
	})
	return p
}

func (b *batchTestBackend) finish(p *lifecycleProcess, text string) {
	p.events <- wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
	p.events <- wsagent.Event{TurnEnd: true}
}

func batchObject(prompt string) map[string]any {
	return map[string]any{"prompt": prompt, "tier": "small", "authority": "read-only"}
}

func batchToolResult(t *testing.T, s *Server, key string, args map[string]any) wsagent.AgentBatchResult {
	t.Helper()
	raw := callToolWithKey(t, s, 20, key, spawnBatchTool, args)
	var got wsagent.AgentBatchResult
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("batch response = %q (%v)", raw, err)
	}
	return got
}

type batchChildMailCall struct {
	recipient string
	env       wsmailbox.Envelope
	hold      *wsagent.CollectionMailHold
}

type batchTestFixture struct {
	piFixture
	dir     string
	backend *batchTestBackend
	runner  *wsagent.Runner
	daemon  *httptest.Server
	posted  chan batchChildMailCall
}

func newBatchTestFixture(t *testing.T) *batchTestFixture {
	t.Helper()
	f := agentLeadFixture(t, wsManifests(), nil)
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	backend := &batchTestBackend{procs: make(chan batchTestProcess, 16)}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = backend
	posted := make(chan batchChildMailCall, 16)
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Keys: NewAgentKeyStore(), TierRoles: PackagedTierRoles,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "fixture"}, nil },
		ChildMail: func(recipient string, env wsmailbox.Envelope, hold *wsagent.CollectionMailHold) error {
			if err := PostChildMail(recipient, env, hold); err != nil {
				return err
			}
			posted <- batchChildMailCall{recipient: recipient, env: env, hold: hold}
			return nil
		},
		RenderAgentPlaybook: func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: caller.Harness}, caller, ref, resolve)
		},
	})
	daemon := httptest.NewServer(runner.Handler())
	t.Cleanup(daemon.Close)
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	t.Cleanup(runner.Close)
	f.server.agents, f.server.callerBinding = runner, runner
	return &batchTestFixture{piFixture: f, dir: dir, backend: backend, runner: runner, daemon: daemon, posted: posted}
}

func (f *batchTestFixture) nextChildMail(t *testing.T) batchChildMailCall {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case m := <-f.posted:
		return m
	case <-timer.C:
		t.Fatal("no child mail posted")
		return batchChildMailCall{}
	}
}

func TestAgentBatchLocalAndForwarded(t *testing.T) {
	bf := newBatchTestFixture(t)
	f := bf.piFixture
	dir, backend, runner, daemon := bf.dir, bf.backend, bf.runner, bf.daemon
	parentID := wsmailbox.ReplyID(f.key)
	items := []any{
		batchObject("plain"),
		map[string]any{"playbook": "code-review-lite", "prompt": "default reviewer"},
		map[string]any{"playbook": "code-review-lite:large", "prompt": "large reviewer"},
		map[string]any{"playbook": nil, "prompt": "does not use plain", "tier": "small", "authority": "read-only"},
		map[string]any{"playbook": "", "prompt": "empty playbook"},
		map[string]any{"playbook": "code-review-lite:giant", "prompt": "bad size"},
		map[string]any{"playbook": "code-review-lite", "prompt": "incompatible", "system_prompt_path": "fixture"},
		map[string]any{"playbook": "code-review-lite", "prompt": "own envelope", "session_key": nil},
		map[string]any{"prompt": "own envelope", "tier": "small", "authority": "read-only", "session_key": "unused"},
		map[string]any{"playbook": "code-review-lite", "prompt": "own format", "format": nil},
		map[string]any{"prompt": "own format", "tier": "small", "authority": "read-only", "format": "json"},
		map[string]any{"prompt": "bad worktree", "tier": "small", "authority": "read-only", "worktree": "missing"},
		map[string]any{"prompt": "bad authority", "tier": "small", "authority": "no"},
	}
	out := batchToolResult(t, f.server, f.key, map[string]any{"agents": items, "collect": true, "timeout_sec": 60})
	if len(out.Results) != len(items) || out.Collection == nil || out.Collection.Mode != wsagent.CollectionTurnDone || len(out.Collection.Members) != 3 || out.Collection.TimeoutSec != 60 {
		t.Fatalf("local batch = %+v", out)
	}
	for i, item := range out.Results {
		if i < 3 {
			if !item.OK || item.ID != out.Collection.Members[i] || item.Address != "id:"+item.ID {
				t.Fatalf("success %d = %+v", i, item)
			}
		} else if item.OK || item.Error == "" {
			t.Fatalf("failure %d = %+v", i, item)
		}
	}
	if out.Results[7].Error != out.Results[8].Error || out.Results[9].Error != out.Results[10].Error {
		t.Fatalf("envelope errors differ by item type: %+v", out.Results)
	}
	plain, ok := runner.RecordByReplyID(out.Results[0].ID)
	if !ok {
		t.Fatal("plain member missing")
	}
	var token string
	for range 3 {
		started := backend.next(t)
		if started.key == plain.WSKey {
			token = started.token
		}
	}
	if token == "" {
		t.Fatal("plain worker launched without a token")
	}
	worker := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: wsagent.BackendClaude, CallerBinding: runner,
		Env: append(os.Environ(), wsagent.EnvPiToken+"="+token, wsagent.EnvPiEndpoint+"="+daemon.URL, envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ",")),
	})
	t.Cleanup(worker.Close)
	forward := batchToolResult(t, worker, plain.WSKey, map[string]any{
		"agents":  []any{batchObject("nested plain"), map[string]any{"playbook": "code-review-lite:small", "prompt": "nested review"}, map[string]any{"playbook": false, "prompt": "bad"}},
		"collect": true,
	})
	if len(forward.Results) != 3 || !forward.Results[0].OK || !forward.Results[1].OK || forward.Results[2].OK || forward.Collection == nil {
		t.Fatalf("forwarded batch = %+v", forward)
	}
	if got := callToolWithKey(t, worker, 25, plain.WSKey, collectionReleaseTool, map[string]any{"id": forward.Collection.ID}); !strings.Contains(got, forward.Collection.ID) {
		t.Fatalf("forwarded release = %q", got)
	}

	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	for i := 0; i < 2; i++ {
		mustSend(t, worker, 30+i, plain.WSKey, "id:"+parentID, "intermediate collected")
	}
	select {
	case <-sub.Hard():
		t.Fatal("held member mail caused a wake")
	default:
	}
	mail := NewLeadMailbox(dir)
	if got, err := mail.Drain(f.root, f.key, nil); err != nil || len(got) != 0 {
		t.Fatalf("automatic drain before release=%+v, %v", got, err)
	}
	if got := callToolWithKey(t, f.server, 40, f.key, "mailbox.recv", nil); strings.Count(got, "intermediate collected") != 2 {
		t.Fatalf("explicit pull did not bypass collection: %s", got)
	}
	mustSend(t, worker, 42, plain.WSKey, "id:"+parentID, "released by hand")
	if got := callToolWithKey(t, f.server, 43, f.key, "workflow_state", nil); !strings.Contains(got, out.Collection.ID) || !strings.Contains(got, "1 held entries") {
		t.Fatalf("workflow state omitted the live group: %s", got)
	}
	if got := callToolWithKey(t, f.server, 44, f.key, collectionReleaseTool, map[string]any{"id": out.Collection.ID}); !strings.Contains(got, out.Collection.ID) {
		t.Fatalf("release = %q", got)
	}
	select {
	case <-sub.Hard():
	default:
		t.Fatal("release did not wake the parent")
	}
	if got, err := mail.Drain(f.root, f.key, nil); err != nil || len(got) != 1 || !strings.Contains(got[0].Text, "released by hand") {
		t.Fatalf("released automatic drain=%+v, %v", got, err)
	}
	select {
	case <-sub.Hard():
		t.Fatal("release produced an extra wake")
	default:
	}
	if got := batchToolResult(t, f.server, f.key, map[string]any{"agents": []any{map[string]any{"playbook": false}}, "collect": true}); got.Collection != nil || len(got.Results) != 1 || got.Results[0].OK {
		t.Fatalf("all-failed batch = %+v", got)
	}
	plainOut := batchToolResult(t, f.server, f.key, map[string]any{"agents": []any{batchObject("independent")}, "mode": "ignored"})
	if plainOut.Collection != nil || !plainOut.Results[0].OK {
		t.Fatalf("independent batch = %+v", plainOut)
	}
	// Consume the two nested starts and the independent start before the
	// report test creates and settles two more direct children.
	for range 3 {
		backend.next(t)
	}
	reports := batchToolResult(t, f.server, f.key, map[string]any{"agents": []any{batchObject("report one"), batchObject("report two")}, "collect": true, "mode": "any_mail"})
	if reports.Collection == nil {
		t.Fatalf("reports batch = %+v", reports)
	}
	first := backend.next(t)
	second := backend.next(t)
	firstID, secondID := wsmailbox.ReplyID(first.key), wsmailbox.ReplyID(second.key)
	backend.finish(first.proc, "completion one")
	firstMail := bf.nextChildMail(t)
	if firstMail.recipient != parentID || firstMail.env.From != "" || firstMail.env.ReplyTo != wsmailbox.ReplyIDPrefix+firstID || firstMail.env.Content != "completion one" || !firstMail.hold.Captured() {
		t.Fatalf("first child mail = %+v", firstMail)
	}
	wstestutil.Wait(t, "one queued report", func() (bool, string) {
		state := runner.CollectionRestoreState(parentID)
		st, err := runner.Get(firstID)
		return err == nil && st.Status == wsagent.StatusIdle && !st.Holding && strings.Contains(state, "1 held entries"), state
	})
	if got, err := mail.Drain(f.root, f.key, nil); err != nil || len(got) != 0 {
		t.Fatalf("completion leaked before the second member: %v %v", got, err)
	}
	// A settled member can run again while its sibling is still pending.
	if _, err := runner.Send(firstID, "follow up"); err != nil {
		t.Fatal(err)
	}
	// Send admits asynchronously; wait until the fixture receives the turn
	// before emitting its completion events.
	wstestutil.Wait(t, "follow-up sent to process", func() (bool, string) {
		_, sends := backend.counts()
		for _, text := range sends {
			if strings.Contains(text, "follow up") {
				return true, ""
			}
		}
		return false, "follow up not sent yet"
	})
	backend.finish(first.proc, "follow-up completion")
	followUpMail := bf.nextChildMail(t)
	if followUpMail.recipient != parentID || followUpMail.env.Content != "follow-up completion" || !followUpMail.hold.Captured() {
		t.Fatalf("follow-up child mail = %+v", followUpMail)
	}
	wstestutil.Wait(t, "follow-up held report", func() (bool, string) {
		state := runner.CollectionRestoreState(parentID)
		st, err := runner.Get(firstID)
		return err == nil && st.Status == wsagent.StatusIdle && !st.Holding && strings.Contains(state, "2 held entries"), state
	})
	select {
	case <-sub.Hard():
		t.Fatal("follow-up completion woke early")
	default:
	}
	mustSend(t, worker, 48, plain.WSKey, "id:"+parentID, "after manual release")
	// This sender's original collection was manually released above.
	select {
	case <-sub.Hard():
	default:
		t.Fatal("post-release mail did not wake")
	}
	if got, err := mail.Drain(f.root, f.key, nil); err != nil || len(got) != 1 {
		t.Fatalf("post-release drain=%v %v", got, err)
	}
	select {
	case <-sub.Hard():
		t.Fatal("follow-up completion woke early")
	default:
	}
	backend.finish(second.proc, "completion two")
	secondMail := bf.nextChildMail(t)
	if secondMail.recipient != parentID || secondMail.env.ReplyTo != wsmailbox.ReplyIDPrefix+secondID || secondMail.env.Content != "completion two" {
		t.Fatalf("second child mail = %+v", secondMail)
	}
	wstestutil.WaitSignal(t, "collected reports woke parent", sub.Hard())
	got, err := mail.Drain(f.root, f.key, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("duplicate callback or missing report: %v %v", got, err)
	}
	for i, want := range []struct {
		sender, text string
	}{
		{firstID, "completion one"},
		{firstID, "follow-up completion"},
		{secondID, "completion two"},
	} {
		if got[i].Sender != want.sender || !strings.Contains(got[i].Text, want.text) {
			t.Fatalf("drained[%d] = %+v, want sender=%s text=%q", i, got[i], want.sender, want.text)
		}
	}
	for i, params := range []map[string]any{
		{"agents": []any{}},
		{"agents": []any{batchObject("x")}, "timeout_sec": 0},
		{"agents": []any{batchObject("x")}, "timeout_sec": 1.5},
	} {
		params["session_key"] = f.key
		raw := callToolOnce(t, f.server, 50+i, spawnBatchTool, params)
		if !toolIsError(t, raw) {
			t.Fatalf("invalid envelope was accepted: %s", raw)
		}
	}
}

func TestAgentBatchCollectionModesPostChildMail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		workerMail bool
		mode       wsagent.CollectionMode
		betaFail   bool
		wantBeta   string
		wantStatus string
	}{
		{name: "auto_turn_done", mode: wsagent.CollectionTurnDone, betaFail: true, wantBeta: "turn failed: boom", wantStatus: wsagent.TurnFailed},
		{name: "auto_any_mail", mode: wsagent.CollectionAnyMail, betaFail: false, wantBeta: "(no final message)", wantStatus: wsagent.TurnDone},
		{name: "worker_turn_done", workerMail: true, mode: wsagent.CollectionTurnDone, betaFail: true, wantBeta: "turn failed: boom", wantStatus: wsagent.TurnFailed},
		{name: "worker_any_mail", workerMail: true, mode: wsagent.CollectionAnyMail, wantBeta: "(no final message)", wantStatus: wsagent.TurnDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bf := newBatchTestFixture(t)
			parentID := wsmailbox.ReplyID(bf.key)
			out := batchToolResult(t, bf.server, bf.key, map[string]any{
				"agents":  []any{batchObject("alpha"), batchObject("beta")},
				"collect": true,
				"mode":    string(tc.mode),
			})
			if out.Collection == nil || out.Collection.Mode != tc.mode || len(out.Collection.Members) != 2 {
				t.Fatalf("batch = %+v", out)
			}
			alphaID, betaID := out.Results[0].ID, out.Results[1].ID
			var alpha, beta batchTestProcess
			for range 2 {
				p := bf.backend.next(t)
				if wsmailbox.ReplyID(p.key) == alphaID {
					alpha = p
				} else {
					beta = p
				}
			}
			sub := wswake.Mailbox.Subscribe()
			t.Cleanup(sub.Close)
			mail := NewLeadMailbox(bf.dir)

			alphaText := "alpha final"
			if tc.workerMail {
				alphaText = "alpha interactive mail"
				worker := NewServerWithOptions(ServerOptions{
					Root: bf.root, Version: "test", Harness: wsagent.BackendClaude, CallerBinding: bf.runner,
					Env: append(os.Environ(), wsagent.EnvPiToken+"="+alpha.token, wsagent.EnvPiEndpoint+"="+bf.daemon.URL, envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ",")),
				})
				t.Cleanup(worker.Close)
				wstestutil.Wait(t, "interactive sender running", func() (bool, string) {
					st, err := bf.runner.Get(alphaID)
					rec, ok := bf.runner.RecordByReplyID(alphaID)
					return err == nil && st.Status == wsagent.StatusRunning && !st.Holding && ok && rec.TurnOpen, ""
				})
				mustSend(t, worker, 30, alpha.key, "id:"+parentID, alphaText)
			} else {
				bf.backend.finish(alpha.proc, alphaText)
				alphaMail := bf.nextChildMail(t)
				if alphaMail.recipient != parentID || alphaMail.env.From != "" || alphaMail.env.ReplyTo != wsmailbox.ReplyIDPrefix+alphaID || alphaMail.env.Content != alphaText || !alphaMail.hold.Captured() {
					t.Fatalf("alpha mail = %+v", alphaMail)
				}
			}
			wstestutil.Wait(t, "alpha held in collection", func() (bool, string) {
				state := bf.runner.CollectionRestoreState(parentID)
				st, err := bf.runner.Get(alphaID)
				ready := err == nil && st.Status == wsagent.StatusIdle && !st.Holding
				if tc.workerMail {
					rec, ok := bf.runner.RecordByReplyID(alphaID)
					ready = err == nil && st.Status == wsagent.StatusRunning && !st.Holding && ok && rec.TurnOpen
				}
				return ready && strings.Contains(state, "1 held entries") && strings.Contains(state, alphaID+": satisfied"), state
			})
			select {
			case <-sub.Hard():
				t.Fatal("collection woke before beta")
			default:
			}
			if got, err := mail.Drain(bf.root, bf.key, nil); err != nil || len(got) != 0 {
				t.Fatalf("early drain = %+v, %v", got, err)
			}

			if tc.betaFail {
				beta.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "boom"}
			} else {
				bf.backend.finish(beta.proc, "   ")
			}
			betaMail := bf.nextChildMail(t)
			if betaMail.recipient != parentID || betaMail.env.From != "" || betaMail.env.ReplyTo != wsmailbox.ReplyIDPrefix+betaID || betaMail.env.Content != tc.wantBeta {
				t.Fatalf("beta mail = %+v", betaMail)
			}
			wstestutil.WaitSignal(t, "collection release woke parent", sub.Hard())
			wstestutil.Wait(t, "beta settled and collection cleared", func() (bool, string) {
				st, err := bf.runner.Get(betaID)
				rec, ok := bf.runner.RecordByReplyID(betaID)
				return err == nil && st.Status == wsagent.StatusIdle && !st.Holding && bf.runner.CollectionRestoreState(parentID) == "" && ok && !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("status=%s holding=%v record_exists=%v turn_open=%v last_turn_present=%v", st.Status, st.Holding, ok, rec.TurnOpen, rec.LastTurn != nil)
			})
			if rec, ok := bf.runner.RecordByReplyID(betaID); !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != tc.wantStatus {
				t.Fatalf("beta record: exists=%v turn_open=%v last_turn_present=%v, want status %s", ok, rec.TurnOpen, rec.LastTurn != nil, tc.wantStatus)
			}
			got, err := mail.Drain(bf.root, bf.key, nil)
			if err != nil || len(got) != 2 {
				t.Fatalf("drained = %+v, %v", got, err)
			}
			if got[0].Sender != alphaID || !strings.Contains(got[0].Text, alphaText) || got[1].Sender != betaID || !strings.Contains(got[1].Text, tc.wantBeta) {
				t.Fatalf("drained mails = %+v", got)
			}
			if tc.workerMail {
				st, err := bf.runner.Get(alphaID)
				if rec, ok := bf.runner.RecordByReplyID(alphaID); err != nil || st.Status != wsagent.StatusRunning || st.Holding || !ok || !rec.TurnOpen || rec.LastTurn != nil {
					t.Fatalf("sender settled before collection drain: status=%s holding=%v record_exists=%v turn_open=%v last_turn_present=%v", st.Status, st.Holding, ok, rec.TurnOpen, rec.LastTurn != nil)
				}
			}
		})
	}
}

func TestAgentBatchForwardCapabilityMissDoesNotReplay(t *testing.T) {
	for _, tc := range []struct {
		name            string
		status          int
		body            string
		unsupported     bool
		noPlaybookRoute bool
	}{
		{"old batch route", http.StatusNotFound, "unknown agent route", true, false},
		{"pre-playbook daemon", http.StatusNotFound, "unknown agent route", true, true},
		{"different 404", http.StatusNotFound, "collection not found", false, false},
		{"different status", http.StatusForbidden, "unknown agent route", false, false},
		{"unreadable success", http.StatusCreated, "not a batch reply", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), nil)
			var paths []string
			var mu sync.Mutex
			launches := make(chan wsagent.AgentSpawnRequest, 4)
			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				switch {
				case strings.HasSuffix(r.URL.Path, "/"+spawnBatchTool):
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				case strings.HasSuffix(r.URL.Path, "/agent.spawn"):
					var req wsagent.AgentSpawnRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("spawn body: %v", err)
					}
					launches <- req
					_ = json.NewEncoder(w).Encode(wsagent.AgentSpawnResult{Address: "id:plain"})
				case strings.HasSuffix(r.URL.Path, "/"+spawnPlaybookTool):
					if tc.noPlaybookRoute {
						w.WriteHeader(http.StatusNotFound)
						_, _ = io.WriteString(w, "unknown agent route")
						return
					}
					_ = json.NewEncoder(w).Encode(wsagent.AgentSpawnResult{Address: "id:playbook"})
				}
			}))
			t.Cleanup(daemon.Close)
			s := NewServerWithOptions(ServerOptions{
				Root: f.root, Harness: wsagent.BackendClaude, RecordReader: &testRecordReader{},
				Env: append(os.Environ(), wsagent.EnvPiToken+"=tok", wsagent.EnvPiEndpoint+"="+daemon.URL),
			})
			t.Cleanup(s.Close)
			items := []any{batchObject("plain"), map[string]any{"playbook": "code-review-lite", "prompt": "review"}}
			raw := callToolWithKey(t, s, 5, f.key, spawnBatchTool, map[string]any{"agents": items, "collect": true})
			mu.Lock()
			calls := append([]string(nil), paths...)
			mu.Unlock()
			if strings.Contains(raw, "unsupported operation on the current daemon") != tc.unsupported || len(calls) != 1 {
				t.Fatalf("failure=%q, calls=%v", raw, calls)
			}
			if tc.unsupported {
				plain := items[0].(map[string]any)
				playbook := items[1].(map[string]any)
				if got := callToolWithKey(t, s, 6, f.key, "agent.spawn", plain); !strings.Contains(got, "id:plain") {
					t.Fatalf("plain compatibility path=%q", got)
				}
				got := callToolWithKey(t, s, 7, f.key, spawnPlaybookTool, playbook)
				if tc.noPlaybookRoute {
					if !strings.Contains(got, "unsupported operation on the current daemon; use playbook.render then agent.spawn") {
						t.Fatalf("old playbook refusal=%q", got)
					}
					rendered := callToolWithKey(t, s, 8, f.key, "playbook.render", map[string]any{"name": playbook["playbook"]})
					path, detail, _ := strings.Cut(rendered, "\n")
					tierLine, _, _ := strings.Cut(detail, "\n")
					tier, ok := strings.CutPrefix(tierLine, "recommended-tier: ")
					if !ok || path == "" {
						t.Fatalf("fallback did not render a prompt: %q", rendered)
					}
					got = callToolWithKey(t, s, 9, f.key, "agent.spawn", map[string]any{
						"prompt": playbook["prompt"], "tier": tier, "authority": "read-only", "system_prompt_path": path,
					})
					if !strings.Contains(got, "id:plain") || len(launches) != 2 {
						t.Fatalf("rendered fallback=%q, plain launches=%d", got, len(launches))
					}
					<-launches
					want := wsagent.AgentSpawnRequest{Prompt: "review", Tier: tier, Authority: "read-only", SystemPromptPath: path}
					if sent := <-launches; sent != want {
						t.Fatalf("rendered fallback request=%+v, want %+v", sent, want)
					}
				} else if !strings.Contains(got, "id:playbook") || len(launches) != 1 {
					t.Fatalf("standalone playbook compatibility path=%q, plain launches=%d", got, len(launches))
				}
			}
		})
	}
	transport := errors.New("connection closed during response")
	if got := agentRouteCapability(transport, "fallback"); got != transport {
		t.Fatalf("ambiguous transport failure rewritten: %v", got)
	}
}

// The final explicit send owns release, but still suppresses the send caller's
// ordinary broadcast. Both direct sends and fanouts use this delivery helper.
func TestAgentBatchExplicitReleaseSuppressesOrdinaryWake(t *testing.T) {
	bf := newBatchTestFixture(t)
	parentID := wsmailbox.ReplyID(bf.key)
	out := batchToolResult(t, bf.server, bf.key, map[string]any{
		"agents": []any{batchObject("alpha"), batchObject("beta")}, "collect": true,
	})
	if out.Collection == nil {
		t.Fatal("missing collection")
	}
	for range 2 {
		child := bf.backend.next(t)
		d, err := bf.server.deliverMailboxCopyAt(child.key, sessionEntry{root: bf.root},
			mailboxSendIdentity{}, wsmailbox.Address{Kind: wsmailbox.AddressReplyID, ReplyID: parentID},
			"", nil, "explicit progress", time.Now().UTC().Format(time.RFC3339))
		if err != nil || !d.held {
			t.Fatalf("captured delivery must suppress ordinary wake: held=%v err=%v", d.held, err)
		}
	}
	if state := bf.runner.CollectionRestoreState(parentID); state != "" {
		t.Fatalf("final explicit send failed to release: %s", state)
	}
	got, err := NewLeadMailbox(bf.dir).Drain(bf.root, bf.key, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("released batch = %+v, %v", got, err)
	}
}
