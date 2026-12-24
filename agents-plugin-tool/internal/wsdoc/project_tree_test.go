package wsdoc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestProjectTreeRendersCoreSections(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/ref/guide.md", "# Guide\n")
	// ai-docs/spec/ used to get a dedicated `spec:` area with anchor entries.
	// The renderer no longer skips the directory, so it must now appear as an
	// ordinary ai-docs/ subdirectory and produce no `spec:` section header.
	mustWrite(t, root, "ai-docs/spec/legacy.md", "# Legacy\n\n## Anchor {#260101-legacy-anchor}\n")
	mustWrite(t, root, "ai-docs/tickets/ready/260503-feat-demo.md", "---\ntitle: Demo ticket\nparent: 260503-epic-demo\nrelated:\n  260503-research-demo: source\n---\n# Demo ticket\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-research-demo.md", "---\ntitle: Research demo\n---\n# Research demo\n")
	mustWrite(t, root, "ai-docs/tickets/todo/260503-epic-demo.md", "---\ntitle: Epic demo\n---\n# Epic demo\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}

	for _, want := range []string{
		"ai-docs/",
		"  ref/",
		"tickets:",
		"  todo/260503-epic-demo",
		"    ready/260503-feat-demo",
		"  spec/",
		"    legacy.md",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ProjectTree output missing %q\n%s", want, got)
		}
	}
	for _, gone := range []string{"spec:", "260101-legacy-anchor"} {
		if strings.Contains(got, gone) {
			t.Fatalf("ProjectTree output still renders a dedicated spec area (%q)\n%s", gone, got)
		}
	}
	if strings.Contains(got, "related:") {
		t.Fatalf("ProjectTree output unexpectedly included related: edges\n%s", got)
	}
}

func TestProjectTreeRendersFullBacklogNoOrphanFold(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/ready/260503-feat-demo.md", "---\ntitle: Demo ticket\n---\n# Demo ticket\n")
	mustWrite(t, root, "ai-docs/tickets/todo/260503-epic-demo.md", "---\ntitle: Epic demo\n---\n# Epic demo\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-child-demo.md", "---\ntitle: Child idea\nparent: 260503-epic-demo\nrelated:\n  260503-feat-demo: source\n---\n# Child idea\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-orphan-one.md", "---\ntitle: Orphan one\n---\n# Orphan one\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-orphan-two.md", "---\ntitle: Orphan two\nrelated:\n  260503-feat-demo: related-only\n---\n# Orphan two\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}

	for _, want := range []string{
		"  ready/260503-feat-demo",
		"  todo/260503-epic-demo",
		"    idea/260503-child-demo",
		"  idea/260503-orphan-one",
		"  idea/260503-orphan-two",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ProjectTree output missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "orphan hidden") {
		t.Fatalf("ProjectTree output unexpectedly folded orphan idea tickets\n%s", got)
	}
	if strings.Contains(got, "related:") {
		t.Fatalf("ProjectTree output unexpectedly included related: edges\n%s", got)
	}
}

func TestProjectTreeNoneOnlyWhenNothingRenders(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-child-demo.md", "---\ntitle: Child idea\nparent: 260503-epic-demo\n---\n# Child idea\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	if !strings.Contains(got, "?/260503-epic-demo") {
		t.Fatalf("ProjectTree output missing placeholder root\n%s", got)
	}
	if strings.Contains(got, "(none)") {
		t.Fatalf("ProjectTree output unexpectedly included (none) alongside a rendered ticket\n%s", got)
	}
}

