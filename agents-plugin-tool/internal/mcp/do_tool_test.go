package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func doTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	initGit(t, root)
	s := newCallTestServer(root)
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, key
}

func runDo(t *testing.T, s *Server, key, code string) response {
	t.Helper()
	args := map[string]any{"code": code}
	if key != "" {
		args["session_key"] = key
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
}

func doValue(t *testing.T, resp response) any {
	t.Helper()
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	text, _, _ := strings.Cut(doResponseText(resp), "\n\n--- trace (")
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err, text)
	}
	return value
}

func TestDoAutoInjectJSONFormatParity(t *testing.T) {
	count := 0
	for _, meta := range AllToolCatalogMetadata() {
		if meta.Tier == ToolTierCore && meta.HasFormatParam {
			count++
			// Referenced-file reads return text or image content unless JSON is explicit.
			if meta.Name == whiteboardReadReferencedTool {
				if meta.ReturnType != "string" || shouldAutoInjectJSONFormat(meta.Name) {
					t.Errorf("referenced-file format parity changed: %+v", meta)
				}
				continue
			}
			if meta.ReturnType == "" || meta.ReturnType == "string" || !shouldAutoInjectJSONFormat(meta.Name) {
				t.Errorf("format/return mismatch: %+v", meta)
			}
		}
	}
	// compact no longer advertises format (zero-arg lever) but keeps it as a
	// hidden alias, so Code Mode still receives its JSON result object.
	if count != 29 || shouldAutoInjectJSONFormat("doc") || shouldAutoInjectJSONFormat("do") || shouldAutoInjectJSONFormat("missing") {
		t.Fatalf("core format count=%d or string-return parity changed", count)
	}
	if !shouldAutoInjectJSONFormat("compact") {
		t.Fatal("compact must keep JSON auto-injection through its hidden format alias")
	}
}

func TestDoMultiStepAndFormat(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			s, key := doTestServer(t)
			t.Setenv(envNamespace, namespace)
			resp := runDo(t, s, key, `const a = await ws.git.status();
const b = ws.git.status({format:"text"});
const c = ws.doc({tool:"git.status"});
const d = ws.doc({tool:"git.status",format:"json"});
const e = ws.doc({tool:"git.status",format:"text"});
return [typeof a, typeof b, typeof c, typeof d, typeof e, d.canonical_name];`)
			if got := fmt.Sprint(doValue(t, resp)); got != "[object string string object string git.status]" {
				t.Fatal(got)
			}
			if text := doResponseText(resp); strings.Contains(text, "--- trace (") {
				t.Fatal(text)
			}
			if text := doResponseText(runDo(t, s, key, `ws.doc({tool:"doc"});`)); !strings.HasPrefix(text, "(ok)\n\n--- trace (1 calls,") {
				t.Fatal(text)
			}
			// A three-segment tool is bound just like the one/two-segment tools;
			// the host policy (rather than a missing JS namespace) refuses it.
			resp = runDo(t, s, key, `ws.ext.chat.search({query:"test"});`)
			if !responseIsError(resp) || strings.Contains(doResponseText(resp), "unknown tool") || !strings.Contains(doResponseText(resp), "L1") {
				t.Fatal(doResponseText(resp))
			}
		})
	}
}

// A full-mode diff of a large file used to return a result whose JSON
// encoding exceeded ws/do's 49152-byte formatted-response limit; the
// byte-sliced reply was unparseable. The tool surface now caps the output
// before encoding and reports the bound additively.
func TestDoGitDiffLargeOutputStaysValidJSON(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	initGit(t, root)
	s := newCallTestServer(root)
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	// Stage a first version, then rewrite it: the unstaged diff (index vs
	// worktree) exceeds 64 KiB of dense-but-realistic content - quotes,
	// backslashes and line breaks throughout.
	var before, after strings.Builder
	for i := 0; i < 900; i++ {
		fmt.Fprintf(&before, "const value_%04d = \"payload %04d with \\\"quoted\\\" words and a backslash \\\\ end\";\n", i, i)
		fmt.Fprintf(&after, "const value_%04d = \"revised payload %04d with \\\"quoted\\\" words and a backslash \\\\ end\";\n", i, i)
	}
	mustWrite(t, root, "big.txt", before.String())
	runGit(t, root, "add", "big.txt")
	mustWrite(t, root, "big.txt", after.String())

	resp := runDo(t, s, key, `const r = ws.git.diff({mode:"full", paths:["big.txt"]});
return r;`)
	// doValue fails when the formatted reply is not complete JSON: the
	// regression this test pins is a byte-sliced result.
	value, ok := doValue(t, resp).(map[string]any)
	if !ok {
		t.Fatalf("git.diff result = %T, want object", doValue(t, resp))
	}
	if value["truncated"] != true {
		t.Errorf("truncated = %v, want true", value["truncated"])
	}
	if outputBytes, ok := value["output_bytes"].(float64); !ok || outputBytes <= 32768 {
		t.Errorf("output_bytes = %v, want > 32768", value["output_bytes"])
	}
	output, ok := value["output"].(string)
	if !ok || len(output) > 32768 {
		t.Errorf("output = %T of %d bytes, want a string of at most 32768 bytes", value["output"], len(output))
	}
	if !strings.Contains(output, "... [truncated: showing ") {
		t.Error("output lacks the truncation notice")
	}

	// The text branch of the handler is bounded the same way.
	parts, ok := doValue(t, runDo(t, s, key, `const t = ws.git.diff({mode:"full", format:"text", paths:["big.txt"]});
return [typeof t, t.length, t.includes("[truncated:")];`)).([]any)
	if !ok || len(parts) != 3 || parts[0] != "string" || parts[2] != true {
		t.Fatalf("text diff = %v, want [string, length, true]", parts)
	}
	if length, ok := parts[1].(float64); !ok || length > 32768 {
		t.Fatalf("text diff length = %v, want at most 32768", parts[1])
	}
}

