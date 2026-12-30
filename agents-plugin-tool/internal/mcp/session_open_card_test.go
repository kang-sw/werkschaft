package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type fakeCardOpenHost struct {
	reqs []wsdashboard.CardOpenRequest
	err  error
	// pending answers as the host does for a target awaiting owner approval.
	pending bool
}

func (h *fakeCardOpenHost) OpenSessionCard(_ context.Context, req wsdashboard.CardOpenRequest) (wsdashboard.CardOpenResult, error) {
	h.reqs = append(h.reqs, req)
	if h.err != nil {
		return wsdashboard.CardOpenResult{}, h.err
	}
	if h.pending {
		return wsdashboard.CardOpenResult{Status: wsdashboard.CardOpenPendingConfirmation, RequestID: "req-1", Kind: req.Kind, ActiveSubscribers: 1}, nil
	}
	return wsdashboard.CardOpenResult{Status: wsdashboard.CardOpenQueued, RequestID: "req-1", Kind: req.Kind, Path: req.Path}, nil
}

func openCardConnection(t *testing.T, backend string) (*Server, *hostedKeyFixture, *fakeCardOpenHost) {
	t.Helper()
	s, f := hostedBackendConnection(t, backend, descriptorRegistrations())
	ordinaryToolInventory(t, s)
	host := &fakeCardOpenHost{}
	s.cardOpen = host
	return s, f, host
}

// openCardRoutes reports, per route, whether name is visible or callable for
// key on s's connection. A blank key leaves the connection's own.
func openCardRoutes(t *testing.T, s *Server, key, name string, args map[string]any) map[string]bool {
	t.Helper()
	advertised := s.connectionDescriptor().aliases.advertised(name)
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range extra {
			out[k] = v
		}
		if key != "" {
			out["session_key"] = key
		}
		return out
	}
	ok := func(tool string, args map[string]any) (bool, string) {
		raw := callToolOnce(t, s, 1, tool, args)
		return !callResponseIsError(t, raw), raw
	}
	literal, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	if descriptor := s.connectionDescriptor(); descriptor.directTools == nil && (key == "" || key == s.hostedSessionKey()) {
		// tools/list answers for the connection's own session, and lists only
		// direct tools for a backend that names them.
		routes["tools/list"] = daemonTestListedToolNames(t, s)[advertised]
	}
	routes["tools/call"], _ = ok(advertised, with(args))
	routes["ws/do run"] = !responseIsError(runDo(t, s, key, "return ws."+name+"("+string(literal)+");"))
	routes["ws/doc lookup"], _ = ok("doc", with(map[string]any{"tool": name}))
	_, search := ok("doc", with(map[string]any{"query": name, "format": "json"}))
	routes["ws/doc search"] = strings.Contains(search, `\"canonical_name\":\"`+name+`\"`)

	entryKey := key
	if entryKey == "" {
		entryKey = s.connectionSessionKey()
	}
	if s.hostedSessionKeyRule("doc", map[string]any{"session_key": entryKey}) == "" {
		entry, found := s.lookupSession(entryKey)
		catalog, _, _ := s.codeModeCatalog(entryKey, entry, found)
		routes["ws/do catalog"] = strings.Contains(catalog, "ws."+advertised+" — ")
	}

	if s.connectionDescriptor().callFallback {
		routes["ws/call"], _ = ok("call", with(map[string]any{"tool": advertised, "arguments": args}))
		routes["ws/call schema"], _ = ok("call", with(map[string]any{"tool": advertised}))
		_, index := ok("call", with(nil))
		routes["ws/call index"] = strings.Contains(index, advertised)
	}
	return routes
}

func assertOpenCardRoutes(t *testing.T, routes map[string]bool, want bool) {
	t.Helper()
	for route, got := range routes {
		if got != want {
			t.Errorf("%s reachable=%v, want %v", route, got, want)
		}
	}
}

var openCardExplorerArgs = map[string]any{"kind": "explorer", "dir": "docs"}

