---
title: "ws/git.commit 항시 SQLite 커밋 출처 매핑 및 선택적 WS-Agent 트레일러 스탬핑"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fc09379ee6ddb9a7
sage-review-completeness-reviewed: fc09379ee6ddb9a7
completed: 2026-12-10
---

# Always-on SQLite commit provenance mapping and optional WS-Agent trailer stamping for ws/git.commit

## Background

Commits created through `ws/git.commit` and `ws/git.merge` carry no record of
which agent (harness, model, effort, tier, playbook, worktree) produced them.
Forensic questions such as "which model wrote this commit?" are answered today
only from manual prompt conventions, which are unreliable and never applied to
merges.

The owner wants two complementary mechanisms:

1. An **always-on, local, non-opt-outable** SQLite mapping
   `commit_sha -> agent provenance` recorded for every commit created through
   `ws/git.commit` and `ws/git.merge`. It never touches Git history, so local
   blame always works even in downstream public repositories.
2. An **opt-in** standard Git trailer `WS-Agent: ...` stamped into the commit
   message, controlled by a new config key `git.commit_provenance`.

This ticket is split out of the `code-review-performance` playbook change
(decision `(2929)=a`) and is independent of it.

## Decisions

- **`(2920)=b` Automatic stamping at call time.** Provenance is captured by the
  `ws/git.commit` and `ws/git.merge` handlers themselves from the caller's
  session metadata. Rejected: manual prompt instructions asking agents to
  write their own trailer (unreliable, model-dependent, never covers merges).
- **`(2924)=a` Trailer format.** A standard Git trailer on its own line in the
  trailing trailer block:
  `WS-Agent: harness=<backend> model=<model> effort=<effort> tier=<tier> playbook=<stem> wt=<8-char worktree hash>`.
  - `key=value` pairs, space separated, in that fixed order; a field whose
    value is unavailable is omitted (not written as empty).
  - The session `reply` ID is **excluded** from the Git trailer for privacy; it
    lives only in the local SQLite row.
  - Commit-body parsing strips a trailing Git trailer block before section
    extraction, so `WS-Agent:` (and `Co-Authored-By:`) lines are never read
    as rationale paragraphs, follow-ups, or `## Resolves` IDs. The strip
    applies only to commit bodies, in `commitRecords`
    (`wsrationale/commits.go:113-117`, before `extractStems` and
    `collectSections`) and `commitFollowups` (`wsrationale/followups.go:52-62`).
    `collectSections` itself is unchanged: it is also the ticket-body parser
    (`wsrationale/tickets.go:192-197`), where a section ending in a blank
    line plus `Key: value` lines (e.g. `Verification: passed` closing a
    `### Result`) is content, not a trailer. Rejected: stopping inside
    `collectSections` (silently truncates ticket sections).
- **`(2925)=a` Config key `git.commit_provenance: off | commit | all`.**
  - `off` (shipped default): nothing is written to commit messages, so no
    agent metadata leaks into downstream public repositories.
  - `commit`: `ws/git.commit` commits get the `WS-Agent:` trailer;
    `ws/git.merge` commits do not.
  - `all`: both `ws/git.commit` and `ws/git.merge` commits get the trailer.
  - This repository's project config (`.ws-workflow/config.json`,
    `overrides`) sets `"git.commit_provenance": "commit"` (written in
    Phase 2). The downstream default stays `off`.
  - `WS-Agent:` is orthogonal to `Co-Authored-By:`. The emitter neither adds,
    removes, nor requires a `Co-Authored-By:` trailer: a Claude-authored
    message that carries one keeps it, and a harness that writes none gets
    only `WS-Agent:`. No tracked shipped surface or manual defines a
    `Co-Authored-By` policy (only per-task plan briefs under `ai-docs/.plans/`
    mention it), so this ticket introduces none.
- **Owner 2026-12-08: Always-on local SQLite mapping (non-opt-outable).**
  Regardless of `git.commit_provenance` (including `off`), every commit
  created by `ws/git.commit` and `ws/git.merge` records a row in the
  per-project `wsdostate` SQLite store: `commit_sha`, harness, model, provider,
  effort, tier, playbook, `wt`, `reply_id`, `branch`, `kind`
  (`commit` | `merge`), `created_at`. There is no config switch to disable it.
  Rejected: gating SQLite recording on the config key (loses local forensic
  blame on downstream projects where the trailer is off).
- **Store placement: `wsdostate` per-project store, not `wsmeta`.**
  `mcp.Server` already holds `doStates *wsdostate.DoStateStores`
  (`agents-plugin-tool/internal/mcp/server.go:34-36`), which works in both
  daemon-hosted and standalone `ws-mcp` without new `/meta/*` routes.
  Rejected: `wsmeta` (daemon-exclusive; out-of-daemon commits would need a new
  route and would fail when the daemon is down).
