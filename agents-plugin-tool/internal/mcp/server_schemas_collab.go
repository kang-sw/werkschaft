package mcp

import (
	"github.com/kang-sw/devenv/internal/wslive"
)

func noteTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "note.write",
			"description": "Write notes to worktree (ephemeral), clone (project, untracked), machine, or repo (git-tracked) layer. Clone and machine require a reason. Notes persist until erased; session state belongs in agenda.set. Each key is overwritten including priority and expose_to_workers (omitted writes false); higher priority surfaces first.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"layer":       enumStringProperty(`Layer: worktree by default; clone or machine only for facts needed across worktrees or projects; repo is git-tracked under ai-docs/ws-notes/.`, []string{"worktree", "clone", "machine", "repo"}),
					"reason":      stringProperty(`Required when layer is "clone" or "machine", rejected as missing when empty: why a session in another worktree (clone) or another project (machine) would fail without this note. Checked only; not stored.`),
					"notes":       objectArrayProperty(`Notes to write, each {"key": string, "value": string, "priority": integer, "expose_to_workers": boolean}. priority defaults to 0 (larger surfaces first); expose_to_workers defaults to false (omitted writes false, even on overwrite) and injects the visible note into spawned workers' instructions.`),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "layer", "notes"},
			},
		},
		{
			"name":        "note.erase",
			"description": "Erase notes by key from the machine, worktree, clone, or repo note layer.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"layer":       enumStringProperty(`Which layer to erase from: "machine", "worktree", "clone", or "repo".`, []string{"machine", "worktree", "clone", "repo"}),
					"keys":        stringArrayProperty("Note keys to erase. A missing key is a no-op."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "layer", "keys"},
			},
		},
		{
			"name":        "note.mute",
			"description": "Mute notes by key on the machine, worktree, clone, or repo note layer: sets visible=false so they are excluded from the workflow_manual ambient Notes block and its cap budget (a muted note frees a slot for a previously elided visible note), but note.query still returns them unchanged. Idempotent (muting an already-muted key is a no-op) and never restamps written_at.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"layer":       enumStringProperty(`Which layer to mute on: "machine", "worktree", "clone", or "repo".`, []string{"machine", "worktree", "clone", "repo"}),
					"keys":        stringArrayProperty("Note keys to mute. A missing key is a no-op."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "layer", "keys"},
			},
		},
		{
			"name":        "note.unmute",
			"description": "Unmute notes by key on the machine, worktree, clone, or repo note layer: sets visible=true, restoring them to the workflow_manual ambient Notes block. Idempotent (unmuting an already-visible key is a no-op) and never restamps written_at.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"layer":       enumStringProperty(`Which layer to unmute on: "machine", "worktree", "clone", or "repo".`, []string{"machine", "worktree", "clone", "repo"}),
					"keys":        stringArrayProperty("Note keys to unmute. A missing key is a no-op."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "layer", "keys"},
			},
		},
		{
			"name":        "note.query",
			"description": "Query notes by key glob and written_at range, including bodies hidden by workflow_manual and each note's expose_to_workers worker-exposure flag. A single layer returns untagged records; an array or omitted layer returns layer-tagged records. Ordered by descending priority, newest written_at, then key.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"layer":       enumStringOrArrayProperty(`Layer name or array; omit to search all. A single string returns untagged records; array or omission tags each layer.`, noteLayerEnumValues),
					"glob":        stringProperty(`Optional key glob (path.Match syntax, e.g. "ticket.*"). Omit or "*" to match every key.`),
					"from":        stringProperty("Optional inclusive lower bound on written_at (RFC3339 or a date prefix such as \"2026-08-01\")."),
					"then":        stringProperty("Optional inclusive upper bound on written_at (RFC3339 or a date prefix)."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
	}
}

