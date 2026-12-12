package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

// retiredInstructions only survives in the conversation that verified the
// recipient before clearing its holder. The stamp pointer must still be the
// same one in the record. A cold load cannot reconstruct this proof.
type retiredInstructions struct {
	stamp                  *AppliedInstructions
	sessionID, sessionFile string
}

func (c *conv) rememberInstructions(rec Record) {
	c.retiredInstructions = retiredInstructions{
		stamp:     c.r.trustedInstructions(rec),
		sessionID: rec.SessionID, sessionFile: rec.SessionFile,
	}
}

// launchInstructions runs after retirement, only for a real launch. A
// retaining resume carries the old hashes and model without resending text.
func (c *conv) launchInstructions(rec Record) instructionSetup {
	policy := c.r.lifecycle(rec.Backend).InstructionResume
	resume := rec.SessionID != "" || (rec.SessionFile != "" && policy != RetainInstructionsByID)
	fresh := c.freshInstructionSessionID != "" && c.freshInstructionSessionID == rec.SessionID
	if fresh || !resume || policy == ReapplyInstructions {
		return c.r.instructionSetup(rec.Backend, rec.Model)
	}
	old := c.retiredInstructions
	if old.stamp == nil || old.stamp.Harness != rec.Backend ||
		old.sessionID != rec.SessionID || old.sessionFile != rec.SessionFile {
		return instructionSetup{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rec.HolderID != "" || c.rec.AppliedInstructions != old.stamp ||
		c.rec.Backend != rec.Backend || c.rec.SessionID != rec.SessionID || c.rec.SessionFile != rec.SessionFile {
		return instructionSetup{}
	}
	return instructionSetup{stamp: old.stamp}
}

// publishLaunch makes the confirmed process visible with its actual recipient
// and evidence in one critical section, sharing the launch metadata write.
// Reattaching publishes only process state and leaves the record untouched.
func (c *conv) publishLaunch(attach bool, proc Process, setup instructionSetup, install func(), update func(*Record)) {
	if attach {
		c.setStatus(func() {
			c.proc = proc
			install()
		})
		return
	}
	// An adapter that already knows the opened session can reject a remap
	// before the first queued SessionID event reaches the conversation loop.
	if old := c.retiredInstructions; old.stamp != nil && old.stamp == setup.stamp {
		if opened, ok := proc.(interface{ instructionSessionID() string }); ok && opened.instructionSessionID() != old.sessionID {
			setup.stamp = nil
		}
	}
	c.update(func(rec *Record) {
		update(rec)
		rec.AppliedInstructions = c.r.bindInstructions(setup.stamp, rec.HolderID)
		c.retiredInstructions = retiredInstructions{}
		c.freshInstructionSessionID = ""
		c.proc = proc
		install()
		if !c.turn {
			c.turnGenPrepared = false
		}
	})
}

const hostedLeadCronGuidance = "For delayed or recurring prompts that must wake this session across manual sleep or auto-parking, prefer daemon-persistent `ws/cron` over harness-local in-process timers such as a native `schedule` tool."

// composeInstructions writes the instruction file a process appends to the
// harness's own system prompt: agent.spawn's system prompt, the profile's
// instruction file or builtin text, workerNotes (when non-empty, for every
// profile unless PlaybookNoRepoContextMarker suppresses ambient repo context),
// harness and model defaults, and, when the profile allows ws tools, the conversation's ws
// session key and direct parent's reply address, followed by steer, the
// native-subagent line (Runner.subagentSteer; "" for none), and the checkout
// manuals summary index when present (also omitted under
// PlaybookNoRepoContextMarker). It returns "" when there is nothing to append.
func composeInstructions(dir string, rec Record, p Profile, level PermissionLevel, system, workerNotes, steer string, toolCatalog ...string) (string, error) {
	path, _, err := composeInstructionsWithBytes(dir, rec, p, level, system, workerNotes, steer, "", instructionSetup{}, toolCatalog...)
	return path, err
}

func composeInstructionsWithBytes(dir string, rec Record, p Profile, level PermissionLevel, system, workerNotes, steer, scratch string, setup instructionSetup, toolCatalog ...string) (string, int, error) {
	var parts []string
	if text := strings.TrimSpace(system); text != "" {
		parts = append(parts, text)
	}
	if rec.WebResearchOnly || webResearchPrompt(system) {
		// Preserve the isolated worker's file even for an empty caller prompt.
		return writeInstructionParts(dir, setup.appendTo(parts))
	}
	noRepoContext := noRepoContextPrompt(system)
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
	parts = setup.appendTo(parts)
	if len(p.WSTools) > 0 {
		key := fmt.Sprintf("Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call; you are already authenticated, so do not mint, log in, or escalate credentials. This key is bound to worktree `%s`; if work moves to another worktree, use a key minted for that destination (from a direct spawn there or a legitimate acquisition that returns one), because this key is never rebound.", rec.WSKey, rec.Root)
		if rec.Parent != nil && slices.Contains(p.WSTools, "mailbox.send") {
			key += fmt.Sprintf(" Your direct parent's mailbox address is `id:%s`. Your final message at turn end is delivered to your parent automatically; use `mailbox.send` only for mid-turn updates or non-final questions while continuing work, never to duplicate or replace your final report.", rec.Parent.ReplyID)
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
		if !slices.Contains(p.WSTools, "mailbox.send") {
			steer = strings.TrimSpace(strings.ReplaceAll(steer, hostedMailboxSteer, ""))
		}
		if steer != "" {
			key += " " + steer
		}
		parts = append(parts, key)
	}
	if !rec.Lead && rec.Parent != nil && !strings.Contains(strings.Join(strings.Fields(system), " "), hostedAsyncWaitGuidance) {
		parts = append(parts, hostedAsyncWaitGuidance)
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
	return writeInstructionParts(dir, parts)
}

func (setup instructionSetup) appendTo(parts []string) []string {
	if setup.harnessText != "" {
		parts = append(parts, setup.harnessText)
	}
	if setup.modelText != "" {
		parts = append(parts, setup.modelText)
	}
	return parts
}

func writeInstructionParts(dir string, parts []string) (string, int, error) {
	path := filepath.Join(dir, "instructions.md")
	data := []byte(strings.Join(parts, "\n\n") + "\n")
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", 0, err
	}
	return path, len(data), nil
}

// composeLeadInstructions writes the instruction file a hosted lead
// appends to its system prompt: the session key the daemon minted for
// it and, when one rendered, its workflow manual. This prompt teaches both
// from the first turn without depending on a plugin or a tool call. The
// manual is a snapshot of this launch. steer is the native-subagent line
// (Runner.subagentSteer; "" for none). commands marks a lead whose backend
// has BackendRegistration.PlaybookCommands: it has no ws skills, so the
// prompt says what a `/lead-*` reference is, and the manual it carries is
// the only copy it is told to read.
func composeLeadInstructions(dir string, rec Record, manual, steer string, commands bool) (string, error) {
	path, _, err := composeLeadInstructionsWithBytes(dir, rec, manual, steer, commands, "", instructionSetup{})
	return path, err
}

func composeLeadInstructionsWithBytes(dir string, rec Record, manual, steer string, commands bool, scratch string, setup instructionSetup) (string, int, error) {
	intro := fmt.Sprintf("Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. "+
		"This hosted session already has a key; do not mint a replacement (no ferrule call, no fresh-bootstrap key). ", rec.WSKey)
	text := hostedLeadCronGuidance + " "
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
			if rec.WhiteboardOnly && rec.CompanionRole == "" {
				convention, err := wsdoc.ReadConvention("ws-view")
				if err != nil {
					return "", 0, fmt.Errorf("read ws-view convention: %w", err)
				}
				text += "\n\n" + strings.TrimSpace(convention)
			} else if !rec.WhiteboardOnly {
				text += "\n" + `In hosted chat replies, <ws:view> renders directly for structured explanations; start <ws:view> at column 0, outside code fences.
Inside <wb:panel>, wrap the view in <wb:raw>...</wb:raw>, with <ws:view> on its own line.
Use <v:article>, <v:beat num="01" title="...">, <v:lead>, <v:compare>, <v:deep>, and <v:mermaid> for diagrams; Markdown is enabled inside <v:article>.
Read ws/convention.read(name: "ws-view") only for advanced tags or state expressions.`
			}
		}
	}
	if scratch != "" {
		text += "\n\n" + scratch
	}
	return writeInstructionParts(dir, setup.appendTo([]string{text}))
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
// companion hosted session that does not use the full lead manual.
// It injects the minted ws session key and the companion prompt directly,
// bypassing the standard lead workflow manual.
func composeCompanionInstructions(dir string, rec Record) (string, error) {
	path, _, err := composeCompanionInstructionsWithBytes(dir, rec, instructionSetup{})
	return path, err
}

func composeCompanionInstructionsWithBytes(dir string, rec Record, setup instructionSetup) (string, int, error) {
	key := fmt.Sprintf("Your ws session key is `%s`. Pass it as the `session_key` argument of every ws tool call. "+
		"This hosted session already has a key; do not mint a replacement.", rec.WSKey)
	parts := []string{key}
	if prompt := strings.TrimSpace(rec.CompanionSystemPrompt); prompt != "" {
		parts = append(parts, prompt)
	}
	return writeInstructionParts(dir, setup.appendTo(parts))
}

// leadManual is the workflow manual rec's lead reads from its first turn
// (Options.LeadManual), or "" when the daemon supplies no renderer or the
// render failed, which is logged: the lead then starts with its key alone.
func (c *conv) leadManual(rec Record) string {
	if c.r.opts.LeadManual == nil {
		return ""
	}
	text, err := c.r.opts.LeadManual(rec.Backend, rec.workDir(), rec.WSKey)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: workflow manual not rendered, the lead's prompt carries its key alone: %v\n", rec.ReplyID, err)
		return ""
	}
	return text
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
func (c *conv) workerNotes(rec Record) string {
	if c.r.opts.WorkerNotes == nil {
		return ""
	}
	text, err := c.r.opts.WorkerNotes(rec.Root)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: worker notes degraded: %v\n", rec.ReplyID, err)
	}
	return text
}
