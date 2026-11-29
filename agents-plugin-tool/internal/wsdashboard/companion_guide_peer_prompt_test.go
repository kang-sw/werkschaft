package wsdashboard

import (
	"strings"
	"testing"
)

func TestCompanionGuidePromptPeerDiscovery(t *testing.T) {
	var b strings.Builder
	writeCompanionGuidePrompt(&b)
	want := `conv.sessions(workspace="all", status="active", format="json")`
	got := b.String()
	for _, s := range []string{want, "id:<reply-id>", "mailbox.send"} {
		if !strings.Contains(got, s) {
			t.Fatalf("guide prompt missing %q", s)
		}
	}
}
