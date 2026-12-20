package wscred

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func jsonResponse(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestProbeOpenRouterUsageHybridCreditsAndKey(t *testing.T) {
	s := testStore(t)
	setKey(t, s, fixtureKey)
	var seen []string
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Fatalf("missing bearer token")
		}
		seen = append(seen, r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/key":
			return jsonResponse(http.StatusOK, `{"data":{"label":"sk-or-secret-leak","limit":50,"limit_remaining":37.5,"usage":12.5,"usage_daily":1.25,"usage_weekly":4.5,"usage_monthly":10.75,"is_free_tier":false}}`), nil
		case "/api/v1/credits":
			return jsonResponse(http.StatusOK, `{"data":{"total_credits":100,"total_usage":23.45}}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	})

	snap, err := s.ProbeOpenRouterUsage(context.Background())
	if err != nil {
		t.Fatalf("ProbeOpenRouterUsage: %v", err)
	}
	if len(seen) != 2 || seen[0] != "/api/v1/key" || seen[1] != "/api/v1/credits" {
		t.Fatalf("unexpected request order: %v", seen)
	}
	if snap.Key == nil || snap.Credits == nil || snap.CreditsRestricted {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if *snap.Key.Limit != 50 || *snap.Key.LimitRemaining != 37.5 || *snap.Key.UsageDaily != 1.25 || *snap.Key.UsageWeekly != 4.5 || *snap.Key.UsageMonthly != 10.75 {
		t.Fatalf("unexpected key limits: %+v", snap.Key)
	}
	if snap.Credits.TotalCredits != 100 || snap.Credits.TotalUsage != 23.45 {
		t.Fatalf("unexpected credits: %+v", snap.Credits)
	}
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), "sk-or-secret-leak") {
		t.Fatalf("secret or label leaked in snapshot: %s", raw)
	}
}

func TestProbeOpenRouterUsageCredits401And403NeverRejectsValidKey(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			s := testStore(t)
			s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/key":
					return jsonResponse(http.StatusOK, `{"data":{"usage":5.2,"usage_daily":0.5,"usage_weekly":2.1,"usage_monthly":5.2,"limit":null,"limit_remaining":null}}`), nil
				case "/api/v1/credits":
					return jsonResponse(code, `{"error":"management key required"}`), nil
				default:
					return jsonResponse(http.StatusNotFound, `{}`), nil
				}
			})
			// First verify the key via checkOpenRouter (anchored on /api/v1/key 2xx).
			res, err := s.VerifyOpenRouterKey(context.Background(), NewSecret(fixtureKey))
			if err != nil || res.Status.Verification == nil || res.Status.Verification.State != "verified" {
				t.Fatalf("VerifyOpenRouterKey: %+v %v", res, err)
			}

			snap, err := s.ProbeOpenRouterUsage(context.Background())
			if err != nil {
				t.Fatalf("credits %d must not fail valid key probe: %v", code, err)
			}
			if !snap.CreditsRestricted || snap.Credits != nil || snap.CreditsStatus != code {
				t.Fatalf("expected CreditsRestricted without credits: %+v", snap)
			}
			if snap.Key == nil || snap.Key.UsageDaily == nil || *snap.Key.UsageDaily != 0.5 || snap.Key.Limit != nil {
				t.Fatalf("expected /key fallback metrics: %+v", snap.Key)
			}
			// Verification status in the store must remain verified, never rejected.
			configured, _, rejected, _ := s.OpenRouterUsageMeta()
			if !configured || rejected {
				t.Fatalf("store verification must remain verified after /credits %d", code)
			}
		})
	}
}

func TestProbeOpenRouterUsageKeyRejectedSkipsCredits(t *testing.T) {
	s := testStore(t)
	setKey(t, s, fixtureKey)
	creditsCalled := false
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v1/credits" {
			creditsCalled = true
		}
		return jsonResponse(http.StatusUnauthorized, `{"error":"invalid"}`), nil
	})
	snap, err := s.ProbeOpenRouterUsage(context.Background())
	if !errors.Is(err, ErrOpenRouterKeyRejected) {
		t.Fatalf("expected ErrOpenRouterKeyRejected, got %v", err)
	}
	if snap.KeyStatus != http.StatusUnauthorized || creditsCalled {
		t.Fatalf("unexpected rejection behavior: snap=%+v creditsCalled=%v", snap, creditsCalled)
	}
}

func TestProbeOpenRouterUsageUnconfigured(t *testing.T) {
	s := testStore(t)
	_, err := s.ProbeOpenRouterUsage(context.Background())
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestProbeOpenRouterUsageResetMetadataMatrix(t *testing.T) {
	const numbers = `"limit":50,"limit_remaining":37.5,"usage":12.5,"usage_daily":1.25`
	for _, tc := range []struct {
		name         string
		fields       string
		wantReset    string
		wantResetsAt string
	}{
		{"direct pair", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05Z"`, "weekly", "2027-01-02T03:04:05Z"},
		{"direct wins over nested", `"limit_reset":"daily","resets_at":"2027-01-02T03:04:05Z","effective_budget":{"reset_interval":"weekly","resets_at":"2028-01-02T03:04:05Z"}`, "daily", "2027-01-02T03:04:05Z"},
		{"nested only", `"effective_budget":{"reset_interval":"monthly","resets_at":"2027-02-02T03:04:05Z"}`, "monthly", "2027-02-02T03:04:05Z"},
		{"invalid direct timestamp falls back independently", `"limit_reset":"weekly","resets_at":"not-a-time","effective_budget":{"reset_interval":"monthly","resets_at":"2027-03-02T03:04:05Z"}`, "weekly", "2027-03-02T03:04:05Z"},
		{"malformed direct timestamp falls back independently", `"limit_reset":"weekly","resets_at":"2027-01-02T3:04:05Z","effective_budget":{"reset_interval":"monthly","resets_at":"2027-03-02T03:04:05Z"}`, "weekly", "2027-03-02T03:04:05Z"},
		{"malformed comma fraction falls back independently", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05,55Z","effective_budget":{"reset_interval":"monthly","resets_at":"2027-03-02T03:04:05Z"}`, "weekly", "2027-03-02T03:04:05Z"},
		{"invalid direct offset falls back independently", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05+24:00","effective_budget":{"reset_interval":"monthly","resets_at":"2027-03-02T03:04:05Z"}`, "weekly", "2027-03-02T03:04:05Z"},
		{"invalid direct offset minute falls back independently", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05+09:60","effective_budget":{"reset_interval":"monthly","resets_at":"2027-03-02T03:04:05Z"}`, "weekly", "2027-03-02T03:04:05Z"},
		{"both malformed timestamps omitted", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05+24:00","effective_budget":{"reset_interval":"monthly","resets_at":"2027-01-02T3:04:05Z"}`, "weekly", ""},
		{"blank direct cadence falls back independently", `"limit_reset":"  ","resets_at":"2027-01-02T03:04:05Z","effective_budget":{"reset_interval":"daily","resets_at":"2028-01-02T03:04:05Z"}`, "daily", "2027-01-02T03:04:05Z"},
		{"null direct fields fall back", `"limit_reset":null,"resets_at":null,"effective_budget":{"reset_interval":"weekly","resets_at":"2027-01-02T03:04:05+09:00"}`, "weekly", "2027-01-02T03:04:05+09:00"},
		{"malformed reset types preserve numbers", `"limit_reset":123,"resets_at":{"at":1},"effective_budget":"junk"`, "", ""},
		{"malformed nested types preserve numbers", `"limit_reset":42,"resets_at":"2027-01-02T03:04:05Z","effective_budget":{"reset_interval":99,"resets_at":123}`, "", "2027-01-02T03:04:05Z"},
		{"unknown cadence retained invalid timestamp omitted", `"limit_reset":"fortnightly-custom","resets_at":"2027-13-02T03:04:05Z"`, "fortnightly-custom", ""},
		{"date only timestamp omitted", `"limit_reset":"weekly","resets_at":"2027-01-02"`, "weekly", ""},
		{"fractional timestamp retained", `"limit_reset":"weekly","resets_at":"2027-01-02T03:04:05.123Z"`, "weekly", "2027-01-02T03:04:05.123Z"},
		{"surrounding whitespace trimmed", `"limit_reset":" weekly ","resets_at":" 2027-01-02T03:04:05Z "`, "weekly", "2027-01-02T03:04:05Z"},
		{"absent metadata", ``, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			setKey(t, s, fixtureKey)
			keyBody := `{"data":{` + numbers
			if tc.fields != "" {
				keyBody += `,` + tc.fields
			}
			keyBody += `}}`
			s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/key":
					return jsonResponse(http.StatusOK, keyBody), nil
				case "/api/v1/credits":
					return jsonResponse(http.StatusOK, `{"data":{"total_credits":100,"total_usage":23.45}}`), nil
				default:
					return jsonResponse(http.StatusNotFound, `{}`), nil
				}
			})
			snap, err := s.ProbeOpenRouterUsage(context.Background())
			if err != nil {
				t.Fatalf("probe: %v", err)
			}
			if snap.Key == nil {
				t.Fatalf("missing key limits for body %s", keyBody)
			}
			if snap.Key.LimitReset != tc.wantReset || snap.Key.ResetsAt != tc.wantResetsAt {
				t.Fatalf("reset metadata = %q/%q, want %q/%q", snap.Key.LimitReset, snap.Key.ResetsAt, tc.wantReset, tc.wantResetsAt)
			}
			if snap.Key.Limit == nil || *snap.Key.Limit != 50 || snap.Key.LimitRemaining == nil || *snap.Key.LimitRemaining != 37.5 || snap.Key.Usage == nil || *snap.Key.Usage != 12.5 || snap.Key.UsageDaily == nil || *snap.Key.UsageDaily != 1.25 {
				t.Fatalf("known numbers not preserved: %+v", snap.Key)
			}
			raw, _ := json.Marshal(snap)
			if strings.Contains(string(raw), fixtureKey) {
				t.Fatalf("snapshot leaks key: %s", raw)
			}
		})
	}
}

