package werk_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMCPClientWerkDoFSBlobBatch(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	const script = `const found = ws.fs.glob({pattern:"*.json",format:"json"});
if (found.entries.length !== 1) throw new Error("unexpected glob");
const read = ws.fs.read({path:found.entries[0].path,format:"json"});
if (JSON.parse(read.content).value !== "old") throw new Error("unexpected JSON read");
ws.fs.edit({path:found.entries[0].path,expected_sha256:read.sha256,edits:[{oldText:"old",newText:"new"}]});
ws.fs.write({path:"blob.txt",content:ws.blob("B")});
return "batch-complete";`
	const blob = "`raw` ${notJavaScript} C:\\work\\file\n\\\\server\\share\n"
	if err := os.WriteFile(filepath.Join(root, "seed.json"), []byte("{\"value\":\"old\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var a *werk.Agent
	var recorded []string
	prompts := 0
	binding := &wsfs.FileWriteSession{
		Root: root, Cwd: root, Authority: wsfs.AuthorityWorkdirWrite,
		Approve: func(ctx context.Context, call wsfs.FileCall) error { return a.ApproveFileCall(ctx, call) },
		Record: func(ctx context.Context, call wsfs.FileCall) error {
			if err := a.RecordFileCall(ctx, call); err != nil {
				return err
			}
			recorded = append(recorded, call.ID)
			return nil
		},
	}
	s := mcp.NewServerWithOptions(mcp.ServerOptions{
		Root: root, Conversation: "werk-blob-batch", ExecCutover: "werk", Harness: "werk", FileWrites: binding,
		Env: []string{
			"WS_CONFIG_HOME=" + t.TempDir(), "WS_CACHE_HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"),
			"HOME=" + t.TempDir(), "WS_MCP_ALLOWED_TOOLS=ferrule,doc,do,fs.glob,fs.read,fs.write,fs.edit",
			"WS_MCP_NO_DASHBOARD=1",
		},
	})
	client := codeModeMCPClient(t, s)
	loginArgs, _ := json.Marshal(map[string]any{"root": root})
	login, err := client.Call(context.Background(), "ferrule", loginArgs)
	if err != nil || login.IsError {
		t.Fatalf("ferrule: %+v %v", login, err)
	}
	_, rest, _ := strings.Cut(login.Text, "session_key: ")
	key, _, _ := strings.Cut(rest, "\n")
	if key == "" {
		t.Fatalf("missing session key: %s", login.Text)
	}
	args, _ := json.Marshal(map[string]any{"session_key": key, "code": script, "blobs": map[string]string{"B": blob}})
	requests := 0
	model := codeModeResponder(func(_ context.Context, req werk.Request) (*werk.Response, error) {
		requests++
		var item map[string]any
		if requests == 1 {
			item = map[string]any{"type": "function_call", "call_id": "blob-batch", "name": "do", "arguments": string(args)}
		} else {
			item = map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "done"}}}
		}
		raw, _ := json.Marshal(item)
		return &werk.Response{ID: fmt.Sprintf("response-%d", requests), Output: []json.RawMessage{raw}}, nil
	})
	commands := make(chan werk.Command, 1)
	commands <- werk.Command{Type: werk.CmdUser, TurnID: "blob-turn", Text: "read and edit JSON, write a raw blob"}
	a, err = werk.New(werk.Config{
		Dir: root, Lead: true, Authority: werk.AuthorityWorkdirWrite, WS: client, Endpoint: model,
		Approve: func(_ context.Context, tool string, preview json.RawMessage) error {
			prompts++
			var got struct{ Script, Tool string }
			if err := json.Unmarshal(preview, &got); err != nil {
				return err
			}
			if tool != "fs.edit" || got.Tool != tool || got.Script != script {
				t.Errorf("approval = %s %s", tool, preview)
			}
			return nil
		},
		Emit: func(line werk.Line) {
			if line.T == werk.LineTurnEnd {
				if line.Reason != werk.ReasonDone {
					t.Errorf("turn end = %+v", line)
				}
				close(commands)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.ServeCommands(context.Background(), commands); err != nil {
		t.Fatal(err)
	}
	if prompts != 1 || requests != 2 || !reflect.DeepEqual(recorded, []string{"blob-batch#3", "blob-batch#4"}) {
		t.Fatalf("prompts=%d requests=%d records=%v transcript=%s", prompts, requests, recorded, a.Transcript())
	}
	for name, want := range map[string]string{"seed.json": "{\"value\":\"new\"}\n", "blob.txt": blob} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", name, data, err, want)
		}
	}
}
