package acpshard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const testAgyRingSkipPattern = `^\{"jsonrpc":"2\.0","method":"session/update","params":\{"sessionId":"[^"]*","update":\{"sessionUpdate":"agent_thought_chunk"`

func assertSingleHostRoute(t *testing.T, routes []route) map[string]any {
	t.Helper()
	if len(routes) != 1 || routes[0].child != "" {
		t.Fatalf("expected 1 host route, got %+v", routes)
	}
	return mustUnmarshalMap(t, routes[0].line)
}

func assertSingleChildRoute(t *testing.T, routes []route, wantChild string) map[string]any {
	t.Helper()
	if len(routes) != 1 || routes[0].child != wantChild {
		t.Fatalf("expected 1 route for child %q, got %+v", wantChild, routes)
	}
	return mustUnmarshalMap(t, routes[0].line)
}

func TestMuxInitializeReplayAndBoundedCoalescing(t *testing.T) {
	t.Run("replay_distinct_id_types_and_stopped_waiter_release", func(t *testing.T) {
		r := &router{}

		// c1 sends numeric 0 id initialize -> forwarded once to host.
		r1, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}`))
		if err != nil {
			t.Fatalf("c1 initialize failed: %v", err)
		}
		hostInit := assertSingleHostRoute(t, r1)

		// c2 coalesces with string id, then stops before host replies.
		r2, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"str-2","method":"initialize","params":{"protocolVersion":1}}`))
		if err != nil || len(r2) != 0 {
			t.Fatalf("c2 initialize = (%+v, %v), want coalesced empty routes", r2, err)
		}

		// c3 coalesces with string "0" (distinct from numeric 0).
		r3, err := r.fromChild("c3", []byte(`{"jsonrpc":"2.0","id":"0","method":"initialize","params":{"protocolVersion":1}}`))
		if err != nil || len(r3) != 0 {
			t.Fatalf("c3 initialize = (%+v, %v), want coalesced empty routes", r3, err)
		}

		// Stopping c2 releases its waiter without touching c1 or c3.
		if stopRoutes := r.stop("c2"); len(stopRoutes) != 0 {
			t.Fatalf("expected no stop routes for pre-session c2, got %+v", stopRoutes)
		}
		if r.trackedCount() != 3 { // 1 pending reqInit + 2 remaining waiters (c1, c3)
			t.Fatalf("trackedCount after c2 stop = %d, want 3", r.trackedCount())
		}

		initPayload := map[string]any{
			"protocolVersion": 1,
			"agentInfo":       map[string]any{"name": "agy", "version": "1.5.30"},
			"capabilities":    map[string]any{"loadSession": true},
		}
		replies, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      hostInit["id"],
			"result":  initPayload,
		}))
		if err != nil {
			t.Fatalf("fromHost initialize reply failed: %v", err)
		}
		if len(replies) != 2 {
			t.Fatalf("expected 2 initialize replies (c1, c3), got %+v", replies)
		}
		if replies[0].child != "c1" || replies[1].child != "c3" {
			t.Fatalf("unexpected reply targets: %+v", replies)
		}
		if got := mustUnmarshalMap(t, replies[0].line); got["id"] != float64(0) {
			t.Fatalf("c1 id = %#v, want numeric 0", got["id"])
		}
		if got := mustUnmarshalMap(t, replies[1].line); got["id"] != "0" {
			t.Fatalf("c3 id = %#v, want string \"0\"", got["id"])
		}
		if r.trackedCount() != 0 || r.trackedBytes != 0 {
			t.Fatalf("tracked state not drained: count=%d bytes=%d", r.trackedCount(), r.trackedBytes)
		}

		// Subsequent child c4 receives cached replay directly without hitting host.
		r4, err := r.fromChild("c4", []byte(`{"jsonrpc":"2.0","id":-42,"method":"initialize","params":{"protocolVersion":1}}`))
		if err != nil {
			t.Fatalf("c4 cached initialize failed: %v", err)
		}
		cached := assertSingleChildRoute(t, r4, "c4")
		if cached["id"] != float64(-42) {
			t.Fatalf("c4 cached id = %#v, want -42", cached["id"])
		}
		info := cached["result"].(map[string]any)["agentInfo"].(map[string]any)
		if info["version"] != "1.5.30" {
			t.Fatalf("cached result lost agentInfo: %+v", cached["result"])
		}
	})

	t.Run("bounded_coalescing_byte_limit_and_duplicate_initialize_rejected", func(t *testing.T) {
		// Allow exactly room for reqInit + 2 waiters, rejecting a 3rd waiter by byte cap.
		reqBytes := len(methodInitialize) + trackedEntryOverheadBytes
		waiter1 := len(`"i1"`) + len("c1") + trackedEntryOverheadBytes
		waiter2 := len(`"i2"`) + len("c2") + trackedEntryOverheadBytes
		r := &router{maxBytes: reqBytes + waiter1 + waiter2}

		routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1","method":"initialize"}`))
		if err != nil {
			t.Fatalf("c1 initialize failed: %v", err)
		}
		hostReq := assertSingleHostRoute(t, routes)

		// Duplicate initialize from c1 is rejected without touching capacity.
		if _, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1-dup","method":"initialize"}`)); err == nil {
			t.Fatal("expected duplicate pending initialize from c1 to fail")
		}

		// c2 fits inside the remaining byte budget.
		if rs, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"i2","method":"initialize"}`)); err != nil || len(rs) != 0 {
			t.Fatalf("c2 initialize = (%+v, %v), want coalesced empty routes", rs, err)
		}

		// Duplicate initialize from c2 is rejected and c3 exceeds maxBytes cleanly.
		if _, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"i2-dup","method":"initialize"}`)); err == nil {
			t.Fatal("expected duplicate pending initialize from c2 to fail")
		}
		if _, err := r.fromChild("c3", []byte(`{"jsonrpc":"2.0","id":"i3","method":"initialize"}`)); err == nil {
			t.Fatal("expected c3 initialize exceeding maxBytes to be rejected")
		}

		// Host error clears initPending for c1 and c2 so retry works cleanly.
		errReplies, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      hostReq["id"],
			"error":   map[string]any{"code": -32000, "message": "init failed"},
		}))
		if err != nil || len(errReplies) != 2 {
			t.Fatalf("fromHost init error = (%+v, %v), want 2 error replies", errReplies, err)
		}
		if r.initState != initNone || r.trackedCount() != 0 || r.trackedBytes != 0 {
			t.Fatalf("state not reset after init error: initState=%v count=%d bytes=%d", r.initState, r.trackedCount(), r.trackedBytes)
		}
		if retry, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"i1-retry","method":"initialize"}`)); err != nil || len(retry) != 1 || retry[0].child != "" {
			t.Fatalf("c1 retry after error = (%+v, %v), want single host route", retry, err)
		}
	})
}

func TestMuxOverlappingIDsBothDirections(t *testing.T) {
	r := &router{}

	// Both children use identical IDs ("1", 1, "req") for initialize, session/new, and prompts.
	openSessionForTest(t, r, "c1", "init-id", "new-id", "s1")
	openSessionForTest(t, r, "c2", "init-id", "new-id", "s2")

	p1Routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s1","prompt":[{"type":"text","text":"hi-1"}]}}`))
	if err != nil {
		t.Fatalf("c1 prompt failed: %v", err)
	}
	p2Routes, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s2","prompt":[{"type":"text","text":"hi-2"}]}}`))
	if err != nil {
		t.Fatalf("c2 prompt failed: %v", err)
	}
	p3Routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"1","method":"session/prompt","params":{"sessionId":"s1","prompt":[{"type":"text","text":"hi-str"}]}}`))
	if err != nil {
		t.Fatalf("c1 string-id prompt failed: %v", err)
	}

	mux1 := assertSingleHostRoute(t, p1Routes)["id"].(string)
	mux2 := assertSingleHostRoute(t, p2Routes)["id"].(string)
	mux3 := assertSingleHostRoute(t, p3Routes)["id"].(string)
	if mux1 == mux2 || mux1 == mux3 || mux2 == mux3 {
		t.Fatalf("expected distinct mux IDs, got %q, %q, %q", mux1, mux2, mux3)
	}

	// Host sends overlapping permission request IDs (numeric 1 to both s1 and s2, plus "1" to s1)
	// while outbound prompts with id 1 and "1" are still in-flight.
	perm1Routes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc1"}}}`))
	if err != nil {
		t.Fatalf("host perm1 failed: %v", err)
	}
	perm2Routes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"s2","toolCall":{"toolCallId":"tc2"}}}`))
	if err != nil {
		t.Fatalf("host perm2 failed: %v", err)
	}
	perm3Routes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc3"}}}`))
	if err != nil {
		t.Fatalf("host perm3 failed: %v", err)
	}

	perm1ChildID := assertSingleChildRoute(t, perm1Routes, "c1")["id"]
	perm2ChildID := assertSingleChildRoute(t, perm2Routes, "c2")["id"]
	perm3ChildID := assertSingleChildRoute(t, perm3Routes, "c1")["id"]
	if perm1ChildID == perm2ChildID || perm1ChildID == perm3ChildID || perm2ChildID == perm3ChildID {
		t.Fatalf("expected distinct mux permission IDs, got %v, %v, %v", perm1ChildID, perm2ChildID, perm3ChildID)
	}

	// Cross-child and unknown permission responses must be rejected without removing valid entry.
	if _, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      perm2ChildID,
		"result":  map[string]any{"outcome": map[string]any{"outcome": "selected"}},
	})); err == nil {
		t.Fatal("expected cross-child permission response to fail")
	}
	if _, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"mux-p-999","result":{"outcome":{"outcome":"selected"}}}`)); err == nil {
		t.Fatal("expected unknown permission response to fail")
	}
	if _, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      perm1ChildID,
	})); err == nil {
		t.Fatal("expected response missing result and error to fail")
	}

	// Children answer permissions out of order; host receives original host IDs (1 vs "1").
	ans2, err := r.fromChild("c2", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      perm2ChildID,
		"result":  map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow-c2"}},
	}))
	if err != nil {
		t.Fatalf("c2 perm answer failed: %v", err)
	}
	ans2Msg := assertSingleHostRoute(t, ans2)
	if ans2Msg["id"] != float64(1) {
		t.Fatalf("restored host perm2 id = %#v, want numeric 1", ans2Msg["id"])
	}

	ans3, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      perm3ChildID,
		"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
	}))
	if err != nil {
		t.Fatalf("c1 perm3 answer failed: %v", err)
	}
	if got := assertSingleHostRoute(t, ans3)["id"]; got != "1" {
		t.Fatalf("restored host perm3 id = %#v, want string \"1\"", got)
	}

	ans1, err := r.fromChild("c1", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      perm1ChildID,
		"result":  map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow-c1"}},
	}))
	if err != nil {
		t.Fatalf("c1 perm1 answer failed: %v", err)
	}
	if got := assertSingleHostRoute(t, ans1)["id"]; got != float64(1) {
		t.Fatalf("restored host perm1 id = %#v, want numeric 1", got)
	}

	// Host replies to outbound prompts in reverse order -> original IDs restored per child.
	res3, err := r.fromHost(mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": mux3, "result": map[string]any{"stopReason": "end_turn"}}))
	if err != nil {
		t.Fatalf("fromHost p3 failed: %v", err)
	}
	if got := assertSingleChildRoute(t, res3, "c1")["id"]; got != "1" {
		t.Fatalf("c1 p3 id = %#v, want \"1\"", got)
	}
	res2, err := r.fromHost(mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": mux2, "result": map[string]any{"stopReason": "end_turn"}}))
	if err != nil {
		t.Fatalf("fromHost p2 failed: %v", err)
	}
	if got := assertSingleChildRoute(t, res2, "c2")["id"]; got != float64(1) {
		t.Fatalf("c2 p2 id = %#v, want 1", got)
	}
	res1, err := r.fromHost(mustMarshalJSON(t, map[string]any{"jsonrpc": "2.0", "id": mux1, "result": map[string]any{"stopReason": "end_turn"}}))
	if err != nil {
		t.Fatalf("fromHost p1 failed: %v", err)
	}
	if got := assertSingleChildRoute(t, res1, "c1")["id"]; got != float64(1) {
		t.Fatalf("c1 p1 id = %#v, want 1", got)
	}

	if r.trackedCount() != 0 || r.trackedBytes != 0 {
		t.Fatalf("tracked leak after round-trip: count=%d bytes=%d", r.trackedCount(), r.trackedBytes)
	}
}

func TestMuxCrossSessionSpoofAndWrongSessionBlocked(t *testing.T) {
	r := &router{}
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")
	openSessionForTest(t, r, "c2", "i2", "n2", "s2")

	spoofs := []struct {
		child string
		line  string
	}{
		{"c1", `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"s2","prompt":[]}}`},
		{"c1", `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"unknown","prompt":[]}}`},
		{"c1", `{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"","prompt":[]}}`},
		{"c1", `{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{"prompt":[]}}`},
		{"c1", `{"jsonrpc":"2.0","id":5,"method":"session/prompt","params":{"sessionId":123}}`},
		{"c1", `{"jsonrpc":"2.0","id":6,"method":"session/set_mode","params":{"sessionId":"s2","modeId":"auto"}}`},
		{"c1", `{"jsonrpc":"2.0","id":7,"method":"session/close","params":{"sessionId":"s2"}}`},
		{"c1", `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s2"}}`},
		{"c1", `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"unknown"}}`},
		{"c1", `{"jsonrpc":"2.0","id":8,"method":"session/new","params":{"cwd":"/other"}}`},
		{"c1", `{"jsonrpc":"2.0","id":9,"method":"session/resume","params":{"sessionId":"s2"}}`},
		{"c1", `{"jsonrpc":"2.0","id":10,"method":"session/resume","params":{"sessionId":"s1"}}`},
		{"c3", `{"jsonrpc":"2.0","id":11,"method":"session/resume","params":{"sessionId":"s1"}}`},
		{"c3", `{"jsonrpc":"2.0","id":12,"method":"session/prompt","params":{"sessionId":"s1","prompt":[]}}`},
		{"c3", `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}`},
	}
	for i, tc := range spoofs {
		routes, err := r.fromChild(tc.child, []byte(tc.line))
		if err == nil {
			t.Fatalf("case %d (%s): expected error, got routes=%+v", i, tc.line, routes)
		}
		if len(routes) != 0 {
			t.Fatalf("case %d (%s): errored call emitted routes %+v", i, tc.line, routes)
		}
	}

	// Host notifications never cross-route or broadcast when sessionId is unknown/missing.
	for i, line := range []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-missing","update":{"sessionUpdate":"agent_message_chunk"}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk"}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":["bad"]}`,
	} {
		routes, err := r.fromHost([]byte(line))
		if err != nil || len(routes) != 0 {
			t.Fatalf("host unknown notification %d: got (%+v, %v), want (nil, nil)", i, routes, err)
		}
	}

	// Notification for s2 goes only to c2.
	notifRoutes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s2","update":{"sessionUpdate":"agent_message_chunk"}}}`))
	if err != nil {
		t.Fatalf("host s2 notification failed: %v", err)
	}
	assertSingleChildRoute(t, notifRoutes, "c2")

	// Permission request for unknown/missing sessionId fails closed to host with cancelled.
	for i, line := range []string{
		`{"jsonrpc":"2.0","id":"perm-unk","method":"session/request_permission","params":{"sessionId":"s-unknown"}}`,
		`{"jsonrpc":"2.0","id":"perm-missing","method":"session/request_permission","params":{}}`,
	} {
		routes, err := r.fromHost([]byte(line))
		if err != nil {
			t.Fatalf("host unknown perm %d failed: %v", i, err)
		}
		msg := assertSingleHostRoute(t, routes)
		outcome := msg["result"].(map[string]any)["outcome"].(map[string]any)["outcome"]
		if outcome != "cancelled" {
			t.Fatalf("unknown perm %d outcome = %v, want cancelled", i, msg)
		}
	}

	// Unknown host response id is safely ignored.
	if routes, err := r.fromHost([]byte(`{"jsonrpc":"2.0","id":"mux-does-not-exist","result":{}}`)); err != nil || len(routes) != 0 {
		t.Fatalf("unknown host response = (%+v, %v), want (nil, nil)", routes, err)
	}
}

