package mcp

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
)

// doSchemaJSON derives the expected appendix text independently of the
// refusal helpers: the canonical tool's own schema, namespace-rewritten for
// this server, compact-marshaled.
func doSchemaJSON(t *testing.T, s *Server, canonical string) string {
	t.Helper()
	schema := toolInputSchema(canonical)
	if schema == nil {
		t.Fatalf("no input schema for %q", canonical)
	}
	raw, err := json.Marshal(namespaceValue(schema, s.runtimeNamespace()))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func doSchemaEntry(t *testing.T, s *Server, canonical string) string {
	t.Helper()
	return canonical + ": " + doSchemaJSON(t, s, canonical)
}

// assertDoSchemaAppendix checks exactly one marker, exactly one whole entry
// per canonical tool in first-occurrence order, and appendix-before-trace.
func assertDoSchemaAppendix(t *testing.T, s *Server, text string, canonicals ...string) {
	t.Helper()
	if n := strings.Count(text, wsdo.InputSchemaMarker); n != 1 {
		t.Fatalf("marker count=%d, want 1:\n%s", n, text)
	}
	markerAt := strings.Index(text, wsdo.InputSchemaMarker)
	prev := markerAt
	for _, canonical := range canonicals {
		entry := doSchemaEntry(t, s, canonical)
		if n := strings.Count(text, entry); n != 1 {
			t.Fatalf("%s entry count=%d, want 1:\n%s", canonical, n, text)
		}
		if at := strings.Index(text, entry); at <= prev {
			t.Fatalf("%s entry out of order (at=%d prev=%d):\n%s", canonical, at, prev, text)
		} else {
			prev = at
		}
	}
	if traceAt := strings.Index(text, "\n--- trace ("); traceAt >= 0 && prev > traceAt {
		t.Fatalf("appendix after trace:\n%s", text)
	}
}

var (
	doSchemaTotalMSRe = regexp.MustCompile(`, \d+ms\)`)
	doSchemaEntryMSRe = regexp.MustCompile(`\(\d+ms\)`)
)

// normalizeDoSchemaDurations rewrites trace durations to 0ms so a response
// can be compared byte-for-byte with the schema-free layout.
func normalizeDoSchemaDurations(text string) string {
	text = doSchemaTotalMSRe.ReplaceAllString(text, ", 0ms)")
	return doSchemaEntryMSRe.ReplaceAllString(text, "(0ms)")
}

func assertDoSchemaText(t *testing.T, got, want string) {
	t.Helper()
	if strings.TrimRight(got, "\n") != strings.TrimRight(want, "\n") {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

// TestDoSchemaStaticAppendixSingleAndMulti: single-site alias refusal and
// multi-site dedup (unknown, missing, wrong-type, enum); diagnostics exact.
func TestDoSchemaStaticAppendixSingleAndMulti(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)

	// Single site via the flattened alias: the diagnostic and appendix both
	// name the canonical git.status, never the git_status spelling.
	resp := runDo(t, s, key, `ws.git_status({bad:1});`)
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("alias unknown-arg call was not refused:\n%s", text)
	}
	assertDoSchemaText(t, normalizeDoSchemaDurations(text),
		"error: static validation failed (1 issue(s))\n"+
			"L1 git.status: invalid arguments; the tool did not run. unknown argument: bad\n"+
			wsdo.InputSchemaMarker+"\n"+doSchemaEntry(t, s, "git.status")+"\n"+
			"\n--- trace (0 calls, 0ms) ---")

	// Multi site: doc fails twice (type, then enum) but is appended once;
	// first-occurrence order is doc, todo.add, git.status.
	resp = runDo(t, s, key, "ws.doc({tool:42});\nws.todo.add({key:\"x\"});\nws.git_status({bad:1});\nws.doc({tier:9});")
	text = doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("multi-site call was not refused:\n%s", text)
	}
	wantPrefix := "error: static validation failed (4 issue(s))\n" +
		"L1 doc: invalid arguments; the tool did not run. tool: expected string\n" +
		"L2 todo.add: invalid arguments; the tool did not run. missing required: title\n" +
		"L3 git.status: invalid arguments; the tool did not run. unknown argument: bad\n" +
		"L4 doc: invalid arguments; the tool did not run. tier: expected enum [0 1 2]\n"
	if !strings.HasPrefix(text, wantPrefix) {
		t.Fatalf("diagnostics changed:\ngot  %q\nwant prefix %q", text, wantPrefix)
	}
	assertDoSchemaAppendix(t, s, text, "doc", "todo.add", "git.status")
}

