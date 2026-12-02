package wswhiteboard

import (
	"os"
	"strings"
	"testing"
)

// Prose, references and inline examples must not hide the following view.
func TestWSViewDogfoodReplyAfterProse(t *testing.T) {
	source, err := os.ReadFile("testdata/dogfood-reply.md")
	if err != nil {
		t.Fatal(err)
	}
	state := wrefState()
	state.Topics[0].Name = "ws-view-showcase"
	out := string(RenderText(string(source), TextTargets{References: NewReferenceLookup(state), HTML: true, Mermaid: true, ViewKey: "reply:dogfood:0"}))
	frames := replyViewFrames(t, out)
	if len(frames) != 1 {
		t.Fatalf("frames=%d: %s", len(frames), out)
	}
	if !strings.Contains(out, "<code>&lt;ws:view&gt;</code>") {
		t.Fatal("inline example lost:", out)
	}
	wantAll(t, capturedView(t, frames[0]["data-srcdoc"]), `open=`, `<v:mermaid`, `<v:tabs`)
}
