### Git

- Prefer `{{.McpNamespace}}/git.*`; use native Git only for unsupported operations or read-only diagnosis. Flow-owned `git.*` stays lead-owned.
- Merge via `{{.McpNamespace}}/git.merge` with release gates. On `review_watermark_sweep`, claim the reported range and run the immediate sweep per `{{.SkillNamespace}}:lead-review` (`### Immediate sweep`), including while earlier claimed sweeps run. Alert the user via `{{.McpNamespace}}/whiteboard.update` and `{{.McpNamespace}}/session.call_user` on real merge/tool/ledger failures, `review_watermark_diverged`, explicit `require` (`review_watermark`) refusals, or issues needing user judgment; follow the diagnostic rather than replanning around a refusal.
- Root `HEAD` on `impl/*` is worker-owned (banner names parent). For housekeeping meanwhile, acquire a `housekeeping` worktree on `<parent>`, commit with its key, and release **before** parent checkout or merge.
- Acquire checkouts via `worktree.acquire` (`full` unless a profile below fits; `housekeeping` is `ai-docs`-only and cannot build; reuse needs the same profile). Never run `git worktree add` or native switches; relay `nudge` entries (user owns removal).
- Non-leaf write agents own pooled checkouts. Reuse children at unreleased paths or release via ancestor `worktree.release(path)`; `force` is root-lead-only.

### Worktree-based work mode

When requested or active, resolve the branch via `git.resolve_impl_branch` and acquire via `{{.McpNamespace}}/worktree.acquire`. Keys never rebind across worktrees, so moved children need destination-bound keys. Release before merge or ending unmerged.