// Review finding on 74ab6149: the raw 32 KiB cap alone does not bound the
// ws/do response, because JSON escaping inflates quotes, backslashes and
// control bytes (a control byte alone encodes to six bytes). A dense-escape
// diff must shrink further so the complete JSON result stays parseable well
// under the 49152-byte slice point.
func TestDoGitDiffDenseEscapeOutputStaysUnderResponseLimit(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	initGit(t, root)
	s := newCallTestServer(root)
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	// Dense escape payload: quotes, backslashes and raw control bytes on
	// every line of an unstaged diff well past 64 KiB.
	var before, after strings.Builder
	for i := 0; i < 300; i++ {
		payload := strings.Repeat("\"q\" \\ \x01\x02\x03 ", 12)
		fmt.Fprintf(&before, "line_%04d = %s tail\n", i, payload)
		fmt.Fprintf(&after, "line_%04d = %s tail!\n", i, payload)
	}
	mustWrite(t, root, "dense.txt", before.String())
	runGit(t, root, "add", "dense.txt")
	mustWrite(t, root, "dense.txt", after.String())
	original := runGitOutput(t, root, "diff", "--", "dense.txt")
	if len(original) <= 65536 {
		t.Fatalf("fixture diff is only %d bytes; want over 64 KiB", len(original))
	}

	resp := runDo(t, s, key, `const r = ws.git.diff({mode:"full", paths:["dense.txt"]});
return r;`)
	// The JSON portion of the reply must be complete - a byte-sliced result
	// fails to parse - and stay under the 49152-byte slice budget; the trace
	// tail is appended after the budgeted result by design.
	text, _, _ := strings.Cut(doResponseText(resp), "\n\n--- trace (")
	if len(text) >= 49152 {
		t.Fatalf("JSON result is %d bytes; want under the 49152 budget", len(text))
	}
	value, ok := doValue(t, resp).(map[string]any)
	if !ok {
		t.Fatalf("git.diff result = %T, want object", doValue(t, resp))
	}
	if value["truncated"] != true {
		t.Errorf("truncated = %v, want true", value["truncated"])
	}
	if outputBytes, ok := value["output_bytes"].(float64); !ok || int(outputBytes) != len(original) {
		t.Errorf("output_bytes = %v, want the original %d", value["output_bytes"], len(original))
	}
	if output, ok := value["output"].(string); !ok || !strings.Contains(output, "... [truncated: showing ") {
		t.Errorf("output = %T, want a string carrying the truncation notice", value["output"])
	}
}

// Re-review finding on f30cd50c: ws/do JSON-encodes every returned value,
// including the bare string the format="text" branch serves, then slices
// the formatted response at 49152 bytes. A dense-escape text diff fits the
// 32 KiB raw cap but expands past the slice point when encoded; the reply
// must still arrive as one complete JSON string carrying the notice.
func TestDoGitDiffDenseEscapeTextOutputStaysUnderResponseLimit(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	initGit(t, root)
	s := newCallTestServer(root)
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	// Same dense escape family as the JSON test: quotes, backslashes and
	// raw control bytes on every line of an unstaged diff past 64 KiB.
	var before, after strings.Builder
	for i := 0; i < 300; i++ {
		payload := strings.Repeat("\"q\" \\ \x01\x02\x03 ", 12)
		fmt.Fprintf(&before, "line_%04d = %s tail\n", i, payload)
		fmt.Fprintf(&after, "line_%04d = %s tail!\n", i, payload)
	}
	mustWrite(t, root, "dense.txt", before.String())
	runGit(t, root, "add", "dense.txt")
	mustWrite(t, root, "dense.txt", after.String())
	original := runGitOutput(t, root, "diff", "--", "dense.txt")
	if len(original) <= 65536 {
		t.Fatalf("fixture diff is only %d bytes; want over 64 KiB", len(original))
	}

	resp := runDo(t, s, key, `return ws.git.diff({mode:"full", format:"text", paths:["dense.txt"]});`)
	// doValue fails when the formatted reply is not complete JSON: a sliced
	// escape sequence is exactly the failure this test pins.
	text, _, _ := strings.Cut(doResponseText(resp), "\n\n--- trace (")
	if len(text) >= 49152 {
		t.Fatalf("text response is %d bytes; want under the 49152 budget", len(text))
	}
	value, ok := doValue(t, resp).(string)
	if !ok {
		t.Fatalf("format=text result = %T, want string", doValue(t, resp))
	}
	if len(value) >= 40960 {
		t.Errorf("text output is %d raw bytes; want the encoded bound to shrink it well under 40960", len(value))
	}
	if !strings.Contains(value, "... [truncated: showing ") {
		t.Error("text output lacks the truncation notice")
	}
}

