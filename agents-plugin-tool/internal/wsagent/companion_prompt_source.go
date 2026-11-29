package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CompanionPromptSource supplies the live persona text of a companion-work
// (Brain) session, so a prompt persisted on its Record never outlives the
// persona, preset, pack, soul, or language it was written for. Both methods
// read memory only: the daemon keeps the persona and pack snapshots in RAM.
type CompanionPromptSource interface {
	// BrainPromptHead returns the marker-wrapped persona head for a Brain
	// launched in root; the source resolves workflow.lang against root
	// (repo or worktree first, then global). "" leaves the prompt as is.
	BrainPromptHead(root string) string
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
	src := r.companionPromptSource()
	if src == nil || rec.CompanionRole != companionRoleWork {
		return rec.CompanionSystemPrompt, false
	}
	head := src.BrainPromptHead(rec.Root)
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
	prompt, changed := c.r.refreshedCompanionPrompt(rec)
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
// reminder carries the change until the next launch writes it.
func (r *Runner) RefreshCompanionPrompt(replyID string) bool {
	r.mu.Lock()
	c, ok := r.convs[replyID]
	r.mu.Unlock()
	if !ok {
		return false
	}
	changed := false
	c.do(func() {
		before := c.record().CompanionSystemPrompt
		changed = c.refreshCompanionPrompt(c.record()).CompanionSystemPrompt != before
	})
	return changed
}
