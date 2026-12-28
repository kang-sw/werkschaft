package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// curlTestHost stands for the daemon's transport and for the runner. Its jobs
// run in the call itself and settle before it returns.
type curlTestHost struct {
	calls   int
	refusal string
	ids     []string
	job     wsagent.CurlJobRequest
	request wsdashboard.CurlRequest
	result  wsdashboard.CurlResponse
	audit   wsdashboard.CurlAudit
	err     error
	jobs    []wsagent.CurlJobMetadata // the jobs the accessors can read
	run     func(context.Context, wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error)
}

func (h *curlTestHost) CurlAccessRefusal(id string) string {
	h.ids = append(h.ids, id)
	return h.refusal
}

func (h *curlTestHost) PrepareCurl(session wsdashboard.CurlSession, req wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
	h.calls++
	h.request = req
	return wsdashboard.CurlTransfer{
		Check: func() error { return nil },
		Run: func(ctx context.Context) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
			if h.run != nil {
				return h.run(ctx, session, req)
			}
			return h.result, h.audit, h.err
		},
	}, nil
}

func (h *curlTestHost) ExecOwner(id string) (wsagent.ExecOwner, error) {
	h.ids = append(h.ids, id)
	return wsagent.ExecOwner{ID: id, Gen: 3}, nil
}

func (h *curlTestHost) RunCurlJob(ctx context.Context, req wsagent.CurlJobRequest) (wsagent.CurlJobResult, error) {
	h.job = req
	transfer, err := req.Prepare(wsdashboard.CurlSession{}, req.Request)
	if err != nil {
		return wsagent.CurlJobResult{}, err
	}
	out, sent, err := transfer.Run(ctx)
	res := wsagent.CurlJobResult{CurlResponse: out, State: wsagent.CurlJobCompleted}
	report := res
	if err != nil {
		res.State, res.Error = wsagent.CurlJobFailed, err.Error()
		report.State, report.Error = wsagent.CurlJobFailed, "the HTTP request failed"
	}
	report.JobID, report.Headers, report.Body, report.Hint = "curl_test", nil, "", ""
	req.Audit(report, sent)
	return res, err
}

func (h *curlTestHost) CurlResult(owner string, _ uint64, _ string) (wsagent.CurlJobResult, error) {
	h.ids = append(h.ids, owner)
	if len(h.jobs) == 0 {
		return wsagent.CurlJobResult{}, wsagent.ErrCurlJobLost
	}
	return wsagent.CurlJobResult{CurlResponse: h.result, State: h.jobs[0].State, JobID: h.jobs[0].JobID}, nil
}

func (h *curlTestHost) CurlList(owner string, _ uint64) ([]wsagent.CurlJobMetadata, error) {
	h.ids = append(h.ids, owner)
	return h.jobs, nil
}

func (h *curlTestHost) CurlStop(owner string, _ uint64, _ string) (wsagent.CurlJobMetadata, error) {
	h.ids = append(h.ids, owner)
	if len(h.jobs) == 0 {
		return wsagent.CurlJobMetadata{}, wsagent.ErrCurlJobLost
	}
	return h.jobs[0], nil
}

// curlTestReadOnlyRefusal stands for the runner's live permission gate.
const curlTestReadOnlyRefusal = "read-only permission level"

// curlTestServer binds a top-level lead whose live permission is writable (on)
// or read-only.
func curlTestServer(t *testing.T, on bool) (*Server, string, *curlTestHost, *testRecordReader) {
	t.Helper()
	s, key := newParallelDoTestServer(t)
	h := &curlTestHost{result: wsdashboard.CurlResponse{Status: 201, StatusText: "Created", Headers: map[string]string{"X-Result": "response-header-private"}, Body: "response-body-private", Bytes: 21, DurationMS: 7}, audit: wsdashboard.CurlAudit{Method: "POST", Host: "example.test", Path: "/clean", ReqBytes: 11, RespBytes: 21}}
	if !on {
		h.refusal = curlTestReadOnlyRefusal
	}
	rec := wsagent.Record{ReplyID: "lead-curl", Lead: true, Backend: wsagent.BackendClaude}
	reader := newTestRecordReader(rec)
	s.conversation, s.recordReader, s.curlHost, s.curlAccessReader = rec.ReplyID, reader, h, h
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	return s, key, h, reader
}
func curlInvoke(t *testing.T, s *Server, key string, args map[string]any) response {
	t.Helper()
	cloned := map[string]any{"session_key": key}
	for k, v := range args {
		cloned[k] = v
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), curlTool, cloned, nil))
}
func curlSet(h *curlTestHost, on bool) {
	h.refusal = ""
	if !on {
		h.refusal = curlTestReadOnlyRefusal
	}
}
func curlAssertRefused(t *testing.T, resp response) {
	t.Helper()
	if resp.Error == nil && !responseIsError(resp) {
		t.Fatalf("admitted: %s", doResponseText(resp))
	}
}

