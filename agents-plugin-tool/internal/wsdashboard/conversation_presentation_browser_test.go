//go:build browser

package wsdashboard

import (
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestConversationBadgeNavigationNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	targets := BoardTargetMap{"item-44": boardTopicTarget("plan"), "item-45": boardTopicTarget("other"), "item-46": boardTopicTarget("plan"), "item-51": boardTopicTarget("other"), "item-58": boardTopicTarget("plan"), "e8": boardTopicTarget("other")}
	e := ConvEntry{Answers: []wsinbox.AnswerLine{{IDs: "44..46,51", Value: "ok"}}, Mentions: []wsinbox.Mention{{Topic: "plan", ID: "44", Entry: "e8", Text: "selected board text"}}, BoardTargets: targets}
	card := effectPresentation(t, wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e7", Field: "text", After: `<script>x</script> <ws:wref q="58"/> <ws:wref q="999"/> {{x}}`})
	card.BoardTargets = targets
	card.References = wswhiteboard.NewReferenceLookup(&wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 58, Topic: "plan"}}})
	fixture, err := json.Marshal(map[string]string{"chips": renderNamed(t, "achips", e), "card": renderNamed(t, "whiteboardentry", card)})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "testdata/badge-navigation.test.cjs", string(fixture)).CombinedOutput()
	if err != nil {
		t.Fatalf("badge navigation: %v\n%s", err, out)
	}
	t.Log(string(out))
}
