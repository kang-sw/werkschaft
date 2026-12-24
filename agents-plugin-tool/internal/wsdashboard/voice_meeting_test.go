package wsdashboard

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeeting"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type meetingTestTimer struct {
	at      time.Time
	f       func()
	stopped bool
}
type meetingTestClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*meetingTestTimer
}

func (c *meetingTestClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *meetingTestClock) After(d time.Duration, f func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &meetingTestTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() { c.mu.Lock(); t.stopped = true; c.mu.Unlock() }
}
func (c *meetingTestClock) advance(d time.Duration) {
	end := c.Now().Add(d)
	for {
		c.mu.Lock()
		var next *meetingTestTimer
		for _, t := range c.timers {
			if !t.stopped && !t.at.After(end) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = end
			c.mu.Unlock()
			return
		}
		c.now = next.at
		next.stopped = true
		c.mu.Unlock()
		next.f()
	}
}

type meetingTestHost struct {
	AgentHost
	targets map[string]bool
}

func (h *meetingTestHost) TopLevelLeadTarget(id string) (string, string, bool) {
	return "root", "ring", h.targets[id]
}
func (*meetingTestHost) DeliverMeetingTranscript(string, string) error { return wsmeeting.ErrLeadBusy }

type meetingTestTransport func(*http.Request) (*http.Response, error)

func (f meetingTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func meetingHTTPResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func meetingFixture(t *testing.T, providers []wscred.ProviderID, settings voiceSettings) (*Daemon, *meetingTestClock) {
	t.Helper()
	c := &meetingTestClock{now: time.Unix(1000, 0)}
	d := &Daemon{dir: t.TempDir(), agents: &meetingTestHost{targets: map[string]bool{"lead": true}}, meetingNow: c.Now, meetingAfterFunc: c.After, meetingDeliver: func(string, string) error { return wsmeeting.ErrLeadBusy }, voiceConfig: func() voiceSettings { return settings }}
	store := wscred.NewStore(filepath.Join(t.TempDir(), wscred.FileName))
	for _, provider := range providers {
		key := voiceFixtureOpenAIKey
		switch provider {
		case wscred.ProviderGroq:
			key = voiceFixtureGroqKey
		case wscred.ProviderOpenRouter:
			key = voiceFixtureORKey
		case wscred.ProviderOpenRouterVoice:
			key = voiceFixtureORVoiceKey
		}
		if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: provider, APIKey: wscred.NewSecret(key)}); err != nil {
			t.Fatal(err)
		}
	}
	d.credentials = store
	d.voiceBaseURLs = map[wscred.ProviderID]string{wscred.ProviderOpenAIAPI: "https://fixture.invalid/openai", wscred.ProviderOpenRouter: "https://fixture.invalid/or", wscred.ProviderGroq: "https://fixture.invalid/groq"}
	d.voiceHTTPClient = &http.Client{Transport: meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected upstream %s", r.URL)
		return meetingHTTPResponse(500, `{}`), nil
	})}
	t.Cleanup(d.closeMeetings)
	return d, c
}
func meetingRoute(t *testing.T, d *Daemon, action, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:43210"+voicePrefix+"meeting/"+action, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:41234"
	r.Header.Set("Origin", "http://localhost:43210")
	w := httptest.NewRecorder()
	d.handleVoice(w, r)
	return w
}
func startTestMeeting(t *testing.T, d *Daemon) string {
	t.Helper()
	w := meetingRoute(t, d, "start", `{"conversation":"lead"}`)
	if w.Code != 200 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"meeting_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("start response: %s", w.Body.String())
	}
	return out.ID
}
func uploadTestMeeting(t *testing.T, d *Daemon, id string, start, end, overlap int, audio []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"diarize": "true", "meeting_id": id, "chunk_start_ms": fmt.Sprint(start), "chunk_end_ms": fmt.Sprint(end), "overlap_ms": fmt.Sprint(overlap), "backend": "groq", "model": "ignored", "language": "en"}, "chunk.wav", "audio/wav", audio)
	w := httptest.NewRecorder()
	d.handleVoice(w, r)
	return w
}

type meetingTestResponse struct {
	Text     string                             `json:"text"`
	Diarized bool                               `json:"diarized"`
	Segments []meetingSegment                   `json:"segments"`
	Meeting  struct{ Utterances, Speakers int } `json:"meeting"`
}

