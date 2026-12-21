package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func studioLayeredInt64(v int64) *int64        { return &v }
func studioLayeredFloat(v float64) *float64    { return &v }
func studioLayeredDuration(v float64) *float64 { return &v }

type studioLayeredField struct{ key, value string }

// studioLayeredEventsJSON is a valid recorded timeline at horizon 2 covering
// every variant, including pointer fields explicitly set to zero values.
const studioLayeredEventsJSON = `[{"t_sec":0,"type":"layer","lane":"base","clip":"wave","action":"enter","seq":0},` +
	`{"t_sec":0.5,"type":"fade","lane":"base","clip":"wave","phase":"in","weight":0},` +
	`{"t_sec":1,"type":"mark","clip":"wave","mark":"hit","lane":"base","payload":{"nested":{"n":1}}},` +
	`{"t_sec":1.5,"type":"spawn","id":"s1","action":"spawn","kind":"burst","asset_id":"a1","anchor":"head","seq":0,"ttl_ms":0},` +
	`{"t_sec":2,"type":"spawn","id":"s1","action":"despawn","seq":3}]`

func studioLayeredAssertEvents(t *testing.T, got []CompanionStudioLayeredEvent) {
	t.Helper()
	if len(got) != 5 {
		t.Fatalf("events %d: %+v", len(got), got)
	}
	layer, fade, mark, spawn, despawn := got[0], got[1], got[2], got[3], got[4]
	if layer.TSec != 0 || layer.Type != "layer" || layer.Lane != "base" || layer.Clip != "wave" || layer.Action != "enter" ||
		layer.Seq == nil || *layer.Seq != 0 || layer.Phase != "" || layer.Weight != nil || layer.Mark != "" || layer.Payload != nil || layer.ID != "" {
		t.Fatalf("layer %+v", layer)
	}
	if fade.TSec != 0.5 || fade.Type != "fade" || fade.Phase != "in" || fade.Weight == nil || *fade.Weight != 0 || fade.Seq != nil || fade.Action != "" {
		t.Fatalf("fade %+v", fade)
	}
	nested, _ := mark.Payload["nested"].(map[string]any)
	if mark.TSec != 1 || mark.Type != "mark" || mark.Clip != "wave" || mark.Mark != "hit" || mark.Lane != "base" || nested["n"] != float64(1) {
		t.Fatalf("mark %+v", mark)
	}
	if spawn.TSec != 1.5 || spawn.Type != "spawn" || spawn.ID != "s1" || spawn.Action != "spawn" || spawn.Kind != "burst" ||
		spawn.AssetID != "a1" || spawn.Anchor != "head" || spawn.Seq == nil || *spawn.Seq != 0 || spawn.TTLMs == nil || *spawn.TTLMs != 0 {
		t.Fatalf("spawn %+v", spawn)
	}
	if despawn.TSec != 2 || despawn.Action != "despawn" || despawn.Seq == nil || *despawn.Seq != 3 || despawn.TTLMs != nil || despawn.Kind != "" {
		t.Fatalf("despawn %+v", despawn)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"t_sec":0`, `"seq":0`, `"weight":0`, `"ttl_ms":0`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("marshaled events missing %s: %s", want, raw)
		}
	}
	despawnRaw, _ := json.Marshal(despawn)
	if strings.Contains(string(despawnRaw), "ttl_ms") || strings.Contains(string(despawnRaw), "weight") {
		t.Errorf("despawn carried inapplicable keys: %s", despawnRaw)
	}
}

func studioLayeredMultipartRequest(t *testing.T, f companionClipFixture, fields []studioLayeredField, png []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range fields {
		if err := writer.WriteField(field.key, field.value); err != nil {
			t.Fatal(err)
		}
	}
	if png != nil {
		part, err := writer.CreateFormFile("image", "capture.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(png); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r := authRequest("POST", companionStudioRoute+"/capture", body.String())
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", companionTestOrigin)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	return r
}

func studioLayeredPost(t *testing.T, f companionClipFixture, fields []studioLayeredField, png []byte) *httptest.ResponseRecorder {
	t.Helper()
	return authServe(f.d, studioLayeredMultipartRequest(t, f, fields, png))
}

func studioLayeredRead(t *testing.T, f companionClipFixture, fields []studioLayeredField, png []byte) (companionStudioCaptureUpload, int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	return companionStudioReadCapture(w, studioLayeredMultipartRequest(t, f, fields, png))
}

func studioLayeredInstallWaiter(t *testing.T, f companionClipFixture, session CompanionStudioSession, id string, layered bool, horizon float64) *companionStudioCaptureWaiter {
	t.Helper()
	waiter := &companionStudioCaptureWaiter{done: make(chan CompanionStudioCaptureResult, 1), deadline: time.Now().Add(time.Hour), hideProps: true, layered: layered, layeredDurationSec: horizon}
	f.d.companionStudio.mu.Lock()
	b := f.d.companionStudio.byReply[session.ReplyID]
	if b == nil {
		f.d.companionStudio.mu.Unlock()
		t.Fatal("no studio binding")
	}
	if b.captureWaiters == nil {
		b.captureWaiters = map[string]*companionStudioCaptureWaiter{}
	}
	b.captureWaiters[id] = waiter
	f.d.companionStudio.mu.Unlock()
	return waiter
}

func studioLayeredWaiterPending(t *testing.T, f companionClipFixture, session CompanionStudioSession, id string) bool {
	t.Helper()
	f.d.companionStudio.mu.Lock()
	defer f.d.companionStudio.mu.Unlock()
	b := f.d.companionStudio.byReply[session.ReplyID]
	return b != nil && b.captureWaiters[id] != nil
}

func studioLayeredStartCapture(t *testing.T, f companionClipFixture, session CompanionStudioSession, hub *companionStudioEventHub, opts CompanionStudioCaptureOptions) (string, *companionStudioCaptureCall, map[string]any) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	call := &companionStudioCaptureCall{done: make(chan struct{})}
	seq, _, _ := hub.since(0)
	go func() {
		defer close(call.done)
		call.result, call.err = f.d.CompanionStudioCapture(ctx, session.ReplyID, opts)
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "layered capture call joined", call.done) })
	var captureID string
	var payload map[string]any
	wstestutil.Wait(t, "layered capture SSE publication", func() (bool, string) {
		_, records, _ := hub.since(seq)
		for _, rec := range records {
			if rec.name != companionStudioCaptureEvent {
				continue
			}
			var decoded map[string]any
			if err := json.Unmarshal(rec.data, &decoded); err != nil {
				return false, err.Error()
			}
			if id, ok := decoded["capture_id"].(string); ok && id != "" {
				captureID, payload = id, decoded
				return true, ""
			}
		}
		return false, "no studio-capture event"
	})
	return captureID, call, payload
}

func TestCompanionStudioLayeredCaptureOptionsValidation(t *testing.T) {
	steps := 12
	for _, tc := range []struct {
		name string
		opts CompanionStudioCaptureOptions
	}{
		{"solo empty", CompanionStudioCaptureOptions{}},
		{"solo decreasing times to 600", CompanionStudioCaptureOptions{TimesSec: []float64{600, 0}}},
		{"layered duplicates at 30", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1, 1, 30}}},
		{"layered explicit duration equals max", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 2}, LayeredDurationSec: studioLayeredDuration(2)}},
		{"layered duration widens horizon", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredDurationSec: studioLayeredDuration(5), LayeredEvents: []CompanionStudioLayeredInputEvent{{AtSec: 5, Kind: "late"}}}},
		{"layered quad limit", CompanionStudioCaptureOptions{Layered: true, View: "quad", TimesSec: []float64{0, 1, 2, 3}}},
		{"layered single limit 12", CompanionStudioCaptureOptions{Layered: true, View: "side", TimesSec: []float64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}}},
		{"layered preset smoke", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredPreset: "smoke"}},
		{"layered empty events", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{}}},
	} {
		if _, _, err := ValidateCompanionStudioCaptureOptions(tc.opts); err != nil {
			t.Errorf("%s rejected: %v", tc.name, err)
		}
	}
	events65 := make([]CompanionStudioLayeredInputEvent, 65)
	for i := range events65 {
		events65[i] = CompanionStudioLayeredInputEvent{AtSec: 0, Kind: "k"}
	}
	blob := CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{{AtSec: 0, Kind: "k", Payload: map[string]any{"blob": strings.Repeat("x", 66000)}}}}
	for _, tc := range []struct {
		name string
		opts CompanionStudioCaptureOptions
		want string
	}{
		{"events without layered", CompanionStudioCaptureOptions{TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{}}, "layered_events requires"},
		{"preset without layered", CompanionStudioCaptureOptions{TimesSec: []float64{0, 1}, LayeredPreset: "smoke"}, "layered_preset requires"},
		{"duration without layered", CompanionStudioCaptureOptions{TimesSec: []float64{0, 1}, LayeredDurationSec: studioLayeredDuration(1)}, "layered_duration_sec requires"},
		{"layered without times", CompanionStudioCaptureOptions{Layered: true}, "requires times_sec"},
		{"layered decreasing", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{2, 1}}, "non-decreasing"},
		{"layered time over 30", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 30.5}}, "0..30"},
		{"layered time NaN", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, math.NaN()}}, "times_sec entries must be finite"},
		{"layered time Inf", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, math.Inf(1)}}, "times_sec entries must be finite"},
		{"quad over limit", CompanionStudioCaptureOptions{Layered: true, View: "quad", TimesSec: []float64{0, 1, 2, 3, 4}}, "times_sec must have"},
		{"front_side over limit", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1, 2, 3, 4, 5, 6}}, "times_sec must have"},
		{"duration below max", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 2}, LayeredDurationSec: studioLayeredDuration(1)}, "layered_duration_sec"},
		{"duration over 30", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredDurationSec: studioLayeredDuration(31)}, "layered_duration_sec"},
		{"duration NaN", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredDurationSec: studioLayeredFloat(math.NaN())}, "layered_duration_sec"},
		{"preset bogus", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredPreset: "bogus"}, "layered_preset must be"},
		{"preset and events", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredPreset: "smoke", LayeredEvents: []CompanionStudioLayeredInputEvent{{Kind: "x"}}}, "mutually exclusive"},
		{"preset and empty events", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredPreset: "smoke", LayeredEvents: []CompanionStudioLayeredInputEvent{}}, "mutually exclusive"},
		{"events 65", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: events65}, "at most 64"},
		{"kind blank", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{{Kind: "  "}}}, "kind"},
		{"kind 65 runes", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{{Kind: strings.Repeat("é", 65)}}}, "kind"},
		{"at_sec NaN", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{{AtSec: math.NaN(), Kind: "k"}}}, "at_sec"},
		{"at_sec beyond horizon", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, LayeredEvents: []CompanionStudioLayeredInputEvent{{AtSec: 2, Kind: "k"}}}, "at_sec"},
		{"serialized over 64KiB", blob, "64KiB"},
		{"layered with frames", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, Frames: &steps}, "mutually exclusive"},
		{"layered with skeletal_trace", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, Overlay: "skeletal_trace"}, "mutually exclusive"},
		{"layered with trace_steps", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, Overlay: "skeletal_trace", TraceSteps: &steps}, "mutually exclusive"},
		{"layered with trace_bones", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}, Overlay: "skeletal_trace", TraceBones: "key"}, "mutually exclusive"},
	} {
		if _, _, err := ValidateCompanionStudioCaptureOptions(tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err=%v want %q", tc.name, err, tc.want)
		}
	}
	if got := companionStudioLayeredHorizon(CompanionStudioCaptureOptions{TimesSec: []float64{0, 3}}); got != 3 {
		t.Errorf("horizon from times = %v", got)
	}
	if got := companionStudioLayeredHorizon(CompanionStudioCaptureOptions{TimesSec: []float64{0, 3}, LayeredDurationSec: studioLayeredDuration(9)}); got != 9 {
		t.Errorf("explicit horizon = %v", got)
	}
	if got := companionStudioLayeredHorizon(CompanionStudioCaptureOptions{}); got != 0 {
		t.Errorf("empty horizon = %v", got)
	}
}

func TestCompanionStudioLayeredCaptureTimelineValidation(t *testing.T) {
	events, err := parseCompanionStudioLayeredEvents(studioLayeredEventsJSON, 2)
	if err != nil {
		t.Fatal(err)
	}
	studioLayeredAssertEvents(t, events)
	if empty, err := parseCompanionStudioLayeredEvents(" [] ", 0); err != nil || len(empty) != 0 {
		t.Fatalf("empty timeline %v %v", empty, err)
	}
	layerJSON := `{"t_sec":0,"type":"layer","lane":"base","clip":"wave","action":"enter"}`
	for _, n := range []int{256} {
		raw := "[" + strings.TrimSuffix(strings.Repeat(layerJSON+",", n), ",") + "]"
		if got, err := parseCompanionStudioLayeredEvents(raw, 30); err != nil || len(got) != n {
			t.Fatalf("%d events: %v %d", n, err, len(got))
		}
	}
	raw257 := "[" + strings.TrimSuffix(strings.Repeat(layerJSON+",", 257), ",") + "]"
	if _, err := parseCompanionStudioLayeredEvents(raw257, 30); err == nil || !strings.Contains(err.Error(), "at most 256") {
		t.Fatalf("257 events err=%v", err)
	}
	for _, tc := range []struct{ raw, want string }{
		{`{}`, "must be a JSON array"},
		{`null`, "must be a JSON array"},
		{`[] []`, "trailing data"},
		{`[`, "invalid layered_events"},
		{`[null]`, "unknown type"},
		{`[{"t_sec":0,"type":"bogus"}]`, "unknown type"},
		{`[{"t_sec":0,"type":"layer","lane":"base","action":"enter"}]`, "layer requires"},
		{`[{"t_sec":0,"type":"layer","lane":"base","clip":"wave","action":"jump"}]`, "layer action"},
		{`[{"t_sec":0,"type":"layer","lane":"base","clip":"wave","action":"enter","weight":0.5}]`, "outside its variant"},
		{`[{"t_sec":0,"type":"layer","lane":"base","clip":"wave","action":"enter","bogus":1}]`, "unknown field"},
		{`[{"t_sec":0,"type":"fade","lane":"base","clip":"wave","phase":"in"}]`, "weight in 0..1"},
		{`[{"t_sec":0,"type":"fade","lane":"base","clip":"wave","phase":"in","weight":1.5}]`, "weight in 0..1"},
		{`[{"t_sec":0,"type":"fade","lane":"base","clip":"wave","phase":"in","weight":-0.1}]`, "weight in 0..1"},
		{`[{"t_sec":0,"type":"fade","lane":"base","clip":"wave","phase":"sideways","weight":0}]`, "fade phase"},
		{`[{"t_sec":0,"type":"fade","lane":"base","clip":"wave","phase":"in","weight":0,"seq":1}]`, "outside its variant"},
		{`[{"t_sec":0,"type":"mark","clip":"wave"}]`, "mark requires"},
		{`[{"t_sec":0,"type":"mark","mark":"hit"}]`, "mark requires"},
		{`[{"t_sec":0,"type":"mark","clip":"wave","mark":"hit","id":"s1"}]`, "outside its variant"},
		{`[{"t_sec":0,"type":"spawn","action":"spawn","seq":1}]`, "spawn requires id"},
		{`[{"t_sec":0,"type":"spawn","id":"s1","action":"spawn"}]`, "spawn requires seq"},
		{`[{"t_sec":0,"type":"spawn","id":"s1","action":"enter","seq":1}]`, "spawn action"},
		{`[{"t_sec":0,"type":"spawn","id":"s1","action":"spawn","seq":1,"mark":"hit"}]`, "outside its variant"},
		{`[{"t_sec":-1,"type":"mark","clip":"wave","mark":"hit"}]`, "t_sec must be finite"},
		{`[{"t_sec":3,"type":"mark","clip":"wave","mark":"hit"}]`, "t_sec must be finite"},
		{`[{"t_sec":1,"type":"mark","clip":"wave","mark":"a"},{"t_sec":0.5,"type":"mark","clip":"wave","mark":"b"}]`, "non-decreasing"},
		{`[{"t_sec":0,"type":"spawn","id":"s1","action":"spawn","seq":-1}]`, "seq must be"},
		{`[{"t_sec":0,"type":"spawn","id":"s1","action":"spawn","seq":1,"ttl_ms":-1}]`, "ttl_ms must be"},
		{`[{"t_sec":0,"type":"layer","lane":"` + strings.Repeat("é", 257) + `","clip":"wave","action":"enter"}]`, "string field too long"},
	} {
		if _, err := parseCompanionStudioLayeredEvents(tc.raw, 2); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("accepted %s: err=%v want %q", tc.raw, err, tc.want)
		}
	}
	// Non-finite values cannot arrive over JSON; the direct validator must
	// still refuse them (defense if a future in-process caller builds them).
	for _, ev := range []CompanionStudioLayeredEvent{
		{TSec: math.NaN(), Type: "mark", Clip: "wave", Mark: "hit"},
		{TSec: math.Inf(1), Type: "mark", Clip: "wave", Mark: "hit"},
		{TSec: 0, Type: "fade", Lane: "base", Clip: "wave", Phase: "in", Weight: studioLayeredFloat(math.NaN())},
		{TSec: 0, Type: "fade", Lane: "base", Clip: "wave", Phase: "in", Weight: studioLayeredFloat(math.Inf(-1))},
	} {
		if err := validateCompanionStudioLayeredTimeline([]CompanionStudioLayeredEvent{ev}, 30); err == nil {
			t.Errorf("accepted non-finite %+v", ev)
		}
	}
	// Deep copy: nested payloads and pointer fields never alias the source.
	original, err := parseCompanionStudioLayeredEvents(studioLayeredEventsJSON, 2)
	if err != nil {
		t.Fatal(err)
	}
	cp := copyCompanionStudioLayeredEvents(original)
	*original[0].Seq = 99
	*original[1].Weight = 0.99
	original[2].Payload["nested"].(map[string]any)["n"] = float64(99)
	if *cp[0].Seq != 0 || *cp[1].Weight != 0 || cp[2].Payload["nested"].(map[string]any)["n"] != float64(1) {
		t.Fatalf("copy aliased source: %+v", cp)
	}
	if copyCompanionStudioLayeredEvents(nil) != nil {
		t.Fatal("nil copy not nil")
	}
}

func TestCompanionStudioLayeredCaptureMultipartBounds(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionStudioCaptureBind(t, f)
	base := []studioLayeredField{{"pack_id", "studio"}}
	with := func(extra ...studioLayeredField) []studioLayeredField {
		return append(append([]studioLayeredField{}, base...), extra...)
	}
	up, status, note := studioLayeredRead(t, f, with(
		studioLayeredField{"layered", "1"},
		studioLayeredField{"layered_events", studioLayeredEventsJSON},
		studioLayeredField{"layered_events_truncated", "1"}), nil)
	if status != 0 || !up.layered || !up.layeredTruncated || !up.hasLayeredEvents {
		t.Fatalf("valid layered read status=%d note=%s up=%+v", status, note, up)
	}
	studioLayeredAssertEvents(t, up.layeredEvents)
	for _, tc := range []struct {
		name   string
		fields []studioLayeredField
		png    []byte
		want   int
		what   string
	}{
		{"truncated false without layered", with(studioLayeredField{"layered_events_truncated", "0"}), nil, 0, ""},
		{"layered word form", with(studioLayeredField{"layered", "true"}), nil, 0, ""},
		{"layered bogus", with(studioLayeredField{"layered", "bogus"}), nil, 400, "invalid layered"},
		{"truncated bogus", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events_truncated", "bogus"}), nil, 400, "invalid layered_events_truncated"},
		{"truncated without layered", with(studioLayeredField{"layered_events_truncated", "1"}), nil, 400, "requires layered=1"},
		{"events without layered", with(studioLayeredField{"layered_events", "[]"}), nil, 400, "layered_events requires"},
		{"events beyond 30s read horizon", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events", `[{"t_sec":31,"type":"mark","clip":"wave","mark":"hit"}]`}), nil, 400, "t_sec"},
		{"error normalization", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_error", "  replay\n\t unavailable\x00 now  "}), nil, 0, ""},
		{"error whitespace only", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_error", " \n\t "}), nil, 400, "non-empty"},
		{"error without layered", with(studioLayeredField{"layered_error", "nope"}), nil, 400, "layered_error requires"},
		{"error with events", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events", "[]"}, studioLayeredField{"layered_error", "nope"}), nil, 400, "layered_error excludes"},
		{"error exactly 1024", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_error", strings.Repeat("x", 1024)}), nil, 0, ""},
		{"error 1025", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_error", strings.Repeat("x", 1025)}), nil, 413, "too large"},
		{"generic part exactly 1024", with(studioLayeredField{"bogus", strings.Repeat("y", 1024)}), nil, 0, ""},
		{"generic part 1025", with(studioLayeredField{"bogus", strings.Repeat("y", 1025)}), nil, 413, "too large"},
		{"note part 1025", with(studioLayeredField{"note", strings.Repeat("n", 1025)}), nil, 413, "too large"},
		{"events part exactly 64KiB", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events", "[" + strings.Repeat(" ", 65534) + "]"}), nil, 0, ""},
		{"events part 64KiB plus one", with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events", "[" + strings.Repeat(" ", 65535) + "]"}), nil, 413, "too large"},
	} {
		up, status, note := studioLayeredRead(t, f, tc.fields, tc.png)
		if status != tc.want || (tc.what != "" && !strings.Contains(note, tc.what)) {
			t.Errorf("%s: status=%d note=%q want %d %q", tc.name, status, note, tc.want, tc.what)
		}
		if tc.name == "error normalization" && up.layeredError != "replay unavailable now" {
			t.Errorf("normalized error %q", up.layeredError)
		}
		if tc.name == "error exactly 1024" && len(up.layeredError) != 1024 {
			t.Errorf("1024 error len %d", len(up.layeredError))
		}
	}
	// Part count cap: 24 parts pass, the 25th is refused.
	parts := func(n int) []studioLayeredField {
		out := with()
		for i := 0; i < n-1; i++ {
			out = append(out, studioLayeredField{fmt.Sprintf("bogus%d", i), "v"})
		}
		return out
	}
	if _, status, note := studioLayeredRead(t, f, parts(24), nil); status != 0 {
		t.Errorf("24 parts: %d %s", status, note)
	}
	if _, status, _ := studioLayeredRead(t, f, parts(25), nil); status != 400 {
		t.Errorf("25 parts: %d", status)
	}
	// Duplicate image parts are refused.
	{
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		_ = writer.WriteField("pack_id", "studio")
		for _, name := range []string{"a.png", "b.png"} {
			part, _ := writer.CreateFormFile("image", name)
			_, _ = part.Write(companionStudioTestPNG(t))
		}
		_ = writer.Close()
		r := authRequest("POST", companionStudioRoute+"/capture", body.String())
		r.AddCookie(f.cookie)
		r.Header.Set("Origin", companionTestOrigin)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		if _, status, note := companionStudioReadCapture(httptest.NewRecorder(), r); status != 400 || !strings.Contains(note, "one capture image") {
			t.Errorf("duplicate image: %d %s", status, note)
		}
	}
	// Total body cap is raised by the 64KiB timeline allowance: a max image
	// plus a max layered_events part fits; pushing past the raised cap fails.
	bigPNG := make([]byte, companionStudioCaptureMax)
	padded := "[" + strings.Repeat(" ", 65534) + "]" // exactly 64 KiB
	fit := with(studioLayeredField{"layered", "1"}, studioLayeredField{"layered_events", padded})
	if up, status, note := studioLayeredRead(t, f, fit, bigPNG); status != 0 || len(up.png) != companionStudioCaptureMax {
		t.Fatalf("raised total cap fit: status=%d note=%s png=%d", status, note, len(up.png))
	}
	over := append([]studioLayeredField{}, fit...)
	for i := 0; i < 20; i++ {
		over = append(over, studioLayeredField{fmt.Sprintf("pad%d", i), strings.Repeat("p", 1024)})
	}
	if _, status, _ := studioLayeredRead(t, f, over, bigPNG); status != 413 {
		t.Errorf("over raised total cap: %d", status)
	}
	// layered_error over a plain PNG POST (query-carried) is not multipart.
	{
		r := authRequest("POST", companionStudioRoute+"/capture?pack_id=studio&capture_id=x&layered=1&layered_error=nope", string(companionStudioTestPNG(t)))
		r.AddCookie(f.cookie)
		r.Header.Set("Origin", companionTestOrigin)
		r.Header.Set("Content-Type", "image/png")
		if _, status, note := companionStudioReadCapture(httptest.NewRecorder(), r); status != 400 || !strings.Contains(note, "multipart") {
			t.Errorf("query layered_error: %d %s", status, note)
		}
	}
}

func TestCompanionStudioLayeredCaptureSSEPayload(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	hub := companionStudioCaptureBrowser(t, f)
	publish := func(opts CompanionStudioCaptureOptions, view string, multi bool, deadline time.Time) map[string]any {
		seq, _, _ := hub.since(0)
		f.d.publishCompanionStudioCaptureAt("studio", "layered-sse", opts, view, multi, deadline)
		_, records, _ := hub.since(seq)
		if len(records) != 1 || records[0].name != companionStudioCaptureEvent {
			t.Fatalf("records %+v", records)
		}
		var payload map[string]any
		if err := json.Unmarshal(records[0].data, &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}
	deadline := time.UnixMilli(1768000000123).UTC()
	full := publish(CompanionStudioCaptureOptions{
		Layered: true, HideProps: true, TimesSec: []float64{0, 1},
		LayeredEvents:      []CompanionStudioLayeredInputEvent{{AtSec: 0.5, Kind: "detonate", Payload: map[string]any{"radius": 2.0}}},
		LayeredDurationSec: studioLayeredDuration(2),
	}, "front_side", true, deadline)
	if full["layered"] != true || full["deadline_unix_ms"] != float64(1768000000123) || full["layered_duration_sec"] != 2.0 ||
		full["view"] != "front_side" || full["hide_props"] != true {
		t.Fatalf("full payload %v", full)
	}
	events, _ := full["layered_events"].([]any)
	if len(events) != 1 {
		t.Fatalf("payload events %v", full["layered_events"])
	}
	first, _ := events[0].(map[string]any)
	if first["at_sec"] != 0.5 || first["kind"] != "detonate" || first["payload"].(map[string]any)["radius"] != 2.0 {
		t.Fatalf("payload event %v", first)
	}
	for _, key := range []string{"layered_preset", "frames", "overlay"} {
		if _, ok := full[key]; ok {
			t.Errorf("unexpected %s in %v", key, full)
		}
	}
	// Bare layered with a zero deadline: no deadline key, no optional keys.
	bare := publish(CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}}, "front_side", true, time.Time{})
	if bare["layered"] != true {
		t.Fatalf("bare payload %v", bare)
	}
	for _, key := range []string{"deadline_unix_ms", "layered_events", "layered_preset", "layered_duration_sec"} {
		if _, ok := bare[key]; ok {
			t.Errorf("bare payload carried %s: %v", key, bare)
		}
	}
	// The legacy wrapper (zero deadline) never invents a deadline.
	seq, _, _ := hub.since(0)
	f.d.publishCompanionStudioCapture("studio", "layered-sse", CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}}, "front_side", true)
	_, records, _ := hub.since(seq)
	var legacy map[string]any
	if err := json.Unmarshal(records[0].data, &legacy); err != nil {
		t.Fatal(err)
	}
	if _, ok := legacy["deadline_unix_ms"]; ok {
		t.Errorf("legacy wrapper emitted deadline: %v", legacy)
	}
	// Solo payloads never carry layered or deadline keys, even when a
	// deadline is available to the publisher.
	n := 3
	solo := publish(CompanionStudioCaptureOptions{Frames: &n}, "front_side", true, deadline)
	for _, key := range []string{"layered", "layered_events", "layered_preset", "layered_duration_sec", "deadline_unix_ms"} {
		if _, ok := solo[key]; ok {
			t.Errorf("solo payload carried %s: %v", key, solo)
		}
	}
	if solo["frames"] != 3.0 || solo["view"] != "front_side" {
		t.Fatalf("solo payload %v", solo)
	}
}

func TestCompanionStudioLayeredCaptureWaiterUpload(t *testing.T) {
	png := companionStudioTestPNG(t)
	layeredOpts := func() CompanionStudioCaptureOptions {
		return CompanionStudioCaptureOptions{Layered: true, HideProps: true, TimesSec: []float64{0, 1, 2},
			LayeredEvents: []CompanionStudioLayeredInputEvent{{AtSec: 0.5, Kind: "detonate"}}}
	}
	fakeClock := func(t *testing.T, f companionClipFixture, wantWait time.Duration) *chan time.Time {
		t.Helper()
		clock := make(chan time.Time, 4)
		f.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) {
			if wait != wantWait && wantWait != 0 {
				t.Errorf("capture wait %v want %v", wait, wantWait)
			}
			return clock, func() {}
		}
		return &clock
	}

	// Successful layered upload: acknowledgement, timeline, truncation
	// propagation, stored metadata deep copy, single claim.
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"wave","playhead_s":0.75,"selected_at_s":0.5}`)
	hub := companionStudioCaptureBrowser(t, f)
	fakeClock(t, f, 30*time.Second)
	id, call, payload := studioLayeredStartCapture(t, f, session, hub, layeredOpts())
	issued, _ := payload["issued_ms"].(float64)
	deadlineMS, _ := payload["deadline_unix_ms"].(float64)
	if payload["layered"] != true || deadlineMS <= issued || deadlineMS-issued > 30000 || deadlineMS-float64(time.Now().UnixMilli()) > 30000 || deadlineMS-float64(time.Now().UnixMilli()) < 20000 {
		t.Fatalf("SSE deadline payload %v", payload)
	}
	fields := []studioLayeredField{{"pack_id", "studio"}, {"reply_id", session.ReplyID}, {"capture_id", id}, {"layered", "1"}, {"layered_events", studioLayeredEventsJSON}, {"layered_events_truncated", "1"}}
	w := studioLayeredPost(t, f, fields, png)
	if w.Code != 200 {
		t.Fatalf("layered upload %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"layered_events_truncated":true`) {
		t.Errorf("response missing truncated: %s", w.Body)
	}
	result := companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !result.Captured || !result.Layered || !result.LayeredEventsTruncated || result.ClipKey != "wave" || result.Playhead != 0.75 {
		t.Fatalf("layered result %+v", result)
	}
	studioLayeredAssertEvents(t, result.LayeredEvents)
	wstestutil.WaitSignal(t, "layered waiter resolved", call.done)
	if call.err != nil || !call.result.Captured || !call.result.Layered || !call.result.LayeredEventsTruncated {
		t.Fatalf("waiter result %+v err=%v", call.result, call.err)
	}
	studioLayeredAssertEvents(t, call.result.LayeredEvents)
	if stored, err := os.ReadFile(result.AttachmentPath); err != nil || !bytes.Equal(stored, png) {
		t.Fatalf("stored png %v", err)
	}
	last := f.d.companionStudioLastCapture(session.ReplyID)
	if last == nil || !last.Layered || !last.LayeredEventsTruncated {
		t.Fatalf("last capture %+v", last)
	}
	studioLayeredAssertEvents(t, last.LayeredEvents)
	// Mutating waiter/result/metadata copies never rewrites stored metadata.
	*call.result.LayeredEvents[0].Seq = 99
	call.result.LayeredEvents[2].Payload["nested"].(map[string]any)["n"] = float64(99)
	last.LayeredEvents[2].Payload["nested"].(map[string]any)["n"] = float64(42)
	refetched := f.d.companionStudioLastCapture(session.ReplyID)
	if *refetched.LayeredEvents[0].Seq != 0 || refetched.LayeredEvents[2].Payload["nested"].(map[string]any)["n"] != float64(1) {
		t.Fatalf("stored metadata aliased: %+v", refetched.LayeredEvents)
	}
	if w := studioLayeredPost(t, f, fields, png); w.Code != 409 {
		t.Fatalf("second layered claim %d %s", w.Code, w.Body)
	}
	if files := companionStudioCaptureFiles(t, f, session.ReplyID); len(files) != 1 {
		t.Fatalf("files %d", len(files))
	}

	// Fresh fixture for the remaining waiter branches sharing one daemon.
	f = newCompanionClipFixture(t, "")
	session = companionStudioCaptureBind(t, f)
	hub = companionStudioCaptureBrowser(t, f)
	fakeClock(t, f, 0)
	starter := func(opts CompanionStudioCaptureOptions) (string, *companionStudioCaptureCall, map[string]any) {
		return studioLayeredStartCapture(t, f, session, hub, opts)
	}

	// Layered acknowledgement without events and without the truncated
	// part: layered:true is set, the flag key is omitted (6355).
	id, call, _ = starter(CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	w = studioLayeredPost(t, f, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}}, png)
	if w.Code != 200 {
		t.Fatalf("bare layered upload %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "layered_events_truncated") {
		t.Errorf("false truncated emitted: %s", w.Body)
	}
	result = companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !result.Layered || result.LayeredEventsTruncated || len(result.LayeredEvents) != 0 {
		t.Fatalf("bare layered result %+v", result)
	}
	wstestutil.WaitSignal(t, "bare layered waiter", call.done)
	if last = f.d.companionStudioLastCapture(session.ReplyID); last == nil || !last.Layered || last.LayeredEventsTruncated {
		t.Fatalf("bare last %+v", last)
	}
	if raw, _ := json.Marshal(last); strings.Contains(string(raw), "layered_events_truncated") {
		t.Errorf("stored metadata emitted false truncated: %s", raw)
	}

	// Old tab, no render metadata: PNG returns with the degraded note and
	// layered:false (the acknowledgement the Mode D button checks).
	id, call, _ = starter(CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	w = companionStudioUpload(f, "pack_id=studio&capture_id="+id, png)
	if w.Code != 200 {
		t.Fatalf("old tab upload %d %s", w.Code, w.Body)
	}
	result = companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !result.Captured || result.Layered || result.Note != "layered replay not rendered (older Rig Studio tab)" || result.Mode != "single" || result.View != "quad" || result.FrameCount != 1 {
		t.Fatalf("old tab result %+v", result)
	}
	wstestutil.WaitSignal(t, "old tab waiter", call.done)
	if call.result.Layered || !strings.Contains(call.result.Note, "layered replay not rendered") {
		t.Fatalf("old tab waiter %+v", call.result)
	}
	if last = f.d.companionStudioLastCapture(session.ReplyID); last == nil || last.Layered || !strings.Contains(last.Note, "layered replay not rendered") {
		t.Fatalf("old tab last %+v", last)
	}

	// Old tab with render metadata: degraded note leads, tab note kept.
	id, call, _ = starter(CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	w = studioLayeredPost(t, f, []studioLayeredField{
		{"pack_id", "studio"}, {"capture_id", id}, {"mode", "sequence"}, {"view", "side"},
		{"frame_count", "2"}, {"frame_times_s", "[0,1]"}, {"note", "tab note"}}, png)
	if w.Code != 200 {
		t.Fatalf("old tab meta upload %d %s", w.Code, w.Body)
	}
	result = companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if result.Layered || result.Note != "layered replay not rendered (older Rig Studio tab); tab note" || result.Mode != "sequence" || result.View != "side" || result.FrameCount != 2 {
		t.Fatalf("old tab meta result %+v", result)
	}
	wstestutil.WaitSignal(t, "old tab meta waiter", call.done)

	// Layered upload cannot claim a solo waiter; the solo upload still can,
	// and the solo SSE payload carries no layered/deadline keys.
	id, call, payload = starter(CompanionStudioCaptureOptions{})
	for _, key := range []string{"layered", "deadline_unix_ms"} {
		if _, ok := payload[key]; ok {
			t.Errorf("solo SSE carried %s: %v", key, payload)
		}
	}
	w = studioLayeredPost(t, f, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}, {"layered_events", "[]"}}, png)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "non-layered") {
		t.Fatalf("layered-on-solo %d %s", w.Code, w.Body)
	}
	if !studioLayeredWaiterPending(t, f, session, id) {
		t.Fatal("solo waiter consumed by layered rejection")
	}
	if w = companionStudioUpload(f, "pack_id=studio&capture_id="+id, png); w.Code != 200 {
		t.Fatalf("solo upload after rejection %d %s", w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "solo waiter", call.done)
	if call.result.Layered || !call.result.Captured {
		t.Fatalf("solo waiter result %+v", call.result)
	}

	// A timeline beyond the waiter's own horizon is rejected before the
	// claim; an event exactly at the horizon then succeeds.
	id, call, _ = starter(CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 2}})
	over := `[{"t_sec":3,"type":"mark","clip":"wave","mark":"late"}]`
	w = studioLayeredPost(t, f, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}, {"layered_events", over}}, png)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "t_sec") {
		t.Fatalf("over-horizon %d %s", w.Code, w.Body)
	}
	if !studioLayeredWaiterPending(t, f, session, id) {
		t.Fatal("waiter consumed by over-horizon rejection")
	}
	w = studioLayeredPost(t, f, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}, {"layered_events", studioLayeredEventsJSON}}, png)
	if w.Code != 200 {
		t.Fatalf("at-horizon upload %d %s", w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "at-horizon waiter", call.done)
	if !call.result.Layered || !call.result.Captured {
		t.Fatalf("at-horizon result %+v", call.result)
	}
}

