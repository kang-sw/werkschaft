---
title: "180일 세션 보존 런타임 병목 해소 및 bin/ GC 버그 수정"
related:
  - 261203-feat-harness-native-session-discard-and-slot-cleanup
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 10a1d90c278c6e95
sage-review-completeness-reviewed: 10a1d90c278c6e95
completed: 2026-12-03
---

# 180-Day Session Retention Runtime Bottlenecks & `bin/` GC Fix

## Background

Empirical inspection of `C:\Users\user\.cache\ws@kang-sw-devenv\dashboard\` (~11 GB total) showed that `dashboard/sessions/` is only 623 MB (<6% of cache; compressing it yields ~260–290 MB at high Windows/AhnLab V3 syscall cost), whereas scaling `dashboard.session_retention_days` toward 180 days hits three real runtime and disk bottlenecks:

1. **5-minute polling V3 amplification:** `Index.Refresh` already skips unchanged applied ended registrations via `endedApplied` and unchanged cold registrations via `coldApplied` (covered by `TestRefreshSkipsAnAppliedEndedRegistration`, `agents-plugin-tool/internal/wsdashboard/index_test.go#L610-L668`), while registry listing (`readRegistrationListed` re-stats every `registration.json` once per hour after `registrationListedRevalidate`, `agents-plugin-tool/internal/wsdashboard/registry_listed.go#L17,L30-L54`) and shared project-root checks remain, and any ended/retired session missing `EndedAt` or rereading still reaches `readLiveStoresClock` and unpinned ring directory-entry `Info` calls (`agents-plugin-tool/internal/wsdashboard/index.go#L281-L331,L362-L400`, `agents-plugin-tool/internal/wsdashboard/agent_sessions.go#L633-L672`, `agents-plugin-tool/internal/wslive/ring_store.go#L1114-L1138`). Under 180-day retention, thousands of retired/ended sessions would trigger O(N) hourly registration stats and potential rereads unless frozen cleanly.
2. **Expired children deleted instead of retired + unbounded `r.closed` RAM:** Runtime expiry invokes `closeConversationExpiry`, then calls `forget` → `deleteSessionRecord` (`agents-plugin-tool/internal/wsagent/agent_delivery.go#L235-L256,L757-L777`), and startup expiry (`expireBeforeServing`, `agents-plugin-tool/internal/wsagent/runner_startup.go#L396-L427`) likewise calls `deleteSessionRecord`, immediately running `os.RemoveAll(sessionDir)` and deleting the durable record & SQLite meta instead of retaining closed child history up to `dashboard.session_retention_days`. Meanwhile, full closed `Record` structs and hydrated `closedRows` kept in `r.closed` (`agents-plugin-tool/internal/wsagent/runner_park.go`, `runner_startup.go#L124,L450-L475`) stay resident in RAM without eviction.
3. **`dashboard/bin/` GC bug (2.63 GB / 65 staged `.exe` builds):** In `agents-plugin-tool/internal/wsdashboard/cache_gc.go#L320`, `keepIt := age < grace || age <= maxAge || (fresh && rank < keep) || pinned` preserves *every* build younger than `BinMaxAge` (7d), defeating `BinKeep=5` during active dev/release weeks. Additionally, a corrupt `last-running-executable.json` (`agents-plugin-tool/internal/wsdashboard/running_executable.go#L10-L13`) causes `stagedPins` (`cache_gc.go#L267-L269,L408-L415`) to fail closed and silently return 0 with no daemon log warning.

## Decisions

