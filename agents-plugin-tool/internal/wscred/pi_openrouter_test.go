package wscred

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writePiAuthFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func piAuthJSON(t *testing.T, key string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"openrouter": map[string]string{"type": "api_key", "key": key},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestOpenRouterFingerprintTrimsAndUnattributed(t *testing.T) {
	if got := OpenRouterFingerprint(""); got != "" {
		t.Fatalf("empty key fingerprint = %q, want empty", got)
	}
	if got := OpenRouterFingerprint(" \t\r\n "); got != "" {
		t.Fatalf("whitespace key fingerprint = %q, want empty", got)
	}
	sum := sha256.Sum256([]byte(fixtureKey))
	want := hex.EncodeToString(sum[:])
	if got := OpenRouterFingerprint("  " + fixtureKey + "\n"); got != want {
		t.Fatalf("trimmed fingerprint = %q, want %q", got, want)
	}
	if len(want) != 64 || strings.ToLower(want) != want {
		t.Fatalf("unexpected fingerprint shape: %q", want)
	}
	if strings.Contains(want, fixtureKey) {
		t.Fatal("fingerprint contains key material")
	}
	if OpenRouterFingerprint(fixtureKey) == OpenRouterFingerprint(fixtureKey2) {
		t.Fatal("distinct keys share a fingerprint")
	}
}

func TestReadPiOpenRouterFingerprintCases(t *testing.T) {
	expected := OpenRouterFingerprint(fixtureKey)

	if got, err := ReadPiOpenRouterFingerprint(""); err != nil || got != "" {
		t.Fatalf("empty dir: got %q, %v", got, err)
	}
	if got, err := ReadPiOpenRouterFingerprint(t.TempDir()); err != nil || got != "" {
		t.Fatalf("missing auth.json: got %q, %v", got, err)
	}

	validDir := t.TempDir()
	writePiAuthFile(t, validDir, `{
	  "openai": {"type": "api_key", "key": "`+fixtureKey2+`"},
	  "openrouter": {"type": "api_key", "key": "  `+fixtureKey+`  "}
	}`)
	if got, err := ReadPiOpenRouterFingerprint(validDir); err != nil || got != expected {
		t.Fatalf("valid api_key fingerprint = %q, %v; want %q", got, err, expected)
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"oauth blank access", `{"openrouter":{"type":"oauth","access":"   ","refresh":"refresh-secret","expires":9007199254740991}}`},
		{"oauth missing access", `{"openrouter":{"type":"oauth","refresh":"refresh-secret"}}`},
		{"oauth with key field", `{"openrouter":{"type":"oauth","key":"` + fixtureKey + `"}}`},
		{"oauth command access", `{"openrouter":{"type":"oauth","access":"!echo ` + fixtureKey + `"}}`},
		{"oauth env access", `{"openrouter":{"type":"oauth","access":"$OPENROUTER_ACCESS"}}`},
		{"oauth braced env access", `{"openrouter":{"type":"oauth","access":"${OPENROUTER_ACCESS}"}}`},
		{"other provider only", `{"openai":{"type":"api_key","key":"` + fixtureKey + `"}}`},
		{"blank key", `{"openrouter":{"type":"api_key","key":"   "}}`},
		{"missing key", `{"openrouter":{"type":"api_key"}}`},
		{"command key", `{"openrouter":{"type":"api_key","key":"!echo ` + fixtureKey + `"}}`},
		{"env key", `{"openrouter":{"type":"api_key","key":"$OPENROUTER_API_KEY"}}`},
		{"braced env key", `{"openrouter":{"type":"api_key","key":"${OPENROUTER_API_KEY}"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePiAuthFile(t, dir, tc.body)
			if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" {
				t.Fatalf("fingerprint = %q, %v; want empty", got, err)
			}
		})
	}

	t.Run("no command or env expansion", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("OPENROUTER_API_KEY", fixtureKey)
		marker := filepath.Join(dir, "command-ran")
		writePiAuthFile(t, dir, piAuthJSON(t, "!touch "+marker))
		if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" {
			t.Fatalf("command key fingerprint = %q, %v; want empty", got, err)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("command key executed or stat failed unexpectedly: %v", err)
		}
		writePiAuthFile(t, dir, piAuthJSON(t, "$OPENROUTER_API_KEY"))
		if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" || got == expected {
			t.Fatalf("env key expanded to %q, %v", got, err)
		}
	})

	t.Run("backslash path stays literal", func(t *testing.T) {
		dir := t.TempDir()
		// A POSIX filename may contain literal backslashes; on Windows these
		// are path separators. JSON must carry both without turning \t into a
		// tab or rejecting \U as an invalid escape.
		marker := filepath.Join(dir, `cmd\tmarker\Users`)
		body := piAuthJSON(t, "!touch "+marker)
		if !strings.Contains(body, `\\t`) || !strings.Contains(body, `\\U`) {
			t.Fatalf("auth body did not JSON-escape path backslashes: %s", body)
		}
		writePiAuthFile(t, dir, body)
		if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" {
			t.Fatalf("backslash path command key fingerprint = %q, %v; want empty", got, err)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("backslash path command executed or stat failed unexpectedly: %v", err)
		}
	})

	t.Run("malformed", func(t *testing.T) {
		for i, body := range []string{
			"{not json " + fixtureKey,
			`null`,
			`[]`,
			`{"openrouter":"` + fixtureKey + `"}`,
			`{"openrouter":{"type":42,"key":"` + fixtureKey + `"}}`,
			`{"openrouter":{"type":"api_key","key":42}}`,
		} {
			dir := t.TempDir()
			writePiAuthFile(t, dir, body)
			got, err := ReadPiOpenRouterFingerprint(dir)
			if err == nil || got != "" {
				t.Fatalf("malformed body case %d: got %q, %v; want error", i, got, err)
			}
			if strings.Contains(err.Error(), fixtureKey) {
				t.Fatalf("malformed error leaks key: %v", err)
			}
		}
	})
}

func TestOpenRouterUsageFingerprintSharedStore(t *testing.T) {
	s := testStore(t)
	if fp, _ := s.OpenRouterUsageFingerprint(); fp != "" {
		t.Fatalf("unconfigured fingerprint = %q, want empty", fp)
	}
	setKey(t, s, fixtureKey)
	fp, gen := s.OpenRouterUsageFingerprint()
	if fp != OpenRouterFingerprint(fixtureKey) || fp == "" {
		t.Fatalf("fingerprint = %q, want fixture fingerprint", fp)
	}
	_, _, _, metaGen := s.OpenRouterUsageMeta()
	if gen != metaGen {
		t.Fatalf("generation = %d, meta generation = %d", gen, metaGen)
	}
	setKey(t, s, fixtureKey)
	fpAgain, genAgain := s.OpenRouterUsageFingerprint()
	if fpAgain != fp || genAgain != gen {
		t.Fatalf("same-key set changed fingerprint/generation: %q/%d -> %q/%d", fp, gen, fpAgain, genAgain)
	}
	setKey(t, s, fixtureKey2)
	fp2, gen2 := s.OpenRouterUsageFingerprint()
	if fp2 != OpenRouterFingerprint(fixtureKey2) || fp2 == fp || gen2 == gen {
		t.Fatalf("rotation: %q/%d -> %q/%d", fp, gen, fp2, gen2)
	}
}

func TestProbeSharedOpenRouterUsageIdentityAndSnapshot(t *testing.T) {
	s := testStore(t)
	setKey(t, s, fixtureKey)
	snap, err := s.ProbeSharedOpenRouterUsage(context.Background(), OpenRouterFingerprint(fixtureKey2))
	if !errors.Is(err, ErrOpenRouterFingerprintMismatch) {
		t.Fatalf("mismatch error = %v, want ErrOpenRouterFingerprintMismatch", err)
	}
	if snap.Key != nil || snap.Credits != nil {
		t.Fatalf("mismatched probe returned data: %+v", snap)
	}

	var paths []string
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Fatal("wrong bearer key")
		}
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/key":
			return jsonResponse(http.StatusOK, `{"data":{"limit":10,"limit_remaining":4,"usage":6,"usage_daily":1}}`), nil
		case "/api/v1/credits":
			return jsonResponse(http.StatusOK, `{"data":{"total_credits":20,"total_usage":16}}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	})
	snap, err = s.ProbeSharedOpenRouterUsage(context.Background(), OpenRouterFingerprint("  "+fixtureKey+" "))
	if err != nil {
		t.Fatalf("ProbeSharedOpenRouterUsage: %v", err)
	}
	if len(paths) != 2 || snap.Key == nil || snap.Credits == nil || snap.Key.LimitRemaining == nil || *snap.Key.LimitRemaining != 4 {
		t.Fatalf("unexpected snapshot %+v paths=%v", snap, paths)
	}
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), fixtureKey) {
		t.Fatalf("snapshot leaks key: %s", raw)
	}

	s2 := testStore(t)
	if _, err := s2.ProbeSharedOpenRouterUsage(context.Background(), OpenRouterFingerprint(fixtureKey)); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured shared probe error = %v, want ErrNotConfigured", err)
	}
}

