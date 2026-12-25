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
	"maps"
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

// ---------------------------------------------------------------------------
// Per-turn, per-wire alias diagnostics (lead decision 7980). They never
// gate the scenario: the checkers above stay the sole assertion and only
// their pass/fail verdict is reused here. Output is fixed classes,
// counts and lengths; observed identities are compared in memory only.
// ---------------------------------------------------------------------------

// Alias identity classes of one observed MCP name, title or blob.
const (
	recycleIDCanonical = "canonical" // mcp_ws_<tool> / ServerName "ws"
	recycleIDExact     = "exact"     // the measured alias's single hash
	recycleIDForeign   = "foreign"   // one other hash, or another server
	recycleIDExtra     = "extra"     // a second hash segment or a trailing _<8hex>
)

var recycleIDClasses = []string{recycleIDExact, recycleIDForeign, recycleIDExtra, recycleIDCanonical}

// recycleDiagLensCap bounds the distinct src:len entries shown per class.
const recycleDiagLensCap = 4

func recycleIDRank(class string) int {
	return map[string]int{recycleIDCanonical: 1, recycleIDExact: 2, recycleIDForeign: 3, recycleIDExtra: 4}[class]
}

// recycleNameIdentity classifies one MCP tool name (display prefix
// already removed) against alias by parsing its hash segments itself,
// so a foreign single hash (mcp_ws_<other>_<tool>) is never mistaken
// for an extra one the way recycleHasExtraHash's mcp_ws_ fallback
// would. id is the hash signature (tool spelling ignored) used for the
// in-memory turn comparison; it is never logged. A non-MCP name without
// a trailing hash returns "".
func recycleNameIdentity(name, alias string) (class, id string) {
	rest, ok := strings.CutPrefix(name, "mcp_")
	if !ok {
		if recycleHasExtraHash(name, alias) {
			return recycleIDExtra, "~" + name[len(name)-8:]
		}
		return "", ""
	}
	seg, ok := strings.CutPrefix(rest, "ws_")
	if !ok {
		server, _, _ := strings.Cut(rest, "_")
		return recycleIDForeign, "o:" + server
	}
	var hashes []string
	for len(seg) > 9 && seg[8] == '_' && recycleIsHex8(seg[:8]) {
		hashes = append(hashes, seg[:8])
		seg = seg[9:]
	}
	id = strings.Join(hashes, "_")
	trailing := false
	if n := len(seg); n > 9 && seg[n-9] == '_' && recycleIsHex8(seg[n-8:]) {
		trailing, id = true, id+"~"+seg[n-8:]
	}
	switch {
	case len(hashes) == 0 && !trailing:
		return recycleIDCanonical, "ws"
	case len(hashes) == 1 && !trailing && "ws_"+hashes[0] == alias:
		return recycleIDExact, id
	case len(hashes) == 1 && !trailing:
		return recycleIDForeign, id
	default:
		return recycleIDExtra, id
	}
}

// recycleBlobIdentity classifies a {ServerName, ToolName} blob as the
// name mcp_<server>_<tool>, keeping the worse class when ToolName is
// itself a full MCP name.
func recycleBlobIdentity(server, tool, alias string) (string, string) {
	if server == "" {
		return recycleNameIdentity(tool, alias)
	}
	t := tool
	if t == "" {
		t = "T"
	}
	class, id := recycleNameIdentity("mcp_"+server+"_"+t, alias)
	if c2, id2 := recycleNameIdentity(tool, alias); recycleIDRank(c2) > recycleIDRank(class) {
		return c2, id2
	}
	return class, id
}

// recycleFrameTag classifies where an entry sat: a permission's
// params.toolCall, an update's params.update, any other pairing of those
// two methods and objects (mixed), or another method.
func recycleFrameTag(method string, toolCall bool) string {
	switch {
	case method == "session/request_permission" && toolCall:
		return "perm"
	case method == "session/update" && !toolCall:
		return "update"
	case method == "session/request_permission" || method == "session/update":
		return "mixed"
	default:
		return "other"
	}
}

// recycleAliasTally is one wire's alias evidence over one measured turn.
type recycleAliasTally struct {
	started   bool
	frames    int // in-session frames in the window
	otherSess int // out-of-session frames carrying MCP names or blobs
	evidence  int // entries the wire's checker counts as required evidence
	verdict   string
	by        map[string]int             // class.src@frame -> entries
	tolerated map[string]int             // tolerance class -> entries
	lens      map[string]map[string]bool // class -> {src:len}
	ids       map[string]map[string]bool // class -> identities (memory only)
}