- **Schema evolution: additive table, no version bump.** The
  `commit_provenance` table is created with `CREATE TABLE IF NOT EXISTS`
  without bumping `SchemaVersion = 1`
  (`agents-plugin-tool/internal/wsdostate/store.go:25`), following the
  `wsmeta/werk_efforts.go:16-24` precedent. Older binaries pass the
  `version <= SchemaVersion` check (`store.go:298-304`) and leave the unknown
  table intact. Rejected: bumping `SchemaVersion` (older binaries would reject
  the newer store via `ErrNewerSchema`, a T3 break for a purely additive table).
- **Bounded best-effort write after the Git operation.** The provenance
  insert runs synchronously in the handler only after `git commit` (or the
  merge) has already succeeded and its SHA is known, so it can never fail or
  undo the Git operation. On `SQLITE_BUSY`, deadline expiry, or any other DB
  error it logs one warning and the tool returns the normal success result;
  it never retries. A context deadline alone does not bound the wait:
  `modernc.org/sqlite`'s default busy handler sleeps through
  `sqlite3_interrupt` up to the connection's `busy_timeout=5000`
  (`store.go:118`). Both waits are therefore bounded explicitly:
  - **Statement lock-wait.** The pool has one connection
    (`SetMaxOpenConns(1)`, `store.go:109`). The write pins it with
    `db.Conn(ctx)` (context-aware acquisition), sets `PRAGMA busy_timeout`
    to a short named constant (order of 100 ms), runs the single
    `INSERT OR REPLACE`, and restores `busy_timeout=5000` (deferred) before
    releasing the connection, so other store users keep their timeout. Not
    wrapped in `withSQLiteRetry` (`wsdostate/retry.go:13-45`: 8 attempts
    with backoff, each able to wait the full `busy_timeout`).
  - **First open.** `GetOrOpen` → `Open` runs its PRAGMAs and `migrate`
    under `withSQLiteRetry(context.Background())` (`store.go:80-133`), which
    can wait 8 × 5 s on a contended database. The provenance write uses a
    bounded open path (e.g. `GetOrOpenBounded(ctx)`): when the registry
    already holds the store it returns it; otherwise it opens with the short
    `busy_timeout` during open and migrate and a single attempt, registers
    the store on success, and on contention returns an error so the row is
    skipped with one warning. Later callers then open normally.
  - Rejected: the shared `Store.write` path (`store.go:263-281`, retry loop
    plus `BEGIN IMMEDIATE`), whose worst-case wait is tens of seconds per
    commit; a context deadline alone (does not interrupt the busy handler);
    an asynchronous queue (loses the row on process exit and adds a
    lifecycle to test).
- **Conflict-resolved merges.** `ws/git.merge` that returns
  `status: conflict` creates no commit and records no row. When the merge
  is later finalized through `ws/git.commit`, that commit is recorded with
  `kind: "commit"` and follows the `ws/git.commit` trailer rule (stamped
  under `commit` and `all`), because the stamping call is `ws/git.commit`.
  Rejected: detecting `MERGE_HEAD` to relabel it `merge` (the kind records
  which tool created the commit, not its parent count).
- **Layering.** `internal/wsgit` and `internal/wsrationale` stay SQLite-free.
  Provenance reads are merged in `internal/mcp` (and `internal/wsdashboard`
  for the drawer); `wsgit` receives only the already-rendered trailer string.
- **`PlaybookStem` persistence and its compatibility tier.**
  - Daemon-spawned agents (`agent.spawn_playbook`): additive
    `PlaybookStem` (`json:"playbook_stem,omitempty"`) on `wsagent.Record`.
    **T0**: `Record.UnmarshalJSON`/`MarshalJSON` keep unknown top-level
    members across read-modify-write (`wsagent/record.go:319-378`, added in
    184452a15, contained in every tag from v0.50.0), so any binary that can
    still connect to the same-minor daemon preserves the field; older minors
    are refused at the hello (T3 boundary that already exists, row 4).
  - Sub-lead keys already carry their minting playbook in the existing
    `sublead.json` marker (`{"playbook": "<name>"}`,
    `mcp/session_sublead.go:13-35`, written right after mint, memoized
    read). Provenance reuses it; no second marker is written for them.
  - Other keys minted by `playbook.render` outside `agent.spawn_playbook`: **not**
    a `sessionKeyRecord` field. `key.json` is a typed struct rewritten whole
    by every `mutateRecord(..., partKey, ...)` (`mcp/session_layout.go:359-380`
    `writeParts` marshals `record.partValue(part)`; readers decode with
    `json.Unmarshal` into the struct, `session_layout.go:225-238`, and
    `session_auth.go:51-58` states unknown fields are dropped). An older
    binary's key.json write (hosted login, mailbox reply-open flag, overrides)
    would therefore drop a new field with no recovery: release-compatibility
    row 10, not patch-safe. Instead the stem is written once at mint, before
    the key is handed out, as a sidecar marker file in the key directory
    outside `recordParts` (`session_layout.go:76-79`), exactly like
    `policy_parent.json` (`mcp/session_policy_parent.go:13-30,44-56`) and
    the sub-lead marker (`mcp/session_sublead.go`): `writeParts` never
    touches it, an older binary never opens it, and only whole-directory
    prune removes it. Its read is memoized per process like
    `policyParentOf` (`session_policy_parent.go:57-85`), so steady-state
    commits open no file. **T0.** The marker is a new `playbook.json`,
    written only for non-sub-lead renders.
  - Resolution order: `wsagent.Record.PlaybookStem`, then `playbook.json`,
    then `sublead.json`; the first non-empty value wins.
  - Rejected: a typed `sessionKeyRecord` field (row-10 loss on older
    writers); adding unknown-field preservation to `sessionKeyRecord` alone
    (protects only future writers, not already-shipped ones); a
    session-scoped row in `wsdostate` (forces a store open at mint time for
    every render, and collides with the `ws.local` key space).
