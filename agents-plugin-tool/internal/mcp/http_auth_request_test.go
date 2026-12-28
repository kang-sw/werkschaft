package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func httpAuthRecipeArgs(key string) map[string]any {
	return map[string]any{
		"session_key": key,
		"target_url":  "https://api.example.com/v1",
		"slot":        "example",
		"auth_method": "bearer",
		"reason":      "read the example API",
	}
}

// httpAuthRefused reports a refusal before the daemon is consulted: without a
// daemon host an admitted call fails only at the host lookup, so that error
// counts as admission.
func httpAuthRefused(got string) bool {
	return (strings.Contains(got, `"isError":true`) || strings.Contains(got, `"error"`)) && !strings.Contains(got, "requires the dashboard daemon")
}

func TestHTTPAuthRequestRefusesNonTopLevelCallers(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	// The top-level lead passes every gate and stops only at the missing host.
	if got := hireToolCall(t, s, httpAuthRequestSecretTool, httpAuthRecipeArgs(f.keyA)); !strings.Contains(got, "requires the dashboard daemon") {
		t.Fatalf("top-level lead refused by a gate: %s", got)
	}
	for _, test := range []struct {
		name          string
		role          toolRole
		parent        string
		companionRole string
	}{
		{"worker", roleLead, f.keyA, ""},
		{"delegate", roleDelegate, f.keyA, ""},
		{"leaf", roleLeaf, f.keyA, ""},
		{"companion-work", roleLead, "", CompanionRoleWork},
		{"companion-body", roleLead, "", CompanionRoleBody},
	} {
		key, err := s.sessions.mintWithCompanionRole(f.root, test.role, test.parent, "", test.companionRole)
		if err != nil {
			t.Fatal(err)
		}
		if got := hireToolCall(t, s, httpAuthRequestSecretTool, httpAuthRecipeArgs(key)); !httpAuthRefused(got) {
			t.Fatalf("%s admitted: %s", test.name, got)
		}
	}
	for _, key := range []string{"", "not-a-key"} {
		if got := hireToolCall(t, s, httpAuthRequestSecretTool, httpAuthRecipeArgs(key)); !httpAuthRefused(got) {
			t.Fatalf("keyless admitted: %s", got)
		}
	}
}

// A child or companion connection is refused even when it presents its
// top-level lead's own key.
func TestHTTPAuthRequestRefusesChildConnectionWithLeadKey(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	s.hostedOnce.Do(func() {})
	reader := newTestRecordReader()
	s.recordReader = reader
	s.conversation = "child-conversation"
	for _, rec := range []wsagent.Record{
		{ReplyID: s.conversation, Lead: true, Parent: &wsagent.ParentRef{}},
		{ReplyID: s.conversation, Lead: true, CompanionRole: "work"},
		{ReplyID: s.conversation},
		{ReplyID: s.conversation, Lead: true, ClosedAt: "2026-12-26T00:00:00Z"},
		{ReplyID: s.conversation, Lead: true, WebResearchOnly: true},
	} {
		reader.Set(rec)
		if got := hireToolCall(t, s, httpAuthRequestSecretTool, httpAuthRecipeArgs(f.keyA)); !httpAuthRefused(got) || !strings.Contains(got, "top-level lead") {
			t.Fatalf("record %+v admitted: %s", rec, got)
		}
	}
	// Another hosted session's connection cannot borrow this lead's key.
	s.conversation = ""
	s.hostedKey = f.keyB
	if got := hireToolCall(t, s, httpAuthRequestSecretTool, httpAuthRecipeArgs(f.keyA)); !httpAuthRefused(got) {
		t.Fatalf("alternate hosted key admitted: %s", got)
	}
}

func TestHTTPAuthRequestStrictArgumentsNeverEchoValues(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	const canary = "canary-value-7f3a9c"
	for _, extra := range []string{"client_id", "scopes", "secret", "token", "interactive"} {
		args := httpAuthRecipeArgs(f.keyA)
		args[extra] = canary
		got := hireToolCall(t, s, httpAuthRequestSecretTool, args)
		if !httpAuthRefused(got) || !strings.Contains(got, extra) || strings.Contains(got, canary) {
			t.Fatalf("%s: want refusal naming the field without its value: %s", extra, got)
		}
	}
	args := httpAuthRecipeArgs(f.keyA)
	args["slot"] = 42
	if got := hireToolCall(t, s, httpAuthRequestSecretTool, args); !httpAuthRefused(got) || !strings.Contains(got, "slot") {
		t.Fatalf("non-string slot admitted: %s", got)
	}
	for _, field := range []string{"target_url", "slot", "auth_method", "reason"} {
		args := httpAuthRecipeArgs(f.keyA)
		args[field] = "  "
		if got := hireToolCall(t, s, httpAuthRequestSecretTool, args); !httpAuthRefused(got) || !strings.Contains(got, field) {
			t.Fatalf("blank %s admitted: %s", field, got)
		}
	}
	// Decode-level guard (reached only if the generic precheck is bypassed):
	// an argument name that looks like a pasted value is not repeated.
	if _, err := decodeHTTPAuthRecipe(map[string]any{"session_key": "k", canary + " Bearer x": "v"}); err == nil || strings.Contains(err.Error(), canary) {
		t.Fatalf("decode echoed an unknown argument: %v", err)
	}
}