func TestDoStaticFailureHasZeroSideEffects(t *testing.T) {
	s, key := doTestServer(t)
	var mutations atomic.Int32
	old := testPanicHook
	testPanicHook = func(name string) {
		if name == "agenda.set" {
			mutations.Add(1)
		}
	}
	t.Cleanup(func() { testPanicHook = old })
	cases := []struct{ code, want string }{
		{`const = ;`, "unexpected token"},
		{`eval("1")`, "forbidden"},
		{`ws.nonexistent({})`, "unknown tool"},
		{`ws.do({code:"return 1"})`, "recursive"},
		{`ws.call({})`, "recursive"},
		{`ws.todo.add({})`, "missing required"},
		{`ws.worktree.acquire({base:"HEAD"})`, "profile"},
		{`ws.doc({not_declared:true})`, "unknown argument"},
		{`ws.tickets.query({spec_stem:"x"})`, "ticket_stem"},
		{`ws.worktree.acquire({sparse_paths:[],base:"HEAD"})`, "use profile"},
		{`ws.ferrule({relogin_session_key:"x"})`, "adapter-only"},
		{`ws.ferrule({harness_session:"x"})`, "adapter-only"},
		{`ws.ferrule({harness_cwd:"x"})`, "adapter-only"},
		{`ws.doc({tool:42})`, "expected string"},
		{`ws.doc({tier:1.5})`, "expected integer"},
		{`ws.doc({tier:9})`, "enum"},
		{`ws.git.diff({paths:[1]})`, "expected string"},
		{`ws.git.log({include_body:"yes"})`, "expected boolean"},
		{`ws.doc(null)`, "object"},
		{`ws.doc("x")`, "object"},
		{`ws.doc({}, {})`, "argument"},
		{`ws.doc({...{},tool:42})`, "expected string"},
		{`ws.doc({...{},not_declared:true})`, "unknown argument"},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			resp := runDo(t, s, key, "ws.agenda.set({key:'sentinel',value:{x:1}});\n\n"+tc.code)
			text := doResponseText(resp)
			if !responseIsError(resp) || !strings.Contains(strings.ToLower(text), tc.want) {
				t.Fatalf("want %q: %s", tc.want, text)
			}
			if mutations.Load() != 0 {
				t.Fatal("L1 executed before static failure")
			}
		})
	}
	// Omitted and unresolved required keys are checked even with no outer key.
	for _, code := range []string{`ws.git.status()`, `ws.git.status({})`, `ws.git.status({session_key:""})`} {
		resp := runDo(t, s, "", fmt.Sprintf("ws.agenda.set({session_key:%q,key:'sentinel',value:{x:1}});\n\n", key)+code)
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "missing required: session_key") {
			t.Fatal(doResponseText(resp))
		}
		if mutations.Load() != 0 {
			t.Fatal("L1 executed before missing session key was refused")
		}
	}
	// Open-root schemas admit extensions; only the unrelated missing field
	// below may refuse the script before the open-root handler would execute.
	resp := runDo(t, s, key, `ws.route.resolve_implement({future_field:1}); ws.todo.add({});`)
	if text := doResponseText(resp); strings.Contains(text, "unknown argument: future_field") || !strings.Contains(text, "todo.add") {
		t.Fatal(text)
	}
	if resp := runDo(t, s, key, `ws.agenda.set({key:"sentinel",value:{x:1}});`); responseIsError(resp) || mutations.Load() != 1 {
		t.Fatal("valid L1 control did not execute", doResponseText(resp))
	}
}

func TestDoDeclarationSchemaSize(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, tool := range tools() {
			if tool["name"] != "do" {
				continue
			}
			raw, err := json.Marshal(publicToolDefinition(tool, "do", namespace))
			if err != nil || len(raw) > 900 {
				t.Fatalf("%s do schema: %d bytes: %v", namespace, len(raw), err)
			}
			t.Logf("%s do schema: %d bytes (cap %d)", namespace, len(raw), toolSchemaByteCap)
		}
	}
}

func TestDoStrictDynamicArguments(t *testing.T) {
	s, key := doTestServer(t)
	for _, tc := range []struct{ tool, args, want string }{
		{"todo.add", `{}`, "missing required"},
		{"doc", `{unknown:true}`, "unknown argument"},
		{"doc", `{tool:42}`, "expected string"},
		{"doc", `{tier:7}`, "enum"},
		{"tickets.query", `{spec_stem:"x"}`, "ticket_stem"},
		{"worktree.acquire", `{base:"HEAD"}`, "profile"},
		{"ferrule", `{harness_session:"x"}`, "adapter-only"},
	} {
		t.Run(tc.tool+tc.args, func(t *testing.T) {
			resp := runDo(t, s, key, "const args="+tc.args+"; ws."+tc.tool+"(args);")
			text := doResponseText(resp)
			if !responseIsError(resp) || !strings.Contains(text, tc.want) || !strings.Contains(text, "trace (1 calls,") {
				t.Fatal(text)
			}
		})
	}
	resp := runDo(t, s, "", `const args={}; ws.git.status(args);`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "missing required: session_key") || !strings.Contains(doResponseText(resp), "trace (1 calls,") {
		t.Fatal(doResponseText(resp))
	}
}

func TestDoMissingOuterSessionKeyGuidance(t *testing.T) {
	s, key := doTestServer(t)
	cases := []struct {
		name, outerKey, code, want string
		wantGuidance               bool
	}{
		{
			name:         "absent outer key/static nested schema refusal",
			code:         `ws.git.status();`,
			want:         "git.status: invalid arguments; the tool did not run.",
			wantGuidance: true,
		},
		{
			name:         "absent outer key/dynamic nested schema refusal",
			code:         `const args={}; ws.git.status(args);`,
			want:         "git.status: invalid arguments; the tool did not run.",
			wantGuidance: true,
		},
		{
			name:     "outer key is injected",
			outerKey: key,
			code:     `return ws.git.status();`,
		},
		{
			name: "explicit nested key",
			code: fmt.Sprintf(`return ws.git.status({session_key:%q});`, key),
		},
		{
			name: "unrelated error",
			code: `ws.doc({tool:42});`,
			want: "doc: invalid arguments; the tool did not run.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := runDo(t, s, tc.outerKey, tc.code)
			text := doResponseText(resp)
			if tc.want == "" {
				if responseIsError(resp) {
					t.Fatal(text)
				}
			} else if !responseIsError(resp) || !strings.Contains(text, tc.want) {
				t.Fatalf("want %q: %s", tc.want, text)
			}
			gotGuidance := strings.Contains(text, "Pass caller session_key on the outer ws/do call.")
			if gotGuidance != tc.wantGuidance {
				t.Fatalf("guidance=%t, want %t: %s", gotGuidance, tc.wantGuidance, text)
			}
		})
	}
}

