package wsconfigservice

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestFamilyKeyAndReviewRuleResolution(t *testing.T) {
	t.Parallel()

	if got := FamilyKey(wsconfig.ReviewRulePrefix + "default_posture"); got != "review.rules.*" {
		t.Fatalf("FamilyKey(default_posture) = %q, want %q", got, "review.rules.*")
	}
	if got := FamilyKey(wsconfig.ReviewRulePrefix + "custom-slot"); got != "review.rules.*" {
		t.Fatalf("FamilyKey(custom-slot) = %q, want %q", got, "review.rules.*")
	}

	c, err := NewCatalog([]Rule{{
		Key: wsconfig.ReviewRulePrefix + "*",
		BuiltinSlots: map[string]string{
			wsconfig.ReviewRulePrefix + "default_posture": "builtin posture",
		},
		Normalize: func(v string) (string, error) { return v, nil },
	}})
	if err != nil {
		t.Fatal(err)
	}

	builtin, ok := c.rule(wsconfig.ReviewRulePrefix + "default_posture")
	if !ok {
		t.Fatal("builtin review rule slot not resolved")
	}
	if builtin.Key != wsconfig.ReviewRulePrefix+"default_posture" || builtin.Default != "builtin posture" || builtin.Seed == nil || *builtin.Seed != "builtin posture" {
		t.Fatalf("builtin rule = %+v", builtin)
	}

	custom, ok := c.rule(wsconfig.ReviewRulePrefix + "custom-slot")
	if !ok {
		t.Fatal("custom review rule slot not resolved")
	}
	if custom.Key != wsconfig.ReviewRulePrefix+"custom-slot" || custom.Default != "" || custom.Seed != nil {
		t.Fatalf("custom rule = %+v", custom)
	}

	if _, ok := c.rule(wsconfig.ReviewRulePrefix + "Bad"); ok {
		t.Fatal("invalid review rule slot resolved")
	}
}
