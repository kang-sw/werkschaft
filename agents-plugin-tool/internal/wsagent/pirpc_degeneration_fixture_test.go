package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// All gates are causal barriers. No test relies on a scheduler delay or a
// provider; the stream process, mapper, actor, live writer and mail are real.
type piDegenerationOptions struct {
	blockAbort, blockRestore, fastRetry, missingCheckpoint, failRestore, missingStopper, blockStop, missingRestore bool
	stopError                                                                                                      error
}
type piDegenerationHolders struct {
	*piFixtureHolders
	stop func(string) error
}

func (h *piDegenerationHolders) StopShardSession(id string) error { return h.stop(id) }

type piDegenerationFixture struct {
	*leadHarness
	pi                                                     *piDegenerationHolders
	mail                                                   *reports
	id, holderID                                           string
	proc                                                   *pirpcProcess
	prompts, restores, aborts, stops                       atomic.Int32
	abortEntered, restoreEntered, fastEmitted, stopEntered chan struct{}
	releaseAbort, releaseRestore, releaseFast, releaseStop func()
	timer                                                  chan time.Time
}

func piDegenerationGate(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	ch := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	return ch, release
}
func fakePiDegenerationTimer(t *testing.T) chan time.Time {
	t.Helper()
	ch := make(chan time.Time, 16)
	old := newDegenerationTimer
	newDegenerationTimer = func(d time.Duration) (<-chan time.Time, func()) {
		if d != 3*time.Second {
			t.Errorf("L1 grace = %s, want independent 3s", d)
		}
		return ch, func() {}
	}
	t.Cleanup(func() { newDegenerationTimer = old })
	return ch
}

