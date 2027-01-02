package mcp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fsReadGitFixture(t *testing.T) (root, common, admin string) {
	t.Helper()
	main, linked := twoWorktreesOfOneRepo(t)
	var ok bool
	root, ok = fsReadPhysicalPath(linked)
	if !ok {
		t.Fatal("resolve fixture worktree")
	}
	main, ok = fsReadPhysicalPath(main)
	if !ok {
		t.Fatal("resolve fixture main checkout")
	}
	common = filepath.Join(main, ".git")
	pointer, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	admin = fsResolvePath(root, strings.TrimSpace(strings.TrimPrefix(string(pointer), "gitdir:")))
	mustWrite(t, common, "info/exclude", "excluded.txt\n")
	mustWrite(t, root, ".gitignore", "ignored.txt\n")
	for _, name := range []string{"visible.txt", "excluded.txt", "ignored.txt"} {
		mustWrite(t, root, name, "needle\n")
	}
	return
}

func TestFSReadGitLinkedWorktree(t *testing.T) {
	isolateFSProviderEnv(t)
	root, common, admin := fsReadGitFixture(t)
	glob := func(g *fsCacheGuard) (string, error) {
		return fsGlob(fsLimits{}, g, root, "*.txt", true, 0, 200, false)
	}
	grep := func(g *fsCacheGuard) (string, error) {
		return fsGrepWithOptions(root, root, "needle", "*.txt", fsGrepOptions{
			guard: g, mode: "files", respectIgnore: true,
		})
	}
	for _, action := range []struct {
		name string
		run  func(*fsCacheGuard) (string, error)
	}{{"glob", glob}, {"grep", grep}} {
		t.Run(action.name, func(t *testing.T) {
			want, err := action.run(nil)
			if err != nil || !strings.Contains(want, "visible.txt") ||
				strings.Contains(want, "excluded.txt") || strings.Contains(want, "ignored.txt") {
				t.Fatalf("legacy ignore result = %q, %v", want, err)
			}
			for _, mode := range []string{"warn", "enforce"} {
				for attempt := 0; attempt < 2; attempt++ {
					p, d := fsReadUnitProtection(mode, root, root, ".")
					got, err := action.run(p.guard)
					if err != nil || got != want || d.active {
						t.Fatalf("%s attempt %d = %q, %v; diagnostics=%s; want %q",
							mode, attempt, got, err, d.text(fsResultBudget), want)
					}
				}
			}
		})
	}
	for _, external := range []string{filepath.Join(admin, "commondir"), filepath.Join(common, "info", "exclude")} {
		p, d := fsReadUnitProtection("enforce", root, external, external)
		if err := p.CheckPath(external); !errors.Is(err, errFSReadConfinement) || !d.active {
			t.Fatalf("explicit metadata read = %v, diagnostics=%v", err, d.active)
		}
	}
	// An internal parse-cache hit must not lend authority to an explicit read.
	p, d := fsReadUnitProtection("enforce", root, root, ".")
	o := &fsWalkOptions{protection: p}
	if rules := o.readIgnoreRules(filepath.Join(common, "info", "exclude"), root); len(rules) != 0 || !d.active {
		t.Fatalf("external cache read = %v, diagnostics=%v", rules, d.active)
	}
}

// Git hides .git files on Windows. Opening an existing hidden file with
// O_CREATE (as WriteFile does) is denied there; truncate without recreating it.
func rewriteExistingFile(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(content)
	closeErr := f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestFSReadGitRelativeLinkedWorktree(t *testing.T) {
	isolateFSProviderEnv(t)
	root, _, admin := fsReadGitFixture(t)
	gitPath := filepath.Join(root, ".git")
	pointer, err := filepath.Rel(root, admin)
	if err != nil {
		t.Fatal(err)
	}
	back, err := filepath.Rel(admin, gitPath)
	if err != nil {
		t.Fatal(err)
	}
	rewriteExistingFile(t, gitPath, "gitdir: "+filepath.ToSlash(pointer)+"\n")
	mustWrite(t, admin, "gitdir", filepath.ToSlash(back)+"\n")
	for _, mode := range []string{"warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			for _, tool := range []string{"glob", "grep"} {
				p, d := fsReadUnitProtection(mode, root, root, ".")
				var out string
				var err error
				if tool == "glob" {
					out, err = fsGlob(fsLimits{}, p.guard, root, "*.txt", true, 0, 200, false)
				} else {
					out, err = fsGrepWithOptions(root, root, "needle", "*.txt", fsGrepOptions{
						guard: p.guard, mode: "files", respectIgnore: true,
					})
				}
				if err != nil || !strings.Contains(out, "visible.txt") || strings.Contains(out, "excluded.txt") ||
					strings.Contains(out, "ignored.txt") || d.active {
					t.Fatalf("%s relative metadata: %q, %v; diagnostics=%s", tool, out, err, d.text(fsResultBudget))
				}
			}
		})
	}
}