func TestCurlDiscoveryAndExecutionLiveHotCache(t *testing.T) {
	t.Parallel()
	for _, start := range []bool{false, true} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			s, key, h, _ := curlTestServer(t, start)
			ordinaryToolInventory(t, s)
			for _, on := range []bool{start, true, false, true} {
				curlSet(h, on)
				if got := listToolNames(t, s)[curlTool]; got != on {
					t.Fatalf("list=%v want %v", got, on)
				}
				assertDocVisibility(t, s, key, curlTool, on)
				callList := invokeCompanionTestToolRaw(t, s, "call", map[string]any{"session_key": key})
				if strings.Contains(doResponseText(callList), "curl") != on {
					t.Fatal(doResponseText(callList))
				}
				for _, kind := range []string{"direct", "call", "do"} {
					before := h.calls
					var resp response
					switch kind {
					case "direct":
						resp = curlInvoke(t, s, key, map[string]any{"url": "https://example.test/clean"})
					case "call":
						resp = invokeCompanionTestToolRaw(t, s, "call", map[string]any{"tool": "curl", "session_key": key, "arguments": map[string]any{"url": "https://example.test/clean"}})
					case "do":
						resp = runDo(t, s, key, `const r=ws.curl({url:"https://example.test/clean"}); return [r.status, r.body];`)
					}
					if !on {
						curlAssertRefused(t, resp)
						if h.calls != before {
							t.Fatal("refusal called host")
						}
						continue
					}
					if resp.Error != nil || responseIsError(resp) || h.calls != before+1 {
						t.Fatalf("%s: %s", kind, doResponseText(resp))
					}
					if kind == "do" && !reflect.DeepEqual(doValue(t, resp), []any{float64(201), "response-body-private"}) {
						t.Fatal(doResponseText(resp))
					}
				}
				_, sk := s.codeModeCapabilityKeys(key, sessionEntry{scope: roleLead}, true)
				if sk.CurlAccessLive != on {
					t.Fatalf("stale surface: %+v", sk)
				}
			}
		})
	}
}

