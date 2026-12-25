//go:build timing

package main

// Isolated tests for the ticket 261223 recycle scenario observer and
// diagnostics helpers. They parse wire JSON and call the pure helpers
// only; no fixture, daemon, network or physical agent is started.

import (
	"encoding/json"
	"fmt"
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