func (a *recycleAliasTally) add(class, src, frame, id string, n int) {
	a.by[class+"."+src+"@"+frame]++
	if a.lens[class] == nil {
		a.lens[class], a.ids[class] = map[string]bool{}, map[string]bool{}
	}
	a.lens[class][src+":"+strconv.Itoa(n)] = true
	a.ids[class][id] = true
}

func (a *recycleAliasTally) count(class string) int {
	n := 0
	for k, v := range a.by {
		if strings.HasPrefix(k, class+".") {
			n += v
		}
	}
	return n
}

// recycleTallyAlias classifies window (one turn of one wire) for the
// measured alias. Frames outside sid are only counted; sid == "" scopes
// nothing. child selects the virtual wire's evidence rule, tolerance
// classes and checker (recycleCanonicalErr); otherwise the physical
// ones (recycleInboundAliasErr).
func recycleTallyAlias(window []recycleWireEvent, sid, alias string, child bool) recycleAliasTally {
	a := recycleAliasTally{started: true, by: map[string]int{}, tolerated: map[string]int{},
		lens: map[string]map[string]bool{}, ids: map[string]map[string]bool{}}
	scenario := func(tool string) bool { return tool == recycleScenarioTool || tool == "fs_write" }
	for _, ev := range window {
		if sid != "" && ev.sessionID != sid {
			if len(ev.toolNames) > 0 || len(ev.mcpCalls) > 0 {
				a.otherSess++
			}
			continue
		}
		a.frames++
		for _, call := range ev.mcpCalls {
			class, id := recycleBlobIdentity(call.serverName, call.toolName, alias)
			if class == "" {
				continue
			}
			a.add(class, "blob", recycleFrameTag(ev.method, !call.update), id, len(call.serverName)+len(call.toolName))
			if child && ev.method == "session/update" && call.update && call.serverName == "ws" && scenario(call.toolName) ||
				!child && call.serverName == alias && scenario(call.toolName) {
				a.evidence++
			}
		}
		for i, v := range ev.toolNames {
			inner, display := strings.CutPrefix(v, recycleDisplayPrefix)
			class, id := recycleNameIdentity(inner, alias)
			if class == "" {
				continue
			}
			src, frame := "unsourced", "other"
			if i < len(ev.toolSrc) {
				s := ev.toolSrc[i]
				src, frame = "name", recycleFrameTag(ev.method, s.toolCall)
				if s.title {
					src = "title"
					if display {
						src = "display"
					}
				}
			}
			a.add(class, src, frame, id, len(v))
			if child {
				if tol := recycleChildTolerated(ev, i, alias); tol != "" {
					a.tolerated[tol]++
				}
				if ev.method == "session/update" && recycleActiveName(ev, i) && !ev.toolSrc[i].toolCall &&
					(v == "mcp_ws_"+recycleScenarioTool || v == "mcp_ws_fs_write") {
					a.evidence++
				}
				continue
			}
			if recyclePhysicalDisplayTolerated(ev, i, alias) {
				a.tolerated["physical-display"]++
			}
			if _, ok := recycleAliasForms(alias)[v]; ok && recycleActiveName(ev, i) {
				a.evidence++
			}
		}
	}
	var err error
	switch {
	case child:
		err = recycleCanonicalErr(window, alias)
	case sid == "":
		a.verdict = "unknown-session"
		return a
	default:
		err = recycleInboundAliasErr(window, sid, alias)
	}
	a.verdict = "pass"
	if err != nil {
		a.verdict = "fail"
	}
	return a
}

