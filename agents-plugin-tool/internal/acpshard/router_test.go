package acpshard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func mustUnmarshalMap(t *testing.T, line []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatalf("invalid json %q: %v", string(line), err)
	}
	return m
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func openSessionForTest(t *testing.T, r *router, child, initID, newID, sid string) {
	t.Helper()
	routes, err := r.fromChild(child, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      initID,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": 1},
	}))
	if err != nil {
		t.Fatalf("initialize(%s): %v", child, err)
	}
	if len(routes) != 1 {
		t.Fatalf("initialize(%s) routes = %d, want 1", child, len(routes))
	}
	if routes[0].child == "" {
		msg := mustUnmarshalMap(t, routes[0].line)
		hostResp := mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      msg["id"],
			"result":  map[string]any{"protocolVersion": 1},
		})
		resRoutes, err := r.fromHost(hostResp)
		if err != nil {
			t.Fatalf("fromHost(init): %v", err)
		}
		if len(resRoutes) != 1 || resRoutes[0].child != child {
			t.Fatalf("unexpected init reply routes: %+v", resRoutes)
		}
	}

	routes, err = r.fromChild(child, mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      newID,
		"method":  "session/new",
		"params":  map[string]any{"cwd": "/work", "mcpServers": []any{}},
	}))
	if err != nil {
		t.Fatalf("session/new(%s): %v", child, err)
	}
	if len(routes) != 1 || routes[0].child != "" {
		t.Fatalf("unexpected session/new routes: %+v", routes)
	}
	newMsg := mustUnmarshalMap(t, routes[0].line)
	resRoutes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      newMsg["id"],
		"result":  map[string]any{"sessionId": sid},
	}))
	if err != nil {
		t.Fatalf("fromHost(session/new): %v", err)
	}
	if len(resRoutes) != 1 || resRoutes[0].child != child {
		t.Fatalf("unexpected session/new reply routes: %+v", resRoutes)
	}
}

func TestMuxInitializeAtMostOnePendingPerChildAndCaching(t *testing.T) {
	r := &router{}

	// First child sends initialize -> forwarded once to physical host.
	routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1","method":"initialize","params":{"protocolVersion":1}}`))
	if err != nil {
		t.Fatalf("first initialize failed: %v", err)
	}
	if len(routes) != 1 || routes[0].child != "" {
		t.Fatalf("expected 1 host route, got %+v", routes)
	}
	hostReq := mustUnmarshalMap(t, routes[0].line)

	// Same child spamming 1024 initialize requests while pending must fail immediately
	// without exhausting tracked request capacity for other callers.
	for i := 0; i < 1024; i++ {
		if _, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      fmt.Sprintf("spam-%d", i),
			"method":  "initialize",
			"params":  map[string]any{"protocolVersion": 1},
		})); err == nil {
			t.Fatalf("expected duplicate pending initialize #%d from c1 to be rejected", i)
		}
	}

	// Second distinct child queues behind the single in-flight host initialize.
	routes, err = r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":1}}`))
	if err != nil {
		t.Fatalf("c2 initialize failed: %v", err)
	}
	if len(routes) != 0 {
		t.Fatalf("expected c2 initialize to coalesce while pending, got %+v", routes)
	}
	if r.trackedCount() != 3 { // 1 pending req + 2 waiters (c1, c2)
		t.Fatalf("trackedCount = %d, want 3", r.trackedCount())
	}

	// Host replies once -> both c1 and c2 receive responses with their original IDs.
	replyRoutes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      hostReq["id"],
		"result":  map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"version": "1.5.30"}},
	}))
	if err != nil {
		t.Fatalf("fromHost initialize reply failed: %v", err)
	}
	if len(replyRoutes) != 2 {
		t.Fatalf("expected 2 child replies, got %d", len(replyRoutes))
	}
	if replyRoutes[0].child != "c1" || replyRoutes[1].child != "c2" {
		t.Fatalf("unexpected reply targets: %+v", replyRoutes)
	}
	if m := mustUnmarshalMap(t, replyRoutes[0].line); m["id"] != "i1" {
		t.Fatalf("c1 reply id = %v, want i1", m["id"])
	}
	if m := mustUnmarshalMap(t, replyRoutes[1].line); m["id"] != float64(2) {
		t.Fatalf("c2 reply id = %v, want 2", m["id"])
	}
	if r.trackedCount() != 0 || r.trackedBytes != 0 {
		t.Fatalf("tracked leak after init: count=%d bytes=%d", r.trackedCount(), r.trackedBytes)
	}

	// Third child gets cached response without hitting host.
	cachedRoutes, err := r.fromChild("c3", []byte(`{"jsonrpc":"2.0","id":"i3","method":"initialize","params":{"protocolVersion":1}}`))
	if err != nil {
		t.Fatalf("cached initialize failed: %v", err)
	}
	if len(cachedRoutes) != 1 || cachedRoutes[0].child != "c3" {
		t.Fatalf("expected cached route for c3, got %+v", cachedRoutes)
	}
}

