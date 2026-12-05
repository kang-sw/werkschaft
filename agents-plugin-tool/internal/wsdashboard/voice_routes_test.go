package wsdashboard

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

const (
	voiceFixtureOpenAIKey  = "sk-proj-fixture-voice-1111"
	voiceFixtureGroqKey    = "gsk_fixture_voice_key_2222"
	voiceFixtureORKey      = "sk-or-v1-fixture-top-3333"
	voiceFixtureORVoiceKey = "sk-or-v1-fixture-voice-4444"
)

func voiceMultipartRequest(t *testing.T, urlPath string, fields map[string]string, filename, contentType string, audio []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if audio != nil {
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", `form-data; name="audio"; filename="`+filename+`"`)
		if contentType != "" {
			hdr.Set("Content-Type", contentType)
		}
		fw, err := mw.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(audio); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost:43210"+urlPath, &buf)
	req.RemoteAddr = "127.0.0.1:41234"
	req.Host = "localhost:43210"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", "http://localhost:43210")
	return req
}

func TestVoiceBoundaryAndEmptyCapabilities(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenAIAPI, APIKey: wscred.NewSecret(voiceFixtureOpenAIKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{Backend: "openai_api"}
	}

	localPeer := authRequest(http.MethodGet, "/", "").RemoteAddr
	lanPeer := net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "8888")

	// Non-loopback peer or Host on GET /api/voice/capabilities must be rejected
	// by the shared guard and return an empty capability payload.
	for _, v := range []viewer{
		{peer: lanPeer, host: "dashboard.example", cookie: lanToken},
		{peer: lanPeer, host: "localhost:43210", cookie: lanToken},
		{peer: localPeer, host: "dashboard.example", cookie: lanToken},
	} {
		w := serve(d, v, http.MethodGet, voicePrefix+"capabilities", "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("LAN voice capabilities status = %d, want 404 (%s)", w.Code, w.Body.String())
		}
		var resp voiceCapabilitiesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("LAN capabilities body not JSON: %v (%s)", err, w.Body.String())
		}
		if len(resp.Backends) != 0 || resp.Selected != nil {
			t.Fatalf("LAN capabilities not empty: %+v", resp)
		}
	}

	// Bad Origin on capabilities must be rejected with empty capabilities.
	badOrigin := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
	badOrigin.AddCookie(authCookie(t, d))
	badOrigin.Header.Set("Origin", "https://evil.example")
	w := authServe(d, badOrigin)
	if w.Code != http.StatusForbidden {
		t.Fatalf("bad Origin capabilities = %d, want 403", w.Code)
	}
	var capResp voiceCapabilitiesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &capResp); err != nil || len(capResp.Backends) != 0 || capResp.Selected != nil {
		t.Fatalf("bad Origin capabilities not empty: %+v (%s)", capResp, w.Body.String())
	}

	// Missing cookie must be rejected with 401.
	noCookie := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
	if w := authServe(d, noCookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("missing cookie capabilities = %d, want 401", w.Code)
	}

	// POST /api/voice/transcribe rejects bad Origin and LAN peer.
	badPost := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "openai_api"}, "a.webm", "audio/webm", []byte("RIFF"))
	badPost.AddCookie(authCookie(t, d))
	badPost.Header.Set("Origin", "https://evil.example")
	if w := authServe(d, badPost); w.Code != http.StatusForbidden {
		t.Fatalf("bad Origin transcribe = %d, want 403", w.Code)
	}

	// Local viewer gets capabilities without ever exposing raw or masked secrets.
	okReq := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
	okReq.AddCookie(authCookie(t, d))
	w = authServe(d, okReq)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("local capabilities = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), voiceFixtureOpenAIKey) || strings.Contains(w.Body.String(), "1111") {
		t.Fatalf("capabilities leaked key material: %s", w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &capResp); err != nil {
		t.Fatal(err)
	}
	if capResp.Selected == nil || capResp.Selected.Backend != "openai_api" || capResp.Selected.Model != "gpt-transcribe" {
		t.Fatalf("selected = %+v, want openai_api/gpt-transcribe", capResp.Selected)
	}
	var sawOpenAI bool
	for _, b := range capResp.Backends {
		if b.ID == "openai_api" {
			sawOpenAI = true
			if !b.Available || b.Kind != "external" || len(b.Models) < 5 {
				t.Fatalf("openai_api backend = %+v", b)
			}
			if b.Models[0].ID != "gpt-transcribe" || !b.Models[0].Streaming || b.Models[0].LanguageField != "languages" {
				t.Fatalf("gpt-transcribe model spec = %+v", b.Models[0])
			}
		}
	}
	if !sawOpenAI {
		t.Fatalf("openai_api missing from capabilities: %+v", capResp.Backends)
	}

	// When voice_backend is unset, selected is nil.
	d.voiceConfig = func() voiceSettings { return voiceSettings{} }
	okReq2 := authRequest(http.MethodGet, voicePrefix+"capabilities", "")
	okReq2.AddCookie(authCookie(t, d))
	w = authServe(d, okReq2)
	if err := json.Unmarshal(w.Body.Bytes(), &capResp); err != nil || capResp.Selected != nil {
		t.Fatalf("unset backend selected = %+v, want nil", capResp.Selected)
	}
}

