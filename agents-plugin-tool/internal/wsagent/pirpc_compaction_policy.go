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
	if rec.Lead {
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

func (c *conv) piPolicySignals() (<-chan struct{}, <-chan time.Time) {
	p, ok := c.proc.(*pirpcProcess)
	if !ok || p.policy.legacy {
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
	p, ok := c.proc.(*pirpcProcess)
	if !ok || p.policy.legacy {
		return true
	}
	s := &p.policy
	gen := compactionConfigGen.Load()
	if s.pending != "" {
		// An unanswered readback keeps the gate shut. A later config
		// change can request a fresh observation without another mutation.
		if s.timer == nil && s.gen != gen {
			s.gen = gen
			p.probeCompactionPolicy("policyState")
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
		c.closed || c.hidden || c.quitting || c.r.stopping.Load() {
		return true
	}
	s.gen, s.checked = gen, true
	s.target = c.configuredPiCompaction()
	if s.target == s.managed.Load() {
		return true
	}
	s.pending = p.nextKindID("compactionPolicy")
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
	p.policy.timer = time.After(pirpcRequestTimeout)
	p.send(map[string]any{"type": "get_state", "id": p.policy.pending})
}

func (c *conv) handlePiPolicyReply(ev *pirpcEnvelope) {
	p, ok := c.proc.(*pirpcProcess)
	if !ok || ev.ID != p.policy.pending {
		return
	}
	s := &p.policy
	s.pending, s.timer = "", nil
	var state piPolicyState
	parsed := ev.Success && json.Unmarshal(ev.Data, &state) == nil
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
		// A pre-policy holder cannot be changed in place. Keep the native
		// owner until the next launch without disrupting the recovered turn.
		if ev.Command == "get_state" && parsed && state.valid() {
			s.managed.Store(*state.Managed)
		} else {
			s.legacy = true
			if !parsed || ev.Command != "get_state" || state.Managed != nil {
				c.piPolicyFailure("invalid held session policy, retaining native compaction")
			}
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
	p := c.proc.(*pirpcProcess)
	s := &p.policy
	s.timer = nil
	switch pirpcIDKind(s.pending) {
	case "compactionPolicy":
		// The write may have committed. The host serializes get_state
		// behind it. Keep admission closed until the owner is confirmed.
		c.piPolicyFailure("control timed out")
		p.probeCompactionPolicy("policyState")
	case "policyState":
		c.piPolicyFailure("policy verification timed out. Input is held until policy is verified or the session restarts.")
	case "reattachState":
		s.pending, s.legacy = "", true
		c.piPolicyFailure("cannot verify the held session policy, retaining native compaction")
		c.kick()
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
