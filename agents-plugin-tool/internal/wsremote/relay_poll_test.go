package wsremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func TestBridgePairingRecoveryPollBudget(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		code      string
		active    bool
		reconnect bool
		want      int
	}{
		{"idle_success", 200, "", false, false, 1},
		{"paired_reconnect_success", 200, "", false, true, 5},
		{"idle_failure", 503, "unavailable", false, false, 5},
		{"paired_reconnect_failure", 503, "unavailable", false, true, 5},
		{"active_pairing", 200, "", true, false, 11},
		{"active_unavailable_503", 503, "unavailable", true, false, 5},
		{"active_network_failure", 0, "", true, false, 5},
		{"active_reconnect_network_failure", 0, "", true, true, 5},
		{"active_quota_429", 429, "quota_exceeded", true, false, 5},
		{"active_quota_503", 503, "quota_exceeded", true, false, 5},
		{"active_store_failure", 500, "store_error", true, false, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := testBridgeStore(t)
			now := time.Unix(100, 0)
			if tc.active {
				if err := store.setPairingScope("active", pairingChoice{ExpiresAt: now.Add(10 * time.Second)}); err != nil {
					t.Fatal(err)
				}
			} else if strings.HasPrefix(tc.name, "paired") {
				if err := store.UpsertDevice(PairedDevice{DeviceID: "paired-device", SlotID: "paired-device", PublicKey: store.HostIdentity().PublicKey}); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			client := &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(req.URL.Path, "/pair/pending") {
					t.Fatalf("unexpected request %s", req.URL.Path)
				}
				calls++
				if tc.status == 0 {
					return nil, errors.New("network unavailable")
				}
				body := `{"pending":[]}`
				if tc.code != "" {
					body = fmt.Sprintf(`{"error":%q}`, tc.code)
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			relay, err := NewRelayHTTPClient("https://relay.example", store.HostIdentity().HostID, "secret", client)
			if err != nil {
				t.Fatal(err)
			}
			b := &Bridge{ctx: context.Background(), opts: BridgeOptions{Store: store, Now: func() time.Time { return now }},
				pairing: NewPairingManager(store, relay), recoverPairs: true}
			b.pairing.now = b.opts.Now
			before := store.Counters()
			// Drive the same retry/reconnect boundaries without waiting for a clock.
			for i := 0; i <= 120; i++ {
				now = time.Unix(100+int64(i), 0)
				if b.recoverPairs || tc.reconnect {
					b.recoverPairing()
				}
			}
			if calls != tc.want {
				t.Fatalf("pair/pending requests=%d, want %d", calls, tc.want)
			}
			after := store.Counters()
			if !tc.active && after != before {
				t.Fatalf("idle recovery touched SQL: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestBridgeActivePairingBypassesIdleRecoveryDeadline(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	calls := 0
	f.opts.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		body := `{"pending":[]}`
		status := 200
		switch {
		case strings.HasSuffix(req.URL.Path, "/pair/create"):
			status = 201
			body = fmt.Sprintf(`{"pairing_code":"pair-test","expires_at":%q}`, f.now().Add(time.Minute).Format(time.RFC3339Nano))
		case strings.HasSuffix(req.URL.Path, "/pair/pending"):
			calls++
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	f.start()
	if err := f.bridge.call(context.Background(), func() error {
		f.bridge.pairing.now = f.now
		f.bridge.recoverPairing()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.bridge.CreatePairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.bridge.call(context.Background(), func() error {
		f.bridge.recoverPairing()
		if calls != 2 || !f.bridge.recoverPairs || f.bridge.pairRecoveryAt != f.now().Add(time.Second) {
			return fmt.Errorf("active recovery calls=%d pending=%v deadline=%s", calls, f.bridge.recoverPairs, f.bridge.pairRecoveryAt)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRelayPollDelay(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want time.Duration
	}{
		{nil, time.Second},
		{errors.New("offline"), time.Second},
		{&APIError{StatusCode: 429}, 30 * time.Second},
		{&APIError{StatusCode: 503, Code: "quota_exceeded"}, 30 * time.Second},
		{&APIError{StatusCode: 503, Code: "unconfigured"}, time.Second},
		{&APIError{Code: "quota_exceeded"}, 30 * time.Second},
		{&APIError{Code: "store_error"}, 30 * time.Second},
		{&account.Error{Code: "rate_limited"}, 30 * time.Second},
		{&AccountHTTPError{503, &account.Error{Code: "quota_exceeded"}}, 30 * time.Second},
	} {
		if got := relayPollDelay(tc.err, time.Second); got != tc.want {
			t.Fatalf("delay(%v)=%v, want %v", tc.err, got, tc.want)
		}
	}
	if got := relayPollDelay(&APIError{Code: "quota_exceeded"}, time.Minute); got != time.Minute {
		t.Fatal("cooldown shortened an existing longer delay")
	}
}