- **(37)=b:** Do NOT compress `dashboard/sessions/`; prioritize resolving 180-day retention runtime bottlenecks (5-min polling V3 cost, child retirement + RAM bounds) over low-ROI compression.
- **(38)=a:** Bundle 180-day retention runtime bottlenecks + `bin/` GC bug fix into this ticket, separate from the harness `Discard` ticket (`261203-feat-harness-native-session-discard-and-slot-cleanup`, per **(39)=b**).
- **(46):** Scope Phase 1 steady-state zero-per-session-I/O freeze to `endedApplied`/`coldApplied` coverage (ensuring retired/expired/`pending_deletion` sessions stamp `EndedAt`) plus extending `registrationListedRevalidate` for already-`EndedAt` registrations from `1*time.Hour` to `24*time.Hour` while session-directory listing metadata (`wsstate.SameDirMetadata`) is unchanged (eliminating hourly O(N) re-stats while keeping daily eventual visibility for foreign in-place edits per `registry_listed.go#L11-L17`); keep the single `ReadDir(sessions/)` and memoized per-unique-project-root stat (`projectProbe`, `300165e4`) as O(1) in session count N.
  - Rejected: Eliminating `ReadDir(sessions/)` or `projectProbe` from `Index.Refresh` (required for removed-dir/project-root detection), or disabling `EndedAt` revalidation forever (would hide a foreign in-place edit until daemon restart).
- **(47):** Retire expired children in both runtime `closeConversationExpiry` (`agent_delivery.go#L235-L256`, `runner_operations.go#L660-L688`) and startup `expireBeforeServing` (`runner_startup.go#L396-L427`), clearing transient undelivered queues (`Mail`, `Queued`, `Reports`, `Steered`, `PendingReports`) on retirement so retired children do not retain unclaimed mail payloads (`fddd07e4`). Bound heavy `r.closed` / `r.closedRows` RAM (full `Record` with `ResolvedDefinition`/prompts/queues and hydrated `State`) to a 24h warm window + hard LRU cap of 256 cold closed entries, skipping startup hydration of older retired records into `r.closed` and reloading full `Record` lazily from `wsmeta`/disk on explicit detail lookup or lead `reopen`; never evict parked children (`r.parked[id]` or `ClosedAt == "" && HandedOffAt == ""`, preserving `3cbd752a`), records with active live descendants, or `childrenIndex` bridge edges (`agent_delivery.go#L747`). Preserve all existing full-scan/enumeration contracts (`Runner.List`, `Runner.Children`/`agent.list`, `WSKey` lookup, `childrenIndex` rebuild, expiry tree build) with zero interactive disk I/O by retaining a compact in-memory closed-summary projection of `memoryClosedState`/`closedRecordState` (`runner_state.go#L174-L255`, plus `WSKey`/`Parent` routing fields) alongside lazy full-record reload.
  - Rejected: Unbounded full-`Record` residency in `r.closed` (scales with multi-KB prompts/definitions across 180 days), dropping evicted sessions from `Runner.List`/`agent.list`/`WSKey`/`childrenIndex` (silently breaks roster/counts/descendant walks), or evicting parked children (breaks wake-on-mail, `runner_park.go#L18-L22`).
- **(52)=a:** In `pruneStagedExecutables` (`agents-plugin-tool/internal/wsdashboard/cache_gc.go#L320`), enforce both `BinKeep=5` and `BinMaxAge=7d` on unpinned non-grace builds: `keepIt := age < cfg.grace() || (age <= maxAge && fresh && rank < keep) || pins.has(b.path, b.sum)`. Keeps at most 5 distinct unpinned builds within 7 days while preserving pinned executables (running exe, macOS stable twin, `last-running-executable.json`) and `<24h` grace builds regardless of age, keeping `CacheGCConfig.BinMaxAge` / `WS_CACHE_GC_BIN_MAX_AGE` active; supersedes `261129-feat-ws-cache-large-growth-gc`'s `|| age <= maxAge` clause.
  - Rejected: Keeping the newest 5 distinct builds regardless of age (`fresh && rank < keep` without `age <= maxAge`) — would dead-code `WS_CACHE_GC_BIN_MAX_AGE` and leave stale unpinned builds after quiet weeks.
- **(53)=a:** Omit `BinMaxBytes` from Phase 3; enforcing `BinKeep=5` already bounds steady-state unpinned builds to ~5 × ~80 MB (~400 MB) without adding a redundant `CacheGCConfig` field or `WS_CACHE_GC_BIN_MAX_BYTES` env override.
  - Rejected: Adding an optional `BinMaxBytes` ceiling / `WS_CACHE_GC_BIN_MAX_BYTES` knob — redundant scope once `BinKeep=5` is enforced.
