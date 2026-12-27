package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// routerEscalateCall is one call that reached the caller binding.
type routerEscalateCall struct{ id, key, note, summary string }

// routerEscalateSpy is a plain explorer binding that also answers the Lead
// hand-off with a scripted result and records every call reaching it.
// routerTestBinding alone has no RouterEscalate, so it stands for a binding
// that cannot escalate.
type routerEscalateSpy struct {
	*routerTestBinding
	result wsagent.RouterEscalationResult
	calls  []routerEscalateCall
}

func (b *routerEscalateSpy) RouterEscalate(id, key, note, summary string) wsagent.RouterEscalationResult {
	b.calls = append(b.calls, routerEscalateCall{id, key, note, summary})
	return b.result
}

func newRouterEscalateSpy(f *hostedKeyFixture) *routerEscalateSpy {
	return &routerEscalateSpy{routerTestBinding: &routerTestBinding{
		stubCallerBinding: stubCallerBinding{backend: wsagent.BackendClaude}, fakeTranscriptHost: newFakeTranscriptHost(),
		childKey: f.child, leadID: wsmailbox.ReplyID(f.hosted), root: f.root,
	}}
}

// routerEscalateExplorerHello is the plain explorer launch stamp with the
// production allowlist, which names the hand-off.
func routerEscalateExplorerHello(f *hostedKeyFixture) wsdashboard.ProxyHello {
	return wsdashboard.ProxyHello{Conversation: wsmailbox.ReplyID(f.child), Harness: wsagent.BackendClaude, ExecCutover: wsagent.BackendClaude, RouterExplore: true, Env: map[string]string{
		wsagent.EnvAgentSessionKey: f.child, wsagent.EnvAllowedTools: routerReadTools + "," + wsagent.RouterEscalateTool,
		wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
	}}
}

func routerEscalateServer(t *testing.T, f *hostedKeyFixture, binding CallerBindingReader, transcript TranscriptHost, h wsdashboard.ProxyHello) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Env: append(os.Environ(), EnvFromMap(h.Env)...), Harness: h.Harness, Conversation: h.Conversation,
		RouterExplore: h.RouterExplore, CallerBinding: binding, RecordReader: f.records, Transcript: transcript,
		ExecCutover: h.ExecCutover, NativeReadsRemoved: h.NativeReadsRemoved,
	})
	t.Cleanup(s.Close)
	return s
}

// routerEscalateInner runs name through every inner dispatch (ws/do
// preflight, ws/do, call) and reports whether any of them admitted it.
func routerEscalateInner(t *testing.T, s *Server, name string, args map[string]any) []string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, opts := range []dispatchOptions{{preflight: true, doInner: true}, {doInner: true}, {callInner: true}} {
		resp := s.callToolInternal(context.Background(), request{ID: json.RawMessage("1"), Params: raw}, opts)
		if !responseIsError(resp) {
			t.Errorf("inner %s (%+v) was admitted: %v", name, opts, resp)
		}
		texts = append(texts, doResponseText(resp))
	}
	return texts
}

// tsField is one property of a declared TypeScript object return.
type tsField struct {
	typ      string
	optional bool
}

// parseTSObject reads a flat `{ a: T; b?: U }` TypeScript object type.
func parseTSObject(t *testing.T, ts string) map[string]tsField {
	t.Helper()
	body, ok := strings.CutPrefix(strings.TrimSpace(ts), "{")
	body, ok2 := strings.CutSuffix(strings.TrimSpace(body), "}")
	if !ok || !ok2 {
		t.Fatalf("declared return %q is not an object type", ts)
	}
	out := map[string]tsField{}
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, typ, found := strings.Cut(part, ":")
		if !found {
			t.Fatalf("declared return property %q has no type", part)
		}
		name = strings.TrimSpace(name)
		field := tsField{typ: strings.TrimSpace(typ)}
		if n, opt := strings.CutSuffix(name, "?"); opt {
			name, field.optional = n, true
		}
		if _, dup := out[name]; dup {
			t.Fatalf("declared return repeats %s", name)
		}
		out[name] = field
	}
	return out
}

