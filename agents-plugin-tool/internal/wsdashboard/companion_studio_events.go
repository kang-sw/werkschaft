package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const companionStudioEventCap = 24

// SSE event names. The publisher names each event explicitly; it is never
// derived from the payload, so a non-clip event cannot be mislabelled.
const (
	companionStudioClipUpdated  = "clip-v2-updated"
	companionStudioClipError    = "clip-v2-error"
	companionStudioSMUpdated    = "state-machine-updated"
	companionStudioSMError      = "state-machine-error"
	companionStudioCaptureEvent = "studio-capture"
)

// companionStudioClipEventName keeps the clip-event naming by outcome.
func companionStudioClipEventName(event companionStudioEvent) string {
	if event.Error != "" {
		return companionStudioClipError
	}
	return companionStudioClipUpdated
}

type companionStudioEvent struct {
	PackID   string          `json:"pack_id"`
	Key      string          `json:"key"`
	Path     string          `json:"path,omitempty"`
	ETag     string          `json:"etag"`
	Source   string          `json:"source,omitempty"`
	Clip     json.RawMessage `json:"clip,omitempty"`
	Error    string          `json:"error,omitempty"`
	Warnings []string        `json:"warnings,omitempty"`
}

type companionStudioEventRecord struct {
	seq  int64
	name string
	data []byte
}
type companionStudioEventHub struct {
	mu            sync.Mutex
	seq           int64
	ring          []companionStudioEventRecord
	wake          chan struct{}
	clients       int
	disconnectGen uint64
	stopTimer     *time.Timer
}

func (d *Daemon) companionStudioHub(id string) *companionStudioEventHub {
	s := &d.companionStudio
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events == nil {
		s.events = map[string]*companionStudioEventHub{}
	}
	if s.events[id] == nil {
		s.events[id] = &companionStudioEventHub{wake: make(chan struct{})}
	}
	return s.events[id]
}

func (h *companionStudioEventHub) since(seq int64) (int64, []companionStudioEventRecord, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var records []companionStudioEventRecord
	for _, rec := range h.ring {
		if rec.seq > seq {
			records = append(records, rec)
		}
	}
	return h.seq, records, h.wake
}

// publish appends one named record and wakes every stream. It reports the
// connected stream count at publication time.
func (h *companionStudioEventHub) publish(name string, data []byte) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	h.ring = append(h.ring, companionStudioEventRecord{h.seq, name, data})
	if len(h.ring) > companionStudioEventCap {
		h.ring = append([]companionStudioEventRecord(nil), h.ring[len(h.ring)-companionStudioEventCap:]...)
	}
	close(h.wake)
	h.wake = make(chan struct{})
	return h.clients
}

func (d *Daemon) publishCompanionStudio(name string, event companionStudioEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	d.companionStudioHub(event.PackID).publish(name, data)
	state := &d.companionStudio
	state.mu.Lock()
	if binding := state.byPack[event.PackID]; binding != nil {
		path := event.Path
		if path == "" {
			path = companionClipV2File(event.Key)
		}
		if event.Error == "" {
			delete(binding.validation, path)
		} else {
			if binding.validation == nil {
				binding.validation = map[string]string{}
			}
			binding.validation[path] = event.Error
		}
	}
	state.mu.Unlock()
}

// Clearing one repaired/deleted path must leave sibling failures visible.
func (d *Daemon) clearCompanionStudioValidation(id, path string) {
	state := &d.companionStudio
	state.mu.Lock()
	defer state.mu.Unlock()
	if binding := state.byPack[id]; binding != nil {
		delete(binding.validation, path)
	}
}

func (d *Daemon) companionStudioScanFailed(id, rev string, err error) error {
	d.publishCompanionStudio(companionStudioClipError, companionStudioEvent{
		PackID: id, Path: companionClipsV2DirName + "/", ETag: rev, Source: "agent", Error: err.Error(),
	})
	return err
}

func (d *Daemon) companionStudioSaved(id, key, source string) {
	// Notify holds scanMu through snapshot installation and publication. Keep a
	// saved snapshot in that same order so a late PUT echo cannot roll back SSE.
	d.companionPacks.scanMu.Lock()
	defer d.companionPacks.scanMu.Unlock()
	snapshot := d.companionPacks.active.Load()
	if snapshot == nil {
		return
	}
	pack := snapshot.byID[id]
	if pack == nil {
		return
	}
	if clip, err := pack.fileBytes(companionClipV2File(key), false); err == nil {
		checked, _ := validateCompanionClipV2(clip, key)
		d.publishCompanionStudio(companionStudioClipUpdated, companionStudioEvent{PackID: id, Key: key, ETag: pack.info.Rev, Source: source, Clip: clip, Warnings: checked.Warnings})
	}
}

