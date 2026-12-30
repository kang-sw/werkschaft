package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fsReadConfinementInvoke(t *testing.T, f *fsReadConfinementFixture, inner bool, tool string, args map[string]any) response {
	t.Helper()
	if inner {
		return f.do(t, f.key, "return "+fsReadConfinementJS(t, fsReadConfinementAction{tool: tool}, args)+";")
	}
	return f.call(t, tool, args)
}

func fsReadConfinementPayload(t *testing.T, resp response) string {
	t.Helper()
	blocks, _ := fsReadConfinementBlocks(t, resp)
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

func fsReadConfinementSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func TestFSReadConfinementImageEarlyReturn(t *testing.T) {
	for _, inner := range []bool{false, true} {
		for _, format := range []string{"text", "json"} {
			t.Run(fmt.Sprintf("inner=%v/%s", inner, format), func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				data := studioTestPNG(t)
				path := filepath.Join(f.external, "image.png")
				fsCacheGuardWrite(t, path, string(data))
				args := map[string]any{"path": path, "format": format, "session_key": f.key}
				baseline := fsReadConfinementInvoke(t, f, inner, "fs.read", args)
				if responseIsError(baseline) {
					t.Fatal(doResponseText(baseline))
				}
				if !inner {
					checkFSImage(t, baseline, path, "image/png", data, format == "json")
				}
				want, _ := fsReadConfinementBlocks(t, baseline)
				if len(want) != 2 || want[1].Type != "image" {
					t.Fatalf("baseline image missing: %+v", want)
				}
				for _, mode := range []string{"warn", "enforce"} {
					f.setMode(t, f.key, mode)
					resp := fsReadConfinementInvoke(t, f, inner, "fs.read", args)
					if responseIsError(resp) != (mode == "enforce") {
						t.Fatal(doResponseText(resp))
					}
					assertFSReadConfinementIssue(t, resp, mode, f.root, path, "outside_reach")
					payload, _ := fsReadConfinementBlocks(t, resp)
					if mode == "warn" && !reflect.DeepEqual(payload, want) {
						t.Fatalf("warning altered image or metadata: got=%+v want=%+v", payload, want)
					}
					if mode == "enforce" {
						for _, block := range payload {
							if block.Type == "image" || strings.Contains(block.Text, "sha256") {
								t.Fatalf("refusal disclosed image: %+v", block)
							}
						}
					}
				}
			})
		}
	}
}

func TestFSReadConfinementSymlinkReach(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	f.setMode(t, f.key, "enforce")
	inside := filepath.Join(f.root, "inside.txt")
	outside := filepath.Join(f.root, "outside.txt")
	returning := filepath.Join(f.external, "returning.txt")
	fsReadConfinementSymlink(t, filepath.Join(f.root, "sample.txt"), inside)
	fsReadConfinementSymlink(t, filepath.Join(f.external, "sample.txt"), outside)
	fsReadConfinementSymlink(t, filepath.Join(f.root, "sample.txt"), returning)
	for _, inner := range []bool{false, true} {
		for _, path := range []string{inside, outside, returning} {
			args := map[string]any{"path": path, "format": "json", "session_key": f.key}
			resp := fsReadConfinementInvoke(t, f, inner, "fs.read", args)
			if path == inside {
				if responseIsError(resp) || !strings.Contains(doResponseText(resp), "child needle") {
					t.Fatal(doResponseText(resp))
				}
			} else {
				if !responseIsError(resp) {
					t.Fatalf("symlink widened reach: %s", doResponseText(resp))
				}
				assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, "outside_reach")
			}
		}
	}
	f.setGrants(f.external)
	for _, path := range []string{inside, outside, returning} {
		resp := f.call(t, "fs.read", map[string]any{"path": path, "format": "json"})
		if responseIsError(resp) {
			t.Fatalf("granted symlink refused: %s", doResponseText(resp))
		}
		if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
			t.Fatalf("granted symlink warned: %s", diagnostic)
		}
	}
}

func TestFSReadConfinementMissingBeforeStat(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	f.setMode(t, f.key, "enforce")
	for _, tool := range []string{"fs.read", "fs.list", "fs.grep", "fs.glob"} {
		for _, inner := range []bool{false, true} {
			args := fsCacheGuardArgs(tool, filepath.Join(f.external, "absent"), "json")
			resp := fsReadConfinementInvoke(t, f, inner, tool, args)
			if !responseIsError(resp) || !strings.Contains(fsReadConfinementPayload(t, resp), errFSReadConfinement.Error()) {
				t.Fatalf("%s exposed missing external target: %s", tool, doResponseText(resp))
			}
			assertFSReadConfinementIssue(t, resp, "enforce", f.root, args["path"].(string), "outside_reach")
			args["path"] = filepath.Join(f.root, "absent")
			resp = fsReadConfinementInvoke(t, f, inner, tool, args)
			if !responseIsError(resp) {
				t.Fatalf("%s accepted missing local target", tool)
			}
			if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
				t.Fatalf("local stat failure became a confinement refusal: %s", diagnostic)
			}
		}
	}
}

