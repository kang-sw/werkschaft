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
	"- Call `{{.McpNamespace}}/prepare` **directly** before exec, git, ticket, review, worktree, spawn, convention-governed edits, phase switches or locked refusals. Give a concise English `intent` naming action, paths/domain and tool family (`step` when applicable). Outside baseline file/search tools{{if .Reporting}} and `ws.mailbox_send`{{end}}, tools start locked. Responses `<=4 KiB` arrive inline. For a `payload_path` manifest, read every page before acting via direct `{{.McpNamespace}}/fs.read` or `{{.McpNamespace}}/do` `ws.fs_read` with the literal absolute `payload_path`, `format:\"json\"` and `max_bytes:4096`. Read one page per call, passing exact `next_offset` as `offset` and `next_byte_offset` as `byte_offset` (missing values default to `0`) until `truncated` is false. Never repeat prepare for paging. Follow `rules_verbatim` and repo/clone/worktree `notes`, then use `schemas_verbatim` in `{{.McpNamespace}}/do`. Signatures marked direct require direct top-level calls. Obey `situational_note` on `BLOCK`/`REDIRECT`. Set `force_redeliver: true` after compaction if rules were lost.\n" +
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
