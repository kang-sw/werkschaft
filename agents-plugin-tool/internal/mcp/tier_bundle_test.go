package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestTierBundleRecordFromSnapshot(t *testing.T) {
	t.Parallel()

	for _, bundle := range []string{"", "budget"} {
		rec := recordFromSnapshot(wsdashboard.AgentRecordSnapshot{ReplyID: "child", Tier: "medium", TierBundle: bundle}, "secret")
		if rec.TierBundle != bundle || rec.Tier != "medium" {
			t.Fatalf("snapshot copy = %+v", rec)
		}
	}
}
