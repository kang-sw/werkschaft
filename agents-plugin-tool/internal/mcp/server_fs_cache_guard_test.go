package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const fsCacheGuardSecret = "private-guard-token-739821"
const fsCacheGuardAttachment = "0123456789abcdef-1.txt"
const fsCacheGuardBinaryAttachment = "0123456789abcdef-1.bin"
const fsCacheGuardShot = "shot-1234567890-0123456789abcdef.png"

// The dashboard root is deliberately distinct from CacheRoot: both are policy
// roots, and a test must not accidentally cover only cache/dashboard.
func newFSCacheGuardFixture(t *testing.T) (*fsFixture, string, string) {
	t.Helper()
	temp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, temp)
	}
	isolateFSProviderEnv(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), "data"))
	useLeadProfile(t)
	root := t.TempDir()
	// initGit caches a process-lifetime template under TMPDIR. Using its
	// direct initializer keeps this fixture independent of other tests and
	// prevents its template from expiring with this test's isolated TMPDIR.
	initGitDirect(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 900002, root, nil))
	s.conversation, s.execCutover = "lead", "codex"
	fx := &fsFixture{t: t, s: s, root: root, key: key}
	cache, err := wsstate.CacheRoot(fx.s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(filepath.Dir(cache), "daemon-state")
	fx.s.dashboard.dir = func() (string, error) { return state, nil }
	return fx, cache, state
}

func fsCacheGuardArgs(tool, path, format string) map[string]any {
	args := map[string]any{"path": path}
	if format != "" {
		args["format"] = format
	}
	switch tool {
	case "fs.grep":
		args["pattern"] = fsCacheGuardSecret
		args["respect_gitignore"] = false
	case "fs.glob":
		args["pattern"] = "**"
		args["respect_gitignore"] = false
	}
	return args
}

// Include the legacy grep branch (no format/options) as well as both advanced
// formats; fx.call supplies an explicit session_key at the real tools/call gate.
func fsCacheGuardRefused(t *testing.T, fx *fsFixture, key, path string, want error) {
	t.Helper()
	for _, tool := range []string{"fs.read", "fs.list", "fs.grep", "fs.glob"} {
		for _, format := range []string{"text", "json"} {
			args := fsCacheGuardArgs(tool, path, format)
			args["session_key"] = key
			out, failed := fx.call(tool, args)
			if !failed || !strings.Contains(out, want.Error()) || strings.Contains(out, fsCacheGuardSecret) || strings.Contains(out, "public-attachment-token") {
				t.Errorf("%s %s %s: want protected refusal without content; failed=%v: %s", tool, format, path, failed, out)
			}
		}
	}
	out, failed := fx.call("fs.grep", map[string]any{"session_key": key, "path": path, "pattern": fsCacheGuardSecret})
	if !failed || !strings.Contains(out, want.Error()) || strings.Contains(out, fsCacheGuardSecret) || strings.Contains(out, "public-attachment-token") {
		t.Errorf("legacy grep %s: failed=%v: %s", path, failed, out)
	}
}

func fsCacheGuardWrite(t *testing.T, path, content string) {
	t.Helper()
	mustWrite(t, filepath.Dir(path), filepath.Base(path), content)
}

func fsCacheGuardWalkHidden(t *testing.T, fx *fsFixture, root string, hidden []string) {
	t.Helper()
	// A visible control proves the walk actually ran and was not empty due to
	// permission or ignore handling. fs.list itself lists immediate children.
	fsCacheGuardWrite(t, filepath.Join(root, "visible-control.txt"), fsCacheGuardSecret+"-public-control")
	for _, tool := range []string{"fs.list", "fs.glob", "fs.grep"} {
		for _, format := range []string{"text", "json"} {
			out, failed := fx.call(tool, fsCacheGuardArgs(tool, root, format))
			if failed || !strings.Contains(out, "visible-control.txt") {
				t.Fatalf("%s %s parent walk: failed=%v: %s", tool, format, failed, out)
			}
			for _, name := range hidden {
				if strings.Contains(out, name) {
					t.Errorf("%s %s leaked %q: %s", tool, format, name, out)
				}
			}
			if tool == "fs.grep" {
				if format == "json" {
					got := decodeGrep(t, out)
					if got.Truncated || got.ScanStopped || got.Matches == nil || len(*got.Matches) != 1 {
						t.Errorf("grep must find only the public control: %s", out)
					}
				} else if strings.Count(out, fsCacheGuardSecret) != 1 {
					t.Errorf("grep matched protected content: %s", out)
				}
			}
		}
	}
	// With the public match removed, a secret-only search must find nothing.
	fsCacheGuardWrite(t, filepath.Join(root, "visible-control.txt"), "public")
	for _, format := range []string{"text", "json"} {
		out, failed := fx.call("fs.grep", fsCacheGuardArgs("fs.grep", root, format))
		if failed || strings.Contains(out, fsCacheGuardSecret) || strings.Contains(out, "public-attachment-token") {
			t.Errorf("secret-only walk %s: failed=%v: %s", format, failed, out)
		}
		if format == "json" {
			got := decodeGrep(t, out)
			if got.Truncated || got.ScanStopped || got.Matches == nil || len(*got.Matches) != 0 {
				t.Errorf("secret-only walk incomplete or leaked: %s", out)
			}
		}
	}
}