- **Read exposure: always attach, no opt-in flag.** `ws/git.log` and
  `ws/rationale.query` attach a compact additive `provenance` object to each
  commit whose `commit_sha` has a `commit_provenance` row, and omit it when no
  row exists. Rows are fetched with one batched `WHERE commit_sha IN (...)`
  query per request on the already-held `wsdostate.Store` handle. Strictly T0
  additive. Rejected: an opt-in `include_provenance?: boolean` argument (the
  batched lookup on a held handle is cheap, and an always-present additive
  field is simpler for callers).
- **`provenance` response object.** Shared by `ws/git.log`,
  `ws/rationale.query`, and the drawer payload; every field is a string and
  omitted when empty: `harness`, `model`, `provider`, `effort`, `tier`,
  `playbook`, `wt`, `reply_id`, `branch`, `kind` (`commit` | `merge`),
  `created_at` (UTC RFC3339). The source is always the local SQLite row;
  `WS-Agent:` trailers are not parsed back. `reply_id` is a local routable
  handle, not a capability (`wsmailbox/replyid.go:26-27`); it is fine in
  local MCP and dashboard output but stays out of the Git trailer.
- **Read paths never create or migrate `do-state.db`.** Enrichment
  follows the existing read bridge (`mcp/do_state.go:51-53,104-126`): use
  the registry's `Existing` store when held; otherwise, only if
  `do-state.db` exists on disk, `wsdostate.OpenReadOnly`; never
  `GetOrOpen`. No file, or a store whose `commit_provenance` table is
  absent (`no such table`, a database written only by an older binary and
  opened read-only without `migrate`), yields an empty result with no
  error.
- **`(2929)=a`** This work is an independent ticket, separate from the
  `code-review-performance` playbook change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

Implementation conventions that apply (read before editing):

- `ai-docs/manuals/shipped-surface-boundary.md` — the trailer text, new tool
  arguments/fields, and settings descriptions ship downstream; no
  repo-specific wording in shipped strings.
- `ai-docs/manuals/release-compatibility.md` — tier assessment below
  (`:60-66,76`).
- `ai-docs/manuals/performance.md` — Type 4 structured history; memory-first,
  held handles, I/O-free interactive paths (`:20-38,90,97-100`).
- `ai-docs/manuals/testing.md` — event-driven synchronization, bounded waits,
  no new timer debt in Go tests.
- `ai-docs/manuals/config-settings-ui.md` — the settings catalog, adapter
  declarations, and all 11 `wsi18n` locale tables change together.
- `ai-docs/manuals/ws-mcp.md` — MCP tool surface changes (`ws/git.log`,
  `ws/rationale.query` additive fields) and verification steps.
- `ai-docs/manuals/dashboard-style.md` — Git drawer provenance badge uses the
  canonical tonal tokens and chip patterns.
- `ai-docs/manuals/frontend-typescript.md` — any dashboard frontend change is
  authored in TypeScript under `agents-plugin-tool/frontend`.

Compatibility (per `release-compatibility.md`):

- SQLite `commit_provenance` table: **T0** (additive `CREATE TABLE IF NOT
  EXISTS`, no `SchemaVersion` bump; older binaries ignore it).
- `wsagent.Record.PlaybookStem` and the render-minted playbook sidecar
  marker: **T0** (source-backed reasoning in `## Decisions`).
- `git.commit_provenance` config key: **T0** (additive scalar; older binaries
  ignore an unknown key).
- `ws/git.log` / `ws/rationale.query` additive fields or optional argument:
  **T0**.
- Trailer in commit messages: **T1 display-degraded** only when an older
  binary runs `ws/rationale.query` / `ws/git.followups` over a commit written
  with `git.commit_provenance=commit|all` (the older `collectSections` may
  surface the `WS-Agent:` line as a loose paragraph). Acceptable for a patch
  release; no data loss.

