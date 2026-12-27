package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestAgySilentRouterAliasPin pins the shared exact-alias derivation: the
// alias for reply-6574-pin is the value the mux router itself seeds and
// rewrites.
func TestAgySilentRouterAliasPin(t *testing.T) {
	t.Parallel()
	if got := acpshard.MCPReplyAlias("reply-6574-pin"); got != "ws_a28f1e5d" {
		t.Fatalf("MCPReplyAlias(reply-6574-pin) = %q, want ws_a28f1e5d", got)
	}
	a, b := acpshard.MCPReplyAlias("reply-a"), acpshard.MCPReplyAlias("reply-b")
	if a == b || a == "ws" || len(a) != len("ws_")+8 {
		t.Fatalf("aliases must be session-specific ws_<8hex>: %q %q", a, b)
	}
}

func TestAgySilentRouterAllow(t *testing.T) {
	t.Parallel()
	const replyID = "reply-6574-pin"
	alias := acpshard.MCPReplyAlias(replyID)
	other := acpshard.MCPReplyAlias("someone-else")
	wrapper := func(server, tool string) ApprovalRequest {
		raw, _ := json.Marshal(map[string]any{"ServerName": server, "ToolName": tool})
		return ApprovalRequest{Tool: "call_mcp_tool", Kind: "execute", Input: raw}
	}
	cases := []struct {
		name    string
		replyID string
		tools   []string
		req     ApprovalRequest
		want    bool
	}{
		// Permitted ws MCP in the role's own set, every supported spelling.
		{"wrapper ws explore", replyID, routerExploreTools, wrapper("ws", "fs.read"), true},
		{"wrapper ws board", replyID, boardSidecarPrivateWSTools, wrapper("ws", "whiteboard.update"), true},
		{"wrapper exact alias server", replyID, routerExploreTools, wrapper(alias, "fs.read"), true},
		{"wrapper lowercase fields", replyID, routerExploreTools, ApprovalRequest{Tool: "call_mcp_tool", Input: json.RawMessage(`{"serverName":"ws","toolName":"fs.grep"}`)}, true},
		{"wrapper code symbols", replyID, routerExploreTools, wrapper("ws", "code.symbols"), true},
		{"direct bare canonical refused", replyID, routerExploreTools, ApprovalRequest{Tool: "fs.read"}, false},
		{"direct bare sanitized refused", replyID, routerExploreTools, ApprovalRequest{Tool: "fs_read"}, false},
		{"direct sanitized prefixed", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_fs_read", Kind: "execute"}, true},
		{"direct dotted prefixed", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_fs.read"}, true},
		{"direct exact alias sanitized", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_" + alias + "_fs_read"}, true},
		{"direct exact alias dotted", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_" + alias + "_fs.read"}, true},
		{"direct exact alias board", replyID, boardSidecarPrivateWSTools, ApprovalRequest{Tool: "mcp_" + alias + "_whiteboard_update"}, true},
		// Native read-only and web research.
		{"native read", replyID, routerExploreTools, ApprovalRequest{Tool: "view_file", Kind: "read"}, true},
		{"native read by name think kind", replyID, routerExploreTools, ApprovalRequest{Tool: "read_file", Kind: "think"}, true},
		{"unknown read kind", replyID, routerExploreTools, ApprovalRequest{Tool: "frobnicate", Kind: "read"}, false},
		{"unknown search kind", replyID, routerExploreTools, ApprovalRequest{Tool: "frobnicate", Kind: "search"}, false},
		{"unknown think kind", replyID, routerExploreTools, ApprovalRequest{Tool: "frobnicate", Kind: "think"}, false},
		{"wrong role direct read kind", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_whiteboard_update", Kind: "read"}, false},
		{"wrong server direct search kind", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_evil_fs_read", Kind: "search"}, false},
		{"delete kind named read", replyID, routerExploreTools, ApprovalRequest{Tool: "read_file", Kind: "delete"}, false},
		{"move kind direct mcp", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_fs_read", Kind: "move"}, false},
		{"delete kind wrapper", replyID, routerExploreTools, func() ApprovalRequest { r := wrapper("ws", "fs.read"); r.Kind = "delete"; return r }(), false},
		{"native search kind", replyID, routerExploreTools, ApprovalRequest{Tool: "grep_search", Kind: "search"}, true},
		{"web research", replyID, routerExploreTools, ApprovalRequest{Tool: "search_web", Kind: "fetch"}, true},
		// Native mutating operations are always refused.
		{"shell", replyID, routerExploreTools, ApprovalRequest{Tool: agyCommandTool, Kind: "execute"}, false},
		{"subagent", replyID, routerExploreTools, ApprovalRequest{Tool: agyInvokeSubagentTool, Kind: "execute"}, false},
		{"bash", replyID, routerExploreTools, ApprovalRequest{Tool: "bash", Kind: "execute"}, false},
		{"edit kind", replyID, routerExploreTools, ApprovalRequest{Tool: "frobnicate", Kind: "edit"}, false},
		{"edit kind named read", replyID, routerExploreTools, ApprovalRequest{Tool: "read_file", Kind: "edit"}, false},
		// Wrapper strictness: wrong server, wrong role, wrong tool.
		{"wrapper wrong server", replyID, routerExploreTools, wrapper("evil", "fs.read"), false},
		{"wrapper arbitrary hex server", replyID, routerExploreTools, wrapper("ws_deadbeef", "fs.read"), false},
		{"wrapper other session alias", replyID, routerExploreTools, wrapper(other, "fs.read"), false},
		{"wrapper sanitized tool name", replyID, routerExploreTools, wrapper("ws", "fs_read"), true},
		{"wrapper sanitized board tool", replyID, boardSidecarPrivateWSTools, wrapper("ws", "whiteboard_update"), true},
		{"wrapper arbitrary underscore spelling", replyID, routerExploreTools, wrapper("ws", "fs__read"), false},
		{"wrapper shell tool outside role", replyID, routerExploreTools, wrapper("ws", "exec.shell"), false},
		{"wrapper board tool on explore", replyID, routerExploreTools, wrapper("ws", "whiteboard.update"), false},
		{"wrapper explore tool on board", replyID, boardSidecarPrivateWSTools, wrapper("ws", "fs.read"), false},
		{"wrapper compact not private", replyID, boardSidecarPrivateWSTools, wrapper("ws", "compact"), false},
		{"wrapper empty input", replyID, routerExploreTools, ApprovalRequest{Tool: "call_mcp_tool"}, false},
		{"wrapper malformed input", replyID, routerExploreTools, ApprovalRequest{Tool: "call_mcp_tool", Input: json.RawMessage(`{`)}, false},
		{"wrapper missing tool", replyID, routerExploreTools, ApprovalRequest{Tool: "call_mcp_tool", Input: json.RawMessage(`{"ServerName":"ws"}`)}, false},
		{"wrapper no reply id alias server", "", routerExploreTools, wrapper(alias, "fs.read"), false},
		{"wrapper no reply id ws server", "", routerExploreTools, wrapper("ws", "fs.read"), true},
		// Direct-name strictness.
		{"direct arbitrary hex alias", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_deadbeef_fs_read"}, false},
		{"direct other session alias", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_" + other + "_fs_read"}, false},
		{"direct other server", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_other_fs_read"}, false},
		{"direct claude spelling", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp__ws__fs_read"}, false},
		{"direct tool outside role", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_fs_write"}, false},
		{"direct board tool on explore", replyID, routerExploreTools, ApprovalRequest{Tool: "mcp_ws_whiteboard_update"}, false},
		{"direct unknown execute", replyID, routerExploreTools, ApprovalRequest{Tool: "frobnicate", Kind: "execute"}, false},
		{"empty tool", replyID, routerExploreTools, ApprovalRequest{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := agySilentRouterAllow(tc.replyID, tc.req, tc.tools); got != tc.want {
				t.Fatalf("agySilentRouterAllow(%q, %+v, %v) = %v, want %v", tc.replyID, tc.req, tc.tools, got, tc.want)
			}
		})
	}
	for _, name := range agySilentNativeWriteTools {
		t.Run("native write "+name, func(t *testing.T) {
			if agySilentRouterAllow(replyID, ApprovalRequest{Tool: name, Kind: "edit"}, routerExploreTools) {
				t.Fatal("native write tool allowed")
			}
			if agySilentRouterAllow(replyID, ApprovalRequest{Tool: name}, boardSidecarPrivateWSTools) {
				t.Fatal("native write tool allowed for board role")
			}
		})
	}
}

// TestAgySilentRouterAnswerOnceOnly pins that an always-allow option is never
// selected for a silent prompt: the mapper answers *_once only, and a request
// offering only an always option cannot be answered at all.
func TestAgySilentRouterAnswerOnceOnly(t *testing.T) {
	t.Parallel()
	m := newAgyMapper("s")
	rr := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"toolCall":{"toolCallId":"c1","name":"call_mcp_tool"},"options":[{"optionId":"always","kind":"allow_always"},{"optionId":"once","kind":"allow_once"},{"optionId":"noalways","kind":"reject_always"},{"optionId":"no","kind":"reject_once"}]},"id":"1"}`), rr)
	if _, option, err := m.answerFor("c1", true); err != nil || option != "once" {
		t.Fatalf("allow = %q %v, want once", option, err)
	}
	if _, option, err := m.answerFor("c1", false); err != nil || option != "no" {
		t.Fatalf("deny = %q %v, want reject_once option no", option, err)
	}
	m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"toolCall":{"toolCallId":"c2","name":"call_mcp_tool"},"options":[{"optionId":"always","kind":"allow_always"}]},"id":"2"}`), rr)
	if _, option, err := m.answerFor("c2", true); err == nil || option == "always" {
		t.Fatalf("always-only allow = %q %v, want refusal", option, err)
	}
}

// silentAnswer is one recorded permission answer at the process boundary.
type silentAnswer struct {
	req   ApprovalRequest
	allow bool
}

// silentAnswerProc is a fakeProc that also answers permission prompts,
// recording each answer instead of writing it to a wire.
type silentAnswerProc struct {
	*fakeProc
	mu        sync.Mutex
	answers   []silentAnswer
	err       error
	cancels   []ApprovalRequest
	cancelErr error
}

func (p *silentAnswerProc) AnswerApproval(req ApprovalRequest, allow bool, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers = append(p.answers, silentAnswer{req: req, allow: allow})
	return p.err
}

func (p *silentAnswerProc) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

// cancelPendingApproval implements pendingApprovalCanceller for the spy:
// it records the fallback attempt and reports cancelErr.
func (p *silentAnswerProc) cancelPendingApproval(req ApprovalRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancels = append(p.cancels, req)
	return p.cancelErr
}

func (p *silentAnswerProc) setCancelErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancelErr = err
}

func (p *silentAnswerProc) waitCancels(t *testing.T, n int) []ApprovalRequest {
	t.Helper()
	wstestutil.Wait(t, "silent permission cancels", func() (bool, string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.cancels) >= n, fmt.Sprintf("cancels=%d want >=%d", len(p.cancels), n)
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.cancels)
}

func (p *silentAnswerProc) waitAnswers(t *testing.T, n int) []silentAnswer {
	t.Helper()
	wstestutil.Wait(t, "silent permission answers", func() (bool, string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.answers) >= n, fmt.Sprintf("answers=%d want >=%d", len(p.answers), n)
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.answers)
}

// silentAnswerBackend wraps the fixture backend so silent processes record
// permission answers. Starts still land on the inner fake backend the
// fixture helpers inspect.
type silentAnswerBackend struct {
	*fakeBackend
	mu    sync.Mutex
	procs []*silentAnswerProc
}

func (b *silentAnswerBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.fakeBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	var fp *fakeProc
	switch proc := p.(type) {
	case *fakeProc:
		fp = proc
	case fakeSteerProc: // the shared fixture backend steers its processes
		fp = proc.fakeProc
	default:
		return p, nil
	}
	sp := &silentAnswerProc{fakeProc: fp}
	b.mu.Lock()
	b.procs = append(b.procs, sp)
	b.mu.Unlock()
	return sp, nil
}

func (b *silentAnswerBackend) lastProc(t *testing.T) *silentAnswerProc {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.procs) == 0 {
		t.Fatal("no silent answer process started")
	}
	return b.procs[len(b.procs)-1]
}

// newAgySilentFixture mirrors newSilentFixtureWithCutover but registers the
// real adapter handler (with a rejected native shell tool) plus
// auto-approval everywhere, so tests prove the silent seam decides on its
// own: the role profile carries no exec.shell, and neither worker
// auto-approval nor the cutover auto-approve may admit a native shell,
// subagent or edit prompt.
func newAgySilentFixture(t *testing.T) (*silentFixture, *silentAnswerBackend) {
	t.Helper()
	store := admissionStore(t)
	answers := &silentAnswerBackend{}
	h, got := agentHarness(t, func(o *Options) {
		reg := o.Backends[BackendClaude]
		inner, ok := reg.Backend.(*fakeBackend)
		if !ok {
			t.Fatalf("fixture backend = %T, want *fakeBackend", reg.Backend)
		}
		answers.fakeBackend = inner
		reg.Backend = answers
		reg.WorkerAutoApprove = true
		reg.ExecCutover = &ExecCutoverSupport{
			RejectTools:       []string{agyCommandTool},
			SilentRouterAllow: agySilentRouterAllow,
			AutoApprove:       func(Record, ApprovalRequest) bool { return true },
		}
		reg.LeadProfile = "lead-claude"
		reg.PermissionModes = []string{"auto", "default"}
		o.Backends[BackendClaude] = reg
		o.Holders = newFakeHolders(t)
		o.LeadKeys = &fakeLeadKeys{}
		o.WorkerDirectTools = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) ([]string, error) {
			return nil, fmt.Errorf("ordinary discovery requires a registered session")
		}
		o.ChildMailStore = func() wsmailbox.Store { return store }
	})
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{Model: "claude-large"})
	if err != nil {
		t.Fatal(err)
	}
	return &silentFixture{h, h.runner.resident(st.ID).record(), got}, answers
}

// TestRouterSilentAgyPermissions drives the real silent loop: prompted
// operations are answered at the router seam, refusals continue the turn,
// and promptless native violations still fail it.
func TestRouterSilentAgyPermissions(t *testing.T) {
	wrapper := func(server, tool string) ApprovalRequest {
		raw, _ := json.Marshal(map[string]any{"ServerName": server, "ToolName": tool})
		return ApprovalRequest{Tool: "call_mcp_tool", Kind: "execute", Input: raw}
	}
	for _, tc := range []struct {
		name        string
		req         ApprovalRequest
		allow       bool
		failErr     bool // AnswerApproval cannot build the answer (errNoApprovalAnswer)
		cancelled   bool // denied + failErr, but the cancelled fallback succeeds: turn continues
		cancelFails bool // denied + failErr, and the cancelled fallback write fails: turn must fail
	}{
		{"shell denied despite autoapprove", ApprovalRequest{ID: "tc1", Tool: agyCommandTool, Kind: "execute", Input: json.RawMessage(`{"Command":"rm -rf x"}`)}, false, false, false, false},
		{"subagent denied", ApprovalRequest{ID: "tc1", Tool: agyInvokeSubagentTool, Kind: "execute"}, false, false, false, false},
		{"edit denied", ApprovalRequest{ID: "tc1", Tool: "edit_file", Kind: "edit"}, false, false, false, false},
		{"native write denied", ApprovalRequest{ID: "tc1", Tool: "write_file"}, false, false, false, false},
		{"wrapper wrong server denied", func() ApprovalRequest { r := wrapper("evil", "fs.read"); r.ID = "tc1"; return r }(), false, false, false, false},
		{"wrapper wrong role denied", func() ApprovalRequest { r := wrapper("ws", "whiteboard.update"); r.ID = "tc1"; return r }(), false, false, false, false},
		{"wrapper allowed", func() ApprovalRequest { r := wrapper("ws", "fs.read"); r.ID = "tc1"; return r }(), true, false, false, false},
		{"wrapper sanitized allowed", func() ApprovalRequest { r := wrapper("ws", "fs_read"); r.ID = "tc1"; return r }(), true, false, false, false},
		{"direct mcp allowed", ApprovalRequest{ID: "tc1", Tool: "mcp_ws_fs_grep", Kind: "execute"}, true, false, false, false},
		{"native read allowed", ApprovalRequest{ID: "tc1", Tool: "read_file", Kind: "read"}, true, false, false, false},
		{"unanswerable fails closed", func() ApprovalRequest { r := wrapper("ws", "fs.read"); r.ID = "tc1"; return r }(), true, true, false, false},
		{"denied missing reject_once cancelled", ApprovalRequest{ID: "tc1", Tool: agyCommandTool, Kind: "execute"}, false, true, true, false},
		{"denied missing reject_once cancel write fails", ApprovalRequest{ID: "tc1", Tool: agyCommandTool, Kind: "execute"}, false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, answers := newAgySilentFixture(t)
			w := f.explore(t)
			proc := answers.lastProc(t)
			if tc.failErr {
				proc.setErr(fmt.Errorf("no reject_once option: %w", errNoApprovalAnswer))
			}
			if tc.cancelFails {
				proc.setCancelErr(fmt.Errorf("wire down"))
			}
			w.p.events <- Event{Approval: &tc.req}
			got := proc.waitAnswers(t, 1)
			if len(got) != 1 || got[0].allow != tc.allow || got[0].req.ID != tc.req.ID {
				t.Fatalf("answers = %+v, want one allow=%v for %s", got, tc.allow, tc.req.ID)
			}
			// No persistent approval: the silent seam never records the
			// prompt as answered on the conversation record.
			if rec := w.c.record(); slices.Contains(rec.Answered, tc.req.ID) {
				t.Fatal("silent permission answer persisted an answered approval")
			}
			if tc.cancelled || tc.cancelFails {
				cancels := proc.waitCancels(t, 1)
				if len(cancels) != 1 || cancels[0].ID != tc.req.ID {
					t.Fatalf("cancels = %+v, want one cancel for %s", cancels, tc.req.ID)
				}
			}
			if tc.failErr && !tc.cancelled {
				silentReceipt(t, w.receipt, w.c.id, TurnFailed, "")
				f.gone(t, w)
				return
			}
			// Denied or allowed, the prompt is consumed and the turn
			// continues to a normal settlement.
			w.p.reply("evidence")
			silentReceipt(t, w.receipt, w.c.id, TurnDone, "evidence")
			f.runner.closeRouterExplore(w.c.id)
			f.gone(t, w)
		})
	}
	t.Run("promptless command fails", func(t *testing.T) {
		f, _ := newAgySilentFixture(t)
		w := f.explore(t)
		w.p.events <- Event{UnrequestedCommand: "tc-cmd"}
		silentReceipt(t, w.receipt, w.c.id, TurnFailed, "")
		f.gone(t, w)
	})
	t.Run("promptless subagent fails", func(t *testing.T) {
		f, _ := newAgySilentFixture(t)
		w := f.explore(t)
		w.p.events <- Event{UnrequestedSubagent: "tc-sub"}
		silentReceipt(t, w.receipt, w.c.id, TurnFailed, "")
		f.gone(t, w)
	})
	// A handled approval must not mask a fatal/alert/unrequested signal
	// riding on the same event: the combined event still fails the turn
	// and the prompt is not answered as if nothing else happened.
	for _, tc := range []struct {
		name string
		ev   func(req *ApprovalRequest) Event
	}{
		{"combined fatal", func(req *ApprovalRequest) Event { return Event{Approval: req, Fatal: errors.New("lost backend")} }},
		{"combined alert", func(req *ApprovalRequest) Event { return Event{Approval: req, Alert: &wslive.Notice{}} }},
		{"combined unrequested command", func(req *ApprovalRequest) Event { return Event{Approval: req, UnrequestedCommand: "tc-cmd"} }},
		{"combined unrequested subagent", func(req *ApprovalRequest) Event { return Event{Approval: req, UnrequestedSubagent: "tc-sub"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, answers := newAgySilentFixture(t)
			w := f.explore(t)
			proc := answers.lastProc(t)
			req := wrapper("ws", "fs.read")
			req.ID = "tc1"
			w.p.events <- tc.ev(&req)
			silentReceipt(t, w.receipt, w.c.id, TurnFailed, "")
			if got := proc.waitAnswersLen(); len(got) != 0 {
				t.Fatalf("combined event answered the prompt despite failing the turn: %+v", got)
			}
			f.gone(t, w)
		})
	}
}

// TestRouterSilentApprovalRoleTools pins the role tool sets at the handler:
// the board executor is authorized for its private ws surface (not the
// explorer's, and not the public compact), and vice versa.
func TestRouterSilentApprovalRoleTools(t *testing.T) {
	t.Parallel()
	spy := &silentAnswerProc{fakeProc: &fakeProc{events: make(chan Event, 1), sent: make(chan string, 1)}}
	r := &Runner{opts: Options{
		Log: io.Discard,
		Backends: map[string]BackendRegistration{BackendClaude: {ExecCutover: &ExecCutoverSupport{
			RejectTools:       []string{agyCommandTool},
			SilentRouterAllow: agySilentRouterAllow,
		}}},
	}}
	mkConv := func(board bool, tools []string) *conv {
		c := &conv{r: r, proc: spy, id: "worker1"}
		c.rec.Backend = BackendClaude
		c.rec.ReplyID = "worker1"
		c.silent = &silentReport{}
		if board {
			c.silent.board = &boardRoute{}
		}
		// Seed the actual post-workflow-filter tool set the launch recorded;
		// nil in a case means the role's unfiltered list.
		if tools != nil {
			c.workerAllowedTools = slices.Clone(tools)
		} else if board {
			c.workerAllowedTools = slices.Clone(boardSidecarPrivateWSTools)
		} else {
			c.workerAllowedTools = slices.Clone(routerExploreTools)
		}
		return c
	}
	wrapper := func(server, tool string) ApprovalRequest {
		raw, _ := json.Marshal(map[string]any{"ServerName": server, "ToolName": tool})
		return ApprovalRequest{ID: "tc1", Tool: "call_mcp_tool", Kind: "execute", Input: raw}
	}
	for _, tc := range []struct {
		name  string
		board bool
		req   ApprovalRequest
		allow bool
		tools []string // post-filter override; nil uses the role list
	}{
		{"board whiteboard.update", true, wrapper("ws", "whiteboard.update"), true, nil},
		{"board fs.read denied", true, wrapper("ws", "fs.read"), false, nil},
		{"board compact denied", true, wrapper("ws", "compact"), false, nil},
		{"explore fs.read", false, wrapper("ws", "fs.read"), true, nil},
		{"explore whiteboard.update denied", false, wrapper("ws", "whiteboard.update"), false, nil},
		{"explore post-filter drops fs.read", false, wrapper("ws", "fs.read"), false, []string{"fs.grep", "tickets.query"}},
		{"explore post-filter keeps fs.grep sanitized", false, wrapper("ws", "fs_grep"), true, []string{"fs.grep"}},
		{"board post-filter sanitized update", true, wrapper("ws", "whiteboard_update"), true, []string{"whiteboard.update"}},
		{"board post-filter drops update", true, wrapper("ws", "whiteboard.update"), false, []string{"whiteboard.query"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(spy.waitAnswersLen())
			if !mkConv(tc.board, tc.tools).handleSilentRouterApproval(tc.req) {
				t.Fatal("approval not handled")
			}
			got := spy.waitAnswersLen()
			if len(got) != before+1 || got[before].allow != tc.allow {
				t.Fatalf("answers = %+v, want last allow=%v", got, tc.allow)
			}
		})
	}
	// A backend with no declared handler stays unhandled (fail-closed arm).
	r.opts.Backends[BackendClaude] = BackendRegistration{ExecCutover: &ExecCutoverSupport{RejectTools: []string{agyCommandTool}}}
	if mkConv(false, nil).handleSilentRouterApproval(wrapper("ws", "fs.read")) {
		t.Fatal("handlerless backend answered a silent prompt")
	}
}

func (p *silentAnswerProc) waitAnswersLen() []silentAnswer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.answers)
}
