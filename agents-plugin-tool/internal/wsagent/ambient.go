package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const ambientBlockName = "ws-ambient"

// ParallelWorktreeDirective is the canonical instruction injected into both
// workflow_manual and hosted-lead <ws-ambient> blocks when per-worktree parallel
// worktree mode is active.
const ParallelWorktreeDirective = "Parallel worktree mode is active for this worktree. Never check out another branch in this worktree; whenever work requires a branch checkout or isolated edits, acquire a pooled worktree via ws/worktree.acquire and release it via ws/worktree.release when finished. Treat worktree-based parallel mode as already active for /lead-run and delegated work."

// The posture directives restate workflow.prefer_subagent for a lead whose
// installed workflow manual was rendered under the other value.
const (
	delegationOnDirective  = "Delegation posture is now `workflow.prefer_subagent=on`, replacing the posture in your workflow manual: delegate multi-file searches, command runs, and bulk edits to subagents, and check known facts directly. Review, approval, and merge gates are unchanged."
	delegationOffDirective = "Delegation posture is now `workflow.prefer_subagent=off`, replacing the posture in your workflow manual: you may explore, edit files, and run commands, builds, and tests directly, and delegation is optional. Independent review, approval, and merge gates still apply."
)

// WorkflowLanguageInstruction is the canonical workflow.lang instruction used
// by both rendered workflow text and hosted-lead turn ambient.
func WorkflowLanguageInstruction(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return ""
	}
	return "Respond to the user in " + lang +
		". Write ticket frontmatter titles and user-facing agent labels in that language. Keep all internal reasoning, subagent prompts, code comments, and other AI-authored artifacts in English."
}

func ambientBlock(instruction string) string {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return ""
	}
	return "<" + ambientBlockName + ">\n" + instruction + "\n</" + ambientBlockName + ">"
}

// resolveAmbient resolves one conversation's ambient block outside its send
// path. The key store is an optional session-layer reader; older/test stores
// without that capability still resolve global, repo, and builtin values.
func (c *conv) resolveAmbient() (block, lang, posture string, parallel bool, err error) {
	rec := c.record()
	if !rec.Lead {
		return "", "", "", false, nil
	}
	cfg := c.r.workflowModeConfigOptions(rec)
	reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
	resolver := wsconfig.NewResolver(cfg, nil, reader, nil)
	resolved, err := resolver.Get(rec.WSKey, wsconfig.ItemWorkflowLang)
	if err != nil {
		return "", "", "", false, fmt.Errorf("resolve workflow.lang ambient: %w", err)
	}
	if workflowModeProjected(rec) {
		if posture, err = c.r.effectiveDelegationPosture(cfg, rec.WSKey); err != nil {
			return "", "", "", false, err
		}
	}
	var instructions []string
	if li := WorkflowLanguageInstruction(resolved.Value); li != "" {
		instructions = append(instructions, li)
	}
	if cfg.RepoRoot != "" && wsstate.NewManager(wsstate.Options{CacheHome: cfg.CacheHome, Env: cfg.Env}).ParallelWorktreeMode(cfg.RepoRoot) {
		parallel = true
	}
	return ambientBlock(strings.Join(instructions, "\n")), strings.TrimSpace(resolved.Value), posture, parallel, nil
}

// refreshAmbient replaces the loop-owned cache after creation/restoration or
// a successful config.tune / RefreshAmbient. A failed refresh keeps the last
// known-good block.
func (c *conv) refreshAmbient() {
	block, lang, posture, parallel, err := c.resolveAmbient()
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
		return
	}
	c.ambient = block
	c.parallelWorktree = parallel
	c.delegationPosture = posture
	// The same resolution, kept for readers outside the loop (the language
	// of a machine-facing notice; ExecStopNote).
	c.ambientLang.Store(&lang)
}

// turnInput composes model-only turn input. Compaction notes go first, then
// passive dashboard receipts and board notices, then the turn body; ambient
// stays last. These additions stay out of dashboard and history user text.
//
// A lead in whiteboard-only mode (Record.WhiteboardOnly) gets the directive on
// every turn; message inputs never change the mode. The directive joins the
// ambient block once, model-only.
func (c *conv) turnInput(text string) string {
	whiteboardOnly := c.rec.Lead && c.rec.WhiteboardOnly
	if block, took := c.passiveForSend(whiteboardOnly, !c.rec.Lead && c.rec.Parent != nil); block != "" || len(took) > 0 {
		// Passive receipts and board notices ride this send; they are
		// acknowledged only once the send is accepted (passiveTook). Takes
		// whose content was suppressed (an escalated card) still ack.
		c.passiveTook = took
		if block == "" {
			// Nothing to render; the input stays as it was.
		} else if strings.TrimSpace(text) == "" {
			text = block
		} else {
			text = block + "\n\n" + text
		}
	}
	text = c.compactInput(text)
	return ambientWithDirective(c.appendAmbient(text, whiteboardOnly), c.leadWake.Text)
}

