package wsagent

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSessionControlsGETRevisionAndBusy(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	first := true
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WhiteboardFirst: &first, Model: "sonnet"})
	if err != nil {
		t.Fatal(err)
	}
	id := st.ID
	meta, ok := h.runner.SessionMeta(id)
	if !ok || !meta.WhiteboardOnly || meta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial meta = %+v, ok=%v", meta, ok)
	}
	get := func() (State, map[string]any) {
		t.Helper()
		res := h.route(localBrowser, http.MethodGet, "/agents/"+id, nil)
		if res.status != http.StatusOK {
			t.Fatalf("GET /agents/%s = %d %s", id, res.status, res.body)
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(res.body), &raw); err != nil {
			t.Fatal(err)
		}
		return decodeState(t, res), raw
	}
	got, raw := get()
	if got.WhiteboardOnlyRev != meta.WhiteboardOnlyRev || got.WhiteboardOnlyRev <= 0 {
		t.Fatalf("GET revision = %d, want %d", got.WhiteboardOnlyRev, meta.WhiteboardOnlyRev)
	}
	if _, present := raw["whiteboard_only_rev"]; !present {
		t.Fatalf("GET omitted whiteboard_only_rev: %s", raw)
	}
	if got.WhiteboardSidecarBusy {
		t.Fatalf("idle lead reported busy: %+v", got)
	}
	if _, present := raw["whiteboard_sidecar_busy"]; present {
		t.Fatalf("idle GET should omit whiteboard_sidecar_busy: %s", raw)
	}

	if _, err := h.runner.SetWhiteboardOnly(id, false); err != nil {
		t.Fatal(err)
	}
	offMeta, ok := h.runner.SessionMeta(id)
	if !ok || offMeta.WhiteboardOnly || offMeta.WhiteboardOnlyRev <= meta.WhiteboardOnlyRev {
		t.Fatalf("OFF meta = %+v, ok=%v (previous rev %d)", offMeta, ok, meta.WhiteboardOnlyRev)
	}
	got, raw = get()
	if got.WhiteboardOnly || got.WhiteboardOnlyRev != offMeta.WhiteboardOnlyRev {
		t.Fatalf("GET after OFF = %+v, want rev %d", got, offMeta.WhiteboardOnlyRev)
	}
	if _, err := h.runner.SetWhiteboardOnly(id, true); err != nil {
		t.Fatal(err)
	}
	res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]any{"whiteboard_sidecar": true})
	if res.status != http.StatusOK || !decodeState(t, res).WhiteboardSidecar {
		t.Fatalf("enable sidecar = %d %s", res.status, res.body)
	}

	h.send(id, "hold")
	holder := h.holder(id)
	wstestutil.Wait(t, "turn input reaches holder", func() (bool, string) {
		return len(h.userInputs(holder)) == 1, "waiting for user input"
	})
	got, raw = get()
	if !got.WhiteboardSidecarBusy || raw["whiteboard_sidecar_busy"] != true {
		t.Fatalf("busy GET = %+v, raw=%s", got, raw)
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)
	got, raw = get()
	if got.WhiteboardSidecarBusy {
		t.Fatalf("idle GET after turn reported busy: %+v", got)
	}
	if _, present := raw["whiteboard_sidecar_busy"]; present {
		t.Fatalf("idle GET after turn should omit whiteboard_sidecar_busy: %s", raw)
	}
}

