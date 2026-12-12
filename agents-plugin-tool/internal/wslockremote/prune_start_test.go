package wslockremote

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPruneStartLimits(t *testing.T) {
	for _, tc := range []struct {
		ttl   int
		bytes int64
		bad   bool
	}{{0, 0, false}, {168, 123, false}, {87600, 0, false}, {-1, 0, true}, {87601, 0, true}, {1, -1, true}} {
		s := Control{Type: ControlStart, Domain: uuid.NewString(), Project: "p", WorktreeKey: "key", Lane: "lane", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, PruneTTLHours: tc.ttl, PruneMaxBytes: tc.bytes}
		if err := ValidateStart(&s); (err != nil) != tc.bad {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

// TestPruneStartGocacheLimits covers the additive shared Go build cache start
// fields: a negative cap is the disable sentinel and stays valid, while
// protect hours must be 0 (default) or 1..87600.
func TestPruneStartGocacheLimits(t *testing.T) {
	for _, tc := range []struct {
		hours int
		bytes int64
		bad   bool
	}{{0, 0, false}, {6, 123, false}, {87600, -1, false}, {0, -9223372036854775808, false}, {-1, 0, true}, {87601, 0, true}} {
		s := Control{Type: ControlStart, Domain: uuid.NewString(), Project: "p", WorktreeKey: "key", Lane: "lane", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, PruneGocacheProtectHours: tc.hours, PruneGocacheMaxBytes: tc.bytes}
		if err := ValidateStart(&s); (err != nil) != tc.bad {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

// TestPruneStartGocacheJSONCompat pins the T0 additive JSON contract for the
// start frame: the new fields appear under their names when set, stay omitted
// when zero, round-trip, are ignored by older readers, and never break a
// worker decoding unknown future fields alongside them.
func TestPruneStartGocacheJSONCompat(t *testing.T) {
	s := Control{Type: ControlStart, Lane: "lane", Domain: "domain-id", PruneGocacheMaxBytes: 4096, PruneGocacheProtectHours: 12}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"prune_gocache_max_bytes":4096`, `"prune_gocache_protect_hours":12`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("missing %s in %s", key, raw)
		}
	}
	var back Control
	if err := json.Unmarshal(raw, &back); err != nil || back.PruneGocacheMaxBytes != 4096 || back.PruneGocacheProtectHours != 12 {
		t.Fatalf("%+v %v", back, err)
	}
	zeroRaw, err := json.Marshal(Control{Type: ControlStart})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "prune_gocache") {
		t.Fatalf("zero fields emitted: %s", zeroRaw)
	}
	// An older reader keeps the legacy fields and never sees the additions.
	var old struct{ Type, Lane, Domain string }
	if err := json.Unmarshal(raw, &old); err != nil || old.Type != ControlStart || old.Lane != "lane" || old.Domain != "domain-id" {
		t.Fatal(old, err)
	}
	// Unknown future fields next to the new ones stay tolerable on decode.
	var tolerated Control
	future := `{"type":"start","prune_gocache_max_bytes":4096,"future":{"x":1}}`
	if err := json.Unmarshal([]byte(future), &tolerated); err != nil || tolerated.PruneGocacheMaxBytes != 4096 {
		t.Fatalf("%+v %v", tolerated, err)
	}
}

func TestPruneCacheValidateStart(t *testing.T) {
	for _, tc := range pruneCacheSubpathCases() {
		t.Run(tc.name, func(t *testing.T) {
			s := Control{Type: ControlStart, Domain: uuid.NewString(), Project: "p", WorktreeKey: "key", Lane: "lane", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, PruneCacheSubpaths: tc.paths, PruneCacheMaxBytes: 123}
			if err := ValidateStart(&s); (err != nil) != tc.bad {
				t.Fatal(err)
			}
			if !tc.bad {
				for _, p := range s.PruneCacheSubpaths {
					if strings.HasPrefix(p, "./") || strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
						t.Fatal("not normalized", s.PruneCacheSubpaths)
					}
				}
			}
		})
	}
	for _, value := range []int64{-1, 0, 1, 9223372036854775807} {
		s := Control{Type: ControlStart, Domain: uuid.NewString(), Project: "p", WorktreeKey: "key", Lane: "lane", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, PruneCacheMaxBytes: value}
		if err := ValidateStart(&s); (err != nil) != (value < 0) {
			t.Fatal(value, err)
		}
	}
}