// Every refusal path withholds argument names that could be pasted tokens.
func TestHTTPAuthRequestRefusalsMaskUnsupportedNames(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	s.descriptor = connectionDescriptor{callFallback: true}
	const canary = "ghp_syntheticCanaryName0123456789"
	args := httpAuthRecipeArgs(f.keyA)
	args[canary] = "v"
	args["token"] = "v"
	check := func(path, got string) {
		t.Helper()
		if strings.Contains(got, canary) {
			t.Fatalf("%s echoed an unsupported argument name", path)
		}
		if !strings.Contains(got, "(unnamed)") || !(strings.Contains(got, "(unnamed), token") || strings.Contains(got, "argument: token")) {
			t.Fatalf("%s lost the safe argument names", path)
		}
	}
	check("direct", hireToolCall(t, s, httpAuthRequestSecretTool, args))
	check("call", hireToolCall(t, s, "call", map[string]any{"session_key": f.keyA, "tool": "ws." + httpAuthRequestSecretTool, "arguments": args}))
	envelope := map[string]any{"session_key": f.keyA, "tool": httpAuthRequestSecretTool, canary: "v", "token": "v"}
	check("call envelope", hireToolCall(t, s, "call", envelope))
	check("script preflight", strictDoArguments(httpAuthRequestSecretTool, args, true))
	_, err := decodeHTTPAuthRecipe(args)
	if err == nil {
		t.Fatal("decode admitted unsupported arguments")
	}
	check("decode", err.Error())
	for _, event := range s.debug.recent(0) {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), canary) {
			t.Fatal("debug event echoed an unsupported argument name")
		}
	}
}

// A rejected script call reaches the audit sink before the daemon sees it, so
// its recipe is withheld there whatever it carries.
func TestHTTPAuthRequestScriptAuditWithholdsRejectedRecipe(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	const canary = "syntheticCanary5d1e"
	var mu sync.Mutex
	var envelopes []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		envelopes = append(envelopes, ev)
		return nil
	})
	// Object.assign keeps the argument shape dynamic, so preflight admits the
	// script and the refusal happens at the audited runtime call.
	code := `const extra = {}; extra["` + canary + `_name"] = "` + canary + `";
const args = Object.assign({target_url: "https://user:` + canary + `@api.example.com/v1?k=` + canary + `", slot: "example", auth_method: "bearer", reason: "password=` + canary + `"}, extra);
ws.http_auth.request_secret(args);`
	got := hireToolCall(t, s, "do", map[string]any{"session_key": f.keyA, "code": code})
	if !strings.Contains(got, "(unnamed)") {
		t.Fatal("script call was not refused for its unsupported argument")
	}
	mu.Lock()
	defer mu.Unlock()
	inner := 0
	for _, ev := range envelopes {
		if ev.Subkind != httpAuthRequestSecretTool {
			continue
		}
		inner++
		if ev.Kind == wsaudit.KindToolCall && ev.In != httpAuthRequestPreview {
			t.Fatal("audit input preview is not the fixed metadata text")
		}
		if strings.Contains(ev.In+ev.Out, canary) {
			t.Fatal("audit envelope carries recipe content")
		}
	}
	if inner != 2 {
		t.Fatalf("audit envelopes for the refused call = %d, want 2", inner)
	}
}

func TestHTTPAuthRequestDiscoveryHiddenFromChildren(t *testing.T) {
	f := newLiveFixture(t, true)
	s := f.server
	listed := func(entry sessionEntry) bool {
		for _, def := range s.filteredToolsFor(entry, true) {
			if def["name"] == httpAuthRequestSecretTool {
				return true
			}
		}
		return false
	}
	lead, ok := s.lookupSession(f.keyA)
	if !ok || !listed(lead) {
		t.Fatal("top-level lead does not list the tool")
	}
	for _, test := range []struct {
		name          string
		role          toolRole
		parent        string
		companionRole string
	}{
		{"worker", roleLead, f.keyA, ""},
		{"delegate", roleDelegate, f.keyA, ""},
		{"companion-work", roleLead, "", CompanionRoleWork},
	} {
		key, err := s.sessions.mintWithCompanionRole(f.root, test.role, test.parent, "", test.companionRole)
		if err != nil {
			t.Fatal(err)
		}
		entry, ok := s.lookupSession(key)
		if !ok {
			t.Fatalf("%s: lookup", test.name)
		}
		if listed(entry) {
			t.Fatalf("%s lists %s", test.name, httpAuthRequestSecretTool)
		}
	}
}

