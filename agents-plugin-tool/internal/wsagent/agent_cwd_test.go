// agent_cwd_test.go holds spawn working-directory mismatch classification,
// warning, and startup-notice tests.
package wsagent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func mkdirAllCwdTest(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCwdMismatchClassification(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)
	external := t.TempDir()
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"), filepath.Join(externalGit, "deep"))
	externalGitFile := t.TempDir()
	if err := os.WriteFile(filepath.Join(externalGitFile, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nestedGit := filepath.Join(root, "nested-repo")
	mkdirAllCwdTest(t, filepath.Join(nestedGit, ".git"))

	cases := []struct {
		name string
		root string
		cwd  string
		want cwdMismatchClass
	}{
		{"same root", root, root, cwdMismatchNone},
		{"empty cwd inherits root", root, "", cwdMismatchNone},
		{"trailing separator spelling", root, root + string(filepath.Separator), cwdMismatchNone},
		{"dot spelling", root, filepath.Join(root, "."), cwdMismatchNone},
		{"subdirectory inside root", root, sub, cwdMismatchInsideRoot},
		{"nested git dir inside root stays subdirectory", root, nestedGit, cwdMismatchInsideRoot},
		{"external plain folder", root, external, cwdMismatchOutsidePlain},
		{"external git dir entry", root, externalGit, cwdMismatchOutsideGit},
		{"external git file entry", root, externalGitFile, cwdMismatchOutsideGit},
		{"external git subdir without own .git entry is plain", root, filepath.Join(externalGit, "deep"), cwdMismatchOutsidePlain},
		{"empty root", "", sub, cwdMismatchNone},
		{"relative cwd is not classified", root, "relative", cwdMismatchNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyCwdMismatch(tc.root, tc.cwd); got != tc.want {
				t.Fatalf("classifyCwdMismatch(%q, %q) = %v, want %v", tc.root, tc.cwd, got, tc.want)
			}
		})
	}

	if runtime.GOOS == "windows" {
		if got := classifyCwdMismatch(root, strings.ToUpper(root)); got != cwdMismatchNone {
			t.Fatalf("windows case-variant root spelling = %v, want same-root", got)
		}
	} else {
		t.Log("windows case-variant spelling checked only on windows")
	}

	// The spawn-time probe and the instruction-time classification disagree
	// only where a .git probe would be needed: instruction classification
	// must never resolve the git/plain split.
	if got, _, _ := classifyCwdBase(root, externalGit); got != cwdMismatchOutsideRoot {
		t.Fatalf("instruction-time class for external git = %v, want unresolved outside-root", got)
	}
	if warnings := spawnCwdMismatchWarnings(root, externalGit, true); warnings != nil {
		t.Fatalf("skipped spawn warnings = %v, want nil", warnings)
	}
}

func TestCwdSymlinkSpellingIsSameRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)
	linkRoot := filepath.Join(t.TempDir(), "root-link")
	linkSub := filepath.Join(t.TempDir(), "sub-link")
	if err := os.Symlink(root, linkRoot); err != nil {
		t.Skipf("symlink unavailable on this host: %v", err)
	}
	if err := os.Symlink(sub, linkSub); err != nil {
		t.Skipf("symlink unavailable on this host: %v", err)
	}
	if got := classifyCwdMismatch(root, linkRoot); got != cwdMismatchNone {
		t.Fatalf("symlink spelling of root = %v, want same-root", got)
	}
	if got := classifyCwdMismatch(root, linkSub); got != cwdMismatchInsideRoot {
		t.Fatalf("symlink spelling of subdirectory = %v, want inside-root", got)
	}
	if got := classifyCwdMismatch(linkRoot, sub); got != cwdMismatchInsideRoot {
		t.Fatalf("symlink-spelled root with real subdirectory = %v, want inside-root", got)
	}
	if notice := cwdMismatchNotice(root, linkRoot); notice != "" {
		t.Fatalf("same-root symlink notice = %q, want empty", notice)
	}
}

