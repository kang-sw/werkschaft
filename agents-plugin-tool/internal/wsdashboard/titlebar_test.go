package wsdashboard

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDesktopTitlebarUpdates(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "testdata/titlebar.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("titlebar updates: %v: %s", err, out)
	}
}

func TestDesktopTitlebarFallbackTemplates(t *testing.T) {
	for _, name := range []string{"login-gate", "companion-rig-studio"} {
		raw, err := os.ReadFile("assets/" + name + ".tmpl")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`name="ws-unified-titlebar" content="1"`, `class="desktop-fallback"`, `id="desktop-menu"`, `aria-label="Home"`, `id="desktop-caps"`, `data-cap="minimize"`, `data-cap="toggle-maximize"`, `data-cap="close"`} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s missing %s", name, want)
			}
		}
	}
}
