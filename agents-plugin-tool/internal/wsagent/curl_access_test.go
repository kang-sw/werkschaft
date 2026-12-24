package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCurlAccessDefaultsRoundTripAndCache(t *testing.T) {
	var rec Record
	if err := json.Unmarshal([]byte(`{"id":"old","lead":true}`), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.CurlAccess {
		t.Fatal("legacy record opted in")
	}
	if err := json.Unmarshal([]byte(`{"id":"new","lead":true,"curl_access":true,"future":{"a":1}}`), &rec); err != nil {
		t.Fatal(err)
	}
	rec.forgetMCP()
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"curl_access":true`) || !strings.Contains(string(raw), `"future"`) {
		t.Fatalf("round trip: %s", raw)
	}
	rec.CurlAccess = false
	raw, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"curl_access"`) {
		t.Fatalf("false field: %s", raw)
	}
	st := State{CurlAccess: true}
	cached := (closedSummary{state: st}).record()
	if !cached.CurlAccess {
		t.Fatal("closed summary lost opt-in")
	}
}

func TestCurlAccessHTTPSettingsLiveTokenAndPermission(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	for _, create := range []string{"/agents/leads", "/agents/leads/permission"} {
		t.Run(create, func(t *testing.T) {
			body := map[string]any{"root": h.root, "harness": BackendClaude, "curl_access": true}
			if create == "/agents/leads/permission" {
				body["permission_level"] = "read-only"
			}
			res := h.route(localBrowser, http.MethodPost, create, body)
			if res.status != http.StatusCreated {
				t.Fatalf("create: %d %s", res.status, res.body)
			}
			st := decodeState(t, res)
			if !st.CurlAccess {
				t.Fatal("create lost opt-in")
			}
			_, rec := leadLaunch(t, h, st.ID)
			h.quiesce(st.ID)
			for _, setting := range []string{"settings", "settings/permission"} {
				for _, enabled := range []bool{false, true} {
					body := map[string]any{"curl_access": enabled}
					if setting == "settings/permission" {
						body["permission_level"] = "workdir-write"
					}
					res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+setting, body)
					if res.status != http.StatusOK || decodeState(t, res).CurlAccess != enabled {
						t.Fatalf("toggle %s: %d %s", setting, res.status, res.body)
					}
					persisted, err := h.readRecord(st.ID)
					if err != nil || persisted.CurlAccess != enabled {
						t.Fatalf("persisted=%+v err=%v", persisted, err)
					}
					hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
					if !ok || hello.CurlAccess != enabled {
						t.Fatalf("live token=%+v ok=%v", hello, ok)
					}
				}
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "read-only"})
			if res.status != http.StatusOK || !strings.Contains(h.runner.CurlAccessRefusal(st.ID), "read-only") {
				t.Fatalf("read-only: %d %s; %s", res.status, res.body, h.runner.CurlAccessRefusal(st.ID))
			}
			if !h.state(st.ID).CurlAccess {
				t.Fatal("read-only cleared independent opt-in")
			}
			res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings/permission", map[string]any{"permission_level": "workdir-write"})
			if res.status != http.StatusOK || h.runner.CurlAccessRefusal(st.ID) != "" {
				t.Fatalf("writable: %d %s; %s", res.status, res.body, h.runner.CurlAccessRefusal(st.ID))
			}
			if _, err := h.runner.SetCurlAccess(st.ID, false); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(h.runner.CurlAccessRefusal(st.ID), "turned on") {
				t.Fatal("disabled gate failed")
			}
		})
	}
	if h.runner.CurlAccessRefusal("unknown") == "" {
		t.Fatal("unknown admitted")
	}
	for _, bad := range []any{nil, "yes", 1} {
		res := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "curl_access": bad})
		if res.status != http.StatusBadRequest {
			t.Fatalf("invalid opt-in: %d %s", res.status, res.body)
		}
	}
}

func TestCurlAccessChildExclusion(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	parent := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", CurlAccess: true})
	spawned, err := h.runner.AgentSpawn(h.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(spawned.Address)
	if rec, ok := h.runner.recordOf(id); !ok || rec.CurlAccess {
		t.Fatalf("child inherited: %+v", rec)
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/"+suffix, map[string]any{"permission_level": "read-only", "curl_access": true})
		if res.status != http.StatusForbidden {
			t.Fatalf("%s: %d %s", suffix, res.status, res.body)
		}
	}
	if _, err := h.runner.SetCurlAccess(id, true); err == nil {
		t.Fatal("setter accepted child")
	}
	c := h.runner.conv(id)
	c.do(func() {
		if err := c.update(func(rec *Record) { rec.CurlAccess = true }); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(h.runner.CurlAccessRefusal(id), "top-level") || h.state(id).CurlAccess {
		t.Fatal("malformed child admitted")
	}
}

func TestCurlAccessCompanionExclusion(t *testing.T) {
	for _, suffix := range []string{"settings", "settings/permission"} {
		t.Run(suffix, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "sonnet", CurlAccess: true})
			if st.CurlAccess {
				t.Fatal("companion inherited creation opt-in")
			}
			before, _ := env.runner.recordOf(st.ID)
			raw := `{"curl_access":true,"model":"opus"}`
			if suffix == "settings/permission" {
				raw = `{"curl_access":true,"model":"opus","permission_level":"workdir-write"}`
			}
			w := choicePost(t, env, st.ID, suffix, raw)
			if w.Code != http.StatusForbidden {
				t.Fatalf("companion: %d %s", w.Code, w.Body.String())
			}
			after, _ := env.runner.recordOf(st.ID)
			if after.Model != before.Model || after.CurlAccess {
				t.Fatal("refusal mutated companion")
			}
			if _, err := env.runner.SetCurlAccess(st.ID, true); err == nil {
				t.Fatal("setter accepted companion")
			}
		})
	}
}

func TestCurlAccessAmbientAndSupport(t *testing.T) {
	c := &conv{rec: Record{Lead: true}, ambient: ambientBlock("Base ambient.")}
	if strings.Contains(c.appendAmbient("turn", false), "ws/curl") {
		t.Fatal("off hint")
	}
	c.rec.CurlAccess = true
	if hint := c.curlAccessAmbient(); !strings.Contains(c.appendAmbient("turn", false), hint) || len(strings.Split(hint, "\n")) != 3 {
		t.Fatalf("live hint: %q", hint)
	}
	if got := c.steerWithDirective("steer", nil); got != "steer" {
		t.Fatalf("steering: %s", got)
	}
	c.rec.Parent = &ParentRef{ReplyID: "parent"}
	if c.curlAccessAmbient() != "" {
		t.Fatal("child hint")
	}
	c.rec.Parent = nil
	c.rec.CompanionRole = companionRoleWork
	if c.curlAccessAmbient() != "" {
		t.Fatal("companion hint")
	}
	c.rec.CompanionRole = ""
	c.rec.CurlAccess = false
	if c.curlAccessAmbient() != "" {
		t.Fatal("revoked hint")
	}
	sh := newSupportHarness(t)
	sh.config.Backends["custom-lead"] = BackendRegistration{Backend: &fakeBackend{exe: "custom-lead"}, LeadProfile: "custom-lead-profile", PermissionModes: LeadPermissionModes}
	sh.restart()
	for _, h := range sh.support.Choices(context.Background()).Harnesses {
		if h.CurlAccess != h.Lead {
			t.Fatalf("support: %+v", h)
		}
	}
}
