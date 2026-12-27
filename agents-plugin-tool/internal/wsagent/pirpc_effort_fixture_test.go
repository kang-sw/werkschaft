package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Controlled Pi RPC fixtures for the runner's transparent effort fallback.
//
// piEffortSession is the in-memory analogue of the host's
// session-checkpoint.mjs: every prompt ack carries the CURRENT leaf as
// the verified pre-prompt checkpoint (so each ack's leafId differs once
// entries land), and a restore is accepted only when the checkpoint is
// on the active branch with a clean attempt suffix ([] / [user] /
// [user,assistant] / a lone restore marker for that same checkpoint).
// A stale checkpoint from an earlier attempt — whose suffix now starts
// with a restore marker followed by the re-sent prompt — is rejected,
// exactly like the host's "stale checkpoint boundary" failure. The
// live fixture drives the real holder/stream/mapper/runner stack; the
// silent fixture drives the router-explore conv through a stub child.

// --- checkpoint session engine (shared by live and silent fixtures) ---

type piEffortFxKind uint8

const (
	piEffortFxUser piEffortFxKind = iota + 1
	piEffortFxAssistant
	piEffortFxMarker
)

type piEffortFxEntry struct {
	kind      piEffortFxKind
	text      string
	leaf      string
	markerFor string // checkpoint leaf this restore marker anchors, markers only
}

type piEffortSession struct {
	mu        sync.Mutex
	sessionID string
	seq       int
	entries   []piEffortFxEntry
	issued    []string // checkpoint leafIds handed out per prompt, in order
	accepted  []string // checkpoint leafIds whose restore was accepted, in order
	rejected  []string // checkpoint leafIds whose restore was rejected, in order
}

func newPiEffortSession() *piEffortSession {
	s := &piEffortSession{sessionID: "fixture-sdk", seq: 1}
	s.entries = append(s.entries, piEffortFxEntry{kind: piEffortFxUser, text: "earlier-history", leaf: "leaf-1"})
	return s
}

func (s *piEffortSession) nextLeafLocked() string {
	s.seq++
	return fmt.Sprintf("leaf-%d", s.seq)
}

// prompt records the pre-prompt checkpoint (the current leaf, before the
// new user entry lands) and appends the prompt entry. It returns the
// wsCheckpoint payload for the started ack.
func (s *piEffortSession) prompt(text string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.entries[len(s.entries)-1].leaf
	s.issued = append(s.issued, cp)
	s.entries = append(s.entries, piEffortFxEntry{kind: piEffortFxUser, text: text, leaf: s.nextLeafLocked()})
	return map[string]string{"sessionId": s.sessionID, "leafId": cp}
}

func (s *piEffortSession) appendAssistant(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, piEffortFxEntry{kind: piEffortFxAssistant, text: text, leaf: s.nextLeafLocked()})
}

// restore validates and applies a ws_restore_checkpoint request the way
// session-checkpoint.mjs does: the checkpoint must be on the active
// branch, and the suffix after it must be a single clean attempt (or
// the lone marker of an already-applied restore for the same leaf).
// On acceptance the branch truncates to the checkpoint and a fresh
// marker entry lands, so the NEXT prompt's checkpoint leaf differs
// from every earlier one.
func (s *piEffortSession) restore(raw json.RawMessage) bool {
	var cp struct {
		SessionID string `json:"sessionId"`
		LeafID    string `json:"leafId"`
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func() bool {
		s.rejected = append(s.rejected, cp.LeafID)
		return false
	}
	if json.Unmarshal(raw, &cp) != nil || cp.SessionID != s.sessionID || cp.LeafID == "" {
		return reject()
	}
	idx := -1
	for i, e := range s.entries {
		if e.leaf == cp.LeafID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return reject()
	}
	suffix := s.entries[idx+1:]
	if len(suffix) > 0 && suffix[0].kind == piEffortFxMarker {
		if len(suffix) == 1 && suffix[0].markerFor == cp.LeafID {
			s.accepted = append(s.accepted, cp.LeafID)
			return true
		}
		return reject() // stale checkpoint boundary: marker plus later attempt entries
	}
	// Clean attempt suffix: [] | [user] | [user, assistant].
	valid := true
	for i, e := range suffix {
		want := piEffortFxUser
		if i == 1 {
			want = piEffortFxAssistant
		}
		if e.kind != want {
			valid = false
			break
		}
	}
	if !valid || len(suffix) > 2 {
		return reject()
	}
	s.entries = append(s.entries[:idx+1], piEffortFxEntry{
		kind: piEffortFxMarker, leaf: s.nextLeafLocked(), markerFor: cp.LeafID,
	})
	s.accepted = append(s.accepted, cp.LeafID)
	return true
}

func (s *piEffortSession) issuedCheckpoints() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.issued...)
}

