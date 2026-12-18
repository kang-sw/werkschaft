package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// piAuditChild stands in for the process a streamProcess drives: it keeps
// what the mapper writes back (a stats request after a turn settles).
type piAuditChild struct {
	mu     sync.Mutex
	writes []string
}

func (c *piAuditChild) name() string { return "pi" }
func (c *piAuditChild) write(line []byte) error {
	c.mu.Lock()
	c.writes = append(c.writes, string(line))
	c.mu.Unlock()
	return nil
}
func (c *piAuditChild) kill()                {}
func (c *piAuditChild) stop(<-chan struct{}) {}

// piAuditCapture feeds lines through a real pirpcMapper and streamProcess
// with the audit tap attached, as a hosted worker's process runs, and returns
// what the sink received once capture has drained.
func piAuditCapture(t *testing.T, class wsaudit.SessionClass, sessionToken string, lines []string) []wsaudit.Envelope {
	t.Helper()
	sink := &memSink{}
	mapper := newPiRPCMapper("pi-sess", "", true)
	mapper.sessionToken = sessionToken
	p := newStreamProcess(mapper, pirpcProtocol{})
	p.child = &piAuditChild{}
	p.prepareAudit(StartSpec{audit: &auditTap{Session: wsaudit.Session{ID: "s1", Class: class}, Sink: sink}}, mapper)
	p.startAudit("proc-pirpc")
	if p.audit == nil {
		t.Fatal("prepareAudit did not attach the pi-rpc tap")
	}
	t.Cleanup(p.closeAudit)
	for _, line := range lines {
		p.feed([]byte(line), 0, false)
	}
	p.closeAudit()
	wstestutil.WaitSignal(t, "Pi audit drain", p.audit.done)
	return sink.events()
}

