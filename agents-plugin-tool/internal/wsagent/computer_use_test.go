package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func computerUseLocalOverride(t *testing.T, h *leadHarness) {
	t.Helper()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	// An explicitly missing local override tests resolution failure without
	// downloading a binary or running anything on the test machine's desktop.
	err := resolver.Set("computer_use.gotto_hando_path", filepath.Join(t.TempDir(), "missing-gotto-hando"), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	if err != nil {
		t.Fatal(err)
	}
}

func TestComputerUseRecordDefaultsRoundTripAndForget(t *testing.T) {
	t.Parallel()
	var rec Record
	if err := json.Unmarshal([]byte(`{"id":"old","lead":true} `), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.ComputerUseAccess || rec.MCPComputerUseAccess {
		t.Fatal("legacy record opted into desktop control")
	}
	if err := json.Unmarshal([]byte(`{"id":"new","lead":true,"computer_use_access":true,"mcp_computer_use_access":true,"future":{"a":1}} `), &rec); err != nil {
		t.Fatal(err)
	}
	rec.forgetMCP()
	if !rec.ComputerUseAccess || rec.MCPComputerUseAccess {
		t.Fatalf("forget changed desired state or retained snapshot: %+v", rec)
	}
	rec.ComputerUseAccess = false
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["computer_use_access"] != nil || fields["mcp_computer_use_access"] != nil || fields["future"] == nil {
		t.Fatalf("omission/unknown retention: %s", raw)
	}
	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"computer_use_access":true,"ComputerUseAccess":true} `), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.ComputerUseAccess {
		t.Fatal("wire hello forged trusted Computer Use discovery")
	}
}

func TestComputerUseHTTPSettingsAndLivePermission(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	computerUseLocalOverride(t, h)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	for _, create := range []string{"/agents/leads", "/agents/leads/permission"} {
		body := map[string]any{"root": h.root, "harness": BackendClaude, "computer_use_access": true}
		if create == "/agents/leads/permission" {
			body["permission_level"] = "read-only"
		}
		res := h.route(localBrowser, http.MethodPost, create, body)
		if res.status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", create, res.status, res.body)
		}
		st := decodeState(t, res)
		if !st.ComputerUseAccess || !st.ComputerUseAccessEffective {
			t.Fatalf("create flags: %+v", st)
		}
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "read-only", "computer_use_access": true})
		if res.status != http.StatusOK {
			t.Fatalf("read-only opt-in: %d %s", res.status, res.body)
		}
		_, rec := leadLaunch(t, h, st.ID)
		h.quiesce(st.ID)
		hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
		if !ok || hello.FileWrites == nil || hello.FileWrites.CurrentAuthority != nil {
			t.Fatalf("expected external hosted lead without generic CurrentAuthority: %+v", hello)
		}
		// The capability-specific resolver still sees the live selection.
		for _, codeMode := range []bool{false, true} {
			_, err := h.runner.RunComputerUse(context.Background(), st.ID, []string{"--help"}, codeMode)
			if err == nil || !strings.Contains(err.Error(), "read-only") {
				t.Fatalf("codeMode=%v read-only gate: %v", codeMode, err)
			}
		}
		if !h.state(st.ID).ComputerUseAccess {
			t.Fatal("read-only gate cleared independent desired opt-in")
		}
		res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "workdir-write", "computer_use_access": true})
		if res.status != http.StatusOK || h.runner.ComputerUseAccessRefusal(st.ID) != "" {
			t.Fatalf("live permission raise: %d %s; refusal=%s", res.status, res.body, h.runner.ComputerUseAccessRefusal(st.ID))
		}
		for _, setting := range []string{"settings", "settings/permission"} {
			body := map[string]any{"computer_use_access": false}
			if setting == "settings/permission" {
				body["permission_level"] = "workdir-write"
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+setting, body)
			if res.status != http.StatusOK || decodeState(t, res).ComputerUseAccess {
				t.Fatalf("off %s: %d %s", setting, res.status, res.body)
			}
			for _, codeMode := range []bool{false, true} {
				_, err := h.runner.RunComputerUse(context.Background(), st.ID, []string{"--help"}, codeMode)
				if err == nil || !strings.Contains(err.Error(), "turned on") {
					t.Fatalf("OFF codeMode=%v: %v", codeMode, err)
				}
			}
			body["computer_use_access"] = true
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+setting, body)
			if res.status != http.StatusOK || h.runner.ComputerUseAccessRefusal(st.ID) != "" {
				t.Fatalf("on %s: %d %s", setting, res.status, res.body)
			}
		}
	}
	for _, bad := range []any{nil, "yes", 1} {
		res := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{
			"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "computer_use_access": bad,
		})
		if res.status != http.StatusBadRequest {
			t.Fatalf("invalid opt-in %v: %d %s", bad, res.status, res.body)
		}
	}
	if h.runner.ComputerUseAccessRefusal("unknown") == "" {
		t.Fatal("unknown lead admitted")
	}
}

func TestComputerUseChildNeverInheritsAndCannotToggle(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	computerUseLocalOverride(t, h)
	parent := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ComputerUseAccess: true})
	spawned, err := h.runner.AgentSpawn(h.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(spawned.Address)
	rec, ok := h.runner.recordOf(id)
	if !ok || rec.ComputerUseAccess || rec.MCPComputerUseAccess {
		t.Fatalf("child inherited desktop control: %+v", rec)
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/"+suffix, map[string]any{"permission_level": "read-only", "computer_use_access": true})
		if res.status != http.StatusForbidden {
			t.Fatalf("child %s: %d %s", suffix, res.status, res.body)
		}
	}
	if _, err := h.runner.SetComputerUseAccess(id, true); err == nil {
		t.Fatal("public setter accepted child")
	}
	// Even a malformed retained child with a true flag cannot pass the live gate.
	c := h.runner.conv(id)
	c.do(func() { c.update(func(rec *Record) { rec.ComputerUseAccess = true }) })
	if refusal := h.runner.ComputerUseAccessRefusal(id); !strings.Contains(refusal, "top-level") {
		t.Fatalf("child refusal: %s", refusal)
	}
	if got := h.state(id); got.ComputerUseAccess || got.ComputerUseAccessEffective {
		t.Fatalf("child projected capability: %+v", got)
	}
}

func TestComputerUseAmbientLiveThreeLinesAndSteering(t *testing.T) {
	t.Parallel()
	c := &conv{rec: Record{Lead: true}, ambient: ambientBlock("Base ambient.")}
	if got := c.appendAmbient("turn", false); strings.Contains(got, "computer_use") {
		t.Fatalf("OFF hint: %s", got)
	}
	c.rec.ComputerUseAccess = true
	for _, listed := range []bool{false, true} {
		c.computerUseAccessEffective = listed
		hint := c.computerUseAmbient()
		if len(strings.Split(hint, "\n")) != 3 || !strings.Contains(hint, "--help") || !strings.Contains(hint, "one-line") {
			t.Fatalf("three-line hint: %q", hint)
		}
		if listed {
			if !strings.Contains(hint, "ws/computer_use") || strings.Contains(hint, "ws/do") {
				t.Fatalf("listed form: %q", hint)
			}
		} else if !strings.Contains(hint, "ws.computer_use") || !strings.Contains(hint, "shorter") {
			t.Fatalf("unlisted form: %q", hint)
		}
		got := c.appendAmbient("turn", false)
		if !strings.Contains(got, hint) || strings.Count(got, "<ws-ambient>") != 1 {
			t.Fatalf("ambient composition: %s", got)
		}
		if got := c.steerWithDirective("steer", nil); got != "steer" {
			t.Fatalf("steering changed: %s", got)
		}
	}
	c.rec.ComputerUseAccess = false
	if got := c.appendAmbient("turn", false); strings.Contains(got, "computer_use") {
		t.Fatalf("live OFF retained hint: %s", got)
	}
	c.rec.ComputerUseAccess = true
	c.rec.Parent = &ParentRef{ReplyID: "parent"}
	if c.computerUseAmbient() != "" {
		t.Fatal("parented lead got pointer")
	}
	c.rec.Lead = false
	if c.computerUseAmbient() != "" {
		t.Fatal("worker got pointer")
	}
}

func TestComputerUseLaunchBindingBranches(t *testing.T) {
	t.Parallel()
	rec := Record{Lead: true, ComputerUseAccess: true, MCPComputerUseAccess: false, MCPToken: "token", MCPHolder: "holder", HolderID: "holder"}
	for _, tc := range []struct {
		name                  string
		rec                   Record
		attach, durable, want bool
	}{
		{"fresh", rec, false, false, true},
		{"held rejoin", rec, true, false, false},
		{"durable rejoin", rec, true, true, true},
		{"unbound", Record{Lead: true, ComputerUseAccess: true}, true, false, false},
		{"wrong holder", Record{Lead: true, MCPComputerUseAccess: true, MCPToken: "t", MCPHolder: "old", HolderID: "new"}, true, false, false},
		{"parented lead", Record{Lead: true, Parent: &ParentRef{ReplyID: "p"}, ComputerUseAccess: true}, false, false, false},
		{"worker", Record{ComputerUseAccess: true}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := leadComputerUseAccess(tc.rec, tc.attach, tc.durable); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
