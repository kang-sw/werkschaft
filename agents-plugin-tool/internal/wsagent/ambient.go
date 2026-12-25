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
func (c *conv) resolveAmbient() (block, lang string, parallel bool, err error) {
	if !c.rec.Lead {
		return "", "", false, nil
	}
	cfg := c.r.opts.Config
	cfg.RepoRoot = c.rec.Root
	if roots, ok := c.r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(c.rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
	resolver := wsconfig.NewResolver(cfg, nil, reader, nil)
	resolved, err := resolver.Get(c.rec.WSKey, wsconfig.ItemWorkflowLang)
	if err != nil {
		return "", "", false, fmt.Errorf("resolve workflow.lang ambient: %w", err)
	}
	var instructions []string
	if li := WorkflowLanguageInstruction(resolved.Value); li != "" {
		instructions = append(instructions, li)
	}
	if cfg.RepoRoot != "" && wsstate.NewManager(wsstate.Options{CacheHome: cfg.CacheHome, Env: cfg.Env}).ParallelWorktreeMode(cfg.RepoRoot) {
		parallel = true
	}
	return ambientBlock(strings.Join(instructions, "\n")), strings.TrimSpace(resolved.Value), parallel, nil
}

// refreshAmbient replaces the loop-owned cache after creation/restoration or
// a successful config.tune / RefreshAmbient. A failed refresh keeps the last
// known-good block.
func (c *conv) refreshAmbient() {
	block, lang, parallel, err := c.resolveAmbient()
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
		return
	}
	c.ambient = block
	c.parallelWorktree = parallel
	// The same resolution, kept for readers outside the loop (the language
	// of a machine-facing notice; ExecStopNote).
	c.ambientLang.Store(&lang)
}

// turnInput composes model-only turn input. Compaction notes go first, then
// passive dashboard receipts and board notices, then the turn body; ambient
// stays last. These additions stay out of dashboard and history user text.
//
// whiteboard is the whiteboard-only state the turn's entries leave; a lead in
// the sticky whiteboard-only state (Record.WhiteboardOnly) gets the directive
// on every turn, not just the one a flagged message opens. The directive joins
// the ambient block once, model-only.
func (c *conv) turnInput(text string, whiteboard bool) string {
	whiteboardOnly := c.rec.Lead && (whiteboard || c.rec.WhiteboardOnly)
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
	return c.appendAmbient(text, whiteboardOnly)
}

// appendAmbient appends the conversation's cached <ws-ambient> block to text,
// folding in companion live context and the current board directive when applicable.
func (c *conv) appendAmbient(text string, whiteboardOnly bool) string {
	ambient := ambientWithDirective(c.ambient, c.compactionAmbientBlock())
	ambient = ambientWithDirective(ambient, c.computerUseAmbient())
	ambient = ambientWithDirective(ambient, c.curlAccessAmbient())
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

// whiteboardFirstDirective is what a message sent with the composer's
// whiteboard-only toggle on adds to the model's input.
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
// whiteboard state: the steering paths call noteSteerWhiteboard first, and
// folding recs again over the result changes nothing.
func (c *conv) steerWithDirective(text string, recs []wsinbox.Record) string {
	return c.steerWithAmbientDirective(text, recs, c.compactionAmbientBlock())
}

func (c *conv) steerWithAmbientDirective(text string, recs []wsinbox.Record, directive string) string {
	whiteboard := c.rec.Lead && whiteboardOnlyAfterRecs(c.rec.WhiteboardOnly, recs)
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
// when flagged and Clean the plain text a requeue falls back to.
func (c *conv) directedSteer(text string, recs []wsinbox.Record, mark uint64) durableSteer {
	steer := durableSteer{Text: c.steerWithDirective(text, recs), Mark: mark}
	steer.Text, steer.passive = c.passiveSteer(steer.Text, recs)
	if steer.Text != text {
		steer.Clean = text
	}
	return steer
}

// RefreshAmbient synchronously republishes every open hosted lead's rendered
// ambient block. config.tune calls it only after a successful workflow.lang
// set/reset, so the next turn observes the new value without polling files.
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