func TestProbeSharedOpenRouterUsageRotationMismatch(t *testing.T) {
	s := testStore(t)
	setKey(t, s, fixtureKey)
	oldFingerprint, _ := s.OpenRouterUsageFingerprint()
	calls := 0
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey2 {
			t.Fatal("stale key sent after rotation")
		}
		if r.URL.Path == "/api/v1/key" {
			return jsonResponse(http.StatusOK, `{"data":{"usage":1}}`), nil
		}
		return jsonResponse(http.StatusForbidden, `{}`), nil
	})
	setKey(t, s, fixtureKey2)
	if _, err := s.ProbeSharedOpenRouterUsage(context.Background(), oldFingerprint); !errors.Is(err, ErrOpenRouterFingerprintMismatch) {
		t.Fatalf("stale shared fingerprint error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("stale fingerprint still probed: %d calls", calls)
	}
	newFingerprint, _ := s.OpenRouterUsageFingerprint()
	if _, err := s.ProbeSharedOpenRouterUsage(context.Background(), newFingerprint); err != nil {
		t.Fatalf("current shared fingerprint probe: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected key + credits calls, got %d", calls)
	}
}

func TestProbePiOpenRouterUsageIdentityAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"  `+fixtureKey+`  "}}`)
	s := testStore(t)
	calls := 0
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Fatal("wrong bearer key")
		}
		switch r.URL.Path {
		case "/api/v1/key":
			return jsonResponse(http.StatusOK, `{"data":{"label":"`+fixtureKey+`","usage":2,"usage_daily":0.5,"limit_remaining":8}}`), nil
		case "/api/v1/credits":
			return jsonResponse(http.StatusOK, `{"data":{"total_credits":50,"total_usage":42}}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	})
	expected := OpenRouterFingerprint(fixtureKey)
	if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != expected {
		t.Fatalf("ReadPiOpenRouterFingerprint = %q, %v; want %q", got, err, expected)
	}
	snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
	if err != nil {
		t.Fatalf("ProbePiOpenRouterUsage: %v", err)
	}
	if calls != 2 || snap.Key == nil || snap.Credits == nil || snap.CreditsRestricted {
		t.Fatalf("unexpected snapshot %+v calls=%d", snap, calls)
	}
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), fixtureKey) {
		t.Fatalf("snapshot leaks key: %s", raw)
	}

	// The same fingerprint as the shared Werk key allows server-side unification
	// without either probe revealing key material.
	shared := testStore(t)
	setKey(t, shared, fixtureKey)
	sharedFP, _ := shared.OpenRouterUsageFingerprint()
	if sharedFP != expected {
		t.Fatalf("shared/Pi fingerprints differ: %q vs %q", sharedFP, expected)
	}
}

