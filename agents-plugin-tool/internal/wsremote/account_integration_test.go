package wsremote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func accountTestRelay(t *testing.T, legacy string, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: legacy, AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	var handler http.Handler = relay
	if wrap != nil {
		handler = wrap(handler)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}
func accountTestManager(t *testing.T, store *BridgeStore, sleep func(context.Context, time.Duration) error) *AccountManager {
	t.Helper()
	m, err := NewAccountManager(AccountOptions{Store: store, Sleep: sleep})
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func accountTestApprove(t *testing.T, a, b *AccountManager, approver *bool) {
	t.Helper()
	pending, err := a.PendingEnrollments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	status := b.Status()
	if len(pending) != 1 || pending[0].EnrollmentID != status.EnrollmentID || pending[0].SAS != status.SAS || len(status.SAS) != 6 {
		t.Fatalf("SAS did not agree: pending count=%d", len(pending))
	}
	if err = a.Approve(context.Background(), status.EnrollmentID, approver, status.SAS); err != nil {
		t.Fatal(err)
	}
}
func TestAccountIntegrationBootstrapEnrollApproveRevokeLeave(t *testing.T) {
	ctx := context.Background()
	for _, legacy := range []string{"", "legacy-secret"} {
		t.Run(map[bool]string{true: "shared", false: "legacy"}[legacy == ""], func(t *testing.T) {
			server := accountTestRelay(t, legacy, nil)
			aStore, bStore := testBridgeStore(t), testBridgeStore(t)
			a := accountTestManager(t, aStore, nil)
			if err := a.Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
				t.Fatal(err)
			}
			if a.Status().State != "member" || aStore.accountState().BootstrapToken != "" {
				t.Fatal("bootstrap not promoted or bootstrap credential retained")
			}
			b := accountTestManager(t, bStore, nil)
			if err := b.Enroll(ctx, server.URL, "B"); err != nil {
				t.Fatal(err)
			}
			if bStore.ServeConfig().PendingHostToken == "" || bStore.ServeConfig().HostToken != "" {
				t.Fatal("enrollment token was activated early")
			}
			// The first unauthorized roster read enters injected backoff; approval
			// occurs at that boundary, with no scheduler timing or real sleeps.
			waits := 0
			b.opts.Sleep = func(_ context.Context, d time.Duration) error {
				waits++
				if waits != 1 || d != time.Second {
					t.Fatalf("activation backoff=%s wait=%d", d, waits)
				}
				accountTestApprove(t, a, b, nil)
				return nil
			}
			if err := b.PollActivation(ctx); err != nil {
				t.Fatal(err)
			}
			if waits != 1 || b.Status().State != "member" || len(b.Status().Subjects) != 2 {
				t.Fatal("pending host did not activate with verified roster")
			}
			if bStore.ServeConfig().PendingHostToken != "" {
				t.Fatal("pending token retained after activation")
			}
			bHost := bStore.HostIdentity().HostID
			bToken := bStore.ServeConfig().HostToken
			bClient, err := NewAccountClient(server.URL, bHost, bToken, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err = bClient.ImportSlot(ctx, "test-slot", account.TokenHash("slot-token")); err != nil {
				t.Fatal(err)
			}
			bRelay, err := NewRelayHTTPClient(server.URL, bHost, bToken, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = bRelay.ListSlots(ctx); err != nil {
				t.Fatal(err)
			}
			wrong, err := NewRelayHTTPClient(server.URL, bHost, aStore.ServeConfig().HostToken, nil)
			if err != nil {
				t.Fatal(err)
			}
			var api *APIError
			if _, err = wrong.ListSlots(ctx); !errors.As(err, &api) || api.StatusCode != 401 {
				t.Fatalf("A credential authorized B: %v", err)
			}
			key := accountPublic(bStore.accountState().ApproverPrivate)
			preview := a.Affected(key, "retire", 0)
			if len(preview) != 1 || preview[0].Label != "B" {
				t.Fatalf("revoke preview=%+v", preview)
			}
			if err = a.Revoke(ctx, key, "retire", 0); err != nil {
				t.Fatal(err)
			}
			want := 503
			if legacy != "" {
				want = 401
			}
			api = nil
			if _, err = bRelay.ListSlots(ctx); !errors.As(err, &api) || api.StatusCode != want {
				t.Fatalf("revoked B host status should be %d: %v", want, err)
			}
			err = b.Sync(ctx)
			var protocol *account.Error
			if !errors.As(err, &protocol) || protocol.Code != "unauthorized" {
				t.Fatalf("revoked B roster=%v", err)
			}
			bs := b.Status()
			if bs.State != "member" || !bs.AuthLost || bs.LastError != "unauthorized" {
				t.Fatalf("B status should report authorization loss: %+v", bs)
			}
			// A has the signed revocation; B's stale verified cache cannot infer one
			// merely from an untrusted relay's refusal to serve its roster.
			revoked := false
			for _, s := range a.Status().Subjects {
				if s.Ed25519Pub == key {
					revoked = s.Status == "revoked"
				}
			}
			if !revoked {
				t.Fatal("A did not verify B's signed revocation")
			}
			result, err := a.Leave(ctx, false)
			if err != nil || !result.RemoteRevoked || a.Status().State != "none" {
				t.Fatalf("self-revoke leave: result=%+v err=%v", result, err)
			}
			cfg := aStore.ServeConfig()
			if cfg.TransportKind != TransportLocalOnly || cfg.HostToken != "" || cfg.PendingHostToken != "" || cfg.RelayURL != "" {
				t.Fatal("leave retained shared credentials")
			}
		})
	}
}
func TestAccountBootstrapRetryAndEnrollmentUnclaimed(t *testing.T) {
	var attempts atomic.Int32
	server := accountTestRelay(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/account/bootstrap" && attempts.Add(1) == 1 {
				w.WriteHeader(401)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	s := testBridgeStore(t)
	clock := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	waits := 0
	m, err := NewAccountManager(AccountOptions{Store: s, Now: func() time.Time { return clock }, Sleep: func(_ context.Context, d time.Duration) error {
		waits++
		if d != time.Second {
			t.Fatalf("bootstrap delay=%s", d)
		}
		clock = clock.Add(d)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Enroll(context.Background(), server.URL, "first"); accountErrorCode(err) != "finish_setup_needed" || m.Status().State != "unclaimed" {
		t.Fatalf("unclaimed enroll=%v status=%+v", err, m.Status())
	}
	if err = m.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "first"); err != nil {
		t.Fatal(err)
	}
	if waits != 1 || attempts.Load() != 2 || m.opts.VerifyBudget != 120*time.Second {
		t.Fatalf("bootstrap waits=%d attempts=%d budget=%s", waits, attempts.Load(), m.opts.VerifyBudget)
	}
}
func TestAccountEnrollmentRestartRecovery(t *testing.T) {
	server := accountTestRelay(t, "", nil)
	a := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), BridgeDBName)
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b := accountTestManager(t, s, nil)
	if err = b.Enroll(context.Background(), server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	before := b.Status()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b = accountTestManager(t, s, nil)
	if b.Status().SAS != before.SAS || b.Status().EnrollmentID != before.EnrollmentID {
		t.Fatal("restart changed enrollment fingerprint")
	}
	accountTestApprove(t, a, b, nil)
	if err = b.PollActivation(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.Status().State != "member" {
		t.Fatal("restart did not activate")
	}
}
func TestAccountNonApproverAndForcedLeave(t *testing.T) {
	server := accountTestRelay(t, "", nil)
	a := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	s := testBridgeStore(t)
	b := accountTestManager(t, s, nil)
	if err := b.Enroll(context.Background(), server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	no := false
	accountTestApprove(t, a, b, &no)
	if err := b.PollActivation(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := s.ServeConfig()
	_, err := b.Leave(context.Background(), false)
	var cause *account.Error
	if accountErrorCode(err) != "needs_approver_revoke" || !errors.As(err, &cause) || cause.Code != "issuer_invalid" ||
		s.ServeConfig() != before || b.Status().State != "member" {
		t.Fatalf("nonapprover leave=%v", err)
	}
	result, err := b.Leave(context.Background(), true)
	if err != nil || result.RemoteRevoked || result.StillActive == nil || result.StillActive.Label != "B" {
		t.Fatalf("forced leave=%+v err=%v", result, err)
	}
	if len(s.accountState().ApproverPrivate) != 0 || s.ServeConfig().HostToken != "" {
		t.Fatal("forced leave retained keys")
	}
	if err = a.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	active := false
	for _, sub := range a.Status().Subjects {
		if sub.Label == "B" {
			active = sub.Status == "active"
		}
	}
	if !active {
		t.Fatal("force leave changed remote authority")
	}
}
