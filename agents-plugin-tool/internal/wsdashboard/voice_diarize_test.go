package wsdashboard

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeeting"
)

func TestMeetingNormalizer(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      []meetingSegment
		diarized  bool
	}{
		{"segments", `{"text":"one two","segments":[{"speaker":"A","start":0,"end":1,"text":"one"},{"speaker":"B","start":1,"end":2,"text":"two"}]}`, []meetingSegment{{Speaker: "A", End: 1, Text: "one"}, {Speaker: "B", Start: 1, End: 2, Text: "two"}}, true},
		{"utterances_label", `{"utterances":[{"speaker_label":"A","start":0,"end":2,"text":"one two"}]}`, []meetingSegment{{Speaker: "A", End: 2, Text: "one two"}}, true},
		{"words", `{"words":[{"speaker":0,"start":0,"end":1,"word":"one"},{"speaker":0,"start":1,"end":2,"word":"two"},{"speaker_label":"B","start":2,"end":3,"word":"three"}]}`, []meetingSegment{{Speaker: "0", End: 2, Text: "one two", words: []meetingWord{{0, 1, "one"}, {1, 2, "two"}}}, {Speaker: "B", Start: 2, End: 3, Text: "three", words: []meetingWord{{2, 3, "three"}}}}, true},
		{"text", `{"text":"plain"}`, []meetingSegment{{Speaker: "speaker_1", End: 5, Text: "plain"}}, false},
		{"no_labels", `{"segments":[{"start":0,"end":2,"text":"plain"}]}`, []meetingSegment{{Speaker: "speaker_1", End: 5, Text: "plain"}}, false},
		{"partial_labels", `{"segments":[{"speaker":"A","start":0,"end":1,"text":"one"},{"start":1,"end":2,"text":"two"}]}`, []meetingSegment{{Speaker: "speaker_1", End: 5, Text: "one two"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, segs, diarized, err := normalizeMeeting([]byte(tc.raw), 5, true)
			if err != nil || text == "" || diarized != tc.diarized || !reflect.DeepEqual(segs, tc.want) {
				t.Fatalf("text=%q segments=%+v diarized=%v err=%v", text, segs, diarized, err)
			}
		})
	}
	if _, _, _, err := normalizeMeeting([]byte(`broken`), 5, true); err == nil {
		t.Fatal("invalid JSON accepted")
	}
}

func TestMeetingOpenRouterFieldsAndFixtures(t *testing.T) {
	for _, fixture := range []string{
		`{"segments":[{"speaker":"A","start":0,"end":2,"text":"hello"}]}`,
		`{"utterances":[{"speaker_label":"A","start":0,"end":2,"text":"hello"}]}`,
		`{"words":[{"speaker":"A","start":0,"end":1,"word":"hello"},{"speaker":"A","start":1,"end":2,"word":"world"}]}`,
		`{"words":[{"speaker_label":"A","start":0,"end":2,"word":"hello"}]}`,
	} {
		t.Run(fixture, func(t *testing.T) {
			d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenRouterVoice}, voiceSettings{Backend: "openrouter"})
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/models") {
					return meetingHTTPResponse(200, `{"data":[{"id":"openai/gpt-4o-transcribe-diarize"}]}`), nil
				}
				fields := meetingRequestFields(t, r)
				if fields["response_format"][0] != "verbose_json" || fields["diarize"][0] != "true" || len(fields["stream"]) != 0 || fields["model"][0] != "openai/gpt-4o-transcribe-diarize" {
					t.Fatalf("fields: %v", fields)
				}
				for key := range fields {
					if strings.HasPrefix(key, "known_speaker") || key == "chunking_strategy" {
						t.Fatalf("OpenRouter reference field: %s", key)
					}
				}
				if r.Header.Get("Authorization") != "Bearer "+voiceFixtureORVoiceKey {
					t.Fatal("wrong credential")
				}
				return meetingHTTPResponse(200, fixture), nil
			})
			id := startTestMeeting(t, d)
			out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 5000, 0, meetingTestWAV(5)))
			if !out.Diarized || len(out.Segments) != 1 || out.Segments[0].Speaker != "speaker_1" || out.Meeting.Utterances != 1 || out.Meeting.Speakers != 1 {
				t.Fatalf("response: %+v", out)
			}
		})
	}
}

