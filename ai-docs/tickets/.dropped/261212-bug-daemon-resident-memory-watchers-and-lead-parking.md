---
title: "문서 힙 문자열 핀닝 누수·폴더 감시자 중복 스레드·주차 경로 강제 깨우기·유휴 리드 자동 주차"
related:
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: "Prior Windows daemon idle CPU tracking."
  261117-research-ws-daemon-file-touch-map: "Daemon file-touch map and AV/V3 syscall reduction constraints."
  261125-refactor-ws-split-runner-conv: "Touches wsagent/runner_conv.go (textual overlap awareness only; no blocked-by)."
  261212-bug-audit-readpage-archive-storm-and-raw-cap-trap: "Sibling parallel performance ticket (Track 1, disjoint packages)."
  261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll: "Sibling parallel performance ticket (Track 2, disjoint packages)."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 39fef53f1f3a0aca
sage-review-completeness-reviewed: 39fef53f1f3a0aca
dropped: 2026-12-12
---

# Daemon Resident Heap Leaks, Directory Watcher Sprawl, Parked Worktree Symlink/Unpark Bug, and Idle Lead Auto-Parking

## Background

Pre-reload forensics and `pprof` profiling on live daemon PID 21656 (`f6306e8c19`, ~2.5h uptime on Windows) revealed four resident memory, OS-handle/goroutine, and file-system scaling defects responsible for **~350+ MB of live Go heap (out of 1,064 MB)**, **~1,450+ goroutines (out of 1,832)**, **227 locked Windows OS threads**, and **204,652 `EvalSymlinks` calls in 2 hours**:

1. **`wsdoc.scanStatusEntries` substring-pinning heap leak (193.50 MB flat / 211.63 MB cum) + `tmBuilder.addTerm` (28.83 MB) + `wswhiteboard.SharedFolderCache` (33.90 MB):**
   - `scanStatusEntries` (`agents-plugin-tool/internal/wsdoc/tickets_cache.go#L94-L98,L137-L211`) allocates `string(raw)` per ticket file and passes it to `readTicketFromBytes` (`tickets.go#L640-L667`) / `frontmatterFromText` (`frontmatter.go#L19-L73,L126`), which store **un-cloned substring slices** in `TicketInfo`. Retained unquoted frontmatter values and body-derived headings can therefore pin the backing markdown until replacement or eviction; quoted scalars already copy through `strings.Builder`. `cloneTicketInfo` clones containers, not their strings, and `ticketCache.dirs` has no global directory cap; rescans replace directory entries and drop vanished files (`tickets_cache.go#L137-L235`, `frontmatter.go#L77-L128`).
   - `TicketMapJSON` (`tickets_map.go#L31,L208-L219,L318-L357`) keeps `ticketDoc.Terms` (`termStat` slabs from `tmBuilder.addTerm`, `tickets_map_words.go#L216-L230`) alive in memory even after `assembleTicketMap` and `encodeTicketMap` have already built the memoized JSON output.
   - `wswhiteboard.SharedFolderCache` (`agents-plugin-tool/internal/wswhiteboard/folders_cache.go#L33,L105`) caps only board count (512 boards) with no byte budget (`TopicDoc.clone` 33.90 MB inuse).
