package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexAgyWebResearchStartWithoutMCP(t *testing.T) {
	for _, harness := range []string{BackendCodex, BackendAgy} {
		for _, ephemeral := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ephemeral=%v", harness, ephemeral), func(t *testing.T) {
				home := t.TempDir()
				if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.user]\ncommand = \"user-mcp\"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("CODEX_HOME", home)
				argvFile, logFile, cwdFile := filepath.Join(home, "argv"), filepath.Join(home, "log"), filepath.Join(home, "cwd")
				script := writeFakeCLIScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
pwd > %q
while IFS= read -r line; do
 printf '%%s\n' "$line" >> %q
 id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
 case "$line" in
  *'"method":"initialize"'*)
   printf '{"jsonrpc":"2.0","id":"%%s","result":{"protocolVersion":1,"userAgent":"codex/0.170.0"}}\n' "$id" ;;
  *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
   printf '{"id":"%%s","result":{"thread":{"id":"research","model":"research"},"approvalPolicy":"never","sandbox":{"type":"readOnly"}}}\n' "$id" ;;
  *'"method":"model/list"'*)
   printf '{"id":"%%s","result":{"data":[]}}\n' "$id" ;;
  *'"method":"session/new"'*|*'"method":"session/resume"'*)
   printf '{"jsonrpc":"2.0","id":"%%s","result":{"sessionId":"research","modes":{"currentModeId":"yolo","availableModes":[{"id":"default"},{"id":"yolo"}]}}}\n' "$id" ;;
  *'"method":"session/set_mode"'*)
   printf '{"jsonrpc":"2.0","id":"%%s","result":{"currentModeId":"default"}}\n' "$id" ;;
 esac
done
`, argvFile, cwdFile, logFile))
				scratch, err := PrepareWebResearchScratchDir(t.TempDir(), "start")
				if err != nil {
					t.Fatal(err)
				}
				spec := StartSpec{Root: scratch, Cwd: scratch, Dir: t.TempDir(), WebResearchOnly: true, Ephemeral: ephemeral, PermissionLevel: PermissionFull, SystemPrompt: "provided-only", Env: os.Environ()}
				var backend Backend = CodexBackend{Command: script}
				if harness == BackendAgy {
					backend = AgyBackend{Command: script}
				}
				proc, err := backend.Start(context.Background(), spec)
				if err != nil {
					t.Fatal(err)
				}
				defer proc.Close()
				cwd, err := os.ReadFile(cwdFile)
				// macOS can canonicalize /var to /private/var for the shell's pwd.
				if err != nil || canonicalWorktreePath(strings.TrimSpace(string(cwd))) != canonicalWorktreePath(scratch) {
					t.Fatalf("cwd=%q scratch=%s err=%v", cwd, scratch, err)
				}
				raw, err := os.ReadFile(logFile)
				if err != nil {
					t.Fatal(err)
				}
				var opens []map[string]any
				for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
					var msg map[string]any
					if err := json.Unmarshal([]byte(line), &msg); err != nil {
						t.Fatal(err)
					}
					method, _ := msg["method"].(string)
					if method == "thread/start" || method == "session/new" {
						opens = append(opens, msg["params"].(map[string]any))
					}
				}
				if len(opens) != 1 || opens[0]["cwd"] != scratch {
					t.Fatalf("session cwd=%+v", opens)
				}
				params := opens[0]
				if harness == BackendCodex {
					cfg := params["config"].(map[string]any)
					if cfg["web_search"] != "live" || params["sandbox"] != "read-only" || params["approvalPolicy"] != "never" {
						t.Fatalf("thread isolation=%+v", params)
					}
					args, err := os.ReadFile(argvFile)
					if err != nil {
						t.Fatal(err)
					}
					for _, want := range []string{"features.apps=false", "features.plugins=false", "mcp_servers.user.enabled=false"} {
						if !strings.Contains(string(args), want) {
							t.Fatalf("missing %s: %s", want, args)
						}
					}
				} else {
					if len(params["mcpServers"].([]any)) != 0 || !strings.Contains(string(raw), `"modeId":"default"`) {
						t.Fatalf("ACP isolation=%s", raw)
					}
					if !strings.Contains(string(raw), "provided-only") || strings.Contains(string(raw), "ws session") || strings.Contains(string(raw), "exec.shell") {
						t.Fatalf("ACP instructions leaked: %s", raw)
					}
				}
			})
		}
	}
}
