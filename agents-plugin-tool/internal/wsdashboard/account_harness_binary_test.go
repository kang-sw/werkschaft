package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestAccountHarnessBinaryStatusSelectAndRescan(t *testing.T) {
	d := authFixture(t)
	selected := ""
	scans := 0
	binary := &HarnessBinaryTraits{
		Command: "fixture", ConfigKey: "dashboard.fixture_binary",
		Status: func() HarnessBinaryStatus {
			return HarnessBinaryStatus{ConfiguredOverride: selected, BinaryPath: "/fixture/cli", BinarySource: "path", DiscoveredBinaries: []HarnessBinaryCandidate{
				{Path: "/fixture/cli", Source: "path", Recommended: true},
			}}
		},
		Validate: func(path string) error {
			if path != "" && !strings.HasPrefix(path, "/") {
				return errors.New("absolute path required")
			}
			return nil
		},
		Select: func(path string) error { selected = path; return nil },
		Rescan: func(context.Context) { scans++ },
	}
	d.harnesses = HarnessTraitSet{"fixture": {Binary: binary}}
	// The picker remains visible even without a credential/usage provider.
	r := requestAccount(t, d, http.MethodGet, "status", "")
	if r.Code != 200 {
		t.Fatalf("status=%d %s", r.Code, r.Body.String())
	}
	var status accountStatus
	if err := json.Unmarshal(r.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.HarnessAuth) != 1 || status.HarnessAuth[0].BinaryPath != "/fixture/cli" {
		t.Fatalf("status=%+v", status.HarnessAuth)
	}
	r = requestAccount(t, d, http.MethodPost, "harness-binary/select", `{"harness":"fixture","path":"relative"}`)
	if r.Code != 422 || selected != "" || !strings.Contains(r.Body.String(), "binary_path_invalid") {
		t.Fatalf("invalid select=%d %s selected=%q", r.Code, r.Body.String(), selected)
	}
	r = requestAccount(t, d, http.MethodPost, "harness-binary/select", `{"harness":"fixture","path":"/custom/cli"}`)
	if r.Code != 200 || selected != "/custom/cli" {
		t.Fatalf("select=%d %s", r.Code, r.Body.String())
	}
	r = requestAccount(t, d, http.MethodPost, "harness-binary/select", `{"harness":"fixture","path":""}`)
	if r.Code != 200 || selected != "" {
		t.Fatalf("restore=%d %s", r.Code, r.Body.String())
	}
	r = requestAccount(t, d, http.MethodPost, "harness-binary/rescan", `{}`)
	if r.Code != 200 || scans != 1 {
		t.Fatalf("rescan=%d %s count=%d", r.Code, r.Body.String(), scans)
	}
	r = requestAccount(t, d, http.MethodPost, "harness-binary/select", `{"harness":"unknown","path":""}`)
	if r.Code != 400 {
		t.Fatalf("unknown harness=%d", r.Code)
	}
	// The account router's same-origin/method gates cover both new mutations.
	r = requestAccount(t, d, http.MethodGet, "harness-binary/rescan", "")
	if r.Code != 405 {
		t.Fatalf("unsafe GET=%d", r.Code)
	}
	req := authRequest(http.MethodPost, accountPrefix+"harness-binary/rescan", `{}`)
	req.AddCookie(authCookie(t, d))
	req.Header.Set("Origin", "https://untrusted.example")
	if r = authServe(d, req); r.Code != 403 {
		t.Fatalf("foreign origin=%d", r.Code)
	}
}

func TestAccountHarnessBinaryMissingOverrideOverridesAvailability(t *testing.T) {
	d := authFixture(t)
	d.harnesses = HarnessTraitSet{"fixture": {Binary: &HarnessBinaryTraits{Status: func() HarnessBinaryStatus {
		return HarnessBinaryStatus{ConfiguredOverride: "/gone/cli", BinarySource: "missing_override", DiscoveredBinaries: []HarnessBinaryCandidate{{Path: "/other/cli", Source: "path", Recommended: true}}}
	}}}}
	out := d.withHarnessBinaryStatus([]harnessAuthSnapshot{{Harness: "fixture", Available: true, AuthRequired: true}})
	if len(out) != 1 || out[0].Available || !out[0].AuthRequired || out[0].BinarySource != "missing_override" {
		t.Fatalf("missing status=%+v", out)
	}
}
