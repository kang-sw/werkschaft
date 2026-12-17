package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDoBlobs(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	payload := "`" + "${x}\r\n한"
	for _, code := range []string{"return ws.blob('K');", "return await ws.local.set('blob-test',ws.blob('K'));"} {
		args := map[string]any{"code": code, "session_key": key, "blobs": map[string]any{"K": payload}}
		r := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
		if responseIsError(r) {
			t.Fatal(doResponseText(r))
		}
		if code == "return ws.blob('K');" && doValue(t, r) != payload {
			t.Fatal(doResponseText(r))
		}
	}
	r := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", map[string]any{"code": "return await ws.todo.list({mode:ws.blob('MODE')});", "session_key": key, "blobs": map[string]any{"MODE": "summary"}}, nil))
	if responseIsError(r) {
		t.Fatal(doResponseText(r))
	}
	for _, raw := range []any{nil, []any{}, "bad", map[string]any{"K": 3}} {
		r := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", map[string]any{"code": "throw new Error('executed');", "session_key": key, "blobs": raw}, nil))
		if !responseIsError(r) || !strings.Contains(doResponseText(r), "blobs") || strings.Contains(doResponseText(r), "executed") {
			t.Fatal(doResponseText(r))
		}
	}
	schema := toolInputSchema("do")["properties"].(map[string]any)
	b := catalogSchemaMap(schema["blobs"])
	if b["type"] != "object" || catalogSchemaMap(b["additionalProperties"])["type"] != "string" {
		t.Fatalf("%v", b)
	}
	if !strings.Contains(codeModeBlobGuidance, "ws.blob") {
		t.Fatal(codeModeBlobGuidance)
	}
}
