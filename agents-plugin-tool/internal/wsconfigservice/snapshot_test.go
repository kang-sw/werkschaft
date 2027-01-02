package wsconfigservice

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestReviewRulesSnapshotSeedingAndTombstoneHiding(t *testing.T) {
	t.Parallel()

	builtins := map[string]string{
		wsconfig.ReviewRulePrefix + "default_posture": "posture text",
		wsconfig.ReviewRulePrefix + "high_risk":       "high risk text",
		wsconfig.ReviewRulePrefix + "lenses":          "lenses text",
		wsconfig.ReviewRulePrefix + "sage":            "sage text",
		wsconfig.ReviewRulePrefix + "sweep":           "sweep text",
	}
	c, err := NewCatalog([]Rule{{
		Key:          wsconfig.ReviewRulePrefix + "*",
		Type:         "string",
		BuiltinSlots: builtins,
		Normalize:    func(v string) (string, error) { return v, nil },
	}})
	if err != nil {
		t.Fatal(err)
	}

	byKey := func(entries []Entry) map[string]Entry {
		out := make(map[string]Entry, len(entries))
		for _, e := range entries {
			out[e.Key] = e
		}
		return out
	}

	// Unoverridden snapshot seeds all 5 built-in slots with ScopeBuiltin defaults.
	entries := byKey(c.Entries(wsconfig.ScopeGlobal, Layers{
		Files: map[wsconfig.Scope]wsconfig.Config{
			wsconfig.ScopeGlobal:  {},
			wsconfig.ScopeProject: {},
		},
	}))
	for k, want := range builtins {
		e, ok := entries[k]
		if !ok {
			t.Fatalf("missing seeded entry %q", k)
		}
		if e.SourceScope != wsconfig.ScopeBuiltin || e.Default != want || e.Value != want || e.Seed == nil || *e.Seed != want {
			t.Fatalf("%s = %+v, want builtin %q", k, e, want)
		}
	}

	// Tombstone "" in project hides a built-in/global rule, and custom slots from
	// files and session layers appear cleanly.
	customFile := wsconfig.ReviewRulePrefix + "custom-file"
	customSession := wsconfig.ReviewRulePrefix + "custom-session"
	hiddenKey := wsconfig.ReviewRulePrefix + "high_risk"
	entries = byKey(c.Entries(wsconfig.ScopeProject, Layers{
		Files: map[wsconfig.Scope]wsconfig.Config{
			wsconfig.ScopeGlobal: {Overrides: map[string]string{hiddenKey: "global override"}},
			wsconfig.ScopeProject: {Overrides: map[string]string{
				hiddenKey:  "",
				customFile: "project custom",
			}},
		},
		Session: SessionLayer{
			Effective: map[string]string{customSession: "session custom"},
			Own:       map[string]string{customSession: "session custom"},
		},
		SessionAvailable: true,
	}))
	if e := entries[hiddenKey]; e.Value != "" || e.SourceScope != wsconfig.ScopeProject || e.Default != "high risk text" {
		t.Fatalf("hiddenKey = %+v, want empty tombstone at project scope", e)
	}
	if e := entries[customFile]; e.Value != "project custom" || e.SourceScope != wsconfig.ScopeProject || e.Seed != nil || e.Default != "" {
		t.Fatalf("customFile = %+v", e)
	}
	if e := entries[customSession]; e.Value != "session custom" || e.SourceScope != wsconfig.ScopeSession || e.Seed != nil || e.Default != "" {
		t.Fatalf("customSession = %+v", e)
	}

	// Validate tombstone Hide and reset operations across scopes.
	mHide, err := c.Validate(wsconfig.ScopeProject, Operation{Key: hiddenKey, Action: "set", Value: ""})
	if err != nil || mHide.Scalar != "" || mHide.StoredKey != hiddenKey {
		t.Fatalf("validate hide = %+v, %v", mHide, err)
	}
	mReset, err := c.Validate(wsconfig.ScopeProject, Operation{Key: hiddenKey, Action: "reset"})
	if err != nil || mReset.StoredKey != hiddenKey {
		t.Fatalf("validate reset = %+v, %v", mReset, err)
	}
}