func decodeTestMeeting(t *testing.T, w *httptest.ResponseRecorder) meetingTestResponse {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("transcribe: %d %s", w.Code, w.Body.String())
	}
	var out meetingTestResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func meetingRequestFields(t *testing.T, r *http.Request) map[string][]string {
	t.Helper()
	mr, err := r.MultipartReader()
	if err != nil {
		t.Fatal(err)
	}
	fields := make(map[string][]string)
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		fields[p.FormName()] = append(fields[p.FormName()], string(b))
	}
	return fields
}

func TestMeetingBackendResolution(t *testing.T) {
	both := []wscred.ProviderID{wscred.ProviderOpenRouterVoice, wscred.ProviderOpenAIAPI}
	cases := []struct {
		name        string
		keys        []wscred.ProviderID
		settings    voiceSettings
		catalog     string
		wantBackend wscred.ProviderID
		wantModel   string
		wantKey     string
		diarized    bool
	}{
		{"dedicated_priority", both, voiceSettings{Backend: "openai_api", OpenRouterModel: "openai/gpt-4o-transcribe"}, `{"data":[{"id":"openai/gpt-4o-transcribe"},{"id":"openai/gpt-4o-transcribe-diarize"}]}`, wscred.ProviderOpenRouter, "openai/gpt-4o-transcribe-diarize", voiceFixtureORVoiceKey, true},
		{"dedicated_beats_shared", []wscred.ProviderID{wscred.ProviderOpenRouterVoice, wscred.ProviderOpenRouter, wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api", OpenRouterSharedKey: true, OpenRouterSharedSet: true}, `{"data":[{"id":"elevenlabs/scribe-v2"}]}`, wscred.ProviderOpenRouter, "elevenlabs/scribe-v2", voiceFixtureORVoiceKey, true},
		{"default_auto_fallback", []wscred.ProviderID{wscred.ProviderOpenRouter, wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"}, `{"data":[{"id":"elevenlabs/scribe-v2"},{"id":"deepgram/nova-3"}]}`, wscred.ProviderOpenRouter, "elevenlabs/scribe-v2", voiceFixtureORKey, true},
		{"shared_priority", []wscred.ProviderID{wscred.ProviderOpenRouter, wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api", OpenRouterSharedKey: true, OpenRouterSharedSet: true}, `{"data":[{"id":"elevenlabs/scribe-v2"},{"id":"deepgram/nova-3"}]}`, wscred.ProviderOpenRouter, "elevenlabs/scribe-v2", voiceFixtureORKey, true},
		{"shared_disabled", []wscred.ProviderID{wscred.ProviderOpenRouter, wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api", OpenRouterSharedKey: false, OpenRouterSharedSet: true}, "", wscred.ProviderOpenAIAPI, "gpt-4o-transcribe-diarize", voiceFixtureOpenAIKey, true},
		{"configured", both, voiceSettings{Backend: "openai_api", OpenRouterModel: "deepgram/nova-3"}, `{"data":[{"id":"openai/gpt-4o-transcribe-diarize"},{"id":"deepgram/nova-3"}]}`, wscred.ProviderOpenRouter, "deepgram/nova-3", voiceFixtureORVoiceKey, true},
		{"second_preset", both, voiceSettings{Backend: "openai_api"}, `{"data":[{"id":"elevenlabs/scribe-v2"},{"id":"deepgram/nova-3"}]}`, wscred.ProviderOpenRouter, "elevenlabs/scribe-v2", voiceFixtureORVoiceKey, true},
		{"third_preset", both, voiceSettings{Backend: "openai_api"}, `{"data":[{"id":"deepgram/nova-3"}]}`, wscred.ProviderOpenRouter, "deepgram/nova-3", voiceFixtureORVoiceKey, true},
		{"other_live", both, voiceSettings{Backend: "openai_api"}, `{"data":[{"id":"other/audio","description":"Speaker diarization"}]}`, wscred.ProviderOpenRouter, "other/audio", voiceFixtureORVoiceKey, true},
		{"no_live_diarization", both, voiceSettings{Backend: "openai_api"}, `{"data":[{"id":"openai/gpt-4o-transcribe"}]}`, wscred.ProviderOpenAIAPI, "gpt-4o-transcribe-diarize", voiceFixtureOpenAIKey, true},
		{"fallback_catalog", both, voiceSettings{Backend: "openai_api"}, "", wscred.ProviderOpenRouter, "openai/gpt-4o-transcribe-diarize", voiceFixtureORVoiceKey, true},
		{"openai_only", []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"}, "", wscred.ProviderOpenAIAPI, "gpt-4o-transcribe-diarize", voiceFixtureOpenAIKey, true},
		{"groq_only", []wscred.ProviderID{wscred.ProviderGroq}, voiceSettings{Backend: "groq"}, "", wscred.ProviderGroq, "whisper-large-v3-turbo", voiceFixtureGroqKey, false},
		{"no_live_to_speakerless", []wscred.ProviderID{wscred.ProviderOpenRouterVoice}, voiceSettings{Backend: "openrouter"}, `{"data":[{"id":"openai/gpt-4o-transcribe"}]}`, wscred.ProviderOpenRouter, "openai/gpt-4o-transcribe", voiceFixtureORVoiceKey, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := meetingFixture(t, tc.keys, tc.settings)
			calls := 0
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if !strings.HasSuffix(r.URL.Path, "/models") {
					t.Fatalf("unexpected %s", r.URL)
				}
				if tc.catalog == "" {
					return meetingHTTPResponse(503, `{}`), nil
				}
				return meetingHTTPResponse(200, tc.catalog), nil
			})
			id := startTestMeeting(t, d)
			m := d.meetings[id]
			if m.target.providerID != tc.wantBackend || m.target.model != tc.wantModel || m.diarizer.diarized() != tc.diarized {
				t.Fatalf("target = %s/%s diarized=%v", m.target.providerID, m.target.model, m.diarizer.diarized())
			}
			if m.target.apiKey.Reveal() != tc.wantKey {
				t.Fatalf("target apiKey mismatch for %s (got %s)", tc.name, m.target.apiKey.String())
			}
			// Meeting discovery is cached and never changes composer resolution.
			before := calls
			_, _, _, _ = d.resolveMeetingTarget(context.Background())
			if calls != before {
				t.Fatal("catalog refetched")
			}
			composer, _, code := d.resolveVoiceTarget(context.Background(), "", "")
			if code != "" || string(composer.providerID) != tc.settings.Backend {
				t.Fatalf("composer changed: %+v %s", composer, code)
			}
		})
	}
}

func TestMeetingRoutesLifecycleAndNoFiles(t *testing.T) {
	d, c := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	audioTemp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, audioTemp)
	}
	requests := 0
	d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":1,"end":4,"text":"hello"}]}`), nil
	})
	for _, target := range []string{"child", "external", "nonlead", "missing", ""} {
		w := meetingRoute(t, d, "start", fmt.Sprintf(`{"conversation":%q}`, target))
		if w.Code != 422 || !strings.Contains(w.Body.String(), "meeting_target_unavailable") {
			t.Fatalf("refusal: %d %s", w.Code, w.Body.String())
		}
	}
	id := startTestMeeting(t, d)
	m := d.meetings[id]
	if w := meetingRoute(t, d, "start", `{"conversation":"lead"}`); w.Code != 409 {
		t.Fatalf("concurrent %d", w.Code)
	}
	for _, action := range []string{"stop", "keepalive"} {
		if w := meetingRoute(t, d, action, `{"meeting_id":"absent"}`); w.Code != 410 {
			t.Fatalf("unknown %s = %d", action, w.Code)
		}
	}
	if w := uploadTestMeeting(t, d, "absent", 0, 5000, 0, []byte("wav")); w.Code != 410 || requests != 0 {
		t.Fatalf("unknown transcribe %d calls=%d", w.Code, requests)
	}
	decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 5000, 0, meetingTestWAV(6)))
	if len(m.references) != 1 || len(m.tail) != 1 {
		t.Fatalf("missing retained state refs=%d tail=%d", len(m.references), len(m.tail))
	}
	c.advance(29 * time.Minute)
	if w := meetingRoute(t, d, "keepalive", fmt.Sprintf(`{"meeting_id":%q}`, id)); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	c.advance(time.Minute)
	if d.meetings[id] == nil {
		t.Fatal("keepalive did not extend deadline")
	}
	c.advance(29*time.Minute - time.Nanosecond)
	if d.meetings[id] == nil {
		t.Fatal("early timeout")
	}
	c.advance(time.Nanosecond)
	if d.meetings[id] != nil || len(m.tail) != 0 || len(m.references) != 0 {
		t.Fatal("timeout did not wipe")
	}
	before := requests
	if w := uploadTestMeeting(t, d, id, 5000, 10000, 0, []byte("wav")); w.Code != 410 || requests != before {
		t.Fatalf("ended transcribe %d calls=%d", w.Code, requests)
	}
	for _, reason := range []string{"stop", "unload"} {
		id = startTestMeeting(t, d)
		m = d.meetings[id]
		decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 5000, 0, meetingTestWAV(6)))
		if w := meetingRoute(t, d, "stop", fmt.Sprintf(`{"meeting_id":%q,"reason":%q}`, id, reason)); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		if len(m.tail) != 0 || len(m.references) != 0 || d.meetings[id] != nil {
			t.Fatal("stop did not wipe")
		}
		if w := meetingRoute(t, d, "keepalive", fmt.Sprintf(`{"meeting_id":%q}`, id)); w.Code != 410 {
			t.Fatal("stopped keepalive accepted")
		}
	}
	id = startTestMeeting(t, d)
	m = d.meetings[id]
	decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 5000, 0, meetingTestWAV(6)))
	d.MeetingLeadClosed("lead")
	if d.meetings[id] != nil || len(m.tail) != 0 || len(m.references) != 0 {
		t.Fatal("close did not wipe")
	}
	// No daemon or temp audio storage is part of the meeting lifecycle.
	for _, dir := range []string{d.dir, audioTemp} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("meeting created files in %s: %v %v", dir, entries, err)
		}
	}
}

