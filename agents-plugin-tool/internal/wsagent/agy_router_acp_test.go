package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// silentACPWireChild records every line the real acpProcess writes to the
// wire, so a test can inspect the exact permission response a silent
// router answer produces.
type silentACPWireChild struct {
	mu    sync.Mutex
	lines []string
	err   error
}

func (c *silentACPWireChild) name() string { return "agy-wire-test" }

func (c *silentACPWireChild) write(line []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.lines = append(c.lines, string(line))
	return nil
}

func (c *silentACPWireChild) kill() {}

func (c *silentACPWireChild) stop(exited <-chan struct{}) {}

func (c *silentACPWireChild) setErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

func (c *silentACPWireChild) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

func (c *silentACPWireChild) hasResponse(rawID string) bool {
	for _, line := range c.snapshot() {
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal([]byte(line), &msg) == nil && strings.Trim(string(msg.ID), `"`) == rawID {
			return true
		}
	}
	return false
}

// silentACPWireOutcome waits (unified wait criteria) for the wire response
// to rawID and returns its outcome kind and selected option id.
func silentACPWireOutcome(t *testing.T, child *silentACPWireChild, rawID string) (outcome, option string) {
	t.Helper()
	wstestutil.Wait(t, "wire permission response "+rawID, func() (bool, string) {
		return child.hasResponse(rawID), fmt.Sprintf("lines=%q", child.snapshot())
	})
	for _, line := range child.snapshot() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Result struct {
				Outcome struct {
					Outcome  string `json:"outcome"`
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil || strings.Trim(string(msg.ID), `"`) != rawID {
			continue
		}
		return msg.Result.Outcome.Outcome, msg.Result.Outcome.OptionID
	}
	t.Fatalf("no wire response for %s in %q", rawID, child.snapshot())
	return "", ""
}

// newSilentACPWireFixture builds a real acpProcess over a recording child,
// a mapper, and a silent conv whose handler sees tools as its actual
// post-filter allowlist.
func newSilentACPWireFixture(replyID string, tools []string) (*conv, *acpProcess, *acpMapper, *silentACPWireChild) {
	m := newAgyMapper("s")
	sp := newStreamProcess(m, acpProtocol{})
	child := &silentACPWireChild{}
	sp.child = child
	p := &acpProcess{streamProcess: sp, m: m, epoch: "test"}
	r := &Runner{opts: Options{
		Log: io.Discard,
		Backends: map[string]BackendRegistration{BackendClaude: {ExecCutover: &ExecCutoverSupport{
			RejectTools:       []string{agyCommandTool},
			SilentRouterAllow: agySilentRouterAllow,
		}}},
	}}
	c := &conv{r: r, proc: p, id: replyID}
	c.rec.Backend = BackendClaude
	c.rec.ReplyID = replyID
	c.silent = &silentReport{}
	c.workerAllowedTools = slices.Clone(tools)
	return c, p, m, child
}

// silentACPRequest feeds one real session/request_permission line through
// the mapper and returns the approval event it produces for the silent
// loop.
func silentACPRequest(t *testing.T, m *acpMapper, rawID, toolCallID, name, kind, args, options string) ApprovalRequest {
	t.Helper()
	line := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"s","toolCall":{"toolCallId":%q,"name":%q,"kind":%q,"title":%q,"args":%s},"options":%s},"id":%q}`,
		toolCallID, name, kind, "Run "+name, args, options, rawID)
	rr := &agyRun{m: m, answers: map[string]controlAnswer{}}
	for _, ev := range m.mapLine([]byte(line), rr) {
		if ev.Approval != nil {
			return *ev.Approval
		}
	}
	t.Fatalf("no approval event for request %s", rawID)
	return ApprovalRequest{}
}

const silentACPAllowRejectOptions = `[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"deny-once","kind":"reject_once"},{"optionId":"allow-always","kind":"allow_always"}]`
const silentACPNoRejectOptions = `[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"allow-always","kind":"allow_always"}]`
const silentACPNoAllowOnceOptions = `[{"optionId":"allow-always","kind":"allow_always"},{"optionId":"deny-once","kind":"reject_once"}]`

func wrapperArgs(server, tool string) string {
	raw, _ := json.Marshal(map[string]any{"ServerName": server, "ToolName": tool, "Arguments": map[string]any{}})
	return string(raw)
}

// TestAgySilentRouterACPWire drives a real ACP permission request through
// the mapper into the silent router seam and asserts the exact wire
// response: allow_once / reject_once selection, the cancelled fallback
// when no reject_once is offered (with the turn continuing on the same
// process), and no false success when the fallback cannot be written.
func TestAgySilentRouterACPWire(t *testing.T) {
	t.Parallel()
	const replyID = "reply-wire-1"
	alias := acpshard.MCPReplyAlias(replyID)
	for _, tc := range []struct {
		name        string
		tools       []string
		toolName    string
		kind        string
		args        string
		options     string
		wantOutcome string
		wantOption  string
	}{
		{"allow wrapper canonical", routerExploreTools, "call_mcp_tool", "execute", wrapperArgs("ws", "fs.read"), silentACPAllowRejectOptions, "selected", "allow-once"},
		{"allow wrapper sanitized", routerExploreTools, "call_mcp_tool", "execute", wrapperArgs("ws", "fs_read"), silentACPAllowRejectOptions, "selected", "allow-once"},
		{"allow wrapper exact alias server", routerExploreTools, "call_mcp_tool", "execute", wrapperArgs(alias, "fs.read"), silentACPAllowRejectOptions, "selected", "allow-once"},
		{"reject board tool on explore", routerExploreTools, "call_mcp_tool", "execute", wrapperArgs("ws", "whiteboard.update"), silentACPAllowRejectOptions, "selected", "deny-once"},
		{"reject bare canonical direct", routerExploreTools, "fs.read", "other", `{}`, silentACPAllowRejectOptions, "selected", "deny-once"},
		{"allow board direct sanitized", boardSidecarPrivateWSTools, "mcp_ws_whiteboard_update", "other", `{}`, silentACPAllowRejectOptions, "selected", "allow-once"},
		{"allow board direct dotted", boardSidecarPrivateWSTools, "mcp_ws_whiteboard.update", "other", `{}`, silentACPAllowRejectOptions, "selected", "allow-once"},
		{"allow board direct mux alias", boardSidecarPrivateWSTools, "mcp_" + alias + "_whiteboard_update", "other", `{}`, silentACPAllowRejectOptions, "selected", "allow-once"},
		{"allow native read", routerExploreTools, "read_file", "read", `{}`, silentACPAllowRejectOptions, "selected", "allow-once"},
		{"reject shell", routerExploreTools, agyCommandTool, "execute", `{"Command":"echo x"}`, silentACPAllowRejectOptions, "selected", "deny-once"},
		{"reject unknown read kind", routerExploreTools, "frobnicate", "read", `{}`, silentACPAllowRejectOptions, "selected", "deny-once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, m, child := newSilentACPWireFixture(replyID, tc.tools)
			req := silentACPRequest(t, m, "1", "tc1", tc.toolName, tc.kind, tc.args, tc.options)
			c.routerEvent(Event{Approval: &req})
			outcome, option := silentACPWireOutcome(t, child, "1")
			if outcome != tc.wantOutcome || option != tc.wantOption {
				t.Fatalf("wire outcome = %q/%q, want %q/%q (lines %q)", outcome, option, tc.wantOutcome, tc.wantOption, child.snapshot())
			}
		})
	}

	t.Run("denied without reject_once sends cancelled and the turn continues", func(t *testing.T) {
		c, _, m, child := newSilentACPWireFixture(replyID, routerExploreTools)
		req := silentACPRequest(t, m, "1", "tc-shell", agyCommandTool, "execute", `{"Command":"echo x"}`, silentACPNoRejectOptions)
		c.routerEvent(Event{Approval: &req})
		outcome, option := silentACPWireOutcome(t, child, "1")
		if outcome != "cancelled" || option != "" {
			t.Fatalf("wire outcome = %q/%q, want cancelled with no option (lines %q)", outcome, option, child.snapshot())
		}
		// Continuation: the same process answers the next prompt normally.
		req2 := silentACPRequest(t, m, "2", "tc-read", "read_file", "read", `{}`, silentACPAllowRejectOptions)
		c.routerEvent(Event{Approval: &req2})
		outcome, option = silentACPWireOutcome(t, child, "2")
		if outcome != "selected" || option != "allow-once" {
			t.Fatalf("continuation wire outcome = %q/%q, want selected/allow-once (lines %q)", outcome, option, child.snapshot())
		}
	})

	t.Run("allowed without allow_once stays unhandled with no wire answer", func(t *testing.T) {
		c, _, m, child := newSilentACPWireFixture(replyID, routerExploreTools)
		req := silentACPRequest(t, m, "1", "tc1", "call_mcp_tool", "execute", wrapperArgs("ws", "fs.read"), silentACPNoAllowOnceOptions)
		if c.handleSilentRouterApproval(req) {
			t.Fatal("allowed prompt without allow_once was handled")
		}
		if lines := child.snapshot(); len(lines) != 0 {
			t.Fatalf("wire lines = %q, want none (no cancelled fallback for an allow)", lines)
		}
	})

	t.Run("cancelled fallback write failure is not a handled success", func(t *testing.T) {
		c, _, m, child := newSilentACPWireFixture(replyID, routerExploreTools)
		req := silentACPRequest(t, m, "1", "tc-shell", agyCommandTool, "execute", `{"Command":"echo x"}`, silentACPNoRejectOptions)
		child.setErr(errors.New("wire down"))
		if c.handleSilentRouterApproval(req) {
			t.Fatal("failed cancelled fallback was reported handled")
		}
		if lines := child.snapshot(); len(lines) != 0 {
			t.Fatalf("wire lines = %q, want none recorded for the failed write", lines)
		}
	})

	t.Run("stale approval cannot be cancelled", func(t *testing.T) {
		c, p, _, child := newSilentACPWireFixture(replyID, routerExploreTools)
		stale := ApprovalRequest{ID: "tc-stale", Tool: agyCommandTool, Kind: "execute"}
		if err := p.cancelPendingApproval(stale); !errors.Is(err, errNoApprovalAnswer) {
			t.Fatalf("cancelPendingApproval(stale) err = %v, want errNoApprovalAnswer", err)
		}
		if c.handleSilentRouterApproval(stale) {
			t.Fatal("stale denied prompt was handled")
		}
		if lines := child.snapshot(); len(lines) != 0 {
			t.Fatalf("wire lines = %q, want none for a stale request", lines)
		}
	})
}

// TestAgyPermissionFallbackACPOrdinaryPreserved pins that the cancelled
// fallback leaves ordinary AnswerApproval untouched: once-only selection
// (never always) on the wire, and stale answers still fail with
// errNoApprovalAnswer writing nothing.
func TestAgyPermissionFallbackACPOrdinaryPreserved(t *testing.T) {
	t.Parallel()
	_, p, m, child := newSilentACPWireFixture("reply-wire-2", routerExploreTools)

	req := silentACPRequest(t, m, "1", "tc1", "read_file", "read", `{}`, silentACPAllowRejectOptions)
	if err := p.AnswerApproval(req, true, ""); err != nil {
		t.Fatal(err)
	}
	if outcome, option := silentACPWireOutcome(t, child, "1"); outcome != "selected" || option != "allow-once" {
		t.Fatalf("ordinary allow outcome = %q/%q, want selected/allow-once", outcome, option)
	}

	req2 := silentACPRequest(t, m, "2", "tc2", agyCommandTool, "execute", `{"Command":"echo x"}`, silentACPAllowRejectOptions)
	if err := p.AnswerApproval(req2, false, ""); err != nil {
		t.Fatal(err)
	}
	if outcome, option := silentACPWireOutcome(t, child, "2"); outcome != "selected" || option != "deny-once" {
		t.Fatalf("ordinary deny outcome = %q/%q, want selected/deny-once", outcome, option)
	}

	stale := ApprovalRequest{ID: "tc-stale", Tool: "read_file"}
	if err := p.AnswerApproval(stale, true, ""); !errors.Is(err, errNoApprovalAnswer) {
		t.Fatalf("stale ordinary answer err = %v, want errNoApprovalAnswer", err)
	}
	if lines := child.snapshot(); len(lines) != 2 {
		t.Fatalf("wire lines = %q, want exactly the two ordinary answers", lines)
	}
}
