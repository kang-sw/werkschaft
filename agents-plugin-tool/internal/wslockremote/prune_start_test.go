package wslockremote

import (
	"github.com/google/uuid"
	"testing"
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
