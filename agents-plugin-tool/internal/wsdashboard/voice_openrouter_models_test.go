package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// voiceORTransport stands in for the HTTP client so tests never reach the live
// OpenRouter API.
type voiceORTransport struct {
	fn func(*http.Request) (*http.Response, error)
}

func (t voiceORTransport) RoundTrip(r *http.Request) (*http.Response, error) { return t.fn(r) }

func voiceORModelsFixture(t *testing.T, handler http.HandlerFunc) (*Daemon, *atomic.Int32, *string) {
	t.Helper()
	var hits atomic.Int32
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotQuery = r.URL.Path + "?" + r.URL.RawQuery
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	d := authFixture(t)
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenRouter: srv.URL + "/api/v1/"}
	return d, &hits, &gotQuery
}

func getVoiceORModels(t *testing.T, d *Daemon) voiceOpenRouterModelsResponse {
	t.Helper()
	req := authRequest(http.MethodGet, voicePrefix+voiceOpenRouterModelsAction, "")
	req.AddCookie(authCookie(t, d))
	w := authServe(d, req)
	if w.Code != http.StatusOK {
		t.Fatalf("models status = %d body=%s", w.Code, w.Body.String())
	}
	var resp voiceOpenRouterModelsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("models body: %v (%s)", err, w.Body.String())
	}
	return resp
}

const voiceORLiveBody = `{"data":[
 {"id":"zeta/other-stt","name":"Zeta STT","pricing":{"prompt":"0","request":"0.0002"}},
 {"id":"elevenlabs/scribe-v2","name":"ElevenLabs Scribe v2","pricing":{"prompt":"0.0000611111111111","completion":"0"},"supported_parameters":["diarize","language"]},
 {"id":"openai/gpt-4o-transcribe","name":"GPT-4o Transcribe","pricing":{"prompt":"0.0000025","completion":"0.00001"}},
 {"id":"acme/param-diarizer","name":"Acme","supported_parameters":["diarization"]},
 {"id":"acme/desc-diarizer","name":"Acme D","description":"Returns a transcript with timestamps and speaker diarization."},
 {"id":"openai/gpt-4o-transcribe"},
 {"id":"bad id with spaces"}
]}`

func TestVoiceOpenRouterModelsLiveCachesAndMergesDiarize(t *testing.T) {
	d, hits, query := voiceORModelsFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, voiceORLiveBody)
	})
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	d.voiceORModels.now = func() time.Time { return now }

	resp := getVoiceORModels(t, d)
	if resp.Source != "live" || resp.DefaultModel != "openai/gpt-4o-transcribe" {
		t.Fatalf("resp = %+v", resp)
	}
	if want := "/api/v1/models?output_modalities=transcription"; *query != want {
		t.Fatalf("upstream request = %q, want %q", *query, want)
	}
	ids := make([]string, len(resp.Models))
	byID := map[string]VoiceOpenRouterModel{}
	for i, m := range resp.Models {
		ids[i] = m.ID
		byID[m.ID] = m
	}
	// Curated presets present in the live list come first in preset order,
	// then the rest by ID; duplicates and malformed IDs are dropped.
	want := "openai/gpt-4o-transcribe,elevenlabs/scribe-v2,acme/desc-diarizer,acme/param-diarizer,zeta/other-stt"
	if strings.Join(ids, ",") != want {
		t.Fatalf("ids = %v, want %s", ids, want)
	}
	if m := byID["elevenlabs/scribe-v2"]; !m.Diarize || !m.Recommended || m.Name != "ElevenLabs Scribe v2" || m.Pricing != "$0.22/hr" {
		t.Fatalf("scribe = %+v", m)
	}
	if m := byID["openai/gpt-4o-transcribe"]; m.Diarize || m.Pricing != "in $2.5 · out $10 /1M" {
		t.Fatalf("gpt-4o-transcribe = %+v", m)
	}
	if m := byID["acme/param-diarizer"]; !m.Diarize || m.Recommended {
		t.Fatalf("metadata diarize = %+v", m)
	}
	// The live catalog leaves supported_parameters empty and names diarization
	// only in the description, so the description must drive the badge too.
	if m := byID["acme/desc-diarizer"]; !m.Diarize || m.Recommended {
		t.Fatalf("description diarize = %+v", m)
	}
	if m := byID["zeta/other-stt"]; m.Pricing != "$0.0002/req" {
		t.Fatalf("zero prices must be skipped: %+v", m)
	}

	// Second call within the TTL is served from memory.
	now = now.Add(voiceORModelsTTL - time.Second)
	if again := getVoiceORModels(t, d); again.Source != "live" || hits.Load() != 1 {
		t.Fatalf("cached call source=%s hits=%d", again.Source, hits.Load())
	}
	now = now.Add(2 * time.Second)
	getVoiceORModels(t, d)
	if hits.Load() != 2 {
		t.Fatalf("hits after TTL = %d, want 2", hits.Load())
	}
}