func (s *piEffortSession) acceptedRestores() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.accepted...)
}

func (s *piEffortSession) rejectedRestores() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.rejected...)
}

// contextTexts is the branch's user/assistant texts, markers excluded:
// the observable session context a re-send must see clean.
func (s *piEffortSession) contextTexts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.entries {
		if e.kind != piEffortFxMarker {
			out = append(out, e.text)
		}
	}
	return out
}

func (s *piEffortSession) lastLeaf() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[len(s.entries)-1].leaf
}

// --- shared fixture plumbing ---

const (
	piEffortFxEndpoint = "https://openrouter.ai/api/v1"
	piEffortFxModel    = "meta/muse-ember-1.1"
)

func piEffortFxAssistantMsg(respID string, ts int64, errText, level string) string {
	return fmt.Sprintf(`{"role":"assistant","responseId":%q,"provider":"openrouter","model":%q,`+
		`"timestamp":%d,"stopReason":"error","errorMessage":%q,"thinkingLevel":%q,"content":[]}`,
		respID, piEffortFxModel, ts, errText, level)
}

// piEffortFxFailureLines stamps a terminal effort-rejection exactly as
// the host does: wsHttpStatus/wsBaseUrl are envelope-level fields.
func piEffortFxFailureLines(respID string, ts int64, errText, level string) []string {
	msg := piEffortFxAssistantMsg(respID, ts, errText, level)
	return []string{
		fmt.Sprintf(`{"type":"message_end","wsHttpStatus":400,"wsBaseUrl":%q,"message":%s}`, piEffortFxEndpoint, msg),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, msg),
		`{"type":"agent_settled"}`,
	}
}

func piEffortFxEqual(a, b []string) bool { return slices.Equal(a, b) }

// --- live (holder-backed) fixture ---

type piEffortFixtureOptions struct {
	effort            string
	missingCheckpoint bool
	failRestore       bool
	failThinking      bool
	blockRestore      bool
	blockThinking     bool
	clampThinking     map[string]string
	rapidFailSecond   bool // second prompt fails before its ack returns
	secondFailure     string
	// Cancellation-fence gates (phase Send): holdSecondPromptAck keeps
	// the re-send's ack back asynchronously (agent_start still emits
	// first unless deferSecondAgentStart) so the serial onInput loop
	// stays free to carry the abort line; blockAbort/failAbort delay
	// or fail the abort ack the same way.
	holdSecondPromptAck   bool
	deferSecondAgentStart bool
	blockAbort            bool
	failAbort             bool
}

type piEffortFixture struct {
	*leadHarness
	pi           *piFixtureHolders
	mail         *reports
	id, holderID string
	proc         *pirpcProcess
	sess         *piEffortSession
	cache        *piEffortCache
	clock        *piEffortFakeClock
	opts         piEffortFixtureOptions

	mu             sync.Mutex
	live           string
	promptTexts    []string
	thinkingLevels []string

	prompts, restores, thinkingWrites, aborts atomic.Int32
	restoreEntered, thinkingEntered           chan struct{}
	abortCh                                   chan struct{}
	restoreGate, thinkingGate, rapidGate      <-chan struct{}
	rapidEmitted                              chan struct{}
	releaseRestore, releaseThinking           func()
	releaseRapid                              func()
	failSeq                                   atomic.Int64
	secondPromptEntered, abortEntered         chan struct{}
	promptAckGate, abortGate                  <-chan struct{}
	promptAckDone                             chan struct{}
	asyncWG                                   sync.WaitGroup
	releaseSecondPromptAck, releaseAbort      func()
}

