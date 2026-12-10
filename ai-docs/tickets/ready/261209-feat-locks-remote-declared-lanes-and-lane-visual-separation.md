---
title: "실행 락 창 원격 선언 레인 정원 중계 및 레인별 시각 구분 개선"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8d5e6479fe2d8b8f
sage-review-completeness-reviewed: 8d5e6479fe2d8b8f
related:
  261210-feat-exec-locks-7d-history-and-retired-slot-fold: sibling; its (3319) case 2 routes out-of-range shrunk-slot history to collapsed retired rows, superseding this ticket's former modulo fold ((3328)=a); whichever lands second reconciles
---

# Locks Window Remote Declared-Lane Capacity Relay and Per-Lane Visual Separation

## Background

After reconfiguring `w5090`'s `/home/<user>/.werkschaft/sys_lock_profile.json` from `parallel: 6` to `parallel: 2` plus a new `lite: 4` lane, live observation in the Werkschaft Locks window exposed two UX defects verified by code audit:

1. **Stale remote capacity & invisible idle declared lanes:**
   - Each remote `exec.locked` job spawns a bridge worker (`agents-plugin-tool/cmd/ws-mcp/lock.go:339-342`) that loads the remote host's `sys_lock_profile.json` fresh at process launch, so `parallel: 2` and `lite: 4` take effect immediately in execution.
   - However, the Locks window never receives the remote host's declared lane table. `internal/wsdashboard/lock_slot_layout.go` (`lockHistoryLaneCache.reduce` `:41-59`, `noteLane` `:93-105`, `activeLockSlotLayout` `:127-`) and `lock_view.go:414-466` derive remote lanes and slot capacities solely from relayed per-lane snapshots and 48-hour SQLite history (`internal/wslockhistory/store.go:27-28`) using **max-wins** (`noteLane`). Consequently, reducing `parallel` from 6 to 2 remains pinned at `6 슬롯` for up to 48 hours until history expires or is manually cleared, and a newly declared idle lane (`lite: 4`) stays invisible until jobs arrive on it.
2. **Multi-lane visual ambiguity (`parallel` vs `lite`):**
   - `lkHostGroup` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:627-`) renders all slots of all lanes under a host in one flat `.lk-slots-col` list with no lane divider, no lane-scoped background/zebra striping (`dashboard-locks.css:697` `.lk-slot-row:nth-child(even)` applies global `nth-child(even)` across lane boundaries), and the same 3 px `--wb-primary` hue on every lane, with 50% opacity on lane heads and 26% on continuations (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.css#L1594-L1599`). Two multi-slot lanes (`parallel · #0..#1` and `lite · #0..#3`) look nearly identical except for tiny label text.

Owner decision `(3136)=a` approved a lightweight T0 backend + frontend improvement resolving both issues together.

## Decisions

- **(3136) Full FE + BE T0 improvement:**
  1. Relay the remote host's declared lane capacities from `sys_lock_profile.json` in remote wake frames so idle declared lanes (such as `lite: 4`) appear immediately and reduced capacities (`parallel: 6 -> 2`) take effect without waiting 48 hours for SQLite history expiry.
  2. Visually separate lanes under a host in the Locks timeline with lane-boundary dividers, per-lane deterministic accent color bands/chips (dark & light theme compliant), and lane-scoped zebra striping.
- **Compatibility tier — T0 (transparent):**
  - Adding an optional `declared_lanes` field (e.g., `map[string]int` or structured slice carrying `lane` + `max_concurrent`) to remote wake frames (`ControlState` / `lock_wake.go` → `/locks/wake` → `wslockview/remote.go`) is strictly additive: older daemons ignore the unknown JSON field and keep existing activity-derived behavior; newer daemons talking to older remote workers fall back seamlessly to existing activity-derived max-wins behavior.
  - No breaking change to `/api/locks` response shape (`lockSlotView` / `lockHostView` remain backwards-compatible; any additive lane styling field is optional).
