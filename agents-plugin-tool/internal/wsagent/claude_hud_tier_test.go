package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"testing"
)

func TestDashboardTierRegistration(t *testing.T) {
	t.Parallel()
	for _, set := range []wsdashboard.HarnessTraitSet{BuiltinDashboardHarnesses(), policyRunner(BuiltinBackendRegistrations()).DashboardHarnesses()} {
		match := set[BackendClaude].Tier.ModelsMatch
		for _, tc := range []struct {
			a, b string
			want bool
		}{
			{"sonnet", "claude-sonnet-4-6", true}, {"claude-opus-4-6", "opus", true},
			{"haiku", "claude-haiku-4-5", true}, {"fable", "claude-fable-1", false},
			{"sonnet", "claude-sonnet-", false}, {"sonnet", "claude-sonnet-latest", false},
			{"sonnet", "claude-sonnet", false}, {"sonnet", "claude-opus-4-6", false},
			{"claude-sonnet-4-5", "claude-sonnet-4-6", false},
		} {
			if got := match(tc.a, tc.b); got != tc.want {
				t.Fatalf("%q %q = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		}
		if set[BackendCodex].Tier != nil {
			t.Fatal("alias matching leaked into another backend")
		}
		agy := set[BackendAgy].Tier
		if agy.Name != "agy" || len(agy.Aliases) != 1 || agy.Aliases[0] != "antigravity" {
			t.Fatalf("agy policy: %+v", agy)
		}
		pi := set[BackendPiRPC].Tier
		if pi.Name != "pi" || pi.Lookup != "pi-rpc" {
			t.Fatalf("legacy tier lookup: %+v", pi)
		}
	}
	set := BuiltinDashboardHarnesses()
	set[BackendAgy].Tier.Aliases[0] = "changed"
	if BuiltinDashboardHarnesses()[BackendAgy].Tier.Aliases[0] != "antigravity" {
		t.Fatal("dashboard projection shares builtin aliases")
	}
	reg := BuiltinBackendRegistrations()[BackendAgy]
	copy := cloneBackendRegistration(reg)
	copy.Dashboard.Tier.Aliases[0] = "changed"
	if reg.Dashboard.Tier.Aliases[0] != "antigravity" {
		t.Fatal("clone shares tier aliases")
	}
}
