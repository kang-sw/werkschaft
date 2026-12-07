package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRelayStorageErrorsAreExplicitAndCredentialSafe(t *testing.T) {
	const secret = "private-credential"
	for _, tc := range []struct {
		status int
		code   string
	}{
		{429, "quota_exceeded"},
		{503, "quota_exceeded"},
		{500, "store_error"},
		{429, "rate_limited"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.code), func(t *testing.T) {
			for _, nested := range []bool{false, true} {
				body := fmt.Sprintf(`{"error":%q,"message":%q}`, tc.code, secret)
				if nested {
					body = fmt.Sprintf(`{"error":{"code":%q,"message":%q,"detail":{"token":%q}}}`, tc.code, secret, secret)
				}
				client := &http.Client{Transport: cfTestRoundTripper(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				relay, err := NewRelayHTTPClient("https://relay.example", "host", secret, client)
				if err != nil {
					t.Fatal(err)
				}
				_, err = relay.PairPending(context.Background())
				var api *APIError
				if !errors.As(err, &api) || api.Code != tc.code || api.StatusCode != tc.status || api.Message == "" || api.Detail != nil {
					t.Fatalf("relay error=%+v", err)
				}
				h, err := CheckRelayHealth(context.Background(), client, "https://relay.example", "host", secret)
				if !errors.As(err, &api) || h.Error == nil || h.Error.Code != tc.code || h.Error.StatusCode != tc.status {
					t.Fatalf("health=%+v err=%v", h, err)
				}
				encoded, _ := json.Marshal(h)
				if strings.Contains(err.Error()+string(encoded), secret) {
					t.Fatal("storage diagnostic reflected credentials")
				}
				if nested {
					continue // Account protocol errors use a flat string.
				}
				accountClient, err := NewAccountClient("https://relay.example", "host", secret, client)
				if err != nil {
					t.Fatal(err)
				}
				_, err = accountClient.Roster(context.Background(), 0)
				var accountHTTP *AccountHTTPError
				if !errors.As(err, &accountHTTP) || accountHTTP.StatusCode != tc.status || accountErrorCode(err) != tc.code || strings.Contains(err.Error(), secret) {
					t.Fatalf("account error=%v", err)
				}
			}
		})
	}
}

func TestSharedDeploymentRetainsStorageErrorAfterHealthBudget(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{429, "quota_exceeded"}, {503, "quota_exceeded"}, {500, "store_error"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.code), func(t *testing.T) {
			f := sharedTestSetup(t, false, false, false)
			f.runner.opts.VerifyBudget = 61 * time.Second
			calls := 0
			f.runner.opts.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(*http.Request) (*http.Response, error) {
				calls++
				body := fmt.Sprintf(`{"error":{"code":%q,"message":"private-credential"}}`, tc.code)
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			err := f.runner.deployShared(context.Background(), "account-id", "host", f.manager, false)
			if err == nil || string(err.Code) != tc.code || err.Message != relayProbeMessages[tc.code] {
				t.Fatalf("shared deployment error=%+v", err)
			}
			if calls != 3 || f.sleeps.Load() != 3 || f.commands.count("secret put") != 0 {
				t.Fatalf("calls=%d sleeps=%d secret writes=%d", calls, f.sleeps.Load(), f.commands.count("secret put"))
			}
			if strings.Contains(err.Error(), "private-credential") {
				t.Fatal("shared deploy diagnostic reflected credentials")
			}
		})
	}
}

func TestCFVerificationStorageErrorsAndPollBudget(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{429, "quota_exceeded"}, {503, "quota_exceeded"}, {500, "store_error"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.code), func(t *testing.T) {
			now := time.Unix(100, 0)
			calls := 0
			var sleeps []time.Duration
			var progress []CFDeployStatus
			runner := NewCFDeployRunner(CFDeployOptions{
				VerifyBudget: 61 * time.Second,
				Now:          func() time.Time { return now },
				Sleep: func(ctx context.Context, d time.Duration) error {
					sleeps = append(sleeps, d)
					now = now.Add(d)
					return ctx.Err()
				},
				OnProgress: func(s CFDeployStatus) { progress = append(progress, s) },
				HTTPClient: &http.Client{Transport: cfTestRoundTripper(func(*http.Request) (*http.Response, error) {
					calls++
					body := fmt.Sprintf(`{"error":{"code":%q,"message":"private-credential"}}`, tc.code)
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
				})},
			})
			defer runner.Close()
			message := runner.verifyPropagation(context.Background(), "https://relay.example", "host", "private-credential")
			if calls != 3 || len(sleeps) != 3 || sleeps[0] != 30*time.Second || sleeps[1] != 30*time.Second || sleeps[2] != time.Second {
				t.Fatalf("calls=%d sleeps=%v", calls, sleeps)
			}
			if !strings.Contains(message, fmt.Sprintf("%d %s", tc.status, tc.code)) {
				t.Fatalf("diagnostic lost storage error: %s", message)
			}
			encoded, _ := json.Marshal(progress)
			if strings.Contains(message+string(encoded), "private-credential") || len(progress) != 3 || progress[0].LastProbeDetail != relayProbeMessages[tc.code] {
				t.Fatal("unsafe or incomplete deploy diagnostic")
			}
		})
	}
}
