//go:build windows

package mcp

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"golang.org/x/sys/windows"
)

func windowsShortPathForTest(t *testing.T, longPath string) string {
	t.Helper()
	src, err := windows.UTF16PtrFromString(longPath)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetShortPathName(src, &buf[0], uint32(len(buf)))
		if err != nil {
			t.Fatalf("GetShortPathName(%q): %v", longPath, err)
		}
		if n == 0 {
			return longPath
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n+1)
	}
}

func windowsCanonicalPathForTest(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	canonical, ok := fsHandlePath(f)
	if !ok || canonical == "" {
		t.Fatalf("fsHandlePath(%q) unavailable", path)
	}
	return canonical
}

func windowsShortDirFixture(t *testing.T) (longDir, shortDir string) {
	t.Helper()
	rawDir := filepath.Join(t.TempDir(), "LongWorktreeNameFor83ConfinementTest")
	if err := os.MkdirAll(rawDir, 0700); err != nil {
		t.Fatal(err)
	}
	canonical := windowsCanonicalPathForTest(t, rawDir)
	short := windowsShortPathForTest(t, rawDir)
	if !strings.EqualFold(short, canonical) && fsReadHasShortSegment(short) {
		return canonical, short
	}
	if !strings.EqualFold(rawDir, canonical) && fsReadHasShortSegment(rawDir) {
		return canonical, rawDir
	}
	t.Skip("NTFS 8.3 short names unavailable on test volume")
	return "", ""
}

func windowsEnsureShortSpelling(t *testing.T, baseLong, baseShort, fullLong string) string {
	t.Helper()
	short := windowsShortPathForTest(t, fullLong)
	if !strings.EqualFold(short, fullLong) && fsReadHasShortSegment(short) {
		return short
	}
	rel, err := filepath.Rel(baseLong, fullLong)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(baseShort, rel)
}