func (f *piEffortFixture) liveLevel() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live
}

func (f *piEffortFixture) setLive(level string) {
	f.mu.Lock()
	f.live = level
	f.mu.Unlock()
}

func (f *piEffortFixture) thinkingRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.thinkingLevels...)
}

func (f *piEffortFixture) sentPrompts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.promptTexts...)
}

func newPiEffortFixture(t *testing.T, o piEffortFixtureOptions) *piEffortFixture {
	t.Helper()
	if o.effort == "" {
		o.effort = "xhigh"
	}
	cache, clock := newPiEffortTestCache(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
	h, pi := newPiRPCFixture(t, nil)
	f := &piEffortFixture{
		leadHarness: h, pi: pi, mail: &reports{}, sess: newPiEffortSession(),
		cache: cache, clock: clock, opts: o, live: o.effort,
		restoreEntered: make(chan struct{}, 16), thinkingEntered: make(chan struct{}, 16),
		abortCh: make(chan struct{}, 16), rapidEmitted: make(chan struct{}, 16),
		secondPromptEntered: make(chan struct{}, 16), abortEntered: make(chan struct{}, 16),
		promptAckDone: make(chan struct{}),
	}
	reg := h.opts.Backends[BackendPiRPC]
	reg.Backend = PiRPCBackend{Command: fakeHarness("pi"), efforts: cache}
	h.opts.Backends[BackendPiRPC] = reg
	restoreGate, releaseRestore := piDegenerationGate(t)
	thinkingGate, releaseThinking := piDegenerationGate(t)
	rapidGate, releaseRapid := piDegenerationGate(t)
	promptAckGate, releaseSecondPromptAck := piDegenerationGate(t)
	abortGate, releaseAbort := piDegenerationGate(t)
	f.releaseRestore, f.releaseThinking, f.releaseRapid = releaseRestore, releaseThinking, releaseRapid
	f.releaseSecondPromptAck, f.releaseAbort = releaseSecondPromptAck, releaseAbort
	f.restoreGate, f.thinkingGate, f.rapidGate = restoreGate, thinkingGate, rapidGate
	f.promptAckGate, f.abortGate = promptAckGate, abortGate
	releaseAll := func() {
		releaseRestore()
		releaseThinking()
		releaseRapid()
		releaseSecondPromptAck()
		releaseAbort()
	}
	// Release gates and join async onInput goroutines both before h.start()
	// (safety net if startup fails or Close emits a late input) and after
	// h.start() (so LIFO cleanup unblocks and joins them before drain/Close).
	t.Cleanup(func() { releaseAll(); f.asyncWG.Wait() })
	_ = fakePiDegenerationTimer(t)
	h.holders.onInput = f.onInput
	h.opts.ChildMail = h.recordChildMail(f.mail)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openrouter/"+piEffortFxModel, BackendPiRPC, o.effort); err != nil {
		t.Fatal(err)
	}
	h.start()
	t.Cleanup(func() { releaseAll(); f.asyncWG.Wait() })
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	child, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "original task with earlier history", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = agentID(child.Address)
	f.holderID = h.holder(f.id)
	waitHolderSeqApplied(t, h, f.id, f.holderID)
	h.runner.conv(f.id).do(func() { f.proc = h.runner.conv(f.id).proc.(*pirpcProcess) })
	f.waitPrompts(1)
	return f
}

