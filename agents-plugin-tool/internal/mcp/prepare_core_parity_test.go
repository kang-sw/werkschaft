package mcp

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsnote"
)

// This file must also compile when overlaid, alone, onto fd2e1bb5ce. The
// comparison across revisions uses logged actual bytes, never saved digests or
// a current renderer masquerading as the historical baseline. A small literal
// allowlist avoids unrelated tool-catalog additions between the revisions.
func TestPrepareCorePromptOffShadowWarnAndDegradedParity(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		for _, codeMode := range []string{"on", "off"} {
			name := fmt.Sprintf("hosted=%t/code=%s", hosted, codeMode)
			t.Run(name, func(t *testing.T) {
				var s *Server
				var key string
				if hosted {
					var f *hostedKeyFixture
					s, f = hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
					key = f.hosted
				} else {
					s, key = doTestServer(t)
				}
				s.env = newProcEnv(append(s.environ(), envNamespace+"=ws", envAllowedTools+"=do,doc,fs.read,fs.grep,git.status"))
				resolver := s.sessionResolver(key, builtinConfigDefaults())
				set := func(item, value string) {
					t.Helper()
					if err := resolver.Set(item, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
				set(wsconfig.ItemMCPCodeMode+".all", codeMode)
				set(wsconfig.ItemWorkflowWhiteboardEnabled, "off")
				set(wsconfig.ItemWorkflowTrackerEnabled, "off")
				set(wsconfig.ItemWorkflowLang, "English")
				if err := resolver.Set("prompt.UserPreferenceSection.all", "controlled-parity-preference", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
					t.Fatal(err)
				}
				paths, err := wsnote.ReadPaths(s.root, s.configOptions(), s.stateOptions())
				if err != nil {
					t.Fatal(err)
				}
				for _, layer := range []wsnote.Layer{wsnote.LayerMachine, wsnote.LayerRepo, wsnote.LayerClone, wsnote.LayerWorktree} {
					write := wsnote.Write
					if layer == wsnote.LayerRepo {
						write = wsnote.RepoWrite
					}
					if _, err := write(paths[layer], []wsnote.Record{{Key: "parity." + string(layer), Value: "controlled-note-" + string(layer), WrittenAt: "2026-01-01T00:00:00Z", ExposeToWorkers: true}}, s.notes); err != nil {
						t.Fatal(err)
					}
				}
				// Only session credentials/reply IDs and the fixture's temporary
				// worktree path vary. Versions, namespace, notes and config do not.
				normalize := strings.NewReplacer(key, "<session-key>", wsmailbox.ReplyID(key), "<reply-id>", s.root, "<root>")
				render := func(mode string) map[string]string {
					t.Helper()
					set(wsconfig.ItemPrepareMode, mode)
					args := map[string]any{"session_key": key}
					manual := catalogResponseText(t, s.handleWorkflowManual(nil, args))
					state := catalogResponseText(t, s.handleWorkflowState(nil, args))
					parts, err := s.renderWorkflowManualParts(args, true)
					if err != nil {
						t.Fatal(err)
					}
					at := notesBlockIndex(parts.volatile)
					if at < 0 || !strings.Contains(manual, "controlled-parity-preference") {
						t.Fatal("fixture failed to deliver notes or persisted preference")
					}
					ambient := parts.volatile[at:] + "\n"
					for _, layer := range []string{"machine", "repo", "clone", "worktree"} {
						if !strings.Contains(ambient, "controlled-note-"+layer) {
							t.Fatalf("legacy ambient lost %s note", layer)
						}
					}
					if hosted {
						if notesBlockIndex(state) >= 0 {
							t.Fatal("hosted state must use its notes-delivered notice")
						}
					} else if !strings.HasSuffix(state, ambient) {
						t.Fatal("ordinary state and manual do not share ambient bytes")
					}
					return map[string]string{"manual": normalize.Replace(manual), "state": normalize.Replace(state), "ambient": normalize.Replace(ambient)}
				}
				// Spend the existing one-shot notices before comparing deliveries;
				// their first/next-call difference predates prepare core rendering.
				render("off")
				canonical := render("off")
				withoutCatalog := func(text string) string {
					t.Helper()
					start := strings.Index(text, "<tool-catalog ")
					if start < 0 {
						return text
					}
					end := strings.Index(text[start:], "</tool-catalog>")
					if end < 0 {
						t.Fatal("unterminated literal catalog")
					}
					return text[:start] + text[start+end+len("</tool-catalog>"):]
				}
				modes := []string{"off", "shadow", "warn"}
				if codeMode == "off" {
					modes = append(modes, "enforce")
				}
				for _, mode := range modes {
					actual := render(mode)
					for _, surface := range []string{"manual", "state", "ambient"} {
						body := actual[surface]
						t.Logf("PARITY %s/%s/%s %x", name, mode, surface, sha256.Sum256([]byte(body)))
						t.Logf("PARITY %s/%s/%s-catalog-free %x", name, mode, surface, sha256.Sum256([]byte(withoutCatalog(body))))
						// Off retains legacy envelope catalog entries; active modes
						// project the inner catalog. Compare procedural/state bytes
						// across modes, but retain FULL actual response hashes above
						// for independent same-mode comparisons across revisions.
						got, want := body, canonical[surface]
						if codeMode == "on" && mode != "off" {
							got, want = withoutCatalog(got), withoutCatalog(want)
						}
						if got != want {
							t.Errorf("%s/%s changed canonical bytes: actual=%x canonical=%x", mode, surface, sha256.Sum256([]byte(body)), sha256.Sum256([]byte(canonical[surface])))
						}
					}
				}
			})
		}
	}
}