// TestDoSchemaStaticInvalidLiteralAndNoSchemaCases: ArgInvalidLiteral
// carries its tool schema once; recursive, unknown-tool, and profile-policy
// refusals are single diagnostics with no schema appendix.
func TestDoSchemaStaticInvalidLiteralAndNoSchemaCases(t *testing.T) {
	s, key := doTestServer(t)

	resp := runDo(t, s, key, `ws.doc(null);`)
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("invalid literal was not refused:\n%s", text)
	}
	assertDoSchemaText(t, normalizeDoSchemaDurations(text),
		"error: static validation failed (1 issue(s))\n"+
			"L1 ws tool arguments must be an object\n"+
			wsdo.InputSchemaMarker+"\n"+doSchemaEntry(t, s, "doc")+"\n"+
			"\n--- trace (0 calls, 0ms) ---")

	noSchema := []struct{ name, code, wantLine string }{
		{"recursive do", `ws.do({code:"x"});`, "L1 recursive ws.do calls are forbidden"},
		{"recursive call", `ws.call({});`, "L1 recursive ws.call calls are forbidden"},
		{"unknown tool", `ws.nope({});`, "L1 unknown tool: nope"},
	}
	for _, tc := range noSchema {
		t.Run(tc.name, func(t *testing.T) {
			resp := runDo(t, s, key, tc.code)
			text := doResponseText(resp)
			if !responseIsError(resp) {
				t.Fatalf("not refused:\n%s", text)
			}
			assertDoSchemaText(t, normalizeDoSchemaDurations(text),
				"error: static validation failed (1 issue(s))\n"+tc.wantLine+"\n\n--- trace (0 calls, 0ms) ---")
		})
	}

	// Profile policy refusal: the named problem stands alone, schema-free.
	t.Setenv(envAllowedTools, "do,doc")
	resp = runDo(t, s, key, `ws.git.status();`)
	text = doResponseText(resp)
	wantLine := "L1 tool not available in current " + s.runtimeNamespace() + " MCP profile: git.status"
	if !responseIsError(resp) {
		t.Fatalf("policy refusal missing:\n%s", text)
	}
	assertDoSchemaText(t, normalizeDoSchemaDurations(text),
		"error: static validation failed (1 issue(s))\n"+wantLine+"\n\n--- trace (0 calls, 0ms) ---")
}

// TestDoSchemaCaughtDynamicMessageByteForByte: caught dynamic e.message is
// the schema-bearing refusal verbatim: problems first, schema after, and
// outer-session-key guidance exactly once when no outer key was passed.
// The static twin keeps guidance inside the flattened diagnostic.
func TestDoSchemaCaughtDynamicMessageByteForByte(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)

	got, ok := doValue(t, runDo(t, s, key,
		`const args={bad:1}; try { ws.doc(args); } catch(e) { return e.message; }`)).(string)
	if !ok {
		t.Fatal("caught message is not a string")
	}
	want := "doc: invalid arguments; the tool did not run.\nunknown argument: bad\n" +
		wsdo.InputSchemaMarker + "\n" + doSchemaJSON(t, s, "doc")
	if got != want {
		t.Fatalf("caught message:\ngot  %q\nwant %q", got, want)
	}

	got, ok = doValue(t, runDo(t, s, "",
		`const args={}; try { ws.git.status(args); } catch(e) { return e.message; }`)).(string)
	if !ok {
		t.Fatal("caught session-key message is not a string")
	}
	want = "git.status: invalid arguments; the tool did not run.\nmissing required: session_key\n" +
		wsdo.InputSchemaMarker + "\n" + doSchemaJSON(t, s, "git.status") + "\n" +
		"Pass caller session_key on the outer ws/do call."
	if got != want {
		t.Fatalf("caught session-key message:\ngot  %q\nwant %q", got, want)
	}

	// Static twin: guidance is flattened into the L1 diagnostic, then the
	// marker and the one whole schema follow.
	resp := runDo(t, s, "", `ws.git.status();`)
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("static session-key refusal missing:\n%s", text)
	}
	guidanceAt := strings.Index(text, "Pass caller session_key on the outer ws/do call.")
	markerAt := strings.Index(text, wsdo.InputSchemaMarker)
	if guidanceAt < 0 || markerAt < 0 || guidanceAt > markerAt {
		t.Fatalf("static guidance/marker order wrong:\n%s", text)
	}
	assertDoSchemaAppendix(t, s, text, "git.status")
	if n := strings.Count(text, "Pass caller session_key on the outer ws/do call."); n != 1 {
		t.Fatalf("static guidance count=%d, want 1:\n%s", n, text)
	}
	if !strings.Contains(text, "\nL1 git.status: invalid arguments; the tool did not run. missing required: session_key Pass caller session_key on the outer ws/do call.\n") {
		t.Fatalf("static session-key diagnostic changed:\n%s", text)
	}

	// Marshal failure degrades to the unavailable notice, never partial JSON.
	fallback := inputSchemaText(map[string]any{"bad": make(chan int)}, "ws")
	if !strings.HasPrefix(fallback, "(inputSchema unavailable: ") || !strings.HasSuffix(fallback, ")") ||
		!strings.Contains(fallback, "unsupported type") {
		t.Fatalf("marshal fallback = %q", fallback)
	}
}

