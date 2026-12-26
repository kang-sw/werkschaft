package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// steppingTracker's clock advances by step on every reading, so each call lasts
// at least step.
func steppingTracker(step time.Duration) *CallTracker {
	tracker := NewCallTracker()
	var mu sync.Mutex
	now := time.Unix(1_000, 0)
	tracker.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(step)
		return now
	}
	return tracker
}

// trackedRun records one call that lasts took on the tracker's fake clock.
func trackedRun(tracker *CallTracker, reqBytes int, took time.Duration, resp response) {
	now := time.Unix(1_000, 0).Add(time.Duration(reqBytes) * time.Minute)
	tracker.now = func() time.Time { return now }
	call := tracker.begin(reqBytes)
	call.setResponse(resp)
	now = now.Add(took)
	call.end()
}

func snapshotJSON(t *testing.T, snapshot wsdashboard.ProfileCalls) string {
	t.Helper()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCallTrackerNilPathAllocatesNothing(t *testing.T) {
	var call *trackedCall
	resp := toolTextResponse(nil, "text", nil)
	if n := testing.AllocsPerRun(100, func() {
		call.setToolName("doc")
		call.setResponse(resp)
		call.end()
	}); n != 0 {
		t.Fatalf("nil handle allocated %v times", n)
	}

	s, key := newParallelDoTestServer(t)
	answer := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "doc", map[string]any{"session_key": key, "tool": "doc"}, nil))
	if answer.Error != nil || responseIsError(answer) {
		t.Fatalf("untracked server did not answer: %s", doResponseText(answer))
	}
}

func TestCallTrackerKeepsSlowOrLargeCalls(t *testing.T) {
	small := toolTextResponse(nil, "ok", nil)
	large := toolTextResponse(nil, strings.Repeat("a", callTrackerLarge), nil)
	almost := toolTextResponse(nil, strings.Repeat("a", callTrackerLarge-1), nil)
	half := strings.Repeat("a", callTrackerLarge/2)
	blocks := response{Result: map[string]any{"content": []contentBlock{{Type: "text", Text: half}, {Type: "image", Data: half}}}}
	unknownShape := response{Result: map[string]any{"content": []any{map[string]any{"text": half + half}}}}

	for name, tc := range map[string]struct {
		took      time.Duration
		resp      response
		kept      bool
		respBytes int64
	}{
		"fast and small":  {took: time.Second - time.Nanosecond, resp: small},
		"one second":      {took: time.Second, resp: small, kept: true, respBytes: 2},
		"one MiB":         {resp: large, kept: true, respBytes: callTrackerLarge},
		"under one MiB":   {resp: almost},
		"text and images": {resp: blocks, kept: true, respBytes: callTrackerLarge},
		"unknown shape":   {resp: unknownShape},
		"protocol error":  {took: time.Second, resp: errorResponse(nil, -32602, "bad"), kept: true},
	} {
		tracker := NewCallTracker()
		trackedRun(tracker, 7, tc.took, tc.resp)
		got := tracker.Snapshot()
		if len(got.InFlight) != 0 || (len(got.Completed) == 1) != tc.kept {
			t.Fatalf("%s: snapshot = %+v", name, got)
		}
		if !tc.kept {
			continue
		}
		start := time.Unix(1_000, 0).Add(7 * time.Minute)
		want := wsdashboard.ProfileCall{ToolName: unknownToolName, StartUnixMS: start.UnixMilli(), ReqBytes: 7, EndUnixMS: start.Add(tc.took).UnixMilli(), RespBytes: tc.respBytes}
		if got.Completed[0] != want {
			t.Fatalf("%s: entry = %+v, want %+v", name, got.Completed[0], want)
		}
	}
}

func TestCallTrackerRingOrderingAndOwnership(t *testing.T) {
	tracker := NewCallTracker()
	if empty := tracker.Snapshot(); empty.InFlight == nil || empty.Completed == nil {
		t.Fatalf("empty snapshot has nil lists: %+v", empty)
	}
	const total = callTrackerRing + 6
	// reqBytes also sets the start time; completion runs in reverse start order
	// within each pair, so ordering cannot come from the ring.
	for i := 0; i < total; i += 2 {
		for _, n := range []int{i + 1, i} {
			trackedRun(tracker, n, time.Second, response{})
		}
	}
	clock := time.Unix(1_000, 0)
	tracker.now = func() time.Time { return clock }
	var open []*trackedCall
	for i := 8; i > 0; i-- {
		clock = time.Unix(int64(i), 0)
		open = append(open, tracker.begin(i))
	}

	got := tracker.Snapshot()
	if len(got.Completed) != callTrackerRing || len(got.InFlight) != len(open) {
		t.Fatalf("kept %d completed and %d in flight", len(got.Completed), len(got.InFlight))
	}
	for i, entry := range got.Completed {
		if entry.ReqBytes != int64(total-callTrackerRing+i) {
			t.Fatalf("completed[%d] = %+v, want the newest %d ordered by start", i, entry, callTrackerRing)
		}
	}
	for i, entry := range got.InFlight {
		if entry.ReqBytes != int64(i+1) || entry.EndUnixMS != 0 || entry.RespBytes != 0 {
			t.Fatalf("in_flight[%d] = %+v", i, entry)
		}
	}

	want := snapshotJSON(t, got)
	got.Completed[0].ToolName, got.InFlight[0].ToolName = "changed", "changed"
	if again := snapshotJSON(t, tracker.Snapshot()); again != want {
		t.Fatalf("a snapshot aliases tracker state: %s", again)
	}
	for _, call := range open {
		call.end()
	}
}

