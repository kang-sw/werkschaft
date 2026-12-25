//go:build timing

package main

// Failure diagnostics for the ticket 261223 worker idle-recycle scenario
// (agy_worker_recycle_live_test.go). Everything rendered here is built
// from allowlisted kinds, numbers, booleans and fixed classifications:
// no payload text, session keys, raw IDs, URLs, credentials or
// untrusted names/titles. The helpers take plain values so a sibling
// test can exercise them directly.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsholder"
)

const (
	recycleDiagInboundTail  = 48
	recycleDiagOutboundTail = 16
	recycleDiagStderrTail   = 24
	recycleDiagStageCap     = 32
	recycleDiagHolderCap    = 8
	recycleDiagIntCap       = 16
)

// recycleShape renders only the length of an untrusted string.
func recycleShape(s string) string {
	if s == "" {
		return "empty"
	}
	return "len=" + strconv.Itoa(len(s))
}

// recycleErrClass renders an error as its length and fixed classes only.
func recycleErrClass(err error) string {
	if err == nil {
		return "nil"
	}
	return strings.TrimPrefix(recycleClassifyDiagLine(err.Error()), "src=stderr ")
}

// recycleFormatInts renders the count and at most recycleDiagIntCap
// trailing values (statuses, pids) of vals.
func recycleFormatInts(vals []int) string {
	from := max(len(vals)-recycleDiagIntCap, 0)
	return fmt.Sprintf("n=%d tail=%v", len(vals), vals[from:])
}

var (
	recycleDiagMethods = map[string]bool{
		"initialize": true, "authenticate": true,
		"session/new": true, "session/load": true, "session/resume": true,
		"session/prompt": true, "session/cancel": true, "session/close": true,
		"session/update": true, "session/request_permission": true,
		"session/set_mode": true, "session/set_model": true, "session/set_config_option": true,
		"fs/read_text_file": true, "fs/write_text_file": true,
		"terminal/create": true, "terminal/output": true, "terminal/wait_for_exit": true,
		"terminal/kill": true, "terminal/release": true,
	}
	recycleDiagUpdates = map[string]bool{
		"agent_message_chunk": true, "agent_thought_chunk": true, "user_message_chunk": true,
		"tool_call": true, "tool_call_update": true, "plan": true,
		"available_commands_update": true, "current_mode_update": true,
		"config_option_update": true, "session_info_update": true,
		"usage_update": true, "ws_activity": true,
	}
	recycleDiagContentTypes = map[string]bool{
		"text": true, "image": true, "audio": true, "resource": true,
		"resource_link": true, "diff": true, "terminal": true, "content": true,
	}
	recycleDiagStopReasons = map[string]bool{
		"end_turn": true, "max_tokens": true, "max_turn_requests": true,
		"refusal": true, "cancelled": true,
	}
	recycleDiagTurnStatuses = map[string]bool{
		wsagent.TurnDone: true, wsagent.TurnFailed: true,
		wsagent.TurnInterrupted: true, wsagent.TurnRunning: true,
	}
	recycleDiagChildStates = map[string]bool{"none": true, "running": true, "exited": true}
	// recycleDiagClasses maps a stderr/diagnostic line to fixed class
	// names by lowercase substring; the matched text is never echoed.
	recycleDiagClasses = []struct {
		class string
		keys  []string
	}{
		{"panic", []string{"panic", "goroutine "}},
		{"fatal", []string{"fatal"}},
		{"error", []string{"error", "err="}},
		{"fail", []string{"fail"}},
		{"warn", []string{"warn"}},
		{"timeout", []string{"timeout", "timed out", "deadline"}},
		{"auth", []string{"unauthorized", "401", "403", "forbidden", "auth"}},
		{"rate", []string{"429", "rate limit", "quota", "exhausted"}},
		{"mcp", []string{"mcp"}},
		{"conn", []string{"refused", "reset", "broken pipe", "eof", "closed"}},
		{"exit", []string{"exit", "signal", "killed"}},
		{"truncated", []string{"truncated"}},
	}
)

// recycleAllow returns v when allowlisted, "-" when empty and "other"
// otherwise.
func recycleAllow(set map[string]bool, v string) string {
	switch {
	case v == "":
		return "-"
	case set[v]:
		return v
	default:
		return "other"
	}
}

// recycleSessionTag classifies a frame's session against the expected
// one without exposing either id.
func recycleSessionTag(evSID, sid string) string {
	switch {
	case evSID == "":
		return "none"
	case sid == "":
		return "unknown"
	case evSID == sid:
		return "expected"
	default:
		return "other"
	}
}

// recycleChunkProbe classifies text against the scenario needles:
// "full" (contains a needle), "frag" (only part of one) or "none".
func recycleChunkProbe(text string, needles []string) string {
	if text == "" {
		return "none"
	}
	frag := false
	for _, n := range needles {
		if n == "" {
			continue
		}
		if strings.Contains(text, n) {
			return "full"
		}
		if recycleProbeFragment(text, n) {
			frag = true
		}
	}
	if frag {
		return "frag"
	}
	return "none"
}

