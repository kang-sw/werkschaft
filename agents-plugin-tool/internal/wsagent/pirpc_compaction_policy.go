package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const piPolicyCommand = "ws_compaction_policy"

// Only the conversation loop changes policy. Discovery can read the last
// acknowledged owner concurrently, including while a control is outstanding.
type piCompactionPolicy struct {
	managed   atomic.Bool
	legacy    bool
	checked   bool
	gen       uint64
	target    bool
	pending   string
	probeGen  uint64
	timer     <-chan time.Time
	busyUntil time.Time
}

type piPolicyState struct {
	Managed *bool `json:"wsManagedCompaction"`
	Auto    *bool `json:"autoCompactionEnabled"`
}

func (s piPolicyState) valid() bool {
	// An explicit native disk policy may itself disable auto-compaction.
	return s.Managed != nil && s.Auto != nil && !(*s.Managed && *s.Auto)
}

// decodePiPolicyState preserves field presence so an explicit null cannot be
// mistaken for a legacy host that never reported wsManagedCompaction.
func decodePiPolicyState(raw json.RawMessage) (state piPolicyState, managedPresent, autoPresent, ok bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return piPolicyState{}, false, false, false
	}
	managedRaw, managedPresent := fields["wsManagedCompaction"]
	autoRaw, autoPresent := fields["autoCompactionEnabled"]
	if managedPresent {
		var v *bool
		if json.Unmarshal(managedRaw, &v) == nil {
			state.Managed = v
		}
	}
	if autoPresent {
		var v *bool
		if json.Unmarshal(autoRaw, &v) == nil {
			state.Auto = v
		}
	}
	return state, managedPresent, autoPresent, true
}

func piPolicyProbeKind(id string) string {
	if pirpcIDKind(id) == "reattachState" {
		return "reattachState"
	}
	return "policyState"
}

func (s *piCompactionPolicy) open(raw json.RawMessage, managed bool) error {
	var state piPolicyState
	if json.Unmarshal(raw, &state) != nil || !state.valid() || *state.Managed != managed {
		return errors.New("get_state: Pi did not confirm the launch compaction policy")
	}
	s.managed.Store(managed)
	return nil
}

func (c *conv) piCompactionMode(rec Record) string {
	if rec.Backend != BackendPiRPC {
		return ""
	}
	c.mu.Lock()
	p, ok := c.proc.(*pirpcProcess)
	c.mu.Unlock()
	if !ok {
		return ""
	}
	if p.policy.managed.Load() {
		return wsconfig.CompactionModeWS
	}
	return wsconfig.CompactionModeNative
}

func (c *conv) configuredPiCompaction() bool {
	rec := c.record()
	// Pi's live policy (piCompactionMode) overrides the configured mode, so
	// launch/sync must target the same role mode selection uses: lead_mode
	// for lead-like (incl. public persistent board sidecar) conversations.
	if c.leadLikeCompaction() {
		return c.configuredLeadCompactionMode(rec) == wsconfig.CompactionModeWS
	}
	return c.configuredWorkerCompactionMode(rec) == wsconfig.CompactionModeWS
}

// Wake idle Pi loops without registering conversations or running resolver
// or host I/O on the config writer. Subscribe before checking the generation.
var piPolicyWake = struct {
	sync.Mutex
	ch chan struct{}
}{ch: make(chan struct{})}

func wakePiCompactionLoops() {
	piPolicyWake.Lock()
	close(piPolicyWake.ch)
	piPolicyWake.ch = make(chan struct{})
	piPolicyWake.Unlock()
}

func (c *conv) piPolicyProc() *pirpcProcess {
	c.mu.Lock()
	p, _ := c.proc.(*pirpcProcess)
	c.mu.Unlock()
	return p
}

func (c *conv) piPolicySignals() (<-chan struct{}, <-chan time.Time) {
	p := c.piPolicyProc()
	if p == nil || p.policy.legacy {
		return nil, nil
	}
	piPolicyWake.Lock()
	wake := piPolicyWake.ch
	piPolicyWake.Unlock()
	c.syncPiCompactionPolicy()
	return wake, p.policy.timer
}