func newPiDegenerationFixture(t *testing.T, o piDegenerationOptions) *piDegenerationFixture {
	t.Helper()
	h, pi := newPiRPCFixture(t, nil)
	f := &piDegenerationFixture{leadHarness: h, mail: &reports{}, abortEntered: make(chan struct{}, 16), restoreEntered: make(chan struct{}, 16), fastEmitted: make(chan struct{}, 16), stopEntered: make(chan struct{}, 16)}
	f.timer = fakePiDegenerationTimer(t)
	abortGate, releaseAbort := piDegenerationGate(t)
	restoreGate, releaseRestore := piDegenerationGate(t)
	fastGate, releaseFast := piDegenerationGate(t)
	f.releaseAbort, f.releaseRestore, f.releaseFast = releaseAbort, releaseRestore, releaseFast
	stopGate, releaseStop := piDegenerationGate(t)
	f.releaseStop = releaseStop
	f.pi = &piDegenerationHolders{piFixtureHolders: pi}
	h.opts.Holders = f.pi
	if o.missingStopper {
		h.opts.Holders = piDegenerationNoStopper{pi}
	}
	f.pi.stop = func(id string) error {
		f.stops.Add(1)
		f.stopEntered <- struct{}{}
		if o.blockStop {
			<-stopGate
		}
		if o.stopError != nil {
			return o.stopError
		}
		return pi.fakeHolders.Stop(id)
	}
	h.opts.ChildMail = h.recordChildMail(f.mail)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}
	h.holders.onInput = func(holder string, raw []byte, eof bool) {
		if eof {
			return
		}
		var req struct {
			ID, Type, Message string
			Checkpoint        json.RawMessage
		}
		if json.Unmarshal(raw, &req) != nil {
			return
		}
		data := map[string]any{}
		switch req.Type {
		case "get_state":
			data = map[string]any{"sessionId": "fixture-sdk", "sessionFile": filepath.Join(h.dir, "fixture-session.jsonl"), "wsManagedCompaction": pi.managedCompaction(holder), "autoCompactionEnabled": !pi.managedCompaction(holder)}
		case "get_session_stats":
			return
		case "prompt":
			n := f.prompts.Add(1)
			data["disposition"] = "started"
			if !o.missingCheckpoint {
				data["wsCheckpoint"] = map[string]any{"sessionId": "fixture-sdk", "leafId": "earlier-history"}
			}
			if n == 2 && o.fastRetry {
				pi.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
				f.complete(holder, "rapid success")
				f.fastEmitted <- struct{}{}
				<-fastGate // The actor must finish before the prompt response exists.
			}
		case "abort":
			f.aborts.Add(1)
			f.abortEntered <- struct{}{}
			if o.blockAbort {
				<-abortGate
				return
			}
		case "ws_restore_checkpoint":
			f.restores.Add(1)
			f.restoreEntered <- struct{}{}
			if o.blockRestore {
				<-restoreGate
			}
			if string(req.Checkpoint) != `{"leafId":"earlier-history","sessionId":"fixture-sdk"}` && string(req.Checkpoint) != `{"sessionId":"fixture-sdk","leafId":"earlier-history"}` {
				t.Errorf("restore lost original checkpoint: %s", req.Checkpoint)
			}
			if !o.missingRestore {
				data["restored"] = !o.failRestore
			}
		}
		pi.out(holder, jsonLine(map[string]any{"id": req.ID, "type": "response", "success": true, "command": req.Type, "data": data}))
		if req.Type == "prompt" && !(o.fastRetry && f.prompts.Load() == 2) {
			pi.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
		}
	}
	h.start()
	t.Cleanup(func() { releaseAbort(); releaseRestore(); releaseFast(); releaseStop() })
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	child, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "original task with earlier history", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = agentID(child.Address)
	f.holderID = h.holder(f.id)
	waitHolderSeqApplied(t, h, f.id, f.holderID)
	h.runner.conv(f.id).do(func() { f.proc = h.runner.conv(f.id).proc.(*pirpcProcess) })
	return f
}
func (f *piDegenerationFixture) complete(holder, text string) {
	f.holders.out(holder, jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "text", "text": text}}}}), `{"type":"agent_settled"}`)
}
func (f *piDegenerationFixture) trip(kind string) {
	f.t.Helper()
	f.holders.out(f.holderID, jsonLine(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": kind, "delta": strings.Repeat("runaway-private-sample ", 256)}}))
	wstestutil.WaitSignal(f.t, "abort write dispatched", f.abortEntered)
	f.quiesce(f.id)
}
func (f *piDegenerationFixture) settleAbort() {
	f.holders.out(f.holderID, `{"type":"turn_end"}`, `{"type":"agent_end","messages":[]}`, `{"type":"agent_settled","aborted":true}`)
}
func (f *piDegenerationFixture) waitPrompts(n int32) {
	f.t.Helper()
	wstestutil.Wait(f.t, "prompt admission", func() (bool, string) {
		return f.prompts.Load() == n, fmt.Sprintf("prompts=%d restores=%d", f.prompts.Load(), f.restores.Load())
	})
	f.quiesce(f.id)
}
func assertPiDegenerationOutput(t *testing.T, h *leadHarness, id string, markers int) {
	t.Helper()
	n := 0
	sources := map[string]bool{}
	for _, row := range h.ring(id) {
		if row.Kind == "reply" && row.Text == degenerationMarker {
			n++
			if row.Source == "" || sources[row.Source] {
				t.Fatalf("marker identity collided across attempts: %q", row.Source)
			}
			sources[row.Source] = true
		}
		if strings.Contains(row.Text, "runaway-private-sample") || strings.Contains(row.Text, "sample=") {
			t.Fatalf("failed bytes or diagnostic in transcript: %+v", row)
		}
	}
	if n != markers {
		t.Fatalf("persisted markers=%d want=%d", n, markers)
	}
	raw, _ := json.Marshal(h.snapshot(id))
	if strings.Contains(string(raw), "runaway-private-sample") || strings.Contains(string(raw), "sample=") {
		t.Fatal("failed bytes leaked to live snapshot")
	}
}
func (f *piDegenerationFixture) failed(markers ...int) {
	f.t.Helper()
	wstestutil.Wait(f.t, "failed turn and parent mail", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen && len(f.mail.list()) == 1, fmt.Sprintf("open=%v last=%+v mail=%d", r.TurnOpen, r.LastTurn, len(f.mail.list()))
	})
	f.quiesce(f.id)
	r := f.record(f.id)
	st := f.state(f.id)
	if r.LastTurn.Result.Status != TurnFailed || st.Error != degenerationAbortedError || st.Holding {
		f.t.Fatalf("wrong failed status: %+v %+v", r.LastTurn, st)
	}
	mail := f.mail.list()[0]
	if mail.recipient != r.Parent.ReplyID || len(mail.env.Content) > 1024 || !strings.Contains(mail.env.Content, "sample=") || !strings.Contains(mail.env.Content, degenerationAbortedError) {
		f.t.Fatalf("unbounded or misrouted parent diagnostic: %+v", mail)
	}
	n := 1
	if len(markers) > 0 {
		n = markers[0]
	}
	assertPiDegenerationOutput(f.t, f.leadHarness, f.id, n)
}

// The optional stopper has a stronger contract than ordinary Close: only
// its nil result represents confirmed disposal. A nil generic Close cannot
// substitute for this interface.
type piDegenerationNoStopper struct{ *piFixtureHolders }

var _ wsholder.ShardHost = (*piDegenerationHolders)(nil)

// piDegenerationSDK is an offline conversation fixture, not a provider or SDK
// cancellation claim. Its on-disk history makes replacement and restoration
// assertions observable through the real holder protocol.
type piDegenerationSDK struct {
	Type      string `json:"type"`
	file      string
	SessionID string
	History   []string
}

func openPiDegenerationSDK(dir, id string) *piDegenerationSDK {
	if os.MkdirAll(dir, 0700) != nil {
		return nil
	}
	s := &piDegenerationSDK{Type: "session", file: filepath.Join(dir, "degeneration-session.json"), SessionID: "sdk-" + id, History: []string{"earlier-history"}}
	raw, err := os.ReadFile(s.file)
	if err == nil {
		if json.Unmarshal(raw, s) != nil {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return nil
	}
	if !s.save() {
		return nil
	}
	return s
}
func (s *piDegenerationSDK) save() bool {
	raw, err := json.Marshal(s)
	return err == nil && os.WriteFile(s.file, raw, 0600) == nil
}
func (s *piTestSession) handleDegeneration(typ, mode, kind, message string, checkpoint json.RawMessage, data map[string]any, emit func(any)) (bool, bool) {
	sdk := s.degeneration
	switch typ {
	case "prompt":
		data["disposition"] = "started"
		data["wsCheckpoint"] = map[string]any{"sessionId": sdk.SessionID, "leafId": strconv.Itoa(len(sdk.History))}
		sdk.History = append(sdk.History, message)
		return false, sdk.save()
	case "abort":
		if s.abortMode == "blocked" {
			return true, true
		}
		// An ack deliberately leaves the original stream unsettled.
		if s.abortMode == "ack" {
			return false, true
		}
		s.streaming = false
		emit(map[string]any{"type": "agent_settled", "aborted": true})
	case "ws_restore_checkpoint":
		var cp struct{ SessionID, LeafID string }
		if json.Unmarshal(checkpoint, &cp) != nil {
			return false, false
		}
		leaf, err := strconv.Atoi(cp.LeafID)
		if err != nil || cp.SessionID != sdk.SessionID || leaf < 1 || leaf > len(sdk.History) {
			return false, false
		}
		sdk.History = sdk.History[:leaf]
		data["restored"] = true
		return false, sdk.save()
	case "test_degeneration":
		s.abortMode = mode
		if kind == "" {
			kind = "thinking_delta"
		}
		sdk.History = append(sdk.History, strings.Repeat("runaway-private-sample ", 256))
		if !sdk.save() {
			return false, false
		}
		emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": kind, "delta": strings.Repeat("runaway-private-sample ", 256)}})
	case "test_degeneration_history":
		data["history"] = sdk.History
	}
	return false, true
}