- **History preservation when capacity shrinks:** Reducing a lane's declared capacity (e.g. `6 -> 2`) must **not** delete 48-hour SQLite history records (preserving `198baa79e`'s contract). When declared capacity is known for a remote lane, slot row count is `max(declaredCapacity, maxActiveSlotIndex+1)` when at least one active non-queued attempt has a slot index, else `declaredCapacity` (so active legacy slots — including sparse high-index slots such as `#4` — never vanish mid-run, while idle shrunk slots stop being active rows once old jobs finish; their history stays visible only on the out-of-range rows below). `visibleSlots` is the **active row** count only; historical bars are never placed on an active row other than the one their recorded slot index names (see the `(3328)` decision below).
  - *Rejected:* `max(declaredCapacity, liveOccupiedSlotCount)` (drops sparse active slots such as `#4` during shrink transitions) and piling all out-of-range shrunk-slot history onto slot `0`.
- **(3328)=a — out-of-range shrunk-slot history is never folded onto active rows (supersedes this ticket's former modulo fold; owner-confirmed 2026-12-10 while promoting `261210-feat-exec-locks-7d-history-and-retired-slot-fold`, applying its decision `(3319)` case 2):**
  - Keep the remote declared-lane capacity relay (`DeclaredLanes`) and the active row cap (`visibleSlots`) above unchanged.
  - A non-exclusive historical bar whose recorded slot index (`SlotIndex`, else `Slots[0]`) is `>= visibleSlots` keeps that original index and renders on a separate out-of-range row keyed `<lane>#<idx>` (`SlotIndex: idx`, `Capacity: visibleSlots`, so `SlotIndex >= Capacity` identifies it without a new field), placed after the lane's active rows. One such row exists per distinct out-of-range index present in history (no filled range), so it disappears when its last history entry expires. This also applies when `visibleSlots == 1`: only index `0` (or no index) maps to the single-row lane key.
  - Reconciliation (neither ticket has a `### Result`, and there is no `blocked-by` edge; whichever lands second reconciles):
    - This ticket lands first: out-of-range rows render as plain rows inside their lane block (lane tone and lane-scoped shading apply) and are never merged into active rows; `261210-feat-exec-locks-7d-history-and-retired-slot-fold` later tags exactly these rows `retired: true` and folds them into its collapsed retired section.
    - The sibling lands first: this ticket emits the out-of-range rows with the sibling's `retired: true` tag and routes them into its retired-slot fold, adding no fold of its own.
  - Exclusive historical bars keep the existing `#0` anchor behavior (`lock_view.go:424-428`).
  - (3356) Only non-exclusive history indices create out-of-range rows; an exclusive entry's recorded `Slots` (e.g. legacy `[0..5]`) do not, and its span draws only on rows that already exist (active rows plus out-of-range rows created by non-exclusive history), over creating rows from exclusive `Slots` - one legacy exclusive run would otherwise resurrect every shrunk row, recreating the stale-capacity symptom this ticket fixes.
  - An out-of-range row always carries `slot_index` and the `<lane> · #<idx>` label, including when `visibleSlots == 1` (`Capacity: 1`), even though `lkHostGroup` treats `capacity > 1` as the multi-slot test (`dashboard-locks-view.js:651`).
  - *Rejected (superseded):* this ticket's former fold of out-of-range history onto active rows via `slot_index % visibleSlots` (collapsing to slot `0` when `visibleSlots == 1`), first decided under `(3136)`'s history-preservation rule. It misattributes past runs to unrelated active slots, which `(3319)` rejects (its option `b`, clamping).
- **Per-profile declared-lane retention lifetime:** Retain each remote profile's latest `DeclaredLanes` table in a dedicated per-profile map on `wslockview.Projector`, independent of attempt-scoped `p.wakes` (which are deleted on terminal events), and emit an idle `RemoteProfile` (`Attempts: []`, `DeclaredLanes: ...`) even when a host has zero active jobs. Retention is in-memory per daemon process: after a daemon restart a host falls back to history/activity derivation until its next remote wake arrives, and when a profile is removed from `exec.lock_profiles` its retained `DeclaredLanes` entry is dropped.
  - *Rejected:* Deriving `DeclaredLanes` only from live attempt wakes — would cause idle hosts to revert immediately to 48-hour history max-wins (`parallel: 6`) and hide idle `lite: 4`.
- **Deterministic cross-host lane tone assignment:** Assign fixed semantic palette tones for well-known lanes (`default` → `0`, `parallel` → `1`, `lite` → `2`) and map any other custom lane name via a deterministic hash into the remaining non-red/non-exclusive palette tones (`3..N`), so the same lane keeps its visual accent consistently across hosts and renders.
  - *Rejected:* Per-host ordinal palette assignment — would cause `lite` or `parallel` to change color depending on which other lanes appear on a host.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions (read before editing):**
  - `ai-docs/manuals/dashboard-style.md` — borderless Material tonal surface system, canonical CSS tokens, dark & light theme contrast; never collide per-lane accent hues with error/suspect red (`--wb-hot`) or exclusive purple (`--ring-think`) state semantics.
  - `ai-docs/manuals/release-compatibility.md` — T0 transparent additive fields across `wslockremote` / `wslockview` / `wsdashboard`.
  - `ai-docs/manuals/performance.md` — zero extra SSH probes or background polling; piggyback declared lane capacities strictly on the existing remote worker wake payload (the remote worker already loads `sys_lock_profile.json` once at `cmd/ws-mcp/lock.go:339-342`).
  - `ai-docs/manuals/testing.md` — event-driven tests, no real-time sleeps.
  - `ai-docs/manuals/config-settings-ui.md` — no new user config keys required.
- **Preserve local host behavior (`198baa79e`):** Keep `local`'s 5 s OS-anchored profile cache (`lock_view.go:16,38-70`) and the local lane admission filter (`liveLocal` plus the history-lane check in `lock_slot_layout.go:127-212` `activeLockSlotLayout`, history filter at `:199-208`) intact. This ticket does not change local lane admission; if `261210-feat-exec-locks-7d-history-and-retired-slot-fold` lands first (its `(3319)` case 1 emits local history-only lanes as retired rows), keep its version rather than restoring the old drop.
- **i18n:** Keep existing `js.lk.slot.cap` (`{0} 슬롯` / `{0} slots`) intact; if any new UI string is added, update all 11 locale tables under `internal/wsi18n/tables/` and pass `wsi18n` tests.

## Prior Decisions

- 198baa79e (2026-12-09, commit): "Owner approved T0 view filtering: preserve SQLite history and remote lanes, retain configured/default idle lanes and all live local lanes." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit): "Retain string slot lane identifiers for compact rows and add numeric slot_index for multi-slot tracks." — bearing: constrains
- 2a20eed35 (2026-12-08, commit): "Containment proof comes from authenticated controller lifecycle wakes, never payload stderr." — bearing: constrains
- 261210-feat-exec-locks-7d-history-and-retired-slot-fold (2026-12-10, ticket): "(3319) case 2: stop clamping historical entries whose slot_index >= current capacity onto surviving active slots; preserve their historical slot_index on retired: true slot rows." Applied here by owner reply `(3328)=a`. — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_run.go, agents-plugin-tool/cmd/ws-mcp/lock_wake.go, agents-plugin-tool/internal/wslockview/remote.go, agents-plugin-tool/internal/wsdashboard/lock_view.go and assets/dashboard-locks-view.js and dashboard-locks.css |
| scope.surface | cross-module | wslock.Profile helper, wslockremote.Control, wslockview.RemoteProfile and /locks/wake relay |
| scope.new_public_symbol | yes | Planned exported Profile helper and DeclaredLanes fields across Go packages |
| scope.new_type_contract | yes | DeclaredLanes map[string]int and additive declared_lanes JSON field |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/lock_view_test.go, agents-plugin-tool/internal/wsdashboard/locks_timeline_browser_test.go; agents-plugin-tool/internal/wslockview/remote_test.go |
| complexity.reuse_points | confirmed | Read Profile.EffectiveLane, remoteRun.stateControl, lockWakes.remote, Projector.remoteState, locksView and lkHostGroup |
| complexity.side_effect_risk | moderate | Capacity changes must preserve live slots and historical bars through wake retention and projection |
| risk.correctness | high | Shrink transitions combine stale history, active high-index slots and latest per-host declared tables |
| risk.fit | moderate | Lane accents must remain distinct from existing state colors and preserve dark/light theme interactions |
| risk.test | high | Requires mixed-version relay, retained history, active-slot drain and Chromium theme coverage |
| risk.security_or_contract | moderate | Additive remote control and wake contracts must preserve old-worker fallback and authenticated lifecycle semantics |

