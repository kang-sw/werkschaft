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