func TestProjectTreeNoneWhenTicketDirsEmpty(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	if err := os.MkdirAll(filepath.Join(root, "ai-docs", "tickets", "idea"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	if !strings.Contains(got, "  (none)") {
		t.Fatalf("ProjectTree output missing (none) line for an empty backlog\n%s", got)
	}
}

func TestProjectTreeDeadParentAnchorsLiveDescendant(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/.done/260503-done-parent.md", "---\ntitle: Done parent\n---\n# Done parent\n")
	mustWrite(t, root, "ai-docs/tickets/ready/260503-live-child.md", "---\ntitle: Live child\nparent: 260503-done-parent\n---\n# Live child\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	if !strings.Contains(got, "  done/260503-done-parent") {
		t.Fatalf("ProjectTree output missing done anchor\n%s", got)
	}
	if !strings.Contains(got, "    ready/260503-live-child") {
		t.Fatalf("ProjectTree output missing nested live child\n%s", got)
	}
}

func TestProjectTreeDeadSubtreeWithNoLiveDescendantOmitted(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/.done/260503-done-parent.md", "---\ntitle: Done parent\n---\n# Done parent\n")
	mustWrite(t, root, "ai-docs/tickets/.done/260503-done-child.md", "---\ntitle: Done child\nparent: 260503-done-parent\n---\n# Done child\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	for _, forbidden := range []string{"260503-done-parent", "260503-done-child"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("ProjectTree output unexpectedly rendered dead-only subtree %q\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "  (none)") {
		t.Fatalf("ProjectTree output missing (none) line for a fully-pruned backlog\n%s", got)
	}
}

func TestProjectTreeMultiLevelDeadAncestorChain(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/.dropped/260503-dropped-grandparent.md", "---\ntitle: Dropped grandparent\n---\n# Dropped grandparent\n")
	mustWrite(t, root, "ai-docs/tickets/.done/260503-done-parent.md", "---\ntitle: Done parent\nparent: 260503-dropped-grandparent\n---\n# Done parent\n")
	mustWrite(t, root, "ai-docs/tickets/ready/260503-live-child.md", "---\ntitle: Live child\nparent: 260503-done-parent\n---\n# Live child\n")
	mustWrite(t, root, "ai-docs/tickets/.done/260503-dead-sibling.md", "---\ntitle: Dead sibling\nparent: 260503-dropped-grandparent\n---\n# Dead sibling\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	for _, want := range []string{
		"  dropped/260503-dropped-grandparent",
		"    done/260503-done-parent",
		"      ready/260503-live-child",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ProjectTree output missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "260503-dead-sibling") {
		t.Fatalf("ProjectTree output unexpectedly rendered dead sibling with no live descendant\n%s", got)
	}
}

func TestProjectTreeSharedPlaceholderForMissingParent(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-orphan-a.md", "---\ntitle: Orphan A\nparent: 260503-missing\n---\n# Orphan A\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-orphan-b.md", "---\ntitle: Orphan B\nparent: 260503-missing\n---\n# Orphan B\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	if strings.Count(got, "?/260503-missing") != 1 {
		t.Fatalf("ProjectTree output expected exactly one shared placeholder root\n%s", got)
	}
	for _, want := range []string{"idea/260503-orphan-a", "idea/260503-orphan-b"} {
		if !strings.Contains(got, want) {
			t.Fatalf("ProjectTree output missing %q\n%s", want, got)
		}
	}
}

func TestProjectTreeParentCycleDegradesToFlatRoots(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-cycle-a.md", "---\ntitle: Cycle A\nparent: 260503-cycle-b\n---\n# Cycle A\n")
	mustWrite(t, root, "ai-docs/tickets/idea/260503-cycle-b.md", "---\ntitle: Cycle B\nparent: 260503-cycle-a\n---\n# Cycle B\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}
	if !strings.Contains(got, "  idea/260503-cycle-a") || !strings.Contains(got, "  idea/260503-cycle-b") {
		t.Fatalf("ProjectTree output expected both cycle members as flat roots\n%s", got)
	}
}

func TestProjectTreeSkipsGitIgnoredEntries(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	mustWrite(t, root, ".gitignore", "ai-docs/presentation/node_modules/\nai-docs/presentation/generated.log\n")
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	mustWrite(t, root, "ai-docs/presentation/deck.md", "# Deck\n")
	mustWrite(t, root, "ai-docs/presentation/generated.log", "generated\n")
	mustWrite(t, root, "ai-docs/presentation/node_modules/pkg/index.js", "module.exports = {}\n")

	got, err := ProjectTree(root)
	if err != nil {
		t.Fatalf("ProjectTree returned error: %v", err)
	}

	for _, want := range []string{
		"ai-docs/",
		"  presentation/",
		"    deck.md",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ProjectTree output missing %q\n%s", want, got)
		}
	}
	for _, forbidden := range []string{
		"node_modules",
		"generated.log",
		"index.js",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("ProjectTree output included ignored %q\n%s", forbidden, got)
		}
	}
}

func TestReadInfraRequiresBareName(t *testing.T) {
	checkout, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_RSRC_DEV_CHECKOUT", checkout)
	got, err := ReadInfra("impl-playbook")
	if err != nil {
		t.Fatalf("ReadInfra returned error: %v", err)
	}
	if strings.TrimSpace(got) == "" {
		t.Fatalf("ReadInfra = %q", got)
	}

	if _, err := ReadInfra("../impl-playbook"); err == nil {
		t.Fatal("ReadInfra accepted path traversal")
	}
}

