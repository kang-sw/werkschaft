package mcp

import (
	"context"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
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

func TestFSNativeDirectoryHardlinks(t *testing.T) {
	fx := newFSFixture(t, "werk")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	slot, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	for i, secret := range []string{filepath.Join(home, ".ssh", "id_test"), filepath.Join(slot, "claude", "test-slot", ".credentials.json")} {
		mustWrite(t, filepath.Dir(secret), filepath.Base(secret), "native-private")
		alias := filepath.Join(fx.root, fmt.Sprintf("alias-%d.txt", i))
		if err := os.Link(secret, alias); err != nil {
			t.Skip(err)
		}
		for _, format := range []string{"text", "json"} {
			text, failed := fx.call("fs.read", map[string]any{"path": alias, "format": format})
			if !failed || !strings.Contains(text, "protected") || strings.Contains(text, "native-private") {
				t.Fatalf("read = %v %s", failed, text)
			}
		}
		text, failed := fx.call("fs.grep", map[string]any{"path": alias, "pattern": "native"})
		if !failed || strings.Contains(text, "native-private") {
			t.Fatalf("grep = %v %s", failed, text)
		}
		file, _, err := openBoardReferencedFile([]string{fx.root}, alias)
		if file != nil {
			file.Close()
		}
		if err == nil {
			t.Fatal("referenced hardlink accepted")
		}
		s := NewServerWithOptions(ServerOptions{
			Root: fx.root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: "werk",
			FileWrites: &FileWriteSession{Root: fx.root, Authority: wsfs.AuthorityFull, Record: func(context.Context, FileWriteCall) error {
				t.Error("protected mutation recorded")
				return nil
			}},
		})
		for _, tool := range []string{"fs.write", "fs.edit"} {
			args := map[string]any{"path": alias}
			if tool == "fs.write" {
				args["content"] = "replacement"
			} else {
				args["edits"] = []map[string]string{{"oldText": "native-private", "newText": "replacement"}}
			}
			text, failed := rawCorrelatedToolCall(t, s, tool, "native-write", args)
			if !failed || !strings.Contains(text, "protected") {
				t.Fatalf("%s = %v %s", tool, failed, text)
			}
		}
		s.Close()
		data, err := os.ReadFile(secret)
		if err != nil || string(data) != "native-private" {
			t.Fatalf("secret changed: %q %v", data, err)
		}
	}
}

func TestFSNativeDirectoryHardlinkReferencedTool(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	secret := filepath.Join(home, ".ssh", "id_test")
	mustWrite(t, filepath.Dir(secret), filepath.Base(secret), "native-private")
	alias := filepath.Join(f.root, "reference.txt")
	if err := os.Link(secret, alias); err != nil {
		t.Skip(err)
	}
	key := mintBoardExplorer(t, f)
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "reference.txt"}}})
	resp := referencedCall(t, f, key, map[string]any{"path": "reference.txt"})
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "protected") {
		t.Fatal(doResponseText(resp))
	}
}