func TestFSCacheGuardNegativeMatrix(t *testing.T) {
	fx, cache, state := newFSCacheGuardFixture(t)
	own := fx.s.mailboxReplyID(fx.key)
	paths := []string{
		filepath.Join(state, "localhost-secret"),
		filepath.Join(state, "endpoint.json"),
		filepath.Join(state, "dashboard.log"),
		filepath.Join(state, "audit", "private-audit.txt"),
		filepath.Join(state, "slots", "slot1", "private-slot.txt"),
		filepath.Join(state, "sessions", "other", "inbox", "attachments", fsCacheGuardAttachment),
		filepath.Join(state, "sessions", "other", "inbox", "attachments", fsCacheGuardBinaryAttachment),
		filepath.Join(state, "sessions", own, "ring", "private-ring.txt"),
		filepath.Join(state, "unknown-future-state.txt"),
		filepath.Join(cache, "mailbox-secret"),
		filepath.Join(cache, "config.json"),
		filepath.Join(cache, "sessions", "key1", "key.json"),
		filepath.Join(cache, "keys", "private-key.json"),
		filepath.Join(cache, "briefs", "private-brief.md"),
		filepath.Join(cache, "unknown-future-cache.txt"),
	}
	for _, rel := range []string{"project.json", "worktree.json", "agents/private-agent.txt", "sessions/private-session.txt", "locks/private-lock.txt", "tmp/private-tmp.txt"} {
		paths = append(paths, filepath.Join(cache, "proj", "key1", filepath.FromSlash(rel)))
	}
	// These fixture-only legacy spellings are explicitly denied by (2803).
	for _, base := range []string{cache, state, filepath.Join(cache, "dashboard")} {
		for _, dir := range []string{"review-paths", "report-paths", "prompt-paths"} {
			paths = append(paths, filepath.Join(base, dir, "legacy-private.txt"))
		}
	}
	for _, path := range paths {
		fsCacheGuardWrite(t, path, fsCacheGuardSecret)
		t.Run(strings.TrimPrefix(path, filepath.Dir(cache)), func(t *testing.T) {
			fsCacheGuardRefused(t, fx, fx.key, path, errFSCacheProtected)
		})
	}
	for _, dir := range []string{cache, state, filepath.Join(cache, "proj"), filepath.Join(cache, "proj", "key1"),
		filepath.Join(cache, "proj", "key1", "shared"), filepath.Join(cache, "scratch"),
		filepath.Join(cache, "sessions"), filepath.Join(state, "sessions")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Run("directory"+strings.TrimPrefix(dir, filepath.Dir(cache)), func(t *testing.T) {
			fsCacheGuardRefused(t, fx, fx.key, dir, errFSCacheProtected)
		})
	}
	hidden := []string{"localhost-secret", "endpoint.json", "dashboard.log", "private-audit", "private-slot",
		"private-ring", "unknown-future", "mailbox-secret", "config.json", "key.json", "private-key",
		"project.json", "worktree.json", "private-agent", "private-session", "private-lock", "private-tmp",
		"private-brief", "legacy-private", fsCacheGuardAttachment, fsCacheGuardBinaryAttachment}
	fsCacheGuardWalkHidden(t, fx, filepath.Dir(cache), append(hidden, filepath.Base(cache), filepath.Base(state)))
}

