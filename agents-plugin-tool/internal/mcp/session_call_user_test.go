package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type callUserHostStub struct {
	requests []UserAlertRequest
	result   UserAlertResult
	err      error
}

func (h *callUserHostStub) CallUser(_ context.Context, req UserAlertRequest) (UserAlertResult, error) {
	h.requests = append(h.requests, req)
	return h.result, h.err
}

func callUserResponse(t *testing.T, s *Server, args map[string]any) response {
	t.Helper()
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), sessionCallUserTool, args, nil))
}

func TestSessionCallUserResponses(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"delivered", "queued"} {
		for _, format := range []string{"", "text", "json"} {
			for _, alarm := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/alarm=%t", status, format, alarm), func(t *testing.T) {
					s, key := newParallelDoTestServer(t)
					count := 0
					if status == "delivered" {
						count = 3
					}
					disarmed := alarm && status == "delivered"
					h := &callUserHostStub{result: UserAlertResult{AlertID: "alert-1", Status: status, DeliveredTo: count, AlarmDisarmed: disarmed}}
					s.userAlerts = h
					args := map[string]any{"session_key": " " + key + " ", "message": "  Ready now  ", "title": " Result ", "topic": "topic-7"}
					if format != "" {
						args["format"] = format
					}
					if alarm {
						args["alarm_id"] = " alarm-2 "
						args["urgency"] = "alarm"
					}
					resp := callUserResponse(t, s, args)
					if responseIsError(resp) {
						t.Fatal(doResponseText(resp))
					}
					if len(h.requests) != 1 {
						t.Fatalf("requests: %+v", h.requests)
					}
					want := UserAlertRequest{ReplyID: wsmailbox.ReplyID(key), Message: "Ready now", Title: "Result", Topic: "topic-7", Urgency: "normal"}
					if alarm {
						want.AlarmID = "alarm-2"
						want.Urgency = "alarm"
					}
					if h.requests[0] != want {
						t.Fatalf("request %+v, want %+v", h.requests[0], want)
					}
					text := doResponseText(resp)
					if format == "json" {
						var got map[string]any
						if err := json.Unmarshal([]byte(text), &got); err != nil {
							t.Fatal(err, text)
						}
						if got["alert_id"] != "alert-1" || got["status"] != status || got["delivered_to"] != float64(count) || got["urgency"] != want.Urgency {
							t.Fatal(got)
						}
						value, present := got["alarm_disarmed"]
						if present != alarm || (present && value != disarmed) {
							t.Fatal(got)
						}
					} else {
						for _, field := range []string{"alert_id: alert-1", "status: " + status, fmt.Sprintf("delivered_to: %d", count), "urgency: " + want.Urgency} {
							if !strings.Contains(text, field) {
								t.Fatal(text)
							}
						}
						if strings.Contains(text, "alarm_disarmed") != alarm {
							t.Fatal(text)
						}
						if alarm && !strings.Contains(text, fmt.Sprintf("alarm_disarmed: %t", disarmed)) {
							t.Fatal(text)
						}
					}
				})
			}
		}
	}
}

func TestSessionCallUserValidation(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	h := &callUserHostStub{result: UserAlertResult{AlertID: "a", Status: "queued"}}
	s.userAlerts = h
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"missing message", map[string]any{}},
		{"blank", map[string]any{"message": " \n\t "}},
		{"message runes", map[string]any{"message": strings.Repeat("界", 1001)}},
		{"title runes", map[string]any{"title": strings.Repeat("界", 201)}},
		{"topic bytes", map[string]any{"topic": strings.Repeat("界", 86)}},
		{"urgency", map[string]any{"urgency": "urgent"}},
		{"format", map[string]any{"format": "xml"}},
		{"message type", map[string]any{"message": 42}},
		{"unknown", map[string]any{"reply_id": "another-lead"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"session_key": key, "message": "Ready"}
			if tc.name == "missing message" {
				delete(args, "message")
			}
			for k, v := range tc.args {
				args[k] = v
			}
			if resp := callUserResponse(t, s, args); !responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
		})
	}
	if len(h.requests) != 0 {
		t.Fatalf("invalid calls reached host: %+v", h.requests)
	}
	resp := callUserResponse(t, s, map[string]any{"session_key": key, "message": " " + strings.Repeat("界", 1000) + " ", "title": strings.Repeat("界", 200), "topic": " \t" + strings.Repeat("a", 256) + "\n "})
	if responseIsError(resp) || len(h.requests) != 1 {
		t.Fatal(doResponseText(resp))
	}
	if h.requests[0].Topic != strings.Repeat("a", 256) {
		t.Fatalf("topic was not trimmed before validation: %q", h.requests[0].Topic)
	}
	h.err = errors.New("sink failed")
	resp = callUserResponse(t, s, map[string]any{"session_key": key, "message": "Ready", "alarm_id": "a"})
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "sink failed") {
		t.Fatal(doResponseText(resp))
	}
}

