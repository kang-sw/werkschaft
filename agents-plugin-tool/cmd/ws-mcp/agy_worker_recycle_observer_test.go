//go:build timing

package main

// Isolated tests for the ticket 261223 recycle scenario observer and
// diagnostics helpers. They parse wire JSON and call the pure helpers
// only; no fixture, daemon, network or physical agent is started.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const recycleTestSID = "sess-expected-0001"

func recycleTestUpdate(t *testing.T, sid, update, ctype, text string) recycleWireEvent {
	t.Helper()
	content := map[string]any{"type": ctype, "text": text}
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "method": "session/update",
		"params": map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": update, "content": content}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := parseRecycleWireEvent(line)
	if !ok {
		t.Fatalf("frame not parsed: %s", line)
	}
	return ev
}

func recycleTestMsg(t *testing.T, sid, text string) recycleWireEvent {
	t.Helper()
	return recycleTestUpdate(t, sid, "agent_message_chunk", "text", text)
}

func TestAgyWorkerRecycleProbeParseWireEvent(t *testing.T) {
	ev := recycleTestMsg(t, recycleTestSID, "hello")
	if ev.method != "session/update" || ev.sessionID != recycleTestSID || ev.update != "agent_message_chunk" || ev.contentType != "text" || ev.text != "hello" {
		t.Fatalf("unexpected parsed event: %+v", ev)
	}
	reply, ok := parseRecycleWireEvent([]byte(`{"jsonrpc":"2.0","id":7,"result":{"stopReason":"end_turn"}}`))
	if !ok || !reply.reply || reply.stopReason != "end_turn" {
		t.Fatalf("reply not parsed: %+v ok=%t", reply, ok)
	}
	for _, bad := range []string{"not json", `{"id":1}`, `{"jsonrpc":"2.0"}`} {
		if _, ok := parseRecycleWireEvent([]byte(bad)); ok {
			t.Fatalf("line %q must be dropped", bad)
		}
	}
}

func TestAgyWorkerRecycleProbeSingleAndSplit(t *testing.T) {
	const needle = "probe-0123456789abcdef"
	single := []recycleWireEvent{recycleTestMsg(t, recycleTestSID, "x "+needle+" y")}
	if ev := recycleProbeSince(single, 0, recycleTestSID, needle); !ev.matched || ev.matchIndex != 0 {
		t.Fatalf("single chunk: %s", ev)
	}

	split := []recycleWireEvent{
		recycleTestMsg(t, recycleTestSID, needle[:7]),
		recycleTestMsg(t, recycleTestSID, needle[7:15]),
		recycleTestMsg(t, recycleTestSID, needle[15:]),
	}
	ev := recycleProbeSince(split, 0, recycleTestSID, needle)
	if !ev.matched || ev.matchIndex != 2 || ev.textChunks != 3 || ev.messages != 1 {
		t.Fatalf("split chunks: %s", ev)
	}
	if ev.fragmentChunks == 0 {
		t.Fatalf("fragments not counted: %s", ev)
	}
	if got := recycleProbeSince(split[:2], 0, recycleTestSID, needle); got.matched {
		t.Fatalf("partial needle matched: %s", got)
	}
	if got := recycleProbeSince(split, 0, "", needle); got.matched {
		t.Fatal("empty sid matched")
	}
	if got := recycleProbeSince(split, 0, recycleTestSID, ""); got.matched {
		t.Fatal("empty needle matched")
	}
}

func TestAgyWorkerRecycleProbeIgnoresForeignEvidence(t *testing.T) {
	const needle = "probe-0123456789abcdef"
	head, tail := needle[:10], needle[10:]
	cases := map[string][]recycleWireEvent{
		"wrong session":   {recycleTestMsg(t, "other-session", needle)},
		"missing session": {recycleTestMsg(t, "", needle)},
		"thought":         {recycleTestUpdate(t, recycleTestSID, "agent_thought_chunk", "text", needle)},
		"tool update":     {recycleTestUpdate(t, recycleTestSID, "tool_call_update", "text", needle)},
		"non-text":        {recycleTestUpdate(t, recycleTestSID, "agent_message_chunk", "image", needle)},
		"foreign between": {
			recycleTestMsg(t, recycleTestSID, head),
			recycleTestMsg(t, "other-session", "zzzz"),
			recycleTestUpdate(t, recycleTestSID, "agent_thought_chunk", "text", "zzzz"),
			recycleTestMsg(t, recycleTestSID, "zzzz"),
			recycleTestMsg(t, recycleTestSID, tail),
		},
		"tool_call boundary": {
			recycleTestMsg(t, recycleTestSID, head),
			recycleTestUpdate(t, recycleTestSID, "tool_call", "", ""),
			recycleTestMsg(t, recycleTestSID, tail),
		},
	}
	for name, events := range cases {
		if ev := recycleProbeSince(events, 0, recycleTestSID, needle); ev.matched {
			t.Errorf("%s: unexpectedly matched: %s", name, ev)
		}
	}

	// Thought/other-session/non-text blocks between chunks do not break a
	// legitimate contiguous match.
	ok := []recycleWireEvent{
		recycleTestMsg(t, recycleTestSID, head),
		recycleTestMsg(t, "other-session", "zzzz"),
		recycleTestUpdate(t, recycleTestSID, "agent_thought_chunk", "text", "zzzz"),
		recycleTestUpdate(t, recycleTestSID, "agent_message_chunk", "image", "zzzz"),
		recycleTestMsg(t, recycleTestSID, tail),
	}
	ev := recycleProbeSince(ok, 0, recycleTestSID, needle)
	if !ev.matched || ev.thoughtChunks != 1 || ev.otherSessionChunks != 1 || ev.nonTextChunks != 1 {
		t.Fatalf("interleaved: %s", ev)
	}
}

func TestAgyWorkerRecycleProbePreOffsetIsolation(t *testing.T) {
	const needle = "probe-0123456789abcdef"
	events := []recycleWireEvent{
		recycleTestMsg(t, recycleTestSID, needle),
		recycleTestMsg(t, recycleTestSID, "later"),
	}
	if ev := recycleProbeSince(events, 1, recycleTestSID, needle); ev.matched {
		t.Fatalf("pre-offset match leaked: %s", ev)
	}
	// A needle straddling the offset must not match either.
	split := []recycleWireEvent{
		recycleTestMsg(t, recycleTestSID, needle[:10]),
		recycleTestMsg(t, recycleTestSID, needle[10:]),
	}
	if ev := recycleProbeSince(split, 1, recycleTestSID, needle); ev.matched {
		t.Fatalf("straddling offset matched: %s", ev)
	}
	// Out-of-range offsets are safe; negative clamps to zero.
	if ev := recycleProbeSince(events, 99, recycleTestSID, needle); ev.matched {
		t.Fatal("offset past end matched")
	}
	if ev := recycleProbeSince(events, -5, recycleTestSID, needle); !ev.matched {
		t.Fatal("negative offset must clamp to zero")
	}
}

