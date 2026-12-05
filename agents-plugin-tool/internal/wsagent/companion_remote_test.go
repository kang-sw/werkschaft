package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsremote"
	"io"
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