func TestAccountVoiceKeysGroupingAndMasking(t *testing.T) {
	d := authFixture(t)
	store := &accountTestStore{Store: wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))}
	d.credentials = store

	w := requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openrouter_voice","key":"`+voiceFixtureORVoiceKey+`"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"masked":"sk-or-...4444"`) || strings.Contains(w.Body.String(), voiceFixtureORVoiceKey) {
		t.Fatalf("set openrouter_voice = %d %s", w.Code, w.Body.String())
	}
	w = requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"openai_api","key":"`+voiceFixtureOpenAIKey+`"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"masked":"sk-...1111"`) || strings.Contains(w.Body.String(), voiceFixtureOpenAIKey) {
		t.Fatalf("set openai_api = %d %s", w.Code, w.Body.String())
	}
	w = requestAccount(t, d, http.MethodPost, "key", `{"op":"set","provider":"groq","key":"`+voiceFixtureGroqKey+`"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"masked":"gsk_...2222"`) || strings.Contains(w.Body.String(), voiceFixtureGroqKey) {
		t.Fatalf("set groq = %d %s", w.Code, w.Body.String())
	}

	w = requestAccount(t, d, http.MethodGet, "status", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	var st accountStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.LocalKeys) != 0 {
		t.Fatalf("voice keys leaked into local_keys: %+v", st.LocalKeys)
	}
	if len(st.VoiceKeys) != 3 ||
		st.VoiceKeys[0].Provider != wscred.ProviderOpenRouterVoice || !st.VoiceKeys[0].Configured ||
		st.VoiceKeys[1].Provider != wscred.ProviderOpenAIAPI || !st.VoiceKeys[1].Configured ||
		st.VoiceKeys[2].Provider != wscred.ProviderGroq || !st.VoiceKeys[2].Configured {
		t.Fatalf("voice_keys = %+v", st.VoiceKeys)
	}

	w = requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"groq"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("remove groq = %d %s", w.Code, w.Body.String())
	}
	w = requestAccount(t, d, http.MethodPost, "key", `{"op":"remove","provider":"openrouter_voice"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("remove openrouter_voice = %d %s", w.Code, w.Body.String())
	}
}