func TestSessionCallUserLeadGates(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	h := &callUserHostStub{}
	s.userAlerts = h
	if !isLeadOnlyTool(sessionCallUserTool) || slices.Contains(wsagent.ChildSafeWSTools, sessionCallUserTool) {
		t.Fatal("lead-only loadout changed")
	}
	for _, tc := range []struct {
		name   string
		role   toolRole
		parent string
	}{
		{"delegate", roleDelegate, key}, {"leaf", roleLeaf, key}, {"spawned lead", roleLead, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			child, err := s.sessions.mint(s.root, tc.role, tc.parent)
			if err != nil {
				t.Fatal(err)
			}
			entry, _ := s.lookupSession(child)
			for _, tool := range s.filteredToolsFor(entry, true) {
				if tool["name"] == sessionCallUserTool {
					t.Fatal("child inventory advertises call_user")
				}
			}
			catalog, _, _ := s.codeModeCatalog(child, entry, true)
			if strings.Contains(catalog, "function call_user(") {
				t.Fatal("child code catalog advertises call_user")
			}
			if _, denial := s.sessionToolAccess(sessionCallUserTool, child, entry); denial == "" {
				t.Fatal("keyed gate admitted child")
			}
			for _, resp := range []response{
				callUserResponse(t, s, map[string]any{"session_key": child, "message": "Ready"}),
				s.handleSessionCallUser(context.Background(), json.RawMessage("1"), map[string]any{"session_key": child, "message": "Ready"}),
			} {
				if !responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
			}
		})
	}
	for _, bad := range []string{"", "unknown-key"} {
		if resp := callUserResponse(t, s, map[string]any{"session_key": bad, "message": "Ready"}); !responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
	if len(h.requests) != 0 {
		t.Fatal("child dispatched an alert")
	}
}

func TestSessionCallUserSchemaAndHostOptions(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	meta, ok := ToolCatalogMetadata(sessionCallUserTool)
	if !ok || meta.Tier != ToolTierOnDemand || meta.ReturnType != "{ alert_id: string; status: string; delivered_to: number; urgency: string; alarm_disarmed?: boolean }" {
		t.Fatalf("call_user catalog contract: %+v", meta)
	}
	h := &callUserHostStub{result: UserAlertResult{AlertID: "configured", Status: "queued"}}
	configured := NewServerWithOptions(ServerOptions{Root: s.root, Env: s.environ(), UserAlerts: h})
	t.Cleanup(configured.Close)
	resp := callUserResponse(t, configured, map[string]any{"session_key": key, "message": "Ready"})
	if responseIsError(resp) || len(h.requests) != 1 {
		t.Fatal(doResponseText(resp), h.requests)
	}
	schema := toolInputSchema(sessionCallUserTool)
	raw, _ := json.Marshal(schema)
	var got struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Required, []string{"session_key", "message"}) || len(got.Properties) != 8 {
		t.Fatal(string(raw))
	}
	for name, prop := range got.Properties {
		if (name == "command" && prop.Type != "object") || (name != "command" && prop.Type != "string") {
			t.Fatalf("%s: %+v", name, prop)
		}
	}
	if !slices.Equal(got.Properties["urgency"].Enum, []string{"normal", "alarm"}) || !slices.Equal(got.Properties["format"].Enum, []string{"text", "json"}) {
		t.Fatal(string(raw))
	}
	entry, _ := s.lookupSession(key)
	visible := false
	for _, tool := range s.callDiscoveryTools(key, entry, true) {
		visible = visible || tool["name"] == sessionCallUserTool
	}
	if !visible {
		t.Fatal("top-level lead discovery omits call_user")
	}
}

