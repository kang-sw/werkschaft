//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestSessionSwapAuditBootstrapComposer(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "testdata/session-swap-audit-bootstrap-composer.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("session swap audit/bootstrap/composer: %v\n%s", err, out)
	}
	t.Log(string(out))
}
