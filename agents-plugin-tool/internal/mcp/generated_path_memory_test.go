package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func generatedPathMemoryGrant(path string) wsmeta.GeneratedPathGrant {
	return wsmeta.GeneratedPathGrant{Path: path, Kind: "review", ID: wsstate.FileID{Index: 1}}
}
func generatedPathMemoryBatch(prefix string, count int) []wsmeta.GeneratedPathGrant {
	batch := make([]wsmeta.GeneratedPathGrant, 0, count)
	for i := 0; i < count; i++ {
		batch = append(batch, generatedPathMemoryGrant(fmt.Sprintf("%s%03d", prefix, i)))
	}
	return batch
}
func generatedPathMemoryFixture() (*memoryGeneratedPathStore, *time.Time) {
	now := time.Unix(1000, 0)
	return &memoryGeneratedPathStore{now: func() time.Time { return now }}, &now
}
func generatedPathMemoryAdd(t *testing.T, s *memoryGeneratedPathStore, session string, grants ...wsmeta.GeneratedPathGrant) []wsmeta.GeneratedPathKey {
	t.Helper()
	keys, err := s.GrantGeneratedPaths(context.Background(), session, grants)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if s.sessions[k.SessionKey][k.Path] != nil {
			t.Fatalf("returned retained key: %v", k)
		}
	}
	return keys
}
func generatedPathMemoryConsume(t *testing.T, s *memoryGeneratedPathStore, session, path string, want error) wsmeta.GeneratedPathGrant {
	t.Helper()
	g, err := s.ConsumeGeneratedPath(context.Background(), wsmeta.GeneratedPathKey{SessionKey: session, Path: path})
	if !errors.Is(err, want) {
		t.Fatalf("consume %s/%s: %v, want %v", session, path, err, want)
	}
	return g
}
func generatedPathMemoryCheckIndex(t *testing.T, s *memoryGeneratedPathStore) {
	t.Helper()
	count := 0
	for session, entries := range s.sessions {
		if len(entries) == 0 {
			t.Fatalf("empty session %s retained", session)
		}
		for path, n := range entries {
			count++
			if n.key.SessionKey != session || n.key.Path != path || n.index < 0 || n.index >= len(s.expiry) || s.expiry[n.index] != n {
				t.Fatalf("broken index for %s/%s", session, path)
			}
		}
	}
	if count != len(s.expiry) {
		t.Fatalf("nodes=%d heap=%d", count, len(s.expiry))
	}
}

func TestGeneratedPathMemoryCapAndSelection(t *testing.T) {
	s, _ := generatedPathMemoryFixture()
	generatedPathMemoryAdd(t, s, "other", generatedPathMemoryGrant("protected"))
	var grants []wsmeta.GeneratedPathGrant
	for i := 0; i < 70; i++ {
		grants = append(grants, generatedPathMemoryGrant(fmt.Sprintf("p%02d", i)))
	}
	latest := generatedPathMemoryGrant("p69")
	latest.ID.Index = 99
	grants = append(grants, latest, wsmeta.GeneratedPathGrant{Path: "invalid", Kind: "plan", ID: wsstate.FileID{Index: 1}})
	generatedPathMemoryAdd(t, s, "busy", grants...)
	if len(s.sessions["busy"]) != wsmeta.MaxGeneratedPathGrantsPerSession {
		t.Fatal("wrong cap")
	}
	generatedPathMemoryConsume(t, s, "busy", "p05", wsmeta.ErrGeneratedPathMissing)
	generatedPathMemoryConsume(t, s, "busy", "p06", nil)
	if got := generatedPathMemoryConsume(t, s, "busy", "p69", nil); got.ID.Index != 99 {
		t.Fatal("last duplicate did not win")
	}
	generatedPathMemoryConsume(t, s, "other", "protected", nil)
	generatedPathMemoryCheckIndex(t, s)
}