// The lead needs no dashboard-control opt-in, which daemon.* still does.
func TestSessionOpenCardLeadRoutesWithoutDashboardControl(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			s, f, host := openCardConnection(t, backend)
			control := &fakeDaemonControlHost{resp: wsdashboard.DaemonCurlResponse{Status: 200, Body: "ok"}}
			s.daemonControl = control
			if rec, _ := f.records.RecordByReplyID(s.conversation); rec.DashboardControlAccess || s.dashboardControlEffective {
				t.Fatal("precondition: the dashboard-control opt-in is off")
			}
			for _, key := range []string{"", f.hosted} {
				host.reqs = nil
				routes := openCardRoutes(t, s, key, sessionOpenCardTool, openCardExplorerArgs)
				assertOpenCardRoutes(t, routes, true)
				calls := 2
				if s.connectionDescriptor().callFallback {
					calls = 3
				}
				if len(host.reqs) != calls {
					t.Errorf("host calls=%d, want %d", len(host.reqs), calls)
				}
				for _, req := range host.reqs {
					if req != (wsdashboard.CardOpenRequest{ReplyID: s.conversation, Kind: wsdashboard.CardOpenExplorer, Path: "docs", Focus: true}) {
						t.Errorf("request=%+v", req)
					}
				}
				assertOpenCardRoutes(t, openCardRoutes(t, s, key, daemonCurlTool, map[string]any{"method": "GET", "path": "/health"}), false)
			}
			if control.calls != 0 {
				t.Errorf("daemon.curl ran %d times without the opt-in", control.calls)
			}
		})
	}
}

// Every class keeps a top-level lead key without a companion role, so only the
// connection's record can refuse it.
func TestSessionOpenCardRefusedConnections(t *testing.T) {
	edit := func(change func(*wsagent.Record)) func(*Server, *hostedKeyFixture) {
		return func(s *Server, f *hostedKeyFixture) {
			rec, _ := f.records.RecordByReplyID(s.conversation)
			change(&rec)
			f.records.Set(rec)
		}
	}
	role := func(name string) func(*Server, *hostedKeyFixture) {
		return edit(func(r *wsagent.Record) { r.CompanionRole = name })
	}
	for name, refuse := range map[string]func(*Server, *hostedKeyFixture){
		"worker": edit(func(r *wsagent.Record) { r.Lead = false }),
		"lead with a parent": edit(func(r *wsagent.Record) {
			r.Parent = &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "parent"}
		}),
		"closed":                 edit(func(r *wsagent.Record) { r.ClosedAt = r.CreatedAt }),
		"handed off":             edit(func(r *wsagent.Record) { r.HandedOffAt = r.CreatedAt }),
		"companion body":         role(CompanionRoleBody),
		"companion body profile": edit(func(r *wsagent.Record) { r.Profile = "companion-body-1" }),
		"companion work":         role(CompanionRoleWork),
		"companion mini":         role(CompanionRoleMiniAssistant),
		"companion rig studio":   role(CompanionRoleRigStudio),
		"companion other":        role("future-role"),
		"no record":              func(s *Server, f *hostedKeyFixture) { f.records.Delete(s.conversation) },
		// Even a record without an id gives an unbound connection no session.
		"terminal": func(s *Server, f *hostedKeyFixture) {
			edit(func(r *wsagent.Record) { r.ReplyID = "" })(s, f)
			s.conversation = ""
		},
		"no record reader": func(s *Server, _ *hostedKeyFixture) { s.recordReader = nil },
	} {
		t.Run(name, func(t *testing.T) {
			// Claude's tools/list names every tool; only agy has ws/call.
			for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
				s, f, host := openCardConnection(t, backend)
				refuse(s, f)
				for _, key := range []string{"", f.hosted} {
					assertOpenCardRoutes(t, openCardRoutes(t, s, key, sessionOpenCardTool, openCardExplorerArgs), false)
				}
				// The handler holds without the gates before it.
				if resp := s.handleSessionOpenCard(context.Background(), json.RawMessage("1"), openCardExplorerArgs); !responseIsError(resp) {
					t.Error("the handler accepted the call")
				}
				if entry, _ := s.lookupSession(f.hosted); !entry.isTopLevelLead() || entry.companionRole != "" {
					t.Fatalf("precondition: entry=%+v", entry)
				}
				if len(host.reqs) != 0 {
					t.Errorf("the host received %+v", host.reqs)
				}
			}
		})
	}
}

