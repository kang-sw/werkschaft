package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeeting"
)

type meetingWord struct {
	Start, End float64
	Text       string
}
type meetingSegment struct {
	Speaker string  `json:"speaker"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	words   []meetingWord
}
type meetingReference struct {
	name string
	wav  []byte
}
type diarizerField struct{ name, value string }

// Provider wire contracts stay separate from speaker continuity and delivery.
type voiceDiarizer interface {
	fields([]meetingReference) []diarizerField
	references() bool
	diarized() bool
}
type openRouterDiarizer struct{}

func (openRouterDiarizer) fields([]meetingReference) []diarizerField {
	return []diarizerField{{"response_format", "verbose_json"}, {"diarize", "true"}}
}
func (openRouterDiarizer) references() bool { return false }
func (openRouterDiarizer) diarized() bool   { return true }

type openAIDiarizer struct{}

func (openAIDiarizer) fields(refs []meetingReference) []diarizerField {
	f := []diarizerField{{"response_format", "diarized_json"}, {"chunking_strategy", "auto"}}
	for i, ref := range refs {
		if i == 4 {
			break
		}
		f = append(f, diarizerField{"known_speaker_names[]", ref.name}, diarizerField{"known_speaker_references[]", "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(ref.wav)})
	}
	return f
}
func (openAIDiarizer) references() bool { return true }
func (openAIDiarizer) diarized() bool   { return true }

type plainDiarizer struct{}

func (plainDiarizer) fields([]meetingReference) []diarizerField {
	return []diarizerField{{"response_format", "json"}}
}
func (plainDiarizer) references() bool { return false }
func (plainDiarizer) diarized() bool   { return false }

func buildMeetingMultipart(up voiceUpload, target resolvedVoiceTarget, adapter voiceDiarizer, refs []meetingReference) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, up.filename))
	hdr.Set("Content-Type", up.contentType)
	fw, err := mw.CreatePart(hdr)
	if err != nil {
		return nil, "", err
	}
	if _, err = fw.Write(up.audio); err != nil {
		return nil, "", err
	}
	fields := append([]diarizerField{{"model", target.model}}, adapter.fields(refs)...)
	if langs := parseVoiceLanguages(up.language); len(langs) > 0 {
		if target.languageField == "languages" {
			for _, lang := range langs {
				fields = append(fields, diarizerField{"languages", lang})
			}
		} else {
			fields = append(fields, diarizerField{"language", langs[0]})
		}
	}
	for _, field := range fields {
		if err := mw.WriteField(field.name, field.value); err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return &buf, mw.FormDataContentType(), nil
}

type providerMeetingPart struct {
	Speaker      any                   `json:"speaker"`
	SpeakerLabel any                   `json:"speaker_label"`
	Start        float64               `json:"start"`
	End          float64               `json:"end"`
	Text         string                `json:"text"`
	Word         string                `json:"word"`
	Words        []providerMeetingPart `json:"words"`
}

func (p providerMeetingPart) label() string {
	label := p.Speaker
	if label == nil || label == "" {
		label = p.SpeakerLabel
	}
	switch v := label.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprint(v)
	default:
		return ""
	}
}
func validMeetingTimes(start, end float64) bool {
	return !math.IsNaN(start) && !math.IsNaN(end) && !math.IsInf(start, 0) && !math.IsInf(end, 0) && start >= 0 && end >= start
}

func normalizeMeeting(raw []byte, duration float64, allowDiarized bool) (string, []meetingSegment, bool, error) {
	var response struct {
		Text       string                `json:"text"`
		Segments   []providerMeetingPart `json:"segments"`
		Utterances []providerMeetingPart `json:"utterances"`
		Words      []providerMeetingPart `json:"words"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return "", nil, false, err
	}
	parts := response.Segments
	if len(parts) == 0 {
		parts = response.Utterances
	}
	words := false
	if len(parts) == 0 {
		parts, words = response.Words, true
	}
	segs := make([]meetingSegment, 0, len(parts))
	var allText []string
	unlabeled := false
	for _, p := range parts {
		text := strings.TrimSpace(p.Text)
		if text == "" {
			text = strings.TrimSpace(p.Word)
		}
		if text != "" {
			allText = append(allText, text)
			unlabeled = unlabeled || p.label() == ""
		}
		if !allowDiarized || p.label() == "" || !validMeetingTimes(p.Start, p.End) || p.End <= p.Start || text == "" {
			continue
		}
		s := meetingSegment{Speaker: p.label(), Start: p.Start, End: p.End, Text: text}
		if words {
			s.words = []meetingWord{{p.Start, p.End, text}}
		} else {
			for _, w := range p.Words {
				wt := strings.TrimSpace(w.Text)
				if wt == "" {
					wt = strings.TrimSpace(w.Word)
				}
				if wt != "" && validMeetingTimes(w.Start, w.End) {
					s.words = append(s.words, meetingWord{w.Start, w.End, wt})
				}
			}
		}
		if words && len(segs) > 0 && segs[len(segs)-1].Speaker == s.Speaker {
			last := &segs[len(segs)-1]
			last.End = s.End
			last.Text += " " + s.Text
			last.words = append(last.words, s.words...)
		} else {
			segs = append(segs, s)
		}
	}
	text := response.Text
	if text == "" {
		text = strings.Join(allText, " ")
	}
	if len(segs) == 0 || unlabeled {
		segs = make([]meetingSegment, 0, 1)
		if strings.TrimSpace(text) != "" {
			segs = append(segs, meetingSegment{Speaker: "speaker_1", End: duration, Text: text})
		}
		return text, segs, false, nil
	}
	sort.SliceStable(segs, func(i, j int) bool { return segs[i].Start < segs[j].Start })
	return text, segs, true, nil
}