var piAuditSession = []string{
	`{"type":"agent_start"}`,
	`{"type":"turn_start"}`,
	`{"type":"message_start","message":{"role":"user","content":"fix the build"}}`,
	piAuditUserEnd,
	`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
	`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"on"}}`,
	piAuditAssistantEnd,
	piAuditToolStart,
	`{"type":"tool_execution_update","toolCallId":"call-1","partialResult":{}}`,
	piAuditToolEnd,
	`{"type":"turn_end","message":{"role":"assistant"},"toolResults":[]}`,
	`{"type":"turn_start"}`,
	piAuditFinalEnd,
	`{"type":"turn_end","message":{"role":"assistant"},"toolResults":[]}`,
	`{"type":"agent_end","messages":[{"role":"user"}],"willRetry":false}`,
	`{"type":"agent_settled","aborted":false}`,
	`{"type":"response","id":"wspi/stats/auto-1","command":"get_session_stats","success":true,"data":{}}`,
	`{"type":"compaction_start","reason":"threshold"}`,
	`{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false,"result":{"summary":"so far","tokensBefore":9000}}`,
	`{"type":"some_future_event","x":1}`,
}

// TestPiRPCAuditCapturesASessionEndToEnd runs a whole worker session through
// the real mapper and the capture tap and checks the stored record.
func TestPiRPCAuditCapturesASessionEndToEnd(t *testing.T) {
	t.Parallel()
	evs := piAuditCapture(t, wsaudit.SessionHostedChild, "", piAuditSession)
	if len(evs) == 0 {
		t.Fatal("nothing captured")
	}
	var prev uint64
	calls := map[string]bool{}
	for _, ev := range evs {
		if err := ev.Validate(); err != nil {
			t.Fatalf("%+v: %v", ev, err)
		}
		if ev.Harness != BackendPiRPC || ev.Session != "s1" {
			t.Fatalf("envelope = %+v", ev)
		}
		if ev.Seq <= prev {
			t.Fatalf("seq %d after %d: %+v", ev.Seq, prev, ev)
		}
		prev = ev.Seq
		if ev.Kind == wsaudit.KindToolCall {
			calls[ev.CallID] = true
		}
	}
	// The capture policy keeps the hidden harness events and drops the
	// visible conversation.
	for _, k := range []wsaudit.Kind{wsaudit.KindThinking, wsaudit.KindToolCall, wsaudit.KindToolResult, wsaudit.KindSystem, wsaudit.KindCompaction, wsaudit.KindOther} {
		if len(find(evs, ofKind(k))) == 0 {
			t.Errorf("no %s event captured", k)
		}
	}
	for _, k := range []wsaudit.Kind{wsaudit.KindUser, wsaudit.KindAssistantText} {
		if got := find(evs, ofKind(k)); len(got) > 0 {
			t.Errorf("%s captured: %.300v", k, got[0])
		}
	}
	for _, ev := range find(evs, ofKind(wsaudit.KindToolResult)) {
		if !calls[ev.CallID] {
			t.Errorf("tool result %q joins no captured call", ev.CallID)
		}
	}
	// The one unknown line is kept raw; nothing else is.
	other := find(evs, ofKind(wsaudit.KindOther))
	if len(other) != 1 || !strings.Contains(other[0].Raw, "some_future_event") {
		t.Errorf("raw lines = %+v", other)
	}

	tc := find(evs, ofKind(wsaudit.KindToolCall))
	if len(tc) != 1 || tc[0].Subkind != "bash" || tc[0].In != `{"command":"make"}` {
		t.Fatalf("tool calls = %+v", tc)
	}
	if req, _ := tc[0].Meta[wsaudit.MetaRequest].(map[string]any); req["id"] != "resp-1" {
		t.Errorf("tool call request = %+v", tc[0].Meta)
	}
	th := find(evs, ofKind(wsaudit.KindThinking))
	if len(th) != 1 || th[0].Out != "plan the fix" {
		t.Errorf("thinking = %+v", th)
	}
	// The second response's usage names the first as its predecessor, and the
	// cost reaches the record.
	var usages []wsaudit.Envelope
	for _, ev := range find(evs, ofKind(wsaudit.KindSystem)) {
		if ev.Subkind == "usage" {
			usages = append(usages, ev)
		}
	}
	if len(usages) != 2 {
		t.Fatalf("usage events = %+v", usages)
	}
	req, _ := usages[1].Meta[wsaudit.MetaRequest].(map[string]any)
	if req["id"] != "resp-2" || req["prev_id"] != "resp-1" {
		t.Errorf("request chain = %+v", usages[1].Meta)
	}
	if !strings.Contains(usages[0].Out, `"cost_usd":0.0123`) {
		t.Errorf("usage out = %q", usages[0].Out)
	}
	subs := map[string]bool{}
	for _, ev := range find(evs, ofKind(wsaudit.KindSystem)) {
		subs[ev.Subkind] = true
	}
	for _, want := range []string{"agent_start", "turn_start", "turn_end", "agent_end", "agent_settled", "compaction_start"} {
		if !subs[want] {
			t.Errorf("no system %s event; have %v", want, subs)
		}
	}
	comp := find(evs, ofKind(wsaudit.KindCompaction))
	if len(comp) != 1 || comp[0].Out != "so far" || comp[0].Meta["trigger"] != "auto" {
		t.Errorf("compaction = %+v", comp)
	}
}

func piAuditDiagnostics(evs []wsaudit.Envelope) []wsaudit.Envelope {
	return find(evs, func(ev wsaudit.Envelope) bool {
		return ev.Kind == wsaudit.KindSystem && (ev.Subkind == "error" || ev.Subkind == "interrupted")
	})
}

func TestPiRPCAuditDelayedAbortCapture(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/pi-abort-resume.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	const operation = "This operation was aborted"
	if len(lines) < 19 || !strings.Contains(lines[11], operation) || !strings.Contains(lines[15], `"command":"abort"`) {
		t.Fatal("expected fixture diagnostic and abort response at lines 12 and 16")
	}
	for _, tc := range []struct {
		name, diagnostic       string
		responseFirst, flagged bool
		want                   string
	}{
		{"fixture", operation, false, false, "observed"},
		{"fixture flagged", "Request aborted", false, true, "observed"},
		{"response first", "Request aborted", true, false, "observed"},
		{"response first flagged", operation, true, true, "observed"},
		{"near miss", "Request aborted by proxy", false, true, ""},
		{"provider despite abort", "quota exceeded", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settle := func(p *pirpcProcess) {
				for _, line := range lines[11:15] {
					if tc.flagged && line == `{"type":"agent_settled"}` {
						line = `{"type":"agent_settled","aborted":true}`
					}
					p.feed([]byte(strings.Replace(line, operation, tc.diagnostic, 1)), 0, false)
				}
			}
			p := newPiAbortStub(func(p *pirpcProcess, req pirpcEnvelope) {
				if req.Type != "abort" {
					t.Fatalf("unexpected RPC %q", req.Type)
				}
				if !tc.responseFirst {
					settle(p)
				}
				p.feed([]byte(strings.Replace(lines[15], `"ab"`, fmt.Sprintf("%q", req.ID), 1)), 0, false)
			})
			// The first agent_start append blocks the capture goroutine before
			// either diagnostic can be mapped. The stream keeps processing.
			sink := &memSink{block: make(chan struct{})}
			tap := &auditTap{Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedChild}, Sink: sink}
			p.prepareAudit(StartSpec{audit: tap}, p.m)
			p.startAudit("pi-abort")
			drain := sync.OnceFunc(func() {
				close(sink.block)
				p.finish(nil)
				wstestutil.WaitSignal(t, "delayed Pi audit drain", p.audit.done)
			})
			t.Cleanup(drain)
			for _, line := range lines[:11] {
				p.feed([]byte(line), 0, false)
			}
			if err := p.Interrupt(); err != nil {
				t.Fatal(err)
			}
			if tc.responseFirst {
				settle(p)
			}
			for _, line := range lines[16:19] {
				p.feed([]byte(line), 0, false)
			}
			p.feed([]byte(piAuditDiagnostic("next", "Request aborted")), 0, false)
			// Drain with and without a new dispatch. Neither may change the
			// classification of the already queued lines.
			if tc.responseFirst {
				if err := p.Interrupt(); err != nil {
					t.Fatal(err)
				}
			}
			drain()
			evs := sink.events()
			settled := piAuditBySubkind(evs, wsaudit.KindSystem, "agent_settled")
			if settled == nil || settled.Out != fmt.Sprintf(`{"aborted":%t}`, tc.flagged) {
				t.Fatalf("expected aborted=%t, got %+v", tc.flagged, settled)
			}
			rows := piAuditDiagnostics(evs)
			if len(rows) != 2 {
				t.Fatalf("expected one diagnostic per turn, got %+v", rows)
			}
			checkPiAuditDiagnostic(t, rows[0], tc.diagnostic, tc.want)
			checkPiAuditDiagnostic(t, rows[1], "Request aborted", "")
		})
	}
}

func TestPiRPCAuditReplayWindowAndStore(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const diagnostic = " Request ABORTED "
	lines := []string{
		piAuditDiagnostic("boundary", diagnostic),
		piAuditDiagnostic("cut", diagnostic),
		`{"type":"agent_settled"}`,
		piAuditDiagnostic("after", diagnostic),
	}
	replay := func(sink *storeSink, cut piReattachedCut, batch []string) {
		t.Helper()
		m := newPiRPCMapper("pi-sess", "", true)
		m.reattachedCut = cut
		m.sessionToken = piAuditToken
		r := newAuditRigWith(t, sink, "pi-holder", m, pirpcProtocol{})
		for i, line := range batch {
			r.replayed(10+uint64(i), line)
		}
		r.p.finish(nil)
		wstestutil.WaitSignal(t, "Pi replay capture", r.p.audit.done)
		wstestutil.WaitSignal(t, "Pi replay display", r.evsDone)
	}

	sink := openStoreSink(t, root)
	replay(sink, piReattachedCut{request: &compactRequest{resume: true}, afterSeq: 10}, lines)
	before := storeEvents(t, sink)
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openStoreSink(t, root)
	stored := storeEvents(t, reopened)
	rows := piAuditDiagnostics(stored)
	if len(rows) != 3 || len(stored) != len(before) {
		t.Fatalf("reopened %d of %d events, diagnostics = %+v", len(stored), len(before), rows)
	}
	checkPiAuditDiagnostic(t, rows[0], diagnostic, "")
	checkPiAuditDiagnostic(t, rows[1], diagnostic, "replay_exact_fallback")
	checkPiAuditDiagnostic(t, rows[2], diagnostic, "")
	req, _ := rows[1].Meta[wsaudit.MetaRequest].(map[string]any)
	if req["id"] != "cut" || req["prev_id"] != "boundary" {
		t.Fatalf("stored interruption request = %+v", req)
	}

	// Replaying without the original request cannot rewrite the retained
	// interruption or grant fallback to a newly seen line.
	replay(reopened, piReattachedCut{}, append(lines, piAuditDiagnostic("unowned", diagnostic),
		piAuditDiagnostic("provider", "401 bad token "+piAuditToken)))
	after := storeEvents(t, reopened)
	piAuditAssertClean(t, after)
	got := piAuditDiagnostics(after)
	if len(after) != len(stored)+4 || len(got) != 5 || got[1].ID != rows[1].ID || got[1].Seq != rows[1].Seq {
		t.Fatalf("replay changed retained rows or duplicated events: %+v", got)
	}
	checkPiAuditDiagnostic(t, got[1], diagnostic, "replay_exact_fallback")
	checkPiAuditDiagnostic(t, got[3], diagnostic, "")
	if got[4].Subkind != "error" || !strings.Contains(got[4].Out, "401 bad token") {
		t.Errorf("redacted provider failure = %+v", got[4])
	}
}

// A session the daemon does not host is not audited at all.
func TestPiRPCAuditCapturesNothingForACLISession(t *testing.T) {
	t.Parallel()
	sink := &memSink{}
	mapper := newPiRPCMapper("pi-sess", "", true)
	p := newStreamProcess(mapper, pirpcProtocol{})
	p.prepareAudit(StartSpec{audit: &auditTap{Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionCLI}, Sink: sink}}, mapper)
	p.startAudit("proc-pirpc")
	if p.audit != nil {
		t.Fatal("a CLI session was captured")
	}
	if len(sink.events()) != 0 {
		t.Fatal("a CLI session wrote audit events")
	}
}

const (
	// piAuditToken is shaped like a per-session MCP token: 64 bare hex digits
	// that no credential pattern matches, so only the exact-value masking of
	// the session's own token can hide it.
	piAuditToken    = "7f3a9c2e1b5d40688a11c0de5f2b9a374d6e8c1f0a2b3c4d5e6f708192a3b4c5"
	piAuditOpenAI   = "sk-proj-AbCdEfGhIjKlMnOpQrStUvWx"
	piAuditAnthropc = "sk-ant-api03-ZZZZYYYYXXXXWWWW"
	piAuditBearer   = "tkn4f9a8b7c6d5e4f3a2b1c"
	piAuditGitHub   = "ghp_0123456789abcdefABCDEF"
	piAuditOAuth    = "oauth-refresh-1234567890abcdef"
)

// piAuditSecretLines are lines whose bodies echo credentials: a tool call
// that sets a header, a tool that printed the session environment, a provider
// error that echoed a key, thinking and replies that quote them, a notice, a
// retry and a compaction summary.
func piAuditSecretLines() []string {
	str := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return []string{
		`{"type":"message_end","message":{"role":"assistant","responseId":"r1","content":[` +
			`{"type":"thinking","thinking":` + str("the key is "+piAuditOpenAI) + `},` +
			`{"type":"text","text":` + str("use "+piAuditAnthropc) + `}],` +
			`"usage":{"input":1,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":2,"cost":{"total":0}},"stopReason":"toolUse"}}`,
		`{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash","args":{"command":` +
			str(`curl -H "Authorization: Bearer `+piAuditBearer+`" -H "X-Token: `+piAuditToken+`" https://example.test`) + `}}`,
		`{"type":"tool_execution_end","toolCallId":"c1","toolName":"bash","result":{"content":[{"type":"text","text":` +
			str("WS_MCP_SESSION_TOKEN="+piAuditToken+"\nGITHUB_TOKEN="+piAuditGitHub+"\n"+`{"access_token": "`+piAuditOAuth+`"}`) + `}]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":` +
			str(`401 {"error":"invalid x-api-key `+piAuditAnthropc+`"} Authorization: Bearer `+piAuditBearer) + `}}`,
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":1000,"errorMessage":` + str("bad key "+piAuditOpenAI) + `}`,
		`{"type":"auto_retry_end","success":false,"attempt":3,"finalError":` + str("still "+piAuditOpenAI) + `}`,
		`{"type":"extension_ui_request","method":"notify","message":` + str("login with token "+piAuditToken) + `}`,
		`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"result":{"summary":` + str("env had "+piAuditGitHub) + `}}`,
		`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"errorMessage":` + str("failed "+piAuditOpenAI) + `}`,
		`{"type":"message_end","message":{"role":"user","content":` + str("my key is "+piAuditOpenAI) + `}}`,
	}
}

var piAuditSecrets = []string{piAuditToken, piAuditOpenAI, piAuditAnthropc, piAuditBearer, piAuditGitHub, piAuditOAuth}

func piAuditAssertClean(t *testing.T, evs []wsaudit.Envelope) {
	t.Helper()
	for _, ev := range evs {
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range piAuditSecrets {
			if strings.Contains(string(raw), secret) {
				t.Errorf("%s/%s keeps %q: %.400s", ev.Kind, ev.Subkind, secret, raw)
			}
		}
	}
}

// TestPiRPCAuditMasksCredentialsInEveryBody pins that no mapped event body
// (including the visible kinds, which capture drops later) carries a
// credential, the child's own session token (the one its mapper was given at
// launch, not the daemon's environment) among them.
func TestPiRPCAuditMasksCredentialsInEveryBody(t *testing.T) {
	t.Parallel()
	mapper := newPiRPCMapper("p", "", false)
	mapper.sessionToken = piAuditToken
	_, a := mapper.newAudit("s1")
	var all []wsaudit.Envelope
	for _, line := range piAuditSecretLines() {
		all = append(all, piAuditMany(t, a, line)...)
	}
	if len(all) < 10 {
		t.Fatalf("only %d events from the secret fixtures", len(all))
	}
	piAuditAssertClean(t, all)
	// The masking keeps each body's shape: the call, the failure, the text.
	call := piAuditBySubkind(all, wsaudit.KindToolCall, "bash")
	if call == nil || !strings.Contains(call.In, "curl") || !strings.Contains(call.In, "example.test") {
		t.Errorf("tool call lost its shape: %+v", call)
	}
	if e := piAuditBySubkind(all, wsaudit.KindSystem, "error"); e == nil || !strings.Contains(e.Out, "401") {
		t.Errorf("error lost its shape: %+v", e)
	}
}

// TestPiRPCAuditEndToEndRecordIsFreeOfCredentials is the same check on what
// reaches the sink through the real mapper and capture.
func TestPiRPCAuditEndToEndRecordIsFreeOfCredentials(t *testing.T) {
	t.Parallel()
	// The daemon's own environment carries no token: the child's is the one
	// its mapper was given at launch.
	evs := piAuditCapture(t, wsaudit.SessionHostedLead, piAuditToken, append([]string{`{"type":"agent_start"}`}, piAuditSecretLines()...))
	if len(find(evs, ofKind(wsaudit.KindToolResult))) == 0 || len(find(evs, ofKind(wsaudit.KindToolCall))) == 0 {
		t.Fatalf("tool events missing: %d events", len(evs))
	}
	piAuditAssertClean(t, evs)
}

// Without the launch token a bare token matches no credential shape, so the
// masking really is the mapper's exact-value masking and not a pattern.
func TestPiRPCAuditBareSessionTokenIsMaskedOnlyByTheMappersToken(t *testing.T) {
	t.Parallel()
	bare := `{"type":"extension_ui_request","method":"notify","message":"login with token ` + piAuditToken + `"}`
	with := piAuditCapture(t, wsaudit.SessionHostedLead, piAuditToken, []string{bare})
	if len(with) != 1 || strings.Contains(with[0].Out, piAuditToken) {
		t.Fatalf("token kept despite the mapper's token: %+v", with)
	}
	without := piAuditCapture(t, wsaudit.SessionHostedLead, "", []string{bare})
	if len(without) != 1 || !strings.Contains(without[0].Out, piAuditToken) {
		t.Fatalf("control: the bare token should survive with no launch token: %+v", without)
	}
}