func TestAgyWorkerRecycleDiagnosticFrameTailLimitAndCanaries(t *testing.T) {
	const canary = "CANARY-SECRET-9f3a"
	base := time.Now()
	needle := "probe-0123456789abcdef"
	raw := []string{
		fmt.Sprintf(`{"jsonrpc":"2.0","id":"%s","result":{"stopReason":"%s"}}`, canary+"-rid", canary+"-stop"),
		fmt.Sprintf(`{"jsonrpc":"2.0","id":"%s","error":{"code":-32000,"message":"%s"}}`, canary+"-rid2", canary+"-msg"),
		fmt.Sprintf(`{"jsonrpc":"2.0","method":"%s","params":{"sessionId":"%s"}}`, canary+"-method", canary+"-sid"),
		fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"%s","content":{"type":"%s","text":"%s"}}}}`,
			canary+"-sid", canary+"-upd", canary+"-ctype", canary+"-text "+needle[:8]),
		fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/new","params":{"sessionId":"%s","mcpServers":[{"name":"%s","url":"http://%s.invalid/?token=%s"}]}}`,
			recycleTestSID, canary+"-server", canary+"-host", canary+"-token"),
		fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"tool_call","title":"%s","name":"%s","rawInput":{"ServerName":"%s","ToolName":"%s","Arguments":{"k":"%s"}}}}}`,
			recycleTestSID, canary+"-title", canary+"-name", canary+"-srv", canary+"-tool", canary+"-arg"),
	}
	var events []recycleWireEvent
	for _, l := range raw {
		ev, ok := parseRecycleWireEvent([]byte(l))
		if !ok {
			t.Fatalf("not parsed: %s", l)
		}
		ev.at = base.Add(5 * time.Millisecond)
		events = append(events, ev)
	}

	lines := recycleFormatFrameTail("in", events, base, recycleTestSID, []string{needle}, 100)
	if len(lines) != len(events) {
		t.Fatalf("got %d lines, want %d", len(lines), len(events))
	}
	for _, l := range lines {
		if strings.Contains(l, "CANARY") || strings.Contains(l, recycleTestSID) || strings.Contains(l, "invalid") {
			t.Fatalf("diagnostic line leaked untrusted text: %q", l)
		}
	}
	if !strings.Contains(lines[0], "stop=other") || !strings.Contains(lines[1], "code=-32000") {
		t.Fatalf("reply shapes: %q / %q", lines[0], lines[1])
	}
	if !strings.Contains(lines[2], "kind=other") || !strings.Contains(lines[2], "sess=other") {
		t.Fatalf("hostile method/session: %q", lines[2])
	}
	if !strings.Contains(lines[3], "upd=other") || !strings.Contains(lines[3], "ctype=other") || !strings.Contains(lines[3], "len=") {
		t.Fatalf("hostile update: %q", lines[3])
	}

	// Limit keeps the trailing frames with indices relative to the slice.
	tail := recycleFormatFrameTail("in", events, base, recycleTestSID, nil, 2)
	if len(tail) != 2 || !strings.HasPrefix(tail[0], "in[4]") || !strings.HasPrefix(tail[1], "in[5]") {
		t.Fatalf("tail limit: %q", tail)
	}
	if got := recycleFormatFrameTail("out", nil, base, "", nil, 3); len(got) != 0 {
		t.Fatalf("empty events: %q", got)
	}
}

func TestAgyWorkerRecycleDiagnosticStderrTailLimitAndCanaries(t *testing.T) {
	const canary = "CANARY-SECRET-9f3a"
	var b strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "line %d password=%s-%d\n\n", i, canary, i)
	}
	b.WriteString("acpshard: fatal Authorization: Bearer " + canary + "-bearer ERROR session_key=" + canary + "-key\n")

	lines, total := recycleFormatDiagTail(b.String(), 3)
	if total != 11 || len(lines) != 3 {
		t.Fatalf("total=%d shown=%d, want 11/3", total, len(lines))
	}
	for _, l := range lines {
		if strings.Contains(l, "CANARY") || strings.Contains(l, "Bearer") || strings.Contains(l, "password") || strings.Contains(l, "session_key") {
			t.Fatalf("stderr tail leaked text: %q", l)
		}
	}
	last := lines[2]
	if !strings.HasPrefix(last, "diag[-1] src=note ") || !strings.Contains(last, "fatal") || !strings.Contains(last, "error") {
		t.Fatalf("last line classification: %q", last)
	}
	if got, n := recycleFormatDiagTail("", 5); len(got) != 0 || n != 0 {
		t.Fatalf("empty diag: %q %d", got, n)
	}
}

func TestAgyWorkerRecycleDiagnosticStageClockCap(t *testing.T) {
	c := newRecycleStageClock()
	over := 8
	for i := 0; i < recycleDiagStageCap+over; i++ {
		c.mark(fmt.Sprintf("s%d", i))
	}
	if len(c.stages) != recycleDiagStageCap || c.dropped != over {
		t.Fatalf("stages=%d dropped=%d, want %d/%d", len(c.stages), c.dropped, recycleDiagStageCap, over)
	}
	line := c.line()
	if !strings.Contains(line, fmt.Sprintf("dropped=%d", over)) || !strings.Contains(line, "now=+") || !strings.Contains(line, "s0=+") {
		t.Fatalf("line: %q", line)
	}
	if strings.Contains(line, fmt.Sprintf("s%d=", recycleDiagStageCap)) {
		t.Fatalf("dropped stage rendered: %q", line)
	}
}

func TestAgyWorkerRecycleDiagnosticAliasErrorCanaries(t *testing.T) {
	const canary = "CANARY-SECRET-7c1e"
	const alias = "wsalias"
	hostile := func(ev recycleWireEvent) recycleWireEvent {
		ev.sessionID, ev.method = recycleTestSID, canary+"-method"
		return ev
	}
	physical := []recycleWireEvent{
		hostile(recycleWireEvent{serverNames: []string{canary + "-srv"}}),
		hostile(recycleWireEvent{mcpCalls: []recycleMCPCallRef{{serverName: canary + "-srv2", toolName: canary + "-tool"}}}),
		hostile(recycleWireEvent{toolNames: []string{canary + "-name"}}),
		hostile(recycleWireEvent{toolNames: []string{"mcp_" + canary + "-name"}}),
		hostile(recycleWireEvent{mcpCalls: []recycleMCPCallRef{{serverName: alias, toolName: "mcp_" + alias + "_" + canary + "_deadbeef_x"}}}),
	}
	var errs []error
	for i := range physical {
		errs = append(errs, recycleInboundAliasErr(physical[i:i+1], recycleTestSID, alias))
		errs = append(errs, recycleCanonicalErr(physical[i:i+1], alias))
	}
	errs = append(errs, recycleCanonicalErr([]recycleWireEvent{hostile(recycleWireEvent{toolNames: []string{"mcp_" + alias + "_" + canary}})}, alias))
	for i, err := range errs {
		if err == nil {
			t.Fatalf("case %d: expected an alias error", i)
		}
		if strings.Contains(err.Error(), canary) {
			t.Fatalf("case %d: alias error leaked untrusted text: %q", i, err)
		}
		if !strings.Contains(err.Error(), "method=other") && !strings.Contains(err.Error(), "child observed") && !strings.Contains(err.Error(), "no physical") && !strings.Contains(err.Error(), "no canonical") {
			t.Fatalf("case %d: alias error lost its method class: %q", i, err)
		}
	}
	if got := recycleErrClass(fmt.Errorf("auth failed %s", canary)); strings.Contains(got, canary) {
		t.Fatalf("error class leaked: %q", got)
	}
	if got := recycleFormatInts(make([]int, 100)); !strings.HasPrefix(got, "n=100 ") || strings.Count(got, " 0")+strings.Count(got, "[0") != recycleDiagIntCap {
		t.Fatalf("int tail not capped: %q", got)
	}
}

func TestAgyWorkerRecycleDiagnosticProbeLinesPerTurn(t *testing.T) {
	ev1 := recycleTestUpdate(t, recycleTestSID, "agent_message_chunk", "text", "val-one-0123456789")
	ev2 := recycleTestUpdate(t, recycleTestSID, "agent_message_chunk", "text", "val-two-0123456789")
	f := &recycleFixture{sid: recycleTestSID, probes: []string{"val-one-0123456789", "val-two-0123456789"}}
	in := []recycleWireEvent{ev1}
	lines := f.probeLines(in)
	if len(lines) != 2 || !strings.Contains(lines[0], "matched=true") || !strings.Contains(lines[1], "turn not started") {
		t.Fatalf("before Deliver: %q", lines)
	}
	f.turn2In, f.turn2Set = 1, true
	in = append(in, ev2)
	lines = f.probeLines(in)
	if len(lines) != 2 || !strings.Contains(lines[0], "matched=true") || !strings.Contains(lines[1], "matched=true") {
		t.Fatalf("after Deliver: %q", lines)
	}
	f.probes[0] = "val-two-0123456789"
	if lines = f.probeLines(in); !strings.Contains(lines[0], "matched=false") {
		t.Fatalf("turn 1 window must exclude turn 2 text: %q", lines)
	}
}

// recycleAliasWire parses one tool_call session/update frame the way the
// observer does; name/title and the args/rawInput blobs are optional.
func recycleAliasWire(t *testing.T, name, title, args, rawInput string) recycleWireEvent {
	t.Helper()
	upd := map[string]any{"sessionUpdate": "tool_call"}
	if name != "" {
		upd["name"] = name
	}
	if title != "" {
		upd["title"] = title
	}
	if args != "" {
		upd["args"] = json.RawMessage(args)
	}
	if rawInput != "" {
		upd["rawInput"] = json.RawMessage(rawInput)
	}
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "method": "session/update",
		"params": map[string]any{"sessionId": recycleTestSID, "update": upd},
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := parseRecycleWireEvent(line)
	if !ok {
		t.Fatalf("frame not parsed: %s", line)
	}
	return ev
}

func recycleAliasBlob(server, tool string) string {
	return fmt.Sprintf(`{"ServerName":%q,"ToolName":%q}`, server, tool)
}

func TestAgyWorkerRecycleAliasPhysicalInbound(t *testing.T) {
	const alias = "ws_fda85415"
	const dbl = "mcp_ws_fda85415_fda85415_fs_write" // 33 bytes
	if len(dbl) != 33 {
		t.Fatalf("fixture length %d", len(dbl))
	}
	good := []string{"mcp_ws_fda85415_fs_write", "mcp_ws_fda85415_fs.write"}
	bad := []string{
		dbl, "mcp_ws_fda85415_fda85415_fs.write", // true double hash, both delimiters
		"mcp_ws_fda85415_fs_write_deadbeef", "mcp_ws_fda85415_fs.write_deadbeef", // trailing hash
		"mcp_ws_deadbeef_fs_write", "mcp_ws_deadbeef_fs.write", // wrong alias
		"mcp_other_fs_write", "mcp_ws_fs_write_deadbeef", "mcp_ws_fs.write_deadbeef", // foreign prefix
	}
	type tc struct {
		name   string
		events []recycleWireEvent
		ok     bool
	}
	var cases []tc
	for _, g := range good {
		cases = append(cases,
			tc{"name only " + g, []recycleWireEvent{recycleAliasWire(t, g, "", "", "")}, true},
			tc{"title only " + g, []recycleWireEvent{recycleAliasWire(t, "", g, "", "")}, true},
			tc{"name+title " + g, []recycleWireEvent{recycleAliasWire(t, g, g, "", "")}, true},
		)
	}
	for _, b := range bad {
		g := good[0]
		cases = append(cases,
			tc{"bad name " + b, []recycleWireEvent{recycleAliasWire(t, b, "", "", "")}, false},
			tc{"bad title " + b, []recycleWireEvent{recycleAliasWire(t, "", b, "", "")}, false},
			tc{"good name bad title same event " + b, []recycleWireEvent{recycleAliasWire(t, g, b, "", "")}, false},
			tc{"bad name good title same event " + b, []recycleWireEvent{recycleAliasWire(t, b, g, "", "")}, false},
			tc{"good then bad separate " + b, []recycleWireEvent{recycleAliasWire(t, g, "", "", ""), recycleAliasWire(t, "", b, "", "")}, false},
			tc{"bad then good separate " + b, []recycleWireEvent{recycleAliasWire(t, b, "", "", ""), recycleAliasWire(t, "", g, "", "")}, false},
		)
	}
	for _, tool := range []string{"fs.write", "fs_write"} {
		cases = append(cases,
			tc{"args exact " + tool, []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, tool), "")}, true},
			tc{"rawInput exact " + tool, []recycleWireEvent{recycleAliasWire(t, "", "", "", recycleAliasBlob(alias, tool))}, true},
			tc{"args wrong server " + tool, []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob("ws_deadbeef", tool), "")}, false},
			tc{"rawInput wrong server " + tool, []recycleWireEvent{recycleAliasWire(t, "", "", "", recycleAliasBlob("ws", tool))}, false},
			tc{"args trailing hash " + tool, []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, tool+"_deadbeef"), "")}, false},
			tc{"args exact + rawInput wrong", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, tool), recycleAliasBlob("ws_deadbeef", tool))}, false},
			tc{"args exact then bad event", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, tool), ""), recycleAliasWire(t, "", "", "", recycleAliasBlob(alias, tool+"_deadbeef"))}, false},
			tc{"blob exact + bad name", []recycleWireEvent{recycleAliasWire(t, dbl, "", recycleAliasBlob(alias, tool), "")}, false},
		)
	}
	cases = append(cases,
		tc{"blob double hash tool", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, "mcp_ws_fda85415_fda85415_fs_write"), "")}, false},
		tc{"nothing observed", nil, false},
	)
	for _, c := range cases {
		err := recycleInboundAliasErr(c.events, recycleTestSID, alias)
		if c.ok && err != nil {
			t.Errorf("%s: want pass, got %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: want error, got pass", c.name)
		}
	}
}

func TestAgyWorkerRecycleAliasChildCanonical(t *testing.T) {
	const alias = "ws_fda85415"
	type tc struct {
		name   string
		events []recycleWireEvent
		ok     bool
	}
	cases := []tc{
		{"canonical fs_write", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fs_write", "", "", "")}, true},
		{"canonical fs.write title", []recycleWireEvent{recycleAliasWire(t, "", "mcp_ws_fs.write", "", "")}, true},
		{"canonical blob", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob("ws", "fs.write"), "")}, true},
		{"canonical blob rawInput", []recycleWireEvent{recycleAliasWire(t, "", "", "", recycleAliasBlob("ws", "fs_write"))}, true},
		{"leaked alias fs_write", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fda85415_fs_write", "", "", "")}, false},
		{"leaked alias fs.write title", []recycleWireEvent{recycleAliasWire(t, "", "mcp_ws_fda85415_fs.write", "", "")}, false},
		{"leaked alias beside canonical", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fs_write", "mcp_ws_fda85415_fs_write", "", "")}, false},
		{"leaked alias separate event", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fs_write", "", "", ""), recycleAliasWire(t, "mcp_ws_fda85415_fs.write", "", "", "")}, false},
		{"extra hash after prefix", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_deadbeef_fs_write", "", "", "")}, false},
		{"trailing hash", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fs_write_deadbeef", "", "", "")}, false},
		{"double hash", []recycleWireEvent{recycleAliasWire(t, "mcp_ws_fda85415_fda85415_fs_write", "", "", "")}, false},
		{"foreign prefix", []recycleWireEvent{recycleAliasWire(t, "mcp_other_fs_write", "", "", "")}, false},
		{"physical server blob", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob(alias, "fs.write"), "")}, false},
		{"canonical blob + wrong server", []recycleWireEvent{recycleAliasWire(t, "", "", recycleAliasBlob("ws", "fs.write"), recycleAliasBlob(alias, "fs.write"))}, false},
		{"nothing observed", nil, false},
	}
	for _, c := range cases {
		err := recycleCanonicalErr(c.events, alias)
		if c.ok && err != nil {
			t.Errorf("%s: want pass, got %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: want error, got pass", c.name)
		}
	}
}

// recycleAliasFrame parses one ACP frame carrying an optional
// params.toolCall and/or params.update tool object. A non-update method
// gets a JSON-RPC id like a request; options mirror the permission shape
// of internal/wsagent/testdata/agy-1.5.10-hosted-lead.jsonl:175.
func recycleAliasFrame(t *testing.T, method string, toolCall, update map[string]any) recycleWireEvent {
	t.Helper()
	params := map[string]any{"sessionId": recycleTestSID}
	if toolCall != nil {
		params["toolCall"] = toolCall
	}
	if update != nil {
		params["update"] = update
	}
	frame := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if method != "session/update" {
		frame["id"] = "mux-p-1"
		params["options"] = []any{
			map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
			map[string]any{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
		}
	}
	line, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := parseRecycleWireEvent(line)
	if !ok {
		t.Fatalf("frame not parsed: %s", line)
	}
	return ev
}

// recycleAliasTool is a tool object in the agy 1.5.10 shape
// (agy-1.5.10-hosted-lead.jsonl:174-189); an empty name/title is
// omitted, blob (JSON) fills args and rawInput.
func recycleAliasTool(kind, name, title, blob string) map[string]any {
	obj := map[string]any{"sessionUpdate": kind, "toolCallId": "call-fs-write", "status": "pending", "kind": "other"}
	if name != "" {
		obj["name"] = name
	}
	if title != "" {
		obj["title"] = title
	}
	if blob != "" {
		obj["args"] = json.RawMessage(blob)
		obj["rawInput"] = json.RawMessage(blob)
	}
	return obj
}

const (
	recycleTestAlias = "ws_fda85415"
	recycleTestPerm  = "session/request_permission"
	recycleTestUpd   = "session/update"
)

func recyclePermFrame(t *testing.T, name, title, blob string) recycleWireEvent {
	t.Helper()
	return recycleAliasFrame(t, recycleTestPerm, recycleAliasTool("tool_call", name, title, blob), nil)
}

func recycleUpdFrame(t *testing.T, kind, name, title, blob string) recycleWireEvent {
	t.Helper()
	return recycleAliasFrame(t, recycleTestUpd, nil, recycleAliasTool(kind, name, title, blob))
}

// recycleBadDisplays are display titles that are never tolerated: a
// foreign or suffixed tool, a hash in any position, a near miss, the
// canonical server (no aliased frame displays it) or another tool.
func recycleBadDisplays(alias string) []string {
	p := "mcp_" + alias + "_"
	return []string{
		"Run mcp_ws_deadbeef_fs.write", "Run mcp_ws_deadbeef_fs_write", // foreign alias (no exact alias)
		"Run mcp_other_fs.write", "Run mcp_ws_fs.write", "Run mcp_ws_fs_write", // foreign / canonical server
		"Run " + p + "fda85415_fs.write", "Run mcp_ws_fda85415_fda85415_fs_write", "Run mcp_ws_deadbeef_deadbeef_fs.write", // double hash
		"Run " + p + "fs.write_deadbeef", "Run mcp_ws_fs.write_deadbeef", "Run fs.write_deadbeef", // trailing hash
		"Run " + p + "fs.read", "Run " + p + "git.status", "Run " + p + "fs.writer", // wrong tool
		"Run  " + p + "fs.write", "run " + p + "fs.write", "Run " + p + "fs.write ", "Run " + p + "fs-write", // near miss
		"Run " + alias, "Running " + p + "fs.write", "MCP Tool " + p + "fs.write",
	}
}

// TestAgyWorkerRecycleAliasPermissionCanonical pins the documented mux
// contract on the child side (internal/wsagent/agy_router.go:53-59, and
// internal/acpshard/router.go rewriteToolInputs: permissions keep names,
// updates rewrite only the first nonempty name/title, a paired title is
// display text). Tolerated, never canonical evidence: a
// session/request_permission params.toolCall name/title exactly
// mcp_<alias>_fs.write or the sanitized mcp_<alias>_fs_write (the
// spelling agy_router.go:50-52 proves for wrapper ToolNames), its display
// title "Run <that exact name>", and an update's display title
// "Run mcp_<alias>_<tool>" paired with the canonical mcp_ws_<tool> name
// of the same tool and delimiter.
func TestAgyWorkerRecycleAliasPermissionCanonical(t *testing.T) {
	const alias = recycleTestAlias
	p, ps := "mcp_"+alias+"_fs.write", "mcp_"+alias+"_fs_write"
	canonBlob := recycleAliasBlob("ws", "fs.write")
	perm := func(name, title, blob string) recycleWireEvent { return recyclePermFrame(t, name, title, blob) }
	upd := func(kind, name, title, blob string) recycleWireEvent {
		return recycleUpdFrame(t, kind, name, title, blob)
	}
	// Good canonical update evidence; the paired display title shapes
	// are what the router leaves when agy sends both name and title.
	goodUpdates := map[string]recycleWireEvent{
		"update name":                 upd("tool_call", "mcp_ws_fs.write", "", ""),
		"update title":                upd("tool_call_update", "", "mcp_ws_fs_write", ""),
		"update canonical blob":       upd("tool_call", "", "", canonBlob),
		"update name + display":       upd("tool_call", "mcp_ws_fs.write", "Run "+p, canonBlob),
		"update sanitized + display":  upd("tool_call_update", "mcp_ws_fs_write", "Run "+ps, ""),
		"update name + canon display": upd("tool_call", "mcp_ws_fs.write", "mcp_ws_fs.write", ""),
	}
	accepted := map[string]recycleWireEvent{
		"name":                   perm(p, "", ""),
		"sanitized name":         perm(ps, "", ""),
		"title":                  perm("", p, ""),
		"sanitized title":        perm("", ps, ""),
		"name + display":         perm(p, "Run "+p, canonBlob),
		"sanitized + display":    perm(ps, "Run "+ps, recycleAliasBlob("ws", "fs_write")),
		"name + same title":      perm(p, p, ""),
		"display, wrapper input": perm(p, "Run "+p, recycleAliasBlob("ws", "fs.write")),
	}
	type tc struct {
		name   string
		events []recycleWireEvent
		ok     bool
	}
	var cases []tc
	for gname, good := range goodUpdates {
		cases = append(cases, tc{"alone " + gname, []recycleWireEvent{good}, true})
		for aname, a := range accepted {
			cases = append(cases,
				tc{"permission " + aname + " before " + gname, []recycleWireEvent{a, good}, true},
				tc{"permission " + aname + " after " + gname, []recycleWireEvent{good, a}, true},
			)
		}
	}
	// A tolerated name or display title is never canonical evidence.
	for _, aname := range []string{"name", "sanitized name", "title", "sanitized title", "name + same title"} {
		cases = append(cases, tc{"permission " + aname + " without canonical evidence", []recycleWireEvent{accepted[aname]}, false})
	}
	cases = append(cases, tc{"permission display without canonical evidence", []recycleWireEvent{perm(p, "Run "+p, "")}, false})

	badNames := []string{
		"mcp_ws_deadbeef_fs.write", "mcp_ws_deadbeef_fs_write", "mcp_other_fs.write", "mcp_ws_fda85415x_fs.write", // foreign
		"mcp_" + alias + "_fda85415_fs.write", "mcp_ws_fda85415_fda85415_fs_write", "mcp_ws_deadbeef_deadbeef_fs.write", // double hash
		"mcp_" + alias + "_fs.write_deadbeef", "mcp_" + alias + "_fs_write_deadbeef", // trailing hash
		"mcp_" + alias + "_fs.writer", "mcp_" + alias + "__fs.write", "mcp_" + alias + "fs.write", "xmcp_" + alias + "_fs.write", // near miss
		"MCP_" + alias + "_fs.write", "mcp_" + alias + "_fs.write ", "mcp_" + alias + "_fs-write", alias, "mcp_" + alias + "_",
		"mcp_" + alias + "_git.status", "mcp_" + alias + "_fs.read", // alias, wrong tool
		"Run " + p, "Run " + ps, // a display text as the name itself
	}
	badDisplays := recycleBadDisplays(alias)
	for gname, good := range goodUpdates {
		with := " with " + gname
		for _, b := range badNames {
			cases = append(cases,
				tc{"permission name " + b + with, []recycleWireEvent{perm(b, "", canonBlob), good}, false},
				tc{"permission title " + b + with, []recycleWireEvent{perm("", b, canonBlob), good}, false},
				tc{"bad name " + b + ", exact title" + with, []recycleWireEvent{perm(b, ps, canonBlob), good}, false},
				tc{"bad name " + b + ", its display" + with, []recycleWireEvent{perm(b, "Run "+b, canonBlob), good}, false},
				tc{"update name " + b + with, []recycleWireEvent{good, upd("tool_call", b, "", "")}, false},
				tc{"update title " + b + with, []recycleWireEvent{good, upd("tool_call_update", "", b, "")}, false},
			)
			if b != "Run "+p { // Run <p> beside name p is the accepted display pairing
				cases = append(cases, tc{"exact name, bad title " + b + with, []recycleWireEvent{perm(p, b, canonBlob), good}, false})
			}
		}
		for _, d := range badDisplays {
			cases = append(cases,
				tc{"permission display " + d + with, []recycleWireEvent{perm(p, d, canonBlob), good}, false},
				tc{"permission sanitized display " + d + with, []recycleWireEvent{perm(ps, d, canonBlob), good}, false},
				tc{"update display " + d + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs.write", d, "")}, false},
				tc{"update sanitized display " + d + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs_write", d, "")}, false},
			)
		}
		cases = append(cases,
			// Unpaired or mismatched display titles.
			tc{"permission display title only" + with, []recycleWireEvent{perm("", "Run "+p, canonBlob), good}, false},
			tc{"permission display wrong delimiter" + with, []recycleWireEvent{perm(p, "Run "+ps, canonBlob), good}, false},
			tc{"permission sanitized display wrong delimiter" + with, []recycleWireEvent{perm(ps, "Run "+p, canonBlob), good}, false},
			tc{"permission display canonical name" + with, []recycleWireEvent{perm("mcp_ws_fs.write", "Run "+p, canonBlob), good}, false},
			tc{"permission exact name, other exact title" + with, []recycleWireEvent{perm(p, ps, canonBlob), good}, false},
			tc{"update display title only" + with, []recycleWireEvent{good, upd("tool_call", "", "Run "+p, "")}, false},
			tc{"update display wrong delimiter" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs.write", "Run "+ps, "")}, false},
			tc{"update sanitized display wrong delimiter" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs_write", "Run "+p, "")}, false},
			tc{"update display mismatched tool" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs.read", "Run "+p, "")}, false},
			tc{"update display other tool pair" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_git.status", "Run mcp_"+alias+"_git.status", "")}, false},
			tc{"update display beside alias name" + with, []recycleWireEvent{good, upd("tool_call", p, "Run "+p, "")}, false},
			tc{"update canonical name, bare alias title" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs.write", p, "")}, false},
			tc{"update canonical name, bare sanitized alias title" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs_write", ps, "")}, false},
			// Non-permission sources of the exact permission spelling.
			tc{"update toolCall param alias leak" + with, []recycleWireEvent{good, recycleAliasFrame(t, recycleTestUpd, recycleAliasTool("tool_call", p, "Run "+p, ""), nil)}, false},
			tc{"other request alias leak" + with, []recycleWireEvent{good, recycleAliasFrame(t, "session/request_permissions", recycleAliasTool("tool_call", p, "", ""), nil)}, false},
			tc{"fs request alias leak" + with, []recycleWireEvent{good, recycleAliasFrame(t, "fs/write_text_file", recycleAliasTool("tool_call", p, "", ""), nil)}, false},
			tc{"hand-built permission without source" + with, []recycleWireEvent{good, {method: recycleTestPerm, sessionID: recycleTestSID, toolNames: []string{p}}}, false},
			// Mixed params: the exemption covers params.toolCall only.
			tc{"permission params.update alias" + with, []recycleWireEvent{good, recycleAliasFrame(t, recycleTestPerm, nil, recycleAliasTool("tool_call", p, "", ""))}, false},
			tc{"permission params.update display only" + with, []recycleWireEvent{good, recycleAliasFrame(t, recycleTestPerm, nil, recycleAliasTool("tool_call", "", "Run "+p, ""))}, false},
			tc{"permission mixed toolCall+update alias" + with, []recycleWireEvent{good, recycleAliasFrame(t, recycleTestPerm, recycleAliasTool("tool_call", p, "", ""), recycleAliasTool("tool_call", p, "", ""))}, false},
			tc{"permission mixed canonical toolCall + update alias title" + with, []recycleWireEvent{good, recycleAliasFrame(t, recycleTestPerm, recycleAliasTool("tool_call", "mcp_ws_fs.write", "", ""), recycleAliasTool("tool_call", "", p, ""))}, false},
			// Leaked blobs: the physical alias in ServerName or ToolName,
			// even when paired canonical evidence is present.
			tc{"permission blob alias server" + with, []recycleWireEvent{good, perm(p, "", recycleAliasBlob(alias, "fs.write"))}, false},
			tc{"permission blob alias tool" + with, []recycleWireEvent{good, perm(p, "", recycleAliasBlob("ws", p))}, false},
			tc{"update blob alias server" + with, []recycleWireEvent{good, upd("tool_call", "mcp_ws_fs.write", "", recycleAliasBlob(alias, "fs.write"))}, false},
			tc{"update blob alias tool" + with, []recycleWireEvent{good, upd("tool_call", "", "", recycleAliasBlob("ws", ps))}, false},
			tc{"update blob bare alias tool" + with, []recycleWireEvent{good, upd("tool_call", "", "", recycleAliasBlob("ws", alias))}, false},
			tc{"update blob trailing hash tool" + with, []recycleWireEvent{good, upd("tool_call", "", "", recycleAliasBlob("ws", "fs.write_deadbeef"))}, false},
			tc{"update blob display tool" + with, []recycleWireEvent{good, upd("tool_call", "", "", recycleAliasBlob("ws", "Run "+p))}, false},
		)
	}
	for _, c := range cases {
		err := recycleCanonicalErr(c.events, alias)
		if c.ok && err != nil {
			t.Errorf("%s: want pass, got %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: want error, got pass", c.name)
		}
	}
}

// TestAgyWorkerRecycleAliasPermissionPhysicalInbound covers display
// titles on the physical wire: "Run mcp_<alias>_<tool>" is tolerated
// only beside the exact matching physical name in the same object, and
// never supplies alias evidence; every other display shape fails.
func TestAgyWorkerRecycleAliasPermissionPhysicalInbound(t *testing.T) {
	const alias = recycleTestAlias
	p, ps := "mcp_"+alias+"_fs.write", "mcp_"+alias+"_fs_write"
	physBlob := recycleAliasBlob(alias, "fs.write")
	perm := func(name, title string) recycleWireEvent { return recyclePermFrame(t, name, title, physBlob) }
	upd := func(name, title string) recycleWireEvent { return recycleUpdFrame(t, "tool_call", name, title, "") }
	good := upd(p, "")
	type tc struct {
		name   string
		events []recycleWireEvent
		ok     bool
	}
	cases := []tc{
		{"permission name + display", []recycleWireEvent{perm(p, "Run "+p)}, true},
		{"permission sanitized + display", []recycleWireEvent{perm(ps, "Run "+ps)}, true},
		{"update name + display", []recycleWireEvent{upd(p, "Run "+p)}, true},
		{"update sanitized + display", []recycleWireEvent{upd(ps, "Run "+ps)}, true},
		{"display only, no evidence", []recycleWireEvent{upd("", "Run "+p)}, false},
		{"display title only beside evidence", []recycleWireEvent{good, upd("", "Run "+p)}, false},
		{"display wrong delimiter", []recycleWireEvent{good, upd(p, "Run "+ps)}, false},
		{"sanitized display wrong delimiter", []recycleWireEvent{good, perm(ps, "Run "+p)}, false},
		{"display with bare name", []recycleWireEvent{good, upd("fs.write", "Run "+p)}, false},
	}
	for _, d := range recycleBadDisplays(alias) {
		if strings.HasPrefix(d, "Run mcp_") || strings.HasPrefix(d, "Run fs.") {
			cases = append(cases,
				tc{"bad display " + d, []recycleWireEvent{good, upd(p, d)}, false},
				tc{"bad permission display " + d, []recycleWireEvent{good, perm(p, d)}, false},
			)
		}
	}
	for _, b := range []string{"mcp_ws_deadbeef_fs.write", "mcp_" + alias + "_deadbeef_fs.write", "mcp_" + alias + "_fs.write_deadbeef"} {
		cases = append(cases, tc{"physical permission " + b, []recycleWireEvent{good, perm(b, "")}, false})
	}
	for _, c := range cases {
		err := recycleInboundAliasErr(c.events, recycleTestSID, alias)
		if c.ok && err != nil {
			t.Errorf("%s: want pass, got %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: want error, got pass", c.name)
		}
	}
}

// TestAgyWorkerRecycleAliasEvidenceSource pins (7984) #2: canonical
// child-side evidence comes only from a session/update's params.update
// (a canonical mcp_ws_ name, title fallback, or paired {ws, fs.write}
// blob). A permission frame, even one carrying a canonical name or a
// paired canonical blob, and any wrapped or mixed source never set it.
func TestAgyWorkerRecycleAliasEvidenceSource(t *testing.T) {
	const alias = recycleTestAlias
	p, ps := "mcp_"+alias+"_fs.write", "mcp_"+alias+"_fs_write"
	canonBlob := recycleAliasBlob("ws", "fs.write")
	sanBlob := recycleAliasBlob("ws", "fs_write")
	perm := func(name, title, blob string) recycleWireEvent { return recyclePermFrame(t, name, title, blob) }
	tool := recycleAliasTool
	frame := func(method string, toolCall, update map[string]any) recycleWireEvent {
		return recycleAliasFrame(t, method, toolCall, update)
	}
	permOnly := map[string][]recycleWireEvent{
		"name + display + canonical blob":      {perm(p, "Run "+p, canonBlob)},
		"sanitized + display + sanitized blob": {perm(ps, "Run "+ps, sanBlob)},
		"name + canonical blob":                {perm(p, "", canonBlob)},
		"title + canonical blob":               {perm("", p, canonBlob)},
		"canonical name":                       {perm("mcp_ws_fs.write", "", "")},
		"canonical sanitized title":            {perm("", "mcp_ws_fs_write", "")},
		"canonical name + canonical blob":      {perm("mcp_ws_fs.write", "", canonBlob)},
		"blob only":                            {perm("", "", canonBlob)},
		"two permissions":                      {perm(p, "Run "+p, canonBlob), perm("mcp_ws_fs_write", "", sanBlob)},
		// Wrapped or mixed sources.
		"permission params.update canonical name":    {frame(recycleTestPerm, nil, tool("tool_call", "mcp_ws_fs.write", "", ""))},
		"permission params.update canonical blob":    {frame(recycleTestPerm, nil, tool("tool_call", "", "", canonBlob))},
		"permission mixed toolCall+update canonical": {frame(recycleTestPerm, tool("tool_call", p, "", canonBlob), tool("tool_call", "mcp_ws_fs.write", "", canonBlob))},
		"update params.toolCall canonical name":      {frame(recycleTestUpd, tool("tool_call", "mcp_ws_fs.write", "", ""), nil)},
		"update params.toolCall canonical blob":      {frame(recycleTestUpd, tool("tool_call", "", "", canonBlob), nil)},
		"other method params.update canonical":       {frame("session/prompt", nil, tool("tool_call", "mcp_ws_fs.write", "", canonBlob))},
		"hand-built canonical without source":        {{method: recycleTestUpd, toolNames: []string{"mcp_ws_fs.write"}, mcpCalls: []recycleMCPCallRef{{serverName: "ws", toolName: "fs.write"}}}},
		"non-scenario update tool":                   {recycleUpdFrame(t, "tool_call", "mcp_ws_fs.read", "", recycleAliasBlob("ws", "fs.read"))},
		// Display text never counts: only the active name (or a
		// no-name title fallback) is the tool (router first nonempty).
		"update inactive paired title":           {recycleUpdFrame(t, "tool_call", "mcp_ws_fs.read", "mcp_ws_fs.write", "")},
		"update inactive paired sanitized title": {recycleUpdFrame(t, "tool_call_update", "mcp_ws_fs.read", "mcp_ws_fs_write", "")},
	}
	for name, events := range permOnly {
		if err := recycleCanonicalErr(events, alias); err == nil {
			t.Errorf("%s: want no-evidence error, got pass", name)
		}
	}
	// The same permissions beside one session/update params.update
	// evidence shape pass.
	for ename, ev := range map[string]recycleWireEvent{
		"update name":           recycleUpdFrame(t, "tool_call", "mcp_ws_fs.write", "Run "+p, ""),
		"update title fallback": recycleUpdFrame(t, "tool_call_update", "", "mcp_ws_fs_write", ""),
		"update paired blob":    recycleUpdFrame(t, "tool_call", "", "", canonBlob),
		"update sanitized blob": recycleUpdFrame(t, "tool_call_update", "", "", sanBlob),
	} {
		for _, pname := range []string{"name + display + canonical blob", "sanitized + display + sanitized blob", "canonical name + canonical blob"} {
			events := append(slices.Clone(permOnly[pname]), ev)
			if err := recycleCanonicalErr(events, alias); err != nil {
				t.Errorf("%s with %s: want pass, got %v", pname, ename, err)
			}
		}
	}
}

// TestAgyWorkerRecycleAliasActiveNamePhysical: on the physical wire a
// title beside a different name is display text and never alias
// evidence; only the active name or a no-name title fallback is.
func TestAgyWorkerRecycleAliasActiveNamePhysical(t *testing.T) {
	const alias = recycleTestAlias
	p, ps := "mcp_"+alias+"_fs.write", "mcp_"+alias+"_fs_write"
	other := "mcp_" + alias + "_fs.read"
	for name, events := range map[string][]recycleWireEvent{
		"update inactive paired title":           {recycleUpdFrame(t, "tool_call", other, p, "")},
		"update inactive paired sanitized title": {recycleUpdFrame(t, "tool_call_update", other, ps, "")},
		"permission inactive paired title":       {recyclePermFrame(t, other, p, "")},
	} {
		if err := recycleInboundAliasErr(events, recycleTestSID, alias); err == nil {
			t.Errorf("%s: want no-evidence error, got pass", name)
		}
	}
	for name, events := range map[string][]recycleWireEvent{
		"active name":          {recycleUpdFrame(t, "tool_call", p, "", "")},
		"no-name title":        {recycleUpdFrame(t, "tool_call_update", "", ps, "")},
		"inactive title, blob": {recycleUpdFrame(t, "tool_call", other, p, recycleAliasBlob(alias, "fs.write"))},
	} {
		if err := recycleInboundAliasErr(events, recycleTestSID, alias); err != nil {
			t.Errorf("%s: want pass, got %v", name, err)
		}
	}
}

// recycleDiagField returns the first space-separated key=value token's
// value in a diagnostic line ("" when absent).
func recycleDiagField(line, key string) string {
	for _, tok := range strings.Fields(line) {
		if v, ok := strings.CutPrefix(tok, key+"="); ok {
			return v
		}
	}
	return ""
}

func recycleDiagWant(t *testing.T, line string, kv ...string) {
	t.Helper()
	for i := 0; i+1 < len(kv); i += 2 {
		if got := recycleDiagField(line, kv[i]); got != kv[i+1] {
			t.Errorf("%s=%q, want %q in %q", kv[i], got, kv[i+1], line)
		}
	}
}

// TestAgyWorkerRecycleAliasDiagIdentityClasses pins the diagnostic
// classes: a foreign single hash stays foreign even though
// recycleHasExtraHash's mcp_ws_ fallback flags it.
func TestAgyWorkerRecycleAliasDiagIdentityClasses(t *testing.T) {
	const alias = recycleTestAlias
	if !recycleHasExtraHash("mcp_ws_deadbeef_fs.write", alias) {
		t.Fatal("checker premise changed: foreign single hash no longer flagged by recycleHasExtraHash")
	}
	for _, c := range []struct{ name, class string }{
		{"mcp_" + alias + "_fs.write", recycleIDExact},
		{"mcp_" + alias + "_fs_write", recycleIDExact},
		{"mcp_" + alias + "_agent.list", recycleIDExact},
		{"mcp_ws_fs.write", recycleIDCanonical},
		{"mcp_ws_fs_write", recycleIDCanonical},
		{"mcp_ws_deadbeef_fs.write", recycleIDForeign},
		{"mcp_ws_DEADBEEF_fs_write", recycleIDForeign},
		{"mcp_other_fs.write", recycleIDForeign},
		{"mcp_" + alias + "_deadbeef_fs.write", recycleIDExtra},
		{"mcp_" + alias + "_fda85415_fs_write", recycleIDExtra},
		{"mcp_ws_deadbeef_cafebabe_fs.write", recycleIDExtra},
		{"mcp_" + alias + "_fs.write_deadbeef", recycleIDExtra},
		{"mcp_ws_fs.write_deadbeef", recycleIDExtra},
		{"fs.write_deadbeef", recycleIDExtra},
		{"fs.write", ""},
		{"Write", ""},
	} {
		if got, _ := recycleNameIdentity(c.name, alias); got != c.class {
			t.Errorf("name %q class=%q, want %q", c.name, got, c.class)
		}
	}
	for _, c := range []struct{ server, tool, class string }{
		{alias, "fs.write", recycleIDExact},
		{alias, "", recycleIDExact},
		{"ws", "fs_write", recycleIDCanonical},
		{"ws_deadbeef", "fs.write", recycleIDForeign},
		{alias + "_deadbeef", "fs.write", recycleIDExtra},
		{alias, "fs.write_deadbeef", recycleIDExtra},
		{alias, "mcp_ws_deadbeef_cafebabe_fs.write", recycleIDExtra},
		{"", "mcp_ws_deadbeef_fs.write", recycleIDForeign},
	} {
		if got, _ := recycleBlobIdentity(c.server, c.tool, alias); got != c.class {
			t.Errorf("blob {%q,%q} class=%q, want %q", c.server, c.tool, got, c.class)
		}
	}
}

// TestAgyWorkerRecycleAliasDiagTurnEquality: identities are compared in
// memory, so same-length different extra hashes differ, identical exact
// names are equal, and absent evidence is never equal.
func TestAgyWorkerRecycleAliasDiagTurnEquality(t *testing.T) {
	const alias = recycleTestAlias
	upd := func(name string) recycleWireEvent { return recycleUpdFrame(t, "tool_call", name, "", "") }
	p := "mcp_" + alias + "_fs.write"

	lines := recycleAliasDiagLines("physical", []recycleWireEvent{upd(p), upd("mcp_" + alias + "_fs_write")}, 0, 1, true, recycleTestSID, alias, false)
	recycleDiagWant(t, lines[0], "turn", "1", "exact", "1", "evidence", "1", "missing", "false", "verdict", "pass")
	recycleDiagWant(t, lines[1], "turn", "2", "exact", "1", "evidence", "1", "verdict", "pass")
	recycleDiagWant(t, lines[2], "exact", "equal", "extra", "none", "foreign", "none", "all", "equal")

	x1, x2 := "mcp_"+alias+"_aaaaaaaa_fs.write", "mcp_"+alias+"_bbbbbbbb_fs.write"
	lines = recycleAliasDiagLines("physical", []recycleWireEvent{upd(x1), upd(x2)}, 0, 1, true, recycleTestSID, alias, false)
	for _, l := range lines[:2] {
		recycleDiagWant(t, l, "extra", "1", "exact", "0", "evidence", "0", "missing", "true", "verdict", "fail")
		if !strings.Contains(l, fmt.Sprintf("extra=name:%d]", len(x1))) {
			t.Errorf("extra length not shown: %q", l)
		}
	}
	recycleDiagWant(t, lines[2], "extra", "differ", "all", "differ")
	lines = recycleAliasDiagLines("physical", []recycleWireEvent{upd(x1), upd(x1)}, 0, 1, true, recycleTestSID, alias, false)
	recycleDiagWant(t, lines[2], "extra", "equal")

	// Turn 2 not started, started but empty, and nothing at all.
	lines = recycleAliasDiagLines("physical", []recycleWireEvent{upd(p)}, 0, 0, false, recycleTestSID, alias, false)
	recycleDiagWant(t, lines[1], "state", "not-started", "missing", "true")
	recycleDiagWant(t, lines[2], "exact", "t1-only", "all", "t1-only")
	lines = recycleAliasDiagLines("physical", []recycleWireEvent{upd(p)}, 0, 1, true, recycleTestSID, alias, false)
	recycleDiagWant(t, lines[1], "state", "measured", "frames", "0", "missing", "true", "verdict", "fail")
	recycleDiagWant(t, lines[2], "exact", "t1-only")
	lines = recycleAliasDiagLines("child", nil, 0, 0, true, recycleTestSID, alias, true)
	recycleDiagWant(t, lines[0], "missing", "true", "verdict", "fail")
	recycleDiagWant(t, lines[2], "exact", "none", "canonical", "none", "all", "none")
}

// TestAgyWorkerRecycleAliasDiagMixedAndIsolatedTurns: a good hit never
// masks a foreign or extra entry in the same turn, out-of-session frames
// are only counted, and discovery/turn-2 frames stay out of turn 1.
func TestAgyWorkerRecycleAliasDiagMixedAndIsolatedTurns(t *testing.T) {
	const alias = recycleTestAlias
	p := "mcp_" + alias + "_fs.write"
	other := recycleAliasFrame(t, recycleTestUpd, nil, recycleAliasTool("tool_call", "mcp_ws_deadbeef_fs.write", "", ""))
	other.sessionID = "sess-other"
	in := []recycleWireEvent{
		recycleUpdFrame(t, "tool_call", "mcp_ws_cafebabe_fs.write", "", ""), // discovery, before base
		recycleUpdFrame(t, "tool_call", p, "", recycleAliasBlob(alias, "fs.write")),
		recycleUpdFrame(t, "tool_call", "mcp_ws_deadbeef_fs.write", "", ""),
		other,
		recycleUpdFrame(t, "tool_call_update", p, "Run mcp_"+alias+"_deadbeef_fs.write", ""), // turn 2
	}
	lines := recycleAliasDiagLines("physical", in, 1, 4, true, recycleTestSID, alias, false)
	// The blob fills both args and rawInput: two blob entries.
	recycleDiagWant(t, lines[0], "frames", "2", "other_session", "1", "exact", "3", "foreign", "1", "extra", "0", "evidence", "3", "verdict", "fail")
	if !strings.Contains(lines[0], "foreign.name@update=1") || !strings.Contains(lines[0], "exact.blob@update=2") {
		t.Errorf("turn 1 breakdown: %q", lines[0])
	}
	recycleDiagWant(t, lines[1], "exact", "1", "extra", "1", "foreign", "0", "evidence", "1", "verdict", "fail")
	if !strings.Contains(lines[1], "extra.display@update=1") {
		t.Errorf("turn 2 extra must be attributed to the display title: %q", lines[1])
	}
	recycleDiagWant(t, lines[2], "exact", "equal", "foreign", "t1-only", "extra", "t2-only", "all", "differ")

	// An unknown session scopes nothing and gives no physical verdict.
	lines = recycleAliasDiagLines("physical", in, 1, 4, true, "", alias, false)
	recycleDiagWant(t, lines[0], "frames", "3", "other_session", "0", "foreign", "2", "verdict", "unknown-session")
}

// TestAgyWorkerRecycleAliasDiagChildPermissionVsUpdate: on the child
// wire a permission frame (names kept, names=false) is tolerated but
// never canonical evidence, even with a paired canonical blob; a
// permitted paired update display counts separately from its canonical
// name; a bare leaked update alias is exact and untolerated.
func TestAgyWorkerRecycleAliasDiagChildPermissionVsUpdate(t *testing.T) {
	const alias = recycleTestAlias
	p := "mcp_" + alias + "_fs.write"
	canonBlob := recycleAliasBlob("ws", "fs.write")
	permOnly := []recycleWireEvent{recyclePermFrame(t, p, "Run "+p, canonBlob)}
	l := recycleAliasDiagLines("child", permOnly, 0, 0, false, recycleTestSID, alias, true)[0]
	recycleDiagWant(t, l, "evidence", "0", "missing", "true", "verdict", "fail", "exact", "2", "canonical", "2")
	for _, want := range []string{"exact.name@perm=1", "exact.display@perm=1", "canonical.blob@perm=2", "permission-name=1", "permission-display=1"} {
		if !strings.Contains(l, want) {
			t.Errorf("permission-only child line lacks %s: %q", want, l)
		}
	}

	paired := append(slices.Clone(permOnly), recycleUpdFrame(t, "tool_call", "mcp_ws_fs.write", "Run "+p, canonBlob))
	l = recycleAliasDiagLines("child", paired, 0, 0, false, recycleTestSID, alias, true)[0]
	recycleDiagWant(t, l, "verdict", "pass", "missing", "false", "evidence", "3")
	for _, want := range []string{"canonical.name@update=1", "exact.display@update=1", "canonical.blob@update=2", "update-display=1", "permission-name=1"} {
		if !strings.Contains(l, want) {
			t.Errorf("paired update child line lacks %s: %q", want, l)
		}
	}

	leaked := append(slices.Clone(paired), recycleUpdFrame(t, "tool_call_update", p, "", ""), recycleUpdFrame(t, "tool_call_update", "", p, ""))
	l = recycleAliasDiagLines("child", leaked, 0, 0, false, recycleTestSID, alias, true)[0]
	recycleDiagWant(t, l, "verdict", "fail", "evidence", "3")
	for _, want := range []string{"exact.name@update=1", "exact.title@update=1", "update-display=1"} {
		if !strings.Contains(l, want) {
			t.Errorf("leaked update child line lacks %s: %q", want, l)
		}
	}
	if strings.Contains(l, "update-name") || strings.Contains(l, "permission-title=") {
		t.Errorf("bare leaked update must not be tolerated: %q", l)
	}
}

// TestAgyWorkerRecycleAliasDiagBoundedNoSecrets: hostile names, servers
// and sessions never reach the lines, which stay a fixed count and a
// bounded size however many distinct lengths are observed.
func TestAgyWorkerRecycleAliasDiagBoundedNoSecrets(t *testing.T) {
	const canary = "CANARY-SECRET-51d0"
	const alias = recycleTestAlias
	var in []recycleWireEvent
	for i := 0; i < 64; i++ {
		pad := strings.Repeat("x", i)
		in = append(in,
			recycleUpdFrame(t, "tool_call", "mcp_ws_c0ffee11_"+canary+pad, "Run mcp_"+canary+pad, recycleAliasBlob(alias+"_c0ffee11", canary+pad)),
			recyclePermFrame(t, "mcp_"+alias+"_c0ffee11_"+canary+pad, "", recycleAliasBlob(canary+pad, "fs.write")),
		)
	}
	hostile := recycleAliasFrame(t, canary+"-method", nil, recycleAliasTool("tool_call", "mcp_ws_c0ffee11_fs.write", canary, ""))
	in = append(in, hostile)
	var lines []string
	for _, child := range []bool{false, true} {
		got := recycleAliasDiagLines("w", in, 0, len(in)/2, true, recycleTestSID, alias, child)
		if len(got) != 3 {
			t.Fatalf("want 3 lines per wire, got %d", len(got))
		}
		lines = append(lines, got...)
	}
	for _, l := range lines {
		for _, leak := range []string{canary, "c0ffee11", "fda85415", recycleTestSID, "mcp_", "ws_", "Run "} {
			if strings.Contains(l, leak) {
				t.Errorf("line leaked %q: %q", leak, l)
			}
		}
		if len(l) > 2048 {
			t.Errorf("line not bounded (%d bytes): %q", len(l), l)
		}
	}
	if !strings.Contains(lines[0], ",+") {
		t.Errorf("distinct lengths must be capped: %q", lines[0])
	}
	// The hostile-method frame is last, so it sits in turn 2.
	if !strings.Contains(lines[1], "@other=") || !strings.Contains(lines[4], "@other=") {
		t.Errorf("hostile method must classify as other: %q / %q", lines[1], lines[4])
	}

	// The fixture entry point before the measured worker exists.
	(&recycleFixture{t: t}).logAliasDiagnostics()
	obs := &recycleWireObserver{}
	f := &recycleFixture{t: t, physObs: obs, virtObs: obs, aliasReply: "reply-x", sid: recycleTestSID}
	f.logAliasDiagnostics()
}