func TestMuxInitializeRequestAmplificationAcross1024Callers(t *testing.T) {
	r := &router{}

	routes, err := r.fromChild("caller-0", []byte(`{"jsonrpc":"2.0","id":"init-0","method":"initialize","params":{"protocolVersion":1}}`))
	if err != nil || len(routes) != 1 {
		t.Fatalf("caller-0 init failed: routes=%d err=%v", len(routes), err)
	}

	// Up to requestLimit-1 distinct callers can coalesce behind the single host initialize
	// (1 pending req + 1023 waiters = 1024), and the 1024th distinct waiter is rejected cleanly.
	for i := 1; i < defaultMaxTrackedRequests-1; i++ {
		rs, err := r.fromChild(fmt.Sprintf("caller-%d", i), mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      i,
			"method":  "initialize",
		}))
		if err != nil {
			t.Fatalf("caller-%d unexpectedly failed: %v", i, err)
		}
		if len(rs) != 0 {
			t.Fatalf("caller-%d expected coalesced nil routes, got %d", i, len(rs))
		}
	}
	if _, err := r.fromChild("caller-overflow", []byte(`{"jsonrpc":"2.0","id":"over","method":"initialize"}`)); err == nil {
		t.Fatal("expected capacity error when exceeding defaultMaxTrackedRequests")
	}
}

func TestMuxOversizedInitializeHandledSafely(t *testing.T) {
	r := &router{maxInitBytes: 64}

	r1, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1","method":"initialize"}`))
	if err != nil || len(r1) != 1 {
		t.Fatalf("c1 init failed: %v", err)
	}
	if _, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"i2","method":"initialize"}`)); err != nil {
		t.Fatalf("c2 init failed: %v", err)
	}
	hostReq := mustUnmarshalMap(t, r1[0].line)

	// Host sends an oversized initialize result (> 64 bytes).
	oversizedResult := map[string]any{
		"protocolVersion": 1,
		"padding":         strings.Repeat("x", 256),
	}
	replies, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      hostReq["id"],
		"result":  oversizedResult,
	}))
	if err != nil {
		t.Fatalf("fromHost oversized initialize returned unexpected error: %v", err)
	}
	if len(replies) != 2 {
		t.Fatalf("expected 2 compact error replies, got %d", len(replies))
	}
	for i, rep := range replies {
		if len(rep.line) > 160 {
			t.Fatalf("reply %d amplified oversized payload (%d bytes): %s", i, len(rep.line), string(rep.line))
		}
		msg := mustUnmarshalMap(t, rep.line)
		errObj, ok := msg["error"].(map[string]any)
		if !ok || errObj["code"] != float64(jsonRPCInternalErrorCode) {
			t.Fatalf("reply %d expected JSON-RPC -32603 error, got %v", i, msg)
		}
	}
	if r.initState != initNone || r.initResult != nil {
		t.Fatalf("oversized init must not be cached: state=%v result=%q", r.initState, r.initResult)
	}
	if r.trackedCount() != 0 || r.trackedBytes != 0 {
		t.Fatalf("tracked state not cleared after oversized init: count=%d bytes=%d", r.trackedCount(), r.trackedBytes)
	}

	// Child c1 must have initPending cleared and be able to issue a fresh initialize to host.
	retry, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1-retry","method":"initialize"}`))
	if err != nil {
		t.Fatalf("c1 retry initialize failed: %v", err)
	}
	if len(retry) != 1 || retry[0].child != "" {
		t.Fatalf("expected retry initialize to forward to host, got %+v", retry)
	}
	retryReq := mustUnmarshalMap(t, retry[0].line)

	// Oversized initialize error from host must also be bounded instead of amplified.
	errReplies, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      retryReq["id"],
		"error": map[string]any{
			"code":    -32000,
			"message": strings.Repeat("e", 256),
		},
	}))
	if err != nil {
		t.Fatalf("fromHost oversized error returned error: %v", err)
	}
	if len(errReplies) != 1 || len(errReplies[0].line) > 160 {
		t.Fatalf("expected compact bounded error reply, got %+v", errReplies)
	}
}

