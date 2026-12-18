package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsclaudeimport"
)

func newImportFSFixture(t *testing.T) (*fsFixture, string, string) {
	t.Helper()
	fx := newParallelFSFixture(t, wsagent.BackendWerk)
	state := t.TempDir()
	fx.s.dashboard.dir = func() (string, error) { return state, nil }
	own := filepath.Join(state, "sessions", fx.s.mailboxReplyID(fx.key))
	return fx, state, own
}

func TestFSImportOwnership(t *testing.T) {
	t.Parallel()
	fx, state, own := newImportFSFixture(t)
	other := filepath.Join(state, "sessions", "another-session")
	child, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"imported-claude-transcript.001.jsonl", "import-handoff.json"} {
		mustWrite(t, own, name, "owner-private")
		mustWrite(t, other, name, "other-private")
		for _, tc := range []struct {
			label, key, path string
			denied           bool
		}{
			{"owner", fx.key, filepath.Join(own, name), false},
			{"another session", fx.key, filepath.Join(other, name), true},
			{"child", child, filepath.Join(own, name), true},
			{"keyless", "", filepath.Join(own, name), true},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				if tc.key == "" {
					// Dispatch requires a key; also prove the guard grants no ownership.
					if err := newFSProtection(fx.s.newFSCacheGuard("")).CheckPath(tc.path); !errors.Is(err, errFSImportProtected) {
						t.Fatalf("keyless import guard: %v", err)
					}
				}
				for _, tool := range []string{"fs.read", "fs.grep"} {
					args := map[string]any{"session_key": tc.key, "path": tc.path}
					if tool == "fs.grep" {
						args["pattern"] = "private"
					}
					raw := callToolOnce(t, fx.s, 1, tool, args)
					if got := callResponseIsError(t, raw); got != tc.denied {
						t.Fatalf("%s denied=%v want=%v: %s", tool, got, tc.denied, raw)
					}
					if tc.denied {
						if (tc.key != "" && !strings.Contains(raw, errFSImportProtected.Error())) || strings.Contains(raw, "owner-private") || strings.Contains(raw, "other-private") {
							t.Fatalf("%s private import refusal: %s", tool, raw)
						}
					} else if !strings.Contains(raw, "owner-private") {
						t.Fatalf("%s own import content missing: %s", tool, raw)
					}
				}
			})
		}
	}
	mustWrite(t, own, "ordinary.txt", "ordinary-content")
	if out, failed := fx.call("fs.read", map[string]any{"path": filepath.Join(own, "ordinary.txt")}); !failed || !strings.Contains(out, errFSCacheProtected.Error()) || strings.Contains(out, "ordinary-content") {
		t.Fatalf("%v %s", failed, out)
	}
	staged := filepath.Join(state, wsclaudeimport.StagingDirName, "job")
	mustWrite(t, staged, "ordinary.txt", "staged-private")
	for _, tool := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob"} {
		for _, path := range []string{filepath.Join(staged, "ordinary.txt"), filepath.Join(other, "import-handoff.json"), staged} {
			args := map[string]any{"path": path}
			if tool == "fs.grep" {
				args["pattern"] = "private"
			} else if tool == "fs.glob" {
				args["pattern"] = "**"
			}
			if out, failed := fx.call(tool, args); !failed || !strings.Contains(out, errFSImportProtected.Error()) || strings.Contains(out, "staged-private") || strings.Contains(out, "other-private") {
				t.Fatalf("%s denied=%v %s", tool, failed, out)
			}
		}
	}
}

