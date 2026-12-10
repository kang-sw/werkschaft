package wsagent

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsremote"
	"io"
	"strings"
	"testing"
)

type remoteBrainGate struct {
	enabled bool
	active  string
}

func (*remoteBrainGate) SubmittedMail(string, []string) error     { return nil }
func (*remoteBrainGate) EndTurn(string) error                     { return nil }
func (g *remoteBrainGate) CompanionRemoteEligible(id string) bool { return g.enabled && id == g.active }

func TestRemoteBrainGateAndChildren(t *testing.T) {
	t.Parallel()
	gate := &remoteBrainGate{enabled: true, active: "brain"}
	r := NewRunner(Options{Dir: t.TempDir(), Log: io.Discard, RemoteMail: gate})
	for _, tc := range []struct {
		id, role string
		parent   bool
	}{
		{"brain", "companion-work", false}, {"prior", "companion-work", false},
		{"body", "companion-body", false}, {"studio", "rig-studio", false},
		{"child", "", true},
	} {
		rec := Record{ReplyID: tc.id, Lead: true, CompanionRole: tc.role}
		if tc.parent {
			rec.Parent = &ParentRef{ReplyID: "parent"}
		}
		c := &conv{r: r, rec: rec}
		r.convs[tc.id] = c
		r.liveOwners.Store(tc.id, c)
	}
	for _, enabled := range []bool{true, false, true} {
		gate.enabled = enabled
		for _, id := range []string{"brain", "prior", "body", "studio", "child"} {
			want := wsremote.Ineligible
			if enabled && id == "brain" {
				want = wsremote.AutoWake
			}
			if got, owned := r.RemoteSessionClass(id); !owned || got != want {
				t.Fatalf("%s enabled=%v: %s/%v", id, enabled, got, owned)
			}
		}
	}
}

// Drive the production idle-stop handler directly and deliver real remote
// ingress through the watched mailbox to a real lead backend and fake holder.
func TestRemoteBrainMailWakesIdleTimeoutAndResumes(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"", "companion-work"} {
		t.Run("role="+role, func(t *testing.T) {
			gate := &remoteBrainGate{enabled: true}
			h := newLeadHarness(t)
			h.opts.RemoteMail = gate
			h.start()
			id, holder := h.runLead("start")
			gate.active = id
			c := h.runner.conv(id)
			c.do(func() { c.rec.CompanionRole = role })
			h.holders.out(holder, turnLines("brain-native", "u1", "ready")...)
			h.idle(id)
			c.do(func() { c.stopProcess("idle_timeout") })
			if h.state(id).Process {
				t.Fatal("idle stop retained process")
			}
			store, err := wsremote.Open(t.TempDir(), wsremote.Options{
				Classify: func(id string) wsremote.SessionClass { class, _ := h.runner.RemoteSessionClass(id); return class },
				Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
					h.mail.deliverFrom(h.record(id).WSKey, strings.TrimPrefix(d.Handle, "id:"), d.Envelope.Content)
					return true, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.SetBinding(id, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			_, err = store.AdmitInbound(context.Background(), wsremote.InboundRequest{ClientID: "phone", ConvID: "dm", EventID: "wake", SessionReplyID: id, ConvKind: wsremote.DirectMessage, Content: "hello Brain"})
			if err != nil {
				t.Fatal(err)
			}
			next := h.holder(id)
			if next == holder {
				t.Fatal("mail did not restart holder")
			}
			spec := h.holders.spawned(next)
			if got, ok := flagValue(spec.Argv, "--resume"); !ok || got != "brain-native" {
				t.Fatalf("resume argv=%v", spec.Argv)
			}
			if !h.runner.IsConversationOpen(id) {
				t.Fatal("wake closed Brain")
			}
		})
	}
}