Performance:

- Exactly one single-row `INSERT OR REPLACE` per `ws/git.commit` /
  `ws/git.merge`, with no table scan. The handle comes from
  `DoStateStores.GetOrOpen` (`wsdostate/registry.go:33-57`), which opens the
  project's store lazily on its first use in the process (that first open
  also runs `migrate`, creating the table) and returns the held handle on
  every later call. So the first provenance write in a process for a project
  where nothing else has touched `do-state.db` pays one open; every later
  commit reuses the held handle with no open, stat, or lock file. Both the
  first open and the write are bounded as stated in `## Decisions`.
- Provenance sources are in memory when hosted: `s.lookupAgentRecord(key)`
  (`agents-plugin-tool/internal/mcp/meta_client.go:151`) returns the
  `wsagent.Record`; out of daemon it falls back to `/meta/agent-record`.
- The `wt` hash is computed once per root and memoized; never shell out per
  call.
- Read enrichment (`ws/git.log`, rationale, drawer) is a single indexed
  `WHERE commit_sha IN (...)` batch lookup per request, never one query per
  OID, and never creates `do-state.db` (see `## Decisions`).

Out of scope:

- Backfilling provenance for commits created before this ticket or outside
  `ws/git.commit` / `ws/git.merge` (plain `git commit`, rebases, cherry-picks).
- Syncing the SQLite mapping across machines or clones.
- Adding, removing, or validating `Co-Authored-By:` trailers.

## Prior Art

- Per-project SQLite store: `agents-plugin-tool/internal/wsdostate/store.go`
  (`SchemaVersion = 1` at `:25`; `PRAGMA busy_timeout=5000` at `:118`; WAL at
  `:129`; `checkSchemaVersion` and `CREATE TABLE IF NOT EXISTS meta` at
  `:298-311`), retry helper in `internal/wsdostate/retry.go`; server wiring in
  `internal/mcp/server.go:34-36` and `internal/mcp/do_state.go`.
- Additive table without version bump: `internal/wsmeta/werk_efforts.go:16-24`.
- Commit path: `ws/git.commit` handler in
  `internal/mcp/server_dispatch_git_worktree.go` → `wsgit.Client.Commit`
  (`internal/wsgit/git_commit.go`), which already runs `git rev-parse HEAD`
  (`:188`) and returns `CommitResult.Hash` (`:48,192`); message built by
  `wsgit.CommitMessage` (`:287`).
- Merge path: `internal/mcp/git_merge.go` uses `wsgit.CommitMessage(message)`
  for both the `--no-ff` merge (`:435`) and the `commit-tree` linear path
  (`:438`), and returns `implMergeResult.Commit`.
- Caller metadata: `wsagent.Record` (`internal/wsagent/record.go`: `ReplyID`
  `:38`, `Backend` `:45`, `Effort` `:52`, `PlaybookCredential` `:55`, `Tier`
  `:228`); `sessionKeyRecord` in `internal/mcp/session_auth.go:59`; closed
  record cache in `internal/wsagent/runner_closed_cache.go`.
- Worktree hash: `worktreeID := shortHash(root)` in
  `internal/wsstate/paths.go:124-125`.
- Rationale extraction: `collectSections` in
  `internal/wsrationale/extract.go:28-50` reads until the next boundary
  heading or EOF; `followups.go` reuses it for `## Follow-ups` and
  `## Resolves`.
- Config key pattern: `git.merge_size_*` (`internal/wsconfig/scope.go:262-265`,
  `internal/mcp/git_merge_size.go`, `internal/mcp/config_registry_lookup.go`,
  `internal/mcp/config_tuning_catalog.go`, `config_transfer_audit_test.go`,
  `internal/wsdashboard/assets/dashboard-settings-catalog.json`, and the 11
  tables under `internal/wsi18n/tables/`).
- Dashboard Git drawer: `internal/wsdashboard/gitlog.go`.

## Prior Decisions

