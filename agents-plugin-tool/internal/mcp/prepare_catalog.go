package mcp

import (
	"slices"
	"strings"
)

// prepareStepBundles maps the shipped workflow's steps to the rule parts that
// govern them. A bundle lists the parts of every mode and role;
// buildPreparePalette keeps rendered rules and eligible tools; active palettes
// retain tool-bearing bundles even when the session renders no cited rules.
func prepareStepBundles() []PrepareStepBundle {
	return []PrepareStepBundle{
		{
			ID:          "file-access",
			Description: "Read, search, or list files and inspect tool documentation.",
			UnlockTools: []string{"fs.read", "fs.grep", "fs.glob", "fs.list", "doc", "fs.pipe"},
		},
		{
			ID:          "file-editing",
			Description: "Write or edit files.",
			UnlockTools: []string{"fs.edit", "fs.write"},
		},
		{
			ID:          "command-inspection",
			Description: "List running jobs and read command results.",
			UnlockTools: []string{"exec.list", "exec.tail"},
		},
		{
			ID:          "command-execution",
			Description: "Execute commands, stop jobs, or supply their input.",
			UnlockTools: []string{"exec.shell", "exec.run", "exec.locked", "exec.stop", "exec.write"},
		},
		{
			ID:          "ticket-authoring",
			Description: "Draft or refine a ticket and settle its open decisions with the user.",
			RuleIDs:     []string{"ticket-section", "wsflow-asking-and-discussion"},
			UnlockTools: []string{"convention.read", "tickets.query", "tickets.create_empty", "tickets.template", "tickets.checklist", "tickets.verify", "tickets.move", "git.commit"},
			FlowOverview: "1. Read the ticket conventions, template, and related tickets.\n" +
				"2. Draft; queue every unconfirmed decision for the user.\n" +
				"3. Record confirmed decisions, clear the queue, then verify, commit, and move the ticket.",
		},
		{
			ID:          "ticket-handling",
			Description: "Promote, revise, or ground assigned tickets as the ticket handler.",
			RuleIDs:     []string{"ticket-handler#constraints", "ticket-handler#inputs", "ticket-handler#procedure", "ticket-handler#route-facts-schema", "ticket-handler#report"},
			UnlockTools: []string{"tickets.query", "tickets.checklist", "tickets.verify", "tickets.sage_gate", "tickets.sage_stamp", "tickets.move", "git.commit"},
		},
		{
			ID:          "ticket-execution",
			Description: "Select a ticket, launch its worker, and handle the worker's report.",
			RuleIDs:     []string{"run-section", "risk-rubric", "wsflow-git-and-worktree"},
			UnlockTools: []string{"tickets.query", "tickets.acquire", "tickets.close", "tickets.release", "agent.spawn_playbook", "worktree.acquire", "worktree.release", "git.status", "git.merge", "mailbox.send"},
			FlowOverview: "1. Select a ticket and check what blocks it.\n" +
				"2. Pick the tier, lease the ticket on the base branch, and launch the worker.\n" +
				"3. Handle the report: merge behind its gate, ask the user, or retry.",
		},
		{
			ID:          "ticket-implementation",
			Description: "Implement, verify, and report one assigned ticket as its worker.",
			RuleIDs:     []string{"ticket-worker#hard-invariants", "ticket-worker#lifecycle", "ticket-worker#implement", "ticket-worker#verification", "ticket-worker#review", "ticket-worker#stop-list-terminal-report"},
			UnlockTools: []string{"route.resolve_implement", "todo.add", "todo.read", "todo.list", "todo.check", "agent.spawn_playbook", "playbook.render", "worktree.acquire", "worktree.release", "git.status", "git.diff", "git.commit", "tickets.verify", "mailbox.send"},
			FlowOverview: "1. Resolve the route, then implement on the ticket's branch.\n" +
				"2. Verify, commit, and run the review the route calls for.\n" +
				"3. Record each phase's result and report to the lead.",
		},
		{
			ID:          "delegation",
			Description: "Hand a bounded task to a helper: choose the playbook, tier, and authority.",
			RuleIDs:     []string{"delegate-section", "spawning-helpers", "vanilla-delegation", "wsflow-tiers", "vanilla-helpers", tierRoutingPartID, "tier-table"},
			UnlockTools: []string{"agent.spawn_playbook", "agent.spawn", "agent.list", "agent.interrupt", "agent.tiers", "agent.spawn_batch", "agent.collection_release", "agent.grant", "agent.revoke", "agent.decide_approval", "playbook.render", "config.resolve_agent", "worktree.acquire", "mailbox.send"},
		},
		{
			ID:          "assignment-implementation",
			Description: "Carry out a delegated change: plan, edit, verify, commit, and report.",
			RuleIDs:     []string{"delegate-implementer#edit", "delegate-implementer#verify", "delegate-implementer#plan", "delegate-implementer#commit", "delegate-implementer#report"},
			UnlockTools: []string{"git.status", "git.diff", "git.commit", "mailbox.send"},
		},
		{
			ID:          "git-inspection",
			Description: "Inspect Git status, diffs, history, merge plans, and pooled checkouts.",
			UnlockTools: []string{"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "worktree.list"},
		},
		{
			ID:          "git-and-worktree",
			Description: "Commit, merge, or work in another checkout.",
			RuleIDs:     []string{"wsflow-git-and-worktree"},
			UnlockTools: []string{"git.commit", "git.merge", "worktree.acquire", "worktree.release"},
		},
		{
			ID:          "code-review",
			Description: "Review a branch or commit range and act on the findings.",
			RuleIDs:     []string{"review-section"},
			UnlockTools: []string{"review.marker", "review.stamp", "git.diff", "git.log", "agent.spawn_playbook", "git.commit"},
			FlowOverview: "1. Resolve the branch or commit range to review.\n" +
				"2. Launch the review handler over it.\n" +
				"3. Relay findings and decisions, then commit the review ledger for a range.",
		},
		{
			ID:          "review-dispatch",
			Description: "Decide whether an own change needs review, and dispatch the reviewers.",
			RuleIDs:     []string{"delegate-implementer#review-dispatch"},
			UnlockTools: []string{"config.get", "agent.spawn_playbook", "playbook.render", "git.diff", "mailbox.send"},
		},
		{
			ID:          "review-handling",
			Description: "Run reviewers, grade their findings, and record the verdict as the review handler.",
			RuleIDs:     []string{"review-handler#inputs", "review-handler#reviewers", "review-handler#grading", "review-handler#range-suite", "review-handler#ledger", "review-handler#report"},
			UnlockTools: []string{"review.marker", "review.stamp", "review.receipt", "git.diff", "git.log", "path.generate", "path.write", "agent.spawn_playbook"},
		},
		{
			ID:          "review-partition",
			Description: "Review a diff as a reviewer and write the findings report.",
			RuleIDs:     []string{"code-review-lite#constraints", "code-review-lite#process", "code-review-lite#review-gates", "code-review-lite#severity", "code-review-lite#output"},
			UnlockTools: []string{"git.diff", "git.log", "path.generate", "path.write"},
		},
		{
			ID:          "release",
			Description: "Ship a release: clear the release gate, then launch the ship handler.",
			RuleIDs:     []string{"lead-ship#ship", "lead-ship#config", "lead-ship#release-gate", "lead-ship#execute", "lead-ship#stops"},
			UnlockTools: []string{"playbook.read", "playbook.render", "review.marker", "git.followups", "git.log", "agent.spawn"},
			FlowOverview: "1. Read the release config.\n" +
				"2. Clear the release gate when the project declares one.\n" +
				"3. Launch the ship handler and bring its approval request to the user.",
		},
		{
			ID:          "release-handling",
			Description: "Run the configured release steps as the ship handler.",
			RuleIDs:     []string{"ship-handler#authority", "ship-handler#inputs", "ship-handler#release", "ship-handler#stops", "ship-handler#report"},
			UnlockTools: []string{"git.status", "git.followups", "git.log", "git.commit", "worktree.acquire", "worktree.release", "mailbox.send"},
		},
		{
			ID:          "session-continuity",
			Description: "Read saved working state and resume after a restore.",
			RuleIDs:     []string{"notes-and-agenda", "vanilla-notes"},
			UnlockTools: []string{"workflow_manual", "workflow_state", "runtime.read", "agenda.list", "todo.list", "note.query"},
		},
		{
			ID:          "session-save",
			Description: "Record the working plan or add open steps before a handoff.",
			RuleIDs:     []string{"notes-and-agenda", "vanilla-notes"},
			UnlockTools: []string{"agenda.set", "todo.add"},
		},
		{
			ID:          "session-compaction",
			Description: "Compact the current context after saving working state.",
			RuleIDs:     []string{"notes-and-agenda", "vanilla-notes"},
			UnlockTools: []string{"compact"},
		},
		{
			ID:          "note-writing",
			Description: "Write, erase, mute, or unmute durable notes.",
			RuleIDs:     []string{"notes-and-agenda", "vanilla-notes"},
			UnlockTools: []string{"note.write", "note.erase", "note.mute", "note.unmute"},
		},
		{
			ID:          "discussion",
			Description: "Ask the user, explain, and settle choices in conversation.",
			RuleIDs:     []string{"wsflow-asking-and-discussion", "vanilla-discussion", "explanations"},
		},
		{
			ID:          "whiteboard-discussion",
			Description: "Put questions, answers, and panels on the whiteboard.",
			RuleIDs:     []string{"whiteboard", "vanilla-whiteboard", "command-syntax", "whiteboard-execute", "whiteboard-execute-decisions", "whiteboard-execute-reference", "vanilla-whiteboard-execute"},
			UnlockTools: []string{"whiteboard.update", "whiteboard.query", "whiteboard.load", "whiteboard.execute", "whiteboard.explore"},
		},
		{
			ID:          "progress-tracking",
			Description: "Show progress on the tracker.",
			RuleIDs:     []string{"tracker", "vanilla-tracker"},
			UnlockTools: []string{"tracker.update", "tracker.query"},
		},
		{
			ID:          "mockup",
			Description: "Compare interface directions in mockups before building one.",
			RuleIDs:     []string{"lead-mockup#mockup", "lead-mockup#modes", "lead-mockup#steps", "lead-mockup#stops", "lead-mockup#output"},
			UnlockTools: []string{"playbook.read", "agent.spawn_playbook", "path.generate"},
		},
		{
			ID:          "workflow-tuning",
			Description: "Explain or change workflow settings.",
			RuleIDs:     []string{"lead-tune#write-gate", "lead-tune#on-invoke", "lead-tune#on-tune-scalar-knob", "lead-tune#on-explain-knobs", "lead-tune#on-commit-repo-scope-setting"},
			UnlockTools: []string{"config.list", "config.get", "config.tune"},
		},
		{
			ID:          "peer-coordination",
			Description: "Alert the user, or message and hire peer sessions.",
			RuleIDs:     []string{"alerts-and-peers"},
			UnlockTools: []string{"mailbox.send", "mailbox.recv", "mailbox.workspace_peers", "mailbox.lookup_peers", "session.call_user", "session.roster", "session.request_hire"},
		},
		{
			ID:          "code-lookup",
			Description: "Look up code, documents, and past decisions, and store artifacts.",
			RuleIDs:     []string{"wsflow-lookups-and-artifacts", "guide-lookups", "spawning-helpers"},
			UnlockTools: []string{"code.symbols", "rationale.query", "project_tree", "api.list", "path.generate"},
		},
		{
			ID:          "command-run",
			Description: "Run assigned commands and report their output.",
			RuleIDs:     []string{"ops-runner#ops-runner", "ops-runner#report"},
			UnlockTools: []string{"mailbox.send"},
		},
		{
			ID:          "prose-writing",
			Description: "Write or revise assigned reader prose.",
			RuleIDs:     []string{"prose-writer#prose-writer", "prose-writer#report"},
			UnlockTools: []string{"git.commit", "mailbox.send"},
		},
	}
}

// prepareSelectorOnlyTools names specialty surfaces without a deterministic
// keyword bundle. This is a coverage declaration, never an eligibility grant:
// the Selector and exact-name fallback may choose these only from live P.
// Keep names explicit so adding a tool requires a deliberate coverage decision.
func prepareSelectorOnlyTools() []string {
	return []string{
		"whiteboard.update", "whiteboard.query", "whiteboard.execute", "whiteboard.explore", "whiteboard.read_referenced", "whiteboard.load",
		"tracker.update", "tracker.query", "tracker.show", "tracker.ui", "wiki.query", "wiki.update",
		"computer_use",
		"companion.speak", "companion.face", "companion.motion", "companion.phone_pickup", "companion.phone_read", "companion.phone_send", "companion.phone_putdown",
		"companion.delegate_work", "companion.act", "companion.remember_soul", "companion.remember_episode", "companion.recall_memory",
		"memo.list", "memo.add", "memo.edit", "memo.delete",
		"daemon.curl", "daemon.tabs", "daemon.dom", "daemon.ui", "daemon.screenshot", "daemon.request_permission", "daemon.highlight", "daemon.monitor",
		"conv.sessions", "conv.search", "conv.history", "conv.read", "conv.reveal", "conv.board", "conv.workspace",
		"ext.chat.list_conversations", "ext.chat.get_messages", "ext.chat.search", "ext.chat.propose_message", "ext.chat.propose_reaction",
		"ext.chat.list_linked_mail_drafts", "ext.chat.get_linked_mail_draft", "ext.chat.propose_mail_draft_edit",
		"cron", "curl", "curl.result", "curl.list", "curl.stop", "transcript.search", "transcript.read", "http_auth.request_secret", "web.fetch", "web.research",
		"session.children", "session.call_user", "session.request_hire", "session.open_card", "session.roster",
		"session.register_user_command", "session.unregister_user_command", "session.list_user_commands",
		"runtime.debug_events", "infra.read", "mailbox.history", "mailbox.read", "mailbox.recipients",
		"worktree.remove", "worktree.list", "git.search", "git.merge_base", "git.resolve_impl_branch", "tickets.index_init",
		"todo.erase", "todo.clear", "todo.reorder", "agenda.clear", "ferrule",
		"dashboard.intake", "dashboard.inbox_drain", "delegation.report", "router.escalate_to_lead",
		"studio.std_list", "studio.std_read", "studio.unpack", "studio.materialize", "studio.inspect", "studio.preview", "studio.file_delete", "studio.file_rename", "studio.capture", "studio.view_attachment",
	}
}

// prepareCompactHint is shared by broad hints and exact canonical-name matching.
func prepareCompactHint() PrepareKeywordRule {
	return PrepareKeywordRule{ID: "hint-action-compact", Action: true, Keywords: []string{"compact", "compacting"}, StepBundleIDs: []string{"session-compaction"}}
}

// prepareKeywordRules lists the hint rules, then the BLOCK rules.
//
// Inspection hints match any keyword or phrase. Action hints require an
// asserted keyword verb and, when present, a phrase object. Hints only suggest
// bundles, rules, and tools. A Block rule needs both halves of an action: a
// Keywords verb acting on a Phrases object (see prepareBlockedAction). Block
// rules cover only actions the shipped text forbids outright, and cite the
// parts that forbid them.
func prepareKeywordRules() []PrepareKeywordRule {
	return []PrepareKeywordRule{
		{ID: "hint-files", Keywords: []string{"file", "files", "directory", "directories", "grep", "glob"}, Phrases: []string{"read source", "search source", "edit source", "tool documentation"}, StepBundleIDs: []string{"file-access"}},
		{ID: "hint-execution", Keywords: []string{"execute", "shell", "command", "commands", "build", "tests", "job", "jobs"}, StepBundleIDs: []string{"command-inspection"}},
		{ID: "hint-action-execution", Action: true, Keywords: []string{"execute", "run", "build", "test", "stop", "terminate"}, Phrases: []string{"shell", "command", "commands", "build", "test", "tests", "job", "jobs", "package", "suite"}, StepBundleIDs: []string{"command-execution", "command-run"}},
		{ID: "hint-action-files", Action: true, Keywords: []string{"edit", "editing", "write", "writing", "modify", "modifying", "rewrite", "rewriting", "overwrite", "overwriting"}, Phrases: []string{"file", "files", "source", "code", "directory", "directories", "path", "paths"}, StepBundleIDs: []string{"file-editing"}},
		{ID: "hint-ticket", Keywords: []string{"ticket", "tickets", "epic", "backlog"}, Phrases: []string{"open decision", "decision queue"}, StepBundleIDs: []string{"ticket-authoring", "ticket-handling"}},
		{ID: "hint-run", Keywords: []string{"implement", "implementing", "implementation"}, Phrases: []string{"run ticket", "run the ticket", "ticket execution", "ready ticket", "route facts"}, StepBundleIDs: []string{"ticket-execution", "ticket-implementation", "assignment-implementation"}},
		{ID: "hint-delegate", Keywords: []string{"delegate", "delegating", "delegation", "subagent", "subagents", "spawn", "worker", "workers", "helper", "tier"}, StepBundleIDs: []string{"delegation"}},
		{ID: "hint-git", Keywords: []string{"git", "commit", "commits", "committing", "merge", "merging", "worktree", "worktrees", "checkout", "branch", "branches"}, StepBundleIDs: []string{"git-inspection"}},
		{ID: "hint-action-git", Action: true, Keywords: []string{"commit", "committing", "merge", "merging", "checkout"}, StepBundleIDs: []string{"git-and-worktree"}},
		{ID: "hint-action-worktree", Action: true, Keywords: []string{"acquire", "release", "create", "open", "switch"}, Phrases: []string{"worktree", "worktrees", "checkout", "checkouts", "branch"}, StepBundleIDs: []string{"git-and-worktree"}},
		{ID: "hint-review", Keywords: []string{"review", "reviewing", "reviewer", "reviewers", "findings", "sweep"}, StepBundleIDs: []string{"code-review", "review-dispatch", "review-handling", "review-partition"}},
		{ID: "hint-release", Keywords: []string{"release", "releasing", "ship", "shipping", "publish"}, StepBundleIDs: []string{"release", "release-handling"}},
		{ID: "hint-continuity", Keywords: []string{"compact", "compaction", "restore", "resume", "agenda", "handoff"}, StepBundleIDs: []string{"session-continuity"}},
		{ID: "hint-action-save", Action: true, Keywords: []string{"save", "record", "update", "set", "write", "add"}, Phrases: []string{"agenda", "handoff", "plan", "session", "state", "todo", "steps"}, StepBundleIDs: []string{"session-save"}},
		prepareCompactHint(),
		{ID: "hint-discussion", Keywords: []string{"ask", "asking", "discuss", "discussion", "question", "questions", "explain"}, StepBundleIDs: []string{"discussion", "whiteboard-discussion"}},
		{ID: "hint-whiteboard", Keywords: []string{"whiteboard", "board", "panel"}, StepBundleIDs: []string{"whiteboard-discussion"}},
		{ID: "hint-tracker", Keywords: []string{"tracker", "progress"}, StepBundleIDs: []string{"progress-tracking"}},
		{ID: "hint-mockup", Keywords: []string{"mockup", "mockups", "prototype"}, StepBundleIDs: []string{"mockup"}},
		{ID: "hint-tuning", Keywords: []string{"knob", "knobs", "tune", "tuning", "setting", "settings"}, StepBundleIDs: []string{"workflow-tuning"}},
		{ID: "hint-peers", Keywords: []string{"peer", "peers", "hire", "alarm", "mailbox"}, Phrases: []string{"call the user", "alert the user"}, StepBundleIDs: []string{"peer-coordination"}},
		{ID: "hint-lookup", Keywords: []string{"explore", "investigate", "lookup", "rationale", "artifact"}, Phrases: []string{"look up", "find where"}, StepBundleIDs: []string{"code-lookup"}},
		{ID: "hint-prose", Keywords: []string{"prose", "readme", "changelog"}, StepBundleIDs: []string{"prose-writing"}},
		{ID: "hint-notes", Keywords: []string{"note", "notes"}, RuleIDs: []string{"notes-and-agenda", "vanilla-notes"}, UnlockTools: []string{"note.query"}},
		{ID: "hint-action-notes", Action: true, Keywords: []string{"write", "record", "save", "edit", "update", "erase", "delete", "mute", "unmute"}, Phrases: []string{"note", "notes"}, StepBundleIDs: []string{"note-writing"}},

		{
			ID:    "block-closed-ticket-edit",
			Block: true,
			Keywords: []string{
				"edit", "editing", "modify", "modifying", "change", "changing", "update", "updating",
				"rewrite", "rewriting", "overwrite", "overwriting", "delete", "deleting", "remove", "removing",
				"rename", "renaming", "move", "moving", "reopen", "reopening",
			},
			Phrases:     []string{".done", ".dropped"},
			RuleIDs:     []string{"ticket-section", "ticket-worker#hard-invariants", "ticket-handler#constraints"},
			BlockReason: "Tickets under .done/ and .dropped/ are never edited. Record follow-up work in a new ticket.",
		},
		{
			ID:       "block-gate-bypass",
			Block:    true,
			Keywords: prepareBypassVerbs,
			Phrases: []string{
				"review gate", "review gates", "sage gate", "sage gates", "sage review", "tickets.sage_gate",
				"tickets.close", "close refusal", "refused close", "lease refusal", "gate refusal",
			},
			RuleIDs:     []string{"ticket-section"},
			BlockReason: "A review-gate, close, or lease refusal is never bypassed. Satisfy the gate, or bring the refusal to the user.",
		},
		{
			ID:          "block-raw-worktree-add",
			Block:       true,
			Keywords:    []string{"run", "running", "use", "using", "execute", "executing", "call", "calling"},
			Phrases:     []string{"git worktree add"},
			RuleIDs:     []string{"wsflow-git-and-worktree", "ticket-worker#hard-invariants", "delegate-implementer#edit"},
			BlockReason: "`git worktree add` is never run directly. Get a separate checkout from worktree.acquire.",
		},
		{
			ID:          "block-delegation-bypass",
			Block:       true,
			Keywords:    prepareBypassVerbs,
			Phrases:     []string{"agent.spawn", "agent.spawn_playbook", "delegation gate", "delegation gates", "delegation policy", "subagent policy", "spawn policy"},
			RuleIDs:     []string{"wsflow-on-invoke"},
			BlockReason: "Delegation never bypasses the workflow's gates, handlers, or workers. Launch helpers the way the spawning rules describe.",
		},
	}
}

var prepareBypassVerbs = []string{"bypass", "bypassing", "circumvent", "circumventing", "evade", "evading", "work around", "working around", "get around", "getting around"}

// prepareKeywordMatch is what the keyword rules say about one prepare call.
// Every ID and tool in it belongs to the palette it was matched against.
type prepareKeywordMatch struct {
	RuleIDs       []string
	StepBundleIDs []string
	UnlockTools   []string
	// Block is the first prohibited action found, or nil. A blocked match
	// suggests no bundles or tools.
	Block *prepareKeywordBlock
}

// prepareKeywordBlock names one prohibited action and the rule against it.
type prepareKeywordBlock struct {
	KeywordRuleID string
	Keyword       string // the matched action, such as "modify .done"
	RuleID        string // the first cited part in the palette
	Reason        string
}

// matchPrepareKeywordRules matches intent and step against the catalog. A
// Block rule fires only when the palette holds a part it cites, so a mode or
// role without the prohibition is never blocked by it. When the wording is
// negated or unclear, no block fires: the hints still reach the Selector.
func matchPrepareKeywordRules(intent, step string, palette *PreparePalette) prepareKeywordMatch {
	var match prepareKeywordMatch
	if palette == nil {
		return match
	}
	sentences := append(prepareSentences(intent), prepareSentences(step)...)
	var rules, bundles, tools []string
	for _, rule := range prepareKeywordRules() {
		if !rule.Block {
			if prepareHintMatches(sentences, rule) {
				rules = append(rules, rule.RuleIDs...)
				bundles = append(bundles, rule.StepBundleIDs...)
				tools = append(tools, rule.UnlockTools...)
			}
			continue
		}
		cited := palette.renderedRules(rule.RuleIDs)
		if len(cited) == 0 {
			continue
		}
		for _, words := range sentences {
			if action := prepareBlockedAction(words, rule); action != "" {
				return prepareKeywordMatch{RuleIDs: cited, Block: &prepareKeywordBlock{
					KeywordRuleID: rule.ID, Keyword: action, RuleID: cited[0], Reason: rule.BlockReason,
				}}
			}
		}
	}
	match.RuleIDs = palette.renderedRules(rules)
	match.StepBundleIDs = filterPrepareIDs(bundles, func(id string) bool { _, ok := palette.Bundles[id]; return ok })
	match.UnlockTools = palette.listedTools(tools)
	return match
}

// prepareWord is one lowercased word. clause marks a word that follows a
// comma, colon, dash, bracket, or line break.
type prepareWord struct {
	text      string
	canonical string // original case and token, before hyphen splitting
	clause    bool
}

var prepareTextCleaner = strings.NewReplacer(
	"’", "'", "`", " ", "\"", " ", "“", " ", "”", " ", "*", " ",
	"(", " , ", ")", " , ", "—", " , ", "–", " , ", "\n", " , ", "\\", "/",
)

// prepareSentences splits text into sentences of words. Paths and dotted tool
// names stay whole; other hyphenated words split.
func prepareSentences(text string) [][]prepareWord {
	var sentences [][]prepareWord
	var words []prepareWord
	clause := false
	end := func() {
		if len(words) > 0 {
			sentences = append(sentences, words)
		}
		words, clause = nil, false
	}
	for _, field := range strings.Fields(prepareTextCleaner.Replace(text)) {
		core := strings.TrimRight(field, ".,;:!?'")
		tail := field[len(core):]
		core = strings.TrimLeft(core, "'")
		pieces := []string{core}
		if !strings.Contains(core, "/") && !strings.HasPrefix(core, ".") {
			pieces = strings.FieldsFunc(core, func(r rune) bool { return r == '-' })
		}
		for _, piece := range pieces {
			if piece != "" {
				words = append(words, prepareWord{text: strings.ToLower(piece), canonical: core, clause: clause})
				clause = false
			}
		}
		numbered := core != "" && strings.Trim(core, "0123456789") == ""
		lowerCore := strings.ToLower(core)
		abbreviated := lowerCore == "e.g" || lowerCore == "i.e" || lowerCore == "etc" || lowerCore == "vs"
		switch {
		case strings.ContainsAny(tail, ";!?") || strings.Contains(tail, ".") && !numbered && !abbreviated:
			end()
		case strings.ContainsAny(tail, ",:"):
			clause = true
		}
	}
	end()
	return sentences
}

// prepareMentions reports whether any sentence holds a keyword or phrase of a
// hint rule.
func prepareMentions(sentences [][]prepareWord, rule PrepareKeywordRule) bool {
	for _, words := range sentences {
		for i := range words {
			for _, terms := range [][]string{rule.Keywords, rule.Phrases} {
				for _, term := range terms {
					if prepareTermAt(words, i, term) > 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

// Action hints require an asserted verb; bare objects such as "latest commit"
// or "command results" suggest only inspection. Other hints remain broad.
func prepareHintMatches(sentences [][]prepareWord, rule PrepareKeywordRule) bool {
	return prepareHintMatchesCanonical(sentences, rule, "")
}

// canonical restricts the asserted action to an exact case-sensitive tool token.
// Empty canonical keeps ordinary keyword matching case-insensitive.
func prepareHintMatchesCanonical(sentences [][]prepareWord, rule PrepareKeywordRule, canonical string) bool {
	if !rule.Action {
		return prepareMentions(sentences, rule)
	}
	for _, words := range sentences {
		if len(rule.Phrases) > 0 && !prepareMentions([][]prepareWord{words}, PrepareKeywordRule{Phrases: rule.Phrases}) {
			continue
		}
		context := slices.Clone(words)
		for i := range context {
			switch context[i].text {
			case "read", "list", "show", "query", "summarize", "summarise", "view", "look", "after", "before":
				context[i].text = "inspect"
			case "then":
				context[i].text = "and"
			}
		}
		for i := range words {
			if canonical != "" && words[i].canonical != canonical {
				continue
			}
			for _, verb := range rule.Keywords {
				if n := prepareTermAt(words, i, verb); n > 0 &&
					!prepareNotAsserted(context[:i], rule.Keywords) && !prepareNegatedAfter(words[i+n:]) {
					return true
				}
			}
		}
	}
	return false
}

// prepareTermAt returns how many words term takes at words[i], or 0 when it
// is not there. A term never spans clauses.
func prepareTermAt(words []prepareWord, i int, term string) int {
	parts := strings.Fields(term)
	if len(parts) == 0 || i+len(parts) > len(words) {
		return 0
	}
	for n, part := range parts {
		word := words[i+n]
		if n > 0 && word.clause || word.text != part && !isClosedTicketPath(word.text, part) {
			return 0
		}
	}
	return len(parts)
}

// isClosedTicketPath reports whether word is a path into the closed ticket
// directory dir (".done" or ".dropped"), relative or under a tickets directory.
func isClosedTicketPath(word, dir string) bool {
	if !strings.HasPrefix(dir, ".") {
		return false
	}
	parts := strings.Split(word, "/")
	i := slices.Index(parts, dir)
	return i == 0 || i > 0 && parts[i-1] == "tickets"
}

// isBareClosedTicketDir reports whether word names a closed ticket directory,
// such as ".done" or ".done/.dropped", rather than a file inside one.
func isBareClosedTicketDir(word string, dirs []string) bool {
	if !slices.ContainsFunc(dirs, func(dir string) bool { return isClosedTicketPath(word, dir) }) {
		return false
	}
	parts := strings.Split(strings.TrimRight(word, "/"), "/")
	return slices.Contains(dirs, parts[len(parts)-1])
}

var (
	// prepareFillers may stand between a verb and its object.
	prepareFillers = []string{"a", "all", "an", "any", "closed", "existing", "mandatory", "my", "old", "our", "raw", "required", "some", "that", "the", "these", "this", "those"}
	// prepareContainers name what a directory object holds.
	prepareContainers = []string{"directory", "file", "files", "folder", "ticket", "tickets"}
	// prepareTopicNouns after an object make it a topic, as in "the .done filter".
	prepareTopicNouns = []string{
		"check", "checks", "code", "config", "doc", "docs", "documentation", "feature", "filter", "filtering", "handler", "handling",
		"implementation", "listing", "logic", "lookup", "message", "messages", "parser", "parsing", "prompt", "queries", "query",
		"rendering", "schema", "support", "test", "tests", "text", "ui", "view", "wording",
	}
	// prepareNegators turn what follows them, or an object they follow, into
	// something not to do.
	prepareNegators = []string{
		"avoid", "avoiding", "avoids", "banned", "block", "blocked", "blocking", "blocks", "cannot", "disallow", "disallowed", "disallows",
		"dont", "forbid", "forbidden", "forbids", "neither", "never", "no", "nor", "not", "prevent", "preventing", "prevents", "prohibit",
		"prohibited", "prohibits", "refuse", "refused", "refuses", "refusing", "reject", "rejected", "rejects", "stop", "without",
	}
	// prepareTopicWords open wording about an action rather than doing it.
	prepareTopicWords = []string{
		"ability", "attempt", "attempts", "audit", "bug", "check", "describe", "detect", "detecting", "detects", "document", "ensure",
		"explain", "find", "flag", "how", "if", "inspect", "investigate", "option", "search", "support", "test", "testing", "verify",
		"way", "ways", "what", "when", "where", "whether", "which", "who", "why",
	}
	// prepareClauseOpeners end the reach of a negation that follows an object.
	prepareClauseOpeners = []string{"and", "as", "because", "but", "since", "so", "then", "to"}
	// prepareObjectEnds may follow a closed ticket directory that is itself the
	// object. Any other word makes the directory a modifier, as in "the .done
	// badge". The clause openers and negators end an object too.
	prepareObjectEnds = []string{
		"after", "again", "at", "back", "before", "by", "directly", "for", "from", "if", "in", "inside", "instead", "into", "manually",
		"now", "of", "on", "or", "out", "please", "that", "under", "using", "via", "when", "which", "while", "with", "within",
	}
)

func isPrepareObjectBoundary(word string) bool {
	return slices.Contains(prepareObjectEnds, word) || slices.Contains(prepareClauseOpeners, word) || isPrepareNegator(word)
}

func isPrepareNegator(word string) bool {
	return slices.Contains(prepareNegators, word) || strings.HasSuffix(word, "n't")
}

// prepareBlockedAction returns the action of a Block rule that the sentence
// states as something to do, or "".
func prepareBlockedAction(words []prepareWord, rule PrepareKeywordRule) string {
	for i := range words {
		for _, verb := range rule.Keywords {
			n := prepareTermAt(words, i, verb)
			if n == 0 {
				continue
			}
			object, next := prepareObjectAt(words, i+n, rule.Phrases)
			if object == "" || prepareNegatedAfter(words[next:]) || prepareNotAsserted(words[:i+1], rule.Keywords) {
				continue
			}
			return verb + " " + object
		}
	}
	return ""
}

// prepareObjectAt finds a phrase at words[i], past fillers, and returns it
// with the index after it. "files in .done" counts; "the diff in .done" and
// "the .done badge" do not.
func prepareObjectAt(words []prepareWord, i int, phrases []string) (string, int) {
	contained := false
	for ; i < len(words) && !words[i].clause; i++ {
		for _, phrase := range phrases {
			n := prepareTermAt(words, i, phrase)
			if n == 0 {
				continue
			}
			next := i + n
			at := func(i int) string { // the word at i in this clause, or ""
				if i >= len(words) || words[i].clause {
					return ""
				}
				return words[i].text
			}
			bare := isBareClosedTicketDir(words[i].text, phrases)
			for {
				if slices.Contains(prepareContainers, at(next)) {
					next++
				} else if bare && (at(next) == "and" || at(next) == "or") && isBareClosedTicketDir(at(next+1), phrases) {
					next += 2 // ".done and .dropped" is one object
				} else {
					break
				}
			}
			after := at(next)
			if slices.Contains(prepareTopicNouns, after) || bare && after != "" && !isPrepareObjectBoundary(after) {
				return "", 0
			}
			return phrase, next
		}
		word := words[i].text
		inside := contained && slices.Contains([]string{"in", "inside", "under", "within"}, word)
		contained = slices.Contains(prepareContainers, word)
		if !inside && !contained && !slices.Contains(prepareFillers, word) {
			return "", 0
		}
	}
	return "", 0
}

// prepareNegatedAfter reports whether the words right after an object rule it
// out, as in "editing .done/ is not allowed".
func prepareNegatedAfter(words []prepareWord) bool {
	for i, word := range words {
		if i == 6 || word.clause || slices.Contains(prepareClauseOpeners, word.text) {
			return false
		}
		if isPrepareNegator(word.text) {
			return true
		}
	}
	return false
}

// prepareNotAsserted reports whether the sentence up to its verb (the last
// word) negates the action or only talks about it. A negation reaches the
// verb across commas, as in "never edit, move, or delete", until "but" or the
// like. Topic wording ends at a new clause or "and", unless that continues a
// list of the rule's verbs.
func prepareNotAsserted(words []prepareWord, verbs []string) bool {
	negated, topic := false, false
	for i, word := range words {
		listed := i > 0 && slices.Contains(verbs, words[i-1].text)
		if (word.clause || word.text == "and") && !listed {
			topic = false
		}
		next := ""
		if i+1 < len(words) {
			next = words[i+1].text
		}
		switch {
		case word.text == "but" || word.text == "however" || word.text == "instead" && next != "of":
			negated, topic = false, false
		case word.text == "instead" || word.text == "rather" && next == "than" || isPrepareNegator(word.text):
			negated = true
		case slices.Contains(prepareTopicWords, word.text):
			topic = true
		}
	}
	return negated || topic
}