func TestFSCacheGuardSymlinkEscapes(t *testing.T) {
	fx, cache, state := newFSCacheGuardFixture(t)
	secret := filepath.Join(state, "localhost-secret")
	attachment := filepath.Join(state, "sessions", "other", "inbox", "attachments", fsCacheGuardAttachment)
	for _, path := range []string{secret, attachment} {
		fsCacheGuardWrite(t, path, fsCacheGuardSecret)
	}
	for _, root := range []string{fx.root, filepath.Join(cache, "proj", "key1", "review-paths"), filepath.Join(cache, "scratch", "valid123")} {
		t.Run(filepath.Base(root), func(t *testing.T) {
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			for name, target := range map[string]string{"hidden-secret-link": secret, "hidden-attachment-link": attachment, "hidden-directory-link": state} {
				link := filepath.Join(root, name)
				if err := os.Symlink(target, link); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("symlink privilege unavailable: %v", err)
					}
					t.Fatal(err)
				}
				fsCacheGuardRefused(t, fx, fx.key, link, errFSCacheProtected)
			}
			fsCacheGuardWalkHidden(t, fx, root, []string{"hidden-secret-link", "hidden-attachment-link", "hidden-directory-link", "localhost-secret", fsCacheGuardAttachment})
		})
	}
}