func (d *Daemon) handleCompanionStudioEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	id := r.URL.Query().Get("pack_id")
	snapshot := d.companionPacks.active.Load()
	if snapshot == nil || !companionPackID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	if err := companionStudioAuthorable(snapshot.byID[id]); err != nil {
		companionClipFail(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		companionWriteError(w, 500, "streaming unavailable")
		return
	}
	h := d.companionStudioHub(id)
	h.mu.Lock()
	if h.clients >= 16 {
		h.mu.Unlock()
		companionWriteError(w, 429, "too many Studio streams")
		return
	}
	h.clients++
	h.disconnectGen++
	if h.stopTimer != nil {
		h.stopTimer.Stop()
		h.stopTimer = nil
	}
	seq := h.seq
	h.mu.Unlock()
	defer d.companionStudioDisconnected(id, h)
	if last, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && last >= 0 && last <= seq {
		seq = last
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()
	for {
		next, records, wake := h.since(seq)
		for _, rec := range records {
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", rec.seq, rec.name, rec.data); err != nil {
				return
			}
		}
		if len(records) > 0 {
			flusher.Flush()
		}
		seq = next
		select {
		case <-d.stop:
			return
		case <-r.Context().Done():
			return
		case <-wake:
		}
	}
}

// companionStudioDisconnected owns only the bounded last-viewer grace timer.
func (d *Daemon) companionStudioDisconnected(id string, h *companionStudioEventHub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients--
	if h.clients != 0 {
		return
	}
	h.disconnectGen++
	gen := h.disconnectGen
	if h.stopTimer != nil {
		h.stopTimer.Stop()
		h.stopTimer = nil
	}
	select {
	case <-d.stop:
		return
	default:
	}
	h.stopTimer = time.AfterFunc(d.companionStudioStopGrace(), func() {
		d.stopDisconnectedCompanionStudio(id, h, gen)
	})
}

func (d *Daemon) stopDisconnectedCompanionStudio(id string, h *companionStudioEventHub, gen uint64) {
	select {
	case <-d.stop:
		return
	default:
	}
	// Lock order is always studio state before the per-pack event hub.
	d.companionStudio.mu.Lock()
	h.mu.Lock()
	if h.clients != 0 || h.disconnectGen != gen {
		h.mu.Unlock()
		d.companionStudio.mu.Unlock()
		return
	}
	h.stopTimer = nil
	replyID := ""
	if binding := d.companionStudio.byPack[id]; binding != nil {
		replyID = binding.session.ReplyID
	}
	h.mu.Unlock()
	d.companionStudio.mu.Unlock()
	select {
	case <-d.stop:
		return
	default:
	}
	if hook := d.companionStudioGuardedStopHook.Load(); hook != nil && *hook != nil && replyID != "" {
		(*hook)(replyID, func(stop func()) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.clients == 0 && h.disconnectGen == gen {
				stop()
			}
		})
		return
	}
	if hook := d.companionStudioStopHook.Load(); hook != nil && *hook != nil && replyID != "" {
		(*hook)(replyID)
	}
}

func (d *Daemon) cancelCompanionStudioStops() {
	d.companionStudio.mu.Lock()
	defer d.companionStudio.mu.Unlock()
	for _, h := range d.companionStudio.events {
		h.mu.Lock()
		h.disconnectGen++
		if h.stopTimer != nil {
			h.stopTimer.Stop()
			h.stopTimer = nil
		}
		h.mu.Unlock()
	}
}

// publishCompanionStudioCapture names the event independently of clip updates.
func (d *Daemon) publishCompanionStudioCapture(packID, captureID string, opts CompanionStudioCaptureOptions, view string, multi bool) int {
	return d.publishCompanionStudioCaptureAt(packID, captureID, opts, view, multi, time.Time{})
}

// publishCompanionStudioCaptureAt is publishCompanionStudioCapture with the
// waiter's absolute deadline carried on layered commands only: the browser
// computes its remaining budget from deadline_unix_ms on receipt and
// enforces that elapsed budget (capped by the existing 30s multi-frame wait)
// across queueing, replay, sampling and upload. A zero deadline omits it.
func (d *Daemon) publishCompanionStudioCaptureAt(packID, captureID string, opts CompanionStudioCaptureOptions, view string, multi bool, deadline time.Time) int {
	payload := map[string]any{"capture_id": captureID, "issued_ms": time.Now().UnixMilli(), "hide_props": opts.HideProps}
	if multi {
		if opts.Frames != nil {
			payload["frames"] = *opts.Frames
		}
		if opts.TimesSec != nil {
			payload["times_sec"] = opts.TimesSec
		}
		if opts.StartSec != nil {
			payload["start_sec"] = *opts.StartSec
		}
		if opts.EndSec != nil {
			payload["end_sec"] = *opts.EndSec
		}
		payload["view"] = view
	} else if opts.View != "" {
		payload["view"] = opts.View
	}
	if opts.Overlay == "skeletal_trace" {
		steps, bones := 12, opts.TraceBones
		if opts.TraceSteps != nil {
			steps = *opts.TraceSteps
		}
		if bones == "" {
			bones = "key"
		}
		payload["overlay"], payload["trace_steps"], payload["trace_bones"] = "skeletal_trace", steps, bones
	}
	if opts.Layered {
		payload["layered"] = true
		if opts.LayeredEvents != nil {
			payload["layered_events"] = opts.LayeredEvents
		}
		if opts.LayeredPreset != "" {
			payload["layered_preset"] = opts.LayeredPreset
		}
		if opts.LayeredDurationSec != nil {
			payload["layered_duration_sec"] = *opts.LayeredDurationSec
		}
		if !deadline.IsZero() {
			payload["deadline_unix_ms"] = deadline.UnixMilli()
		}
	}
	data, _ := json.Marshal(payload)
	return d.companionStudioHub(packID).publish(companionStudioCaptureEvent, data)
}