func TestVoiceTranscribeOpenAIStreamingLanguagesAndZeroDiskWrites(t *testing.T) {
	tmpSpy := t.TempDir()
	t.Setenv("TMPDIR", tmpSpy)
	t.Setenv("TEMP", tmpSpy)
	t.Setenv("TMP", tmpSpy)

	var gotAuth, gotFileName, gotFileCT, gotModel, gotStream, gotRespFmt string
	var gotLanguage, gotLanguages []string
	var gotAudioLen int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotFileName, gotFileCT, gotModel, gotStream, gotRespFmt = "", "", "", "", ""
		gotLanguage, gotLanguages = nil, nil
		gotAudioLen = 0

		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "file":
				gotFileName = part.FileName()
				gotFileCT = part.Header.Get("Content-Type")
				gotAudioLen = len(data)
			case "model":
				gotModel = string(data)
			case "stream":
				gotStream = string(data)
			case "response_format":
				gotRespFmt = string(data)
			case "language":
				gotLanguage = append(gotLanguage, string(data))
			case "languages":
				gotLanguages = append(gotLanguages, string(data))
			}
		}

		if gotStream == "true" {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.delta\",\"delta\":\"Hello \"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.delta\",\"delta\":\"world\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.done\",\"text\":\"Hello world\"}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"Final only whisper"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenAIAPI, APIKey: wscred.NewSecret(voiceFixtureOpenAIKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenAIAPI: srv.URL}

	// 1) gpt-transcribe: streaming SSE + languages array (never language) + zero disk writes.
	payload := bytes.Repeat([]byte("A"), 2<<20) // 2 MiB audio
	req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend":  "openai_api",
		"model":    "gpt-transcribe",
		"language": "en, ko",
	}, "clip.bin", "audio/webm;codecs=opus", payload)
	req.AddCookie(authCookie(t, d))
	w := authServe(d, req)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("gpt-transcribe status=%d ct=%q body=%s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if gotAuth != "Bearer "+voiceFixtureOpenAIKey {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotFileName != "clip.webm" || gotFileCT != "audio/webm" || gotAudioLen != len(payload) {
		t.Fatalf("file part = name:%q ct:%q len:%d", gotFileName, gotFileCT, gotAudioLen)
	}
	if gotModel != "gpt-transcribe" || gotStream != "true" || len(gotLanguage) != 0 ||
		len(gotLanguages) != 2 || gotLanguages[0] != "en" || gotLanguages[1] != "ko" {
		t.Fatalf("gpt-transcribe fields: model=%q stream=%q language=%v languages=%v", gotModel, gotStream, gotLanguage, gotLanguages)
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: transcript.text.delta\ndata: {\"delta\":\"Hello \"}") ||
		!strings.Contains(body, "event: transcript.text.done\ndata: {\"text\":\"Hello world\"}") ||
		strings.Contains(body, "[DONE]") {
		t.Fatalf("SSE relay body unexpected:\n%s", body)
	}
	if entries, err := os.ReadDir(tmpSpy); err != nil || len(entries) != 0 {
		t.Fatalf("transcribe wrote temp files to disk: entries=%v err=%v", entries, err)
	}

	// 2) gpt-4o-transcribe: streaming SSE + single language (never languages).
	req2 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend":  "openai_api",
		"model":    "gpt-4o-transcribe",
		"language": "ko",
	}, "clip.m4a", "audio/mp4", []byte("MP4AUDIO"))
	req2.AddCookie(authCookie(t, d))
	w2 := authServe(d, req2)
	if w2.Code != http.StatusOK || len(gotLanguages) != 0 || len(gotLanguage) != 1 || gotLanguage[0] != "ko" || gotFileName != "clip.m4a" {
		t.Fatalf("gpt-4o-transcribe: code=%d language=%v languages=%v file=%q", w2.Code, gotLanguage, gotLanguages, gotFileName)
	}

	// 3) whisper-1: final-only JSON (no stream).
	req3 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend": "openai_api",
		"model":   "whisper-1",
	}, "clip.wav", "audio/wav", []byte("RIFF"))
	req3.AddCookie(authCookie(t, d))
	w3 := authServe(d, req3)
	if w3.Code != http.StatusOK || gotStream != "" || gotRespFmt != "json" || !strings.Contains(w3.Body.String(), `"text":"Final only whisper"`) {
		t.Fatalf("whisper-1: code=%d stream=%q fmt=%q body=%s", w3.Code, gotStream, gotRespFmt, w3.Body.String())
	}
}