func TestFSReadGitGrantedBoundary(t *testing.T) {
	isolateFSProviderEnv(t)
	base := wstestutil.CanonicalTempDir(t)
	root, grant := filepath.Join(base, "work"), filepath.Join(base, "grant")
	mustWrite(t, root, "inside.txt", "needle\n")
	mustWrite(t, base, ".git/info/exclude", "visible.txt\n")
	mustWrite(t, base, ".gitignore", "visible.txt\n")
	mustWrite(t, grant, ".gitignore", "ignored.txt\n")
	mustWrite(t, grant, "nested/visible.txt", "needle\n")
	mustWrite(t, grant, "nested/ignored.txt", "needle\n")
	for _, mode := range []string{"warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			target := filepath.Join(grant, "nested")
			p, d := fsReadUnitProtection(mode, root, target, target, grant)
			out, err := fsGlob(fsLimits{}, p.guard, target, "*.txt", true, 0, 200, false)
			if err != nil || !strings.Contains(out, "visible.txt") || strings.Contains(out, "ignored.txt") || d.active {
				t.Fatalf("grant boundary: %q, %v; diagnostics=%s", out, err, d.text(fsResultBudget))
			}
		})
	}
}

func TestFSReadGitLinkedMetadataGuards(t *testing.T) {
	isolateFSProviderEnv(t)
	for _, corruption := range []string{"exclude-symlink", "commondir-symlink", "admin-symlink", "wrong-backlink", "unclean-relative-backlink", "wrong-relative-backlink", "nested-marker", "unverified-handle"} {
		t.Run(corruption, func(t *testing.T) {
			root, common, admin := fsReadGitFixture(t)
			outside := wstestutil.CanonicalTempDir(t)
			mustWrite(t, outside, "ignore", "visible.txt\n")
			target := root
			switch corruption {
			case "exclude-symlink", "commondir-symlink", "admin-symlink":
				path := filepath.Join(common, "info", "exclude")
				linkTarget := filepath.Join(outside, "ignore")
				if corruption == "commondir-symlink" {
					path = filepath.Join(admin, "commondir")
					mustWrite(t, outside, "ignore", "../..\n")
				} else if corruption == "admin-symlink" {
					path = admin
					linkTarget = filepath.Join(outside, "admin")
				}
				if err := os.Rename(path, path+".saved"); err != nil {
					t.Fatal(err)
				}
				if corruption == "admin-symlink" {
					if err := os.Rename(path+".saved", linkTarget); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(linkTarget, path); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			case "wrong-backlink":
				mustWrite(t, admin, "gitdir", filepath.Join(outside, ".git")+"\n")
			case "unclean-relative-backlink", "wrong-relative-backlink":
				backTarget := filepath.Join(root, ".git")
				if corruption == "wrong-relative-backlink" {
					backTarget = filepath.Join(outside, ".git")
				}
				back, err := filepath.Rel(admin, backTarget)
				if err != nil {
					t.Fatal(err)
				}
				if corruption == "unclean-relative-backlink" {
					back = "." + string(filepath.Separator) + back
				}
				mustWrite(t, admin, "gitdir", filepath.ToSlash(back)+"\n")
			case "nested-marker":
				target = filepath.Join(root, "nested")
				mustWrite(t, target, ".git", "gitdir: "+admin+"\n")
				mustWrite(t, target, "excluded.txt", "needle\n")
			}
			for _, mode := range []string{"warn", "enforce"} {
				p, d := fsReadUnitProtection(mode, root, target, target)
				if corruption == "unverified-handle" {
					p.guard.reach.handlePath = func(f *os.File) (string, bool) {
						if fsReadWithin(common, f.Name()) {
							return "", false
						}
						return fsHandlePath(f)
					}
				}
				o := &fsWalkOptions{protection: p, ignoreCache: newFSIgnoreCache(8, 1<<20)}
				rules, _ := o.initialIgnore(target)
				if fsIgnored(rules, filepath.Join(target, "excluded.txt"), false) ||
					fsIgnored(rules, filepath.Join(target, "visible.txt"), false) {
					t.Fatalf("%s trusted corrupt metadata: %+v", mode, rules)
				}
				if d.active {
					t.Fatalf("%s internal metadata emitted diagnostics: %s", mode, d.text(fsResultBudget))
				}
			}
		})
	}
}

func TestFSReadGitIgnoreSymlinkCache(t *testing.T) {
	isolateFSProviderEnv(t)
	base := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(base, "work")
	outside := filepath.Join(base, "outside")
	mustWrite(t, root, ".gitignore", "first.txt\n")
	mustWrite(t, outside, "ignore", "second.txt\n")
	path := filepath.Join(root, ".gitignore")
	cache := newFSIgnoreCache(8, 1<<20)
	p, _ := fsReadUnitProtection("enforce", root, root, ".")
	if rules := (&fsWalkOptions{protection: p, ignoreCache: cache}).readIgnore(path); len(rules) != 1 {
		t.Fatalf("initial rules: %+v", rules)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "ignore"), path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, mode := range []string{"warn", "enforce"} {
		p, d := fsReadUnitProtection(mode, root, root, ".")
		rules := (&fsWalkOptions{protection: p, ignoreCache: cache}).readIgnore(path)
		if !d.active || (mode == "enforce" && len(rules) != 0) ||
			(mode == "warn" && !fsIgnored(rules, filepath.Join(root, "second.txt"), false)) {
			t.Fatalf("%s symlink rules=%+v diagnostics=%s", mode, rules, d.text(fsResultBudget))
		}
	}
}

func TestFSReadGitRawWalkSpelling(t *testing.T) {
	isolateFSProviderEnv(t)
	root := wstestutil.CanonicalTempDir(t)
	mustWrite(t, root, "actual/child/keep", "fixture\n")
	mustWrite(t, root, "actual/visible.txt", "needle\n")
	mustWrite(t, root, "actual/ignored.txt", "needle\n")
	mustWrite(t, root, "actual/.gitignore", "ignored.txt\n")
	mustWrite(t, root, ".gitignore", "actual/ancestor-ignored.txt\nroot-ignored.txt\n")
	mustWrite(t, root, "actual/ancestor-ignored.txt", "needle\n")
	mustWrite(t, root, "root-ignored.txt", "needle\n")
	mustWrite(t, root, "wrong.txt", "needle\n")
	if err := os.Symlink(filepath.Join(root, "actual", "child"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	target := root + string(filepath.Separator) + filepath.FromSlash("link/..")
	openedInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	actualInfo, err := os.Stat(filepath.Join(root, "actual"))
	if err != nil {
		t.Fatal(err)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	p, d := fsReadUnitProtection("enforce", root, target, "link/..")
	out, err := fsGlob(fsLimits{}, p.guard, target, "*.txt", true, 0, 200, false)
	if os.SameFile(openedInfo, actualInfo) {
		if err != nil || !strings.Contains(out, "visible.txt") || strings.Contains(out, "wrong.txt") ||
			strings.Contains(out, "ignored.txt") || strings.Contains(out, "ancestor-ignored.txt") ||
			strings.Contains(out, "root-ignored.txt") || d.active {
			t.Fatalf("raw glob: %q, %v, diagnostics=%s", out, err, d.text(fsResultBudget))
		}
	} else if os.SameFile(openedInfo, rootInfo) {
		if err != nil || !strings.Contains(out, "wrong.txt") || strings.Contains(out, "root-ignored.txt") ||
			strings.Contains(out, "visible.txt") || d.active {
			t.Fatalf("raw glob (root): %q, %v, diagnostics=%s", out, err, d.text(fsResultBudget))
		}
		p, d = fsReadUnitProtection("enforce", root, target, "link/..")
		out, err = fsGlob(fsLimits{}, p.guard, target, "**/*.txt", true, 0, 200, false)
		if err != nil || !strings.Contains(out, "wrong.txt") || !strings.Contains(out, "visible.txt") ||
			strings.Contains(out, "ignored.txt") || strings.Contains(out, "ancestor-ignored.txt") ||
			strings.Contains(out, "root-ignored.txt") || d.active {
			t.Fatalf("raw glob recursive (root): %q, %v, diagnostics=%s", out, err, d.text(fsResultBudget))
		}
	} else {
		t.Fatalf("unexpected target directory identity for %q", target)
	}
	p, d = fsReadUnitProtection("enforce", root, target, "link/..")
	var paths []string
	err = fsWalk(target, p, func(path string, _ fs.DirEntry) error {
		paths = append(paths, path)
		return nil
	}, func() { t.Fatal("unexpected walk cap") })
	if err != nil || d.active {
		t.Fatalf("raw walk: %v, diagnostics=%s", err, d.text(fsResultBudget))
	}
	for _, path := range paths {
		if !strings.HasPrefix(path, target+string(filepath.Separator)) {
			t.Fatalf("cleaned raw walk entry: %q", path)
		}
	}
}

func TestFSReadGitArtifactBoundary(t *testing.T) {
	isolateFSProviderEnv(t)
	base := wstestutil.CanonicalTempDir(t)
	root, cache := filepath.Join(base, "work"), filepath.Join(base, "cache")
	artifact := filepath.Join(cache, "scratch", "fixture")
	mustWrite(t, root, "file", "fixture\n")
	mustWrite(t, cache, "scratch/.gitignore", "visible.txt\n")
	mustWrite(t, artifact, ".gitignore", "ignored.txt\n")
	mustWrite(t, artifact, "nested/visible.txt", "needle\n")
	mustWrite(t, artifact, "nested/ignored.txt", "needle\n")
	for _, mode := range []string{"warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			target := filepath.Join(artifact, "nested")
			p, d := fsReadUnitProtection(mode, root, target, target)
			p.guard.roots = []fsGuardRoot{{segments: fsGuardSegments(cache)}}
			if p.guard.reach.admittedRoot(target) != "" || !p.guard.reach.contains(target) {
				t.Fatal("fixture must be admitted solely as an artifact")
			}
			out, err := fsGlob(fsLimits{}, p.guard, target, "*.txt", true, 0, 200, false)
			if err != nil || !strings.Contains(out, "visible.txt") || strings.Contains(out, "ignored.txt") || d.active {
				t.Fatalf("artifact boundary: %q, %v; diagnostics=%s", out, err, d.text(fsResultBudget))
			}
		})
	}
}

func TestFSReadGitMetadataBudgetsAndProtection(t *testing.T) {
	isolateFSProviderEnv(t)
	for _, limit := range []string{"files", "entries", "cache", "credential"} {
		t.Run(limit, func(t *testing.T) {
			root, common, _ := fsReadGitFixture(t)
			p, d := fsReadUnitProtection("enforce", root, root, ".")
			o := &fsWalkOptions{protection: p, ignoreCache: newFSIgnoreCache(8, 1<<20)}
			switch limit {
			case "files":
				o.files = fsGrepMaxFiles - 1
			case "entries":
				o.entries = fsGrepScanEntries - 1
			case "cache":
				p.guard.roots = []fsGuardRoot{{segments: fsGuardSegments(common), state: true}}
			case "credential":
				credential := filepath.Join(os.Getenv("HOME"), ".codex", "auth.json")
				mustWrite(t, filepath.Dir(credential), filepath.Base(credential), "excluded.txt\n")
				exclude := filepath.Join(common, "info", "exclude")
				if err := os.Remove(exclude); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(credential, exclude); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			}
			rules, _ := o.initialIgnore(root)
			if fsIgnored(rules, filepath.Join(root, "excluded.txt"), false) || d.active {
				t.Fatalf("rules=%+v diagnostics=%s", rules, d.text(fsResultBudget))
			}
			if limit == "files" || limit == "entries" {
				if o.reason != limit || o.frontier != root {
					t.Fatalf("budget result: reason=%s frontier=%s", o.reason, o.frontier)
				}
			}
		})
	}
}
