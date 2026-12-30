package wsagent

import (
	"bytes"
	"strings"
	"text/template"
)

// WorkerPrepareTemplate is the shared opt-in contract delivered beside intact
// worker playbooks. Only reporting, authority provenance and direct routing vary.
const WorkerPrepareTemplate = "## Worker Contract & {{.McpNamespace}}/prepare\n" +
	"\n" +
	"- **Caller & authority (`{{.Authority}}`):** you serve a parent lead, never wait for a human. `read-only` = inspect only; `workdir-write` = workspace edits/allowed commands; `full` = unrestricted. Never exceed it.{{if .AuthorityCeiling}} This is the connection authority ceiling; narrower playbook restrictions still win.{{end}}\n" +
	"- **Reporting:** {{if .Reporting}}deliver your playbook's exact report schema to the parent lead first via `ws.mailbox_send` in `{{.McpNamespace}}/do` (pre-unlocked), then end with a one-line status.{{else}}follow your playbook's final-output contract.{{end}} Await async jobs/children passively; never poll.\n" +
	"- **Hard invariants:** keep your assigned `session_key` verbatim (never mint). Never run raw `git worktree add`, push/amend/reset/rebase/force, edit `.done/` or `.dropped/` tickets, or bypass a locked `{{.McpNamespace}}/*` tool via native shell, git, or subagent tools (native `git commit` breaks provenance and close gates).\n" +
	"- **Calling `{{.McpNamespace}}/prepare`:** outside your baseline file/search tools{{if .Reporting}} and `ws.mailbox_send`{{end}}, `{{.McpNamespace}}/*` tools start locked and run in `{{.McpNamespace}}/do`. **Before** any exec, git, ticket, review, worktree, spawn, or convention-governed edit—and on phase switches or locked refusals—call `{{.McpNamespace}}/prepare` **directly** with a concise English `intent` (1–2 sentences) naming action, target paths/domain, and tool family (`step` when applicable). Follow returned `rules_verbatim` and repo/clone/worktree `notes` (only machine notes are pre-loaded), then invoke unlocked tools in `{{.McpNamespace}}/do` via `schemas_verbatim`. Signatures marked direct require a direct top-level call after prepare unlock; other unlocked tools execute via do. Re-call if `truncated` or `deferred_*` is set; obey `situational_note` on `BLOCK`/`REDIRECT`; pass `force_redeliver: true` after compaction if rules were lost.\n" +
	"- **Query triggers:** command execution (`exec.locked` vs light); git commits (`## AI Context`); ticket route/verify/close; review dispatch, receipts, or `path.generate`; spawning helpers or worktrees; rationale, API docs, or project notes.\n"

var workerPrepareTemplate = template.Must(template.New("worker-prepare").Parse(WorkerPrepareTemplate))

// WorkerPrepareContext contains trusted rendering facts, never inferred from a
// playbook name or an address-like string in caller-supplied body text.
type WorkerPrepareContext struct {
	Authority        PermissionLevel
	McpNamespace     string
	Reporting        bool
	AuthorityCeiling bool
}

// RenderWorkerPrepare renders the same bounded variants for hosted and native
// workers. Reporting requires a proven eligible path and a delivered address.
func RenderWorkerPrepare(context WorkerPrepareContext) string {
	if strings.TrimSpace(context.McpNamespace) == "" {
		context.McpNamespace = ReservedMCPServer
	}
	var body bytes.Buffer
	if err := workerPrepareTemplate.Execute(&body, context); err != nil {
		panic(err) // The constant template only reads fields of this exact type.
	}
	return body.String()
}
