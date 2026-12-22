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

// Independently computed pins: "ws_" + hex(SHA-256("ws-acp-mcp-alias-v1:"+replyID)[:4]).
const (
	testAliasReplyPin   = "ws_a28f1e5d" // reply-6574-pin
	testAliasReplyAlpha = "ws_d2660752" // reply-alpha
	testAliasReplyBeta  = "ws_95ba35af" // reply-beta
)

// seedAliasForTest mirrors the only production seeding site (Host.Start):
// ensureChild creates state, then the derived alias is stored on it.
func seedAliasForTest(t *testing.T, r *router, child, alias string) {
	t.Helper()
	r.ensureChild(child).mcpAlias = alias
}

func nestedObjectForTest(t *testing.T, obj map[string]any, field string) map[string]any {
	t.Helper()
	v, ok := obj[field].(map[string]any)
	if !ok {
		t.Fatalf("field %q = %#v, want object (in %v)", field, obj[field], obj)
	}
	return v
}

func serverNameForTest(t *testing.T, blob map[string]any) string {
	t.Helper()
	v, ok := blob["ServerName"].(string)
	if !ok {
		t.Fatalf("ServerName = %#v, want string (in %v)", blob["ServerName"], blob)
	}
	return v
}

// mcpServerNamesForTest returns each mcpServers entry's name in order,
// using sentinels for entries without a string name.
func mcpServerNamesForTest(t *testing.T, line []byte) []string {
	t.Helper()
	var decoded struct {
		Params struct {
			MCPServers []json.RawMessage `json:"mcpServers"`
		} `json:"params"`
	}
	if err := json.Unmarshal(line, &decoded); err != nil {
		t.Fatalf("invalid json %q: %v", string(line), err)
	}
	names := make([]string, 0, len(decoded.Params.MCPServers))
	for _, entry := range decoded.Params.MCPServers {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(entry, &obj); err != nil || obj == nil {
			names = append(names, "<non-object>")
			continue
		}
		var name string
		if raw, ok := obj["name"]; !ok || json.Unmarshal(raw, &name) != nil {
			names = append(names, "<no-name>")
			continue
		}
		names = append(names, name)
	}
	return names
}

func assertMCPServerNames(t *testing.T, line []byte, want []string) {
	t.Helper()
	got := mcpServerNamesForTest(t, line)
	if len(got) != len(want) {
		t.Fatalf("mcpServers names = %v, want %v (line %s)", got, want, line)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mcpServers names = %v, want %v (line %s)", got, want, line)
		}
	}
}

// replyHostRequestForTest answers a muxed host request by its mux id and
// returns the single routed reply line.
func replyHostRequestForTest(t *testing.T, r *router, hostLine []byte, result any) []route {
	t.Helper()
	muxID := mustUnmarshalMap(t, hostLine)["id"]
	routes, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      muxID,
		"result":  result,
	}))
	if err != nil {
		t.Fatalf("host reply failed: %v", err)
	}
	return routes
}

