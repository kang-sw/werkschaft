package wsconfig

import (
	"encoding/json"
	"testing"
)

func TestHostedLeadIdleTimeoutScopes(t *testing.T) {
	sess := newFakeSessionStore()
	r, opts := newTestResolver(t, map[string]string{ItemHostedLeadIdleTimeoutSeconds: "900"}, sess)
	opts.RepoRoot = t.TempDir()
	r = NewResolver(opts, map[string]string{ItemHostedLeadIdleTimeoutSeconds: "900"}, sess, sess)
	for _, scope := range []Scope{ScopeGlobal, ScopeRepo, ScopeProject, ScopeSession} {
		if err := r.Set(ItemHostedLeadIdleTimeoutSeconds, "42", SetOptions{ExplicitScope: scope, SessionKey: "lead"}); err != nil {
			t.Fatal(scope, err)
		}
		v, err := r.Get("lead", ItemHostedLeadIdleTimeoutSeconds)
		if err != nil || v.Value != "42" {
			t.Fatalf("%s: %+v %v", scope, v, err)
		}
		if err := r.Unset(ItemHostedLeadIdleTimeoutSeconds, SetOptions{ExplicitScope: scope, SessionKey: "lead"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Set(ItemHostedLeadIdleTimeoutSeconds, "123", SetOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err := r.Get("lead", ItemHostedLeadIdleTimeoutSeconds)
	if err != nil || v.Scope != ScopeGlobal {
		t.Fatalf("default scope: %+v %v", v, err)
	}
}

// Old readers retain unknown scalar keys in the generic Overrides map (T0).
func TestHostedLeadIdleTimeoutLegacyRoundTrip(t *testing.T) {
	type legacyConfig struct {
		Overrides map[string]string `json:"overrides,omitempty"`
	}
	raw := []byte(`{"overrides":{"hosted.lead_idle_timeout_seconds":"123","unrelated":"kept"}}`)
	var old legacyConfig
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	old.Overrides["unrelated"] = "changed"
	saved, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var current Config
	if err := json.Unmarshal(saved, &current); err != nil {
		t.Fatal(err)
	}
	if current.Overrides[ItemHostedLeadIdleTimeoutSeconds] != "123" {
		t.Fatal("legacy save lost lead timeout")
	}
}
