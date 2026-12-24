package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

type openRouterKeyHostSpy struct {
	changed atomic.Int32
}

func (h *openRouterKeyHostSpy) Handler() http.Handler      { return http.NotFoundHandler() }
func (h *openRouterKeyHostSpy) Start(func(string, string)) {}
func (h *openRouterKeyHostSpy) InboxChanged(string)        {}
func (h *openRouterKeyHostSpy) Close()                     {}
func (h *openRouterKeyHostSpy) OpenRouterKeyChanged()      { h.changed.Add(1) }

type openRouterKeyTestStore struct {
	*wscred.Store
	verify  func(context.Context, wscred.Secret) (wscred.ChangeResult, error)
	recheck func(context.Context) (wscred.ChangeResult, error)
}

func (s *openRouterKeyTestStore) VerifyOpenRouterKey(ctx context.Context, key wscred.Secret) (wscred.ChangeResult, error) {
	if s.verify != nil {
		return s.verify(ctx, key)
	}
	return s.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: key})
}

func (s *openRouterKeyTestStore) RecheckOpenRouterKey(ctx context.Context) (wscred.ChangeResult, error) {
	if s.recheck != nil {
		return s.recheck(ctx)
	}
	return wscred.ChangeResult{Changed: true, Status: wscred.ProviderStatus{
		Provider:     wscred.ProviderOpenRouter,
		Configured:   true,
		Verification: &wscred.OpenRouterVerificationStatus{State: "verified"},
	}}, nil
}

func (s *openRouterKeyTestStore) SignInOpenAI(context.Context, wscred.OpenAISignIn, func(string) error) error {
	return nil
}
func (s *openRouterKeyTestStore) SignInOpenAIWithCallbacks(context.Context, wscred.OpenAISignIn, wscred.OpenAISignInCallbacks) error {
	return nil
}
func (s *openRouterKeyTestStore) SetActiveOpenAIAccount(string) error { return nil }
func (s *openRouterKeyTestStore) SignOutOpenAI(string) error          { return nil }
func (s *openRouterKeyTestStore) SetActiveOpenAIBackgroundConsent(string, uint64, bool) error {
	return nil
}
func (s *openRouterKeyTestStore) OpenAIConsentPrompt() (uint64, <-chan struct{}) { return 0, nil }
func (s *openRouterKeyTestStore) DismissOpenAIConsentPrompt(uint64)              {}

// noKeyGenBrowserStore deliberately does NOT implement OpenRouterKeyGeneration().
type noKeyGenBrowserStore struct {
	apply   func(wscred.Change) (wscred.ChangeResult, error)
	verify  func(context.Context, wscred.Secret) (wscred.ChangeResult, error)
	recheck func(context.Context) (wscred.ChangeResult, error)
}

func (s *noKeyGenBrowserStore) Credential(context.Context, wscred.Request) (wscred.Credential, error) {
	return wscred.Credential{}, wscred.ErrNotConfigured
}
func (s *noKeyGenBrowserStore) Apply(c wscred.Change) (wscred.ChangeResult, error) {
	return s.apply(c)
}
func (s *noKeyGenBrowserStore) Close()                                   {}
func (s *noKeyGenBrowserStore) Status() ([]wscred.ProviderStatus, error) { return nil, nil }
func (s *noKeyGenBrowserStore) VerifyOpenRouterKey(ctx context.Context, k wscred.Secret) (wscred.ChangeResult, error) {
	return s.verify(ctx, k)
}
func (s *noKeyGenBrowserStore) RecheckOpenRouterKey(ctx context.Context) (wscred.ChangeResult, error) {
	return s.recheck(ctx)
}
func (s *noKeyGenBrowserStore) SignInOpenAI(context.Context, wscred.OpenAISignIn, func(string) error) error {
	return nil
}
func (s *noKeyGenBrowserStore) SignInOpenAIWithCallbacks(context.Context, wscred.OpenAISignIn, wscred.OpenAISignInCallbacks) error {
	return nil
}
func (s *noKeyGenBrowserStore) SetActiveOpenAIAccount(string) error { return nil }
func (s *noKeyGenBrowserStore) SignOutOpenAI(string) error          { return nil }
func (s *noKeyGenBrowserStore) SetActiveOpenAIBackgroundConsent(string, uint64, bool) error {
	return nil
}
func (s *noKeyGenBrowserStore) OpenAIConsentPrompt() (uint64, <-chan struct{}) { return 0, nil }
func (s *noKeyGenBrowserStore) DismissOpenAIConsentPrompt(uint64)              {}

