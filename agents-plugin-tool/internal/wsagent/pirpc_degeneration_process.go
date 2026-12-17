package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var errPiCheckpointInvalid = errors.New("pi-rpc backend: invalid checkpoint evidence")
var errPiCheckpointRestoreFailed = errors.New("pi-rpc backend: checkpoint restore not verified")
var errPiDegenerationRetrySent = errors.New("pi-rpc backend: degeneration retry already sent")

// piPromptCapture is the exact prompt text and the SDK-verified pre-attempt
// checkpoint returned with its authoritative started response. Both survive
// mapper/process replacement only through the runner's logical turn state.
type piPromptCapture struct {
	text       string
	checkpoint json.RawMessage
	valid      bool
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
func (p *pirpcProcess) capturePromptResponse(text string, raw json.RawMessage) {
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
	p.promptCapture = piPromptCapture{text: text, checkpoint: checkpoint, valid: valid}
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
	}
}

// DegenerationAbort writes the L1 abort request asynchronously from the
// runner actor. It registers the abort id before the write so a settlement
// racing the response is still attributed.
func (p *pirpcProcess) DegenerationAbort() error {
	if p == nil || p.streamProcess == nil {
		return errors.New("pi-rpc backend: abort unavailable")
	}
	id := p.nextKindID("abort")
	p.m.mu.Lock()
	if p.m.abortIDs == nil {
		p.m.abortIDs = make(map[string]struct{})
	}
	p.m.abortIDs[id] = struct{}{}
	p.m.mu.Unlock()
	_, err := p.requestBodyID(id, "abort", map[string]any{"type": "abort"}, pirpcRequestTimeout)
	if err != nil {
		p.m.mu.Lock()
		delete(p.m.abortIDs, id)
		p.m.mu.Unlock()
	}
	return err
}

// RestoreAndSendDegeneration verifies the SDK checkpoint restore positively
// (success:true and data.restored===true) before sending the exact original
// prompt text exactly once. Any failure returns without a whole-session
// fallback.
func (p *pirpcProcess) RestoreAndSendDegeneration(original string, checkpoint json.RawMessage) error {
	if p == nil || p.streamProcess == nil {
		return errors.New("pi-rpc backend: retry unavailable")
	}
	if original == "" || !validPiCheckpoint(checkpoint) {
		return errPiCheckpointInvalid
	}
	p.promptMu.Lock()
	if p.degRetrySent {
		p.promptMu.Unlock()
		return errPiDegenerationRetrySent
	}
	p.promptMu.Unlock()
	raw, err := p.call("restoreCheckpoint", map[string]any{
		"type":       "ws_restore_checkpoint",
		"checkpoint": json.RawMessage(clonePiCheckpoint(checkpoint)),
	})
	if err != nil {
		return fmt.Errorf("restore checkpoint: %w", err)
	}
	var data struct {
		Restored bool `json:"restored"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &data) != nil || !data.Restored {
		return errPiCheckpointRestoreFailed
	}
	p.promptMu.Lock()
	if p.degRetrySent {
		p.promptMu.Unlock()
		return errPiDegenerationRetrySent
	}
	p.degRetrySent = true
	p.promptMu.Unlock()
	return p.Send(original)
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

// closeAfterShardDisposal releases the exact disposed holder binding and ends
// the local stream without issuing a second Stop.
func (p *streamProcess) closeAfterShardDisposal() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		close(p.closing)
		if p.holder != nil {
			p.holder.release()
		}
		p.finish(nil)
	})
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