func TestSummarizeVoiceOpenRouterPricingCompactUnits(t *testing.T) {
	cases := []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"prompt": "0.0000611111111111", "completion": "0"}, "$0.22/hr"},
		{map[string]any{"prompt": "0.0000716666666667", "completion": "0"}, "$0.258/hr"},
		{map[string]any{"prompt": "0.0001", "completion": "0"}, "$0.36/hr"},
		{map[string]any{"prompt": "0.0000025", "completion": "0.00001"}, "in $2.5 · out $10 /1M"},
		{map[string]any{"prompt": "0", "completion": "0"}, ""},
		{map[string]any{"prompt": "0.0001", "completion": "0", "request": "0", "image": "0", "web_search": "0", "internal_reasoning": "0"}, "$0.36/hr"},
		{map[string]any{"prompt": "0.0001", "image": "0.005"}, "in $100 · image $5000 /1M"},
		{map[string]any{"prompt": "Inf"}, ""},
		{map[string]any{"prompt": "NaN", "completion": "+Inf"}, ""},
		{map[string]any{"prompt": 0.0001}, "$0.36/hr"},
		{map[string]any{"audio": "0.0000025"}, "audio $2.5 /1M"},
		// Mixed units: each part carries its own.
		{map[string]any{"prompt": "0.0000025", "completion": "0.00001", "request": "0.005"}, "in $2.5/1M · out $10/1M · $0.005/req"},
		{map[string]any{"prompt": "0.0000025", "request": "0.005"}, "in $2.5/1M · $0.005/req"},
		{map[string]any{"request": "0.005"}, "$0.005/req"},
		// A sole prompt price is per second of audio, shown per hour; with a
		// request price it is a per-token price like any other.
		{map[string]any{"prompt": "0.0001"}, "$0.36/hr"},
	}
	for _, c := range cases {
		if got := summarizeVoiceOpenRouterPricing(c.in); got != c.want {
			t.Errorf("%v = %q, want %q", c.in, got, c.want)
		}
	}
}

// The flex-shrink bug (rows collapsing below their content inside the
// scrolling list) must not regress silently.
func TestVoiceModelPickerCSSLayoutContract(t *testing.T) {
	raw, err := os.ReadFile("assets/dashboard-settings-voice.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	block := func(sel string) string {
		i := strings.Index(css, "\n"+sel+" {")
		if i < 0 {
			t.Fatalf("selector %s not found", sel)
		}
		j := strings.Index(css[i:], "}")
		return css[i : i+j]
	}
	for _, sel := range []string{".vmodel-row", ".vmodel-group"} {
		if b := block(sel); !strings.Contains(b, "flex: none") && !strings.Contains(b, "flex-shrink: 0") {
			t.Errorf("%s must not shrink: %s", sel, b)
		}
	}
	if b := block(".vmodel-price"); !strings.Contains(b, "white-space: nowrap") {
		t.Errorf(".vmodel-price must stay nowrap: %s", b)
	}
}

