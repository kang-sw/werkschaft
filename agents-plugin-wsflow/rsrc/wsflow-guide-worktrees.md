---
guide_summary: Worktree profiles, sparse and full checkouts, acquire/release lifecycle, session-key binding, and pool maintenance.
---

# Worktree Profiles and Pool Lifecycle

Reference for pooled Git worktrees, profile configuration, lease lifecycle,
and session-key binding. Inspect `doc(tool: "worktree.acquire")` and
`doc(tool: "worktree.release")` for full parameter schemas, and `config.list`
for live resolved profiles and nudge thresholds.

## Worktree Profiles

Pooled checkouts are partitioned by profile: `worktree.acquire` reuses an idle
pooled worktree only when it matches the requested `profile`.

- **Built-in profiles:**
  - `full`: plain checkout for implementation, builds, and tests.
  - `housekeeping`: cone sparse checkout limited to the project's workflow and
    ticket directory, used for ticket or doc updates when the primary checkout
    is occupied by an implementation branch; it cannot build source code.
- **Custom profiles (`worktree.profile.<name>`):** configured via
  `config.tune` or the repo-scope file's `structured_overrides` (inspect
  `config.list` for resolved profiles, scopes, and `value_schema`). A higher
  scope replaces a lower scope's profile of the same name whole, with no field
  merge.
- **Profile object fields (verified in `config.list` `value_schema`):**
  - `description`: optional summary string.
  - `sparse`: optional `{mode, paths}` with `mode` set to `"cone"` (directory
    paths) or `"patterns"` (non-cone sparse patterns). Omitting `sparse` gives
    a full checkout. `worktree.acquire` refuses any sparse profile that would
    hide the tracked ticket board.
  - `preserve`: optional list of ignored-path patterns kept across acquire and
    release hygiene cleans (`git clean -e <pattern>`).
  - `hooks`: optional lifecycle hook lists (`post_provision`, `post_acquire`,
    `pre_release`, `pre_remove`). Each entry runs an `argv` array without a
    shell (optional relative `cwd`, 10-minute timeout) with `WS_WORKTREE_DIR`,
    `WS_BASE`, and `WS_TARGET_BRANCH` set.
- **Hook failures:** a failing `post_provision` or `post_acquire` hook
  quarantines the worktree so it is never reused until cleared with
  `worktree.remove`. A failing `pre_release` or `pre_remove` hook fails that
  call and leaves the worktree intact.

## Acquire, Release, and Pool Maintenance

Always lease pooled checkouts through `worktree.acquire` instead of raw
`git worktree add` or native branch switches. Resolve implementation branch
names first with `git.resolve_impl_branch`.

- **`worktree.acquire`:** reuses an idle matching worktree or creates one,
  checks out `target_branch` (creating it on `base` if absent; if omitted,
  `base` must be an unused local branch), resets, runs hooks, and returns
  `path` plus a bound session key (`worker_key`). Check `skipped_candidates`
  if expected idle checkouts were bypassed (occupants, active jobs, or Git
  locks).
- **`worktree.release`:** accepts `path` or `key`. Runs `pre_release` hooks,
  hard-resets and cleans uncommitted and unpreserved ignored files, detaches
  `HEAD`, records preserved artifact size, and drops the lease while keeping
  the checkout directory in the pool for reuse. Refuses foreign leases, dirty
  unleased trees, or bound children unless the root lead passes `force: true`
  after confirming owners and children are finished (uncommitted work is
  discarded). Release leased checkouts before merging the branch or ending an
  unmerged parallel run.
- **`worktree.list` (lead-only, read-only):** lists pooled checkouts, branch,
  dirt, lease metadata, and optional `runtime_snapshot` diagnostics.
- **`worktree.remove` (lead-only):** permanently deletes a pooled checkout
  while keeping its branch. Refuses dirty trees, unreachable commits, recent
  leases, bound agents, busy reservations, or Git locks. Relay `nudge` entries
  from `worktree.acquire` to the user rather than removing worktrees unasked.

## Session-Key Binding and Who May Lease

- Every session key is bound to one checkout root and never rebinds across
  worktrees.
- `worktree.acquire` mints a caller-scoped key bound to the acquired checkout.
  When spawning a child into an acquired checkout, pass `worktree: <path>` on
  `agent.spawn_playbook` or `agent.spawn` (and `root_override: <path>` on
  `playbook.render` when using explicit render) so the child receives a
  destination-bound key.
- **Authority:** leads and non-leaf write agents (delegates and workers) may
  call `worktree.acquire` and `worktree.release`. Leaf keys and `read-only`
  children cannot acquire or release pooled checkouts. `worktree.list`,
  `worktree.remove`, and `worktree.release(force: true)` are lead-only (with
  `force` restricted to the root lead).

## Configuration Knobs

Check `config.list` for live values and scopes:

- `worktree.profile.<name>`: profile definitions (`config.tune` or committed
  repo-scope `structured_overrides`).
- `worktree.nudge_stale_days`: inactivity threshold in whole days (default
  `7`, project scope) for `worktree.acquire`'s once-a-day stale-checkout nudge
  and `worktree.remove`'s recent-lease refusal.
- `worktree.nudge_preserved_gb`: preserved ignored-artifact size in whole GB
  (default `1`, project scope) for `worktree.acquire`'s detached-checkout
  nudge.
- `worktree_pool`: pool directory template or absolute path shown in
  `config.list`'s resolved overrides (configured in config files rather than
  `config.tune`; defaults to a sibling directory outside the repository so
  IDEs do not index pooled checkouts).
