package wsdashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

const companionStudioCaptureMax = 8 << 20
const companionStudioCaptureWait = 15 * time.Second

// CompanionStudioCaptureMetadata is immutable server-owned attachment provenance.
// Browser context posts cannot populate or replace it.
type CompanionStudioCaptureMetadata struct {
	Overlay     string    `json:"overlay,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	View        string    `json:"view,omitempty"`
	FrameCount  int       `json:"frame_count,omitempty"`
	FrameTimesS []float64 `json:"frame_times_s,omitempty"`
	Note        string    `json:"note,omitempty"`

	Layered                bool                          `json:"layered,omitempty"`
	LayeredEvents          []CompanionStudioLayeredEvent `json:"layered_events,omitempty"`
	LayeredEventsTruncated bool                          `json:"layered_events_truncated,omitempty"`

	CaptureID      string  `json:"capture_id"`
	Filename       string  `json:"filename"`
	AttachmentPath string  `json:"attachment_path"`
	AttachmentURL  string  `json:"attachment_url"`
	CapturedAt     string  `json:"captured_at"`
	ClipKey        string  `json:"clip_key"`
	Playhead       float64 `json:"playhead_s"`
	ContextRev     int64   `json:"context_rev"`
	HideProps      bool    `json:"hide_props"`
	FocusSource    string  `json:"focus_source"`
}

// CompanionStudioCaptureResult reports a browser capture without creating a turn.
type CompanionStudioCaptureResult struct {
	Overlay     string    `json:"overlay,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	View        string    `json:"view,omitempty"`
	FrameCount  int       `json:"frame_count,omitempty"`
	FrameTimesS []float64 `json:"frame_times_s,omitempty"`

	Layered                bool                          `json:"layered,omitempty"`
	LayeredEvents          []CompanionStudioLayeredEvent `json:"layered_events,omitempty"`
	LayeredEventsTruncated bool                          `json:"layered_events_truncated,omitempty"`

	Connected      bool    `json:"connected"`
	Captured       bool    `json:"captured"`
	CaptureID      string  `json:"capture_id,omitempty"`
	Filename       string  `json:"filename,omitempty"`
	AttachmentPath string  `json:"attachment_path,omitempty"`
	AttachmentURL  string  `json:"attachment_url,omitempty"`
	Width          int     `json:"width,omitempty"`
	Height         int     `json:"height,omitempty"`
	ClipKey        string  `json:"clip_key"`
	Playhead       float64 `json:"playhead_s"`
	HideProps      bool    `json:"hide_props"`
	FocusSource    string  `json:"focus_source"`
	Note           string  `json:"note,omitempty"`
}

type companionStudioCaptureWaiter struct {
	done       chan CompanionStudioCaptureResult
	deadline   time.Time
	hideProps  bool
	multiFrame bool
	trace      bool
	layered    bool
	// layeredDurationSec is the validated simulation horizon; layered upload
	// timelines are re-checked against it before the waiter is claimed.
	layeredDurationSec float64
}

// companionStudioCaptureTimer has a per-daemon test seam for event-driven expiry.
func (s *companionStudioState) companionStudioCaptureTimer(wait time.Duration) (<-chan time.Time, func()) {
	if s.captureTimer != nil {
		return s.captureTimer(wait)
	}
	timer := time.NewTimer(wait)
	return timer.C, func() { timer.Stop() }
}