func TestFSImportGrep(t *testing.T) {
	t.Parallel()
	fx, state, own := newImportFSFixture(t)
	mustWrite(t, own, "import-handoff.json", "needle-owner")
	mustWrite(t, filepath.Join(state, "sessions", "other"), "import-handoff.json", "needle-other")
	mustWrite(t, filepath.Join(state, wsclaudeimport.StagingDirName, "job"), "ordinary.txt", "needle-staging")
	for _, mode := range []string{"legacy", "content", "files", "count"} {
		t.Run(mode, func(t *testing.T) {
			args := map[string]any{"path": filepath.Join(own, "import-handoff.json"), "pattern": "needle"}
			if mode != "legacy" {
				args["mode"] = mode
				args["format"] = "json"
			}
			out, failed := fx.call("fs.grep", args)
			if failed || !strings.Contains(out, "import-handoff.json") || strings.Contains(out, "needle-other") || strings.Contains(out, "needle-staging") || strings.Contains(out, "other"+string(filepath.Separator)+"import-handoff") {
				t.Fatalf("%v %s", failed, out)
			}
		})
	}

	for _, tool := range []string{"fs.grep", "fs.list"} {
		for _, format := range []string{"text", "json"} {
			args := map[string]any{"path": state, "format": format}
			if tool == "fs.grep" {
				args["pattern"] = "needle"
			}
			if out, failed := fx.call(tool, args); !failed || !strings.Contains(out, errFSCacheProtected.Error()) || strings.Contains(out, "needle-owner") || strings.Contains(out, "needle-other") || strings.Contains(out, "needle-staging") {
				t.Fatalf("%s (%s) state directory refusal: %v %s", tool, format, failed, out)
			}
		}
	}
}

func TestFSImportAliases(t *testing.T) {
	t.Parallel()
	fx, state, own := newImportFSFixture(t)
	other := filepath.Join(state, "sessions", "other")
	mustWrite(t, other, "import-handoff.json", "other-private")
	mustWrite(t, own, "import-handoff.json", "owner-private")
	t.Run("import named symlink", func(t *testing.T) {
		alias := filepath.Join(fx.root, "import-handoff.json")
		if err := os.Symlink(filepath.Join(other, "import-handoff.json"), alias); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if out, failed := fx.call("fs.read", map[string]any{"path": alias}); !failed || strings.Contains(out, "other-private") {
			t.Fatalf("%v %s", failed, out)
		}
	})
	t.Run("parent symlink", func(t *testing.T) {
		alias := filepath.Join(fx.root, "alias")
		if err := os.Symlink(other, alias); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if out, failed := fx.call("fs.read", map[string]any{"path": filepath.Join(alias, "import-handoff.json")}); !failed || strings.Contains(out, "other-private") {
			t.Fatalf("%v %s", failed, out)
		}
	})
	t.Run("Windows case", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows case-insensitive paths")
		}
		if out, failed := fx.call("fs.read", map[string]any{"path": strings.ToUpper(filepath.Join(other, "import-handoff.json"))}); !failed || strings.Contains(out, "other-private") {
			t.Fatalf("%v %s", failed, out)
		}
		if out, failed := fx.call("fs.read", map[string]any{"path": strings.ToUpper(filepath.Join(own, "import-handoff.json"))}); failed || !strings.Contains(out, "owner-private") {
			t.Fatalf("%v %s", failed, out)
		}
	})
}

func TestFSImportCodeMode(t *testing.T) {
	t.Parallel()
	fx, state, own := newImportFSFixture(t)
	mustWrite(t, own, "import-handoff.json", "owner-private")
	other := filepath.Join(state, "sessions", "other")
	mustWrite(t, other, "import-handoff.json", "other-private")
	for _, tc := range []struct {
		path   string
		denied bool
	}{{filepath.Join(own, "import-handoff.json"), false}, {filepath.Join(other, "import-handoff.json"), true}} {
		for _, tool := range []string{"read", "grep"} {
			args := map[string]any{"path": tc.path}
			if tool == "grep" {
				args["pattern"] = "private"
			}
			encoded, _ := json.Marshal(args)
			raw := callToolOnce(t, fx.s, 1, "do", map[string]any{"session_key": fx.key, "code": "return await ws.fs." + tool + "(" + string(encoded) + ");"})
			if tc.denied {
				if !strings.Contains(raw, "session-private import files are protected") || strings.Contains(raw, "other-private") {
					t.Fatal(raw)
				}
			} else if !strings.Contains(raw, "owner-private") {
				t.Fatal(raw)
			}
		}
	}
}

func TestFSImportUnavailableState(t *testing.T) {
	t.Parallel()
	fx, _, _ := newImportFSFixture(t)
	fx.s.dashboard.dir = func() (string, error) { return "", errors.New("unavailable") }
	if err := fx.s.newFSCacheGuard("").checkPath(filepath.Join(fx.root, "import-handoff.json")); err != nil {
		t.Fatalf("unavailable state must leave project imports readable: %v", err)
	}
}