// A call that names no session passes no keyed gate: dispatch refuses it itself,
// before the handler.
func TestSessionOpenCardKeylessDispatch(t *testing.T) {
	_, f, _ := openCardConnection(t, wsagent.BackendClaude)
	hostedSessionEnv(t, "")
	s := NewServer(f.root, "test")
	t.Cleanup(s.Close)
	s.recordReader, s.conversation = f.records, wsmailbox.ReplyID(f.child)
	if s.hostedSessionKey() != "" {
		t.Fatal("precondition: no key is bound to the connection")
	}
	req := doRequest(json.RawMessage("1"), sessionOpenCardTool, openCardExplorerArgs, nil)
	if resp := s.callToolInternal(context.Background(), req, dispatchOptions{preflight: true}); !responseIsError(resp) {
		t.Fatal("dispatch admitted a worker connection")
	}
	s.conversation = wsmailbox.ReplyID(f.hosted)
	if resp := s.callToolInternal(context.Background(), req, dispatchOptions{preflight: true}); responseIsError(resp) {
		t.Fatalf("dispatch refused the lead connection: %+v", resp)
	}
}

// The connection is the lead's; only the supplied key is not.
func TestSessionOpenCardSuppliedKeyNeverSelectsASession(t *testing.T) {
	s, f, host := openCardConnection(t, wsagent.BackendAgy)
	// The peer could open its own card, so only identity is at stake.
	rec, _ := f.records.RecordByReplyID(s.conversation)
	rec.ReplyID, rec.WSKey = wsmailbox.ReplyID(f.peer), f.peer
	f.records.Set(rec)
	for name, key := range map[string]string{
		"child": f.child, "grandchild": f.grandchild, "lead-scoped child": f.leadChild,
		"key-record child": f.ferruleChild, "peer lead": f.peer, "peer child": f.peerChild,
	} {
		t.Run(name, func(t *testing.T) {
			assertOpenCardRoutes(t, openCardRoutes(t, s, key, sessionOpenCardTool, openCardExplorerArgs), false)
		})
	}
	if len(host.reqs) != 0 {
		t.Fatalf("the host received %+v", host.reqs)
	}
	for _, name := range []string{"reply_id", "conversation", "session"} {
		args := map[string]any{"kind": "explorer", name: wsmailbox.ReplyID(f.peer)}
		s.callTool(context.Background(), doRequest(json.RawMessage("1"), sessionOpenCardTool, args, nil))
		s.handleSessionOpenCard(context.Background(), json.RawMessage("1"), args)
	}
	s.handleSessionOpenCard(context.Background(), json.RawMessage("1"), map[string]any{"kind": "explorer", "session_key": f.peer})
	if len(host.reqs) == 0 {
		t.Fatal("no call reached the host")
	}
	for _, req := range host.reqs {
		if req.ReplyID != s.conversation {
			t.Errorf("an argument selected session %q", req.ReplyID)
		}
	}
}

// The key's companion role refuses even where the record lacks one.
func TestSessionOpenCardCompanionKeyRefused(t *testing.T) {
	for _, role := range []string{CompanionRoleBody, CompanionRoleWork, CompanionRoleMiniAssistant, CompanionRoleRigStudio} {
		t.Run(role, func(t *testing.T) {
			s, f, _ := openCardConnection(t, wsagent.BackendAgy)
			key := mintCompanionTestKey(t, s, f.root, role)
			hosted := *f
			hosted.hosted = key
			conversation, descriptor := s.conversation, s.connectionDescriptor()
			s = hosted.connect(t)
			host := &fakeCardOpenHost{}
			s.conversation, s.cardOpen, s.descriptor, s.descriptorResolved = conversation, host, descriptor, true
			if s.openCardRefusal() != "" {
				t.Fatal("precondition: the connection's record is an ordinary lead")
			}
			assertOpenCardRoutes(t, openCardRoutes(t, s, key, sessionOpenCardTool, openCardExplorerArgs), false)
			if len(host.reqs) != 0 {
				t.Errorf("the host received %+v", host.reqs)
			}
			entry, _ := s.lookupSession(key)
			if s.companionMarkerAllowsTool(entry, sessionOpenCardTool) == "" {
				t.Error("the companion marker admits the tool")
			}
		})
	}
	if !isLeadOnlyTool(sessionOpenCardTool) {
		t.Error("the tool is not lead-only")
	}
}