// recycleFormatFrame renders one sanitized wire frame: direction and
// index, time relative to base, allowlisted kind/update/content type,
// session tag, text length and probe class; replies render status,
// error code or allowlisted stop reason.
func recycleFormatFrame(dir string, idx int, ev recycleWireEvent, base time.Time, sid string, needles []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s[%d] t=+%dms", dir, idx, ev.at.Sub(base).Milliseconds())
	if ev.reply {
		if ev.rpcError {
			fmt.Fprintf(&b, " kind=reply status=error code=%d", ev.errCode)
		} else {
			fmt.Fprintf(&b, " kind=reply status=ok stop=%s", recycleAllow(recycleDiagStopReasons, ev.stopReason))
		}
		return b.String()
	}
	fmt.Fprintf(&b, " kind=%s sess=%s", recycleAllow(recycleDiagMethods, ev.method), recycleSessionTag(ev.sessionID, sid))
	if ev.update != "" {
		fmt.Fprintf(&b, " upd=%s", recycleAllow(recycleDiagUpdates, ev.update))
	}
	if ev.contentType != "" {
		fmt.Fprintf(&b, " ctype=%s", recycleAllow(recycleDiagContentTypes, ev.contentType))
	}
	if ev.text != "" {
		fmt.Fprintf(&b, " len=%d probe=%s", len(ev.text), recycleChunkProbe(ev.text, needles))
	}
	if n := len(ev.mcpCalls); n > 0 {
		fmt.Fprintf(&b, " mcp_calls=%d", n)
	}
	if n := len(ev.mcpServers); n > 0 {
		fmt.Fprintf(&b, " mcp_servers=%d", n)
	}
	return b.String()
}

// recycleFormatFrameTail renders at most limit trailing frames of events,
// indices relative to the whole slice. It reads only the given slice.
func recycleFormatFrameTail(dir string, events []recycleWireEvent, base time.Time, sid string, needles []string, limit int) []string {
	from := max(len(events)-limit, 0)
	out := make([]string, 0, len(events)-from)
	for i := from; i < len(events); i++ {
		out = append(out, recycleFormatFrame(dir, i, events[i], base, sid, needles))
	}
	return out
}

// recycleClassifyDiagLine renders one diagnostic/stderr line as its
// source, length and fixed classes only.
func recycleClassifyDiagLine(line string) string {
	src := "stderr"
	if strings.HasPrefix(line, "acpshard: ") || strings.HasPrefix(line, "... [acpshard") {
		src = "note"
	}
	lower := strings.ToLower(line)
	var classes []string
	for _, c := range recycleDiagClasses {
		for _, k := range c.keys {
			if strings.Contains(lower, k) {
				classes = append(classes, c.class)
				break
			}
		}
	}
	cls := "-"
	if len(classes) > 0 {
		cls = strings.Join(classes, ",")
	}
	return "src=" + src + " len=" + strconv.Itoa(len(line)) + " class=" + cls
}

// recycleFormatDiagTail classifies the last limit non-empty lines of the
// (already size-bounded) shard diagnostics, which carry the physical
// host's sanitized stderr and acpshard notes.
func recycleFormatDiagTail(diag string, limit int) (lines []string, total int) {
	all := strings.Split(diag, "\n")
	kept := make([]string, 0, limit)
	for i := len(all) - 1; i >= 0; i-- {
		if strings.TrimSpace(all[i]) == "" {
			continue
		}
		total++
		if len(kept) < limit {
			kept = append(kept, all[i])
		}
	}
	slices.Reverse(kept)
	for i, l := range kept {
		kept[i] = fmt.Sprintf("diag[-%d] %s", len(kept)-i, recycleClassifyDiagLine(l))
	}
	return kept, total
}

// recycleStageClock records named scenario stages relative to fixture
// creation. Test-goroutine only; capped so it stays bounded.
type recycleStageClock struct {
	base    time.Time
	stages  []recycleStage
	dropped int
}

type recycleStage struct {
	name string
	at   time.Time
}

func newRecycleStageClock() *recycleStageClock {
	return &recycleStageClock{base: time.Now()}
}

func (c *recycleStageClock) mark(name string) {
	if len(c.stages) >= recycleDiagStageCap {
		c.dropped++
		return
	}
	c.stages = append(c.stages, recycleStage{name: name, at: time.Now()})
}

// line renders the stages as name=+<ms> pairs. Stage names are code
// constants.
func (c *recycleStageClock) line() string {
	parts := make([]string, 0, len(c.stages)+1)
	for _, s := range c.stages {
		parts = append(parts, fmt.Sprintf("%s=+%dms", s.name, s.at.Sub(c.base).Milliseconds()))
	}
	if c.dropped > 0 {
		parts = append(parts, "dropped="+strconv.Itoa(c.dropped))
	}
	parts = append(parts, fmt.Sprintf("now=+%dms", time.Since(c.base).Milliseconds()))
	return strings.Join(parts, " ")
}