- c5ad8f110 (2026-12-05, commit): "Use shared WAL with a held single connection and per-Store writeMu plus pinned BEGIN IMMEDIATE transactions, rather than exclusive locking or a package-global path mutex" — bearing: constrains
- d84526776 (2026-12-06, commit): "Linear docs eligibility checks pinned per-commit paths and parents, uses merge-tree before checkout, and creates one target-parent commit; source cleanup checks the landed tree and pinned source tip." — bearing: constrains
- 399d59c3e (2026-11-21, commit): "The shared client stays in git.go; status, diff, log/merge-base, commit execution/message, commit staging, and ticket-change inference each have a cohesive file." — bearing: constrains
- 484fab034 (2026-09-16, commit): "Read-side only, no cache in v1: every source (commit bodies, ticket files) is ground truth that does not rot" — bearing: supports
- bcc267066 (2026-11-08, commit): "Rejected `-X no-renames`: it also disables file rename detection, which real merges rely on." — bearing: constrains
- c7c1de4d6 (2026-09-12, commit): "Keep main/master default-deny regardless of inferred topology; only explicit release-target acknowledgement with both inspected OIDs permits retry." — bearing: constrains
- f6255a1f3 (2026-09-11, commit): "Phase 1 adds a lead-only git.merge tool that derives the target from the local impl ref, validates optional assertions, and preserves merge records through the shared commit-message builder." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/{wsdostate,mcp,wsgit,wsrationale,wsagent,wsconfig,wsdashboard,wsi18n}/, agents-plugin-tool/frontend/, .ws-workflow/config.json |
| scope.surface | cross-module | additive git.log/rationale.query result fields, Git drawer payload, config and stored agent/session records |
| scope.new_public_symbol | yes | proposed wsdostate.Store.LookupCommitProvenance and wsagent.Record.PlaybookStem |
| scope.new_type_contract | yes | commit_provenance schema, provenance response object and trailer field contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdostate/store_test.go, internal/mcp/rationale_query_test.go, internal/wsgit/git_commit_test.go, internal/wsdashboard/gitlog_test.go |
| complexity.reuse_points | confirmed | read DoStateStores.GetOrOpen, withSQLiteRetry, lookupAgentRecord, CommitMessage, collectSections and GitLogCommit |
| complexity.side_effect_risk | high | every commit/merge gains persistent SQLite writes and optional irreversible Git message metadata |
| risk.correctness | high | provenance must bind to the correct caller, clone and resulting SHA across both merge paths |
| risk.fit | moderate | shared store lifecycle, settings catalog and TypeScript drawer must agree with MCP enrichment |
| risk.test | high | lazy opens, failure injection, old-schema preservation and trailer parsing require distinct regression coverage |
| risk.security_or_contract | high | stored reply IDs and optional public metadata need caller isolation and cross-version field preservation |

## Phases

### Phase 1: Provenance capture and always-on `commit_provenance` SQLite table

Goal: every successful `ws/git.commit` and `ws/git.merge` records one
provenance row locally, regardless of any config.

