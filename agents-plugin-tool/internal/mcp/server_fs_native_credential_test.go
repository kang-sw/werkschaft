package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestFSNativeCredentials(t *testing.T) {
	fx := newFSFixture(t, "codex")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	relocated := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", relocated)
	t.Setenv("CODEX_HOME", filepath.Join(relocated, "codex"))
	paths := []string{
		filepath.Join(home, ".claude", ".credentials.json"),
		filepath.Join(home, ".codex", "auth.json"),
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(home, ".aws", "credentials"),
		filepath.Join(home, ".netrc"),
		filepath.Join(relocated, ".credentials.json"),
		filepath.Join(relocated, "codex", "auth.json"),
	}
	slot, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, filepath.Join(slot, "claude", "test-slot", ".credentials.json"))
	for _, path := range paths {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), "native-secret-value")
		if err := wsdashboard.NewModelFileWriteProtection().CheckPath(path); err == nil {
			t.Fatalf("native credential writable: %s", path)
		}
		for _, format := range []string{"text", "json"} {
			text, failed := fx.call("fs.read", map[string]any{"path": path, "format": format})
			if !failed || !strings.Contains(text, "protected") || strings.Contains(text, "native-secret-value") {
				t.Fatalf("read %s (%s) = %v %s", path, format, failed, text)
			}
		}
		text, failed := fx.call("fs.grep", map[string]any{"path": path, "pattern": "native-secret-value"})
		if !failed || strings.Contains(text, "native-secret-value") {
			t.Fatalf("grep %s = %v %s", path, failed, text)
		}
	}
	for _, name := range []string{"ordinary.txt", filepath.Join(".cache", wsstate.DefaultCacheDirName, "dashboard", "prompt-paths", "brief.md"), filepath.Join(".cache", wsstate.DefaultCacheDirName, "review-paths", "review.md")} {
		path := filepath.Join(home, name)
		mustWrite(t, filepath.Dir(path), filepath.Base(path), "public-artifact")
		for _, format := range []string{"text", "json"} {
			text, failed := fx.call("fs.read", map[string]any{"path": path, "format": format})
			if failed || !strings.Contains(text, "public-artifact") {
				t.Fatalf("artifact %s = %v %s", path, failed, text)
			}
		}
	}
	for _, link := range []struct {
		name   string
		create func(string, string) error
	}{
		{"symlink", os.Symlink}, {"hardlink", os.Link},
	} {
		t.Run(link.name, func(t *testing.T) {
			alias := filepath.Join(fx.root, link.name+".txt")
			if err := link.create(paths[5], alias); err != nil {
				t.Skip(err)
			}
			text, failed := fx.call("fs.read", map[string]any{"path": alias})
			if !failed || !strings.Contains(text, "protected") {
				t.Fatalf("alias = %v %s", failed, text)
			}
		})
	}
}

func TestFSNativeCredentialOpenedIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	path := filepath.Join(home, ".claude", ".credentials.json")
	mustWrite(t, filepath.Dir(path), filepath.Base(path), "secret")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.NewFileCredentialProtection().CheckOpened(file, info); err == nil {
		t.Fatal("opened native credential identity accepted")
	}
}
