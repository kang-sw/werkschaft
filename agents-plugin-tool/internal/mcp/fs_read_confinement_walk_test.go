package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestFSReadConfinementWalkPartialSkips(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	root := filepath.Join(f.root, "walk")
	mustWrite(t, root, "visible.txt", "public needle\n")
	mustWrite(t, root, "nested/real.txt", "public needle\n")
	mustWrite(t, f.external, "directory-only.txt", "external needle\n")
	escaping := []string{"escape-a.txt", "escape-b.txt", "escape-dir"}
	for _, name := range escaping {
		target := filepath.Join(f.external, "sample.txt")
		if name == "escape-dir" {
			target = f.external
		}
		fsReadConfinementSymlink(t, target, filepath.Join(root, name))
	}
	fsReadConfinementSymlink(t, filepath.Join(root, "nested"), filepath.Join(root, "inside-link"))
	for _, tool := range []string{"fs.list", "fs.grep", "fs.glob"} {
		for _, format := range []string{"text", "json"} {
			for _, inner := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/inner=%v", tool, format, inner), func(t *testing.T) {
					args := fsCacheGuardArgs(tool, root, format)
					args["pattern"] = "**"
					if tool == "fs.list" {
						delete(args, "pattern")
					} else if tool == "fs.grep" {
						args["pattern"] = "needle"
					}
					args["session_key"] = f.key
					f.setMode(t, f.key, "off")
					baseline := fsReadConfinementInvoke(t, f, inner, tool, args)
					if responseIsError(baseline) || !strings.Contains(doResponseText(baseline), "visible.txt") {
						t.Fatal(doResponseText(baseline))
					}
					want, _ := fsReadConfinementBlocks(t, baseline)
					for _, mode := range []string{"warn", "enforce"} {
						f.setMode(t, f.key, mode)
						resp := fsReadConfinementInvoke(t, f, inner, tool, args)
						if responseIsError(resp) {
							t.Fatalf("partial walk refused: %s", doResponseText(resp))
						}
						payload, diagnostic := fsReadConfinementBlocks(t, resp)
						if mode == "warn" && !reflect.DeepEqual(payload, want) {
							t.Fatalf("warning changed baseline walk: got=%+v want=%+v", payload, want)
						}
						if !inner && format == "json" && (len(payload) != 1 || !json.Valid([]byte(payload[0].Text))) {
							t.Fatalf("corrupt JSON handler result: %+v", payload)
						}
						text := fsReadConfinementPayload(t, resp)
						if !strings.Contains(text, "visible.txt") {
							t.Fatalf("local control lost: %s", text)
						}
						for _, name := range escaping {
							if mode == "enforce" && strings.Contains(text, name) {
								t.Fatalf("escaping entry included in payload: %s", text)
							}
						}
						for _, forbidden := range []string{"escape-dir/directory-only.txt", "inside-link/real.txt"} {
							if strings.Contains(filepath.ToSlash(text), forbidden) {
								t.Fatalf("walk followed directory symlink: %s", text)
							}
						}
						issues, overflow, worktree, _ := decodeFSReadDiagnostic(t, diagnostic)
						seen := map[string]bool{}
						for _, issue := range issues {
							if issue.Mode != mode || issue.Reason != "outside_reach" {
								t.Fatalf("unexpected walk issue: %+v", issue)
							}
							seen[issue.Path] = true
						}
						if overflow || worktree != f.root || len(seen) != len(escaping) {
							t.Fatalf("walk diagnostics not aggregated: %s", diagnostic)
						}
						for _, name := range escaping {
							if !seen[filepath.Join(root, name)] {
								t.Fatalf("missing skipped entry %s: %s", name, diagnostic)
							}
						}
					}
				})
			}
		}
	}
	// Aggregate skips apply only to implicit entries. An explicit target is a
	// refusal for every walking tool, even after the parent walk succeeded.
	f.setMode(t, f.key, "enforce")
	for _, tool := range []string{"fs.list", "fs.grep", "fs.glob"} {
		path := filepath.Join(root, "escape-dir")
		resp := f.call(t, tool, fsCacheGuardArgs(tool, path, "json"))
		if !responseIsError(resp) {
			t.Fatalf("explicit escape accepted: %s", doResponseText(resp))
		}
		assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, "outside_reach")
	}
}