- **Metadata enrichment.**
  - Persist `PlaybookStem` on `wsagent.Record` at spawn time
    (`agent.spawn_playbook` and the `runner_create` path), and as a
    sidecar marker file in the key directory for keys minted by
    `playbook.render` outside `agent.spawn_playbook` (see `## Decisions`;
    not a `sessionKeyRecord` field; sub-lead renders reuse the existing
    `sublead.json`). The provenance helper resolves the record's value,
    then `playbook.json`, then `sublead.json`, each memoized.
  - Expose the 8-char `wt` hash (the `worktreeID` computed by
    `wsstate` for the caller's root) through a per-root memoized accessor; no
    shell-out per call.
- **Provenance assembly** in `internal/mcp`: a single helper resolves the
  caller's record via `s.lookupAgentRecord(key)` and returns a provenance
  value (harness=`Backend`, model, provider, effort, tier, playbook, `wt`,
  `reply_id`, branch). Missing fields stay empty; lookup failure yields a
  partial row, never an error to the caller.
- **Store.** Add a `commit_provenance` table to `wsdostate` via
  `CREATE TABLE IF NOT EXISTS` (no `SchemaVersion` bump), keyed by
  `commit_sha` (primary key), with columns for the fields above plus `kind`
  (`commit` | `merge`) and `created_at` (UTC RFC3339). Write with a
  dedicated single-attempt `INSERT OR REPLACE` method on a pinned
  connection with a temporarily short `busy_timeout`, obtained through a
  bounded open path, not through `Store.write` / `withSQLiteRetry` (see
  `## Decisions`). Add a batch read `LookupCommitProvenance(shas []string)` for Phase 3.
- **Hooks.** After `wsgit.Client.Commit` returns a hash in the `ws/git.commit`
  handler, and after `ws/git.merge` produces its merge commit, record the row
  (`kind` accordingly), after the Git operation has succeeded. The write is
  bounded best-effort: errors log one warning and do not alter the tool
  result. A `ws/git.merge` conflict result records nothing; its later
  finalization through `ws/git.commit` records `kind: "commit"`.

Deferred: trailer emission (Phase 2); any read surface (Phase 3).

### Result (196f90600c) - 2026-12-10

- Landed `f104ed602f..196f90600c`: dependency-free `internal/wsprovenance`
  (`Commit` value, `KindCommit`/`KindMerge`, `Trailer()` renderer used by
  Phase 2); `wsdostate` additive `commit_provenance` table (no
  `SchemaVersion` bump), single-attempt `RecordCommitProvenance` on a pinned
  connection with `CommitProvenanceBusyTimeout` (100 ms) restored to 5000 ms
  in a deferred Background-context exec, `GetOrOpenBounded`, batched
  `LookupCommitProvenance`, and the non-creating `ReadCommitProvenance`;
  `wsstate.WorktreeHash` (memoized `wt`); `playbook.json` sidecar marker for
  non-sub-lead render mints with memoized `playbookMarkerOf` and
  `callerPlaybookStem` (record > `playbook.json` > `sublead.json`);
  `AgentRecordSnapshot.Provider` and `recordFromSnapshot` copying
  `Provider`/`Playbook`/`Role`; `assembleCommitProvenance` /
  `recordCommitProvenance` (300 ms deadline, one warning via diag + debug
  event, result untouched) hooked into `ws/git.commit` (kind `commit`,
  branch = verified `expected_branch`) and `ws/git.merge` (kind `merge`,
  branch = target, both `--no-ff` and `linear_docs`; conflict records nothing).
- Decisions: reused the existing `wsagent.Record.Playbook` (bare stem, T0,
  set by both `agent.spawn_playbook` and `agent.spawn`) instead of adding
  `PlaybookStem`; the ticket's resolution order applies with that field
  first. Skipped a `key.json` harness fallback (would add per-commit file
  I/O). Review fix `196f90600c`: the do-state registry mutex now covers only
  map operations with per-project in-flight open coordination, so a slow
  ordinary cold open can no longer stall the bounded provenance path or other
  projects.
- Verification (Home Mac, local; w5090 unreachable; `WS_*`/`WERKSCHAFT_*`
  stripped): `go vet` over wsdostate/wsprovenance/wsstate/mcp/wsagent/
  wsdashboard pass; `go test -count=1` wsdostate, wsprovenance, wsstate pass;
  `go test -count=1 -run 'Provenance|PlaybookMarker|Sublead|PolicyParent|PlaybookRender|GitCommit|GitMerge|ImplMerge|AgentRecord|DoState'`
  mcp/wsagent/wsdashboard pass; `go test -race -count=1 ./internal/wsdostate/`
  and `-race -run Provenance ./internal/mcp/` pass (leaf runs). Warnings: 0.
  Review (lite + performance): one Important (registry mutex) fixed.

### Phase 2: `git.commit_provenance` config, `WS-Agent:` trailer, and trailer-aware rationale parsing

Depends on Phase 1 (provenance assembly helper).

- **Config key** `git.commit_provenance` (`off` | `commit` | `all`, default
  `off`, project and global scope), following the `git.merge_size_*` pattern
  across `wsconfig/scope.go`, the registry lookup, tuning catalog,
  `config_transfer_audit_test.go`, `dashboard-settings-catalog.json`, and all
  11 `wsi18n` locale tables. Set `"git.commit_provenance": "commit"` in this
  repo's `.ws-workflow/config.json` `overrides`.
- **Trailer emitter.** `internal/mcp` renders the `WS-Agent:` line from the
  Phase 1 provenance (fixed key order, unavailable fields omitted, no
  `reply` ID) and passes it into `wsgit.CommitMessage` as an additional
  trailer, appended in a final trailer block separated by a blank line from
  the body sections. Emission rule: `commit` → `ws/git.commit` only; `all` →
  `ws/git.commit` and `ws/git.merge` (both the `--no-ff` and `commit-tree`
  paths); `off` → none. When no provenance field is available, emit nothing.
- **Trailer boundary fix (commit bodies only).** Add a helper that removes a
  trailing Git trailer block from a commit body: a blank line followed by
  one or more `Token: value` trailer lines (Git trailer token grammar)
  running to EOF. Call it at the top of `commitRecords` and
  `commitFollowups`, before `extractStems` and `collectSections`. Leave
  `collectSections` and the ticket-body path (`tickets.go`) unchanged.

Deferred: read/query surfaces (Phase 3).

### Result (3e40de6ecf) - 2026-12-10

- Landed `db4e461814..3e40de6ecf`: config key `git.commit_provenance`
  (`off` | `commit` | `all`, builtin default `off`, project and global
  scope, workflow/portable) across `wsconfig`, the registry lookup, tuning
  catalog, transfer portability and audit test, settings catalog, and all 11
  `wsi18n` tables, plus `commitProvenanceMode` (invalid or unresolvable ->
  `off`, never fails a commit); this repository's `.ws-workflow/config.json`
  overrides it to `commit`. `wsgit.CommitOptions.Trailers` renders
  caller-supplied trailer lines as one final paragraph after all sections
  (byte-identical message without trailers; `git interpret-trailers --parse`
  recognizes the line). `ws/git.commit` stamps `WS-Agent:` under `commit`
  and `all`; `ws/git.merge` stamps under `all` on both the `--no-ff` and
  `linear_docs` paths; SQLite rows are recorded in every mode.
  `wsrationale` strips a trailing trailer paragraph from commit bodies only
  (`commitRecords`, `commitFollowups`); `collectSections` and ticket parsing
  are unchanged.
- Decisions: the strip requires every line of the final paragraph to be a
  trailer or continuation (prose or list content is never cut); review fix
  `3e40de6ecf` adopts Git's separator grammar (`Key:value`, tab, whitespace
  before `:`) and deliberately keeps a final bare-URL paragraph (`token:`
  followed by `//`) as rationale.