func TestVoiceSmartDefaultLanguageHint(t *testing.T) {
	tests := []struct {
		name     string
		ui       string
		workflow string
		want     []string
	}{
		{"Korean name", "한국어", "English", []string{"ko", "en"}},
		{"English tag", "en-US", "Korean", []string{"en"}},
		{"Japanese name", "日本語", "", []string{"ja", "en"}},
		{"Chinese tag", "zh-TW", "", []string{"zh", "en"}},
		{"workflow fallback", "unknown-locale", "ko-KR", []string{"ko", "en"}},
		{"workflow name fallback", "unknown-locale", "Korean", []string{"ko", "en"}},
		{"English fallback", "unknown-locale", "unknown", []string{"en"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveVoiceLanguageHint("", tc.ui, tc.workflow); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("resolveVoiceLanguageHint(%q, %q) = %v, want %v", tc.ui, tc.workflow, got, tc.want)
			}
		})
	}
	for _, raw := range []string{"ko", "ja,en", " pt-BR, ko "} {
		if got := resolveVoiceLanguageHint(raw, "ja", "ko"); !reflect.DeepEqual(got, parseVoiceLanguages(raw)) {
			t.Fatalf("explicit language %q changed: got %v, want %v", raw, got, parseVoiceLanguages(raw))
		}
	}
}

func TestVoiceTranscribeSmartDefaultUsesWorkflowBeforeEnglishFallback(t *testing.T) {
	var gotLanguages, gotLanguage []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLanguages, gotLanguage = nil, nil
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		model := ""
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model":
				model = string(data)
			case "languages":
				gotLanguages = append(gotLanguages, string(data))
			case "language":
				gotLanguage = append(gotLanguage, string(data))
			}
		}
		if model == "gpt-transcribe" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.done\",\"text\":\"ok\"}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenAIAPI, APIKey: wscred.NewSecret(voiceFixtureOpenAIKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenAIAPI: srv.URL}

	// No cookie or Accept-Language means there is no active UI locale. The
	// workflow language must therefore supply Korean for both provider shapes.
	d.voiceConfig = func() voiceSettings { return voiceSettings{Backend: "openai_api", WorkflowLang: "한국어"} }
	for _, model := range []string{"gpt-transcribe", "gpt-4o-transcribe"} {
		req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
			"backend": "openai_api",
			"model":   model,
		}, "clip.wav", "audio/wav", []byte("RIFF"))
		req.AddCookie(authCookie(t, d))
		if w := authServe(d, req); w.Code != http.StatusOK {
			t.Fatalf("workflow fallback %s status=%d body=%s", model, w.Code, w.Body.String())
		}
		if model == "gpt-transcribe" && !reflect.DeepEqual(gotLanguages, []string{"ko", "en"}) {
			t.Fatalf("workflow fallback languages=%v, want [ko en]", gotLanguages)
		}
		if model == "gpt-4o-transcribe" && !reflect.DeepEqual(gotLanguage, []string{"ko"}) {
			t.Fatalf("workflow fallback language=%v, want [ko]", gotLanguage)
		}
	}

	// An explicit English UI setting wins over workflow.lang, even when the
	// request itself carries no locale information.
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{Backend: "openai_api", DashboardUILanguage: "en", WorkflowLang: "한국어"}
	}
	req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend": "openai_api",
		"model":   "gpt-4o-transcribe",
	}, "clip.wav", "audio/wav", []byte("RIFF"))
	req.AddCookie(authCookie(t, d))
	if w := authServe(d, req); w.Code != http.StatusOK {
		t.Fatalf("explicit English UI status=%d body=%s", w.Code, w.Body.String())
	}
	if !reflect.DeepEqual(gotLanguage, []string{"en"}) {
		t.Fatalf("explicit English UI language=%v, want [en]", gotLanguage)
	}
}

