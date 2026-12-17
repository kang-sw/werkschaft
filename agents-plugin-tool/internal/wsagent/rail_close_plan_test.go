package wsagent

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func railTestPlan(token string) *railClosePlan {
	return &railClosePlan{
		complete: true,
		targetID: token,
		preview: railClosePreview{
			Complete: true,
			Token:    token,
			Target:   railCloseNode{ID: token, Label: token, State: "idle"},
			Affected: []railCloseNode{},
			Excluded: []railCloseNode{},
		},
		order: []string{token},
	}
}

func TestRailCascadePlanStoreConcurrentFirstUse(t *testing.T) {
	const rounds = 32
	const workers = 8
	now := time.Unix(1000, 0)
	for round := 0; round < rounds; round++ {
		var s railClosePlanStore
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				token := fmt.Sprintf("round-%d-worker-%d", round, i)
				caller := [32]byte{byte(round), byte(i)}
				if !s.put(now, token, caller, railTestPlan(token)) {
					t.Errorf("put(%s) refused", token)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		s.mu.Lock()
		entries := len(s.entries)
		ordered := s.order.Len()
		s.mu.Unlock()
		if entries != workers || ordered != workers {
			t.Fatalf("round %d: entries=%d order=%d, want %d each", round, entries, ordered, workers)
		}
	}
}

func TestRailCascadePlanStoreExpiryEvictionAndClear(t *testing.T) {
	now := time.Unix(2000, 0)
	caller := [32]byte{1}

	t.Run("ttl expiry", func(t *testing.T) {
		var s railClosePlanStore
		if !s.put(now, "ttl", caller, railTestPlan("ttl")) {
			t.Fatal("put refused")
		}
		if _, lerr := s.consume(now.Add(railClosePlanTTL), "ttl", caller, "ttl"); lerr != railClosePlanExpired {
			t.Fatalf("consume at TTL = %v, want expired", lerr)
		}
		if _, lerr := s.consume(now.Add(railClosePlanTTL+time.Second), "ttl", caller, "ttl"); lerr != railClosePlanMissing {
			t.Fatalf("consume after expiry removal = %v, want missing", lerr)
		}
	})

	t.Run("entry cap evicts oldest", func(t *testing.T) {
		var s railClosePlanStore
		tokens := make([]string, 0, railClosePlanMaxEntries+1)
		for i := 0; i <= railClosePlanMaxEntries; i++ {
			token := fmt.Sprintf("entry-%03d", i)
			tokens = append(tokens, token)
			if !s.put(now, token, caller, railTestPlan(token)) {
				t.Fatalf("put %d refused", i)
			}
		}
		if _, lerr := s.consume(now, tokens[0], caller, tokens[0]); lerr != railClosePlanMissing {
			t.Fatalf("oldest entry = %v, want missing after eviction", lerr)
		}
		if _, lerr := s.consume(now, tokens[len(tokens)-1], caller, tokens[len(tokens)-1]); lerr != railClosePlanOK {
			t.Fatalf("newest entry = %v, want OK", lerr)
		}
	})

	t.Run("byte cap rejects and evicts", func(t *testing.T) {
		var s railClosePlanStore
		huge := railTestPlan("huge")
		huge.targetID = strings.Repeat("z", railClosePlanMaxBytes+1)
		if s.put(now, "huge", caller, huge) {
			t.Fatal("oversized plan was accepted")
		}
		big := func(token string) *railClosePlan {
			p := railTestPlan(token)
			p.preview.Target.Label = strings.Repeat("x", railClosePlanMaxBytes/2)
			return p
		}
		if !s.put(now, "first", caller, big("first")) {
			t.Fatal("first half-size plan refused")
		}
		if !s.put(now, "second", caller, big("second")) {
			t.Fatal("second half-size plan refused")
		}
		if _, lerr := s.consume(now, "first", caller, "first"); lerr != railClosePlanMissing {
			t.Fatalf("byte-evicted plan = %v, want missing", lerr)
		}
		if _, lerr := s.consume(now, "second", caller, "second"); lerr != railClosePlanOK {
			t.Fatalf("retained plan = %v, want OK", lerr)
		}
	})

	t.Run("clear removes every entry", func(t *testing.T) {
		var s railClosePlanStore
		if !s.put(now, "clear-me", caller, railTestPlan("clear-me")) {
			t.Fatal("put refused")
		}
		s.clear()
		if _, lerr := s.consume(now, "clear-me", caller, "clear-me"); lerr != railClosePlanMissing {
			t.Fatalf("cleared plan = %v, want missing", lerr)
		}
		s.mu.Lock()
		entries, ordered, bytes := len(s.entries), 0, s.bytes
		if s.order != nil {
			ordered = s.order.Len()
		}
		s.mu.Unlock()
		if entries != 0 || ordered != 0 || bytes != 0 {
			t.Fatalf("after clear entries=%d order=%d bytes=%d", entries, ordered, bytes)
		}
	})
}