// gate channels consulted by onInput; set in the constructor.
func (f *piEffortFixture) onInput(holder string, raw []byte, eof bool) {
	if eof {
		return
	}
	var req struct {
		ID, Type, Message, Level string
		Checkpoint               json.RawMessage
	}
	if json.Unmarshal(raw, &req) != nil {
		return
	}
	data := map[string]any{}
	respond := func(success bool, errText string) {
		resp := map[string]any{"id": req.ID, "type": "response", "success": success, "command": req.Type, "data": data}
		if errText != "" {
			resp["error"] = errText
		}
		f.holders.out(holder, jsonLine(resp))
	}
	switch req.Type {
	case "get_state":
		data = map[string]any{
			"sessionId": "fixture-sdk", "sessionFile": filepath.Join(f.dir, "fixture-session.jsonl"),
			"wsManagedCompaction": f.pi.managedCompaction(holder), "autoCompactionEnabled": !f.pi.managedCompaction(holder),
			"thinkingLevel": f.liveLevel(),
			"model": map[string]any{
				"provider": "openrouter", "id": piEffortFxModel, "contextWindow": 200000,
				"wsBundled": true, "baseUrl": piEffortFxEndpoint, "wsThinkingLevels": piThinkingLevels,
			},
		}
		respond(true, "")
	case "get_session_stats":
		return
	case "get_available_models":
		data["models"] = []any{}
		respond(true, "")
	case "get_available_thinking_levels":
		data["levels"] = piThinkingLevels
		respond(true, "")
	case "prompt":
		n := f.prompts.Add(1)
		f.mu.Lock()
		f.promptTexts = append(f.promptTexts, req.Message)
		f.mu.Unlock()
		data["disposition"] = "started"
		if !f.opts.missingCheckpoint {
			data["wsCheckpoint"] = f.sess.prompt(req.Message)
		} else {
			f.sess.prompt(req.Message)
		}
		if f.opts.holdSecondPromptAck && n == 2 {
			// Hold only the ack, asynchronously: agent_start goes out
			// first (unless the test defers it past cancellation), then
			// onInput returns so the serial fixture loop can carry the
			// abort line while this ack stays outstanding.
			if !f.opts.deferSecondAgentStart {
				f.holders.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
			}
			f.secondPromptEntered <- struct{}{}
			gate := f.promptAckGate
			f.asyncWG.Add(1)
			go func() {
				defer f.asyncWG.Done()
				defer close(f.promptAckDone)
				<-gate
				respond(true, "")
			}()
			return
		}
		if f.opts.rapidFailSecond && n == 2 {
			// The whole retry attempt settles before the prompt ack is
			// written; the actor must stash it until the ack lands.
			f.holders.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
			errText := f.opts.secondFailure
			if errText == "" {
				errText = "rapid reasoning.effort unsupported"
			}
			f.emitFailure(holder, errText)
			f.rapidEmitted <- struct{}{}
			<-f.rapidGate
			respond(true, "")
			return
		}
		respond(true, "")
		f.holders.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
	case "abort":
		f.aborts.Add(1)
		f.abortEntered <- struct{}{}
		f.abortCh <- struct{}{}
		if f.opts.blockAbort {
			gate := f.abortGate
			fail := f.opts.failAbort
			f.asyncWG.Add(1)
			go func() {
				defer f.asyncWG.Done()
				<-gate
				if fail {
					respond(false, "fixture abort refused")
				} else {
					respond(true, "")
				}
			}()
			return
		}
		if f.opts.failAbort {
			respond(false, "fixture abort refused")
			return
		}
		respond(true, "")
	case "ws_restore_checkpoint":
		f.restores.Add(1)
		f.restoreEntered <- struct{}{}
		if f.opts.blockRestore {
			<-f.restoreGate
		}
		ok := f.sess.restore(req.Checkpoint)
		data["restored"] = ok && !f.opts.failRestore
		respond(true, "")
	case "set_thinking_level":
		f.thinkingWrites.Add(1)
		f.mu.Lock()
		f.thinkingLevels = append(f.thinkingLevels, req.Level)
		f.mu.Unlock()
		f.thinkingEntered <- struct{}{}
		if f.opts.blockThinking {
			<-f.thinkingGate
		}
		if f.opts.failThinking {
			respond(false, "fixture thinking level refused")
			return
		}
		actual := req.Level
		if clamped, ok := f.opts.clampThinking[req.Level]; ok {
			actual = clamped
		}
		f.setLive(actual)
		data["thinkingLevel"] = actual
		respond(true, "")
	default:
		respond(true, "")
	}
}

