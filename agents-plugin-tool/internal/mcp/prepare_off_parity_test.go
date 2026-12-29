package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// Keep this file overlayable onto fd2e1bb5cef8c63ecadf291582407669d0c6de1f.
// The literal allowlist bounds the pre-change projection to these fixture facts;
// expected sets never call a current listing/eligibility/projection helper.
// Shared schema/brief renderers are additionally checked by comparing PARITY
// hashes from this identical file on both revisions. No key/path is rendered,
// so no normalization is necessary.
func TestPrepareOffModeByteParity(t *testing.T) {
	for _, role := range []string{"lead", "write-worker", "read-only-worker"} {
		t.Run(role, func(t *testing.T) {
			s, key := doTestServer(t)
			if role != "lead" {
				child, err := s.sessions.mint(s.root, roleLeaf, key)
				if err != nil {
					t.Fatal(err)
				}
				key = child
			}
			names := []string{"do", "doc", "compact", "git.status", "todo.list", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"}
			s.env = newProcEnv(append(s.environ(), envNamespace+"=ws", wsagent.EnvAgentSessionKey+"="+key, envAllowedTools+"="+strings.Join(names, ",")))
			s.conversation, s.execCutover, s.nativeReadsRemoved = "parity-fixture", wsagent.BackendClaude, true
			authority := wsfs.AuthorityWorkdirWrite
			if role == "read-only-worker" {
				authority = wsfs.AuthorityReadOnly
			}
			s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: authority}
			enableCatalogMode(t, s, key)
			setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeGlobal)
			entry, found := s.lookupSession(key)
			if !found {
				t.Fatal("missing fixture session")
			}
			// fd2e1bb5ce code_mode.go:76-109 lists do/doc/compact and direct
			// file reads; git.status/todo.list remain inner catalog declarations.
			direct := []string{"do", "doc", "compact", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"}
			definitions := func(wanted []string) []map[string]any {
				var out []map[string]any
				for _, tool := range readOnlyTools() {
					name := tool["name"].(string)
					if slices.Contains(wanted, name) {
						out = append(out, projectToolDefinition(tool, name, "ws", false))
					}
				}
				if len(out) != len(wanted) {
					t.Fatalf("fixture definitions=%d want=%d", len(out), len(wanted))
				}
				return out
			}
			wantList, err := json.Marshal(response{JSONRPC: "2.0", ID: json.RawMessage("1"), Result: map[string]any{"tools": definitions(direct)}})
			if err != nil {
				t.Fatal(err)
			}
			actualList := callToolsList(t, s)
			t.Logf("PARITY %s/tools-list %x", role, sha256.Sum256([]byte(actualList)))
			if actualList != string(wantList) {
				t.Errorf("tools/list differs from the fd2e1bb5ce fixture projection: actual=%x expected=%x", sha256.Sum256([]byte(actualList)), sha256.Sum256(wantList))
			}

			// fd2e1bb5ce code_mode_catalog.go:340-383 assembles these full
			// catalog bytes after projecting the explicit eligible allowlist.
			state := codeModeStateGuidance
			if role != "lead" {
				state = strings.Replace(state,
					"(project-scoped, CAS via `expectedRev` or `update`): `get(key)`, `getWithRev(key)`, `set(key, value, {expectedRev}?)`, `del(key, {expectedRev}?)`, `update(key, fn, {maxRetries}?)`, `keys(prefix?)`",
					"(project-scoped, read-only): `get(key)`, `getWithRev(key)`, `keys(prefix?)`", 1)
			}
			// The legacy call fallback envelope bypasses an explicit allowlist.
			visible := definitions(append(slices.Clone(names), "call"))
			body := codeModeJSGuidance + "\n" + state + "\n" + codeModeBlobGuidance + "\n" + fmt.Sprintf("Use %s/doc for Tier 2 tools and full parameter docs; use %s/do to execute scripts.\n\n", "ws", "ws") + "```ts\n" + s.renderExecCodeCatalog(visible) + "```" + s.renderTier2BriefIndex(visible, "")
			wantCatalog := fmt.Sprintf("<tool-catalog hash=%q>\n%s\n</tool-catalog>", codeModeHash(body), body)
			actualCatalog, _, _ := s.codeModeCatalog(key, entry, found)
			t.Logf("PARITY %s/tool-catalog %x", role, sha256.Sum256([]byte(actualCatalog)))
			if actualCatalog != wantCatalog {
				t.Errorf("catalog differs from the fd2e1bb5ce fixture projection: actual=%x expected=%x", sha256.Sum256([]byte(actualCatalog)), sha256.Sum256([]byte(wantCatalog)))
			}
		})
	}
}