func TestFSReadConfinementMovedGrant(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	f.setMode(t, f.key, "enforce")
	grant := filepath.Join(filepath.Dir(f.root), "grant")
	moved := filepath.Join(filepath.Dir(f.root), "moved")
	mustWrite(t, grant, "sample.txt", "granted needle\n")
	f.setGrants(grant)
	for _, action := range fsReadConfinementActions() {
		if resp := f.call(t, action.tool, action.args(grant, f.key)); responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
	if err := os.Rename(grant, moved); err != nil {
		t.Fatal(err)
	}
	fsReadConfinementSymlink(t, moved, grant)
	for _, root := range []string{grant, moved} {
		for _, action := range fsReadConfinementActions() {
			args := action.args(root, f.key)
			resp := f.call(t, action.tool, args)
			if !responseIsError(resp) {
				t.Fatalf("moved grant widened reach: %s", doResponseText(resp))
			}
			assertFSReadConfinementIssue(t, resp, "enforce", f.root, args["path"].(string), "outside_reach")
		}
	}
}

func fsReadConfinementCache(t *testing.T, f *fsReadConfinementFixture) (cache, state string) {
	t.Helper()
	cache, err := wsstate.CacheRoot(f.s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	state = filepath.Join(filepath.Dir(cache), "fixture-daemon-state")
	f.s.dashboard.dir = func() (string, error) { return state, nil }
	return cache, state
}

func TestFSReadConfinementArtifactSubtrees(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	cache, _ := fsReadConfinementCache(t, f)
	for _, mode := range []string{"warn", "enforce"} {
		f.setMode(t, f.key, mode)
		for _, rel := range []string{"proj/worktreekey/review-paths", "proj/worktreekey/report-paths", "proj/worktreekey/prompt-paths", "proj/projectkey/shared/docs", "scratch/valid123", "scratch/valid123/agents/child456"} {
			root := filepath.Join(cache, filepath.FromSlash(rel))
			mustWrite(t, root, "sample.txt", "artifact needle\n")
			for _, action := range append(fsReadConfinementActions(), fsReadConfinementAction{name: "list-text", tool: "fs.list", directory: true}) {
				for _, inner := range []bool{false, true} {
					resp := fsReadConfinementInvoke(t, f, inner, action.tool, action.args(root, f.siblingKey))
					if responseIsError(resp) || !strings.Contains(doResponseText(resp), "sample.txt") && action.directory ||
						!action.directory && !strings.Contains(doResponseText(resp), "artifact needle") {
						t.Fatalf("%s %s inner=%v: %s", mode, rel, inner, doResponseText(resp))
					}
					if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
						t.Fatalf("sanctioned artifact warned: %s", diagnostic)
					}
				}
			}
		}
	}
}

func TestFSReadConfinementSpilledArtifact(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	cache, _ := fsReadConfinementCache(t, f)
	f.binding.Scratch = wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "confinementspill", ReplyID: "child"}
	wsstate.ForgetScratchOccupancy("confinementspill")
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("confinementspill") })
	for _, mode := range []string{"warn", "enforce"} {
		f.setMode(t, f.key, mode)
		resp := f.do(t, f.key, `return "spill needle\n".repeat(2000);`)
		match := doSpillNudge.FindStringSubmatch(doResponseText(resp))
		if responseIsError(resp) || match == nil {
			t.Fatalf("scratch spill failed: %s", doResponseText(resp))
		}
		path := match[3]
		if filepath.Dir(path) != filepath.Join(f.binding.Scratch.SessionDir(), doSpillDirName) {
			t.Fatalf("spill did not use bound scratch subtree: %s", path)
		}
		for _, inner := range []bool{false, true} {
			resp := fsReadConfinementInvoke(t, f, inner, "fs.read", map[string]any{"path": path, "format": "json", "max_bytes": 128})
			if responseIsError(resp) || !strings.Contains(doResponseText(resp), "spill needle") {
				t.Fatalf("bound spill unreadable: %s", doResponseText(resp))
			}
			if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
				t.Fatalf("sanctioned spill warned: %s", diagnostic)
			}
		}
	}
}