func TestMuxUnownedSessionNewParameters(t *testing.T) {
	r := &router{}

	invalid := []string{
		`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"sessionId":"s1","cwd":"/w"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"sessionId":"","cwd":"/w"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"sessionId":null}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/new","params":{"sessionId":42}}`,
		`{"jsonrpc":"2.0","id":5,"method":"session/new","params":{"sessionId":false}}`,
		`{"jsonrpc":"2.0","id":6,"method":"session/new","params":["array"]}`,
		`{"jsonrpc":"2.0","id":7,"method":"session/new","params":"string"}`,
		`{"jsonrpc":"2.0","method":"session/new","params":{"cwd":"/w"}}`,
	}
	for i, line := range invalid {
		if _, err := r.fromChild("c1", []byte(line)); err == nil {
			t.Fatalf("case %d: expected invalid session/new to fail: %s", i, line)
		}
	}

	// Valid unowned session/new without sessionId proceeds, and concurrent second session/new
	// while opening is rejected.
	routes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":10,"method":"session/new","params":{"cwd":"/w","mcpServers":[]}}`))
	if err != nil {
		t.Fatalf("valid session/new failed: %v", err)
	}
	assertSingleHostRoute(t, routes)
	if _, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":11,"method":"session/new","params":{"cwd":"/w"}}`)); err == nil {
		t.Fatal("expected second concurrent session/new while opening to fail")
	}

	// Null/omitted params on a fresh child also succeeds without sessionId.
	if routes, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":12,"method":"session/new"}`)); err != nil {
		t.Fatalf("session/new with omitted params failed: %v", err)
	} else {
		assertSingleHostRoute(t, routes)
	}
}