func TestProbePiOpenRouterUsageOAuthResetSecretsNeverSurface(t *testing.T) {
	const refreshSecret = "refresh-secret-fixture-value"
	probeOAuth := func(t *testing.T, keyBody string) OpenRouterUsageSnapshot {
		t.Helper()
		dir := t.TempDir()
		writePiAuthFile(t, dir, `{"openrouter":{"type":"oauth","access":"`+fixtureKey+`","refresh":"`+refreshSecret+`"}}`)
		s := testStore(t)
		s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/key":
				return jsonResponse(http.StatusOK, keyBody), nil
			case "/api/v1/credits":
				return jsonResponse(http.StatusOK, `{"data":{"total_credits":100,"total_usage":23.45}}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{}`), nil
			}
		})
		snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, OpenRouterFingerprint(fixtureKey))
		if err != nil {
			t.Fatalf("OAuth probe: %v", err)
		}
		return snap
	}
	assertNoSecrets := func(t *testing.T, snap OpenRouterUsageSnapshot) {
		t.Helper()
		if snap.Key == nil {
			t.Fatalf("missing key limits: %+v", snap)
		}
		if snap.Key.Limit == nil || *snap.Key.Limit != 50 {
			t.Fatalf("known numbers not preserved: %+v", snap.Key)
		}
		raw, _ := json.Marshal(snap)
		if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), refreshSecret) {
			t.Fatalf("snapshot reflects echoed credential material: %s", raw)
		}
	}

	t.Run("echoed refresh and access fall back to nested metadata", func(t *testing.T) {
		keyBody := `{"data":{"limit":50,"usage":12.5,"limit_reset":"` + refreshSecret + `","resets_at":"` + fixtureKey + `","effective_budget":{"reset_interval":"weekly","resets_at":"2027-01-02T03:04:05Z"}}}`
		snap := probeOAuth(t, keyBody)
		assertNoSecrets(t, snap)
		if snap.Key.LimitReset != "weekly" || snap.Key.ResetsAt != "2027-01-02T03:04:05Z" {
			t.Fatalf("reset metadata = %q/%q, want nested fallback pair", snap.Key.LimitReset, snap.Key.ResetsAt)
		}
	})

	t.Run("embedded secrets omitted without nested fallback", func(t *testing.T) {
		keyBody := `{"data":{"limit":50,"usage":12.5,"limit_reset":"prefix-` + fixtureKey + `-suffix","resets_at":"2027-01-02T03:04:05Z","effective_budget":{"reset_interval":"` + refreshSecret + `","resets_at":"` + fixtureKey + `"}}}`
		snap := probeOAuth(t, keyBody)
		assertNoSecrets(t, snap)
		if snap.Key.LimitReset != "" || snap.Key.ResetsAt != "2027-01-02T03:04:05Z" {
			t.Fatalf("reset metadata = %q/%q, want cadence omitted and valid direct timestamp kept", snap.Key.LimitReset, snap.Key.ResetsAt)
		}
	})

	t.Run("shared api key echo omitted", func(t *testing.T) {
		s := testStore(t)
		setKey(t, s, fixtureKey)
		keyBody := `{"data":{"limit":50,"usage":12.5,"limit_reset":"` + fixtureKey + `","resets_at":"prefix-` + fixtureKey + `"}}`
		s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/key":
				return jsonResponse(http.StatusOK, keyBody), nil
			case "/api/v1/credits":
				return jsonResponse(http.StatusOK, `{"data":{"total_credits":100,"total_usage":23.45}}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{}`), nil
			}
		})
		snap, err := s.ProbeOpenRouterUsage(context.Background())
		if err != nil {
			t.Fatalf("shared probe: %v", err)
		}
		assertNoSecrets(t, snap)
		if snap.Key.LimitReset != "" || snap.Key.ResetsAt != "" {
			t.Fatalf("reset metadata = %q/%q, want both omitted", snap.Key.LimitReset, snap.Key.ResetsAt)
		}
	})
}