func TestVoiceOpenRouterModelsFallbackOnUpstreamFailure(t *testing.T) {
	status := http.StatusInternalServerError
	body := `{"error":"boom"}`
	d, hits, _ := voiceORModelsFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	d.voiceORModels.now = func() time.Time { return now }

	check := func(label string) {
		t.Helper()
		resp := getVoiceORModels(t, d)
		if resp.Source != "fallback" || resp.DefaultModel != "openai/gpt-4o-transcribe" || len(resp.Models) != len(voiceOpenRouterPresets()) {
			t.Fatalf("%s: resp = %+v", label, resp)
		}
		for _, m := range resp.Models {
			if !m.Recommended {
				t.Fatalf("%s: preset %s not recommended", label, m.ID)
			}
			if m.Diarize != voiceOpenRouterDiarizeSlugs[m.ID] {
				t.Fatalf("%s: preset %s diarize=%v", label, m.ID, m.Diarize)
			}
		}
	}
	check("http 500")
	check("cached fallback")
	if hits.Load() != 1 {
		t.Fatalf("fallback must be cached briefly, hits = %d", hits.Load())
	}

	// After the short fallback TTL a recovered upstream goes live again.
	status, body = http.StatusOK, voiceORLiveBody
	now = now.Add(voiceORModelsFallbackTTL + time.Second)
	if resp := getVoiceORModels(t, d); resp.Source != "live" {
		t.Fatalf("recovered source = %s", resp.Source)
	}

	// Malformed and empty payloads fall back too.
	for _, bad := range []string{`not json`, `{"data":[]}`} {
		d2, _, _ := voiceORModelsFixture(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, bad)
		})
		if resp := getVoiceORModels(t, d2); resp.Source != "fallback" {
			t.Fatalf("payload %q source = %s", bad, resp.Source)
		}
	}
}

func TestVoiceOpenRouterModelsFallbackOnTransportError(t *testing.T) {
	d := authFixture(t)
	d.voiceHTTPClient = &http.Client{Transport: voiceORTransport{fn: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "openrouter.ai" || r.URL.Path != "/api/v1/models" || r.URL.Query().Get("output_modalities") != "transcription" {
			t.Errorf("unexpected default upstream URL %s", r.URL)
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("catalog fetch must not send credentials")
		}
		return nil, errors.New("simulated timeout")
	}}}
	if resp := getVoiceORModels(t, d); resp.Source != "fallback" || len(resp.Models) == 0 {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestVoiceOpenRouterModelsBoundary(t *testing.T) {
	d, hits, _ := voiceORModelsFixture(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, voiceORLiveBody)
	})
	d.lan = true
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := viewer{peer: "192.0.2.8:8888", host: "dashboard.example", cookie: lanToken}
	if w := serve(d, lan, http.MethodGet, voicePrefix+voiceOpenRouterModelsAction, ""); w.Code != http.StatusNotFound {
		t.Fatalf("LAN peer = %d, want 404", w.Code)
	}
	bad := authRequest(http.MethodGet, voicePrefix+voiceOpenRouterModelsAction, "")
	bad.AddCookie(authCookie(t, d))
	bad.Header.Set("Origin", "https://evil.example")
	if w := authServe(d, bad); w.Code != http.StatusForbidden {
		t.Fatalf("bad origin = %d, want 403", w.Code)
	}
	post := authRequest(http.MethodPost, voicePrefix+voiceOpenRouterModelsAction, "")
	post.AddCookie(authCookie(t, d))
	post.Header.Set("Origin", "http://127.0.0.1:43210")
	if w := authServe(d, post); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d, want 405", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatalf("rejected requests reached upstream %d times", hits.Load())
	}
}

