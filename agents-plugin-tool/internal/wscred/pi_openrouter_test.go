package wscred

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
		{"oauth", `{"openrouter":{"type":"oauth","access":"access-secret","refresh":"refresh-secret","expires":1}}`},
		{"oauth with key field", `{"openrouter":{"type":"oauth","key":"` + fixtureKey + `"}}`},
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
		{"oauth", `{"openrouter":{"type":"oauth","access":"` + fixtureKey + `","refresh":"r","expires":1}}`, ErrNotConfigured},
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
			if _, err := s.ProbePiOpenRouterUsage(context.Background(), dir, expected); !errors.Is(err, tc.wantErr) {
				t.Fatalf("probe error = %v, want %v", err, tc.wantErr)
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
	for _, tc := range []struct {
		name          string
		body          string
		wantProviders []PiSlotProvider
	}{
		{
			name: "oauth",
			body: `{"openrouter":{"type":"oauth","access":"access-secret","refresh":"refresh-secret"},"openai":{"type":"api_key","key":"` + fixtureKey2 + `"}}`,
			wantProviders: []PiSlotProvider{
				{ID: "openai", Type: "api_key"},
				{ID: "openrouter", Type: "oauth"},
			},
		},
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
