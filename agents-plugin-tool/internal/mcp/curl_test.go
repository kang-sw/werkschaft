package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type curlTestHost struct {
	calls   int
	refusal string
	ids     []string
	request wsdashboard.CurlRequest
	session wsdashboard.CurlSession
	result  wsdashboard.CurlResponse
	audit   wsdashboard.CurlAudit
	err     error
	run     func(context.Context, wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error)
}

func (h *curlTestHost) CurlAccessRefusal(id string) string {
	h.ids = append(h.ids, id)
	return h.refusal
}
func (h *curlTestHost) RunCurl(ctx context.Context, session wsdashboard.CurlSession, req wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
	h.calls++
	h.request, h.session = req, session
	if h.run != nil {
		return h.run(ctx, session, req)
	}
	if err := session.Authorize(); err != nil {
		return wsdashboard.CurlResponse{}, wsdashboard.CurlAudit{}, err
	}
	return h.result, h.audit, h.err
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
	for _, tc := range []string{"child", "worker", "closed", "handed-off", "research-only", "companion-body", "companion-work", "rig-studio", "mini-assistant", "unbound", "missing-record", "no-host", "no-reader", "no-files", "runner-refusal", "read-only", "current-read-only", "current-revoked", "per-call-read-only", "per-call-revoked"} {
		t.Run(tc, func(t *testing.T) {
			s, key, h, r := curlTestServer(t, true)
			rec, _ := r.RecordByReplyID(s.conversation)
			switch tc {
			case "child":
				rec.Parent = &wsagent.ParentRef{ReplyID: "parent"}
			case "worker":
				rec.Lead = false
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
		if !reflect.DeepEqual(h.request.Body, body) || h.request.Domain != "openrouter" || h.request.Path != "/api/v1/chat/completions" || h.request.Headers["X-Test"] != "value" || h.request.TimeoutSec != 31 || h.session.Files != s.fileWrites {
			t.Fatalf("request: %+v", h.request)
		}
	}
	for _, args := range []map[string]any{
		{"body": true}, {"body": float64(3)}, {"body": nil}, {"url": float64(1)}, {"method": false}, {"headers": map[string]any{"Bad": float64(3)}}, {"headers": nil},
		{"timeout_sec": float64(301)}, {"timeout_sec": float64(-1)}, {"timeout_sec": "30"}, {"output_path": true}, {"extract_base64_path": []any{}},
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

func TestCurlAuthorizationRechecksLiveAuthorityAndBoundIdentity(t *testing.T) {
	t.Parallel()
	s, key, h, _ := curlTestServer(t, true)
	h.run = func(_ context.Context, session wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		if err := session.Authorize(); err != nil || !session.ManagedAllowed() {
			t.Fatalf("admitted lead: %v", err)
		}
		curlSet(h, false)
		if err := session.Authorize(); err == nil || session.ManagedAllowed() {
			t.Fatal("authorization cached the live permission")
		}
		curlSet(h, true)
		s.fileWrites.PerCallAuthority = func(bool) (wsfs.Authority, func()) { return "", func() {} }
		if err := session.Authorize(); err == nil {
			t.Fatal("authorization cached authority")
		}
		return h.result, h.audit, errors.New("revoked during transfer")
	}
	curlAssertRefused(t, curlInvoke(t, s, key, map[string]any{"url": "https://example.test/"}))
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
		if h.request.Slot != want || h.session.Granted == nil {
			t.Fatalf("%s: slot not forwarded exactly or grant reader unwired", kind)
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

func TestCurlSlotGrantedReadsLiveBoundGrants(t *testing.T) {
	t.Parallel()
	s, key, h, r := curlTestServer(t, true)
	granted := curlSyntheticSlot(t, "granted")
	other := curlSyntheticSlot(t, "other")
	setGrants := func(ids ...string) {
		rec, _ := r.RecordByReplyID(s.conversation)
		rec.CurlSlotGrants = ids
		r.Set(rec)
	}
	var check func(string, bool)
	h.run = func(_ context.Context, session wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		check = func(id string, want bool) {
			t.Helper()
			if got := session.Granted(id); got != want {
				t.Fatalf("Granted=%v want %v", got, want)
			}
		}
		check(granted, false)
		setGrants(granted)
		check(granted, true)
		check(other, false)
		check("", false)
		check(granted+" ", false)
		setGrants()
		check(granted, false)
		return h.result, h.audit, nil
	}
	// The caller session_key and slot argument cannot select another identity.
	resp := curlInvoke(t, s, key, map[string]any{"url": "https://example.test/", "slot": granted})
	if resp.Error != nil || responseIsError(resp) {
		t.Fatal("admitted request refused")
	}
	// The closure keeps reading live state after dispatch; every gate failure
	// revokes grant visibility even while the grant list still names the slot.
	setGrants(granted)
	check(granted, true)
	for _, tc := range []string{"child", "closed", "handed-off", "runner-refusal", "read-only", "missing-record"} {
		rec, _ := r.RecordByReplyID("lead-curl")
		switch tc {
		case "child":
			rec.Parent = &wsagent.ParentRef{ReplyID: "parent"}
		case "closed":
			rec.ClosedAt = "closed"
		case "handed-off":
			rec.HandedOffAt = "handoff"
		case "runner-refusal":
			h.refusal = "live permission refused"
		case "read-only":
			s.fileWrites.CurrentAuthority = func() wsfs.Authority { return wsfs.AuthorityReadOnly }
		case "missing-record":
			s.conversation = "missing"
		}
		r.Set(rec)
		if h.session.Granted(granted) || h.session.ManagedAllowed() {
			t.Fatalf("%s: stored slots survived a refused gate", tc)
		}
		// Restore the admitted baseline for the next case.
		s.conversation, h.refusal, s.fileWrites.CurrentAuthority = "lead-curl", "", nil
		r.Set(wsagent.Record{ReplyID: "lead-curl", Lead: true, Backend: wsagent.BackendClaude, CurlSlotGrants: []string{granted}})
		check(granted, true)
		if !h.session.ManagedAllowed() {
			t.Fatalf("%s: restored lead lost its stored slots", tc)
		}
	}
	for _, id := range h.ids {
		if id != "lead-curl" {
			t.Fatal("grant read used a caller-selected identity")
		}
	}
}

func TestCurlDoDeadlineUsesRemainingBudget(t *testing.T) {
	t.Parallel()
	s, _, h, _ := curlTestServer(t, true)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	// A zero remaining script budget must reach the host as an expired context,
	// rather than resetting to the HTTP tool's independent timeout.
	h.run = func(ctx context.Context, _ wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error) {
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("budget reset: %v", ctx.Err())
		}
		return h.result, h.audit, ctx.Err()
	}
	resp := s.handleCurl(ctx, json.RawMessage("1"), map[string]any{"url": "https://example.test/", "timeout_sec": float64(300)}, &wsdo.CallRequest{HasBudget: true, RemainingBudget: 0})
	curlAssertRefused(t, resp)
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
