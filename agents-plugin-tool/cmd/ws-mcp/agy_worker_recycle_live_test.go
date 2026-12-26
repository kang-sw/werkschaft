//go:build timing

package main

// Mandatory live regression for ticket 261223 (decision 6660): a real
// persistent AGY worker, driven through the real wsagent runner and the
// real dashboard /mcp route, must survive a clean idle stop on the same
// physical shard PID with its MCP bearer token, live HTTP session and
// single-hash alias intact, while the old capability is revoked and a
// fresh one is forwarded by the already-cached MCP server.
//
// The same scenario driver also runs offline against a fake physical
// `agy acp` command (TestAgyWorkerRecycleFakePhysicalRehearsal) so the
// whole fixture can be rehearsed without touching any live account slot.
//
// Tool choice note: the scenario tool is fs.write, not fs.read. Direct
// fs.read is only exposed to a worker connection when native reads are
// removed or the backend declares ExecReadTools
// (internal/mcp/server_exec_cutover.go fsReadDirectForRole); the AGY
// registration declares neither, so a workdir-write AGY worker is not
// offered fs.read over MCP. fs.write is offered (FileWriteTools) and
// proves the same alias/transport contract with a deterministic effect.
//
// Synthetic probe requests made by this test go directly to the daemon
// base URL, never through the counting proxy, so they are never counted
// as model (physical agy) MCP calls.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Live opt-in gates are captured at package initialization, before any
// TestMain environment scrubbing (mirrors pi_mixed_reload_test.go).
var (
	recycleLiveAgyGate   = strings.TrimSpace(os.Getenv("WS_ACP_SHARD_LIVE_AGY"))
	recycleLiveSlotGate  = strings.TrimSpace(os.Getenv("WS_ACP_SHARD_LIVE_SLOT"))
	recycleLiveLeadsGate = strings.TrimSpace(os.Getenv("WS_ACP_SHARD_LIVE_LEADS"))
)

const (
	recycleLiveEnvAgy   = "WS_ACP_SHARD_LIVE_AGY"
	recycleLiveEnvSlot  = "WS_ACP_SHARD_LIVE_SLOT"
	recycleLiveEnvLeads = "WS_ACP_SHARD_LIVE_LEADS"
	recycleScenarioTool = "fs.write"
)

// ---------------------------------------------------------------------------
// Wire observers (adapted from internal/acpshard live_test.go helpers,
// which are test-only to that package).
// ---------------------------------------------------------------------------

type recycleMCPServerRef struct {
	name string
	url  string
}

type recycleMCPCallRef struct {
	serverName string
	toolName   string
	// update marks a blob parsed from params.update (not params.toolCall).
	update bool
}

// recycleWireEvent is one parsed wire frame. A method frame carries its
// raw method; a JSON-RPC reply (no method, an id and a result or error)
// sets reply instead. update and contentType are the raw
// params.update.sessionUpdate and params.update.content.type; text is
// the update's content text and is evidence only, never logged.
type recycleWireEvent struct {
	method      string
	sessionID   string
	mcpServers  []recycleMCPServerRef
	serverNames []string
	mcpCalls    []recycleMCPCallRef
	toolNames   []string
	// toolSrc parallels toolNames for parsed frames: the object each
	// entry came from and its paired name. Hand-built events may omit
	// it; an entry without a source is never tolerated.
	toolSrc     []recycleNameSrc
	update      string
	contentType string
	text        string
	reply       bool
	rpcError    bool
	errCode     int
	stopReason  string
	at          time.Time
}

type recycleWireObserver struct {
	mu       sync.Mutex
	outbound []recycleWireEvent
	inbound  []recycleWireEvent
	// dropped counts complete lines that were not JSON-RPC frames.
	droppedOut, droppedIn int
}

func (o *recycleWireObserver) record(outbound bool, line []byte) {
	ev, ok := parseRecycleWireEvent(line)
	if !ok {
		o.mu.Lock()
		if outbound {
			o.droppedOut++
		} else {
			o.droppedIn++
		}
		o.mu.Unlock()
		return
	}
	ev.at = time.Now()
	o.mu.Lock()
	if outbound {
		o.outbound = append(o.outbound, ev)
	} else {
		o.inbound = append(o.inbound, ev)
	}
	o.mu.Unlock()
}

func (o *recycleWireObserver) snapshot() ([]recycleWireEvent, []recycleWireEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.outbound), slices.Clone(o.inbound)
}

func (o *recycleWireObserver) offsets() (outbound, inbound int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.outbound), len(o.inbound)
}

func (o *recycleWireObserver) dropped() (outbound, inbound int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.droppedOut, o.droppedIn
}

func recycleBlobMCPCall(raw json.RawMessage) (string, string) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", ""
	}
	var blob struct {
		ServerName string `json:"ServerName"`
		ToolName   string `json:"ToolName"`
	}
	if json.Unmarshal(raw, &blob) != nil {
		return "", ""
	}
	return blob.ServerName, blob.ToolName
}