2. **`wsdirwatch` 227 concurrent `windowsWatcher.run` goroutines & 227 locked OS threads (27.66 MB buffers):**
   - Only `wsconfig` (`agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L22,L58,L95,L134-L206`, `snapshotLimit = 256` file snapshots; directory watches are removed when their last file snapshot is evicted) and `wsdashboard.fileWatchHub` (`fs_watch_hub.go#L59-L61,L88-L97`, capped at 32 distinct canonical files by `fs_watch.go#L32-L34`) call `wsdirwatch.Start`/`StartFile`.
   - `startWithNamespace` (`agents-plugin-tool/internal/wsdirwatch/watch.go#L53-L153`) walks every ancestor up to the filesystem root (`D:\`, `D:\Workspace`, etc.) and starts an independent `platformNamespaceStart` per ancestor with **zero pooling or refcounting**, multiplying 36 watched dirs into **227** `windowsWatcher` instances — each calling `runtime.LockOSThread()` (`watch_windows.go#L109`) and allocating one 64 KiB directory buffer and, except at the filesystem root, a second 64 KiB parent buffer (`watch_windows.go#L180-L195,L210-L234`); `128 KiB × 227` is an upper-bound approximation, not an exact allocation count.
3. **Parked worktree occupancy scanning: 2× `EvalSymlinks` × 1,633 parked convs (204,652 calls) + unintended unparking bug:**
   - `boundConvs` (`agents-plugin-tool/internal/wsagent/worktree_release.go#L469-L487`) calls `boundParkedConvs` (`runner_park.go#L516-L528`), which ignores the already-cached `worktreeRoot`/`worktreeCwd` in `r.closedIndex[id]` (`runner_park.go#L113,L447`; used by `WorktreeChildrenSnapshot` at `worktree_snapshot.go#L16-L59`) and calls `canonicalBinding` -> 2× `wsstate.EvalSymlinks` on every parked conversation.
   - Worse, `boundParkedConvs` calls `r.unpark(rec.ReplyID)` (`runner_park.go#L523`) even during **read-only** occupancy queries (`mcp/worktree_release.go#L291-L301`, `wsagent/children.go#L304-L315`), waking parked children back into resident loops (`576 -> 632` growth during uptime).
4. **Resident conversations: 632 loops plus 631 mailbox watches (1,263 goroutines = 69% of total; the dump does not identify every record as a Lead) + eager `wslive.PinRing` (66.60 MB) + oversized `auditCapture` buffer (35.21 MB):**
   - `recordParkable` (`runner_park.go#L45-L58`) refuses to park all Leads and parentless records (`rec.Lead || rec.Parent == nil`), and records whose backend has durable-process capability (`r.durableProcess(rec.Backend)`), rather than checking the `werk` name, and `expiredAtStart` (`agent_delivery.go#L812-L844`) never expires Leads. Every unclosed historical Lead stays resident across daemon restarts with `c.loop()` (632 goroutines), per-session `LeadMailbox.watch` (631 goroutines instead of shared `WatchParked` at `mcp/lead_mail_parked.go#L31-L132`), unconditional `OpenHostedSlot` -> `wslive.PinRing` (`live_hosted.go#L173-L206`, `ring_store.go#L201-L211` — retaining pins for hosted slots; `PinRing` itself does not load disk data (`ring_store.go#L201-L221`), while later reads/appends call `ensureLoadedLocked` (`ring_store.go#L389-L410`). The reported 66.60 MB attribution needs a load-path profile before treating slot opening as the eager-load trigger), and `newAuditCapture` allocating a 4,160-slot `chan auditItem` (`audit_capture.go#L109-L114,L256-L281` — 35.21 MB).

## Decisions

- `(3607)=a.` Systematically design and promote performance-fix tickets backed by the sealed pre-reload forensics and `pprof` evidence in `D:\Temp\cpu-forensics-261212\`.
  - Rejected: b (ad-hoc single-delegate patches on 1-2 hotspots only) and c (waiting for post-reload reproduction before designing structural fixes).
- `(3616)=a.` Split daemon performance remediation into three independent, non-overlapping parallel tickets across disjoint packages: (1) audit ReadPage & 1 GiB RAW cap, (2) hot-path cache/allocation/tracker poll, and (3) this resident memory, watchers, parked worktree scan, and idle Lead auto-parking ticket.
  - Rejected: b (combining all three tracks into one monolithic serial ticket).
- `(3618)=a.` Auto-park long-idle Lead sessions (no running process/holder, no active turn, no pending input/mail, no active children) and lazily revive them on dashboard open or incoming mail, rather than keeping all historical Leads permanently resident at daemon boot.
  - Rejected: b (keeping all historical Leads permanently resident while optimizing only internal buffers/watchers).
- `(3619)=ok.` Standalone `bug` ticket stem `261212-bug-daemon-resident-memory-watchers-and-lead-parking` created in `todo/` for independent `ready/` promotion alongside sibling tracks (1) and (2).
  - Citation: `(3616)=a`.
- `(3624)=b.` Fix `wsdoc` & `wswhiteboard` heap leaks via `strings.Clone` on retained `TicketInfo` fields, bounded LRU eviction on `ticketCache.dirs` (never pinning `.done`/`.dropped` forever), and a byte budget on `wswhiteboard.SharedFolderCache` (T0). Retained `ticketDoc.Terms` are compacted when `buildTicketDoc` returns into an exact-size sorted term slice (no map, no partly used 128-entry `tmSlabChunk` slab tails), so unchanged cached docs still feed changed-corpus rebuilds without disk re-reads. `buildVocab` / `buildStats` (`tickets_map_cluster.go#L184,L285`) read every node's terms on each rebuild, and unchanged files reuse cached docs (`tickets_cache.go#L157-L169`).
  - Rejected: disabling `ticketCache` (disabling cache would increase disk reads under V3/DLP).
  - Rejected: (a) clearing `Terms` after `assembleTicketMap` (the originally confirmed wording, reopened after fact population). It forces a re-read of every unchanged open ticket (162 in this checkout) on each changed-corpus build, which brings back the V3/DLP read cost that rejected disabling the cache.
  - Rejected: (c) leaving `Terms` as is under the existing 4-root cap and dropping only builder scratch. It leaves the reported 28.83 MB as is.
- `(3625)=ok.` Refcount/deduplicate `wsdirwatch` directory watches by canonical path (eliminating redundant ancestor watches), cap `wsconfig` active dir watches to a hot 32-dir LRU (cold dirs revalidate on demand), read cached `closedIndex` bindings in `boundParkedConvs` (0 `EvalSymlinks`), and split non-unparking occupancy queries from mutating unparks (T0).
  - Rejected: requiring a full Windows IOCP rewrite in this ticket (canonical-path refcounting + `wsconfig` 32-dir hot LRU immediately collapses 227 locked OS threads to a small bounded set with far lower platform risk).
- `(3626)=ok.` Auto-park idle Leads after 24h inactivity (or when already dormant at daemon boot) using existing `LeadMailbox.WatchParked` with transparent lazy unpark on dashboard open/message/mail (zero new fields on `registration.json`), switch `OpenHostedSlot` to lazy `wslive.PinRing` with LRU byte/session unpinning, and right-size `auditCapture.in` initial channel capacity (T0).
  - Rejected: persisting a new Lead-parked flag in `registration.json` (computing Lead parkability from existing runtime/timestamp fields avoids `release-compatibility.md` scenario 10 struct-overwrite loss on downgrade).
- `(3631)=auto.` [technical] Lead loop parking layers on top of the unchanged 15-minute harness sleep (`DefaultLeadIdleTimeout`, `profile.go`). A Lead parks only once `parkEligibleLocked`'s existing gates hold (`c.proc == nil`, `c.idle == nil`, no other timers), and only when no idle-compaction nudge timer is armed (`c.idleNudge.timerC == nil`; default `DefaultCompactionIdleNudgeSeconds = 1500`). The 24h clock is `lastActive(rec)` (existing `LastActiveAt` / `CreatedAt`).
  - Rejected: cancelling an armed nudge timer on park. Nudge state is loop-scoped with no recovery representation (`compaction_idle_nudge.go`), so parking would silently drop a pending compaction nudge. Waiting is cheap because the nudge fires or latches long before 24h.
  - Citation: 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m (15m default and `idleNow()` / `keepsAwakeLocked()` semantics unchanged); `(3626)` (no new persisted field).
- `(3632)=auto.` [announced] Parked Leads never expire. `sweepParkedExpiry` (`runner_park.go`) and its `expireLater` calls must skip `rec.Lead`. Today that sweep calls `expireLater` on every parked record past `agent.child_waiting_days` with no Lead check. For a parked Lead this wakes it through `conv()` on every sweep tick. The expiry close still requires `childWaitingLocked`, so the Lead is not deleted, only repeatedly woken.
  - Citation: `expiredAtStart`'s `quiet` (`!rec.Lead`, `agent_delivery.go#L842`) and `childWaitingLocked` (`!c.rec.Lead`, `agent_delivery.go#L162-L165`) already exempt Leads from expiry; `(3618)` requires lazy revival, not deletion.
- `(3633)=auto.` [technical] Parked Leads hold no listening marker, the same as parked children (`WatchParked` writes no file). The marker is display-only: the whiteboard mailbox "waiting" suffix (`whiteboard_panels.go#L159,L179-L186`) and the page PID list (`dashboard_board_json.go#L228-L236`, `dashboard_page.go`); mail delivery does not read it. Only opening that Lead's own session page (or sending to it) unparks it, after which the resident `LeadMailbox.Watch` rewrites the marker. Board and index renders read in-memory parked rows and never unpark.
  - Rejected: writing a daemon-PID marker per parked Lead. That costs one mailbox-store write per Lead at every boot (hundreds) for a status line that the unparking page open restores anyway. Uncertainty: the first render of a just-opened parked Lead may briefly lack the "waiting" suffix.
- `(3634)=auto.` [technical] `auditCapture` keeps its logical admission bound (`auditQueueItems = 4096` lines + `auditControlItems = 64` control markers) as the burst envelope. Right-sizing shrinks only idle storage: pointer slots or a queue grown on demand from a small initial allocation, instead of 4,160 inline `auditItem` values (each embedding a `wsholder.Event`).
  - Rejected: lowering the channel capacity or bound. That would refuse lines that today are admitted, changing loss accounting (`enqueue`'s `refused`, `audit_capture.go#L382-L397`) and breaking T0 transparency.
- `(3653)=auto.` [technical] Lead park eligibility is a Lead-specific predicate beside `childWaitingLocked`, used by both runtime parking (`parkEligibleLocked`) and boot parking (`coldParkable`). The no-resident-children check (`hasOpenChildLocked`, `runner_park.go#L464-L476`) and `coldParkable`'s parent propagation (`runner_park.go#L75`) follow `ParentLead` edges as well as `ParentConversation` edges, because children of hosted Leads use `ParentLead` (`agent_tools.go#L91`).
  - Rejected: relaxing `childWaitingLocked` (`agent_delivery.go#L162-L165`). It also guards `expireIfDue` and the expiry close (`agent_delivery.go#L179-L199`), so relaxing it would put Leads on the child expiry path.
- `(3654)=auto.` [technical] Archived (hidden) Leads park at boot and at runtime, and their parked projection stays archived. Companion Leads (`CompanionRole != ""`, `runner_operations.go#L70`) never park.
  - Rejected: excluding archived Leads. They are the dormant historical Leads that `(3618)` targets; the boot path already ignores visibility, and the runtime `c.hidden` gate (`runner_park.go#L368`) belongs to the child path.
  - Rejected: parking companion Leads. Their usability, persona-refresh and live-context paths read only resident conversations (`harness_switch.go#L693`, `companion_prompt_source.go#L107,L140`, `companion_live.go#L132`), and they are few, so the saving is small against a wide wake surface.
- `(3655)=auto.` [technical] Opening a Lead's own session page wakes it through a new dashboard-to-runner wake hook; today the page GET and `Get()` only read. Unpark records an in-memory wake time, and a woken Lead re-parks only once 24h have passed since max(`lastActive(rec)`, last wake). Page views do not update `LastActiveAt` (`visibility.go#L108-L111`, `runner_operations.go#L321`), and `maybePark` runs every heartbeat (`runner_conv.go#L932`).
  - Rejected: keeping a Lead awake only while its page is viewed. That needs new viewer-tracking state.
  - Rejected: persisting the wake time. That violates `(3626)` (no new `registration.json` field).
  - Cost: a Lead whose page was opened stays resident for up to 24h.
- `(3656)=auto.` [announced] "Cold at boot" means a quiet Lead that passes every record gate of `(3653)` / `(3657)` parks at daemon boot regardless of age. A resident Lead parks at runtime once 24h idle.
  - Citation: `(3626)` "or when already dormant at daemon boot". The clause adds meaning only for Leads idle under 24h, since the 24h clause already covers older ones.
- `(3657)=auto.` [technical] A Lead whose inbox holds undrained entries (user posts, cron prompts) stays resident at boot, checked with at most one inbox read per candidate Lead, which is no more than today's resident start. `CronHeld` (`cron_seams.go#L67-L83`, resident-only today) answers for parked records by reading the parked record's inbox on demand. A one-shot schedule delivered before a restart therefore never re-fires when the scheduler starts (`wscron/scheduler.go#L229-L240`).
  - Rejected: keeping every Lead with a cron schedule resident. That holds schedule-bearing Leads resident for a check needed only at scheduler start.
  - Rejected: parking regardless and relying on later wakes. User posts and cron prompts would sit undelivered, breaking the Lead wakefulness invariant.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- **Compatibility tier: T0 transparent across all items.** Never add unknown persisted fields to `registration.json` (`release-compatibility.md` scenario 10); preserve existing `wsdirwatch.Start`/`StartFile`, `OwnsLive`/`OwnsParked`, and `TicketInfo`/`TicketMapJSON` contracts.
- **Lead wakefulness & mailbox delivery invariant:** A parked idle Lead must still receive peer mail, user chat messages, dashboard opens, cron wakes, and child reports cleanly via `LeadMailbox.WatchParked` + transparent unpark without dropping messages or losing session identity/inbox/whiteboard state. Verify `ListeningMarker` expectations for parked Leads before omitting any marker file.
- **Watcher callback invariant:** Shared refcounted `wsdirwatch` callbacks must remain strictly non-blocking (`watch.go:35-37`), and stopping one subscriber must never break sibling subscribers on the same path or ancestor.
- **Testing policy:** Routine Go tests run on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run routine `go test` locally on Windows due to AhnLab V3. The standing exception for Windows-only Win32 tests applies to the native `wsdirwatch` watcher check below, which runs locally via `ws/exec.locked(...)`. Follow `ai-docs/manuals/testing.md`.

## Prior Art

- `agents-plugin-tool/internal/wsagent/worktree_snapshot.go#L16-L59,L134-L139` — `WorktreeChildrenSnapshot` reading cached `worktreeRoot`/`worktreeCwd` from `r.closedIndex[id]` with 0 `EvalSymlinks` and 0 unparking.
- `agents-plugin-tool/internal/mcp/lead_mail_parked.go#L31-L132` — shared `LeadMailbox.WatchParked` loop already used for parked sessions.
- `agents-plugin-tool/internal/wsdoc/tickets_map.go#L318-L357` — existing `evictTicketMapRoots` pattern to extend to `ticketCache.dirs` (`ticketDoc.Terms` are compacted instead of evicted, `(3624)`).
- `agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L182-L206` — existing `evictConfigSnapshotLocked` LRU eviction path.

## Prior Decisions

- 0e45d2063030 (2026-12-10, commit): "Keep these records resident during restart so already-reported children still close rather than park." — bearing: constrains
- 0fe68f706dc0 (2026-12-08, commit): "Watch ancestors from the filesystem root down with a bounded depth and reverse cleanup on partial admission failure." — bearing: constrains
- 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m (2026-12-03, Decisions): "15m (`900s`) lead auto-parking default and `idleNow()` / `keepsAwakeLocked()` semantics remain unchanged." — bearing: constrains
- 55fb1bc6d234 (2026-12-04, commit): "Use resident conversation inspection and cached exec counts for active child summaries; do not call conv(), rehydrate parked children or add storage operations." — bearing: supports
- 4bc6b5a34e7e (2026-11-22, commit): "a plain listing racing root eviction must not republish its documents" — bearing: constrains
- 3cbd752a746f (2026-11-27, commit): "Use Runner.resident() for non-waking status/bookkeeping reads and Runner.conv() only where waking is intended" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdoc, wswhiteboard, wsdirwatch, wsconfig, wsagent, wsdashboard, wslive and mcp files named in Phase 1 |
| scope.surface | cross-module | Start/StartFile, TicketInfo/TicketMapJSON, HostedSlot and ParkedMailWatcher contracts cross package boundaries |
| scope.new_public_symbol | yes | Dashboard-to-runner wake hook for the session page route (`(3655)`); other entry points are preserved |
| scope.new_type_contract | yes | Existing parkability, occupancy, watcher sharing and ring ownership behavior changes |
| scope.test_surface | existing | wsconfig/ram_snapshot_test.go, wsdirwatch/watch_windows_test.go and wsagent/lead_idle_timeout_test.go under agents-plugin-tool/internal/ |
| complexity.reuse_points | confirmed | WorktreeChildrenSnapshot cached bindings, WatchParked shared wake loop and evictTicketMapRoots |
| complexity.side_effect_risk | high | Changes concurrent watcher shutdown, conversation residency and ring retention |
| risk.correctness | high | Lost wakes or cleared reusable terms can corrupt delivery or map recomputation |
| risk.fit | moderate | Several cache and lifecycle changes span eight packages in one phase |
| risk.test | high | Linux race tests cannot execute Windows native watcher cancellation behavior |
| risk.security_or_contract | high | Preserve mailbox delivery, worktree release admission and cross-version persisted state |

## Phases

### Phase 1: Fix `wsdoc` & Whiteboard Heap Leaks, Deduplicate `wsdirwatch`, Fix Parked Worktree Scan/Unpark, and Enable Idle Lead Auto-Parking + Lazy `PinRing` (T0)

1. **`wsdoc` substring-pinning leak, `ticketCache` LRU, `Terms` compaction, and `SharedFolderCache` byte cap (`internal/wsdoc/tickets_cache.go`, `tickets.go`, `frontmatter.go`, `tickets_map.go`, `internal/wswhiteboard/folders_cache.go`):**
   - Use `strings.Clone` for every raw-text-backed substring retained on `TicketInfo` (quoted scalars already copy in `frontmatter.go#L77-L128`) in `readTicketFromBytes` / `frontmatterFromText` / `ticketPhases` / `blockedHeadings` / `ticketRouteFacts`, including frontmatter list values and nested map keys and values, so backing `string(raw)` markdown files are immediately eligible for GC.
   - Bound `ticketCache.dirs` with an LRU entry/dir cap so `.done/` and `.dropped/` queries across worktrees do not pin unbounded entries forever. Keep the per-directory `stripped` counter guard (4bc6b5a34e7e) and never reset it on eviction. Never evict directories under the tracked map roots (`ticketMapState.roots`, at most `ticketMapRootCap = 4`), so a changed-corpus rebuild re-reads only changed files.
   - Compact `ticketDoc.Terms` when `buildTicketDoc` returns: replace the `map[string]*termStat` and its `tmSlabChunk` slab tails with an exact-size term slice sorted by term, and adapt `buildVocab` / `buildStats` and other `Terms` readers to it, keeping map output byte-identical (`(3624)`). Bound `ticketRefCache.files`. Existing map-root eviction already clears cached docs and closed refs for evicted roots, but retains plain `TicketInfo` (`tickets_map.go#L318-L357`); unchanged files reuse cached docs (`tickets_cache.go#L160-L175`), so changed-corpus rebuilds keep reading terms from cached docs, never by re-reading files.
   - Enforce a bounded byte cap (in addition to board count) on `wswhiteboard.SharedFolderCache` per `performance.md` Rule 1.
2. **`wsdirwatch` canonical-path refcounting & `wsconfig` 32-dir hot watch LRU (`internal/wsdirwatch/watch.go`, `watch_windows.go`, `internal/wsconfig/ram_snapshot.go`):**
   - Refcount and deduplicate underlying platform directory watchers by canonical directory path so shared ancestors (`D:\`, `D:\Workspace`, etc.) and repeated callers share a single OS watcher handle/goroutine with fan-out non-blocking callbacks and clean release on last unsubscribe.
   - A pooled watcher serves a subscriber only when its notify filter covers that subscriber's mode. Ancestor watches see only directory-name changes and leaf watches see all entry changes (`watch_windows.go#L94-L137`), so either key the pool by (canonical directory, mode) or upgrade a shared watch to the wider mode. `StartFile`'s file-name filters stay per subscriber, and Darwin `StartFile` keeps its per-file handle. Keep root-down ancestor arming and reverse cleanup on partial admission failure (0fe68f706dc0).
   - Cap active `wsdirwatch` watchers in `wsconfig.snapshots.dirs` to a hot LRU of 32 directories, letting evicted cold directories revalidate on demand via `configRevalidate`. The existing 2s re-arm of an unhealthy directory (`ram_snapshot.go#L146-L147`) counts against the cap, and re-admitting an evicted directory drops its old trusted snapshot state before trusting it again.
3. **Parked worktree occupancy cache & non-unparking read path (`internal/wsagent/runner_park.go`, `worktree_release.go`, `children.go`, `internal/mcp/worktree_release.go`):**
   - Update `boundParkedConvs` to read already-cached `worktreeRoot`/`worktreeCwd` from `r.closedIndex[id]` (falling back to `canonicalBinding` once only when empty and caching the result).
   - Separate read-only occupancy queries (`mcp/worktree_release.go:295`, which includes the MCP `worktree.remove` pre-check, and `wsagent/children.go:315`) so they never call `r.unpark(rec.ReplyID)`. Reserve `r.unpark` for mutating lifecycle transitions: `CheckoutReleased`, forced release, and `DeleteIdleWorktree`.
   - `DeleteIdleWorktree` (`worktree_delete.go#L32-L135`) stays mutating because it closes bound records, including Leads, after removal. It checks for busy sessions without waking anything and wakes parked bound records only after a successful removal. After removal it re-lists bound records (resident and parked) before closing, so a record woken by mail or a page open during removal is closed too, not left open on the removed checkout; the release recorded by `noteCheckoutRelease` (`worktree_delete.go#L105`, `worktree_release.go#L130`) refuses any later start on it.
   - `ActiveChildrenInWorktree` keeps its release-marker, retired-holder and dead-process refreshes; do not replace it with `WorktreeChildrenSnapshot`, which skips them.
4. **Idle Lead auto-parking, lazy `wslive.PinRing`, and right-sized `auditCapture` (`internal/wsagent/runner_park.go`, `runner_startup.go`, `runner_conversation.go`, `audit_capture.go`, `internal/wsdashboard/live_hosted.go`, `internal/wslive/ring_store.go`, `internal/mcp/lead_mail*.go`):**
   - Allow `recordParkable` / `coldParkable` to park idle Lead sessions (no `HolderID`, no running process, no open/held/durable turn, no pending compaction/quota/queued/mail/reports, no active non-parkable children, inactive >= 24h or cold at boot) without adding any persisted field to `registration.json`. Watch parked Leads via `LeadMailbox.WatchParked` and transparently unpark on opening the Lead's own session page, user send, incoming mail, cron wake, or child report (verifying `ListeningMarker` contract).
   - Lead parking runs after the unchanged 15-minute harness sleep and never while an idle-compaction nudge timer is armed; the 24h clock is `lastActive(rec)` (`(3631)`). Exclude Leads from `sweepParkedExpiry` / `expireLater` (`(3632)`). Parked Leads hold no listening marker. Only opening that Lead's own session page or sending to it unparks it; board and index renders never unpark (`(3633)`).
   - **Eligibility (`(3653)`, `(3654)`):**
     - Add a Lead park predicate beside `childWaitingLocked`, used by `parkEligibleLocked` and `coldParkable`.
     - Follow `ParentLead` as well as `ParentConversation` edges in `hasOpenChildLocked` and in `coldParkable`'s parent propagation.
     - Archived Leads park and stay archived; companion Leads never park.
     - The `(3631)` nudge-timer check (`c.idleNudge.timerC == nil`) is new code.
   - **Presentation:** a parked Lead keeps its Lead projection: `asleep` or `archived` lifecycle, `IsChild=false`, not `Closed`. Today `parkedState` forces `IsChild=true` / `child_waiting` (`runner_park.go#L316-L322`), `maybePark` overwrites the lifecycle with `child_waiting` (`runner_park.go#L414`), and `SessionMeta` reports `Closed=true` for any record held without a running conversation (`runner_operations.go#L546-L576`, served by `Get` at `runner_operations.go#L18-L36`).
   - **Wake and re-park (`(3655)`):**
     - Add the dashboard-to-runner wake hook on the session page route. Unpark records an in-memory wake time, and re-park waits 24h after max(`lastActive(rec)`, last wake).
     - Serialize the mailbox watch hand-off. The resident `LeadMailbox.Watch` stop, which clears the marker, completes before parked registration. An unpark's new watch starts only after its parked registration stops.
     - This ordering keeps an old watch's clear from removing a newer watch's marker; both use the daemon PID (`lead_mail.go#L129-L131`).
   - **Boot input safety and resident-only readers (`(3656)`, `(3657)`):**
     - A quiet Lead parks at boot regardless of age, but a Lead with undrained inbox entries stays resident.
     - `CronHeld` answers for parked records from the parked record's inbox on demand.
     - Audit every resident-only reader (`r.resident` / `r.convs` lookups) a Lead reaches. At minimum: `OpenTopLevelLeads` (`runner_operations.go#L126`), caller backend discovery, compaction-mode discovery, and the companion paths named in `(3654)`.
     - Make each reader either read the parked record or wake intentionally, and list the inventory with per-reader handling in the Result.
   - Remove unconditional `wslive.PinRing` from `Daemon.OpenHostedSlot` for idle/boot sessions; pin rings lazily on active turn/append/view and unpin on idle stop/park under a bounded LRU byte/session cap per `performance.md` Type 1. No ring LRU exists today, so the cap is new code.
     - **Pin-dependent readers:** inventory the readers that treat an unpinned ring as absent or eligible: `wsagent/supervisor.go#L876`, `wsalarm/watcher.go#L56`, the companion director, the away and brain-unread paths, and `wsdashboard/insights_backfill.go#L46`. For sessions pinned today, keep each reader's current result: give it an explicit pin lease while it needs RAM state, or show that its unpinned path is equivalent.
     - **Appends:** pin before a turn's first append so appends keep the held-open segment writer; unpinned appends write one `.json` file per entry.
     - **Unpin/re-pin ordering:** serialize unpin and re-pin per directory, because unpin removes the `ringPins` entry before closing the writer (`ring_store.go#L235`).
   - Right-size `newAuditCapture`'s initial `chan auditItem` buffer (currently 4,160 slots = ~35 MB across processes) while preserving `auditPendingBytes` backpressure and burst delivery guarantees. Keep the 4096 + 64 admission bound and shrink only idle storage (`(3634)`).

Verification:

- Go unit, leak/alloc, and `-race` tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`:
  - From `agents-plugin-tool/`: `go test -race -timeout=60m ./internal/wsdoc/... ./internal/wsdirwatch/... ./internal/wsconfig/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wslive/... ./internal/wswhiteboard/... ./internal/mcp/...`
  - Memory regression test (`internal/wsdoc`): parsing large markdown files into `TicketInfo` does not retain backing raw buffers (verified via `runtime.GC` + `runtime.ReadMemStats` or a string backing check; `runtime.AddCleanup` requires Go 1.24+, above the module's `go 1.23.0` baseline in `agents-plugin-tool/go.mod`), `ticketCache.dirs` evicts beyond LRU cap, a built `ticketDoc` retains no term map or slab tail (exact-size sorted term slice), `TicketMapJSON` output is byte-identical to the pre-change encoding on a fixed corpus, and a changed-corpus rebuild after editing one ticket re-reads only that file (unchanged files are not reopened). Also check:
    - Frontmatter list values and nested map strings do not pin raw buffers.
    - A `ticketCache` directory under a tracked map root is never evicted, and the `stripped` guard still blocks republish after root eviction.
    - `ticketRefCache.files` evicts beyond its cap, and an evicted closed ref resolves again on the next lookup.
    - `SharedFolderCache` evicts boards past its byte budget, and an evicted board reloads correctly.
  - Watcher deduplication test (`internal/wsdirwatch`, `internal/wsconfig`): starting 20 nested watches under a shared ancestor tree creates 1 underlying platform watcher per unique (directory, mode) pair, or one upgraded watcher per directory (not O(depth × N)). Also check:
    - Unsubscribing one subscriber keeps sibling callbacks firing.
    - Per-subscriber `StartFile` name filters still deliver only their own file's events.
    - `wsconfig` caps live watchers at 32 while still detecting edits in evicted dirs on next read.
    - An unhealthy-directory re-arm counts against the cap, and re-admission does not trust stale snapshot state.
  - Native Windows watcher check (`internal/wsdirwatch`, local `ws/exec.locked(...)` under the Win32-only exception): the final unsubscribe of a shared watcher returns promptly and closes its directory handle and ends its watcher goroutine (goroutine count returns to baseline; optionally the number of locked watcher goroutines returns to its prior value), while a sibling subscriber stopping first leaves the shared watcher running. Do not assert an OS thread count: `startWindowsWithHooks` defers `runtime.UnlockOSThread()` (`watch_windows.go#L109-L110`), so the thread returns to Go's pool rather than exiting.
  - Occupancy regression test (`internal/wsagent`, `internal/mcp`): read-only worktree occupancy check across 200 parked conversations performs **0** `EvalSymlinks` calls and leaves all parked children parked (`unpark` count == 0). Also check:
    - The query returns exactly the parked conversations bound to the target by root or cwd, and excludes unrelated bindings.
    - Release admission still refuses an occupied checkout.
    - `CheckoutReleased`, forced release and `DeleteIdleWorktree` still wake bound parked records, in `DeleteIdleWorktree`'s case only after a successful removal.
    - A parked bound record woken by mail during `DeleteIdleWorktree`'s removal is closed with the checkout-released refusal rather than left open.
  - Lead auto-park & lazy `PinRing` tests (`internal/wsagent`, `internal/wsdashboard`, `internal/wslive`): a quiet Lead parks at boot regardless of age (`(3656)`) and a resident Lead parks once 24h idle; a parked Lead wakes cleanly on mail, user send, own-page open, cron wake and child report without dropping messages; idle sessions do not retain loaded ring contents without bound (slot opening already only pins; ring loading occurs on later read/append in `ring_store.go#L389-L410`), and `auditCapture` burst test passes with 0 dropped items under right-sized buffer.
  - Lead parking edge tests (`internal/wsagent`, `internal/mcp`, `internal/wsdashboard`, `internal/wslive`):
    - **Expiry and timers:** a parked Lead past `agent.child_waiting_days` is neither expired nor woken by `sweepParkedExpiry`; a resident Lead past `agent.child_waiting_days` is not expired by `expireIfDue`; a Lead with an armed idle-compaction nudge timer does not park.
    - **Eligibility:** a Lead with a resident `ParentLead` child does not park; an archived Lead parks and still renders archived; a companion Lead never parks.
    - **Presentation and wake:** a parked Lead renders `asleep` or `archived`, `IsChild=false`, not `Closed`, in board/index rows and `SessionMeta`. A board/index render leaves parked Leads parked. Opening the Lead's own session page unparks it and restores its listening marker, and the woken Lead stays resident until 24h after the wake. Parking and unparking in quick succession leaves exactly the newest watch's marker.
    - **Boot input:** a Lead with undrained inbox entries stays resident at boot, and a one-shot cron schedule delivered before a restart does not re-fire for a parked Lead.
    - **Rings:** pin-dependent readers return the same results for an idle session before and after lazy pinning, and an unpin racing a re-pin never loses an append.
  - Audit burst envelope (`internal/wsagent`): against a stalled sink, 4,096 queued lines are admitted with `refused == 0`, and the next line is refused exactly as today.
  - Record executed tests, warnings, skips, and results.


## Resolution (2026-12-12)

Dropped per owner directive (2026-12-12 21:53 KST). Portions (wsdoc strings.Clone, ticketCache dirs LRU, auditCapture pointer channel) already landed via HF5-HF6; remaining items will be re-evaluated one-by-one from live measurements.