// The catalog is cached per connection, so a record that closes and reopens
// must not reuse the other state's text.
func TestSessionOpenCardCatalogFollowsRecord(t *testing.T) {
	s, f, _ := openCardConnection(t, wsagent.BackendClaude)
	enableCatalogMode(t, s, f.hosted)
	entry, found := s.lookupSession(f.hosted)
	rec, _ := f.records.RecordByReplyID(s.conversation)
	for i, closedAt := range []string{"", rec.CreatedAt, ""} {
		rec.ClosedAt = closedAt
		f.records.Set(rec)
		catalog, _, _ := s.codeModeCatalog(f.hosted, entry, found)
		if got, want := strings.Contains(catalog, "ws."+sessionOpenCardTool+" — "), closedAt == ""; got != want {
			t.Errorf("step %d: catalog lists the tool=%v, want %v", i, got, want)
		}
	}
}

// A daemon-side render has no connection: the rendered key decides the listing,
// and the server never dispatches.
func TestSessionOpenCardRenderedCatalogs(t *testing.T) {
	s, f, _ := openCardConnection(t, wsagent.BackendAgy)
	enableCatalogMode(t, s, f.hosted)
	keys := map[string]string{"lead": f.hosted, "worker": f.child}
	var err error
	if keys["lead-scoped worker"], err = s.sessions.mint(f.root, roleLead, f.hosted); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{CompanionRoleBody, CompanionRoleWork, CompanionRoleMiniAssistant} {
		keys[role] = mintCompanionTestKey(t, s, f.root, role)
	}
	render := HostedRender{Harness: "claude", Records: f.records, Conversation: s.conversation}
	t.Cleanup(func() { drainMCPBackground(t) })
	for name, key := range keys {
		t.Run(name, func(t *testing.T) {
			// A lead's first render precedes its record.
			for _, r := range []HostedRender{render, {Harness: "claude"}} {
				rs, release, err := hostedRenderServer(os.Environ(), f.root, r, key)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(release)
				host := &fakeCardOpenHost{}
				rs.cardOpen = host
				entry, found := rs.lookupSession(key)
				rs.prepareCodeModeAuthority(key, entry)
				catalog, _, _ := rs.codeModeCatalog(key, entry, found)
				// Only its record tells a lead-scoped key without a parent from a lead's.
				child, _ := rs.lookupSession(f.leadChild)
				if got := rs.openCardListed(f.leadChild, child); got != (r.Records == nil) {
					t.Errorf("spawned lead-scoped key listed=%v", got)
				}
				listed := slices.ContainsFunc(rs.filteredToolsFor(entry, true), func(tool map[string]any) bool { return tool["name"] == sessionOpenCardTool })
				for route, got := range map[string]bool{"catalog": strings.Contains(catalog, "ws."+sessionOpenCardTool+" — "), "inventory": listed, "predicate": rs.openCardListed(key, entry)} {
					if got != (name == "lead") {
						t.Errorf("%s lists the tool=%v", route, got)
					}
				}
				rs.callTool(context.Background(), doRequest(json.RawMessage("1"), sessionOpenCardTool, map[string]any{"kind": "explorer", "session_key": key}, nil))
				if len(host.reqs) != 0 {
					t.Error("a render server dispatched the call")
				}
			}
		})
	}
}