func TestDoOuterSessionKeyGuidanceBoundaries(t *testing.T) {
	const guidance = "Pass caller session_key on the outer ws/do call."
	cases := []struct {
		name, text string
		want       string
	}{
		{
			name: "successful text containing phrase",
			text: "successful text: missing required: session_key",
			want: "successful text: missing required: session_key",
		},
		{
			name: "successful JSON containing phrase",
			text: `{"message":"missing required: session_key"}`,
			want: `{"message":"missing required: session_key"}`,
		},
		{
			name: "arbitrary error containing phrase",
			text: "git.status: permission denied\nmissing required: session_key",
			want: "git.status: permission denied\nmissing required: session_key",
		},
		{
			name: "field prefix does not match",
			text: "git.status: invalid arguments; the tool did not run.\nmissing required: session_key_extra",
			want: "git.status: invalid arguments; the tool did not run.\nmissing required: session_key_extra",
		},
		{
			name: "multiple missing keys with session first",
			text: "git.status: invalid arguments; the tool did not run.\nmissing required: session_key, title",
			want: "git.status: invalid arguments; the tool did not run.\nmissing required: session_key, title\n" + guidance,
		},
		{
			name: "multiple missing keys with session last",
			text: "git.status: invalid arguments; the tool did not run.\nmissing required: title, session_key",
			want: "git.status: invalid arguments; the tool did not run.\nmissing required: title, session_key\n" + guidance,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := doOuterSessionKeyGuidance(tc.text, ""); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	refusal := "git.status: invalid arguments; the tool did not run.\nmissing required: title, session_key"
	if got := doOuterSessionKeyGuidance(refusal, "outer"); got != refusal {
		t.Fatalf("outer key changed refusal: %q", got)
	}
}

func TestDoStrictSchemaTypesAndExceptions(t *testing.T) {
	s, key := doTestServer(t)
	_ = s
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"exec.shell", map[string]any{"session_key": key, "cmd": "x", "command": "x"}, "mixed argument forms"},
		{"exec.shell", map[string]any{"session_key": key}, "missing required: cmd"},
		{"exec.shell", map[string]any{"session_key": key, "working_dir": "/"}, "missing required: command"},
		{"whiteboard.update", map[string]any{"session_key": key, "payload": map[string]any{}}, "use commands"},
		{"route.resolve_implement", map[string]any{"session_key": key, "extra": true}, ""},
		{"doc", map[string]any{"toolSummary": "test", "session_key": key}, ""},
	} {
		if got := strictDoArguments(tc.name, tc.args, true); tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s; want %q", tc.name, got, tc.want)
		}
	}
	for _, tc := range []struct {
		value    any
		typeName string
		ok       bool
	}{
		{true, "boolean", true}, {"true", "boolean", false},
		{nil, "null", true}, {false, "null", false},
		{1.25, "number", true}, {1.25, "integer", false}, {float64(2), "integer", true},
		{[]any{1.0}, "array", true}, {map[string]any{}, "array", false},
		{map[string]any{}, "object", true}, {[]any{}, "object", false},
	} {
		if got := doSchemaValueError(tc.value, map[string]any{"type": tc.typeName}); (got == "") != tc.ok {
			t.Errorf("%v %s: %s", tc.value, tc.typeName, got)
		}
	}
	if doSchemaValueError([]any{"ok", 2.0}, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}) == "" {
		t.Fatal("wrong array item type accepted")
	}
}

func TestDoReadOnlyChildSafeBoundary(t *testing.T) {
	s, key := doTestServer(t)
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	if got := doValue(t, runDo(t, s, key, `return typeof ws.doc({tool:"doc"});`)); got != "string" {
		t.Fatal(got)
	}
	for _, tool := range []string{"agent.spawn", "agent.spawn_batch", "agent.interrupt", "agenda.set", "playbook.render", "route.resolve_implement", "exec.run", "exec.shell"} {
		t.Run(tool, func(t *testing.T) {
			resp := runDo(t, s, key, "ws."+tool+"({});")
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "permission denied") {
				t.Fatal(doResponseText(resp))
			}
			// Exercise the runtime gate independently of the static pass.
			req := doRequest(json.RawMessage("1"), tool, map[string]any{"session_key": key}, nil)
			dynamic := s.callToolInternal(context.Background(), req, dispatchOptions{doInner: true, suppressPiggyback: true})
			if !responseIsError(dynamic) || !strings.Contains(doResponseText(dynamic), "permission denied") {
				t.Fatal(doResponseText(dynamic))
			}
		})
	}
	if !slices.Contains(wsagent.ChildSafeWSTools, "do") || !slices.Contains(wsagent.AgentWSTools, "do") {
		t.Fatal("missing child loadout")
	}
}

func TestDoHostedKeysAndDescendantRoot(t *testing.T) {
	f := newHostedKeyFixture(t)
	s := f.connect(t)
	t.Cleanup(s.Close)
	if got := doValue(t, runDo(t, s, "", `return typeof ws.git.status();`)); got != "object" {
		t.Fatal(got)
	}
	for _, declaration := range []string{"", "const args="} {
		var code string
		if declaration == "" {
			code = fmt.Sprintf("ws.git.status({session_key:%q});", f.peer)
		} else {
			code = fmt.Sprintf("const args={session_key:%q}; ws.git.status(args);", f.peer)
		}
		resp := runDo(t, s, "", code)
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "neither its key") {
			t.Fatal(doResponseText(resp))
		}
	}
	childRoot := t.TempDir()
	initGit(t, childRoot)
	if err := os.WriteFile(filepath.Join(childRoot, "child-only.txt"), []byte("descendant"), 0600); err != nil {
		t.Fatal(err)
	}
	child, err := s.sessions.mint(childRoot, roleDelegate, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	resp := runDo(t, s, "", fmt.Sprintf("return ws.git.status({session_key:%q,format:'text'});", child))
	if text, _ := doValue(t, resp).(string); !strings.Contains(text, "child-only.txt") {
		t.Fatal(text)
	}
}

