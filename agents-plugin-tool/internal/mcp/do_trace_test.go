package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
)

func TestDoTracePolicy(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	for _, value := range []string{"null", "false", "0", `""`, "[]", "{}", "42"} {
		for _, flag := range []any{nil, false, true} {
			args := map[string]any{"session_key": key, "code": "ws.doc({tool:'do'}); return " + value + ";"}
			if flag != nil {
				args["trace"] = flag
			}
			resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
			text := doResponseText(resp)
			if responseIsError(resp) || strings.Contains(text, "--- trace (") != (flag == true) {
				t.Fatalf("value=%s trace=%v: %s", value, flag, text)
			}
			got, _, _ := strings.Cut(text, "\n\n--- trace (")
			if got != value {
				t.Fatalf("value=%s got=%s", value, got)
			}
			if flag == true && !strings.Contains(text, "L1 doc ok") {
				t.Fatal(text)
			}
		}
	}
	for _, code := range []string{
		"ws.doc({tool:'do'});",
		"ws.doc({tool:'do'}); return undefined;",
		"throw new Error('failure');",
		"ws.missing(); return 1;",
		"try { ws.todo.check({key:'missing-trace-policy',status:'done'}); } catch(e) {} return 1;",
	} {
		text := doResponseText(runDo(t, s, key, code))
		if !strings.Contains(text, "--- trace (") {
			t.Fatalf("%s: %s", code, text)
		}
	}
}

func TestDoTraceSchemaAndDoc(t *testing.T) {
	t.Parallel()

	schema := toolInputSchema("do")
	prop := catalogSchemaMap(schema["properties"].(map[string]any)["trace"])
	if prop["type"] != "boolean" {
		t.Fatalf("trace schema: %#v", prop)
	}
	for _, required := range schemaStringList(schema["required"]) {
		if required == "trace" {
			t.Fatal("trace must be optional")
		}
	}
	for _, tool := range tools() {
		if tool["name"] != "do" {
			continue
		}
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok || !strings.Contains(detail.Signature, "trace?: boolean") {
			t.Fatalf("doc: %+v", detail)
		}
		return
	}
	t.Fatal("do missing from tools/list definitions")
}

func TestDoTraceRetainsConfigWarnings(t *testing.T) {
	t.Parallel()
	s, root, key := newParallelManifestServer(t)
	mustWrite(t, root, ".ws-workflow/config.json", `{"schema_version":1,"overrides":{"acme.limit":"lots"}}`)
	for _, format := range []string{"json", "text"} {
		for _, flag := range []any{nil, false} {
			args := map[string]any{"session_key": key, "code": "ws.config.get({key:'acme.limit',format:'" + format + "'}); return 1;"}
			if flag != nil {
				args["trace"] = flag
			}
			resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
			text := doResponseText(resp)
			if responseIsError(resp) || !strings.HasPrefix(text, "1\n\n--- trace (1 calls,") || !strings.Contains(text, "using the declared default") || !strings.Contains(text, "lots") {
				t.Fatalf("format=%s trace=%v: %s", format, flag, text)
			}
		}
	}
}

func TestDoWarningSummary(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		text string
		want bool
	}{
		{`{"mode":"resolved-v1","results":[{"warnings":["row fallback"]}]}`, true},
		{`{"results":[{"warnings":["user data"]}]}`, false},
		{`{"warnings":["fallback"],"value":1}`, true},
		{`{"warning":"fallback"}`, true},
		{`{"diagnostics":[{"message":"fallback"}]}`, true},
		{"ordinary output\nWarning: fallback", true},
		{strings.Repeat("ordinary", 100) + "\nwarning: fallback", true},
		{`{"warnings":[],"warning":"","diagnostics":null}`, false},
		{`{"value":{"warning":"user data"}}`, false},
		{`{"value":"Warning: user data"}`, false},
		{"ordinary warning: user data", false},
	} {
		if got := doWarningSummary(response{}, tc.text); (got != "") != tc.want {
			t.Fatalf("%s: %q", tc.text, got)
		}
	}
	resp := response{Result: map[string]any{"structuredContent": map[string]any{"warnings": []string{"structured warning"}}}}
	if got := doWarningSummary(resp, "ordinary"); !strings.Contains(got, "structured warning") {
		t.Fatal(got)
	}
}

