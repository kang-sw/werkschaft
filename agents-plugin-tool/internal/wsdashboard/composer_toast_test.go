package wsdashboard

import (
	"net/http"
	"strings"
	"testing"
)

// TestComposerHasNoNoteRow pins that the live composer reserves no row for
// notes: its outcomes are toasts.
func TestComposerHasNoNoteRow(t *testing.T) {
	f := startPageFixture(t)
	code, live := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession = %d", code)
	}
	if !strings.Contains(live, `id="ctext"`) {
		t.Fatal("live session page has no composer")
	}
	if strings.Contains(live, `id="cnote"`) || strings.Contains(live, `class="cnote"`) || strings.Contains(live, ".cnote {") {
		t.Error("live session page still carries the composer note row")
	}
}
