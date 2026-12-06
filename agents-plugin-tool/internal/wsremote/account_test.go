package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAccountRosterHistoryRewriteIsSticky(t *testing.T) {
	var rewrite atomic.Bool
	server := accountTestRelay(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/account/roster" && rewrite.Load() {
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Error(err)
					return
				}
				body["head"] = map[string]any{"seq": 0, "hash": account.ZeroHash}
				body["entries"] = []any{}
				_ = json.NewEncoder(w).Encode(body)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	store := testBridgeStore(t)
	m := accountTestManager(t, store, nil)
	if err := m.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	before := store.accountState()
	rewrite.Store(true)
	if err := m.Sync(context.Background()); accountErrorCode(err) != "head_mismatch" {
		t.Fatalf("rewrite=%v", err)
	}
	rewrite.Store(false)
	if err := m.Sync(context.Background()); accountErrorCode(err) != "head_mismatch" {
		t.Fatalf("rewrite error silently cleared: %v", err)
	}
	if !reflect.DeepEqual(store.accountState(), before) || m.Status().LastError != "head_mismatch" {
		t.Fatal("rewritten history was accepted")
	}
}
func TestAccountEnrollmentExpiryAndSASRefusal(t *testing.T) {
	server := accountTestRelay(t, "", nil)
	a := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	s := testBridgeStore(t)
	b, err := NewAccountManager(AccountOptions{Store: s, Now: func() time.Time { return clock }})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Enroll(context.Background(), server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	bs := b.Status()
	wrong := "000000"
	if bs.SAS == wrong {
		wrong = "000001"
	}
	if err = a.Approve(context.Background(), bs.EnrollmentID, nil, wrong); accountErrorCode(err) != "sas_mismatch" {
		t.Fatalf("wrong SAS=%v", err)
	}
	if len(a.Status().Subjects) != 1 {
		t.Fatal("SAS mismatch certified host")
	}
	clock = clock.Add(10 * time.Minute)
	if err = b.Sync(context.Background()); accountErrorCode(err) != "enrollment_expired" {
		t.Fatalf("expired=%v", err)
	}
	if b.Status().State != "none" || b.Status().LastError != "enrollment_expired" || s.ServeConfig().PendingHostToken != "" || len(s.accountState().ApproverPrivate) != 0 {
		t.Fatal("expired enrollment retained identity or pending credentials")
	}
}
func TestAccountRejectsForeignEnrollmentAccount(t *testing.T) {
	var foreign atomic.Bool
	server := accountTestRelay(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/account/enrollments" && foreign.Load() {
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				var body struct {
					Enrollments []map[string]any `json:"enrollments"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Error(err)
					return
				}
				for _, e := range body.Enrollments {
					e["account_id"] = strings.Repeat("0", 32)
				}
				_ = json.NewEncoder(w).Encode(body)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	a := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	b := accountTestManager(t, testBridgeStore(t), nil)
	if err := b.Enroll(context.Background(), server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	foreign.Store(true)
	if _, err := a.PendingEnrollments(context.Background()); accountErrorCode(err) != "account_mismatch" {
		t.Fatalf("foreign pending=%v", err)
	}
}
func TestAccountBootstrapLostResponseRecoversSameIdentity(t *testing.T) {
	server := accountTestRelay(t, "", nil)
	var lost atomic.Bool
	s := testBridgeStore(t)
	client := &http.Client{Transport: webPushRoundTripper(func(req *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err == nil && req.URL.Path == "/v1/account/bootstrap" && !lost.Swap(true) {
			_ = resp.Body.Close()
			return nil, errors.New("reflected bootstrap-secret must never appear")
		}
		return resp, err
	})}
	m, err := NewAccountManager(AccountOptions{Store: s, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Bootstrap(context.Background(), server.URL, "bootstrap-secret", "A"); err == nil {
		t.Fatal("lost response not reported")
	}
	before := s.accountState()
	if m.Status().LastError != "network_or_protocol_error" || before.State != "unclaimed" {
		t.Fatalf("lost response status=%+v", m.Status())
	}
	if err = m.Bootstrap(context.Background(), server.URL, "", "ignored on retry"); err != nil {
		t.Fatal(err)
	}
	after := s.accountState()
	if before.AccountID != after.AccountID || !reflect.DeepEqual(before.RootPrivate, after.RootPrivate) || !reflect.DeepEqual(before.ApproverPrivate, after.ApproverPrivate) || len(after.Entries) != 1 {
		t.Fatal("retry changed bootstrap identity")
	}
	status, _ := json.Marshal(m.Status())
	if strings.Contains(string(status), "bootstrap-secret") || strings.Contains(string(status), s.ServeConfig().HostToken) {
		t.Fatal("status contains a credential")
	}
}
func TestAccountDirectURLCapabilityGateAndCredentialIsolation(t *testing.T) {
	var accountCalls atomic.Int32
	v1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" {
			accountCalls.Add(1)
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok","protocol":"ws-remote-relay/v1"}`)
	}))
	t.Cleanup(v1.Close)
	s := testBridgeStore(t)
	m := accountTestManager(t, s, nil)
	if err := m.DirectURL(context.Background(), v1.URL, "legacy-token", "old host"); err != nil {
		t.Fatal(err)
	}
	h, err := CheckRelayHealth(context.Background(), nil, v1.URL, "", "")
	if err != nil || !h.HealthOK || h.RelayVersion != 0 || h.AccountClaimed || len(h.Protocols) != 0 {
		t.Fatalf("v1 health=%+v err=%v", h, err)
	}
	if s.ServeConfig().HostToken != "legacy-token" || accountCalls.Load() != 0 {
		t.Fatal("v1 behavior changed")
	}
	other := httptest.NewServer(v1.Config.Handler)
	t.Cleanup(other.Close)
	if err = m.DirectURL(context.Background(), other.URL, "", ""); err == nil {
		t.Fatal("token reused across relay origins")
	}
	v2 := accountTestRelay(t, "", nil)
	if err = m.DirectURL(context.Background(), v2.URL, "bootstrap-secret", "new host"); err != nil {
		t.Fatal(err)
	}
	if m.Status().State != "member" {
		t.Fatal("v2 direct URL did not bootstrap")
	}
}