- Verification (Home Mac, local; w5090 unreachable; `WS_*`/`WERKSCHAFT_*`
  stripped): `go vet` wsgit/wsrationale/wsconfig/wsconfigservice/wsi18n/mcp/
  wsdashboard pass; `go test -count=1` wsgit, wsrationale, wsconfig,
  wsconfigservice, wsi18n, wsprovenance pass; `go test -count=1 -run
  'Provenance|GitCommit|GitMerge|ImplMerge|Rationale|Followups|Config|Catalog|Settings|Transfer|Tuning'`
  mcp (120 s) and wsdashboard pass; `go test -race -count=1 -run Provenance
  ./internal/mcp/` pass (leaf run). Warnings: 0. Review (lite +
  performance): performance clean; one Important (trailer separator
  grammar) fixed.

### Phase 3: Provenance read enrichment (`ws/git.log`, `ws/rationale.query`, dashboard Git drawer)

Depends on Phase 1 (batch lookup).

- `ws/git.log`: add an additive `provenance` object per commit when a
  SQLite row exists, merged in `internal/mcp` (`wsgit` stays SQLite-free);
  omitted when no row exists, with no opt-in argument (see `## Decisions`).
- `ws/rationale.query`: attach the same additive `provenance` object per
  commit record, merged in `internal/mcp` (`wsrationale` stays SQLite-free).
- Dashboard Git drawer (`internal/wsdashboard/gitlog.go`): show a compact
  harness/model badge on a commit row when a provenance row exists for its
  OID, styled per `dashboard-style.md`; one batch lookup per drawer load.

### Result (fa894a221d) - 2026-12-10

- Landed `7fb1daab5d..fa894a221d`: `wsgit.Commit` and `wsrationale.Record`
  (and the rationale JSON record) carry an additive `provenance` object,
  filled only in `internal/mcp` by one batch `ReadCommitProvenance` per
  `ws/git.log` / `ws/rationale.query` request (`wsgit` and `wsrationale`
  stay SQLite-free); the generated tool catalog keeps its `@returnsGo`
  bindings (census 62/27 unchanged). The dashboard Git drawer adds
  `GitLogCommit.Provenance`, an injected `DaemonOptions.CommitProvenance`
  lookup (wired in `cmd/ws-mcp/dashboard.go` to the daemon's `doStates` +
  `wsstate.CloneProjectDir`), one batch lookup per cached drawer page, and a
  borderless tonal `harness · model` chip (`glProv`, `.gl-prov`) whose title
  lists tier/effort/playbook/wt/kind/branch; no new i18n strings.
- Decisions: the shared value type is renamed `wsprovenance.Provenance` to
  avoid a generated-shape collision with `wsgit.Commit`; the classic
  `dashboard-git.js` asset is edited in place (not migrated, per
  `frontend-typescript.md`). Review fix `ad3cd2f3b0` bounds every read:
  callers carry a 300 ms deadline, a cold read uses a context-aware
  single-attempt read-only open with a 100 ms busy timeout (ordinary
  `OpenReadOnly` unchanged), and a held-store read pins a `Conn` and
  restores `busy_timeout=5000`; on timeout results return unenriched. The
  existing `TestGitPageBrowser` fixture gained the lock and alert-history
  services it needed to run locally.
