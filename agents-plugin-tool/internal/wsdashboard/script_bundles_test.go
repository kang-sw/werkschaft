package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptBundlesExposeServingParts(t *testing.T) {
	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dashboard", "tracker", "usage", "cards", "preview", "files", "companion", "companion-rig-studio", "frame", "settings", "tier-routing"} {
		parts, ok := bundles[name]
		if !ok || len(parts) == 0 {
			t.Errorf("bundle %q is missing or empty", name)
		}
	}
	root := manifestModuleRoot(t)
	for name, parts := range bundles {
		for i, part := range parts {
			if part.Body == "" {
				t.Errorf("bundle %q part %d is empty", name, i)
			}
			if part.File == "" {
				continue
			}
			if strings.HasSuffix(part.File, ".mjs") {
				t.Errorf("bundle %q includes generated module %q", name, part.File)
			}
			if !strings.HasPrefix(part.File, "internal/wsdashboard/assets/") && !strings.HasPrefix(part.File, "internal/wswhiteboard/assets/") {
				t.Errorf("bundle %q has non-module path %q", name, part.File)
				continue
			}
			if _, err := os.Stat(filepath.Join(root, part.File)); err != nil {
				t.Errorf("bundle %q part %q is not an authored source: %v", name, part.File, err)
			}
		}
	}
}

func manifestModuleRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found")
		}
		root = parent
	}
}
