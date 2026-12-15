//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionScrollProducerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium steady-scroll fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "testdata/companion-scroll-producer.browser.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("companion scroll: %v\n%s", err, out)
	}
	t.Log(string(out))
}