func TestSessionCallUserDescriptionNamesPersistentRoute(t *testing.T) {
	t.Parallel()

	tool, ok := readOnlyTool(sessionCallUserTool)
	if !ok {
		t.Fatal("call_user tool definition missing")
	}
	description, _ := tool["description"].(string)
	assertShippedToolDescription(t, sessionCallUserTool, description)

	schema, _ := tool["inputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	command, _ := properties["command"].(map[string]any)
	commandDescription, _ := command["description"].(string)
	assertShippedToolDescription(t, sessionCallUserTool+".command", commandDescription)
	for name, property := range properties {
		propertySchema, _ := property.(map[string]any)
		propertyDescription, _ := propertySchema["description"].(string)
		assertShippedToolDescription(t, sessionCallUserTool+"."+name, propertyDescription)
	}
	if !strings.Contains(description, "session.register_user_command") && !strings.Contains(commandDescription, "session.register_user_command") {
		t.Fatalf("call_user description does not name session.register_user_command: description=%q command=%q", description, commandDescription)
	}
}

func TestSessionCallUserDoFormatAndReadOnly(t *testing.T) {
	s, key := doTestServer(t)
	h := &callUserHostStub{result: UserAlertResult{AlertID: "a", Status: "queued"}}
	s.userAlerts = h
	if !shouldAutoInjectJSONFormat(sessionCallUserTool) {
		t.Fatal("structured return contract missing")
	}
	resp := runDo(t, s, key, `const alert = ws.session.call_user({message:"Ready"}); return [alert.alert_id, alert.status, alert.urgency];`)
	if got := fmt.Sprint(doValue(t, resp)); got != "[a queued normal]" {
		t.Fatal(got)
	}
	if len(h.requests) != 1 || h.requests[0].ReplyID != wsmailbox.ReplyID(key) {
		t.Fatal(h.requests)
	}
	resp = runDo(t, s, key, `return typeof ws.session.call_user({message:"Ready",format:"text"});`)
	if got := doValue(t, resp); got != "string" {
		t.Fatal(got)
	}
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	resp = runDo(t, s, key, `return ws.session.call_user({message:"Denied"});`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "ChildSafeWSTools") || len(h.requests) != 2 {
		t.Fatal(doResponseText(resp), h.requests)
	}
}

func TestSessionCallUserHTTPFallback(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	dir, err := s.dashboard.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	resp := callUserResponse(t, s, map[string]any{"session_key": key, "message": "Ready"})
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "start Werkschaft") {
		t.Fatal(doResponseText(resp))
	}
	var requests []UserAlertRequest
	code := http.StatusOK
	body := `{"alert_id":"http-alert","status":"queued","delivered_to":0,"alarm_disarmed":false}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/user-alert" || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s %s %v", r.Method, r.URL, r.Header)
		}
		var request UserAlertRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		requests = append(requests, request)
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	var port int
	if _, err = fmt.Sscanf(server.URL, "http://127.0.0.1:%d", &port); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(wsdashboard.Endpoint{Port: port, Token: "secret"})
	if err = os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	wsstate.InvalidateReadCache(filepath.Join(dir, "endpoint.json"))
	args := map[string]any{"session_key": key, "message": " Ready ", "alarm_id": " a ", "format": "json"}
	resp = callUserResponse(t, s, args)
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), `"alarm_disarmed":false`) {
		t.Fatal(doResponseText(resp))
	}
	if len(requests) != 1 || requests[0].ReplyID != wsmailbox.ReplyID(key) || requests[0].Message != "Ready" || requests[0].AlarmID != "a" {
		t.Fatal(requests)
	}
	code = http.StatusForbidden
	body = "refused"
	resp = callUserResponse(t, s, args)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "HTTP 403: refused") {
		t.Fatal(doResponseText(resp))
	}
	code = http.StatusOK
	body = "invalid JSON"
	if resp = callUserResponse(t, s, args); !responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
}

func TestSessionCallUserCommandValidationAndIdentity(t *testing.T) {
	f := newUserCommandFixture(t)
	s, key := f.s, f.key
	s.conversation = wsmailbox.ReplyID(key)
	f.host.leads = map[string]bool{s.conversation: true}
	h := &callUserHostStub{result: UserAlertResult{AlertID: "cmd", Status: "delivered"}}
	s.userAlerts = h
	command := map[string]any{"label": " Run ", "line": "echo hi", "cwd": "sub", "description": " Inspect "}
	args := map[string]any{"session_key": key, "message": "Inspect", "command": command}
	if r := callUserResponse(t, s, args); responseIsError(r) {
		t.Fatal(doResponseText(r))
	}
	if len(h.requests) != 1 || h.requests[0].Command.Label != "Run" || h.requests[0].Command.Description != "Inspect" {
		t.Fatal(h.requests)
	}
	for _, bad := range []any{nil, "true", map[string]any{}, map[string]any{"label": 42, "line": "true"}, map[string]any{"label": "a\nb", "line": "true"}, map[string]any{"label": strings.Repeat("界", 65), "line": "true"}, map[string]any{"label": "Run", "line": strings.Repeat("x", 4097)}, map[string]any{"label": "Run", "line": " "}, map[string]any{"label": "Run", "line": "true", "cwd": strings.Repeat("x", 513)}, map[string]any{"label": "Run", "line": "true", "description": strings.Repeat("x", 257)}} {
		args["command"] = bad
		if r := callUserResponse(t, s, args); !responseIsError(r) {
			t.Fatal("accepted invalid command", bad)
		}
	}
	args["command"] = command
	for _, binding := range []string{"", "other-session"} {
		s.conversation = binding
		if r := callUserResponse(t, s, args); !responseIsError(r) {
			t.Fatal("identity bypass")
		}
	}
	s.conversation = wsmailbox.ReplyID(key)
	f.host.leads[s.conversation] = false
	if r := callUserResponse(t, s, args); !responseIsError(r) {
		t.Fatal("closed lead admitted")
	}
	f.host.leads[s.conversation] = true
	r := runDo(t, s, key, `return ws.session.call_user({message:"Inspect",command:{label:"Run",line:"true"}});`)
	if responseIsError(r) {
		t.Fatal(doResponseText(r))
	}
	if len(h.requests) != 2 {
		t.Fatal(h.requests)
	}
}
