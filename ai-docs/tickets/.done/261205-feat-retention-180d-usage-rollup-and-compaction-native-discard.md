---
title: "세션 180일 기본 보존, 장기 사용량 일별 롤업 및 컴팩션 시점 네이티브 즉시 정리"
related:
  261203-feat-session-retention-180d-bottlenecks-and-bin-gc: prior work (180-day retention runtime bottlenecks, done)
  261203-feat-harness-native-session-discard-and-slot-cleanup: prior work (nativeSessionDiscarder, guards, orphan sweep, done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a42ca7f3a72e11c5
sage-review-completeness-reviewed: a42ca7f3a72e11c5
completed: 2026-12-06
---

# 180-Day Default Session Retention, Long-Horizon Daily Usage Rollup & Compaction-Time Native Discard

## Background

Target release: v0.55.2. This ticket is the prerequisite ahead of the
`/insights` report (mockups `ai-docs/assets/mockups/261205/insights-two-layer/`),
which needs 90-day and 180-day session, token, and cost trends.

1. **Session retention default is 30 days.** `RegistryRetention = 30 * 24 * time.Hour`
   (`agents-plugin-tool/internal/wsdashboard/registry.go:61-63`) is the fallback
   for `dashboardSessionRetention` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:401-412`)
   and the manifest default (`agents-plugin-wsflow/dashboard-config-manifest.json`,
   `dashboard.session_retention_days`, `"default": 30`). The runtime bottlenecks
   that blocked 180 days were removed by `261203-feat-session-retention-180d-bottlenecks-and-bin-gc`.
   The on-disk ring stays bounded per session by `RingHistoryCap = 2000`
   (`agents-plugin-tool/internal/wslive/snapshot.go:79-84`).
2. **Usage history is short.** Harness token usage lives in 1-hour UTC buckets
   pruned at 35 days (`agents-plugin-tool/internal/wsmeta/harness_usage.go:10-18,96-124`;
   flush prune in `wsdashboard/plan_usage_token_matrix.go`, `flushTokenUsage`).
   Werk per-model usage lives in 3-hour UTC buckets pruned at 14 days
   (`agents-plugin-tool/internal/wsdashboard/plan_usage_werk.go:17-18,296-305`).
   Only `werk_model_usage` keeps lifetime totals, with no time axis
   (`agents-plugin-tool/internal/wsmeta/store.go:514-545`). Neither supports a
   90/180-day trend.
3. **Compaction leaves the replaced native transcript behind.** ws-managed
   compaction (`rotateExternalSession`, `agents-plugin-tool/internal/wsagent/compaction.go:1539`)
   retires the native process (`retireCompactionProcess`) and starts a fresh
   native session with an empty `SessionID`, but never calls
   `DiscardNativeSession` for the replaced ID. The managed-slot file then
   waits for the orphan sweep: 24-hour mtime grace (`orphanNativeSessionGrace`,
   `agents-plugin-tool/internal/wsagent/native_discard_orphans.go:13`) on the
   6-hour cache-GC cadence (`agents-plugin-tool/internal/wsdashboard/cache_gc.go#L40`; `sweepOrphanNativeArtifacts` in `agents-plugin-tool/internal/wsagent/native_discard_orphans.go#L174-L199`).
   For backends with managed-slot transcripts, replaced artifacts remain eligible
   for orphan cleanup only after their mtime grace; this is not a fresh 24-hour
   timer from compaction, and a failed census defers the sweep
   (`agents-plugin-tool/internal/wsagent/native_discard_orphans.go#L174-L199`).
4. **`/insights` spans every workspace on the machine.** The owner requires
   `/insights` to aggregate all sessions across all workspaces and projects
   (lead relay, 2026-12-05). The stores involved are daemon-global already:
   one daemon serves each OS environment's cache root
   (`agents-plugin-tool/internal/wsdashboard/endpoint.go:64-66`), and it opens
   `metadata.sqlite` (`wsmeta.Open(opts.Dir)`, `wsdashboard/daemon_start.go:87`)
   and `conv-index.sqlite` (`wsdashboard/conv_host.go:208`) under
   `<cacheRoot>/dashboard/`. `dashboard.session_retention_days` takes only its
   global value (manifest description). However, the usage tables carry no
   project attribution: the bucket keys are `(bucket_start, harness, account_key, model)` and
   `(bucket_start, provider, account_key, model)`; the lifetime Werk key omits
   `bucket_start` (`agents-plugin-tool/internal/wsmeta/store.go#L514-L545`,
   `agents-plugin-tool/internal/wsmeta/store.go#L569-L583`). Neither `wsagent.TokenUsageDelta`
   (`wsagent/backend.go:597-606`) nor `wsdashboard.WerkUsageDelta`
   (`wsdashboard/plan_usage_werk.go`) carries the session root, even though
   the producer `conv.emitTokenUsages` holds it as `c.rec.Root`
   (`wsagent/runner_events.go:403-425`).

## Decisions

- **(2474)=a (owner; relayed in the lead's task block, 2026-12-05):** A separate prerequisite v0.55.2 ticket ahead of
  `/insights`, carrying exactly three parts: (1) the 180-day default session
  retention, preserving an explicit user override and the 2,000-entry ring cap;
  (2) a compact SQLite daily usage/token rollup retained for at least
  `max(180, session_retention_days)` days, leaving the 1-hour and 3-hour tables'
  retention unchanged; (3) an immediate `DiscardNativeSession` for the replaced
  native session ID on successful compaction, reusing the managed-slot guards,
  falling back to the periodic sweeps on error, and never touching Werkschaft
  `seg-*.jsonl` rings or SQLite history.
- **(2475) Retention default scope [technical]:** Change only the code default
  (`RegistryRetention`) and the manifest `default` to 180. An explicit override
  stays authoritative: the daemon merges every prune request as
  `max(requested, d.sessionRetention())` (`agents-plugin-tool/internal/wsdashboard/meta_routes.go:236-240,247-257`),
  so its hourly prune at the override decides deletion, and an override above
  180 is never cut short by a client that sends the constant. The MCP-side
  prune callers pass the constant (`agents-plugin-tool/internal/mcp/dashboard_sessions.go#L465`,
  `agents-plugin-tool/internal/mcp/dashboard_sessions.go#L813`); git search separately
  filters registrations by the constant and does not use the daemon prune merge
  (`agents-plugin-tool/internal/mcp/git_search.go#L430-L438`). Both follow the new value without other edits.
  - Rejected: Making those MCP callers read the override. The daemon's `max()` merge
    already keeps the override authoritative. That change is outside the owner's scope.
- **(2476) Rollup shape [technical]:** Add two additive T0 tables that mirror
  their source columns plus a project dimension (2480):
  `harness_token_usage_daily` (key `day_start, harness, account_key, model,
  project_root`; the token columns, `turns`, `updated_at`) and
  `werk_model_usage_daily` (key `day_start, provider, account_key, model,
  project_root`; `requests`, the token columns, `cost_usd`, `updated_at`).
  `day_start` is the UTC midnight in epoch ms. Every source bucket (1 h, 3 h)
  divides a UTC day evenly, so each source bucket maps to exactly one day.
  - Rejected: One unified table. Harness rows have no cost or request column, so
    shared columns would carry nullable or zero values with different meanings.
  - Rejected: Local-time days. Every usage store keys by UTC (`FloorHarnessBucketStart`,
    `FloorWerkBucketStart`), and a host time-zone change would split one day across keys.
    `/insights` can still draw local-time days for the last 35 days from the 1-hour table.
- **(2477) Rollup write path [technical]:** Fold each delta into its daily
  row in the same WAL transaction as the source upsert
  (`AddHarnessTokenUsageBuckets`, `AddWerkModelUsageAndBucketDeltas`), using
  the same additive `ON CONFLICT ... DO UPDATE` form. At daemon start, a
  one-transaction reconciliation compares, for each covered day and source
  key, the source sum with the sum of that key's daily rows over all
  `project_root` values. A day is covered when it starts at or after the
  source prune cutoff, rounded up to the next UTC day. When the source sum is
  larger, the difference is added to the unattributed row (`project_root = ''`).
  Reconciliation never lowers a daily value and writes only the keys that have
  a shortfall. A `cost_usd` shortfall counts only when it is above a fixed
  tolerance of `1e-9` USD. Summing the same float values in a different
  grouping can differ by rounding, and that alone must never produce a write.
  The integer token, request, and turn columns compare exactly. The source tables have no project column, so this is the only
  attribution reconciliation can give. It backfills the existing 35-day and
  14-day history as unattributed on first upgrade. It also fills, as
  unattributed, the gap left while an older binary ran, which writes only the
  source tables, as long as the source rows still exist. Days older than
  source coverage are frozen in the daily table.
  - Rejected: A periodic job that scans the hourly table. It rescans every run and
    needs a watermark, while the in-transaction fold costs one more upsert per delta.
  - Rejected: Dual-write without startup reconciliation. It drops the existing
    35-day and 14-day history and never heals a downgrade window.
- **(2478) Rollup retention and reads [technical]:** Prune daily rows whose
  `day_start` is before the UTC day floor of `now - max(180d, effective
  session retention)`. The prune runs in the same flush transaction as the
  existing source prune. The effective retention is `Daemon.sessionRetention()`
  (`agents-plugin-tool/internal/wsdashboard/session_retention.go`), injected
  into `planUsageStore`. Per `performance.md` (type 4, Rule 1), the daily rows
  hydrate from the startup `wsmeta.Snapshot` into in-memory maps on
  `planUsageStore`, which every flush updates. Reads come from memory through
  a copy-returning accessor. `wsmeta` gains `LoadHarnessTokenUsageDaily` and
  `LoadWerkModelUsageDaily` (`since` in ms) for tests and recovery. Source
  retention stays unchanged: 35 days at 1 h and 14 days at 3 h, plus the
  lifetime `werk_model_usage`. HTTP routes and UI for the rollup belong to
  the `/insights` ticket.
- **(2480) Cross-workspace attribution [owner requirement; mechanism technical]:**
  - The owner requires `/insights` to aggregate across all workspaces (Background 4).
  - `wsagent.TokenUsageDelta` and `wsdashboard.WerkUsageDelta` (with
    `wsdashboard.HarnessTokenUsageDelta`) gain `ProjectRoot`, the producing
    session's `Record.Root`. `conv.emitTokenUsages` fills it from `c.rec.Root`.
    The werk usage path threads the session root from its loop spec into
    `werkLoop.onUsage` (the constructor receives `StartSpec` and already uses
    `spec.Root`, while the current callback omits it: `agents-plugin-tool/internal/wsagent/werk_loop.go#L194-L255`,
    `agents-plugin-tool/internal/wsagent/werk_loop.go#L432-L452`). These are additive fields on in-process structs.
  - The key stores the root after `filepath.Clean`, lower-cased on Windows,
    without symlink resolution: no file I/O on the delta path (`performance.md`
    Rule 5).
  - The source bucket tables keep their keys. Adding a project column to their
    primary key is not additive.
  - A third T0 table `usage_project_workspaces` (`project_root` PK,
    `workspace`, `updated_at`) records each root's workspace when a flush
    first sees the root. The rail's workspace identity is a repository root worktree or a plain folder
    outside any repository (`agents-plugin-tool/internal/wsdashboard/workspaces.go#L12-L19`).
  - The flush resolves it from memory only, using the initial root lookups of
    `peerWorkspace` (`agents-plugin-tool/internal/wsdashboard/session_peers.go#L149-L158`;
    that function also infers repository roots and falls back to stored plain
    folders or the project itself at `agents-plugin-tool/internal/wsdashboard/session_peers.go#L160-L193`): the parent of a registration's
    `GitCommonDir` when that ends in `.git`, else a memoized non-empty
    `railFallbacks` entry, else `peerWorkspace`'s in-memory inference from the
    rail's repository worktree entries, else empty. It never makes a git call.
  - An empty `workspace` means the project root is its own workspace. This
    is the rail's plain-folder and project fallback, which readers apply at
    read time.
  - A row stays empty and is retried on later flushes until repository
    evidence appears. A plain-folder guess is never written to the map, so a
    folder that later turns out to sit in a repository (for example, a
    registration arriving with `GitCommonDir`) is not frozen under the wrong
    workspace.
  - Settled from the populator's round-2 `decision_gaps`. Plain folders keep
    their rail identity through the empty-means-self rule.
  - Rejected: Storing the project root as the workspace whenever no
    repository evidence is found. That freezes a wrong identity for a linked
    worktree whose evidence had not loaded yet.
  - The map lets `/insights` group linked worktrees under their repository
    even after the worktree directory and its registrations are gone.
  - The daily prune deletes map rows that no daily row references, in the same
    transaction.
  - Out of scope:
    - Sessions the daemon does not host emit no usage deltas today, so they
      stay uncounted.
    - Each OS environment (a WSL distro, native Windows) has its own cache
      root and daemon (`endpoint.go:64-66`), so this ticket gives no
      aggregation across environments.
  - Rejected: Keying the daily rows by workspace only. That loses the
    worktree detail and depends on a resolution that may still be empty.
  - Rejected: Resolving the workspace with `git rev-parse` or
    `filepath.EvalSymlinks` on the delta path. That is file I/O on a
    per-turn path.
- **(2479) Compaction discard funnel [technical]:** Hook once, in
  `finishExternalSessionRotation` (`agents-plugin-tool/internal/wsagent/compaction.go:1633`).
  That function is the shared completion path for the rotations listed below
  (`agents-plugin-tool/internal/wsagent/compaction.go#L1630-L1634`;
  `agents-plugin-tool/internal/wsagent/pooled_compaction.go#L440-L460`). The direct entry
  point `rotateExternalSession` returns it (`compaction.go:1630`), and pooled
  summary completion calls it directly after the entry point has returned a
  `pendingRotation` (`agents-plugin-tool/internal/wsagent/pooled_compaction.go:440-460`).
  - Hooking it serves:
    - ws compaction and the Stage 2 native-fallback escalation
      (`compaction.go:1176,1269`);
    - the cross-harness switch (`harness_switch.go:185`);
    - the account-slot restart and switch rotations (`account_slots.go:314,478,632`);
    - the quota failover (`account_slot_failover.go:273`).
  - Capture the replaced `Backend`, `SessionID`, and `AccountSlotID` from
    `c.record()` inside the `sendStandalonePrompt` callback, immediately before
    `retireCompactionProcess` (`compaction.go:1714`). Do not use the
    `in.rec` snapshot: a pooled rotation can wait long enough for the old
    process to report its first `SessionID` after `in.rec` was taken.
  - When the callback returns nil (the rotation committed and `CompactEnd`
    was emitted), discard the captured `SessionID` with the captured backend's
    `nativeDiscarder`. Do this only when the ID is non-empty and differs from
    the record's current `SessionID`.
  - A failed or rolled-back rotation, or one that releases its input, never
    discards.
  - Settled from the populator's `decision_gaps` (the first draft hooked
    `rotateExternalSession`'s return, which misses pooled completion).
  - Guards: the existing `managedSlotsRoot() != ""` check and
    `hasOtherBackendSessionRef(rec.ReplyID, oldBackend, oldSessionID, now)`
    (`native_discard_lifecycle.go`). That check already protects live convs,
    parked records, startup holders, dead bindings, and closed leads within
    their 24-hour grace across every slot.
  - Spec: build it with `nativeDiscardSpec` over the old fields
    (`SearchAllManagedSlots: true`, so migrated copies in sibling slots go too).
  - Run off the conv loop in a goroutine tracked by `r.wg`, skipped once
    `r.closing` is set (pattern: `expireLater`, `agent_delivery.go:205-215`).
    Log failures through `logNativeDiscardWarning`.
  - On failure, the rotating record no longer references the replaced ID. The
    orphan sweep can reclaim it after its 24-hour mtime grace when no protected
    reference remains, the census is authoritative, and filesystem cleanup
    succeeds; cancellation or slot-enumeration errors can also defer cleanup
    (`agents-plugin-tool/internal/wsagent/native_discard_orphans.go#L174-L199`;
    `261203-feat-harness-native-session-discard-and-slot-cleanup` (50)).
  - Do not stamp `NativeDiscardedAt`: that marker describes the record's
    current `SessionID` at close (`261203-feat-harness-native-session-discard-and-slot-cleanup`, Phase 1).
  - Retire the five post-rotation `cleanupMigratedSlotCopy` calls at three sites in
    `account_slots.go` (restart-2b at `:327-330`, 2b fallback at `:487`,
    switch rotation at `:646-649`; `agents-plugin-tool/internal/wsagent/account_slots.go#L327-L330`,
    `agents-plugin-tool/internal/wsagent/account_slots.go#L487`,
    `agents-plugin-tool/internal/wsagent/account_slots.go#L646-L649`). The funnel subsumes them: all-slot search
    with a cross-slot reference guard. Keep the non-rotation 2a source-copy
    cleanup at `:705`, where the `SessionID` survives.
  - Rejected: A hook in each rotation caller. That duplicates guard logic and
    misses future callers.
  - Rejected: Hooking `rotateExternalSession`'s return. Pooled completion
    bypasses it.
  - Refines `261203-feat-harness-native-session-discard-and-slot-cleanup` (48)
    for rotations. (48) guarded the source-slot copy by references to the same
    `(Backend, srcSlot, SessionID)`. The funnel guards across every slot
    (`hasOtherBackendSessionRef`) and deletes in every slot. Both changes
    lean toward keeping files, and (48)'s timing (only after the rotation
    clears `SessionID`) still holds. One behavior changes: when another
    record references the same ID in a different slot, the funnel now keeps
    every copy, where the old code deleted the source copy.
  - Scope boundary: `retireAndCommitPendingSlot` (`account_slots.go:388-410`)
    and `coldRestartPendingAccountSlot` (`account_slots.go:417-460`) clear
    `SessionID` without passing through `finishExternalSessionRotation`. They
    stay outside this ticket, so their replaced transcripts still wait for the
    orphan sweep. The "account-slot rotations" above mean only the
    `rotateExternalSession` callers listed.
  - Rejected: A synchronous discard on the conv loop. The all-slot Claude/Codex
    walks would delay the restore input of the replacement session, which
    `performance.md` Rule 5 forbids.
  - Rejected: Persisting a pending-discard marker for the 6-hour closed-record
    retry. No record references the replaced ID afterwards, and the orphan
    sweep already covers it.
- **Compatibility tier: T0** (`ai-docs/manuals/release-compatibility.md`).
  - Part 1 changes only a default value. An older daemon run after a downgrade
    applies its own 30-day default to sessions without an override, which is
    that version's existing behavior. Both versions honor an explicit override.
    New clients against an old daemon and old clients against a new daemon
    both go through the daemon's `max()` merge.
  - Part 2 adds three tables with `SchemaVersion` staying 1, the same T0 basis
    as `harness_token_usage_buckets` and `werk_model_usage_buckets`
    (`wsmeta/store.go` comments). Older binaries ignore and preserve the tables.
    Startup reconciliation (2477) refills, as unattributed, the usage an older
    binary skipped while its source rows survive. The new `ProjectRoot` delta
    fields are in-process only and never cross a version boundary.
  - Part 3 changes only when managed-slot files are deleted. Records and the
    wire format are untouched, and an older daemon never references a replaced
    native ID.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Never delete or rewrite Werkschaft session data: ring `seg-*.jsonl`, the
  session directory, `registration.json`, agent records, or any `wsmeta`
  history row. Part 3 deletes only through `DiscardNativeSession` under
  `<cacheRoot>/dashboard/slots/`, by exact `SessionID`.
- Windows AhnLab V3 discipline (`performance.md`): the rollup adds no file I/O
  beyond the existing flush transaction and the one startup reconciliation
  transaction. Reads are memory-only, and an unchanged state commits nothing.
- Tests synchronize on events, never sleeps (`testing.md`). The async discard
  exposes a completion seam that tests await (for example, waiting on `r.wg`
  through `Runner.Close`, or a test hook).
- Follow the w5090 verification policy: targeted `go test` on w5090, then a
  final `-race` pass on the changed packages.

## Prior Decisions

- 7920f7af (2026-12-04, commit): "read-only wsmeta.Store.Records(ctx) fail-closed census and shared-session reference guards, T0 NativeDiscardedAt retention across reopen" — bearing: constrains
- ef458a56 (2026-12-04, commit): "Implement Leaf B of 261204-feat-pooled-compaction-self-fallback-2phase-timeout-and-default" — bearing: constrains
- b89fd2f8 (2026-12-01, commit): "Keep late account-slot authentication and consumption authoritative; the summary acquisition uses an in-memory destination-slot peek." — bearing: constrains
- e1932064 (2026-11-29, commit): "additive T0 3-hour UTC SQLite buckets (werk_model_usage_buckets, openrouter_balance_buckets) at wsmeta.SchemaVersion=1, excluded from keyedTables" — bearing: supports
- 757ca9cc (2026-11-28, commit): "persist batched, debounce-flushed per-model token/cost deltas in wsmeta SQLite." — bearing: supports
- 03f5e289 (2026-11-28, commit): "in-memory c.rec apply + full rollback on start/audit failures" — bearing: constrains
- 0c8125ad (2026-12-03, commit): "Recommended execution order: retention ticket first, then discard ticket to minimize overlap in agent_delivery.go, runner_startup.go, and handoff.go." — bearing: supports
- 20b331a0 (2026-12-05, commit): "Zero code changes: 3 text mockup files (index.html, styles.css, app.js) under ai-docs/assets/mockups/261205/insights-two-layer/." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmeta/, internal/wsdashboard/, internal/wsagent/, internal/mcp/ and agents-plugin-wsflow/dashboard-config-manifest.json |
| scope.surface | cross-module | wsmeta Snapshot and exported Store methods consumed by wsdashboard; manifest default consumed by MCP |
| scope.new_public_symbol | yes | FloorUTCDayStart, LoadHarnessTokenUsageDaily, LoadWerkModelUsageDaily, LoadUsageProjectWorkspaces and daily row/key types in wsmeta; ProjectRoot fields on wsagent.TokenUsageDelta and wsdashboard usage deltas |
| scope.new_type_contract | yes | Daily row/key types, Snapshot fields, daily-prune arguments on Store write methods, and the ProjectRoot delta field |
| scope.test_surface | existing | agents-plugin-tool/internal/wsmeta/harness_usage_test.go, werk_usage_test.go; internal/wsdashboard/session_retention_test.go; internal/wsagent/native_discard_migration_test.go; internal/mcp/dashboard_session_retention_test.go |
| complexity.reuse_points | confirmed | Read wsmeta additive upserts, Snapshot hydration, planUsageStore pending-batch restore, nativeDiscardSpec and hasOtherBackendSessionRef |
| complexity.side_effect_risk | high | Deletes native transcripts across managed slots and changes session-deletion default |
| risk.correctness | high | Daily reconciliation, retry accounting and pooled asynchronous rotation must preserve usage and active native sessions |
| risk.fit | moderate | Existing memory-first flush and discard seams fit; the discard hook sits in finishExternalSessionRotation, shared by direct and pooled completion |
| risk.test | high | UTC boundaries, downgrade reconciliation, failed flush retry, cross-slot references and shutdown scheduling require coverage |
| risk.security_or_contract | high | Exact-session deletion containment, T0 SQLite preservation and override semantics are affected |

## Phases

The three phases are independent. Each one can land and be reviewed alone.

### Phase 1: 180-Day Default Session Retention

**Changes:**
- Set `RegistryRetention = 180 * 24 * time.Hour` (`agents-plugin-tool/internal/wsdashboard/registry.go`)
  and update its doc comment.
- Set `"default": 180` for `dashboard.session_retention_days` in
  `agents-plugin-wsflow/dashboard-config-manifest.json`. Leave the
  description text unchanged: it states no number, so
  `mcp/testdata/settings-description-digests.json` and the `wsi18n` tables
  stay valid. Run the settings catalog and manifest checks that cover
  defaults (`ai-docs/manuals/config-settings-ui.md`).
- Leave `RingHistoryCap` unchanged (`wslive/snapshot.go`).
- Update tests that assert the 30-day default literally (for example
  `mcp/dashboard_session_retention_test.go` and the manifest/catalog default
  tests). Tests written relative to `RegistryRetention` need no change.

**Verification:**
- `dashboardSessionRetention` returns 180 days with no override and keeps an
  explicit `45` (and `1`) override. Invalid values (`0`, overflow) fall back
  to 180 days.
- The daemon prune merge keeps an override above 180 when a client sends the
  constant, for example a 365-day override against a 180-day request.
- Run targeted `go test ./internal/mcp/... ./internal/wsdashboard/...` and the
  settings/manifest consistency tests.

### Result (75b940d) - 2026-12-06

- Landed: `RegistryRetention = 180 * 24 * time.Hour` with an updated doc
  comment. `dashboard.session_retention_days` now defaults to `180`, with the
  description unchanged. `RingHistoryCap` and the MCP prune callers are
  unchanged. Retention tests cover the 180-day default, explicit `45` and `1`
  overrides, and the `0` and overflow fallbacks. The daemon prune test now
  keeps a 365-day override when a client sends the 180-day constant.
- Verification (local Mac): `go test ./internal/mcp ./internal/wsdashboard -run 'TestSessionRetentionSetting|TestSessionRetentionPruneAndRail'`,
  the settings/manifest tests (`TestDashboardSettingsCatalog`,
  `TestDashboardSettingsUICatalog`, `TestShippedAdapterManifestsLoad`,
  `TestShippedClaudePackageDefaults`), and
  `python3 scripts/generate-package-assets.py --check` all PASS.
  `GOOS=windows go vet` PASS.
- Integrated run at `311ea57`:
  - `go test ./internal/mcp/ -count=1 -timeout 30m -skip '^TestToolsGoldenParity$'`
    PASS (741s). The default 10-minute timeout is too short for this package
    on this Mac.
  - `TestToolsGoldenParity` (golden 162 vs current 163 tools) fails
    identically at base `c945b71`.
  - `go test ./cmd/ws-mcp/... ./internal/wsi18n/... -count=1` PASS.

### Phase 2: Daily Usage/Token Rollup Tables

**Changes:**
- `wsmeta`:
  - Add `harness_token_usage_daily`, `werk_model_usage_daily`, and
    `usage_project_workspaces` to the schema with T0 comments (`SchemaVersion`
    stays 1). Add the `FloorUTCDayStart(ms)` helper and the daily row/key types,
    which carry `ProjectRoot` per (2476) and (2480).
  - Extend `AddHarnessTokenUsageBuckets` and `AddWerkModelUsageAndBucketDeltas`
    to fold each sanitized delta into its daily row in the same transaction,
    and to take a daily prune threshold next to the existing source threshold.
    Existing call sites also include the `wsmeta` single-item wrappers and tests
    (`agents-plugin-tool/internal/wsmeta/harness_usage.go#L124-L130`,
    `agents-plugin-tool/internal/wsmeta/werk_usage.go#L196-L203`,
    `agents-plugin-tool/internal/wsmeta/harness_usage_test.go`,
    `agents-plugin-tool/internal/wsmeta/werk_usage_test.go`).
  - Add `LoadHarnessTokenUsageDaily`, `LoadWerkModelUsageDaily`, and
    `LoadUsageProjectWorkspaces`.
  - Add all three tables to `Snapshot` loading (`wsmeta/snapshot.go`).
  - Add a reconciliation write for (2477). It adds the given shortfalls to the
    unattributed rows in one transaction.
  - Upsert workspace map rows in the flush transaction, and prune map rows
    that no daily row references in the daily prune.
- Delta plumbing for (2480):
  - Add `ProjectRoot` to `wsagent.TokenUsageDelta`,
    `wsdashboard.HarnessTokenUsageDelta`, and `wsdashboard.WerkUsageDelta`.
  - Fill it in `conv.emitTokenUsages` from `c.rec.Root`, and in the werk loop
    from its session spec.
  - Carry it through the `cmd/ws-mcp/dashboard.go` adapter (the harness callback
    builds a new delta at `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L182-L201`;
    the Werk callback forwards its struct at `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L175-L179`).
  - Normalize it as (2480) describes.
- Daily write API shape: the source pending maps are keyed by source bucket,
  which has no project field (`wsdashboard/plan_usage_token_matrix.go:316-357`).
  So `wsmeta` cannot derive project-keyed daily rows from the source batch.
  - `AddHarnessTokenUsageBuckets` and `AddWerkModelUsageAndBucketDeltas` take
    a separate daily batch argument: daily rows keyed by `day_start`, the
    source key, and `project_root`. They add it additively in the same
    transaction.
  - `planUsageStore` builds that batch from its own daily pending map.
- `wsdashboard/planUsageStore`:
  - Hold in-memory daily maps hydrated from the snapshot, and a daily pending
    map keyed by `(day_start, source key, project_root)`. Fold every delta
    into both, along with the existing source pending maps.
  - Drain the daily pending map with the source batch on flush, and restore
    both on a write error.
  - Inject an effective-retention func from `Daemon.sessionRetention()`.
  - Compute the daily cutoff per (2478).
  - At store construction from meta, run the (2477) reconciliation from the
    snapshot's source buckets and write only the covered-day keys that have a
    shortfall.
  - Inject a memory-only `project_root -> workspace` resolver from the
    daemon's registration index per (2480). The flush calls it for roots
    without a resolved map row.
  - Add copy-returning daily accessors for the later `/insights` route. This
    phase adds no HTTP route.
- Restore-on-error paths fold the daily deltas back the same way the existing
  pending maps do, so a failed flush neither loses nor double-counts.

**Verification:**
- `wsmeta` tests:
  - Round-trip the daily tables, including the `SchemaVersion == 1` assertion.
  - Each delta folds into exactly one UTC day, including 1-hour and 3-hour
    buckets on each side of a UTC midnight.
  - The daily prune leaves the source tables alone, and the source prune
    leaves the daily rows alone.
  - The snapshot includes the daily rows.
- `wsdashboard` tests:
  - Reconciliation backfills an empty daily table, as unattributed rows, from
    35 days of hourly rows and 14 days of 3-hour rows.
  - Reconciliation leaves frozen days older than source coverage untouched and
    never lowers an attributed row.
  - A simulated downgrade gap (source rows without daily rows) fills as
    unattributed, and an already-consistent store commits nothing. The check
    covers werk `cost_usd` values whose float sums differ only by rounding.
  - Deltas from two sessions in different roots, including a linked worktree
    and its main worktree, land in separate `project_root` rows. Both map to
    the same workspace.
  - A root with no registration evidence maps to an empty workspace without
    any file I/O and resolves on a later flush once a registration supplies
    `GitCommonDir`.
  - The daily totals summed across project roots equal the source totals for
    covered days.
  - A 200-day retention override keeps 200 days, and the default keeps 180.
  - A failed flush retries without double counting.
- Measurement: a flush adds no file operations beyond its existing single
  transaction (`wsstate.FileIOCounters` or an equivalent counter where it
  applies), and a steady-state read performs zero I/O.
- Run targeted `go test -race ./internal/wsmeta/... ./internal/wsdashboard/...`
  on w5090.

### Result (311ea57) - 2026-12-06

- Landed in three commits:
  - `68b2049` (wsmeta): adds `harness_token_usage_daily`,
    `werk_model_usage_daily`, and `usage_project_workspaces` as T0 additive
    tables (`SchemaVersion` stays 1). Also adds `UsageDayMs`,
    `FloorUTCDayStart`, and the daily row, key, and workspace types.
    `AddHarnessTokenUsageBuckets` and `AddWerkModelUsageAndBucketDeltas` now
    take `(daily, dailyPruneBeforeMs, workspaces)`. They fold additively and
    prune daily rows in the same transaction as the source writes. They also
    delete workspace map rows that neither daily table references. Other
    additions: `ReconcileUsageDaily` (unattributed rows only),
    `Load{HarnessTokenUsageDaily,WerkModelUsageDaily,UsageProjectWorkspaces}`,
    and the three new `Snapshot` maps.
  - `25b82ad` (plumbing and store): adds `ProjectRoot` on
    `wsagent.TokenUsageDelta`, `wsdashboard.HarnessTokenUsageDelta`, and
    `wsdashboard.WerkUsageDelta`. It is filled from `c.rec.Root` and from the
    werk loop's `spec.Root`, and carried through the `cmd/ws-mcp/dashboard.go`
    adapter. The store normalizes it with `filepath.Clean`, lower-cased on
    Windows, without file I/O.
    - `planUsageStore` keeps in-memory daily and workspace maps hydrated from
      the snapshot, plus daily pending maps. A failed flush restores them by
      additive fold.
    - The daily cutoff is `FloorUTCDayStart(now - max(180d, Daemon.sessionRetention()))`.
    - Startup reconciliation covers only full days. It ceils the source cutoff
      to the next UTC day, never lowers a value, compares integers exactly,
      and counts a `cost_usd` shortfall only above `1e-9`.
    - `Daemon.usageProjectWorkspace` is a memory-only resolver:
      `GitCommonDir` parent, then a non-empty `railFallbacks` entry, then
      `peerRepositoryWorkspace`, then `''`.
    - Adds copy-returning daily accessors and no HTTP route.
  - `311ea57` (review fix): a startup reconciliation failure is now
    non-fatal. The store is returned with the error, the daemon logs
    "daily usage reconciliation deferred", and the next start retries. This
    removes a new early return that left the bound listener open.
- Verification (local Mac; no w5090 remote is configured for this worktree):
  - `go test ./internal/wsmeta/... ./internal/wsagent/... ./cmd/ws-mcp/... -count=1`
    PASS.
  - `go test ./internal/wsdashboard/... -count=1`: PASS except nine asset/UI
    tests that fail identically at base `c945b71` (checked against a
    `git archive` of the base): `TestLucideIconsAreVendoredWithTheirLicense`,
    `TestCompanionClickOnlyGesturesNeverDirected`,
    `TestCompanionPackForRendererAndPersona`,
    `TestConversationSendRearmsBottomFollow`, `TestRailHarnessIcon`,
    `TestSessionPagesCarryScriptHooks`, `TestTopicUserCloseUnderNode`,
    `TestOutboxBubbleHydratesUserCommandCard`, and
    `TestWhiteboardOnlyClientContracts`.
  - `go test -race ./internal/wsmeta/... ./internal/wsdashboard/... -run 'Usage|Werk|Token|Daily|Reconcil|Retention'`
    PASS.
  - `go vet` and `GOOS=windows go vet ./...` PASS.
- Coverage:
  - wsmeta: daily round-trip with `SchemaVersion == 1`; 1-hour and 3-hour
    folds on each side of a UTC midnight; source and daily prunes leave each
    other's tables alone; workspace map fill, no-overwrite, and prune;
    `ReconcileUsageDaily` attribution; no commit for empty or invalid
    batches.
  - wsdashboard: 35-day and 14-day backfill; frozen days and attributed rows
    untouched; downgrade-gap fill; no commit for a consistent store or for
    werk float sums that differ only by rounding; a linked worktree and its
    main worktree in separate roots that map to one workspace; late
    `GitCommonDir` resolution; daily totals equal to source totals;
    200-day and 180-day cutoffs; failed-flush retry without double counting;
    a single transaction per flush; memory-only reads.
- Decisions:
  - The daily batch is a separate argument on the existing write methods
    (per the "Daily write API shape" note).
  - Workspace rows are resolve-once: an empty row may be filled later, and a
    resolved row is never overwritten.
  - `RecordHarnessTokenUsage` also folds into the unattributed daily row.
  - Reconciliation failure is non-fatal (see `311ea57`).

### Phase 3: Compaction-Time Immediate Native Discard

**Changes:**
- In `finishExternalSessionRotation` (`agents-plugin-tool/internal/wsagent/compaction.go`):
  - Capture the replaced `Backend`, `SessionID`, and `AccountSlotID` from
    `c.record()` immediately before `retireCompactionProcess` inside the
    `sendStandalonePrompt` callback.
  - Once the callback returns nil, schedule the (2479) discard. Leave failed,
    rolled-back, and released-input rotations alone.
  - Direct and pooled completions share this path, so a pooled rotation
    discards exactly when its `finishExternalSessionRotation` call succeeds.
- Add a Runner helper (for example `discardRotatedNativeSession`) in
  `native_discard_lifecycle.go` or `native_discard.go`. It runs the guards,
  the spec, the `r.wg`/`r.closing` handling, and the logging from (2479).
  Keep harness names out of common code (`TestCommonCodeHasNoHarnessNameBranch`).
- Remove the five post-rotation `cleanupMigratedSlotCopy` calls at three sites in
  `account_slots.go` listed in (2479), and keep the 2a call. Update
  `native_discard_migration_test.go` so it awaits the async funnel and checks
  the same outcome: source and target copies of the replaced ID are removed,
  while shared-reference and failed-resume cases are kept. When another record
  references the same ID in a different slot, the test now expects every copy
  kept, per (2479)'s refinement of (48).

**Verification:**
- Unit tests with managed-slot fixtures cover these cases:
  - After a successful ws compaction, the old ID's native files are gone and
    the new session is intact.
  - The ring `seg-*.jsonl`, session dir, agent record, and `wsmeta` rows stay
    byte-identical or row-identical.
  - `NativeDiscardedAt` stays unset.
  - A failed or rolled-back rotation keeps the old files.
  - A cross-harness switch discards with the old backend.
  - An ID still referenced by another live, parked, or within-grace record is
    kept.
  - A discard error is logged and leaves the files for the orphan sweep.
  - A pooled rotation discards only after its pooled completion succeeds,
    including when the old process reported its `SessionID` after the
    rotation input was captured. An aborted or superseded pooled rotation
    keeps the files.
  - Shutdown (`r.closing`) skips scheduling without leaking goroutines.
- Run targeted `go test -race ./internal/wsagent/...` on w5090 and a
  `GOOS=windows go vet` of the changed packages.

### Result (9f757f7) - 2026-12-06

- Landed in `finishExternalSessionRotation`:
  - Inside the `sendStandalonePrompt` callback, the replaced `Backend`,
    `SessionID`, and `AccountSlotID` are captured from `c.record()`
    immediately before `retireCompactionProcess`.
  - Only when the callback returns nil and the captured ID is non-empty and
    differs from the current `SessionID`, the new Runner helper in
    `native_discard_lifecycle.go` schedules the discard:
    - It checks `r.closing` and `r.wg` like `expireLater`.
    - Off the conv loop, it guards with `managedSlotsRoot() != ""`,
      `nativeDiscarder(oldBackend)`, and `hasOtherBackendSessionRef`.
    - It discards through `nativeDiscardSpec` with all-slot search and logs
      failures through `logNativeDiscardWarning`.
    - It never stamps `NativeDiscardedAt`.
  - The five post-rotation `cleanupMigratedSlotCopy` calls at the three
    `account_slots.go` sites are removed. The 2a source-copy cleanup is kept.
- Tests (new `native_discard_compaction_test.go`, updated
  `native_discard_migration_test.go`, event-driven):
  - Direct and pooled success, including an old process that reports its
    `SessionID` late.
  - Failed, rolled-back, released, cancelled, and superseded rotations keep
    the files.
  - A cross-harness switch discards with the old backend.
  - Protected cross-slot references keep every copy, per the (2479)
    refinement of (48).
  - A discard error is logged and the files are left for the orphan sweep.
  - Shutdown skips scheduling.
  - The replacement session's files stay intact.
  - The Werkschaft ring, session dir, agent record, and wsmeta rows are
    unchanged.
- Verification (local Mac; no w5090 remote is configured):
  - `go test ./internal/wsagent/... -count=1` PASS (308s).
  - `go test -race ./internal/wsagent/... -run 'Discard|Compaction|Compact|AccountSlot|HarnessSwitch|Pooled|Failover' -count=1`
    PASS.
  - `go vet` and `GOOS=windows go vet ./internal/wsagent/... ./cmd/ws-mcp/...`
    PASS.
  - `go build ./...` PASS.
- Known unrelated failure: `TestTestwaitRatchet` reports three unused
  `wsawake` baseline entries. Those files are unchanged on this branch.


## Resolution (2026-12-06)

180-day default retention, daily usage/token rollup with cross-workspace project attribution, and compaction-time native discard landed on impl/develop/morse-jiffy-trace (75b940d..311ea57).