func TestProbePiOpenRouterUsageRotationMismatch(t *testing.T) {
	dir := t.TempDir()
	writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"`+fixtureKey+`"}}`)
	oldFingerprint, err := ReadPiOpenRouterFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"`+fixtureKey2+`"}}`)
	s := testStore(t)
	calls := 0
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey2 {
			t.Fatal("stale key sent after rotation")
		}
		if r.URL.Path == "/api/v1/key" {
			return jsonResponse(http.StatusOK, `{"data":{"usage":1}}`), nil
		}
		return jsonResponse(http.StatusForbidden, `{}`), nil
	})
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, oldFingerprint); !errors.Is(err, ErrOpenRouterFingerprintMismatch) {
		t.Fatalf("stale Pi fingerprint error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("stale Pi fingerprint still probed: %d calls", calls)
	}
	newFingerprint, err := ReadPiOpenRouterFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, newFingerprint); err != nil {
		t.Fatalf("current Pi fingerprint probe: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected key + credits calls, got %d", calls)
	}
}

func TestProbePiOpenRouterUsageMissingMalformedOAuth(t *testing.T) {
	expected := OpenRouterFingerprint(fixtureKey)
	for _, tc := range []struct {
		name    string
		body    string
		wantErr error
	}{
		{"missing file", "", ErrNotConfigured},
		{"missing provider", `{"openai":{"type":"api_key","key":"` + fixtureKey + `"}}`, ErrNotConfigured},
		{"oauth elapsed", `{"openrouter":{"type":"oauth","access":"` + fixtureKey + `","refresh":"r","expires":1}}`, ErrPiOpenRouterIneligible},
		{"oauth malformed expiry", `{"openrouter":{"type":"oauth","access":"` + fixtureKey + `","refresh":"r","expires":"soon"}}`, ErrPiOpenRouterIneligible},
		{"oauth blank access", `{"openrouter":{"type":"oauth","access":" ","refresh":"r","expires":9007199254740991}}`, ErrNotConfigured},
		{"oauth with key field", `{"openrouter":{"type":"oauth","key":"` + fixtureKey + `"}}`, ErrNotConfigured},
		{"blank key", `{"openrouter":{"type":"api_key","key":" "}}`, ErrNotConfigured},
		{"env key", `{"openrouter":{"type":"api_key","key":"$OPENROUTER_API_KEY"}}`, ErrNotConfigured},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.body != "" {
				writePiAuthFile(t, dir, tc.body)
			}
			s := testStore(t)
			calls := 0
			s.openRouterTransport = routerTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("unexpected network call")
			})
			_, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("probe error = %v, want %v", err, tc.wantErr)
			}
			if errors.Is(tc.wantErr, ErrPiOpenRouterIneligible) && errors.Is(err, ErrNotConfigured) {
				t.Fatalf("ineligible error = %v, must be distinct from ErrNotConfigured", err)
			}
			if err != nil && strings.Contains(err.Error(), fixtureKey) {
				t.Fatalf("probe error leaks key: %v", err)
			}
			if calls != 0 {
				t.Fatalf("unavailable credential still probed: %d calls", calls)
			}
		})
	}
	t.Run("malformed", func(t *testing.T) {
		dir := t.TempDir()
		writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"`+fixtureKey)
		s := testStore(t)
		s.openRouterTransport = routerTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("malformed credential probed")
			return nil, nil
		})
		_, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
		if err == nil || errors.Is(err, ErrNotConfigured) {
			t.Fatalf("malformed auth.json error = %v, want parse error", err)
		}
		if strings.Contains(err.Error(), fixtureKey) {
			t.Fatalf("malformed probe error leaks key: %v", err)
		}
	})
}