func TestMuxLateNewAndResumeLifecycle(t *testing.T) {
	t.Run("late_new_result_duplicate_already_owned_never_closes_sibling", func(t *testing.T) {
		r := &router{}
		openSessionForTest(t, r, "c-init", "i0", "n0", "s0")

		// c1 issues session/new then stops while in-flight.
		routes1, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"n1","method":"session/new","params":{"cwd":"/w1"}}`))
		if err != nil {
			t.Fatalf("c1 session/new failed: %v", err)
		}
		mux1 := assertSingleHostRoute(t, routes1)["id"]
		if stopRoutes := r.stop("c1"); len(stopRoutes) != 0 {
			t.Fatalf("stop(c1) before bind = %+v, want empty", stopRoutes)
		}

		// Sibling c2 opens and becomes owner of "s-dup".
		openSessionForTest(t, r, "c2", "i2", "n2", "s-dup")

		// Host finally replies to c1's stopped session/new with already-owned "s-dup".
		late, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      mux1,
			"result":  map[string]any{"sessionId": "s-dup"},
		}))
		if err != nil {
			t.Fatalf("late session/new failed: %v", err)
		}
		if len(late) != 0 {
			t.Fatalf("late session/new must NEVER emit session/close for active sibling, got %+v", late)
		}
		if r.sessions["s-dup"] != "c2" {
			t.Fatalf("s-dup owner = %q, want c2", r.sessions["s-dup"])
		}

		// Verify sibling c2 remains fully functional on s-dup.
		promptRoutes, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"p2","method":"session/prompt","params":{"sessionId":"s-dup","prompt":[]}}`))
		if err != nil {
			t.Fatalf("sibling c2 prompt failed after late new: %v", err)
		}
		assertSingleHostRoute(t, promptRoutes)
	})

	t.Run("active_new_returning_duplicate_owned_session_errors_without_closing_sibling", func(t *testing.T) {
		r := &router{}
		openSessionForTest(t, r, "c1", "i1", "n1", "s-owned")

		routes2, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"n2","method":"session/new","params":{"cwd":"/w2"}}`))
		if err != nil {
			t.Fatalf("c2 session/new failed: %v", err)
		}
		mux2 := assertSingleHostRoute(t, routes2)["id"]

		_, err = r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      mux2,
			"result":  map[string]any{"sessionId": "s-owned"},
		}))
		if err == nil {
			t.Fatal("expected error when host returns already-owned sessionId for active session/new")
		}
		if r.sessions["s-owned"] != "c1" {
			t.Fatalf("s-owned owner = %q, want c1", r.sessions["s-owned"])
		}
	})

	t.Run("stopped_new_error_and_orphan_close", func(t *testing.T) {
		r := &router{}
		routesErr, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"n1","method":"session/new","params":{"cwd":"/w1"}}`))
		if err != nil {
			t.Fatalf("c1 session/new failed: %v", err)
		}
		muxErr := assertSingleHostRoute(t, routesErr)["id"]
		r.stop("c1")

		// Stopped session/new returning error emits nothing.
		if out, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxErr,
			"error":   map[string]any{"code": -32000, "message": "failed"},
		})); err != nil || len(out) != 0 {
			t.Fatalf("stopped errored session/new = (%+v, %v), want (nil, nil)", out, err)
		}

		// Stopped session/new returning unowned sessionId emits session/close.
		routesOrphan, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"n2","method":"session/new","params":{"cwd":"/w2"}}`))
		if err != nil {
			t.Fatalf("c2 session/new failed: %v", err)
		}
		muxOrphan := assertSingleHostRoute(t, routesOrphan)["id"]
		r.stop("c2")

		out, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxOrphan,
			"result":  map[string]any{"sessionId": "s-orphan"},
		}))
		if err != nil {
			t.Fatalf("stopped orphan session/new failed: %v", err)
		}
		closeMsg := assertSingleHostRoute(t, out)
		if closeMsg["method"] != methodSessionClose || closeMsg["params"].(map[string]any)["sessionId"] != "s-orphan" {
			t.Fatalf("unexpected orphan close message: %+v", closeMsg)
		}
	})

	t.Run("session_resume_success_rollback_mismatch_and_early_stop", func(t *testing.T) {
		r := &router{}
		openSessionForTest(t, r, "c-init", "i0", "n0", "s0")

		// c1 attempts session/resume for s-res -> host fails -> binding rolls back.
		resRoutes, err := r.fromChild("c1", []byte(`{"jsonrpc":"2.0","id":"res-1","method":"session/resume","params":{"sessionId":"s-res","cwd":"/w1"}}`))
		if err != nil {
			t.Fatalf("c1 session/resume failed: %v", err)
		}
		muxRes1 := assertSingleHostRoute(t, resRoutes)["id"]

		// While c1's resume is in-flight, c2 cannot also resume s-res.
		if _, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":"res-2","method":"session/resume","params":{"sessionId":"s-res"}}`)); err == nil {
			t.Fatal("expected concurrent resume of in-flight sessionId to fail")
		}

		// Host returns error -> rolled back and forwarded to c1.
		errOut, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxRes1,
			"error":   map[string]any{"code": -32002, "message": "not found"},
		}))
		if err != nil {
			t.Fatalf("fromHost resume error failed: %v", err)
		}
		errMsg := assertSingleChildRoute(t, errOut, "c1")
		if errMsg["id"] != "res-1" {
			t.Fatalf("resume error id = %#v, want res-1", errMsg["id"])
		}
		if _, bound := r.sessions["s-res"]; bound {
			t.Fatalf("failed resume left s-res bound: %+v", r.sessions)
		}

		// Now c2 resumes s-res and succeeds (with empty result object).
		res2Routes, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":77,"method":"session/resume","params":{"sessionId":"s-res"}}`))
		if err != nil {
			t.Fatalf("c2 session/resume failed: %v", err)
		}
		muxRes2 := assertSingleHostRoute(t, res2Routes)["id"]
		okOut, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxRes2,
			"result":  map[string]any{},
		}))
		if err != nil {
			t.Fatalf("fromHost resume success failed: %v", err)
		}
		if got := assertSingleChildRoute(t, okOut, "c2")["id"]; got != float64(77) {
			t.Fatalf("c2 resume reply id = %#v, want 77", got)
		}

		// Prompt works after resume.
		if pRoutes, err := r.fromChild("c2", []byte(`{"jsonrpc":"2.0","id":78,"method":"session/prompt","params":{"sessionId":"s-res","prompt":[]}}`)); err != nil {
			t.Fatalf("post-resume prompt failed: %v", err)
		} else {
			assertSingleHostRoute(t, pRoutes)
		}

		// Mismatched sessionId in resume response returns error.
		res3Routes, err := r.fromChild("c3", []byte(`{"jsonrpc":"2.0","id":88,"method":"session/resume","params":{"sessionId":"s-want"}}`))
		if err != nil {
			t.Fatalf("c3 session/resume failed: %v", err)
		}
		muxRes3 := assertSingleHostRoute(t, res3Routes)["id"]
		if _, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxRes3,
			"result":  map[string]any{"sessionId": "s-other"},
		})); err == nil {
			t.Fatal("expected mismatched sessionId in session/resume result to fail")
		}

		// Child stopped while session/resume is in-flight emits session/close and drops late reply.
		res4Routes, err := r.fromChild("c4", []byte(`{"jsonrpc":"2.0","id":99,"method":"session/resume","params":{"sessionId":"s-abort"}}`))
		if err != nil {
			t.Fatalf("c4 session/resume failed: %v", err)
		}
		muxRes4 := assertSingleHostRoute(t, res4Routes)["id"]
		stopRoutes := r.stop("c4")
		closeMsg := assertSingleHostRoute(t, stopRoutes)
		if closeMsg["method"] != methodSessionClose || closeMsg["params"].(map[string]any)["sessionId"] != "s-abort" {
			t.Fatalf("expected session/close for s-abort, got %+v", closeMsg)
		}
		if late, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      muxRes4,
			"result":  map[string]any{"sessionId": "s-abort"},
		})); err != nil || len(late) != 0 {
			t.Fatalf("late reply after stopped resume = (%+v, %v), want (nil, nil)", late, err)
		}
	})
}