func TestDoRoleParityAndPreflightHooks(t *testing.T) {
	s, lead := doTestServer(t)
	for _, tc := range []struct {
		role toolRole
		tool string
	}{
		{roleDelegate, "workflow_manual"}, {roleDelegate, "config.tune"},
		{roleLeaf, "git.commit"}, {roleLeaf, "worktree.acquire"},
	} {
		key, err := s.sessions.mint(s.root, tc.role, lead)
		if err != nil {
			t.Fatal(err)
		}
		args := map[string]any{"session_key": key}
		direct := s.callTool(context.Background(), doRequest(json.RawMessage("1"), tc.tool, args, nil))
		indirect := runDo(t, s, key, "ws.todo.add({key:'held',text:'never written'});\n\nws."+tc.tool+"({});")
		if !responseIsError(direct) || !responseIsError(indirect) || !strings.Contains(doResponseText(indirect), doResponseText(direct)) {
			t.Fatalf("%s: direct=%s do=%s", tc.tool, doResponseText(direct), doResponseText(indirect))
		}
		if !strings.Contains(doResponseText(indirect), "trace (0 calls,") {
			t.Fatal("unauthorized L3 allowed L1", doResponseText(indirect))
		}
	}
	before := s.currentHarness()
	resp := s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"), "doc", map[string]any{"session_key": lead}, map[string]any{"harness": "agy"}))
	if responseIsError(resp) || s.currentHarness() != before {
		t.Fatal("preflight observed harness", doResponseText(resp))
	}
}

func TestDoCompanionSecurityParity(t *testing.T) {
	s, _ := doTestServer(t)
	host := &testCompanionHost{}
	s.companion = host
	body := mintCompanionTestKey(t, s, s.root, CompanionRoleBody)
	for _, code := range []string{`ws.agenda.set({key:"x",value:{x:1}});`, `ws.git.commit({message:"x"});`} {
		if resp := runDo(t, s, body, code); !responseIsError(resp) || !strings.Contains(doResponseText(resp), "companion-body") {
			t.Fatal(doResponseText(resp))
		}
	}
	if _, _, err := host.store.EnqueueUserMessage("ping"); err != nil {
		t.Fatal(err)
	}
	if _, err := host.CompanionPhonePickup(body); err != nil {
		t.Fatal(err)
	}
	if resp := runDo(t, s, body, `ws.git.status();`); !responseIsError(resp) || !strings.Contains(doResponseText(resp), "posture_locked") {
		t.Fatal(doResponseText(resp))
	}
	if resp := runDo(t, s, body, `return typeof ws.doc({tool:"doc"});`); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	work := mintCompanionTestKey(t, s, s.root, CompanionRoleWork)
	confirm := &fakeDaemonControlHost{confirmResp: wsdashboard.DaemonConfirmResult{Reason: "rejected"}}
	s.daemonControl = confirm
	resp := runDo(t, s, work, `ws.config.tune({key:"workflow.lang",value:"en"});`)
	if !responseIsError(resp) || confirm.confirmCalls != 1 || !confirm.lastConfirmReq.CompanionPause {
		t.Fatal(confirm.confirmCalls, doResponseText(resp))
	}
	// The same runtime path brackets the interactive gate, with balanced
	// callbacks even when the user rejects the request.
	var pauses, resumes int
	args := map[string]any{"session_key": work, "key": "workflow.lang", "value": "en"}
	inner := wsdo.CallRequest{PauseTimer: func() { pauses++ }, ResumeTimer: func() { resumes++ }}
	resp = s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), "config.tune", args, nil), dispatchOptions{doInner: true, suppressPiggyback: true, inner: &inner})
	if !responseIsError(resp) || pauses != 1 || resumes != 1 || confirm.confirmCalls != 2 {
		t.Fatal(pauses, resumes, confirm.confirmCalls, doResponseText(resp))
	}
}

func TestDoPiggybackOnlyOnOuterResponse(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv(envMailbox, "alice@worktree")
	a := NewServer(root, "test")
	t.Cleanup(a.Close)
	keyA := mailboxLogin(t, a, 1, root)
	t.Setenv(envMailbox, "")
	b := NewServer(root, "test")
	t.Cleanup(b.Close)
	keyB := mailboxLogin(t, b, 1, root)
	callToolWithKey(t, b, 2, keyB, "mailbox.send", map[string]any{"to": "alice@worktree", "content": "do mail"})
	resp := runDo(t, a, keyA, `const a=ws.doc({tool:"doc",format:"json"}); const b=ws.doc({tool:"doc"}); return [a.canonical_name,b.includes("unread")];`)
	text := doResponseText(resp)
	if responseIsError(resp) || !strings.HasPrefix(text, `["doc",false]`) || strings.Count(text, "unread 1") != 1 {
		t.Fatal(text)
	}
}

func TestDoObservabilityInMemory(t *testing.T) {
	s, key := doTestServer(t)
	var mu sync.Mutex
	var envelopes []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		envelopes = append(envelopes, ev)
		return fmt.Errorf("advisory sink failure")
	})
	var snapshots, rings atomic.Int32
	old := setLiveSeams(func(seams *liveSeams) {
		seams.writeSnapshot = func(string, []byte) error { snapshots.Add(1); return nil }
		seams.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) { rings.Add(1); return len(entries), nil }
	})
	t.Cleanup(func() { setLiveSeams(func(s *liveSeams) { *s = old }) })
	slot := &fakeHostedSlot{}
	// This fixture exercises synchronous memory publication only.
	ls := &liveSession{state: wslive.NewState(key), slot: slot, quiescing: true}
	ls.admitted, ls.admittedAt = true, time.Now()
	ls.publishAdmissionLocked()
	s.live.sessions = map[string]*liveSession{key: ls}
	s.live.publishSessionsLocked()
	t.Cleanup(func() { s.live.drop(key, ls) })
	resp := runDo(t, s, key, `return ws.doc({tool:"doc",format:"json"});`)
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(envelopes) != 2 || envelopes[0].Kind != wsaudit.KindToolCall || envelopes[1].Kind != wsaudit.KindToolResult {
		t.Fatalf("%+v", envelopes)
	}
	for _, ev := range envelopes {
		if ev.CallID == "" || ev.CallID != envelopes[0].CallID || ev.Subkind != "doc" || ev.Meta["parent_tool"] != "do" || ev.Meta["line"] != 1 || ev.Meta["step"] != 1 || ev.Meta["finally"] != false || ev.Session == "" || ev.Harness == "" {
			t.Fatalf("%+v", ev)
		}
		if strings.Contains(ev.In+ev.Out, key) {
			t.Fatal("session key leaked", ev)
		}
	}
	ls.mu.Lock()
	snap := ls.state.Snapshot(time.Now().UnixMilli())
	ls.mu.Unlock()
	if snap.Lead.ToolGap != nil || snap.Lead.Done != 1 || len(slot.published()) != 1 || snapshots.Load() != 0 || rings.Load() != 1 {
		t.Fatalf("gap=%+v publish=%d snapshots=%d rings=%d", snap.Lead.ToolGap, len(slot.published()), snapshots.Load(), rings.Load())
	}
	_ = runDo(t, s, key, `ws.nonexistent();`)
	events := s.debug.recent(0)
	for _, name := range []string{"do.static_refused", "do.inner_call", "do.completed"} {
		if !slices.ContainsFunc(events, func(ev map[string]any) bool { return ev["event"] == name }) {
			t.Fatal("missing event", name)
		}
	}
	secret := "sk-abcdefghijklmnopqrstuvwx"
	preview := doPreview("Bearer abcdefghijklmnop "+secret+" "+key, key)
	if strings.Contains(preview, secret) || strings.Contains(preview, key) || strings.Contains(preview, "abcdefghijklmnop") {
		t.Fatal(preview)
	}
}