// emitFailure appends the failed assistant entry to the session branch
// and emits the stamped terminal sequence at the fixture's live level.
func (f *piEffortFixture) emitFailure(holder, errText string) {
	f.sess.appendAssistant(errText)
	seq := f.failSeq.Add(1)
	lines := piEffortFxFailureLines(fmt.Sprintf("resp-%d", seq), 1000+seq, errText, f.liveLevel())
	f.holders.out(holder, lines...)
}

// failAttempt drives one classified effort-rejection terminal for the
// in-flight prompt and quiesces the actor behind it.
func (f *piEffortFixture) failAttempt(errText string) {
	f.t.Helper()
	f.emitFailure(f.holderID, errText)
	f.quiesce(f.id)
}

func (f *piEffortFixture) complete(text string) {
	f.t.Helper()
	f.holders.out(f.holderID,
		jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "text", "text": text}}}}),
		`{"type":"agent_settled"}`)
	f.quiesce(f.id)
}

func (f *piEffortFixture) emitTool() {
	f.t.Helper()
	f.holders.out(f.holderID, `{"type":"tool_execution_start","toolCallId":"write","toolName":"write"}`, `{"type":"tool_execution_end","toolCallId":"write","toolName":"write"}`)
	f.quiesce(f.id)
}

func (f *piEffortFixture) emitDelta(kind, delta string) {
	f.t.Helper()
	f.holders.out(f.holderID, jsonLine(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": kind, "delta": delta}}))
	f.quiesce(f.id)
}

func (f *piEffortFixture) tripDegeneration(kind string) {
	f.t.Helper()
	f.sess.appendAssistant("runaway-private-sample")
	f.holders.out(f.holderID, jsonLine(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": kind, "delta": strings.Repeat("runaway-private-sample ", 256)}}))
	wstestutil.WaitSignal(f.t, "degeneration abort write dispatched", f.abortCh)
	f.quiesce(f.id)
}

func (f *piEffortFixture) settleAbort() {
	f.t.Helper()
	f.holders.out(f.holderID, `{"type":"turn_end"}`, `{"type":"agent_end","messages":[]}`, `{"type":"agent_settled","aborted":true}`)
	f.quiesce(f.id)
}

func (f *piEffortFixture) waitSecondPromptAck() {
	f.t.Helper()
	wstestutil.WaitSignal(f.t, "second prompt ack written", f.promptAckDone)
}

// emitSecondAgentStart delivers the held re-send's agent_start (used
// when the start itself is deferred past cancellation).
func (f *piEffortFixture) emitSecondAgentStart() {
	f.t.Helper()
	f.holders.out(f.holderID, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
}

// emitAbortedSettled delivers the re-sent SDK turn's aborted TurnEnd
// sequence and quiesces the actor behind it.
func (f *piEffortFixture) emitAbortedSettled() {
	f.t.Helper()
	f.settleAbort()
}

// piEffortCancelSnapshot is one actor-side read of the cancellation
// fence for a claimed re-send, taken through conv.do so assertions
// observe real actor transitions instead of racing them.
type piEffortCancelSnapshot struct {
	hasEffort      bool
	phase          piEffortPhase
	cancelled      bool
	abortPending   bool
	abortDone      bool
	sendDone       bool
	sdkStarted     bool
	sdkTurnEndSeen bool
	turn           bool
	procNil        bool
	procSame       bool
}

func (f *piEffortFixture) cancelSnapshot() piEffortCancelSnapshot {
	var snap piEffortCancelSnapshot
	c := f.runner.conv(f.id)
	if c == nil {
		snap.procNil = true
		return snap
	}
	c.do(func() {
		snap.turn = c.turn
		snap.procNil = c.proc == nil
		snap.procSame = c.proc != nil && f.proc != nil && c.proc == any(f.proc)
		if st := c.piEffort; st != nil {
			snap.hasEffort = true
			snap.phase = st.phase
			snap.cancelled = st.cancelled
			snap.abortPending = st.abortPending
			snap.abortDone = st.abortDone
			snap.sendDone = st.sendDone
			snap.sdkStarted = st.sdkStarted
			snap.sdkTurnEndSeen = st.sdkTurnEndSeen
		}
	})
	return snap
}

func (f *piEffortFixture) waitCancelSnapshot(desc string, pred func(piEffortCancelSnapshot) bool) piEffortCancelSnapshot {
	f.t.Helper()
	var last piEffortCancelSnapshot
	wstestutil.Wait(f.t, desc, func() (bool, string) {
		last = f.cancelSnapshot()
		return pred(last), fmt.Sprintf("snap=%+v prompts=%d aborts=%d", last, f.prompts.Load(), f.aborts.Load())
	})
	return last
}

func (f *piEffortFixture) waitPrompts(n int32) {
	f.t.Helper()
	wstestutil.Wait(f.t, "prompt admission", func() (bool, string) {
		return f.prompts.Load() == n, fmt.Sprintf("prompts=%d restores=%d thinking=%v", f.prompts.Load(), f.restores.Load(), f.thinkingRequests())
	})
	f.quiesce(f.id)
}

// waitFailed waits for the logical turn to settle as failed with the
// ORIGINAL (first) error text, one parent report, and no other error
// text leaked into the mail.
func (f *piEffortFixture) waitFailed(original string, forbidden ...string) {
	f.t.Helper()
	wstestutil.Wait(f.t, "failed turn and parent mail", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen && len(f.mail.list()) == 1,
			fmt.Sprintf("open=%v last=%+v mail=%d", r.TurnOpen, r.LastTurn, len(f.mail.list()))
	})
	f.quiesce(f.id)
	r := f.record(f.id)
	if r.LastTurn.Result.Status != TurnFailed {
		f.t.Fatalf("wrong failed settlement: %+v want status failed with original error %q", r.LastTurn.Result, original)
	}
	if st := f.state(f.id); st.Error != original {
		f.t.Fatalf("turn state = %+v, want closed with original error %q", st, original)
	}
	mailOK := false
	for _, m := range f.mail.list() {
		if strings.Contains(m.env.Content, original) {
			mailOK = true
		}
	}
	if !mailOK {
		f.t.Fatalf("parent mail does not carry original error %q: %+v", original, f.mail.list())
	}
	for _, m := range f.mail.list() {
		for _, bad := range forbidden {
			if bad != "" && strings.Contains(m.env.Content, bad) {
				f.t.Fatalf("later attempt error leaked into parent mail: %q in %q", bad, m.env.Content)
			}
		}
	}
}

func (f *piEffortFixture) waitDone(text string) {
	f.t.Helper()
	wstestutil.Wait(f.t, "successful turn", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen && r.LastTurn.Result.Status == TurnDone,
			fmt.Sprintf("last=%+v mail=%d", r.LastTurn, len(f.mail.list()))
	})
	f.quiesce(f.id)
	_ = text // callers assert the reply text on mail/ring where observable
}

// --- silent (router explore) fixture ---

type piEffortSilentBackend struct {
	*fakeBackend
	f *piEffortSilentFixture
}

func (b *piEffortSilentBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.f.starts.Add(1)
	if !spec.silentReport || spec.Holder != nil || spec.audit != nil {
		b.f.t.Error("router lost its dedicated private launch")
	}
	if spec.MCPSession != nil {
		spec.MCPSession.Started(nil, 123)
	}
	return b.f.p, nil
}

type piEffortSilentFixture struct {
	*silentFixture
	c              *conv
	p              *pirpcProcess
	receipt        <-chan TurnResult
	sess           *piEffortSession
	cache          *piEffortCache
	starts         atomic.Int32
	prompts        atomic.Int32
	restores       atomic.Int32
	mu             sync.Mutex
	live           string
	sent           []string
	thinking       []string
	holdRestore    bool
	restoreID      string
	restoreRaw     json.RawMessage
	restoreEntered chan struct{}
	failSeq        atomic.Int64
}

type piEffortSilentChild struct{ f *piEffortSilentFixture }

func (p piEffortSilentChild) name() string { return "offline-router-pi-effort" }
func (p piEffortSilentChild) kill()        { p.f.p.finish(nil) }
func (p piEffortSilentChild) stop(<-chan struct{}) {
	p.f.p.finish(nil)
}

func (p piEffortSilentChild) write(raw []byte) error {
	f := p.f
	var req struct {
		ID, Type, Message, Level string
		Checkpoint               json.RawMessage
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	data := map[string]any{}
	switch req.Type {
	case "prompt":
		f.prompts.Add(1)
		f.mu.Lock()
		f.sent = append(f.sent, req.Message)
		f.mu.Unlock()
		data["disposition"] = "started"
		data["wsCheckpoint"] = f.sess.prompt(req.Message)
		f.answer(req.ID, data)
		f.feed(`{"type":"agent_start"}`, `{"type":"turn_start"}`)
		return nil
	case "set_thinking_level":
		f.mu.Lock()
		f.thinking = append(f.thinking, req.Level)
		f.live = req.Level
		f.mu.Unlock()
		data["thinkingLevel"] = req.Level
	case "ws_restore_checkpoint":
		f.restores.Add(1)
		f.mu.Lock()
		f.restoreID = req.ID
		f.restoreRaw = append(json.RawMessage(nil), req.Checkpoint...)
		hold := f.holdRestore
		f.mu.Unlock()
		f.restoreEntered <- struct{}{}
		if hold {
			return nil // the test answers (or revokes) later
		}
		data["restored"] = f.sess.restore(req.Checkpoint)
	case "get_state":
		f.mu.Lock()
		live := f.live
		f.mu.Unlock()
		data = map[string]any{
			"sessionId": "fixture-sdk", "thinkingLevel": live,
			"model": map[string]any{"provider": "openrouter", "id": piEffortFxModel, "contextWindow": 200000, "wsBundled": true, "baseUrl": piEffortFxEndpoint, "wsThinkingLevels": piThinkingLevels},
		}
	case "get_available_thinking_levels":
		data["levels"] = piThinkingLevels
	case "get_available_models":
		data["models"] = []any{}
	case "abort":
	default:
	}
	f.answer(req.ID, data)
	return nil
}

func newPiEffortSilentFixture(t *testing.T, effort string, holdRestore bool) *piEffortSilentFixture {
	t.Helper()
	if effort == "" {
		effort = "xhigh"
	}
	s := newSilentFixture(t)
	s.runner.Close()
	cache, _ := newPiEffortTestCache(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
	f := &piEffortSilentFixture{silentFixture: s, sess: newPiEffortSession(), cache: cache, live: effort, holdRestore: holdRestore, restoreEntered: make(chan struct{}, 16)}
	m := newPiRPCMapper("fixture-sdk", "", false)
	m.notePiEffortIdentity("openrouter", piEffortFxModel, piEffortFxEndpoint, piThinkingLevels, true)
	m.notePiLiveThinking(effort)
	f.p = &pirpcProcess{streamProcess: newStreamProcess(m, pirpcProtocol{}), m: m, epoch: "effort-silent-test", backend: PiRPCBackend{efforts: cache}}
	f.p.child = piEffortSilentChild{f}
	f.p.noteRequestedEffort(effort)
	reg := BuiltinBackendRegistrations()[BackendPiRPC]
	reg.Backend = &piEffortSilentBackend{fakeBackend: s.backend, f: f}
	s.config.Backends[BackendPiRPC] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(s.config.Config, "small", "", piEffortFxModel, BackendPiRPC, effort); err != nil {
		t.Fatal(err)
	}
	s.start()
	lead, err := s.runner.CreateLead(BackendPiRPC, s.root, LeadOptions{Model: piEffortFxModel})
	if err != nil {
		t.Fatal(err)
	}
	s.lead = s.runner.resident(lead.ID).record()
	if s.lead.Backend != BackendPiRPC {
		t.Fatalf("fixture lead backend=%s", s.lead.Backend)
	}
	id, receipt, err := s.runner.runRouterExplore(s.lead.ReplyID, s.lead.OpenGen, "", "", "which file?")
	if err != nil {
		t.Fatal(err)
	}
	f.c, f.receipt = s.runner.resident(id), receipt
	var early *TurnResult
	wstestutil.Wait(t, "silent prompt captured", func() (bool, string) {
		select {
		case res := <-f.receipt:
			early = &res
			return true, ""
		default:
		}
		if f.c == nil {
			return false, "resident missing"
		}
		ok := false
		f.c.doLoop(func() { ok = f.c.proc == f.p && f.p.promptSnapshot().valid && f.p.promptSnapshot().text != "" })
		return ok && f.prompts.Load() >= 1, fmt.Sprintf("prompts=%d", f.prompts.Load())
	})
	if early != nil {
		t.Fatalf("silent explorer settled before prompt capture: %+v", *early)
	}
	f.barrier()
	return f
}

func (f *piEffortSilentFixture) feed(lines ...string) {
	for _, line := range lines {
		f.p.feed([]byte(line), 0, false)
	}
}

func (f *piEffortSilentFixture) answer(id string, data map[string]any) {
	f.feed(jsonLine(map[string]any{"type": "response", "id": id, "success": true, "data": data}))
}

func (f *piEffortSilentFixture) barrier() {
	f.t.Helper()
	g := &compactBoundaryGate{done: make(chan struct{})}
	f.p.deliver(Event{boundaryGate: g})
	wstestutil.WaitSignal(f.t, "router consumed preceding stream events", g.done)
}

func (f *piEffortSilentFixture) liveLevel() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live
}

func (f *piEffortSilentFixture) thinkingRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.thinking...)
}

func (f *piEffortSilentFixture) failAttempt(errText string) {
	f.t.Helper()
	f.sess.appendAssistant(errText)
	seq := f.failSeq.Add(1)
	f.feed(piEffortFxFailureLines(fmt.Sprintf("resp-%d", seq), 2000+seq, errText, f.liveLevel())...)
	// No barrier here: a settling failure revokes the router loop, so
	// a queued boundary gate may never be consumed. Callers synchronize
	// on the restore signal, prompt admission, or the receipt instead.
}

func (f *piEffortSilentFixture) complete(text string) {
	f.t.Helper()
	f.feed(jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "text", "text": text}}}}), `{"type":"agent_settled"}`)
	f.barrier()
}

func (f *piEffortSilentFixture) waitPrompts(n int32) {
	f.t.Helper()
	wstestutil.Wait(f.t, "silent prompt admission", func() (bool, string) {
		return f.prompts.Load() == n && len(f.receipt) == 0,
			fmt.Sprintf("prompts=%d thinking=%v", f.prompts.Load(), f.thinkingRequests())
	})
	f.barrier()
}

func (f *piEffortSilentFixture) result(status, message, errText string) TurnResult {
	f.t.Helper()
	r, _ := wstestutil.WaitSignalOr(f.t, "private router receipt", nil, f.receipt)
	if r.Status != status || r.Error != errText {
		f.t.Fatalf("receipt = %+v, want status=%s error=%q", r, status, errText)
	}
	if message != "" && r.Message != message {
		f.t.Fatalf("receipt message = %q, want %q (%+v)", r.Message, message, r)
	}
	return r
}

func (f *piEffortSilentFixture) answerHeldRestore() {
	f.t.Helper()
	f.mu.Lock()
	id, raw := f.restoreID, f.restoreRaw
	f.mu.Unlock()
	ok := f.sess.restore(raw)
	f.answer(id, map[string]any{"restored": ok})
}