func TestReadConventionUsesBundledDocs(t *testing.T) {
	got, err := ReadConvention("ticket-conventions")
	if err != nil {
		t.Fatalf("ReadConvention returned error: %v", err)
	}
	if strings.TrimSpace(got) == "" {
		t.Fatal("ReadConvention returned empty text")
	}
	for _, name := range []string{"ticket", "tickets", "ticket-convention"} {
		got, err := ReadConvention(name)
		if err != nil {
			t.Fatalf("ReadConvention(%q) returned error: %v", name, err)
		}
		if strings.TrimSpace(got) == "" {
			t.Fatalf("ReadConvention(%q) returned empty text", name)
		}
	}
	// The spec and mental-model convention documents retired with their layer;
	// asking for either must miss rather than resolve through a surviving alias.
	for _, name := range []string{"spec", "spec-conventions", "mental-model", "mental-model-conventions"} {
		if _, err := ReadConvention(name); err == nil {
			t.Fatalf("ReadConvention(%q) still resolves a retired convention", name)
		}
	}
	if _, err := ReadConvention("../ticket-conventions"); err == nil {
		t.Fatal("ReadConvention accepted path traversal")
	}
	_, err = ReadConvention("unknown")
	if err == nil || !strings.Contains(err.Error(), "ticket-conventions") {
		t.Fatalf("ReadConvention missing-name error = %v", err)
	}
}

func mustWrite(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func TestReadInfraExecLockedSetup(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	got, err := ReadInfraForPackage("exec-locked-setup", "wsflow")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"exec.locked Setup", "sys_lock_profile.json"} {
		if !strings.Contains(got, want) {
			t.Errorf("bundled setup missing %q", want)
		}
	}
}

// legacyRenderAIDocs is the pre-batching per-path algorithm, kept as the
// byte-parity oracle for renderAIDocs.
func legacyRenderAIDocs(env []string, root string) string {
	aiDocs := filepath.Join(root, "ai-docs")
	ignored := legacyGitIgnoreMatcher(env, root)
	var b strings.Builder
	b.WriteString("ai-docs/\n")
	for _, entry := range legacySortedEntries(aiDocs) {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "tickets" {
			continue
		}
		path := filepath.Join(aiDocs, name)
		if ignored(path) {
			continue
		}
		if entry.IsDir() {
			b.WriteString("  " + name + "/\n")
			legacyRenderDirTree(&b, path, 2, ignored)
		} else {
			b.WriteString("  " + name + "\n")
		}
	}
	return b.String()
}

func legacyRenderDirTree(b *strings.Builder, root string, indent int, ignored func(string) bool) {
	prefix := strings.Repeat("  ", indent)
	for _, entry := range legacySortedEntries(root) {
		path := filepath.Join(root, entry.Name())
		if ignored(path) {
			continue
		}
		if entry.IsDir() {
			b.WriteString(prefix + entry.Name() + "/\n")
			legacyRenderDirTree(b, path, indent+1, ignored)
		} else {
			b.WriteString(prefix + entry.Name() + "\n")
		}
	}
}

func legacySortedEntries(root string) []os.DirEntry {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	return entries
}

func legacyGitIgnoreMatcher(env []string, repoRoot string) func(string) bool {
	if err := gitCommand(env, repoRoot, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return func(string) bool { return false }
	}
	cache := map[string]bool{}
	return func(path string) bool {
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			return false
		}
		rel = filepath.ToSlash(rel)
		if ignored, ok := cache[rel]; ok {
			return ignored
		}
		err = gitCommand(env, repoRoot, "check-ignore", "-q", "--", rel).Run()
		ignored := err == nil
		cache[rel] = ignored
		return ignored
	}
}

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

// spawnRecorder wraps the project-tree seams and restores them on cleanup.
type spawnRecorder struct {
	checkIgnoreBatch int
	checkIgnoreProbe int
	revParse         int
	reads            []string
}

func recordProjectTreeSeams(t *testing.T) *spawnRecorder {
	t.Helper()
	rec := &spawnRecorder{}
	origGit, origRead := projectTreeGitCommand, sortedEntriesReadDir
	t.Cleanup(func() { projectTreeGitCommand, sortedEntriesReadDir = origGit, origRead })
	projectTreeGitCommand = func(env []string, root string, args ...string) *exec.Cmd {
		switch {
		case len(args) > 0 && args[0] == "rev-parse":
			rec.revParse++
		case len(args) > 0 && args[0] == "check-ignore" && len(args) > 1 && args[1] == "-z":
			rec.checkIgnoreBatch++
		case len(args) > 0 && args[0] == "check-ignore":
			rec.checkIgnoreProbe++
		}
		return origGit(env, root, args...)
	}
	sortedEntriesReadDir = func(p string) ([]os.DirEntry, error) {
		rec.reads = append(rec.reads, filepath.ToSlash(p))
		return origRead(p)
	}
	return rec
}

func renderNew(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	renderAIDocs(&b, root, filepath.Join(root, "ai-docs"), gitIgnoreMatcher(nil, root))
	return b.String()
}

