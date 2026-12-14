//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPlaywrightSubprocessFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: self-exec browser failure subprocesses")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test executable: %v", err)
	}

	const wrapperMarker = "injected playwright wrapper load failure"

	tests := []struct {
		name       string
		targetTest string
		failPrefix string
		mode       string
	}{
		{
			name:       "onion/empty-cache",
			targetTest: "TestCompanionRigStudioOnionBrowser",
			failPrefix: "onion browser:",
			mode:       "empty-cache",
		},
		{
			name:       "onion/throwing-wrapper",
			targetTest: "TestCompanionRigStudioOnionBrowser",
			failPrefix: "onion browser:",
			mode:       "throwing-wrapper",
		},
		{
			name:       "pdf/empty-cache",
			targetTest: "TestFSPDFBrowser",
			failPrefix: "full-Chromium PDF check (one attempt):",
			mode:       "empty-cache",
		},
		{
			name:       "pdf/throwing-wrapper",
			targetTest: "TestFSPDFBrowser",
			failPrefix: "full-Chromium PDF check (one attempt):",
			mode:       "throwing-wrapper",
		},
		{
			name:       "shell-vanish/empty-cache",
			targetTest: "TestShellVanishBrowser",
			failPrefix: "shell chrome under a framed modal:",
			mode:       "empty-cache",
		},
		{
			name:       "shell-vanish/throwing-wrapper",
			targetTest: "TestShellVanishBrowser",
			failPrefix: "shell chrome under a framed modal:",
			mode:       "throwing-wrapper",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var modulePath string
			switch tc.mode {
			case "empty-cache":
				modulePath = wstestutil.RequirePlaywright(t)
			case "throwing-wrapper":
				modulePath = filepath.Join(t.TempDir(), "throw-playwright.cjs")
				if err := os.WriteFile(modulePath, []byte("throw new Error('"+wrapperMarker+"');\n"), 0o600); err != nil {
					t.Fatalf("write throwing wrapper: %v", err)
				}
			default:
				t.Fatalf("unknown mode %q", tc.mode)
			}

			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()

			cmd := exec.CommandContext(ctx, exe, "-test.run=^"+tc.targetTest+"$", "-test.v")
			cmd.Env = playwrightFailureChildEnv(map[string]string{
				"WS_PLAYWRIGHT_MODULE":     modulePath,
				"PLAYWRIGHT_BROWSERS_PATH": t.TempDir(),
			})

			out, runErr := cmd.CombinedOutput()
			outStr := string(out)
			if runErr == nil {
				t.Fatalf("expected child %s (%s) to fail, but it passed:\n%s", tc.targetTest, tc.mode, outStr)
			}
			if strings.Contains(outStr, "--- SKIP: "+tc.targetTest) {
				t.Fatalf("expected child %s (%s) to fail rather than skip:\n%s", tc.targetTest, tc.mode, outStr)
			}
			if !strings.Contains(outStr, "--- FAIL: "+tc.targetTest) {
				t.Fatalf("missing child FAIL marker for %s (%s):\n%s", tc.targetTest, tc.mode, outStr)
			}
			if !strings.Contains(outStr, tc.failPrefix) {
				t.Fatalf("missing Go failure diagnostic %q for %s (%s):\n%s", tc.failPrefix, tc.targetTest, tc.mode, outStr)
			}
			switch tc.mode {
			case "empty-cache":
				if !strings.Contains(outStr, "Executable doesn't exist") && !strings.Contains(outStr, "browserType.launch") {
					t.Fatalf("missing Playwright launch failure diagnostic for %s (%s):\n%s", tc.targetTest, tc.mode, outStr)
				}
			case "throwing-wrapper":
				if !strings.Contains(outStr, wrapperMarker) {
					t.Fatalf("missing wrapper error diagnostic %q for %s (%s):\n%s", wrapperMarker, tc.targetTest, tc.mode, outStr)
				}
			}
		})
	}
}

func playwrightFailureChildEnv(overrides map[string]string) []string {
	drop := map[string]bool{
		"NODE_PATH":                    true,
		"PLAYWRIGHT_BROWSERS_PATH":     true,
		"WS_PLAYWRIGHT_MODULE":         true,
		"WS_PLAYWRIGHT_REAL_MODULE":    true,
		"WS_ALLOW_PLAYWRIGHT_SKIP":     true,
		"WS_VIEWED_PERF_PLAYWRIGHT":    true,
		"CODE_BLOCK_PLAYWRIGHT_MODULE": true,
		"WS_SHELL_VANISH_SOFT":         true,
		"WS_SHELL_VANISH_SHOTS":        true,
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if drop[key] {
			continue
		}
		env = append(env, entry)
	}
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}