func TestFSCacheGuardTraversalAndMissingOracle(t *testing.T) {
	fx, cache, state := newFSCacheGuardFixture(t)
	secret := filepath.Join(cache, "dashboard", "localhost-secret")
	fsCacheGuardWrite(t, secret, fsCacheGuardSecret)
	// Preserve .. components until tool dispatch; filepath.Join would clean them.
	path := filepath.Join(cache, "proj", "key1", "review-paths") + string(filepath.Separator) +
		filepath.FromSlash("../../../dashboard/localhost-secret")
	fsCacheGuardRefused(t, fx, fx.key, path, errFSCacheProtected)
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(fx.root, "state-link")
	if err := os.Symlink(state, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	fsCacheGuardRefused(t, fx, fx.key, filepath.Join(link, "missing-name"), errFSCacheProtected)
}

func TestFSCacheGuardAllowedArtifacts(t *testing.T) {
	fx, cache, _ := newFSCacheGuardFixture(t)
	for _, rel := range []string{
		"proj/worktreekey/review-paths", "proj/worktreekey/report-paths", "proj/worktreekey/prompt-paths",
		"proj/projectkey/shared/docs", "scratch/valid123", "scratch/valid123/agents/child456",
	} {
		t.Run(rel, func(t *testing.T) {
			root := filepath.Join(cache, filepath.FromSlash(rel))
			path := filepath.Join(root, "nested", "artifact.txt")
			fsCacheGuardWrite(t, path, "public-artifact-token")
			for _, format := range []string{"text", "json"} {
				for _, tool := range []string{"fs.read", "fs.list", "fs.grep", "fs.glob"} {
					target := root
					if tool == "fs.read" {
						target = path
					}
					args := fsCacheGuardArgs(tool, target, format)
					want := "artifact.txt"
					switch tool {
					case "fs.read":
						want = "public-artifact-token"
					case "fs.list":
						want = "nested"
					case "fs.grep":
						args["pattern"] = "public-artifact-token"
					}
					out, failed := fx.call(tool, args)
					if failed || !strings.Contains(out, want) {
						t.Errorf("%s %s: failed=%v: %s", tool, format, failed, out)
					}
				}
			}
		})
	}
}

func TestFSCacheGuardAttachmentLineageAndImports(t *testing.T) {
	fx, _, state := newFSCacheGuardFixture(t)
	child, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, key := range []string{fx.key, child, sibling} {
		id := fx.s.mailboxReplyID(key)
		path := filepath.Join(state, "sessions", id, "inbox", "attachments", fsCacheGuardAttachment)
		fsCacheGuardWrite(t, path, "public-attachment-token")
		paths[key] = path
	}
	for _, key := range []string{fx.key, child} {
		for _, owner := range []string{key, fx.key} {
			for _, format := range []string{"text", "json"} {
				out, failed := fx.call("fs.read", map[string]any{"session_key": key, "path": paths[owner], "format": format})
				if failed || !strings.Contains(out, "public-attachment-token") {
					t.Errorf("own/ancestor attachment: failed=%v: %s", failed, out)
				}
			}
		}
	}
	fsCacheGuardRefused(t, fx, child, paths[sibling], errFSCacheProtected)
	for _, dir := range []string{filepath.Dir(paths[child]), filepath.Join(state, "sessions")} {
		fsCacheGuardRefused(t, fx, child, dir, errFSCacheProtected)
	}
	ownImport := filepath.Join(state, "sessions", fx.s.mailboxReplyID(fx.key), "import-handoff.json")
	fsCacheGuardWrite(t, ownImport, fsCacheGuardSecret)
	for _, format := range []string{"text", "json"} {
		out, failed := fx.call("fs.read", map[string]any{"path": ownImport, "format": format})
		if failed || !strings.Contains(out, fsCacheGuardSecret) || strings.Contains(out, "public-attachment-token") {
			t.Errorf("owner import: failed=%v: %s", failed, out)
		}
	}
	fsCacheGuardRefused(t, fx, child, ownImport, errFSImportProtected)
	staged := filepath.Join(state, wsclaudeimport.StagingDirName, "job", "file.txt")
	fsCacheGuardWrite(t, staged, fsCacheGuardSecret)
	fsCacheGuardRefused(t, fx, fx.key, staged, errFSImportProtected)
}

func TestFSCacheGuardBinaryAttachmentAccess(t *testing.T) {
	fx, _, state := newFSCacheGuardFixture(t)
	child, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	token := "public-attachment-token"
	paths := map[string]string{}
	for _, key := range []string{fx.key, child, sibling} {
		id := fx.s.mailboxReplyID(key)
		path := filepath.Join(state, "sessions", id, "inbox", "attachments", fsCacheGuardBinaryAttachment)
		fsCacheGuardWrite(t, path, token)
		paths[key] = path
	}
	for _, key := range []string{fx.key, child} {
		for _, owner := range []string{key, fx.key} {
			for _, format := range []string{"text", "json"} {
				out, failed := fx.call("fs.read", map[string]any{"session_key": key, "path": paths[owner], "format": format})
				if failed || !strings.Contains(out, token) {
					t.Errorf("own/ancestor binary attachment: failed=%v: %s", failed, out)
				}
			}
		}
	}
	fsCacheGuardRefused(t, fx, child, paths[sibling], errFSCacheProtected)
	dir := filepath.Dir(paths[child])
	fsCacheGuardRefused(t, fx, child, dir, errFSCacheProtected)
	fsCacheGuardRefused(t, fx, child, filepath.Dir(dir), errFSCacheProtected)

	dirNamed := filepath.Join(dir, "0123456789abcdef-3.bin")
	if err := os.MkdirAll(dirNamed, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"fs.list", "fs.glob", "fs.grep"} {
		args := fsCacheGuardArgs(tool, dirNamed, "text")
		args["session_key"] = child
		out, failed := fx.call(tool, args)
		if !failed || !strings.Contains(out, errFSCacheProtected.Error()) {
			t.Errorf("%s directory under exact-file grant: failed=%v: %s", tool, failed, out)
		}
	}
	g := fx.s.newFSCacheGuard(child)
	if got := g.classify(dirNamed); got != fsGuardFile {
		t.Fatalf("directory-named binary fixture is not an exact-file grant: %v", got)
	}
	file, err := os.Open(dirNamed)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.checkOpened(dirNamed, info); !errors.Is(err, errFSCacheProtected) {
		t.Errorf("directory under exact-file grant accepted: %v", err)
	}

	for _, name := range []string{"bad.bin", "0123456789abcdef-r1.bin"} {
		path := filepath.Join(dir, name)
		fsCacheGuardWrite(t, path, token)
		fsCacheGuardRefused(t, fx, fx.key, path, errFSCacheProtected)
		fsCacheGuardRefused(t, fx, child, path, errFSCacheProtected)
	}

	secret := filepath.Join(state, "localhost-secret")
	fsCacheGuardWrite(t, secret, fsCacheGuardSecret)
	symlink := filepath.Join(dir, "0123456789abcdef-2.bin")
	if err := os.Symlink(secret, symlink); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("symlink check skipped: %v", err)
		} else {
			t.Fatal(err)
		}
	} else {
		fsCacheGuardRefused(t, fx, child, symlink, errFSCacheProtected)
	}

	keyless := newFSProtection(fx.s.newFSCacheGuard(""))
	if err := keyless.CheckPath(paths[fx.key]); !errors.Is(err, errFSCacheProtected) {
		t.Errorf("keyless binary attachment: got %v want %v", err, errFSCacheProtected)
	}
}