// Keep already admitted turns and compactions under their original owner.
// The loop checks again after each event and before admitting new input.
func (c *conv) syncPiCompactionPolicy() bool {
	p := c.piPolicyProc()
	if p == nil || p.policy.legacy {
		return true
	}
	s := &p.policy
	gen := compactionConfigGen.Load()
	if s.pending != "" {
		// An unanswered readback keeps the gate shut. A later config
		// change can request a fresh observation without another mutation.
		if s.timer == nil && s.probeGen != gen {
			s.gen = gen
			p.probeCompactionPolicy(piPolicyProbeKind(s.pending))
		}
		return false
	}
	if s.timer != nil {
		if s.gen == gen && !c.turn && !c.compacting && !c.compactCommand {
			return false
		}
		// A lifecycle event supplies the drain boundary instead of a timer.
		s.timer, s.checked = nil, false
	}
	if s.gen != gen {
		s.busyUntil = time.Time{}
	}
	if s.checked && s.gen == gen {
		return true
	}
	if c.turn || c.replaying || c.wrapHold || c.compactPending != nil || c.compacting || c.compactCommand ||
		c.summaryPending != nil || c.pendingSettlement != nil || c.boardRoute.Load() != nil ||
		c.closedMirror.Load() || c.hiddenMirror.Load() || c.quitting || c.r.stopping.Load() {
		return true
	}
	s.gen, s.checked = gen, true
	s.target = c.configuredPiCompaction()
	if s.target == s.managed.Load() {
		return true
	}
	s.pending = p.nextKindID("compactionPolicy")
	s.probeGen = gen
	// The holder write is bounded. Wait for the response via the event
	// stream so shutdown, abort and preceding lifecycle events can run.
	err := p.writeLine(map[string]any{"type": piPolicyCommand, "id": s.pending, "wsManagedCompaction": s.target})
	if err != nil {
		c.piPolicyFailure("control write failed")
		p.probeCompactionPolicy("policyState")
	} else {
		s.timer = time.After(pirpcRequestTimeout)
	}
	return false
}

func (p *pirpcProcess) probeCompactionPolicy(kind string) {
	p.policy.pending = p.nextKindID(kind)
	p.policy.probeGen = compactionConfigGen.Load()
	p.policy.timer = time.After(pirpcRequestTimeout)
	p.send(map[string]any{"type": "get_state", "id": p.policy.pending})
}

func (c *conv) handlePiPolicyReply(ev *pirpcEnvelope) {
	p := c.piPolicyProc()
	if p == nil || ev.ID != p.policy.pending {
		return
	}
	s := &p.policy
	s.pending, s.timer = "", nil
	var state piPolicyState
	var managedPresent, autoPresent bool
	parsed := false
	if ev.Success {
		var ok bool
		state, managedPresent, autoPresent, ok = decodePiPolicyState(ev.Data)
		parsed = ok
	}
	switch pirpcIDKind(ev.ID) {
	case "compactionPolicy":
		switch {
		case ev.Command == piPolicyCommand && !ev.Success && ev.Error != "":
			// An explicit refusal leaves both owners unchanged. The SDK can
			// still be draining just after the runner saw the last turn end.
			if ev.Error == "Pi session is busy" {
				if s.busyUntil.IsZero() {
					s.busyUntil = time.Now().Add(pirpcRequestTimeout)
				}
				if remaining := time.Until(s.busyUntil); remaining > 0 {
					s.timer = time.After(min(remaining, time.Second))
					return
				}
			}
			c.piPolicyFailure(ev.Error)
		case ev.Command == piPolicyCommand && parsed && state.valid() && *state.Managed == s.target:
			s.managed.Store(s.target)
		default:
			c.piPolicyFailure("invalid policy acknowledgement")
			p.probeCompactionPolicy("policyState")
			return
		}
	case "reattachState":
		switch {
		case ev.Command == "get_state" && parsed && state.valid():
			s.managed.Store(*state.Managed)
		case ev.Command == "get_state" && parsed && !managedPresent && autoPresent && state.Auto != nil:
			// A pre-policy holder reports only autoCompactionEnabled. It
			// cannot be changed in place; keep the native owner until the next
			// launch without disrupting the recovered turn.
			s.legacy = true
		default:
			// Failed, malformed, explicit-null and ambiguous replies are not
			// proof of a legacy host. Hold input until a late reply, a
			// config-change readback or restart, keeping the id correlated.
			s.pending = ev.ID
			c.piPolicyFailure("cannot verify the held session policy. Input is held until policy is verified or the session restarts.")
			return
		}
	case "policyState":
		if ev.Command != "get_state" || !parsed || !state.valid() {
			c.piPolicyFailure("cannot verify Pi policy after control failure. Input is held until policy is verified or the session restarts.")
			s.pending = ev.ID
			return
		}
		s.managed.Store(*state.Managed)
	}
	c.kick()
}

func (c *conv) piPolicyTimedOut() {
	p := c.piPolicyProc()
	if p == nil {
		return
	}
	s := &p.policy
	s.timer = nil
	switch pirpcIDKind(s.pending) {
	case "compactionPolicy":
		// The write may have committed. The host serializes get_state
		// behind it. Keep admission closed until the owner is confirmed.
		c.piPolicyFailure("control timed out")
		p.probeCompactionPolicy("policyState")
	case "policyState", "reattachState":
		c.piPolicyFailure("policy verification timed out. Input is held until policy is verified or the session restarts.")
	default:
		s.checked = false
		c.kick()
	}
}

func (c *conv) piPolicyFailure(reason string) {
	msg := "Pi compaction policy: " + reason
	fmt.Fprintf(c.r.opts.Log, "agent %s: %s\n", c.rec.ReplyID, msg)
	c.setStatus(func() { c.lastErr = msg })
	c.live.writeSnapshot()
	c.changed(false)
}
