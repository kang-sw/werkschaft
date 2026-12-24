package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

func TestVoiceCapabilitiesOrderNativeAndOpenRouterSharedKeyRules(t *testing.T) {
	var lastAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret(voiceFixtureORKey)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderGroq, APIKey: wscred.NewSecret(voiceFixtureGroqKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{
		wscred.ProviderOpenRouter: srv.URL,
		wscred.ProviderGroq:       srv.URL,
	}

	getCaps := func() voiceCapabilitiesResponse {
		t.Helper()
		req := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
		req.AddCookie(authCookie(t, d))
		w := authServe(d, req)
		if w.Code != http.StatusOK {
			t.Fatalf("capabilities status = %d (%s)", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), voiceFixtureORKey) || strings.Contains(w.Body.String(), voiceFixtureORVoiceKey) {
			t.Fatalf("capabilities leaked secret: %s", w.Body.String())
		}
		var resp voiceCapabilitiesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	findBackend := func(resp voiceCapabilitiesResponse, id string) (VoiceBackendCapability, bool) {
		for _, b := range resp.Backends {
			if b.ID == id {
				return b, true
			}
		}
		return VoiceBackendCapability{}, false
	}
	transcribeOR := func() *httptest.ResponseRecorder {
		t.Helper()
		lastAuth = ""
		req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "openrouter"}, "a.webm", "audio/webm", []byte("WEBM"))
		req.AddCookie(authCookie(t, d))
		return authServe(d, req)
	}

	// 1) Fresh default: effective order is ["native"], default shared fallback is ON,
	//    so OpenRouter is available via the top OpenRouter LLM key when no dedicated key exists.
	d.voiceConfig = func() voiceSettings { return voiceSettings{} }
	resp := getCaps()
	if len(resp.Order) != 1 || resp.Order[0] != "native" {
		t.Fatalf("default order = %v, want [native]", resp.Order)
	}
	if resp.Selected != nil {
		t.Fatalf("default selected = %+v, want nil", resp.Selected)
	}
	if !resp.OpenRouterSharedKey {
		t.Fatalf("default openrouter_shared_key = false, want true")
	}
	nat, ok := findBackend(resp, "native")
	if !ok || nat.Kind != "native" || nat.Available {
		t.Fatalf("native backend = %+v (ok=%v)", nat, ok)
	}
	orCap, ok := findBackend(resp, "openrouter")
	if !ok || !orCap.Available || orCap.Reason != "" {
		t.Fatalf("openrouter with top key and default fallback = %+v, want available", orCap)
	}
	w := transcribeOR()
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORKey {
		t.Fatalf("transcribe openrouter with top key and default fallback = %d auth=%q body=%s", w.Code, lastAuth, w.Body.String())
	}

	// 2) Legacy migration: unset order + unset shared toggle + voice_backend=openrouter
	//    keeps working by reusing top OpenRouter key.
	d.voiceConfig = func() voiceSettings { return voiceSettings{Backend: "openrouter"} }
	resp = getCaps()
	if len(resp.Order) != 1 || resp.Order[0] != "openrouter" {
		t.Fatalf("legacy order = %v, want [openrouter]", resp.Order)
	}
	if !resp.OpenRouterSharedKey {
		t.Fatalf("legacy openrouter_shared_key = false, want true")
	}
	if orCap, _ = findBackend(resp, "openrouter"); !orCap.Available {
		t.Fatalf("legacy openrouter = %+v, want available", orCap)
	}
	if resp.Selected == nil || resp.Selected.Backend != "openrouter" {
		t.Fatalf("legacy selected = %+v, want openrouter", resp.Selected)
	}
	w = transcribeOR()
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORKey {
		t.Fatalf("legacy openrouter transcribe = %d auth=%q body=%s", w.Code, lastAuth, w.Body.String())
	}

	// 3) Explicit shared=false NEVER falls through to legacy voice_backend=openrouter.
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{Backend: "openrouter", OpenRouterSharedKey: false, OpenRouterSharedSet: true}
	}
	resp = getCaps()
	if resp.OpenRouterSharedKey {
		t.Fatalf("explicit false openrouter_shared_key = true, want false")
	}
	if orCap, _ = findBackend(resp, "openrouter"); orCap.Available {
		t.Fatalf("explicit false openrouter = %+v, want unavailable", orCap)
	}
	if resp.Selected != nil {
		t.Fatalf("explicit false selected = %+v, want nil", resp.Selected)
	}
	w = transcribeOR()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"backend_unconfigured"`) {
		t.Fatalf("explicit false transcribe = %d %s", w.Code, w.Body.String())
	}

	// 4) Stored order with shared toggle ON + top key enables openrouter and skips native for selected.
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{
			BackendOrder:        "native openrouter groq native",
			OpenRouterSharedKey: true,
			OpenRouterSharedSet: true,
		}
	}
	resp = getCaps()
	wantOrder := []string{"native", "openrouter", "groq"}
	if strings.Join(resp.Order, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("deduped order = %v, want %v", resp.Order, wantOrder)
	}
	if resp.Selected == nil || resp.Selected.Backend != "openrouter" || resp.Selected.Model != "openai/gpt-4o-transcribe" {
		t.Fatalf("order selected = %+v, want openrouter/openai/gpt-4o-transcribe", resp.Selected)
	}
	w = transcribeOR()
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORKey {
		t.Fatalf("shared ON transcribe = %d auth=%q", w.Code, lastAuth)
	}

	// 5) Dedicated openrouter_voice key enables openrouter when shared toggle is OFF
	//    and transcribe uses the dedicated key, never the top key.
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouterVoice, APIKey: wscred.NewSecret(voiceFixtureORVoiceKey)}); err != nil {
		t.Fatal(err)
	}
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{
			BackendOrder:        "native groq openrouter",
			OpenRouterSharedKey: false,
			OpenRouterSharedSet: true,
		}
	}
	resp = getCaps()
	if orCap, _ = findBackend(resp, "openrouter"); !orCap.Available {
		t.Fatalf("dedicated key openrouter = %+v, want available", orCap)
	}
	if resp.Selected == nil || resp.Selected.Backend != "groq" {
		t.Fatalf("order [native groq openrouter] selected = %+v, want groq", resp.Selected)
	}
	w = transcribeOR()
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORVoiceKey {
		t.Fatalf("dedicated key transcribe = %d auth=%q, want dedicated key", w.Code, lastAuth)
	}

	// 6) Dedicated openrouter_voice key always wins over the top key when shared fallback is ON or unset.
	for _, tc := range []struct {
		name string
		cfg  voiceSettings
	}{
		{"shared ON", voiceSettings{BackendOrder: "openrouter", OpenRouterSharedKey: true, OpenRouterSharedSet: true}},
		{"shared unset default", voiceSettings{BackendOrder: "openrouter"}},
	} {
		d.voiceConfig = func() voiceSettings { return tc.cfg }
		w = transcribeOR()
		if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORVoiceKey {
			t.Fatalf("%s with both keys transcribe = %d auth=%q, want dedicated key", tc.name, w.Code, lastAuth)
		}
	}

	// 7) Native backend rejected by POST /api/voice/transcribe (client-only).
	reqNative := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "native"}, "a.webm", "audio/webm", []byte("WEBM"))
	reqNative.AddCookie(authCookie(t, d))
	wNative := authServe(d, reqNative)
	if wNative.Code != http.StatusBadRequest || !strings.Contains(wNative.Body.String(), `"unknown_backend"`) {
		t.Fatalf("transcribe native = %d %s", wNative.Code, wNative.Body.String())
	}
}

func TestVoicePTTDuckVolumePercent(t *testing.T) {
	if got := (voiceSettings{}).effectivePTTDuckVolumePercent(); got != 15 {
		t.Fatalf("zero-valued settings default = %d, want 15", got)
	}
	for _, tc := range []struct {
		raw  string
		want int
		set  bool
	}{
		{"absent", 15, false}, {"", 15, false}, {"bad", 15, false}, {"0", 0, true}, {"1", 1, true}, {"55", 55, true},
		{"99", 99, true}, {"100", 100, true}, {"-1", 0, true}, {"101", 100, true}, {" 25 ", 25, true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			d := authFixture(t)
			home := t.TempDir()
			opts := wsconfig.Options{ConfigHome: home}
			// Exercise the actual global file reader, including invalid and absent values.
			if err := os.MkdirAll(home, 0755); err != nil {
				t.Fatal(err)
			}
			overrides := map[string]string{}
			if tc.raw != "absent" {
				overrides[VoicePTTDuckVolumePercentKey] = tc.raw
			}
			cfg := map[string]any{"overrides": overrides}
			raw, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(home, "config.json")
			if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
				t.Fatal(err)
			}
			wsconfig.InvalidatePath(cfgPath)
			d.config = &ConfigBackend{Options: opts}
			settings := d.readVoiceSettings()
			if settings.PTTDuckVolumePercentSet != tc.set {
				t.Fatalf("presence = %v", settings.PTTDuckVolumePercentSet)
			}
			w := httptest.NewRecorder()
			d.handleVoiceCapabilities(w, httptest.NewRequest(http.MethodGet, voicePrefix+"capabilities", nil))
			var body map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			value, ok := body["ptt_duck_volume_percent"]
			if !ok {
				t.Fatal("duck volume missing from JSON")
			}
			var got int
			if err := json.Unmarshal(value, &got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// GET /api/voice/capabilities always carries the effective silence-chunking
// settings read from the global config file: defaults when unset or
// unparsable, an explicit false honored, and the threshold clamped to the
// manifest bounds.
func TestVoiceCapabilitiesSilenceChunkingSettings(t *testing.T) {
	d := authFixture(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	d.config = &ConfigBackend{Options: opts}
	d.credentials = wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	path := globalFile(t, opts)

	for _, tc := range []struct {
		name      string
		overrides map[string]string
		chunking  bool
		threshold int
	}{
		{name: "unset defaults", chunking: true, threshold: 500},
		{name: "explicit false and custom threshold",
			overrides: map[string]string{VoiceSilenceChunkingKey: "false", VoiceSilenceThresholdMsKey: "750"},
			chunking:  false, threshold: 750},
		{name: "explicit true",
			overrides: map[string]string{VoiceSilenceChunkingKey: "true"},
			chunking:  true, threshold: 500},
		{name: "below minimum clamps",
			overrides: map[string]string{VoiceSilenceThresholdMsKey: "50"},
			chunking:  true, threshold: 200},
		{name: "above maximum clamps",
			overrides: map[string]string{VoiceSilenceThresholdMsKey: "9000"},
			chunking:  true, threshold: 3000},
		{name: "invalid strings fall back to defaults",
			overrides: map[string]string{VoiceSilenceChunkingKey: "maybe", VoiceSilenceThresholdMsKey: "soon"},
			chunking:  true, threshold: 500},
		{name: "non-positive threshold falls back to default",
			overrides: map[string]string{VoiceSilenceThresholdMsKey: "-5"},
			chunking:  true, threshold: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": tc.overrides})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			wsconfig.InvalidatePath(path)
			req := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
			req.AddCookie(authCookie(t, d))
			w := authServe(d, req)
			if w.Code != http.StatusOK {
				t.Fatalf("capabilities status = %d (%s)", w.Code, w.Body.String())
			}
			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if got, ok := resp["silence_chunking"].(bool); !ok || got != tc.chunking {
				t.Fatalf("silence_chunking = %#v, want %v (%s)", resp["silence_chunking"], tc.chunking, w.Body.String())
			}
			if got, ok := resp["silence_threshold_ms"].(float64); !ok || int(got) != tc.threshold {
				t.Fatalf("silence_threshold_ms = %#v, want %d (%s)", resp["silence_threshold_ms"], tc.threshold, w.Body.String())
			}
		})
	}

	// Rejected requests still carry the defaults, so a client never reads an
	// absent setting as an explicit false.
	bad := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
	bad.AddCookie(authCookie(t, d))
	bad.Header.Set("Origin", "https://evil.example")
	w := authServe(d, bad)
	var empty voiceCapabilitiesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &empty); err != nil || w.Code != http.StatusForbidden ||
		!empty.SilenceChunking || empty.SilenceThresholdMs != 500 || empty.PTTDuckVolumePercent != 15 {
		t.Fatalf("rejected capabilities = %d %+v (%v)", w.Code, empty, err)
	}
}