func TestFSReadConfinementGrantedDirectoryLinksNoFollow(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	root := filepath.Join(f.root, "walk")
	mustWrite(t, root, "visible.txt", "needle\n")
	mustWrite(t, f.external, "external-only.txt", "needle\n")
	fsReadConfinementSymlink(t, f.external, filepath.Join(root, "granted-link"))
	f.setGrants(f.external)
	for _, mode := range []string{"warn", "enforce"} {
		f.setMode(t, f.key, mode)
		for _, tool := range []string{"fs.grep", "fs.glob"} {
			args := fsCacheGuardArgs(tool, root, "json")
			if tool == "fs.grep" {
				args["pattern"] = "needle"
			}
			resp := f.call(t, tool, args)
			if responseIsError(resp) || !strings.Contains(doResponseText(resp), "visible.txt") || strings.Contains(doResponseText(resp), "external-only.txt") {
				t.Fatalf("granted directory link followed: %s", doResponseText(resp))
			}
			if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
				t.Fatalf("granted directory link warned: %s", diagnostic)
			}
		}
	}
}

func TestFSReadConfinementOpenedHandles(t *testing.T) {
	for _, scenario := range []string{"moved", "unavailable"} {
		for _, mode := range []string{"off", "warn", "enforce"} {
			for _, action := range append(fsReadConfinementActions(), fsReadConfinementAction{name: "list-text", tool: "fs.list", directory: true}, fsReadConfinementAction{name: "image", tool: "fs.read", json: true}) {
				t.Run(scenario+"/"+mode+"/"+action.name, func(t *testing.T) {
					f := newFSReadConfinementFixture(t)
					root := filepath.Join(f.root, "probe")
					mustWrite(t, root, "sample.txt", "opened needle\n")
					args := action.args(root, f.key)
					if action.name == "image" {
						args["path"] = filepath.Join(root, "image.png")
						fsCacheGuardWrite(t, args["path"].(string), string(studioTestPNG(t)))
					}
					if action.directory && action.tool != "fs.list" {
						args["respect_gitignore"] = false
					}
					baseline := f.call(t, action.tool, args)
					if responseIsError(baseline) {
						t.Fatal(doResponseText(baseline))
					}
					f.setMode(t, f.key, mode)
					path := args["path"].(string)
					calls := 0
					var skipReason string
					var hookErr error
					var movedPath string
					f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
						if file.Name() != path {
							return fsHandlePath(file)
						}
						calls++
						if scenario == "unavailable" {
							return "", false
						}
						if movedPath != "" {
							return movedPath, true
						}
						if calls == 1 {
							if _, ok := fsHandlePath(file); !ok {
								skipReason = "platform does not report opened handle paths"
								return "", false
							}
							// The handle is open after lexical admission. Move its target
							// outside reach and retain the original spelling as a link.
							moved := filepath.Join(f.external, "moved")
							if err := os.Rename(path, moved); err != nil {
								if runtime.GOOS == "windows" {
									movedPath = moved
									return movedPath, true
								}
								hookErr = err
								return fsHandlePath(file)
							}
							if err := os.Symlink(moved, path); err != nil {
								if runtime.GOOS == "windows" {
									skipReason = fmt.Sprintf("symlink privilege unavailable: %v", err)
									return "", false
								}
								hookErr = err
								return fsHandlePath(file)
							}
						}
						return fsHandlePath(file)
					}
					resp := f.call(t, action.tool, args)
					if skipReason != "" {
						t.Skip(skipReason)
					}
					if hookErr != nil {
						t.Fatal(hookErr)
					}
					if responseIsError(resp) != (mode == "enforce") {
						t.Fatalf("opened %s: %s", scenario, doResponseText(resp))
					}
					if mode == "off" {
						if calls != 0 || !reflect.DeepEqual(resp.Result, baseline.Result) {
							t.Fatalf("off consulted confinement handle seam or changed payload: calls=%d", calls)
						}
						return
					}
					if calls == 0 {
						t.Fatal("opened-handle recheck was not exercised")
					}
					reason := "outside_reach"
					if scenario == "unavailable" {
						reason = "unverified_handle"
					}
					assertFSReadConfinementIssue(t, resp, mode, f.root, path, reason)
					if mode == "warn" {
						want, _ := fsReadConfinementBlocks(t, baseline)
						got, _ := fsReadConfinementBlocks(t, resp)
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("warn changed opened payload: got=%+v want=%+v", got, want)
						}
					}
				})
			}
		}
	}
}

