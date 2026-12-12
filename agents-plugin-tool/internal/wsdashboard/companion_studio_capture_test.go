package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func companionStudioCaptureBind(t *testing.T, f companionClipFixture) CompanionStudioSession {
	t.Helper()
	// Reply IDs in production obey the attachment route's lowercase-word grammar.
	f.d.SetCompanionStudioSession(func(string, string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: "studioreply", SessionKey: "studio-key"}, nil
	})
	w := f.author("POST", companionStudioRoute+"/session", "", []byte(`{"pack_id":"studio"}`))
	if w.Code != 200 {
		t.Fatalf("bind capture session: %d %s", w.Code, w.Body)
	}
	return companionRouteDecode[CompanionStudioSession](t, w)
}

func companionStudioTestPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func companionStudioUpload(f companionClipFixture, query string, data []byte) *httptest.ResponseRecorder {
	r := authRequest("POST", companionStudioRoute+"/capture?"+query, string(data))
	r.Header.Set("Origin", companionTestOrigin)
	r.Header.Set("Content-Type", "image/png")
	r.AddCookie(f.cookie)
	return authServe(f.d, r)
}

func companionStudioCaptureFiles(t *testing.T, f companionClipFixture, replyID string) []os.DirEntry {
	t.Helper()
	files, err := os.ReadDir(wsinbox.AttachmentsDir(sessionInbox(f.d.dir, replyID)))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func companionStudioCaptureBrowser(t *testing.T, f companionClipFixture) *companionStudioEventHub {
	t.Helper()
	hub := f.d.companionStudioHub("studio")
	hub.mu.Lock()
	hub.clients++
	hub.mu.Unlock()
	t.Cleanup(func() { hub.mu.Lock(); hub.clients--; hub.mu.Unlock() })
	return hub
}

type companionStudioCaptureCall struct {
	result CompanionStudioCaptureResult
	err    error
	done   chan struct{}
}

func companionStudioStartCapture(t *testing.T, f companionClipFixture, session CompanionStudioSession, hub *companionStudioEventHub, hideProps bool) (string, *companionStudioCaptureCall) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	call := &companionStudioCaptureCall{done: make(chan struct{})}
	seq, _, _ := hub.since(0)
	go func() {
		defer close(call.done)
		call.result, call.err = f.d.CompanionStudioCapture(ctx, session.ReplyID, CompanionStudioCaptureOptions{HideProps: hideProps})
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "capture call joined", call.done) })
	var captureID string
	wstestutil.Wait(t, "capture SSE publication", func() (bool, string) {
		_, records, _ := hub.since(seq)
		for _, rec := range records {
			if rec.name != companionStudioCaptureEvent {
				continue
			}
			var event struct {
				CaptureID string `json:"capture_id"`
				IssuedMS  int64  `json:"issued_ms"`
				HideProps bool   `json:"hide_props"`
			}
			if err := json.Unmarshal(rec.data, &event); err != nil {
				return false, err.Error()
			}
			captureID = event.CaptureID
			return captureID != "" && event.IssuedMS > 0 && event.HideProps == hideProps, string(rec.data)
		}
		return false, "no studio-capture event"
	})
	return captureID, call
}