func TestProbePiOpenRouterUsageCreditsRestricted(t *testing.T) {
	dir := t.TempDir()
	writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"`+fixtureKey+`"}}`)
	s := testStore(t)
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/key":
			return jsonResponse(http.StatusOK, `{"data":{"usage":3,"usage_daily":0.25,"limit":null,"limit_remaining":null}}`), nil
		case "/api/v1/credits":
			return jsonResponse(http.StatusForbidden, `{"error":"management key required `+fixtureKey+`"}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	})
	expected := OpenRouterFingerprint(fixtureKey)
	snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
	if err != nil {
		t.Fatalf("restricted credits must not fail valid Pi key probe: %v", err)
	}
	if !snap.CreditsRestricted || snap.Credits != nil || snap.CreditsStatus != http.StatusForbidden {
		t.Fatalf("unexpected restricted snapshot: %+v", snap)
	}
	if snap.Key == nil || snap.Key.UsageDaily == nil || *snap.Key.UsageDaily != 0.25 {
		t.Fatalf("missing key metrics: %+v", snap.Key)
	}
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), fixtureKey) {
		t.Fatalf("restricted snapshot leaks key: %s", raw)
	}
}

func TestProbePiOpenRouterUsageRejectionAndSecrecy(t *testing.T) {
	dir := t.TempDir()
	writePiAuthFile(t, dir, `{"openrouter":{"type":"api_key","key":"`+fixtureKey+`"}}`)
	expected := OpenRouterFingerprint(fixtureKey)

	t.Run("rejected", func(t *testing.T) {
		s := testStore(t)
		creditsCalled := false
		s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/v1/credits" {
				creditsCalled = true
			}
			return jsonResponse(http.StatusUnauthorized, `{"error":"rejected `+fixtureKey+`"}`), nil
		})
		snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
		if !errors.Is(err, ErrOpenRouterKeyRejected) {
			t.Fatalf("rejection error = %v, want ErrOpenRouterKeyRejected", err)
		}
		if snap.KeyStatus != http.StatusUnauthorized || creditsCalled {
			t.Fatalf("unexpected rejection behavior: snap=%+v creditsCalled=%v", snap, creditsCalled)
		}
		if strings.Contains(err.Error(), fixtureKey) {
			t.Fatalf("rejection error leaks key: %v", err)
		}
	})

	t.Run("transport error sanitized", func(t *testing.T) {
		s := testStore(t)
		s.openRouterTransport = routerTransport(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial failed with " + fixtureKey)
		})
		snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
		if err == nil || strings.Contains(err.Error(), fixtureKey) {
			t.Fatalf("transport error = %v, want sanitized failure", err)
		}
		if snap.Key != nil || snap.Credits != nil {
			t.Fatalf("failed probe returned data: %+v", snap)
		}
		raw, _ := json.Marshal(snap)
		if strings.Contains(string(raw), fixtureKey) {
			t.Fatalf("failed snapshot leaks key: %s", raw)
		}
	})
}

