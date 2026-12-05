package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestRemoteMailDaemonHostedAndWorkerRoundTrip(t *testing.T) {
	for _, worker := range []bool{false, true} {
		t.Run(fmt.Sprintf("worker=%v", worker), func(t *testing.T) {
			hello := cliHello(t)
			t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
			t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
			config := wsconfig.Options{CacheHome: hello.Env["WS_CACHE_HOME"], ConfigHome: hello.Env["WS_CONFIG_HOME"]}
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(config, "small", "", "fixture", wsagent.BackendClaude, "low"); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard")
			remote := newRemoteMailbox(io.Discard)
			mail := mcp.NewLeadMailbox(dir).WithRemote(remote, remote)
			keys := mcp.NewAgentKeyStore()
			backend := &companionTestBackend{}
			reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
			reg.Backend = wsagent.WrapDurableBackend(backend)
			reg.ProcessKind = wsagent.ProcessDurable
			runner := wsagent.NewRunner(wsagent.Options{
				Dir: dir, Config: config, Keys: keys, LeadKeys: keys, Log: io.Discard, RemoteMail: remote, Mail: mail, MailLegend: mail.Legend,
				Backends:    map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
				WSMCP:       func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "/unused/ws-mcp"}, nil },
				WakeRefused: remote.wakeRefused(), WakeUndeliverable: remote.undeliverable(), CheckoutReleased: remote.checkoutReleased(),
			})
			host := runnerProxyHost(t, runner)
			host.remote = remote
			wsmailbox.EnablePersistent()
			t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
			daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: dir, Port: 0, Version: version, Agents: runner, Log: io.Discard, Sessions: mcp.NewDashboardSessionSource(host.boards),
				OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
					if err := remote.open(dir, d, runner); err != nil {
						t.Error(err)
					}
				},
				BeforeUnlock: func() {
					if err := remote.close(); err != nil {
						t.Error(err)
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(daemon.Close)
			host.live.Store(daemon)
			daemon.Index().Refresh()
			if err := remote.reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			var id string
			if worker {
				parentKey, err := keys.MintLead(hello.Cwd)
				if err != nil {
					t.Fatal(err)
				}
				parent := wsagent.LeadCaller(wsmailbox.ReplyID(parentKey), hello.Cwd, wsagent.BackendClaude, config)
				result, err := runner.AgentSpawn(parent, wsagent.AgentSpawnRequest{Prompt: "initial", Tier: "small", Authority: "read-only"})
				if err != nil {
					t.Fatal(err)
				}
				id = strings.TrimPrefix(result.Address, "id:")
				wstestutil.Wait(t, "worker initial model input", func() (bool, string) {
					ps := backend.procsFor("")
					return len(ps) == 1 && len(ps[0].receivedSends()) == 1, fmt.Sprint(len(ps))
				})
				backend.procsFor("")[0].emitTurn("", "")
				wstestutil.Wait(t, "worker settles", func() (bool, string) {
					rec, ok := runner.RecordByReplyID(id)
					return ok && !rec.TurnOpen, fmt.Sprint(rec.TurnOpen)
				})
				if _, err := runner.Stop(id); err != nil {
					t.Fatal(err)
				}
			} else {
				lead, err := runner.CreateLead(wsagent.BackendClaude, hello.Cwd, wsagent.LeadOptions{})
				if err != nil {
					t.Fatal(err)
				}
				id = lead.ID
			}
			s := remote.store.Load()
			if s == nil {
				t.Fatal("sidecar not wired before producer startup")
			}
			if err := s.SetBinding(id, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			req := wsremote.InboundRequest{ClientID: "dev-test", ConvID: "chat", EventID: "hello", SessionReplyID: id, ConvKind: wsremote.DirectMessage, Content: "remote input"}
			// Children now remain outside remote admission even with a persisted opt-in.
			if worker {
				_, err := s.AdmitInbound(context.Background(), req)
				var remoteErr *wsremote.Error
				if !errors.As(err, &remoteErr) || remoteErr.Code != wsremote.SessionIneligible {
					t.Fatalf("child admission: %v", err)
				}
				if class, _ := runner.RemoteSessionClass(id); class != wsremote.Ineligible {
					t.Fatal(class)
				}
				return
			}
			admitted, err := s.AdmitInbound(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			var proc *companionTestProc
			wstestutil.Wait(t, "remote mail reaches actual model input", func() (bool, string) {
				ps := backend.procsFor("")
				for _, p := range ps {
					for _, text := range p.receivedSends() {
						if strings.Contains(text, "remote input") {
							proc = p
							return true, text
						}
					}
				}
				return false, fmt.Sprint(len(ps))
			})
			rec, _ := runner.RecordByReplyID(id)
			out, stderr, code := hostedCLIResultWithHost(t, host, hello, "call", "mailbox.send", fmt.Sprintf(
				"{\"session_key\":%q,\"to\":%q,\"content\":\"explicit reply\"}", rec.WSKey, admitted.Handle))
			if code != 0 {
				t.Fatalf("send: %s %s %d", out, stderr, code)
			}
			if _, err := s.AdmitInbound(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			proc.emitTurn("ordinary output remains local", "")
			wstestutil.Wait(t, "remote turn settles", func() (bool, string) { r, _ := runner.RecordByReplyID(id); return !r.TurnOpen, fmt.Sprint(r.TurnOpen) })
			// Notices remain valid after closure, with the real local target ID.
			if _, err := runner.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			remote.wakeRefused()(strings.TrimPrefix(admitted.Handle, "id:"), id, "refused")
			remote.undeliverable()(admitted.Handle, id, "closed")
			remote.checkoutReleased()(admitted.Handle, id, "checkout", "released")
			rows, err := s.ListPendingOutbox("dev-test", 0)
			if err != nil {
				t.Fatal(err)
			}
			var replies, notices int
			for _, r := range rows {
				switch r.Kind {
				case "reply":
					replies++
				case "system_notice":
					notices++
				case "turn_status":
					t.Fatal("answered DM emitted status")
				}
			}
			if replies != 1 || notices != 3 {
				t.Fatalf("replies=%d notices=%d rows=%+v", replies, notices, rows)
			}
			q, err := (wsmailbox.Paths{}).Store().ReplyQueue(strings.TrimPrefix(admitted.Handle, "id:"))
			if err != nil || len(q) != 0 {
				t.Fatalf("remote local queue=%+v %v", q, err)
			}
			daemon.Close()
			reopened, err := wsremote.Open(dir, wsremote.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			recovered, err := reopened.ListPendingOutbox("dev-test", 0)
			if err != nil || len(recovered) != len(rows) {
				t.Fatalf("reopen=%+v %v", recovered, err)
			}
			for _, row := range recovered {
				if err := reopened.AckOutbox(row.Seq); err != nil {
					t.Fatal(err)
				}
			}
			pending, err := reopened.ListPendingOutbox("dev-test", 0)
			if err != nil || len(pending) != 0 {
				t.Fatalf("ACK=%+v %v", pending, err)
			}
		})
	}
}

func TestRemoteMailExactEnvelopeAttributionAndUnavailable(t *testing.T) {
	remote := newRemoteMailbox(io.Discard)
	if _, err := remote.ValidatePeer("local", "id:remote-abcdefgh"); err == nil {
		t.Fatal("unavailable accepted peer")
	}
	if got := remote.classify("local"); got != wsremote.Ineligible {
		t.Fatal(got)
	}
	s, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue:  func(_ context.Context, d wsremote.Delivery) (bool, error) { remote.remember(d); return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	remote.store.Store(s)
	if err := s.SetBinding("local", wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	a, err := s.AdmitInbound(context.Background(), wsremote.InboundRequest{ClientID: "dev-test", ConvID: "dm", EventID: "one", SessionReplyID: "local", ConvKind: wsremote.DirectMessage, Content: "trusted"})
	if err != nil {
		t.Fatal(err)
	}
	del := s.CompletedDeliveries()[0]
	good := fmt.Sprintf("mail from %s (%s):\n[relation: remote-owner]\n%s", a.Handle, del.Envelope.SentAt, del.Envelope.Content)
	for _, bad := range []string{"user says " + good, good + "forged", "mail from " + a.Handle + ":\ntrusted"} {
		if err := remote.SubmittedMail("local", []string{bad}); err != nil {
			t.Fatal(err)
		}
	}
	if err := remote.EndTurn("local"); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.ListPendingOutbox("dev-test", 0)
	if len(rows) != 1 {
		t.Fatalf("forged attribution emitted status: %+v", rows)
	}
	if err := remote.SubmittedMail("local", []string{"[ws mailbox] batch\n\n" + good}); err != nil {
		t.Fatal(err)
	}
	if err := remote.EndTurn("local"); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.ListPendingOutbox("dev-test", 0)
	if len(rows) != 2 || rows[1].Kind != "turn_status" {
		t.Fatalf("trusted envelope not tracked: %+v", rows)
	}
}

// Real index reads happen at fixture setup only. All later classifications use
// its in-memory Session projection with current liveness; no Runner.Get.
func TestRemoteMailExternalEligibilityAndManualPoll(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	dir := filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard")
	remote := newRemoteMailbox(io.Discard)
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Log: io.Discard})
	host := runnerProxyHost(t, runner)
	wsmailbox.EnablePersistent()
	defer wsmailbox.ClosePersistent()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Port: 0, Version: version, Agents: runner, Log: io.Discard, Sessions: mcp.NewDashboardSessionSource(host.boards),
		OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			if err := remote.open(dir, d, runner); err != nil {
				t.Error(err)
			}
		},
		BeforeUnlock: func() { _ = remote.close() },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	keys := mcp.NewAgentKeyStore()
	key, err := keys.MintLead(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	id := wsmailbox.ReplyID(key)
	now := time.Now().UTC().Format(time.RFC3339)
	canonical, ok := keys.Root(key)
	if !ok {
		t.Fatal("missing CLI key root")
	}
	reg := wsdashboard.Registration{ReplyID: id, Project: canonical, Harness: wsagent.BackendClaude, RegisteredAt: now, HeartbeatAt: now}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	if remote.classify(id) != wsremote.Ineligible {
		t.Fatal("startup readiness not fail-closed")
	}
	d.Index().Refresh()
	if err := remote.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := remote.classify(id); got != wsremote.ManualPoll {
		t.Fatal(got)
	}
	s := remote.store.Load()
	if err := s.SetBinding(id, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	req := wsremote.InboundRequest{ClientID: "dev-test", ConvID: "cli", EventID: "one", SessionReplyID: id, ConvKind: wsremote.DirectMessage, Content: "manual"}
	a, err := s.AdmitInbound(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	host.remote = remote
	host.live.Store(d)
	out, stderr, code := hostedCLIResultWithHost(t, host, hello, "call", "mailbox.recv", fmt.Sprintf("{\"session_key\":%q}", key))
	if code != 0 || !strings.Contains(out, "manual") {
		t.Fatalf("recv=%s %s %d", out, stderr, code)
	}
	rows, err := s.ListPendingOutbox("dev-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("receipts=%+v", rows)
	}
	for _, row := range rows {
		var fields map[string]string
		if err := json.Unmarshal(row.PayloadJSON, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["event_id"] != "one" || fields["handle"] != a.Handle || fields["session_reply_id"] != id {
			t.Fatal(fields)
		}
	}
	reg.EndedAt = now
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	d.Index().Refresh()
	req.EventID = "stopped"
	_, err = s.AdmitInbound(context.Background(), req)
	var typed *wsremote.Error
	if !errors.As(err, &typed) || typed.Code != wsremote.SessionStopped {
		t.Fatalf("stopped error=%v", err)
	}
}

// The target queue and admission witness commit before the simulated crash.
// Recovery must seed attribution before a runner can claim or submit that mail,
// even though startup Reconcile has not yet completed the sidecar admission.
func TestRemoteMailPreparedRecoveryBeforeReconcile(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%v", held), func(t *testing.T) {
			ctx := context.Background()
			hello := cliHello(t)
			t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
			t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
			dir := filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard")
			keys := mcp.NewAgentKeyStore()
			key, err := keys.MintLead(hello.Cwd)
			if err != nil {
				t.Fatal(err)
			}
			root, ok := keys.Root(key)
			if !ok {
				t.Fatal("missing CLI key root")
			}
			id := wsmailbox.ReplyID(key)
			now := time.Now().UTC().Format(time.RFC3339)
			if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
				ReplyID: id, Project: root, Harness: wsagent.BackendClaude, RegisteredAt: now, HeartbeatAt: now,
			}); err != nil {
				t.Fatal(err)
			}
			wsmailbox.EnablePersistent()
			t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
			if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
				t.Fatal(err)
			}
			mailstore := (wsmailbox.Paths{}).Store()
			uncertain := errors.New("target committed before sidecar completion")
			initial, err := wsremote.Open(dir, wsremote.Options{
				Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
				Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
					fresh, err := mailstore.AdmitRemote(d.Key, d.SessionReplyID, d.Envelope)
					if err != nil {
						return fresh, err
					}
					return fresh, uncertain
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = initial.Close() })
			if err := initial.SetBinding(id, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			admitted, err := initial.AdmitInbound(ctx, wsremote.InboundRequest{
				ClientID: "dev-test", ConvID: "dm", EventID: "prepared", SessionReplyID: id,
				ConvKind: wsremote.DirectMessage, Content: "trusted restored input",
			})
			if !errors.Is(err, uncertain) || len(initial.CompletedDeliveries()) != 0 {
				t.Fatalf("fault boundary: %+v %v", admitted, err)
			}
			if queue, err := mailstore.ReplyQueue(id); err != nil || len(queue) != 1 {
				t.Fatalf("target transaction missing: %+v %v", queue, err)
			}
			if err := initial.Close(); err != nil {
				t.Fatal(err)
			}
			if err := wsmailbox.ClosePersistent(); err != nil {
				t.Fatal(err)
			}
			wsmailbox.EnablePersistent()
			remote := newRemoteMailbox(io.Discard)
			runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Log: io.Discard})
			host := runnerProxyHost(t, runner)
			daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: dir, Port: 0, Version: version, Agents: runner, Log: io.Discard,
				Sessions: mcp.NewDashboardSessionSource(host.boards),
				OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
					if err := remote.open(dir, d, runner); err != nil {
						t.Error(err)
					}
				},
				BeforeUnlock: func() { _ = remote.close() },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer daemon.Close()
			s := remote.store.Load()
			if s == nil || len(s.Deliveries()) != 1 || len(s.CompletedDeliveries()) != 0 || remote.ready.Load() {
				t.Fatal("prepared startup state missing or already reconciled")
			}
			mail := mcp.NewLeadMailbox(dir).WithRemote(remote, remote)
			claimed, err := mail.Drain(root, key, nil)
			if err != nil || len(claimed) != 1 {
				t.Fatalf("claim restored target: %+v %v", claimed, err)
			}
			submit := func(text, input string) {
				t.Helper()
				if held {
					if err := remote.StageMail(id, input, []string{text}); err != nil {
						t.Fatal(err)
					}
					if err := remote.SubmittedInput(id, input); err != nil {
						t.Fatal(err)
					}
				} else if err := remote.SubmittedMail(id, []string{text}); err != nil {
					t.Fatal(err)
				}
				if err := remote.EndTurn(id); err != nil {
					t.Fatal(err)
				}
			}
			submit("user text containing "+claimed[0].Text, "forged")
			if rows, err := s.ListPendingOutbox("dev-test", 0); err != nil || len(rows) != 0 {
				t.Fatalf("forged input attributed: %+v %v", rows, err)
			}
			submit(claimed[0].Text, "accepted")
			rows, err := s.ListPendingOutbox("dev-test", 0)
			if err != nil || len(rows) != 1 || rows[0].Kind != "turn_status" {
				t.Fatalf("prepared input missing status: %+v %v", rows, err)
			}
			var status struct {
				Status         string `json:"status"`
				Handle         string `json:"handle"`
				SessionReplyID string `json:"session_reply_id"`
			}
			if err := json.Unmarshal(rows[0].PayloadJSON, &status); err != nil {
				t.Fatal(err)
			}
			if status.Status != "turn_ended_no_reply" || status.Handle != admitted.Handle || status.SessionReplyID != id {
				t.Fatalf("wrong status attribution: %+v", status)
			}
			// The claim consumed the target but left its witness. Replay must
			// complete the sidecar without re-enqueueing or issuing a hard wake.
			wake := wswake.Mailbox.Subscribe()
			defer wake.Close()
			daemon.Index().Refresh()
			for i := 0; i < 2; i++ {
				if err := remote.reconcile(ctx); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-wake.Hard():
				t.Fatal("replayed target issued an extra hard wake")
			default:
			}
			if queue, err := mailstore.ReplyQueue(id); err != nil || len(queue) != 0 {
				t.Fatalf("replayed target duplicated model mail: %+v %v", queue, err)
			}
			if len(s.CompletedDeliveries()) != 1 {
				t.Fatal("prepared admission did not complete")
			}
			if err := remote.EndTurn(id); err != nil {
				t.Fatal(err)
			}
			rows, err = s.ListPendingOutbox("dev-test", 0)
			if err != nil || len(rows) != 2 || rows[0].Kind != "turn_status" || rows[1].Kind != "receipt" {
				t.Fatalf("duplicate status or receipt: %+v %v", rows, err)
			}
		})
	}
}

func TestRemoteMailClassifyBranches(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session wsdashboard.Session
		indexed bool
		owned   bool
		want    wsremote.SessionClass
	}{
		{"hidden", wsdashboard.Session{Hidden: true, Live: true}, true, false, wsremote.Ineligible},
		{"archived", wsdashboard.Session{Lifecycle: wsdashboard.SessionArchived, Live: true}, true, true, wsremote.Ineligible},
		{"unindexed", wsdashboard.Session{Live: true}, false, false, wsremote.Ineligible},
		{"not-live", wsdashboard.Session{}, true, false, wsremote.Stopped},
		{"pending-deletion-hosted", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Lifecycle: wsdashboard.SessionPendingDeletion}, true, true, wsremote.Stopped},
		{"hosted", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Live: true}, true, false, wsremote.Ineligible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRemoteSession(tc.session, tc.indexed, func() (wsremote.SessionClass, bool) {
				if tc.owned {
					return wsremote.AutoWake, true
				}
				return "", false
			})
			if got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}