// TestDoSchemaStaticVsDynamicSideEffects: the three closed shapes that now
// fail static preflight on missing title already produced the identical
// runtime refusal from a variable argument. Statically the whole script
// (prior side effect included) never runs and try/catch cannot recover;
// dynamically the prior call completes, the refused handler creates no
// todo, and catch observes the byte-identical problem lines plus schema.
func TestDoSchemaStaticVsDynamicSideEffects(t *testing.T) {
	s, key := doTestServer(t)
	var agendaCalls, todoCalls atomic.Int32
	old := testPanicHook
	testPanicHook = func(name string) {
		switch name {
		case "agenda.set":
			agendaCalls.Add(1)
		case "todo.add":
			todoCalls.Add(1)
		}
	}
	t.Cleanup(func() { testPanicHook = old })
	reset := func() { agendaCalls.Store(0); todoCalls.Store(0) }
	todoList := func() string {
		return callToolWithKey(t, s, 9101, key, "todo.list", map[string]any{"mode": "full"})
	}

	// One canonical tool and problem per shape; the numeric shape adds its
	// unknown key ahead of the missing title, in validator order. The
	// dynamic twin binds the exact same expression to a variable.
	missingTitle := "todo.add: invalid arguments; the tool did not run.\nmissing required: title"
	cases := []struct{ name, args, problem string }{
		{"computed string key", `{["key"]:"settled"}`, missingTitle},
		{"inline closed spread", `{...{key:"settled"}}`, missingTitle},
		{"numeric key", `{key:"settled",2:"x"}`, "todo.add: invalid arguments; the tool did not run.\nunknown argument: 2\nmissing required: title"},
	}
	todoSchema := doSchemaJSON(t, s, "todo.add")
	prior := `ws.agenda.set({key:"sentinel",value:{x:1}});`
	for _, tc := range cases {
		t.Run(tc.name+"/static", func(t *testing.T) {
			reset()
			resp := runDo(t, s, key, prior+"\nws.todo.add("+tc.args+");")
			text := doResponseText(resp)
			if !responseIsError(resp) || !strings.Contains(text, "static validation failed (1 issue(s))") ||
				!strings.Contains(text, "L2 "+strings.ReplaceAll(tc.problem, "\n", " ")+"\n") {
				t.Fatalf("static refusal changed:\n%s", text)
			}
			assertDoSchemaAppendix(t, s, text, "todo.add")
			if agendaCalls.Load() != 0 || todoCalls.Load() != 0 {
				t.Fatalf("static refusal executed handlers: agenda=%d todo=%d", agendaCalls.Load(), todoCalls.Load())
			}
			if strings.Contains(text, "trace (1 calls") || strings.Contains(text, "trace (2 calls") {
				t.Fatalf("static refusal recorded executed calls:\n%s", text)
			}
		})
		t.Run(tc.name+"/dynamic", func(t *testing.T) {
			reset()
			code := "const a=" + tc.args + ";\n" + prior +
				"\ntry { ws.todo.add(a); } catch(e) { return e.message; }"
			got, ok := doValue(t, runDo(t, s, key, code)).(string)
			if !ok {
				t.Fatal("caught message is not a string")
			}
			if want := tc.problem + "\n" + wsdo.InputSchemaMarker + "\n" + todoSchema; got != want {
				t.Fatalf("dynamic caught message:\ngot  %q\nwant %q", got, want)
			}
			// The probe fires pre-handler, so handler-never-ran is proven by
			// observable state: prior agenda.set ran, no todo was created.
			if agendaCalls.Load() != 1 {
				t.Fatalf("dynamic prior accounting: agenda=%d, want 1", agendaCalls.Load())
			}
			if got := todoList(); got != "(no todos)\n" {
				t.Fatalf("refused todo.add handler ran; todo.list=%q", got)
			}
		})
	}

	// try/catch cannot recover a static refusal.
	reset()
	resp := runDo(t, s, key, "try {\n"+prior+"\nws.todo.add("+cases[0].args+");\n} catch(e) { return \"caught\"; }")
	if !responseIsError(resp) || agendaCalls.Load() != 0 || todoCalls.Load() != 0 {
		t.Fatalf("static try/catch recovered or executed: agenda=%d todo=%d\n%s",
			agendaCalls.Load(), todoCalls.Load(), doResponseText(resp))
	}

	// Uncaught dynamic: prior call completes, refused handler never runs,
	// and the outer rendering keeps the whole schema ahead of the trace.
	reset()
	code := "const a={key:\"victim-uncaught\",title:\"Victim\",bad:1};\n" + prior + "\nws.todo.add(a);"
	resp = runDo(t, s, key, code)
	text := doResponseText(resp)
	if !responseIsError(resp) || agendaCalls.Load() != 1 {
		t.Fatalf("uncaught dynamic accounting: agenda=%d todo=%d\n%s", agendaCalls.Load(), todoCalls.Load(), text)
	}
	if !strings.Contains(text, "error: L3: todo.add: invalid arguments; the tool did not run. unknown argument: bad\n") {
		t.Fatalf("uncaught header changed:\n%s", text)
	}
	assertDoSchemaAppendix(t, s, text, "todo.add")
	if !strings.Contains(text, "agenda.set ok") || !strings.Contains(text, "todo.add error") {
		t.Fatalf("uncaught trace lost prior/refused entries:\n%s", text)
	}
	if got := todoList(); got != "(no todos)\n" {
		t.Fatalf("uncaught refused todo.add handler ran; todo.list=%q", got)
	}
	if got := callToolWithKey(t, s, 9102, key, "agenda.list", map[string]any{"full": true}); !strings.Contains(got, "sentinel") {
		t.Fatalf("prior agenda.set side effect missing afterwards: %q", got)
	}

	// A dynamic value under a literal key is held statically too, while the
	// valid completion executes its handler exactly once.
	reset()
	resp = runDo(t, s, key, "const k=\"held\";\n"+prior+"\nws.todo.add({key:k});")
	text = doResponseText(resp)
	if !responseIsError(resp) || !strings.Contains(text, "L3 todo.add: invalid arguments; the tool did not run. missing required: title\n") {
		t.Fatalf("{key:variable} missing title not statically held:\n%s", text)
	}
	assertDoSchemaAppendix(t, s, text, "todo.add")
	if agendaCalls.Load() != 0 || todoCalls.Load() != 0 {
		t.Fatalf("held script executed handlers: agenda=%d todo=%d", agendaCalls.Load(), todoCalls.Load())
	}
	reset()
	if resp := runDo(t, s, key, `const k="held-valid"; ws.todo.add({key:k,title:"Held"});`); responseIsError(resp) {
		t.Fatalf("valid {key:variable,title} refused:\n%s", doResponseText(resp))
	}
	if todoCalls.Load() != 1 {
		t.Fatalf("valid todo.add handler count=%d, want 1", todoCalls.Load())
	}
	if got := todoList(); !strings.Contains(got, "held-valid") {
		t.Fatalf("valid todo.add handler did not create its todo; todo.list=%q", got)
	}
}