// routerEscalateDeclaredReturn is the declared TypeScript return of the
// tool, from the generated catalog that serves ws/doc and the code-mode
// declarations.
func routerEscalateDeclaredReturn(t *testing.T) (map[string]tsField, []string) {
	t.Helper()
	var entry ToolCatalogEntry
	for _, e := range generatedToolCatalogEntries() {
		if e.Name == wsagent.RouterEscalateTool {
			entry = e
		}
	}
	if entry.Name == "" {
		t.Fatal("router.escalate_to_lead is not declared")
	}
	// A concrete return carries no derived Go shape (decision (8044)).
	if entry.ReturnShape != "" {
		t.Fatalf("concrete return also carries a derived shape: %q", entry.ReturnShape)
	}
	fields := parseTSObject(t, entry.ReturnType)
	var statuses []string
	for _, lit := range strings.Split(fields["status"].typ, "|") {
		s, err := strconv.Unquote(strings.TrimSpace(lit))
		if err != nil {
			t.Fatalf("status %q is not a string literal union: %v", fields["status"].typ, err)
		}
		statuses = append(statuses, s)
	}
	return fields, statuses
}

// checkRouterEscalateReturn validates one tool reply against the declared
// TypeScript return and the status semantics, and decodes it.
func checkRouterEscalateReturn(t *testing.T, text string) wsagent.RouterEscalationResult {
	t.Helper()
	fields, statuses := routerEscalateDeclaredReturn(t)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatalf("reply %q is not a JSON object: %v", text, err)
	}
	for name := range raw {
		if _, declared := fields[name]; !declared {
			t.Fatalf("reply %q carries undeclared %s", text, name)
		}
	}
	for name, field := range fields {
		if _, present := raw[name]; !present && !field.optional {
			t.Fatalf("reply %q lacks required %s", text, name)
		}
	}
	var out struct {
		Escalated  *bool   `json:"escalated"`
		Status     *string `json:"status"`
		DeliveryID *string `json:"delivery_id"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || out.Escalated == nil || out.Status == nil {
		t.Fatalf("reply %q does not match escalated: boolean; status: string: %v", text, err)
	}
	if !slices.Contains(statuses, *out.Status) {
		t.Fatalf("reply status %q is not one of %v", *out.Status, statuses)
	}
	succeeded := *out.Status == wsagent.RouterEscalationSent || *out.Status == wsagent.RouterEscalationAlready
	if *out.Escalated != succeeded {
		t.Fatalf("reply %q: escalated=%v for status %s", text, *out.Escalated, *out.Status)
	}
	// A delivery_id names a delivery: present (non-empty) exactly when one
	// exists, and absent on failed and unavailable.
	if (out.DeliveryID != nil) != succeeded || out.DeliveryID != nil && *out.DeliveryID == "" {
		t.Fatalf("reply %q: delivery_id presence wrong for status %s", text, *out.Status)
	}
	res := wsagent.RouterEscalationResult{Escalated: *out.Escalated, Status: *out.Status}
	if out.DeliveryID != nil {
		res.DeliveryID = *out.DeliveryID
	}
	return res
}

func callRouterEscalate(t *testing.T, s *Server, args map[string]any) wsagent.RouterEscalationResult {
	t.Helper()
	text, failed := rigStudioCallTool(t, s, wsagent.RouterEscalateTool, args)
	if failed {
		t.Fatalf("escalate failed as a tool error: %s", text)
	}
	return checkRouterEscalateReturn(t, text)
}

// The declared TypeScript return and the Go result agree field by field,
// and every Go outcome a plain explorer can receive through the MCP server
// (including the handler's own unavailable) matches the declaration.
func TestRouterEscalateReturnParity(t *testing.T) {
	fields, statuses := routerEscalateDeclaredReturn(t)
	want := []string{wsagent.RouterEscalationSent, wsagent.RouterEscalationAlready, wsagent.RouterEscalationFailed, wsagent.RouterEscalationUnavailable}
	if !slices.Equal(statuses, want) {
		t.Fatalf("declared statuses %v, Go statuses %v", statuses, want)
	}
	goType := reflect.TypeOf(wsagent.RouterEscalationResult{})
	if goType.NumField() != len(fields) {
		t.Fatalf("Go result has %d fields, declared return %d", goType.NumField(), len(fields))
	}
	for i := range goType.NumField() {
		sf := goType.Field(i)
		tag := strings.Split(sf.Tag.Get("json"), ",")
		field, ok := fields[tag[0]]
		if !ok {
			t.Fatalf("Go field %s (%s) is not declared", sf.Name, tag[0])
		}
		if omit := slices.Contains(tag[1:], "omitempty"); omit != field.optional {
			t.Fatalf("%s: Go omitempty=%v, TS optional=%v", tag[0], omit, field.optional)
		}
		switch sf.Type.Kind() {
		case reflect.Bool:
			if field.typ != "boolean" {
				t.Fatalf("%s: Go bool declared as %s", tag[0], field.typ)
			}
		case reflect.String:
			if field.typ != "string" && tag[0] != "status" {
				t.Fatalf("%s: Go string declared as %s", tag[0], field.typ)
			}
		default:
			t.Fatalf("%s: unexpected Go kind %s", tag[0], sf.Type.Kind())
		}
	}

	f := newHostedKeyFixture(t)
	spy := newRouterEscalateSpy(f)
	s := routerEscalateServer(t, f, spy, spy.routerTestBinding, routerEscalateExplorerHello(f))
	for _, res := range []wsagent.RouterEscalationResult{
		{Escalated: true, Status: wsagent.RouterEscalationSent, DeliveryID: "20261225T120000.000000000Z-0123abcd"},
		{Escalated: true, Status: wsagent.RouterEscalationAlready, DeliveryID: "20261225T120000.000000000Z-0123abcd"},
		{Status: wsagent.RouterEscalationFailed},
		{Status: wsagent.RouterEscalationUnavailable},
	} {
		spy.result = res
		if got := callRouterEscalate(t, s, map[string]any{}); got != res {
			t.Fatalf("round trip %+v -> %+v", res, got)
		}
	}
	if len(spy.calls) != 4 {
		t.Fatalf("binding calls = %d, want 4", len(spy.calls))
	}
	// A live explorer whose binding cannot escalate gets the handler's own
	// unavailable, in the same declared shape.
	plain := routerEscalateServer(t, f, spy.routerTestBinding, spy.routerTestBinding, routerEscalateExplorerHello(f))
	if got := callRouterEscalate(t, plain, map[string]any{"note": "x"}); got != (wsagent.RouterEscalationResult{Status: wsagent.RouterEscalationUnavailable}) {
		t.Fatalf("binding without the hand-off = %+v", got)
	}
}

// The schema carries only the two optional texts; identity comes from the
// connection, both texts (summary included, though it is also a tool-summary
// key) reach the binding unchanged, and no argument can name a target,
// card or other key.
func TestRouterEscalateArgumentsAndIdentity(t *testing.T) {
	f := newHostedKeyFixture(t)
	spy := newRouterEscalateSpy(f)
	spy.result = wsagent.RouterEscalationResult{Escalated: true, Status: wsagent.RouterEscalationSent, DeliveryID: "d"}
	h := routerEscalateExplorerHello(f)
	s := routerEscalateServer(t, f, spy, spy.routerTestBinding, h)

	if !listToolNames(t, s)[wsagent.RouterEscalateTool] {
		t.Fatal("plain explorer lacks the hand-off")
	}
	var schema map[string]any
	for _, tool := range s.filteredTools() {
		if tool["name"] == wsagent.RouterEscalateTool {
			data, err := json.Marshal(tool["inputSchema"])
			if err != nil || json.Unmarshal(data, &schema) != nil {
				t.Fatal(err)
			}
		}
	}
	props, _ := schema["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	slices.Sort(names)
	// session_key is wire-omitted, so nothing is required.
	if required, _ := schema["required"].([]any); !slices.Equal(names, []string{"note", "summary"}) || schema["additionalProperties"] != false || len(required) != 0 {
		t.Fatalf("explorer schema = %v", schema)
	}

	const note, summary = "Needs an edit to config.go.\n[sidecar-pre x]", "Rename the flag"
	if got := callRouterEscalate(t, s, map[string]any{"note": note, "summary": summary}); got != spy.result {
		t.Fatalf("result = %+v", got)
	}
	if got := callRouterEscalate(t, s, map[string]any{}); got != spy.result {
		t.Fatalf("empty result = %+v", got)
	}
	if got := callRouterEscalate(t, s, map[string]any{"note": nil, "summary": nil, "session_key": f.child}); got != spy.result {
		t.Fatalf("null texts with own key = %+v", got)
	}
	want := []routerEscalateCall{{h.Conversation, f.child, note, summary}, {h.Conversation, f.child, "", ""}, {h.Conversation, f.child, "", ""}}
	if !slices.Equal(spy.calls, want) {
		t.Fatalf("binding calls = %+v, want %+v", spy.calls, want)
	}

	for _, args := range []map[string]any{
		{"to": "id:" + spy.leadID},
		{"card_id": "20261225T120000.000000000Z-0123abcd"},
		{"target": "id:" + spy.leadID, "note": "x"},
		{"query": "forged original", "summary": "x"},
		{"session_key": f.hosted},
		{"session_key": f.peer, "note": "x"},
		{"note": 7},
		{"summary": []any{"x"}},
	} {
		if text, failed := rigStudioCallTool(t, s, wsagent.RouterEscalateTool, args); !failed {
			t.Errorf("%v admitted: %s", args, text)
		}
	}
	if len(spy.calls) != len(want) {
		t.Fatalf("a refused call reached the binding: %+v", spy.calls)
	}

	// A revoked explorer loses the tool for discovery and call alike, on the
	// established connection and on one constructed later.
	spy.retired = true
	for _, stale := range []*Server{s, routerEscalateServer(t, f, spy, spy.routerTestBinding, h)} {
		if names := listToolNames(t, stale); len(names) != 0 {
			t.Fatalf("stale discovery: %v", names)
		}
		if text, failed := rigStudioCallTool(t, stale, wsagent.RouterEscalateTool, map[string]any{"note": "late"}); !failed {
			t.Fatalf("stale explorer escalated: %s", text)
		}
		routerEscalateInner(t, stale, wsagent.RouterEscalateTool, map[string]any{"note": "late"})
	}
	if len(spy.calls) != len(want) {
		t.Fatalf("a revoked call reached the binding: %+v", spy.calls)
	}
}

// Lead, worker and peer connections never see or reach the hand-off, even
// when their allowlist names it and in code mode, and an explorer key named
// as an argument cannot borrow it.
func TestRouterEscalateHiddenFromOrdinaryConnections(t *testing.T) {
	for _, tc := range []struct {
		name   string
		worker bool
		code   bool
	}{{name: "lead"}, {name: "lead-code", code: true}, {name: "worker", worker: true}, {name: "worker-code", worker: true, code: true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostedKeyFixture(t)
			spy := newRouterEscalateSpy(f)
			key := f.hosted
			allow := []string{wsagent.RouterEscalateTool, "fs.read", "do", "doc", "call", "mailbox.send"}
			if tc.worker {
				key = f.child
				t.Setenv(wsagent.EnvPermissionLevel, string(wsagent.PermissionReadOnly))
			}
			t.Setenv(envAllowedTools, strings.Join(allow, ","))
			s := hostedTranscriptServer(t, f, key, spy.routerTestBinding)
			s.callerBinding = spy
			if tc.code {
				enableCatalogMode(t, s, f.hosted)
				if !s.codeModeEnabled() {
					t.Fatal("code mode did not engage")
				}
				state := catalogResponseText(t, s.handleWorkflowState(nil, map[string]any{"session_key": key}))
				if !strings.Contains(state, "<tool-catalog ") || strings.Contains(state, "escalate_to_lead") {
					t.Fatalf("code-mode catalog exposed the hand-off or lacks a catalog: %s", state)
				}
			}
			if s.toolAllowed(wsagent.RouterEscalateTool) {
				t.Fatal("toolAllowed admitted the hand-off")
			}
			if listToolNames(t, s)[wsagent.RouterEscalateTool] {
				t.Fatal("tools/list exposed the hand-off")
			}
			if text, failed := rigStudioCallTool(t, s, "doc", map[string]any{"tool": wsagent.RouterEscalateTool, "session_key": key}); !failed && strings.Contains(text, "owning lead") {
				t.Fatalf("ws/doc disclosed the hand-off: %s", text)
			}
			for _, args := range []map[string]any{{}, {"note": "x", "session_key": key}, {"session_key": f.child}} {
				if text, failed := rigStudioCallTool(t, s, wsagent.RouterEscalateTool, args); !failed {
					t.Fatalf("direct call %v admitted: %s", args, text)
				}
				routerEscalateInner(t, s, wsagent.RouterEscalateTool, args)
			}
			if len(spy.calls) != 0 {
				t.Fatalf("an ordinary connection reached the binding: %+v", spy.calls)
			}
		})
	}
}

// The board executor is a router connection too, but never a plain
// explorer: whatever its allowlist names, it neither sees nor reaches the
// hand-off, its prompt never mentions it, and the board Lead lacks it.
func TestRouterEscalateHiddenFromBoardExecutor(t *testing.T) {
	f := newBoardRouteFixture(t, "sidecar-pre")
	w, _ := f.route(t, wsinbox.Entry{Parts: []string{"Record the design decision."}, WhiteboardFirst: true})
	if strings.Contains(strings.Join(w.proc.sent(), "\n"), "escalate_to_lead") {
		t.Fatal("board executor prompt mentions the hand-off")
	}
	h := w.hello
	h.Env = map[string]string{}
	for k, v := range w.hello.Env {
		h.Env[k] = v
	}
	h.Env[wsagent.EnvAllowedTools] += "," + wsagent.RouterEscalateTool
	widened := f.connectWorker(t, h)
	for _, s := range []*Server{w.Server, widened, f.server} {
		if s.toolAllowed(wsagent.RouterEscalateTool) || listToolNames(t, s)[wsagent.RouterEscalateTool] {
			t.Fatal("a board connection lists the hand-off")
		}
		if text, failed := rigStudioCallTool(t, s, wsagent.RouterEscalateTool, map[string]any{"note": "x"}); !failed {
			t.Fatalf("board connection escalated: %s", text)
		}
		routerEscalateInner(t, s, wsagent.RouterEscalateTool, map[string]any{"note": "x"})
	}
	if _, ok := f.host.RouterExploreLead(w.id, w.key); ok {
		t.Fatal("board executor gained the explorer relation")
	}
	if res := f.host.RouterEscalate(w.id, w.key, "x", ""); res != (wsagent.RouterEscalationResult{Status: wsagent.RouterEscalationUnavailable}) {
		t.Fatalf("runner escalated a board executor: %+v", res)
	}
	w.proc.events <- wsagent.Event{TurnEnd: true, ModelFailure: "executor refused"}
	f.settledCard(t, w)
}

// A live plain explorer launched by the real runner reaches the runner
// through the MCP server: the hand-off is listed, its outcomes follow the
// declared return, the Lead wakes with the trusted original and the
// untrusted texts, general mail stays closed, and a settled turn is
// unavailable.
func TestRouterEscalateLiveExplorer(t *testing.T) {
	f := newExecuteInputLead(t)
	f.host.SetUserRouter(routerExplorePool{}, nil)
	lead := wsmailbox.ReplyID(f.key)
	if _, err := f.host.SetUserMessagePreRouter(lead, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	const query = "Please rename the retry flag in config.go and ship it."
	entry := wsinbox.Entry{User: true, Parts: []string{query}}
	route := f.host.ClassifyPageInput(ctx, lead, entry)
	if route == nil || !route.Admit(wsinbox.Record{Name: "20261225T120000.000000000Z-0123abcd.json", Entry: entry}) {
		t.Fatal("exploration unavailable")
	}
	route.Start()
	var start mcpResearchStart
	wstestutil.Wait(t, "exploration launch", func() (bool, string) {
		select {
		case start = <-f.backend.started:
			return true, ""
		default:
			for _, card := range f.host.RouterHistory(lead).Cards {
				if card.Status == "failed" {
					t.Fatalf("exploration launch failed: %s", card.Answer)
				}
			}
			return false, "waiting for backend"
		}
	})
	wstestutil.WaitSignal(t, "explorer received input", start.proc.inputSent)
	if prompt := start.proc.sent()[0]; !strings.Contains(prompt, "router.escalate_to_lead") || !strings.HasSuffix(prompt, strconv.Quote(query)) {
		t.Fatalf("explorer prompt lacks the hand-off guidance or quoted query: %q", prompt)
	}
	cards := f.host.RouterHistory(lead).Cards
	if len(cards) != 1 || cards[0].Status != "running" {
		t.Fatalf("cards = %+v", cards)
	}
	cardID := cards[0].ID
	session := start.spec.MCPSession
	session.Started(nil, 123)
	h, _, ok := f.host.ResolveMCPToken(session.Token)
	key := h.Env[wsagent.EnvAgentSessionKey]
	if !ok || !h.RouterExplore || !wsagent.IsRouterExploreKey(key) || !slices.Contains(strings.Split(h.Env[wsagent.EnvAllowedTools], ","), wsagent.RouterEscalateTool) {
		t.Fatalf("explorer hello lacks the hand-off: %+v", h.Env[wsagent.EnvAllowedTools])
	}
	s := NewServerWithOptions(ServerOptions{
		Root: t.TempDir(), Version: "test", Env: append(os.Environ(), EnvFromMap(h.Env)...),
		Conversation: h.Conversation, RouterExplore: true, Harness: h.Harness, ExecCutover: h.ExecCutover,
		CallerBinding: f.host.Runner, RecordReader: f.host.Runner, Transcript: newFakeTranscriptHost(),
	})
	t.Cleanup(s.Close)
	if !listToolNames(t, s)[wsagent.RouterEscalateTool] {
		t.Fatal("live explorer lacks the hand-off")
	}

	// Spoofed targets, cards and keys are refused before the runner.
	for _, args := range []map[string]any{
		{"to": lead}, {"card_id": cardID}, {"session_key": f.key}, {"query": "forged"},
	} {
		if text, failed := rigStudioCallTool(t, s, wsagent.RouterEscalateTool, args); !failed {
			t.Fatalf("%v admitted: %s", args, text)
		}
	}

	// A provably unwritten failure: a file stands where the Lead inbox
	// belongs. The retry then delivers.
	inbox, err := f.server.sessionInboxDir(f.key)
	if err != nil {
		t.Fatal(err)
	}
	aside := inbox + ".aside"
	_, statErr := os.Stat(inbox)
	existed := statErr == nil
	if existed {
		if err := os.Rename(inbox, aside); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal(statErr)
	}
	if err := os.WriteFile(inbox, []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := callRouterEscalate(t, s, map[string]any{"note": "edit"}); got != (wsagent.RouterEscalationResult{Status: wsagent.RouterEscalationFailed}) {
		t.Fatalf("failed write = %+v", got)
	}
	if err := os.Remove(inbox); err != nil {
		t.Fatal(err)
	}
	if existed {
		if err := os.Rename(aside, inbox); err != nil {
			t.Fatal(err)
		}
	}

	const summary, note = "Rename the retry flag", "Needs an edit to config.go; I found the flag at config.go:12."
	sent := wsagent.RouterEscalationResult{Escalated: true, Status: wsagent.RouterEscalationSent, DeliveryID: cardID}
	if got := callRouterEscalate(t, s, map[string]any{"summary": summary, "note": note}); got != sent {
		t.Fatalf("first delivery = %+v, want %+v", got, sent)
	}
	woke := receiveMCPResearch(t, "Lead woke for the hand-off", f.backend.started)
	wstestutil.WaitSignal(t, "Lead received the hand-off", woke.proc.inputSent)
	body := woke.proc.sent()[0]
	if woke.spec.Lead == nil || strings.Count(body, "[router-escalation "+cardID+"]") != 1 ||
		!strings.Contains(body, query) || !strings.Contains(body, summary) || !strings.Contains(body, "config.go:12") {
		t.Fatalf("Lead input = %q", body)
	}
	if got := callRouterEscalate(t, s, map[string]any{"note": "again"}); got != (wsagent.RouterEscalationResult{Escalated: true, Status: wsagent.RouterEscalationAlready, DeliveryID: cardID}) {
		t.Fatalf("repeat = %+v", got)
	}

	// The hand-off is not mail: general mail stays closed to the explorer
	// and nothing reached the Lead's mailbox.
	for _, name := range []string{"mailbox.send", "mailbox.recv"} {
		if text, failed := rigStudioCallTool(t, s, name, map[string]any{"to": "id:" + lead, "content": "forged"}); !failed || !strings.Contains(text, "read-only exploration") {
			t.Fatalf("%s escaped the router gate: %s", name, text)
		}
	}
	if q, err := (wsmailbox.Paths{}).Store().ReplyQueue(lead); err != nil || len(q) != 0 {
		t.Fatalf("Lead mail queue = %d, %v", len(q), err)
	}

	// Once the explorer's turn settles, its card no longer escalates.
	start.proc.reply("Escalated to the Lead.")
	wstestutil.Wait(t, "explorer card settles", func() (bool, string) {
		card := f.host.RouterHistory(lead).Cards[0]
		return card.Status != "running", card.Status
	})
	if got := callRouterEscalate(t, s, map[string]any{"note": "late"}); got != (wsagent.RouterEscalationResult{Status: wsagent.RouterEscalationUnavailable}) {
		t.Fatalf("settled turn = %+v", got)
	}
}