func TestGeneratedPathMemoryTombstoneFirstAndOldest(t *testing.T) {
	s, now := generatedPathMemoryFixture()
	var grants []wsmeta.GeneratedPathGrant
	for i := 0; i < 64; i++ {
		grants = append(grants, generatedPathMemoryGrant(fmt.Sprintf("p%02d", i)))
	}
	generatedPathMemoryAdd(t, s, "s", grants...)
	generatedPathMemoryConsume(t, s, "s", "p63", nil)
	*now = now.Add(time.Second)
	keys := generatedPathMemoryAdd(t, s, "s", generatedPathMemoryGrant("new"))
	if len(keys) != 1 || keys[0].Path != "p63" {
		t.Fatalf("tombstone eviction: %v", keys)
	}
	keys = generatedPathMemoryAdd(t, s, "s", generatedPathMemoryGrant("newer"))
	if len(keys) != 1 || keys[0].Path != "p00" {
		t.Fatalf("oldest eviction: %v", keys)
	}
	generatedPathMemoryConsume(t, s, "s", "p01", nil)
	generatedPathMemoryCheckIndex(t, s)
}

func TestGeneratedPathMemorySingleUseTTLAndRegrant(t *testing.T) {
	s, now := generatedPathMemoryFixture()
	g := generatedPathMemoryGrant("p")
	generatedPathMemoryAdd(t, s, "s", g)
	generatedPathMemoryConsume(t, s, "wrong", "p", wsmeta.ErrGeneratedPathMissing)
	generatedPathMemoryConsume(t, s, "s", "p", nil)
	generatedPathMemoryConsume(t, s, "s", "p", wsmeta.ErrGeneratedPathConsumed)
	old := s.sessions["s"]["p"]
	*now = now.Add(time.Hour)
	g.ID.Index = 2
	if keys := generatedPathMemoryAdd(t, s, "s", g); len(keys) != 0 {
		t.Fatalf("regrant removed key: %v", keys)
	}
	if old.index != -1 || len(s.expiry) != 1 {
		t.Fatal("regrant left stale heap node")
	}
	if got := generatedPathMemoryConsume(t, s, "s", "p", nil); got.ID != g.ID {
		t.Fatal("stale grant")
	}
	generatedPathMemoryAdd(t, s, "s", g, generatedPathMemoryGrant("live"))
	*now = now.Add(wsmeta.GeneratedPathGrantTTL - time.Nanosecond)
	generatedPathMemoryConsume(t, s, "s", "p", nil)
	*now = now.Add(time.Nanosecond)
	generatedPathMemoryConsume(t, s, "s", "p", wsmeta.ErrGeneratedPathMissing)
	generatedPathMemoryConsume(t, s, "s", "live", wsmeta.ErrGeneratedPathMissing)
	generatedPathMemoryCheckIndex(t, s)
}

func TestGeneratedPathMemoryBoundedPrune(t *testing.T) {
	s, now := generatedPathMemoryFixture()
	for i := 0; i < 3; i++ {
		generatedPathMemoryAdd(t, s, fmt.Sprint(i), generatedPathMemoryBatch("", 64)...)
	}
	*now = now.Add(wsmeta.GeneratedPathGrantTTL)
	// Upsert precedes pruning: the refreshed key must not be reported as absent.
	keys := generatedPathMemoryAdd(t, s, "0", generatedPathMemoryGrant("000"))
	if len(keys) != wsmeta.GeneratedPathGrantPruneBatch {
		t.Fatalf("pruned %d", len(keys))
	}
	if len(s.expiry) != 64 {
		t.Fatalf("remaining %d", len(s.expiry))
	}
	if s.sessions["1"] != nil {
		t.Fatal("empty session retained")
	}
	generatedPathMemoryConsume(t, s, "0", "000", nil)
	generatedPathMemoryCheckIndex(t, s)
	keys = generatedPathMemoryAdd(t, s, "fresh", generatedPathMemoryGrant("p"))
	if len(keys) != 63 {
		t.Fatalf("remaining prune %d", len(keys))
	}
	if len(s.sessions) != 2 || len(s.expiry) != 2 {
		t.Fatal("prune retained stale entries")
	}
	generatedPathMemoryCheckIndex(t, s)
}

