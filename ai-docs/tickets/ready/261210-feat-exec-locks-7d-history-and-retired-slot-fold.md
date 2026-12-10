---
title: 실행 락 이력 7일 영속화 · 이력 비우기 제거 · 비활성 슬롯 접기 행
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: origin of exec-lock-history.db SQLite WAL store (48h / 2000 retention) and Lock Monitor timeline modal
  261209-feat-lock-monitor-trace-dump-and-lane-fallback: shares lkHostGroup slot-row layout and visible-filtered-row trace dump semantics in dashboard-locks-view.js; integration per (3331)
  261209-feat-locks-remote-declared-lanes-and-lane-visual-separation: sibling in ready/; relays remote DeclaredLanes (the remote retirement baseline) and edits the same lock_view.go slot rows and lkHostGroup; its slot_index % visibleSlots history fold is superseded by (3319) case 2 per (3328)
  261210-feat-exec-locked-adaptive-elastic-pool: sibling in ready/; its (3291) sizes an elastic lane's rows by max_slots, and its (3285) rollout folds parallel/lite into default, leaving those lanes history-only (retired case 1)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 3ace12abd7078168
sage-review-design-reviewed: 3ace12abd7078168
---

# Execution Locks 7-Day History Persistence, Clear-History Removal, and Collapsible Retired Slot Fold Row

## Background

