package main

import (
	"context"
	"fmt"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// workLaunchMu owns the transaction; mu protects fields also read by actor
// callbacks. A failed launch keeps the frozen fold and staged recipient so a
// retry never summarizes a different window or reverses an existing binding.
type companionHandoff struct {
	source, key string
	target      string
	ctx         context.Context
	cancel      context.CancelFunc
	fold        *wsagent.CompanionFold
	checkpoint  string
	carry       []wslive.RingRecord
	running     bool
	published   bool
	err         error
}

func (r *companionRuntime) handoffInfo(h *companionHandoff, tier, persona string, ready bool) wsdashboard.CompanionBrainInfo {
	id, key := h.source, h.key
	r.mu.Lock()
	published, target := h.published, h.target
	r.mu.Unlock()
	if published {
		id = target
	}
	rec, _ := r.agents.CompanionRecord(id)
	if rec.WSKey != "" {
		key = rec.WSKey
	}
	return wsdashboard.CompanionBrainInfo{
		ReplyID: id, WSKey: key, Harness: rec.Backend, Model: rec.Model,
		Tier: tier, PersonaName: persona, Ready: ready,
	}
}

// continueHandoffLocked runs before any prompt/spec/choice mutation. The first
// GET after an asynchronous failure exposes that failure; the next retries.
func (r *companionRuntime) continueHandoffLocked(d *wsdashboard.Daemon, tier, persona string) (wsdashboard.CompanionBrainInfo, error, bool) {
	r.mu.Lock()
	h := r.workHandoff
	if h == nil {
		r.mu.Unlock()
		return wsdashboard.CompanionBrainInfo{}, nil, false
	}
	running, err := h.running, h.err
	h.err = nil
	r.mu.Unlock()
	if err != nil {
		return r.handoffInfo(h, tier, persona, false), err, true
	}
	if running {
		return r.handoffInfo(h, tier, persona, true), nil, true
	}
	info, err := r.finishHandoffLocked(d, h, tier, persona)
	return info, err, true
}

// beginHandoffLocked freezes and retires the old process before releasing the
// launch lock. Begin performs no inference; only Fold belongs in the background.
func (r *companionRuntime) beginHandoffLocked(d *wsdashboard.Daemon, tier, persona, source, key string) (wsdashboard.CompanionBrainInfo, error, bool) {
	target, staged := r.agents.CompanionHandoffDestination(source)
	var fold *wsagent.CompanionFold
	var err error
	if !staged {
		fold, err = r.agents.BeginCompanionHandoff(source)
	} else if prior, ok := r.agents.CompanionRecord(source); ok && prior.ClosedAt == "" {
		// Reset cancellation after disable in the same runner. The staged
		// prompt is authoritative: do not Fold or record a new audit window.
		_, err = r.agents.BeginCompanionHandoff(source)
	}
	if err != nil {
		return wsdashboard.CompanionBrainInfo{Tier: tier, PersonaName: persona}, err, true
	}
	if !staged && fold == nil && !r.agents.IsCompanionHandoffHeld(source) {
		return wsdashboard.CompanionBrainInfo{}, nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &companionHandoff{source: source, key: key, ctx: ctx, cancel: cancel, fold: fold}
	if staged {
		h.target = target.ReplyID
	}
	r.mu.Lock()
	if r.closedRuntime {
		r.mu.Unlock()
		cancel()
		r.agents.CancelCompanionHandoff(source)
		return wsdashboard.CompanionBrainInfo{}, fmt.Errorf("companion runtime is closed"), true
	}
	h.published = staged && r.workReplyID == target.ReplyID
	r.workHandoff = h
	r.mu.Unlock()

	if fold == nil || staged {
		info, err := r.finishHandoffLocked(d, h, tier, persona)
		return info, err, true
	}
	r.mu.Lock()
	h.running = true
	r.mu.Unlock()
	info := r.handoffInfo(h, tier, persona, true)
	r.spawn(func() {
		checkpoint, carry, err := fold.Fold(ctx)
		r.workLaunchMu.Lock()
		defer r.workLaunchMu.Unlock()
		r.mu.Lock()
		current := r.workHandoff == h
		h.running = false
		r.mu.Unlock()
		if !current || ctx.Err() != nil {
			return
		}
		h.checkpoint, h.carry = checkpoint, carry
		if err == nil {
			_, err = r.finishHandoffLocked(d, h, tier, persona)
		}
		if err != nil {
			r.mu.Lock()
			h.err = err
			r.mu.Unlock()
			fmt.Fprintf(r.logw, "companion runtime: handoff companion-work %s: %v\n", source, err)
		}
	})
	return info, nil, true
}

// checkHandoff reads only memory, so bind can call it on the source actor.
// Disable cancels under mu without workLaunchMu; explicit close cancels from
// that actor. Publication must check the same intent while holding mu.
func (r *companionRuntime) checkHandoff(d *wsdashboard.Daemon, h *companionHandoff) error {
	if err := h.ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	valid := !r.closedRuntime && r.workHandoff == h &&
		(r.workReplyID == h.source || r.workPrevID == h.source ||
			h.published && r.workReplyID == h.target)
	r.mu.Unlock()
	if !valid {
		return fmt.Errorf("companion handoff is no longer current")
	}
	if d != nil && !d.CompanionConfig().MessengerActive() {
		return fmt.Errorf("companion is disabled")
	}
	return nil
}

func (r *companionRuntime) finishHandoffLocked(d *wsdashboard.Daemon, h *companionHandoff, tier, persona string) (wsdashboard.CompanionBrainInfo, error) {
	failed := func(err error) (wsdashboard.CompanionBrainInfo, error) {
		return r.handoffInfo(h, tier, persona, false), err
	}
	if err := r.checkHandoff(d, h); err != nil {
		return failed(err)
	}
	target, staged := r.agents.CompanionHandoffDestination(h.source)
	if !staged {
		// Resolve again after inference: persona, language and model settings
		// may all have changed while the predecessor was durably held.
		spec, _, ok := r.pickLaunchResolution(mcp.CompanionRoleWork)
		if !ok {
			return failed(fmt.Errorf("no available harness backend for companion-work"))
		}
		if h.checkpoint == "" {
			var err error
			h.checkpoint, h.carry, err = r.agents.CompanionHandoffCarry(h.source, "")
			if err != nil {
				return failed(err)
			}
		}
		root := r.launchRoot()
		prompt := wsdashboard.BuildCompanionBrainSystemPrompt(wsdashboard.CharacteristicSheet{}, "", "")
		if d != nil {
			prompt, _ = d.CompanionBrainLaunchPrompt(r.scopedWorkflowLang(d, root), "")
		}
		prompt += "\n\n" + companionHandoffPreamble + "\n\n" + h.checkpoint
		if err := r.checkHandoff(d, h); err != nil {
			return failed(err)
		}
		st, err := r.agents.CreateLead(spec.Backend, root, wsagent.LeadOptions{
			CompanionRole: mcp.CompanionRoleWork, CompanionSystemPrompt: prompt,
			CompanionHandoffSource: h.source, CompanionWorkDirect: spec.Direct,
			Model: spec.Model, Effort: spec.Effort, Provider: spec.Provider,
		})
		if err != nil {
			return failed(err)
		}
		target, ok = r.agents.CompanionRecord(st.ID)
		if !ok || target.WSKey == "" {
			_, _ = r.agents.CloseConversation(st.ID)
			return failed(fmt.Errorf("companion-work session %s has no minted key", st.ID))
		}
		if _, err := r.agents.SeedCompanionRing(st.ID, h.carry); err != nil {
			_, _ = r.agents.CloseConversation(st.ID)
			return failed(err)
		}
	}
	r.mu.Lock()
	h.target = target.ReplyID
	r.mu.Unlock()
	if err := r.checkHandoff(d, h); err != nil {
		// Binding has not started on a newly-created recipient. Explicit
		// closure must not leave a recipient created after the orphan sweep.
		if !staged {
			_, _ = r.agents.CloseConversation(target.ReplyID)
		}
		return failed(err)
	}
	// Staged companion leads are resident after startup and remain held
	// until Commit activates them; Get is only a presentation read.
	if target.WSKey == "" {
		return failed(fmt.Errorf("companion-work session %s has no minted key", target.ReplyID))
	}
	if _, err := r.agents.RefreshAndRotateCompanionPrompt(target.ReplyID); err != nil {
		return failed(err)
	}
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	bind := func() error {
		if err := r.checkHandoff(d, h); err != nil {
			return err
		}
		if d != nil {
			begin := d.BeginCompanionBrainRemoteHandoff
			if r.bindHandoff != nil {
				begin = r.bindHandoff
			}
			var err error
			release, err = begin(h.source, target.ReplyID)
			return err
		}
		return nil
	}
	publish := func() { r.publishHandoff(d, h, target) }
	if err := r.agents.CommitCompanionHandoff(h.ctx, h.source, target.ReplyID, bind, publish); err != nil {
		// Binding may already have committed. Keep the exact staged target
		// and the source queue, even if activation failed after publication.
		return failed(err)
	}
	if h.fold != nil {
		if err := h.fold.RecordCut(); err != nil {
			// Publication and activation have succeeded. An audit sink failure
			// must not turn a live recipient into a failed launch or retry it.
			fmt.Fprintf(r.logw, "companion runtime: handoff audit cut %s: %v\n", h.source, err)
		}
	}
	info := r.handoffInfo(h, tier, persona, true)
	r.mu.Lock()
	if r.workHandoff == h {
		r.workHandoff = nil
	}
	r.mu.Unlock()
	h.cancel()
	return info, nil
}

// publishHandoff shares the immediate-disable fence without entering an actor.
// Canceling the context on refusal tells Commit to retain the staged hold.
func (r *companionRuntime) publishHandoff(d *wsdashboard.Daemon, h *companionHandoff, target wsagent.Record) {
	// Commit may call this on the source actor under both input gates.
	// Only publish identity here; never call an actor or acquire launchMu.
	r.mu.Lock()
	// This is the publication boundary shared with immediate disable.
	// A veto cancels Commit's context before it may release the input hold.
	if h.ctx.Err() != nil || r.closedRuntime || r.workHandoff != h {
		h.cancel()
		r.mu.Unlock()
		return
	}
	r.workReplyID, r.workWSKey, r.workPrevID = target.ReplyID, target.WSKey, ""
	r.workSeededFromLegacy, r.workSkipLegacySeed = false, false
	if !h.published {
		r.workLaunches++
		r.workHandoffs++
	}
	h.published = true
	if h.key != "" {
		r.closedWorkKeys[h.key] = struct{}{}
	}
	r.mu.Unlock()
	if d != nil {
		d.SetCompanionBrainReplyID(target.ReplyID)
	}
}
