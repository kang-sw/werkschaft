package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestAuditRowsClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test frontend-audit-rows.test.js locally")
	}
	out, err := exec.Command(node, "--test", "frontend-audit-rows.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("audit rows client: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestCompanionBrainSignalsClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test frontend-companion-brain-signals.test.js locally")
	}
	out, err := exec.Command(node, "--test", "frontend-companion-brain-signals.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("companion brain signals client: %v\n%s", err, out)
	}
	t.Log(string(out))
}