`agents-plugin-tool/internal/wslockhistory/store.go` already persists completed execution-lock history in SQLite WAL (`<cacheRoot>/dashboard/exec-lock-history.db`, `user_version=1`) with an immutable RAM mirror (`atomic.Pointer[Snapshot]`) serving history reads without file I/O; the full endpoint can refresh the local profile file every five seconds (agents-plugin-tool/internal/wsdashboard/lock_view.go#L16-L75). Changed records each commit once, unchanged records commit nothing; startup pruning and nonempty clears also commit (agents-plugin-tool/internal/wslockhistory/store.go#L137-L155, agents-plugin-tool/internal/wslockhistory/store.go#L440-L503).

However, retention is currently capped at `48 h` and `MaxEntries = 2000` (`store.go:27-28`), and the Lock Monitor UI hardcodes `LK_HIST_MS = 48 * 3600000` (`dashboard-locks.js:24-30`), truncating older history too early.

Additionally, the destructive "Clear history" (`이력 비우기`) control executes `DELETE FROM lock_history` directly against SQLite (`store.go:483-503`), risking accidental loss of 7-day history, and retired/inactive slots exhibit three UI asymmetries:
1. Local history-only lanes are omitted by `lock_slot_layout.go:201-206` (deliberately, since 198baa79e; (3319) supersedes that omission), hiding their history bars.
2. Deleted remote profiles/lanes remain expanded as normal active rows cluttering the timeline.
3. History rendering falls back to index zero for out-of-layout indices (agents-plugin-tool/internal/wsdashboard/lock_view.go#L414-L436), but layout already expands from retained history capacity and slot indices, preserving ordinary capacity-shrink tracks as expanded rows (agents-plugin-tool/internal/wsdashboard/lock_slot_layout.go#L46-L56, agents-plugin-tool/internal/wsdashboard/lock_slot_layout.go#L198-L209). Elastic capacity is not implemented yet (pending 261210-feat-exec-locked-adaptive-elastic-pool).

## Decisions

### `(3318)` 7-day SQLite persistence and raised cap (T0 forward; T1 backward residual per (3327))

- Keep existing SQLite WAL store (`exec-lock-history.db`, `user_version=1`, `modernc.org/sqlite`, `synchronous=NORMAL`, `ON CONFLICT DO UPDATE` merge semantics with `ReleaseTiming` precedence).
- Extend `Retention` from `48 * time.Hour` to `7 * 24 * time.Hour` and raise `MaxEntries` from `2000` to `10000` (`agents-plugin-tool/internal/wslockhistory/store.go:27-28`) so hosts finishing up to about 1428 attempts/day (10000 / 7) keep the full 7-day window; above that rate the count cap still evicts earlier.
- Preserve zero-file-I/O reads via the immutable RAM snapshot; evaluate/apply lazy store open or lazy preload on first `GET /api/locks` / first `Record` if startup measurement warrants it per `performance.md` Rule 1, while measuring before/after startup duration, resident memory, and per-finish file ops via `Store.Ops()` (logical startup-load/committed-mutation counts, not file operations; agents-plugin-tool/internal/wslockhistory/store.go#L80-L83). The lazy-open criterion is fixed by (3330).
- Extend Lock Monitor timeline span constants (`LK_HIST_MS = 7 * 24 * 3600000`, `LK_MAX_SPAN = LK_HIST_MS`) and timeline presets in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:24-30` to include `48h` and `7d` spans (updating any 48h copy/i18n strings).
- **Rejected:** `(3318)` option `b` (migrating to daily rotating JSONL segments) — rejected because terminal enrichment wakes (controller `ReleaseTiming` clocks, fence-after-release, outcome-rank merge) require `attempt_id` upsert semantics that append-only JSONL cannot express without a replay/dedup layer, consistent with SQLite selection in commit `da4a6219d`, whose recorded JSONL rejection cites bounded whole-list clear and queried snapshots (`git show -s --format=%B da4a6219d`). Also rejected `(3318)` option `c` (keeping `MaxEntries = 2000`), which would roll off before 7 days on active hosts.

### `(3319)` Remove Clear History and unify retired/inactive slots into a collapsible fold row (T0 transparent)

- **Remove Clear History completely:**
  - Remove `#lk-clear-history` button and disabled logic from `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:82-86,417-418`.
  - Remove `lkClearing`, `lkClearHold`, `lkBindClear`, `lkClearHistory`, modal-close cancel hook, and stale comment from `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:19,700-715,784` (keep `WsHoldConfirm` and `js.hold.hint`, retained for fencing and shared dashboard controls respectively; js.hold.hint is used on the clear button here and in dashboard-lead-menu.js (agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js#L82-L86, agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js#L230)).
  - Remove `js.lk.clear`, `js.lk.clear.done`, and `js.lk.clear.title` from **all 11 locale tables** under `agents-plugin-tool/internal/wsi18n/tables/` so `agents-plugin-tool/internal/wsi18n/keys_test.go` unused-key sweep passes.
  - Remove `POST /api/locks/history/clear` registration (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:157`), handler branch (`agents-plugin-tool/internal/wsdashboard/lock_routes.go:106-124`), dead `Store.Clear()` method (`agents-plugin-tool/internal/wslockhistory/store.go:483-503`), and update/remove corresponding tests (`lock_history_test.go`, `lock_routes_test.go`, `store_test.go`).
- **Server-tagged `retired: true` slots + collapsible inactive slot fold row:**
  - Add additive `Retired bool` (`json:"retired,omitempty"`) on `lockSlotView` (and `Retired bool` (`json:"retired,omitempty"`) on `lockHostView` when a remote host/profile exists only in history with no configured profile and no active/queued jobs) in `agents-plugin-tool/internal/wsdashboard/lock_view.go`.
  - Cover all 3 retired-slot cases cleanly without losing or misattributing history:
    1. **Removed local/remote lanes with remaining history:** stop dropping local history-only lanes in `agents-plugin-tool/internal/wsdashboard/lock_slot_layout.go:201-206`; emit them with `retired: true`.
    2. **Slot indices above a shrunk capacity:** today the layout keeps history max-wins capacity (`lockHistoryLaneCache.reduce` and `noteLane` in `lock_slot_layout.go`), so slot rows at indices `>= current capacity` keep rendering as ordinary active rows; tag those rows `retired: true` and keep each entry's recorded `slot_index` (original lane/slot identity). Never fold or clamp such history onto a surviving active slot; the index-0 fallback in `locksView` (`lock_view.go:414-436`) remains only for entries with no usable recorded index. "Current capacity" is the retirement baseline in (3329). Capacity shrinks today through a `sys_lock_profile.json` edit; the elastic pool (not landed) sizes rows by `max_slots` per its (3291), so momentary elastic admission never retires a slot.
    3. **Deleted remote profiles:** host groups derived solely from history carry `retired: true` (all their slot rows `retired: true`).
  - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` (`lkHostGroup:627-692`) and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.css`:
    - Render active (non-retired) slot rows normally; group any `retired: true` slot rows within a host under a **default-collapsed fold row** ("비활성 슬롯 (N) · 이력 M건" / localized via new `js.lk.retired.*` keys across all 11 locale tables).
    - Render retired-only remote host groups collapsed by default with the same fold affordance.
    - Expanding the fold reveals the retired `.lk-slot-row` tracks reusing `lkHistBar`, `lkBarEvents`, tooltips, `lkSelect`/detail pane, and `lkMatch` filter dimming identically to active rows.
    - Keep visible-row semantics compatible with `261209-feat-lock-monitor-trace-dump-and-lane-fallback` per (3331) (collapsed retired rows stay collapsed unless expanded).
- **Rejected:** `(3319)` option `b` (keeping slot clamping on capacity shrink) — rejected because clamping misattributes past runs to unrelated active slots; `(3319)` option `c` (deferring fold row to a follow-up) — rejected because 7-day retention amplifies stale/removed-lane clutter immediately.

### `(3327)` Compatibility tier: T0 forward, T1 backward owner exception for the downgrade prune

- An older daemon opening the 7-day database prunes it to its own 48h/2000 window at `Open` and on each changed `Record`, and the newer daemon cannot restore those rows. Owner exception: grade this display-only history-telemetry residual T1 backward (patch-allowed) and everything else T0, following precedent row 44 of `ai-docs/manuals/release-compatibility.md` (`(2936)=a`). The older daemon keeps exactly the window it always displayed.
- Implementation discloses it: Phase 1 adds a Scenario Sheet row to `ai-docs/manuals/release-compatibility.md` with the forward/backward paths and source evidence.
- **Rejected:** writing 7-day history to a new file such as `exec-lock-history-v2.db` with a one-time v1 import - partly reverses (3318) "keep the existing store" and splits history across versions. Bumping `user_version` to 2 so older daemons refuse the store - T3 (minor release plus owner approval), and the older daemon would show no lock history at all.

### `(3328)` (3319) governs out-of-range history on remote declared lanes

- `261209-feat-locks-remote-declared-lanes-and-lane-visual-separation` keeps its declared-lane row cap (`max(declaredCapacity, maxActiveSlotIndex+1)`, or `declaredCapacity` when idle), but history whose `slot_index` is at or above that cap goes to `retired: true` rows with its recorded `slot_index`, not to its `slot_index % visibleSlots` fold. The lead revises the sibling separately; whichever ticket lands second reconciles `lock_view.go` and `lkHostGroup` to this rule.
- **Rejected:** keeping the sibling's modulo fold for declared remote lanes with retired rows only for local lanes and deleted profiles - it misattributes remote history and splits behavior by host type. Making this ticket `blocked-by` the sibling and replacing the fold here - adds a landing constraint the reconcile-on-second-landing rule makes unnecessary.

### `(3329)` Retirement baseline per host

- Local: a lane or slot index is current when the lane is in `sys_lock_profile.json` (`configuredLocalLanes`; an elastic lane counts `max_slots` per the elastic ticket's (3291)) or is live (holders or waiters), up to the larger of configured and live capacity; every other history lane or slot index is retired.
- Remote: lanes and slots retire only against the relayed `DeclaredLanes` table from `261209-feat-locks-remote-declared-lanes-and-lane-visual-separation` when present. Without it (sibling not landed, older remote worker, or after a daemon restart before the first wake), no remote lane or slot retires; only a whole host absent from `exec.lock_profiles` (`d.lockProfiles`) with no active or queued attempt retires.
- An unknown remote profile list retires no host: when `d.lockProfiles` is nil (never loaded, or `loadLockProfiles` returned early on a parse error, `lock_history.go:83-97`), no remote host is retired, matching `locksView`'s existing nil-as-no-list handling (`lock_view.go:233`); otherwise a config parse failure would fold every remote host away.
- `lockSlotView.capacity` keeps the history-expanded layout capacity (slot keys and `is-multi` rendering stay stable per ae3b8f1c9), but the lane-head capacity label (`js.lk.slot.cap`) counts only non-retired slot rows; the fold row carries the retired count.
- **Rejected:** activity-derived remote snapshot capacity as the baseline - snapshots exist only while jobs run, so an idle but still-configured lane would flap into the fold between jobs.

### `(3330)` Lazy history open criterion

- Measure `wslockhistory.Open` on the Windows security-software baseline against a synthetic 10000-entry, 7-day database (wall time and resident-memory delta). Defer open and load to the first history consumer (`GET /api/locks`, the metrics capacity read `lockHistoryLaneCapacities`, or `Record`) when that load adds 100 ms or more to daemon startup or 32 MiB or more of resident memory; otherwise keep today's eager open. Record the numbers and the outcome in the phase `### Result`. Either path keeps `Snapshot`/`Revision` free of SQLite and filesystem calls.
- Technical: a fixed threshold over an open-ended "if measurement warrants it", so the worker has a decidable rule. The 100 ms / 32 MiB figures are a judgment, not a project budget; no such budget exists in `performance.md`.

### `(3331)` Integration with the trace-dump sibling

- No `blocked-by`: this ticket and `261209-feat-lock-monitor-trace-dump-and-lane-fallback` land in either order, and the second to land reconciles `lkHostGroup` and the trace serializer. A retired slot row inside a collapsed fold, and every row of a collapsed retired-only host, is not a visible row for the dump; once its fold is expanded it is visible and goes through the same `lkMatch` filter/query exclusion as active rows (that ticket's (2664)).
- Technical: deriving "visible" from the rendered fold state over always dumping retired rows - the dump is defined as the currently visible view (that ticket's (2657)), and a collapsed fold renders no tracks.

### `(3332)` GET /api/locks hot-path measurement and pill mitigation trigger

- The pill and the modal share `GET /api/locks`, fetched on initial load and on every changed `locks` rail event even while the modal is closed (`dashboard-locks.js:6-8,652-677`); each response clones the full history snapshot (`lock_view.go:200`) and serializes every entry (`lock_view.go:404-423`), so raising `MaxEntries` to 10000 multiplies that per-event cost by up to five.
- Measure at 10000 entries on the Windows baseline: snapshot clone time, build plus JSON encode time, and response bytes for `GET /api/locks`, plus rendered history-bar DOM node count at the `7d` span. If the response exceeds 1 MiB or build plus encode exceeds 50 ms, add an additive query parameter `GET /api/locks?history=0` (T0: an absent parameter keeps today's full response) that returns active and queued state with an empty `history` list, and make the pill sync use it while the modal is closed. A history-free response never replaces the full view the modal and the trace-dump serializer read (`lk.view`, including `lk.view.history`): keep it separate, and opening the modal always fetches the full view whatever the current revision (today `ev.rev === lk.rev && lk.view` skips the fetch, `dashboard-locks.js:654`). Record the numbers and the outcome in the phase `### Result`; report the DOM count as a follow-up finding if it exceeds 5000 bars.
- Technical: a measured, decidable trigger over leaving the hot path unmeasured, matching (3330); a history-free pill fetch over a server-side time-window parameter, because the pill never reads history while the modal open path still needs the full 7-day window. The thresholds are a judgment, not a project budget.

### Compatibility Tier (T0 forward; T1 backward residual per (3327))

- SQLite schema stays `user_version=1` with identical columns and JSON blob shape (`wslockhistory/store.go:117-124`); an older daemon reads the identical schema but irreversibly prunes to 48h/2000 at open and on changed Record; reopening the new daemon cannot recover deleted rows (agents-plugin-tool/internal/wslockhistory/store.go#L137-L155, agents-plugin-tool/internal/wslockhistory/store.go#L440-L481). That downgrade path is the owner-accepted T1 residual in (3327).
- `retired` JSON fields on `GET /api/locks` are additive (`omitempty`); older clients ignore unknown fields.
- Removing internal dashboard-only `POST /api/locks/history/clear` affects no MCP tool or cross-version wire contract (no MCP caller exists).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Binding manuals from `AGENTS.md`:
  - `ai-docs/manuals/performance.md` (AhnLab V3 corporate Windows I/O minimization, Type 4 SQLite discipline, zero reads on `GET /api/locks`, before/after measurement)
  - `ai-docs/manuals/release-compatibility.md` (T0 forward; T1 backward residual per (3327))
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, dark-theme compliance)
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md` (event-driven sync, no sleeps)
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Lock Monitor UI lives in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks*.js|css` (not `agents-plugin-tool/frontend/src/`; preserve `agents-plugin-tool/frontend/src/lock-view-wheel.test.ts` compatibility).
- All i18n key additions/removals MUST stay synchronized across all 11 files in `agents-plugin-tool/internal/wsi18n/tables/` and pass `agents-plugin-tool/internal/wsi18n/keys_test.go`.
- Retired tagging must not change slot keys (`lane` or `lane#N`) of non-retired rows: metrics and the full timeline share `activeLockSlotLayout` so keys stay identical after capacity reductions (ae3b8f1c9).
- Retain `WsHoldConfirm` and `js.hold.hint` for fencing and shared dashboard controls respectively (agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js#L1203-L1215, agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js#L230).

## Prior Decisions

- 198baa79e (2026-12-09, commit): "fix(wsdashboard): omit removed local lanes and hold to clear history" — bearing: superseded by (3319) (history-only local lanes return as retired rows; hold-to-clear is removed)
- ae3b8f1c9 (2026-12-09, commit): "Use one pure capacity/slot layout for both metrics and the full locks timeline so history-expanded lanes keep identical keys after capacity reductions." — bearing: constrains
- 67f917917 (2026-12-08, commit): "Keep locksView and history snapshots RAM-only; additive JSON fields preserve version-1 history and legacy API readers." — bearing: constrains
- da4a6219d (2026-12-07, commit): "Use wslock.MergeOutcome and fill missing metadata; release payload clocks override hosted launch clocks, including later enrichment from an older partial wake." — bearing: supports
- 0203f4f42 (2026-12-10, commit): "Discussion lead handoff from branch impl/develop/fix-exec-locks-telemetry-zoom-gap (a6fdb74bb26fea5e199e84651a757750c9eee692, owner (3246)=a, T0 additive)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockhistory/store.go, agents-plugin-tool/internal/wsdashboard/lock_view.go and assets/dashboard-locks*.js/css, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | History storage, dashboard HTTP JSON and browser consumer, wsi18n catalogs |
| scope.new_public_symbol | no | Retired fields belong to package-private lockSlotView and lockHostView; no new exported type/function planned |
| scope.new_type_contract | yes | Additive retired JSON fields and removal of /api/locks/history/clear |
| scope.test_surface | existing | agents-plugin-tool/internal/wslockhistory/store_test.go, agents-plugin-tool/internal/wsdashboard/lock_history_test.go, lock_routes_test.go, lock_view_test.go, agents-plugin-tool/internal/wsi18n/keys_test.go, agents-plugin-tool/frontend/src/lock-view-wheel.test.ts |
| complexity.reuse_points | confirmed | Read Store.Open/Record/prune/Clear, activeLockSlotLayout, history capacity reducer, lkHostGroup and lkBarEvents |
| complexity.side_effect_risk | moderate | SQLite retention mutates persisted rows; clear removal changes HTTP behavior and fold state affects visibility |
| risk.correctness | high | Preserve host/lane/slot identities across profile deletion, capacity shrink and history-expanded layout |
| risk.fit | high | Shared metrics layout and unlanded elastic-pool and trace-dump work overlap retired projection and visibility |
| risk.test | high | Backend retention and three slot cases need browser fold/filter/detail tests, 11-locale synchronization and startup measurements |
| risk.security_or_contract | high | Old daemon startup permanently deletes history outside 48h/2000; owner-accepted T1 backward residual (3327) |

## Phases

### Phase 1: 7-Day SQLite Lock History, Clear-History Removal, and Collapsible Retired Slot Fold Row

1. **Backend store & view API** (`agents-plugin-tool/internal/wslockhistory/store.go`, `agents-plugin-tool/internal/wsdashboard/daemon_http.go`, `agents-plugin-tool/internal/wsdashboard/lock_routes.go`, `agents-plugin-tool/internal/wsdashboard/lock_slot_layout.go`, `agents-plugin-tool/internal/wsdashboard/lock_view.go`):
   - Raise `Retention` to `7 * 24 * time.Hour` and `MaxEntries` to `10000` in `store.go`; evaluate/apply lazy store open or lazy preload on first `GET /api/locks` / `Record` by the (3330) criterion while preserving zero-file-I/O reads via `atomic.Pointer[Snapshot]`.
   - Remove `POST /api/locks/history/clear` route registration, handler branch, and `Store.Clear()`.
   - Add additive `Retired bool` (`json:"retired,omitempty"`) on `lockSlotView` and `lockHostView`; emit local history-only lanes with `retired: true`, tag slot rows at indices `>= current capacity` (baseline (3329)) as `retired: true` with their recorded `slot_index`, and mark history-only remote host groups as `retired: true`.
2. **Frontend Lock Monitor UI, styling, & i18n** (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.css`, `agents-plugin-tool/internal/wsi18n/tables/*.json`):
   - Extend `LK_HIST_MS = 7 * 24 * 3600000`, `LK_MAX_SPAN = LK_HIST_MS`, and timeline presets (`48h`, `7d`), updating any 48h copy/i18n strings.
   - Remove `#lk-clear-history` button, disabled logic, `lkClearing`/`lkClearHold`/`lkBindClear`/`lkClearHistory`, and modal-close cancel hook (keeping `WsHoldConfirm` and `js.hold.hint`).
   - Group `retired: true` slot rows (and retired-only remote host groups) into a default-collapsed fold row in `lkHostGroup`, reusing `lkHistBar`, `lkBarEvents`, tooltips, `lkSelect`/detail pane, and `lkMatch` filter dimming when expanded, while keeping collapsed retired rows excluded from visible-row semantics.
   - Remove `js.lk.clear`, `js.lk.clear.done`, `js.lk.clear.title` and add `js.lk.retired.*` keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
3. **Automated tests & performance measurement** (`agents-plugin-tool/internal/wslockhistory/store_test.go`, `agents-plugin-tool/internal/wsdashboard/lock_history_test.go`, `agents-plugin-tool/internal/wsdashboard/lock_routes_test.go`, `agents-plugin-tool/internal/wsdashboard/lock_view_test.go`, `agents-plugin-tool/internal/wsi18n/keys_test.go`, browser/DOM verification):
   - Update/remove clear-history tests; add tests for 7d / 10000-entry retention, all 3 retired-slot cases (local history-only lane, slot index above a shrunk capacity, deleted remote profile), and i18n key parity.
   - Verify `7d` presets, absence of Clear button, and default-collapsed retired-slot expand/filter/detail behavior via Playwright/browser or DOM tests.
   - Measure before/after startup duration, resident memory at 10k cap, and per-finish file ops via `Store.Ops()` (logical startup-load/committed-mutation counts, not file operations; agents-plugin-tool/internal/wslockhistory/store.go#L80-L83).
   - Measure the `GET /api/locks` hot path and 7d DOM bar count per (3332), applying the `history=0` pill fetch when its trigger fires.
   - Update `agents-plugin-tool/frontend/src/lock-view-wheel.test.ts`: its history clamp assertion (`lk.start == now - 48.25 * span`) follows the new `LK_HIST_MS` (`now - 168.25 * span` with the fixture's 1 h span).
4. **Compatibility disclosure** (`ai-docs/manuals/release-compatibility.md`): add a Scenario Sheet row for the 7-day retention per (3327) - forward (old 48h/2000 database read by the new daemon), backward (older daemon pruning to 48h/2000 at `Open` and changed `Record`, unrecoverable on reopen), and tier "T0 forward; T1 backward (display-only telemetry residual, owner (3327))" with source evidence from `wslockhistory/store.go`.

## Verification

- Go unit/race tests on `w5090` (`ws/exec.locked(profile: "w5090", ...)`):
  - `go test -race ./internal/wslockhistory/... ./internal/wsdashboard/... ./internal/wsi18n/...`
  - Browser suites explicitly: `go test ./internal/wsdashboard -run 'TestLocks.*Browser|TestFrontendLocksNodeSuite'` with the w5090 Playwright environment (`WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`), adding `-tags browser` once `261209-refactor-go-test-throughput-browser-and-git-split` has moved browser suites behind that opt-in tag, so the fold/filter/detail coverage cannot be silently skipped.
- Frontend wheel test:
  - `lock-view-wheel.test.ts` with the clamp expectation updated to the 7d window
- Performance measurement (`ai-docs/manuals/performance.md`):
  - Before/after startup duration, resident memory at 10000 entries, and `Store.Ops()` (logical startup-load/committed-mutation counts, not file operations; agents-plugin-tool/internal/wslockhistory/store.go#L80-L83) per terminal finish.
