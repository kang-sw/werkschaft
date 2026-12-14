package mcp

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func generatedPathMemoryGrant(path string) wsmeta.GeneratedPathGrant {
	return wsmeta.GeneratedPathGrant{Path: path, Kind: "review", ID: wsstate.FileID{Index: 1}}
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
		var grants []wsmeta.GeneratedPathGrant
		for j := 0; j < 64; j++ {
			grants = append(grants, generatedPathMemoryGrant(fmt.Sprint(j)))
		}
		generatedPathMemoryAdd(t, s, fmt.Sprint(i), grants...)
	}
	*now = now.Add(wsmeta.GeneratedPathGrantTTL)
	// Upsert precedes pruning: the refreshed key must not be reported as absent.
	keys := generatedPathMemoryAdd(t, s, "0", generatedPathMemoryGrant("0"))
	if len(keys) != wsmeta.GeneratedPathGrantPruneBatch {
		t.Fatalf("pruned %d", len(keys))
	}
	if len(s.expiry) != 64 {
		t.Fatalf("remaining %d", len(s.expiry))
	}
	if s.sessions["1"] != nil {
		t.Fatal("empty session retained")
	}
	generatedPathMemoryConsume(t, s, "0", "0", nil)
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