func TestVoiceTranscribeSmartDefaultUsesActiveUILocale(t *testing.T) {
	var gotLanguages, gotLanguage []string
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLanguages, gotLanguage = nil, nil
		gotModel = ""
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model":
				gotModel = string(data)
			case "languages":
				gotLanguages = append(gotLanguages, string(data))
			case "language":
				gotLanguage = append(gotLanguage, string(data))
			}
		}
		if gotModel == "gpt-transcribe" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.done\",\"text\":\"ok\"}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenAIAPI, APIKey: wscred.NewSecret(voiceFixtureOpenAIKey)}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenAIAPI: srv.URL}
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{Backend: "openai_api", WorkflowLang: "ko"}
	}

	cases := []struct {
		name, cookie, accept string
		wantLanguages        []string
		wantLanguage         []string
		wantMatched          bool
	}{
		{"Japanese cookie", "ja", "", []string{"ja", "en"}, []string{"ja"}, true},
		{"English cookie", "en", "", []string{"en"}, []string{"en"}, true},
		{"Japanese browser", "", "ja-JP,en;q=0.8", []string{"ja", "en"}, []string{"ja"}, true},
		{"English browser", "", "en-US", []string{"en"}, []string{"en"}, true},
		{"unsupported browser falls back to workflow", "", "sv-SE", []string{"ko", "en"}, []string{"ko"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, model := range []string{"gpt-transcribe", "gpt-4o-transcribe"} {
				req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
					"backend": "openai_api",
					"model":   model,
				}, "clip.wav", "audio/wav", []byte("RIFF"))
				req.AddCookie(authCookie(t, d))
				if tc.cookie != "" {
					req.AddCookie(&http.Cookie{Name: wsi18n.CookieName, Value: tc.cookie})
				}
				if tc.accept != "" {
					req.Header.Set("Accept-Language", tc.accept)
				}
				if _, _, matched := requestLangWithMatch(req); matched != tc.wantMatched {
					t.Fatalf("requestLangWithMatch(%q, %q) matched=%t, want %t", tc.cookie, tc.accept, matched, tc.wantMatched)
				}
				w := authServe(d, req)
				if w.Code != http.StatusOK {
					t.Fatalf("%s status=%d body=%s", model, w.Code, w.Body.String())
				}
				if model == "gpt-transcribe" && !reflect.DeepEqual(gotLanguages, tc.wantLanguages) {
					t.Fatalf("%s languages=%v, want %v", model, gotLanguages, tc.wantLanguages)
				}
				if model == "gpt-4o-transcribe" && !reflect.DeepEqual(gotLanguage, tc.wantLanguage) {
					t.Fatalf("%s language=%v, want %v", model, gotLanguage, tc.wantLanguage)
				}
			}
		})
	}
}

func TestVoiceAutoOmitsLanguageFieldsAndPrompt(t *testing.T) {
	for _, field := range []string{"languages", "language"} {
		t.Run(field, func(t *testing.T) {
			body, contentType, err := buildVoiceMultipart(voiceUpload{language: " AUTO "}, resolvedVoiceTarget{model: "stt", languageField: field})
			if err != nil {
				t.Fatal(err)
			}
			_, params, err := mime.ParseMediaType(contentType)
			if err != nil {
				t.Fatal(err)
			}
			boundary := params["boundary"]
			mr := multipart.NewReader(bytes.NewReader(body.Bytes()), boundary)
			seen := map[string]bool{}
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				data, _ := io.ReadAll(part)
				seen[part.FormName()] = true
				if part.FormName() == "prompt" {
					t.Fatalf("AUTO unexpectedly injected prompt=%q", data)
				}
			}
			if seen[field] || seen["language"] || seen["languages"] || seen["prompt"] {
				t.Fatalf("AUTO emitted language-related fields: %v", seen)
			}
		})
	}
}

