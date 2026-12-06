package wsconfig

import "testing"

// These stored user-node values predate the prose-writer packaged role.
// A design override makes accidental inheritance observable at every size.
func TestLegacyProseWriterNodeKeepsUserFallthrough(t *testing.T) {
	for _, pointers := range []string{
		`{}`,
		`{"small":"claude.large"}`,
		`{"medium":"claude.small","xlarge":"claude.medium"}`,
		`{"*":"claude.*","small":"codex.large"}`,
		`{"*":"design:*"}`,
	} {
		t.Run(pointers, func(t *testing.T) {
			raw := `{"nodes":{"design":{"*":"claude.*"},"prose-writer":` + pointers + `}}`
			routing := mustRouting(t, raw)
			var oldRoles []TierRole
			for _, role := range groupTierRoles {
				if role.Name != "prose-writer" {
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
					token := "prose-writer:" + size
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

func TestUnstoredProseWriterStillInheritsPackagedParent(t *testing.T) {
	g := groupGraph(t, `{"nodes":{"design":{"*":"claude.*"}}}`)
	for _, size := range TierSizes {
		got := mustResolve(t, g, "prose-writer:"+size, "codex")
		if got.Harness != "claude" || got.Trace() != "prose-writer:"+size+" -> design:"+size+" -> claude."+size {
			t.Fatalf("unstored role %s = %+v (%s)", size, got, got.Trace())
		}
	}
}

// A stored design override reaches the new role, while a role override is
// independent. Removing the packaged role models the old reader's user node.
func TestProseWriterOverridesAreIndependentAndOldReaderLoads(t *testing.T) {
	raw := `{"nodes":{"design":{"*":"claude.*"},"prose-writer":{"*":"pi.*"}}}`
	routing := mustRouting(t, raw)
	var oldRoles []TierRole
	for _, role := range groupTierRoles {
		if role.Name != "prose-writer" {
			oldRoles = append(oldRoles, role)
		}
	}
	for _, roles := range [][]TierRole{oldRoles, groupTierRoles} {
		g := NewTierGraph(roles, routing, nil, testHarnesses)
		if err := g.Err(); err != nil {
			t.Fatal(err)
		}
		for _, size := range TierSizes {
			for name, want := range map[string]string{"prose-writer": "pi", "mockup-writer": "claude", "ticket-worker": "codex"} {
				got := mustResolve(t, g, name+":"+size, "codex")
				if got.Harness != want {
					t.Errorf("%s:%s = %+v, want %s", name, size, got, want)
				}
			}
		}
	}
}
