package wsdashboard

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"net/http"
	"strings"
	"testing"
)

func TestHarnessInstructionsRoutes(t *testing.T) {
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	d.config.HarnessInstructionHarnesses = func() []string { return []string{"extension-fixture", "codex"} }
	calls := 0
	d.config.HarnessInstructionsChanged = func() { calls++ }
	const path = "/api/config/harness-instructions"
	own := "http://127.0.0.1:43210"
	got := settingsRequest(t, d, http.MethodGet, path, "", "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), "extension-fixture") || !strings.Contains(got.Body.String(), "announce completion") {
		t.Fatal(got.Code, got.Body)
	}
	for _, origin := range []string{"", "http://evil.example"} {
		got = settingsRequest(t, d, http.MethodPost, path, `{"harness":"codex","action":"disable"}`, origin)
		if got.Code != 403 {
			t.Fatal(got.Code, got.Body)
		}
	}
	for _, body := range []string{`{"harness":"bad.name","action":"reset"}`, `{"harness":"codex","action":"set"}`, `{"harness":"codex","action":"reset","text":"x"}`, `{"harness":"codex","action":"unknown"}`, `{"harness":"codex","action":"reset","scope":"project"}`} {
		got = settingsRequest(t, d, http.MethodPost, path, body, own)
		if got.Code != 400 {
			t.Fatal(got.Code, got.Body)
		}
	}
	for _, body := range []string{`{"harness":"codex","model":"a/b.v1","action":"set","text":"sibling"}`, `{"harness":"codex","action":"set","text":"base"}`, `{"harness":"codex","action":"disable"}`, `{"harness":"codex","action":"reset"}`, `{"harness":"codex","action":"reset"}`} {
		got = settingsRequest(t, d, http.MethodPost, path, body, own)
		if got.Code != 200 {
			t.Fatal(got.Code, got.Body)
		}
	}
	if calls != 5 {
		t.Fatal(calls)
	}
	var view wsconfig.HarnessInstructions
	if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil || view.Models["a/b.v1"].Text != "sibling" || view.Level.Effective != wsconfig.ShippedHarnessInstruction("codex") {
		t.Fatal(view, err)
	}
	for _, action := range []string{"set", "reset"} {
		body := `{"scope":"global","key":"agent.harness_instructions.codex"`
		if action == "set" {
			body += `,"value":{}`
		}
		body += "}"
		got = settingsRequest(t, d, http.MethodPost, "/api/config/"+action, body, own)
		if got.Code == 200 {
			t.Fatal("generic write succeeded")
		}
	}
}