// appendAmbient appends the conversation's cached <ws-ambient> block to text,
// folding in companion live context and the current board directive when applicable.
func (c *conv) appendAmbient(text string, whiteboardOnly bool) string {
	ambient := ambientWithDirective(c.ambient, c.compactionAmbientBlock())
	ambient = ambientWithDirective(ambient, c.delegationPostureAmbient())
	ambient = ambientWithDirective(ambient, c.computerUseAmbient())
	ambient = ambientWithDirective(ambient, c.curlAccessAmbient())
	ambient = ambientWithDirective(ambient, c.restartDenialAmbient())
	if c.rec.CompanionRole == companionRoleRigStudio && c.r.opts.CompanionStudioContext != nil {
		ambient = ambientWithDirective(ambient, c.r.opts.CompanionStudioContext(c.rec.ReplyID))
	}
	if live := c.companionLiveBlock(); live != "" {
		// The Brain's roster and focus: a full snapshot on a context's first
		// turn, then only changes (companion_live.go).
		ambient = ambientWithDirective(ambient, live)
	}
	if whiteboardOnly {
		ambient = ambientWithDirective(ambient, c.boardDirective())
	}
	if ambient == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return ambient
	}
	return text + "\n\n" + ambient
}

// delegationPostureAmbient is the posture line of the turn being composed. It
// repeats on every turn while the current posture differs from the stamp. While
// they match it is silent, unless the last accepted line stated the other
// posture: that line still overrides the manual in the model's context, so the
// current posture goes out until one turn carrying it is accepted. When the
// stamp is unknown, the current posture likewise goes out until accepted, and
// compactionAmbientSettled then makes it the stamp. It reads memory alone.
func (c *conv) delegationPostureAmbient() string {
	if c.delegationPosture == "" {
		return ""
	}
	if c.delegationPosture == c.delegationPostureStamp &&
		(c.delegationPostureTold == "" || c.delegationPostureTold == c.delegationPosture) {
		return ""
	}
	c.compactionAmbient.pendingPosture = c.delegationPosture
	if c.delegationPosture == delegationPostureOn {
		return delegationOnDirective
	}
	return delegationOffDirective
}

// manualDelegationPosture resolves the posture a manual about to be rendered
// for rec carries, "" when rec has no workflow manual or the read failed. Read
// it before rendering: a flip in between then shows as a mismatch, which the
// next turn corrects, instead of a match that hides it.
func (c *conv) manualDelegationPosture(rec Record) string {
	if !workflowModeProjected(rec) {
		return ""
	}
	posture, err := c.r.effectiveDelegationPosture(c.r.workflowModeConfigOptions(rec), rec.WSKey)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: delegation posture unknown: %v\n", rec.ReplyID, err)
		return ""
	}
	return posture
}

// stampLaunchPosture records the posture a freshly launched process was
// composed with, "" when it is unknown. installed reports whether the launch
// put those instructions in effect; a resume that may have kept the earlier
// ones leaves the stamp unknown, so the next accepted turn states the posture.
func (c *conv) stampLaunchPosture(posture string, installed bool) {
	if posture != "" {
		c.delegationPosture = posture
	}
	c.delegationPostureTold = ""
	c.delegationPostureStamp = ""
	if installed {
		c.delegationPostureStamp = posture
	}
}

// whiteboardFirstDirective is what a message sent with the composer's
// whiteboard-only mode adds to the model's input.
const whiteboardFirstDirective = "The user reads your output through the whiteboard only. Use wb:log for status milestones, wb:reply for brief direct answers (~1 paragraph), and wb:panel for longer explanations or durable content; keep plain-text output to a minimum."

func (c *conv) boardDirective() string {
	if c.rec.BoardSidecarEnabled {
		return "The user reads only the whiteboard. Verify whiteboard.execute is available and use it for progress and replies. Keep chat to a brief acknowledgement."
	}
	return whiteboardFirstDirective
}

// ambientWithDirective joins directive into block, an already rendered
// ambient block (empty when none), keeping a single <ws-ambient> element.
func ambientWithDirective(block, directive string) string {
	if directive == "" {
		return block
	}
	closing := "\n</" + ambientBlockName + ">"
	if block == "" {
		return ambientBlock(directive)
	}
	if body, ok := strings.CutSuffix(block, closing); ok {
		return body + "\n" + directive + closing
	}
	return block + "\n\n" + ambientBlock(directive)
}

// steerWithDirective appends the whiteboard-only and/or parallel-worktree
// directives inside a single <ws-ambient> block to a steered text when
// applicable; otherwise the text is returned unchanged. It does not persist
// whiteboard state: the directive follows Record.WhiteboardOnly alone.
func (c *conv) steerWithDirective(text string) string {
	return c.steerWithAmbientDirective(text, c.compactionAmbientBlock())
}

func (c *conv) steerWithAmbientDirective(text, directive string) string {
	whiteboard := c.rec.Lead && c.rec.WhiteboardOnly
	if !whiteboard && directive == "" {
		return text
	}
	if whiteboard {
		text = ambientWithDirective(text, c.boardDirective())
	}
	if directive != "" {
		text = ambientWithDirective(text, directive)
	}
	return text
}

// directedSteer builds the durable steer for recs: Text carries the directive
// when the lead is in whiteboard-only mode (or a compaction ambient applies),
// and Clean is the plain text a requeue falls back to.
func (c *conv) directedSteer(text string, recs []wsinbox.Record, mark uint64) durableSteer {
	steer := durableSteer{Text: c.steerWithDirective(text), Mark: mark}
	steer.Text, steer.passive = c.passiveSteer(steer.Text, recs)
	if steer.Text != text {
		steer.Clean = text
	}
	return steer
}

// RefreshAmbient synchronously republishes every open hosted lead's rendered
// ambient inputs. Config writers call it only after a successful workflow.lang
// or workflow.prefer_subagent set/reset, so the next turn observes the new
// value without polling files.
func (r *Runner) RefreshAmbient() {
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		c.do(func() { c.refreshAmbient() })
	}
}