func (d *Daemon) meetingUpstream(ctx context.Context, up voiceUpload, target resolvedVoiceTarget, adapter voiceDiarizer, refs []meetingReference) ([]byte, int, error) {
	body, contentType, err := buildMeetingMultipart(up, target, adapter, refs)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(target.baseURL, "/")+"/audio/transcriptions", body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	if token := target.apiKey.Reveal(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := d.voiceHTTPClient
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, resp.StatusCode, nil
	}
	raw, err := readBounded(resp.Body, maxVoiceResponse)
	return raw, resp.StatusCode, err
}

// Plain responses have no word times, so remove the repeated audio rather
// than moving a timestamp while retaining its transcript.
func trimSpeakerlessMeetingUpload(up voiceUpload) (voiceUpload, error) {
	if up.overlapMS == 0 {
		return up, nil
	}
	format, pcm, rate, align := pcm16WAV(up.audio)
	if rate == 0 || align == 0 {
		return up, errors.New("invalid meeting WAV")
	}
	frames := up.overlapMS / 1000 * float64(rate)
	if frames >= float64(len(pcm)/align) {
		return up, errors.New("overlap exceeds meeting audio")
	}
	clip := pcm[int(frames)*align:]
	wav := make([]byte, 44+len(clip))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	copy(wav[20:36], format[:16])
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(clip)))
	copy(wav[44:], clip)
	up.audio, up.overlapMS = wav, 0
	return up, nil
}