- Verification (Home Mac, local; w5090 unreachable; `WS_*`/`WERKSCHAFT_*`
  stripped): `go vet` wsprovenance/wsdostate/wsgit/wsrationale/mcp/
  wsdashboard/cmd/ws-mcp pass; `go build ./...` pass; read-path,
  contention, payload, and VM badge tests pass; local Playwright capture
  (`TestGitPageBrowser`, playwright 1.65.2, cached Chromium) shows the chip
  on the fixture commit in dark/light × wide/narrow and absent elsewhere.
  Final gate `go test -count=1 ./...`: 89 packages ok; `internal/mcp` and
  `internal/wsdashboard` hit the default 10 m timeout and six `cmd/ws-mcp`
  remote-lock tests failed only on `TempDir` cleanup ("directory not
  empty") under full-repo load; each package rerun alone passes
  (`internal/mcp` 950 s, `internal/wsdashboard` 742 s, `cmd/ws-mcp` 377 s).
  Local Mac `-race` (w5090 skipped): wsprovenance, wsdostate, wsstate,
  wsgit, wsrationale, wsconfig, wsconfigservice, wsi18n full packages pass;
  targeted `-race -run` on mcp (provenance/commit/merge/log/rationale/
  playbook/agent-record/do-state/return-shape), wsagent, and wsdashboard
  (`Git|Provenance|AgentRecord`) pass, with one `TestImplMergeReleaseAcknowledgement`
  failure caused by a `git rev-parse` subprocess segfault that passed on
  rerun; 0 race reports. Warnings: 0. Review (lite + performance): lite clean;
  one performance Important (unbounded read open/query) fixed.

## Verification

- **Phase 1**
  - `wsdostate` unit tests: table creation on a fresh store and on an existing
    `SchemaVersion = 1` store; `INSERT OR REPLACE` idempotence; batch lookup
    with present and missing SHAs.
  - T0 compatibility test: a store containing `commit_provenance` opens
    cleanly under the version check and the stored `meta` schema version
    remains `1`.
  - `internal/mcp` tests: `ws/git.commit` and `ws/git.merge` (`--no-ff` and
    linear paths) record exactly one row with the expected `kind`, `branch`,
    `reply_id`, and caller fields, with `git.commit_provenance` unset/`off`.
  - Best-effort test: an injected store write failure leaves the commit result
    unchanged and logs one warning.
  - Bounded-wait test: another connection holds a write lock on `do-state.db`
    (`BEGIN IMMEDIATE`); `ws/git.commit` still returns success within the
    provenance deadline plus margin, the row is absent, one warning is
    logged, and no retry occurs. Synchronize on the held lock, not on sleeps
    (`testing.md`). After the call the connection's `busy_timeout` reads
    back as 5000.
  - Bounded first-open test: on a cold registry with `do-state.db` locked by
    another connection, the first commit returns success within the bound,
    skips the row with one warning, and a later commit after the lock is
    released opens and records normally.
  - Conflict-resolution test: `ws/git.merge` returning `status: conflict`
    records no row; finalizing it through `ws/git.commit` records one row
    with `kind: "commit"`.
  - Performance test: with the project's store already held, a commit
    performs no store open (assert via the registry's open count or an
    injected opener) and exactly one insert; on a cold registry the first
    commit opens once and the second opens none.
  - `PlaybookStem` round-trip on `wsagent.Record`, including preservation by
    a decode/encode cycle that does not know the field (unknown-member
    path).
  - Render-minted marker: written before the key is handed out; survives a
    `key.json` rewrite through `mutateRecord(..., partKey, ...)`; read is
    memoized (second lookup opens no file); absent marker yields no
    `playbook` field.
  - `wt` accessor memoization (one computation per root).
- **Phase 2**
  - Trailer rendering: field order, omission of empty fields, absence of the
    reply ID, nothing emitted when no field is available.
  - Mode matrix: `off` / `commit` / `all` against `ws/git.commit` and
    `ws/git.merge`; SQLite rows are recorded in all three modes.
  - `wsrationale` tests: commit bodies ending in `WS-Agent:` and/or
    `Co-Authored-By:` trailer blocks produce no extra paragraph records, no
    follow-ups, and no `## Resolves` IDs via `ws/rationale.query` and
    `ws/git.followups`; commit bodies without trailers parse unchanged.
  - Ticket-body regression: a ticket section (e.g. a `### Result`) ending in
    a blank line plus `Key: value` lines parses completely unchanged via
    `ws/rationale.query`.
  - `config_transfer_audit_test.go` covers the new key; `wsi18n` table
    completeness checks pass for all 11 locales; settings catalog test passes.
- **Phase 3**
  - `ws/git.log` and `ws/rationale.query` tests: provenance attached with the
    field set in `## Decisions` when a row exists, absent otherwise, one
    batch lookup per request.
  - Read-path tests: no `do-state.db` on disk → no file is created and no
    provenance is attached; a read-only store without the
    `commit_provenance` table → empty result, no error; a held store is
    reused without opening.
  - Dashboard drawer: Go test of the gitlog payload; Playwright capture of the
    badge per `w5090-devenv-playwright` when the frontend changes.
- **Commands** (on w5090 per the remote-build note, targeted first, broad
  once as the final gate):
  - `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -short ./internal/wsdostate/... ./internal/wsgit/... ./internal/wsrationale/... ./internal/wsagent/... ./internal/wsconfig/... ./internal/wsi18n/...'`
  - `... go test -short -run 'Git|Rationale|Followups|Config|Provenance' ./internal/mcp/... ./internal/wsdashboard/...'`
  - Final gate: `... go test ./...` once.


## Resolution (2026-12-10)

Provenance is captured into SQLite on every ws/git.commit and ws/git.merge, stamped as an optional WS-Agent: trailer, and surfaced in ws/git.log, ws/rationale.query, and the dashboard Git drawer.
