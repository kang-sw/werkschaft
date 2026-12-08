package wsagent

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHarnessBinaryMutationExpiresSupportListings(t *testing.T) {
	stubLookPath(t)
	fixture := &supportListingFixture{ClaudeBackend: ClaudeBackend{Command: "claude-x"}}
	now := time.Now()
	s := supportChoices(t, &now, fixture)
	s.Choices(context.Background())
	s.Choices(context.Background())
	if fixture.count() != 1 {
		t.Fatalf("warm listing calls=%d", fixture.count())
	}
	InvalidateHarnessBinaries()
	s.Choices(context.Background())
	if fixture.count() != 2 {
		t.Fatalf("binary mutation retained old listing: calls=%d", fixture.count())
	}
}

type binaryPickerFixture struct {
	ClaudeBackend
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (f *binaryPickerFixture) Choices(context.Context) ([]ModelChoice, []string, error) {
	n := f.calls.Add(1)
	if n == 1 {
		close(f.started)
		<-f.release
		return []ModelChoice{{ID: "old"}}, nil, nil
	}
	return []ModelChoice{{ID: "new"}}, nil, nil
}

func TestHarnessBinaryMutationRejectsInFlightPickerListing(t *testing.T) {
	s := &Support{opts: SupportOptions{Now: time.Now}}
	f := &binaryPickerFixture{started: make(chan struct{}), release: make(chan struct{})}
	if _, have := s.pickerListing("fixture", f); have {
		t.Fatal("cold listing unexpectedly ready")
	}
	wstestutil.WaitSignal(t, "first listing started", f.started)
	InvalidateHarnessBinaries()
	close(f.release)
	wstestutil.Wait(t, "old listing completes", func() (bool, string) {
		s.pickerMu.Lock()
		defer s.pickerMu.Unlock()
		return !s.pickerBusy["fixture"], "picker busy"
	})
	if c, have := s.pickerListing("fixture", f); have {
		t.Fatalf("stale in-flight listing returned after mutation: %+v", c)
	}
	wstestutil.Wait(t, "new generation listing completes", func() (bool, string) {
		c, have := s.pickerListing("fixture", f)
		return have && len(c.models) == 1 && c.models[0].ID == "new", "waiting for new models"
	})
}

func TestHarnessBinaryExternalOverrideExpiryRefreshesChoicesGeneration(t *testing.T) {
	path, key := binaryFixture(t)
	cfg := wsconfig.Options{}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := configuredHarnessBinary(cfg, key); got != path {
		t.Fatal(got)
	}
	configPath, _ := wsconfig.GlobalPath(cfg)
	if err := os.WriteFile(configPath, []byte("{\"schema_version\":1,\"overrides\":{}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(configPath)
	// Expire the memory entry without a wall-clock wait or another config write.
	cacheKey := configPath + "\x00" + key
	binaryOverrides.Lock()
	old := binaryOverrides.values[cacheKey]
	old.at = time.Now().Add(-2 * wsexec.DefaultHarnessCacheTTL)
	binaryOverrides.values[cacheKey] = old
	binaryOverrides.Unlock()
	before := binaryGeneration.Load()
	if got := configuredHarnessBinary(cfg, key); got != "" {
		t.Fatalf("external Auto edit retained %q", got)
	}
	if binaryGeneration.Load() == before {
		t.Fatal("external edit did not expire support choices")
	}
}