// recycleSortedKV renders a fixed-domain count map as sorted k=v pairs.
func recycleSortedKV(m map[string]int) string {
	keys := slices.Sorted(maps.Keys(m))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+strconv.Itoa(m[k]))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func (a recycleAliasTally) line(wire string, turn int) string {
	if !a.started {
		return fmt.Sprintf("recycle alias-diag wire=%s turn=%d state=not-started missing=true", wire, turn)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "recycle alias-diag wire=%s turn=%d state=measured frames=%d other_session=%d verdict=%s evidence=%d missing=%t",
		wire, turn, a.frames, a.otherSess, a.verdict, a.evidence, a.evidence == 0)
	for _, c := range recycleIDClasses {
		fmt.Fprintf(&b, " %s=%d", c, a.count(c))
	}
	fmt.Fprintf(&b, " tolerated=%s by=%s lens=[", recycleSortedKV(a.tolerated), recycleSortedKV(a.by))
	first := true
	for _, c := range recycleIDClasses {
		if len(a.lens[c]) == 0 {
			continue
		}
		lens := slices.Sorted(maps.Keys(a.lens[c]))
		more := ""
		if len(lens) > recycleDiagLensCap {
			more = fmt.Sprintf(",+%d", len(lens)-recycleDiagLensCap)
			lens = lens[:recycleDiagLensCap]
		}
		if !first {
			b.WriteByte(' ')
		}
		first = false
		fmt.Fprintf(&b, "%s=%s%s", c, strings.Join(lens, ","), more)
	}
	b.WriteByte(']')
	return b.String()
}

// recycleCompareIDs compares two identity sets: equal only when both
// hold evidence and match exactly.
func recycleCompareIDs(a, b map[string]bool) string {
	switch {
	case len(a) == 0 && len(b) == 0:
		return "none"
	case len(b) == 0:
		return "t1-only"
	case len(a) == 0:
		return "t2-only"
	case maps.Equal(a, b):
		return "equal"
	default:
		return "differ"
	}
}

// recycleAliasEqLine compares turn 1 and turn 2 identities per class and
// across all classes (class-qualified).
func recycleAliasEqLine(wire string, t1, t2 recycleAliasTally) string {
	var b strings.Builder
	fmt.Fprintf(&b, "recycle alias-diag wire=%s t1==t2", wire)
	all1, all2 := map[string]bool{}, map[string]bool{}
	for _, c := range recycleIDClasses {
		fmt.Fprintf(&b, " %s=%s", c, recycleCompareIDs(t1.ids[c], t2.ids[c]))
		for id := range t1.ids[c] {
			all1[c+":"+id] = true
		}
		for id := range t2.ids[c] {
			all2[c+":"+id] = true
		}
	}
	fmt.Fprintf(&b, " all=%s", recycleCompareIDs(all1, all2))
	return b.String()
}

// recycleAliasDiagLines renders one wire's turn 1, turn 2 and equality
// lines. in is the wire's whole inbound slice; base is where measured
// turn 1 began and turn2 where turn 2 began (when turn2Set), so the
// discovery worker and the other turn are excluded by offset.
func recycleAliasDiagLines(wire string, in []recycleWireEvent, base, turn2 int, turn2Set bool, sid, alias string, child bool) []string {
	base = min(max(base, 0), len(in))
	end1 := len(in)
	var t2 recycleAliasTally
	if turn2Set {
		end1 = min(max(turn2, base), len(in))
		t2 = recycleTallyAlias(in[end1:], sid, alias, child)
	}
	t1 := recycleTallyAlias(in[base:end1], sid, alias, child)
	return []string{t1.line(wire, 1), t2.line(wire, 2), recycleAliasEqLine(wire, t1, t2)}
}

// logAliasDiagnostics logs the measured worker's per-turn alias
// classification for both inbound wires. runRecycleScenario defers it
// before any measured assertion, so it runs on success and on the first
// failure alike, from the observers' locked snapshots only.
func (f *recycleFixture) logAliasDiagnostics() {
	t := f.t
	t.Helper()
	if f.aliasReply == "" {
		t.Log("recycle alias-diag measured=not-started")
		return
	}
	alias := expectedRecycleAlias(f.aliasReply)
	_, physIn := f.physObs.snapshot()
	_, virtIn := f.virtObs.snapshot()
	t.Logf("recycle alias-diag session_known=%t turn2_started=%t", f.sid != "", f.turn2Set)
	lines := recycleAliasDiagLines("physical", physIn, f.aliasPhysIn, f.turn2In, f.turn2Set, f.sid, alias, false)
	lines = append(lines, recycleAliasDiagLines("child", virtIn, f.aliasVirtIn, f.virtTurn2In, f.turn2Set, f.sid, alias, true)...)
	for _, l := range lines {
		t.Log(l)
	}
}