func TestAccountKeyRouteNotifiesOpenRouterKeyHostOnlyOnKeyChange(t *testing.T) {
	d := authFixture(t)
	host := &openRouterKeyHostSpy{}
	d.agents = host
	store := &openRouterKeyTestStore{Store: wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))}
	d.credentials = store

	// 1. Set new key -> notify (1).
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code != http.StatusOK {
		t.Fatalf("set key 1 = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after set key 1: changed = %d, want 1", got)
	}

	// 2. Re-set identical key -> no notify (1).
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code != http.StatusOK {
		t.Fatalf("re-set same key = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after unchanged re-set: changed = %d, want 1", got)
	}

	// 3. Recheck -> accountRev advances, OpenRouterKeyChanged does NOT fire (1).
	revBefore := d.accountRev.Load()
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"recheck","provider":"openrouter"}`); w.Code != http.StatusOK {
		t.Fatalf("recheck = %d %s", w.Code, w.Body.String())
	}
	if d.accountRev.Load() <= revBefore {
		t.Fatal("recheck should still bump accountRev")
	}
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after recheck: changed = %d, want 1", got)
	}

	// 4. Dedicated voice key set -> no notify (1).
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter_voice","key":"`+credFixtureKey2+`"}`); w.Code != http.StatusOK {
		t.Fatalf("set voice key = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after voice key set: changed = %d, want 1", got)
	}

	// 5. Update OpenRouter key -> notify (2).
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey2+`"}`); w.Code != http.StatusOK {
		t.Fatalf("set key 2 = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 2 {
		t.Fatalf("after set key 2: changed = %d, want 2", got)
	}

	// 6. Remove OpenRouter key -> notify (3); remove again -> no notify (3).
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"openrouter"}`); w.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 3 {
		t.Fatalf("after remove: changed = %d, want 3", got)
	}
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"openrouter"}`); w.Code != http.StatusOK {
		t.Fatalf("second remove = %d %s", w.Code, w.Body.String())
	}
	if got := host.changed.Load(); got != 3 {
		t.Fatalf("after absent remove: changed = %d, want 3", got)
	}

	// 7. Fallback store without OpenRouterKeyGeneration(): set/remove fire, recheck and voice key do not.
	host.changed.Store(0)
	d.credentials = &noKeyGenBrowserStore{
		apply: func(wscred.Change) (wscred.ChangeResult, error) { return wscred.ChangeResult{Changed: true}, nil },
		verify: func(context.Context, wscred.Secret) (wscred.ChangeResult, error) {
			return wscred.ChangeResult{Changed: true}, nil
		},
		recheck: func(context.Context) (wscred.ChangeResult, error) { return wscred.ChangeResult{Changed: true}, nil },
	}
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code != http.StatusOK {
		t.Fatalf("fallback set = %d", w.Code)
	}
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"recheck","provider":"openrouter"}`); w.Code != http.StatusOK {
		t.Fatalf("fallback recheck = %d", w.Code)
	}
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter_voice","key":"`+credFixtureKey+`"}`); w.Code != http.StatusOK {
		t.Fatalf("fallback voice set = %d", w.Code)
	}
	if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"openrouter"}`); w.Code != http.StatusOK {
		t.Fatalf("fallback remove = %d", w.Code)
	}
	if got := host.changed.Load(); got != 2 {
		t.Fatalf("fallback store changed = %d, want 2 (set + remove only)", got)
	}
}

func TestProviderChangeRouteNotifiesOpenRouterKeyHostOnlyOnKeyChange(t *testing.T) {
	d := authFixture(t)
	host := &openRouterKeyHostSpy{}
	d.agents = host
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	d.credentials = store

	call := func(body string) {
		t.Helper()
		req := authRequest(http.MethodPost, credentialChangePath, body)
		req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
		w := authServe(d, req)
		if w.Code != http.StatusOK {
			t.Fatalf("POST %s %s = %d %s", credentialChangePath, body, w.Code, w.Body.String())
		}
	}

	rev0 := d.accountRev.Load()
	call(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey + `"}`)
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after CLI set key 1: changed = %d, want 1", got)
	}
	if d.accountRev.Load() <= rev0 {
		t.Fatal("CLI OpenRouter key change should call accountChanged")
	}

	call(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey + `"}`)
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after CLI unchanged re-set: changed = %d, want 1", got)
	}

	call(`{"op":"set","provider":"openrouter_voice","api_key":"` + credFixtureKey2 + `"}`)
	call(`{"op":"remove","provider":"openrouter_voice"}`)
	if got := host.changed.Load(); got != 1 {
		t.Fatalf("after CLI voice key set/remove: changed = %d, want 1", got)
	}

	call(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey2 + `"}`)
	if got := host.changed.Load(); got != 2 {
		t.Fatalf("after CLI set key 2: changed = %d, want 2", got)
	}

	call(`{"op":"remove","provider":"openrouter"}`)
	if got := host.changed.Load(); got != 3 {
		t.Fatalf("after CLI remove: changed = %d, want 3", got)
	}
}