func TestReadPiSlotProviderSnapshotReusesDecodedDocument(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		snap, err := ReadPiSlotSnapshot(t.TempDir())
		if err != nil || snap.Fingerprint != "" || len(snap.Providers) != 0 {
			t.Fatalf("missing auth.json snapshot = %+v, %v", snap, err)
		}
	})
	t.Run("valid literal key", func(t *testing.T) {
		dir := t.TempDir()
		writePiAuthFile(t, dir, `{
		  "openai": {"type": "api_key", "key": "`+fixtureKey2+`"},
		  "openrouter": {"type": "api_key", "key": "  `+fixtureKey+`  "}
		}`)
		snap, err := ReadPiSlotSnapshot(dir)
		if err != nil {
			t.Fatal(err)
		}
		wantProviders := []PiSlotProvider{
			{ID: "openai", Type: "api_key"},
			{ID: "openrouter", Type: "api_key"},
		}
		if !reflect.DeepEqual(snap.Providers, wantProviders) {
			t.Fatalf("providers = %+v, want %+v", snap.Providers, wantProviders)
		}
		if want := OpenRouterFingerprint(fixtureKey); snap.Fingerprint != want {
			t.Fatalf("snapshot fingerprint = %q, want %q", snap.Fingerprint, want)
		}
		raw, _ := json.Marshal(snap)
		if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), fixtureKey2) {
			t.Fatal("snapshot leaks raw key material")
		}
	})
	t.Run("oauth identity preserved", func(t *testing.T) {
		dir := t.TempDir()
		writePiAuthFile(t, dir, `{"openrouter":{"type":"oauth","access":"  access-secret  ","refresh":"refresh-secret"},"openai":{"type":"api_key","key":"`+fixtureKey2+`"}}`)
		snap, err := ReadPiSlotSnapshot(dir)
		if err != nil {
			t.Fatalf("snapshot error = %v", err)
		}
		if want := OpenRouterFingerprint("access-secret"); snap.Fingerprint != want {
			t.Fatalf("fingerprint = %q, want trimmed OAuth access fingerprint %q", snap.Fingerprint, want)
		}
		wantProviders := []PiSlotProvider{
			{ID: "openai", Type: "api_key"},
			{ID: "openrouter", Type: "oauth"},
		}
		if !reflect.DeepEqual(snap.Providers, wantProviders) {
			t.Fatalf("providers = %+v, want %+v", snap.Providers, wantProviders)
		}
		if !snap.OpenRouterExpiry.Allows(time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)) {
			t.Fatal("missing OAuth expiry must permit probing")
		}
		raw, _ := json.Marshal(snap)
		if strings.Contains(string(raw), "access-secret") || strings.Contains(string(raw), "refresh-secret") {
			t.Fatal("snapshot leaks OAuth secret material")
		}
	})
	for _, tc := range []struct {
		name          string
		body          string
		wantProviders []PiSlotProvider
	}{
		{
			name: "command key",
			body: `{"openrouter":{"type":"api_key","key":"!echo ` + fixtureKey + `"},"openai":{"type":"api_key","key":"` + fixtureKey2 + `"}}`,
			wantProviders: []PiSlotProvider{
				{ID: "openai", Type: "api_key"},
				{ID: "openrouter", Type: "api_key"},
			},
		},
		{
			name: "env key",
			body: `{"openrouter":{"type":"api_key","key":"$OPENROUTER_API_KEY"},"openai":{"type":"api_key","key":"` + fixtureKey2 + `"}}`,
			wantProviders: []PiSlotProvider{
				{ID: "openai", Type: "api_key"},
				{ID: "openrouter", Type: "api_key"},
			},
		},
		{
			name: "malformed openrouter entry",
			body: `{"openrouter":{"type":"api_key","key":42},"openai":{"type":"api_key","key":"` + fixtureKey2 + `"}}`,
			wantProviders: []PiSlotProvider{
				{ID: "openai", Type: "api_key"},
				{ID: "openrouter", Type: "api_key"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePiAuthFile(t, dir, tc.body)
			snap, err := ReadPiSlotSnapshot(dir)
			if err != nil {
				t.Fatalf("snapshot error = %v", err)
			}
			if snap.Fingerprint != "" {
				t.Fatalf("fingerprint = %q, want empty", snap.Fingerprint)
			}
			if !reflect.DeepEqual(snap.Providers, tc.wantProviders) {
				t.Fatalf("providers = %+v, want %+v", snap.Providers, tc.wantProviders)
			}
		})
	}
	t.Run("null root preserves empty snapshot", func(t *testing.T) {
		dir := t.TempDir()
		writePiAuthFile(t, dir, `null`)
		snap, err := ReadPiSlotSnapshot(dir)
		if err != nil || snap.Fingerprint != "" || len(snap.Providers) != 0 {
			t.Fatalf("null root snapshot = %+v, %v", snap, err)
		}
	})
	t.Run("malformed root error sanitized", func(t *testing.T) {
		dir := t.TempDir()
		writePiAuthFile(t, dir, `{not json `+fixtureKey)
		_, err := ReadPiSlotSnapshot(dir)
		if err == nil {
			t.Fatal("malformed root returned no error")
		}
		if strings.Contains(err.Error(), fixtureKey) {
			t.Fatalf("malformed error leaks key: %v", err)
		}
	})
}