// TestMuxAliasEnsureChildPathsPreserveSeededAlias drives every router-internal
// ensureChild path (fresh initialize, pending-initialize waiter, cached
// initialize, generic request, child notification) for a child whose alias
// was seeded Host.Start-style, and proves the alias survives each path by
// observing outbound session/new rewriting and inbound notification
// rewriting afterwards.
func TestMuxAliasEnsureChildPathsPreserveSeededAlias(t *testing.T) {
	r := &router{}
	initLine := func(id string) []byte {
		return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"initialize","params":{"protocolVersion":1}}`, id))
	}

	// Fresh initialize path for c-fresh, pending-waiter path for c-pending.
	seedAliasForTest(t, r, "c-fresh", testAliasReplyPin)
	routes, err := r.fromChild("c-fresh", initLine("i-fresh"))
	if err != nil {
		t.Fatalf("c-fresh initialize: %v", err)
	}
	hostInit := assertSingleHostRoute(t, routes)

	seedAliasForTest(t, r, "c-pending", testAliasReplyAlpha)
	routes, err = r.fromChild("c-pending", initLine("i-pending"))
	if err != nil || len(routes) != 0 {
		t.Fatalf("c-pending initialize = (%+v, %v), want coalesced waiter", routes, err)
	}

	replies, err := r.fromHost(mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      hostInit["id"],
		"result":  map[string]any{"protocolVersion": 1},
	}))
	if err != nil || len(replies) != 2 {
		t.Fatalf("init replies = (%+v, %v), want 2", replies, err)
	}

	// Cached initialize path for c-cached and c-notify.
	seedAliasForTest(t, r, "c-cached", testAliasReplyBeta)
	routes, err = r.fromChild("c-cached", initLine("i-cached"))
	if err != nil {
		t.Fatalf("c-cached initialize: %v", err)
	}
	assertSingleChildRoute(t, routes, "c-cached")

	seedAliasForTest(t, r, "c-notify", testAliasReplyPin)
	routes, err = r.fromChild("c-notify", initLine("i-notify"))
	if err != nil {
		t.Fatalf("c-notify initialize: %v", err)
	}
	assertSingleChildRoute(t, routes, "c-notify")

	children := []struct{ child, alias string }{
		{"c-fresh", testAliasReplyPin},
		{"c-pending", testAliasReplyAlpha},
		{"c-cached", testAliasReplyBeta},
		{"c-notify", testAliasReplyPin},
	}
	// Generic request path (session/new) for every child: outbound rewrite
	// must still use the seeded alias.
	for _, tc := range children {
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"session/new","params":{"cwd":"/w","mcpServers":[{"name":"ws","url":"http://127.0.0.1/mcp","timeoutMs":9007199254740993},{"name":"user-mcp"}]}}`, "n-"+tc.child)
		routes, err := r.fromChild(tc.child, []byte(wire))
		if err != nil {
			t.Fatalf("%s session/new: %v", tc.child, err)
		}
		assertSingleHostRoute(t, routes)
		assertMCPServerNames(t, routes[0].line, []string{tc.alias, "user-mcp"})
		if !bytes.Contains(routes[0].line, []byte("9007199254740993")) {
			t.Fatalf("%s session/new lost numeric precision: %s", tc.child, routes[0].line)
		}
		sid := "s-" + tc.child
		reply := replyHostRequestForTest(t, r, routes[0].line, map[string]any{"sessionId": sid})
		assertSingleChildRoute(t, reply, tc.child)
	}

	// Child notification path for c-fresh and c-notify.
	for _, tc := range []struct{ child, alias string }{children[0], children[3]} {
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, "s-"+tc.child)
		routes, err := r.fromChild(tc.child, []byte(wire))
		if err != nil {
			t.Fatalf("%s notification: %v", tc.child, err)
		}
		assertSingleHostRoute(t, routes)
	}

	// Inbound probe for every child proves the alias survived whichever
	// ensureChild paths that child exercised above.
	for _, tc := range children {
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"tool_call","name":"mcp_%s_fs_read","args":{"ServerName":%q,"big":9007199254740993,"nested":{"ServerName":%q}},"rawInput":{"ServerName":%q}}}}`, "s-"+tc.child, tc.alias, tc.alias, tc.alias, tc.alias)
		routes, err := r.fromHost([]byte(wire))
		if err != nil {
			t.Fatalf("%s inbound update: %v", tc.child, err)
		}
		msg := assertSingleChildRoute(t, routes, tc.child)
		update := nestedObjectForTest(t, nestedObjectForTest(t, msg, "params"), "update")
		if got := update["name"]; got != "mcp_ws_fs_read" {
			t.Fatalf("%s update.name = %#v, want mcp_ws_fs_read", tc.child, got)
		}
		args := nestedObjectForTest(t, update, "args")
		if got := serverNameForTest(t, args); got != "ws" {
			t.Fatalf("%s args.ServerName = %q, want ws", tc.child, got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, args, "nested")); got != tc.alias {
			t.Fatalf("%s nested.ServerName = %q, want untouched %s", tc.child, got, tc.alias)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "rawInput")); got != "ws" {
			t.Fatalf("%s rawInput.ServerName = %q, want ws", tc.child, got)
		}
		if !bytes.Contains(routes[0].line, []byte("9007199254740993")) {
			t.Fatalf("%s inbound update lost numeric precision: %s", tc.child, routes[0].line)
		}
	}
}

// TestMuxAliasInboundExactOnlyPermissionAndNotification pins (6582): only
// the routed child's exact alias is rewritten in permission toolCall
// args/rawInput and in session/update args/rawInput and tool names.
// Sibling aliases, near-misses, escaped spellings, non-tool payloads and
// non-session/update notifications must behave exactly as committed.
func TestMuxAliasInboundExactOnlyPermissionAndNotification(t *testing.T) {
	r := &router{}
	seedAliasForTest(t, r, "c1", testAliasReplyPin)
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")
	seedAliasForTest(t, r, "c2", testAliasReplyAlpha)
	openSessionForTest(t, r, "c2", "i2", "n2", "s2")

	permToolCall := func(t *testing.T, routes []route, wantChild string) map[string]any {
		t.Helper()
		msg := assertSingleChildRoute(t, routes, wantChild)
		return nestedObjectForTest(t, nestedObjectForTest(t, msg, "params"), "toolCall")
	}

	t.Run("permission_exact_alias_both_blobs_nested_untouched", func(t *testing.T) {
		wire := `{"jsonrpc":"2.0","id":"p1","method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"t1","name":"call_mcp_tool","args":{"ServerName":"ws_a28f1e5d","ToolName":"identify","big":9007199254740993,"nested":{"ServerName":"ws_a28f1e5d"}},"rawInput":{"ServerName":"ws_a28f1e5d"}}}}`
		routes, err := r.fromHost([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c1")
		args := nestedObjectForTest(t, tc, "args")
		if got := serverNameForTest(t, args); got != "ws" {
			t.Fatalf("args.ServerName = %q, want ws", got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, args, "nested")); got != testAliasReplyPin {
			t.Fatalf("nested.ServerName = %q, want untouched %s", got, testAliasReplyPin)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != "ws" {
			t.Fatalf("rawInput.ServerName = %q, want ws", got)
		}
		if !bytes.Contains(routes[0].line, []byte("9007199254740993")) {
			t.Fatalf("permission lost numeric precision: %s", routes[0].line)
		}
	})

	t.Run("permission_sibling_and_near_miss_untouched", func(t *testing.T) {
		wire := `{"jsonrpc":"2.0","id":"p2","method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"args":{"ServerName":"ws_d2660752"},"rawInput":{"ServerName":"ws_a28f1e5d2"}}}}`
		routes, err := r.fromHost([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c1")
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != testAliasReplyAlpha {
			t.Fatalf("args.ServerName = %q, want untouched sibling %s", got, testAliasReplyAlpha)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != "ws_a28f1e5d2" {
			t.Fatalf("rawInput.ServerName = %q, want untouched near-miss", got)
		}
	})

	t.Run("permission_sibling_session_uses_own_alias_only", func(t *testing.T) {
		wire := `{"jsonrpc":"2.0","id":"p3","method":"session/request_permission","params":{"sessionId":"s2","toolCall":{"args":{"ServerName":"ws_a28f1e5d"},"rawInput":{"ServerName":"ws_d2660752"}}}}`
		routes, err := r.fromHost([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c2")
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != testAliasReplyPin {
			t.Fatalf("args.ServerName = %q, want untouched sibling %s", got, testAliasReplyPin)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != "ws" {
			t.Fatalf("rawInput.ServerName = %q, want ws", got)
		}
	})

	t.Run("permission_escaped_alias_spelling", func(t *testing.T) {
		wire := `{"jsonrpc":"2.0","id":"p4","method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"args":{"ServerName":"ws\u005fa28f1e5d"},"rawInput":{"ServerName":"\u0077s_a28f1e5d"}}}}`
		routes, err := r.fromHost([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c1")
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != "ws" {
			t.Fatalf("args.ServerName = %q, want ws (escaped alias)", got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != "ws" {
			t.Fatalf("rawInput.ServerName = %q, want ws (escaped alias)", got)
		}
	})

	type notifCase struct {
		name          string
		wire          string
		wantChild     string
		wantIdentical bool
		wantName      string
		wantTitle     string
		wantArgs      string
		wantRaw       string
	}
	cases := []notifCase{
		{
			name:      "update_tool_call_name_and_blobs_exact",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","name":"mcp_ws_a28f1e5d_fs_read","title":"Display Title","status":"in_progress","args":{"ServerName":"ws_a28f1e5d","big":9007199254740993,"nested":{"ServerName":"ws_a28f1e5d"}},"rawInput":{"ServerName":"ws_a28f1e5d"}}}}`,
			wantChild: "c1", wantName: "mcp_ws_fs_read", wantTitle: "Display Title", wantArgs: "ws", wantRaw: "ws",
		},
		{
			name:      "update_title_fallback_when_no_name",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","title":"mcp_ws_a28f1e5d_fs_read","args":{"ServerName":"ws_a28f1e5d"}}}}`,
			wantChild: "c1", wantTitle: "mcp_ws_fs_read", wantArgs: "ws",
		},
		{
			name:      "update_title_fallback_when_name_empty",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","name":"","title":"mcp_ws_a28f1e5d_fs_read","rawInput":{"ServerName":"ws_a28f1e5d"}}}}`,
			wantChild: "c1", wantTitle: "mcp_ws_fs_read", wantRaw: "ws",
		},
		{
			name:      "update_no_discriminator_still_rewrites",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"name":"mcp_ws_a28f1e5d_fs_read","args":{"ServerName":"ws_a28f1e5d"},"rawInput":{"ServerName":"ws_d2660752"}}}}`,
			wantChild: "c1", wantName: "mcp_ws_fs_read", wantArgs: "ws", wantRaw: testAliasReplyAlpha,
		},
		{
			name:          "update_sibling_alias_byte_identical",
			wire:          `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","name":"mcp_ws_d2660752_fs_read","args":{"ServerName":"ws_d2660752"}}}}`,
			wantChild:     "c1",
			wantIdentical: true,
		},
		{
			name:          "update_near_miss_byte_identical",
			wire:          `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","name":"mcp_ws_a28f1e5_fs_read","args":{"ServerName":"ws_a28f1e5d2"}}}}`,
			wantChild:     "c1",
			wantIdentical: true,
		},
		{
			name:      "update_escaped_alias_spellings",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"tool_call","name":"mcp\u005fws\u005fa28f1e5d\u005ffs_read","args":{"ServerName":"ws\u005fa28f1e5d"},"rawInput":{"ServerName":"\u0077s_a28f1e5d"}}}}`,
			wantChild: "c1", wantName: "mcp_ws_fs_read", wantArgs: "ws", wantRaw: "ws",
		},
		{
			name:          "update_non_tool_kind_with_alias_byte_identical",
			wire:          `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"see ws_a28f1e5d"},"args":{"ServerName":"ws_a28f1e5d"}}}}`,
			wantChild:     "c1",
			wantIdentical: true,
		},
		{
			name:          "non_update_notification_with_alias_byte_identical",
			wire:          `{"jsonrpc":"2.0","method":"custom/notify","params":{"sessionId":"s1","update":{"args":{"ServerName":"ws_a28f1e5d"}},"text":"ws_a28f1e5d"}}`,
			wantChild:     "c1",
			wantIdentical: true,
		},
		{
			name:      "update_sibling_session_own_alias",
			wire:      `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s2","update":{"sessionUpdate":"tool_call","name":"mcp_ws_d2660752_fs_read","args":{"ServerName":"ws_a28f1e5d"},"rawInput":{"ServerName":"ws_d2660752"}}}}`,
			wantChild: "c2", wantName: "mcp_ws_fs_read", wantArgs: testAliasReplyPin, wantRaw: "ws",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			routes, err := r.fromHost([]byte(tc.wire))
			if err != nil {
				t.Fatal(err)
			}
			if len(routes) != 1 || routes[0].child != tc.wantChild {
				t.Fatalf("routes = %+v, want single route to %q", routes, tc.wantChild)
			}
			if tc.wantIdentical {
				if !bytes.Equal(routes[0].line, []byte(tc.wire)) {
					t.Fatalf("line altered:\n got: %s\nwant: %s", routes[0].line, tc.wire)
				}
				return
			}
			msg := mustUnmarshalMap(t, routes[0].line)
			update := nestedObjectForTest(t, nestedObjectForTest(t, msg, "params"), "update")
			if tc.wantName != "" {
				if got := update["name"]; got != tc.wantName {
					t.Fatalf("update.name = %#v, want %q", got, tc.wantName)
				}
			}
			if tc.wantTitle != "" {
				if got := update["title"]; got != tc.wantTitle {
					t.Fatalf("update.title = %#v, want %q", got, tc.wantTitle)
				}
			}
			if tc.wantArgs != "" {
				if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != tc.wantArgs {
					t.Fatalf("args.ServerName = %q, want %q", got, tc.wantArgs)
				}
			}
			if tc.wantRaw != "" {
				if got := serverNameForTest(t, nestedObjectForTest(t, update, "rawInput")); got != tc.wantRaw {
					t.Fatalf("rawInput.ServerName = %q, want %q", got, tc.wantRaw)
				}
			}
			if !bytes.Contains(routes[0].line, []byte("9007199254740993")) && tc.name == "update_tool_call_name_and_blobs_exact" {
				t.Fatalf("update lost numeric precision: %s", routes[0].line)
			}
		})
	}
}

