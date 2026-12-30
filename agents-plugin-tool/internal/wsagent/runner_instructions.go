package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Instruction files a process appends to its system prompt, and the lead workflow manual.

const hostedLeadCronGuidance = "For delayed or recurring prompts that must wake this session across manual sleep or auto-parking, prefer daemon-persistent `ws/cron` over harness-local in-process timers such as a native `schedule` tool."

// composeInstructions writes the instruction file a process appends to the
// harness's own system prompt: agent.spawn's system prompt, the profile's
// instruction file or builtin text, workerNotes (when non-empty, for every
// profile unless PlaybookNoRepoContextMarker suppresses ambient repo context),
// and, when the profile allows ws tools, the conversation's ws
// session key and direct parent's reply address, followed by steer, the
// native-subagent line (Runner.subagentSteer; "" for none), and the checkout
// manuals summary index when present (also omitted under
// PlaybookNoRepoContextMarker). It returns "" when there is nothing to append.
func composeInstructions(dir string, rec Record, p Profile, level PermissionLevel, system, workerNotes, steer string, toolCatalog ...string) (string, error) {
	path, _, err := composeInstructionsWithBytes(dir, rec, p, level, false, system, workerNotes, steer, "", "", toolCatalog...)
	return path, err
}

func composeInstructionsWithBytes(dir string, rec Record, p Profile, level PermissionLevel, execLocked bool, system, workerNotes, steer, scratch, harnessInstructions string, toolCatalog ...string) (string, int, error) {
	return composeInstructionsWithPrepare(dir, rec, p, level, execLocked, system, workerNotes, steer, scratch, harnessInstructions, WorkerToolProjection{}, toolCatalog...)
}