func TestReadPiSlotSnapshotOpenRouterOAuthExpiry(t *testing.T) {
	base := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	baseMs := base.UnixMilli()
	futureMs := baseMs + 60_000
	for _, tc := range []struct {
		name        string
		expires     string // raw JSON token; "" omits the field
		wantAllows  bool
		wantMillis  int64
		wantPresent bool
		wantInvalid bool
	}{
		{"missing", "", true, 0, false, false},
		{"null", "null", true, 0, false, false},
		{"future", fmt.Sprintf("%d", futureMs), true, futureMs, true, false},
		{"equal to now", fmt.Sprintf("%d", baseMs), false, baseMs, true, false},
		{"past", fmt.Sprintf("%d", baseMs-1), false, baseMs - 1, true, false},
		{"negative", "-1", false, -1, true, false},
		{"max safe integer sentinel", "9007199254740991", true, 9007199254740991, true, false},
		{"integral decimal", fmt.Sprintf("%d.0", futureMs), true, futureMs, true, false},
		{"integral exponent", fmt.Sprintf("%de3", futureMs/1000), true, futureMs, true, false},
		{"fractional", fmt.Sprintf("%d.5", futureMs), false, 0, true, true},
		{"numeric string", `"9007199254740991"`, false, 0, true, true},
		{"word string", `"soon"`, false, 0, true, true},
		{"bool", "true", false, 0, true, true},
		{"object", `{"at":1}`, false, 0, true, true},
		{"overflow", "9223372036854775808", false, 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			body := `{"openrouter":{"type":"oauth","access":"` + fixtureKey + `","refresh":"refresh-secret"`
			if tc.expires != "" {
				body += `,"expires":` + tc.expires
			}
			body += `}}`
			writePiAuthFile(t, dir, body)
			snap, err := ReadPiSlotSnapshot(dir)
			if err != nil {
				t.Fatalf("snapshot error = %v", err)
			}
			if want := OpenRouterFingerprint(fixtureKey); snap.Fingerprint != want {
				t.Fatalf("identity must be preserved: fingerprint = %q, want %q", snap.Fingerprint, want)
			}
			if len(snap.Providers) != 1 || snap.Providers[0].ID != "openrouter" || snap.Providers[0].Type != "oauth" {
				t.Fatalf("providers = %+v, want single oauth provider", snap.Providers)
			}
			if got := snap.OpenRouterExpiry.Allows(base); got != tc.wantAllows {
				t.Fatalf("Allows(base) = %v, want %v (expiry=%+v)", got, tc.wantAllows, snap.OpenRouterExpiry)
			}
			if snap.OpenRouterExpiry.millis != tc.wantMillis || snap.OpenRouterExpiry.present != tc.wantPresent || snap.OpenRouterExpiry.invalid != tc.wantInvalid {
				t.Fatalf("expiry = %+v, want millis=%d present=%v invalid=%v", snap.OpenRouterExpiry, tc.wantMillis, tc.wantPresent, tc.wantInvalid)
			}
			raw, _ := json.Marshal(snap)
			if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), "refresh-secret") {
				t.Fatal("snapshot leaks OAuth secret material")
			}
		})
	}
	// Equality boundary re-evaluated against an advancing instant.
	exp := PiOpenRouterExpiry{millis: baseMs, present: true}
	if !exp.Allows(base.Add(-time.Millisecond)) || exp.Allows(base) || exp.Allows(base.Add(time.Millisecond)) {
		t.Fatal("expiry equality must count as elapsed")
	}
}

