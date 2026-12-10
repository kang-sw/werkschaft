package wsdashboard

import (
	"strings"
	"testing"
)

// Placeholder swaps, font loading, and width changes still resize the legacy
// textarea. CSS-sized editors follow those changes without script measurement.
func TestComposerRegrowsOnPlaceholderAndWidth(t *testing.T) {
	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	for _, want := range []string{
		"t.placeholder = HINT[inputMode]; growCtext();",
		`wsT("js.cmd.args", cmdSel.name) : ctextHint);` + "\n    grow();",
		"if (w === ctextW) return;",
		"doc.fonts.ready.then(growCtext)",
		"if (ctext && !ctext.wsc && !ctextFieldSizing)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("dashboard.js lacks %q", want)
		}
	}
	css, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".chl.chm {") {
		t.Error("dashboard.css lacks the .chl.chm measuring rule")
	}
}