// CompanionStudioCapture asks the bound Studio stage for one 4-View PNG.
func (d *Daemon) CompanionStudioCapture(ctx context.Context, replyID string, opts CompanionStudioCaptureOptions) (CompanionStudioCaptureResult, error) {
	effectiveView, multiFrame, err := ValidateCompanionStudioCaptureOptions(opts)
	if err != nil {
		return CompanionStudioCaptureResult{}, err
	}
	hideProps := opts.HideProps
	wait := companionStudioCaptureWait
	if multiFrame {
		wait = 30 * time.Second
	}
	session, _, _, err := d.companionStudioBinding(replyID)
	if err != nil {
		return CompanionStudioCaptureResult{}, err
	}
	if _, err := d.companionStudioPack(session.PackID); err != nil {
		return CompanionStudioCaptureResult{}, err
	}
	result := CompanionStudioCaptureResult{HideProps: hideProps, Layered: opts.Layered}
	if d.companionStudioClients(session.PackID) == 0 {
		result.Note = "no Rig Studio tab is connected for this pack; open the Studio stage"
		return result, nil
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return result, err
	}
	id := hex.EncodeToString(raw[:])
	waiter := &companionStudioCaptureWaiter{done: make(chan CompanionStudioCaptureResult, 1), deadline: time.Now().Add(wait), hideProps: hideProps, multiFrame: multiFrame, trace: opts.Overlay == "skeletal_trace", layered: opts.Layered, layeredDurationSec: companionStudioLayeredHorizon(opts)}
	state := &d.companionStudio
	state.mu.Lock()
	b := state.byReply[replyID]
	if b == nil || b.session != session {
		state.mu.Unlock()
		return result, errors.New("Studio session changed")
	}
	if b.captureWaiters == nil {
		b.captureWaiters = map[string]*companionStudioCaptureWaiter{}
	}
	// Keep pending requests bounded even when multiple agents inspect together.
	if len(b.captureWaiters) >= 16 {
		state.mu.Unlock()
		return result, errors.New("too many pending Studio captures")
	}
	b.captureWaiters[id] = waiter
	state.mu.Unlock()
	defer func() { state.mu.Lock(); delete(b.captureWaiters, id); state.mu.Unlock() }()
	timer, stop := state.companionStudioCaptureTimer(wait)
	defer stop()
	result.Connected, result.CaptureID = true, id
	if d.publishCompanionStudioCaptureAt(session.PackID, id, opts, effectiveView, multiFrame, waiter.deadline) == 0 {
		result.Connected, result.Note = false, "the Rig Studio stage disconnected before capture"
		return result, nil
	}
	select {
	case captured := <-waiter.done:
		return captured, nil
	case <-timer:
		// Delete under the same lock as the upload claim, before reporting expiry.
		state.mu.Lock()
		delete(b.captureWaiters, id)
		state.mu.Unlock()
		result.Note = fmt.Sprintf("the Rig Studio stage did not capture within %d seconds", int(wait/time.Second))
		return result, nil
	case <-ctx.Done():
		return result, ctx.Err()
	case <-d.stop:
		return result, errors.New("dashboard stopped")
	}
}

type companionStudioCaptureUpload struct {
	render                                  CompanionStudioCaptureResult
	hasRenderMeta                           bool
	packID, replyID, captureID, focusSource string
	hideProps                               bool
	png                                     []byte
	// Layered upload metadata (multipart fields layered, layered_events,
	// layered_events_truncated, layered_error). hasLayeredError marks the
	// explicit-failure form, which carries no PNG.
	layered          bool
	layeredEvents    []CompanionStudioLayeredEvent
	hasLayeredEvents bool
	layeredTruncated bool
	layeredError     string
	hasLayeredError  bool
}