func TestProbePiOpenRouterUsageOAuthExpiryGate(t *testing.T) {
	base := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	baseMs := base.UnixMilli()
	futureMs := baseMs + 60_000
	oauthBody := func(access, expires string) string {
		body := `{"openrouter":{"type":"oauth","access":"` + access + `","refresh":"refresh-secret"`
		if expires != "<missing>" {
			body += `,"expires":` + expires
		}
		return body + `}}`
	}
	for _, tc := range []struct {
		name      string
		body      string
		wantErr   error // nil means a successful probe
		wantCalls int
	}{
		{"future trimmed access", oauthBody("  "+fixtureKey+"  ", fmt.Sprintf("%d", futureMs)), nil, 2},
		{"missing expiry", oauthBody(fixtureKey, "<missing>"), nil, 2},
		{"null expiry", oauthBody(fixtureKey, "null"), nil, 2},
		{"max safe integer sentinel", oauthBody(fixtureKey, "9007199254740991"), nil, 2},
		{"equal to store now", oauthBody(fixtureKey, fmt.Sprintf("%d", baseMs)), ErrPiOpenRouterIneligible, 0},
		{"past", oauthBody(fixtureKey, fmt.Sprintf("%d", baseMs-1)), ErrPiOpenRouterIneligible, 0},
		{"malformed string expiry", oauthBody(fixtureKey, `"soon"`), ErrPiOpenRouterIneligible, 0},
		{"fractional expiry", oauthBody(fixtureKey, fmt.Sprintf("%d.5", futureMs)), ErrPiOpenRouterIneligible, 0},
		{"bool expiry", oauthBody(fixtureKey, "true"), ErrPiOpenRouterIneligible, 0},
		{"empty access", oauthBody(" ", fmt.Sprintf("%d", futureMs)), ErrNotConfigured, 0},
		{"command access", oauthBody("!echo "+fixtureKey, fmt.Sprintf("%d", futureMs)), ErrNotConfigured, 0},
		{"env access", oauthBody("$OPENROUTER_ACCESS", fmt.Sprintf("%d", futureMs)), ErrNotConfigured, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePiAuthFile(t, dir, tc.body)
			before, err := os.ReadFile(filepath.Join(dir, "auth.json"))
			if err != nil {
				t.Fatal(err)
			}
			expected := OpenRouterFingerprint(fixtureKey)
			fp, err := ReadPiOpenRouterFingerprint(dir)
			if err != nil {
				t.Fatalf("fingerprint read: %v", err)
			}
			if errors.Is(tc.wantErr, ErrPiOpenRouterIneligible) && fp != expected {
				t.Fatalf("ineligible identity lost: fingerprint = %q, want %q", fp, expected)
			}
			if errors.Is(tc.wantErr, ErrNotConfigured) && fp != "" {
				t.Fatalf("non-literal access fingerprinted: %q", fp)
			}
			s := testStore(t)
			calls := 0
			s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
					t.Fatal("probe did not use the trimmed literal OAuth access")
				}
				switch r.URL.Path {
				case "/api/v1/key":
					return jsonResponse(http.StatusOK, `{"data":{"usage":2,"usage_daily":0.5,"limit":10,"limit_remaining":8}}`), nil
				case "/api/v1/credits":
					return jsonResponse(http.StatusOK, `{"data":{"total_credits":50,"total_usage":42}}`), nil
				default:
					return jsonResponse(http.StatusNotFound, `{}`), nil
				}
			})
			snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("probe: %v", err)
				}
				if snap.Key == nil || snap.Credits == nil || snap.CreditsRestricted {
					t.Fatalf("unexpected snapshot %+v", snap)
				}
				raw, _ := json.Marshal(snap)
				if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), "refresh-secret") {
					t.Fatalf("snapshot leaks secret material: %s", raw)
				}
			} else {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("probe error = %v, want %v", err, tc.wantErr)
				}
				if errors.Is(tc.wantErr, ErrPiOpenRouterIneligible) && (errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrOpenRouterFingerprintMismatch)) {
					t.Fatalf("ineligible error %v must be distinct from missing/mismatch", err)
				}
				if errors.Is(tc.wantErr, ErrNotConfigured) && errors.Is(err, ErrPiOpenRouterIneligible) {
					t.Fatalf("missing error %v must be distinct from ineligible", err)
				}
				if err != nil && (strings.Contains(err.Error(), fixtureKey) || strings.Contains(err.Error(), "refresh-secret")) {
					t.Fatalf("probe error leaks secret material: %v", err)
				}
			}
			if calls != tc.wantCalls {
				t.Fatalf("upstream calls = %d, want %d", calls, tc.wantCalls)
			}
			after, err := os.ReadFile(filepath.Join(dir, "auth.json"))
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatal("auth.json bytes changed")
			}
		})
	}
}

func TestProbePiOpenRouterUsageOAuthClockAdvance(t *testing.T) {
	base := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	expiryMs := base.UnixMilli() + 60_000
	dir := t.TempDir()
	writePiAuthFile(t, dir, fmt.Sprintf(`{"openrouter":{"type":"oauth","access":"%s","refresh":"refresh-secret","expires":%d}}`, fixtureKey, expiryMs))
	before, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	current := base
	s := testStore(t)
	s.now = func() time.Time { return current }
	calls := 0
	s.openRouterTransport = routerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
			t.Fatal("wrong bearer token")
		}
		if r.URL.Path == "/api/v1/key" {
			return jsonResponse(http.StatusOK, `{"data":{"usage":1}}`), nil
		}
		return jsonResponse(http.StatusOK, `{"data":{"total_credits":10,"total_usage":9}}`), nil
	})
	expected := OpenRouterFingerprint(fixtureKey)
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected); err != nil {
		t.Fatalf("probe before expiry: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls before expiry = %d, want 2", calls)
	}
	// Advance only the store clock across expiry; auth.json is untouched.
	current = time.UnixMilli(expiryMs).UTC()
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected); !errors.Is(err, ErrPiOpenRouterIneligible) {
		t.Fatalf("probe at expiry error = %v, want ErrPiOpenRouterIneligible", err)
	}
	current = base.Add(2 * time.Minute)
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected); !errors.Is(err, ErrPiOpenRouterIneligible) {
		t.Fatalf("probe after expiry error = %v, want ErrPiOpenRouterIneligible", err)
	}
	if calls != 2 {
		t.Fatalf("ineligible probes reached upstream: calls = %d", calls)
	}
	if fp, err := ReadPiOpenRouterFingerprint(dir); err != nil || fp != expected {
		t.Fatalf("identity after expiry = %q, %v; want %q", fp, err, expected)
	}
	current = base
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected); err != nil {
		t.Fatalf("probe with clock moved back before expiry: %v", err)
	}
	if calls != 4 {
		t.Fatalf("calls after clock moved back = %d, want 4", calls)
	}
	after, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("auth.json bytes changed across clock advance")
	}
}