// probeLines summarizes each turn's probe over its own inbound window:
// turn 1 ends where turn 2 began, and turn 2 is reported only once
// Deliver was issued.
func (f *recycleFixture) probeLines(physIn []recycleWireEvent) []string {
	var out []string
	for i, needle := range f.probes {
		from, to := 0, len(physIn)
		if i == 0 && f.turn2Set {
			to = min(f.turn2In, len(physIn))
		}
		if i >= 1 {
			if !f.turn2Set {
				out = append(out, fmt.Sprintf("probe[%d] turn not started", i+1))
				continue
			}
			from = min(f.turn2In, len(physIn))
		}
		out = append(out, fmt.Sprintf("probe[%d] %s", i+1, recycleProbeSince(physIn[:to], from, f.sid, needle).String()))
	}
	return out
}

// logFailureDiagnostics logs a compact sanitized snapshot of the fixture
// on failure, before fixture teardown. It only uses the observers' and
// fixture's existing locked snapshot accessors and adds no pipe reader.
func (f *recycleFixture) logFailureDiagnostics() {
	t := f.t
	t.Helper()
	base := f.stages.base
	t.Logf("recycle diag stages %s", f.stages.line())

	// Proxy counters and physical starts.
	initN, listN, callN, statuses, agentAuth := f.counter.snapshot()
	authOK := 0
	for _, ok := range agentAuth {
		if ok {
			authOK++
		}
	}
	starts := f.starter.starts()
	sameStart := len(starts) > 0
	for _, p := range starts {
		sameStart = sameStart && p == starts[0]
	}
	t.Logf("recycle diag proxy initialize=%d tools_list=%d tools_call=%d call_statuses=%s agents_requests=%d agents_expected_cap=%d server_creations=%d physical_starts=%d starts_same_pid=%t",
		initN, listN, callN, recycleFormatInts(statuses), len(agentAuth), authOK, f.proxyGen.creations(), len(starts), sameStart)

	// Holder/session state. Holder ids are replaced by sorted ordinals.
	listing := f.holders.List()
	infos := slices.Clone(listing.Holders)
	slices.SortFunc(infos, func(a, b wsholder.Info) int { return strings.Compare(a.ID, b.ID) })
	t.Logf("recycle diag holders count=%d shown=%d", len(infos), min(len(infos), recycleDiagHolderCap))
	for i, info := range infos[:min(len(infos), recycleDiagHolderCap)] {
		state, pid, exit := "-", 0, "-"
		if info.Child != nil {
			state = recycleAllow(recycleDiagChildStates, info.Child.State)
			pid = info.Child.PID
			if info.Child.ExitCode != nil {
				exit = strconv.Itoa(*info.Child.ExitCode)
			}
		}
		t.Logf("recycle diag holder[%d] state=%s pid=%d exit=%s", i, state, pid, exit)
	}
	if f.replyID != "" {
		if rec, ok := f.runner.RecordByReplyID(f.replyID); ok {
			status, mark := "-", uint64(0)
			if rec.LastTurn != nil {
				status = recycleAllow(recycleDiagTurnStatuses, rec.LastTurn.Result.Status)
				mark = rec.LastTurn.Mark
			}
			t.Logf("recycle diag record turn_open=%t last_turn=%s mark=%d holder_bound=%t host_pid=%d capability_present=%t mcp_token_present=%t session=%s",
				rec.TurnOpen, status, mark, rec.HolderID != "", rec.HostPID, rec.Capability != "", rec.MCPToken != "", recycleSessionTag(rec.SessionID, f.sid))
		} else {
			t.Log("recycle diag record missing")
		}
	}

	// Physical wire tails and probe evidence.
	physOut, physIn := f.physObs.snapshot()
	dOut, dIn := f.physObs.dropped()
	t.Logf("recycle diag physical frames out=%d in=%d dropped_out=%d dropped_in=%d session_known=%t", len(physOut), len(physIn), dOut, dIn, f.sid != "")
	for _, l := range f.probeLines(physIn) {
		t.Log("recycle diag " + l)
	}
	for _, l := range recycleFormatFrameTail("out", physOut, base, f.sid, f.probes, recycleDiagOutboundTail) {
		t.Log("recycle diag " + l)
	}
	for _, l := range recycleFormatFrameTail("in", physIn, base, f.sid, f.probes, recycleDiagInboundTail) {
		t.Log("recycle diag " + l)
	}

	// Physical host stderr / shard notes (bounded by acpshard).
	lines, total := recycleFormatDiagTail(f.diag.String(), recycleDiagStderrTail)
	t.Logf("recycle diag stderr lines=%d shown=%d", total, len(lines))
	for _, l := range lines {
		t.Log("recycle diag " + l)
	}
}