func composeInstructionsWithPrepare(dir string, rec Record, p Profile, level PermissionLevel, execLocked bool, system, workerNotes, steer, scratch, harnessInstructions string, prepare WorkerToolProjection, toolCatalog ...string) (string, int, error) {
	if rec.silent != nil {
		// The private explorer has no mailbox, scratch space or delegation.
		system = "Use only the available read-only tools. Omit session_key on ws calls. Return your answer directly."
		if rec.silent.board != nil {
			system = "Execute only this whiteboard request. Use only the supplied tools. Omit session_key on ws calls. Return your answer directly."
		} else {
			// The one exception to answering is the single Lead hand-off.
			system += " When the request needs edits, decisions, execution or the owning Lead's conversation context, call router.escalate_to_lead once, then end your turn briefly; if it returns failed or unavailable, answer normally."
		}
	}
	if rec.silent != nil || rec.WebResearchOnly || webResearchPrompt(system) {
		path := filepath.Join(dir, "instructions.md")
		data := []byte(strings.TrimSpace(system) + "\n")
		if err := writeFileAtomic(path, data, 0o600); err != nil {
			return "", 0, err
		}
		return path, len(data), nil
	}
	activePrepare := prepare.PrepareMode == "enforce" && !rec.Lead && !PrepareExemptProfile(rec.Profile) && !PrepareExemptProfile(rec.Playbook)
	// Off, shadow, warn, degraded and exempt launches keep the legacy
	// reporting decisions so their instruction bytes stay unchanged; only an
	// active prepare launch adds the opt-out, address and projection checks.
	canSend := slices.Contains(p.WSTools, "mailbox.send")
	parentAddress := rec.Parent != nil
	if activePrepare {
		canSend = canSend && prepare.PrepareReporting && !slices.Contains(strings.Split(system, "\n"), PlaybookNoMailboxMarker)
		parentAddress = parentAddress && wsmailbox.IsValidReplyID(rec.Parent.ReplyID)
	}
	reporting := canSend && parentAddress
	noRepoContext := noRepoContextPrompt(system)
	var parts []string
	if text := strings.TrimSpace(system); text != "" {
		parts = append(parts, text)
	}
	if text, ok := p.BuiltinInstructions(); ok {
		parts = append(parts, strings.TrimSpace(text))
	} else if path := p.InstructionsPath(rec.Root); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", 0, fmt.Errorf("agent profile %q: read instruction file: %w", rec.Profile, err)
		}
		parts = append(parts, strings.TrimSpace(string(raw)))
	}
	if !noRepoContext {
		if text := strings.TrimSpace(workerNotes); text != "" {
			parts = append(parts, text)
		}
	}
	if text := strings.TrimSpace(harnessInstructions); text != "" {
		parts = append(parts, text)
	}
	if len(p.WSTools) > 0 {
		key := fmt.Sprintf("Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call; you are already authenticated, so do not mint, log in, or escalate credentials. This key is bound to worktree `%s`; if work moves to another worktree, use a key minted for that destination (from a direct spawn there or a legitimate acquisition that returns one), because this key is never rebound.", rec.WSKey, rec.Root)
		if reporting {
			key += fmt.Sprintf(" Your direct parent's mailbox address is `id:%s`. Unless your playbook defines its own final-output contract, send your structured `done`, `blocked`, or `ask-user` report to your parent with `mailbox.send` first, then end your turn with a one-line final output that starts with that status and a short gist; your final output also reaches your parent automatically, so do not repeat the report there. Use `mailbox.send` for mid-turn updates or non-final questions while continuing work.", rec.Parent.ReplyID) + " " + hostedMailboxCodeModeHint
		}
		canSpawnPlaybook := slices.Contains(p.WSTools, AgentSpawnPlaybookTool)
		canRawSpawn := level != PermissionReadOnly && slices.Contains(p.WSTools, "agent.spawn")
		if !canSpawnPlaybook && !canRawSpawn {
			steer = strings.TrimSpace(strings.ReplaceAll(steer, hostedSpawnSteer, ""))
		} else {
			if !canSpawnPlaybook {
				steer = strings.TrimSpace(strings.ReplaceAll(steer, hostedSpawnPlaybookSteer+" ", ""))
			}
			if !canRawSpawn {
				steer = strings.TrimSpace(strings.ReplaceAll(steer, hostedRawSpawnSteer, ""))
			}
		}
		if !canSend || activePrepare && !reporting {
			steer = strings.TrimSpace(strings.ReplaceAll(steer, hostedMailboxSteer, ""))
		} else if parentAddress {
			steer = strings.TrimSpace(strings.ReplaceAll(steer, " "+hostedMailboxCodeModeHint, ""))
		}
		if steer != "" {
			key += " " + steer
		}
		parts = append(parts, key)
	}
	if activePrepare {
		parts = append(parts, RenderWorkerPrepare(WorkerPrepareContext{Authority: level, McpNamespace: ReservedMCPServer, Reporting: reporting}))
	}
	// Split-base notice: path-only classification, so it never probes for a
	// .git entry at instruction time. Same-root sessions append nothing and
	// keep byte-identical output; the silent/web-research return above has
	// already bypassed this point unchanged.
	if notice := cwdMismatchNotice(rec.Root, rec.workDir()); notice != "" {
		parts = append(parts, notice)
	}
	if !rec.Lead && rec.Parent != nil && !strings.Contains(strings.Join(strings.Fields(system), " "), hostedAsyncWaitGuidance) {
		parts = append(parts, hostedAsyncWaitGuidance)
	}
	if execLocked {
		parts = append(parts, hostedExecLockedGuidance)
	}
	if scratch != "" {
		parts = append(parts, scratch)
	}
	for _, catalog := range toolCatalog {
		if text := strings.TrimSpace(catalog); text != "" {
			parts = append(parts, text)
		}
	}
	if !noRepoContext {
		// Snapshot the child's checkout once per instruction build, never per turn.
		// ManualsList opens/stat/reads/closes one directory and reads each markdown
		// file once; this adds no persisted state or lead workflow rendering.
		if manuals, err := wsdoc.ManualsList(rec.Root); err == nil && len(manuals) > 0 {
			var index strings.Builder
			index.WriteString("# Manuals")
			for _, manual := range manuals {
				fmt.Fprintf(&index, "\n- %s", manual.Path)
				if !strings.HasSuffix(manual.Path, ".local.md") && manual.Summary != "" {
					fmt.Fprintf(&index, " — %s", strings.Join(strings.Fields(manual.Summary), " "))
				}
			}
			parts = append(parts, index.String())
		}
	}
	if len(parts) == 0 {
		return "", 0, nil
	}
	path := filepath.Join(dir, "instructions.md")
	data := []byte(strings.Join(parts, "\n\n") + "\n")
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", 0, err
	}
	return path, len(data), nil
}

