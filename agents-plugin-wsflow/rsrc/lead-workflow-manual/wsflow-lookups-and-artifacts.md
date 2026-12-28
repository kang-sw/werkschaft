### Lookups and artifacts

Inspect Tier-2 tools below via `{{.McpNamespace}}/doc`:

- `{{.McpNamespace}}/path.generate`: reserve a writable worktree path for large artifacts and relay it with a summary.
- `{{.McpNamespace}}/api.list`: look up cached API docs under `ai-docs/.deps`. For external API questions, check official documentation for the exact library and version and cite it.
- `{{.McpNamespace}}/runtime.read`: check runtime or harness capabilities only when a step needs one.
- Workflow knobs, delegation posture, or standing preferences → `{{.SkillNamespace}}:lead-tune` (`{{.McpNamespace}}/playbook.read(name: "lead-tune")`).
- Look up unknown tickets via `tickets.query` before searching files.
