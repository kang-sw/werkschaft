package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPlanUsageDetectionRetriesReadFailureAcrossForcedRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, path, raw, plan string
		codex                 bool
	}{
		{name: "Claude", path: ".claude/.credentials.json", raw: `{"claudeAiOauth":{"subscriptionType":"max"}}`, plan: "max"},
		{name: "Codex", path: ".codex/auth.json", raw: `{"auth_mode":"chatgpt","tokens":{}}`, codex: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := usageTestStore(t)
			path := filepath.Join(s.home, filepath.FromSlash(tc.path))
			usageWrite(t, path, tc.raw)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			fail, reads := true, 0
			s.readFile = func(p string) ([]byte, error) {
				if p == path {
					reads++
					if fail {
						return nil, &os.PathError{Op: "read", Path: p, Err: os.ErrPermission}
					}
				}
				return os.ReadFile(p)
			}
			// No real credential values or upstream requests are needed: the
			// probe rejects these empty tokens after detection succeeds.
			s.writeFile = func(string, string, []byte) error { return nil }
			if plan, codex := s.detect(); plan != "" || codex {
				t.Fatal("failed read reported a login")
			}
			if reads != 1 {
				t.Fatalf("initial reads = %d, want 1", reads)
			}
			fail = false
			s.refresh(context.Background(), true)
			s.probes.Wait()
			if plan, codex := s.detect(); plan != tc.plan || codex != tc.codex {
				t.Fatalf("after recovery: plan=%q codex=%v", plan, codex)
			}
			if reads != 2 {
				t.Fatalf("reads after recovery = %d, want one failure and one successful refill", reads)
			}
			after, err := os.Stat(path)
			if err != nil || !wsstate.SameFileMetadata(before, after) {
				t.Fatalf("credential metadata changed: %v", err)
			}
		})
	}
}

func TestPlanUsageDetectionForcedRefreshSeesClaudeKeychainChanges(t *testing.T) {
	fk := newFileBackedFakeKeychain(t)
	s := usageTestStore(t)
	service := wscred.ClaudeKeychainServiceName(filepath.Join(s.home, ".claude"))
	maxPayload := []byte(`{"claudeAiOauth":{"accessToken":"fixture-max","subscriptionType":"max"}}`)
	teamPayload := []byte(`{"claudeAiOauth":{"accessToken":"fixture-team","subscriptionType":"team"}}`)

	if plan, _ := s.detect(); plan != "" {
		t.Fatalf("empty Keychain detected plan %q", plan)
	}
	if err := fk.Write(service, maxPayload); err != nil {
		t.Fatal(err)
	}
	if plan, _ := s.detect(); plan != "" {
		t.Fatalf("ordinary memo unexpectedly changed after external login: %q", plan)
	}

	s.refresh(context.Background(), true)
	s.probes.Wait()
	if plan, _ := s.detect(); plan != "max" {
		t.Fatalf("forced refresh missed external Keychain login: %q", plan)
	}
	if err := fk.Write(service, teamPayload); err != nil {
		t.Fatal(err)
	}
	s.refresh(context.Background(), true)
	s.probes.Wait()
	if plan, _ := s.detect(); plan != "team" {
		t.Fatalf("forced refresh missed external Keychain plan change: %q", plan)
	}
	if err := fk.Delete(service); err != nil {
		t.Fatal(err)
	}
	s.refresh(context.Background(), true)
	s.probes.Wait()
	if entries := s.entries(); len(entries) != 0 {
		t.Fatalf("forced refresh missed external Keychain logout: %+v", entries)
	}
}