func TestMuxPermissionStopOrderAndMethodNotFound(t *testing.T) {
	r := &router{}
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")
	openSessionForTest(t, r, "c2", "i2", "n2", "s2")

	// Queue 3 pending permissions on c1 and 1 on sibling c2.
	for _, tc := range []struct {
		id  any
		sid string
	}{
		{"perm-a", "s1"},
		{2, "s1"},
		{"perm-sib", "s2"},
		{"perm-c", "s1"},
	} {
		if _, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      tc.id,
			"method":  methodRequestPermission,
			"params":  map[string]any{"sessionId": tc.sid},
		})); err != nil {
			t.Fatalf("fromHost perm %v failed: %v", tc.id, err)
		}
	}

	// Unsupported non-session host methods receive -32601 directly at mux layer.
	for _, tc := range []struct {
		id     any
		method string
	}{
		{404, "fs/read_text_file"},
		{"t-1", "terminal/create"},
		{-7, "custom/unsupported"},
	} {
		routes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      tc.id,
			"method":  tc.method,
			"params":  map[string]any{},
		}))
		if err != nil {
			t.Fatalf("unsupported method %s failed: %v", tc.method, err)
		}
		msg := assertSingleHostRoute(t, routes)
		if fmt.Sprint(msg["id"]) != fmt.Sprint(tc.id) {
			t.Fatalf("-32601 id = %v, want %v", msg["id"], tc.id)
		}
		errObj := msg["error"].(map[string]any)
		if errObj["code"] != float64(jsonRPCMethodNotFoundCode) || errObj["message"] != "method not found: "+tc.method {
			t.Fatalf("unexpected -32601 payload: %+v", msg)
		}
	}

	// Stopping c1 cancels perm-a, 2, perm-c in arrival order, then sends session/close for s1.
	stopRoutes := r.stop("c1")
	if len(stopRoutes) != 4 {
		t.Fatalf("stop(c1) routes = %d, want 4 (3 cancels + 1 close): %+v", len(stopRoutes), stopRoutes)
	}
	wantIDs := []any{"perm-a", float64(2), "perm-c"}
	for i, wantID := range wantIDs {
		if stopRoutes[i].child != "" {
			t.Fatalf("stopRoutes[%d].child = %q, want host", i, stopRoutes[i].child)
		}
		msg := mustUnmarshalMap(t, stopRoutes[i].line)
		if msg["id"] != wantID {
			t.Fatalf("cancel[%d] id = %#v, want %#v", i, msg["id"], wantID)
		}
		outcome := msg["result"].(map[string]any)["outcome"].(map[string]any)["outcome"]
		if outcome != "cancelled" {
			t.Fatalf("cancel[%d] outcome = %v, want cancelled", i, msg)
		}
	}
	closeMsg := mustUnmarshalMap(t, stopRoutes[3].line)
	if closeMsg["method"] != methodSessionClose || closeMsg["params"].(map[string]any)["sessionId"] != "s1" {
		t.Fatalf("final stop route = %+v, want session/close for s1", closeMsg)
	}

	// Sibling c2 permission remains tracked and valid.
	if r.trackedCount() != 1 {
		t.Fatalf("trackedCount = %d, want 1 (sibling perm)", r.trackedCount())
	}
	var sibChildPermID json.RawMessage
	for key, p := range r.perms {
		if p.child == "c2" {
			sibChildPermID = json.RawMessage(key)
		}
	}
	if len(sibChildPermID) == 0 {
		t.Fatal("sibling c2 permission unexpectedly removed")
	}
	sibReply, err := r.fromChild("c2", mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      sibChildPermID,
		"result":  map[string]any{"outcome": map[string]any{"outcome": "selected"}},
	}))
	if err != nil {
		t.Fatalf("sibling perm answer failed: %v", err)
	}
	if got := assertSingleHostRoute(t, sibReply)["id"]; got != "perm-sib" {
		t.Fatalf("sibling restored perm id = %#v, want perm-sib", got)
	}
	if r.trackedCount() != 0 || r.trackedBytes != 0 {
		t.Fatalf("tracked leak after sibling perm: count=%d bytes=%d", r.trackedCount(), r.trackedBytes)
	}
}

