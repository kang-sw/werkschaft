package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CompanionPromptSource supplies the live persona text of a companion-work
// (Brain) session, so a prompt persisted on its Record never outlives the
// persona, preset, pack, soul, or language it was written for. Both methods
// read the persona and pack snapshots from RAM; only BrainPromptHead may read
// config files (once per process launch), never the interactive handshake path.
type CompanionPromptSource interface {
	// BrainPromptHead returns the marker-wrapped persona head for a Brain
	// launched in root; the source resolves workflow.lang against root
	// (repo or worktree first, then global), which may read config.json. It
	// is for process launches only. "" leaves the prompt as is.
	BrainPromptHead(root string) string
	// BrainPromptHeadForLang returns the same head for the already scoped
	// workflow.lang lang. It reads memory only, so an interactive Brain
	// handshake never touches the disk. "" leaves the prompt as is.
	BrainPromptHeadForLang(lang string) string
}

type companionPromptHolder struct{ src CompanionPromptSource }

// SetCompanionPromptSource installs the companion persona source. Nil removes
// it, after which companion-work prompts are launched exactly as persisted.
func (r *Runner) SetCompanionPromptSource(src CompanionPromptSource) {
	if src == nil {
		r.companionPrompts.Store(nil)
		return
	}
	r.companionPrompts.Store(&companionPromptHolder{src: src})
}

func (r *Runner) companionPromptSource() CompanionPromptSource {
	if h := r.companionPrompts.Load(); h != nil {
		return h.src
	}
	return nil
}

// refreshedCompanionPrompt returns rec's CompanionSystemPrompt with its
// persona head replaced by the source's current one, and whether that
// differs from what rec carries. A record that is not a companion-work Brain,
// or a runner without a source, reports no change.
func (r *Runner) refreshedCompanionPrompt(rec Record) (string, bool) {
	return r.refreshedCompanionPromptFor(rec, nil)
}

// refreshedCompanionPromptFor is refreshedCompanionPrompt with the persona
// head resolved for the cached workflow.lang cachedLang (memory only) when it
// is non-nil, or for rec.Root (which may read config) when it is nil.
func (r *Runner) refreshedCompanionPromptFor(rec Record, cachedLang *string) (string, bool) {
	src := r.companionPromptSource()
	if rec.CompanionRole == companionRoleRigStudio {
		// Studio instructions are daemon-owned and must follow toolset upgrades.
		if studio, ok := src.(interface{ RigStudioPrompt() string }); ok {
			if prompt := studio.RigStudioPrompt(); prompt != "" {
				return prompt, prompt != rec.CompanionSystemPrompt
			}
		}
		return rec.CompanionSystemPrompt, false
	}
	if src == nil || rec.CompanionRole != companionRoleWork {
		return rec.CompanionSystemPrompt, false
	}
	var head string
	if cachedLang != nil {
		head = src.BrainPromptHeadForLang(*cachedLang)
	} else {
		head = src.BrainPromptHead(rec.Root)
	}
	if head == "" || !wsdashboard.CompanionBrainPromptDrifted(rec.CompanionSystemPrompt, head) {
		return rec.CompanionSystemPrompt, false
	}
	return wsdashboard.ReplaceCompanionBrainPromptHead(rec.CompanionSystemPrompt, head), true
}

// refreshCompanionPrompt persists a refreshed persona head on the
// conversation's record and returns rec carrying it. Every process launch of
// a Brain (a --resume, a compaction or harness-switch rotation) runs it
// before instructions.md is written, so no launch keeps an obsolete prompt
// while a fresher companion prompt is active.
func (c *conv) refreshCompanionPrompt(rec Record) Record {
	return c.applyCompanionPromptRefresh(rec, nil)
}

// applyCompanionPromptRefresh persists the refreshed head resolved for
// cachedLang (see refreshedCompanionPromptFor).
func (c *conv) applyCompanionPromptRefresh(rec Record, cachedLang *string) Record {
	prompt, changed := c.r.refreshedCompanionPromptFor(rec, cachedLang)
	if !changed {
		return rec
	}
	c.update(func(r *Record) { r.CompanionSystemPrompt = prompt })
	rec.CompanionSystemPrompt = prompt
	return rec
}

// RefreshCompanionPrompt brings the persisted prompt of the open companion-work
// session replyID up to the source's current persona head, reporting whether
// it changed. It resolves the head for the conversation's cached workflow.lang
// (kept current by refreshAmbient), so it reads no config file; before that
// cache exists it leaves the prompt to the next launch, which refreshes it
// itself.
func (r *Runner) RefreshCompanionPrompt(replyID string) bool {
	r.mu.Lock()
	c, ok := r.convs[replyID]
	r.mu.Unlock()
	if !ok {
		return false
	}
	changed := false
	c.do(func() {
		lang := c.ambientLang.Load()
		if lang == nil {
			return
		}
		before := c.record().CompanionSystemPrompt
		changed = c.applyCompanionPromptRefresh(c.record(), lang).CompanionSystemPrompt != before
	})
	return changed
}

// RefreshAndRotateCompanionPrompt refreshes the persisted persona head of the
// open companion-work Brain session identified by target (ReplyID or WSKey)
// and, when the head actually changed and a live process is running, triggers
// a zero-LLM mechanical rotation (forceRotate: true, stage1: false, resume:
// false) so startLead() rewrites instructions.md with the new full
// <<<CHARACTERISTIC_SHEET>>> while preserving the recent conversation ring and
// session state.
//
// When the rendered prompt head did not change, it is a no-op (false, nil).
// When the Brain has no live process (c.proc == nil), Record.CompanionSystemPrompt
// is updated for the next launch and it returns (false, nil) without error.
// When a turn is active, the mechanical rotation queues for the turn's idle
// boundary without interrupting the running turn; rapid repeated switches
// coalesce cleanly.
func (r *Runner) RefreshAndRotateCompanionPrompt(target string) (rotated bool, err error) {
	if r == nil || target == "" {
		return false, nil
	}
	r.mu.Lock()
	c := r.convs[target]
	if c == nil {
		for _, cand := range r.convs {
			if cand.record().WSKey == target {
				c = cand
				break
			}
		}
	}
	r.mu.Unlock()
	if c == nil {
		return false, nil
	}
	c.do(func() {
		if c.closed || c.quitting || !c.rec.Lead || c.rec.CompanionRole != companionRoleWork {
			return
		}
		before := c.record().CompanionSystemPrompt
		after := c.refreshCompanionPrompt(c.record()).CompanionSystemPrompt
		if after == before {
			return
		}
		if c.proc == nil {
			return
		}
		rotated = true
		if c.compactPending != nil {
			// Coalesce rapid persona switches or an already-queued compaction
			// without clobbering a pending compaction's resume flag or summary.
			req := c.compactPending
			req.promptRefresh = true
			req.forceRotate = true
			if !req.stage1 {
				req.rotate = true
			}
			c.publishCompaction(false)
			c.kick()
			err = req.err
			return
		}
		req := &compactRequest{
			resume:        false,
			stage1:        false,
			forceRotate:   true,
			rotate:        true,
			promptRefresh: true,
			triggerPath:   "companion_persona_refresh",
		}
		c.compactPending = req
		c.publishCompaction(false)
		c.kick()
		err = req.err
	})
	return rotated, err
}