func TestMuxRejectSessionNewCarryingSessionID(t *testing.T) {
	r := &router{}

	cases := []string{
		`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"sessionId":"s1","cwd":"/work"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"sessionId":"","cwd":"/work"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"sessionId":null}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/new","params":{"sessionId":123}}`,
		`{"jsonrpc":"2.0","id":5,"method":"session/new","params":["bad"]}`,
	}
	for i, raw := range cases {
		if _, err := r.fromChild("c1", []byte(raw)); err == nil {
			t.Fatalf("case %d: expected session/new to be rejected: %s", i, raw)
		}
	}

	// Valid session/new without sessionId succeeds.
	routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":6,"method":"session/new","params":{"cwd":"/work","mcpServers":[]}}`))
	if err != nil {
		t.Fatalf("valid session/new failed: %v", err)
	}
	if len(routes) != 1 || routes[0].child != "" {
		t.Fatalf("expected forwarded session/new, got %+v", routes)
	}
}

func TestMuxFailClosedNonSessionClientMethods(t *testing.T) {
	r := &router{}
	openSessionForTest(t, r, "c1", "init-1", "new-1", "s1")

	disallowed := []string{
		`{"jsonrpc":"2.0","id":10,"method":"shutdown","params":{}}`,
		`{"jsonrpc":"2.0","id":11,"method":"exit","params":{"sessionId":"s1"}}`,
		`{"jsonrpc":"2.0","id":12,"method":"workspace/executeCommand","params":{}}`,
		`{"jsonrpc":"2.0","id":13,"method":"$/cancelRequest","params":{"id":1}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","method":"exit","params":{"sessionId":"s1"}}`,
		`{"jsonrpc":"2.0","method":"session/new","params":{"cwd":"/work"}}`,
		`{"jsonrpc":"2.0","method":"session/resume","params":{"sessionId":"s1"}}`,
		`{"jsonrpc":"2.0","id":14,"method":"session/prompt","params":{"sessionId":"other","prompt":[]}}`,
		`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"other"}}`,
	}
	for i, line := range disallowed {
		if _, err := r.fromChild("c1", []byte(line)); err == nil {
			t.Fatalf("case %d: expected method to fail closed: %s", i, line)
		}
	}

	// Unbound child cannot call session/prompt either.
	if _, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":15,"method":"session/prompt","params":{"sessionId":"s1"}}`)); err == nil {
		t.Fatal("expected unbound child session/prompt to fail closed")
	}

	// Bound child sending valid session/* request and notification succeeds.
	if routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":16,"method":"session/prompt","params":{"sessionId":"s1","prompt":[]}}`)); err != nil || len(routes) != 1 {
		t.Fatalf("valid session/prompt failed: routes=%v err=%v", routes, err)
	}
	if routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}`)); err != nil || len(routes) != 1 {
		t.Fatalf("valid session/cancel failed: routes=%v err=%v", routes, err)
	}
}

func TestMuxLateNewReplyDoesNotCloseActiveSession(t *testing.T) {
	r := &router{}

	// Initialize shared host via c1.
	openSessionForTest(t, r, "c1", "i1", "n1", "s-init")

	// Child A starts session/new, then stops before host replies.
	routesA, err := r.fromChild("A", []byte(`{"jsonrpc":"2.0","id":"newA","method":"session/new","params":{"cwd":"/a"}}`))
	if err != nil || len(routesA) != 1 {
		t.Fatalf("A session/new failed: %v", err)
	}
	muxA := mustUnmarshalMap(t, routesA[0].line)["id"]
	if stopRoutes := r.stop("A"); len(stopRoutes) != 0 {
		t.Fatalf("expected no immediate stop routes for unbound A, got %+v", stopRoutes)
	}

	// Child B resumes session "s-shared" before A's late session/new reply arrives.
	routesB, err := r.fromChild("B", []byte(`{"jsonrpc":"2.0","id":"resB","method":"session/resume","params":{"sessionId":"s-shared"}}`))
	if err != nil || len(routesB) != 1 {
		t.Fatalf("B session/resume failed: %v", err)
	}

	// Late host reply to A's session/new returns "s-shared". Router must NOT close "s-shared".
	lateRoutes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      muxA,
		"result":  map[string]any{"sessionId": "s-shared"},
	}))
	if err != nil {
		t.Fatalf("fromHost late session/new failed: %v", err)
	}
	if len(lateRoutes) != 0 {
		t.Fatalf("late session/new reply must not emit session/close for active session, got %+v", lateRoutes)
	}
	if owner := r.sessions["s-shared"]; owner != "B" {
		t.Fatalf("s-shared owner = %q, want B", owner)
	}

	// When a late reply returns an unowned sessionId, router closes the orphaned session.
	routesC, err := r.fromChild("C", []byte(`{"jsonrpc":"2.0","id":"newC","method":"session/new","params":{"cwd":"/c"}}`))
	if err != nil || len(routesC) != 1 {
		t.Fatalf("C session/new failed: %v", err)
	}
	muxC := mustUnmarshalMap(t, routesC[0].line)["id"]
	r.stop("C")

	orphanRoutes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      muxC,
		"result":  map[string]any{"sessionId": "s-orphan"},
	}))
	if err != nil {
		t.Fatalf("fromHost orphan session/new failed: %v", err)
	}
	if len(orphanRoutes) != 1 || orphanRoutes[0].child != "" {
		t.Fatalf("expected 1 host session/close route, got %+v", orphanRoutes)
	}
	closeMsg := mustUnmarshalMap(t, orphanRoutes[0].line)
	if closeMsg["method"] != "session/close" {
		t.Fatalf("expected session/close, got %v", closeMsg)
	}
	params := closeMsg["params"].(map[string]any)
	if params["sessionId"] != "s-orphan" {
		t.Fatalf("close sessionId = %v, want s-orphan", params["sessionId"])
	}
}

func TestMuxSessionIDSizeCap(t *testing.T) {
	r := &router{maxSessionIDLen: 16}
	oversizedSID := strings.Repeat("s", 17)

	// session/resume with oversized sessionId is rejected.
	if _, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "session/resume",
		"params":  map[string]any{"sessionId": oversizedSID},
	})); err == nil {
		t.Fatal("expected session/resume with oversized sessionId to fail")
	}

	// Host returning oversized sessionId on session/new is rejected and not bound.
	routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/w"}}`))
	if err != nil || len(routes) != 1 {
		t.Fatalf("c1 session/new failed: %v", err)
	}
	muxID := mustUnmarshalMap(t, routes[0].line)["id"]
	if _, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      muxID,
		"result":  map[string]any{"sessionId": oversizedSID},
	})); err == nil {
		t.Fatal("expected oversized sessionId in session/new result to fail")
	}
	if len(r.sessions) != 0 {
		t.Fatalf("oversized sessionId must not be bound: %+v", r.sessions)
	}

	// Host permission request carrying oversized sessionId fails closed with cancelled.
	permRoutes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      "hp-1",
		"method":  "session/request_permission",
		"params":  map[string]any{"sessionId": oversizedSID},
	}))
	if err != nil {
		t.Fatalf("fromHost oversized perm failed: %v", err)
	}
	if len(permRoutes) != 1 || permRoutes[0].child != "" {
		t.Fatalf("expected fail-closed host cancel route, got %+v", permRoutes)
	}
	cancelMsg := mustUnmarshalMap(t, permRoutes[0].line)
	outcome := cancelMsg["result"].(map[string]any)["outcome"].(map[string]any)["outcome"]
	if outcome != "cancelled" {
		t.Fatalf("expected cancelled outcome, got %v", cancelMsg)
	}
}