func TestSessionOpenCardArgumentsAndResult(t *testing.T) {
	s, _, host := openCardConnection(t, wsagent.BackendClaude)
	call := func(args map[string]any) response {
		return s.handleSessionOpenCard(context.Background(), json.RawMessage("1"), args)
	}
	for _, tc := range []struct {
		args map[string]any
		want wsdashboard.CardOpenRequest
		out  string
	}{
		{map[string]any{"kind": "preview", "path": "a.go", "line": float64(7), "focus": false},
			wsdashboard.CardOpenRequest{Kind: wsdashboard.CardOpenPreview, Path: "a.go", Line: 7},
			`{"status":"queued","request_id":"req-1","kind":"preview","path":"a.go","active_subscribers":0}`},
		{map[string]any{"kind": "preview", "path": "a.go", "dir": nil, "line": nil, "focus": nil},
			wsdashboard.CardOpenRequest{Kind: wsdashboard.CardOpenPreview, Path: "a.go", Focus: true},
			`{"status":"queued","request_id":"req-1","kind":"preview","path":"a.go","active_subscribers":0}`},
		{map[string]any{"kind": "explorer"},
			wsdashboard.CardOpenRequest{Kind: wsdashboard.CardOpenExplorer, Focus: true},
			`{"status":"queued","request_id":"req-1","kind":"explorer","dir":"","active_subscribers":0}`},
	} {
		host.reqs = nil
		tc.want.ReplyID = s.conversation
		resp := call(tc.args)
		if len(host.reqs) != 1 || host.reqs[0] != tc.want {
			t.Errorf("%v: requests=%+v, want %+v", tc.args, host.reqs, tc.want)
		}
		var got, want any
		if err := json.Unmarshal([]byte(catalogResponseText(t, resp)), &got); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(tc.out), &want)
		if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
			t.Errorf("%v: result=%s, want %s", tc.args, g, w)
		}
	}

	host.reqs = nil
	for _, args := range []map[string]any{
		{}, {"kind": "folder"}, {"kind": 1}, {"kind": "preview"}, {"kind": "preview", "path": 3},
		{"kind": "preview", "path": "a", "dir": "b"}, {"kind": "explorer", "path": "a"},
		{"kind": "explorer", "line": float64(1)}, {"kind": "preview", "path": "a", "line": float64(0)},
		{"kind": "preview", "path": "a", "line": 1.5}, {"kind": "preview", "path": "a", "focus": "yes"},
	} {
		if !responseIsError(call(args)) {
			t.Errorf("%v accepted", args)
		}
	}
	if len(host.reqs) != 0 {
		t.Errorf("invalid arguments reached the host: %+v", host.reqs)
	}

	host.err = errors.New("path is outside")
	if resp := call(openCardExplorerArgs); !responseIsError(resp) || !strings.Contains(doResponseText(resp), host.err.Error()) {
		t.Errorf("host error=%+v", resp)
	}
	s.cardOpen = nil
	if !responseIsError(call(openCardExplorerArgs)) {
		t.Error("a server without a host accepted the call")
	}
}

// A pending request's empty host path must not read as the session root.
func TestSessionOpenCardPendingConfirmationOmitsTarget(t *testing.T) {
	for _, tc := range []struct{ kind, arg string }{
		{"preview", "path"},
		{"explorer", "dir"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			s, _, host := openCardConnection(t, wsagent.BackendClaude)
			host.pending = true
			target := filepath.Join(t.TempDir(), "outside-target")
			resp := s.handleSessionOpenCard(context.Background(), json.RawMessage("1"), map[string]any{"kind": tc.kind, tc.arg: target})
			if responseIsError(resp) {
				t.Fatalf("pending request reported as error: %+v", resp)
			}
			if len(host.reqs) != 1 || host.reqs[0].Path != target {
				t.Fatalf("requests=%+v", host.reqs)
			}
			text := catalogResponseText(t, resp)
			var got map[string]any
			if err := json.Unmarshal([]byte(text), &got); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"status": "pending_user_confirmation", "request_id": "req-1", "kind": tc.kind, "active_subscribers": float64(1)}
			if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
				t.Errorf("result=%s, want %s", g, w)
			}
			if raw := mustJSON(t, resp); strings.Contains(raw, "outside-target") {
				t.Errorf("response names the target: %s", raw)
			}
		})
	}
}

type liveCardOpenHost struct {
	fakeLiveHost
	fakeCardOpenHost
}

func TestCardOpenBindsLiveHost(t *testing.T) {
	live, explicit := &liveCardOpenHost{}, &fakeCardOpenHost{}
	for want, opts := range map[CardOpenHost]ServerOptions{
		live:     {Live: live},
		explicit: {Live: live, CardOpen: explicit},
	} {
		opts.Root, opts.Version = t.TempDir(), "test"
		s := NewServerWithOptions(opts)
		t.Cleanup(s.Close)
		if s.cardOpen != want {
			t.Errorf("card host=%T, want %T", s.cardOpen, want)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