func TestVoiceTranscribeGroqOpenRouterAndLocalEndpoint(t *testing.T) {
	var lastAuth, lastModel, lastStream, lastRespFmt, lastLang string
	var returnStatus int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		lastModel, lastStream, lastRespFmt, lastLang = "", "", "", ""
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model":
				lastModel = string(data)
			case "stream":
				lastStream = string(data)
			case "response_format":
				lastRespFmt = string(data)
			case "language":
				lastLang = string(data)
			}
		}
		if returnStatus != 0 {
			w.WriteHeader(returnStatus)
			_, _ = io.WriteString(w, `{"error":"secret-upstream-detail"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"transcribed ok"}`)
	}))
	defer srv.Close()

	d := authFixture(t)
	d.voiceConfig = func() voiceSettings { return voiceSettings{WorkflowLang: "English"} }
	configHome := t.TempDir()
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderGroq, APIKey: wscred.NewSecret(voiceFixtureGroqKey)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouterVoice, APIKey: wscred.NewSecret(voiceFixtureORVoiceKey)}); err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: configHome}
	if _, err := store.ApplyLocalEndpoint(opts, wscred.LocalEndpointChange{
		Op:      wscred.OpSet,
		Name:    "whisper-local",
		BaseURL: srv.URL,
		Kind:    "vllm",
	}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{
		wscred.ProviderGroq:       srv.URL,
		wscred.ProviderOpenRouter: srv.URL,
	}

	// Groq: default whisper-large-v3-turbo, final-only json, single language.
	req := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend":  "groq",
		"language": "ja",
	}, "a.webm", "audio/webm", []byte("WEBM"))
	req.AddCookie(authCookie(t, d))
	w := authServe(d, req)
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureGroqKey || lastModel != "whisper-large-v3-turbo" ||
		lastStream != "" || lastRespFmt != "json" || lastLang != "ja" || !strings.Contains(w.Body.String(), "transcribed ok") {
		t.Fatalf("groq: code=%d auth=%q model=%q stream=%q fmt=%q lang=%q body=%s", w.Code, lastAuth, lastModel, lastStream, lastRespFmt, lastLang, w.Body.String())
	}

	// OpenRouter: final-only json, smart-default English language, uses dedicated voice key.
	req2 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{
		"backend": "openrouter",
	}, "a.webm", "audio/webm", []byte("WEBM"))
	req2.AddCookie(authCookie(t, d))
	w2 := authServe(d, req2)
	if w2.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORVoiceKey || lastStream != "" || lastRespFmt != "json" || lastLang != "en" {
		t.Fatalf("openrouter: code=%d auth=%q stream=%q fmt=%q lang=%q body=%s", w2.Code, lastAuth, lastStream, lastRespFmt, lastLang, w2.Body.String())
	}

	// OpenRouter 504 timeout maps cleanly without reflecting upstream text.
	returnStatus = http.StatusGatewayTimeout
	req3 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "openrouter"}, "a.webm", "audio/webm", []byte("WEBM"))
	req3.AddCookie(authCookie(t, d))
	w3 := authServe(d, req3)
	if w3.Code != http.StatusGatewayTimeout || !strings.Contains(w3.Body.String(), `"upstream_timeout"`) || strings.Contains(w3.Body.String(), "secret-upstream-detail") {
		t.Fatalf("openrouter timeout: code=%d body=%s", w3.Code, w3.Body.String())
	}
	returnStatus = 0

	// Custom local endpoint with no API key succeeds without Authorization header.
	req4 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "local/whisper-local"}, "a.wav", "audio/wav", []byte("RIFF"))
	req4.AddCookie(authCookie(t, d))
	w4 := authServe(d, req4)
	if w4.Code != http.StatusOK || lastAuth != "" || lastModel != "whisper-1" || lastRespFmt != "json" {
		t.Fatalf("local endpoint: code=%d auth=%q model=%q fmt=%q body=%s", w4.Code, lastAuth, lastModel, lastRespFmt, w4.Body.String())
	}

	// Client timeout maps to upstream_timeout.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()
	d.voiceBaseURLs[wscred.ProviderOpenRouter] = slowSrv.URL
	d.voiceHTTPClient = &http.Client{Timeout: 40 * time.Millisecond}
	req5 := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"backend": "openrouter"}, "a.webm", "audio/webm", []byte("WEBM"))
	req5.AddCookie(authCookie(t, d))
	w5 := authServe(d, req5)
	if w5.Code != http.StatusGatewayTimeout || !strings.Contains(w5.Body.String(), `"upstream_timeout"`) {
		t.Fatalf("slow upstream: code=%d body=%s", w5.Code, w5.Body.String())
	}
}