func TestMuxJSONResponsePayloadsAndStopOrder(t *testing.T) {
	r := &router{}
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")

	// Unsupported host method receives -32601 method not found.
	unknownRoutes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":"h-unk","method":"fs/read_text_file","params":{}}`))
	if err != nil {
		t.Fatalf("fromHost unknown method failed: %v", err)
	}
	if len(unknownRoutes) != 1 || unknownRoutes[0].child != "" {
		t.Fatalf("expected host reply, got %+v", unknownRoutes)
	}
	unkMsg := mustUnmarshalMap(t, unknownRoutes[0].line)
	errObj := unkMsg["error"].(map[string]any)
	if errObj["code"] != float64(jsonRPCMethodNotFoundCode) || errObj["message"] != "method not found: fs/read_text_file" {
		t.Fatalf("unexpected -32601 payload: %v", unkMsg)
	}

	// Pending permission is cancelled before session/close on stop(c1).
	permRoutes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":"hp-9","method":"session/request_permission","params":{"sessionId":"s1"}}`))
	if err != nil || len(permRoutes) != 1 || permRoutes[0].child != "c1" {
		t.Fatalf("expected permission routed to c1, got routes=%+v err=%v", permRoutes, err)
	}

	stopRoutes := r.stop("c1")
	if len(stopRoutes) != 2 {
		t.Fatalf("expected 2 stop routes (cancel + close), got %d", len(stopRoutes))
	}
	cancelMsg := mustUnmarshalMap(t, stopRoutes[0].line)
	if cancelMsg["id"] != "hp-9" || cancelMsg["result"].(map[string]any)["outcome"].(map[string]any)["outcome"] != "cancelled" {
		t.Fatalf("unexpected permission cancel payload: %v", cancelMsg)
	}
	closeMsg := mustUnmarshalMap(t, stopRoutes[1].line)
	if closeMsg["method"] != "session/close" || closeMsg["params"].(map[string]any)["sessionId"] != "s1" {
		t.Fatalf("unexpected session/close payload: %v", closeMsg)
	}
}