func TestSessionControlsStateJSONCompatibility(t *testing.T) {
	state := State{Lead: true, WhiteboardOnly: true, WhiteboardOnlyRev: 42, WhiteboardSidecar: true, WhiteboardSidecarBusy: true}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"whiteboard_only_rev":42`, `"whiteboard_sidecar_busy":true`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("state JSON lacks %s: %s", field, raw)
		}
	}
	type oldClientState struct {
		Lead              bool `json:"lead,omitempty"`
		WhiteboardOnly    bool `json:"whiteboard_only,omitempty"`
		WhiteboardSidecar bool `json:"whiteboard_sidecar,omitempty"`
	}
	var old oldClientState
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatalf("old client rejected new state: %v", err)
	}
	if !old.Lead || !old.WhiteboardOnly || !old.WhiteboardSidecar {
		t.Fatalf("old client state = %+v", old)
	}

	legacyRaw := []byte(`{"lead":true,"whiteboard_only":true,"whiteboard_sidecar":true}`)
	var got State
	if err := json.Unmarshal(legacyRaw, &got); err != nil {
		t.Fatalf("new client rejected old state: %v", err)
	}
	if !got.Lead || !got.WhiteboardOnly || !got.WhiteboardSidecar || got.WhiteboardOnlyRev != 0 || got.WhiteboardSidecarBusy {
		t.Fatalf("old state decoded to %+v", got)
	}
	encoded, err := json.Marshal(State{Lead: true, WhiteboardOnly: true, WhiteboardSidecar: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"whiteboard_only_rev", "whiteboard_sidecar_busy"} {
		if strings.Contains(string(encoded), `"`+field+`"`) {
			t.Fatalf("zero additive field %s was not omitted: %s", field, encoded)
		}
	}
}

func TestSessionControlsStrictDecoders(t *testing.T) {
	h := permissionHarness(t)
	h.opts.ReserveWhiteboardSidecarChange = allowBoardModeChange
	h.start()
	wstestutil.WaitSignal(t, "initial holder scan", h.runner.rejoined)
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := st.ID
	beforeList, beforeKeys := len(h.runner.List()), h.keys.n
	before := mustJSON(t, h.record(id))
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "unknown_field": true}},
		{"/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "whiteboard_sidecar": nil}},
		{"/agents/" + id + "/settings/permission", map[string]any{"permission_level": "read-only", "whiteboard_sidecar": true}},
		{"/agents/" + id + "/settings/permission", map[string]any{"permission_level": "read-only", "unknown_field": true}},
		{"/agents/" + id + "/settings/permission", map[string]any{"permission_level": "read-only", "model": nil}},
		{"/agents/" + id + "/settings/dashboard-control", map[string]any{"dashboard_control_access": true, "whiteboard_sidecar": true}},
		{"/agents/" + id + "/settings/dashboard-control", map[string]any{"dashboard_control_access": true, "computer_use_access": true}},
		{"/agents/" + id + "/settings/dashboard-control", map[string]any{"dashboard_control_access": true, "unknown_field": true}},
	} {
		res := h.route(localBrowser, http.MethodPost, tc.path, tc.body)
		if res.status != http.StatusBadRequest || !strings.Contains(res.body, "unknown or null") {
			t.Fatalf("%s %v = %d %s, want strict 400", tc.path, tc.body, res.status, res.body)
		}
	}
	if len(h.runner.List()) != beforeList || h.keys.n != beforeKeys {
		t.Fatal("strict rejection left a partial lead or key")
	}
	if string(mustJSON(t, h.record(id))) != string(before) {
		t.Fatal("strict rejection changed the lead record")
	}
	if res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings/permission", map[string]any{"permission_level": "read-only"}); res.status != http.StatusOK {
		t.Fatalf("strict settings/permission route broke: %d %s", res.status, res.body)
	}
	if res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings/dashboard-control", map[string]any{"dashboard_control_access": true}); res.status != http.StatusOK {
		t.Fatalf("strict dashboard-control route broke: %d %s", res.status, res.body)
	}
}

func TestSessionControlsComputerUseRemoteStateJSON(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(State{ID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "computer_use_remote") {
		t.Fatalf("zero remote state not omitted: %s", raw)
	}
	raw, err = json.Marshal(State{ID: "a", ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk", ComputerUseRemoteAccessEffective: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"computer_use_remote_access":true`, `"computer_use_remote_profile":"desk"`, `"computer_use_remote_access_effective":true`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("state JSON lacks %s: %s", field, raw)
		}
	}
	var old struct {
		ID                string `json:"id"`
		ComputerUseAccess bool   `json:"computer_use_access"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.ID != "a" {
		t.Fatalf("old reader: %+v %v", old, err)
	}
	// closedState mirrors the bound grant; an unbound bit never projects.
	if st := closedState(Record{ReplyID: "c", Lead: true, ComputerUseRemoteAccess: true}); st.ComputerUseRemoteAccess || st.ComputerUseRemoteAccessEffective {
		t.Fatalf("unbound bit projected: %+v", st)
	}
}
