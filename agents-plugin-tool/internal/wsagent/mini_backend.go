package wsagent

import (
	"context"
	"errors"
	"strings"
)

// SwitchMiniBackend changes a mini's next launch in place. Unlike a lead
// handoff it never starts a summary turn: the daemon ring remains the transcript.
// ID, ReplyID, WSKey and the live slot are never replaced.
func (r *Runner) SwitchMiniBackend(ctx context.Context, id string, spec HarnessSwitchSpec) (State, error) {
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	return r.act(id, func(c *conv) error {
		rec := c.record()
		if rec.CompanionRole != CompanionRoleMiniAssistant || !rec.Lead || rec.Parent != nil {
			return badRequest("session is not a mini-assistant")
		}
		// Retired Pi descriptors can still name a live holder. Never stop it.
		if IsRetiredDirectTierHarness(rec.Backend) {
			return errPiRetired
		}
		target, err := r.miniTarget(rec, spec)
		if err != nil {
			return err
		}
		if rec.Backend == target.backend && rec.Provider == target.provider && rec.Model == target.model && rec.Effort == target.effort {
			return nil
		}
		if r.durableProcess(rec.Backend) || r.durableProcess(target.backend) {
			if r.meta == nil {
				return ErrHarnessUnsupported
			}
			release, err := r.admitDurableTransition()
			if err != nil {
				return err
			}
			defer release()
			if r.durableProcess(rec.Backend) {
				if err := c.ackInboxClaims(); err != nil {
					return err
				}
			}
		}
		c.stopProcess("")
		if c.proc != nil || c.record().HolderID != "" {
			// A retry alone cannot clear the fence: the mini manager has
			// already saved the new settings, so ensuring the mini switches again.
			return categorized(errHolderNotEnded, errors.New("the mini-assistant's previous process is still being retired; restore the previous mini-assistant settings, start the mini-assistant once to clear the old process, then retry the switch"))
		}
		r.revokeToken(rec.ReplyID)
		if err := ctx.Err(); err != nil {
			return err
		}
		if rec.Backend == target.backend && rec.Provider == target.provider {
			// A manual model/effort override drops the tier bundle binding, as
			// a model change and a harness switch do (applyTier).
			if err := c.update(func(rec *Record) {
				rec.Model, rec.Effort = target.model, target.effort
				rec.TierBundle, rec.TierBundleTier = "", ""
			}); err != nil {
				return err
			}
			c.changed(false)
			c.watched()
			return nil
		}
		// Reuse the harness reset/rollback state so no old capabilities, account
		// selection, or native resume ID leaks into the replacement harness.
		previousNote := c.compactNote
		saved := c.beginHarnessSwitch(target)
		c.wmu.Lock()
		c.deferRecordPersist = false
		c.mu.Lock()
		c.rec.QuotaContinuation = nil
		c.rec.PendingCompaction = nil
		c.harnessSlotCursor = saved.targetSlotCursor
		c.syncStateLocked()
		c.mu.Unlock()
		err = c.persistHarnessSwitch(saved.prevRec.Backend)
		c.wmu.Unlock()
		if err != nil {
			c.rollbackHarnessSwitch(saved, previousNote)
			return err
		}
		c.setStatus(func() {
			c.contextTokens, c.contextCompaction = nil, nil
			c.contextWindow = 0
			c.observed, c.observations = nil, nil
		})
		c.writeRegistration()
		c.syncHost(false)
		c.changed(false)
		c.watched()
		return nil
	})
}

func (r *Runner) miniTarget(rec Record, spec HarnessSwitchSpec) (*harnessTarget, error) {
	backend := strings.TrimSpace(spec.Backend)
	if IsRetiredDirectTierHarness(backend) {
		return nil, errPiRetired
	}
	if backend == "" {
		return nil, ErrHarnessUnsupported
	}
	if err := r.checkExplicitHarness(backend); err != nil {
		return nil, err
	}
	if why := r.companionHarnessGap(backend); why != "" {
		return nil, &MiniUnavailableError{Code: "mini_harness_unavailable", Harness: backend, Message: why}
	}
	profile := LeadProfileFor(backend, r.opts.Backends)
	rp, err := r.resolve(profile, rec.Root)
	if err != nil {
		return nil, err
	}
	if !rp.Definition.Lead || rp.Definition.Backend != backend {
		return nil, ErrHarnessUnsupported
	}
	if spec.Model != "" && !modelPattern.MatchString(spec.Model) {
		return nil, badRequest("invalid mini-assistant model %q", spec.Model)
	}
	if spec.Effort != "" && !effortPattern.MatchString(spec.Effort) {
		return nil, badRequest("invalid mini-assistant effort %q", spec.Effort)
	}
	target := &harnessTarget{profile: rp.Name, backend: backend, model: rp.Definition.Model, provider: rp.Definition.Provider, effort: rp.Definition.Effort, resolved: rp}
	if spec.Model != "" {
		target.model = spec.Model
	}
	if spec.Provider != "" {
		target.provider = spec.Provider
	}
	if spec.Effort != "" {
		target.effort = spec.Effort
	}
	if admit, ok := r.opts.Backends[backend].Backend.(leadProviderAdmitter); ok {
		if err := admit.admitLeadProvider(target.provider, target.model); err != nil {
			return nil, err
		}
	} else if target.provider != "" {
		return nil, badRequest("this harness does not take a provider selection")
	}
	return target, nil
}
