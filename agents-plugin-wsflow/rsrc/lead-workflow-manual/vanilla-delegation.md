### Delegation preference

With `workflow.prefer_subagent` on (the sole delegation-posture knob; generic `### User preferences` entries never override it), delegate multi-file searches, repetitive inspection, and bulk work to lightweight helpers. Use `explore` (`read-only`) for searches, `ops-runner` for commands and data checks, and `prose-writer` for bulk prose. Handle small checks directly.
<!-- ws:hosted-only:start -->
Launch via `{{.McpNamespace}}/agent.spawn_playbook` (see `### Spawning helpers`).
<!-- ws:hosted-only:end -->
<!-- ws:native-only:start -->
Use native subagents or `{{.McpNamespace}}/playbook.render` (see `### Spawning helpers`).
<!-- ws:native-only:end -->