func TestVoiceTranscribeBackendOverrideModelDefault(t *testing.T) {
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotModel = ""
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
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
	configHome := t.TempDir()
	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenAIAPI, APIKey: wscred.NewSecret(voiceFixtureOpenAIKey)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderGroq, APIKey: wscred.NewSecret(voiceFixtureGroqKey)}); err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: configHome}
	if _, err := store.ApplyLocalEndpoint(opts, wscred.LocalEndpointChange{
		Op:      wscred.OpSet,
		Name:    "whisper-local",
		BaseURL: srv.URL,
		Kind:    "vllm",
	}); err != nil {
		t.Fatal(err)
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{
		wscred.ProviderOpenAIAPI: srv.URL,
		wscred.ProviderGroq:      srv.URL,
	}
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{
			Backend: "openai_api",
			Model:   "gpt-4o-mini-transcribe",
		}
	}

	cases := []struct {
		name      string
		settings  *voiceSettings
		fields    map[string]string
		wantModel string
	}{
		{
			name:      "omitted backend inherits global model",
			fields:    map[string]string{},
			wantModel: "gpt-4o-mini-transcribe",
		},
		{
			name:      "same backend with empty model inherits global model",
			fields:    map[string]string{"backend": "openai_api"},
			wantModel: "gpt-4o-mini-transcribe",
		},
		{
			name:      "overridden cloud backend with empty model uses target default",
			fields:    map[string]string{"backend": "groq"},
			wantModel: "whisper-large-v3-turbo",
		},
		{
			name:      "overridden local backend with empty model uses whisper-1",
			fields:    map[string]string{"backend": "local/whisper-local"},
			wantModel: "whisper-1",
		},
		{
			name:      "explicit model wins on overridden backend",
			fields:    map[string]string{"backend": "groq", "model": "whisper-large-v3"},
			wantModel: "whisper-large-v3",
		},
		{
			name:      "explicit model wins on same backend",
			fields:    map[string]string{"backend": "openai_api", "model": "whisper-1"},
			wantModel: "whisper-1",
		},
		{
			name:      "empty global backend with stale global model does not leak to explicit backend",
			settings:  &voiceSettings{Backend: "", Model: "gpt-4o-mini-transcribe"},
			fields:    map[string]string{"backend": "groq"},
			wantModel: "whisper-large-v3-turbo",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.settings != nil {
				s := *tc.settings
				d.voiceConfig = func() voiceSettings { return s }
			} else {
				d.voiceConfig = func() voiceSettings {
					return voiceSettings{Backend: "openai_api", Model: "gpt-4o-mini-transcribe"}
				}
			}
			req := voiceMultipartRequest(t, voicePrefix+"transcribe", tc.fields, "a.webm", "audio/webm", []byte("WEBM"))
			req.AddCookie(authCookie(t, d))
			w := authServe(d, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
			}
			if gotModel != tc.wantModel {
				t.Fatalf("upstream model = %q, want %q", gotModel, tc.wantModel)
			}
		})
	}
}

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

	// 1) Fresh default: effective order is ["native"], native entry is kind:"native",
	//    and top OpenRouter LLM key alone does NOT enable OpenRouter voice STT.
	d.voiceConfig = func() voiceSettings { return voiceSettings{} }
	resp := getCaps()
	if len(resp.Order) != 1 || resp.Order[0] != "native" {
		t.Fatalf("default order = %v, want [native]", resp.Order)
	}
	if resp.Selected != nil {
		t.Fatalf("default selected = %+v, want nil", resp.Selected)
	}
	if resp.OpenRouterSharedKey {
		t.Fatalf("default openrouter_shared_key = true, want false")
	}
	nat, ok := findBackend(resp, "native")
	if !ok || nat.Kind != "native" || nat.Available {
		t.Fatalf("native backend = %+v (ok=%v)", nat, ok)
	}
	orCap, ok := findBackend(resp, "openrouter")
	if !ok || orCap.Available || orCap.Reason != "api_key_missing" {
		t.Fatalf("openrouter with top key only = %+v, want unavailable", orCap)
	}
	w := transcribeOR()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"backend_unconfigured"`) || strings.Contains(w.Body.String(), voiceFixtureORKey) {
		t.Fatalf("transcribe openrouter with top key only = %d %s", w.Code, w.Body.String())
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

	// 6) When shared toggle is ON and both keys exist, top key is used.
	d.voiceConfig = func() voiceSettings {
		return voiceSettings{
			BackendOrder:        "openrouter",
			OpenRouterSharedKey: true,
			OpenRouterSharedSet: true,
		}
	}
	w = transcribeOR()
	if w.Code != http.StatusOK || lastAuth != "Bearer "+voiceFixtureORKey {
		t.Fatalf("shared ON with both keys transcribe = %d auth=%q, want top key", w.Code, lastAuth)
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
			if err := os.WriteFile(filepath.Join(home, "config.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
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