func TestFSCacheGuardKeylessPolicy(t *testing.T) {
	fx, cache, state := newFSCacheGuardFixture(t)
	fx.s.conversation = "connection123"
	p := newFSProtection(fx.s.newFSCacheGuard(""))
	for _, rel := range []string{"proj/key1/review-paths/file", "proj/key2/report-paths/file", "proj/key3/prompt-paths/file",
		"proj/projectkey/shared/docs/file", "scratch/valid123/file", "scratch/valid123/agents/child456/file"} {
		path := filepath.Join(cache, filepath.FromSlash(rel))
		fsCacheGuardWrite(t, path, "public")
		if err := p.CheckPath(path); err != nil {
			t.Errorf("keyless artifact %s: %v", rel, err)
		}
	}
	for _, tc := range []struct {
		rel  string
		want error
	}{
		{"sessions/" + fx.s.mailboxReplyID(fx.key) + "/inbox/attachments/" + fsCacheGuardAttachment, errFSCacheProtected},
		{"sessions/" + fx.s.mailboxReplyID(fx.key) + "/inbox/attachments/" + fsCacheGuardBinaryAttachment, errFSCacheProtected},
		{"sessions/" + fx.s.mailboxReplyID(fx.key) + "/import-handoff.json", errFSImportProtected},
		{"sessions/other/ring/file", errFSCacheProtected},
		{"sessions/other/screenshots/" + fsCacheGuardShot, errFSCacheProtected},
		{"sessions/" + fx.s.mailboxReplyID(fx.key) + "/screenshots/" + fsCacheGuardShot, errFSCacheProtected},
		{"sessions/connection123/screenshots/" + fsCacheGuardShot, nil},
		{"screenshots/" + fsCacheGuardShot, nil},
	} {
		path := filepath.Join(state, filepath.FromSlash(tc.rel))
		fsCacheGuardWrite(t, path, "fixture")
		if err := p.CheckPath(path); !errors.Is(err, tc.want) {
			t.Errorf("keyless %s: got %v want %v", tc.rel, err, tc.want)
		}
	}
}

func TestFSCacheGuardImagesAndScreenshots(t *testing.T) {
	fx, _, state := newFSCacheGuardFixture(t)
	fx.s.conversation = "conversation123"
	data := studioTestPNG(t)
	child, err := fx.s.sessions.mint(fx.root, roleDelegate, fx.key)
	if err != nil {
		t.Fatal(err)
	}
	childFX := *fx
	childFX.key = child
	for _, rel := range []string{
		"sessions/conversation123/screenshots/" + fsCacheGuardShot,
		"sessions/" + fx.s.mailboxReplyID(fx.key) + "/screenshots/" + fsCacheGuardShot,
		"screenshots/" + fsCacheGuardShot,
	} {
		path := filepath.Join(state, filepath.FromSlash(rel))
		fsCacheGuardWrite(t, path, string(data))
		for _, format := range []string{"text", "json"} {
			checkFSImage(t, fsImageCall(t, fx, map[string]any{"path": path, "format": format}), path, "image/png", data, format == "json")
		}
		// The fallback capability works for a second caller, and a child
		// retains the bound parent's screenshot through real session lineage.
		if !strings.Contains(rel, "conversation123") {
			for _, format := range []string{"text", "json"} {
				checkFSImage(t, fsImageCall(t, &childFX, map[string]any{"path": path, "format": format}), path, "image/png", data, format == "json")
			}
		}
		fsCacheGuardRefused(t, fx, fx.key, filepath.Dir(path), errFSCacheProtected)
	}
	for _, rel := range []string{"private.png", "sessions/sibling/screenshots/" + fsCacheGuardShot,
		"sessions/conversation123/screenshots/shot-bad.png", "screenshots/shot-1-0123456789abcdeg.png"} {
		path := filepath.Join(state, filepath.FromSlash(rel))
		fsCacheGuardWrite(t, path, string(data))
		for _, format := range []string{"text", "json"} {
			resp := fsImageCall(t, fx, map[string]any{"path": path, "format": format})
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), errFSCacheProtected.Error()) {
				t.Errorf("denied image %s: %s", path, doResponseText(resp))
			}
			for _, block := range studioBlocks(t, resp) {
				if block.Type == "image" {
					t.Errorf("denied image returned pixels: %s", path)
				}
			}
		}
	}
}

func TestFSCacheGuardRelocatedAndDefaultRoots(t *testing.T) {
	fx, cache, _ := newFSCacheGuardFixture(t)
	// The fixture relocates WS_CACHE_HOME and isolates HOME before NewServer.
	// The default spelling must remain protected alongside that relocated root.
	for _, root := range []string{cache, filepath.Join(os.Getenv("HOME"), ".cache", wsstate.DefaultCacheDirName)} {
		secret := filepath.Join(root, "dashboard", "localhost-secret")
		fsCacheGuardWrite(t, secret, fsCacheGuardSecret)
		fsCacheGuardRefused(t, fx, fx.key, secret, errFSCacheProtected)
	}
}