- **Compatibility tier: T0.** No wire protocol, MCP schema, or on-disk format change:
  - Phase 1 changes only in-memory `Index.Refresh` / `registrationCache` revalidation (`wsdashboard/index.go#L368-L410`, `wsdashboard/registry_listed.go#L30-L54`).
  - Phase 2 writes standard `closed_at` on `Record` and `ended_at` on `registration.json`; older binaries already recognize retired children via `agentRecordEnd.retired()` (`wsdashboard/registry.go#L542-L546`) and reap them via `PruneRegistrations` / `pruneRegistrationsWith` (`wsdashboard/registry.go#L470-L514`, `wsdashboard/meta_routes.go#L326-L380`), while preserving `retainsPiHistory` and `retired-pi-history/` (T2 invariant untouched).
  - Phase 3 only removes excess unpinned non-grace builds in `dashboard/bin/` (`wsdashboard/cache_gc.go#L261-L358,L391-L425`), keeping the running exe, `last-running-executable.json`, and 24h grace; old and new binaries ignore absent older staged builds (same T0 basis as `261129-feat-ws-cache-large-growth-gc`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Windows AhnLab V3 discipline (`performance.md`): interactive paths and periodic polls must avoid O(N) file stats on inactive/ended sessions; measure file-op reduction with `wsstate.FileIOCounters` deltas in unit tests; `CountFileIO` instruments operations and does not read counters, and directory-entry `Info` calls are not counted automatically (`agents-plugin-tool/internal/wsstate/file_io_counts.go#L13-L51`).
- Keep `wsagent` child expiration and lead `reopen` compatible with `261203-feat-harness-native-session-discard-and-slot-cleanup` (which hooks native transcript `Discard` at close/expiry and checks `NativeDiscardedAt` on `reopen` after lazy reload) (pending `261203-feat-harness-native-session-discard-and-slot-cleanup`).
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

## Prior Decisions

- 8ed7f188 (2026-12-03, commit): "Owner confirmed (37)=b, (38)=a, and (39)=b: skip sessions/ compression, split into two ready/ tickets" — bearing: supports
- 300165e4 (2026-11-29, commit): "Index.Refresh memoizes project-root existence per sweep via projectProbe (at most one sweep stale)." — bearing: constrains
- 76c3fbec (2026-11-29, commit): "added synchronous lane-scoped Index.RefreshSession(replyID) for approveHireLocked (avoiding registry ReadDir and external session sweeps on hire)" — bearing: constrains
- 261129-feat-ws-cache-large-growth-gc (2026-11-29, Result): "retainsPiHistory, !record.retired() and retired-pi-history/ untouched (T2 invariant, test-covered)." — bearing: constrains
- 261129-feat-ws-cache-large-growth-gc (2026-11-29, Decisions): "Beyond that keep the newest 5 distinct builds; older builds past 7 d go, with their sidecars" — bearing: superseded by `(52)=a`
- 3cbd752a (2026-11-27, commit): "Parked child = in r.closed with r.parked[id]=true and empty ClosedAt" — bearing: constrains
- 261116-feat-ws-daemon-hub-first-polling (2026-11-16, commit): "Reuse the mailbox hub, not a parallel bus or persistent ledger." — bearing: constrains
- 261110-bug-ws-dashboard-daemon-lock-scope (2026-11-10, commit): "A lane's mutex covers the registration read, ReadSession, apply, and OnChange." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/index.go, registry_listed.go, agent_sessions.go, cache_gc.go; agents-plugin-tool/internal/wsagent/agent_delivery.go, runner_startup.go, runner_operations.go, handoff.go, children.go, harness_switch.go, exec_lifecycle.go, durable_close.go, runner_create.go |
| scope.surface | cross-module | wsagent retirement and closed-record lookup interact with wsdashboard pruning and wsmeta persistence. |
| scope.new_public_symbol | no | No phase adds an exported symbol (`BinMaxBytes` omitted per `(53)=a`). |
| scope.new_type_contract | no | `BinMaxBytes` omitted per `(53)=a`; compact closed-summary index and lazy closed-record loading are internal to `wsagent.Runner`. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/cache_gc_test.go, index_test.go; existing wsagent test package. |
| complexity.reuse_points | confirmed | Read Index.Refresh endedApplied/coldApplied, readRegistrationListed, stagedPins, pruneRegistrationsWith, loadClosed and hydrateClosedRows. |
| complexity.side_effect_risk | high | Expiry and GC delete durable records and executable files; r.closed also holds parked sessions and feeds enumeration consumers. |
| risk.correctness | high | Freeze invalidation, retention eligibility, startup expiry, childrenIndex bridge edges, and lazy loading must preserve session history, roster/list contracts, and liveness. |
| risk.fit | moderate | Existing freeze guards and separate harness Discard lifecycle constrain implementation scope. |
| risk.test | high | Counters exclude directory-entry Info and cannot establish Windows V3 syscall cost; clock, enumeration-after-eviction, and lifecycle regressions need coverage. |
| risk.security_or_contract | high | Deletion must preserve pins, fail-closed uncertainty, parked sessions, closed-child Send/reopen refusal, and Pi history recovery invariants. |

## Phases

### Phase 1: Freeze Retired & Ended Sessions Out of Periodic `readLiveStoresClock` Polls

**Goal:** Eliminate recurring 5-minute disk stats (`readLiveStoresClock`, `RingFingerprint`, `inbox/` reads) and hourly `registration.json` re-stats for ended / closed / `pending_deletion` sessions.

**Changes:**
- Trace the existing `endedApplied` / `coldApplied` guards in `Index.Refresh` (`agents-plugin-tool/internal/wsdashboard/index.go#L281-L400`) and `ReadSessionSweep` / `readLiveStoresClock` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go#L317-L323,L633-L672`) to ensure every closed, expired, or `pending_deletion` session carries `EndedAt` and returns its frozen cached `SessionData` on subsequent 5-minute backstop polls with zero per-session `ReadSession` / `readLiveStoresClock` / `RingFingerprint` / `inbox` calls (unless explicitly invalidated by a nudge, reopen, or registration change).
- Update `readRegistrationListed` (`agents-plugin-tool/internal/wsdashboard/registry_listed.go#L17,L30-L54`) so already-`EndedAt` cached registrations use a `24*time.Hour` revalidation interval (instead of `1*time.Hour`) while their session-directory listing metadata (`wsstate.SameDirMetadata`) is unchanged — avoiding hourly O(N) re-stats while preserving daily eventual visibility for foreign in-place edits (and immediate invalidation on atomic-rename reopen/resume). Keep the single `ReadDir(sessions/)` and memoized per-unique-project-root stat (`projectProbe`, `300165e4`).
- Add a `wsstate.FileIOCounters` delta regression test (`agents-plugin-tool/internal/wsstate/file_io_counts.go#L38-L51`) proving steady-state poll file ops for N ended sessions is O(1) (0 per-session stats after initial freeze, including past the 1-hour active revalidation threshold and within the 24-hour ended revalidation window).

**Verification:**
- Targeted `go test ./internal/wsdashboard/...` on w5090 with file-I/O assertions.

### Result (10a19c7) - 2026-12-03

- Added value equality helpers (`Registration.equal`, `Session.equal`) in `agents-plugin-tool/internal/wsdashboard/registry.go` and `index.go` so `HostExitCode`/`HostExitSignal` pointer clones no longer defeat `endedApplied`, `coldApplied`, or `applyRead` no-op detection on ended/stopped hosted sessions.
- Added `Index.withClosedAt` (called outside `x.mu` to preserve lock order) in `endedApplied` and `coldApplied` so runner-closed sessions with stale disk `EndedAt == ""` freeze after initial apply and still re-read immediately on reopen.
- Extended `readRegistrationListed` (`agents-plugin-tool/internal/wsdashboard/registry_listed.go`) to use a 24-hour revalidation interval (`registrationListedEndedRevalidate`) for cached registrations with `EndedAt != ""` while keeping 1-hour revalidation for active registrations and immediate invalidation on atomic-rename edits or `Nudge`.
- Added `agents-plugin-tool/internal/wsdashboard/index_retention_test.go` covering ended/runner-closed/`pending_deletion` freeze, 1h vs 24h revalidation boundaries, atomic reopen invalidation, and `wsstate.FileIOCounters` O(1) sweep invariance across N=5 and N=30 ended sessions (exactly 2 counted ops: 1 `read_dir` on `sessions/` + 1 `stat` on project root).
- Verified locally with `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdashboard -run 'TestRefresh|TestReadRegistrations|TestIndex|TestTransientRead|TestEnded|TestSessionLifecycle|...'` (PASS) and `go test -short -count=1 ./internal/wstestutil` (PASS).

### Phase 2: Retire Expired Children for Retention & Bound `r.closed` Memory

**Goal:** Preserve expired child history up to `dashboard.session_retention_days` (supporting 180-day retention) without leaking full `Record` / `closedRows` RAM over months or regressing any closed-record enumeration consumer.

**Changes:**
- Update runtime expiry (`closeConversationExpiry` at `agents-plugin-tool/internal/wsagent/runner_operations.go#L660-L688` and its caller at `agents-plugin-tool/internal/wsagent/agent_delivery.go#L235-L256`) AND startup expiry (`expireBeforeServing` at `agents-plugin-tool/internal/wsagent/runner_startup.go#L396-L427`) to retire expired children (stamp `ClosedAt` and registration `EndedAt`, clear transient undelivered queues `Mail`/`Queued`/`Reports`/`Steered`/`PendingReports` so stale mail does not persist for 180d per `fddd07e4`, close process/ring handle, leave session dir + SQLite `wsmeta` row intact for `dashboard.session_retention_days` pruning) rather than immediately invoking `forget` → `deleteSessionRecord` (`os.RemoveAll`). Confirm retired children still refuse `Send` and `reopen` (`agents-plugin-tool/internal/wsagent/handoff.go#L296-L302`).
- Bound heavy `r.closed` and `r.closedRows` residency (`agents-plugin-tool/internal/wsagent/runner_park.go`, `runner_startup.go#L124,L450-L475`):
  - Keep parked children (`r.parked[id]` or `ClosedAt == "" && HandedOffAt == ""`), records with active live descendants, and recent closed/handed-off records (24h warm window + hard LRU cap of 256 cold closed entries) in `r.closed` / `r.closedRows`; skip startup hydration of older retired records into `r.closed` / `r.closedRows`.
  - Maintain a compact in-memory closed-summary projection for evicted closed records storing the closed `State` fields needed by `memoryClosedState` / `closedRecordState` (`agents-plugin-tool/internal/wsagent/runner_state.go#L174-L255` — including `ReplyID`, `Parent`, `WSKey`, `Lead`, `Backend`, `CompanionRole`, `Label`, `CreatedAt`, `ClosedAt`, `HandedOffAt`, `Root`, `Cwd`, lifecycle/plugin/dashboard-control fields, `PluginWarning`, `admitWorkerRecord` error, and snapshot-derived `Observed`/`ContextTokens`/`ContextWindow`/`Observations`) plus `childrenIndex` edges, while evicting heavy `Record` payloads (`ResolvedDefinition`, system prompts, mail/report/queued arrays); **never** drop `childrenIndex` edges on eviction (`agent_delivery.go#L747` traverses closed bridge nodes to check live descendants).
  - Audit and update every `r.closed` scan/enumeration consumer so evicted records preserve existing behavior with zero interactive disk I/O: `Runner.List` (`runner_operations.go#L44-L56`, feeding `GET /agents` at `http.go#L213-L217` and `mcp/pi_tools.go#L63`), `Runner.Children` / `agent.list` (`children.go#L380-L400,L1046`), `WSKey` lookup (`harness_switch.go#L639`), `childrenIndex` rebuild (`exec_lifecycle.go#L317`), expiry tree build (`agent_delivery.go#L803`), `DurableSessions` (`durable_close.go#L60`), and `lastCommands` (`runner_create.go#L479`).
  - Lazily reload full `Record` from `wsmeta`/disk on single-record detail reads and in `Runner.reopen` (`handoff.go`, ensuring full `Record` is loaded before inspecting reopen fields including `NativeDiscardedAt` from the sibling discard ticket).
- Verify hourly registry pruning (`agents-plugin-tool/internal/wsdashboard/meta_routes.go#L326-L380`, `registry.go#L470-L514,L542-L546`) cleanly reaps retired children once past `dashboard.session_retention_days` (and removes their summary-index entries if pruned) while keeping `retainsPiHistory` and `retired-pi-history/` untouched.

**Verification:**
- Targeted `go test ./internal/wsagent/... ./internal/wsdashboard/...` on w5090 covering runtime and startup child expiry retirement (including cleared `Mail`/`Queued` and `Send`/`reopen` refusal), parked-child preservation, `childrenIndex` closed-bridge traversal after eviction, `r.closed` LRU/warm-window eviction with preserved `Runner.List`/`agent.list`/`WSKey` results and lazy `reopen` reload, and retention-based pruning.

### Result (25d32cf) - 2026-12-03

- Implemented in `a27afc4` with `code-review-lite` follow-up fixes in `25d32cf`:
  - Updated runtime expiry (`expireChecked` / `closeOneExpiry` in `agent_delivery.go`, `runner_operations.go`, `runner_events.go`, `durable_close.go`) and startup expiry (`expireBeforeServing` / `retireExpiredAtStart` in `runner_startup.go`, `runner_closed_cache.go`) to retire expired children instead of deleting them via `forget`/`deleteSessionRecord`: stamps `ClosedAt` and registration `EndedAt`, drains all five transient queues (`Mail`, `Queued`, `Reports`, `Steered`, `PendingReports`), drops pinned ring handles without deleting ring files, preserves native `SessionID`/`AccountSlotID`/unknown JSON fields (compatible with `261203-feat-harness-native-session-discard-and-slot-cleanup`), and keeps `Send`/`Reopen` refusal intact.
  - Added bounded `r.closed` / `r.closedRows` residency (`agents-plugin-tool/internal/wsagent/runner_closed_cache.go`) with a 24-hour warm window and 256-entry cold LRU cap (`PushFront` for newly aged warm entries), keeping parked children, live-descendant bridges, and unfinished dead-holder closures pinned, skipping startup snapshot hydration of >24h retired records, and pruning evicted `r.recordBase` baselines outside `r.mu`.
  - Maintained a compact zero-I/O `r.closedIndex` summary projection with `hydrated` and `commandsLoaded` tracking across all closed-record scan/enumeration/routing consumers (`List`, `Children`, `IsLead`, `IsChild`, `SessionMeta`, `AgentRecord`, `WSKey`, `Subtree`, `DurableSessions`, `expiredAtStart`, `ReconcileClosedRegistration`, `lastCommands` with single-candidate cold-restart fallback and memoization) while lazily reloading full `Record` from `wsmeta`/durable/disk on explicit detail lookups, mutations, and `Runner.reopen`. Preserved `childrenIndex` edges across eviction and cleaned both indexes and `wsmeta` on `ForgetClosed`.
  - Added regression suites `agents-plugin-tool/internal/wsagent/closed_retention_test.go` and `agents-plugin-tool/internal/wsdashboard/registry_child_retention_test.go` confirming runtime/startup retirement, parked wake-on-mail under cache pressure, evicted closed-bridge traversal, warm/cold snapshot & slash-command preservation, lazy `Reopen` unknown-field preservation, and hourly pruning reaping retired children past retention while leaving `retainsPiHistory` and `retired-pi-history/` untouched.
- Guardrails & verification: `children.go` shrank 351 B (41,406 B -> 41,055 B), `record.go` untouched, all other changed files <40,960 B and LF-only; `go test -race -count=1 ./internal/wsagent/...` PASS (408.888s), `go test -race -count=1 ./internal/wsdashboard -run 'TestPrune|TestPollPrunes|TestRetiredPi|TestCacheGC|TestRetiredExpiredChildRetention'` PASS, `go test -short -count=1 ./internal/wstestutil` PASS, host and `GOOS=windows` `go vet` PASS.

### Phase 3: Fix `dashboard/bin/` GC Retention Rule & Fail-Closed Logging

**Goal:** Stop `dashboard/bin/` from accumulating dozens of ~80 MB staged binaries within 7 days and make fail-closed pin errors visible.

**Changes:**
- Fix `pruneStagedExecutables` (`agents-plugin-tool/internal/wsdashboard/cache_gc.go#L320`) per `(52)=a` and `(53)=a`: change the keep predicate to `keepIt := age < cfg.grace() || (age <= maxAge && fresh && rank < keep) || pins.has(b.path, b.sum)` so at most `BinKeep=5` distinct unpinned builds within `BinMaxAge=7d` are kept while pinned executables (`exe`, macOS stable twin, `last-running-executable.json`) and `<24h` grace builds remain protected regardless of age; do not add `BinMaxBytes`.
- Surface fail-closed pin failures (`stagedPins` returning `!ok` at `cache_gc.go#L267-L269,L408-L415`) with a clear daemon log line from `runCacheGC` (`cache_gc.go#L460`) so a corrupt `last-running-executable.json` (`agents-plugin-tool/internal/wsdashboard/running_executable.go#L10-L13`) never silently disables bin GC.
- Update and expand `agents-plugin-tool/internal/wsdashboard/cache_gc_test.go` to cover >`BinKeep` builds younger than `BinMaxAge`, unpinned non-grace builds older than `BinMaxAge` even when <=`BinKeep`, grace/pin protection regardless of age, and fail-closed warning logging.

**Verification:**
- Targeted `go test -race ./internal/wsdashboard/... ./internal/wsagent/...` on w5090.

### Result (5eeccc7) - 2026-12-03

- Updated `pruneStagedExecutables` in `agents-plugin-tool/internal/wsdashboard/cache_gc.go` per Decisions `(52)=a` and `(53)=a`: changed the keep predicate to `age < cfg.grace() || (age <= maxAge && fresh && rank < keep) || pins.has(b.path, b.sum)` without adding `BinMaxBytes`, bounding unpinned non-grace staged builds to at most `BinKeep=5` distinct builds within `BinMaxAge=7d` while protecting pinned binaries and `<24h` grace builds regardless of age.
- Changed `stagedPins` and `pruneStagedExecutables` to return descriptive errors on unreadable or corrupt `last-running-executable.json` while keeping exported `PruneStagedExecutables` unchanged (T0), and logged a clear warning line to `d.log` from `Daemon.runCacheGC` when staged bin pruning fails closed.
- Updated `agents-plugin-tool/internal/wsdashboard/cache_gc_test.go` for `(52)=a` and added `agents-plugin-tool/internal/wsdashboard/cache_gc_bin_test.go` covering >`BinKeep` builds younger than `BinMaxAge`, unpinned non-grace builds older than `BinMaxAge` when <=`BinKeep`, grace/pin protection regardless of age, and fail-closed warning logging in `runCacheGC`.
- Verified locally with `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdashboard -run 'TestRefresh|TestReadRegistrations|TestIndex|TestTransientRead|TestEnded|TestSessionLifecycle|TestCacheGC|TestPruneStaged|TestStagedBuild|TestPruneRollback|TestRunCacheGC|TestDaemonRunCacheGC|TestStartDaemonRunsBackgroundCacheGC|TestPruneRegistrations|TestPollPrunes|TestRetiredPi|TestRetiredExpiredChildRetention'` (PASS) and `go test -short -count=1 ./internal/wstestutil` (PASS).


## Resolution (2026-12-03)

Completed Phases 1–3 on `impl/develop/dice-spilt-hardy` (`10a19c7`, `a27afc4`, `5eeccc7`, and `code-review-lite` follow-up `25d32cf`), resolving 180-day session retention polling and memory bottlenecks and enforcing staged `dashboard/bin/` count+age GC with fail-closed logging under T0 compatibility. Verified locally with `go test -race` on `internal/wsagent/...` and all affected `internal/wsdashboard` suites, `go test -short ./internal/wstestutil`, and host + Windows `go vet`.