func TestMeetingDiarizationOneShotFallback(t *testing.T) {
	for _, rejection := range []int{400, 422} {
		t.Run(fmt.Sprint(rejection), func(t *testing.T) {
			d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenRouterVoice}, voiceSettings{Backend: "openrouter"})
			calls := 0
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/models") {
					return meetingHTTPResponse(200, `{"data":[{"id":"deepgram/nova-3"}]}`), nil
				}
				calls++
				fields := meetingRequestFields(t, r)
				if calls == 1 {
					if fields["diarize"][0] != "true" {
						t.Fatal(fields)
					}
					return meetingHTTPResponse(rejection, `{"error":"unsupported"}`), nil
				}
				if len(fields["diarize"]) != 0 || len(fields["chunking_strategy"]) != 0 || fields["response_format"][0] != "json" {
					t.Fatalf("fallback fields: %v", fields)
				}
				return meetingHTTPResponse(200, `{"text":"plain"}`), nil
			})
			id := startTestMeeting(t, d)
			for i := 0; i < 2; i++ {
				out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, i*5000, (i+1)*5000, 0, []byte("wav")))
				if out.Diarized || out.Segments[0].Speaker != "speaker_1" || out.Segments[0].Start != float64(i*5) || out.Segments[0].End != float64((i+1)*5) {
					t.Fatalf("fallback %+v", out)
				}
			}
			if calls != 3 || !d.meetings[id].unsupported {
				t.Fatalf("calls=%d unsupported=%v", calls, d.meetings[id].unsupported)
			}
		})
	}
}

func TestMeetingSpeakerlessProviders(t *testing.T) {
	for _, backend := range []string{"groq", "openrouter", "openai_api"} {
		t.Run(backend, func(t *testing.T) {
			provider := wscred.ProviderID(backend)
			if backend == "openrouter" {
				provider = wscred.ProviderOpenRouterVoice
			}
			d, _ := meetingFixture(t, []wscred.ProviderID{provider}, voiceSettings{Backend: backend, Model: "gpt-4o-transcribe"})
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/models") {
					return meetingHTTPResponse(200, `{"data":[{"id":"openai/gpt-4o-transcribe"}]}`), nil
				}
				fields := meetingRequestFields(t, r)
				if len(fields["stream"]) != 0 {
					t.Fatal("streamed meeting")
				}
				return meetingHTTPResponse(200, `{"text":"speakerless"}`), nil
			})
			id := startTestMeeting(t, d)
			out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 10000, 11000, 4000, meetingTestWAV(5)))
			if out.Diarized || len(out.Segments) != 1 || out.Segments[0].Speaker != "speaker_1" || out.Segments[0].Start != 10 || out.Segments[0].End != 11 || out.Meeting.Speakers != 1 {
				t.Fatalf("speakerless %+v", out)
			}
		})
	}
}