func TestFSCacheGuardCanonicalAliases(t *testing.T) {
	fx, _, state := newFSCacheGuardFixture(t)
	secret := filepath.Join(state, "localhost-secret")
	fsCacheGuardWrite(t, secret, fsCacheGuardSecret)
	real, err := filepath.EvalSymlinks(secret)
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"temporary-spelling": secret, "resolved-spelling": real} {
		t.Run(name, func(t *testing.T) {
			fsCacheGuardRefused(t, fx, fx.key, path, errFSCacheProtected)
		})
	}
	t.Run("darwin-data-volume", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("macOS firmlink alias")
		}
		alias := "/System/Volumes/Data" + real
		if _, err := os.Stat(alias); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				t.Skip("data-volume alias is unavailable")
			}
			t.Fatal(err)
		}
		fsCacheGuardRefused(t, fx, fx.key, alias, errFSCacheProtected)
	})
}

func TestFSCacheGuardOpenedHandleReverification(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("platform does not report opened handle paths")
	}
	fx, _, state := newFSCacheGuardFixture(t)
	secret := filepath.Join(state, "localhost-secret")
	fsCacheGuardWrite(t, secret, fsCacheGuardSecret)
	ordinary := filepath.Join(fx.root, "ordinary.txt")
	fsCacheGuardWrite(t, ordinary, "public")
	p := newFSProtection(fx.s.newFSCacheGuard(fx.key))
	if err := p.CheckPath(ordinary); err != nil {
		t.Fatal(err)
	}
	// Deterministic replacement at the check/open boundary, no scheduler race.
	if err := os.Remove(ordinary); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, ordinary); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	file, err := os.Open(ordinary)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, ok := fsHandlePath(file); !ok {
		t.Fatal("expected an opened handle path on this platform")
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.CheckOpened(file, info); !errors.Is(err, errFSCacheProtected) {
		t.Fatalf("opened protected handle accepted: %v", err)
	}
}

func TestFSCacheGuardExactFileRejectsDirectoryHandle(t *testing.T) {
	fx, _, state := newFSCacheGuardFixture(t)
	path := filepath.Join(state, "sessions", fx.s.mailboxReplyID(fx.key), "inbox", "attachments", fsCacheGuardAttachment)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	g := fx.s.newFSCacheGuard(fx.key)
	if got := g.classify(path); got != fsGuardFile {
		t.Fatalf("fixture is not an exact-file grant: %v", got)
	}
	if err := g.checkOpened(path, info); !errors.Is(err, errFSCacheProtected) {
		t.Fatalf("directory under exact-file grant accepted: %v", err)
	}
}