func (d *Daemon) handleMeetingTranscribe(w http.ResponseWriter, r *http.Request, up voiceUpload) {
	d.meetingMu.Lock()
	m := d.meetings[up.meetingID]
	d.meetingMu.Unlock()
	if m == nil {
		meetingEnded(w)
		return
	}
	if up.meetingTimingInvalid || !validMeetingTimes(up.chunkStartMS, up.chunkEndMS) || !validMeetingTimes(0, up.overlapMS) || up.overlapMS > 4000 || up.overlapMS > up.chunkStartMS {
		voiceError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	m.uploadMu.Lock()
	defer m.uploadMu.Unlock()
	d.meetingMu.Lock()
	if d.meetings[m.id] != m {
		d.meetingMu.Unlock()
		meetingEnded(w)
		return
	}
	d.touchMeetingLocked(m)
	ctx, cancel := context.WithTimeout(r.Context(), voiceUpstreamTimeout)
	m.cancelUpload = cancel
	target, adapter := m.target, m.diarizer
	refs := append([]meetingReference(nil), m.references...)
	if m.unsupported {
		adapter = plainDiarizer{}
	}
	d.meetingMu.Unlock()
	defer cancel()
	transcribe := func() ([]byte, int, error) {
		if !adapter.diarized() {
			trimmed, err := trimSpeakerlessMeetingUpload(up)
			if err != nil {
				return nil, http.StatusBadRequest, nil
			}
			up = trimmed
		}
		return d.meetingUpstream(ctx, up, target, adapter, refs)
	}
	raw, status, err := transcribe()
	if err == nil && adapter.diarized() && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		d.meetingMu.Lock()
		if d.meetings[m.id] != m {
			d.meetingMu.Unlock()
			meetingEnded(w)
			return
		}
		m.unsupported = true
		d.meetingMu.Unlock()
		adapter = plainDiarizer{}
		raw, status, err = transcribe()
	}
	// A provider can accept diarization fields but still return plain text.
	// Retry only that overlapping chunk, using new audio and the plain format.
	if err == nil && status >= 200 && status < 300 && adapter.diarized() && up.overlapMS > 0 {
		_, _, diarized, normalizeErr := normalizeMeeting(raw, (up.chunkEndMS-up.chunkStartMS+up.overlapMS)/1000, true)
		if normalizeErr == nil && !diarized {
			adapter = plainDiarizer{}
			raw, status, err = transcribe()
		}
	}

	d.meetingMu.Lock()
	if d.meetings[m.id] != m {
		d.meetingMu.Unlock()
		meetingEnded(w)
		return
	}
	m.cancelUpload = nil
	if err != nil {
		d.meetingMu.Unlock()
		code, status := "upstream_unreachable", http.StatusBadGateway
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			code, status = "upstream_timeout", http.StatusGatewayTimeout
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		voiceError(w, status, code)
		return
	}
	if status < 200 || status >= 300 {
		d.meetingMu.Unlock()
		status, code := mapVoiceUpstreamStatus(status)
		voiceError(w, status, code)
		return
	}
	_, segs, diarized, err := normalizeMeeting(raw, (up.chunkEndMS-up.chunkStartMS+up.overlapMS)/1000, adapter.diarized())
	if err != nil {
		d.meetingMu.Unlock()
		voiceError(w, http.StatusBadGateway, "invalid_upstream_response")
		return
	}
	segs = m.canonicalize(segs, up, diarized)
	if adapter.references() && diarized {
		m.captureReferences(up.audio, segs, (up.chunkStartMS-up.overlapMS)/1000)
	}
	lines := make([]wsmeeting.Segment, 0, len(segs))
	texts := make([]string, 0, len(segs))
	for _, s := range segs {
		lines = append(lines, wsmeeting.Segment{Speaker: s.Speaker, Start: s.Start, End: s.End, Text: s.Text})
		texts = append(texts, s.Text)
	}
	utterances := d.meetingHub.Append(m.id, lines, up.chunkEndMS/1000, diarized)
	speakers := m.speakers
	// Slow response readers must not prevent stop, close, or another meeting.
	d.meetingMu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		Text     string           `json:"text"`
		Diarized bool             `json:"diarized"`
		Segments []meetingSegment `json:"segments"`
		Meeting  struct {
			Utterances int `json:"utterances"`
			Speakers   int `json:"speakers"`
		} `json:"meeting"`
	}{Text: strings.Join(texts, " "), Diarized: diarized, Segments: segs, Meeting: struct {
		Utterances int `json:"utterances"`
		Speakers   int `json:"speakers"`
	}{utterances, speakers}})
}