func TestDoTraceRetainsBulkTextConfigWarnings(t *testing.T) {
	t.Parallel()
	s, root, key := newParallelManifestServer(t)
	mustWrite(t, root, ".ws-workflow/config.json", `{"schema_version":1,"overrides":{"acme.limit":"lots"}}`)
	for _, flag := range []any{nil, false} {
		args := map[string]any{"session_key": key, "code": "ws.config.get({keys:['acme.limit'],format:'text'}); return 1;"}
		if flag != nil {
			args["trace"] = flag
		}
		resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
		text := doResponseText(resp)
		if responseIsError(resp) || !strings.HasPrefix(text, "1\n\n--- trace (1 calls,") || !strings.Contains(text, "using the declared default") || !strings.Contains(text, "lots") {
			t.Fatalf("trace=%v: %s", flag, text)
		}
	}
	if got := doWarningSummary(response{}, "acme.limit: 3 [scope:builtin] warning: ordinary user data"); got != "" {
		t.Fatalf("unrelated payload classified: %s", got)
	}
}

// Exercise the host diagnostic boundary with the actual carrier formats, then
// discard the result just as an orchestration script can.
func TestDoTraceDiagnosticCarriers(t *testing.T) {
	t.Parallel()

	for _, payload := range []string{
		`{"delivered":["ok"],"failed":[{"to":"missing","error":"no recipient"}]}`,
		`{"sync":{"wikiWarnings":["wiki unavailable"]}}`,
		"committed\nwarnings:\n  - unmatched follow-up\n  - another warning",
		"routed\nWarnings:\n  - route fallback",
		"compacted\nsummary warnings: summary unavailable",
	} {
		for _, structured := range []bool{false, true} {
			if structured && !strings.HasPrefix(payload, "{") {
				continue
			}
			resp, body := response{}, payload
			if structured {
				var value any
				if err := json.Unmarshal([]byte(payload), &value); err != nil {
					t.Fatal(err)
				}
				resp.Result = map[string]any{"structuredContent": value}
				body = "ordinary output"
			}
			warning := doWarningSummary(resp, body)
			if warning == "" {
				t.Fatalf("lost diagnostics: %s", payload)
			}
			for _, trace := range []bool{false, true} {
				result := wsdo.Run(context.Background(), wsdo.RunOptions{
					Code: "ws.carrier(); return 1;", Trace: trace, ToolPaths: []string{"carrier"},
					Invoke: func(context.Context, wsdo.CallRequest) wsdo.CallResult {
						return wsdo.CallResult{Value: body, Summary: warning, HasWarning: warning != ""}
					},
				})
				if result.Err != nil || !strings.Contains(result.Formatted, "--- trace (") {
					t.Fatalf("lost trace: %+v", result)
				}
			}
		}
	}
	for _, payload := range []string{
		`{"failed":[],"sync":{"wikiWarnings":[]}}`,
		`{"value":{"failed":["ordinary user data"],"sync":{"wikiWarnings":["user data"]}}}`,
		"warnings:", "Warnings:\n- none\n\nAgenda:\n- ordinary", "Warnings:\nordinary text\n - unrelated bullet", "summary warnings:",
	} {
		if got := doWarningSummary(response{}, payload); got != "" {
			t.Fatalf("false warning %q: %s", payload, got)
		}
	}
}

func TestDoTraceRetainsMailboxPartialFailure(t *testing.T) {
	f := newFanOutFixture(t)
	breakWorktreeScope(t, f.root)
	for _, format := range []string{"", "json", "text"} {
		for _, flag := range []any{nil, false} {
			formatArg := ""
			if format != "" {
				formatArg = fmt.Sprintf(",format:%q", format)
			}
			args := map[string]any{"session_key": f.workerKey,
				"code": fmt.Sprintf("ws.mailbox.send({to:[%q,'alice@worktree'],content:'partial'%s}); return 'sent';", f.daveAddr, formatArg)}
			if flag != nil {
				args["trace"] = flag
			}
			resp := f.sender.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
			text := doResponseText(resp)
			if responseIsError(resp) || !strings.Contains(text, "--- trace (") || !strings.Contains(text, "alice@worktree") {
				t.Fatalf("format=%q trace=%v: %s", format, flag, text)
			}
		}
	}
}