// composeLeadInstructions writes the instruction file a hosted lead (Claude,
// agy, Codex) appends to its system prompt: the session key the daemon minted for
// it and, when one rendered, its workflow manual. This prompt teaches both
// from the first turn without depending on a plugin or a tool call. The
// manual is a snapshot of this launch. steer is the native-subagent line
// (Runner.subagentSteer; "" for none). commands marks a lead whose backend
// has BackendRegistration.PlaybookCommands: it has no ws skills, so the
// prompt says what a `/lead-*` reference is, and the manual it carries is
// the only copy it is told to read.
func composeLeadInstructions(dir string, rec Record, manual, steer string, commands bool) (string, error) {
	path, _, err := composeLeadInstructionsWithBytes(dir, rec, manual, steer, commands, false, "")
	return path, err
}

func composeLeadInstructionsWithBytes(dir string, rec Record, manual, steer string, commands, execLocked bool, scratch string, addenda ...string) (string, int, error) {
	intro := fmt.Sprintf("Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. "+
		"This hosted session already has a key; do not mint a replacement (no ferrule call, no fresh-bootstrap key). ", rec.WSKey)
	text := hostedLeadCronGuidance + " "
	if execLocked {
		text += hostedExecLockedGuidance + " "
	}
	if steer != "" {
		text += steer + " "
	}
	if commands {
		text += "This session has no ws skills: a `/<name>` reference such as `/lead-run` names a workflow playbook. " +
			"The user runs one as that dashboard command, which sends you its playbook; you run one by reading it with the ws `playbook.read` tool and following it. "
	}
	if manual = strings.TrimSpace(manual); manual != "" && commands {
		text += "The workflow manual below is binding and stays in this prompt across compaction. " +
			"Use the session state delivered with your first turn or in a `## Hosted Session Restore` bundle: it already carries fresh `## Session State` after compaction or daemon restart, so do not call `workflow_state` right after receiving one. " +
			"Call the ws `workflow_state` tool with this key only for mid-session refreshes or if a restore bundle reports a render error.\n\n" + manual
	} else if manual != "" {
		text += "The workflow manual below is binding and stays in this prompt across compaction. " +
			"Use the session state delivered with your first turn or in a `## Hosted Session Restore` bundle: it already carries fresh `## Session State` after compaction or daemon restart, so do not call `workflow_state` right after receiving one. " +
			"Call `workflow_state` with this key only for mid-session refreshes or if a restore bundle reports a render error.\n\n" + manual
	} else {
		text += "At session start, call the workflow_manual tool with this key and follow it; after any compaction, call workflow_state for fresh session state."
	}
	if addendum := strings.TrimSpace(rec.CompanionSystemPrompt); rec.CompanionRole == companionRoleWork && addendum != "" {
		// The Brain's role and persona/voice block leads, right after the key
		// sentence: buried after the Lead manual it diluted the voice.
		text = strings.TrimRight(intro, " ") + "\n\n" + addendum + "\n\n" + text
	} else {
		text = intro + text
		if rec.CompanionRole != companionRoleWork {
			text += "\n\nPlace <ws:split/> on its own line in a reply to render separate chat bubbles when covering distinct topics or separating a status summary from a follow-up question; omit it for single-topic replies and never place it inside code blocks."
			if !rec.BoardSidecarEnabled && rec.WhiteboardOnly && rec.CompanionRole == "" {
				convention, err := wsdoc.ReadConvention("ws-view")
				if err != nil {
					return "", 0, fmt.Errorf("read ws-view convention: %w", err)
				}
				text += "\n\n" + strings.TrimSpace(convention)
			} else if !rec.BoardSidecarEnabled && !rec.WhiteboardOnly {
				text += "\n" + `In hosted chat replies, <ws:view> renders directly for structured explanations; start <ws:view> at column 0, outside code fences.
Inside <wb:panel>, wrap the view in <wb:raw>...</wb:raw>, with <ws:view> on its own line.
Use <v:article>, <v:beat num="01" title="...">, <v:lead>, <v:compare>, <v:deep>, <v:mermaid> for diagrams, and <v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart> (inline data.values only) for charts; Markdown is enabled inside <v:article>.
Read ws/convention.read(name: "ws-view") only for advanced tags or state expressions.`
			}
		}
	}
	for _, part := range addenda {
		if part = strings.TrimSpace(part); part != "" {
			text += "\n\n" + part
		}
	}
	if scratch != "" {
		text += "\n\n" + scratch
	}
	path := filepath.Join(dir, "instructions.md")
	data := []byte(text + "\n")
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", 0, err
	}
	return path, len(data), nil
}

