package wsconfig

import (
	"encoding/json"
	"os"
	"testing"
)

// TestTierRoutingBadgeForegroundParity pins Foreground against the fixture the
// frontend bundle-badge.ts test also reads, so the Settings editor preview and
// every server-rendered badge pick the same text color for a fill.
func TestTierRoutingBadgeForegroundParity(t *testing.T) {
	raw, err := os.ReadFile("testdata/tier_routing_badge_foreground.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Presets []struct {
			ID    string `json:"id"`
			Color string `json:"color"`
		} `json:"presets"`
		Cases []struct {
			Color      string `json:"color"`
			Foreground string `json:"foreground"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Presets) != 8 || len(fixture.Cases) == 0 {
		t.Fatalf("fixture has %d presets and %d cases; want 8 presets and some cases", len(fixture.Presets), len(fixture.Cases))
	}
	covered := map[string]bool{}
	for _, c := range fixture.Cases {
		covered[c.Color] = true
		if got := (TierRoutingBadge{Text: "AB", Color: c.Color}).Foreground(); got != c.Foreground {
			t.Errorf("Foreground(%q) = %s, want %s", c.Color, got, c.Foreground)
		}
	}
	for _, p := range fixture.Presets {
		if !covered[p.Color] {
			t.Errorf("preset %s %s has no foreground case", p.ID, p.Color)
		}
		badge := TierRoutingBadge{Text: "AB", Color: p.Color}
		if !badge.Valid() {
			t.Errorf("preset %s %s is not a valid badge color", p.ID, p.Color)
		}
		fg := badge.Foreground()
		if ratio := tierBadgeContrast(p.Color, fg); ratio < 4.5 {
			t.Errorf("preset %s %s on %s contrast %.3f < 4.5", p.ID, p.Color, fg, ratio)
		}
	}
}

func tierBadgeContrast(a, b string) float64 {
	la, lb := tierBadgeLuminance(a), tierBadgeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