func TestMeetingShortSpeechDeliversAfterContinuedSilence(t *testing.T) {
	d, c := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	var delivered []string
	d.meetingDeliver = func(_ string, text string) error {
		// Delivery re-enters the hub and daemon to prove both locks are released.
		d.MeetingLeadIdle("unrelated")
		delivered = append(delivered, text)
		return nil
	}
	requests := 0
	d.voiceHTTPClient.Transport = meetingTestTransport(func(*http.Request) (*http.Response, error) {
		requests++
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":0,"end":0.5,"text":"short utterance"}]}`), nil
	})
	id := startTestMeeting(t, d)
	// meeting.ts seals after 1 s of silence and sends no more uploads until
	// speech resumes. These are the capture clock fields for that single seal.
	out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 1500, 0, meetingTestWAV(2)))
	if len(out.Segments) != 1 || out.Segments[0].Text != "short utterance" {
		t.Fatal(out)
	}
	c.advance(1500*time.Millisecond - time.Nanosecond)
	if len(delivered) != 0 {
		t.Fatal("early silence delivery")
	}
	c.advance(time.Nanosecond)
	if len(delivered) != 1 || !strings.Contains(delivered[0], "speaker_1: short utterance") {
		t.Fatalf("silence delivery: %v", delivered)
	}
	c.advance(time.Minute)
	if len(delivered) != 1 || requests != 1 || d.meetings[id] == nil {
		t.Fatalf("delivery required upload or stop: deliveries=%d requests=%d active=%v", len(delivered), requests, d.meetings[id] != nil)
	}
}

