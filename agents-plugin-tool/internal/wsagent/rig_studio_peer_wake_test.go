package wsagent

import (
	"strings"
	"testing"
)

// Studio is a hosted lead with an unlisted registration. Both directions
// enter the ordinary Options.Mail watcher, claim mail, and start a holder turn.
func TestRigStudioPeerMailWakesBothDirections(t *testing.T) {
	t.Parallel()
	h, _ := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	lead := h.lead(BackendAgy, LeadOptions{}).ID
	studio, err := h.runner.CreateLead(BackendAgy, t.TempDir(), LeadOptions{CompanionRole: companionRoleRigStudio})
	if err != nil {
		t.Fatal(err)
	}
	if h.row(studio.ID).Unlisted != true || h.row(lead).Unlisted {
		t.Fatal("incorrect Studio/dashboard listing")
	}
	if h.record(lead).Root == h.record(studio.ID).Root {
		t.Fatal("fixture must cross workspaces")
	}
	for _, tc := range []struct{ from, to string }{{lead, studio.ID}, {studio.ID, lead}} {
		key := h.record(tc.to).WSKey
		eventually(t, "peer mailbox watched", func() bool { return h.mail.watched(key) })
		h.mail.deliverFrom(key, tc.from, "cross workspace peer wake")
		eventually(t, "peer mail submitted", func() bool {
			holder := h.record(tc.to).HolderID
			if holder == "" {
				return false
			}
			inputs := agyPromptTexts(h, holder)
			return len(inputs) == 1 && strings.Contains(inputs[0], "cross workspace peer wake") && len(h.record(tc.to).Mail) == 0
		})
		wakes := ringTexts(h.ring(tc.to), "wake")
		if len(wakes) != 1 || !strings.Contains(wakes[0], "cross workspace peer wake") {
			t.Fatalf("%s wake = %q", tc.to, wakes)
		}
	}
}

type rigStudioPromptFixture struct{}

func (rigStudioPromptFixture) BrainPromptHead(string) string        { return "" }
func (rigStudioPromptFixture) BrainPromptHeadForLang(string) string { return "" }
func (rigStudioPromptFixture) RigStudioPrompt() string              { return "Use ws/mailbox.send" }

func TestRigStudioPersistedPromptRefresh(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	r.SetCompanionPromptSource(rigStudioPromptFixture{})
	old := Record{CompanionRole: companionRoleRigStudio, CompanionSystemPrompt: "never try mailbox tools"}
	prompt, changed := r.refreshedCompanionPrompt(old)
	if !changed || prompt != "Use ws/mailbox.send" {
		t.Fatalf("prompt=%q changed=%v", prompt, changed)
	}
	old.CompanionSystemPrompt = prompt
	if _, changed := r.refreshedCompanionPrompt(old); changed {
		t.Fatal("current prompt changed")
	}
}