func composeForCwdTest(t *testing.T, rec Record) string {
	t.Helper()
	path, err := composeInstructions(t.TempDir(), rec, Profile{WSTools: AgentWSTools}, PermissionWorkdirWrite, "Worker system prompt.", "", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCwdMismatchStartupNotices(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)
	external := t.TempDir()
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"))

	sameRoot := composeForCwdTest(t, Record{Root: root, WSKey: "k"})
	inherited := composeForCwdTest(t, Record{Root: root, Cwd: root, WSKey: "k"})
	if sameRoot != inherited || strings.Contains(sameRoot, "Working-directory mismatch") {
		t.Fatalf("same-root instructions differ or carry a notice: %q", sameRoot)
	}

	inside := composeForCwdTest(t, Record{Root: root, Cwd: sub, WSKey: "k"})
	for _, want := range []string{
		"Working-directory mismatch",
		"subdirectory of your session root `" + root + "`",
		"working directory `" + sub + "`",
		"explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls",
	} {
		if !strings.Contains(inside, want) {
			t.Fatalf("subdirectory notice lacks %q: %q", want, inside)
		}
	}
	if strings.Contains(inside, "outside your session root") || strings.Contains(inside, "ws/agent.grant") {
		t.Fatalf("subdirectory notice carries external-root guidance: %q", inside)
	}

	for _, tc := range []struct {
		name string
		cwd  string
	}{
		{"external plain", external},
		{"external git", externalGit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := composeForCwdTest(t, Record{Root: root, Cwd: tc.cwd, WSKey: "k"})
			for _, want := range []string{
				"Working-directory mismatch",
				"outside your session root `" + root + "`",
				"working directory `" + tc.cwd + "`",
				"grants no write or exec-cwd access",
				"explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls",
				"If `" + tc.cwd + "` is a Git checkout root, respawn with `worktree: " + tc.cwd + "` (without `cwd`)",
				"`ws/agent.grant`",
			} {
				if !strings.Contains(text, want) {
					t.Fatalf("external notice lacks %q: %q", want, text)
				}
			}
		})
	}
}

func TestCwdMismatchStartupNoticeSkips(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)

	silent := composeForCwdTest(t, Record{Root: root, Cwd: sub, WSKey: "k", silent: &silentReport{}})
	if strings.Contains(silent, "Working-directory mismatch") || !strings.Contains(silent, "Use only the available read-only tools") {
		t.Fatalf("private silent instructions changed: %q", silent)
	}

	web := composeForCwdTest(t, Record{Root: root, Cwd: sub, WSKey: "k", WebResearchOnly: true})
	if strings.Contains(web, "Working-directory mismatch") {
		t.Fatalf("web-research instructions carry a cwd notice: %q", web)
	}
}

// spawnCwdRunning spawns and waits for the first turn like agentRunning, but
// keeps the full result so its warnings stay observable.
func spawnCwdRunning(t *testing.T, h *harness, caller AgentCaller, req AgentSpawnRequest) (AgentSpawnResult, string, int) {
	t.Helper()
	n := h.backend.startCount()
	res, err := h.runner.AgentSpawn(caller, req)
	if err != nil {
		t.Fatalf("AgentSpawn(%+v): %v", req, err)
	}
	h.backend.waitProc(t, n).nextSent(t)
	return res, agentID(res.Address), n
}

func joinedWarnings(res AgentSpawnResult) string { return strings.Join(res.Warnings, "\n") }

func TestCwdMismatchSpawnWarnings(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	root := h.root
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)
	external := t.TempDir()
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"))
	lead := h.leadCaller()

	res, _, start := spawnCwdRunning(t, h, lead, AgentSpawnRequest{Prompt: "same root", Tier: "small", Authority: "read-only", Cwd: root})
	if len(res.Warnings) != 0 {
		t.Fatalf("same-root warnings = %v", res.Warnings)
	}
	if text := instructionsOf(t, h.backend.start(start)); strings.Contains(text, "Working-directory mismatch") {
		t.Fatalf("same-root instructions carry a notice: %q", text)
	}

	res, _, start = spawnCwdRunning(t, h, lead, AgentSpawnRequest{Prompt: "subdirectory", Tier: "small", Authority: "read-only", Cwd: sub})
	warning := joinedWarnings(res)
	for _, want := range []string{"subdirectory of its session root `" + root + "`", "working directory `" + sub + "`", "explicit absolute paths", "explicit absolute `cwd`"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("subdirectory warning lacks %q: %q", want, warning)
		}
	}
	if !strings.Contains(instructionsOf(t, h.backend.start(start)), "Working-directory mismatch") {
		t.Fatal("subdirectory child instructions lack the mismatch notice")
	}

	res, _, _ = spawnCwdRunning(t, h, lead, AgentSpawnRequest{Prompt: "external plain", Tier: "small", Authority: "read-only", Cwd: external})
	warning = joinedWarnings(res)
	for _, want := range []string{"outside its session root `" + root + "`", "no `.git` entry", "grant write or exec-cwd access", "`ws/agent.grant`"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("external plain warning lacks %q: %q", want, warning)
		}
	}
	if strings.Contains(warning, "`worktree: "+external+"`") {
		t.Fatalf("external plain warning recommends worktree binding: %q", warning)
	}

	res, _, _ = spawnCwdRunning(t, h, lead, AgentSpawnRequest{Prompt: "external git", Tier: "small", Authority: "read-only", Cwd: externalGit})
	warning = joinedWarnings(res)
	for _, want := range []string{"Git checkout root outside its session root `" + root + "`", "`worktree: " + externalGit + "` (without `cwd`)", "`ws/agent.grant`"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("external git warning lacks %q: %q", want, warning)
		}
	}
}