// TestDoSchemaFSReadClosedAndDynamicShapes: provably closed fs.read shapes
// are checked statically (final overwrite wins); JSON-omitted values,
// hooks/accessors, and genuinely dynamic shapes stay valid at runtime.
func TestDoSchemaFSReadClosedAndDynamicShapes(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	enableCatalogMode(t, fx.s, fx.key)
	mustWrite(t, fx.root, "AGENTS.md", "hello-agents\n")
	const wantContent = "1\thello-agents\n"

	valid := []struct{ name, code string }{
		{"computed undefined omitted", `return ws.fs_read({path:"AGENTS.md", ["unused"]:undefined});`},
		{"computed function omitted", `return ws.fs_read({path:"AGENTS.md", ["unused"]:()=>1});`},
		{"computed symbol omitted", `return ws.fs_read({path:"AGENTS.md", ["unused"]:Symbol()});`},
		{"computed path", `return ws.fs_read({["path"]:"AGENTS.md"});`},
		{"computed overwrite final valid", `return ws.fs_read({["path"]:42, ["path"]:"AGENTS.md"});`},
		{"inline spread valid", `return ws.fs_read({...{path:"AGENTS.md"}});`},
		{"variable args valid", `const a={path:"AGENTS.md"}; return ws.fs_read(a);`},
		{"variable spread valid", `const a={path:"AGENTS.md"}; return ws.fs_read({...a});`},
		{"accessor literal", `return ws.fs_read({get path(){return "AGENTS.md"}});`},
		{"enumerable getter variable", `const o={}; Object.defineProperty(o,"path",{enumerable:true,get(){return "AGENTS.md"}}); return ws.fs_read(o);`},
		// toJSON hooks decide the serialized shape at runtime; the static
		// checker must not refuse the bad sibling it cannot prove survives.
		{"dyn toJSON spread bad sibling", `const dyn={toJSON(){return {path:"AGENTS.md"}}}; return ws.fs_read({...dyn,["bad"]:1});`},
		{"toJSON method bad sibling", `return ws.fs_read({["toJSON"](){return {path:"AGENTS.md"}},["bad"]:1});`},
		{"identifier toJSON hook", `const hook=()=>({path:"AGENTS.md"}); return ws.fs_read({toJSON:hook,["bad"]:1});`},
		{"shorthand toJSON hook", `const toJSON=()=>({path:"AGENTS.md"}); return ws.fs_read({toJSON,["bad"]:1});`},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			resp := runDo(t, fx.s, fx.key, tc.code)
			if responseIsError(resp) {
				t.Fatalf("valid shape refused:\n%s", doResponseText(resp))
			}
			if got := doValue(t, resp); got != wantContent {
				t.Fatalf("content = %q, want %q", got, wantContent)
			}
		})
	}

	invalid := []struct{ name, code, wantLine string }{
		{"computed bad", `ws.fs_read({["bad"]:1, path:"AGENTS.md"});`, "L1 fs.read: invalid arguments; the tool did not run. unknown argument: bad"},
		{"inline spread bad", `ws.fs_read({...{path:"AGENTS.md", bad:1}});`, "L1 fs.read: invalid arguments; the tool did not run. unknown argument: bad"},
		{"numeric key", `ws.fs_read({2:"x", path:"AGENTS.md"});`, "L1 fs.read: invalid arguments; the tool did not run. unknown argument: 2"},
		{"overwrite final bad type", `ws.fs_read({["path"]:"AGENTS.md", ["path"]:42});`, "L1 fs.read: invalid arguments; the tool did not run. path: expected string"},
	}
	for _, tc := range invalid {
		t.Run("static/"+tc.name, func(t *testing.T) {
			resp := runDo(t, fx.s, fx.key, tc.code)
			text := doResponseText(resp)
			if !responseIsError(resp) || !strings.Contains(text, "static validation failed (1 issue(s))\n"+tc.wantLine+"\n") {
				t.Fatalf("static refusal changed:\n%s", text)
			}
			// The alias call appends under the canonical fs.read name.
			assertDoSchemaAppendix(t, fx.s, text, "fs.read")
		})
	}

	// The identical fs.read payload as a variable is refused only at runtime,
	// caught byte-for-byte after its problem lines.
	got, ok := doValue(t, runDo(t, fx.s, fx.key,
		`const a={path:"AGENTS.md", bad:1}; try { ws.fs_read(a); } catch(e) { return e.message; }`)).(string)
	if !ok {
		t.Fatal("caught fs.read message is not a string")
	}
	want := "fs.read: invalid arguments; the tool did not run.\nunknown argument: bad\n" +
		wsdo.InputSchemaMarker + "\n" + doSchemaJSON(t, fx.s, "fs.read")
	if got != want {
		t.Fatalf("dynamic fs.read caught:\ngot  %q\nwant %q", got, want)
	}

	// Prototype-setter syntax is refused statically with no schema appendix.
	resp := runDo(t, fx.s, fx.key, `return ws.fs_read({["__proto__"]:{path:"AGENTS.md"}});`)
	text := doResponseText(resp)
	if !responseIsError(resp) || !strings.Contains(text, "\nL1 __proto__ properties are forbidden\n") ||
		strings.Contains(text, wsdo.InputSchemaMarker) {
		t.Fatalf("__proto__ refusal changed or leaked schema:\n%s", text)
	}
}

