package mcp

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSharedHostAuthenticatedConversations(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	dir, err := wsdashboard.Dir(cache)
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	keys := []string{"first-hosted-lead", "second-hosted-lead"}
	write := func(key, holder string) {
		t.Helper()
		reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root, Hosted: true, HostPID: pid, SharedHolderID: holder}
		if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	caller := func(key, conversation string) *Server {
		env := []string{"WS_CACHE_HOME=" + cache, envHostedSession + "=1", envHostedSessionKey + "=" + key,
			envHostedSessionRow + "=" + wsdashboard.RegistrationPath(dir, wsmailbox.ReplyID(key)),
			envHarnessPID + "=" + strconv.Itoa(pid)}
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Conversation: conversation, Env: env})
		t.Cleanup(s.Close)
		return s
	}
	// Conversation is the authenticated HTTP token binding passed to each
	// server. Both servers see the same OS harness PID.
	servers := make([]*Server, len(keys))
	for i, key := range keys {
		write(key, "gs-gen-"+strconv.Itoa(i+1))
		servers[i] = caller(key, wsmailbox.ReplyID(key))
	}
	start := make(chan struct{})
	done := make([]chan struct{}, len(keys))
	got := make([]string, len(keys))
	for i, s := range servers {
		done[i] = make(chan struct{})
		go func() {
			defer close(done[i])
			<-start
			got[i] = s.hostedSessionKey()
		}()
	}
	close(start)
	for _, resolved := range done {
		wstestutil.WaitSignal(t, "resolve hosted lead", resolved)
	}
	for i, key := range keys {
		if got[i] != key || servers[i].hostedLoginGuard(key, root) != nil {
			t.Fatalf("lead %d failed its own login", i)
		}
		if err := servers[i].hostedLoginGuard(keys[1-i], root); err == nil {
			t.Fatal("authenticated sibling accepted by PID")
		}
	}
	for _, conversation := range []string{"", wsmailbox.ReplyID(keys[0])} {
		s := caller(keys[1], conversation)
		if s.hostedSessionKey() != "" || s.hostedLoginGuard(keys[1], root) == nil {
			t.Fatal("shared PID authenticated an unbound or mismatched caller")
		}
	}
	// Even a legacy row that lacks the marker must never turn a token
	// mismatch into a positive PID match.
	write(keys[1], "")
	if s := caller(keys[1], wsmailbox.ReplyID(keys[0])); s.hostedSessionKey() != "" || s.hostedLoginGuard(keys[1], root) == nil {
		t.Fatal("mismatched token fell through to PID authentication")
	}
	if s := caller(keys[1], ""); s.hostedSessionKey() != keys[1] {
		t.Fatal("dedicated harness lost its login")
	}
}

func TestSharedHostTerminalTakeover(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := t.TempDir()
	s := terminalServer(t, root)
	key := "shared-terminal-lead"
	stubHostedProcessAlive(t, hostedHarnessPID)
	row := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root, Hosted: true,
		HostPID: hostedHarnessPID, SharedHolderID: "gs-gen-1", HeartbeatAt: dashboardStamp(time.Unix(1000, 0))}
	for _, status := range []string{"orphan", "stopped", "ended"} {
		row.HostStopped = status == "stopped"
		if status == "ended" {
			row.EndedAt = dashboardStamp(time.Unix(2000, 0))
		}
		if err := wsdashboard.WriteRegistration(dir, row); err != nil {
			t.Fatal(err)
		}
		err := s.hostedLoginGuard(key, root)
		if status == "orphan" {
			if err == nil || !strings.Contains(err.Error(), HostedLoginRefusalMarker) {
				t.Fatalf("orphan login = %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s takeover: %v", status, err)
		}
		got, err := wsdashboard.ReadRegistration(dir, row.ReplyID)
		if err != nil || got.Hosted || got.HostStopped || got.HostPID != 0 || got.SharedHolderID != "" || got.HarnessPID != terminalHarnessPID || got.EndedAt != "" {
			t.Fatalf("%s terminal registration = %+v, %v", status, got, err)
		}
	}
}

type sharedHostNudgeAgents struct {
	*fakePiAgents
	owner string
}

func (a *sharedHostNudgeAgents) OwnsLive(id string) bool { return a.owner == id }

func TestSharedHostWhiteboard(t *testing.T) {
	f := newNudgeFixture(t)
	rec, a := f.hosted(t)
	rec.HolderID = "gs-gen-1"
	a.records[rec.ReplyID] = rec
	f.row.SharedHolderID = rec.HolderID
	f.save(t)
	f.n.now = func() time.Time { return nudgeNow }
	// No memory heartbeat and a stale disk stamp.
	if f.n.registrationEligible(f.target) || f.n.deliveryGate(f.target)() {
		t.Fatal("shared PID alone admitted a stale row")
	}
	agents := &sharedHostNudgeAgents{fakePiAgents: a, owner: rec.ReplyID}
	f.n.agents = agents
	if !f.n.registrationEligible(f.target) || !f.n.deliveryGate(f.target)() {
		t.Fatal("raw disk heartbeat hid a runner-owned lead")
	}
	gate := f.n.deliveryGate(f.target)
	agents.owner = ""
	if f.n.registrationEligible(f.target) || gate() {
		t.Fatal("lost in-memory heartbeat still admitted a nudge")
	}
	agents.owner = rec.ReplyID
	gate = f.n.deliveryGate(f.target)
	f.row.SharedHolderID = "gs-gen-2"
	f.save(t)
	if gate() || f.n.deliveryGate(f.target)() {
		t.Fatal("same PID accepted a different virtual child")
	}
	f.row.SharedHolderID = rec.HolderID
	for _, status := range []string{"stopped", "ended"} {
		f.row.HostStopped = status == "stopped"
		if status == "ended" {
			f.row.EndedAt = dashboardStamp(nudgeNow)
		}
		f.save(t)
		if f.n.registrationEligible(f.target) || f.n.deliveryGate(f.target)() {
			t.Fatalf("%s lead passed nudge checks", status)
		}
	}
}
