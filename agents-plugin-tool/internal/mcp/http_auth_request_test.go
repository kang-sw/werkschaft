package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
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