func TestAccountBridgeLeaveNeverRunsCommandsAndJoinsPolling(t *testing.T) {
	ctx := context.Background()
	server := accountTestRelay(t, "", nil)
	f := newBridgeTestFixture(t, true)
	commands := &cfTestCommands{}
	sleepEntered := make(chan struct{}, 1)
	f.opts.CFDeploy = CFDeployOptions{Commands: commands, Sleep: func(ctx context.Context, _ time.Duration) error {
		select {
		case sleepEntered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	f.start()
	if err := f.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "bridge host"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "account sync entered cancellable sleep", sleepEntered)
	result, err := f.bridge.Account().Leave(ctx, false)
	if err != nil || !result.RemoteRevoked {
		t.Fatalf("bridge leave=%+v err=%v", result, err)
	}
	commands.mu.Lock()
	calls := len(commands.calls)
	commands.mu.Unlock()
	if calls != 0 {
		t.Fatalf("account leave invoked %d commands", calls)
	}
	if err = f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	// Close joined the account worker, so the store can close immediately.
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestAccountBridgeResumesPersistedEnrollment(t *testing.T) {
	ctx := context.Background()
	server := accountTestRelay(t, "", nil)
	a := accountTestManager(t, testBridgeStore(t), nil)
	if err := a.Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	f := newBridgeTestFixture(t, true)
	b := accountTestManager(t, f.store, nil)
	if err := b.Enroll(ctx, server.URL, "B"); err != nil {
		t.Fatal(err)
	}
	accountTestApprove(t, a, b, nil)
	f.start()
	wstestutil.Wait(t, "bridge resumed account activation", func() (bool, string) {
		status := f.bridge.Account().Status()
		return status.State == "member", fmt.Sprintf("state=%s last_error=%s", status.State, status.LastError)
	})
	if f.store.ServeConfig().RelayURL != server.URL {
		t.Fatal("resumed account did not switch relay")
	}
}