func TestCompanionStudioCaptureManualAndAuthoritativeContext(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"wave","playhead_s":0.75,"selected_at_s":0.5}`)
	data := companionStudioTestPNG(t)
	w := companionStudioUpload(f, "pack_id=studio&reply_id="+session.ReplyID+"&hide_props=true&focus_source=leftHand", data)
	if w.Code != 200 {
		t.Fatalf("upload %d %s", w.Code, w.Body)
	}
	result := companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !result.Captured || !result.Connected || result.CaptureID == "" || !result.HideProps || result.FocusSource != "leftHand" ||
		result.Width != 4 || result.Height != 3 || result.ClipKey != "wave" || result.Playhead != 0.75 ||
		!wsinbox.ValidAttachmentName(result.Filename) ||
		result.AttachmentPath != filepath.Join(wsinbox.AttachmentsDir(sessionInbox(f.d.dir, session.ReplyID)), result.Filename) ||
		result.AttachmentURL != AttachmentSrc(session.ReplyID, result.Filename) {
		t.Fatalf("capture %+v", result)
	}
	if stored, err := os.ReadFile(result.AttachmentPath); err != nil || !bytes.Equal(stored, data) {
		t.Fatalf("PNG read %v", err)
	}
	// Serve captures through the same standard attachment route as pasted images.
	f.d.index = NewIndex(IndexOptions{Dir: f.d.dir})
	t.Cleanup(f.d.index.Close)
	f.d.index.sessions[session.ReplyID] = &indexEntry{session: Session{Registration: Registration{ReplyID: session.ReplyID}}}
	f.d.index.publishRowsForTest()
	request := authRequest("GET", result.AttachmentURL, "")
	request.AddCookie(f.cookie)
	served := authServe(f.d, request)
	if served.Code != 200 || served.Header().Get("Content-Type") != "image/png" || !bytes.Equal(served.Body.Bytes(), data) {
		t.Fatalf("attachment GET %d %s", served.Code, served.Body)
	}
	// A debounced context report cannot inject or wipe server-owned provenance.
	companionStudioPostContext(t, f, `{"pack_id":"studio","last_capture":{"attachment_path":"/evil","filename":"evil.png"},"selected_at_s":0.25}`)
	snapshot, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil || snapshot.LastCapture == nil || snapshot.LastCapture.AttachmentPath != result.AttachmentPath ||
		snapshot.LastCapture.ContextRev != 1 || snapshot.LastCapture.CapturedAt == "" || snapshot.Selection.SelectedAt != 0.25 {
		t.Fatalf("inspect %+v %v", snapshot, err)
	}
	ambient := f.d.CompanionStudioContext(session.ReplyID)
	if !strings.Contains(ambient, "last_capture:") || !strings.Contains(ambient, result.Filename) || strings.Contains(ambient, "/evil") {
		t.Fatalf("ambient %s", ambient)
	}
}

func TestCompanionStudioCaptureWaiterAtomicClaim(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	hub := companionStudioCaptureBrowser(t, f)
	data := companionStudioTestPNG(t)
	if w := companionStudioUpload(f, "pack_id=studio&capture_id=unknown", data); w.Code != 409 {
		t.Fatalf("unknown %d %s", w.Code, w.Body)
	}
	dir := wsinbox.AttachmentsDir(sessionInbox(f.d.dir, session.ReplyID))
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("unknown claim touched disk: %v", err)
	}
	id, call := companionStudioStartCapture(t, f, session, hub, true)
	// Every tab sees the same SSE; race all uploads against the single claim.
	const tabs = 8
	codes := make(chan int, tabs)
	var uploads sync.WaitGroup
	uploads.Add(tabs)
	for range tabs {
		go func() {
			defer uploads.Done()
			codes <- companionStudioUpload(f, "pack_id=studio&capture_id="+id+"&hide_props=false", data).Code
		}()
	}
	uploads.Wait()
	close(codes)
	successes := 0
	for code := range codes {
		if code == 200 {
			successes++
		} else if code != 409 {
			t.Fatalf("claim code %d", code)
		}
	}
	wstestutil.WaitSignal(t, "capture resolved", call.done)
	if successes != 1 || call.err != nil || !call.result.Captured || !call.result.HideProps || call.result.CaptureID != id {
		t.Fatalf("claims %d result %+v err %v", successes, call.result, call.err)
	}
	files := companionStudioCaptureFiles(t, f, session.ReplyID)
	if len(files) != 1 {
		t.Fatalf("duplicate uploads wrote %d files", len(files))
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, data); w.Code != 409 {
		t.Fatalf("duplicate %d", w.Code)
	}
	after, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) || len(companionStudioCaptureFiles(t, f, session.ReplyID)) != 1 {
		t.Fatal("duplicate claim modified attachment directory")
	}
}

func TestCompanionStudioCaptureDisconnectedTimeoutAndCancel(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	out, err := f.d.CompanionStudioCapture(context.Background(), session.ReplyID, CompanionStudioCaptureOptions{HideProps: true})
	if err != nil || out.Connected || out.Captured || out.Note == "" || !out.HideProps {
		t.Fatalf("disconnected %+v %v", out, err)
	}
	if _, records, _ := f.d.companionStudioHub("studio").since(0); len(records) != 0 {
		t.Fatal("disconnected command was published")
	}
	if _, err := f.d.CompanionStudioCapture(context.Background(), "unbound", CompanionStudioCaptureOptions{}); err == nil {
		t.Fatal("unbound capture")
	}
	hub := companionStudioCaptureBrowser(t, f)
	clock := make(chan time.Time, 1)
	f.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) {
		if wait != 15*time.Second {
			t.Errorf("capture wait %v", wait)
		}
		return clock, func() {}
	}
	id, call := companionStudioStartCapture(t, f, session, hub, false)
	clock <- time.Now()
	wstestutil.WaitSignal(t, "capture timeout", call.done)
	if call.err != nil || !call.result.Connected || call.result.Captured || !strings.Contains(call.result.Note, "15 seconds") {
		t.Fatalf("timeout %+v %v", call.result, call.err)
	}
	if w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, companionStudioTestPNG(t)); w.Code != 409 {
		t.Fatalf("post-timeout %d", w.Code)
	}
	if len(companionStudioCaptureFiles(t, f, session.ReplyID)) != 0 {
		t.Fatal("expired capture wrote PNG")
	}
	// Check an elapsed deadline before the timeout goroutine is scheduled.
	id, call = companionStudioStartCapture(t, f, session, hub, false)
	f.d.companionStudio.mu.Lock()
	f.d.companionStudio.byReply[session.ReplyID].captureWaiters[id].deadline = time.Now().Add(-time.Second)
	f.d.companionStudio.mu.Unlock()
	if w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, companionStudioTestPNG(t)); w.Code != 409 {
		t.Fatalf("elapsed deadline %d", w.Code)
	}
	clock <- time.Now()
	wstestutil.WaitSignal(t, "elapsed capture joined", call.done)
	if len(companionStudioCaptureFiles(t, f, session.ReplyID)) != 0 {
		t.Fatal("elapsed deadline wrote PNG")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.d.CompanionStudioCapture(ctx, session.ReplyID, CompanionStudioCaptureOptions{}); err != context.Canceled {
		t.Fatalf("cancel %v", err)
	}
}

func TestCompanionStudioCaptureUploadValidationAndGates(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	pngData := companionStudioTestPNG(t)
	for _, tc := range []struct {
		query string
		data  []byte
		want  int
	}{
		{"pack_id=studio", []byte("not PNG"), 415},
		{"pack_id=studio", pngData[:10], 400},
		{"pack_id=studio", make([]byte, companionStudioCaptureMax+1), 413},
		{"pack_id=missing", pngData, 404},
		{"pack_id=studio&reply_id=other", pngData, 404},
		{"pack_id=studio&hide_props=invalid", pngData, 400},
	} {
		if w := companionStudioUpload(f, tc.query, tc.data); w.Code != tc.want {
			t.Fatalf("%s got %d %s want %d", tc.query, w.Code, w.Body, tc.want)
		}
	}
	if len(companionStudioCaptureFiles(t, f, session.ReplyID)) != 0 {
		t.Fatal("invalid upload wrote PNG")
	}
	for _, tc := range []struct {
		method, origin, remote string
		want                   int
	}{
		{"GET", companionTestOrigin, "127.0.0.1:12345", 405},
		{"POST", "https://evil.test", "127.0.0.1:12345", 403},
		{"POST", companionTestOrigin, "192.0.2.2:12345", 401},
	} {
		r := authRequest(tc.method, companionStudioRoute+"/capture?pack_id=studio", string(pngData))
		r.AddCookie(f.cookie)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", "image/png")
		r.RemoteAddr = tc.remote
		w := authServe(f.d, r)
		if w.Code != tc.want && !(tc.remote != "127.0.0.1:12345" && w.Code == 404) {
			t.Fatalf("gate %+v got %d", tc, w.Code)
		}
	}
}

func TestCompanionStudioCaptureMultipartInMemory(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range map[string]string{"pack_id": "studio", "reply_id": session.ReplyID, "hide_props": "true", "focus_source": "upper_body"} {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("image", "quad.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(companionStudioTestPNG(t)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r := authRequest("POST", companionStudioRoute+"/capture", body.String())
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", companionTestOrigin)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := authServe(f.d, r)
	if w.Code != 200 {
		t.Fatalf("multipart %d %s", w.Code, w.Body)
	}
	out := companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !out.Captured || !out.HideProps || out.FocusSource != "upper_body" {
		t.Fatalf("multipart %+v", out)
	}
}

func TestCompanionStudioCaptureSweepPinsOnlyActiveLastCapture(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	data := companionStudioTestPNG(t)
	capture := func() CompanionStudioCaptureResult {
		t.Helper()
		w := companionStudioUpload(f, "pack_id=studio", data)
		if w.Code != 200 {
			t.Fatalf("capture %d %s", w.Code, w.Body)
		}
		return companionRouteDecode[CompanionStudioCaptureResult](t, w)
	}
	first := capture()
	// Capture itself creates no synthetic inbox entry.
	dir := sessionInbox(f.d.dir, session.ReplyID)
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if !name.IsDir() {
			t.Fatalf("capture created inbox record %s", name.Name())
		}
	}
	now := time.Now()
	old := now.Add(-attachmentSweepAge - time.Hour)
	if err := os.Chtimes(first.AttachmentPath, old, old); err != nil {
		t.Fatal(err)
	}
	send := func() {
		t.Helper()
		code, result := f.d.messageWrite(dir, session.ReplyID, []byte(`{"text":"inspect this pose"}`), true, now)
		if code != 200 {
			t.Fatalf("send %d %+v", code, result)
		}
	}
	send()
	if _, err := os.Stat(first.AttachmentPath); err != nil {
		t.Fatalf("active last_capture swept: %v", err)
	}
	second := capture()
	send()
	if _, err := os.Stat(first.AttachmentPath); !os.IsNotExist(err) {
		t.Fatalf("superseded capture retained: %v", err)
	}
	if _, err := os.Stat(second.AttachmentPath); err != nil {
		t.Fatalf("new capture swept: %v", err)
	}
	if err := os.Chtimes(second.AttachmentPath, old, old); err != nil {
		t.Fatal(err)
	}
	send()
	if _, err := os.Stat(second.AttachmentPath); err != nil {
		t.Fatalf("aged active capture swept: %v", err)
	}
}

func TestCompanionStudioCaptureStorageFailureAndSessionReplacement(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	hub := companionStudioCaptureBrowser(t, f)
	id, call := companionStudioStartCapture(t, f, session, hub, false)
	dir := wsinbox.AttachmentsDir(sessionInbox(f.d.dir, session.ReplyID))
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("block directory creation"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, companionStudioTestPNG(t))
	if w.Code != 500 {
		t.Fatalf("storage failure %d %s", w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "failed upload resolves waiter", call.done)
	if call.err != nil || call.result.Captured || call.result.Note == "" {
		t.Fatalf("failed result %+v %v", call.result, call.err)
	}
	if f.d.companionStudioLastCapture(session.ReplyID) != nil {
		t.Fatal("failed capture installed last_capture")
	}
	// A fresh binding must never retain a previous session's attachment path.
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	w = companionStudioUpload(f, "pack_id=studio", companionStudioTestPNG(t))
	if w.Code != 200 {
		t.Fatalf("manual capture %d %s", w.Code, w.Body)
	}
	id, call = companionStudioStartCapture(t, f, session, hub, false)
	f.d.SetCompanionStudioSession(func(string, string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: "replacement-reply", SessionKey: "replacement-key"}, nil
	})
	w = f.author("POST", companionStudioRoute+"/session", "", []byte(`{"pack_id":"studio"}`))
	if w.Code != 200 {
		t.Fatalf("replace %d %s", w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "replacement cancels waiter", call.done)
	if call.result.Captured || call.result.Note != "Studio session changed" {
		t.Fatalf("replacement %+v", call.result)
	}
	if f.d.companionStudioLastCapture("replacement-reply") != nil || f.d.companionStudioLastCapture(session.ReplyID) != nil {
		t.Fatal("capture leaked across bindings")
	}
	if w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, companionStudioTestPNG(t)); w.Code != 409 {
		t.Fatalf("stale session upload %d", w.Code)
	}
}

func TestCompanionStudioSequenceCapture(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprint(metadata), func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			session := companionStudioCaptureBind(t, f)
			hub := companionStudioCaptureBrowser(t, f)
			clock := make(chan time.Time, 1)
			f.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) {
				if wait != 30*time.Second {
					t.Errorf("wait %v", wait)
				}
				return clock, func() {}
			}
			start := func() (string, *companionStudioCaptureCall) {
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				call := &companionStudioCaptureCall{done: make(chan struct{})}
				seq, _, _ := hub.since(0)
				n := 4
				go func() {
					defer close(call.done)
					call.result, call.err = f.d.CompanionStudioCapture(ctx, session.ReplyID, CompanionStudioCaptureOptions{Frames: &n})
				}()
				var id string
				wstestutil.Wait(t, "sequence event", func() (bool, string) {
					_, records, _ := hub.since(seq)
					for _, rec := range records {
						var payload map[string]any
						_ = json.Unmarshal(rec.data, &payload)
						if value, ok := payload["capture_id"].(string); ok {
							id = value
							if payload["frames"] != float64(4) || payload["view"] != "front_side" {
								t.Errorf("payload %s", rec.data)
							}
							return true, ""
						}
					}
					return false, "waiting"
				})
				return id, call
			}
			id, call := start()
			f.d.companionStudio.mu.Lock()
			waiter := f.d.companionStudio.byReply[session.ReplyID].captureWaiters[id]
			// Simulate sixteen seconds elapsed by shifting the real claim deadline.
			remaining := time.Until(waiter.deadline)
			if remaining < 25*time.Second || remaining > 30*time.Second {
				t.Errorf("deadline remaining %v", remaining)
			}
			waiter.deadline = waiter.deadline.Add(-16 * time.Second)
			f.d.companionStudio.mu.Unlock()
			query := "pack_id=studio&capture_id=" + id
			if metadata {
				query += "&mode=sequence&view=side&frame_count=2&frame_times_s=" + url.QueryEscape("[0,0.5]") + "&note=" + url.QueryEscape("clamped\n times")
			}
			w := companionStudioUpload(f, query, companionStudioTestPNG(t))
			if w.Code != 200 {
				t.Fatalf("upload %d %s", w.Code, w.Body)
			}
			wstestutil.WaitSignal(t, "sequence upload", call.done)
			out := call.result
			last := f.d.companionStudioLastCapture(session.ReplyID)
			if metadata {
				if out.Mode != "sequence" || out.View != "side" || out.FrameCount != 2 || len(out.FrameTimesS) != 2 || out.Note != "clamped times" || last.Note != out.Note || last.Mode != out.Mode {
					t.Fatalf("metadata %+v %+v", out, last)
				}
			} else if out.Mode != "single" || out.View != "quad" || out.FrameCount != 1 || !strings.Contains(out.Note, "not rendered") {
				t.Fatalf("fallback %+v", out)
			}
			_, call = start()
			clock <- time.Now()
			wstestutil.WaitSignal(t, "sequence expiry", call.done)
			if !strings.Contains(call.result.Note, "30 seconds") {
				t.Fatal(call.result.Note)
			}
		})
	}
}

func TestCompanionStudioCapturePayloadAndValidation(t *testing.T) {
	for _, view := range []string{"", "front"} {
		t.Run("single_"+view, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			session := companionStudioCaptureBind(t, f)
			hub := companionStudioCaptureBrowser(t, f)
			clock := make(chan time.Time, 1)
			f.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) {
				if wait != 15*time.Second {
					t.Errorf("wait %v", wait)
				}
				return clock, func() {}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = f.d.CompanionStudioCapture(ctx, session.ReplyID, CompanionStudioCaptureOptions{View: view})
			}()
			wstestutil.Wait(t, "single event", func() (bool, string) {
				_, records, _ := hub.since(0)
				if len(records) == 0 {
					return false, "waiting"
				}
				var payload map[string]any
				if err := json.Unmarshal(records[0].data, &payload); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"frames", "start_sec", "end_sec", "times_sec", "view"} {
					value, exists := payload[key]
					if key == "view" && view != "" {
						if value != view {
							t.Errorf("view %v", value)
						}
					} else if exists {
						t.Errorf("unexpected %s", key)
					}
				}
				return true, ""
			})
			clock <- time.Now()
			wstestutil.WaitSignal(t, "single capture expired", done)
		})
	}
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	hub := companionStudioCaptureBrowser(t, f)
	n := 1
	for _, opts := range []CompanionStudioCaptureOptions{{Frames: &n}, {TimesSec: []float64{}}, {View: "bogus"}} {
		if _, err := f.d.CompanionStudioCapture(context.Background(), session.ReplyID, opts); err == nil {
			t.Errorf("accepted %+v", opts)
		}
	}
	if _, records, _ := hub.since(0); len(records) != 0 {
		t.Fatal("invalid options published SSE")
	}
	for _, query := range []string{"mode=bogus", "view=bogus", "frame_count=13", "frame_times_s=" + url.QueryEscape("[601]"), "frame_times_s=" + url.QueryEscape("[null]")} {
		w := companionStudioUpload(f, "pack_id=studio&"+query, companionStudioTestPNG(t))
		if w.Code != 400 {
			t.Errorf("%s: %d %s", query, w.Code, w.Body)
		}
	}
	if len(companionStudioCaptureFiles(t, f, session.ReplyID)) != 0 {
		t.Fatal("invalid metadata wrote files")
	}
}