// combineLeadManualAndAddendum joins a companion-work Brain persona/memory
// addendum with the full Lead workflow manual when either or both are
// present. The addendum leads, as in composeLeadInstructions.
func combineLeadManualAndAddendum(manual, addendum string) string {
	manual = strings.TrimSpace(manual)
	addendum = strings.TrimSpace(addendum)
	if manual == "" {
		return addendum
	}
	if addendum == "" {
		return manual
	}
	return addendum + "\n\n" + manual
}

// composeCompanionInstructions writes the instruction file for a daemon-managed
// companion hosted session (Tier-1 companion-body or Tier-2 companion-work).
// It injects the minted ws session key and the companion prompt directly,
// bypassing the standard lead workflow manual.
func composeCompanionInstructions(dir string, rec Record) (string, error) {
	path, _, err := composeCompanionInstructionsWithBytes(dir, rec)
	return path, err
}

func composeCompanionInstructionsWithBytes(dir string, rec Record) (string, int, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. "+
		"This hosted session already has a key; do not mint a replacement.", rec.WSKey)
	if prompt := strings.TrimSpace(rec.CompanionSystemPrompt); prompt != "" {
		b.WriteString("\n\n")
		b.WriteString(prompt)
	}
	b.WriteByte('\n')
	path := filepath.Join(dir, "instructions.md")
	data := []byte(b.String())
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", 0, err
	}
	return path, len(data), nil
}

// leadManual is the workflow manual rec's lead reads from its first turn
// (Options.LeadManual), or "" when the daemon supplies no renderer or the
// render failed, which is logged: the lead then starts with its key alone.
// Mid-life callers (restore text) render for the record's validated
// applied mode; a launch passes its captured target to
// leadManualWithMode instead.
func (c *conv) leadManual(rec Record) string {
	if exposure := c.restoreToolExposure(); exposure.Conversation != "" {
		return c.leadManualWithMode(rec, appliedWorkflowMode(rec), exposure)
	}
	return c.leadManualWithMode(rec, appliedWorkflowMode(rec))
}

func (c *conv) leadManualWithMode(rec Record, mode wsflowmode.ModeID, exposure ...WorkerToolExposure) string {
	text, err := c.renderLeadManual(rec, mode, exposure...)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: workflow manual not rendered, the lead's prompt carries its key alone: %v\n", rec.ReplyID, err)
		return ""
	}
	return text
}

func (c *conv) renderLeadManual(rec Record, mode wsflowmode.ModeID, exposure ...WorkerToolExposure) (string, error) {
	if len(exposure) > 0 && c.r.opts.LeadManualWithExposure != nil {
		return c.r.opts.LeadManualWithExposure(rec.Backend, rec.workDir(), rec.WSKey, mode, exposure[0])
	}
	if c.r.opts.LeadManualWithMode != nil {
		return c.r.opts.LeadManualWithMode(rec.Backend, rec.workDir(), rec.WSKey, mode)
	}
	if c.r.opts.LeadManual == nil {
		return "", nil
	}
	return c.r.opts.LeadManual(rec.Backend, rec.workDir(), rec.WSKey)
}

// permanentWhiteboardGuidance checks the rendered content, never the harness or
// current knob. A custom/empty manual retains the restore fallback.
func permanentWhiteboardGuidance(manual string) bool {
	return strings.Contains(manual, "### Whiteboard\n") &&
		strings.Contains(manual, "<wb:topic") && strings.Contains(manual, "<wb:panel")
}

// workerNotes renders the worker-visible notes block for rec's root
// (Options.WorkerNotes). Any error is logged and never fails the spawn;
// partial text returned alongside an error is kept so surviving layers still
// reach the child.
func (c *conv) workerNotes(rec Record, prepareMode string) string {
	if c.r.opts.WorkerNotes == nil {
		return ""
	}
	text, err := c.r.opts.WorkerNotes(rec.Root, prepareMode)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: worker notes degraded: %v\n", rec.ReplyID, err)
	}
	return text
}