func TestProbePiOpenRouterUsageOAuthNoCommandOrEnvExpansion(t *testing.T) {
	futureMs := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC).UnixMilli() + 60_000
	t.Setenv("OPENROUTER_ACCESS", fixtureKey)
	dir := t.TempDir()
	marker := filepath.Join(dir, "command-ran")
	commandBody, err := json.Marshal(map[string]any{"openrouter": map[string]any{"type": "oauth", "access": "!touch " + marker, "refresh": "refresh-secret", "expires": futureMs}})
	if err != nil {
		t.Fatal(err)
	}
	writePiAuthFile(t, dir, string(commandBody))
	if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" {
		t.Fatalf("command access fingerprint = %q, %v; want empty", got, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command access executed or stat failed unexpectedly: %v", err)
	}
	envBody, err := json.Marshal(map[string]any{"openrouter": map[string]any{"type": "oauth", "access": "$OPENROUTER_ACCESS", "refresh": "refresh-secret", "expires": futureMs}})
	if err != nil {
		t.Fatal(err)
	}
	writePiAuthFile(t, dir, string(envBody))
	if got, err := ReadPiOpenRouterFingerprint(dir); err != nil || got != "" {
		t.Fatalf("env access fingerprint = %q, %v; want empty without expansion", got, err)
	}
	s := testStore(t)
	s.openRouterTransport = routerTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("non-literal OAuth access probed")
		return nil, nil
	})
	if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, OpenRouterFingerprint(fixtureKey)); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("env access probe error = %v, want ErrNotConfigured", err)
	}
}

func TestProbePiOpenRouterUsageOAuthStatusMatrix(t *testing.T) {
	futureMs := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC).UnixMilli() + 60_000
	newDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		writePiAuthFile(t, dir, fmt.Sprintf(`{"openrouter":{"type":"oauth","access":"%s","refresh":"refresh-secret","expires":%d}}`, fixtureKey, futureMs))
		return dir
	}
	transportFor := func(keyStatus, creditsStatus int, calls *int) routerTransport {
		return routerTransport(func(r *http.Request) (*http.Response, error) {
			*calls++
			if r.Header.Get("Authorization") != "Bearer "+fixtureKey {
				t.Fatal("wrong bearer token")
			}
			switch r.URL.Path {
			case "/api/v1/key":
				if keyStatus == http.StatusOK {
					return jsonResponse(keyStatus, `{"data":{"usage":3,"usage_daily":0.25,"limit":null,"limit_remaining":null}}`), nil
				}
				return jsonResponse(keyStatus, `{"error":"rejected`+fixtureKey+`"}`), nil
			case "/api/v1/credits":
				if creditsStatus == http.StatusOK {
					return jsonResponse(creditsStatus, `{"data":{"total_credits":20,"total_usage":17}}`), nil
				}
				return jsonResponse(creditsStatus, `{"error":"restricted`+fixtureKey+`"}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{}`), nil
			}
		})
	}
	expected := OpenRouterFingerprint(fixtureKey)
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run("key rejected "+http.StatusText(code), func(t *testing.T) {
			dir := newDir(t)
			s := testStore(t)
			calls := 0
			s.openRouterTransport = transportFor(code, http.StatusOK, &calls)
			snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
			if !errors.Is(err, ErrOpenRouterKeyRejected) || errors.Is(err, ErrPiOpenRouterIneligible) {
				t.Fatalf("key %d error = %v, want distinct rejection", code, err)
			}
			if snap.KeyStatus != code || calls != 1 {
				t.Fatalf("key %d snap=%+v calls=%d, want credits skipped", code, snap, calls)
			}
			if strings.Contains(err.Error(), fixtureKey) {
				t.Fatalf("rejection error leaks access: %v", err)
			}
		})
	}
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run("credits restricted "+http.StatusText(code), func(t *testing.T) {
			dir := newDir(t)
			s := testStore(t)
			calls := 0
			s.openRouterTransport = transportFor(http.StatusOK, code, &calls)
			snap, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected)
			if err != nil {
				t.Fatalf("credits %d must not fail a valid OAuth probe: %v", code, err)
			}
			if !snap.CreditsRestricted || snap.Credits != nil || snap.CreditsStatus != code || calls != 2 {
				t.Fatalf("credits %d snap=%+v calls=%d", code, snap, calls)
			}
			raw, _ := json.Marshal(snap)
			if strings.Contains(string(raw), fixtureKey) || strings.Contains(string(raw), "refresh-secret") {
				t.Fatal("restricted snapshot leaks secret material")
			}
		})
	}
}