func TestMeetingRoutesGate(t *testing.T) {
	d, _ := meetingFixture(t, nil, voiceSettings{})
	for _, action := range []string{"start", "stop", "keepalive"} {
		for _, bad := range []string{"method", "origin", "remote"} {
			r := httptest.NewRequest(http.MethodPost, "http://localhost:43210"+voicePrefix+"meeting/"+action, strings.NewReader(`{}`))
			r.RemoteAddr = "127.0.0.1:41234"
			r.Header.Set("Origin", "http://localhost:43210")
			want := 403
			switch bad {
			case "method":
				r.Method = http.MethodGet
				want = 405
			case "origin":
				r.Header.Set("Origin", "https://evil.invalid")
			case "remote":
				r.RemoteAddr = "192.0.2.1:41234"
				want = 404
			}
			w := httptest.NewRecorder()
			d.handleVoice(w, r)
			if w.Code != want {
				t.Fatalf("%s/%s: %d %s", action, bad, w.Code, w.Body.String())
			}
		}
	}
}

func meetingTestWAV(seconds int) []byte {
	// A low fixture sample rate keeps exact byte-range assertions compact.
	const rate = 100
	wav := make([]byte, 44+seconds*rate*2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(wav)-44))
	for i := 44; i < len(wav); i++ {
		wav[i] = byte(i)
	}
	return wav
}

func TestMeetingStopCancelsUploadAndDiscardsResult(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	id := startTestMeeting(t, d)
	entered, done := make(chan struct{}), make(chan struct{})
	d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var response *httptest.ResponseRecorder
	go func() { defer close(done); response = uploadTestMeeting(t, d, id, 0, 5000, 0, []byte("wav")) }()
	t.Cleanup(func() { d.closeMeetings(); wstestutil.WaitSignal(t, "upload cancellation", done) })
	wstestutil.WaitSignal(t, "upstream entered", entered)
	d.MeetingLeadClosed("lead")
	wstestutil.WaitSignal(t, "closed upload completed", done)
	if response.Code != 410 {
		t.Fatalf("late response %d %s", response.Code, response.Body.String())
	}
}