// TestDoSchemaBudgetOmissionPreservesBaseAndTrace: under shrunk budgets only
// whole schemas or a whole omission notice appear; retained base/trace bytes
// match the schema-free layout (durations normalized) and totals stay capped.
func TestDoSchemaBudgetOmissionPreservesBaseAndTrace(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	s.doLimits = wsdo.Limits{MaxReturnBytes: 900, MaxTotalBytes: 1400}

	stripAppendix := func(normalized string) string {
		start := strings.Index(normalized, "\n"+wsdo.InputSchemaMarker)
		end := strings.Index(normalized, "\n\n--- trace (")
		if start < 0 || end < 0 || end < start {
			t.Fatalf("appendix/trace markers missing:\n%s", normalized)
		}
		return normalized[:start] + normalized[end:]
	}

	// Static multi-site: no whole schema fits, so all three are omitted by
	// one whole notice and every diagnostic survives byte-for-byte.
	resp := runDo(t, s, key, "ws.doc({tool:42});\nws.todo.add({key:\"x\"});\nws.git_status({bad:1});")
	text := doResponseText(resp)
	normalized := normalizeDoSchemaDurations(text)
	if !responseIsError(resp) || len(text) > 1400 {
		t.Fatalf("static budget response: err=%v len=%d\n%s", responseIsError(resp), len(text), text)
	}
	if n := strings.Count(normalized, "... 3 inputSchema(s) omitted"); n != 1 ||
		strings.Count(normalized, wsdo.InputSchemaMarker) != 1 ||
		strings.Contains(normalized, `"properties"`) {
		t.Fatalf("static omission notice wrong:\n%s", normalized)
	}
	assertDoSchemaText(t, stripAppendix(normalized),
		"error: static validation failed (3 issue(s))\n"+
			"L1 doc: invalid arguments; the tool did not run. tool: expected string\n"+
			"L2 todo.add: invalid arguments; the tool did not run. missing required: title\n"+
			"L3 git.status: invalid arguments; the tool did not run. unknown argument: bad\n"+
			"\n--- trace (0 calls, 0ms) ---")

	// Uncaught runtime: the schema is omitted whole; the error line and both
	// trace entries (prior ok, refused error) survive unchanged.
	resp = runDo(t, s, key, "const args={bad:1}; ws.agenda.set({key:'sentinel',value:{x:1}});\nws.doc(args);")
	text = doResponseText(resp)
	normalized = normalizeDoSchemaDurations(text)
	if !responseIsError(resp) || len(text) > 1400 {
		t.Fatalf("runtime budget response: err=%v len=%d\n%s", responseIsError(resp), len(text), text)
	}
	if n := strings.Count(normalized, "... 1 inputSchema(s) omitted"); n != 1 {
		t.Fatalf("runtime omission notice wrong:\n%s", normalized)
	}
	assertDoSchemaText(t, stripAppendix(normalized),
		"error: L2: doc: invalid arguments; the tool did not run. unknown argument: bad\n"+
			"\n--- trace (2 calls, 0ms) ---\n"+
			"L1 agenda.set ok (0ms) agenda set: sentinel\n"+
			"L2 doc error (0ms) doc: invalid arguments; the tool did not run. unknown argument: bad")

	// When the one schema does fit, it is kept whole and the session-key
	// guidance stays whole in the flattened problem line ahead of it.
	resp = runDo(t, s, "", "const args={};\nws.git.status(args);")
	text = doResponseText(resp)
	normalized = normalizeDoSchemaDurations(text)
	if !responseIsError(resp) || len(text) > 1400 {
		t.Fatalf("fitting budget response: err=%v len=%d\n%s", responseIsError(resp), len(text), text)
	}
	assertDoSchemaAppendix(t, s, text, "git.status")
	if !strings.Contains(normalized, "error: L2: git.status: invalid arguments; the tool did not run. missing required: session_key Pass caller session_key on the outer ws/do call.\n") ||
		!strings.Contains(normalized, "L2 git.status error (0ms) git.status: invalid arguments; the tool did not run. missing required: session_key Pass caller session_key on the outer ws/do call.") {
		t.Fatalf("fitting-budget guidance/trace changed:\n%s", normalized)
	}
	if strings.Contains(normalized, "inputSchema(s) omitted") {
		t.Fatalf("fitting schema was omitted:\n%s", normalized)
	}
}
