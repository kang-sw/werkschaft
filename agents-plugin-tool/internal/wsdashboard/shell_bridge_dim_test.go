package wsdashboard

import (
	"strings"
	"testing"
)

// The session telemetry modal (.ssu-back.open) is a body-mounted backdrop at
// a local z-index; the shell frame only rises above the outer rail when the
// bridge's dim() lists it and the body observer re-reads on its class toggle.
func TestShellBridgeDimsSessionUsageModal(t *testing.T) {
	raw, err := dashboardFS.ReadFile("assets/dashboard-shell-bridge.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	start := strings.Index(src, "function dim() {")
	if start < 0 {
		t.Fatal("dashboard-shell-bridge.js has no dim()")
	}
	end := strings.Index(src[start:], "function toastOverlap")
	if end < 0 || !strings.Contains(src[start:start+end], ".ssu-back.open") {
		t.Error("dim() does not list .ssu-back.open")
	}
	if !strings.Contains(src, `attributeFilter: ["open", "hidden", "class"]`) {
		t.Error("the body observer does not watch class, so .ssu-back open/close never re-reads dim()")
	}
}
