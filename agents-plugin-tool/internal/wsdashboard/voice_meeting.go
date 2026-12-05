package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeeting"
)

const meetingInactivity = 30 * time.Minute

// AgentMeetingHost admits resident hosted top-level leads without rehydration.
// Delivery errors are adapted by the command layer to avoid a runner dependency.
type AgentMeetingHost interface {
	TopLevelLeadTarget(id string) (root, ringDir string, ok bool)
	DeliverMeetingTranscript(replyID, text string) error
}

type voiceMeeting struct {
	uploadMu           sync.Mutex // only uploads serialize; stop never waits on HTTP
	id, conversation   string
	target             resolvedVoiceTarget
	diarizer           voiceDiarizer
	unsupported        bool
	speakers           int
	tail               []meetingSegment
	previousChunkEndMS float64
	references         []meetingReference
	lastActivity       time.Time
	timerSeq           uint64
	stopTimer          func()
	cancelUpload       context.CancelFunc
}

func (d *Daemon) meetingClock() time.Time {
	if d.meetingNow != nil {
		return d.meetingNow()
	}
	return time.Now()
}

func (d *Daemon) meetingAfter(delay time.Duration, f func()) func() {
	if d.meetingAfterFunc != nil {
		return d.meetingAfterFunc(delay, f)
	}
	t := time.AfterFunc(delay, f)
	return func() { t.Stop() }
}

// initMeetingsLocked also supports small route fixtures without StartDaemon.
func (d *Daemon) initMeetingsLocked() {
	if d.meetingHub != nil || d.meetingsClosed {
		return
	}
	d.meetings = make(map[string]*voiceMeeting)
	d.meetingHub = wsmeeting.NewHub(wsmeeting.Options{
		Deliver: d.meetingDeliver, AlarmPending: d.meetingAlarmPending,
		OnTargetGone: d.wipeConversationMeeting,
		Now:          d.meetingClock, AfterFunc: d.meetingAfter, Log: d.log,
	})
}

func (d *Daemon) touchMeetingLocked(m *voiceMeeting) {
	m.lastActivity = d.meetingClock()
	m.timerSeq++
	seq := m.timerSeq
	if m.stopTimer != nil {
		m.stopTimer()
	}
	m.stopTimer = d.meetingAfter(meetingInactivity, func() {
		d.meetingMu.Lock()
		defer d.meetingMu.Unlock()
		if d.meetings[m.id] != m || m.timerSeq != seq {
			return
		}
		d.endMeetingLocked(m, "timeout")
	})
}

// Registry removal is the ended-id tombstone: no audio or id history persists.
func (d *Daemon) wipeMeetingLocked(m *voiceMeeting) {
	delete(d.meetings, m.id)
	if m.stopTimer != nil {
		m.stopTimer()
		m.stopTimer = nil
	}
	if m.cancelUpload != nil {
		m.cancelUpload()
		m.cancelUpload = nil
	}
	m.references = nil
	m.tail = nil
	m.previousChunkEndMS = 0
	m.target.apiKey = wscred.Secret{}
}

func (d *Daemon) endMeetingLocked(m *voiceMeeting, reason string) {
	d.wipeMeetingLocked(m)
	d.meetingHub.End(m.id, reason)
}

func (d *Daemon) wipeConversationMeeting(replyID string) {
	d.meetingMu.Lock()
	defer d.meetingMu.Unlock()
	for _, m := range d.meetings {
		if m.conversation == replyID {
			d.wipeMeetingLocked(m)
		}
	}
}

func (d *Daemon) MeetingLeadIdle(replyID string) {
	d.meetingMu.Lock()
	h := d.meetingHub
	d.meetingMu.Unlock()
	if h != nil {
		h.OnLeadIdle(replyID)
	}
}

func (d *Daemon) MeetingLeadClosed(replyID string) {
	// Close can run on the runner loop. Neither cleanup nor Hub calls the runner.
	d.meetingMu.Lock()
	for _, m := range d.meetings {
		if m.conversation == replyID {
			d.wipeMeetingLocked(m)
		}
	}
	h := d.meetingHub
	d.meetingMu.Unlock()
	if h != nil {
		h.OnLeadClosed(replyID)
	}
}

func (d *Daemon) closeMeetings() {
	d.meetingMu.Lock()
	defer d.meetingMu.Unlock()
	d.meetingsClosed = true
	for _, m := range d.meetings {
		d.wipeMeetingLocked(m)
	}
	if d.meetingHub != nil {
		d.meetingHub.Close()
	}
}

func newMeetingID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (d *Daemon) resolveMeetingTarget(ctx context.Context) (resolvedVoiceTarget, voiceDiarizer, int, string) {
	settings := d.readVoiceSettings()
	if d.credentials != nil {
		if _, err := d.resolveOpenRouterVoiceCredential(ctx, settings.effectiveOpenRouterSharedKey()); err == nil {
			catalog := d.voiceOpenRouterCatalog(ctx)
			model := meetingOpenRouterModel(settings.OpenRouterModel, catalog.Models)
			if model != "" {
				t, status, code := d.resolveVoiceTarget(ctx, string(wscred.ProviderOpenRouter), model)
				return t, openRouterDiarizer{}, status, code
			}
		}
		if _, err := d.credentials.Credential(ctx, wscred.Request{Provider: wscred.ProviderOpenAIAPI}); err == nil {
			t, status, code := d.resolveVoiceTarget(ctx, string(wscred.ProviderOpenAIAPI), "gpt-4o-transcribe-diarize")
			return t, openAIDiarizer{}, status, code
		}
	}
	t, status, code := d.resolveVoiceTarget(ctx, "", "")
	t.streaming = false
	return t, plainDiarizer{}, status, code
}

func meetingOpenRouterModel(configured string, models []VoiceOpenRouterModel) string {
	for _, wanted := range []string{configured, "openai/gpt-4o-transcribe-diarize", "elevenlabs/scribe-v2", "deepgram/nova-3"} {
		for _, m := range models {
			if m.ID == wanted && m.Diarize {
				return wanted
			}
		}
	}
	for _, m := range models {
		if m.Diarize {
			return m.ID
		}
	}
	return ""
}

func meetingEnded(w http.ResponseWriter) { voiceError(w, http.StatusGone, "meeting_ended") }
