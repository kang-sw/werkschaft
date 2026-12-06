package werk_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Bridge the real MCP server's stdio transport to the Werk HTTP client,
// keeping the test independent of a daemon, model provider or external network.
func TestMCPClientCodeModeDefault(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	s := mcp.NewServerWithOptions(mcp.ServerOptions{Root: root, Env: []string{
		"WS_CONFIG_HOME=" + t.TempDir(),
		"WS_CACHE_HOME=" + t.TempDir(),
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		// Include a non-Tier-0 tool so ordinary discovery would fail the list assertion.
		"WS_MCP_ALLOWED_TOOLS=doc,do,git.status",
		"WS_MCP_NO_AGENT=1",
		"WS_MCP_NO_DASHBOARD=1",
	}})
	client := codeModeMCPClient(t, s)
	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if !reflect.DeepEqual(names, []string{"doc", "do"}) {
		t.Fatalf("tools=%v", names)
	}
	for _, call := range []struct{ name, args string }{{"doc", `{}`}, {"do", `{"code":"return 42;"}`}} {
		result, err := client.Call(context.Background(), call.name, json.RawMessage(call.args))
		if err != nil || result.IsError || result.Text == "" {
			t.Fatalf("%s: %+v, %v", call.name, result, err)
		}
		if call.name == "do" && !strings.Contains(result.Text, "42") {
			t.Fatalf("do result: %s", result.Text)
		}
	}
}

func codeModeMCPClient(t *testing.T, s *mcp.Server) *werk.MCP {
	t.Helper()
	t.Cleanup(s.Close)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.ServeStdio(context.Background(), inR, outW); outW.Close() }()
	t.Cleanup(func() {
		inW.Close()
		outR.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	reader := bufio.NewReader(outR)
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if err = json.Unmarshal(raw, &req); err != nil {
			t.Error(err)
			return
		}
		if _, err = inW.Write(append(raw, '\n')); err != nil {
			t.Error(err)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(line)
	}))
	t.Cleanup(srv.Close)
	return &werk.MCP{URL: srv.URL}
}

type codeModeResponder func(context.Context, werk.Request) (*werk.Response, error)

func (respond codeModeResponder) Respond(ctx context.Context, req werk.Request, _ werk.StreamHandler) (*werk.Response, error) {
	return respond(ctx, req)
}

func TestMCPClientDoFileWritesShareWerkApproval(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("refused=%v", refused), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
				t.Fatalf("git init: %s %v", out, err)
			}
			const script = `ws.fs.read({path:"seed",format:"json"});
const results = [];
try { results.push(ws.fs.write({path:"a",content:"one"})); } catch(e) { results.push(String(e)); }
try { results.push(ws.fs.edit({path:"seed",edits:[{oldText:"old",newText:"new"}]})); } catch(e) { results.push(String(e)); }
try { results.push(ws.fs.write({path:"b",content:"two"})); } catch(e) { results.push(String(e)); }
return results;`
			if err := os.WriteFile(filepath.Join(root, "seed"), []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			var a *werk.Agent
			requests, prompts, records := 0, 0, 0
			// ServerOptions snapshots the binding; install closures before
			// construction and bind the agent before any model call.
			binding := &wsfs.FileWriteSession{
				Root: root, Cwd: root, Authority: wsfs.AuthorityWorkdirWrite,
				Approve: func(ctx context.Context, call wsfs.FileCall) error { return a.ApproveFileCall(ctx, call) },
				Record: func(ctx context.Context, call wsfs.FileCall) error {
					records++
					return a.RecordFileCall(ctx, call)
				},
			}
			s := mcp.NewServerWithOptions(mcp.ServerOptions{
				Root: root, Conversation: "werk-batch", ExecCutover: "werk", Harness: "werk", FileWrites: binding,
				Env: []string{
					"WS_CONFIG_HOME=" + t.TempDir(), "WS_CACHE_HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"),
					"HOME=" + t.TempDir(), "WS_MCP_ALLOWED_TOOLS=ferrule,doc,do,fs.read,fs.write,fs.edit",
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
				t.Fatalf("no bootstrap key: %s", login.Text)
			}
			batchArgs, _ := json.Marshal(map[string]any{"session_key": key, "code": script})
			directArgs, _ := json.Marshal(map[string]any{"session_key": key, "path": "direct", "content": "single"})
			model := codeModeResponder(func(_ context.Context, req werk.Request) (*werk.Response, error) {
				requests++
				var item map[string]any
				switch requests {
				case 1:
					item = map[string]any{"type": "function_call", "call_id": "batch", "name": "do", "arguments": string(batchArgs)}
				case 2:
					item = map[string]any{"type": "function_call", "call_id": "direct", "name": "fs_write", "arguments": string(directArgs)}
				case 3:
					item = map[string]any{"type": "message", "role": "assistant",
						"content": []map[string]string{{"type": "output_text", "text": "done"}}}
				default:
					return nil, errors.New("unexpected model request")
				}
				raw, _ := json.Marshal(item)
				return &werk.Response{ID: fmt.Sprintf("response-%d", requests), Output: []json.RawMessage{raw}}, nil
			})
			cmds := make(chan werk.Command, 1)
			cmds <- werk.Command{Type: werk.CmdUser, TurnID: "batch-turn", Text: "write a batch, then a direct file"}
			a, err = werk.New(werk.Config{
				Dir: root, Lead: true, Authority: werk.AuthorityWorkdirWrite, WS: client, Endpoint: model,
				Approve: func(_ context.Context, tool string, preview json.RawMessage) error {
					prompts++
					if tool != "fs.write" {
						t.Errorf("approval tool=%s", tool)
					}
					var fields map[string]any
					if err := json.Unmarshal(preview, &fields); err != nil {
						return err
					}
					if prompts == 1 {
						if fields["script"] != script || fields["tool"] != "fs.write" ||
							!reflect.DeepEqual(fields["arguments"], map[string]any{"path": "a", "content": "one"}) {
							t.Errorf("batch preview=%s", preview)
						}
					} else if !reflect.DeepEqual(fields, map[string]any{"path": "direct", "content": "single", "session_key": key}) {
						t.Errorf("direct preview=%s", preview)
					}
					if refused {
						return errors.New("operator refused")
					}
					return nil
				},
				Emit: func(line werk.Line) {
					if line.T == werk.LineTurnEnd {
						if line.Reason != werk.ReasonDone {
							t.Errorf("turn end=%+v", line)
						}
						close(cmds)
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if err := a.ServeCommands(context.Background(), cmds); err != nil {
				t.Fatal(err)
			}
			if prompts != 2 || requests != 3 || records != map[bool]int{false: 4, true: 0}[refused] {
				t.Fatalf("prompts=%d requests=%d records=%d transcript=%s", prompts, requests, records, a.Transcript())
			}
			for path, want := range map[string]string{"a": "one", "b": "two", "seed": "new", "direct": "single"} {
				data, err := os.ReadFile(filepath.Join(root, path))
				if refused {
					if path == "seed" {
						want = "old"
					} else {
						if !errors.Is(err, os.ErrNotExist) {
							t.Errorf("refused %s=%q %v", path, data, err)
						}
						continue
					}
				}
				if err != nil || string(data) != want {
					t.Errorf("%s=%q %v, want %q", path, data, err, want)
				}
			}
		})
	}
}
