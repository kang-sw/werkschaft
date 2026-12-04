package wschat

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

type agentProposalRuntime struct {
	*serviceRuntime
	snapshots      int
	beforeSnapshot func()
}

func (r *agentProposalRuntime) Snapshot(plugin string) (wsext.PluginSnapshot, bool) {
	r.snapshots++
	if r.beforeSnapshot != nil {
		r.beforeSnapshot()
	}
	return r.serviceRuntime.Snapshot(plugin)
}
func agentProposalInput() CreateProposalInput {
	return CreateProposalInput{PluginID: "test-chat", WorkspaceID: "w", ConversationExtID: "c", Kind: "message", Mode: "approval", Payload: json.RawMessage(`{"text_md":"draft"}`), RequireAgentReadOptIn: true}
}
func TestProposalAgentReadOptInBeforeCapabilities(t *testing.T) {
	for _, state := range []string{"unopted", "conversation tombstone", "workspace tombstone", "missing prefs"} {
		for _, kind := range []string{"message", "reaction"} {
			t.Run(state+"/"+kind, func(t *testing.T) {
				s, r := serviceFixture(t)
				rt := &agentProposalRuntime{serviceRuntime: r}
				// An accidental capability lookup would implicitly ping this stopped adapter.
				rt.snap.Running, rt.snap.Capabilities = false, nil
				s.runtime = rt
				if state != "missing prefs" {
					authorizedTestPrefs(t, s.cache, "test-chat", "w", "c", state != "unopted", false)
				}
				switch state {
				case "conversation tombstone":
					chatUpsert(t, s.cache, "test-chat", chatRecord("chat.conversation", "c", map[string]any{"kind": "channel_public", "display_name": "Conversation"}))
					testSQL(t, s.cache, "UPDATE chat_conversations SET tombstone=1")
				case "workspace tombstone":
					chatUpsert(t, s.cache, "test-chat", chatRecord("chat.workspace", "w", map[string]any{"display_name": "Workspace"}))
					testSQL(t, s.cache, "UPDATE chat_workspaces SET tombstone=1")
				}
				events := 0
				s.opts.Publish = func(_ string, es []wsext.ProjectionEvent) { events += len(es) }
				in := agentProposalInput()
				in.Kind = kind
				if kind == "reaction" {
					in.Payload = json.RawMessage(`{"ext_msg_id":"msg","emoji":":ok:","action":"add"}`)
				}
				_, err := s.CreateProposal(context.Background(), in)
				if !errors.Is(err, ErrAgentReadNotOptedIn) {
					t.Fatalf("private target disclosed validation: %v", err)
				}
				if rt.snapshots != 0 || len(rt.calls) != 0 || events != 0 || testCount(t, s.cache, "chat_proposals", "test-chat") != 0 {
					t.Fatalf("private work: snapshots=%d calls=%v events=%d", rt.snapshots, rt.calls, events)
				}
			})
		}
	}
}
func TestProposalBeforeCommitAbortAndDashboardDefaults(t *testing.T) {
	s, r := serviceFixture(t)
	ctx := context.Background()
	authorizedTestPrefs(t, s.cache, "test-chat", "w", "c", true, false)
	events := 0
	s.opts.Publish = func(_ string, es []wsext.ProjectionEvent) {
		for _, e := range es {
			if e.Kind == "proposal.created" {
				events++
			}
		}
	}
	in := agentProposalInput()
	refusal := errors.New("live session revoked")
	calls := 0
	in.BeforeCommit = func() error { calls++; return refusal }
	// Callback precedes approvalAllowed even when approval mode is disabled.
	if _, err := s.CreateProposal(ctx, in); !errors.Is(err, refusal) {
		t.Fatalf("callback error=%v", err)
	}
	if calls != 1 || events != 0 || testCount(t, s.cache, "chat_proposals", "test-chat") != 0 {
		t.Fatalf("abort committed: calls=%d events=%d", calls, events)
	}
	wire, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err = json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["BeforeCommit"]; ok {
		t.Fatal("RAM hook serialized")
	}
	if _, ok := decoded["RequireAgentReadOptIn"]; ok {
		t.Fatal("Go-only policy serialized")
	}
	// Dashboard drafts retain their existing behavior with no opt-in prefs.
	testSQL(t, s.cache, "DELETE FROM chat_conversation_host_prefs")
	in.RequireAgentReadOptIn = false
	in.BeforeCommit = nil
	in.Mode = "draft"
	p, err := s.CreateProposal(ctx, in)
	if err != nil || p.Status != "draft_saved" || events != 1 || len(r.calls) != 0 {
		t.Fatalf("dashboard draft=%+v %v events=%d calls=%v", p, err, events, r.calls)
	}
}
func TestProposalAgentRechecksOptInAfterPayload(t *testing.T) {
	for _, revoke := range []string{"prefs", "conversation", "workspace"} {
		t.Run(revoke, func(t *testing.T) {
			s, r := serviceFixture(t)
			ctx := context.Background()
			authorizedTestConversation(t, s.cache, "test-chat", "w", "c")
			chatUpsert(t, s.cache, "test-chat", chatRecord("chat.workspace", "w", map[string]any{"display_name": "Workspace"}))
			rt := &agentProposalRuntime{serviceRuntime: r}
			rt.beforeSnapshot = func() {
				switch revoke {
				case "prefs":
					testSQL(t, s.cache, "UPDATE chat_conversation_host_prefs SET agent_read_opt_in=0")
				case "conversation":
					testSQL(t, s.cache, "UPDATE chat_conversations SET tombstone=1")
				case "workspace":
					testSQL(t, s.cache, "UPDATE chat_workspaces SET tombstone=1")
				}
			}
			s.runtime = rt
			events := 0
			s.opts.Publish = func(_ string, es []wsext.ProjectionEvent) { events += len(es) }
			hook := false
			in := agentProposalInput()
			in.Mode = "draft"
			in.BeforeCommit = func() error { hook = true; return nil }
			if _, err := s.CreateProposal(ctx, in); !errors.Is(err, ErrAgentReadNotOptedIn) {
				t.Fatalf("revocation=%v", err)
			}
			if hook || events != 0 || testCount(t, s.cache, "chat_proposals", "test-chat") != 0 {
				t.Fatalf("revocation escaped: hook=%v events=%d", hook, events)
			}
		})
	}
}