func TestFSReadConfinementWalkOpenedDirectorySkip(t *testing.T) {
	for _, mode := range []string{"warn", "enforce"} {
		for _, tool := range []string{"fs.grep", "fs.glob"} {
			t.Run(mode+"/"+tool, func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				root := filepath.Join(f.root, "walk")
				child := filepath.Join(root, "child")
				mustWrite(t, root, "visible.txt", "needle\n")
				mustWrite(t, child, "moved.txt", "needle\n")
				args := fsCacheGuardArgs(tool, root, "json")
				if tool == "fs.grep" {
					args["pattern"] = "needle"
				}
				args["session_key"] = f.key
				baseline := f.call(t, tool, args)
				if responseIsError(baseline) {
					t.Fatal(doResponseText(baseline))
				}
				f.setMode(t, f.key, mode)
				moved := false
				childOpens, moveAt := 0, 1
				if tool == "fs.glob" {
					// Glob first opens the directory as a result entry, then
					// opens it for traversal. Swap only at that latter boundary.
					moveAt = 2
				}
				var skipReason string
				var hookErr error
				var movedTarget string
				f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
					if file.Name() == child {
						childOpens++
						if movedTarget != "" {
							return movedTarget, true
						}
						if childOpens == moveAt {
							if _, ok := fsHandlePath(file); !ok {
								skipReason = "platform does not report opened handle paths"
								return "", false
							}
							target := filepath.Join(f.external, "moved-child")
							if err := os.Rename(child, target); err != nil {
								if runtime.GOOS == "windows" {
									movedTarget = target
									moved = true
									return movedTarget, true
								}
								hookErr = err
								return fsHandlePath(file)
							}
							if err := os.Symlink(target, child); err != nil {
								if runtime.GOOS == "windows" {
									skipReason = fmt.Sprintf("symlink privilege unavailable: %v", err)
									return "", false
								}
								hookErr = err
								return fsHandlePath(file)
							}
							moved = true
						}
					}
					return fsHandlePath(file)
				}
				resp := f.call(t, tool, args)
				if skipReason != "" {
					t.Skip(skipReason)
				}
				if hookErr != nil {
					t.Fatal(hookErr)
				}
				if !moved || responseIsError(resp) || !strings.Contains(fsReadConfinementPayload(t, resp), "visible.txt") {
					t.Fatalf("directory swap aborted parent walk: %s", doResponseText(resp))
				}
				assertFSReadConfinementIssue(t, resp, mode, f.root, child, "outside_reach")
				if mode == "enforce" && strings.Contains(fsReadConfinementPayload(t, resp), "moved.txt") {
					t.Fatalf("opened external directory leaked: %s", doResponseText(resp))
				}
				if mode == "warn" {
					want, _ := fsReadConfinementBlocks(t, baseline)
					got, _ := fsReadConfinementBlocks(t, resp)
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("warning changed parent walk: got=%+v want=%+v", got, want)
					}
				}
			})
		}
	}
}
