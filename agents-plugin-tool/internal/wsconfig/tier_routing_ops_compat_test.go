package wsconfig

import "testing"

// These stored user-node values predate the ops-runner packaged role.
// An ops override makes accidental inheritance observable at every size.
func TestLegacyOpsRunnerNodeKeepsUserFallthrough(t *testing.T) {
	for _, pointers := range []string{
		`{}`,
		`{"small":"claude.large"}`,
		`{"medium":"claude.small","xlarge":"claude.medium"}`,
		`{"*":"claude.*","small":"codex.large"}`,
		`{"*":"ops:*"}`,
	} {
		t.Run(pointers, func(t *testing.T) {
			raw := `{"nodes":{"ops":{"*":"claude.*"},"ops-runner":` + pointers + `}}`
			routing := mustRouting(t, raw)
			var oldRoles []TierRole
			for _, role := range groupTierRoles {
				if role.Name != "ops-runner" {
					oldRoles = append(oldRoles, role)
				}
			}
			old := NewTierGraph(oldRoles, routing, nil, testHarnesses)
			current := NewTierGraph(groupTierRoles, routing, nil, testHarnesses)
			for _, graph := range []*TierGraph{old, current} {
				if err := graph.Err(); err != nil {
					t.Fatal(err)
				}
			}
			for _, caller := range []string{"codex", "pi"} {
				for _, size := range TierSizes {
					token := "ops-runner:" + size
					want := mustResolve(t, old, token, caller)
					got := mustResolve(t, current, token, caller)
					if got.Trace() != want.Trace() || got.Harness != want.Harness ||
						got.Size != want.Size || got.CallerFallthrough != want.CallerFallthrough {
						t.Errorf("%s caller %s: got %+v (%s), want %+v (%s)", token, caller, got, got.Trace(), want, want.Trace())
					}
				}
			}
		})
	}
}

func TestUnstoredOpsRunnerStillInheritsPackagedParent(t *testing.T) {
	g := groupGraph(t, `{"nodes":{"ops":{"*":"claude.*"}}}`)
	for _, size := range TierSizes {
		got := mustResolve(t, g, "ops-runner:"+size, "codex")
		if got.Harness != "claude" || got.Trace() != "ops-runner:"+size+" -> ops:"+size+" -> claude."+size {
			t.Fatalf("unstored role %s = %+v (%s)", size, got, got.Trace())
		}
	}
}