func TestMeetingOpenAIReferencesAndWAVRanges(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	wav := meetingTestWAV(25)
	calls := 0
	d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		fields := meetingRequestFields(t, r)
		if fields["response_format"][0] != "diarized_json" || fields["chunking_strategy"][0] != "auto" || len(fields["stream"]) != 0 || len(fields["diarize"]) != 0 {
			t.Fatalf("OpenAI fields: %v", fields)
		}
		names, refs := fields["known_speaker_names[]"], fields["known_speaker_references[]"]
		if calls == 1 {
			if len(names) != 0 || len(refs) != 0 {
				t.Fatal("first chunk references")
			}
			return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":1,"end":13,"text":"A"},{"speaker":"B","start":13,"end":16,"text":"B"},{"speaker":"C","start":16,"end":19,"text":"C"},{"speaker":"D","start":19,"end":22,"text":"D"},{"speaker":"E","start":22,"end":25,"text":"E"}]}`), nil
		}
		if len(names) != 4 || len(refs) != 4 {
			t.Fatalf("reference count %d/%d", len(names), len(refs))
		}
		starts, ends := []int{1, 13, 16, 19}, []int{11, 16, 19, 22}
		for i, ref := range refs {
			if names[i] != fmt.Sprintf("speaker_%d", i+1) || !strings.HasPrefix(ref, "data:audio/wav;base64,") {
				t.Fatalf("reference %d %s", i, names[i])
			}
			clip, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ref, "data:audio/wav;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			_, pcm, rate, align := pcm16WAV(clip)
			if rate != 100 || align != 2 || len(pcm) < 2*rate*align || len(pcm) > 10*rate*align || !bytes.Equal(pcm, wav[44+starts[i]*200:44+ends[i]*200]) {
				t.Fatalf("reference byte range %d rate=%d align=%d bytes=%d", i, rate, align, len(pcm))
			}
		}
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"speaker_1","start":0,"end":3,"text":"known reference"}]}`), nil
	})
	id := startTestMeeting(t, d)
	first := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 25000, 0, wav))
	if first.Meeting.Speakers != 5 {
		t.Fatal(first)
	}
	second := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 25000, 28000, 0, meetingTestWAV(3)))
	if second.Segments[0].Speaker != "speaker_1" || second.Meeting.Speakers != 5 {
		t.Fatalf("known identity %+v", second)
	}
	// Invalid and overlapping clips are never retained.
	for _, raw := range [][]byte{nil, []byte("not WAV"), wav[:40]} {
		m := &voiceMeeting{}
		m.captureReferences(raw, []meetingSegment{{Speaker: "A", End: 3}}, 0)
		if len(m.references) != 0 {
			t.Fatal("invalid WAV reference")
		}
	}
	m := &voiceMeeting{}
	m.captureReferences(wav, []meetingSegment{{Speaker: "A", End: 3}, {Speaker: "B", Start: 1, End: 2}}, 0)
	if len(m.references) != 0 {
		t.Fatal("overlapping speakers used for reference")
	}
}

func TestMeetingOverlapTrimOffsetAndSpeakerRemap(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	calls := 0
	d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":0,"end":2,"text":"first"},{"speaker":"B","start":2,"end":4,"text":"second"},{"speaker":"A","start":4,"end":6,"text":"third"}]}`), nil
		}
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"X","start":0,"end":2,"text":"duplicate B"},{"speaker":"Y","start":2,"end":5,"text":"old new","words":[{"start":2,"end":4,"word":"old"},{"start":4,"end":5,"word":"new"}]},{"speaker":"X","start":5,"end":6,"text":"B returns"},{"speaker":"Z","start":6,"end":8,"text":"new voice"}]}`), nil
	})
	id := startTestMeeting(t, d)
	decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 6000, 0, []byte("invalid WAV avoids references")))
	out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 6000, 10000, 4000, []byte("wav")))
	want := []meetingSegment{{Speaker: "speaker_1", Start: 6, End: 7, Text: "new"}, {Speaker: "speaker_2", Start: 7, End: 8, Text: "B returns"}, {Speaker: "speaker_3", Start: 8, End: 10, Text: "new voice"}}
	if !reflect.DeepEqual(out.Segments, want) || out.Meeting.Speakers != 3 || out.Meeting.Utterances != 5 {
		t.Fatalf("overlap %+v want %+v", out, want)
	}
	if out.Text != "new B returns new voice" {
		t.Fatalf("duplicate preview %q", out.Text)
	}
	for _, tc := range []struct {
		start, end float64
		keep       bool
	}{{0, 3, false}, {3, 6, true}, {2, 6, false}} {
		m := &voiceMeeting{diarizer: openRouterDiarizer{}}
		out := m.canonicalize([]meetingSegment{{Speaker: "A", Start: tc.start, End: tc.end, Text: "whole"}}, voiceUpload{chunkStartMS: 4000, chunkEndMS: 8000, overlapMS: 4000}, true)
		if (len(out) > 0) != tc.keep {
			t.Fatalf("majority %.1f-%.1f %+v", tc.start, tc.end, out)
		}
	}
	for _, shared := range []float64{.49, .5} {
		m := &voiceMeeting{diarizer: openRouterDiarizer{}, speakers: 1, previousChunkEndMS: 1000, tail: []meetingSegment{{Speaker: "speaker_1", End: shared}}}
		out := m.canonicalize([]meetingSegment{{Speaker: "A", End: 2.5, Text: "whole"}}, voiceUpload{chunkStartMS: 1000, chunkEndMS: 3000, overlapMS: 1000}, true)
		want := "speaker_2"
		if shared == .5 {
			want = "speaker_1"
		}
		if len(out) != 1 || out[0].Speaker != want {
			t.Fatalf("shared overlap %.2f: %+v", shared, out)
		}
	}
}

func TestMeetingOverlapAcrossVADGap(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	calls := 0
	d.voiceHTTPClient.Transport = meetingTestTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":0,"end":2,"text":"first"}]}`), nil
		}
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"B","start":0,"end":2,"text":"duplicate"},{"speaker":"B","start":2,"end":4,"text":"old new","words":[{"start":2,"end":3,"word":"old"},{"start":3,"end":4,"word":"new"}]},{"speaker":"B","start":4,"end":5,"text":"continues"}]}`), nil
	})
	id := startTestMeeting(t, d)
	// The first seal includes 1 s silence. The next VAD chunk starts at 10 s,
	// carrying the actual 0-3 s tail rather than the discarded 7-10 s silence.
	first := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 3000, 0, []byte("avoid references")))
	if len(first.Segments) != 1 || first.Segments[0].Speaker != "speaker_1" {
		t.Fatal(first)
	}
	out := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 10000, 12000, 3000, []byte("wav")))
	want := []meetingSegment{{Speaker: "speaker_1", Start: 10, End: 11, Text: "new"}, {Speaker: "speaker_1", Start: 11, End: 12, Text: "continues"}}
	if !reflect.DeepEqual(out.Segments, want) || out.Meeting.Speakers != 1 || out.Text != "new continues" {
		t.Fatalf("gap overlap: %+v want %+v", out, want)
	}
	if d.meetings[id].previousChunkEndMS != 12000 {
		t.Fatal("previous chunk end did not advance")
	}
}

func TestMeetingOverlapInconsistentPreviousEnd(t *testing.T) {
	for _, tc := range []struct {
		name       string
		previousMS float64
		want       string
	}{{"missing", 0, "speaker_2"}, {"after_start", 12000, "speaker_1"}} {
		t.Run(tc.name, func(t *testing.T) {
			m := &voiceMeeting{diarizer: openRouterDiarizer{}, speakers: 1, previousChunkEndMS: tc.previousMS, tail: []meetingSegment{{Speaker: "speaker_1", Start: 7, End: 10}}}
			out := m.canonicalize([]meetingSegment{{Speaker: "B", End: 7, Text: "whole"}}, voiceUpload{chunkStartMS: 10000, chunkEndMS: 14000, overlapMS: 3000}, true)
			if len(out) != 1 || out[0].Speaker != tc.want || out[0].Start != 10 || out[0].End != 14 {
				t.Fatalf("bounded previous end: %+v", out)
			}
		})
	}
}

func TestMeetingTargetGoneAndUploadActivity(t *testing.T) {
	d, c := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	gone := false
	d.meetingDeliver = func(string, string) error {
		if gone {
			return wsmeeting.ErrTargetGone
		}
		return wsmeeting.ErrLeadBusy
	}
	id := startTestMeeting(t, d)
	m := d.meetings[id]
	d.voiceHTTPClient.Transport = meetingTestTransport(func(*http.Request) (*http.Response, error) {
		return meetingHTTPResponse(200, `{"segments":[{"speaker":"A","start":0,"end":3,"text":"hi"}]}`), nil
	})
	c.advance(29 * time.Minute)
	decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 4000, 0, meetingTestWAV(5)))
	c.advance(time.Minute)
	if d.meetings[id] == nil {
		t.Fatal("upload did not extend inactivity")
	}
	// Automatic silence closure queued a batch while the lead was busy. The
	// next idle retries it and refuses the now handed-off target.
	gone = true
	decodeTestMeeting(t, uploadTestMeeting(t, d, id, 4000, 10000, 0, meetingTestWAV(6)))
	d.MeetingLeadIdle("lead")
	c.advance(0)
	if d.meetings[id] != nil || len(m.references) != 0 || len(m.tail) != 0 {
		t.Fatal("target gone did not wipe")
	}
}

func TestMeetingInvalidTimingAndUpstreamErrors(t *testing.T) {
	d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
	id := startTestMeeting(t, d)
	for _, fields := range []map[string]string{{"overlap_ms": "NaN"}, {"overlap_ms": "5000"}, {"chunk_start_ms": "bad"}, {"chunk_end_ms": "-1"}, {"chunk_start_ms": "10", "chunk_end_ms": "1"}} {
		fields["diarize"] = "true"
		fields["meeting_id"] = id
		r := voiceMultipartRequest(t, voicePrefix+"transcribe", fields, "a.wav", "audio/wav", []byte("wav"))
		w := httptestNewMeetingRecorder(d, r)
		if w.Code != 400 {
			t.Fatalf("timing %v status=%d", fields, w.Code)
		}
	}
}

func httptestNewMeetingRecorder(d *Daemon, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.handleVoice(w, r)
	return w
}

func TestMeetingSpeakerlessOverlapAudio(t *testing.T) {
	for _, mode := range []string{"plain", "rejected", "unexpected"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := meetingFixture(t, []wscred.ProviderID{wscred.ProviderOpenAIAPI}, voiceSettings{Backend: "openai_api"})
			id := startTestMeeting(t, d)
			if mode == "plain" {
				d.meetings[id].unsupported = true
			}
			first, second := meetingTestWAV(5), meetingTestWAV(6)
			// The second upload contains four seconds of already transcribed words.
			// Distinct PCM marks the prefix and new speech for the fake transcriber.
			for i := 44; i < len(first); i++ {
				first[i] = 1
			}
			for i := 44; i < 44+4*200; i++ {
				second[i] = 1
			}
			for i := 44 + 4*200; i < len(second); i++ {
				second[i] = 2
			}
			calls := 0
			d.voiceHTTPClient.Transport = meetingTestTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				fields := meetingRequestFields(t, r)
				audio := []byte(fields["file"][0])
				if calls == 1 {
					return meetingHTTPResponse(200, `{"text":"these overlap words"}`), nil
				}
				if fields["response_format"][0] == "diarized_json" {
					if !bytes.Equal(audio, second) {
						t.Fatal("diarization lost continuity audio")
					}
					if mode == "rejected" {
						return meetingHTTPResponse(422, `{}`), nil
					}
					return meetingHTTPResponse(200, `{"text":"these overlap words new speech"}`), nil
				}
				_, pcm, rate, align := pcm16WAV(audio)
				if rate != 100 || align != 2 || !bytes.Equal(pcm, second[44+4*200:]) {
					t.Fatalf("plain audio retained overlap: rate=%d align=%d bytes=%d", rate, align, len(pcm))
				}
				return meetingHTTPResponse(200, `{"text":"new speech"}`), nil
			})
			a := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 0, 5000, 0, first))
			// A VAD gap must not shift the new speech back toward the previous seal.
			b := decodeTestMeeting(t, uploadTestMeeting(t, d, id, 10000, 12000, 4000, second))
			want := []meetingSegment{{Speaker: "speaker_1", Start: 10, End: 12, Text: "new speech"}}
			if a.Text != "these overlap words" || b.Text != "new speech" || b.Diarized || !reflect.DeepEqual(b.Segments, want) {
				t.Fatalf("chunks: %+v %+v", a, b)
			}
			expected := 3
			if mode == "plain" {
				expected = 2
			}
			if calls != expected {
				t.Fatalf("calls=%d want %d", calls, expected)
			}
		})
	}
}
