package wsdashboard

import (
	"strings"
	"testing"
)

func TestPureOverlayBadgeContracts(t *testing.T) {
	css, err := dashboardFS.ReadFile("assets/dashboard-edge-badges.css")
	if err != nil {
		t.Fatal(err)
	}
	js, err := dashboardFS.ReadFile("assets/dashboard-edge-badges.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".d-edge-overlay { position:absolute; inset:0; pointer-events:none;", "height: 20px;"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("missing pure overlay geometry %q", want)
		}
	}
	for _, forbidden := range []string{".d-edge-header {", "min-height: 34px;"} {
		if strings.Contains(string(css), forbidden) {
			t.Errorf("badge CSS still changes header flow: %q", forbidden)
		}
	}
	for _, want := range []string{"convo.parentElement.appendChild(edgeLayer)", `edgeEl("i", "spin")`, "r.top - shell.top - 16"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("missing overlay/shared digital spinner contract %q", want)
		}
	}
}
