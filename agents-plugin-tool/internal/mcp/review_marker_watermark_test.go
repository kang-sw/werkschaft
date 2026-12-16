package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestReviewMarkerWatermarkTextAndJSON(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"absent", "ok", "due"} {
		t.Run(state, func(t *testing.T) {
			useLeadProfile(t)
			root := t.TempDir()
			reviewNudgeTestRepo(t, root)
			env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
			head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			if state != "absent" {
				reviewNudgeRestamp(t, root)
				runGit(t, root, "add", "ai-docs/.review-ledger.md")
				runGit(t, root, "commit", "-m", "commit baseline ledger")
			}
			if state == "due" {
				reviewNudgeTestCommit(t, root, "due")
			}
			server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
			key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
			resolver := server.sessionResolver(key, builtinConfigDefaults())
			// One source line reaches the threshold; the ledger itself is excluded.
			if err := resolver.Set(wsconfig.ItemReviewWatermarkLines, "1", wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeSession}); err != nil {
				t.Fatal(err)
			}
			var jsonBefore string
			for _, mode := range []string{"off", "nudge", "require"} {
				if err := resolver.Set(wsconfig.ItemReviewWatermarkMode, mode, wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeSession}); err != nil {
					t.Fatal(err)
				}
				text := callToolWithKey(t, server, 2, key, "review.marker", nil)
				prefix := fmt.Sprintf("review ledger latest entry: %s..%s: pass\n", head, head)
				if state == "absent" {
					prefix = "review ledger has no entry yet; call review.marker(bootstrap: true) to establish a baseline\n"
				}
				want := prefix
				if state == "due" && mode != "off" {
					action := "run an immediate range sweep, stamping claimed over it first"
					if mode == "require" {
						action = "git.merge into the review track is refused; run a sweep"
					}
					// Pin the line's position and cardinality, while the shared status tests
					// own the full metric sentence and require-mode recovery wording.
					if !strings.HasPrefix(text, prefix+"review-watermark: review watermark is ") || strings.Count(text, "review-watermark:") != 1 || !strings.Contains(text, action) || !strings.HasSuffix(text, "\n") {
						t.Fatalf("%s text = %q", mode, text)
					}
				} else if text != want {
					t.Fatalf("%s text = %q, want %q", mode, text, want)
				}
				jsonText := callToolWithKey(t, server, 3, key, "review.marker", map[string]any{"format": "json"})
				if mode == "off" {
					jsonBefore = jsonText
				} else if jsonText != jsonBefore {
					t.Fatalf("JSON changed with mode %s:\nbefore %s\nafter %s", mode, jsonBefore, jsonText)
				}
				if strings.Contains(jsonText, "review-watermark") {
					t.Fatalf("advisory leaked into JSON: %s", jsonText)
				}
			}
		})
	}
}

func TestReviewMarkerWatermarkUsesCommittedTrackTip(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	reviewNudgeTestRepo(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	reviewNudgeRestamp(t, root)
	runGit(t, root, "add", "ai-docs/.review-ledger.md")
	runGit(t, root, "commit", "-m", "commit baseline ledger")
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	resolver := server.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemReviewWatermarkLines, "1", wsconfig.SetOptions{SessionKey: key, ExplicitScope: wsconfig.ScopeSession}); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "checkout", "-b", "feature/ahead")
	reviewNudgeTestCommit(t, root, "feature-only")
	mustWrite(t, root, "uncommitted.txt", "uncommitted\n")
	if text := callToolWithKey(t, server, 2, key, "review.marker", nil); !strings.HasPrefix(text, "review ledger latest entry:") || strings.Contains(text, "review-watermark:") {
		t.Fatalf("feature/working tree debt leaked into track status: %s", text)
	}
	runGit(t, root, "checkout", "main")
	reviewNudgeTestCommit(t, root, "track-only")
	runGit(t, root, "checkout", "feature/ahead")
	// A working-tree frontier at the track tip must not clear committed debt.
	trackTip := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "main")))
	if err := wsreview.Append(root, wsreview.Entry{Base: trackTip, Head: trackTip, Verdict: wsreview.VerdictPass}); err != nil {
		t.Fatal(err)
	}
	text := callToolWithKey(t, server, 3, key, "review.marker", nil)
	if !strings.Contains(text, "review-watermark:") || !strings.Contains(text, "run an immediate range sweep, stamping claimed over it first") || !strings.Contains(text, "behind main") {
		t.Fatalf("committed track debt hidden by feature/working-tree frontier: %s", text)
	}
	bootstrap := callToolWithKey(t, server, 4, key, "review.marker", map[string]any{"bootstrap": true})
	if strings.Contains(bootstrap, "review-watermark:") {
		t.Fatalf("bootstrap emitted read-path advisory: %s", bootstrap)
	}
}
