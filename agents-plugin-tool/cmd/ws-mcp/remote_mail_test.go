package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsproctree"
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
		name       string
		session    wsdashboard.Session
		indexed    bool
		compacting bool
		owned      bool
		want       wsremote.SessionClass
	}{
		{"hidden", wsdashboard.Session{Hidden: true, Live: true}, true, false, false, wsremote.Ineligible},
		{"archived", wsdashboard.Session{Lifecycle: wsdashboard.SessionArchived, Live: true}, true, false, true, wsremote.Ineligible},
		{"unindexed", wsdashboard.Session{Live: true}, false, false, false, wsremote.Ineligible},
		{"not-live", wsdashboard.Session{}, true, false, false, wsremote.Stopped},
		{"pending-deletion-hosted", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Lifecycle: wsdashboard.SessionPendingDeletion}, true, false, true, wsremote.Stopped},
		{"hosted", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Live: true}, true, false, false, wsremote.Ineligible},
		{"compacting-hosted-stopped-owned", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true, HostStopped: true, HostExitReason: "child_exited"}, Lifecycle: wsdashboard.SessionStopped}, true, true, true, wsremote.AutoWake},
		{"compacting-hosted-stopped-unowned", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true, HostStopped: true, HostExitReason: "child_exited"}, Lifecycle: wsdashboard.SessionStopped}, true, true, false, wsremote.AutoWake},
		{"non-compacting-hosted-stopped", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true, HostStopped: true, HostExitReason: "child_exited"}, Lifecycle: wsdashboard.SessionStopped}, true, false, true, wsremote.Stopped},
		{"compacting-archived", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Lifecycle: wsdashboard.SessionArchived}, true, true, true, wsremote.Ineligible},
		{"compacting-pending-deletion", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Lifecycle: wsdashboard.SessionPendingDeletion}, true, true, true, wsremote.Stopped},
		{"compacting-hidden", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true}, Hidden: true, Live: true}, true, true, true, wsremote.Ineligible},
		{"compacting-ended", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: true, EndedAt: "2026-12-14T00:00:00Z"}, Lifecycle: wsdashboard.SessionStopped}, true, true, true, wsremote.Stopped},
		{"compacting-non-hosted-stopped", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: false, HostStopped: true}, Lifecycle: wsdashboard.SessionStopped}, true, true, false, wsremote.Stopped},
		{"compacting-non-hosted-live", wsdashboard.Session{Registration: wsdashboard.Registration{Hosted: false}, Live: true}, true, true, false, wsremote.ManualPoll},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRemoteSession(tc.session, tc.indexed, tc.compacting, func() (wsremote.SessionClass, bool) {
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

type remoteTestSummaryPool struct {
	called  chan wsagent.EphemeralRequest
	release chan struct{}
	once    sync.Once
}

func (p *remoteTestSummaryPool) SupportsHarness(string) bool { return true }

func (p *remoteTestSummaryPool) Execute(ctx context.Context, req wsagent.EphemeralRequest) (string, error) {
	select {
	case p.called <- req:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case <-p.release:
		return `{"current_work":"pooled checkpoint","next_step":"continue"}`, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (p *remoteTestSummaryPool) closeRelease() {
	p.once.Do(func() { close(p.release) })
}

type remoteMailHeldBackend struct{ *companionTestBackend }

type remoteMailHeldProc struct{ *companionTestProc }

func (*remoteMailHeldProc) HolderInfo() (string, int, bool) { return "fixture-holder", 0, true }
func (*remoteMailHeldProc) StopError() error                { return nil }
func (*remoteMailHeldProc) HolderKilled() bool              { return false }
func (*remoteMailHeldProc) ReplayUntil(uint64, uint64)      {}
func (*remoteMailHeldProc) Detach() bool                    { return true }

func (b *remoteMailHeldBackend) Start(ctx context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	proc, err := b.companionTestBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &remoteMailHeldProc{proc.(*companionTestProc)}, nil
}

func TestRemoteMailCompactingHostedClassifyAndAdmit(t *testing.T) {
	hello := cliHello(t)
	t.Setenv("WS_CACHE_HOME", hello.Env["WS_CACHE_HOME"])
	t.Setenv("WS_CONFIG_HOME", hello.Env["WS_CONFIG_HOME"])
	config := wsconfig.Options{CacheHome: hello.Env["WS_CACHE_HOME"], ConfigHome: hello.Env["WS_CONFIG_HOME"]}
	cfg := wsconfig.NewResolver(config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionLeadMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	wsagent.NotifyCompactionConfigChanged()

	dir := filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard")
	remote := newRemoteMailbox(io.Discard)
	mail := mcp.NewLeadMailbox(dir).WithRemote(remote, remote)
	keys := mcp.NewAgentKeyStore()
	backend := &companionTestBackend{}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = &remoteMailHeldBackend{backend}
	reg.ProcessKind = wsagent.ProcessExternal
	holders := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")})
	t.Cleanup(holders.Close)
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Config: config, Keys: keys, LeadKeys: keys, Holders: wsagent.ManagerHost{Manager: holders}, Log: io.Discard, RemoteMail: remote, Mail: mail, MailLegend: mail.Legend,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		WSMCP:    func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "/unused/ws-mcp"}, nil },
		TierRoles: func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: wsagent.CompactionSummaryRole, Size: "medium"}}, nil
		},
		WakeRefused:       remote.wakeRefused(),
		WakeUndeliverable: remote.undeliverable(),
		CheckoutReleased:  remote.checkoutReleased(),
	})
	pool := &remoteTestSummaryPool{called: make(chan wsagent.EphemeralRequest, 4), release: make(chan struct{})}
	t.Cleanup(pool.closeRelease)
	runner.SetCompactionSummary(wsagent.CompactionSummaryWiring{
		Pool:  pool,
		Stage: wsagent.SupervisorStage{Role: wsagent.CompactionSummaryRole, Size: "medium", SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return `{"agenda":{},"todos":[]}` },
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

	lead, err := runner.CreateLead(wsagent.BackendClaude, hello.Cwd, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := lead.ID
	if _, err := runner.Send(id, "initial turn"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "initial turn delivered", func() (bool, string) {
		ps := backend.procsFor("")
		return len(ps) == 1 && len(ps[0].receivedSends()) == 1, fmt.Sprint(len(ps))
	})
	backend.procsFor("")[0].emitTurn("ack", "")
	wstestutil.Wait(t, "initial turn settled", func() (bool, string) {
		rec, ok := runner.RecordByReplyID(id)
		return ok && !rec.TurnOpen, fmt.Sprint(rec.TurnOpen)
	})

	s := remote.store.Load()
	if err := s.SetBinding(id, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}

	// Also verify a non-compacting stopped hosted session (HostStopped, !Live,
	// HostExitReason != "idle_timeout") stays Stopped and rejects admission.
	stoppedID := id
	row, err := wsdashboard.ReadRegistration(dir, stoppedID)
	if err != nil {
		t.Fatal(err)
	}
	stoppedAt := time.Now().UTC().Format(time.RFC3339)
	row.HostStopped = true
	row.HostExitReason = "child_exited"
	row.HostStoppedAt = stoppedAt
	row.HeartbeatAt = "2020-01-01T00:00:00Z"
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	daemon.Index().Refresh()
	if sess, ok := daemon.Index().PeekSession(id); !ok || sess.Lifecycle != wsdashboard.SessionStopped || !sess.HostStopped {
		t.Fatalf("stopped projection=%+v ok=%v", sess, ok)
	}
	if daemon.RemoteSessionWakeable(id) {
		t.Fatal("non-idle-timeout stopped session reported wakeable")
	}
	if got := remote.classify(id); got != wsremote.Stopped {
		t.Fatalf("non-compacting stopped classify=%s, want %s", got, wsremote.Stopped)
	}
	// Guard m.runner == nil in classify.
	nilRunnerRemote := newRemoteMailbox(io.Discard)
	nilRunnerRemote.daemon.Store(daemon)
	nilRunnerRemote.ready.Store(true)
	if got := nilRunnerRemote.classify(id); got != wsremote.Stopped {
		t.Fatalf("nil-runner classify=%s, want %s", got, wsremote.Stopped)
	}

	req := wsremote.InboundRequest{
		ClientID: "dev-test", ConvID: "chat", EventID: "before-compact",
		SessionReplyID: id, ConvKind: wsremote.DirectMessage, Content: "rejected while stopped",
	}
	_, err = s.AdmitInbound(context.Background(), req)
	var typed *wsremote.Error
	if !errors.As(err, &typed) || typed.Code != wsremote.SessionStopped {
		t.Fatalf("non-compacting admission=%v, want SessionStopped", err)
	}

	// Start retire-first compaction: holder closes before the summarizer runs.
	rec, _ := runner.RecordByReplyID(id)
	if res := runner.Compact(rec.WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("compact=%+v", res)
	}
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case <-pool.called:
	case <-timer.C:
		t.Fatal("summarizer pool was not invoked")
	}
	wstestutil.Wait(t, "runner enters retire-first compaction window", func() (bool, string) {
		meta, ok := runner.SessionMeta(id)
		return ok && meta.Compacting && !meta.HasProcess, fmt.Sprintf("%+v ok=%v", meta, ok)
	})

	// Re-stamp the retired registration row with HostStopped / !Live / non-idle
	// HostExitReason so the index matches the production retire-first window.
	row.HostStopped = true
	row.HostExitReason = "child_exited"
	row.HostStoppedAt = stoppedAt
	row.HeartbeatAt = "2020-01-01T00:00:00Z"
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	daemon.Index().Refresh()
	if sess, ok := daemon.Index().PeekSession(id); !ok || sess.Lifecycle != wsdashboard.SessionStopped || !sess.HostStopped {
		t.Fatalf("compacting retired projection=%+v ok=%v", sess, ok)
	}
	if daemon.RemoteSessionWakeable(id) {
		t.Fatal("compacting non-idle-timeout session reported wakeable")
	}

	if got := remote.classify(id); got != wsremote.AutoWake {
		t.Fatalf("compacting hosted classify=%s, want %s", got, wsremote.AutoWake)
	}
	req.EventID = "during-compact"
	req.Content = "queued during compaction"
	if _, err := s.AdmitInbound(context.Background(), req); err != nil {
		t.Fatalf("compacting admission failed: %v", err)
	}

	// Confirm the queued remote message is drained into the conversation record
	// without prematurely respawning a replacement process while compactIdle holds.
	wstestutil.Wait(t, "remote mail drained into held record during compaction", func() (bool, string) {
		r, ok := runner.RecordByReplyID(id)
		return ok && len(r.Mail) > 0, fmt.Sprint(len(r.Mail))
	})
	if _, err := runner.Get(id); err != nil {
		t.Fatal(err)
	}
	if ps := backend.procsFor(""); len(ps) != 1 {
		t.Fatalf("premature respawn during retire-first compaction: procs=%d, want 1", len(ps))
	}

	// Finish compaction and verify the replacement process receives the queued mail.
	pool.closeRelease()
	wstestutil.Wait(t, "replacement process starts continuation turn", func() (bool, string) {
		ps := backend.procsFor("")
		return len(ps) >= 2 && len(ps[1].receivedSends()) > 0, fmt.Sprintf("procs=%d", len(ps))
	})
	ps := backend.procsFor("")
	ps[1].emitTurn("resumed", "")
	wstestutil.Wait(t, "replacement process delivers queued remote mail after compaction", func() (bool, string) {
		for _, text := range ps[1].receivedSends() {
			if strings.Contains(text, "queued during compaction") {
				return true, text
			}
		}
		return false, fmt.Sprintf("sends=%v", ps[1].receivedSends())
	})
}

func TestRemoteMailCutoverWake(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprintf("stale=%v", stale), func(t *testing.T) {
			testRemoteMailCutoverWake(t, stale)
		})
	}
}

