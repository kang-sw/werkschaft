package werk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func imageToolOutput(t *testing.T, input []json.RawMessage) json.RawMessage {
	t.Helper()
	for _, raw := range input {
		var item struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "function_call_output" && item.CallID == "image-call" {
			return item.Output
		}
	}
	t.Errorf("missing image tool output: %s", input)
	return nil
}

func assertImageWire(t *testing.T, raw json.RawMessage, data string) {
	t.Helper()
	var parts []map[string]string
	if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 2 {
		t.Errorf("expected text + image parts: %s (%v)", raw, err)
		return
	}
	if parts[0]["type"] != "input_text" || parts[0]["text"] != "image metadata" || parts[1]["type"] != "input_image" || parts[1]["image_url"] != "data:image/png;base64,"+data {
		t.Errorf("wrong Responses image content: %s", raw)
	}
}

func TestToolImagesResponsesDurableTransport(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider wscred.ProviderID
		dialect  string
		model    string
		data     string
		fallback string
		reject   int
	}{
		{"openai", wscred.ProviderOpenAI, "", "gpt-5", toolImageData, "", 0},
		{"openrouter", wscred.ProviderOpenRouter, "", "openai/gpt-5", toolImageData, "", 0},
		{"ollama", "local/desk", "ollama", "vision", toolImageData, "this model route does not accept image tool results", 0},
		{"vllm", "local/desk", "vllm", "vision", toolImageData, "this model route does not accept image tool results", 0},
		{"provider-limit", wscred.ProviderOpenRouter, "", "anthropic/claude", strings.Repeat("eHl6", 1_250_001), "5000000 encoded bytes", 0},
		{"rejected-image", wscred.ProviderOpenAI, "", "gpt-5", toolImageData, "", 400},
		{"generic-413", wscred.ProviderOpenAI, "", "gpt-5", toolImageData, "", 413},
		{"empty-413", wscred.ProviderOpenAI, "", "gpt-5", toolImageData, "", 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Use the same fake MCP handshake and Responses SSE helpers as the
			// transport tests. The entire durable turn runs synchronously.
			var toolCalls atomic.Int32
			rpc := &rpcServer{t: t, onCall: func(w http.ResponseWriter, _ json.RawMessage) {
				toolCalls.Add(1)
				result := map[string]any{"content": []map[string]string{
					{"type": "text", "text": "image metadata"},
					{"type": "image", "mimeType": "image/png", "data": tc.data},
				}}
				raw, _ := json.Marshal(result)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, raw)
			}}
			mcpServer := httptest.NewServer(http.HandlerFunc(rpc.handler))
			defer mcpServer.Close()
			var requests atomic.Int32
			var a *Agent
			client := serve(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Input []json.RawMessage `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					http.Error(w, "bad test request", 400)
					return
				}
				n := requests.Add(1)
				if n == 3 && tc.reject != 0 {
					assertToolImagesReleased(t, a)
				}
				if n == 1 {
					streamOK(w, sse(ev("response.completed", `{"response":{"id":"tool-response","output":[`+callOf("image-call", "exec_shell", `{}`)+`]}}`)))
					return
				}
				output := imageToolOutput(t, req.Input)
				if n == 2 && tc.fallback == "" {
					assertImageWire(t, output, tc.data)
					if tc.reject != 0 {
						w.WriteHeader(tc.reject)
						// Deliberately echo the payload: it must not enter any
						// log, notice, or fallback along with the provider error.
						if tc.reject == 400 {
							fmt.Fprintf(w, `{"error":{"code":"invalid_request_error","message":"unsupported image: %s"}}`, tc.data)
						} else if tc.name == "generic-413" {
							io.WriteString(w, "request too large")
						}
						return
					}
				} else {
					var text string
					if err := json.Unmarshal(output, &text); err != nil || strings.Contains(text, tc.data) || strings.Contains(text, "data:image/") {
						t.Errorf("history/fallback contains an image: %s", output)
					}
					want := tc.fallback
					if tc.reject != 0 {
						want = "HTTP 400, invalid_request_error"
						if tc.reject == 413 {
							want = "HTTP 413, invalid image content"
						}
					} else if want == "" {
						want = "not retained in history"
					}
					if !strings.Contains(text, want) {
						t.Errorf("fallback %q missing from %q", want, text)
					}
				}
				streamOK(w, sse(ev("response.completed", `{"response":{"id":"answer","output":[`+msgItem("done")+`]}}`)))
			})
			client.Provider, client.Dialect = tc.provider, tc.dialect
			dir, session := t.TempDir(), NewSessionID()
			var lines []Line
			a, err := New(Config{
				Dir: dir, Session: session, Authority: AuthorityFull, Model: tc.model,
				Endpoint: client, WS: &MCP{URL: mcpServer.URL, Token: "fixture"}, Out: io.Discard,
				Emit: func(line Line) { lines = append(lines, line) },
				TransformInput: func(_ context.Context, projection RequestProjection) ([]json.RawMessage, error) {
					for _, raw := range projection.Input {
						if strings.Contains(string(raw), tc.data) {
							t.Error("request projection hook received base64")
						}
					}
					return projection.Input, nil
				},
				BeforeAppend: func(raw json.RawMessage) error {
					if strings.Contains(string(raw), tc.data) {
						t.Error("journal writer received base64")
					}
					return nil
				},
			})
			must(t, err)
			t.Cleanup(func() { _ = a.Close() })
			ctx := context.Background()
			must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "image-turn", Text: "inspect"}))
			if a.lastReason != ReasonDone || len(a.toolImages) != 0 {
				t.Fatalf("turn did not complete/release images: %s", a.lastReason)
			}
			assertToolImagesReleased(t, a)
			// A later request uses only placeholders, even when the image was
			// accepted and the preceding response completed successfully.
			must(t, a.runDurableTurn(ctx, ctx, Command{TurnID: "next-turn", Text: "continue"}))
			wantRequests := int32(3)
			if tc.reject != 0 {
				wantRequests++
			}
			if requests.Load() != wantRequests {
				t.Fatalf("requests=%d, want %d (one image fallback retry)", requests.Load(), wantRequests)
			}
			if toolCalls.Load() != 1 {
				t.Fatalf("image fallback repeated the tool: calls=%d", toolCalls.Load())
			}
			wire, err := json.Marshal(lines)
			must(t, err)
			if strings.Contains(string(wire), tc.data) {
				t.Fatal("line transcript retained image or echoed provider error")
			}
			must(t, a.Close())
			must(t, filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				raw, err := os.ReadFile(path)
				if strings.Contains(string(raw), tc.data) {
					t.Errorf("image payload retained on disk: %s", path)
				}
				return err
			}))
			store, items, err := OpenStore(dir, session, nil)
			must(t, err)
			defer store.Close()
			var history string
			must(t, json.Unmarshal(imageToolOutput(t, items), &history))
			img := ToolImage{MIMEType: "image/png", Data: tc.data}
			if !strings.Contains(history, img.placeholder()) {
				t.Fatalf("journal lacks placeholder: %s", history)
			}
			var archive compactArchive
			_, _, err = store.replayCompaction(&archive)
			must(t, err)
			if strings.Contains(archive.transcript("journal").Stream(100), tc.data) {
				t.Fatal("compaction replay retained image base64")
			}
		})
	}
}
