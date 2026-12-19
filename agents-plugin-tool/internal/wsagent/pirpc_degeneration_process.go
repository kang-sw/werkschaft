package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var errPiCheckpointInvalid = errors.New("pi-rpc backend: invalid checkpoint evidence")
var errPiCheckpointRestoreFailed = errors.New("pi-rpc backend: checkpoint restore not verified")

// piPromptCapture is the exact prompt text and the SDK-verified pre-attempt
// checkpoint returned with its authoritative started response. Both survive
// mapper/process replacement only through the runner's logical turn state.
type piPromptCapture struct {
	text       string
	checkpoint json.RawMessage
	valid      bool
	revision   uint64
}

// validPiCheckpoint validates the exact private SDK checkpoint shape:
// {sessionId: non-empty string <=1024, leafId: null | non-empty string <=1024}.
func validPiCheckpoint(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 4096 {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 {
		return false
	}
	sidRaw, ok := fields["sessionId"]
	if !ok {
		return false
	}
	leafRaw, ok := fields["leafId"]
	if !ok {
		return false
	}
	var sid string
	if json.Unmarshal(sidRaw, &sid) != nil || sid == "" || len(sid) > 1024 {
		return false
	}
	leaf := bytes.TrimSpace(leafRaw)
	if bytes.Equal(leaf, []byte("null")) {
		return true
	}
	var leafID string
	if json.Unmarshal(leaf, &leafID) != nil || leafID == "" || len(leafID) > 1024 {
		return false
	}
	return true
}

func clonePiCheckpoint(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}

// capturePromptResponse records the exact text and only a positively verified
// started prompt response's wsCheckpoint. A missing/malformed receipt leaves
// the checkpoint invalid so no retry can ever be attempted.
func (p *pirpcProcess) capturePromptResponse(revision uint64, text string, raw json.RawMessage) {
	var data struct {
		Disposition  string          `json:"disposition"`
		WSCheckpoint json.RawMessage `json:"wsCheckpoint"`
	}
	valid := false
	var checkpoint json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &data) == nil && data.Disposition == "started" &&
		validPiCheckpoint(data.WSCheckpoint) {
		checkpoint = clonePiCheckpoint(data.WSCheckpoint)
		valid = true
	}
	p.promptMu.Lock()
	if p.promptCapture.revision == revision {
		p.promptCapture = piPromptCapture{text: text, checkpoint: checkpoint, valid: valid, revision: revision}
	}
	p.promptMu.Unlock()
}

func (p *pirpcProcess) promptSnapshot() piPromptCapture {
	if p == nil {
		return piPromptCapture{}
	}
	p.promptMu.Lock()
	defer p.promptMu.Unlock()
	return piPromptCapture{
		text:       p.promptCapture.text,
		checkpoint: clonePiCheckpoint(p.promptCapture.checkpoint),
		valid:      p.promptCapture.valid,
		revision:   p.promptCapture.revision,
	}
}

// invalidatePrompt makes a receipt ineligible before any new input, including
// follow_up and steers. A late response cannot resurrect an earlier receipt.
func (p *pirpcProcess) invalidatePrompt() uint64 {
	p.promptMu.Lock()
	defer p.promptMu.Unlock()
	revision := p.promptCapture.revision + 1
	p.promptCapture = piPromptCapture{revision: revision}
	return revision
}

// claimPromptRevision atomically advances the prompt revision only when
// it is still expected, clearing the receipt for the claimed re-send.
// A mismatch means newer input (or an invalidation) landed first, so the
// caller must not dispatch its retry prompt.
func (p *pirpcProcess) claimPromptRevision(expected uint64) (uint64, bool) {
	p.promptMu.Lock()
	defer p.promptMu.Unlock()
	if p.promptCapture.revision != expected {
		return 0, false
	}
	revision := expected + 1
	p.promptCapture = piPromptCapture{revision: revision}
	return revision, true
}

// Recheck the private binding at the stream's write-lock boundary. A retry
// queued behind another RPC must not reach the SDK after router revocation.
type piPromptAdmissionContext struct {
	context.Context
	cancel context.CancelFunc
	owns   func() bool
}

func (c piPromptAdmissionContext) Err() error {
	if !c.owns() {
		c.cancel()
	}
	return c.Context.Err()
}

func (p *pirpcProcess) sendDegenerationPrompt(ctx context.Context, text string, owns func() bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return p.sendPrompt(piPromptAdmissionContext{Context: ctx, cancel: cancel, owns: owns}, text, true)
}

// restoreDegeneration only restores. The actor must authorize the later prompt
// after cancellation, ownership and tool-execution checks have run again.
func (p *pirpcProcess) restoreDegeneration(ctx context.Context, checkpoint json.RawMessage) error {
	if !validPiCheckpoint(checkpoint) {
		return errPiCheckpointInvalid
	}
	raw, err := p.callContext(ctx, "restoreCheckpoint", map[string]any{
		"type": "ws_restore_checkpoint", "checkpoint": checkpoint,
	})
	if err != nil {
		return fmt.Errorf("restore checkpoint: %w", err)
	}
	var data struct {
		Restored bool `json:"restored"`
	}
	if json.Unmarshal(raw, &data) != nil || !data.Restored {
		return errPiCheckpointRestoreFailed
	}
	return nil
}

// stopDedicatedForDegeneration is the dedicated 1:1 process L2: close input,
// wait the normal grace, then terminate/kill. It suppresses the exit Fatal
// event because the runner owns degeneration settlement, and reports nil only
// once the process actually exited.
func (p *streamProcess) stopDedicatedForDegeneration() error {
	if p == nil || p.child == nil {
		return errors.New("pi-rpc backend: process unavailable")
	}
	p.once.Do(func() {
		close(p.closing)
		p.child.stop(p.exited)
	})
	select {
	case <-p.exited:
		return nil
	default:
		return errors.New("pi-rpc backend: process exit unconfirmed")
	}
}

// retireDegenerationTransport only retires the local consumer. Removing the
// table binding does not stop, acknowledge or release uncertain host capacity.
// Closing first unblocks feed/emit before finish takes feedMu; pending control
// calls also wake even when no reader will ever consume another response.
func (p *streamProcess) retireDegenerationTransport() {
	p.once.Do(func() { close(p.closing) })
	if p.holder != nil {
		p.holder.release()
	}
	p.finish(nil)
}

func piDegenerationDiagnostic(trip *degenerationTrip) string {
	if trip == nil {
		return ""
	}
	signal := strings.TrimSpace(trip.signal)
	if signal == "" {
		signal = "unknown"
	}
	return fmt.Sprintf("degeneration_aborted: signal=%s bytes=%d sample=%q", signal, trip.bytes, trip.sample)
}