// partialCommitKeyStore simulates Store.writeLocked publishing a key change
// (advancing OpenRouterKeyGeneration) and then returning a post-publication
// retirement cleanup error, as well as pre-publication errors where generation
// stays unchanged.
type partialCommitKeyStore struct {
	openRouterKeyTestStore
	gen        atomic.Uint64
	commitErr  error
	advanceGen bool
}

func (s *partialCommitKeyStore) OpenRouterKeyGeneration() uint64 { return s.gen.Load() }

func (s *partialCommitKeyStore) Apply(wscred.Change) (wscred.ChangeResult, error) {
	if s.advanceGen {
		s.gen.Add(1)
	}
	return wscred.ChangeResult{}, s.commitErr
}

func (s *partialCommitKeyStore) VerifyOpenRouterKey(context.Context, wscred.Secret) (wscred.ChangeResult, error) {
	if s.advanceGen {
		s.gen.Add(1)
	}
	return wscred.ChangeResult{}, s.commitErr
}

func TestOpenRouterRoutesInvalidateOnCommittedPostPublishCleanupError(t *testing.T) {
	cleanupErr := errors.New("write the credential file: scrub retiring credential failed")

	t.Run("account key route", func(t *testing.T) {
		d := authFixture(t)
		host := &openRouterKeyHostSpy{}
		d.agents = host
		store := &partialCommitKeyStore{commitErr: cleanupErr}
		d.credentials = store

		// Pre-publication failure (no generation delta): error returned, no invalidation.
		rev0 := d.accountRev.Load()
		if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code == http.StatusOK {
			t.Fatalf("pre-publish error unexpectedly returned 200: %s", w.Body.String())
		}
		if got := host.changed.Load(); got != 0 {
			t.Fatalf("pre-publish error should not notify key host, got %d", got)
		}
		if d.accountRev.Load() != rev0 {
			t.Fatalf("pre-publish error should not advance accountRev")
		}

		// Post-publication cleanup failure on set (generation advanced): error preserved AND invalidation runs.
		store.advanceGen = true
		if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code == http.StatusOK {
			t.Fatalf("post-publish cleanup error unexpectedly returned 200: %s", w.Body.String())
		}
		if got := host.changed.Load(); got != 1 {
			t.Fatalf("post-publish set error: changed = %d, want 1", got)
		}
		if d.accountRev.Load() <= rev0 {
			t.Fatalf("post-publish set error should advance accountRev")
		}

		// Post-publication cleanup failure on remove (generation advanced): error preserved AND invalidation runs.
		rev1 := d.accountRev.Load()
		if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"openrouter"}`); w.Code == http.StatusOK {
			t.Fatalf("post-publish remove error unexpectedly returned 200: %s", w.Body.String())
		}
		if got := host.changed.Load(); got != 2 {
			t.Fatalf("post-publish remove error: changed = %d, want 2", got)
		}
		if d.accountRev.Load() <= rev1 {
			t.Fatalf("post-publish remove error should advance accountRev")
		}

		// Non-generation fallback store keeps success-only behavior on error.
		host.changed.Store(0)
		d.credentials = &noKeyGenBrowserStore{
			apply: func(wscred.Change) (wscred.ChangeResult, error) { return wscred.ChangeResult{}, cleanupErr },
			verify: func(context.Context, wscred.Secret) (wscred.ChangeResult, error) {
				return wscred.ChangeResult{}, cleanupErr
			},
			recheck: func(context.Context) (wscred.ChangeResult, error) { return wscred.ChangeResult{}, cleanupErr },
		}
		if w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter","key":"`+credFixtureKey+`"}`); w.Code == http.StatusOK {
			t.Fatalf("fallback error unexpectedly returned 200")
		}
		if got := host.changed.Load(); got != 0 {
			t.Fatalf("fallback store error should not notify key host, got %d", got)
		}
	})

	t.Run("provider change route", func(t *testing.T) {
		d := authFixture(t)
		host := &openRouterKeyHostSpy{}
		d.agents = host
		store := &partialCommitKeyStore{commitErr: cleanupErr}
		d.credentials = store

		callErr := func(body string) {
			t.Helper()
			req := authRequest(http.MethodPost, credentialChangePath, body)
			req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
			w := authServe(d, req)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("POST %s %s = %d %s, want 422", credentialChangePath, body, w.Code, w.Body.String())
			}
		}

		// Pre-publication failure: no invalidation.
		rev0 := d.accountRev.Load()
		callErr(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey + `"}`)
		if got := host.changed.Load(); got != 0 {
			t.Fatalf("pre-publish CLI error should not notify key host, got %d", got)
		}
		if d.accountRev.Load() != rev0 {
			t.Fatalf("pre-publish CLI error should not advance accountRev")
		}

		// Post-publication cleanup failure on set and remove: 422 preserved AND invalidation runs.
		store.advanceGen = true
		callErr(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey + `"}`)
		if got := host.changed.Load(); got != 1 {
			t.Fatalf("post-publish CLI set error: changed = %d, want 1", got)
		}
		if d.accountRev.Load() <= rev0 {
			t.Fatalf("post-publish CLI set error should advance accountRev")
		}

		rev1 := d.accountRev.Load()
		callErr(`{"op":"remove","provider":"openrouter"}`)
		if got := host.changed.Load(); got != 2 {
			t.Fatalf("post-publish CLI remove error: changed = %d, want 2", got)
		}
		if d.accountRev.Load() <= rev1 {
			t.Fatalf("post-publish CLI remove error should advance accountRev")
		}

		// Non-generation fallback store keeps success-only behavior on error.
		host.changed.Store(0)
		d.credentials = &noKeyGenBrowserStore{
			apply: func(wscred.Change) (wscred.ChangeResult, error) { return wscred.ChangeResult{}, cleanupErr },
		}
		callErr(`{"op":"set","provider":"openrouter","api_key":"` + credFixtureKey + `"}`)
		if got := host.changed.Load(); got != 0 {
			t.Fatalf("fallback CLI store error should not notify key host, got %d", got)
		}
	})
}