// Read multipart sequentially: ParseMultipartForm may spill unclaimed bytes to disk.
func companionStudioReadCapture(w http.ResponseWriter, r *http.Request) (companionStudioCaptureUpload, int, string) {
	var up companionStudioCaptureUpload
	fields := r.URL.Query()
	r.Body = http.MaxBytesReader(w, r.Body, companionStudioCaptureMax+(16<<10)+(64<<10))
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return up, 415, "PNG or multipart upload required"
	}
	if media == "multipart/form-data" {
		reader, err := r.MultipartReader()
		if err != nil {
			return up, 400, "invalid multipart capture"
		}
		for count := 0; ; count++ {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil || count >= 24 {
				return up, 400, "invalid multipart capture"
			}
			limit := int64(1024)
			switch part.FormName() {
			case "image":
				limit = companionStudioCaptureMax
			case "layered_events":
				limit = companionStudioLayeredEventsMaxBytes
			case "layered_error":
				limit = companionStudioLayeredErrorMaxBytes
			}
			data, err := io.ReadAll(io.LimitReader(part, limit+1))
			if err != nil || int64(len(data)) > limit {
				return up, 413, "capture upload too large"
			}
			if part.FormName() == "image" {
				if up.png != nil {
					return up, 400, "one capture image is required"
				}
				up.png = data
			} else {
				fields.Set(part.FormName(), string(data))
			}
		}
	} else if media == "image/png" {
		up.png, err = io.ReadAll(io.LimitReader(r.Body, companionStudioCaptureMax+1))
		if err != nil || len(up.png) > companionStudioCaptureMax {
			return up, 413, "capture upload too large"
		}
	} else {
		return up, 415, "PNG or multipart upload required"
	}
	up.packID, up.replyID, up.captureID, up.focusSource = fields.Get("pack_id"), fields.Get("reply_id"), fields.Get("capture_id"), fields.Get("focus_source")
	if value := fields.Get("hide_props"); value != "" {
		up.hideProps, err = strconv.ParseBool(value)
		if err != nil {
			return up, 400, "invalid hide_props"
		}
	}
	if !companionPackID.MatchString(up.packID) || len(up.captureID) > 64 || len(up.focusSource) > 64 || len(up.replyID) > 128 {
		return up, 400, "invalid capture metadata"
	}

	switch fields.Get("overlay") {
	case "", "none":
	case "skeletal_trace":
		up.render.Overlay = "skeletal_trace"
	default:
		return up, 400, "invalid overlay"
	}
	rawMode, rawView := fields.Get("mode"), fields.Get("view")
	rawCount, rawTimes := fields.Get("frame_count"), fields.Get("frame_times_s")
	up.hasRenderMeta = rawMode != "" || rawView != "" || rawCount != "" || rawTimes != ""
	if fields.Has("mode") && rawMode != "single" && rawMode != "sequence" {
		return up, 400, "invalid mode"
	}
	if fields.Has("view") && (rawView == "" || !companionStudioCaptureViewValid(rawView)) {
		return up, 400, "invalid view"
	}
	up.render.Mode, up.render.View = rawMode, rawView
	if fields.Has("frame_count") {
		n, err := strconv.Atoi(rawCount)
		if err != nil || n < 1 || n > 12 {
			return up, 400, "invalid frame_count"
		}
		up.render.FrameCount = n
	}
	if fields.Has("frame_times_s") {
		var values []json.RawMessage
		if json.Unmarshal([]byte(rawTimes), &values) != nil || values == nil || len(values) > 12 {
			return up, 400, "invalid frame_times_s"
		}
		up.render.FrameTimesS = make([]float64, len(values))
		for i, raw := range values {
			var n float64
			if string(raw) == "null" || json.Unmarshal(raw, &n) != nil || !companionStudioCaptureTimeValid(n) {
				return up, 400, "invalid frame_times_s"
			}
			up.render.FrameTimesS[i] = n
		}
	}
	note := strings.Join(strings.FieldsFunc(fields.Get("note"), func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	if len([]rune(note)) > 512 {
		return up, 400, "note too long"
	}
	up.render.Note = note
	if err := parseCompanionStudioLayeredUpload(&up, fields, media); err != nil {
		return up, 400, err.Error()
	}
	return up, 0, ""
}

// parseCompanionStudioLayeredUpload reads the layered multipart metadata.
// The timeline is shape-checked here against the maximum 30s horizon; a
// bound waiter re-checks it against its own (possibly shorter) horizon before
// being claimed, so an over-horizon timeline never consumes the waiter.
func parseCompanionStudioLayeredUpload(up *companionStudioCaptureUpload, fields url.Values, media string) error {
	layeredFlag := func(key string) (bool, error) {
		if !fields.Has(key) {
			return false, nil
		}
		value, err := strconv.ParseBool(fields.Get(key))
		if err != nil {
			return false, fmt.Errorf("invalid %s", key)
		}
		return value, nil
	}
	layered, err := layeredFlag("layered")
	if err != nil {
		return err
	}
	up.layered = layered
	if fields.Has("layered_events_truncated") {
		truncated, err := layeredFlag("layered_events_truncated")
		if err != nil {
			return err
		}
		if truncated && !layered {
			return fmt.Errorf("layered_events_truncated requires layered=1")
		}
		up.layeredTruncated = truncated
	}
	if fields.Has("layered_events") {
		if !layered {
			return fmt.Errorf("layered_events requires layered=1")
		}
		events, err := parseCompanionStudioLayeredEvents(fields.Get("layered_events"), companionStudioLayeredMaxSec)
		if err != nil {
			return err
		}
		up.layeredEvents = events
		up.hasLayeredEvents = true
	}
	if fields.Has("layered_error") {
		if media != "multipart/form-data" {
			return fmt.Errorf("layered_error requires a multipart upload")
		}
		if !layered {
			return fmt.Errorf("layered_error requires layered=1")
		}
		if up.hasLayeredEvents {
			return fmt.Errorf("layered_error excludes layered_events")
		}
		note := strings.Join(strings.FieldsFunc(fields.Get("layered_error"), func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
		if note == "" {
			return fmt.Errorf("layered_error must be a non-empty note")
		}
		up.layeredError = note
		up.hasLayeredError = true
	}
	return nil
}

func (d *Daemon) handleCompanionStudioCapture(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	up, status, note := companionStudioReadCapture(w, r)
	if status != 0 {
		companionWriteError(w, status, note)
		return
	}
	if up.hasLayeredError {
		d.handleCompanionStudioLayeredFailure(w, up)
		return
	}
	if len(up.png) < 8 || !bytes.Equal(up.png[:8], []byte("\x89PNG\r\n\x1a\n")) {
		companionWriteError(w, 415, "capture must be PNG")
		return
	}
	config, err := png.DecodeConfig(bytes.NewReader(up.png))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 4096 || config.Height > 4096 {
		companionWriteError(w, 400, "invalid PNG dimensions")
		return
	}
	if _, err := d.companionStudioPack(up.packID); err != nil {
		companionClipFail(w, err)
		return
	}
	// Match sendMessage's inbox -> Studio lock order. Sweep cannot remove a new
	// attachment before its last_capture pin is installed.
	d.inboxMu.Lock()
	defer d.inboxMu.Unlock()
	state := &d.companionStudio
	state.mu.Lock()
	b := state.byPack[up.packID]
	if b == nil || (up.replyID != "" && b.session.ReplyID != up.replyID) {
		state.mu.Unlock()
		companionWriteError(w, 404, "active Studio session not found")
		return
	}
	var waiter *companionStudioCaptureWaiter
	if up.captureID != "" {
		waiter = b.captureWaiters[up.captureID]
		if waiter == nil || !time.Now().Before(waiter.deadline) {
			delete(b.captureWaiters, up.captureID)
			state.mu.Unlock()
			companionWriteError(w, 409, "capture request expired or already claimed")
			return
		}
		// A layered upload may only claim a layered waiter, and its timeline
		// must fit the waiter's horizon; reject before claiming so the
		// legitimate upload can still arrive.
		if up.layered && !waiter.layered {
			state.mu.Unlock()
			companionWriteError(w, 400, "layered upload for a non-layered capture request")
			return
		}
		if up.layered && up.hasLayeredEvents {
			if err := validateCompanionStudioLayeredTimeline(up.layeredEvents, waiter.layeredDurationSec); err != nil {
				state.mu.Unlock()
				companionWriteError(w, 400, err.Error())
				return
			}
		}
		// Claim before ANY mkdir/open/write: SSE broadcast and replay may deliver
		// one request to several tabs, but exactly one upload may create a file.
		delete(b.captureWaiters, up.captureID)
		up.hideProps = waiter.hideProps
	}
	session, ctx := b.session, b.context
	state.mu.Unlock()
	result := CompanionStudioCaptureResult{Connected: true, CaptureID: up.captureID, HideProps: up.hideProps, FocusSource: up.focusSource, Note: "capture could not be stored"}
	if waiter != nil {
		defer func() { waiter.done <- result }()
	}
	var raw [8]byte
	if _, err = rand.Read(raw[:]); err != nil {
		companionWriteError(w, 500, "cannot name capture")
		return
	}
	filename := hex.EncodeToString(raw[:]) + "-1.png"
	captureID := up.captureID
	if captureID == "" {
		captureID = hex.EncodeToString(raw[:])
	}
	path := filepath.Join(wsinbox.AttachmentsDir(sessionInbox(d.dir, session.ReplyID)), filename)
	result.CaptureID = captureID
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		companionWriteError(w, 500, "cannot store capture")
		return
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		companionWriteError(w, 500, "cannot store capture")
		return
	}
	_, writeErr := file.Write(up.png)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		companionWriteError(w, 500, "cannot store capture")
		return
	}
	result.Captured, result.Filename, result.AttachmentPath, result.Note = true, filename, path, ""
	result.Overlay, result.Note = up.render.Overlay, up.render.Note
	if up.layered {
		result.Layered = true
		result.LayeredEvents = copyCompanionStudioLayeredEvents(up.layeredEvents)
		result.LayeredEventsTruncated = up.layeredTruncated
	}
	if up.hasRenderMeta {
		result.Mode, result.View, result.FrameCount, result.FrameTimesS, result.Note = up.render.Mode, up.render.View, up.render.FrameCount, up.render.FrameTimesS, up.render.Note
	} else if waiter != nil && waiter.layered && !up.layered {
		result.Mode, result.View, result.FrameCount = "single", "quad", 1
		result.Note = "layered replay not rendered (older Rig Studio tab)"
		if up.render.Note != "" {
			result.Note += "; " + up.render.Note
		}
	} else if waiter != nil && waiter.multiFrame {
		result.Mode, result.View, result.FrameCount = "single", "quad", 1
		result.Note = "older Rig Studio tab captured a single quad frame; requested sequence was not rendered"
		if up.render.Note != "" {
			result.Note += "; " + up.render.Note
		}
	}
	if waiter != nil && waiter.trace && result.Overlay == "" && !strings.Contains(up.render.Note, "skeletal_trace skipped") {
		if result.Note != "" {
			result.Note += "; "
		}
		result.Note += "skeletal_trace overlay not rendered"
	}
	if waiter != nil && waiter.layered && !up.layered && up.hasRenderMeta && !strings.Contains(result.Note, "layered replay not rendered") {
		degraded := "layered replay not rendered (older Rig Studio tab)"
		if result.Note != "" {
			degraded += "; " + result.Note
		}
		result.Note = degraded
	}
	result.AttachmentURL = AttachmentSrc(url.PathEscape(session.ReplyID), filename)
	result.Width, result.Height, result.ClipKey, result.Playhead = config.Width, config.Height, ctx.ClipKey, ctx.Playhead
	state.mu.Lock()
	if state.byReply[session.ReplyID] != b || b.session != session {
		state.mu.Unlock()
		_ = os.Remove(path)
		result.Captured, result.Note = false, "Studio session changed during capture"
		companionWriteError(w, 409, result.Note)
		return
	}
	b.lastCapture = &CompanionStudioCaptureMetadata{
		CaptureID: captureID, Filename: filename, AttachmentPath: path, AttachmentURL: result.AttachmentURL,
		CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), ClipKey: ctx.ClipKey, Playhead: ctx.Playhead,
		Overlay: result.Overlay, Mode: result.Mode, View: result.View, FrameCount: result.FrameCount, FrameTimesS: append([]float64(nil), result.FrameTimesS...), Note: result.Note,
		Layered: result.Layered, LayeredEvents: copyCompanionStudioLayeredEvents(result.LayeredEvents), LayeredEventsTruncated: result.LayeredEventsTruncated,
		ContextRev: ctx.Revision, HideProps: up.hideProps, FocusSource: up.focusSource,
	}
	state.mu.Unlock()
	writeJSON(w, http.StatusOK, result)
}

