package main

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestEphemeralFoldAdapter(t *testing.T) {
	t.Parallel()
	thought, visible := int64(9), int64(0)
	code := wsagent.EphemeralErrRejectedSummary
	for _, src := range []wsagent.EphemeralCallSummary{
		{ID: "plain", Status: wsagent.EphemeralStatusRunning},
		{
			ID: "fold", Status: wsagent.EphemeralStatusFailed, ErrorCode: &code,
			Flags: wsagent.EphemeralCallFlags{Rejected: true},
			Fold: &wsagent.EphemeralFoldDiagnostics{
				ObservedWindow: 1048576, EffectiveWindow: 500000, Source: "overflow",
				FixedBytes: 110, DeltaBytes: 400, DeltaBudget: 512,
				Pass: 2, Attempt: 1, Validation: "rejected",
			},
			Usage: &wsagent.EphemeralCallUsage{Input: 111, Output: 9, ThoughtTokens: &thought, VisibleOutputTokens: &visible},
		},
	} {
		want, err := json.Marshal(src)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(adaptEphemeralSummary(src))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("adapter JSON = %s, want %s", got, want)
		}
	}
}