func TestProjectTreeBatchedIgnoreParityAndBoundedSpawns(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	runGit(t, root, "init")
	mustWrite(t, root, ".gitignore", "*.log\nai-docs/gen/\n")
	mustWrite(t, root, "ai-docs/_index.md", "# i\n")
	mustWrite(t, root, "ai-docs/top.log", "x\n")
	for _, f := range []string{"a.md", "b.md", "c.log", "d.md"} {
		mustWrite(t, root, "ai-docs/l1/"+f, "x\n")
		mustWrite(t, root, "ai-docs/l1/l2/"+f, "x\n")
		mustWrite(t, root, "ai-docs/l1/l2/l3/"+f, "x\n")
		mustWrite(t, root, "ai-docs/l1/l2/l3/l4/"+f, "x\n")
	}
	mustWrite(t, root, "ai-docs/gen/deep/er/file.md", "x\n")
	mustWrite(t, root, "ai-docs/gen/top.md", "x\n")
	mustWrite(t, root, "ai-docs/allign/a.log", "x\n")
	mustWrite(t, root, "ai-docs/allign/b.log", "x\n")
	if err := os.MkdirAll(filepath.Join(root, "ai-docs", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, root, "ai-docs/.hidden/x.md", "x\n")
	mustWrite(t, root, "ai-docs/l1/.keep", "")
	mustWrite(t, root, "ai-docs/l1/tickets/t.md", "x\n")
	symlinked := os.Symlink(filepath.Join(root, "ai-docs", "allign"), filepath.Join(root, "ai-docs", "linkdir")) == nil

	want := legacyRenderAIDocs(nil, root)
	rec := recordProjectTreeSeams(t)
	got := renderNew(t, root)
	for _, s := range []string{"    .keep\n", "    tickets/\n", "      t.md\n"} {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q\n%s", s, got)
		}
	}
	if strings.Contains(got, "hidden") {
		t.Fatalf("top-level dot dir rendered\n%s", got)
	}
	if symlinked && !strings.Contains(got, "  linkdir\n") {
		t.Fatalf("symlinked dir should render as a file\n%s", got)
	}
	if got != want {
		t.Fatalf("output differs from legacy oracle\n got:\n%s\nwant:\n%s", got, want)
	}
	for _, s := range []string{"gen", "top.log", "c.log", "allign/a.log"} {
		if strings.Contains(got, s) {
			t.Fatalf("ignored %q rendered\n%s", s, got)
		}
	}
	for _, s := range []string{"  empty/\n", "  allign/\n", "        d.md\n"} {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q\n%s", s, got)
		}
	}
	// Non-empty depth levels: ai-docs/*, l1/*, l2/*, l3/*, l4/*, allign/* = 5 levels.
	if rec.revParse != 1 || rec.checkIgnoreBatch < 1 || rec.checkIgnoreBatch > 5 || rec.checkIgnoreProbe != 0 {
		t.Fatalf("spawns: %+v", rec)
	}
	for _, p := range rec.reads {
		if strings.Contains(p, "/ai-docs/gen") {
			t.Fatalf("ignored directory listed: %s", p)
		}
	}
}

func TestProjectTreeBatchedIgnoreNothingIgnoredAndZeroCandidates(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	runGit(t, root, "init")
	mustWrite(t, root, "ai-docs/_index.md", "# i\n")
	mustWrite(t, root, "ai-docs/sub/a.md", "x\n")
	want := legacyRenderAIDocs(nil, root)
	rec := recordProjectTreeSeams(t)
	if got := renderNew(t, root); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if rec.checkIgnoreBatch != 2 || rec.checkIgnoreProbe != 0 {
		t.Fatalf("spawns: %+v", rec)
	}

	// Zero candidates: empty ai-docs spawns no check-ignore at all.
	empty := t.TempDir()
	runGit(t, empty, "init")
	mustWrite(t, empty, "ai-docs/tickets/todo/x.md", "x\n")
	rec2 := recordProjectTreeSeams(t)
	if got := renderNew(t, empty); got != "ai-docs/\n" {
		t.Fatalf("got %q", got)
	}
	if rec2.checkIgnoreBatch != 0 || rec2.checkIgnoreProbe != 0 {
		t.Fatalf("spawns: %+v", rec2)
	}
}

func TestProjectTreeBatchedIgnoreFallsBackPerPathOnFatal(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	runGit(t, root, "init")
	mustWrite(t, root, ".gitignore", "*.log\n")
	mustWrite(t, root, "ai-docs/sub/x.md", "x\n")
	mustWrite(t, root, "ai-docs/other/gen.log", "x\n")
	mustWrite(t, root, "ai-docs/other/keep.md", "x\n")
	// A gitlink at ai-docs/sub makes `check-ignore ai-docs/sub/x.md` fatal (exit 128).
	runGit(t, root, "update-index", "--add", "--cacheinfo", "160000,4b825dc642cb6eb9a060e54bf8d69288fbee4904,ai-docs/sub")

	want := legacyRenderAIDocs(nil, root)
	rec := recordProjectTreeSeams(t)
	got := renderNew(t, root)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "gen.log") || !strings.Contains(got, "x.md") || !strings.Contains(got, "keep.md") {
		t.Fatalf("unexpected render:\n%s", got)
	}
	if rec.checkIgnoreBatch != 2 || rec.checkIgnoreProbe != 3 {
		t.Fatalf("want depth-2 batch to fall back to 3 probes, got %+v", rec)
	}
}