func TestMeetingCloseDuringBackendDiscovery(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenRouterVoice}, voiceSettings{Backend: "openrouter"})
	d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		// The catalog call is a deterministic point between start reservation
		// and publication, and can close without a registry lock deadlock.
		d.MeetingLeadClosed("lead")
		return meetingHTTPResponse(200, `{"data":[{"id":"deepgram/nova-3"}]}`), nil
	})
	w := meetingRoute(t, d, "start", `{"conversation":"lead"}`)
	if w.Code != 410 || len(d.meetings) != 0 {
		t.Fatalf("start revived closed target: %d %s", w.Code, w.Body.String())
	}
}

type meetingBlockedResponse struct {
	*httptest.ResponseRecorder
	entered, release chan struct{}
}

func (w *meetingBlockedResponse) Write(b []byte) (int, error) {
	close(w.entered)
	<-w.release
	return w.ResponseRecorder.Write(b)
}

func TestMeetingStopDoesNotWaitForResponseReader(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	d.voiceHTTPClient.Transport = meetingTestTransport(func(*http.Request) (*http.Response, error) { return meetingHTTPResponse(200, `{"text":"hello"}`), nil })
	id := startTestMeeting(t, d)
	w := &meetingBlockedResponse{ResponseRecorder: httptest.NewRecorder(), entered: make(chan struct{}), release: make(chan struct{})}
	r := voiceMultipartRequest(t, voicePrefix+"transcribe", map[string]string{"diarize": "true", "meeting_id": id, "chunk_end_ms": "5000"}, "chunk.wav", "audio/wav", []byte("wav"))
	done := make(chan struct{})
	t.Cleanup(func() { close(w.release); wstestutil.WaitSignal(t, "response released", done) })
	go func() { defer close(done); d.handleVoice(w, r) }()
	wstestutil.WaitSignal(t, "client response blocked", w.entered)
	stopped := make(chan struct{})
	go func() { d.MeetingLeadClosed("lead"); close(stopped) }()
	wstestutil.WaitSignal(t, "close while client blocked", stopped)
	if d.meetings[id] != nil {
		t.Fatal("meeting survived close")
	}
}

func TestMeetingComposerMultipartAndResponseUnchanged(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
			model := "whisper-1"
			if streaming {
				model = "gpt-transcribe"
			}
			target, status, code := d.resolveVoiceTarget(context.Background(), "openai_api", model)
			if status != 0 || code != "" {
				t.Fatal(code)
			}
			expected, contentType, err := buildVoiceMultipart(voiceUpload{filename: "a.wav", contentType: "audio/wav", audio: []byte("audio"), language: "en"}, target)
			if err != nil {
				t.Fatal(err)
			}
			_, params, _ := mime.ParseMediaType(contentType)
			expectedBody := strings.ReplaceAll(expected.String(), params["boundary"], "BOUNDARY")
			var responses []string
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				_, p, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if got := strings.ReplaceAll(string(body), p["boundary"], "BOUNDARY"); got != expectedBody {
					t.Fatalf("multipart changed\ngot %s\nwant %s", got, expectedBody)
				}
				resp := meetingHTTPResponse(200, `{"text":"same"}`)
				if streaming {
					resp.Header.Set("Content-Type", "text/event-stream")
					resp.Body = io.NopCloser(strings.NewReader("data: {\"type\":\"transcript.text.delta\",\"delta\":\"same\"}\n\ndata: {\"type\":\"transcript.text.done\",\"text\":\"same\"}\n\n"))
				}
				return resp, nil
			})
			for _, extra := range []bool{false, true} {
				fields := map[string]string{"backend": "openai_api", "model": model, "language": "en"}
				if extra {
					fields["diarize"] = "false"
					fields["meeting_id"] = "not-a-meeting"
					fields["chunk_start_ms"] = "invalid-ignored"
					fields["unknown"] = "drain-me"
				}
				r := voiceMultipartRequest(t, voicePrefix+"transcribe", fields, "a.wav", "audio/wav", []byte("audio"))
				w := httptest.NewRecorder()
				d.handleVoice(w, r)
				if w.Code != 200 {
					t.Fatal(w.Body.String())
				}
				responses = append(responses, w.Body.String())
			}
			if responses[0] != responses[1] {
				t.Fatalf("client response changed %q %q", responses[0], responses[1])
			}
			if streaming {
				if !strings.Contains(responses[0], "event: transcript.text.done") {
					t.Fatal(responses[0])
				}
			} else if responses[0] != "{\"text\":\"same\"}\n" {
				t.Fatal(responses[0])
			}
		})
	}
}