func TestFSReadShortPathWindowsConfinementAndPipe(t *testing.T) {
	isolateFSProviderEnv(t)
	longBase, shortBase := windowsShortDirFixture(t)
	longWork := filepath.Join(longBase, "ChildWorktreeFor83Test")
	grantLong := filepath.Join(longBase, "GrantedDirectoryFor83Test")
	extLong := filepath.Join(longBase, "ExternalDirectoryFor83Test")
	for _, dir := range []string{longWork, grantLong, extLong} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	initGit(t, longWork)
	mustWrite(t, longWork, "sample.txt", "shortpath needle\n")
	mustWrite(t, longWork, "ignored.txt", "ignored needle\n")
	mustWrite(t, longWork, ".gitignore", "ignored.txt\n")
	mustWrite(t, grantLong, "sample.txt", "granted needle\n")
	mustWrite(t, grantLong, "ignored.txt", "ignored needle\n")
	mustWrite(t, grantLong, ".gitignore", "ignored.txt\n")
	mustWrite(t, extLong, "secret.txt", "outside secret\n")

	shortWork := windowsEnsureShortSpelling(t, longBase, shortBase, longWork)
	grantShort := windowsEnsureShortSpelling(t, longBase, shortBase, grantLong)
	extShort := windowsEnsureShortSpelling(t, longBase, shortBase, extLong)

	for _, shape := range []string{"live", "rehydrated"} {
		t.Run(shape, func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			parent := &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(f.leadKey)}
			shortKey, err := f.s.sessions.mintWithPolicyParent(shortWork, roleDelegate, "", f.leadKey)
			if err != nil {
				t.Fatal(err)
			}
			f.key = shortKey
			f.s.root = shortWork
			f.s.conversation = wsmailbox.ReplyID(shortKey)
			f.s.env = newProcEnv(append(f.s.environ(), wsagent.EnvAgentSessionKey+"="+shortKey))
			f.binding.Root, f.binding.Cwd = shortWork, shortWork
			f.reader.Set(wsagent.Record{ReplyID: wsmailbox.ReplyID(shortKey), WSKey: shortKey, Root: shortWork, Parent: parent})
			setFSPipeEnabled(t, f.s, shortKey, "true")
			f.setGrants(grantShort)
			if shape == "rehydrated" {
				f.binding.LiveAuthority = false
				f.binding.CurrentAuthority = nil
				f.binding.Authority = wsfs.AuthorityReadOnly
			}

			for _, mode := range []string{"warn", "enforce"} {
				f.setMode(t, f.key, mode)
				for _, target := range []struct {
					root   string
					needle string
				}{
					{shortWork, "shortpath needle"},
					{longWork, "shortpath needle"},
					{grantShort, "granted needle"},
					{grantLong, "granted needle"},
					{strings.ToLower(grantLong), "granted needle"},
				} {
					for _, action := range fsReadConfinementActions() {
						resp := fsReadConfinementInvoke(t, f, false, action.tool, action.args(target.root, f.key))
						_, diagnostic := fsReadConfinementBlocks(t, resp)
						text := fsReadConfinementPayload(t, resp)
						want := "sample.txt"
						if !action.directory {
							want = target.needle
						}
						if responseIsError(resp) || diagnostic != "" || !strings.Contains(text, want) {
							t.Fatalf("%s/%s/%s (%s): text=%q diagnostic=%q", shape, mode, action.name, target.root, text, diagnostic)
						}
						if (action.tool == "fs.grep" || action.tool == "fs.glob") && strings.Contains(text, "ignored.txt") {
							t.Fatalf("%s/%s/%s (%s) lost .gitignore: %q", shape, mode, action.name, target.root, text)
						}
					}
				}
			}

			// ws/fs.pipe enforces child reach unconditionally regardless of fs_read_confinement mode.
			f.setMode(t, f.key, "off")
			for _, script := range []string{"true", "cat sample.txt | grep needle"} {
				resp := fsPipeAdapterCall(f.s, map[string]any{"script": script}, nil)
				_, diagnostic := fsReadConfinementBlocks(t, resp)
				value := fsPipeAdapterValue(t, resp)
				if value.ExitCode != 0 || diagnostic != "" {
					t.Fatalf("%s pipe %q: result=%+v diagnostic=%q", shape, script, value, diagnostic)
				}
				if script != "true" && !strings.Contains(value.Stdout, "shortpath needle") {
					t.Fatalf("%s pipe %q stdout=%q", shape, script, value.Stdout)
				}
			}
			for _, extFile := range []string{
				filepath.Join(extLong, "secret.txt"),
				filepath.Join(extShort, "secret.txt"),
			} {
				resp := fsPipeAdapterCall(f.s, map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(extFile))}, nil)
				value := fsPipeAdapterValue(t, resp)
				if value.ExitCode == 0 || value.Stdout != "" {
					t.Fatalf("%s pipe external read admitted %q: %+v", shape, extFile, value)
				}
				assertFSReadConfinementIssue(t, resp, "enforce", shortWork, extFile, "outside_reach")
			}

			// Explicit external reads (both long and 8.3 spellings) must fail closed.
			f.setMode(t, f.key, "enforce")
			for _, extFile := range []string{
				filepath.Join(extLong, "secret.txt"),
				filepath.Join(extShort, "secret.txt"),
			} {
				resp := f.call(t, "fs.read", map[string]any{"path": extFile, "session_key": f.key})
				if !responseIsError(resp) {
					t.Fatalf("%s external read admitted %q: %s", shape, extFile, doResponseText(resp))
				}
				assertFSReadConfinementIssue(t, resp, "enforce", shortWork, extFile, "outside_reach")

				p, d := fsReadUnitProtection("enforce", shortWork, extFile, extFile)
				if err := p.CheckPath(extFile); !errors.Is(err, errFSReadConfinement) || !d.active {
					t.Fatalf("%s CheckPath(%q) = %v, active=%v", shape, extFile, err, d.active)
				}
			}
		})
	}
}