func TestCallTrackerNameIsRegisteredAndSetOnce(t *testing.T) {
	tracker := steppingTracker(time.Second)
	call := tracker.begin(1)
	call.setToolName("not.a.tool")
	if got := tracker.Snapshot().InFlight[0].ToolName; got != unknownToolName {
		t.Fatalf("unregistered name stored as %q", got)
	}
	call.setToolName("call")
	call.setToolName("doc")
	if got := tracker.Snapshot().InFlight[0].ToolName; got != "call" {
		t.Fatalf("name = %q, want the first registered one", got)
	}
	call.end()
}

func TestCallToolShowsInFlightCallAndSurvivesPanic(t *testing.T) {
	t.Parallel()
	s, key, host, _ := curlTestServer(t, true)
	s.callTracker = NewCallTracker()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	host.run = func(context.Context, wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		close(entered)
		<-release
		return wsdashboard.CurlResponse{Status: 200}, wsdashboard.CurlAudit{}, nil
	}
	req := doRequest(json.RawMessage("1"), curlTool, map[string]any{"session_key": key, "url": "https://example.test/"}, nil)
	go func() {
		defer close(done)
		s.callTool(context.Background(), req)
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "blocked call joined", done)
	})
	wstestutil.WaitSignal(t, "handler entered", entered)

	got := s.callTracker.Snapshot()
	if len(got.InFlight) != 1 || got.InFlight[0].ToolName != curlTool || got.InFlight[0].ReqBytes != int64(len(req.Params)) {
		t.Fatalf("in flight = %+v", got)
	}
	unblock()
	wstestutil.WaitSignal(t, "call returned", done)
	if got := s.callTracker.Snapshot(); len(got.InFlight) != 0 {
		t.Fatalf("finished call still in flight: %+v", got)
	}

	host.run = func(context.Context, wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		panic("handler panic")
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		s.callTool(context.Background(), req)
	}()
	if recovered != "handler panic" {
		t.Fatalf("panic did not propagate: %v", recovered)
	}
	if got := s.callTracker.Snapshot(); len(got.InFlight) != 0 {
		t.Fatalf("panicked call left in flight: %+v", got)
	}
}

func TestCallToolTracksOnlyOuterRegisteredNames(t *testing.T) {
	t.Parallel()
	const secret = "sk-SECRET-4f9a1c"
	s, key := newParallelDoTestServer(t)
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, []string{"runtime.read"})
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, callFallback: true}
	s.descriptorResolved = true

	for name, tc := range map[string]struct {
		tool    string
		args    map[string]any
		want    string
		succeed bool
	}{
		"unregistered name": {tool: "tool-" + secret, args: map[string]any{"session_key": key}, want: unknownToolName},
		"host alias":        {tool: aliases.advertised("runtime.read"), args: map[string]any{"session_key": key, "format": "json"}, want: "runtime.read", succeed: true},
		"call envelope":     {tool: "call", args: map[string]any{"tool": "runtime.read", "arguments": map[string]any{"format": "json"}, "session_key": key}, want: "call", succeed: true},
		"do":                {tool: "do", args: map[string]any{"session_key": key, "code": `return ws.doc({tool:"doc",format:"json"}); // ` + secret}, want: "do", succeed: true},
		"secret arguments":  {tool: "doc", args: map[string]any{"session_key": key, "tool": secret}, want: "doc"},
	} {
		// Every call is slow on this clock, so each one is kept.
		s.callTracker = steppingTracker(2 * time.Second)
		req := doRequest(json.RawMessage(`"id-`+secret+`"`), tc.tool, tc.args, map[string]any{"client": secret})
		resp := s.callTool(context.Background(), req)
		if tc.succeed && (resp.Error != nil || responseIsError(resp)) {
			t.Fatalf("%s: %s", name, doResponseText(resp))
		}
		got := s.callTracker.Snapshot()
		if len(got.InFlight) != 0 || len(got.Completed) != 1 || got.Completed[0].ToolName != tc.want {
			t.Fatalf("%s: snapshot = %+v", name, got)
		}
		if got.Completed[0].ReqBytes != int64(len(req.Params)) || got.Completed[0].RespBytes == 0 && resp.Error == nil {
			t.Fatalf("%s: sizes = %+v", name, got.Completed[0])
		}
		if text := snapshotJSON(t, got); strings.Contains(text, secret) || strings.Contains(text, key) {
			t.Fatalf("%s: request text entered the tracker: %s", name, text)
		}
	}
}

func TestCallTrackerConcurrentUse(t *testing.T) {
	tracker := steppingTracker(time.Second)
	resp := toolTextResponse(nil, "ok", nil)
	var wg sync.WaitGroup
	done := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				call := tracker.begin(i)
				var names sync.WaitGroup
				names.Add(1)
				go func() {
					defer names.Done()
					call.setToolName("doc")
				}()
				call.setToolName("do")
				tracker.Snapshot()
				names.Wait()
				call.setResponse(resp)
				call.end()
			}
		}()
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	wstestutil.WaitSignal(t, "tracker writers finished", done)
	got := tracker.Snapshot()
	if len(got.InFlight) != 0 || len(got.Completed) != callTrackerRing {
		t.Fatalf("kept %d completed and %d in flight", len(got.Completed), len(got.InFlight))
	}
}
