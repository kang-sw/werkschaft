package wsconvidx

import (
	"context"
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestUserKeywordCountsAllHitsAndSourceBoundaries(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records := []wslive.RingRecord{}
	for i := 0; i < 75; i++ {
		records = append(records, makeRingRec(fmt.Sprintf("entry-%03d", i), wslive.RingUser, 3600000+int64(i), "failure regression"))
	}
	records = append(records, makeRingRec("reply", wslive.RingReply, 3600100, "failure"))
	records = append(records, makeRingRec("past", wslive.RingUser, 1000, "failure"))
	records = append(records, makeRingRec("future", wslive.RingUser, 7200000, "failure"))
	if err = store.ApplyDelta(ctx, "lead", "/root", records, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := store.UserKeywordCounts(ctx, "failure", 3600000, 7200000)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Count != 75 || rows[0].HourStart != 3600000 || rows[0].Workspace != "/root" || rows[0].SessionID != "lead" {
		t.Fatalf("aggregate=%+v", rows)
	}
	if _, err = store.UserKeywordCounts(ctx, "", 0, 7200000); err == nil {
		t.Fatal("empty keyword accepted")
	}
	if rows, err = store.UserKeywordCounts(ctx, "failure OR regression", 0, 7200000); err != nil || len(rows) != 0 {
		t.Fatalf("literal phrase became expression: %+v %v", rows, err)
	}
}
