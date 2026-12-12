package wsdashboard

import (
	"encoding/json"
	"html"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func captureHistoryFixtures(t *testing.T) []struct {
	Name, Text string
	Capture    wsinbox.Capture
} {
	t.Helper()
	data, err := os.ReadFile("../wsinbox/testdata/capture-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Valid []struct {
			Name, Text string
			Capture    wsinbox.Capture
		}
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f.Valid
}

func captureHistoryBlock(t *testing.T, c wsinbox.Capture) string {
	t.Helper()
	text, err := wsinbox.CaptureBlock(c)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestCaptureHistoryBadgesAndVisibleNote(t *testing.T) {
	for _, fixture := range captureHistoryFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			for _, held := range []bool{true, false} {
				output := selectionHistoryRender(t, wsinbox.Entry{Parts: []string{fixture.Text}}, t.TempDir(), held, nil)
				if strings.Count(output, `class="icapsule icapsule-capture"`) != 1 || strings.Contains(output, "&lt;ws:capture") {
					t.Fatalf("held=%v missing capture badge: %s", held, output)
				}
				if strings.Contains(output, "<ws:note>") || strings.Contains(output, "<script>") {
					t.Fatal("unescaped capture text")
				}
				if note := fixture.Capture.Note; note != "" {
					// The note follows both closing template and badge; LF is kept.
					want := `</template></span><span class="icapsule-capture-note" aria-label="Note">` + html.EscapeString(note) + "</span>"
					if !strings.Contains(output, want) {
						t.Fatalf("held=%v note not visible outside badge: %s", held, output)
					}
				} else if strings.Contains(output, `class="icapsule-capture-note"`) {
					t.Fatal("empty note element")
				}
				if fixture.Capture.Card == "window" {
					if strings.Contains(output, "<b>Path</b>") || !strings.Contains(output, "Window capture") {
						t.Fatal("window path/label incorrect")
					}
				} else if !strings.Contains(output, html.EscapeString(fixture.Capture.Path)) {
					t.Fatal("path missing")
				}
				if d := fixture.Capture.DOM; d != nil {
					for _, item := range d.Items {
						if !strings.Contains(output, html.EscapeString(item.Selector)) || !strings.Contains(output, html.EscapeString(item.Text)) {
							t.Fatal("DOM item lost")
						}
					}
					if !strings.Contains(output, "Untrusted page data") || !strings.Contains(output, "Partial DOM sample") {
						t.Fatal("DOM trust/sampling caption missing")
					}
				}
			}
		})
	}
}