func TestFSReadConfinementArtifactExactFiles(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	_, state := fsReadConfinementCache(t, f)
	attachment := func(key string) string {
		return filepath.Join(state, "sessions", f.s.mailboxReplyID(key), "inbox", "attachments", fsCacheGuardAttachment)
	}
	shot := func(key string) string {
		return filepath.Join(state, "sessions", f.s.mailboxReplyID(key), "screenshots", fsCacheGuardShot)
	}
	imp := func(key string) string {
		return filepath.Join(state, "sessions", f.s.mailboxReplyID(key), "import-handoff.json")
	}
	allowed := []string{attachment(f.key), attachment(f.leadKey), shot(f.key), shot(f.leadKey), imp(f.key)}
	denied := []string{attachment(f.siblingKey), shot(f.siblingKey), imp(f.leadKey), imp(f.siblingKey), filepath.Dir(attachment(f.key)),
		attachment(f.key) + string(filepath.Separator) + "child", filepath.Join(state, "localhost-secret")}
	for _, path := range append(append([]string{}, allowed...), attachment(f.siblingKey), shot(f.siblingKey), imp(f.leadKey), imp(f.siblingKey), filepath.Join(state, "localhost-secret")) {
		fsCacheGuardWrite(t, path, "artifact needle\n")
	}
	directoryFile := filepath.Join(filepath.Dir(attachment(f.key)), "0123456789abcdef-2.txt")
	if err := os.MkdirAll(directoryFile, 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"warn", "enforce"} {
		f.setMode(t, f.key, mode)
		for _, path := range allowed {
			for _, key := range []string{"", f.leadKey, f.siblingKey} {
				args := map[string]any{"path": path, "format": "json"}
				if key != "" {
					args["session_key"] = key
				}
				resp := f.call(t, "fs.read", args)
				if responseIsError(resp) || !strings.Contains(doResponseText(resp), "artifact needle") {
					t.Fatalf("own/ancestor exact file: %s", doResponseText(resp))
				}
				if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
					t.Fatal(diagnostic)
				}
			}
		}
		for _, path := range denied {
			resp := f.call(t, "fs.read", map[string]any{"path": path, "session_key": f.leadKey})
			if !responseIsError(resp) || strings.Contains(doResponseText(resp), "artifact needle") || !strings.Contains(doResponseText(resp), "protected") {
				t.Fatalf("artifact scope widened: %s", doResponseText(resp))
			}
		}
		for _, path := range []string{filepath.Dir(attachment(f.key)), directoryFile} {
			for _, tool := range []string{"fs.list", "fs.grep", "fs.glob"} {
				resp := f.call(t, tool, fsCacheGuardArgs(tool, path, "json"))
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), errFSCacheProtected.Error()) {
					t.Fatalf("exact file became enumerable: %s", doResponseText(resp))
				}
			}
		}
	}
}

func TestFSCacheGuardConfinementUnconditional(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	cache, state := fsReadConfinementCache(t, f)
	paths := []string{filepath.Join(state, "localhost-secret"), filepath.Join(state, "sessions", "unrelated", "meta.json"),
		filepath.Join(cache, "proj", "worktreekey", "private.json")}
	for _, path := range paths {
		fsCacheGuardWrite(t, path, fsCacheGuardSecret)
	}
	alias := filepath.Join(f.root, "cache-secret.txt")
	fsReadConfinementSymlink(t, paths[0], alias)
	paths = append(paths, alias)
	// Parent grants and confinement warn mode cannot weaken the cache guard.
	f.setGrants(cache, state)
	for _, mode := range []string{"off", "warn", "enforce"} {
		f.setMode(t, f.key, mode)
		for _, path := range paths {
			for _, tool := range []string{"fs.read", "fs.list", "fs.grep", "fs.glob"} {
				for _, inner := range []bool{false, true} {
					args := fsCacheGuardArgs(tool, path, "json")
					args["session_key"] = f.key
					resp := fsReadConfinementInvoke(t, f, inner, tool, args)
					if !responseIsError(resp) || !strings.Contains(doResponseText(resp), errFSCacheProtected.Error()) || strings.Contains(doResponseText(resp), fsCacheGuardSecret) {
						t.Fatalf("%s %s inner=%v weakened cache guard: %s", mode, tool, inner, doResponseText(resp))
					}
					if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
						t.Fatalf("mandatory cache refusal became reach warning: %s", diagnostic)
					}
				}
			}
		}
	}
}