func assertGeneratedPathMemorySharedBudget(t *testing.T, s *memoryGeneratedPathStore, now time.Time, keys []wsmeta.GeneratedPathKey, fresh []wsmeta.GeneratedPathGrant, wantRemoved, wantExpiredLeft int) {
	t.Helper()
	if len(keys) != wantRemoved {
		t.Fatalf("removed %d entries, want %d", len(keys), wantRemoved)
	}
	seen := make(map[wsmeta.GeneratedPathKey]bool, len(keys))
	for _, key := range keys {
		if strings.HasPrefix(key.Path, "fresh/") || seen[key] {
			t.Fatalf("unexpected removal key %+v", key)
		}
		seen[key] = true
	}
	expiredLeft := 0
	for _, n := range s.expiry {
		if n.expires <= now.UnixNano() {
			expiredLeft++
		}
	}
	if expiredLeft != wantExpiredLeft {
		t.Fatalf("expired entries remaining = %d, want %d", expiredLeft, wantExpiredLeft)
	}
	for _, g := range fresh {
		generatedPathMemoryConsume(t, s, "0", g.Path, nil)
	}
	generatedPathMemoryCheckIndex(t, s)
}

func TestGeneratedPathMemorySharedExpiryBudgetAcrossCapAndPrune(t *testing.T) {
	t.Run("combined-all-expired", func(t *testing.T) {
		s, now := generatedPathMemoryFixture()
		for i := 0; i < 3; i++ {
			generatedPathMemoryAdd(t, s, fmt.Sprint(i), generatedPathMemoryBatch("", 64)...)
		}
		*now = now.Add(wsmeta.GeneratedPathGrantTTL)
		fresh := generatedPathMemoryBatch("fresh/", 64)
		keys := generatedPathMemoryAdd(t, s, "0", fresh...)
		assertGeneratedPathMemorySharedBudget(t, s, *now, keys, fresh, 128, 64)
	})

	t.Run("mixed-live-and-expired-cap-victims", func(t *testing.T) {
		s, now := generatedPathMemoryFixture()
		generatedPathMemoryAdd(t, s, "0", generatedPathMemoryBatch("exp/", 32)...)
		generatedPathMemoryAdd(t, s, "1", generatedPathMemoryBatch("", 64)...)
		generatedPathMemoryAdd(t, s, "2", generatedPathMemoryBatch("", 64)...)
		*now = now.Add(time.Hour)
		generatedPathMemoryAdd(t, s, "0", generatedPathMemoryBatch("live/", 32)...)
		*now = now.Add(wsmeta.GeneratedPathGrantTTL - time.Hour)
		fresh := generatedPathMemoryBatch("fresh/", 64)
		keys := generatedPathMemoryAdd(t, s, "0", fresh...)
		assertGeneratedPathMemorySharedBudget(t, s, *now, keys, fresh, 160, 32)
	})
}

func TestGeneratedPathMemoryZeroValueAndCancellation(t *testing.T) {
	var s memoryGeneratedPathStore
	generatedPathMemoryAdd(t, &s, "s", generatedPathMemoryGrant("p"))
	generatedPathMemoryConsume(t, &s, "s", "p", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.GrantGeneratedPaths(ctx, "s", []wsmeta.GeneratedPathGrant{generatedPathMemoryGrant("new")}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.ConsumeGeneratedPath(ctx, wsmeta.GeneratedPathKey{SessionKey: "s", Path: "p"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(s.expiry) != 1 {
		t.Fatal("cancelled grant mutated store")
	}
	generatedPathMemoryCheckIndex(t, &s)
}