// TestMuxAliasInboundStrictSuffixBoundary pins the strict exact-alias
// boundary on both inbound paths: permission requests (names=false) and
// session/update notifications (names=true). A ServerName carrying an
// extra _<8hex> suffix after the routed child's exact alias -- the
// double-hash shape -- must pass through untouched on both paths, as
// must other-child suffixed, double-suffixed and near-miss spellings.
// For tool names, only the exact mcp_<alias>_ prefix is translated and
// the entire remainder is preserved, so mcp_<alias>_<8hex>_<tool>
// becomes mcp_ws_<8hex>_<tool>, never mcp_ws_<tool>: an unexpected
// extra hash stays visible instead of being normalized away.
func TestMuxAliasInboundStrictSuffixBoundary(t *testing.T) {
	r := &router{}
	seedAliasForTest(t, r, "c1", testAliasReplyPin)
	openSessionForTest(t, r, "c1", "i1", "n1", "s1")
	seedAliasForTest(t, r, "c2", testAliasReplyAlpha)
	openSessionForTest(t, r, "c2", "i2", "n2", "s2")

	const extraHash = "a9d79d8c"
	suffixedPin := testAliasReplyPin + "_" + extraHash
	suffixedAlpha := testAliasReplyAlpha + "_" + extraHash
	pinToolName := "mcp_" + testAliasReplyPin + "_fs_read"
	suffixedPinToolName := "mcp_" + suffixedPin + "_fs_read"
	wantSuffixedPinToolName := "mcp_ws_" + extraHash + "_fs_read"

	permToolCall := func(t *testing.T, routes []route, wantChild string) map[string]any {
		t.Helper()
		msg := assertSingleChildRoute(t, routes, wantChild)
		return nestedObjectForTest(t, nestedObjectForTest(t, msg, "params"), "toolCall")
	}
	updateOf := func(t *testing.T, routes []route, wantChild string) map[string]any {
		t.Helper()
		msg := assertSingleChildRoute(t, routes, wantChild)
		return nestedObjectForTest(t, nestedObjectForTest(t, msg, "params"), "update")
	}
	strField := func(t *testing.T, obj map[string]any, field string) string {
		t.Helper()
		v, ok := obj[field].(string)
		if !ok {
			t.Fatalf("%s = %#v, want string (in %v)", field, obj[field], obj)
		}
		return v
	}
	permWire := func(id, sid, name, title, argsServer, rawServer string) []byte {
		return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"name":%q,"title":%q,"args":{"ServerName":%q,"nested":{"ServerName":%q}},"rawInput":{"ServerName":%q}}}}`,
			id, sid, name, title, argsServer, testAliasReplyPin, rawServer))
	}

	// names=false: suffixed ServerNames (own and other-child) stay put,
	// the nested exact alias stays put, and tool name/title are never
	// translated even though they carry the exact alias prefix.
	t.Run("permission_suffixed_servername_and_tool_name_untouched", func(t *testing.T) {
		routes, err := r.fromHost(permWire("sp1", "s1", suffixedPinToolName, suffixedPinToolName, suffixedPin, suffixedAlpha))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c1")
		if got := strField(t, tc, "name"); got != suffixedPinToolName {
			t.Fatalf("toolCall.name = %q, want untouched %q", got, suffixedPinToolName)
		}
		if got := strField(t, tc, "title"); got != suffixedPinToolName {
			t.Fatalf("toolCall.title = %q, want untouched %q", got, suffixedPinToolName)
		}
		args := nestedObjectForTest(t, tc, "args")
		if got := serverNameForTest(t, args); got != suffixedPin {
			t.Fatalf("args.ServerName = %q, want untouched suffixed %q", got, suffixedPin)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, args, "nested")); got != testAliasReplyPin {
			t.Fatalf("nested.ServerName = %q, want untouched %s", got, testAliasReplyPin)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != suffixedAlpha {
			t.Fatalf("rawInput.ServerName = %q, want untouched other-child suffixed %q", got, suffixedAlpha)
		}
	})

	// names=false: an exact ServerName still rewrites to ws while the
	// suffixed tool name in the same payload stays untouched.
	t.Run("permission_exact_servername_rewrites_suffixed_tool_name_untouched", func(t *testing.T) {
		routes, err := r.fromHost(permWire("sp2", "s1", suffixedPinToolName, pinToolName, testAliasReplyPin, suffixedPin))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c1")
		if got := strField(t, tc, "name"); got != suffixedPinToolName {
			t.Fatalf("toolCall.name = %q, want untouched %q", got, suffixedPinToolName)
		}
		if got := strField(t, tc, "title"); got != pinToolName {
			t.Fatalf("toolCall.title = %q, want untouched %q", got, pinToolName)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != "ws" {
			t.Fatalf("args.ServerName = %q, want ws", got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != suffixedPin {
			t.Fatalf("rawInput.ServerName = %q, want untouched suffixed %q", got, suffixedPin)
		}
	})

	nearMisses := [][2]string{
		{testAliasReplyPin + "_", testAliasReplyPin + "_a9d79d8"},
		{testAliasReplyPin + "_a9d79d8ce", testAliasReplyPin + "a9d79d8c"},
		{testAliasReplyPin + "-" + extraHash, testAliasReplyPin + "_a9d79d8g"},
		{"ws_A28F1E5D_" + extraHash, "WS_" + testAliasReplyPin[len("ws_"):] + "_" + extraHash},
		{suffixedPin + "_deadbeef", suffixedAlpha},
	}
	for i, pair := range nearMisses {
		t.Run(fmt.Sprintf("permission_near_miss_suffix_spellings_%d", i), func(t *testing.T) {
			routes, err := r.fromHost(permWire(fmt.Sprintf("spnm%d", i), "s1", pinToolName, pinToolName, pair[0], pair[1]))
			if err != nil {
				t.Fatal(err)
			}
			tc := permToolCall(t, routes, "c1")
			if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != pair[0] {
				t.Fatalf("args.ServerName = %q, want untouched %q", got, pair[0])
			}
			if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != pair[1] {
				t.Fatalf("rawInput.ServerName = %q, want untouched %q", got, pair[1])
			}
			if got := strField(t, tc, "name"); got != pinToolName {
				t.Fatalf("toolCall.name = %q, want untouched %q", got, pinToolName)
			}
		})
	}

	updateWire := func(_ string, sid, sessionUpdate string, extra map[string]any) []byte {
		t.Helper()
		update := map[string]any{"sessionUpdate": sessionUpdate}
		for k, v := range extra {
			update[k] = v
		}
		return mustMarshalJSON(t, map[string]any{
			// No "id": a session/update notification must stay a
			// notification (method without id), not a request.
			"jsonrpc": "2.0", "method": "session/update",
			"params": map[string]any{"sessionId": sid, "update": update},
		})
	}
	blob := func(serverName string) map[string]any {
		return map[string]any{"ServerName": serverName}
	}

	// names=true: the exact prefix translates, the extra hash is kept
	// as part of the remainder, and the suffixed ServerName is untouched.
	t.Run("update_suffixed_tool_name_preserves_extra_hash", func(t *testing.T) {
		wire := updateWire("su1", "s1", "tool_call", map[string]any{
			"name": suffixedPinToolName, "title": "Display Title",
			"args": blob(suffixedPin), "rawInput": blob(testAliasReplyPin),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := updateOf(t, routes, "c1")
		if got := strField(t, update, "name"); got != wantSuffixedPinToolName {
			t.Fatalf("update.name = %q, want %q (extra hash preserved, never mcp_ws_fs_read)", got, wantSuffixedPinToolName)
		}
		if got := strField(t, update, "title"); got != "Display Title" {
			t.Fatalf("update.title = %q, want Display Title", got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != suffixedPin {
			t.Fatalf("args.ServerName = %q, want untouched suffixed %q", got, suffixedPin)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "rawInput")); got != "ws" {
			t.Fatalf("rawInput.ServerName = %q, want ws", got)
		}
	})

	// The preserved remainder is everything after the exact prefix,
	// including further segments beyond the extra hash.
	t.Run("update_suffixed_tool_name_preserves_multi_segment_remainder", func(t *testing.T) {
		wire := updateWire("su2", "s1", "tool_call", map[string]any{
			"name": "mcp_" + suffixedPin + "_extra_fs_read",
			"args": blob(suffixedPin + "_deadbeef"),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := updateOf(t, routes, "c1")
		want := "mcp_ws_" + extraHash + "_extra_fs_read"
		if got := strField(t, update, "name"); got != want {
			t.Fatalf("update.name = %q, want %q", got, want)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != suffixedPin+"_deadbeef" {
			t.Fatalf("args.ServerName = %q, want untouched double-suffixed %q", got, suffixedPin+"_deadbeef")
		}
	})

	// Title fallback carries the same preservation.
	t.Run("update_title_fallback_suffixed_preserves_extra_hash", func(t *testing.T) {
		wire := updateWire("su3", "s1", "tool_call_update", map[string]any{
			"name": "", "title": suffixedPinToolName,
			"args": blob(suffixedPin),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := updateOf(t, routes, "c1")
		if got := strField(t, update, "title"); got != wantSuffixedPinToolName {
			t.Fatalf("update.title = %q, want %q (extra hash preserved)", got, wantSuffixedPinToolName)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != suffixedPin {
			t.Fatalf("args.ServerName = %q, want untouched suffixed %q", got, suffixedPin)
		}
	})

	// Only the first non-empty of name/title is a candidate: a
	// non-matching first name consumes the slot, so an exact-alias
	// title behind it is not translated, and nothing else changes.
	t.Run("update_first_nonempty_name_consumes_title_fallback", func(t *testing.T) {
		wire := updateWire("su4", "s1", "tool_call", map[string]any{
			"name": "mcp_" + suffixedAlpha + "_fs_read", "title": pinToolName,
			"args": blob(suffixedPin), "rawInput": blob(suffixedAlpha),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		if len(routes) != 1 || routes[0].child != "c1" {
			t.Fatalf("routes = %+v, want single route to c1", routes)
		}
		if !bytes.Equal(routes[0].line, wire) {
			t.Fatalf("line altered:\n got: %s\nwant: %s", routes[0].line, wire)
		}
	})

	identical := []struct {
		name string
		wire []byte
	}{
		{
			name: "update_other_child_suffixed_byte_identical",
			wire: updateWire("su5", "s1", "tool_call", map[string]any{
				"name": "mcp_" + suffixedAlpha + "_fs_read",
				"args": blob(suffixedAlpha), "rawInput": blob(suffixedPin),
			}),
		},
		{
			name: "update_empty_remainder_tool_name_byte_identical",
			wire: updateWire("su6", "s1", "tool_call", map[string]any{
				"name": "mcp_" + testAliasReplyPin + "_",
				"args": blob(suffixedPin),
			}),
		},
		{
			name: "update_bare_alias_tool_name_byte_identical",
			wire: updateWire("su7", "s1", "tool_call", map[string]any{
				"name": "mcp_" + testAliasReplyPin,
				"args": blob(suffixedPin),
			}),
		},
		{
			name: "update_non_tool_kind_suffixed_byte_identical",
			wire: updateWire("su8", "s1", "agent_thought_chunk", map[string]any{
				"name": suffixedPinToolName,
				"args": blob(suffixedPin),
			}),
		},
	}
	for i, pair := range nearMisses {
		identical = append(identical, struct {
			name string
			wire []byte
		}{
			name: fmt.Sprintf("update_near_miss_suffix_spellings_%d", i),
			wire: updateWire(fmt.Sprintf("sunm%d", i), "s1", "tool_call", map[string]any{
				"name": "mcp_" + testAliasReplyAlpha + "_fs_read",
				"args": blob(pair[0]), "rawInput": blob(pair[1]),
			}),
		})
	}
	for _, tc := range identical {
		t.Run(tc.name, func(t *testing.T) {
			routes, err := r.fromHost(tc.wire)
			if err != nil {
				t.Fatal(err)
			}
			if len(routes) != 1 || routes[0].child != "c1" {
				t.Fatalf("routes = %+v, want single route to c1", routes)
			}
			if !bytes.Equal(routes[0].line, tc.wire) {
				t.Fatalf("line altered:\n got: %s\nwant: %s", routes[0].line, tc.wire)
			}
		})
	}

	// ServerName rewriting is independent of the tool name: an exact
	// own ServerName rewrites while an other-child suffixed tool name
	// and ServerName stay put.
	t.Run("update_own_exact_servername_other_child_suffixed_name", func(t *testing.T) {
		wire := updateWire("su9", "s1", "tool_call", map[string]any{
			"name": "mcp_" + suffixedAlpha + "_fs_read",
			"args": blob(testAliasReplyPin), "rawInput": blob(suffixedAlpha),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := updateOf(t, routes, "c1")
		wantName := "mcp_" + suffixedAlpha + "_fs_read"
		if got := strField(t, update, "name"); got != wantName {
			t.Fatalf("update.name = %q, want untouched %q", got, wantName)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != "ws" {
			t.Fatalf("args.ServerName = %q, want ws", got)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "rawInput")); got != suffixedAlpha {
			t.Fatalf("rawInput.ServerName = %q, want untouched %q", got, suffixedAlpha)
		}
	})

	// The routed sibling session applies its own alias boundary: its
	// suffixed tool name keeps the extra hash and the other child's
	// suffixed ServerName is untouched.
	t.Run("update_sibling_session_suffixed_uses_own_alias", func(t *testing.T) {
		wire := updateWire("su10", "s2", "tool_call", map[string]any{
			"name": "mcp_" + suffixedAlpha + "_fs_read",
			"args": blob(suffixedAlpha), "rawInput": blob(suffixedPin),
		})
		routes, err := r.fromHost(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := updateOf(t, routes, "c2")
		if got := strField(t, update, "name"); got != wantSuffixedPinToolName {
			t.Fatalf("update.name = %q, want %q (extra hash preserved)", got, wantSuffixedPinToolName)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "args")); got != suffixedAlpha {
			t.Fatalf("args.ServerName = %q, want untouched %q", got, suffixedAlpha)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, update, "rawInput")); got != suffixedPin {
			t.Fatalf("rawInput.ServerName = %q, want untouched %q", got, suffixedPin)
		}
	})

	// Permission on the sibling session: its suffixed ServerName is
	// untouched and the first child's alias is not its exact alias.
	t.Run("permission_sibling_session_suffixed_servername_untouched", func(t *testing.T) {
		routes, err := r.fromHost(permWire("sp3", "s2", pinToolName, suffixedPinToolName, suffixedAlpha, suffixedPin))
		if err != nil {
			t.Fatal(err)
		}
		tc := permToolCall(t, routes, "c2")
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "args")); got != suffixedAlpha {
			t.Fatalf("args.ServerName = %q, want untouched %q", got, suffixedAlpha)
		}
		if got := serverNameForTest(t, nestedObjectForTest(t, tc, "rawInput")); got != suffixedPin {
			t.Fatalf("rawInput.ServerName = %q, want untouched %q", got, suffixedPin)
		}
		if got := strField(t, tc, "name"); got != pinToolName {
			t.Fatalf("toolCall.name = %q, want untouched %q", got, pinToolName)
		}
	})
}
