package mcp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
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
	cache, err := wsstate.CacheRoot(fx.s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(home, "ordinary.txt"),
		filepath.Join(cache, "proj", "worktree-key", "prompt-paths", "brief.md"),
		filepath.Join(cache, "proj", "worktree-key", "review-paths", "review.md"),
	} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), "public-artifact")
		for _, format := range []string{"text", "json"} {
			text, failed := fx.call("fs.read", map[string]any{"path": path, "format": format})
			if failed || !strings.Contains(text, "public-artifact") {
				t.Fatalf("artifact %s = %v %s", path, failed, text)
			}
		}
	}
	for _, path := range []string{
		filepath.Join(cache, "review-paths", "review.md"),
		filepath.Join(cache, "dashboard", "prompt-paths", "brief.md"),
	} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), "fixture-only-artifact")
		for _, format := range []string{"text", "json"} {
			text, failed := fx.call("fs.read", map[string]any{"path": path, "format": format})
			if !failed || !strings.Contains(text, errFSCacheProtected.Error()) || strings.Contains(text, "fixture-only-artifact") {
				t.Fatalf("legacy artifact %s = %v %s", path, failed, text)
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

func TestFSNativeCredentialsConfinement(t *testing.T) {
	isolateFSProviderEnv(t)
	f := newFSReadConfinementFixture(t)
	secret := filepath.Join(os.Getenv("HOME"), ".codex", "auth.json")
	fsCacheGuardWrite(t, secret, "native-confinement-secret")
	symlink := filepath.Join(f.root, "credential-symlink.txt")
	fsReadConfinementSymlink(t, secret, symlink)
	hardlink := filepath.Join(f.root, "credential-hardlink.txt")
	if err := os.Link(secret, hardlink); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	f.setGrants(filepath.Dir(secret))
	for _, mode := range []string{"off", "warn", "enforce"} {
		f.setMode(t, f.key, mode)
		for _, path := range []string{secret, symlink, hardlink} {
			for _, tool := range []string{"fs.read", "fs.list", "fs.grep", "fs.glob"} {
				for _, inner := range []bool{false, true} {
					args := fsCacheGuardArgs(tool, path, "json")
					args["session_key"] = f.key
					resp := fsReadConfinementInvoke(t, f, inner, tool, args)
					// A listing of an ordinary hard-link file can also fail its
					// directory-shape check; reads and searches must prove identity.
					if !responseIsError(resp) || strings.Contains(doResponseText(resp), "native-confinement-secret") ||
						(tool != "fs.list" || path != hardlink) && !strings.Contains(doResponseText(resp), "protected") {
						t.Fatalf("%s %s inner=%v weakened native credential guard: %s", mode, tool, inner, doResponseText(resp))
					}
					if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
						t.Fatalf("mandatory credential refusal became reach warning: %s", diagnostic)
					}
				}
			}
		}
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

// More directories than the former per-base budget could cover must still be
// completely searchable with one shared protection guard.
func TestFSNativeCredentialWideWalk(t *testing.T) {
	fx := newFSFixture(t, "codex")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	mustWrite(t, filepath.Join(home, ".ssh"), "id_test", "private")
	for i := 0; i < 300; i++ {
		mustWrite(t, fx.root, fmt.Sprintf("dir-%03d/ordinary.txt", i), "public-needle")
	}
	guard := newFSProtection(nil)
	visited := 0
	if err := fsWalk(fx.root, guard, func(path string, d fs.DirEntry) error {
		if d.Name() == "ordinary.txt" {
			visited++
		}
		return nil
	}, func() { t.Error("walk capped") }); err != nil {
		t.Fatal(err)
	}
	if visited != 300 {
		t.Fatalf("walk visited %d files; want 300", visited)
	}
	for _, format := range []string{"text", "json"} {
		offset := 0
		if format == "text" {
			// Text replies have a 4 KiB cap; page directly to the last match.
			offset = 299
		}
		text, failed := fx.call("fs.grep", map[string]any{
			"path": fx.root, "pattern": "public-needle", "format": format, "limit": 1000, "offset": offset,
		})
		if failed || !strings.Contains(text, "dir-299") {
			t.Fatalf("grep failed to reach last directory: %v %s", failed, text)
		}
		if format == "json" {
			result := decodeGrep(t, text)
			if result.Truncated || result.ScanStopped || result.Matches == nil || len(*result.Matches) != 300 {
				t.Fatalf("incomplete grep: %s", text)
			}
		}
		text, failed = fx.call("fs.glob", map[string]any{
			"path": fx.root, "pattern": "**/*.txt", "format": format, "limit": 1000, "offset": offset,
		})
		if failed || !strings.Contains(text, "dir-299") {
			t.Fatalf("glob failed to reach last directory: %v %s", failed, text)
		}
		if format == "json" {
			result := decodeGlob(t, text)
			if result.Truncated || len(result.Entries) != 300 {
				t.Fatalf("incomplete glob: %s", text)
			}
		}
	}
}

// A real over-cap credential directory must yield an explicit error through
// both grep variants and glob, including when a linked ignore file triggers it.
func TestFSNativeCredentialBudgetExhaustion(t *testing.T) {
	fx := newFSFixture(t, "codex")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	credentialDir := filepath.Join(home, ".ssh")
	for i := 0; i < 4097; i++ {
		mustWrite(t, credentialDir, fmt.Sprintf("entry-%04d", i), "private")
	}
	root := filepath.Join(fx.root, "search")
	name := filepath.Join(root, "child", "ordinary.txt")
	mustWrite(t, filepath.Dir(name), filepath.Base(name), "public-needle")
	if err := os.Link(name, filepath.Join(fx.root, "second-link")); err != nil {
		t.Skip(err)
	}
	guard := wsdashboard.NewFileCredentialProtection()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	err = guard.CheckOpened(file, info)
	file.Close()
	if !errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) || !strings.Contains(err.Error(), credentialDir) {
		t.Fatalf("exhausted scan: %v", err)
	}
	for _, source := range []string{"match", "ignore-initial", "ignore-local"} {
		t.Run(source, func(t *testing.T) {
			root, name := root, name
			respectIgnore := source != "match"
			if respectIgnore {
				// Keep the match singly linked and exclude ignore inputs from search
				// candidates: only the ignore reader may exhaust the scan budget.
				root = filepath.Join(fx.root, source)
				name = filepath.Join(root, "child", "ordinary.txt")
				mustWrite(t, filepath.Dir(name), filepath.Base(name), "public-needle")
				ignore := filepath.Join(root, "child", ".gitignore")
				if source == "ignore-initial" {
					ignore = filepath.Join(root, ".git", "info", "exclude")
				}
				mustWrite(t, filepath.Dir(ignore), filepath.Base(ignore), "*.tmp\n")
				if err := os.Link(ignore, filepath.Join(fx.root, source+"-link")); err != nil {
					t.Skip(err)
				}
				// A fresh guard would exhaust the over-cap credential directory if
				// this ordinary match required a hardlink identity scan.
				file, err := os.Open(name)
				if err != nil {
					t.Fatal(err)
				}
				_, err = fsCheckOpened(file, newFSProtection(nil))
				file.Close()
				if err != nil {
					t.Fatalf("ordinary match triggered credential scan: %v", err)
				}
				protection := newFSProtection(nil)
				err = fsWalk(root, protection, func(string, fs.DirEntry) error { return nil },
					func() { t.Error("walk capped") },
					&fsWalkOptions{respectIgnore: true, protection: protection})
				if !errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
					t.Fatalf("walk swallowed ignore scan exhaustion: %v", err)
				}
			}
			if _, err := fsGrep(fx.root, root, "public-needle", "*.txt"); !errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
				t.Fatalf("legacy grep swallowed scan exhaustion: %v", err)
			}
			for _, format := range []string{"text", "json"} {
				if !respectIgnore {
					text, failed := fx.call("fs.read", map[string]any{"path": name, "format": format})
					if !failed || !strings.Contains(text, wsdashboard.ErrProviderCredentialScanBudget.Error()) {
						t.Fatalf("read swallowed scan exhaustion: %v %s", failed, text)
					}
				}
				for _, tool := range []string{"fs.grep", "fs.glob"} {
					args := map[string]any{"path": root, "format": format, "respect_gitignore": respectIgnore}
					if tool == "fs.grep" {
						args["pattern"] = "public-needle"
						args["glob"] = "*.txt"
					} else {
						args["pattern"] = "**/*.txt"
					}
					text, failed := fx.call(tool, args)
					if !failed || !strings.Contains(text, wsdashboard.ErrProviderCredentialScanBudget.Error()) {
						t.Fatalf("%s %s (%s): incomplete search reported success: %v %s", tool, format, source, failed, text)
					}
				}
			}
		})
	}
}

func TestServerFSManagedSlotHistory(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	fx := newFSFixture(t, "codex")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	brain := filepath.Join(root, "agy", "test-slot", ".gemini", "antigravity-cli", "brain")
	for i := 0; i < 4097; i++ {
		mustWrite(t, brain, fmt.Sprint(i), "history")
	}
	ordinary := filepath.Join(fx.root, "ordinary.txt")
	mustWrite(t, fx.root, "ordinary.txt", "public")
	if err := os.Link(ordinary, ordinary+".alias"); err != nil {
		t.Skip(err)
	}
	text, failed := fx.call("fs.read", map[string]any{"path": ordinary})
	if failed || !strings.Contains(text, "public") {
		t.Fatalf("ordinary: %v %s", failed, text)
	}
	secret := filepath.Join(filepath.Dir(brain), "antigravity-oauth-token")
	mustWrite(t, filepath.Dir(secret), filepath.Base(secret), "private")
	alias := filepath.Join(fx.root, "secret.txt")
	if err := os.Link(secret, alias); err != nil {
		t.Skip(err)
	}
	text, failed = fx.call("fs.read", map[string]any{"path": alias})
	if !failed || !strings.Contains(text, "protected") {
		t.Fatalf("credential: %v %s", failed, text)
	}
}
