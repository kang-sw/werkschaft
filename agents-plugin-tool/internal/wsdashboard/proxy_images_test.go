package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// imageResultProxy supplies MCP results independently of the tool dispatcher:
// these tests pin transport preservation, including frames above 64 KiB.
type imageResultProxy struct{ result map[string]any }

func (h *imageResultProxy) Accept(ProxyHello) (ProxySession, error) { return h, nil }
func (h *imageResultProxy) Drain(context.Context) bool              { return true }
func (h *imageResultProxy) Serve(_ context.Context, stream io.ReadWriteCloser) {
	r := bufio.NewReader(stream)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(line, &request) != nil || len(request.ID) == 0 {
			continue
		}
		var result any = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "serverInfo": map[string]string{"name": "image-fixture", "version": "1"}}
		if request.Method == "tools/call" {
			result = h.result
		}
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		if err != nil {
			return
		}
		if _, err := stream.Write(append(raw, '\n')); err != nil {
			return
		}
	}
}

func TestProxyImageContentRoundtrip(t *testing.T) {
	// Non-text bytes catch accidental UTF-8 conversion, and distinct images
	// catch reordering. The first base64 image exceeds a Scanner's default cap.
	images := [][]byte{bytes.Repeat([]byte{0, 255, 128, 13, 10, 34, 92}, 10000), {137, 80, 78, 71, 0, 255}}
	block0 := map[string]any{
		"type": "text", "text": "{\"result\":\"capture ✓\",\"trace\":[\"studio.capture\"],\"steps\":1}\n",
		"annotations": map[string]any{"audience": []any{"assistant"}, "priority": float64(1)},
		"_meta":       map[string]any{"capture": map[string]any{"view": "front", "sequence": float64(7)}},
	}
	for _, transport := range []string{"http", "stdio"} {
		for _, failed := range []bool{false, true} {
			name := "success"
			if failed {
				name = "tool_error"
			}
			t.Run(transport+"/"+name, func(t *testing.T) {
				blocks := []any{block0}
				for _, data := range images {
					blocks = append(blocks, map[string]any{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(data)})
				}
				want := map[string]any{"content": blocks, "isError": failed, "_meta": map[string]any{"request": "capture-7"}}
				h, agents := &imageResultProxy{result: want}, &tokenAgents{}
				d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Version: "1.2.3", Proxy: h, Agents: agents, Harnesses: testHarnessTraits()})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(d.Close)
				const call = `{"jsonrpc":"2.0","id":"capture-7","method":"tools/call","params":{"name":"do","arguments":{"code":"return await ws.studio.capture({});"}}}`
				var body []byte
				if transport == "http" {
					agents.issue("image-token", httpTestHello("claude"))
					ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 10*time.Second))
					defer cancel()
					if status, body, _ := mcpPost(t, ctx, d, http.MethodPost, "image-token", initializeBody); status != http.StatusOK {
						t.Fatalf("initialize: %d %s", status, body)
					}
					status, response, _ := mcpPost(t, ctx, d, http.MethodPost, "image-token", call)
					if status != http.StatusOK {
						t.Fatalf("tools/call: %d %s", status, response)
					}
					body = []byte(response)
				} else {
					conn, reader, status := proxyUpgrade(t, d, d.Endpoint().Token)
					if !strings.Contains(status, "101") {
						t.Fatalf("upgrade: %s", status)
					}
					if err := conn.SetDeadline(wstestutil.Deadline(t, 10*time.Second)); err != nil {
						t.Fatal(err)
					}
					if accept := sendHello(t, conn, reader, testHello(nil)); !accept.OK {
						t.Fatalf("hello: %+v", accept)
					}
					for _, request := range []string{initializeBody, call} {
						if _, err := io.WriteString(conn, request+"\n"); err != nil {
							t.Fatal(err)
						}
						body, err = reader.ReadBytes('\n')
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				var got struct {
					ID     string          `json:"id"`
					Result map[string]any  `json:"result"`
					Error  json.RawMessage `json:"error"`
				}
				if err := json.Unmarshal(body, &got); err != nil {
					t.Fatal(err)
				}
				if got.ID != "capture-7" || len(got.Error) != 0 {
					t.Fatalf("response id=%q error=%s", got.ID, got.Error)
				}
				content, ok := got.Result["content"].([]any)
				if !ok || len(content) != 3 {
					t.Fatalf("content shape: %T (%d blocks)", got.Result["content"], len(content))
				}
				if !reflect.DeepEqual(content[0], block0) {
					t.Fatalf("block0 changed: %#v", content[0])
				}
				for i, wantBytes := range images {
					image, ok := content[i+1].(map[string]any)
					if !ok || image["type"] != "image" || image["mimeType"] != "image/png" {
						t.Fatalf("image %d shape: %#v", i, content[i+1])
					}
					data, _ := image["data"].(string)
					decoded, err := base64.StdEncoding.DecodeString(data)
					if err != nil || !bytes.Equal(decoded, wantBytes) {
						t.Fatalf("image %d bytes changed: decoded=%d want=%d err=%v", i, len(decoded), len(wantBytes), err)
					}
				}
				if !reflect.DeepEqual(got.Result, want) {
					t.Fatal("result metadata or encoded image content changed")
				}
			})
		}
	}
}
