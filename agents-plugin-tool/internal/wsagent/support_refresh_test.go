package wsagent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSupportRefreshChoicesWarmsOnlyChangedHarness(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	now := time.Now()
	s := hostedChoicesSupport(t, &now)
	listing := stubListing(t, "", errors.New("signed out"))
	s.Choices(context.Background())
	if listing.count() != 1 {
		t.Fatal("initial listing did not run")
	}
	// Account change succeeds within the negative-cache TTL.
	listing.mu.Lock()
	listing.out, listing.err = syntheticAgyModels, nil
	listing.mu.Unlock()
	s.RefreshChoices(BackendAgy)
	if listing.count() != 2 {
		t.Fatalf("explicit refresh did not warm listing: calls=%d", listing.count())
	}
	s.choicesMu.Lock()
	cached := s.cache[BackendAgy]
	codex, codexRetained := s.cache[BackendCodex]
	s.choicesMu.Unlock()
	if cached.err != "" || len(cached.models) != 2 {
		t.Fatalf("warm cache = %+v", cached)
	}
	if !codexRetained || !codex.at.Equal(now) {
		t.Fatalf("unrelated harness cache changed: %+v", codex)
	}
	s.Choices(context.Background())
	if listing.count() != 2 {
		t.Fatal("first selector read after warm-up spawned another listing")
	}
}

func TestSupportRefreshChoicesCoalescesAndRetriesAnInFlightChange(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	now := time.Now()
	s := hostedChoicesSupport(t, &now)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	old := runListing
	t.Cleanup(func() { runListing = old })
	calls := 0
	runListing = func(context.Context, string, []string, []string) ([]byte, error) {
		calls++
		if calls == 1 {
			close(entered)
			<-release
		}
		return []byte(syntheticAgyModels), nil
	}
	done1, done2 := make(chan struct{}), make(chan struct{})
	go func() { s.RefreshChoices(BackendAgy); close(done1) }()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "first refresh cleanup", done1)
	})
	wstestutil.WaitSignal(t, "first listing entered", entered)
	go func() { s.RefreshChoices(BackendAgy); close(done2) }()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "second refresh cleanup", done2)
	})
	wstestutil.Wait(t, "second refresh coalesced", func() (bool, string) {
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		active := s.refresh[BackendAgy]
		dirty := active != nil && active.dirty
		return dirty, fmt.Sprint("dirty=", dirty)
	})
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "first refresh finished", done1)
	wstestutil.WaitSignal(t, "coalesced refresh finished", done2)
	if calls != 2 {
		t.Fatalf("listing calls=%d, want first plus one retry for changed state", calls)
	}
}

func TestSupportChoicesCacheFollowsResolvedSlotHome(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	now := time.Now()
	s := hostedChoicesSupport(t, &now)
	home := t.TempDir()
	b := AgyBackend{Command: "fixture-agy", ResolveSlotHome: func() string { return home }}
	reg := s.opts.Runner.opts.Backends[BackendAgy]
	reg.Backend = b
	s.opts.Runner.opts.Backends[BackendAgy] = reg
	listing := stubListing(t, "first-high\tFirst\n", nil)
	first := harnessByName(t, s.Choices(context.Background()), BackendAgy)
	if len(first.Models) != 1 || first.Models[0].ID != "first" {
		t.Fatalf("first slot: %+v", first)
	}
	home = t.TempDir()
	listing.mu.Lock()
	listing.out = "second-high\tSecond\n"
	listing.mu.Unlock()
	second := harnessByName(t, s.Choices(context.Background()), BackendAgy)
	if len(second.Models) != 1 || second.Models[0].ID != "second" || listing.count() != 2 {
		t.Fatalf("slot change reused outer cache: %+v, calls=%d", second, listing.count())
	}
}

func TestSupportChoicesRemainsAvailableDuringBackgroundWarm(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	now := time.Now()
	s := hostedChoicesSupport(t, &now)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	old := runListing
	var once sync.Once
	runListing = func(context.Context, string, []string, []string) ([]byte, error) {
		close(entered)
		<-release
		return []byte(syntheticAgyModels), nil
	}
	go func() { s.RefreshChoices(BackendAgy); close(done) }()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "background warm cleanup", done)
		runListing = old
	})
	wstestutil.WaitSignal(t, "background warm entered", entered)
	readDone := make(chan struct{})
	var pending bool
	go func() {
		pending = s.listChoices(context.Background(), []SupportHarness{{Harness: BackendAgy, Available: true}})
		close(readDone)
	}()
	wstestutil.WaitSignal(t, "selector returns during warm", readDone)
	if !pending {
		t.Fatal("warming model selector must advertise pending")
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "background warm finished", done)
}
