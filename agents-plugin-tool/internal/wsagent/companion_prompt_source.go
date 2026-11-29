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
	// BrainToneReminder returns the concise per-turn persona and tone
	// reminder for the already scoped workflow.lang lang; "" for none.
	BrainToneReminder(lang string) string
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

// companionToneReminder is the per-turn persona/tone reminder a companion-work
// turn carries in its ambient block ("" for any other conversation). It uses
// the workflow.lang the ambient block was resolved with, so no config file is
// read per turn.
func (c *conv) companionToneReminder() string {
	if !c.rec.Lead || c.rec.CompanionRole != companionRoleWork || c.r == nil {
		return ""
	}
	src := c.r.companionPromptSource()
	if src == nil {
		return ""
	}
	lang := ""
	if p := c.ambientLang.Load(); p != nil {
		lang = *p
	}
	return src.BrainToneReminder(lang)
}

// RefreshCompanionPrompt brings the persisted prompt of the open companion-work
// session replyID up to the source's current persona head, reporting whether
// it changed. The live process keeps its launch prompt; the per-turn tone
// reminder carries the change until the next launch writes it. It resolves the
// head for the conversation's cached workflow.lang (kept current by
// refreshAmbient), so it reads no config file; before that cache exists it
// leaves the prompt to the next launch, which refreshes it itself.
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