func boardTrackerTools() []map[string]any {
	return []map[string]any{
		{
			// The whiteboard tools advertise only a session key and one input:
			// the input's grammar lives in the whiteboard playbook, so a host
			// that loads every schema up front pays almost nothing for a
			// feature its user never turned on, and the description sends a
			// curious model to the instructions instead of inviting a call.
			// whiteboard.update takes a string, not an object: a model writes
			// non-ASCII text inside an object argument as \u escapes, which
			// multiplies the output tokens of a board written in Korean.
			"name":        "whiteboard.update",
			"description": "Lead-only. Read the `whiteboard` playbook (ws/playbook.read) before first use; it defines the commands.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"commands":    stringProperty("Defined by the whiteboard playbook."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "whiteboard.query",
			"description": "Lead-only, read-only. Read the `whiteboard` playbook (ws/playbook.read) before first use; it defines the payload.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"payload":     objectProperty("Defined by the whiteboard playbook."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "whiteboard.load",
			"description": "Lead-only. Replace your whiteboard with a board zip downloaded from the dashboard board toolbar; the previous board is kept as a backup folder beside it.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"path":        stringProperty("The board zip's path on the host running ws-mcp; a relative path resolves against the session root."),
				},
				"required": []string{"session_key", "path"},
			},
		},
		{
			// The tracker tools follow the whiteboard's shape: always listed
			// with a pointer to their playbook, and a string command batch
			// for the same \u-escape reason.
			"name":        "tracker.update",
			"description": "For a top-level lead, or a store's support conversation, whose writes go to its own store only. Read the `tracker` playbook (ws/playbook.read) before first use; it defines the commands.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"commands":    stringProperty("Defined by the tracker playbook."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "tracker.query",
			"description": "Read-only; for a top-level lead, or a store's support conversation. Read the `tracker` playbook (ws/playbook.read) before first use; it defines the payload.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"payload":     objectProperty("Defined by the tracker playbook."),
					"format":      stringProperty("\"json\" for the store's whole view state; text when omitted."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        wikiQueryTool,
			"description": "Read tracker wikis (Markdown or .html) and history; top-level lead or store support only. Use read's commit as wiki.update base. Link: [text](wiki:<name>/<path>). Text by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"store":       stringProperty("Tracker store ID (tracker.query lists them)."),
					"op":          enumStringProperty("list wikis; pages in wiki; read page and commit; search lines (case-insensitive literal); history commits; diff path in to; recovery replaced tips.", wikiQueryOps),
					"wiki":        stringProperty("Wiki name; required by every op but list and recovery."),
					"path":        stringProperty("Page path with / folders (.html for HTML); required by read and diff."),
					"commit":      stringProperty("Read at this commit instead of the tip."),
					"query":       stringProperty("search: the text to find."),
					"from":        stringProperty("diff: from commit; defaults to parent of to."),
					"to":          stringProperty("diff: the commit whose change is shown."),
					"limit":       integerProperty("history (default 30) or search: at most this many results."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "store", "op"},
			},
		},
		{
			"name":        wikiUpdateTool,
			"description": "Save a signed wiki edit (top-level lead or store support). Overlap with saves after base is refused with both texts and tip; others merge. Result gives next base.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"store":       stringProperty("Tracker store ID."),
					"wiki":        stringProperty("Wiki name: [a-z0-9][a-z0-9-]*, max 64."),
					"op":          enumStringProperty("Page operation.", wikiUpdateOps),
					"base":        stringProperty("Read or last save commit; required unless new_wiki."),
					"new_wiki":    boolProperty("Create wiki; no base."),
					"path":        stringProperty("Path; .html is sandboxed HTML."),
					"to":          stringProperty("rename: new path; suffix sets kind."),
					"content":     stringProperty("write: whole page."),
					"commit":      stringProperty("restore: source commit."),
					"message":     stringProperty("Commit message."),
					"images": map[string]any{
						"type":        "array",
						"description": "write: PNG/JPEG/GIF/WebP; link ![alt](attachment:sha256).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"data": stringProperty("Base64."),
								"name": stringProperty("Label."),
							},
							"required": []string{"data"},
						},
					},
					"format": stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "store", "wiki", "op", "path"},
			},
		},
		{
			"name":        trackerShowTool,
			"description": "Show one item of your store as a card in your store's chat; the user can open it. For a store's support conversation only. An item of another store comes back as text, with no card.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Caller's ws session key."),
					"item":        stringProperty("The item's ID as tracker.query prints it, such as maya.pc-5."),
				},
				"required": []string{"session_key", "item"},
			},
		},
		{
			"name":        trackerUITool,
			"description": "Move the user's tracker view of your store, as the user could: search types a query into the Items search box, which takes the search grammar of tracker.query's q (the tracker playbook spells it out) and lists the current scope's matching items, so find the items with tracker.query q first; focus opens an item's window, at one of its thread's comments when comment is given, scope switches the Items scope, and view switches the Items view mode. For a store's support conversation only. The view moves only while the user has your chat open; on a narrow screen a search, scope, or view switch hides the chat and any later command is lost, so send UI commands as the last step of your reply, with at most one search, scope, or view among them. It never writes and never leaves your store.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Caller's ws session key."),
					"op":          enumStringProperty("The operation.", wslive.UIOps),
					"query":       stringProperty("search only, and required for it: the search box text, one line, in tracker.query's q grammar."),
					"item":        stringProperty("focus only, and required for it: an item of your store, its ID as tracker.query prints it, such as maya.pc-5."),
					"comment":     stringProperty("focus only, optional: a comment on that item's thread, its ID as tracker.query prints it among the item's comments."),
					"scope":       enumStringProperty("scope only, and required for it. given is the set tracker.query's scope calls assigned.", wslive.UIScopes),
					"mode":        enumStringProperty("view only, and required for it. The all scope's tree is list; received and related offer list alone.", wslive.UIViewModes),
				},
				"required": []string{"session_key", "op"},
			},
		},
		{
			"name":        gitSearchTool,
			"description": "Read-only git search over the user's local repositories: log, show, grep, blame, or ls-files. Call it without repo to list the roots it may read (the project roots of the sessions the dashboard saw on this machine in the last 7 days, plus the agent.git_search_roots config knob), then pass one of them, or a directory inside one, as repo. options takes only flags from the command's allowlist, each value attached (--name=value, -n5); a refused flag's answer lists the accepted ones. Read a file's contents with show and a revision such as HEAD:path/to/file.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Caller's ws session key."),
					"repo":        stringProperty("Absolute path of a readable root, or of a directory inside one. Omit it to list the readable roots; the call then does nothing else."),
					"command":     enumStringProperty("Required with repo.", gitSearchCommands),
					"options":     stringArrayProperty("Flags for the command, each value attached (--max-count=5, -n5, -S<text>, -L10,20). No git global options (-c, -C <dir>, --git-dir, --work-tree)."),
					"pattern":     stringProperty("grep only, and required for it: the pattern, passed as -e <pattern>."),
					"revisions":   stringArrayProperty("Revisions such as HEAD~3, main..topic, or HEAD:path/to/file for show. None may start with -. ls-files takes none; blame at most one."),
					"paths":       stringArrayProperty("Paths, relative to repo, that limit the command (passed after --). blame takes exactly one."),
				},
				"required": []string{"session_key"},
			},
		},
	}
}

func mailboxCronDashboardTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "mailbox.send",
			"description": `Send a message to another harness session by stable address, without blocking. An address is "slug@scope" (scope machine, worktree, or clone) for a named inbox, or "id:" plus a reply-id that mailbox.recv or mailbox.lookup_peers surfaced. Any send, even with no mailbox identity of your own, opens your reply-id return channel, so replies reach your mailbox.recv. A top-level lead's sends open with a note line saying a peer lead, not the receiver's worker, sent it. With an array to, cc, or bcc, each recipient gets its own copy whose body, after any note line, opens with a generated group line (its id and public recipient count; mailbox.recipients lists To and CC, never BCC), then your content unchanged; the receipt lists delivered and failed recipients.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"to": map[string]any{
						"description": "Recipient address, or an array of them.",
						"anyOf": []any{
							map[string]any{"type": "string"},
							map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						},
					},
					"cc":      stringArrayProperty("Public copy recipients: every copy names them."),
					"bcc":     stringArrayProperty("Hidden recipients: no copy names them."),
					"content": stringProperty("Message body."),
					"format":  stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "to", "content"},
			},
		},
		{
			"name":        "mailbox.recv",
			"description": "Drain and return every unread message addressed to the caller: both this session's own reply-id queue (always, once opened by a prior mailbox.send or self-lookup) and, when this session currently holds the owner binding for the process's active WS_MAILBOX/WS_MAILBOX_AUTO named inbox, that inbox's queue too. Each returned message carries the sender's return handle (its own slug when reachable, otherwise an id:<reply-id>) to reply to with mailbox.send. Non-blocking: returns immediately, empty when there is nothing unread.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "mailbox.lookup_peers",
			"description": `List registered peers in one scope, this session's correspondents across scopes, and self. Self is the active WS_MAILBOX identity or the session reply-id (opening its return channel). Peers are up to 20 named inboxes by last_seen, including offline ones (mail to them queues until a session with that name returns); offline auto-minted names are omitted and simultaneous name conflicts marked. Correspondents are up to 20 by last_exchange, with harness/cwd when known; this list survives compaction.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"scope":       enumStringProperty(`Which scope to list: "machine", "worktree", or "clone".`, []string{"machine", "worktree", "clone"}),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "scope"},
			},
		},
		{
			"name":        "mailbox.workspace_peers",
			"description": "Discover mailbox destinations from the dashboard daemon. Leads see listed root sessions in their workspace across worktrees; child agents see their parent and direct siblings. Excludes self and closed, hidden or unlisted peers. Rows contain mailbox (id:<reply-id>), label, worktree, branch, harness and status (running/idle/stopped); child results also contain role (parent/sibling). Read-only; does not open a reply channel. Use mailbox.send to message a destination.",
			"inputSchema": objectSchema(map[string]any{
				"session_key": stringProperty(sessionKeyPropertyDescription),
				"format":      stringProperty(formatPropertyDescription),
			}, "session_key"),
		},
		{
			"name":        "mailbox.history",
			"description": `Read-only: list recent messages this session (its session key) sent or received via mailbox.send/recv (up to 100 kept in RAM, newest first) without consuming anything. Returns id, direction (recv/sent), counterparty, time, and title (first sender line, cut at 120 chars). Optional direction, peer, since, offset, and limit (default 10) filters apply.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"limit":       integerProperty("Max entries (default 10; <1 uses default)."),
					"offset":      integerProperty("Skip first N matching entries (default 0)."),
					"body":        boolProperty("Include full body (default false)."),
					"direction":   enumStringProperty(`Filter: "recv", "sent", or "all" (default).`, []string{"recv", "sent", "all"}),
					"peer":        stringProperty("Filter by counterparty substring (case-insensitive)."),
					"since":       stringProperty("Filter at or after RFC3339 or YYYY-MM-DD (UTC)."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "mailbox.read",
			"description": `Read-only: read one message's full verbatim body and metadata from this session's in-memory mailbox history by exact id or unambiguous id prefix (without consuming or mutating state).`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"id":          stringProperty("Message id (full or unambiguous prefix) from mailbox.history or restore."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "id"},
			},
		},
		{
			"name":        "mailbox.recipients",
			"description": `Read-only: list the public audience of a group mail. A copy of a mail sent to several recipients opens with a "group mail <id>" line; pass that id. Returns the sender, the sent time, and the To and CC addresses, each with a display label when known; BCC recipients are never listed. Only the sender and the mail's own recipients can read a group. Groups are kept in memory for a bounded window and lost when the daemon restarts; an unknown, expired, or foreign id answers "group not found or no longer kept".`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"id":          stringProperty("Group id from the mail's group line, such as g-0123456789abcdef-7."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key", "id"},
			},
		},
		{
			"name":        "cron",
			"description": `Schedule prompts for yourself as cron envelopes. Hosted lead sessions only. No args lists; add {name, expr|at, prompt, tz?}; delete takes id or name. Unique names. at: future RFC 3339 time with offset for a one-shot (fires once even after downtime, then deletes); exclusive with expr and tz. expr: 5-field cron (DOM/DOW OR'd) or @yearly/@annually/@monthly/@weekly/@daily/@midnight/@hourly (@reboot refused). tz: UTC/Z/+HH:MM/-HH:MM (default UTC). Fires arrive as next turn; pending drops further fires; missed recurring fires are not caught up. 32 schedules/session, 16 KiB/prompt, persistent.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Ignored."),
					"add": map[string]any{
						"type":        "object",
						"description": "Register a schedule.",
						"properties": map[string]any{
							"name":   stringProperty("Unique name, max 64 chars."),
							"expr":   stringProperty("5-field cron or macro. Exclusive with at."),
							"at":     stringProperty("One-shot RFC 3339 time with offset. Exclusive with expr and tz."),
							"prompt": stringProperty("Prompt text delivered on fire."),
							"tz":     stringProperty("UTC, Z or +HH:MM/-HH:MM (expr only)."),
						},
						"required": []string{"name", "prompt"},
					},
					"delete": stringProperty("Schedule id or name."),
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        dashboardIntakeTool,
			"description": `Adapter-only: agents must not call. Applies ordered events to the session's dashboard state; each has a kind and optional at (epoch ms). Kinds: reset (clears live state; send at adapter start); turn_start {origin?: terminal|whiteboard|mail}; turn_end {reason?}; agent {agentId?, parentId?, label?, sessionKey?, status?: running|done|failed, caption?, batches?, model?, effort?, contextTokens?, outputTps?} updates the lead or one subagent; permission {agentId?, tool, args} or {agentId?, clear: true}; reply {text, final?} replaces the reply so far, final moves it to the conversation; user {text, origin?}; status {context?, limits?, cost?}; compact {phase: start|end|failed, trigger?}; commands {commands: [{name, description?, source?, layer?}]}; command {command, text?}. Send replies at most 10 times a second. With the dashboard off nothing is recorded. Send status, compact, commands or command only while the latest result's accepts line names it.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("The adapter's session key: the ws session key of the session it feeds."),
					"adapter":     stringProperty(`The adapter's name, for example "pi" or "claude".`),
					"events": map[string]any{
						"type":        "array",
						"description": "Ordered events; each is an object with a kind field.",
						"items":       map[string]any{"type": "object"},
					},
				},
				"required": []string{"session_key", "adapter", "events"},
			},
		},
		{
			"name":        dashboardInboxDrainTool,
			"description": `Adapter-only: agents must not claim messages. Atomically claim held messages, steering first then oldest; claimed messages cannot be cancelled or steered. Inject each ws:user envelope, each scheduled-prompt (cron) envelope, and each background-exec completion (ws:exec) envelope, as a user message. Run command entries (/name args) natively, not as messages; a batch splits at each. steer_only claims steering at a running turn's tool boundary; interrupt_only claims text-free interrupts: stop a turn started before sent_at, discard older interrupts. Full drain drops interrupts. Works with dashboard off. Text by default; format=json for structured messages.`,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":    stringProperty("The adapter's session key: the ws session key of the session it feeds."),
					"steer_only":     boolProperty("When true, claim only the messages promoted to steering; every other message stays held."),
					"interrupt_only": boolProperty("When true, claim only the interrupt entries (the user's requests to stop the running turn); every message stays held. Cannot be combined with steer_only."),
					"format":         stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
	}
}
