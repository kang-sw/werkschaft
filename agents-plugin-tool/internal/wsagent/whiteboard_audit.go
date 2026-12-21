package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// RunWhiteboardAudit resolves the small tier and runs the supplied audit in an
// isolated one-shot slot. Call it from background work: routing and binding
// resolution may read project configuration. The caller owns prompt and schema.
func (r *Runner) RunWhiteboardAudit(ctx context.Context, pool SupervisorPool, root, replyID, harness, prompt, system string, schema json.RawMessage) (string, error) {
	if pool == nil {
		return "", errors.New("whiteboard audit pool is unavailable")
	}
	cfg := r.opts.Config
	cfg.RepoRoot = root
	caller := AgentCaller{Config: cfg, Parent: ParentRef{ReplyID: replyID}, Harness: harness}
	graph, err := r.tierGraph(caller)
	if err != nil {
		return "", err
	}
	// This internal call uses bare small routing; it needs no packaged role
	// node. Attribution still distinguishes it from automated supervision.
	routed, err := graph.Resolve("small", harness, r.RootLeadHarness(caller))
	if err != nil {
		return "", err
	}
	target := TierRuntimeHarness(routed.Harness)
	if err := disabledHarnessError(cfg, target); err != nil {
		return "", err
	}
	if target == "" || !pool.SupportsHarness(target) {
		return "", fmt.Errorf("whiteboard audit resolves to %q, which the ephemeral pool cannot run", target)
	}
	binding, err := NewTierBindingResolver(cfg, r.opts.Backends).Routed(routed)
	if err != nil {
		return "", err
	}
	if why := r.workerProviderGap(target, binding.Provider); why != "" {
		return "", errors.New(why)
	}
	return pool.Execute(ctx, EphemeralRequest{
		Acquire: AcquireSpec{
			Harness: target, Model: binding.Model, Effort: binding.Effort,
			Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: system,
		},
		Prompt: prompt, ResponseSchema: schema, Timeout: 90 * time.Second,
		Attribution: EphemeralAttribution{
			Role: "whiteboard-audit", Tier: "small", Session: replyID,
		},
	})
}

// DeliverWhiteboardAudit steers a live hosted conversation through its loop.
// External sessions are delivered by the caller through the mailbox instead.
func (r *Runner) DeliverWhiteboardAudit(replyID, text string) error {
	if c := r.convKnown(replyID); c != nil {
		delivered := false
		var deliveryErr error
		c.do(func() {
			if !c.closedMirror.Load() && r.migrationAdmissionError(replyID) == nil {
				if deliveryErr = r.checkStoredHarness(c.rec.Backend); deliveryErr != nil {
					return
				}
				c.takeSteer(text, 0)
				delivered = true
			}
		})
		if deliveryErr != nil {
			return deliveryErr
		}
		if delivered {
			return nil
		}
	}
	return fmt.Errorf("whiteboard audit hosted session %q is gone", replyID)
}