func TestCompanionStudioLayeredCaptureExplicitFailure(t *testing.T) {
	png := companionStudioTestPNG(t)
	failFields := func(id string) []studioLayeredField {
		return []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}, {"layered_error", "  sm still\n\tloading\x00"}}
	}
	// Integrated: a bound pending layered waiter resolves captured:false
	// immediately, with no attachment and no last-capture mutation.
	f := newCompanionClipFixture(t, "")
	session := companionStudioCaptureBind(t, f)
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"wave","playhead_s":1.25,"selected_at_s":0.5}`)
	seed := companionStudioUpload(f, "pack_id=studio&reply_id="+session.ReplyID, png)
	if seed.Code != 200 {
		t.Fatalf("seed upload %d %s", seed.Code, seed.Body)
	}
	seedLast, err := json.Marshal(f.d.companionStudioLastCapture(session.ReplyID))
	if err != nil || len(seedLast) == 0 {
		t.Fatalf("seed last %v", err)
	}
	hub := companionStudioCaptureBrowser(t, f)
	clock := make(chan time.Time, 1)
	f.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) { return clock, func() {} }
	id, call, _ := studioLayeredStartCapture(t, f, session, hub, CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	fields := append(failFields(id), studioLayeredField{"reply_id", session.ReplyID})
	w := studioLayeredPost(t, f, fields, nil)
	if w.Code != 200 {
		t.Fatalf("explicit failure %d %s", w.Code, w.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"attachment_path", "filename", "attachment_url"} {
		if _, ok := body[key]; ok {
			t.Errorf("failure body carried %s: %s", key, w.Body)
		}
	}
	result := companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if result.Connected != true || result.Captured || !result.Layered || result.CaptureID != id || result.Note != "sm still loading" || result.ClipKey != "wave" || result.Playhead != 1.25 {
		t.Fatalf("failure result %+v", result)
	}
	wstestutil.WaitSignal(t, "failure waiter resolved", call.done)
	if call.err != nil || call.result.Captured || !call.result.Layered || call.result.Note != "sm still loading" || call.result.CaptureID != id {
		t.Fatalf("waiter failure %+v err=%v", call.result, call.err)
	}
	if files := companionStudioCaptureFiles(t, f, session.ReplyID); len(files) != 1 {
		t.Fatalf("failure wrote attachments: %d", len(files))
	}
	afterLast, _ := json.Marshal(f.d.companionStudioLastCapture(session.ReplyID))
	if string(afterLast) != string(seedLast) {
		t.Fatalf("failure mutated last capture\nseed %s\nafter %s", seedLast, afterLast)
	}
	if w := studioLayeredPost(t, f, fields, nil); w.Code != 409 {
		t.Fatalf("second explicit failure %d %s", w.Code, w.Body)
	}
	if w := companionStudioUpload(f, "pack_id=studio&capture_id="+id, png); w.Code != 409 {
		t.Fatalf("upload after failure %d %s", w.Code, w.Body)
	}

	// Rejection matrix over manually installed waiters. Every rejection
	// before the claim leaves the waiter alive (proven by a follow-up
	// accepted post), except unknown/expired ids which are terminal.
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, f companionClipFixture, session CompanionStudioSession, waiter *companionStudioCaptureWaiter)
		layered bool
		fields  func(id string) []studioLayeredField
		png     []byte
		want    int
		what    string
	}{
		{
			name: "with image", layered: true, png: png, want: 400, what: "must not include an image",
			fields: func(id string) []studioLayeredField { return failFields(id) },
		},
		{
			name: "without capture id", layered: true, want: 400, what: "bound capture_id",
			fields: func(string) []studioLayeredField {
				return []studioLayeredField{{"pack_id", "studio"}, {"layered", "1"}, {"layered_error", "unavailable"}}
			},
		},
		{
			name: "expired waiter", layered: true, want: 409, what: "expired",
			setup: func(t *testing.T, f companionClipFixture, session CompanionStudioSession, waiter *companionStudioCaptureWaiter) {
				waiter.deadline = time.Now().Add(-time.Second)
			},
			fields: func(id string) []studioLayeredField { return failFields(id) },
		},
		{
			name: "solo waiter", layered: false, want: 400, what: "layered capture request",
			fields: func(id string) []studioLayeredField { return failFields(id) },
		},
		{
			name: "wrong reply", layered: true, want: 404, what: "",
			fields: func(id string) []studioLayeredField {
				return append(failFields(id), studioLayeredField{"reply_id", "otherreply"})
			},
		},
		{
			name: "error plus events", layered: true, want: 400, what: "excludes",
			fields: func(id string) []studioLayeredField {
				return append(failFields(id), studioLayeredField{"layered_events", "[]"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			session := companionStudioCaptureBind(t, f)
			waiter := studioLayeredInstallWaiter(t, f, session, "failcase", tc.layered, 30)
			if tc.setup != nil {
				tc.setup(t, f, session, waiter)
			}
			w := studioLayeredPost(t, f, tc.fields("failcase"), tc.png)
			if w.Code != tc.want || (tc.what != "" && !strings.Contains(w.Body.String(), tc.what)) {
				t.Fatalf("status=%d body=%s want %d %q", w.Code, w.Body, tc.want, tc.what)
			}
			switch tc.name {
			case "expired waiter":
				if studioLayeredWaiterPending(t, f, session, "failcase") {
					t.Fatal("expired waiter left pending")
				}
			case "solo waiter":
				if !studioLayeredWaiterPending(t, f, session, "failcase") {
					t.Fatal("solo waiter consumed")
				}
				if w := companionStudioUpload(f, "pack_id=studio&capture_id=failcase", png); w.Code != 200 {
					t.Fatalf("solo upload after rejection %d %s", w.Code, w.Body)
				}
				select {
				case got := <-waiter.done:
					if !got.Captured || got.Layered {
						t.Fatalf("solo waiter result %+v", got)
					}
				default:
					t.Fatal("solo waiter not resolved")
				}
			default:
				if !studioLayeredWaiterPending(t, f, session, "failcase") {
					t.Fatal("waiter consumed by rejection")
				}
				if w := studioLayeredPost(t, f, failFields("failcase"), nil); w.Code != 200 {
					t.Fatalf("follow-up failure %d %s", w.Code, w.Body)
				}
				select {
				case got := <-waiter.done:
					if got.Captured || !got.Layered || got.Note != "sm still loading" {
						t.Fatalf("follow-up result %+v", got)
					}
				default:
					t.Fatal("waiter not resolved by follow-up")
				}
				if files := companionStudioCaptureFiles(t, f, session.ReplyID); len(files) != 0 {
					t.Fatalf("failure path wrote %d files", len(files))
				}
			}
		})
	}
	// Unknown capture id and the upload-first ordering are terminal 409s.
	f2 := newCompanionClipFixture(t, "")
	session2 := companionStudioCaptureBind(t, f2)
	if w := studioLayeredPost(t, f2, failFields("nope"), nil); w.Code != 409 {
		t.Fatalf("unknown failure id %d %s", w.Code, w.Body)
	}
	waiter := studioLayeredInstallWaiter(t, f2, session2, "ordered", true, 30)
	if w := studioLayeredPost(t, f2, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", "ordered"}, {"layered", "1"}}, png); w.Code != 200 {
		t.Fatalf("ordered upload %d %s", w.Code, w.Body)
	}
	select {
	case got := <-waiter.done:
		if !got.Captured || !got.Layered {
			t.Fatalf("ordered result %+v", got)
		}
	default:
		t.Fatal("ordered waiter unresolved")
	}
	if w := studioLayeredPost(t, f2, failFields("ordered"), nil); w.Code != 409 {
		t.Fatalf("failure after upload %d %s", w.Code, w.Body)
	}
}

func TestCompanionStudioLayeredCaptureManualAndDeadline(t *testing.T) {
	png := companionStudioTestPNG(t)
	// Disconnected layered capture: layered:true on the result, no SSE.
	f2 := newCompanionClipFixture(t, "")
	session2 := companionStudioCaptureBind(t, f2)
	out, err := f2.d.CompanionStudioCapture(context.Background(), session2.ReplyID, CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	if err != nil || !out.Layered || out.Connected || out.Captured || !strings.Contains(out.Note, "no Rig Studio tab") {
		t.Fatalf("disconnected layered %+v err=%v", out, err)
	}
	if _, records, _ := f2.d.companionStudioHub("studio").since(0); len(records) != 0 {
		t.Fatal("disconnected layered capture published SSE")
	}
	// Manual (unbound) layered upload is acknowledged and stored; manual
	// solo upload carries no layered keys.
	w := studioLayeredPost(t, f2, []studioLayeredField{{"pack_id", "studio"}, {"reply_id", session2.ReplyID}, {"layered", "1"}, {"layered_events", studioLayeredEventsJSON}, {"layered_events_truncated", "1"}}, png)
	if w.Code != 200 {
		t.Fatalf("manual layered %d %s", w.Code, w.Body)
	}
	result := companionRouteDecode[CompanionStudioCaptureResult](t, w)
	if !result.Captured || !result.Layered || !result.LayeredEventsTruncated {
		t.Fatalf("manual layered result %+v", result)
	}
	studioLayeredAssertEvents(t, result.LayeredEvents)
	if last := f2.d.companionStudioLastCapture(session2.ReplyID); last == nil || !last.Layered || !last.LayeredEventsTruncated {
		t.Fatalf("manual layered last %+v", last)
	}
	w = companionStudioUpload(f2, "pack_id=studio&reply_id="+session2.ReplyID, png)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"layered"`) {
		t.Fatalf("manual solo %d %s", w.Code, w.Body)
	}
	// Layered deadline: the existing 30s multi-frame wait governs, the
	// timeout result stays layered, and late uploads are refused.
	f3 := newCompanionClipFixture(t, "")
	session3 := companionStudioCaptureBind(t, f3)
	hub3 := companionStudioCaptureBrowser(t, f3)
	clock := make(chan time.Time, 1)
	f3.d.companionStudio.captureTimer = func(wait time.Duration) (<-chan time.Time, func()) {
		if wait != 30*time.Second {
			t.Errorf("layered wait %v", wait)
		}
		return clock, func() {}
	}
	id, call, payload := studioLayeredStartCapture(t, f3, session3, hub3, CompanionStudioCaptureOptions{Layered: true, TimesSec: []float64{0, 1}})
	if _, ok := payload["deadline_unix_ms"]; !ok {
		t.Fatalf("layered SSE missing deadline: %v", payload)
	}
	clock <- time.Now()
	wstestutil.WaitSignal(t, "layered timeout", call.done)
	if call.err != nil || !call.result.Layered || !call.result.Connected || call.result.Captured || !strings.Contains(call.result.Note, "30 seconds") {
		t.Fatalf("layered timeout result %+v err=%v", call.result, call.err)
	}
	if w := studioLayeredPost(t, f3, []studioLayeredField{{"pack_id", "studio"}, {"capture_id", id}, {"layered", "1"}, {"layered_events", "[]"}}, png); w.Code != 409 {
		t.Fatalf("late layered upload %d %s", w.Code, w.Body)
	}
	if files := companionStudioCaptureFiles(t, f3, session3.ReplyID); len(files) != 0 {
		t.Fatalf("timed out layered wrote %d files", len(files))
	}
}