func testRemoteMailCutoverWake(t *testing.T, stale bool) {
	t.Cleanup(wsproctree.InstallCutoverBackend(emptyCutoverBackend{}))
	hello := cliHello(t)
	config := wsconfig.Options{CacheHome: hello.Env["WS_CACHE_HOME"], ConfigHome: hello.Env["WS_CONFIG_HOME"]}
	t.Setenv("WS_CACHE_HOME", config.CacheHome)
	t.Setenv("WS_CONFIG_HOME", config.ConfigHome)
	dir := filepath.Join(config.CacheHome, "dashboard")
	keys := mcp.NewAgentKeyStore()
	key, err := keys.MintLead(hello.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	id := wsmailbox.ReplyID(key)
	now := time.Now().UTC().Format(time.RFC3339)
	rec := wsagent.Record{ReplyID: id, WSKey: key, Root: hello.Cwd, CreatedAt: now, Backend: wsagent.BackendClaude, Profile: wsagent.LeadProfileClaude, Lead: true, HostPID: 424242}
	if err := wsagent.WriteRecordForTest(dir, rec); err != nil {
		t.Fatal(err)
	}
	row := wsdashboard.Registration{
		ReplyID: id, Project: rec.Root, Harness: rec.Backend, Hosted: true, HostPID: rec.HostPID, RegisteredAt: now, HeartbeatAt: now,
	}
	if stale {
		code, signal := 1, 9
		row.HostExitCode, row.HostExitSignal = &code, &signal
		row.HostExitReason, row.HostStoppedAt = "child_exited", "2020-01-01T00:00:00Z"
	}
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, wsdashboard.MinorFloorFile), []byte("0.56\n"), 0600); err != nil {
		t.Fatal(err)
	}

	backend := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	backend.Backend = &companionTestBackend{}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Config: config, Keys: keys, LeadKeys: keys, Log: io.Discard,
		Alive: func(int) bool { return false }, Backends: map[string]wsagent.BackendRegistration{rec.Backend: backend},
		WSMCP: func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "/unused/ws-mcp"}, nil },
	})
	remote := newRemoteMailbox(io.Discard)
	wsmailbox.EnablePersistent()
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Version: "0.57.0", CutoverStopHolders: true, Agents: runner, Log: io.Discard,
		Sessions: mcp.NewDashboardSessionSource(runnerProxyHost(t, runner).boards),
		OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			// The daemon still owns metadata and settlement. Ingress has no runner fallback.
			if err := remote.open(dir, d, nil); err != nil {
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
	daemon.Index().Refresh()
	if err := remote.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := remote.store.Load()
	s.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
	s.SetMeshGate(remoteMailMeshGate{})
	if err := s.SetBinding(id, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	if sess, ok := daemon.Index().PeekSession(id); !ok || sess.HostPID != 0 || !sess.HostStopped || sess.HostExitCode != nil || sess.HostExitSignal != nil || sess.Lifecycle != wsdashboard.SessionAsleep || !daemon.RemoteSessionWakeable(id) {
		t.Errorf("after crossing: indexed=%v pid=%d stopped=%v lifecycle=%s reason=%q", ok, sess.HostPID, sess.HostStopped, sess.Lifecycle, sess.HostExitReason)
	}
	if got := remote.classify(id); got != wsremote.AutoWake {
		t.Errorf("unowned classify=%s, want AutoWake", got)
	}
	owned := newRemoteMailbox(io.Discard)
	owned.runner = runner
	owned.daemon.Store(daemon)
	owned.ready.Store(true)
	if got := owned.classify(id); got != wsremote.AutoWake {
		t.Errorf("owned classify=%s, want AutoWake", got)
	}
	result, err := s.AdmitMesh(context.Background(), wsremote.MeshInbound{SrcHostID: "host-peer", MailID: strings.Repeat("a", 32), FromSession: "remote", ToSession: id, Text: "wake"})
	if err != nil || result.Status != "delivered" || result.Reason != "" {
		t.Errorf("mesh admission=%+v err=%v", result, err)
	}
}

// Block the production Enqueue callback after sidecar preparation but before its
// final companion recheck. A binding cut or explicit close in that window must
// produce the typed refusal the bridge uses to receipt and retire the event.
func TestCompanionHeldRemoteLateCallbackTypedRefusal(t *testing.T) {
	for _, boundary := range []string{"superseded", "closed"} {
		t.Run(boundary, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			prev := f.initial(t)
			f.begin(t, prev)
			rec, _ := f.agents.CompanionRecord(prev.ReplyID)
			next, err := f.agents.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{
				CompanionRole: mcp.CompanionRoleWork, CompanionSystemPrompt: rec.CompanionSystemPrompt,
				CompanionHandoffSource: prev.ReplyID,
			})
			if err != nil {
				t.Fatal(err)
			}
			release := f.remote.FenceCompanionEnqueue(prev.ReplyID)
			var releaseOnce sync.Once
			unlock := func() { releaseOnce.Do(release) }
			t.Cleanup(unlock)
			req := wsremote.InboundRequest{ClientID: "fixture-phone", ConvID: "chat", EventID: "late-callback",
				SessionReplyID: prev.ReplyID, ConvKind: wsremote.DirectMessage, Content: "late-refused-input"}
			var admissionErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, admissionErr = f.remote.store.Load().AdmitInbound(context.Background(), req)
			}()
			wstestutil.Wait(t, "serialized production Enqueue reached companion fence", func() (bool, string) {
				f.remote.enqueueMu.Lock()
				defer f.remote.enqueueMu.Unlock()
				gate := f.remote.enqueues[prev.ReplyID]
				return gate != nil && gate.users == 2, fmt.Sprintf("gate=%v", gate != nil)
			})
			store := f.remote.store.Load()
			if len(store.Deliveries()) != 1 || len(store.CompletedDeliveries()) != 0 {
				t.Fatal("callback did not pause at the prepared boundary")
			}
			if boundary == "superseded" {
				// Exercise the binding/publication half independently: the normal
				// runner Commit also waits on this fence, preventing this race.
				publish, err := f.daemon.BeginCompanionBrainRemoteHandoff(prev.ReplyID, next.ID)
				if err != nil {
					t.Fatal(err)
				}
				f.daemon.SetCompanionBrainReplyID(next.ID)
				publish()
			} else if _, err := f.agents.CloseConversation(prev.ReplyID); err != nil {
				t.Fatal(err)
			}
			unlock()
			wstestutil.WaitSignal(t, "late production callback returns", done)
			var typed *wsremote.Error
			if !errors.As(admissionErr, &typed) || typed.Code != wsremote.SessionStopped {
				t.Fatalf("late callback err=%T %v want typed SessionStopped", admissionErr, admissionErr)
			}
			for _, id := range []string{prev.ReplyID, next.ID} {
				queue, err := (wsmailbox.Paths{}).Store().ReplyQueue(id)
				if err != nil || len(queue) != 0 {
					t.Fatalf("late callback wrote mailbox %s: %+v err=%v", id, queue, err)
				}
				f.remote.mu.Lock()
				tails := len(f.remote.tails[id])
				f.remote.mu.Unlock()
				if tails != 0 {
					t.Fatalf("refused callback wrote attribution on %s", id)
				}
			}
			if len(store.CompletedDeliveries()) != 0 {
				t.Fatal("refused callback marked delivered")
			}
			f.assertStopped(t, prev.ReplyID, 1)
		})
	}
}