// handleCompanionStudioLayeredFailure resolves a bound pending layered
// waiter with an explicit failure (layered=1 + layered_error, no PNG). It is
// accepted only for that waiter: no attachment is written and the stored
// last-capture snapshot is left untouched, so the studio can report
// unavailable replay immediately instead of letting the caller time out.
func (d *Daemon) handleCompanionStudioLayeredFailure(w http.ResponseWriter, up companionStudioCaptureUpload) {
	if len(up.png) > 0 {
		companionWriteError(w, 400, "layered_error capture must not include an image")
		return
	}
	if up.captureID == "" {
		companionWriteError(w, 400, "layered_error requires a bound capture_id")
		return
	}
	if _, err := d.companionStudioPack(up.packID); err != nil {
		companionClipFail(w, err)
		return
	}
	// Match the PNG path's inbox -> Studio lock order.
	d.inboxMu.Lock()
	defer d.inboxMu.Unlock()
	state := &d.companionStudio
	state.mu.Lock()
	b := state.byPack[up.packID]
	if b == nil || (up.replyID != "" && b.session.ReplyID != up.replyID) {
		state.mu.Unlock()
		companionWriteError(w, 404, "active Studio session not found")
		return
	}
	waiter := b.captureWaiters[up.captureID]
	if waiter == nil || !time.Now().Before(waiter.deadline) {
		delete(b.captureWaiters, up.captureID)
		state.mu.Unlock()
		companionWriteError(w, 409, "capture request expired or already claimed")
		return
	}
	if !waiter.layered {
		state.mu.Unlock()
		companionWriteError(w, 400, "layered_error requires a layered capture request")
		return
	}
	delete(b.captureWaiters, up.captureID)
	result := CompanionStudioCaptureResult{
		Connected: true, Captured: false, CaptureID: up.captureID,
		Layered: true, HideProps: waiter.hideProps, FocusSource: up.focusSource,
		ClipKey: b.context.ClipKey, Playhead: b.context.Playhead, Note: up.layeredError,
	}
	state.mu.Unlock()
	waiter.done <- result
	writeJSON(w, http.StatusOK, result)
}

func (d *Daemon) companionStudioLastCapture(replyID string) *CompanionStudioCaptureMetadata {
	d.companionStudio.mu.Lock()
	defer d.companionStudio.mu.Unlock()
	if b := d.companionStudio.byReply[replyID]; b != nil && b.lastCapture != nil {
		copy := *b.lastCapture
		copy.FrameTimesS = append([]float64(nil), copy.FrameTimesS...)
		copy.LayeredEvents = copyCompanionStudioLayeredEvents(copy.LayeredEvents)
		return &copy
	}
	return nil
}

// Memory-only keepRefs lookup, called under inboxMu by sendMessage.
func (d *Daemon) companionStudioCaptureRefs(replyID string, refs []string) []string {
	if capture := d.companionStudioLastCapture(replyID); capture != nil {
		return append(refs, capture.Filename)
	}
	return refs
}