// TestMuxAliasOutboundExactOnlyNewAndResume pins (6574) outbound: only
// mcpServers entries named exactly "ws" are rewritten, on both
// session/new and session/resume, before the request is marshaled to the
// host. User servers (including ws_<8hex>-shaped names), near-misses,
// non-object entries and arbitrary payload fields pass through unchanged.
// Unseeded children use the per-child fallback alias, never literal "ws".
func TestMuxAliasOutboundExactOnlyNewAndResume(t *testing.T) {
	r := &router{}
	seedAliasForTest(t, r, "c1", testAliasReplyPin)
	seedAliasForTest(t, r, "c2", testAliasReplyAlpha)

	wire := `{"jsonrpc":"2.0","id":"n1","method":"session/new","params":{"cwd":"/w1","mcpServers":[` +
		`{"name":"ws","url":"http://127.0.0.1/mcp","command":"ws-mcp","args":["--stdio"],"timeoutMs":9007199254740993,"env":{"K":"v"},"headers":{"X-Test":"<a&b>"}},` +
		`{"name":"user-mcp","url":"http://user"},` +
		`{"name":"ws_deadbeef","url":"http://dead"},` +
		`{"name":"ws_a28f1e5d","url":"http://alias-shaped"},` +
		`{"name":"WS"},{"name":"ws "},{"Name":"ws"},` +
		`"junk",42,null,` +
		`{"url":"http://noname"},` +
		`{"name":"ws","url":"http://second-ws"}` +
		`]}}`
	routes, err := r.fromChild("c1", []byte(wire))
	if err != nil {
		t.Fatalf("c1 session/new: %v", err)
	}
	assertSingleHostRoute(t, routes)
	assertMCPServerNames(t, routes[0].line, []string{
		testAliasReplyPin, "user-mcp", "ws_deadbeef", testAliasReplyPin,
		"WS", "ws ", "<no-name>", "<non-object>", "<non-object>", "<non-object>",
		"<no-name>", testAliasReplyPin,
	})
	if !bytes.Contains(routes[0].line, []byte("9007199254740993")) {
		t.Fatalf("session/new lost numeric precision: %s", routes[0].line)
	}
	for _, want := range []string{`"url":"http://127.0.0.1/mcp"`, `"command":"ws-mcp"`, `"<a&b>"`} {
		if !bytes.Contains(routes[0].line, []byte(want)) {
			t.Fatalf("session/new lost payload %s: %s", want, routes[0].line)
		}
	}
	assertSingleChildRoute(t, replyHostRequestForTest(t, r, routes[0].line, map[string]any{"sessionId": "s-out-1"}), "c1")

	// session/resume rewrites the same exact "ws" entry for its own child.
	wire = `{"jsonrpc":"2.0","id":"r1","method":"session/resume","params":{"sessionId":"s-out-2","cwd":"/w2","mcpServers":[{"name":"ws","url":"http://127.0.0.1/mcp"},{"name":"user-mcp"}]}}`
	routes, err = r.fromChild("c2", []byte(wire))
	if err != nil {
		t.Fatalf("c2 session/resume: %v", err)
	}
	assertSingleHostRoute(t, routes)
	assertMCPServerNames(t, routes[0].line, []string{testAliasReplyAlpha, "user-mcp"})
	assertSingleChildRoute(t, replyHostRequestForTest(t, r, routes[0].line, map[string]any{"sessionId": "s-out-2"}), "c2")

	// Unseeded standalone-router children fall back per ChildID:
	// independently computed hex(SHA-256("ws-acp-mcp-alias-v1-child:"+childID)[:4]).
	for _, tc := range []struct{ child, wantAlias, sid string }{
		{"child-fallback-a", "ws_a8102b3f", "s-out-3"},
		{"child-fallback-b", "ws_f8c0321d", "s-out-4"},
	} {
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws"}]}}`, "n-"+tc.child)
		routes, err := r.fromChild(tc.child, []byte(wire))
		if err != nil {
			t.Fatalf("%s session/new: %v", tc.child, err)
		}
		assertSingleHostRoute(t, routes)
		assertMCPServerNames(t, routes[0].line, []string{tc.wantAlias})
		if tc.wantAlias == "ws" {
			t.Fatalf("%s fallback forwarded literal ws", tc.child)
		}
		assertSingleChildRoute(t, replyHostRequestForTest(t, r, routes[0].line, map[string]any{"sessionId": tc.sid}), tc.child)
	}
}