func TestFSCacheGuardClassifier(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		rel  string
		want fsGuardVerdict
	}{
		{"", fsGuardDeny}, {"proj", fsGuardDeny}, {"proj/key1", fsGuardDeny}, {"proj/key1/shared", fsGuardDeny},
		{"proj/key1/review-paths", fsGuardAllow}, {"proj/key1/report-paths/a/b", fsGuardAllow},
		{"proj/key1/prompt-paths/a", fsGuardAllow}, {"proj/key1/shared/docs/a", fsGuardAllow},
		{"proj//review-paths/a", fsGuardDeny}, {"proj/./review-paths/a", fsGuardDeny},
		{"proj/../review-paths/a", fsGuardDeny}, {"scratch", fsGuardDeny}, {"scratch/INVALID", fsGuardDeny},
		{"scratch/bad-id/a", fsGuardDeny}, {"scratch/valid123/a", fsGuardAllow},
	} {
		t.Run("cache/"+tc.rel, func(t *testing.T) {
			if got := fsGuardClassifyCache(strings.Split(tc.rel, "/")); got != tc.want {
				t.Errorf("got %v want %v", got, tc.want)
			}
		})
	}
	g := &fsCacheGuard{bound: true, own: "self123", conversation: "conversation123", lineage: func() []string { return []string{"parent123"} }}
	for _, tc := range []struct {
		rel  string
		want fsGuardVerdict
	}{
		{"", fsGuardDeny}, {"sessions", fsGuardDeny}, {"sessions/self123/inbox/attachments", fsGuardDeny},
		{"sessions/self123/inbox/attachments/" + fsCacheGuardAttachment, fsGuardFile},
		{"sessions/parent123/inbox/attachments/" + fsCacheGuardAttachment, fsGuardFile},
		{"sessions/sibling/inbox/attachments/" + fsCacheGuardAttachment, fsGuardDeny},
		{"sessions/self123/inbox/attachments/bad.txt", fsGuardDeny},
		{"sessions/self123/inbox/attachments/" + fsCacheGuardBinaryAttachment, fsGuardFile},
		{"sessions/parent123/inbox/attachments/" + fsCacheGuardBinaryAttachment, fsGuardFile},
		{"sessions/sibling/inbox/attachments/" + fsCacheGuardBinaryAttachment, fsGuardDeny},
		{"sessions/self123/inbox/attachments/bad.bin", fsGuardDeny},
		{"sessions/self123/inbox/attachments/0123456789abcdef-r1.bin", fsGuardDeny},
		{"sessions/self123/import-handoff.json", fsGuardFile}, {"sessions/parent123/import-handoff.json", fsGuardDenyImport},
		{wsclaudeimport.StagingDirName, fsGuardDenyImport}, {wsclaudeimport.StagingDirName + "/job/file", fsGuardDenyImport},
		{"screenshots", fsGuardDeny}, {"screenshots/" + fsCacheGuardShot, fsGuardFile},
		{"sessions/conversation123/screenshots/" + fsCacheGuardShot, fsGuardFile},
		{"sessions/parent123/screenshots/" + fsCacheGuardShot, fsGuardFile},
		{"sessions/sibling/screenshots/" + fsCacheGuardShot, fsGuardDeny},
		{"screenshots/shot-1-0123456789ABCDEF.png", fsGuardDeny},
		{"screenshots/shot-1-0123456789abcdef.png/child", fsGuardDeny},
	} {
		t.Run("state/"+tc.rel, func(t *testing.T) {
			if got := g.classifyState(strings.Split(tc.rel, "/")); got != tc.want {
				t.Errorf("got %v want %v", got, tc.want)
			}
		})
	}
	root := filepath.Join(t.TempDir(), "root")
	for _, stateFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "state-first", false: "cache-first"}[stateFirst], func(t *testing.T) {
			g := &fsCacheGuard{roots: []fsGuardRoot{
				{segments: fsGuardSegments(root), state: stateFirst},
				{segments: fsGuardSegments(root), state: !stateFirst},
			}}
			// Cache classification denies this path; state classification grants
			// the exact fallback shot, making a tie-order regression observable.
			if got := g.classify(filepath.Join(root, "screenshots", fsCacheGuardShot)); got != fsGuardFile {
				t.Errorf("state root did not win equal-length tie: %v", got)
			}
			if got := g.classify(filepath.Join(root, wsclaudeimport.StagingDirName, "job")); got != fsGuardDenyImport {
				t.Errorf("staging classification lost at root tie: %v", got)
			}
		})
	}
}

// The explorer owner relation grants exactly the owning Lead's validated
// attachment files: no directory, sibling state, import, screenshot or
// lineage, and nothing once the owner lookup stops naming that Lead.
func TestFSCacheGuardExploreLeadRelation(t *testing.T) {
	t.Parallel()
	owner := "lead123"
	g := &fsCacheGuard{bound: true, own: "router123", exploreLead: func() string { return owner }}
	for _, tc := range []struct {
		rel  string
		want fsGuardVerdict
	}{
		{"sessions/lead123/inbox/attachments/" + fsCacheGuardAttachment, fsGuardFile},
		{"sessions/lead123/inbox/attachments/" + fsCacheGuardBinaryAttachment, fsGuardFile},
		{"sessions/lead123/inbox/attachments/0123456789abcdef-1.png", fsGuardFile},
		{"sessions/lead123/inbox/attachments", fsGuardDeny},
		{"sessions/lead123/inbox/attachments/bad.txt", fsGuardDeny},
		{"sessions/lead123/inbox/attachments/" + fsCacheGuardAttachment + "/child", fsGuardDeny},
		{"sessions/lead123/inbox/0123456789abcdef-1.json", fsGuardDeny},
		{"sessions/lead123/import-handoff.json", fsGuardDenyImport},
		{"sessions/lead123/screenshots/" + fsCacheGuardShot, fsGuardDeny},
		{"sessions/sibling/inbox/attachments/" + fsCacheGuardAttachment, fsGuardDeny},
		{"sessions/LEAD123/inbox/attachments/" + fsCacheGuardAttachment, fsGuardDeny},
	} {
		if got := g.classifyState(strings.Split(tc.rel, "/")); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.rel, got, tc.want)
		}
	}
	if g.related(owner) {
		t.Error("owner relation leaked into lineage")
	}
	owner = ""
	if got := g.classifyState(strings.Split("sessions/lead123/inbox/attachments/"+fsCacheGuardAttachment, "/")); got != fsGuardDeny {
		t.Errorf("revoked owner still granted: %v", got)
	}
	if (&fsCacheGuard{}).exploreOwns("") || (&fsCacheGuard{exploreLead: func() string { return "" }}).exploreOwns("") {
		t.Error("empty owner matched an empty id")
	}
}

