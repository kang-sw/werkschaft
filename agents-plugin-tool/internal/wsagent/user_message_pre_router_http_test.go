package wsagent

import (
	"net/http"
	"strings"
	"testing"
)

func TestUserMessagePreRouterHTTPCreateValidation(t *testing.T) {
	h := permissionHarness(t)
	h.start()
	clone := func(base map[string]any) map[string]any {
		out := make(map[string]any, len(base)+1)
		for k, v := range base {
			out[k] = v
		}
		return out
	}

	targets := []struct {
		name string
		path string
		base map[string]any
	}{
		{"native", "/agents/leads", map[string]any{"root": h.root, "harness": BackendClaude}},
		{"permission", "/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only"}},
	}
	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			post := func(body map[string]any) reply {
				t.Helper()
				return h.route(localBrowser, http.MethodPost, target.path, body)
			}

			// Omitted defaults to false.
			res := post(clone(target.base))
			if res.status != http.StatusCreated {
				t.Fatalf("%s omitted = %d %s, want 201", target.path, res.status, res.body)
			}
			st := decodeState(t, res)
			if st.ID == "" || st.UserMessagePreRouter {
				t.Fatalf("%s omitted State = %+v, want pre-router false", target.path, st)
			}
			if rec := h.record(st.ID); rec.UserMessagePreRouter {
				t.Fatalf("%s omitted Record = %+v, want pre-router false", target.path, rec)
			}

			// Explicit false.
			body := clone(target.base)
			body["user_message_pre_router"] = false
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("%s false = %d %s, want 201", target.path, res.status, res.body)
			}
			if st := decodeState(t, res); st.ID == "" || st.UserMessagePreRouter || h.record(st.ID).UserMessagePreRouter {
				t.Fatalf("%s false created %+v, want pre-router false", target.path, st)
			}

			// Explicit true.
			body = clone(target.base)
			body["user_message_pre_router"] = true
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("%s true = %d %s, want 201", target.path, res.status, res.body)
			}
			on := decodeState(t, res)
			if on.ID == "" || !on.UserMessagePreRouter || on.UserMessagePreRouterRev <= 0 || !strings.Contains(res.body, `"user_message_pre_router":true`) {
				t.Fatalf("%s true State = %+v body=%s", target.path, on, res.body)
			}
			if rec := h.record(on.ID); !rec.UserMessagePreRouter {
				t.Fatalf("%s true Record = %+v, want pre-router true", target.path, rec)
			}
			if meta, ok := h.runner.SessionMeta(on.ID); !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev <= 0 {
				t.Fatalf("%s true SessionMeta = %+v (ok=%v)", target.path, meta, ok)
			}
			if snap, ok := h.runner.AgentRecord(on.ID); !ok || !snap.UserMessagePreRouter {
				t.Fatalf("%s true AgentRecord = %+v (ok=%v)", target.path, snap, ok)
			}

			// Pre-router is independent of whiteboard_first=false.
			body = clone(target.base)
			body["whiteboard_first"] = false
			body["user_message_pre_router"] = true
			res = post(body)
			if res.status != http.StatusCreated {
				t.Fatalf("%s independent = %d %s, want 201", target.path, res.status, res.body)
			}
			indep := decodeState(t, res)
			if indep.ID == "" || indep.WhiteboardOnly || !indep.UserMessagePreRouter {
				t.Fatalf("%s independent State = %+v, want whiteboard false pre-router true", target.path, indep)
			}
			if rec := h.record(indep.ID); rec.WhiteboardOnly || !rec.UserMessagePreRouter {
				t.Fatalf("%s independent Record = %+v, want whiteboard false pre-router true", target.path, rec)
			}

			// Presence-aware validation rejects null and non-boolean values without writes.
			beforeList, beforeKeys := len(h.runner.List()), h.keys.n
			for _, invalid := range []any{nil, "true", 1, []any{}, map[string]any{"x": true}} {
				body := clone(target.base)
				body["user_message_pre_router"] = invalid
				res := post(body)
				if res.status != http.StatusBadRequest {
					t.Fatalf("%s invalid %#v = %d %s, want 400", target.path, invalid, res.status, res.body)
				}
			}
			if len(h.runner.List()) != beforeList || h.keys.n != beforeKeys {
				t.Fatalf("%s invalid creates left a partial lead or key (list %d -> %d, keys %d -> %d)", target.path, beforeList, len(h.runner.List()), beforeKeys, h.keys.n)
			}
		})
	}

	// Worker creation rejects the field regardless of its value.
	beforeList := len(h.runner.List())
	for _, value := range []any{true, false, nil} {
		body := map[string]any{"root": h.root, "profile": "worker", "user_message_pre_router": value}
		res := h.route(localBrowser, http.MethodPost, "/agents", body)
		if res.status != http.StatusBadRequest {
			t.Fatalf("worker create pre-router=%#v = %d %s, want 400", value, res.status, res.body)
		}
	}
	if len(h.runner.List()) != beforeList {
		t.Fatal("rejected worker pre-router create created a conversation")
	}

	// Direct companion lead creation with the field is rejected as well.
	if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{CompanionRole: "director", UserMessagePreRouter: true}); requestStatus(err) != http.StatusBadRequest {
		t.Fatalf("companion CreateLead pre-router = %d (%v), want 400", requestStatus(err), err)
	}

	// Strict permission-create accepts the allowlisted field but still rejects unknown fields.
	strict := clone(targets[1].base)
	strict["user_message_pre_router"] = true
	if res := h.route(localBrowser, http.MethodPost, targets[1].path, strict); res.status != http.StatusCreated {
		t.Fatalf("strict permission create = %d %s, want 201", res.status, res.body)
	}
	unknown := clone(targets[1].base)
	unknown["unknown_field"] = true
	if res := h.route(localBrowser, http.MethodPost, targets[1].path, unknown); res.status != http.StatusBadRequest {
		t.Fatalf("strict unknown field = %d %s, want 400", res.status, res.body)
	}
}