func TestFSReadConfinementExploreAttachments(t *testing.T) {
	for _, mode := range []string{"warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			f := newRouterAttachmentFixture(t)
			f.b.root = fsGuardResolve(f.root)
			if err := f.s.sessions.setOverride(f.hosted, wsconfig.ItemFSReadConfinement, mode); err != nil {
				t.Fatal(err)
			}
			// Retain the real silent worker's nil FileWrites and live owner/root
			// binding; UnitSilentExplore separately covers admission failure paths.
			png := f.attachment(f.lead, routerAttachmentPNG)
			text := f.attachment(f.lead, routerAttachmentText)
			data := studioTestPNG(t)
			fsCacheGuardWrite(t, png, string(data))
			fsCacheGuardWrite(t, text, routerAttachmentSecret)
			for _, key := range []string{"", routerAttachmentKey} {
				for _, path := range []string{png, text} {
					args := map[string]any{"path": path, "format": "json"}
					if key != "" {
						args["session_key"] = key
					}
					resp := f.call("fs.read", args)
					if path == png {
						checkFSImage(t, resp, png, "image/png", data, true)
					} else if responseIsError(resp) || !strings.Contains(doResponseText(resp), routerAttachmentSecret) {
						t.Fatal(doResponseText(resp))
					}
					if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
						t.Fatalf("owned attachment warned: %s", diagnostic)
					}
				}
			}
			peer := f.attachment(f.peer, routerAttachmentPNG)
			fsCacheGuardWrite(t, peer, string(data))
			for _, path := range []string{peer, filepath.Dir(png)} {
				f.refused(t, "fs.read", map[string]any{"path": path}, errFSCacheProtected.Error())
			}
			for _, tool := range []string{"fs.list", "fs.grep", "fs.glob"} {
				f.refused(t, tool, fsCacheGuardArgs(tool, filepath.Dir(png), "json"), errFSCacheProtected.Error())
			}
			f.refused(t, "fs.read", map[string]any{"path": png, "session_key": f.hosted}, "read-only exploration")
			// Reading the Lead's exact attachment must not grant its directory or
			// an unrelated external file to the active silent child.
			outside := filepath.Join(wstestutil.CanonicalTempDir(t), "external.txt")
			fsCacheGuardWrite(t, outside, "external needle")
			resp := f.call("fs.read", map[string]any{"path": outside})
			if responseIsError(resp) != (mode == "enforce") {
				t.Fatal(doResponseText(resp))
			}
			assertFSReadConfinementIssue(t, resp, mode, f.b.root, outside, "outside_reach")
		})
	}
}

func TestFSReadConfinementRigStudioPack(t *testing.T) {
	s, key, _ := newRigStudioCodeModeFixture(t, "codex")
	entry, ok := s.hostedSessionEntry()
	if !ok {
		t.Fatal("missing Rig Studio binding")
	}
	wrongKey, err := s.sessions.mint(entry.root, roleDelegate, key)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, entry.root, "sample.txt", "studio needle\n")
	outside := wstestutil.CanonicalTempDir(t)
	mustWrite(t, outside, "sample.txt", "external needle\n")
	fsReadConfinementSymlink(t, outside, filepath.Join(entry.root, "escape"))
	for _, mode := range []string{"warn", "enforce"} {
		if err := s.sessions.setOverride(key, wsconfig.ItemFSReadConfinement, mode); err != nil {
			t.Fatal(err)
		}
		for _, supplied := range []string{"", key, wrongKey} {
			for _, action := range fsReadConfinementActions() {
				for _, root := range []string{".", "..", outside, "escape"} {
					for _, inner := range []bool{false, true} {
						args := action.args(root, supplied)
						var resp response
						if inner {
							resp = runDo(t, s, key, "return "+fsReadConfinementJS(t, action, args)+";")
						} else {
							resp = s.callTool(context.Background(), doRequest(json.RawMessage("1"), action.tool, args, nil))
						}
						if supplied == wrongKey {
							if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "does not match this Rig Studio connection") {
								t.Fatalf("Rig Studio substituted key admitted: %s", doResponseText(resp))
							}
						} else if root == "." {
							if responseIsError(resp) || !strings.Contains(doResponseText(resp), "needle") && !action.directory {
								t.Fatalf("%s inner=%v %s local read: %s", mode, inner, action.tool, doResponseText(resp))
							}
						} else if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "escapes pack root") {
							t.Fatalf("Rig Studio boundary widened: %s", doResponseText(resp))
						}
					}
				}
			}
		}
	}
}