func parseRecycleWireEvent(line []byte) (recycleWireEvent, bool) {
	var msg struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return recycleWireEvent{}, false
	}
	if msg.Method == "" {
		// JSON-RPC reply: keep only shape (status, code, stop reason).
		if len(msg.ID) == 0 || (len(msg.Result) == 0 && msg.Error == nil) {
			return recycleWireEvent{}, false
		}
		ev := recycleWireEvent{reply: true}
		if msg.Error != nil {
			ev.rpcError, ev.errCode = true, msg.Error.Code
		} else {
			var res struct {
				StopReason string `json:"stopReason"`
			}
			_ = json.Unmarshal(msg.Result, &res)
			ev.stopReason = res.StopReason
		}
		return ev, true
	}
	var params struct {
		SessionID  string `json:"sessionId"`
		MCPServers []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
		ToolCall *struct {
			Name     string          `json:"name"`
			Title    string          `json:"title"`
			Args     json.RawMessage `json:"args"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Update *struct {
			SessionUpdate string          `json:"sessionUpdate"`
			Name          string          `json:"name"`
			Title         string          `json:"title"`
			Args          json.RawMessage `json:"args"`
			RawInput      json.RawMessage `json:"rawInput"`
			Content       json.RawMessage `json:"content"`
		} `json:"update"`
	}
	_ = json.Unmarshal(msg.Params, &params)
	ev := recycleWireEvent{method: msg.Method, sessionID: params.SessionID}
	for _, s := range params.MCPServers {
		ev.mcpServers = append(ev.mcpServers, recycleMCPServerRef{name: s.Name, url: s.URL})
	}
	addBlob := func(update bool, raw json.RawMessage) {
		serverName, toolName := recycleBlobMCPCall(raw)
		if serverName != "" {
			ev.serverNames = append(ev.serverNames, serverName)
		}
		if serverName != "" || toolName != "" {
			ev.mcpCalls = append(ev.mcpCalls, recycleMCPCallRef{serverName: serverName, toolName: toolName, update: update})
		}
	}
	// Inspect both name and title: a suffixed tool may hide in either.
	addName := func(toolCall bool, name, title string) {
		if name != "" {
			ev.toolNames = append(ev.toolNames, name)
			ev.toolSrc = append(ev.toolSrc, recycleNameSrc{toolCall: toolCall, name: name})
		}
		if title != "" && title != name {
			ev.toolNames = append(ev.toolNames, title)
			ev.toolSrc = append(ev.toolSrc, recycleNameSrc{toolCall: toolCall, title: true, name: name})
		}
	}
	if params.ToolCall != nil {
		addBlob(false, params.ToolCall.Args)
		addBlob(false, params.ToolCall.RawInput)
		addName(true, params.ToolCall.Name, params.ToolCall.Title)
	}
	if params.Update != nil {
		addBlob(true, params.Update.Args)
		addBlob(true, params.Update.RawInput)
		addName(false, params.Update.Name, params.Update.Title)
		ev.update = params.Update.SessionUpdate
		// tool_call_update content may be an array; only an object
		// content block carries a type/text pair.
		var content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(params.Update.Content, &content) == nil {
			ev.contentType, ev.text = content.Type, content.Text
		}
	}
	return ev, true
}

type recycleLineSplitter struct {
	buf []byte
}

func (s *recycleLineSplitter) feed(p []byte, emit func([]byte)) {
	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			return
		}
		line := bytes.TrimRight(s.buf[:i], "\r")
		s.buf = s.buf[i+1:]
		emit(line)
	}
}

// recycleObservedStarter wraps the native starter so the test observes the
// actual physical process wire (outbound: what agy receives with rewritten
// mcpServers names; inbound: what agy emits) and records every physical
// start PID. The recycle contract requires exactly one start.
type recycleObservedStarter struct {
	inner wsholdergo.Starter
	obs   *recycleWireObserver

	mu   sync.Mutex
	pids []int
}

func (s *recycleObservedStarter) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	proc, err := s.inner.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.pids = append(s.pids, proc.PID())
	s.mu.Unlock()
	return &recycleObservedProcess{proc: proc, obs: s.obs}, nil
}

func (s *recycleObservedStarter) starts() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.pids)
}

type recycleObservedProcess struct {
	proc wsholdergo.Process
	obs  *recycleWireObserver

	stdinOnce  sync.Once
	stdin      io.WriteCloser
	stdoutOnce sync.Once
	stdout     io.ReadCloser
}

func (p *recycleObservedProcess) PID() int { return p.proc.PID() }

func (p *recycleObservedProcess) Stdin() io.WriteCloser {
	p.stdinOnce.Do(func() {
		p.stdin = &recycleObservedWriter{WriteCloser: p.proc.Stdin(), obs: p.obs}
	})
	return p.stdin
}

func (p *recycleObservedProcess) Stdout() io.ReadCloser {
	p.stdoutOnce.Do(func() {
		p.stdout = &recycleObservedReader{ReadCloser: p.proc.Stdout(), obs: p.obs}
	})
	return p.stdout
}

func (p *recycleObservedProcess) Stderr() io.ReadCloser { return p.proc.Stderr() }
func (p *recycleObservedProcess) Wait() wsholdergo.ExitStatus {
	return p.proc.Wait()
}
func (p *recycleObservedProcess) SignalTree(signal string) error {
	return p.proc.SignalTree(signal)
}
func (p *recycleObservedProcess) Close() error { return p.proc.Close() }

// The observed writer/reader never flush their splitters on Close: the
// wire is newline framed, so only complete lines are evidence.
type recycleObservedWriter struct {
	io.WriteCloser
	obs   *recycleWireObserver
	split recycleLineSplitter
}

func (w *recycleObservedWriter) Write(p []byte) (int, error) {
	n, err := w.WriteCloser.Write(p)
	if n > 0 {
		w.split.feed(p[:n], func(line []byte) { w.obs.record(true, line) })
	}
	return n, err
}

type recycleObservedReader struct {
	io.ReadCloser
	obs   *recycleWireObserver
	split recycleLineSplitter
}

func (r *recycleObservedReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.split.feed(p[:n], func(line []byte) { r.obs.record(false, line) })
	}
	return n, err
}

// ---------------------------------------------------------------------------
// Alias expectations (independent recomputation, mirrors
// internal/acpshard expectedLiveMCPServerName).
// ---------------------------------------------------------------------------

// recycleNameSrc is where one toolNames entry came from: params.toolCall
// (toolCall) or params.update, the name or the title field, and the
// name field of that same object (the pairing a display title needs).
type recycleNameSrc struct {
	toolCall bool
	title    bool
	name     string
}

func expectedRecycleAlias(replyID string) string {
	sum := sha256.Sum256([]byte("ws-acp-mcp-alias-v1:" + replyID))
	return "ws_" + hex.EncodeToString(sum[:4])
}

func recycleIsHex8(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// recycleHasExtraHash reports a scenario tool name carrying an extra
// _<8hex> segment, either trailing (valid_<hash>) or immediately after
// the exact mcp_<alias>_ / mcp_ws_ prefix (mcp_ws_<hash>_<tool>). It is
// checked for every observed name/title, even when a valid call is also
// present, so a double-hash rotation cannot hide behind a good call.
func recycleHasExtraHash(name, alias string) bool {
	for _, base := range []string{
		"mcp_" + alias + "_" + recycleScenarioTool, "mcp_" + alias + "_fs_write",
		"mcp_ws_" + recycleScenarioTool, "mcp_ws_fs_write",
		recycleScenarioTool, "fs_write",
	} {
		if len(name) == len(base)+9 && strings.HasPrefix(name, base+"_") && recycleIsHex8(name[len(name)-8:]) {
			return true
		}
	}
	// Inspect only the most specific matching prefix: mcp_<alias>_ is
	// legitimately followed by the tool, while its own hex segment also
	// satisfies the shorter mcp_ws_ fallback and must not be flagged.
	for _, p := range []string{"mcp_" + alias + "_", "mcp_ws_"} {
		if strings.HasPrefix(name, p) {
			rest := name[len(p):]
			return len(rest) > 8 && rest[8] == '_' && recycleIsHex8(rest[:8])
		}
	}
	return false
}

// recycleDisplayPrefix is agy's display title prefix: a tool frame
// carries name "mcp_ws_git.status" with title "Run mcp_ws_git.status"
// (internal/wsagent/testdata/agy-1.5.10-hosted-lead.jsonl:174-189).
const recycleDisplayPrefix = "Run "

// recycleAliasForms maps the exact physical alias spellings of the
// scenario tool (dotted, and the sanitized fs_write spelling of
// internal/wsagent/agy_router.go:50-59) to their canonical names.
func recycleAliasForms(alias string) map[string]string {
	return map[string]string{
		"mcp_" + alias + "_" + recycleScenarioTool: "mcp_ws_" + recycleScenarioTool,
		"mcp_" + alias + "_fs_write":               "mcp_ws_fs_write",
	}
}

// Child-side tolerance classes (decisions 7982, 7984). None of them is
// canonical evidence.
const (
	recycleTolPermName    = "permission-name"    // request_permission toolCall.name == exact alias form
	recycleTolPermTitle   = "permission-title"   // request_permission toolCall.title == exact alias form, no name
	recycleTolPermDisplay = "permission-display" // toolCall.title == "Run "+name, name an exact alias form
	recycleTolUpdDisplay  = "update-display"     // session/update title "Run "+alias form, name its canonical form
)

// recycleChildTolerated classifies ev.toolNames[i] on the child side.
// The router keeps a permission's alias-prefixed name/title
// (internal/wsagent/agy_router.go:53-59, acpshard fromHostRequest
// names=false) and rewrites only the first nonempty name/title of an
// update, leaving a paired title as display text (acpshard
// rewriteToolInputs). Only those exact shapes from their own source
// object are tolerated; an entry without a parsed source never is.
func recycleChildTolerated(ev recycleWireEvent, i int, alias string) string {
	if i >= len(ev.toolSrc) || i >= len(ev.toolNames) {
		return ""
	}
	src, v := ev.toolSrc[i], ev.toolNames[i]
	forms := recycleAliasForms(alias)
	inner, display := strings.CutPrefix(v, recycleDisplayPrefix)
	switch {
	case src.toolCall && ev.method == "session/request_permission":
		if _, ok := forms[v]; ok && !src.title {
			return recycleTolPermName
		}
		if _, ok := forms[v]; ok && src.title && src.name == "" {
			return recycleTolPermTitle
		}
		if _, ok := forms[inner]; ok && display && src.title && src.name == inner {
			return recycleTolPermDisplay
		}
	case !src.toolCall && ev.method == "session/update":
		if canon, ok := forms[inner]; ok && display && src.title && src.name == canon {
			return recycleTolUpdDisplay
		}
	}
	return ""
}

// recycleActiveName reports whether ev.toolNames[i] is the tool name the
// mapper and router act on: a name, or a title only when no name is
// present (acpshard rewriteToolInputs, first nonempty). A title beside a
// name is display text and never direct-name evidence.
func recycleActiveName(ev recycleWireEvent, i int) bool {
	return i < len(ev.toolSrc) && (!ev.toolSrc[i].title || ev.toolSrc[i].name == "")
}

// recycleToleratedCounts counts child-side tolerated entries per class
// (recycleChildTolerated) across events.
func recycleToleratedCounts(events []recycleWireEvent, alias string) map[string]int {
	counts := map[string]int{}
	for _, ev := range events {
		for i := range ev.toolNames {
			if cls := recycleChildTolerated(ev, i, alias); cls != "" {
				counts[cls]++
			}
		}
	}
	return counts
}

// recyclePhysicalDisplayTolerated reports whether ev.toolNames[i] is a
// physical display title "Run "+N whose own object's name is exactly N,
// an exact alias form of the scenario tool.
func recyclePhysicalDisplayTolerated(ev recycleWireEvent, i int, alias string) bool {
	if i >= len(ev.toolSrc) || i >= len(ev.toolNames) || !ev.toolSrc[i].title {
		return false
	}
	inner, display := strings.CutPrefix(ev.toolNames[i], recycleDisplayPrefix)
	_, ok := recycleAliasForms(alias)[inner]
	return display && ok && ev.toolSrc[i].name == inner
}

// recycleInboundAliasErr mirrors liveInboundAliasErr adapted to the
// scenario tool: every ServerName on the physical wire for sid must be
// the exact alias, and a paired {alias, recycleScenarioTool} call (or the
// mcp_<alias>_<tool> tool name) must be observed in this slice.
func recycleInboundAliasErr(events []recycleWireEvent, sid, wantAlias string) error {
	seen := false
	wantTool := "mcp_" + wantAlias + "_" + recycleScenarioTool
	wantSanitized := "mcp_" + wantAlias + "_fs_write"
	for _, ev := range events {
		if ev.sessionID != sid {
			continue
		}
		for _, name := range ev.serverNames {
			if name != wantAlias {
				return fmt.Errorf("physical inbound ServerName (%s) != exact alias %q (method=%s)", recycleShape(name), wantAlias, recycleAllow(recycleDiagMethods, ev.method))
			}
		}
		for _, call := range ev.mcpCalls {
			if recycleHasExtraHash(call.toolName, wantAlias) {
				return fmt.Errorf("physical inbound ToolName (%s) carries an extra _<8hex> suffix (method=%s)", recycleShape(call.toolName), recycleAllow(recycleDiagMethods, ev.method))
			}
			if call.serverName != "" && call.serverName != wantAlias {
				return fmt.Errorf("physical inbound ServerName (%s) != exact alias %q (method=%s)", recycleShape(call.serverName), wantAlias, recycleAllow(recycleDiagMethods, ev.method))
			}
			if call.serverName == wantAlias && (call.toolName == recycleScenarioTool || call.toolName == "fs_write") {
				seen = true
			}
		}
		for i, name := range ev.toolNames {
			if recycleHasExtraHash(name, wantAlias) {
				return fmt.Errorf("physical inbound tool name/title (%s) carries an extra _<8hex> suffix (method=%s)", recycleShape(name), recycleAllow(recycleDiagMethods, ev.method))
			}
			if inner, display := strings.CutPrefix(name, recycleDisplayPrefix); display {
				if recyclePhysicalDisplayTolerated(ev, i, wantAlias) {
					continue // display text only, never alias evidence
				}
				if strings.HasPrefix(inner, "mcp_") || recycleHasExtraHash(inner, wantAlias) {
					return fmt.Errorf("physical inbound display title (%s) not paired with its exact mcp_<alias>_%s name (method=%s)", recycleShape(name), recycleScenarioTool, recycleAllow(recycleDiagMethods, ev.method))
				}
			}
			if recycleActiveName(ev, i) && (name == wantTool || name == wantSanitized) {
				seen = true
			}
			if strings.HasPrefix(name, "mcp_") && !strings.HasPrefix(name, "mcp_"+wantAlias+"_") {
				return fmt.Errorf("physical inbound tool name (%s) not in mcp_<alias>_* form (method=%s)", recycleShape(name), recycleAllow(recycleDiagMethods, ev.method))
			}
		}
	}
	if !seen {
		return fmt.Errorf("no physical inbound %s alias usage observed for session (want ServerName %q with ToolName %s or tool %q)", recycleScenarioTool, wantAlias, recycleScenarioTool, wantTool)
	}
	return nil
}

// recycleCanonicalErr mirrors canonicalChildSideErr: on the child
// (virtual) side every ServerName must be the canonical "ws", the
// physical alias must not leak into any tool name, and a paired
// {ws, recycleScenarioTool} call must be observed. Evidence counts only
// from a session/update's params.update (decision 7984 #2): a
// permission frame, or a wrapped/mixed source, never sets it.
func recycleCanonicalErr(events []recycleWireEvent, wantAlias string) error {
	seen := false
	for _, ev := range events {
		evidenceFrame := ev.method == "session/update"
		for _, name := range ev.serverNames {
			if name != "ws" {
				return fmt.Errorf("child observed ServerName (%s), want canonical \"ws\" (physical alias %q must not leak child-side)", recycleShape(name), wantAlias)
			}
		}
		for _, call := range ev.mcpCalls {
			if recycleHasExtraHash(call.toolName, wantAlias) {
				return fmt.Errorf("child observed ToolName (%s) carries an extra _<8hex> suffix (method=%s)", recycleShape(call.toolName), recycleAllow(recycleDiagMethods, ev.method))
			}
			if strings.Contains(call.toolName, wantAlias) {
				return fmt.Errorf("child observed ToolName (%s) containing physical alias %q, want canonical (method=%s)", recycleShape(call.toolName), wantAlias, recycleAllow(recycleDiagMethods, ev.method))
			}
			if evidenceFrame && call.update && call.serverName == "ws" && (call.toolName == recycleScenarioTool || call.toolName == "fs_write") {
				seen = true
			}
		}
		for i, name := range ev.toolNames {
			if recycleHasExtraHash(name, wantAlias) {
				return fmt.Errorf("child observed tool name/title (%s) carries an extra _<8hex> suffix (method=%s)", recycleShape(name), recycleAllow(recycleDiagMethods, ev.method))
			}
			if recycleChildTolerated(ev, i, wantAlias) != "" {
				continue // tolerated by the mux contract, never canonical evidence
			}
			if inner, display := strings.CutPrefix(name, recycleDisplayPrefix); display && (strings.HasPrefix(inner, "mcp_") || recycleHasExtraHash(inner, wantAlias)) {
				return fmt.Errorf("child observed display title (%s) not paired with its exact tool name (method=%s)", recycleShape(name), recycleAllow(recycleDiagMethods, ev.method))
			}
			if strings.Contains(name, wantAlias) {
				return fmt.Errorf("child observed tool name (%s) containing physical alias %q, want canonical mcp_ws_*", recycleShape(name), wantAlias)
			}
			if strings.HasPrefix(name, "mcp_") && !strings.HasPrefix(name, "mcp_ws_") {
				return fmt.Errorf("child observed non-canonical tool name (%s), want mcp_ws_*", recycleShape(name))
			}
			fromUpdate := recycleActiveName(ev, i) && !ev.toolSrc[i].toolCall
			if evidenceFrame && fromUpdate && (name == "mcp_ws_"+recycleScenarioTool || name == "mcp_ws_fs_write") {
				seen = true
			}
		}
	}
	if !seen {
		return fmt.Errorf("no canonical %s evidence observed child-side (want ServerName \"ws\" with ToolName %s)", recycleScenarioTool, recycleScenarioTool)
	}
	return nil
}

func countRecycleMethod(events []recycleWireEvent, method string) int {
	n := 0
	for _, ev := range events {
		if ev.method == method {
			n++
		}
	}
	return n
}

// recycleProbeEvidence is the sanitized outcome of recycleProbeSince:
// match status plus counts, never payload text.
type recycleProbeEvidence struct {
	matched    bool
	matchIndex int // events index completing the match, -1 when unmatched
	// textChunks/textBytes count sid agent_message_chunk text blocks.
	textChunks, textBytes int
	// fragmentChunks counts sid text blocks carrying only part of needle.
	fragmentChunks int
	// Ignored evidence: non-text message blocks, thought chunks and
	// message chunks for another or no session.
	nonTextChunks, thoughtChunks, otherSessionChunks int
	// messages counts contiguous sid reply runs (tool_call ends one).
	messages int
}

func (e recycleProbeEvidence) String() string {
	return fmt.Sprintf("probe matched=%t match_index=%d text_chunks=%d text_bytes=%d fragment_chunks=%d non_text_chunks=%d thought_chunks=%d other_session_chunks=%d messages=%d",
		e.matched, e.matchIndex, e.textChunks, e.textBytes, e.fragmentChunks, e.nonTextChunks, e.thoughtChunks, e.otherSessionChunks, e.messages)
}

// recycleProbeSince reports whether needle appears contiguously in the
// streamed reply text of session sid among events[from:]. Like the ACP
// mapper's reply accumulation (internal/wsagent/acp_mapper_turn.go
// update: agent_message_chunk), only session/update agent_message_chunk
// blocks with content.type "text" contribute, concatenated in wire order;
// a sid tool_call ends the current reply (the mapper flushes there).
// Thought chunks, tool text, replies, other or missing sessions and
// events before from never contribute. Only the trailing len(needle)-1
// bytes are carried between chunks, so memory stays bounded. An empty
// sid or needle never matches.
func recycleProbeSince(events []recycleWireEvent, from int, sid, needle string) recycleProbeEvidence {
	out := recycleProbeEvidence{matchIndex: -1}
	if sid == "" || needle == "" {
		return out
	}
	if from < 0 {
		from = 0
	}
	if from > len(events) {
		return out
	}
	carry := ""
	inMessage := false
	for i := from; i < len(events); i++ {
		ev := events[i]
		if ev.reply || ev.method != "session/update" {
			continue
		}
		if ev.sessionID != sid {
			if ev.update == "agent_message_chunk" {
				out.otherSessionChunks++
			}
			continue
		}
		switch ev.update {
		case "tool_call":
			carry, inMessage = "", false
		case "agent_thought_chunk":
			out.thoughtChunks++
		case "agent_message_chunk":
			if ev.contentType != "text" {
				out.nonTextChunks++
				continue
			}
			if ev.text == "" {
				continue
			}
			out.textChunks++
			out.textBytes += len(ev.text)
			if !inMessage {
				inMessage = true
				out.messages++
			}
			if !strings.Contains(ev.text, needle) && recycleProbeFragment(ev.text, needle) {
				out.fragmentChunks++
			}
			joined := carry + ev.text
			if !out.matched && strings.Contains(joined, needle) {
				out.matched, out.matchIndex = true, i
			}
			if keep := len(needle) - 1; len(joined) > keep {
				joined = joined[len(joined)-keep:]
			}
			carry = joined
		}
	}
	return out
}

// recycleProbeFragment reports whether text (at least 4 bytes) is a
// strict part of needle or overlaps one of its ends by at least 4 bytes.
func recycleProbeFragment(text, needle string) bool {
	const minOverlap = 4
	if len(text) < minOverlap || needle == "" || strings.Contains(text, needle) {
		return false
	}
	if strings.Contains(needle, text) {
		return true
	}
	for k := min(len(text), len(needle)-1); k >= minOverlap; k-- {
		if text[len(text)-k:] == needle[:k] || text[:k] == needle[len(needle)-k:] {
			return true
		}
	}
	return false
}

func recycleSessionID(events []recycleWireEvent) string {
	for _, ev := range events {
		if ev.sessionID != "" {
			return ev.sessionID
		}
	}
	return ""
}

// assertRecycleOutboundAlias proves one physical session/new|resume wire
// event registered epURL under exactly wantAlias.
func assertRecycleOutboundAlias(t *testing.T, events []recycleWireEvent, method, epURL, wantAlias string) {
	t.Helper()
	found := false
	for _, ev := range events {
		if ev.method != method {
			continue
		}
		for _, srv := range ev.mcpServers {
			if srv.url != epURL {
				continue
			}
			if srv.name != wantAlias {
				t.Fatalf("physical %s wire registered endpoint under a name (%s) != exact derived alias %q", recycleAllow(recycleDiagMethods, method), recycleShape(srv.name), wantAlias)
			}
			found = true
			t.Logf("alias evidence outbound method=%s alias=%s endpoint_match=true", method, wantAlias)
		}
	}
	if !found {
		t.Fatalf("no physical %s wire event registered the endpoint (want exact alias %q)", recycleAllow(recycleDiagMethods, method), wantAlias)
	}
}

func randRecycleHex(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(buf)
}

// ---------------------------------------------------------------------------
// In-process HolderHost adapter over a real acpshard.Host. It satisfies
// wsagent.HolderHost + wsholder.ShardHost + the runner's shard identity
// reader, so the runner takes the genuine shard launch/recycle paths
// against the real physical process. Only the holder transport is local;
// the runner, acpshard router and physical agy process are all real.
// ---------------------------------------------------------------------------

type recycleLockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *recycleLockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *recycleLockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type recycleChild struct {
	id     string
	key    wsholder.ShardKey
	proc   wsholdergo.Process
	stdin  io.WriteCloser
	pid    int
	seq    atomic.Uint64
	mu     sync.Mutex
	state  string
	exit   *int
	done   chan struct{}
	exitOK bool
	stopOK bool
}

func (c *recycleChild) status() wsholder.ChildStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := wsholder.ChildStatus{State: c.state, PID: c.pid}
	if c.exit != nil {
		code := *c.exit
		st.ExitCode = &code
	}
	return st
}

type recycleShardHolders struct {
	host    wsholdergo.ShardStarter
	virtObs *recycleWireObserver
	coreGen string

	mu       sync.Mutex
	sinks    []wsholder.Sink
	children map[string]*recycleChild
	sessions map[string]json.RawMessage
	buckets  map[string]string
	counter  atomic.Int64
}

func newRecycleShardHolders(t *testing.T, starter wsholdergo.Starter, neutralDir string, virtObs *recycleWireObserver, diag *recycleLockedBuffer) *recycleShardHolders {
	t.Helper()
	if err := os.MkdirAll(neutralDir, 0o755); err != nil {
		t.Fatalf("mkdir shard neutral dir: %v", err)
	}
	host := acpshard.New(starter, neutralDir, diag)
	host.SetDrain(func() {})
	return &recycleShardHolders{
		host:     host,
		virtObs:  virtObs,
		coreGen:  "recycle-core-" + randRecycleHex(t, 8),
		children: map[string]*recycleChild{},
		sessions: map[string]json.RawMessage{},
		buckets:  map[string]string{},
	}
}

var (
	_ wsagent.HolderHost = (*recycleShardHolders)(nil)
	_ wsholder.ShardHost = (*recycleShardHolders)(nil)
	_ interface {
		ShardHostIdentity(string) (string, string, int, bool)
	} = (*recycleShardHolders)(nil)
)

func (h *recycleShardHolders) AddSink(sink wsholder.Sink) {
	h.mu.Lock()
	h.sinks = append(h.sinks, sink)
	h.mu.Unlock()
}

func (h *recycleShardHolders) emit(id string, ev wsholder.Event) {
	h.mu.Lock()
	sinks := slices.Clone(h.sinks)
	h.mu.Unlock()
	for _, sink := range sinks {
		sink.HolderEvent(id, ev)
	}
}

func (h *recycleShardHolders) bucketTenantLocked(key wsholder.ShardKey) string {
	// Tenant incarnation is stable per harness+slot across turns (and
	// across profile/credGen resamples) so the runner's physical tuple
	// comparison can prove the same host after an idle recycle.
	bk := key.Harness + "\x00" + key.Slot
	if key.Slot == "" {
		bk = key.Harness + "\x00" + key.Profile
	}
	if tenant, ok := h.buckets[bk]; ok {
		return tenant
	}
	tenant := "tenant-" + hex.EncodeToString([]byte(bk)) + "-" + strconv.FormatInt(h.counter.Load(), 10)
	h.buckets[bk] = tenant
	return tenant
}

func (h *recycleShardHolders) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	return h.LaunchShard(spec, wsholder.ShardKey{Harness: wsagent.BackendAgy})
}

func (h *recycleShardHolders) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	id := fmt.Sprintf("gs-recycle-%d", h.counter.Add(1))
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[id] = slices.Clone(spec.Session)
	child := &recycleChild{id: id, key: key, state: "none", done: make(chan struct{})}
	h.children[id] = child
	_ = h.bucketTenantLocked(key)
	return id, nil
}

func (h *recycleShardHolders) DrainShards(string, string, uint64) {}

func (h *recycleShardHolders) ShardHostIdentity(id string) (string, string, int, bool) {
	h.mu.Lock()
	child := h.children[id]
	var tenant string
	if child != nil {
		tenant = h.bucketTenantLocked(child.key)
	}
	h.mu.Unlock()
	if child == nil {
		return "", "", 0, false
	}
	st := child.status()
	if st.PID <= 0 {
		return "", "", 0, false
	}
	return h.coreGen, tenant, st.PID, true
}

func (h *recycleShardHolders) childLocked(id string) *recycleChild {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.children[id]
}

func (h *recycleShardHolders) ChildPID(id string) int {
	child := h.childLocked(id)
	if child == nil {
		return 0
	}
	return child.status().PID
}

func (h *recycleShardHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	child := h.childLocked(id)
	if child == nil {
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	if len(spec.Argv) == 0 {
		return wsholder.ChildStatus{}, errors.New("recycle holders: empty argv")
	}
	env := make([]string, 0, len(spec.Env))
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	h.mu.Lock()
	session := slices.Clone(h.sessions[id])
	h.mu.Unlock()
	proc, err := h.host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: id,
		Kind:    "worker",
		Session: session,
		Cwd:     spec.Cwd,
		Argv:    slices.Clone(spec.Argv),
		Env:     env,
		Mode:    "pipe",
	})
	if err != nil {
		return wsholder.ChildStatus{}, err
	}
	child.mu.Lock()
	child.proc = proc
	child.stdin = proc.Stdin()
	child.pid = proc.PID()
	child.state = "running"
	child.mu.Unlock()

	if len(spec.Input) > 0 {
		if _, err := child.stdin.Write(spec.Input); err != nil {
			return wsholder.ChildStatus{}, err
		}
	}
	if spec.InputEOF {
		_ = child.stdin.Close()
		child.mu.Lock()
		child.stopOK = true
		child.mu.Unlock()
	}

	go h.pumpStdout(child, proc.Stdout())
	go h.pumpStderr(child, proc.Stderr())
	go func() {
		st := proc.Wait()
		code := st.Code
		child.mu.Lock()
		if !child.exitOK {
			child.exitOK = true
			child.exit = &code
			child.state = "exited"
			close(child.done)
		}
		child.mu.Unlock()
	}()
	return wsholder.ChildStatus{State: "running", PID: proc.PID()}, nil
}

func (h *recycleShardHolders) pumpStdout(child *recycleChild, stdout io.ReadCloser) {
	defer stdout.Close()
	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadString('\n')
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed != "" {
			h.virtObs.record(false, []byte(trimmed))
			seq := child.seq.Add(1)
			h.emit(child.id, wsholder.Event{
				Event: "output", Stream: "stdout", Seq: seq,
				Data: []byte(trimmed + "\n"),
			})
		}
		if err != nil {
			break
		}
	}
	<-child.done
	child.mu.Lock()
	if child.exitOK {
		child.exitOK = false
		code := 0
		if child.exit != nil {
			code = *child.exit
		}
		child.mu.Unlock()
		seq := child.seq.Add(1)
		h.emit(child.id, wsholder.Event{Event: "exit", Seq: seq, ExitCode: &code})
		return
	}
	child.mu.Unlock()
}

func (h *recycleShardHolders) pumpStderr(child *recycleChild, stderr io.ReadCloser) {
	defer stderr.Close()
	buf := make([]byte, 8192)
	for {
		n, err := stderr.Read(buf)
		if n > 0 {
			seq := child.seq.Add(1)
			h.emit(child.id, wsholder.Event{
				Event: "output", Stream: "stderr", Seq: seq,
				Data: slices.Clone(buf[:n]),
			})
		}
		if err != nil {
			return
		}
	}
	// Unreachable.
}

func (h *recycleShardHolders) Input(id string, data []byte, eof bool) error {
	child := h.childLocked(id)
	if child == nil || child.proc == nil {
		return wsholder.ErrDetached
	}
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			h.virtObs.record(true, []byte(strings.TrimRight(line, "\r\n")))
		}
	}
	child.mu.Lock()
	stdin := child.stdin
	closed := child.stopOK
	child.mu.Unlock()
	if stdin == nil {
		return wsholder.ErrDetached
	}
	if len(data) > 0 {
		if _, err := stdin.Write(data); err != nil {
			return err
		}
	}
	if eof && !closed {
		child.mu.Lock()
		child.stopOK = true
		child.mu.Unlock()
		return stdin.Close()
	}
	return nil
}

func (h *recycleShardHolders) Status(id string) (wsholder.AttachInfo, error) {
	child := h.childLocked(id)
	if child == nil {
		return wsholder.AttachInfo{}, wsholder.ErrDetached
	}
	return wsholder.AttachInfo{
		Protocol: 1,
		Child:    child.status(),
		NextSeq:  child.seq.Load() + 1,
	}, nil
}

func (h *recycleShardHolders) List() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]wsholder.Info, 0, len(h.children))
	for id, child := range h.children {
		st := child.status()
		out = append(out, wsholder.Info{
			ID: id, Attached: true, Protocol: 1,
			Session: slices.Clone(h.sessions[id]),
			Child:   &st,
			PID:     st.PID,
		})
	}
	return wsholder.Listing{Holders: out}
}

func (h *recycleShardHolders) Scan() {}

func (h *recycleShardHolders) Stop(id string) error {
	child := h.childLocked(id)
	if child == nil {
		return nil
	}
	child.mu.Lock()
	if child.stopOK {
		child.mu.Unlock()
		return nil
	}
	child.stopOK = true
	stdin, proc := child.stdin, child.proc
	child.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	if proc != nil {
		_ = proc.Close()
	}
	return nil
}

func (h *recycleShardHolders) Close() error {
	h.mu.Lock()
	ids := make([]string, 0, len(h.children))
	for id := range h.children {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	for _, id := range ids {
		_ = h.Stop(id)
	}
	if h.host != nil {
		return h.host.CloseHost()
	}
	return nil
}

// ---------------------------------------------------------------------------
// Counting proxy: sits between the physical agy process (session MCP URL)
// and the daemon forwarding endpoint, and records only sanitized shape:
// JSON-RPC method + HTTP status for /mcp/session, and whether an
// /agents/ request carried the currently expected capability. Token
// strings are never stored or logged.
// ---------------------------------------------------------------------------

type recycleCounter struct {
	mu           sync.Mutex
	initCount    int
	listCount    int
	callCount    int
	callStatuses []int
	agentAuth    []bool
	expectedCap  atomic.Value // string
}

func (c *recycleCounter) snapshot() (initN, listN, callN int, statuses []int, agentAuth []bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.initCount, c.listCount, c.callCount, slices.Clone(c.callStatuses), slices.Clone(c.agentAuth)
}

func (c *recycleCounter) agentAuthFrom(from int) []bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if from < 0 {
		from = 0
	}
	if from > len(c.agentAuth) {
		return nil
	}
	return slices.Clone(c.agentAuth[from:])
}

func (c *recycleCounter) agentAuthLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.agentAuth)
}

func (c *recycleCounter) handler(target string) http.Handler {
	base, _ := url.Parse(target)
	proxy := httputil.NewSingleHostReverseProxy(base)
	proxy.FlushInterval = -1
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/agents/") {
			exp, _ := c.expectedCap.Load().(string)
			match := exp != "" && r.Header.Get("Authorization") == "Bearer "+exp
			c.mu.Lock()
			c.agentAuth = append(c.agentAuth, match)
			c.mu.Unlock()
		}
		if r.URL.Path == wsdashboard.ProxyHTTPPath && r.Method == http.MethodPost && r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			_ = r.Body.Close()
			method := ""
			var env struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &env)
			method = env.Method
			rec := &recycleStatusRecorder{ResponseWriter: w}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
			proxy.ServeHTTP(rec, r)
			c.mu.Lock()
			switch method {
			case "initialize":
				c.initCount++
			case "tools/list":
				c.listCount++
			case "tools/call":
				c.callCount++
				status := rec.status
				if status == 0 {
					status = http.StatusOK
				}
				c.callStatuses = append(c.callStatuses, status)
			}
			c.mu.Unlock()
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// recycleCountingProxyHost wraps the real proxyHost and counts actual
// /mcp server creations (ProxyModeMCP Accept calls). The daemon calls
// Accept only on a token cache miss, so exactly one creation for the
// worker token proves parked/resumed probes reused the cached server
// instead of fabricating fresh cache evidence.
type recycleCountingProxyHost struct {
	inner *proxyHost
	mu    sync.Mutex
	n     int
}

func (h *recycleCountingProxyHost) Accept(hello wsdashboard.ProxyHello) (wsdashboard.ProxySession, error) {
	sess, err := h.inner.Accept(hello)
	if err == nil && hello.Mode == wsdashboard.ProxyModeMCP {
		h.mu.Lock()
		h.n++
		h.mu.Unlock()
	}
	return sess, err
}

func (h *recycleCountingProxyHost) creations() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n
}

func recycleAssertOneServerCreation(t *testing.T, fx *recycleFixture, where string) {
	t.Helper()
	recycleAssertServerCreations(t, fx, where, 1)
}

// recycleAssertServerCreations counts /mcp server creations since
// fx.serverBase, so a discovery worker's own server never counts as
// measured evidence.
func recycleAssertServerCreations(t *testing.T, fx *recycleFixture, where string, want int) {
	t.Helper()
	if n := fx.proxyGen.creations() - fx.serverBase; n != want {
		t.Fatalf("%s: measured /mcp server creations = %d, want exactly %d", where, n, want)
	}
}

type recycleStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *recycleStatusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// ---------------------------------------------------------------------------
// Fixture
// ---------------------------------------------------------------------------

type recycleFixture struct {
	t          *testing.T
	root       string
	runner     *wsagent.Runner
	daemon     *wsdashboard.Daemon
	daemonBase string
	proxyURL   string
	counter    *recycleCounter
	proxyGen   *recycleCountingProxyHost
	holders    *recycleShardHolders
	physObs    *recycleWireObserver
	virtObs    *recycleWireObserver
	starter    *recycleObservedStarter
	diag       *recycleLockedBuffer
	parent     wsagent.AgentCaller
	cfg        wsconfig.Options

	// Failure-diagnostic context, touched only on the test goroutine
	// (scenario and its cleanups). probes are evidence needles only and
	// are never logged.
	stages  *recycleStageClock
	replyID string
	sid     string
	probes  []string
	// turn2In is the physical inbound index where turn 2 began (valid
	// once turn2Set), bounding per-turn probe summaries.
	turn2In  int
	turn2Set bool
	// fakeVersionCalls is the fake agy's --version invocation log (empty
	// for a live agy).
	fakeVersionCalls string
	// Measured alias diagnostics (logAliasDiagnostics): the measured
	// worker's reply id (empty until spawned) and the inbound offsets
	// where its turn 1 began on each wire and its turn 2 began on the
	// virtual wire (physical: turn2In).
	aliasReply               string
	aliasPhysIn, aliasVirtIn int
	virtTurn2In              int
	// serverBase is the /mcp server creation count measured evidence
	// starts from (a settled discovery worker's server is excluded).
	serverBase int
}

func (f *recycleFixture) mcpURL() string {
	return f.daemonBase + wsdashboard.ProxyHTTPPath
}

func (f *recycleFixture) proxyMCPURL() string {
	return f.proxyURL + wsdashboard.ProxyHTTPPath
}

func newRecycleFixture(t *testing.T, agyBin, slotHome, model, effort string) *recycleFixture {
	t.Helper()
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	t.Setenv("WS_CONFIG_HOME", configHome)
	t.Setenv("WS_MCP_NO_AGENT", "")
	t.Setenv("WS_MCP_NO_DASHBOARD", "")
	t.Setenv(wsagent.EnvPermissionLevel, "")
	// Isolated account home: the live slot for the mandatory test, an
	// empty temp home for the fake rehearsal. Never a real user home.
	t.Setenv("HOME", slotHome)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", slotHome)
	}
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")

	root := wstestutil.CanonicalTempDir(t)
	runGit(t, root, "init")
	neutralDir := filepath.Join(t.TempDir(), "shard-neutral")

	cfg := wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("enable isolated agy.acp_multiplexer: %v", err)
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", model, wsagent.BackendAgy, effort); err != nil {
		t.Fatalf("SetGlobalAgentsTierForHarness: %v", err)
	}

	builtin := wsagent.BuiltinBackendRegistrations()
	reg, ok := builtin[wsagent.BackendAgy]
	if !ok {
		t.Fatalf("missing builtin agy backend registration")
	}
	reg.Backend = wsagent.AgyBackend{
		Command:         agyBin,
		ResolveSlotHome: func() string { return slotHome },
	}
	regs := map[string]wsagent.BackendRegistration{wsagent.BackendAgy: reg}

	physObs := &recycleWireObserver{}
	virtObs := &recycleWireObserver{}
	starter := &recycleObservedStarter{inner: wsholdergo.NativeStarter(), obs: physObs}
	diag := &recycleLockedBuffer{}
	holders := newRecycleShardHolders(t, starter, neutralDir, virtObs, diag)

	link := &hostedExecLink{}
	execHolders := newDirectExecHolders(link)

	keys := mcp.NewAgentKeyStore()
	runner := wsagent.NewRunner(wsagent.Options{
		Dir:           stateDir,
		Config:        cfg,
		Keys:          keys,
		LeadKeys:      keys,
		Holders:       holders,
		DaemonVersion: version,
		Backends:      regs,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{
				Command: "unused",
				Env: map[string]string{
					"WS_CACHE_HOME":       cacheHome,
					"WS_CONFIG_HOME":      configHome,
					"WS_MCP_NO_AGENT":     "0",
					"WS_MCP_PROJECT_ROOT": root,
				},
			}, nil
		},
		Log: io.Discard,
	})
	runner.ExpectExecJobs()

	host := runnerProxyHost(t, runner)
	host.dir = stateDir
	proxyGen := &recycleCountingProxyHost{inner: host}

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:      stateDir,
		Home:     configHome,
		Port:     0,
		Version:  version,
		LockWait: 200 * time.Millisecond,
		Proxy:    proxyGen,
		Agents:   runner,
		Log:      io.Discard,
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	host.live.Store(d)

	daemonBase := "http://127.0.0.1:" + strconv.Itoa(d.Endpoint().Port)
	counter := &recycleCounter{}
	proxySrv := httptest.NewServer(counter.handler(daemonBase))

	jobs := openHostedExecWithHolders(stateDir, execHolders, runner, link, io.Discard, runner.ExecJobsChanged)
	if jobs == nil {
		d.Close()
		proxySrv.Close()
		t.Fatal("openHostedExecWithHolders returned nil")
	}
	host.exec.Store(jobs)
	runner.BindExecJobs(jobs)
	// The model's MCP URL and the daemon's forwarding endpoint both go
	// through the counting proxy; the test's own probes go direct.
	runner.SetEndpoint(proxySrv.URL)

	t.Cleanup(func() {
		d.Close()
		_ = holders.Close()
		proxySrv.Close()
		if err := jobs.Close(); err != nil {
			t.Errorf("close hosted exec jobs: %v", err)
		}
		execHolders.Close()
	})

	fx := &recycleFixture{
		t:          t,
		stages:     newRecycleStageClock(),
		root:       root,
		runner:     runner,
		daemon:     d,
		daemonBase: daemonBase,
		proxyURL:   proxySrv.URL,
		counter:    counter,
		proxyGen:   proxyGen,
		holders:    holders,
		physObs:    physObs,
		virtObs:    virtObs,
		starter:    starter,
		diag:       diag,
		parent:     wsagent.LeadCaller("recyclelead", root, wsagent.BackendAgy, cfg),
		cfg:        cfg,
	}
	// Registered after the teardown cleanup, so it runs first (LIFO) and
	// still sees live fixture state on any failure, wait timeouts included.
	t.Cleanup(func() {
		if t.Failed() {
			fx.logFailureDiagnostics()
		}
	})
	return fx
}

// ---------------------------------------------------------------------------
// Scenario
// ---------------------------------------------------------------------------

// recycleBindingVoid resolves tok1 and returns its worker binding and
// void channel. Both must be present and the void channel still open;
// identity (same pointer / same channel) across turns proves the live
// entry was reused in place instead of voided and re-minted.
func recycleBindingVoid(t *testing.T, fx *recycleFixture, tok string) (*wsdashboard.WorkerMCPBinding, <-chan struct{}) {
	t.Helper()
	hello, void, ok := fx.runner.ResolveMCPToken(tok)
	if !ok || hello.WorkerMCP == nil || void == nil {
		t.Fatal("retained MCP token did not resolve to a live worker binding")
	}
	select {
	case <-void:
		t.Fatal("retained MCP token void channel is closed")
	default:
	}
	return hello.WorkerMCP, void
}

// recycleLiveCapability is the capability token bound to replyID's active
// process, read from its live binding: the record holds only an association
// nonce, which it must differ from. Read it after the turn settles and before
// the idle park, which stops handing credentials out.
func recycleLiveCapability(t *testing.T, fx *recycleFixture, replyID, tok, label string) string {
	t.Helper()
	bind, _ := recycleBindingVoid(t, fx, tok)
	if bind.Credentials == nil {
		t.Fatalf("%s: the worker binding forwards no credentials", label)
	}
	capability, _, ok := bind.Credentials(replyID)
	association := recycleRecord(t, fx, replyID).Capability
	if !ok || capability == "" || association == "" || capability == association {
		t.Fatalf("%s: active=%t capability_present=%t association_present=%t same=%t, want a live capability apart from the recorded association",
			label, ok, capability != "", association != "", capability == association)
	}
	return capability
}

func recycleRecord(t *testing.T, fx *recycleFixture, replyID string) wsagent.Record {
	t.Helper()
	rec, ok := fx.runner.RecordByReplyID(replyID)
	if !ok {
		t.Fatalf("no record for the worker reply (%s)", recycleShape(replyID))
	}
	return rec
}

func recycleWaitRecord(t *testing.T, fx *recycleFixture, replyID, what string, pred func(wsagent.Record) (bool, string)) wsagent.Record {
	t.Helper()
	var last wsagent.Record
	var lastWhy string
	wstestutil.Wait(t, what, func() (bool, string) {
		rec, ok := fx.runner.RecordByReplyID(replyID)
		if !ok {
			return false, "record not found yet"
		}
		last = rec
		done, why := pred(rec)
		lastWhy = why
		return done, why
	})
	_ = lastWhy
	return last
}

func recycleTurnDone(rec wsagent.Record) (bool, string) {
	if rec.TurnOpen {
		return false, "turn still open"
	}
	if rec.LastTurn == nil {
		return false, "no settled turn yet"
	}
	if rec.LastTurn.Result.Status != wsagent.TurnDone {
		return false, "last turn status = " + rec.LastTurn.Result.Status
	}
	return true, ""
}

// recycleCapProbe POSTs /agents/by-token/agent.list directly to the daemon
// base (never through the counting proxy) with the given capability.
func recycleCapProbe(t *testing.T, fx *recycleFixture, capability string) int {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fx.daemonBase+"/agents/by-token/agent.list", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("capability probe request build failed (%s)", recycleErrClass(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+capability)
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("capability probe failed (%s)", recycleErrClass(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func recyclePrompt(file, value, sessionKey string) string {
	keyClause := ""
	if sessionKey != "" {
		keyClause = fmt.Sprintf(" Pass session_key %q to the tool.", sessionKey)
	}
	return fmt.Sprintf("Call the ws MCP %s tool exactly once to write the file %s in your current working directory with exact content %q.%s Do not use native file tools or any other tool. After the write succeeds, return only the exact content you wrote.", recycleScenarioTool, file, value, keyClause)
}

// recycleSpawn starts a workdir-write agy.small worker and returns its
// reply id.
func recycleSpawn(t *testing.T, fx *recycleFixture, prompt string) string {
	t.Helper()
	res, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
		Tier:      "agy.small",
		Prompt:    prompt,
		Authority: string(wsagent.PermissionWorkdirWrite),
	})
	if err != nil {
		t.Fatalf("AgentSpawn failed (%s)", recycleErrClass(err))
	}
	replyID := strings.TrimPrefix(res.Address, "id:")
	if replyID == "" {
		t.Fatalf("AgentSpawn address (%s), want id:<reply>", recycleShape(res.Address))
	}
	return replyID
}

// recycleWaitLaunched waits until replyID's process holds a token,
// capability association, host pid and gs- shard holder.
func recycleWaitLaunched(t *testing.T, fx *recycleFixture, replyID, what string) wsagent.Record {
	t.Helper()
	return recycleWaitRecord(t, fx, replyID, what, func(rec wsagent.Record) (bool, string) {
		if rec.MCPToken == "" {
			return false, "mcp token not yet issued"
		}
		if rec.Capability == "" {
			return false, "capability association not yet recorded"
		}
		if rec.HostPID <= 0 {
			return false, "host pid not yet recorded"
		}
		if !strings.HasPrefix(rec.HolderID, "gs-") {
			return false, "holder id is not a gs- shard holder yet"
		}
		return true, ""
	})
}

// recycleWaitTurn waits for a settled done turn whose mark is beyond
// after (nil for a conversation's first turn), so a stale completion
// never satisfies a later turn.
func recycleWaitTurn(t *testing.T, fx *recycleFixture, replyID, what string, after *uint64) wsagent.Record {
	t.Helper()
	return recycleWaitRecord(t, fx, replyID, what, func(rec wsagent.Record) (bool, string) {
		if after != nil && rec.LastTurn != nil && rec.LastTurn.Mark <= *after {
			return false, "the turn has not settled yet"
		}
		return recycleTurnDone(rec)
	})
}

// recycleWaitParked waits for replyID's idle park: association cleared,
// tok retained and holder released.
func recycleWaitParked(t *testing.T, fx *recycleFixture, replyID, tok, what string) {
	t.Helper()
	recycleWaitRecord(t, fx, replyID, what, func(rec wsagent.Record) (bool, string) {
		if rec.Capability != "" {
			return false, "capability association still present"
		}
		if rec.MCPToken != tok {
			return false, "mcp token not retained"
		}
		if rec.HolderID != "" {
			return false, "holder still bound"
		}
		return true, ""
	})
}

// recycleWaitFile waits until file in the fixture root holds exactly val.
func recycleWaitFile(t *testing.T, fx *recycleFixture, file, val, what string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		data, err := os.ReadFile(filepath.Join(fx.root, file))
		if err != nil {
			return false, recycleErrClass(err)
		}
		return string(data) == val, "file content mismatch"
	})
}

// recycleWaitProbe waits for val as contiguous sid reply text on the
// physical inbound wire at or after offset from.
func recycleWaitProbe(t *testing.T, fx *recycleFixture, from int, sid, val, what string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		_, in := fx.physObs.snapshot()
		ev := recycleProbeSince(in, from, sid, val)
		return ev.matched, "probe value not seen as contiguous session reply text on the physical inbound wire: " + ev.String()
	})
}

// recycleSessionCloses counts physical session/close frames for sid at
// or after outbound offset from.
func recycleSessionCloses(events []recycleWireEvent, from int, sid string) int {
	n := 0
	for _, ev := range events[min(from, len(events)):] {
		if ev.method == "session/close" && ev.sessionID == sid {
			n++
		}
	}
	return n
}

// recycleWaitSessionClose waits for a physical session/close of sid at or
// after outbound offset from.
func recycleWaitSessionClose(t *testing.T, fx *recycleFixture, from int, sid, what string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		out, _ := fx.physObs.snapshot()
		return recycleSessionCloses(out, from, sid) >= 1, "no session/close for the session on the physical wire yet"
	})
}

// recycleCutoverOn reports whether rec's bound process started under the
// exec cutover (Record.ExecCutoverHolder names its current holder).
func recycleCutoverOn(rec wsagent.Record) bool {
	return rec.ExecCutoverHolder != "" && rec.ExecCutoverHolder == rec.HolderID
}

// recycleAssertStarts proves physical starts since base (the discovery
// worker's) are either none, with pid being the last host base started
// (the measured worker reused that live host), or exactly one at pid.
// It returns whether the measured worker shares the discovery host.
func recycleAssertStarts(t *testing.T, fx *recycleFixture, base []int, pid int, where string) bool {
	t.Helper()
	starts := fx.starter.starts()
	if len(starts) < len(base) || !slices.Equal(starts[:len(base)], base) {
		t.Fatalf("%s: physical starts = %s, want the prefix %s", where, recycleFormatInts(starts), recycleFormatInts(base))
	}
	extra := starts[len(base):]
	switch {
	case len(extra) == 0 && len(base) > 0 && base[len(base)-1] == pid:
		return true
	case len(extra) == 1 && extra[0] == pid:
		return false
	}
	t.Fatalf("%s: measured physical starts = %s after %s, want at most one start, at pid %d", where, recycleFormatInts(extra), recycleFormatInts(base), pid)
	return false
}

// recycleDiscovery is the sanitized-ready evidence a settled cold
// discovery worker leaves for exclusion from measured evidence.
type recycleDiscovery struct {
	replyID, sid, tok       string
	capability, association string
	servers                 int
	initN, listN, callN     int
}

// runRecycleDiscovery launches a real disposable discovery worker on the
// fixture's runner and AGY backend with cold defaults. Verified mode
// (ticket 261225, decision 7960): a real agy and the fake rehearsal's
// recycleFakeProbeVerified both answer the runner's pre-launch
// `--version` probe, so even this first worker on an empty runner starts
// with the exec cutover on, and no later start crosses the static policy
// change that would rotate per (6659). The failed-probe OFF -> ON
// single rotation (decision 7945) is covered offline by
// TestAgyWorkerRecycleColdDiscoveryRotation instead. The discovery
// worker stays a separate reply id so a fresh runner's first launch
// (and its probe) never conflates with the measured alias. It returns
// only once the discovery turn, its write, its proxy calls, its idle
// park and its physical session/close have settled, so nothing of it
// crosses into measurement.
func runRecycleDiscovery(t *testing.T, fx *recycleFixture) recycleDiscovery {
	t.Helper()
	val := "RECYCLE-COLD-" + randRecycleHex(t, 4)
	const file = "discovery.txt"
	outBase, inBase := fx.physObs.offsets()
	creationsBase := fx.proxyGen.creations()
	initB, listB, callB, _, _ := fx.counter.snapshot()
	startsBase := fx.starter.starts()
	fx.probes = []string{val}
	fx.stages.mark("discovery_spawn")
	replyID := recycleSpawn(t, fx, recyclePrompt(file, val, ""))
	fx.replyID = replyID
	rec := recycleWaitLaunched(t, fx, replyID, "discovery worker launch record")
	done := recycleWaitTurn(t, fx, replyID, "discovery worker turn completion", nil)
	capability := recycleLiveCapability(t, fx, replyID, rec.MCPToken, "discovery")
	if !recycleCutoverOn(rec) || !recycleCutoverOn(done) {
		t.Fatalf("cold discovery worker exec cutover launch=%t settled=%t, want on from the verified pre-launch --version probe", recycleCutoverOn(rec), recycleCutoverOn(done))
	}
	if fx.fakeVersionCalls != "" {
		if n := recycleFakeVersionCalls(t, fx); n < 1 {
			t.Fatalf("fake agy --version calls before the discovery launch = %d, want >=1 (the pre-launch probe)", n)
		}
	}
	if done.SessionID == "" {
		t.Fatal("discovery worker settled without a session id")
	}
	fx.sid = done.SessionID
	recycleWaitFile(t, fx, file, val, "discovery worker written file")
	recycleWaitProbe(t, fx, inBase, done.SessionID, val, "discovery worker physical inbound text")
	recycleWaitParked(t, fx, replyID, rec.MCPToken, "discovery worker idle park")
	recycleWaitSessionClose(t, fx, outBase, done.SessionID, "discovery worker physical session/close")
	fx.stages.mark("discovery_parked")

	initN, listN, callN, statuses, _ := fx.counter.snapshot()
	if initN-initB < 1 || listN-listB < 1 || callN-callB < 1 {
		t.Fatalf("discovery worker proxy initialize=%d tools/list=%d tools/call=%d, want each >=1", initN-initB, listN-listB, callN-callB)
	}
	for _, st := range statuses[callB:] {
		if st != http.StatusOK {
			t.Fatalf("discovery worker tools/call HTTP status = %d, want 200", st)
		}
	}
	servers := fx.proxyGen.creations() - creationsBase
	if servers != 1 {
		t.Fatalf("discovery worker /mcp server creations = %d, want exactly 1", servers)
	}
	if starts := fx.starter.starts(); len(starts) != len(startsBase)+1 || starts[len(starts)-1] != rec.HostPID {
		t.Fatalf("discovery worker physical starts = %s, want one new start at its pid %d", recycleFormatInts(starts), rec.HostPID)
	}
	t.Logf("recycle discovery cold exec_cutover=true server_creations=%d initialize=%d tools_list=%d tools_call=%d parked=true session_close=true", servers, initN-initB, listN-listB, callN-callB)
	return recycleDiscovery{
		replyID: replyID, sid: done.SessionID, tok: rec.MCPToken, capability: capability, association: rec.Capability,
		servers: servers, initN: initN - initB, listN: listN - listB, callN: callN - callB,
	}
}

func runRecycleScenario(t *testing.T, fx *recycleFixture) {
	t.Helper()
	// Registered before any assertion: logs the measured per-turn alias
	// classification on success and on the first failure alike.
	defer fx.logAliasDiagnostics()
	cold := runRecycleDiscovery(t, fx)
	// Measured evidence starts here: every wire slice, counter, start
	// and server creation below is taken relative to these baselines.
	physOutBase, physInBase := fx.physObs.offsets()
	_, virtInBase := fx.virtObs.offsets()
	initB, listB, callB, _, _ := fx.counter.snapshot()
	startsBase := fx.starter.starts()
	fx.serverBase = fx.proxyGen.creations()
	fx.aliasPhysIn, fx.aliasVirtIn = physInBase, virtInBase

	val1 := "RECYCLE-PROBE-1-" + randRecycleHex(t, 4)
	val2 := "RECYCLE-PROBE-2-" + randRecycleHex(t, 4)
	file1, file2 := "written1.txt", "written2.txt"
	fx.probes = []string{val1, val2}
	fx.sid = ""
	fx.stages.mark("spawn")

	replyID := recycleSpawn(t, fx, recyclePrompt(file1, val1, ""))
	if replyID == cold.replyID {
		t.Fatal("measured worker reused the discovery worker's reply id")
	}
	fx.replyID, fx.aliasReply = replyID, replyID

	rec1 := recycleWaitLaunched(t, fx, replyID, "turn 1 launch record")
	tok1, holder1, pid1 := rec1.MCPToken, rec1.HolderID, rec1.HostPID
	wsKey := rec1.WSKey
	if wsKey == "" {
		t.Fatal("worker record has no session key")
	}
	t.Logf("recycle turn1 launched holder_present=true pid=%d", pid1)
	fx.stages.mark("turn1_launched")

	rec1Done := recycleWaitTurn(t, fx, replyID, "turn 1 completion", nil)
	cap1 := recycleLiveCapability(t, fx, replyID, tok1, "turn 1")
	fx.stages.mark("turn1_done")
	if rec1Done.LastTurn == nil {
		t.Fatal("turn 1 finished without a settled turn")
	}
	mark1 := rec1Done.LastTurn.Mark
	// The runner already holds the harness version (pre-launch probe and
	// the discovery worker's ACP initialize), so the measured worker
	// starts under the cutover and its idle recycle crosses no static
	// policy change.
	if !recycleCutoverOn(rec1) || !recycleCutoverOn(rec1Done) {
		t.Fatalf("measured turn 1 exec cutover launch=%t settled=%t, want on for the bound holder after verified cold discovery", recycleCutoverOn(rec1), recycleCutoverOn(rec1Done))
	}

	// Resolve the session before any text evidence is matched: probe
	// text only counts on that session's reply stream.
	sid := rec1Done.SessionID
	if sid == "" {
		_, in := fx.physObs.snapshot()
		sid = recycleSessionID(in[physInBase:])
	}
	if sid == "" {
		t.Fatal("no session id observed on physical wire or record after turn 1")
	}
	if sid == cold.sid {
		t.Fatal("measured session conflated with the discovery worker's session")
	}
	fx.sid = sid

	// Turn 1 effect + physical text evidence.
	recycleWaitFile(t, fx, file1, val1, "turn 1 written file")
	fx.stages.mark("turn1_file")
	recycleWaitProbe(t, fx, physInBase, sid, val1, "turn 1 physical inbound text")
	fx.stages.mark("turn1_text")

	init1, list1, call1, statuses1, _ := fx.counter.snapshot()
	if init1-initB < 1 || list1-listB < 1 || call1-callB < 1 {
		t.Fatalf("turn 1 counting proxy: initialize=%d tools/list=%d tools/call=%d, want each >=1", init1-initB, list1-listB, call1-callB)
	}
	for _, st := range statuses1[callB:] {
		if st != http.StatusOK {
			t.Fatalf("turn 1 model tools/call HTTP status = %d, want 200", st)
		}
	}
	t.Logf("recycle turn1 proxy initialize=%d tools_list=%d tools_call=%d statuses=%s", init1-initB, list1-listB, call1-callB, recycleFormatInts(statuses1[callB:]))
	bind1, void1 := recycleBindingVoid(t, fx, tok1)
	recycleAssertOneServerCreation(t, fx, "turn 1")

	// Pre-park capability sanity (direct daemon probe; not counted).
	if code := recycleCapProbe(t, fx, cap1); code != http.StatusOK {
		t.Fatalf("pre-park capability probe = %d, want 200", code)
	}

	// Idle stop parks the session: capability revoked, token retained,
	// holder released, physical session/close observed, one start only.
	recycleWaitParked(t, fx, replyID, tok1, "idle park")
	fx.stages.mark("parked")
	recycleWaitSessionClose(t, fx, physOutBase, sid, "physical session/close")
	hostShared := recycleAssertStarts(t, fx, startsBase, pid1, "parked")
	bindPark, voidPark := recycleBindingVoid(t, fx, tok1)
	if bindPark != bind1 || voidPark != void1 {
		t.Fatal("parked MCP entry is not the turn 1 live entry (binding/void identity changed)")
	}
	if code := recycleCapProbe(t, fx, cap1); code != http.StatusUnauthorized {
		t.Fatalf("parked old capability probe = %d, want 401", code)
	}
	t.Logf("recycle parked live_entry_retained=true old_capability_revoked=status_401")

	// Idle tools/call must be denied with zero side effects.
	// No initialize(): the first tools/call takes the replay path, so
	// a dropped cache would be counted below instead of masked by a
	// fresh housekeeping handshake recreating the cached server.
	authParkBefore := fx.counter.agentAuthLen()
	parkedClient := newExternalWorkerMCPClient(t, fx.mcpURL(), tok1)
	parkedPath := filepath.Join(fx.root, "parked.txt")
	reply := parkedClient.callTool(recycleScenarioTool, map[string]any{
		"session_key": wsKey,
		"path":        parkedPath,
		"content":     "parked-probe",
	})
	if !reply.IsError || !strings.Contains(reply.Text+reply.RPCErr, "parked") {
		t.Fatalf("parked %s = error=%v %s, want parked denial", recycleScenarioTool, reply.IsError, recycleShape(reply.Text+reply.RPCErr))
	}
	listReply := parkedClient.callTool("agent.list", map[string]any{"session_key": wsKey})
	if !listReply.IsError || !strings.Contains(listReply.Text+listReply.RPCErr, "parked") {
		t.Fatalf("parked agent.list = error=%v %s, want parked denial", listReply.IsError, recycleShape(listReply.Text+listReply.RPCErr))
	}
	if _, err := os.Stat(parkedPath); !os.IsNotExist(err) {
		t.Fatalf("parked write left the file behind (stat err=%s)", recycleErrClass(err))
	}
	if n := fx.counter.agentAuthLen(); n != authParkBefore {
		t.Fatalf("parked denied calls forwarded %d additional /agents requests, want 0", n-authParkBefore)
	}
	recycleAssertOneServerCreation(t, fx, "parked probes")
	initP, listP, callP, _, _ := fx.counter.snapshot()
	if initP != init1 || listP != list1 || callP != call1 {
		t.Fatalf("parked probes moved counting proxy: initialize %d->%d list %d->%d call %d->%d", init1, initP, list1, listP, call1, callP)
	}
	t.Logf("recycle parked denial fs_write=true agent_list=true side_effects=none")

	// Turn 2: Deliver wakes the parked worker; same physical PID must
	// resume the same session with zero new handshake.
	physOutBefore, physInBefore := fx.physObs.offsets()
	_, virtInBefore := fx.virtObs.offsets()
	initBefore, listBefore, callBefore, _, _ := fx.counter.snapshot()
	start := time.Now()
	fx.stages.mark("turn2_deliver")
	fx.turn2In, fx.virtTurn2In, fx.turn2Set = physInBefore, virtInBefore, true
	if _, err := fx.runner.Deliver(replyID, wsagent.Delivery{Text: recyclePrompt(file2, val2, wsKey)}); err != nil {
		t.Fatalf("Deliver turn 2 failed (%s)", recycleErrClass(err))
	}
	// Start latency is measured through successful open, not mere
	// resume delivery: session/resume precedes the Connected wait
	// (acp_process.go), while the first same-session session/prompt
	// after resume is only sent once open has succeeded. Model time
	// after that prompt is excluded.
	var resumeAt, promptAt time.Time
	wstestutil.Wait(t, "physical session/prompt after resume", func() (bool, string) {
		out, _ := fx.physObs.snapshot()
		for _, ev := range out[physOutBefore:] {
			if ev.method == "session/resume" && ev.sessionID == sid && resumeAt.IsZero() {
				resumeAt = ev.at
			}
			if ev.method == "session/prompt" && ev.sessionID == sid {
				promptAt = ev.at
				if resumeAt.IsZero() || promptAt.Before(resumeAt) {
					return false, "same-session prompt observed before resume"
				}
				return true, ""
			}
		}
		return false, "no same-session session/prompt after resume on physical wire yet"
	})
	fx.stages.mark("turn2_prompt")
	latency := promptAt.Sub(start)
	if latency >= 5*time.Second {
		t.Fatalf("turn 2 start latency (deliver to first same-session prompt after resume) = %v, want well under 10s", latency)
	}
	t.Logf("recycle turn2 open latency_ms=%d resume_latency_ms=%d", latency.Milliseconds(), resumeAt.Sub(start).Milliseconds())

	recycleWaitTurn(t, fx, replyID, "turn 2 completion", &mark1)
	fx.stages.mark("turn2_done")
	recycleWaitFile(t, fx, file2, val2, "turn 2 written file")
	fx.stages.mark("turn2_file")
	recycleWaitProbe(t, fx, physInBefore, sid, val2, "turn 2 physical inbound text")
	fx.stages.mark("turn2_text")

	rec2 := recycleRecord(t, fx, replyID)
	if !recycleCutoverOn(rec2) {
		t.Fatal("measured turn 2 exec cutover off for the bound holder; want on")
	}
	if rec2.MCPToken != tok1 {
		t.Fatal("turn 2 MCP token rotated; want the retained token")
	}
	cap2 := recycleLiveCapability(t, fx, replyID, tok1, "turn 2")
	if cap2 == cap1 || rec2.Capability == rec1.Capability {
		t.Fatalf("turn 2 fresh_capability=%t fresh_association=%t, want both", cap2 != cap1, rec2.Capability != rec1.Capability)
	}
	if rec2.HostPID != pid1 {
		t.Fatalf("turn 2 host pid = %d, want retained physical pid %d", rec2.HostPID, pid1)
	}
	if !strings.HasPrefix(rec2.HolderID, "gs-") || rec2.HolderID == holder1 {
		t.Fatalf("turn 2 holder (%s) is not a new gs- holder (previous %s)", recycleShape(rec2.HolderID), recycleShape(holder1))
	}
	if rec2.SessionID != sid {
		t.Fatalf("turn 2 session id (%s) != retained session (%s)", recycleShape(rec2.SessionID), recycleShape(sid))
	}
	if recycleAssertStarts(t, fx, startsBase, pid1, "turn 2") != hostShared {
		t.Fatal("turn 2 physical start set changed since the park")
	}
	if got := fx.holders.ChildPID(rec2.HolderID); got != pid1 {
		t.Fatalf("turn 2 shard child pid = %d, want %d", got, pid1)
	}
	bind2, void2 := recycleBindingVoid(t, fx, tok1)
	if bind2 != bind1 || void2 != void1 {
		t.Fatal("turn 2 MCP entry is not the turn 1 live entry (binding/void identity changed)")
	}
	if code := recycleCapProbe(t, fx, cap1); code != http.StatusUnauthorized {
		t.Fatalf("post-restart old capability probe = %d, want 401", code)
	}
	t.Logf("recycle turn2 same_physical_pid=%d same_token=true fresh_capability=true", pid1)

	// Alias contract per turn on both wires.
	alias := expectedRecycleAlias(replyID)
	physOut, physIn := fx.physObs.snapshot()
	if n := countRecycleMethod(physOut[physOutBase:physOutBefore], "session/new"); n != 1 {
		t.Fatalf("measured turn 1 physical session/new frames = %d, want exactly 1 (discovery frames excluded)", n)
	}
	assertRecycleOutboundAlias(t, physOut[physOutBase:physOutBefore], "session/new", fx.proxyMCPURL(), alias)
	assertRecycleOutboundAlias(t, physOut[physOutBefore:], "session/resume", fx.proxyMCPURL(), alias)
	if err := recycleInboundAliasErr(physIn[physInBase:physInBefore], sid, alias); err != nil {
		t.Fatalf("turn 1 inbound alias: %v", err)
	}
	if err := recycleInboundAliasErr(physIn[physInBefore:], sid, alias); err != nil {
		t.Fatalf("turn 2 inbound alias: %v", err)
	}
	virtOut, virtIn := fx.virtObs.snapshot()
	if err := recycleCanonicalErr(virtIn[virtInBase:virtInBefore], alias); err != nil {
		t.Fatalf("turn 1 canonical child side: %v", err)
	}
	if err := recycleCanonicalErr(virtIn[virtInBefore:], alias); err != nil {
		t.Fatalf("turn 2 canonical child side: %v", err)
	}
	for _, ev := range virtOut {
		for _, srv := range ev.mcpServers {
			if srv.name != "ws" {
				t.Fatalf("child-side session wire registered server under a name (%s), want canonical ws", recycleShape(srv.name))
			}
		}
	}
	t.Logf("alias evidence recycle alias=%s single_hash=true canonical_child=true", alias)

	// Zero new handshake on turn 2; every model tools/call answered 200.
	init2, list2, call2, statuses2, _ := fx.counter.snapshot()
	if dInit, dList := init2-initBefore, list2-listBefore; dInit != 0 || dList != 0 {
		t.Fatalf("turn 2 handshake delta initialize=%d tools/list=%d, want zero new handshake", dInit, dList)
	}
	if call2-callBefore < 1 {
		t.Fatalf("turn 2 model tools/call delta = %d, want >=1", call2-callBefore)
	}
	for _, st := range statuses2[callBefore:] {
		if st != http.StatusOK {
			t.Fatalf("turn 2 model tools/call HTTP status = %d, want 200", st)
		}
	}
	t.Logf("recycle turn2 zero_handshake=true tools_call_delta=%d statuses=%s", call2-callBefore, recycleFormatInts(statuses2[callBefore:]))

	// The already-cached MCP server must forward with the fresh
	// capability (cap2), never the revoked cap1. The probe itself goes
	// direct to the daemon; only its forwarding leg crosses the proxy.
	fx.counter.expectedCap.Store(cap2)
	authProbeBefore := fx.counter.agentAuthLen()
	fwdClient := newExternalWorkerMCPClient(t, fx.mcpURL(), tok1)
	fwd := fwdClient.callTool("agent.list", map[string]any{"session_key": wsKey})
	if fwd.IsError {
		t.Fatalf("post-recycle agent.list forwarded call failed: text %s rpc %s", recycleShape(fwd.Text), recycleShape(fwd.RPCErr))
	}
	forwarded := fx.counter.agentAuthFrom(authProbeBefore)
	if len(forwarded) == 0 {
		t.Fatal("fresh forwarding probe made no /agents request, want forwarding with the fresh capability")
	}
	for _, match := range forwarded {
		if !match {
			t.Fatalf("fresh forwarding probe /agents requests=%d, want every request to carry only the fresh capability (one did not)", len(forwarded))
		}
	}
	recycleAssertOneServerCreation(t, fx, "turn 2 forwarding")
	t.Logf("recycle forwarding fresh_capability=true forwarded_requests=%d", len(forwarded))
	t.Logf("recycle policy cold_exec_cutover=true measured_exec_cutover=true,true cold_server_creations=%d measured_server_creations=%d cold_handshake=%d/%d measured_handshake=%d/%d,0/0 host_shared=%t",
		cold.servers, fx.proxyGen.creations()-fx.serverBase, cold.initN, cold.listN, init1-initB, list1-listB, hostShared)

	// No credential material may appear in wire evidence or shard
	// diagnostics. (Counts, alias, pid and latency only are logged.)
	secretText := fmt.Sprintf("%+v %+v %+v", physOut, physIn, virtIn) + fx.diag.String()
	for i, secret := range []string{tok1, cap1, cap2, wsKey, cold.tok, cold.capability, rec1.Capability, rec2.Capability, cold.association} {
		if secret != "" && strings.Contains(secretText, secret) {
			t.Fatalf("wire/diagnostic evidence leaked credential #%d", i)
		}
	}
}

// ---------------------------------------------------------------------------
// recycleNumericVersion extracts the first dotted numeric version from
// CLI output without retaining any other output text.
func recycleNumericVersion(out string) string {
	for i := 0; i < len(out); i++ {
		if out[i] < '0' || out[i] > '9' {
			continue
		}
		j, dots := i, 0
		for j < len(out) && (out[j] >= '0' && out[j] <= '9' || out[j] == '.') {
			if out[j] == '.' {
				dots++
			}
			j++
		}
		k := j
		for k > i && out[k-1] == '.' {
			k--
		}
		if dots > 0 && k > i {
			return out[i:k]
		}
		i = j
	}
	return ""
}

// recycleAgyVersion runs the opted-in CLI under the isolated slot home
// with file token storage forced, and returns only its numeric version.
func recycleAgyVersion(t *testing.T, bin, slotHome string) string {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, "HOME") || strings.EqualFold(k, "USERPROFILE") || strings.EqualFold(k, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "HOME="+slotHome, "USERPROFILE="+slotHome, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("isolated agy --version failed (%s)", recycleErrClass(err))
	}
	v := recycleNumericVersion(string(out))
	if v == "" {
		t.Fatal("isolated agy --version output contained no numeric version")
	}
	return v
}

// Mandatory live test (ticket 261223, decision 6660).
// ---------------------------------------------------------------------------

func TestAgyShardLiveWorkerIdleRecycleMCPTokenStability(t *testing.T) {
	agyBin, slotHome := recycleLiveAgyGate, recycleLiveSlotGate
	if recycleLiveLeadsGate != "1" || agyBin == "" || slotHome == "" {
		t.Skipf("set %s=1, %s and %s to run the live AGY worker idle-recycle regression", recycleLiveEnvLeads, recycleLiveEnvAgy, recycleLiveEnvSlot)
	}
	if !filepath.IsAbs(slotHome) {
		t.Fatalf("%s must be an absolute path", recycleLiveEnvSlot)
	}
	if !filepath.IsAbs(agyBin) {
		abs, err := filepath.Abs(agyBin)
		if err != nil {
			t.Fatalf("resolve %s: %v", recycleLiveEnvAgy, err)
		}
		agyBin = abs
	}

	// Slot-scope the process environment before any model discovery
	// subprocess runs, and record only the CLI's numeric version.
	t.Setenv("HOME", slotHome)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", slotHome)
	}
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	t.Logf("recycle live agy_version=%s", recycleAgyVersion(t, agyBin, slotHome))

	backend := wsagent.AgyBackend{
		Command:         agyBin,
		ResolveSlotHome: func() string { return slotHome },
	}
	ctx, cancel := wstestutil.WaitContext(t)
	choices, efforts, err := backend.Choices(ctx)
	// Stop the discovery context (and its breadcrumb goroutine) as soon
	// as discovery returns, so it cannot log stall breadcrumbs during the
	// scenario waits that follow.
	cancel()
	if err != nil {
		t.Fatalf("opted-in live agy model discovery failed (a skip is never a pass): %s", recycleErrClass(err))
	}
	if len(choices) == 0 {
		t.Fatal("opted-in live agy model discovery named no model")
	}
	model := choices[0].ID
	effort := "low"
	if len(efforts) > 0 && !slices.Contains(efforts, effort) {
		effort = efforts[0]
	}
	t.Logf("recycle live model_present=true efforts=%d", len(efforts))

	fx := newRecycleFixture(t, agyBin, slotHome, model, effort)
	runRecycleScenario(t, fx)
}

// ---------------------------------------------------------------------------
// Offline rehearsal against a fake physical agy command. This exercises
// the entire fixture (runner, shard host, proxy, daemon route, parking
// and recycle) deterministically without any live account.
// ---------------------------------------------------------------------------

func TestAgyWorkerRecycleFakePhysicalRehearsal(t *testing.T) {
	// Verified mode mirrors a real agy, which answers the pre-launch
	// --version probe, so the live and fake scenarios share expectations.
	fx := newRecycleFakeFixture(t, recycleFakeProbeVerified)
	runRecycleScenario(t, fx)

	// The fake prompts through the real router and mapper: every turn's
	// session/request_permission reached the child with its exact
	// alias-prefixed name and display title kept, and every update
	// display title sat beside its rewritten canonical name.
	_, physIn := fx.physObs.snapshot()
	_, virtIn := fx.virtObs.snapshot()
	const perm = "session/request_permission"
	physN, virtN := countRecycleMethod(physIn, perm), countRecycleMethod(virtIn, perm)
	if physN < 3 || virtN != physN {
		t.Fatalf("permission requests physical=%d child=%d, want >=3 (discovery + two turns) and all routed", physN, virtN)
	}
	counts := recycleToleratedCounts(virtIn, expectedRecycleAlias(fx.replyID))
	for _, cls := range []string{recycleTolPermName, recycleTolPermDisplay, recycleTolUpdDisplay} {
		if counts[cls] != 2 {
			t.Fatalf("measured worker child-side %s entries = %d, want 2 (one per turn)", cls, counts[cls])
		}
	}
	t.Logf("recycle fake permission physical=%d child=%d tolerated %s=%d %s=%d %s=%d", physN, virtN,
		recycleTolPermName, counts[recycleTolPermName], recycleTolPermDisplay, counts[recycleTolPermDisplay], recycleTolUpdDisplay, counts[recycleTolUpdDisplay])
}

// recycleFakeProbe selects how the fake agy answers the runner's
// pre-launch `--version` probe (ticket 261225, decision 7960).
type recycleFakeProbe int

const (
	// recycleFakeProbeVerified prints FAKE_VERSION like a real agy, so a
	// cold start learns the version before launch (cutover ON at once).
	recycleFakeProbeVerified recycleFakeProbe = iota
	// recycleFakeProbeFails exits non-zero on --version, so the probe
	// falls back to unknown (cutover OFF) and only the process's ACP
	// initialize reports the version.
	recycleFakeProbeFails
)

// recycleFakeVersionKnob is the script line a recycleFakeProbeFails
// fixture flips; the variant is baked into that fixture's own script
// copy, so it never leaks through the process environment.
const recycleFakeVersionKnob = "FAKE_VERSION_FAILS = False\n"

// recycleFakeVersionCallsName is the file, beside the fake script, to
// which the fake appends one line per `--version` invocation.
const recycleFakeVersionCallsName = "version-calls"

// recycleFakeVersionCalls counts the fake's `--version` invocations
// so far (zero when it never ran).
func recycleFakeVersionCalls(t *testing.T, fx *recycleFixture) int {
	t.Helper()
	if fx.fakeVersionCalls == "" {
		t.Fatal("fixture has no fake agy version-call log")
	}
	data, err := os.ReadFile(fx.fakeVersionCalls)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("read fake agy version-call log: %v", err)
	}
	return strings.Count(string(data), "\n")
}

// newRecycleFakeFixture is an empty fixture over the versioned fake
// physical agy command (answering --version per probe) and an empty
// temp account home.
func newRecycleFakeFixture(t *testing.T, probe recycleFakeProbe) *recycleFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake agy rehearsal requires a POSIX python3")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skipf("python3 not on PATH: %v", err)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-agy")
	src := recycleFakeAgyScript
	if strings.Count(src, recycleFakeVersionKnob) != 1 {
		t.Fatal("fake agy script lost its FAKE_VERSION_FAILS knob")
	}
	if probe == recycleFakeProbeFails {
		src = strings.Replace(src, recycleFakeVersionKnob, "FAKE_VERSION_FAILS = True\n", 1)
	}
	if err := os.WriteFile(script, []byte(src), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatalf("chmod fake agy: %v", err)
	}
	fakeHome := filepath.Join(t.TempDir(), "fake-home")
	if err := os.MkdirAll(fakeHome, 0o755); err != nil {
		t.Fatalf("mkdir fake home: %v", err)
	}
	fx := newRecycleFixture(t, script, fakeHome, "fake-model", "low")
	fx.fakeVersionCalls = filepath.Join(dir, recycleFakeVersionCallsName)
	return fx
}

// recycleFakeAgyScript is a minimal ACP-speaking physical process. It
// reports agy 1.6.4 on ACP initialize (agentInfo.version) like a real
// agy at or above the exec cutover's verified version. `--version`
// appends a line to version-calls beside the script and prints 1.6.4,
// or, with FAKE_VERSION_FAILS (recycleFakeProbeFails), exits 3 with no
// stdout so the runner's pre-launch probe fails. It mirrors real
// agy MCP registration semantics: a server name reoffered with different
// auth is registered under a suffixed effective name (double hash) and
// handshaken over HTTP, while the same name+auth tuple reuses the cached
// registration with zero new HTTP. session/close does not deregister.
// Every session/new gets a unique session id, session/resume keeps the
// offered one, and a prompt calls through its own session's latest
// registration (name and credential), never another session's or a
// stale one. Through an exact (unsuffixed) registration a prompt first
// asks session/request_permission like agy 1.5.10 and calls the tool
// only when ws selects the allow option; its tool frames carry
// formatted mcp_<effective>_ names and "Run " display titles.
const recycleFakeAgyScript = `#` + `!/usr/bin/env python3
import os, sys, json, re, hashlib, urllib.request, collections

FAKE_VERSION = "1.6.4"
FAKE_VERSION_FAILS = False
servers = {}   # effective name -> (url, auth)
by_name = {}   # offered name -> (url, auth, effective name)
sessions = {}  # session id -> effective name of its latest registration
session_params = {}  # session id -> its latest session/new|resume params
next_session = [0]

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def http_mcp(url, auth, method, params=None, notify=False):
    body = {"jsonrpc": "2.0", "method": method}
    if not notify:
        body["id"] = 1
    if params is not None:
        body["params"] = params
    req = urllib.request.Request(url, data=json.dumps(body).encode(), method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json, text/event-stream")
    if auth:
        req.add_header("Authorization", auth)
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            raw = resp.read().decode()
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
    return json.loads(raw) if raw.strip() else {}

def server_auth(srv):
    headers = srv.get("headers") or []
    if isinstance(headers, dict):
        for k, v in headers.items():
            if k.lower() == "authorization":
                return v
        return ""
    for h in headers:
        if isinstance(h, dict) and h.get("name", "").lower() == "authorization":
            return h.get("value", "")
    return ""

def handshake(url, auth):
    http_mcp(url, auth, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "fake-agy", "version": FAKE_VERSION}})
    http_mcp(url, auth, "notifications/initialized", notify=True)
    http_mcp(url, auth, "tools/list", {})

def register(mcp_servers):
    eff = None
    for srv in mcp_servers or []:
        name = srv.get("name", "")
        url = srv.get("url", "")
        auth = server_auth(srv)
        cur = by_name.get(name)
        if cur is not None and cur[0] == url and cur[1] == auth:
            eff = cur[2]
            continue
        if cur is not None:
            eff = name + "_" + hashlib.sha256(auth.encode()).hexdigest()[:8]
        else:
            eff = name
        if eff not in servers:
            handshake(url, auth)
            servers[eff] = (url, auth)
        by_name[name] = (url, auth, eff)
    return eff

def find_session_key(*texts):
    for text in texts:
        if not text:
            continue
        m = re.search(r'session_key["\s:=]*"?([A-Za-z0-9][A-Za-z0-9_\-]{7,})', text)
        if m:
            return m.group(1)
    return None

def prompt_text(params):
    p = params.get("prompt")
    if isinstance(p, str):
        return p
    if isinstance(p, list):
        parts = []
        for item in p:
            if isinstance(item, dict):
                parts.append(item.get("text", ""))
            elif isinstance(item, str):
                parts.append(item)
        return "\n".join(parts)
    return ""

pending = collections.deque()  # frames read while awaiting a reply
next_perm = [0]

def read_msg():
    if pending:
        return pending.popleft()
    while True:
        line = sys.stdin.readline()
        if not line:
            return None
        line = line.strip()
        if not line:
            continue
        try:
            return json.loads(line)
        except Exception:
            continue

def await_response(rid):
    while True:
        line = sys.stdin.readline()
        if not line:
            return None
        try:
            msg = json.loads(line.strip())
        except Exception:
            continue
        if "method" not in msg and msg.get("id") == rid:
            return msg
        pending.append(msg)

# request_permission asks the client (ws's ACP mapper, through the mux
# router) like agy 1.5.10 (agy-1.5.10-hosted-lead.jsonl:175): the
# effective alias-prefixed name plus its "Run " display title, and the
# blob with the effective ServerName. Only the allow option proceeds.
def request_permission(sid, tool_name, blob):
    next_perm[0] += 1
    rid = "fake-perm-%d" % next_perm[0]
    send({"jsonrpc": "2.0", "id": rid, "method": "session/request_permission", "params": {"sessionId": sid, "toolCall": {"sessionUpdate": "tool_call", "toolCallId": "call-fs-write", "name": tool_name, "title": "Run " + tool_name, "kind": "other", "status": "pending", "args": blob, "rawInput": blob}, "options": [{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}]}})
    resp = await_response(rid) or {}
    outcome = (resp.get("result") or {}).get("outcome") or {}
    return outcome.get("outcome") == "selected" and outcome.get("optionId") == "allow"

def handle_prompt(sid, params):
    text = prompt_text(params)
    m = re.search(r'write the file (\S+) .*?exact content "([^"]+)"', text, re.S)
    if not m:
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "fake-agy: unrecognized prompt"}}}})
        return {"stopReason": "end_turn"}
    fname, token = m.group(1), m.group(2)
    eff = sessions.get(sid)
    if eff is None or eff not in servers:
        return {"stopReason": "end_turn"}
    url, auth = servers[eff]
    args = {"path": fname, "content": token}
    key = find_session_key(text)
    if key:
        args["session_key"] = key
    blob = {"ServerName": eff, "ToolName": "fs.write", "Arguments": dict(args)}
    # Formatted names: the tool_call carries name + "Run " display title
    # (the router rewrites only the first nonempty one), the final
    # tool_call_update a title alone in the sanitized spelling.
    tool_name = "mcp_" + eff + "_fs.write"
    send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "tool_call", "toolCallId": "call-fs-write", "name": tool_name, "title": "Run " + tool_name, "kind": "other", "status": "pending", "rawInput": blob, "args": blob}}})
    # The suffixed (double-hash) registration keeps its prompt-free path
    # so the cold rotation case stays unchanged.
    if eff in by_name and not request_permission(sid, tool_name, blob):
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call-fs-write", "title": "mcp_" + eff + "_fs_write", "status": "failed"}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "fake-agy: permission denied"}}}})
        return {"stopReason": "end_turn"}
    result = http_mcp(url, auth, "tools/call", {"name": "fs.write", "arguments": args})
    if "session_key" in json.dumps(result) and "session_key" not in args:
        key = find_session_key(session_params.get(sid, ""), text)
        if key:
            args["session_key"] = key
            blob = {"ServerName": eff, "ToolName": "fs.write", "Arguments": dict(args)}
            result = http_mcp(url, auth, "tools/call", {"name": "fs.write", "arguments": args})
    send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call-fs-write", "title": "mcp_" + eff + "_fs_write", "status": "completed", "rawInput": blob, "args": blob}}})
    cut1, cut2 = len(token) // 3, 2 * len(token) // 3
    for part in (token[:cut1], token[cut1:cut2], token[cut2:]):
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": part}}}})
    return {"stopReason": "end_turn"}