func TestMuxRawRingSkipBytePreservation(t *testing.T) {
	r := &router{}
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")

	skipRe := regexp.MustCompile(testAgyRingSkipPattern)

	// Exact raw wire bytes with HTML chars (<>&) and trailing \r\n that must NOT be
	// re-marshaled, key-reordered, or HTML-escaped when routed to c1.
	rawPayload := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"<check> & think"}}}}`
	wireLine := []byte(rawPayload + "\r\n")

	routes, err := r.fromHost(wireLine)
	if err != nil {
		t.Fatalf("fromHost thought chunk failed: %v", err)
	}
	if len(routes) != 1 || routes[0].child != "c1" {
		t.Fatalf("expected 1 route to c1, got %+v", routes)
	}
	if !bytes.Equal(routes[0].line, []byte(rawPayload)) {
		t.Fatalf("routed bytes altered:\n got: %s\nwant: %s", routes[0].line, rawPayload)
	}
	if !skipRe.Match(routes[0].line) {
		t.Fatalf("routed thought chunk no longer matches RingSkip regex %q: %s", testAgyRingSkipPattern, routes[0].line)
	}
	if strings.Contains(string(routes[0].line), `\u003c`) {
		t.Fatalf("raw notification bytes were unexpectedly HTML-escaped: %s", routes[0].line)
	}
}