func TestDoCleanupAuditAndApprovalTimerCallbacks(t *testing.T) {
	s, key := doTestServer(t)
	var records []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error { records = append(records, ev); return nil })
	paths := []string{"doc"}
	result := wsdo.Run(context.Background(), wsdo.RunOptions{
		Code: `try { ws.doc(); ws.doc(); } finally { ws.doc(); }`, ToolPaths: paths,
		Limits: wsdo.Limits{MaxMainCalls: 1},
		Invoke: func(ctx context.Context, req wsdo.CallRequest) wsdo.CallResult {
			return s.invokeDoTool(ctx, json.RawMessage("1"), nil, key, 999, "doc", maps.Clone(req.Args), req, nil)
		},
	})
	if result.Err == nil || len(records) != 4 || records[2].Meta["finally"] != true || records[3].Meta["finally"] != true {
		t.Fatalf("%v records=%+v", result.Err, records)
	}
}

func TestDoApprovalWaitDoesNotConsumeWallDeadline(t *testing.T) {
	s, _ := doTestServer(t)
	key := mintCompanionTestKey(t, s, s.root, CompanionRoleWork)
	var elapsed atomic.Int64
	var waiting atomic.Bool
	observed := make(chan struct{}, 1)
	now := func() time.Time {
		if waiting.Load() {
			select {
			case observed <- struct{}{}:
			default:
			}
		}
		return time.Unix(1, 0).Add(time.Duration(elapsed.Load()))
	}
	confirm := &fakeDaemonControlHost{confirmFn: func(ctx context.Context, _ wsdashboard.DaemonConfirmRequest) wsdashboard.DaemonConfirmResult {
		// Simulate a human wait longer than every main/hard deadline. The
		// watchdog must sample the clock during the suspended approval gate.
		elapsed.Add(int64(300 * time.Second))
		waiting.Store(true)
		wstestutil.WaitSignal(t, "watchdog samples approval wait", observed)
		waiting.Store(false)
		return wsdashboard.DaemonConfirmResult{Reason: "rejected"}
	}}
	s.daemonControl = confirm
	result := wsdo.Run(context.Background(), wsdo.RunOptions{
		Code:      `try { ws.config.tune({key:"workflow.lang",value:"en"}); } catch(e) {} return 42;`,
		ToolPaths: []string{"config.tune"}, Limits: wsdo.Limits{Now: now},
		Invoke: func(ctx context.Context, req wsdo.CallRequest) wsdo.CallResult {
			args := doArguments(req.Path, req.Args, key)
			return s.invokeDoTool(ctx, json.RawMessage("1"), nil, key, 1000, req.Path, args, req, nil)
		},
	})
	if result.Err != nil || result.Value != float64(42) || confirm.confirmCalls != 1 {
		t.Fatalf("result=%+v confirmations=%d", result, confirm.confirmCalls)
	}
}

func TestDoCompanionBurstAndPhonePiggyback(t *testing.T) {
	s, _ := doTestServer(t)
	host := &testCompanionHost{}
	s.companion = host
	key := mintCompanionTestKey(t, s, s.root, CompanionRoleBody)
	// Preflight must neither consume the body's budget nor prompt approval.
	for i := 0; i < companionBurstMaxCalls+1; i++ {
		check := s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"), companionActTool, map[string]any{"session_key": key}, nil))
		if responseIsError(check) {
			t.Fatal(doResponseText(check))
		}
	}
	for i := 0; i < companionBurstMaxCalls; i++ {
		resp := s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), companionActTool, map[string]any{"session_key": key, "expression": "happy"}, nil), dispatchOptions{doInner: true, suppressPiggyback: true})
		if responseIsError(resp) {
			t.Fatal(i, doResponseText(resp))
		}
	}
	if resp := runDo(t, s, key, `ws.companion.act({expression:"happy"});`); !responseIsError(resp) || !strings.Contains(doResponseText(resp), "burst_limit") {
		t.Fatal(doResponseText(resp))
	}
	if _, _, err := host.store.EnqueueUserMessage("do phone ping"); err != nil {
		t.Fatal(err)
	}
	resp := runDo(t, s, key, `const a=ws.doc({tool:"doc",format:"json"}); const b=ws.doc({tool:"doc"}); return [a.canonical_name,b.includes("phone buzz")];`)
	if text := doResponseText(resp); responseIsError(resp) || !strings.HasPrefix(text, `["doc",false]`) || strings.Count(text, "[phone buzz: 1 unread]") != 1 {
		t.Fatal(text)
	}
}

