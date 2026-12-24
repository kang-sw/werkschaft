package wsdoc

import (
	"os"
	"os/exec"
	"path/filepath"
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
	origGit, origRead := projectTreeGitCommand, readDirEntries
	t.Cleanup(func() { projectTreeGitCommand, readDirEntries = origGit, origRead })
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
	readDirEntries = func(p string) ([]os.DirEntry, error) {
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

	want := legacyRenderAIDocs(nil, root)
	rec := recordProjectTreeSeams(t)
	got := renderNew(t, root)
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
