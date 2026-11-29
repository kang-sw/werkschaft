package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestSettingsBundleClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test frontend-settings-bundle.test.js locally")
	}
	out, err := exec.Command(node, "--test", "frontend-settings-bundle.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("settings bundle client: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestTierRoutingModelClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/tier-routing-model.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/tier-routing-model.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("tier routing model client: %v\n%s", err, out)
	}
	t.Log(string(out))
}