func TestDoStaticRetiredPayloadAndCallerPolicies(t *testing.T) {
	s, key := doTestServer(t)
	owner := newTestBoardOwner(t, s.root, "test")
	t.Cleanup(owner.Close)
	resp := runDo(t, owner, key, `ws.agenda.set({key:"sentinel",value:{x:1}});

ws.whiteboard.update({payload:{}});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "use commands") || !strings.Contains(doResponseText(resp), "trace (0 calls,") {
		t.Fatal(doResponseText(resp))
	}
	// A safe session-local write must still be held back by a later
	// read-only authority refusal.
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	resp = runDo(t, s, key, `ws.todo.add({key:"sentinel",text:"never written"});

ws.agenda.set({key:"denied",value:{}});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "ChildSafeWSTools") || !strings.Contains(doResponseText(resp), "trace (0 calls,") {
		t.Fatal(doResponseText(resp))
	}
	t.Setenv(wsagent.EnvPermissionLevel, "full")
	// Explicit profile admission and agentless denial are shared with direct
	// calls, including calls whose argument value is only known at runtime.
	t.Setenv(envAllowedTools, "do,doc")
	resp = runDo(t, s, key, `ws.git.status();`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "not available") {
		t.Fatal(doResponseText(resp))
	}
	t.Setenv(envAllowedTools, "")
	t.Setenv(envNoAgent, "1")
	agentless := NewServer(s.root, "test")
	t.Cleanup(agentless.Close)
	resp = runDo(t, agentless, key, `ws.exec.run({exe:"git"});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "agentless mode") {
		t.Fatal(doResponseText(resp))
	}
}

func TestDoAliasesAndThreeSegmentTools(t *testing.T) {
	s, key := doTestServer(t)
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor.aliases = aliases
	if got := doValue(t, runDo(t, s, key, `return typeof ws.git_status();`)); got != "object" {
		t.Fatal(got)
	}
	f := newExtChatReadFixture(t)
	f.add(t, "chat-a", "w1", "c1", "DO-THREE", true)
	// A one-segment root tool and a three-segment external chat tool both
	// reach their real handlers in the same orchestration.
	resp := runDo(t, f.server, "", `const a=ws.doc({tool:"doc"}); const b=ws.ext.chat.search({query:"needle",toolSummary:"find visible messages"}); return [typeof a,typeof b,b.includes("DO-THREE")];`)
	if got := fmt.Sprint(doValue(t, resp)); got != "[string string true]" {
		t.Fatal(got)
	}
}

func TestDoUnderscoreAliasParity(t *testing.T) {
	base, key := doTestServer(t)
	// A dashboard conversation with code mode on admits fs reads inside ws.do,
	// exactly like the fs_projection fixture, on an identity-scheme connection.
	conversation := wsmailbox.ReplyID(key)
	t.Setenv(envHostedSession, "")
	t.Setenv(envHostedSessionKey, "")
	level := wsfs.AuthorityWorkdirWrite
	binding := &FileWriteSession{Root: base.root, Cwd: base.root, Authority: level,
		PerCallAuthority: func(bool) (wsfs.Authority, func()) { return level, func() {} }}
	s := NewServerWithOptions(ServerOptions{
		Root: base.root, Version: "test", Env: os.Environ(), Harness: wsagent.BackendClaude,
		Conversation: conversation, FileWrites: binding,
		CallerBinding: boundCallers{backends: map[string]string{conversation: wsagent.BackendClaude}},
	})
	t.Cleanup(s.Close)
	if s.connectionDescriptor().aliases != nil {
		t.Fatal("parity test requires an identity-scheme connection")
	}
	enableCatalogMode(t, s, key)
	if err := os.WriteFile(filepath.Join(base.root, "seed.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Identity-scheme connections carry no alias table, yet ws.do must accept
	// the underscore spellings ws.doc resolves and dispatch them to the
	// canonical dotted tools with identical authority checks.
	resp := runDo(t, s, key, `const found = ws.fs_glob({pattern:"seed.json",format:"json"});
if (found.entries.length !== 1) throw new Error("unexpected glob: " + JSON.stringify(found));
const st = ws.git_status();
return [found.entries[0].path, typeof st];`)
	if got := fmt.Sprint(doValue(t, resp)); !strings.Contains(got, "seed.json") || !strings.Contains(got, "object") {
		t.Fatal(got)
	}
	// Strict argument validation still runs against the canonical schema.
	resp = runDo(t, s, key, `ws.fs_glob({pattern: 42});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "invalid arguments") {
		t.Fatal(doResponseText(resp))
	}
	// A disallowed tool's underscore form stays rejected: no visibility bypass.
	// The server snapshots its environment, so admit the profile before building.
	t.Setenv(envAllowedTools, "do,doc")
	restricted := NewServerWithOptions(ServerOptions{
		Root: base.root, Version: "test", Env: os.Environ(), Harness: wsagent.BackendClaude,
		Conversation: conversation, FileWrites: binding,
		CallerBinding: boundCallers{backends: map[string]string{conversation: wsagent.BackendClaude}},
	})
	t.Cleanup(restricted.Close)
	resp = runDo(t, restricted, key, `ws.fs_glob({pattern:"seed.json"});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "not available") {
		t.Fatal(doResponseText(resp))
	}
}

func TestUnderscoreToolAliasGuards(t *testing.T) {
	admitted := map[string]bool{"project_tree": true, "git_status": true, "a_b_c": true}
	aliases := underscoreToolAliases([]string{
		"fs.glob",      // unambiguous: admitted
		"project_tree", // not dotted: skipped
		"a.b_c",        // spelling owned by an admitted canonical name
		"a.b.c",        // spelling owned by an admitted canonical name
		"git.status",   // spelling owned by an admitted connection alias
		"git.status.x", // unambiguous: admitted
	}, admitted)
	if len(aliases) != 2 || aliases["fs_glob"] != "fs.glob" || aliases["git_status_x"] != "git.status.x" {
		t.Fatalf("aliases = %v", aliases)
	}
	// Two distinct dotted names sharing one spelling stay refused.
	if aliases := underscoreToolAliases([]string{"a.b.c", "a_b.c"}, nil); len(aliases) != 0 {
		t.Fatalf("ambiguous spellings admitted: %v", aliases)
	}
}

func TestUnderscoreToolAliasParitySweep(t *testing.T) {
	paths, underscore := doStaticPaths(connectionDescriptor{})
	admitted := make(map[string]bool, len(paths))
	for _, path := range paths {
		admitted[path] = true
	}
	// Every dotted canonical name is admitted, either under its dotted path or
	// under an unambiguous underscore spelling ws.doc can already resolve.
	for _, meta := range toolCatalog {
		if !strings.Contains(meta.Name, ".") {
			continue
		}
		spelling := strings.ReplaceAll(meta.Name, ".", "_")
		if got, ok := underscore[spelling]; ok {
			if got != meta.Name {
				t.Errorf("%s: spelling %s resolves to %s", meta.Name, spelling, got)
			}
			continue
		}
		if !admitted[spelling] {
			t.Errorf("%s: spelling %s neither admitted nor mapped", meta.Name, spelling)
		}
	}
	if !admitted["whiteboard_update"] {
		t.Error("whiteboard_update missing from admitted paths")
	}
	// A sanitize connection already carries every spelling as an alias key, so
	// the extra table stays empty and dotted behavior is unchanged.
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	table, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	if _, underscore := doStaticPaths(connectionDescriptor{aliases: table}); len(underscore) != 0 {
		t.Fatalf("sanitize connection should need no extra spellings: %v", underscore)
	}
}

func TestDoAuditSinkServerOptions(t *testing.T) {
	setupMailboxTestEnv(t)
	var events atomic.Int32
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), AuditSink: wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		events.Add(1)
		return nil
	})})
	t.Cleanup(s.Close)
	if resp := runDo(t, s, "", `ws.doc({tool:"doc"});`); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	wstestutil.Wait(t, "paired option-bound audit events", func() (bool, string) {
		return events.Load() == 2, fmt.Sprint(events.Load())
	})
}

func TestDoRejectedUnreadableValuesReturnToolError(t *testing.T) {
	s, key := doTestServer(t)
	scripts := []string{
		`ws.doc({tool:"doc"});
throw Object.create(null);`,
		`ws.doc({tool:"doc"});
throw {toString(){throw new Error("conversion failed");}};`,
	}
	for _, code := range scripts {
		resp := runDo(t, s, key, code)
		if resp.Error != nil {
			t.Fatalf("expected MCP tool error, got JSON-RPC error: %+v", resp.Error)
		}
		if !responseIsError(resp) {
			t.Fatalf("expected isError tool response, got: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		if !strings.Contains(text, "script rejected with an unreadable error") || !strings.Contains(text, "--- trace (1 calls") || !strings.Contains(text, "L1 doc ok") {
			t.Fatalf("unexpected formatted tool error:\n%s", text)
		}
	}
}

func TestDoTier2PathGenerateInjectsOuterSessionKey(t *testing.T) {
	t.Setenv(envAllowedTools, "")
	for _, backend := range []string{wsagent.BackendAgy, wsagent.BackendClaude} {
		t.Run("hosted/"+backend, func(t *testing.T) {
			s, f := hostedBackendConnection(t, backend, descriptorRegistrations())
			t.Cleanup(s.Close)
			for _, outerKey := range []string{"", f.hosted, f.child} {
				name := "omitted-outer"
				if outerKey == f.hosted {
					name = "explicit-hosted-outer"
				} else if outerKey == f.child {
					name = "explicit-child-outer"
				}
				t.Run(name, func(t *testing.T) {
					for _, callExpr := range []string{`ws.path_generate`, `ws.path.generate`} {
						resp := runDo(t, s, outerKey, fmt.Sprintf(`const p = %s({kind:"report", stems:["tier2-check"]});
if (p.endsWith("\n") || p.endsWith("\r")) throw new Error("path.generate returned a trailing line ending");
ws.path_write({path:p, content:"written via do\n"});
return p;`, callExpr))
						got, ok := doValue(t, resp).(string)
						if !ok || strings.TrimSpace(got) == "" {
							t.Fatalf("%s outerKey=%q: %s", callExpr, outerKey, doResponseText(resp))
						}
						body, err := os.ReadFile(got)
						if err != nil || string(body) != "written via do\n" {
							t.Fatalf("written artifact = %q, %v", body, err)
						}
					}
				})
			}
		})
	}

	t.Run("explicit-outer-non-hosted", func(t *testing.T) {
		s, key := doTestServer(t)
		resp := runDo(t, s, key, `const p = ws.path_generate({kind:"review", stems:["worker-check"]});
if (p.endsWith("\n") || p.endsWith("\r")) throw new Error("path.generate returned a trailing line ending");
ws.path.write({path:p, content:"worker ok\n"});
return p;`)
		got, ok := doValue(t, resp).(string)
		if !ok || strings.TrimSpace(got) == "" {
			t.Fatalf("non-hosted outer key: %s", doResponseText(resp))
		}
		if body, err := os.ReadFile(got); err != nil || string(body) != "worker ok\n" {
			t.Fatalf("written artifact = %q, %v", body, err)
		}
	})
}

func TestDoToolDocChildConnectionIdentity(t *testing.T) {
	s, parent := doTestServer(t)
	t.Setenv(envHostedSessionKey, "")
	t.Setenv(envHostedSession, "")
	t.Setenv(wsagent.EnvPermissionLevel, "workdir-write")
	child, err := s.sessions.mint(s.root, roleDelegate, parent)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := s.sessions.mint(s.root, roleLeaf, parent)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsagent.EnvAgentSessionKey, child)
	for _, code := range []string{
		`return ws.doc({namespace:"git"});`,
		`return ws.doc({tool:"git.commit"});`,
		`return ws.doc({tool:"git_commit"});`,
	} {
		resp := runDo(t, s, "", code)
		if responseIsError(resp) || !strings.Contains(doResponseText(resp), "git.commit") {
			t.Fatal(doResponseText(resp))
		}
	}
	resp := runDo(t, s, leaf, `return ws.doc({tool:"git.commit"});`)
	if !responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	t.Setenv(wsagent.EnvAgentSessionKey, "")
	resp = runDo(t, s, "", `return ws.doc({tool:"git.commit"});`)
	if !responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
}
