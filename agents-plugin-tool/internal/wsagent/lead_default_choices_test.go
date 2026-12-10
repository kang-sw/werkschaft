package wsagent

import (
	"context"
	"encoding/json"
	"testing"
)

func TestChoicesAdvertisesLeadProfileDefault(t *testing.T) {
	t.Parallel()
	s := registrationChoicesSupport(t, map[string]BackendRegistration{
		"fixture": {Backend: &fakeBackend{}, LeadProfile: "fixture-lead", PermissionModes: []string{"review", "run"}, Profiles: []BuiltinProfileRegistration{leadBuiltinProfile("fixture-lead", "fixture", "run")}},
	})
	h := harnessByName(t, s.Choices(context.Background()), "fixture")
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["default_permission_mode"] != "run" {
		t.Fatalf("default metadata: %s", raw)
	}
}