def main():
    argv = sys.argv[1:]
    if "--version" in argv or "version" in argv:
        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "version-calls"), "a") as f:
            f.write("1\n")
        if FAKE_VERSION_FAILS:
            sys.stderr.write("fake-agy: --version unavailable\n")
            sys.exit(3)
        print(FAKE_VERSION)
        return
    if "models" in argv and "acp" not in argv:
        print("fake-model\tFake")
        return
    while True:
        msg = read_msg()
        if msg is None:
            break
        method = msg.get("method", "")
        mid = msg.get("id")
        params = msg.get("params") or {}
        if method == "initialize":
            if mid is not None:
                send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1, "agentInfo": {"name": "agy", "version": FAKE_VERSION}, "agentCapabilities": {"sessionCapabilities": {"resume": {}}}}})
        elif method in ("session/new", "session/resume"):
            if method == "session/new":
                next_session[0] += 1
                sid = "fake-session-%d-%d" % (os.getpid(), next_session[0])
            else:
                sid = params.get("sessionId") or ""
                if not sid:
                    if mid is not None:
                        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "session/resume needs a sessionId"}})
                    continue
            session_params[sid] = json.dumps(params)
            sessions[sid] = register(params.get("mcpServers") or [])
            if mid is not None:
                send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": sid, "modes": {"currentModeId": "default", "availableModes": [{"id": "default", "name": "default"}]}, "models": {"currentModelId": "fake-model", "availableModels": [{"modelId": "fake-model"}]}}})
        elif method == "session/prompt":
            result = handle_prompt(params.get("sessionId") or "", params)
            if mid is not None:
                send({"jsonrpc": "2.0", "id": mid, "result": result})
        elif method in ("session/close", "session/set_mode", "session/set_config_option", "session/set_model", "session/cancel"):
            if mid is not None:
                send({"jsonrpc": "2.0", "id": mid, "result": {}})
        elif mid is not None:
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "unknown method"}})

main()
`