func TestProjectTreeBatchedIgnoreNonGitDirectory(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	mustWrite(t, root, ".gitignore", "*.log\n")
	mustWrite(t, root, "ai-docs/a.log", "x\n")
	mustWrite(t, root, "ai-docs/sub/b.md", "x\n")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	want := legacyRenderAIDocs(nil, root)
	rec := recordProjectTreeSeams(t)
	got := renderNew(t, root)
	if got != want || !strings.Contains(got, "a.log") {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if rec.checkIgnoreBatch != 0 || rec.checkIgnoreProbe != 0 {
		t.Fatalf("spawns: %+v", rec)
	}
}

// legacyRenderTickets is the pre-lazy renderTickets (29068b82e0): it scans
// every archive file. It is the byte-parity oracle for the lazy resolution.
func legacyRenderTickets(b *strings.Builder, root string) error {
	b.WriteString("tickets:\n")
	tickets, err := scanTickets(root, ticketScanOptions{IncludeDone: true, IncludeDropped: true})
	if err != nil {
		return err
	}

	// byStem: one entry per stem, first occurrence wins. scanTickets sorts by
	// ticketStatusRank, so a duplicate stem across status directories (an
	// abnormal board) keeps its most-open copy defensively, without crashing.
	byStem := map[string]TicketInfo{}
	order := make([]string, 0, len(tickets))
	for _, ticket := range tickets {
		if _, seen := byStem[ticket.Stem]; seen {
			continue
		}
		byStem[ticket.Stem] = ticket
		order = append(order, ticket.Stem)
	}

	forcedRoot := renderTicketsCycleGuard(byStem, order)

	children := map[string][]string{}
	placeholders := map[string]string{} // placeholder key ("?"+stem) -> missing stem
	rootSet := map[string]bool{}
	for _, stem := range order {
		parent := strings.TrimSpace(byStem[stem].Parent)
		switch {
		case forcedRoot[stem] || parent == "":
			rootSet[stem] = true
		default:
			if _, ok := byStem[parent]; ok {
				children[parent] = append(children[parent], stem)
				continue
			}
			key := "?" + parent
			if _, exists := placeholders[key]; !exists {
				placeholders[key] = parent
				rootSet[key] = true
			}
			children[key] = append(children[key], stem)
		}
	}
	roots := make([]string, 0, len(rootSet))
	for key := range rootSet {
		roots = append(roots, key)
	}
	sort.Strings(roots)

	memo := map[string]bool{}
	var shouldRender func(key string) bool
	shouldRender = func(key string) bool {
		if v, ok := memo[key]; ok {
			return v
		}
		memo[key] = false // guard: the tree is acyclic by construction
		result := false
		if _, isPlaceholder := placeholders[key]; !isPlaceholder && isLiveStatus(byStem[key].Status) {
			result = true
		} else {
			for _, child := range children[key] {
				if shouldRender(child) {
					result = true
					break
				}
			}
		}
		memo[key] = result
		return result
	}

	printed := false
	var render func(key string, depth int)
	render = func(key string, depth int) {
		if !shouldRender(key) {
			return
		}
		label := renderTicketsLabel(key, byStem, placeholders)
		fmt.Fprintf(b, "%s%s\n", strings.Repeat("  ", depth), label)
		printed = true
		childs := append([]string(nil), children[key]...)
		sort.Strings(childs)
		for _, child := range childs {
			render(child, depth+1)
		}
	}
	for _, key := range roots {
		render(key, 1)
	}
	if !printed {
		b.WriteString("  (none)\n")
	}
	return nil
}

func tkt(title, parent string) string {
	s := "---\ntitle: " + title + "\n"
	if parent != "" {
		s += "parent: " + parent + "\n"
	}
	return s + "---\n# " + title + "\n"
}

func renderTicketsString(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	if err := renderTickets(&b, root); err != nil {
		t.Fatalf("renderTickets: %v", err)
	}
	return b.String()
}

func requireTicketsParity(t *testing.T, root string) string {
	t.Helper()
	var old strings.Builder
	if err := legacyRenderTickets(&old, root); err != nil {
		t.Fatalf("legacyRenderTickets: %v", err)
	}
	got := renderTicketsString(t, root)
	if got != old.String() {
		t.Fatalf("renderTickets differs from legacy oracle\n--- new ---\n%s--- old ---\n%s", got, old.String())
	}
	return got
}

func TestRenderTicketsLazyArchiveParity(t *testing.T) {
	cases := map[string]map[string]string{
		"live-only": {
			"ready/260101-a": tkt("A", ""),
			"todo/260101-b":  tkt("B", "260101-a"),
		},
		"single-hop-done": {
			".done/260101-p": tkt("P", ""),
			"ready/260101-c": tkt("C", "260101-p"),
		},
		"multi-hop": {
			".done/260101-top":    tkt("Top", ""),
			".dropped/260101-mid": tkt("Mid", "260101-top"),
			"idea/260101-leaf":    tkt("Leaf", "260101-mid"),
		},
		"unreferenced-archive": {
			".done/260101-x1":    tkt("X1", ""),
			".done/260101-x2":    tkt("X2", "260101-x1"),
			".dropped/260101-x3": tkt("X3", "260101-missing"),
			"ready/260101-live":  tkt("Live", ""),
		},
		"duplicates": {
			".done/260101-d":    tkt("DoneD", ""),
			".dropped/260101-d": tkt("DroppedD", "260101-zz"),
			"ready/260101-l":    tkt("LiveL", "260101-d"),
			".done/260101-l":    tkt("DoneL", ""),
			".dropped/260101-e": tkt("DroppedE", ""),
			".done/260101-e":    tkt("DoneE", ""),
			"todo/260101-k":     tkt("K", "260101-e"),
		},
		"missing-parent-placeholder": {
			"ready/260101-a": tkt("A", "260101-gone"),
			"todo/260101-b":  tkt("B", "260101-gone"),
		},
		"live-dead-cycle": {
			"ready/260101-a": tkt("A", "260101-b"),
			".done/260101-b": tkt("B", "260101-a"),
		},
		"dead-only-cycle-above-live": {
			".done/260101-p":    tkt("P", "260101-q"),
			".dropped/260101-q": tkt("Q", "260101-p"),
			"ready/260101-c":    tkt("C", "260101-p"),
		},
		"dead-ancestor-missing-parent": {
			".done/260101-p": tkt("P", "260101-nowhere"),
			"ready/260101-c": tkt("C", "260101-p"),
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for rel, text := range files {
				mustWrite(t, root, "ai-docs/tickets/"+rel+".md", text)
			}
			requireTicketsParity(t, root)
		})
	}
}