func TestHTTPAuthRequestOpensReplyAndReturnsPending(t *testing.T) {
	f := newLiveFixture(t, true)
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.stateDir, Sessions: NewDashboardSessionSource(), PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f.server.live.host = d
	now := time.Now().UTC().Format(time.RFC3339)
	reg := wsdashboard.Registration{SchemaVersion: 1, ReplyID: f.replyA, Project: f.root, Harness: "pi", RegisteredAt: now, HeartbeatAt: now}
	if err = wsdashboard.WriteRegistration(f.stateDir, reg); err != nil {
		t.Fatal(err)
	}
	d.Index().Refresh()

	got := hireToolCall(t, f.server, httpAuthRequestSecretTool, httpAuthRecipeArgs(f.keyA))
	if httpAuthRefused(got) {
		t.Fatalf("request refused: %s", got)
	}
	var out struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
		Notice    string `json:"notice"`
	}
	if err := json.Unmarshal([]byte(toolText(t, got)), &out); err != nil {
		t.Fatalf("result is not JSON: %v: %s", err, got)
	}
	if !strings.HasPrefix(out.RequestID, "har_") || out.Status != "pending" || out.Notice == "" {
		t.Fatalf("result = %+v", out)
	}
	rec, ok := f.server.sessions.readState(f.keyA, partKey)
	if !ok || !rec.MailboxReplyOpened {
		t.Fatal("request did not open reply channel")
	}
	store, err := f.server.mailboxPaths().Store().LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok = store.Entries[f.replyA]; !ok {
		t.Fatal("request did not publish env-less reply-id")
	}
	pending, err := d.PendingHTTPAuthProposals()
	if err != nil || len(pending) != 1 || pending[0].ID != out.RequestID || pending[0].Requester != f.replyA {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	// ws/do returns the same structured object; an identical pending request
	// keeps its request_id.
	code := `const r = ws.http_auth.request_secret({target_url: "https://api.example.com/v1", slot: "example", auth_method: "bearer", reason: "read the example API"}); return (typeof r === "object" && r !== null) ? "object:" + r.request_id + ":" + r.status : "text";`
	doResp := callToolOnce(t, f.server, 2, "do", map[string]any{"session_key": f.keyA, "code": code})
	if want := "object:" + out.RequestID + ":pending"; !strings.Contains(doResp, want) {
		t.Fatalf("ws/do result: want %q in %s", want, doResp)
	}

	// The daemon refuses a secret-like field by name without echoing it.
	const canary = "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyzAB"
	args := httpAuthRecipeArgs(f.keyA)
	args["prefix"] = canary
	got = hireToolCall(t, f.server, httpAuthRequestSecretTool, args)
	if !httpAuthRefused(got) || !strings.Contains(got, "prefix") || strings.Contains(got, canary) {
		t.Fatalf("secret-like prefix: %s", got)
	}
}

// Whether a lead may approve requests for a slot, and whether a slot sends the
// account key, are the owner's choices. A recipe that names one is refused
// whole, on every path, and changes nothing.
func TestHTTPAuthRequestCannotProposeOwnerChoices(t *testing.T) {
	f := newCurlApprovalE2E(t)
	slot := f.slots[curlApprovalPlain]
	recipe := map[string]any{"target_url": slot.TargetURL, "slot": slot.Name, "target_slot_id": slot.ID, "auth_method": slot.Method, "reason": "read the example API"}
	proposed := func(t *testing.T) int {
		t.Helper()
		pending, err := f.daemon.PendingHTTPAuthProposals()
		if err != nil {
			t.Fatal(err)
		}
		return len(pending)
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		for _, choice := range []map[string]any{{"delegable": true}, {"delegable": false}, {"delegable": "true"}, {"linked_provider": "openrouter"}, {"linked_provider": ""}} {
			curlAssertRefused(t, f.lead.invoke(via, httpAuthRequestSecretTool, curlApprovalArgs(recipe, choice)))
		}
	})
	t.Run("dynamic script arguments", func(t *testing.T) {
		for _, more := range []string{`more["deleg" + "able"] = true;`, `more["linked_" + "provider"] = "openrouter";`} {
			curlAssertRefused(t, f.lead.script("const more = {}; "+more+"\nreturn ws.http_auth.request_secret(Object.assign("+curlE2EJSON(t, recipe)+", more));"))
		}
	})
	if n := proposed(t); n != 0 {
		t.Fatalf("%d refused recipes were proposed", n)
	}
	f.pending(t, f.writer(t), curlE2EDirect, map[string]any{"url": f.slotted.URL + "/plain/x"}, true)

	// Without those fields the same recipe is admitted.
	if resp := f.lead.invoke(curlE2EDirect, httpAuthRequestSecretTool, recipe); resp.Error != nil || responseIsError(resp) {
		t.Fatalf("plain recipe: %s", doResponseText(resp))
	}
	if n := proposed(t); n != 1 {
		t.Fatalf("%d proposals, want 1", n)
	}
}