func TestCurlTier2AndTrustedHello(t *testing.T) {
	t.Parallel()
	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"curl_access":true}`), &hello); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hello, wsdashboard.ProxyHello{}) {
		t.Fatalf("wire hello kept the removed toggle: %+v", hello)
	}
	s, key, h, r := curlTestServer(t, false)
	wired := NewServerWithOptions(ServerOptions{Root: s.root, Env: s.environ(), Conversation: s.conversation, RecordReader: r, CurlHost: h, CurlAccessReader: h, FileWrites: s.fileWrites})
	t.Cleanup(wired.Close)
	if wired.curlHost != h || wired.curlAccessReader != h {
		t.Fatal("options did not wire independent host/reader seams")
	}
	// The hello's start-off snapshot is never a permanent discovery ceiling.
	curlSet(h, true)
	meta, ok := ToolCatalogMetadata(curlTool)
	if !ok || meta.Tier != ToolTierOnDemand || shouldAutoInjectJSONFormat(curlTool) {
		t.Fatalf("tier/format: %+v", meta)
	}
	if listToolNames(t, s)[curlTool] {
		t.Fatal("Tier 2 curl escaped code-mode Tier 0 list")
	}
	assertDocVisibility(t, s, key, curlTool, true)
	// Warm both code-mode surfaces, revoke, and query the same key again.
	_ = docList(t, s, key, nil)
	curlSet(h, false)
	assertDocVisibility(t, s, key, curlTool, false)
	curlAssertRefused(t, runDo(t, s, key, `return ws.curl({url:"https://example.test/"});`))
}

func TestCurlRefusalBoundAuthorityAndKeyCannotElevate(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"closed", "handed-off", "research-only", "companion-body", "companion-work", "rig-studio", "mini-assistant", "unbound", "missing-record", "no-host", "no-reader", "no-files", "runner-refusal", "read-only", "current-read-only", "current-revoked", "per-call-read-only", "per-call-revoked"} {
		t.Run(tc, func(t *testing.T) {
			s, key, h, r := curlTestServer(t, true)
			rec, _ := r.RecordByReplyID(s.conversation)
			switch tc {
			case "closed":
				rec.ClosedAt = "closed"
			case "handed-off":
				rec.HandedOffAt = "handoff"
			case "research-only":
				rec.WebResearchOnly = true
			case "companion-body", "companion-work", "rig-studio", "mini-assistant":
				rec.CompanionRole = tc
			case "unbound":
				s.conversation = ""
			case "missing-record":
				s.conversation = "missing"
			case "no-host":
				s.curlHost = nil
			case "no-reader":
				s.curlAccessReader = nil
			case "no-files":
				s.fileWrites = nil
			case "runner-refusal":
				h.refusal = "live permission refused"
			case "read-only":
				s.fileWrites.Authority = wsfs.AuthorityReadOnly
			case "current-read-only":
				s.fileWrites.CurrentAuthority = func() wsfs.Authority { return wsfs.AuthorityReadOnly }
			case "current-revoked":
				s.fileWrites.CurrentAuthority = func() wsfs.Authority { return "" }
			case "per-call-read-only", "per-call-revoked":
				s.fileWrites.PerCallAuthority = func(bool) (wsfs.Authority, func()) {
					level := wsfs.AuthorityReadOnly
					if tc == "per-call-revoked" {
						level = ""
					}
					return level, func() {}
				}
			}
			r.Set(rec)
			ordinaryToolInventory(t, s)
			if listToolNames(t, s)[curlTool] {
				t.Fatal("refused session listed curl")
			}
			assertDocVisibility(t, s, key, curlTool, false)
			curlAssertRefused(t, curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"}))
			curlAssertRefused(t, runDo(t, s, key, `return ws.curl({url:"https://example.test/"});`))
			// Dispatch preflight is authoritative even when names/keys are known.
			curlAssertRefused(t, s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("2"), curlTool, map[string]any{"session_key": key, "url": "https://example.test/"}, nil)))
			if h.calls != 0 {
				t.Fatal("gate reached host")
			}
		})
	}
}

// A subagent's connection is bound to its own conversation and carries a
// delegate key, so the whole curl family follows its own live authority.
func TestCurlAdmitsWritableSubagents(t *testing.T) {
	t.Parallel()
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprintf("lead=%v", lead), func(t *testing.T) {
			s, key, h, r := curlTestServer(t, true)
			rec, _ := r.RecordByReplyID(s.conversation)
			rec.Lead, rec.Parent = lead, &wsagent.ParentRef{ReplyID: "parent"}
			r.Set(rec)
			child, err := s.sessions.mint(s.root, roleDelegate, key)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{curlTool, curlResultTool, curlListTool, curlStopTool} {
				assertDocVisibility(t, s, child, name, true)
			}
			for _, resp := range []response{
				curlInvoke(t, s, child, map[string]any{"url": "https://example.test/"}),
				runDo(t, s, child, `return [ws.curl({url:"https://example.test/"}).status, ws.curl.list().jobs.length];`),
			} {
				if resp.Error != nil || responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
			}
			curlSet(h, false)
			for _, name := range []string{curlTool, curlResultTool, curlListTool, curlStopTool} {
				assertDocVisibility(t, s, child, name, false)
			}
			if h.calls != 2 {
				t.Fatalf("host calls = %d, want 2", h.calls)
			}
		})
	}
}

func TestCurlExplicitAllowlistsAndChildKeys(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	for _, role := range []toolRole{roleLeaf, roleDelegate} {
		child, err := s.sessions.mint(s.root, role, key)
		if err != nil {
			t.Fatal(err)
		}
		curlAssertRefused(t, curlInvoke(t, s, child, map[string]any{"url": "https://example.test/"}))
		curlAssertRefused(t, runDo(t, s, child, `return ws.curl({url:"https://example.test/"});`))
	}
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"=doc,do"))
	curlAssertRefused(t, curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"}))
	curlAssertRefused(t, runDo(t, s, key, `return ws.curl({url:"https://example.test/"});`))
	assertDocVisibility(t, s, key, curlTool, false)
	// An explicit allowlist cannot elevate a refused lead either.
	s.env = newProcEnv(append(s.environ(), envAllowedTools+"=curl,doc,do"))
	h.refusal = "refused at runner"
	curlAssertRefused(t, curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"}))
	if h.calls != 0 {
		t.Fatal("key/allowlist bypassed gate")
	}
}

func TestCurlStructuredInputAndNestedSchema(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	for _, body := range []any{"raw", map[string]any{"nested": map[string]any{"a": []any{nil, true, float64(1)}}}, []any{nil, true, "text"}} {
		resp := curlInvoke(t, s, key, map[string]any{"domain": "openrouter", "path": "/api/v1/chat/completions", "method": "POST", "headers": map[string]any{"X-Test": "value"}, "body": body, "files": []any{map[string]any{"path": "image.png", "as": "data_url", "placeholder": "IMAGE", "mime": "image/png"}}, "timeout_sec": float64(31)})
		if responseIsError(resp) || resp.Error != nil {
			t.Fatal(doResponseText(resp))
		}
		if !reflect.DeepEqual(h.request.Body, body) || h.request.Domain != "openrouter" || h.request.Path != "/api/v1/chat/completions" || h.request.Headers["X-Test"] != "value" || h.request.TimeoutSec != 31 {
			t.Fatalf("request: %+v", h.request)
		}
	}
	for _, args := range []map[string]any{
		{"body": true}, {"body": float64(3)}, {"body": nil}, {"url": float64(1)}, {"method": false}, {"headers": map[string]any{"Bad": float64(3)}}, {"headers": nil},
		{"timeout_sec": float64(301)}, {"timeout_sec": float64(-1)}, {"timeout_sec": "30"}, {"wait_sec": float64(-1)}, {"wait_sec": "0"}, {"async": "yes"}, {"output_path": true}, {"extract_base64_path": []any{}},
		{"files": []any{map[string]any{"path": true, "as": "multipart"}}}, {"files": []any{map[string]any{"path": "x"}}}, {"files": []any{map[string]any{"path": "x", "as": "bad"}}},
		{"files": []any{map[string]any{"path": "x", "as": "multipart", "field": true}}}, {"files": []any{map[string]any{"path": "x", "as": "base64", "placeholder": true}}},
		{"files": []any{map[string]any{"path": "x", "as": "base64", "mime": true}}}, {"files": []any{map[string]any{"path": "x", "as": "base64", "extra": true}}},
	} {
		before := h.calls
		if _, ok := args["url"]; !ok {
			args["url"] = "https://example.test/"
		}
		if _, ok := args["method"]; !ok {
			args["method"] = "GET"
		}
		resp := curlInvoke(t, s, key, args)
		curlAssertRefused(t, resp)
		b, _ := json.Marshal(args)
		curlAssertRefused(t, runDo(t, s, key, `return ws.curl(`+string(b)+`);`))
		if h.calls != before {
			t.Fatalf("invalid schema reached host: %v", args)
		}
	}
}

// A raw file's range keeps its presence: the host tells an omitted offset or
// length from an explicit zero.
func TestCurlRawRangeDecoding(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	num := func(v int64) *int64 { return &v }
	for name, tc := range map[string]struct {
		keys           map[string]any
		offset, length *int64
	}{
		"omitted":     {nil, nil, nil},
		"zero offset": {map[string]any{"offset": float64(0)}, num(0), nil},
		"zero length": {map[string]any{"length": float64(0)}, nil, num(0)},
		"zero both":   {map[string]any{"offset": float64(0), "length": float64(0)}, num(0), num(0)},
		"slice":       {map[string]any{"offset": float64(1 << 40), "length": float64(7)}, num(1 << 40), num(7)},
	} {
		args := curlRawArgs(tc.keys)
		for via, call := range curlRawCalls(t, s, key, args) {
			h.request = wsdashboard.CurlRequest{}
			if resp := call(); resp.Error != nil || responseIsError(resp) {
				t.Fatalf("%s via %s: %s", name, via, doResponseText(resp))
			}
			want := []wsdashboard.CurlFile{{Path: "video.bin", As: "raw", MIME: "video/mp4", Offset: tc.offset, Length: tc.length}}
			if !reflect.DeepEqual(h.request.Files, want) || h.request.Body != nil {
				t.Fatalf("%s via %s: %+v", name, via, h.request)
			}
		}
	}
}

// What the nested schema or the raw key guard refuses never reaches the host,
// written as a literal or computed by a script.
func TestCurlRawMalformedNeverReachesHost(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	cases := []map[string]any{
		{"range": "0-1"}, {"Offset": float64(0)},
		{"field": ""}, {"placeholder": ""}, {"field": "upload"}, {"placeholder": "TOKEN"},
	}
	for _, name := range []string{"offset", "length"} {
		for _, value := range []any{float64(-1), 0.5, nil, "1", true, []any{}} {
			cases = append(cases, map[string]any{name: value})
		}
	}
	for _, keys := range cases {
		for via, call := range curlRawCalls(t, s, key, curlRawArgs(keys)) {
			curlAssertRefused(t, call())
			if h.calls != 0 {
				t.Fatalf("%v via %s reached the host", keys, via)
			}
		}
	}
}

// curlRawArgs is a valid raw upload with keys added to its file entry.
func curlRawArgs(keys map[string]any) map[string]any {
	file := map[string]any{"path": "video.bin", "as": "raw", "mime": "video/mp4"}
	maps.Copy(file, keys)
	return map[string]any{"url": "https://example.test/", "method": "PUT", "files": []any{file}}
}

// curlRawCalls sends args directly, as a script literal, which is also checked
// before the script runs, and as a value known only at run time.
func curlRawCalls(t *testing.T, s *Server, key string, args map[string]any) map[string]func() response {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]func() response{
		"direct":  func() response { return curlInvoke(t, s, key, args) },
		"literal": func() response { return runDo(t, s, key, `return ws.curl(`+string(raw)+`);`) },
		"dynamic": func() response { return runDo(t, s, key, `return ws.curl(JSON.parse(`+string(quoted)+`));`) },
	}
}

func TestCurlRunsForTheBoundConversation(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	resp := curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"})
	if resp.Error != nil || responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	if h.job.Owner != "lead-curl" || h.job.OpenGen != 3 || h.job.Prepare == nil || h.job.Audit == nil {
		t.Fatalf("job is not bound to the connection's conversation: %+v", h.job)
	}
	for _, id := range h.ids {
		if id != "lead-curl" {
			t.Fatalf("caller key changed bound identity: %s", id)
		}
	}
}

// curlSyntheticSlot builds a per-run slot selector so no fixed value is pinned.
func curlSyntheticSlot(t *testing.T, label string) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s-%x", label, b)
}

func TestCurlSlotDirectAndDoShape(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	slot := curlSyntheticSlot(t, "slot")
	for _, kind := range []string{"direct", "do", "omitted"} {
		h.request = wsdashboard.CurlRequest{}
		var resp response
		switch kind {
		case "direct":
			resp = curlInvoke(t, s, key, map[string]any{"url": "https://example.test/", "slot": slot})
		case "do":
			b, _ := json.Marshal(slot)
			resp = runDo(t, s, key, `return ws.curl({url:"https://example.test/",slot:`+string(b)+`}).status;`)
		case "omitted":
			resp = curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"})
		}
		if resp.Error != nil || responseIsError(resp) {
			t.Fatalf("%s refused", kind)
		}
		want := slot
		if kind == "omitted" {
			want = ""
		}
		if h.request.Slot != want {
			t.Fatalf("%s: slot not forwarded exactly", kind)
		}
	}
	// The request wire shape keeps slot optional and omitted when empty.
	raw, err := json.Marshal(wsdashboard.CurlRequest{URL: "https://example.test/"})
	if err != nil || strings.Contains(string(raw), `"slot"`) {
		t.Fatalf("empty slot not omitted: %s %v", raw, err)
	}
}

func TestCurlSlotMalformedFailsClosedWithoutEcho(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	var mu sync.Mutex
	var events []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, ev)
		return nil
	})
	marker := curlSyntheticSlot(t, "marker")
	for name, value := range map[string]any{
		"empty":     "",
		"blank":     "   ",
		"tab":       "\t",
		"leading":   " " + marker,
		"trailing":  marker + " ",
		"control":   marker + "\x00",
		"newline":   marker + "\nx",
		"oversized": marker + strings.Repeat("x", maxCurlSlotArgBytes),
		"null":      nil,
		"bool":      true,
		"number":    float64(7),
		"array":     []any{marker},
		"object":    map[string]any{"id": marker},
	} {
		t.Run(name, func(t *testing.T) {
			before := h.calls
			resp := curlInvoke(t, s, key, map[string]any{"url": "https://example.test/", "slot": value})
			curlAssertRefused(t, resp)
			if strings.Contains(doResponseText(resp), marker) {
				t.Fatal("refusal echoed the slot selector")
			}
			b, err := json.Marshal(map[string]any{"url": "https://example.test/", "slot": value})
			if err != nil {
				t.Fatal(err)
			}
			doResp := runDo(t, s, key, `return ws.curl(`+string(b)+`);`)
			curlAssertRefused(t, doResp)
			if strings.Contains(doResponseText(doResp), marker) {
				t.Fatal("script refusal echoed the slot selector")
			}
			if h.calls != before {
				t.Fatal("malformed slot reached host")
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), marker) {
		t.Fatal("audit recorded the slot selector")
	}
	// Wire JSON cannot carry invalid UTF-8 to the handler, so pin the
	// validator itself for in-process callers.
	if curlSlotArgValid(marker + "\xff") {
		t.Fatal("invalid UTF-8 selector accepted")
	}
	if !curlSlotArgValid("github:work_1-a") || !curlSlotArgValid("Work GitHub") || !curlSlotArgValid(strings.Repeat("x", maxCurlSlotArgBytes)) {
		t.Fatal("valid selectors refused")
	}
}

func TestCurlDoDeadlineUsesRemainingBudget(t *testing.T) {
	t.Parallel()
	s, _, h, _ := curlTestServer(t, true)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	call := func(inner *wsdo.CallRequest, extra map[string]any) response {
		args := map[string]any{"url": "https://example.test/"}
		for k, v := range extra {
			args[k] = v
		}
		return s.handleCurl(ctx, json.RawMessage("1"), args, inner)
	}
	curlAssertRefused(t, call(&wsdo.CallRequest{HasBudget: true}, nil))
	if h.calls != 0 {
		t.Fatal("an exhausted script budget still sent the request")
	}
	// The runner of this fake needs an audit func, which a dispatched call has.
	ctx = context.WithValue(ctx, curlAuditContextKey{}, &curlCallState{})
	budget := func(d time.Duration) *wsdo.CallRequest {
		return &wsdo.CallRequest{HasBudget: true, RemainingBudget: d}
	}
	for _, tc := range []struct {
		name  string
		inner *wsdo.CallRequest
		args  map[string]any
		want  time.Duration
	}{
		{"default", nil, nil, curlDefaultWait},
		{"explicit", nil, map[string]any{"wait_sec": float64(40)}, 40 * time.Second},
		{"zero detaches", nil, map[string]any{"wait_sec": float64(0)}, 0},
		{"async detaches", nil, map[string]any{"async": true, "wait_sec": float64(40)}, 0},
		{"request timeout bounds", nil, map[string]any{"wait_sec": float64(40), "timeout_sec": float64(20)}, 20 * time.Second},
		{"default timeout bounds", nil, map[string]any{"wait_sec": float64(200), "timeout_sec": float64(0)}, curlDefaultTimeout},
		{"script budget bounds", budget(10 * time.Second), map[string]any{"timeout_sec": float64(300)}, 10*time.Second - curlDoResponseMargin},
		{"short script budget detaches", budget(curlDoResponseMargin), nil, 0},
	} {
		if resp := call(tc.inner, tc.args); responseIsError(resp) {
			t.Fatalf("%s: %s", tc.name, doResponseText(resp))
		}
		timeout, _ := tc.args["timeout_sec"].(float64)
		if h.job.Wait != tc.want || h.job.Request.TimeoutSec != timeout {
			t.Errorf("%s: wait=%v timeout=%v, want wait %v and the caller's own timeout", tc.name, h.job.Wait, h.job.Request.TimeoutSec, tc.want)
		}
	}
}

func TestCurlAuditSanitizedDirectAndDoSuccessFailure(t *testing.T) {
	t.Parallel()
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			s, key, h, _ := curlTestServer(t, true)
			cost := 0.125
			tokens := int64(9)
			h.result.ManagedProvider = "openrouter"
			h.result.Usage = &wsdashboard.CurlUsage{TotalTokens: &tokens, Cost: &cost}
			if failed {
				h.err = errors.New("response-body-private response-header-private request-body-private")
			}
			var mu sync.Mutex
			var events []wsaudit.Envelope
			s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
				mu.Lock()
				defer mu.Unlock()
				events = append(events, ev)
				return nil
			})
			resp := curlInvoke(t, s, key, map[string]any{"url": "https://example.test/clean?token=never-audit-query", "method": "POST", "headers": map[string]any{"X-Private": "request-header-private"}, "body": "request-body-private"})
			if responseIsError(resp) != failed {
				t.Fatal(doResponseText(resp))
			}
			var envelope map[string]any
			if err := json.Unmarshal([]byte(doResponseText(resp)), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope["status"] != float64(201) || envelope["duration_ms"] != float64(7) {
				t.Fatal(envelope)
			}
			// Both calls share the same parent request but must retain separate IDs.
			code := `const a=ws.curl({url:"https://example.test/clean",headers:{"X-Private":"request-header-private"},body:"request-body-private"}); const b=ws.curl({url:"https://example.test/clean"}); return [a.status,b.status];`
			if failed {
				code = `try { ws.curl({url:"https://example.test/clean",body:"request-body-private"}); } catch(e) {} try { ws.curl({url:"https://example.test/clean"}); } catch(e) {} return true;`
			}
			resp = s.callTool(context.Background(), doRequest(json.RawMessage("9"), "do", map[string]any{"session_key": key, "code": code}, map[string]any{mcpframe.ToolCallIDMeta: "parent-9"}))
			if responseIsError(resp) || resp.Error != nil {
				t.Fatal(doResponseText(resp))
			}
			mu.Lock()
			defer mu.Unlock()
			if len(events) != 6 {
				t.Fatalf("events=%d want six", len(events))
			}
			raw, _ := json.Marshal(events)
			for _, secret := range []string{"request-header-private", "request-body-private", "response-header-private", "response-body-private", "never-audit-query"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("audit leaked %s: %s", secret, raw)
				}
			}
			ids := map[string]bool{}
			calls := map[string]bool{}
			for i, ev := range events {
				if ev.Subkind != curlTool || ev.In != "" || ev.Out != "" || ev.Meta["status"] != 201 || ev.Meta["duration_ms"] != int64(7) || ev.Meta["req_bytes"] != int64(11) || ev.Meta["resp_bytes"] != int64(21) || ev.Meta["host"] != "example.test" || ev.Meta["path"] != "/clean" {
					t.Fatalf("bad metadata: %+v", ev)
				}
				_, usage := ev.Meta["usage"]
				if usage != (ev.Kind == wsaudit.KindToolResult) {
					t.Fatalf("usage counted twice: %+v", ev)
				}
				if i >= 2 {
					if ev.ParentID != "parent-9" || ev.CallID == ev.ParentID || ev.ID == "" || ids[ev.ID] {
						t.Fatalf("inner identity: %+v", ev)
					}
					ids[ev.ID] = true
					calls[ev.CallID] = true
				}
			}
			if len(calls) != 2 {
				t.Fatalf("inner calls merged: %v", calls)
			}
		})
	}
}

func TestCurlDeniedAuditAndSideEffectFreePreflight(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	var events []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error { events = append(events, ev); return nil })
	curlSet(h, false)
	req := doRequest(json.RawMessage("1"), curlTool, map[string]any{"session_key": key, "url": "https://example.test/", "body": "private"}, nil)
	curlAssertRefused(t, s.preDispatchCheck(context.Background(), req))
	if len(events) != 0 || h.calls != 0 {
		t.Fatal("preflight had side effects")
	}
	curlAssertRefused(t, runDo(t, s, key, `return ws.curl({url:"https://example.test/",body:"private"});`))
	if len(events) != 0 || h.calls != 0 {
		t.Fatal("denied script preflight had side effects")
	}
	curlAssertRefused(t, s.callTool(context.Background(), req))
	if len(events) != 2 || events[1].Meta["ok"] != false {
		t.Fatalf("denied audit: %+v", events)
	}
	events = nil
	// Dynamic runtime revoke after a successful first step must not use the
	// surface cached at preflight or the beginning of this script.
	curlSet(h, true)
	h.run = func(_ context.Context, _ wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		curlSet(h, false)
		return h.result, h.audit, nil
	}
	resp := runDo(t, s, key, `const target="https://example.test/"; ws.curl({url:target}); try {ws.curl({url:target});return false;} catch(e){return true;}`)
	if doValue(t, resp) != true || h.calls != 1 {
		t.Fatalf("runtime revoke bypass: %s", doResponseText(resp))
	}
	if len(events) != 4 || events[3].Meta["ok"] != false {
		t.Fatalf("runtime denial missing: %+v", events)
	}
}