// installTicketSeamRecorders records listings, lstats and reads and restores
// the seams on cleanup. Install after any oracle run.
func installTicketSeamRecorders(t *testing.T) (listed, lstated, read *[]string) {
	t.Helper()
	origDirs, origTicketDir, origLstat, origRead := sortedEntriesReadDir, readTicketDir, lstatTicketFile, readTicketFile
	t.Cleanup(func() {
		sortedEntriesReadDir, readTicketDir, lstatTicketFile, readTicketFile = origDirs, origTicketDir, origLstat, origRead
	})
	listed, lstated, read = new([]string), new([]string), new([]string)
	sortedEntriesReadDir = func(p string) ([]os.DirEntry, error) {
		*listed = append(*listed, filepath.ToSlash(p))
		return origDirs(p)
	}
	readTicketDir = func(p string) ([]os.DirEntry, error) {
		*listed = append(*listed, filepath.ToSlash(p))
		return origTicketDir(p)
	}
	lstatTicketFile = func(p string) (os.FileInfo, error) {
		*lstated = append(*lstated, filepath.ToSlash(p))
		return origLstat(p)
	}
	readTicketFile = func(p string) ([]byte, error) {
		*read = append(*read, filepath.ToSlash(p))
		return origRead(p)
	}
	return listed, lstated, read
}

func TestRenderTicketsNeverListsOrReadsUnreferencedArchive(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/.done/260101-top.md", tkt("Top", ""))
	mustWrite(t, root, "ai-docs/tickets/.dropped/260101-mid.md", tkt("Mid", "260101-top"))
	mustWrite(t, root, "ai-docs/tickets/ready/260101-leaf.md", tkt("Leaf", "260101-mid"))
	for i := 0; i < 5; i++ {
		mustWrite(t, root, fmt.Sprintf("ai-docs/tickets/.done/260101-unref%d.md", i), tkt("U", ""))
		mustWrite(t, root, fmt.Sprintf("ai-docs/tickets/.dropped/260101-unrefd%d.md", i), tkt("U", ""))
	}
	want := requireTicketsParity(t, root)

	listed, _, read := installTicketSeamRecorders(t)
	got := renderTicketsString(t, root)
	if got != want {
		t.Fatalf("output changed under recorders\n%s", got)
	}
	for _, p := range *listed {
		if strings.Contains(p, "/.done") || strings.Contains(p, "/.dropped") {
			t.Fatalf("archive directory listed: %s", p)
		}
	}
	var archiveReads []string
	for _, p := range *read {
		if strings.Contains(p, "/.done/") || strings.Contains(p, "/.dropped/") {
			archiveReads = append(archiveReads, filepath.Base(p))
		}
	}
	sort.Strings(archiveReads)
	if strings.Join(archiveReads, ",") != "260101-mid.md,260101-top.md" {
		t.Fatalf("archive reads = %v, want only the referenced anchors", archiveReads)
	}
}

