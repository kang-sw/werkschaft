package wsdashboard

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestStudioCaptureTracePayload(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	hub := companionStudioCaptureBrowser(t, f)
	steps := 24
	for _, multi := range []bool{false, true} {
		for _, opts := range []CompanionStudioCaptureOptions{{}, {Overlay: "none"}, {Overlay: "skeletal_trace"}, {Overlay: "skeletal_trace", TraceSteps: &steps, TraceBones: "full"}} {
			seq, _, _ := hub.since(0)
			f.d.publishCompanionStudioCapture("studio", "trace", opts, "front_side", multi)
			_, records, _ := hub.since(seq)
			var got map[string]any
			if err := json.Unmarshal(records[0].data, &got); err != nil {
				t.Fatal(err)
			}
			if opts.Overlay != "skeletal_trace" {
				for _, key := range []string{"overlay", "trace_steps", "trace_bones"} {
					if _, ok := got[key]; ok {
						t.Fatalf("ordinary payload: %s", records[0].data)
					}
				}
			} else {
				wantSteps, wantBones := float64(12), "key"
				if opts.TraceSteps != nil {
					wantSteps, wantBones = float64(*opts.TraceSteps), opts.TraceBones
				}
				if got["overlay"] != "skeletal_trace" || got["trace_steps"] != wantSteps || got["trace_bones"] != wantBones {
					t.Fatalf("trace payload: %s", records[0].data)
				}
			}
		}
	}
}

func TestStudioCaptureTraceUpload(t *testing.T) {
	for _, meta := range []bool{false, true} {
		for _, overlay := range []string{"", "none", "skeletal_trace"} {
			for _, skip := range []bool{false, true} {
				f := newCompanionClipFixture(t, "")
				session := companionStudioCaptureBind(t, f)
				waiter := &companionStudioCaptureWaiter{done: make(chan CompanionStudioCaptureResult, 1), deadline: time.Now().Add(time.Hour), trace: true, multiFrame: true}
				f.d.companionStudio.mu.Lock()
				f.d.companionStudio.byReply[session.ReplyID].captureWaiters = map[string]*companionStudioCaptureWaiter{"trace": waiter}
				f.d.companionStudio.mu.Unlock()
				q := url.Values{"pack_id": {"studio"}, "capture_id": {"trace"}, "overlay": {overlay}}
				if meta {
					q.Set("mode", "sequence")
					q.Set("view", "front")
					q.Set("frame_count", "2")
					q.Set("frame_times_s", "[0,1]")
				}
				if skip {
					q.Set("note", "skeletal_trace skipped: no evaluable clip selected")
				}
				w := companionStudioUpload(f, q.Encode(), companionStudioTestPNG(t))
				if w.Code != 200 {
					t.Fatalf("upload %d %s", w.Code, w.Body)
				}
				got := companionRouteDecode[CompanionStudioCaptureResult](t, w)
				wantOverlay := ""
				if overlay == "skeletal_trace" {
					wantOverlay = overlay
				}
				if got.Overlay != wantOverlay || strings.Contains(got.Note, "skeletal_trace overlay not rendered") != (wantOverlay == "" && !skip) {
					t.Fatalf("result: %+v", got)
				}
				if skip && !strings.Contains(got.Note, "skeletal_trace skipped: no evaluable clip selected") {
					t.Fatalf("skip note lost: %+v", got)
				}
				last := f.d.companionStudioLastCapture(session.ReplyID)
				if last.Overlay != got.Overlay || last.Note != got.Note {
					t.Fatalf("last: %+v result: %+v", last, got)
				}
				select {
				case result := <-waiter.done:
					if result.Overlay != got.Overlay || result.Note != got.Note {
						t.Fatal(result)
					}
				default:
					t.Fatal("waiter not answered")
				}
			}
		}
	}
	f := newCompanionClipFixture(t, "")
	companionStudioCaptureBind(t, f)
	for _, q := range []string{"overlay=bad", "mode=skeletal_trace"} {
		w := companionStudioUpload(f, "pack_id=studio&"+q, companionStudioTestPNG(t))
		want := "invalid overlay"
		if strings.HasPrefix(q, "mode=") {
			want = "invalid mode"
		}
		if w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}
