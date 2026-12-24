### Spawning helpers

Delegation posture is controlled solely by `workflow.prefer_subagent`, and generic `### User preferences` entries never override it.

<!-- ws:delegation=on -->
- Use **Bundled launch** `ops-runner[:<size>]` for commands, `file-editor[:<size>]` for bounded general file edits, and `prose-writer[:<size>]` for reader prose, passing `authority: "workdir-write"` explicitly (including fallback and native host permissions); keep code on implementation playbooks.
- Search directly for known targets. For independent scoped questions, use
  {{.ExploreAgent}} at the tier the question needs (`### Choosing a tier`).
  Write questions and boundaries in English, require cited evidence and gaps, run independent ones in parallel, and synthesize results.
<!-- /ws:delegation -->
<!-- ws:delegation=off -->
- Direct lead work is permitted. You may explore, edit files, and run commands, builds, and tests directly in your own context.
- Delegation remains optional. When delegating, use **Bundled launch** `ops-runner[:<size>]` for commands, `file-editor[:<size>]` for bounded general file edits, and `prose-writer[:<size>]` for reader prose, passing `authority: "workdir-write"` explicitly (including fallback and native host permissions); keep code on implementation playbooks.
- When delegating an independent scoped question, use
  {{.ExploreAgent}} at the tier the question needs (`### Choosing a tier`).
  Write questions and boundaries in English, require cited evidence and gaps, run independent ones in parallel, and synthesize results.
<!-- /ws:delegation -->
<!-- ws:hosted-only:start -->
<!-- ws:delegation=on -->
- Explore via bundled `explore[:<size>]` (`read-only`) in the target checkout.
<!-- /ws:delegation -->
- **Bundled launch** means calling advertised `{{.McpNamespace}}/agent.spawn_playbook(playbook: "<stem>[:<group>][:<size>]", ...)`: pass `authority` for writes, `worktree` for acquired checkouts, and an explicit `:<size>` for tier-less playbooks, using the configured role route.
- Fall back to explicit render and `{{.McpNamespace}}/agent.spawn` **only** on discovery omission, `unknown tool: agent.spawn_playbook`, or `agent.spawn_playbook: unsupported operation on the current daemon` (keep inputs, requested authority defaulting to `read-only` only when unspecified, and acquired `root_override` plus `worktree`; surface other errors without retrying).
<!-- ws:hosted-only:end -->
- For explicit render (native **Bundled launch**, excluded playbooks, or fallback), call `{{.McpNamespace}}/playbook.render` with your lead key; give the subagent the returned path and spawn it with the
  tier and bindings the render returns.
  Select the checkout at render time.
<!-- ws:hosted-only:start -->
  For hosted `{{.McpNamespace}}/agent.spawn` launches, pass `system_prompt_path: <rendered-path>` (never only a prompt reference) so embedded playbook markers (`delegates=false`, `no-repo-context=true`) take effect.
<!-- ws:hosted-only:end -->
  For native launches only, start the prompt with `Read <rendered-path> as your system prompt.`
