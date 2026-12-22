### Lookups and artifacts

Inspect Tier-2 tools below via `{{.McpNamespace}}/doc`:

- `{{.McpNamespace}}/path.generate`: reserve a writable worktree path for large artifacts and relay it with a summary.
- `{{.McpNamespace}}/api.list`: look up cached API docs under `ai-docs/.deps`. For external API questions, check official documentation for the exact library and version and cite it.
- `{{.McpNamespace}}/runtime.read`: check runtime or harness capabilities only when a step needs one.
- Before claiming a {{.SkillNamespace}} setup, config, remote build, worktree, permission, UI/companion, or workflow capability is unsupported — or improvising a manual workaround — consult bundled `wsflow-guide:small` (`read-only`; name your harness, reuse via `mailbox.send`); topics: {{.GuideTopics}}.
- Workflow knobs, delegation posture, or standing preferences → `{{.SkillNamespace}}:lead-tune` (`{{.McpNamespace}}/playbook.read(name: "lead-tune")`).
- Look up unknown tickets via `tickets.query` before searching files.