## Phases

### Phase 1: Remote Declared-Lane Relay and Multi-Lane Visual Separation

1. **Backend — relay declared lanes on remote wakes (`cmd/ws-mcp/`, `internal/wslock/`, `internal/wslockremote/`, `internal/wslockview/`, `internal/wsdashboard/`):**
   - Expose a helper on loaded `wslock.Profile` (`internal/wslock/profile.go`) returning effective declared lane capacities (canonicalized lane names → clamped `max_concurrent`, including built-in `default` if absent plus all declared lanes present in `sys_lock_profile.json`).
   - Plumb the declared lane table explicitly from the controller core (`cmd/ws-mcp/lock.go:339-342`) through `lockControllerHooks.Configured` into `remoteRun` (`cmd/ws-mcp/lock_remote_worker_run.go:226-233`), attach `DeclaredLanes map[string]int` (`json:"declared_lanes,omitempty"`) to `wslockremote.Control` and `remoteRun.stateControl` on initial/queued/phase wakes (not only queued wakes, so a quick `lite` or `parallel` job immediately refreshes the host's declared table even without queuing), and add `DeclaredLanes map[string]int` explicitly to `lockWakes.remote`'s marshaled `last` struct (`cmd/ws-mcp/lock_wake.go:286-330`) so it is preserved across transitions and forwarded to `/locks/wake`.
   - In `internal/wslockview/remote.go` (and `projector.go`):
     - Add a dedicated per-profile map (`declaredLanes map[string]map[string]int`, independent of attempt-scoped `p.wakes`) updated whenever a wake carries a non-empty `declared_lanes` table (replacing that profile's table wholesale with the latest wake).
     - In `remoteState()`, include every profile with retained `declaredLanes` in the returned `[]RemoteProfile` (with `Attempts: []RemoteAttempt{}` when idle and `DeclaredLanes` populated) so idle hosts keep their declared capacities after all jobs finish.
     - Expose a profile-pruning hook (e.g., `SetConfiguredProfiles` / `PruneRemoteProfiles`) invoked when `exec.lock_profiles` reloads (`d.lockProfiles`) so a removed profile drops its retained `declaredLanes` entry; daemon restarts start with an empty map and fall back until the next remote wake.
   - Update `internal/wsdashboard/lock_view.go` (`locksView`):
     - When a remote host has `DeclaredLanes`, seed every declared lane with its declared capacity so idle lanes (`lite: 4`) render immediately.
     - For lanes present in `DeclaredLanes`, cap idle slot expansion at `max(declaredCapacity, maxActiveSlotIndex+1)` (or `declaredCapacity` when no active non-queued attempt occupies a slot index) instead of letting 48h history `noteLane` max-wins (`lock_slot_layout.go:41-59`) inflate the active slot count back to 6.
     - Replace the history slot assignment (`lock_view.go:414-436`, which today defaults any index `>= cap` to `0`) so a non-exclusive historical bar whose recorded `slot_index >= visibleSlots` (or `Slots[0] >= visibleSlots` when `SlotIndex == nil`) keeps its original index and lands on a separate out-of-range row `<lane>#<idx>` emitted after the lane's active rows (one per distinct out-of-range index in history, `Capacity: visibleSlots`), per `(3328)=a`. Never map it onto an active row (no `%` fold, no clamp). If `261210-feat-exec-locks-7d-history-and-retired-slot-fold` has landed, tag these rows `retired: true` and reuse its fold instead.
     - When `DeclaredLanes` is empty (older remote worker, before first wake after daemon restart, or never contacted yet), preserve existing fallback behavior unchanged (history max-wins keeps every recorded index in range, so no out-of-range rows arise).
2. **Frontend — per-lane visual separation (`internal/wsdashboard/assets/dashboard-locks-view.js`, `dashboard-locks.css`):**
   - In `lkHostGroup` (`dashboard-locks-view.js:627-`), annotate rows by lane (`data-lane`, `data-lane-tone`) using fixed semantic tone indices for well-known lanes (`default` → `0`, `parallel` → `1`, `lite` → `2`) and a deterministic hash over canonical lane name into the remaining non-red/non-exclusive palette tones (`3..N`) for custom lanes, so each lane keeps a consistent accent across hosts and renders.
   - Out-of-range history rows (`SlotIndex >= Capacity`, from step 1) render inside their lane block after the active rows, with no fold UI of their own; if the sibling's retired fold has landed, they go into that fold. Detect them by `slot_index >= capacity` independently of `multi` (`dashboard-locks-view.js:651`), so a single-slot lane's out-of-range row still gets `data-slot-index`, the `<lane> · #<idx>` label (not the raw key from `lkSlotLabel` `:705-707`), and the exclusive-span check (`lkExclCovers` `:719-721`).
   - Add a clear subtle lane-boundary divider between consecutive lanes (`is-lane-head` when not the first lane of the host), lane-scoped alternating row shading (replacing global `nth-child(even)` across lanes), and a distinct per-lane accent bar + lane pill/label styling on lane heads so `parallel` vs `lite` read as distinct visual blocks at a glance in both dark and light modes.
   - Preserve all existing state/outcome bar colors (running `--ring-tool`, syncing `--wb-primary`, suspect/fencing `--wb-hot`, exclusive `--ring-think`, pass/fail/timeout/stopped outcomes) and existing keyboard/click/detail-panel interactions.
3. **Tests & verification:**
   - Go unit tests:
     - `internal/wslockview`: latest `DeclaredLanes` retention & replacement across multiple wakes, **idle retention after all attempts drain to terminal** (0 attempts still emits `RemoteProfile` with `DeclaredLanes`), and cleanup when a profile is removed from configured profiles.
     - `cmd/ws-mcp`: `Configured` hook → `stateControl` → `lockWakes.remote` round-trip confirms `declared_lanes` is not dropped by `lockWakes.remote` re-marshaling.
     - `internal/wsdashboard` (`lock_view_test.go`): remote host with `DeclaredLanes{"default": 1, "parallel": 2, "lite": 4}` (reflecting the `wslock.Profile` helper's inclusion of built-in `default` on contacted hosts) plus 48h history entries at `parallel` capacity 6 renders the `default` row plus exactly 2 active `parallel` rows (`#0`, `#1`) + 4 `lite` rows **both while active and after draining to idle**; historical bars recorded on `parallel#2..#5` keep their original `SlotIndex` on out-of-range rows `parallel#2..#5` (`SlotIndex >= Capacity == 2`, ordered after `#1`), and no out-of-range bar is assigned to `parallel#0` or `parallel#1` (assert the history bars on the active rows are exactly those recorded on `#0`/`#1`); an out-of-range index with no history entry gets no row; an exclusive history entry with `Slots [0..5]` creates no out-of-range row by itself; a declared single-slot lane with history at index `>= 1` gets out-of-range rows instead of merging onto the lane key; if the sibling has landed, the same rows carry `retired: true`; older worker without `DeclaredLanes` keeps fallback max-wins behavior; active job on slot `#4` during transition keeps 5 active rows (`#0..#4`) until drained, then drops back to 2 active rows, with `#4` (and any of `#2`/`#3` that has history) persisting only as an out-of-range history row.
   - Chromium browser test on `w5090` (`node frontend/build.mjs --install` + `go test -tags heavy ./internal/wsdashboard -run 'TestLocks'`):
     - Verify a `parallel` out-of-range history row (`#4` with history, declared capacity 2) renders as its own row after `parallel#1`, its bar not drawn on `parallel#0`/`#1` (or inside the collapsed retired fold if the sibling has landed); likewise a declared single-slot lane with history at `#1` renders a `<lane> · #1` row carrying `data-slot-index="1"`.
     - Verify multi-lane host (`parallel` 2 slots + `lite` 4 slots) renders distinct deterministic `data-lane-tone` attributes/colors, lane-boundary divider, lane-scoped shading, and zero console/page errors in both dark and light themes.
   - Run `GOOS=windows GOARCH=amd64 go vet ./internal/wslock/... ./internal/wslockremote/... ./internal/wslockview/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` and `go test -count=1 ./internal/wsi18n/...`.