func TestVoiceModelForBackendPrecedence(t *testing.T) {
	cases := []struct {
		name     string
		settings voiceSettings
		backend  string
		want     string
	}{
		{"openrouter key wins over legacy", voiceSettings{Backend: "openrouter", Model: "legacy/slug", OpenRouterModel: "deepgram/nova-3"}, "openrouter", "deepgram/nova-3"},
		{"openrouter key without legacy backend", voiceSettings{BackendOrder: "native openrouter", OpenRouterModel: "elevenlabs/scribe-v2"}, "openrouter", "elevenlabs/scribe-v2"},
		{"legacy applies when legacy backend is openrouter", voiceSettings{Backend: "openrouter", Model: "openai/whisper-1"}, "openrouter", "openai/whisper-1"},
		{"legacy empty falls through to default", voiceSettings{Backend: "openrouter"}, "openrouter", ""},
		{"groq legacy model never leaks into openrouter", voiceSettings{Backend: "groq", Model: "whisper-large-v3-turbo"}, "openrouter", ""},
		{"openrouter key never leaks into groq", voiceSettings{Backend: "groq", Model: "whisper-large-v3", OpenRouterModel: "deepgram/nova-3"}, "groq", "whisper-large-v3"},
		{"openrouter key never leaks into openai", voiceSettings{OpenRouterModel: "deepgram/nova-3"}, "openai_api", ""},
	}
	for _, tc := range cases {
		if got := tc.settings.modelForBackend(tc.backend); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestVoiceCapabilitiesOpenRouterModelsAndSelection(t *testing.T) {
	d := authFixture(t)
	store := wscred.NewStore(t.TempDir() + "/auth/" + wscred.FileName)
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouterVoice, APIKey: wscred.NewSecret(voiceFixtureORVoiceKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	get := func(s voiceSettings) voiceCapabilitiesResponse {
		t.Helper()
		d.voiceConfig = func() voiceSettings { return s }
		req := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
		req.AddCookie(authCookie(t, d))
		w := authServe(d, req)
		var resp voiceCapabilitiesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := get(voiceSettings{BackendOrder: "openrouter"})
	if resp.Selected == nil || resp.Selected.Model != "openai/gpt-4o-transcribe" {
		t.Fatalf("default selected = %+v", resp.Selected)
	}
	var or VoiceBackendCapability
	for _, b := range resp.Backends {
		if b.ID == "openrouter" {
			or = b
		}
	}
	flags := map[string]bool{}
	for _, m := range or.Models {
		flags[m.ID] = m.Diarize
	}
	for id, want := range map[string]bool{
		"openai/gpt-4o-transcribe": false, "elevenlabs/scribe-v2": true, "deepgram/nova-3": true,
		"openai/gpt-4o-transcribe-diarize": true, "openai/whisper-large-v3-turbo": false,
		"openai/whisper-large-v3": false, "openai/whisper-1": false,
	} {
		if got, ok := flags[id]; !ok || got != want {
			t.Errorf("openrouter model %s present=%v diarize=%v, want %v", id, ok, got, want)
		}
	}

	resp = get(voiceSettings{BackendOrder: "openrouter", OpenRouterModel: "deepgram/nova-3"})
	if resp.Selected == nil || resp.Selected.Model != "deepgram/nova-3" {
		t.Fatalf("configured selected = %+v", resp.Selected)
	}
	// The legacy backend's client-sent model follows the dedicated key.
	resp = get(voiceSettings{Backend: "openrouter", Model: "openai/whisper-1", OpenRouterModel: "deepgram/nova-3"})
	if resp.LegacyModel != "deepgram/nova-3" {
		t.Fatalf("legacy model = %q, want dedicated key", resp.LegacyModel)
	}
}

func TestVoiceTranscribeOpenRouterModelPrecedence(t *testing.T) {
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(part)
			if part.FormName() == "model" {
				gotModel = string(data)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	store := wscred.NewStore(t.TempDir() + "/auth/" + wscred.FileName)
	for _, c := range []wscred.Change{
		{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouterVoice, APIKey: wscred.NewSecret(voiceFixtureORVoiceKey)},
		{Op: wscred.OpSet, Provider: wscred.ProviderGroq, APIKey: wscred.NewSecret(voiceFixtureGroqKey)},
	} {
		if _, err := store.Apply(c); err != nil {
			t.Fatal(err)
		}
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenRouter: srv.URL, wscred.ProviderGroq: srv.URL}

	cases := []struct {
		name     string
		settings voiceSettings
		fields   map[string]string
		want     string
	}{
		{"default upgraded to gpt-4o-transcribe", voiceSettings{}, map[string]string{"backend": "openrouter"}, "openai/gpt-4o-transcribe"},
		{"dedicated key", voiceSettings{OpenRouterModel: "elevenlabs/scribe-v2"}, map[string]string{"backend": "openrouter"}, "elevenlabs/scribe-v2"},
		{"dedicated key beats legacy", voiceSettings{Backend: "openrouter", Model: "openai/whisper-1", OpenRouterModel: "deepgram/nova-3"}, map[string]string{"backend": "openrouter"}, "deepgram/nova-3"},
		{"legacy model still honored", voiceSettings{Backend: "openrouter", Model: "openai/whisper-1"}, map[string]string{"backend": "openrouter"}, "openai/whisper-1"},
		{"groq legacy model stays off openrouter", voiceSettings{Backend: "groq", Model: "whisper-large-v3"}, map[string]string{"backend": "openrouter"}, "openai/gpt-4o-transcribe"},
		{"groq keeps its own legacy model", voiceSettings{Backend: "groq", Model: "whisper-large-v3", OpenRouterModel: "deepgram/nova-3"}, map[string]string{"backend": "groq"}, "whisper-large-v3"},
		{"groq default untouched", voiceSettings{OpenRouterModel: "deepgram/nova-3"}, map[string]string{"backend": "groq"}, "whisper-large-v3-turbo"},
		{"explicit request model wins", voiceSettings{OpenRouterModel: "deepgram/nova-3"}, map[string]string{"backend": "openrouter", "model": "openai/whisper-1"}, "openai/whisper-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.settings.OpenRouterSharedSet = true
			d.voiceConfig = func() voiceSettings { return tc.settings }
			gotModel = ""
			req := voiceMultipartRequest(t, voicePrefix+"transcribe", tc.fields, "a.webm", "audio/webm", []byte("RIFF"))
			req.AddCookie(authCookie(t, d))
			if w := authServe(d, req); w.Code != http.StatusOK || gotModel != tc.want {
				t.Fatalf("status=%d upstream model=%q, want %q (%s)", w.Code, gotModel, tc.want, w.Body.String())
			}
		})
	}
}

func TestVoiceOpenRouterMergeKeepsPresetsUnderEntryCap(t *testing.T) {
	var live []VoiceOpenRouterModel
	for i := 0; i < voiceORModelsMaxEntries+100; i++ {
		live = append(live, VoiceOpenRouterModel{ID: fmt.Sprintf("a/m%04d", i)})
	}
	// Presets arrive after hundreds of unrelated models; a pre-merge cap would
	// have truncated them away.
	for _, p := range voiceOpenRouterPresets() {
		live = append(live, VoiceOpenRouterModel{ID: p.ID})
	}
	merged := mergeVoiceOpenRouterModels(live)
	if len(merged) != voiceORModelsMaxEntries {
		t.Fatalf("len = %d, want cap %d", len(merged), voiceORModelsMaxEntries)
	}
	for i, p := range voiceOpenRouterPresets() {
		if merged[i].ID != p.ID || !merged[i].Recommended {
			t.Fatalf("merged[%d] = %+v, want preset %s", i, merged[i], p.ID)
		}
	}
	if merged[len(voiceOpenRouterPresets())].ID != "a/m0000" {
		t.Fatalf("tail must start with the lowest non-preset ID, got %s", merged[len(voiceOpenRouterPresets())].ID)
	}

	// The parser itself no longer truncates before the merge sees the list.
	var sb strings.Builder
	sb.WriteString(`{"data":[`)
	for i := 0; i < voiceORModelsMaxEntries+5; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"id":"b/m%04d"}`, i)
	}
	sb.WriteString(`]}`)
	parsed, err := parseVoiceOpenRouterModels([]byte(sb.String()))
	if err != nil || len(parsed) != voiceORModelsMaxEntries+5 {
		t.Fatalf("parsed %d models, err=%v", len(parsed), err)
	}
}

func TestVoiceOpenRouterCancelledRequestDoesNotPoisonCache(t *testing.T) {
	d, hits, _ := voiceORModelsFixture(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, voiceORLiveBody)
	})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if resp := d.voiceOpenRouterCatalog(cancelled); resp.Source != "fallback" || len(resp.Models) == 0 {
		t.Fatalf("cancelled caller should still get the fallback body: %+v", resp)
	}
	if !d.voiceORModels.expires.IsZero() {
		t.Fatalf("cancelled request wrote a cache entry expiring %s", d.voiceORModels.expires)
	}
	// The next caller must reach upstream instead of being served the stale fallback.
	if resp := d.voiceOpenRouterCatalog(context.Background()); resp.Source != "live" {
		t.Fatalf("follow-up source = %s, want live (hits=%d)", resp.Source, hits.Load())
	}
}
