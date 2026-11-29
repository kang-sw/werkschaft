package main

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// scopedWorkflowLang resolves workflow.lang for a Brain launched in root: the
// repo or worktree layer first, then the global layer (wsconfig.Resolver), and
// the daemon's in-memory global value when the lookup yields nothing. The
// persona's voice_by_lang overlay is chosen from this value, so a repo-scoped
// "Korean" activates voice_by_lang["ko"] instead of being ignored for a
// global-only read.
func (r *companionRuntime) scopedWorkflowLang(d *wsdashboard.Daemon, root string) string {
	opts := r.configOpts
	opts.RepoRoot = root
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if resolved, err := resolver.Get("", wsconfig.ItemWorkflowLang); err == nil {
		if lang := strings.TrimSpace(resolved.Value); lang != "" {
			return lang
		}
	}
	if d != nil {
		return d.CompanionGlobalWorkflowLang()
	}
	return ""
}

// brainPromptObsolete reports whether the open companion-work session replyID
// carries a system prompt with no persona-first head (written before the
// marker existed), which only a clean handoff can replace.
func (r *companionRuntime) brainPromptObsolete(replyID string) bool {
	rec, known := r.agents.CompanionRecord(replyID)
	return known && wsdashboard.CompanionBrainPromptObsolete(rec.CompanionSystemPrompt)
}

// BrainPromptHead implements wsagent.CompanionPromptSource: the live persona
// head for a Brain launched in root. It reads memory and the two small config
// layers; the runner calls it per process launch, never per turn or per
// interactive handshake.
func (r *companionRuntime) BrainPromptHead(root string) string {
	d := r.liveDaemon()
	if d == nil {
		return ""
	}
	return d.CompanionBrainPromptHead(r.scopedWorkflowLang(d, root))
}

// BrainPromptHeadForLang implements wsagent.CompanionPromptSource: the live
// persona head for the session's already scoped workflow.lang. It reads
// memory only, so a Brain handshake performs no config.json read.
func (r *companionRuntime) BrainPromptHeadForLang(lang string) string {
	d := r.liveDaemon()
	if d == nil {
		return ""
	}
	return d.CompanionBrainPromptHead(lang)
}

// BrainToneReminder implements wsagent.CompanionPromptSource: the per-turn
// persona/tone reminder for the session's already scoped workflow.lang. It
// reads memory only.
func (r *companionRuntime) BrainToneReminder(lang string) string {
	d := r.liveDaemon()
	if d == nil {
		return ""
	}
	return d.CompanionBrainToneReminder(lang)
}