func TestPlanUsageForcedRefreshRejectsInFlightStaleDetection(t *testing.T) {
	fk := newFileBackedFakeKeychain(t)
	s := usageTestStore(t)
	service := wscred.ClaudeKeychainServiceName(filepath.Join(s.home, ".claude"))
	maxPayload := []byte(`{"claudeAiOauth":{"accessToken":"fixture-max","subscriptionType":"max"}}`)
	teamPayload := []byte(`{"claudeAiOauth":{"accessToken":"fixture-team","subscriptionType":"team"}}`)
	if err := fk.Write(service, maxPayload); err != nil {
		t.Fatal(err)
	}
	if plan, _ := s.detect(); plan != "max" {
		t.Fatalf("initial plan = %q, want max", plan)
	}
	s.mu.Lock()
	s.detected = usageDetectMemo{}
	s.mu.Unlock()

	readCaptured := make(chan struct{})
	releaseRead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRead) }) }
	stopRead := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(stopRead) }) }
	var captured sync.Once
	fk.afterRead = func(serviceName string) {
		if serviceName != service {
			return
		}
		captured.Do(func() { close(readCaptured) })
		select {
		case <-releaseRead:
		case <-stopRead:
		}
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		release()
		stop()
		wstestutil.WaitSignal(t, "stale Claude detection joined", done)
		s.probes.Wait()
	})
	go func() {
		defer close(done)
		_, _ = s.detect()
	}()
	wstestutil.WaitSignal(t, "stale Claude detection read captured", readCaptured)
	if err := fk.Write(service, teamPayload); err != nil {
		t.Fatal(err)
	}
	s.refresh(context.Background(), true)
	fk.mu.Lock()
	fk.afterRead = nil
	fk.mu.Unlock()
	release()
	wstestutil.WaitSignal(t, "stale Claude detection joined", done)
	s.probes.Wait()
	if plan, _ := s.detect(); plan != "team" {
		t.Fatalf("in-flight stale detection repopulated %q, want team", plan)
	}
}

func TestPlanUsageForcedRefreshProbesCodexAfterPendingDetection(t *testing.T) {
	fk := newFileBackedFakeKeychain(t)
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(weeklyUsageBody))
	}))
	defer server.Close()
	s.usageURL = server.URL

	readCaptured := make(chan struct{})
	releaseRead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRead) }) }
	stopRead := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(stopRead) }) }
	t.Cleanup(func() {
		release()
		stop()
		s.probes.Wait()
	})
	var once sync.Once
	fk.afterRead = func(string) {
		once.Do(func() { close(readCaptured) })
		select {
		case <-releaseRead:
		case <-stopRead:
		}
	}
	s.refresh(context.Background(), true)
	wstestutil.WaitSignal(t, "Codex detection read captured", readCaptured)
	if got := calls.Load(); got != 0 {
		t.Fatalf("Codex probe started before fresh detection published: %d calls", got)
	}
	release()
	s.probes.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("Codex probe calls after fresh detection = %d, want 1", got)
	}
}

func TestPlanUsageForcedRefreshProbesCodexLoginAppearingWithCachedValue(t *testing.T) {
	fk := newFileBackedFakeKeychain(t)
	s := usageTestStore(t)
	s.gpt = planUsageEntry{Harness: "codex", Windows: []planUsageWindow{{Kind: "seven_day", Percent: 12}}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(weeklyUsageBody))
	}))
	defer server.Close()
	s.usageURL = server.URL

	readCaptured := make(chan struct{})
	releaseRead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRead) }) }
	stopRead := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(stopRead) }) }
	t.Cleanup(func() {
		release()
		stop()
		s.probes.Wait()
	})
	var once sync.Once
	fk.afterRead = func(string) {
		once.Do(func() { close(readCaptured) })
		select {
		case <-releaseRead:
		case <-stopRead:
		}
	}
	s.refresh(context.Background(), true)
	wstestutil.WaitSignal(t, "Codex login detection read captured", readCaptured)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	release()
	s.probes.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("Codex probe calls after login appeared = %d, want 1", got)
	}
}

func TestPlanUsageForcedRefreshDefersCachedCodexProbeUntilDetectionPublishes(t *testing.T) {
	fk := newFileBackedFakeKeychain(t)
	s := usageTestStore(t)
	s.gpt = planUsageEntry{Harness: "codex", Windows: []planUsageWindow{{Kind: "seven_day", Percent: 12}}}
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(weeklyUsageBody))
	}))
	defer server.Close()
	s.usageURL = server.URL

	readCaptured := make(chan struct{})
	releaseRead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRead) }) }
	stopRead := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(stopRead) }) }
	t.Cleanup(func() {
		release()
		stop()
		s.probes.Wait()
	})
	var once sync.Once
	fk.afterRead = func(string) {
		once.Do(func() { close(readCaptured) })
		select {
		case <-releaseRead:
		case <-stopRead:
		}
	}
	s.refresh(context.Background(), true)
	wstestutil.WaitSignal(t, "cached Codex detection read captured", readCaptured)
	if got := calls.Load(); got != 0 {
		t.Fatalf("cached Codex probe started before fresh detection published: %d calls", got)
	}
	release()
	s.probes.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("cached Codex probe calls after fresh detection = %d, want 1", got)
	}
}