func TestFSReadShortPathWindowsLinkedWorktreeMetadata(t *testing.T) {
	isolateFSProviderEnv(t)
	longBase, shortBase := windowsShortDirFixture(t)
	mainLong := filepath.Join(longBase, "MainRepositoryFor83MetadataTest")
	linkedLong := filepath.Join(longBase, "LinkedWorktreeFor83MetadataTest")
	if err := os.MkdirAll(mainLong, 0700); err != nil {
		t.Fatal(err)
	}
	initGit(t, mainLong)
	mustWrite(t, mainLong, "README.md", "# test\n")
	runGit(t, mainLong, "add", "README.md")
	runGit(t, mainLong, "commit", "-m", "init")
	runGit(t, mainLong, "worktree", "add", "-b", "shortpath-linked", linkedLong)

	commonLong := filepath.Join(mainLong, ".git")
	rawPointer, err := os.ReadFile(filepath.Join(linkedLong, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	adminLong := windowsCanonicalPathForTest(t, fsResolvePath(linkedLong, strings.TrimSpace(strings.TrimPrefix(string(rawPointer), "gitdir:"))))

	linkedShort := windowsEnsureShortSpelling(t, longBase, shortBase, linkedLong)
	adminShort := windowsEnsureShortSpelling(t, longBase, shortBase, adminLong)
	commonShort := windowsEnsureShortSpelling(t, longBase, shortBase, commonLong)
	linkedGitShort := filepath.Join(linkedShort, ".git")

	adminLongParent := filepath.Dir(adminLong)
	adminShortParent := filepath.Dir(adminShort)
	t.Logf("adminLong=%q parentBase=%q adminShort=%q parentBase=%q",
		adminLong, filepath.Base(adminLongParent), adminShort, filepath.Base(adminShortParent))
	if !strings.EqualFold(adminLongParent, adminShortParent) {
		longInfo, err := os.Stat(adminLongParent)
		if err != nil {
			t.Fatal(err)
		}
		shortInfo, err := os.Stat(adminShortParent)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(longInfo, shortInfo) {
			t.Fatalf("adminLongParent %q and adminShortParent %q are not the same directory", adminLongParent, adminShortParent)
		}
	}

	mustWrite(t, adminLong, "gitdir", filepath.ToSlash(linkedGitShort)+"\n")
	mustWrite(t, commonLong, "info/exclude", "excluded.txt\n")
	mustWrite(t, linkedLong, ".gitignore", "ignored.txt\n")
	for _, name := range []string{"visible.txt", "excluded.txt", "ignored.txt"} {
		mustWrite(t, linkedLong, name, "needle\n")
	}

	runMatrix := func(t *testing.T, wantExcluded bool) {
		t.Helper()
		for _, tc := range []struct {
			name string
			root string
		}{
			{"short-root", linkedShort},
			{"long-root", linkedLong},
		} {
			for _, mode := range []string{"warn", "enforce"} {
				t.Run(fmt.Sprintf("%s/%s", tc.name, mode), func(t *testing.T) {
					for _, tool := range []string{"glob", "grep"} {
						t.Run(tool, func(t *testing.T) {
							p, d := fsReadUnitProtection(mode, tc.root, tc.root, ".")
							var out string
							var err error
							if tool == "glob" {
								out, err = fsGlob(fsLimits{}, p.guard, tc.root, "*.txt", true, 0, 200, false)
							} else {
								out, err = fsGrepWithOptions(tc.root, tc.root, "needle", "*.txt", fsGrepOptions{
									guard: p.guard, mode: "files", respectIgnore: true,
								})
							}
							hasExcluded := strings.Contains(out, "excluded.txt")
							if err != nil || !strings.Contains(out, "visible.txt") ||
								hasExcluded == wantExcluded || strings.Contains(out, "ignored.txt") || d.active {
								t.Fatalf("%s/%s/%s = %q, %v; wantExcluded=%v diagnostics=%s",
									tc.name, mode, tool, out, err, wantExcluded, d.text(fsResultBudget))
							}
						})
					}
				})
			}
		}
	}

	for _, layout := range []struct {
		name      string
		gitdir    string
		commondir string
	}{
		{"short-gitdir-relative-commondir", adminShort, "../.."},
		{"short-gitdir-short-commondir", adminShort, filepath.ToSlash(commonShort)},
		{"long-gitdir-short-commondir", adminLong, filepath.ToSlash(commonShort)},
	} {
		t.Run(layout.name, func(t *testing.T) {
			rewriteExistingFile(t, filepath.Join(linkedLong, ".git"), "gitdir: "+filepath.ToSlash(layout.gitdir)+"\n")
			mustWrite(t, adminLong, "commondir", layout.commondir+"\n")
			runMatrix(t, true)
		})
	}

	worktreesShortBase := filepath.Base(windowsShortPathForTest(t, adminLongParent))
	t.Run("parent-only-short-gitdir", func(t *testing.T) {
		if !fsReadIsShortSegment(worktreesShortBase) {
			t.Skipf("worktrees parent %q did not receive an 8.3 short name", adminLongParent)
		}
		parentOnlyShort := filepath.Join(commonLong, worktreesShortBase, filepath.Base(adminLong))
		t.Logf("parentOnlyShort=%q worktreesShortBase=%q", parentOnlyShort, worktreesShortBase)
		rewriteExistingFile(t, filepath.Join(linkedLong, ".git"), "gitdir: "+filepath.ToSlash(parentOnlyShort)+"\n")
		mustWrite(t, adminLong, "commondir", "../..\n")
		runMatrix(t, true)
	})

	t.Run("aliased-non-worktrees-sibling", func(t *testing.T) {
		siblingAdminLong := filepath.Join(commonLong, "worktrees_other", filepath.Base(adminLong))
		if err := os.MkdirAll(siblingAdminLong, 0700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, siblingAdminLong, "gitdir", filepath.ToSlash(linkedGitShort)+"\n")
		mustWrite(t, siblingAdminLong, "commondir", "../..\n")
		siblingAdminShort := windowsEnsureShortSpelling(t, longBase, shortBase, siblingAdminLong)
		siblingParentShortBase := filepath.Base(filepath.Dir(siblingAdminShort))
		t.Logf("siblingAdminShort=%q parentBase=%q", siblingAdminShort, siblingParentShortBase)
		if !fsReadIsShortSegment(siblingParentShortBase) || strings.EqualFold(siblingParentShortBase, worktreesShortBase) {
			t.Skipf("sibling parent %q did not receive a distinct 8.3 short name (worktreesShortBase=%q)", siblingParentShortBase, worktreesShortBase)
		}
		gitFilePath := filepath.Join(linkedLong, ".git")
		origGitFile, err := os.ReadFile(gitFilePath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			rewriteExistingFile(t, gitFilePath, string(origGitFile))
		})
		rewriteExistingFile(t, gitFilePath, "gitdir: "+filepath.ToSlash(siblingAdminShort)+"\n")
		runMatrix(t, false)
	})

	// Explicit reads of linked git metadata must still fail closed.
	for _, external := range []string{
		filepath.Join(adminLong, "commondir"),
		filepath.Join(adminShort, "commondir"),
		filepath.Join(commonLong, "info", "exclude"),
	} {
		p, d := fsReadUnitProtection("enforce", linkedShort, external, external)
		if err := p.CheckPath(external); !errors.Is(err, errFSReadConfinement) || !d.active {
			t.Fatalf("explicit metadata read %q = %v, active=%v", external, err, d.active)
		}
	}
}

func TestFSReadShortPathWindowsReparseFailClosed(t *testing.T) {
	isolateFSProviderEnv(t)
	longBase, shortBase := windowsShortDirFixture(t)
	targetDir := filepath.Join(longBase, "TargetDirectoryForJunctionTest")
	childDir := filepath.Join(targetDir, "NestedChildDir")
	mustWrite(t, targetDir, "file.txt", "needle\n")
	mustWrite(t, childDir, "inner.txt", "needle\n")

	junctionLong := filepath.Join(longBase, "JunctionDirectoryFor83Test")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junctionLong, targetDir).CombinedOutput(); err != nil {
		t.Skipf("mklink /J unavailable: %v: %s", err, strings.TrimSpace(string(out)))
	}
	junctionShort := windowsEnsureShortSpelling(t, longBase, shortBase, junctionLong)
	junctionChildLong := filepath.Join(junctionLong, "NestedChildDir")
	junctionChildShort := filepath.Join(junctionShort, "NestedChildDir")

	for _, p := range []string{junctionLong, junctionShort, junctionChildLong, junctionChildShort} {
		if id := fsReadShortPathProbe(p); id.valid() {
			t.Fatalf("fsReadShortPathProbe(%q) admitted junction: %+v", p, id)
		}
		if fsReadWindowsNoReparseRaw(p) {
			t.Fatalf("fsReadWindowsNoReparseRaw(%q) admitted junction", p)
		}
	}
	if fsReadWindowsNoReparseRaw(junctionShort + `\..\TargetDirectoryForJunctionTest\file.txt`) {
		t.Fatal("fsReadWindowsNoReparseRaw admitted junction before ..")
	}

	// fsReadReach must refuse reads through a junction authority even under 8.3 spelling.
	targetFile := filepath.Join(targetDir, "file.txt")
	junctionFile := filepath.Join(junctionShort, "file.txt")
	p, d := fsReadUnitProtection("enforce", junctionShort, junctionFile, "file.txt")
	if err := p.CheckPath(targetFile); !errors.Is(err, errFSReadConfinement) || !d.active {
		t.Fatalf("reach admitted junction target: err=%v active=%v", err, d.active)
	}
	f, err := os.Open(junctionFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p2, d2 := fsReadUnitProtection("enforce", junctionShort, junctionFile, "file.txt")
	if _, err := fsCheckOpened(f, p2); !errors.Is(err, errFSReadConfinement) || !d2.active {
		t.Fatalf("opened junction handle admitted: err=%v active=%v", err, d2.active)
	}

	// linkedIgnore must fail closed silently when admin traverses a junction.
	mainLong := filepath.Join(longBase, "MainRepoForJunctionMetadataTest")
	linkedLong := filepath.Join(longBase, "LinkedWtForJunctionMetadataTest")
	if err := os.MkdirAll(mainLong, 0700); err != nil {
		t.Fatal(err)
	}
	initGit(t, mainLong)
	mustWrite(t, mainLong, "README.md", "# test\n")
	runGit(t, mainLong, "add", "README.md")
	runGit(t, mainLong, "commit", "-m", "init")
	runGit(t, mainLong, "worktree", "add", "-b", "junction-linked", linkedLong)

	commonLong := filepath.Join(mainLong, ".git")
	mustWrite(t, commonLong, "info/exclude", "excluded.txt\n")
	mustWrite(t, linkedLong, "excluded.txt", "needle\n")
	mustWrite(t, linkedLong, "visible.txt", "needle\n")

	rawPointer, err := os.ReadFile(filepath.Join(linkedLong, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	adminLong := windowsCanonicalPathForTest(t, fsResolvePath(linkedLong, strings.TrimSpace(strings.TrimPrefix(string(rawPointer), "gitdir:"))))
	movedAdmin := filepath.Join(longBase, "MovedAdminForJunctionTest")
	if err := os.Rename(adminLong, movedAdmin); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", adminLong, movedAdmin).CombinedOutput(); err != nil {
		t.Skipf("mklink /J on admin unavailable: %v: %s", err, strings.TrimSpace(string(out)))
	}
	linkedShort := windowsEnsureShortSpelling(t, longBase, shortBase, linkedLong)
	adminShort := windowsEnsureShortSpelling(t, longBase, shortBase, adminLong)
	rewriteExistingFile(t, filepath.Join(linkedLong, ".git"), "gitdir: "+filepath.ToSlash(adminShort)+"\n")

	for _, mode := range []string{"warn", "enforce"} {
		pr, diag := fsReadUnitProtection(mode, linkedShort, linkedShort, ".")
		o := &fsWalkOptions{protection: pr, ignoreCache: newFSIgnoreCache(8, 1<<20)}
		rules, _ := o.initialIgnore(linkedShort)
		if fsIgnored(rules, filepath.Join(linkedLong, "excluded.txt"), false) ||
			fsIgnored(rules, filepath.Join(linkedShort, "excluded.txt"), false) {
			t.Fatalf("%s trusted junctioned linked metadata: %+v", mode, rules)
		}
		if diag.active {
			t.Fatalf("%s junctioned linked metadata emitted diagnostic: %s", mode, diag.text(fsResultBudget))
		}
	}
}
