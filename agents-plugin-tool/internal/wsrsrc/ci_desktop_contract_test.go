package wsrsrc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCIDesktopChangeDetectionRealGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NTFS disallows quote and tab characters in filenames")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	bash, script := readDesktopDetectionScript(t)
	for _, tc := range []struct {
		name, relPath, want string
	}{
		{"quote tab utf8 desktop", filepath.Join("agents-plugin-tool", "desktop", "tab\t\"quote\\한글.txt"), "true"},
		{"quote tab utf8 non-desktop", filepath.Join("agents-plugin-tool", "internal", "tab\t\"quote.go"), "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			runGit := func(args ...string) string {
				cmd := exec.Command(realGit, args...)
				cmd.Dir = repo
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			runGit("init")
			runGit("config", "user.email", "ci-contract@example.test")
			runGit("config", "user.name", "CI Contract")
			runGit("commit", "--allow-empty", "-m", "base")
			base := runGit("rev-parse", "HEAD")
			target := filepath.Join(repo, tc.relPath)
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("x\n"), 0600); err != nil {
				t.Fatal(err)
			}
			runGit("add", "--all")
			runGit("commit", "-m", "change")
			head := runGit("rev-parse", "HEAD")

			output := filepath.Join(t.TempDir(), "output")
			cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", script)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "EVENT=pull_request", "FORCE_DESKTOP=", "BASE="+base, "HEAD="+head, "GITHUB_OUTPUT="+output)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			out, err := os.ReadFile(output)
			if err != nil || strings.TrimSpace(string(out)) != "desktop="+tc.want {
				t.Fatalf("output = %s (%v), want %s", out, err, tc.want)
			}
		})
	}
}
