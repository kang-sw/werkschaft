// split_base_notice_test.go pins the Phase 2 split-session wording of the
// spawn warning and the child startup notice: both bases are named, the
// refusal of relative or omitted-base calls is stated (including
// exec.locked hold mode), and the retry is an explicit absolute path for
// fs.* and an explicit absolute cwd for local exec.*. Category phrases and
// recovery hints pinned by agent_cwd_test.go stay intact.
package wsagent

import (
	"path/filepath"
	"strings"
	"testing"
)

func mustContainsAllSplit(t *testing.T, where, text string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s lacks %q: %q", where, want, text)
		}
	}
}

func TestSplitBaseNoticeStatesRefusalInsideRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)

	notice := cwdMismatchNotice(root, sub)
	mustContainsAllSplit(t, "inside-root notice", notice, []string{
		"Working-directory mismatch",
		"working directory `" + sub + "`",
		"subdirectory of your session root `" + root + "`",
		"relative or omitted-base `fs.*` calls and local `exec.*` calls with an omitted or relative `cwd` (including `exec.locked` hold mode) are refused in a split session (session root and cwd differ)",
		"The native shell still runs in the working directory, and `ws/git.*` still resolve against the session root",
		"explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls",
	})
	for _, notWant := range []string{"outside your session root", "ws/agent.grant", "respawn with `worktree:"} {
		if strings.Contains(notice, notWant) {
			t.Fatalf("inside-root notice carries %q: %q", notWant, notice)
		}
	}
}

func TestSplitBaseNoticeStatesRefusalOutsideRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	external := t.TempDir()
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"))

	for _, tc := range []struct {
		name string
		cwd  string
	}{
		{"external plain", external},
		{"external git", externalGit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notice := cwdMismatchNotice(root, tc.cwd)
			mustContainsAllSplit(t, "outside-root notice", notice, []string{
				"Working-directory mismatch",
				"working directory `" + tc.cwd + "`",
				"outside your session root `" + root + "`",
				"grants no write or exec-cwd access",
				"are refused in a split session (session root and cwd differ)",
				"including `exec.locked` hold mode",
				"The native shell still runs in the working directory, and `ws/git.*` still resolve against the session root",
				"explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls",
				"If `" + tc.cwd + "` is a Git checkout root, respawn with `worktree: " + tc.cwd + "` (without `cwd`)",
				"`ws/agent.grant`",
			})
		})
	}
}

func TestSplitBaseSpawnWarningsStateRefusal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	mkdirAllCwdTest(t, sub)
	external := t.TempDir()
	externalGit := t.TempDir()
	mkdirAllCwdTest(t, filepath.Join(externalGit, ".git"))

	cases := []struct {
		name    string
		cwd     string
		want    []string
		notWant []string
	}{
		{
			name: "inside root",
			cwd:  sub,
			want: []string{
				"child working directory `" + sub + "` is a subdirectory of its session root `" + root + "`",
				"are refused in a split session (session root and cwd differ)",
				"including `exec.locked` hold mode",
				"explicit absolute paths for `fs.*` calls and an explicit absolute `cwd` for local `exec.*` calls",
				"The native shell still runs in the working directory, and `ws/git.*` still resolve against the session root",
			},
			notWant: []string{"outside its session root", "agent.grant"},
		},
		{
			name: "external plain",
			cwd:  external,
			want: []string{
				"child working directory `" + external + "` is outside its session root `" + root + "` and has no `.git` entry",
				"grant write or exec-cwd access",
				"are refused in a split session (session root and cwd differ)",
				"including `exec.locked` hold mode",
				"Use explicit absolute paths plus `ws/agent.grant` for access outside the session root, and an explicit absolute `cwd` for local `exec.*` calls",
				"The native shell still runs in the working directory, and `ws/git.*` still resolve against the session root",
			},
			notWant: []string{"`worktree: " + external + "`"},
		},
		{
			name: "external git",
			cwd:  externalGit,
			want: []string{
				"child working directory `" + externalGit + "` is a Git checkout root outside its session root `" + root + "`",
				"are refused in a split session (session root and cwd differ)",
				"including `exec.locked` hold mode",
				"Spawn it with `worktree: " + externalGit + "` (without `cwd`)",
				"`ws/agent.grant`",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warnings := spawnCwdMismatchWarnings(root, tc.cwd, false)
			if len(warnings) != 1 {
				t.Fatalf("warnings = %v, want exactly one", warnings)
			}
			mustContainsAllSplit(t, "spawn warning", warnings[0], tc.want)
			for _, notWant := range tc.notWant {
				if strings.Contains(warnings[0], notWant) {
					t.Fatalf("spawn warning carries %q: %q", notWant, warnings[0])
				}
			}
		})
	}
}

func TestSplitBaseNoticeSameRootUnchanged(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if notice := cwdMismatchNotice(root, root); notice != "" {
		t.Fatalf("same-root notice = %q, want empty", notice)
	}
	if notice := cwdMismatchNotice(root, root+string(filepath.Separator)); notice != "" {
		t.Fatalf("trailing-separator same-root notice = %q, want empty", notice)
	}
	if warnings := spawnCwdMismatchWarnings(root, root, false); warnings != nil {
		t.Fatalf("same-root warnings = %v, want nil", warnings)
	}
}