func TestFSCacheGuardNotesListFormatting(t *testing.T) {
	fx, _, _ := newFSCacheGuardFixture(t)
	root := filepath.Join(fx.root, "ai-docs", "ws-notes")
	fsCacheGuardWrite(t, filepath.Join(root, "note.json"), "{}")
	fsCacheGuardWrite(t, filepath.Join(root, "nested", "child.json"), "{}")
	out, failed := fx.call("fs.list", map[string]any{"path": root})
	if failed || out != "nested/\nnote.json\n" {
		t.Fatalf("notes list child names changed: failed=%v: %q", failed, out)
	}
	out, failed = fx.call("fs.list", map[string]any{"path": root, "format": "json"})
	if failed || !strings.Contains(out, `"name":"nested"`) || !strings.Contains(out, `"name":"note.json"`) {
		t.Fatalf("notes JSON child names changed: failed=%v: %s", failed, out)
	}
}

func TestFSCacheGuardStopFrontier(t *testing.T) {
	for _, reason := range []string{"entries", "time"} {
		for _, tool := range []string{"grep", "glob"} {
			for _, format := range []string{"text", "json"} {
				t.Run(reason+"/"+tool+"/"+format, func(t *testing.T) {
					fx, _, _ := newFSCacheGuardFixture(t)
					root := t.TempDir()
					for _, name := range []string{"a-admitted", "b-protected", "z-unvisited"} {
						if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
							t.Fatal(err)
						}
					}
					// Both spellings cover the protected child on platforms with temp aliases.
					hidden := filepath.Join(root, "b-protected")
					guard := &fsCacheGuard{roots: []fsGuardRoot{
						{segments: fsGuardSegments(hidden)}, {segments: fsGuardSegments(fsGuardResolve(hidden))},
					}}
					if reason == "entries" {
						setCap(t, &fsGrepScanEntries, 1)
					} else {
						// Initialization, directory, batch, first admitted entry; then expire.
						fsDeadlineClock(t, 4)
					}
					var out string
					var err error
					if tool == "glob" {
						out, err = fsGlob(fsLimits{}, guard, root, "**", false, 0, 100, format == "json")
					} else {
						out, err = fsGrepWithOptions(fx.root, root, "hit", "", fsGrepOptions{guard: guard, mode: "content", limit: 100, jsonFormat: format == "json"})
					}
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(out, "b-protected") {
						t.Fatalf("protected frontier disclosed: %s", out)
					}
					// When reason == "entries", fsGrepScanEntries=1 makes f.ReadDir(2) read two
					// batches on a 3-entry directory; OS directory order (e.g. Linux ext4 htree)
					// determines which admitted sibling lands in batch 2 and becomes the frontier.
					// When reason == "time", fsGrepScanEntries=100000 fits all 3 in one sorted batch.
					validFrontier := func(frontier string) bool {
						if reason == "entries" {
							return frontier == "a-admitted" || frontier == "z-unvisited"
						}
						return frontier == "z-unvisited"
					}
					if !(strings.Contains(out, "stopped at z-unvisited") || (reason == "entries" && strings.Contains(out, "stopped at a-admitted"))) {
						t.Fatalf("missing admitted stop notice: %s", out)
					}
					if format == "json" {
						var result struct {
							Stopped  bool            `json:"scan_stopped"`
							Frontier string          `json:"scan_frontier"`
							Stats    fsGrepScanStats `json:"scan_stats"`
						}
						if err := json.Unmarshal([]byte(out), &result); err != nil {
							t.Fatal(err)
						}
						if !result.Stopped || !validFrontier(result.Frontier) || result.Stats.StopReason != reason {
							t.Fatalf("unexpected stop: %+v", result)
						}
					}
				})
			}
		}
	}
}