func TestRenderTicketsUnsafeParentStemsStayUnresolved(t *testing.T) {
	root := t.TempDir()
	// Files planted where naive traversal would land.
	mustWrite(t, root, "ai-docs/tickets/ready/x.md", tkt("Planted", ""))
	mustWrite(t, root, "ai-docs/tickets/.done/a\\b.md", tkt("Backslash", ""))
	parents := []string{"../ready/x", "..", ".", "a\\b"}
	for i, p := range parents {
		mustWrite(t, root, fmt.Sprintf("ai-docs/tickets/todo/260101-c%d.md", i), tkt("C", `"`+strings.ReplaceAll(p, `\`, `\\`)+`"`))
	}
	_, lstated, read := installTicketSeamRecorders(t)
	got := renderTicketsString(t, root)
	for _, p := range parents {
		if !strings.Contains(got, "?/"+p) {
			t.Fatalf("missing placeholder ?/%s in\n%s", p, got)
		}
	}
	// Every parent is unsafe, so no probe may lstat anything; the only reads
	// allowed are the live scan's own files, never an archive path.
	if len(*lstated) != 0 {
		t.Fatalf("unsafe stems were lstat'ed: %v", *lstated)
	}
	for _, p := range *read {
		if strings.Contains(p, "/.done/") || strings.Contains(p, "/.dropped/") {
			t.Fatalf("unsafe stem read an archive path: %s", p)
		}
	}
}

func TestRenderTicketsProbeErrors(t *testing.T) {
	newRoot := func(t *testing.T) string {
		root := t.TempDir()
		mustWrite(t, root, "ai-docs/tickets/ready/260101-c.md", tkt("C", "260101-p"))
		return root
	}
	t.Run("lstat error leaves placeholder", func(t *testing.T) {
		root := newRoot(t)
		mustWrite(t, root, "ai-docs/tickets/.done/260101-p.md", tkt("P", ""))
		installTicketSeamRecorders(t)
		lstatTicketFile = func(string) (os.FileInfo, error) { return nil, errors.New("boom") }
		got := renderTicketsString(t, root)
		if !strings.Contains(got, "?/260101-p") || !strings.Contains(got, "ready/260101-c") {
			t.Fatalf("unexpected output\n%s", got)
		}
	})
	t.Run("directory in .done falls through to .dropped", func(t *testing.T) {
		root := newRoot(t)
		if err := os.MkdirAll(filepath.Join(root, "ai-docs/tickets/.done/260101-p.md"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, root, "ai-docs/tickets/.dropped/260101-p.md", tkt("P", ""))
		got := renderTicketsString(t, root)
		if !strings.Contains(got, "dropped/260101-p") {
			t.Fatalf("expected dropped anchor\n%s", got)
		}
	})
	t.Run("NUL in parent", func(t *testing.T) {
		root := t.TempDir()
		// A raw NUL byte inside the unquoted parent value; frontmatter keeps it.
		mustWrite(t, root, "ai-docs/tickets/ready/260101-c.md", tkt("C", "a\x00b"))
		_, lstated, _ := installTicketSeamRecorders(t)
		got := renderTicketsString(t, root)
		if !strings.Contains(got, "ready/260101-c") {
			t.Fatalf("live child missing\n%s", got)
		}
		if !strings.Contains(got, "?/a\x00b") {
			t.Fatalf("NUL placeholder missing\n%q", got)
		}
		if len(*lstated) == 0 {
			t.Fatal("lstat was never attempted for the NUL parent")
		}
	})
	t.Run("symlinked archive file is a dead anchor", func(t *testing.T) {
		root := newRoot(t)
		mustWrite(t, root, "ai-docs/elsewhere/260101-p.md", tkt("P", ""))
		if err := os.MkdirAll(filepath.Join(root, "ai-docs/tickets/.done"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "ai-docs/elsewhere/260101-p.md"), filepath.Join(root, "ai-docs/tickets/.done/260101-p.md")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		got := requireTicketsParity(t, root)
		if !strings.Contains(got, "done/260101-p") {
			t.Fatalf("expected done anchor\n%s", got)
		}
	})
	t.Run(".done is a plain file", func(t *testing.T) {
		root := newRoot(t)
		mustWrite(t, root, "ai-docs/tickets/.done", "not a dir\n")
		mustWrite(t, root, "ai-docs/tickets/.dropped/260101-p.md", tkt("P", ""))
		if got := requireTicketsParity(t, root); !strings.Contains(got, "dropped/260101-p") {
			t.Fatalf("expected dropped anchor\n%s", got)
		}
		root2 := newRoot(t)
		mustWrite(t, root2, "ai-docs/tickets/.done", "not a dir\n")
		if got := requireTicketsParity(t, root2); !strings.Contains(got, "?/260101-p") {
			t.Fatalf("expected placeholder\n%s", got)
		}
	})
	t.Run("read error on confirmed hit is returned", func(t *testing.T) {
		root := newRoot(t)
		mustWrite(t, root, "ai-docs/tickets/.done/260101-p.md", tkt("P", ""))
		installTicketSeamRecorders(t)
		orig := readTicketFile
		boom := errors.New("read boom")
		readTicketFile = func(p string) ([]byte, error) {
			if strings.Contains(filepath.ToSlash(p), "/.done/") {
				return nil, boom
			}
			return orig(p)
		}
		var b strings.Builder
		if err := renderTickets(&b, root); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want read boom", err)
		}
	})
	t.Run("vanished file falls through", func(t *testing.T) {
		root := newRoot(t)
		mustWrite(t, root, "ai-docs/tickets/.done/260101-p.md", tkt("P", ""))
		installTicketSeamRecorders(t)
		orig := readTicketFile
		readTicketFile = func(p string) ([]byte, error) {
			if strings.Contains(filepath.ToSlash(p), "/.done/") {
				return nil, fs.ErrNotExist
			}
			return orig(p)
		}
		got := renderTicketsString(t, root)
		if !strings.Contains(got, "?/260101-p") {
			t.Fatalf("expected placeholder\n%s", got)
		}
	})
}

const (
	hangulNFC = "한글"     // 한글, precomposed
	hangulNFD = "한글" // 한글, decomposed jamo
)

func TestPrecomposeStdinPathsMapsBackToAllOriginals(t *testing.T) {
	a := "ai-docs/" + hangulNFD + ".md"
	b := "ai-docs/" + hangulNFC + ".md"
	c := "ai-docs/plain.md"
	send, origins := precomposeStdinPaths([]string{a, b, c})
	if len(send) != 2 || send[0] != b || send[1] != c {
		t.Fatalf("send = %q", send)
	}
	set := map[string]bool{}
	markIgnored(set, b, origins) // git echoes the NFC form it was given
	if !set[a] || !set[b] || set[c] || len(set) != 2 {
		t.Fatalf("set = %v", set)
	}
	// Without precompose the echo is taken verbatim.
	plain := map[string]bool{}
	markIgnored(plain, c, nil)
	if !plain[c] || len(plain) != 1 {
		t.Fatalf("plain = %v", plain)
	}
	if anyNotNFC([]string{b, c}) || !anyNotNFC([]string{a}) {
		t.Fatal("anyNotNFC misclassified")
	}
}

func TestProjectTreeBatchedIgnoreNFDParityDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS argv-vs-stdin precomposition only")
	}
	requireGit(t)
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "core.precomposeunicode", "true")
	mustWrite(t, root, ".gitignore", "ai-docs/"+hangulNFC+".md\n")
	mustWrite(t, root, "ai-docs/_index.md", "# i\n")
	mustWrite(t, root, "ai-docs/"+hangulNFD+".md", "x\n")
	mustWrite(t, root, "ai-docs/keep.md", "x\n")

	want := legacyRenderAIDocs(nil, root)
	if strings.Contains(want, hangulNFD) || strings.Contains(want, hangulNFC) {
		t.Fatalf("oracle should hide the file\n%s", want)
	}
	if got := renderNew(t, root); got != want {
		t.Fatalf("output differs from legacy oracle\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestProjectTreeNoPrecomposeConfigSpawnForASCII(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	runGit(t, root, "init")
	mustWrite(t, root, "ai-docs/_index.md", "# i\n")
	mustWrite(t, root, "ai-docs/sub/a.md", "x\n")
	configSpawns := 0
	orig := projectTreeGitCommand
	t.Cleanup(func() { projectTreeGitCommand = orig })
	projectTreeGitCommand = func(env []string, r string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "config" {
			configSpawns++
		}
		return orig(env, r, args...)
	}
	origOS := projectTreeGOOS
	t.Cleanup(func() { projectTreeGOOS = origOS })
	projectTreeGOOS = "darwin"
	renderNew(t, root)
	if configSpawns != 0 {
		t.Fatalf("config spawned %d times for an all-ASCII tree", configSpawns)
	}
}