func TestCwdSymlinkSpellingSpawnIsSameRoot(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	link := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(h.root, link); err != nil {
		t.Skipf("symlink unavailable on this host: %v", err)
	}
	res, _, start := spawnCwdRunning(t, h, h.leadCaller(), AgentSpawnRequest{Prompt: "via link", Tier: "small", Authority: "read-only", Cwd: link})
	if len(res.Warnings) != 0 {
		t.Fatalf("symlink same-root warnings = %v", res.Warnings)
	}
	if text := instructionsOf(t, h.backend.start(start)); strings.Contains(text, "Working-directory mismatch") {
		t.Fatalf("symlink same-root instructions carry a notice: %q", text)
	}
}

func TestCwdNestedInheritedAndRelativeResolution(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	subA := filepath.Join(h.root, "sub-a")
	subB := filepath.Join(subA, "sub-b")
	mkdirAllCwdTest(t, subB)
	lead := h.leadCaller()

	parent, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write", Cwd: subA})

	// Omitted cwd inherits the holder's working directory, which differs
	// from the child's session root (still the lead checkout).
	res, inheritedID, _ := spawnCwdRunning(t, h, h.holderOf(parent), AgentSpawnRequest{Prompt: "inherited", Tier: "small", Authority: "read-only"})
	if warning := joinedWarnings(res); !strings.Contains(warning, "subdirectory of its session root `"+h.root+"`") || !strings.Contains(warning, "`"+subA+"`") {
		t.Fatalf("inherited-cwd warning = %q", warning)
	}
	if got := h.record(inheritedID).workDir(); got != subA {
		t.Fatalf("inherited child workDir = %q, want %q", got, subA)
	}

	// A relative cwd joins the holder's working directory, not its root.
	res, relativeID, _ := spawnCwdRunning(t, h, h.holderOf(parent), AgentSpawnRequest{Prompt: "relative", Tier: "small", Authority: "read-only", Cwd: "sub-b"})
	if got := h.record(relativeID).workDir(); got != subB {
		t.Fatalf("relative child workDir = %q, want %q", got, subB)
	}
	if warning := joinedWarnings(res); !strings.Contains(warning, "`"+subB+"`") {
		t.Fatalf("relative-cwd warning = %q, want joined %q", warning, subB)
	}
}

func TestWorktreeNestedRelativeResolutionIsSameRoot(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	wt := releaseTestWorktree(t, h.root)
	parentCwd := filepath.Dir(wt)
	lead := h.leadCaller()

	parent, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write", Cwd: parentCwd})

	// A relative worktree joins the holder's working directory; a supplied
	// worktree sets root and cwd together, so no mismatch is reported.
	res, childID, start := spawnCwdRunning(t, h, h.holderOf(parent), AgentSpawnRequest{Prompt: "in worktree", Tier: "small", Authority: "read-only", Worktree: filepath.Base(wt)})
	if len(res.Warnings) != 0 {
		t.Fatalf("worktree child warnings = %v", res.Warnings)
	}
	rec := h.record(childID)
	if rec.Root != wt || rec.workDir() != wt {
		t.Fatalf("worktree child root/workDir = %q/%q, want %q", rec.Root, rec.workDir(), wt)
	}
	text := instructionsOf(t, h.backend.start(start))
	if strings.Contains(text, "Working-directory mismatch") || !strings.Contains(text, "bound to worktree `"+wt+"`") {
		t.Fatalf("worktree child instructions = %q", text)
	}
}

func TestWebResearchCwdWarningSkipped(t *testing.T) {
	t.Parallel()
	h := webResearchHarness(t)
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"))
	render := func(_ AgentCaller, ref AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
		tier := WebResearchTierRole + ":small"
		if ref.Group != "" {
			tier = ref.Group + ":small"
		}
		_, err := resolve(tier)
		return AgentPlaybook{Role: "leaf", WebResearchOnly: true, Bind: func(string) string { return PlaybookWebResearchOnlyMarker + "\nResearch external sources." }}, err
	}
	res, err := h.runner.AgentSpawnPlaybook(h.leadCaller(), AgentPlaybookSpawnRequest{Playbook: "web-research", Prompt: "research", Authority: "read-only", Cwd: externalGit}, render)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("web-research warnings = %v, want none (deliberate scratch override)", res.Warnings)
	}
}
