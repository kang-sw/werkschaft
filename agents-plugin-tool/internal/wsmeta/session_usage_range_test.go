package wsmeta

import (
	"context"
	"maps"
	"testing"
)

func TestSessionUsageRangeIndexed(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	assertSessionUsageIndexedPlan(t, s, "idx_session_token_usage_expiry", sessionUsageRangeSQL, 100, 200)
}

func TestSessionUsageRangeBoundariesAndGroups(t *testing.T) {
	ctx := context.Background()
	s := openDailyUsageTestStore(t, Options{})
	// Generate a real carry row with a timestamp inside the wider query.
	turns := []SessionTokenUsageTurn{
		sessionTurn("folded", "a", 50),
		sessionTurn("before", "a", 99),
		sessionTurn("first", "a", 100),
		sessionTurn("last", "b", 199),
		sessionTurn("end", "a", 200),
	}
	otherAccount := sessionTurn("account", "a", 101)
	otherAccount.AccountKey = "work"
	otherHarness := sessionTurn("harness", "a", 102)
	otherHarness.Harness = "other"
	otherModel := sessionTurn("model", "a", 103)
	otherModel.Model = "second"
	otherModel.Turns = 7
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{
		SessionTurns:         append(turns, otherAccount, otherHarness, otherModel),
		SessionPruneBeforeMs: 99,
	}); err != nil {
		t.Fatal(err)
	}
	if rows := loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}}); len(rows) == 0 || !rows[0].IsCarry() || rows[0].TsMs != 50 {
		t.Fatalf("missing carry fixture: %+v", rows)
	}

	type key struct{ harness, account, model string }
	type sums [5]int64 // input, output, cache read, cache write, turns
	for _, tc := range []struct {
		start, end int64
		want       map[key]sums
	}{
		{50, 100, map[key]sums{{"h", "", "m"}: {2, 3, 4, 5, 1}}},
		{100, 200, map[key]sums{
			{"h", "", "m"}:      {4, 6, 8, 10, 2},
			{"h", "work", "m"}:  {2, 3, 4, 5, 1},
			{"other", "", "m"}:  {2, 3, 4, 5, 1},
			{"h", "", "second"}: {2, 3, 4, 5, 7},
		}},
		{200, 201, map[key]sums{{"h", "", "m"}: {2, 3, 4, 5, 1}}},
		{201, 202, nil},
	} {
		rows, err := s.LoadSessionTokenUsageRange(ctx, tc.start, tc.end)
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[key]sums)
		for _, r := range rows {
			got[key{r.Harness, r.AccountKey, r.Model}] = sums{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.Turns}
		}
		if len(rows) != len(tc.want) || !maps.Equal(got, tc.want) {
			t.Errorf("[%d,%d) rows = %+v, want %v", tc.start, tc.end, rows, tc.want)
		}
	}
}
