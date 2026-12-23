---
title: v0.56 업그레이드 단절 구간 종료 실패 및 가둠 경로 전수 제거
related:
  261221-bug-cutover-one-step-reconcile-io-and-floor-safety: prior cutover overhaul whose survivor traps this ticket eliminates
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a900e5e356caa5bb
sage-review-completeness-reviewed: a900e5e356caa5bb
completed: 2026-12-23
---

# Eliminate v0.56 Upgrade Cutover Shutdown Failures and Dead-End Traps

## Background

Caller-reported `v0.56.0` production P0 incident (2026-12-23; supplied context, not independently reproduced): a Windows user upgrading to `v0.56.0` was trapped in an OK-only modal (`"Werkschaft 0.56.0 업그레이드를 시작할 수 없습니다 / 이전 버전 세션의 일부 기록을 확인할 수 없습니다. 원래 세션을 완료하거나 닫은 뒤 다시 시도하세요."`) with zero in-app recovery; manual `ws-mcp` termination and relaunch unblocked the upgrade.

Source-verified identical refusal-to-modal chain across shipped `v0.56.0` (`v0.56.0` / `origin/main` `6f8590f735d2`) and the cited `develop` snapshot (`60517203a069`, not the current branch tip): Go `ErrCutoverRecordsUnresolved` -> `cutover_records_unresolved` (`agents-plugin-tool/cmd/ws-mcp/proxy.go:663`, `agents-plugin-tool/internal/wsdashboard/holder_cutover.go:31-42`) -> `agents-plugin-tool/desktop/electron/daemon-connect.cjs:26,36,42-46` -> `agents-plugin-tool/desktop/electron/runtime-manager.cjs:478-487,529` `handleUnresolved()` -> `agents-plugin-tool/desktop/electron/main.cjs:814-822` OK-only `dialog.showMessageBox` (`agents-plugin-tool/desktop/electron/i18n.cjs:203-204,214`).

All 6 audited trap classes survive `261221-bug-cutover-one-step-reconcile-io-and-floor-safety`:

1. **Pre-/post-consent OK-only traps:** `handleUnresolved` (`runtime-manager.cjs:478-487,529`) blocks pre-consent without offering stop; 11 `abortCutover` call sites (`runtime-manager.cjs:522-644`; handler `489-514`) emit OK-only loops pinning the old daemon or looping Recovery Retry (`main.cjs:658-664`).
2. **Single-PID proof-or-nothing termination** (`cutover-process.cjs:718-740,782,982`; `wsholdergo/identity_windows.go:63-122`): kills only one verified listener daemon PID on Desktop or holder PID without children on Windows; misses detached Go holders/children, CLI MCP-stdio `ws-mcp` processes, Python legacy holders (`wsholder/preflight.go`), and fails closed when owner/instance proof is unavailable or access-denied / AV/PowerShell timeouts prevent verification (`cutover-process.cjs:27-28,464-512,982-1048`). A hung/deaf daemon can already reach verified single-instance termination through owner reproof; an observed graceful shutdown plus positive listener vacancy is also supported (`cutover-process.cjs:970-1048`).
3. **Stop-before-stage ordering & consumer-kill/Ack paradox:** `daemon_start.go:212-238` runs stop+quiescence before stage; after Desktop kills the prior consumer daemon, Go's default stop still demands original-consumer Ack (`holderhub/cutover_stop.go:515-516,592-596,651-762`) unless narrow env+`0.55.x`+BinaryHash proof matches (`holder_cutover_stop.go:39-63`, `cutover_stop.go:128-157,862`); `holderhub/cutover_quiescent.go:110` refuses dead-pending records; `holder_cutover.go:50-68` and `holder_cutover_start.go:189-206` classify generic/transient failures as unresolved while preserving active-holder and running-exec classes; opt-in failures become `ErrCutoverRecordsUnresolved`.
4. **Permanent corruption/remnant traps:** even with zero live processes, a malformed/future/unstable cutover-candidate session record (`holder_cutover_records_plan.go:20-24,58-64,82-163,241-300`), corrupt/truncated `daemon-cutover-intent` (`daemon_start.go:136-140`, `holder_cutover_recovery.go:57-62,273-366`), unreadable/malformed `daemon-minor-floor` (`minor_floor.go:129-203`, absent `reason` field for unclassified errors via `proxy.go:660-676`), corrupt/orphaned `hosted_exec` DB/sidecar (`execjob/hosted_preflight.go:59-60,91,202-210,236-301`), or legacy Python holder file (`wsholder/preflight.go:47-91`) permanently blocks cutover.
5. **Installer, updater & quit blind spots:** NSIS `agents-plugin-tool/desktop/installer/bridge.nsi:55-56,598-665,1737-1761` kills only `werkschaft-desktop.exe` (`:634`) and never cleans up `ws-mcp*.exe` on install or uninstall; `shell-updater.cjs` `preDrainDaemon` installs anyway on drain error; ordinary Full Quit (`close.cjs:290-338`, `runtime-manager.cjs:921-974`) has zero OS-kill fallback for hung daemons; `_quitCutover()` (`runtime-manager.cjs:588`, `main.cjs:1099-1103`) exits Electron without stopping a detached daemon, so a surviving daemon can remain alive (`runtime-manager.cjs:375-379`, `main.cjs:1099-1103`).
6. **Hardcoded minor checks & opaque diagnostics:** `holder_cutover_start.go:16,115-124` hardcodes `0.56` and `cutover_stop.go:141-143` hardcodes `0.55.x` (breaking `0.56 -> 0.57` once floor >= `0.56`); Desktop maps unresolved-record sub-causes to a single localized message (`runtime-manager.cjs:480`, `daemon-connect.cjs:26`).

Source checks (2026-12-23, current tree): the state names in confirmed Decisions (6685)/(6688) refer to existing files `daemon-minor-floor` (plain text; `agents-plugin-tool/internal/wsdashboard/minor_floor.go#L12-L15`, `#L129-L141`) and `daemon-cutover-intent` (`agents-plugin-tool/internal/wsdashboard/holder_cutover_recovery.go#L44`), not JSON-named files. Starter JSON omits `reason` for unclassified errors (`agents-plugin-tool/cmd/ws-mcp/proxy.go#L659-L676`). Active holders and running hosted-exec rows remain consent-requesting classes (`agents-plugin-tool/internal/wsdashboard/holder_cutover.go#L50-L68`). The 11 abort call sites are `agents-plugin-tool/desktop/electron/runtime-manager.cjs#L522-L644`; their notice sink has one OK button (`agents-plugin-tool/desktop/electron/main.cjs#L814-L822`). Existing Desktop suites are under `agents-plugin-tool/desktop/test/`, including `runtime-manager.test.cjs`, `cutover-process.test.cjs`, `close.test.cjs`, and `i18n.test.cjs`. The named related predecessor is done (completed 2026-12-22); its Result leaves native Windows/V3 acceptance to the lead.

Historical verification: `git diff 6f8590f735d2 60517203a069 --` over the cited cutover Go files, Electron directory and NSIS script shows only unrelated additions in `cmd/ws-mcp/proxy.go` (connection cwd/workflow options near line 810) and `internal/wsdashboard/daemon_start.go` (board execution state near line 650). All cited refusal, stop, corruption, floor, Desktop and installer branches are unchanged between those revisions. `git rev-parse v0.56.0^{commit} origin/main` resolves both to `6f8590f735d26ecced3cd1d6cd500c5aa04275f0`; `develop` currently resolves to `6789f0e30dc2`, so the comparison is explicitly against the cited snapshot. The incident narrative and `p1033` §3 discussion are caller-supplied context, not independently verified runtime/discussion evidence.

## Decisions

- **(6684) Single-consent automatic escalation ladder + extreme-exception force-reset & hung Full Quit recovery:** Remove ALL OK-only upgrade dead-end modals (`handleUnresolved`, `abortCutover`). Route pre-consent cutover blockers through the single user consent prompt ("세션 종료 후 업그레이드"); once consented, execute an uninterrupted automatic escalation ladder: graceful HTTP/RPC stop -> verified targeted stop -> on any failure/stall/missing proof/unresolved error, automatically enumerate and force-terminate all same-user `ws-mcp` / `ws-mcp-dashboard` / holder / legacy process trees (reboot-equivalent, strictly excluding the initiating starter process and its launcher ancestry) -> verify 0 live survivors -> automatically launch and reload the new version. Display an interactive error dialog ONLY on extreme OS-level termination refusal (e.g., UAC/elevation/access denied), showing concrete sub-cause and surviving PIDs/process info plus an explicit "Force-stop all ws-mcp & Retry" action button. Also add an explicit force-kill recovery action to ordinary Full Quit (`close.cjs`) when graceful `/shutdown/all` fails or hangs.
  - *Rejected:* (b) requiring a second confirmation dialog before force-terminating after initial upgrade consent.
- **(6685) Automatic timestamped quarantine-aside for corrupt/remnant cutover files:** Once zero live prior-minor `ws-mcp`/holder processes are OS-verified, never fail-closed permanently on corrupt/unreadable/malformed/future-schema session records, corrupt `cutover_intent.json`, unreadable/corrupt `minor_floor.json`, corrupt/orphaned `hosted_exec` files/sidecars, or legacy Python holder descriptors/directories. Automatically move offending files intact (never delete) into a timestamped quarantine backup directory under the state dir with a structured audit log entry, recompute/re-initialize state cleanly, and complete the upgrade/startup.
  - *Rejected:* (b) interrupting upgrade with an extra confirmation modal before quarantining corrupt files.
- **(6686) Minimal `v0.56.1` emergency hotfix release train off `v0.56.0` + merge back to `develop`:** Deliver this P0 fix via a minimal `v0.56.1` emergency hotfix branched off `v0.56.0` (`6f8590f735d2`, optionally including already-verified `wrapHold` stability fix if clean) and merge back to `develop`, keeping unvalidated `develop` feature work (Workflow Mode, etc.) on `v0.56.2`.
  - *Rejected:* (b) bundling all current `develop` changes into `v0.56.1`.
- **(6688) Ticket placement, Compatibility Tier T0, and p1033 §3 technical defaults (Owner-confirmed `ok`):** Standalone `bug` ticket `261223-bug-v056-cutover-deadend-trap-elimination` with 2 sequential phases (Phase 1 Go cutover engine + quarantine + minor generalization + structured diagnostics; Phase 2 Electron Desktop + Full Quit recovery + NSIS cleanup + 6 mandatory native Windows V3 acceptance scenarios); **Compatibility Tier T0 (transparent)** — additive optional diagnostic fields on starter JSON (`cmd/ws-mcp/proxy.go`, ignored by older `0.56.0` Electron `daemon-connect.cjs`), separate quarantine backup directory (unread by older `0.56.0` Go binaries), dynamic runtime minor checks preserving existing `minor_floor.json` and `cutover_intent.json` formats, no `/mcp` hello, MCP tool, or minor-bump T3 change; plus `p1033` §3 technical defaults: NSIS `bridge.nsi` terminates `ws-mcp*.exe` trees on uninstall and install-dir locked-file fallback while preserving ordinary same-minor unlocked worker isolation, dynamic minor crossing verified for `0.56 -> 0.57`, transparent sub-cause/surviving-PID logging, and 6 mandatory native Windows (V3) pre-ship acceptance scenarios.
  - *Rejected:* bundling this P0 fix into any other ticket, a T3 minor-bump/`/mcp` hello-breaking compatibility change, or deferring the Phase 2 NSIS/Desktop traps to a follow-up ticket.

- **(6730) Escalation census follows confirmed (6684), not the predecessor minor-only proof gate:** During a consented minor-crossing failure, force-stop and zero-survivor verification cover all same-user named ws-mcp/dashboard/verified holder and child trees, including current-minor processes, excluding the initiating starter and launcher ancestry. Ordinary same-minor reloads remain isolated as required by (6688) and the worker-isolation constraint.
  - Citation: (6684) explicitly requires all same-user process trees and lists only starter/ancestry exclusions; the minor-only alternative would leave survivors and defeat that confirmed reboot-equivalent recovery.
  - Supersedes: predecessor minor-only/proof-required refusal gates in 762689592138 and e432a8fa7dd3 only for the consented escalation path.

- **(6731)=b (Owner confirmed 2026-12-23): Evidence-based floor recovery with an actionable forward-version exception.** Automatically quarantine and reconstruct a corrupt/unreadable `daemon-minor-floor` when the historical highest minor can be established from trusted sources; never lower that established fence. If the historical highest minor is genuinely unknowable from any trusted source, refuse candidate admission and present clear, actionable forward-version recovery guidance. This explicitly narrows (6685) automatic boot for unrecoverable floor provenance; zero surviving processes alone is not compatibility evidence.
  - **Rejected:** (a) resetting to the candidate minor plus available evidence while accepting loss of an unknowable previously higher floor; silently resetting an unknown floor to zero.

- **(6732) Preserve corrupt SQLite payloads as raw quarantine artifacts before retiring effective entries.** File-only moves are insufficient because authoritative malformed/future-schema session records also reside in SQLite. After floor commitment, preserve raw affected rows intact in timestamped quarantine, then transactionally retire only those effective entries, preserving healthy rows and restart idempotence. Coordinate hosted-exec database and sidecars as one consistent set.
  - Rejected: moving registration files alone, which leaves blocking authoritative rows in place. Technical autonomous design-review fix; see `internal/wsmeta/holder_preflight_candidates.go:136-138` and `internal/wsdashboard/holder_cutover_records_plan.go:131-142` under `agents-plugin-tool/`.
- **(6733) Keep floor admission fenced throughout quarantine and reconstruction.** Preserve the original fence until a verified backup exists, then atomically replace it with the trusted reconstructed floor; never expose a missing-floor admission window. Genuinely unknowable provenance retains fail-closed evidence and actionable forward recovery under (6731). Apply recovery to both Ensure early checks and locked StartDaemon admission.
  - Rejected: moving the floor away first, because `minor_floor.go:132-133` treats absence as legacy state. Technical autonomous design-review ordering fix.
- **(6734) Emergency release precedence follows (6686).** The AGY default-on ready ticket `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` must synchronize its release target with the confirmed minimal v0.56.1 train; it is no cutover implementation prerequisite.
  - Citation: Owner-confirmed (6686) excludes unvalidated develop features from v0.56.1. Retaining both conflicting release commitments loses to that explicit release decision. Announced autonomous design-review fix; sibling edits belong to its owning lead.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation Conventions manuals** (from `AGENTS.md`): `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/windows-dogfood.md`.
- **Compatibility tier:** must remain T0–T2 (target T0; no T3 minor bump, no `/mcp` hello break, no `daemon-minor-floor` format break).
- **Worker isolation preservation:** ordinary same-minor live daemon reloads (`0.56.x -> 0.56.y`) MUST continue preserving active holder/worker isolation; full tree force-kill escalates ONLY during consented minor-crossing cutover failure, explicit user-confirmed hung Full Quit force-kill, NSIS uninstall, or NSIS locked-install-dir fallback.
- **Process-kill safety boundary:** enumerate and terminate ONLY same-user `ws-mcp` / `ws-mcp-dashboard` / verified holder & child trees (never unrelated processes; strictly exclude the initiating starter PID and its launcher ancestry).
- **Floor recovery exception (6731):** Preserve the highest trusted historical minor; automatic quarantine does not authorize downgrade admission. When no trusted source establishes the historical fence, provide actionable forward-version recovery instead of candidate boot.
- **Quarantine safety:** move intact into a timestamped backup directory with audit log; never silently delete user session/store data.
- **Corporate AV (AhnLab V3) performance constraint:** preserve `O(active)` SQLite-backed preflight (no regression to full-disk orphan scan); avoid brittle PowerShell/Add-Type/Get-FileHash single-shot timeout traps under 10–100x Windows syscall latency.
- **Testing constraint:** obey `ai-docs/manuals/testing.md` unified wait criteria (`wstestutil.Wait*`, no new raw `time.Sleep`/fixed sleeps) and OS/CI parity guards. Never hardcode machine-specific host names.

## Prior Decisions

- 261221-bug-cutover-one-step-reconcile-io-and-floor-safety (2026-12-22, Result): "The locked successor stages a read-only recovery plan, records intent and commits the T3 floor before writable reconciliation." — bearing: constrains
- 762689592138 (2026-12-21, commit): "Default StopPriorMinorHolders API and every prior refusal are preserved without proof." — bearing: superseded by (6684)/(6730) for consented automatic escalation only
- e432a8fa7dd3 (2026-12-21, commit): "freshInstance accepts owner==proof OR (vacant AND gracefulShutdownObserved AND healthLostObserved AND lastAuthorizeMode=='reproof')" — bearing: contradiction-candidate
- 3344627f0198 (2026-12-21, commit): "safeguard cutover point-path registration reads and repairs" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Both phases name Go engine, Electron, NSIS and test files under agents-plugin-tool/. |
| scope.surface | cross-module | wsdashboard, holderhub, execjob, wsholdergo and Desktop starter JSON consumers. |
| scope.new_public_symbol | unknown | Phase 1 names no final exported API for enumeration, quarantine or diagnostics. |
| scope.new_type_contract | yes | Phase 1 adds optional starter JSON sub_reason, survivor and quarantine diagnostics consumed by Phase 2. |
| scope.test_surface | existing | agents-plugin-tool/desktop/test/{runtime-manager,cutover-process,close,i18n}.test.cjs; existing Go cutover suites. |
| complexity.reuse_points | confirmed | Existing CutoverReason, stopPriorMinorHolders, firstHolderCutoverCrossing, preDrainDaemon and Full Quit seams. |
| complexity.side_effect_risk | high | Force-termination and state quarantine affect live processes and durable recovery state. |
| risk.correctness | high | OS zero-survivor proof, Ack durability and floor-before-reconciliation ordering must agree. |
| risk.fit | high | New escalation intentionally broadens the previous proof-gated stop and corruption-refusal behavior. |
| risk.test | high | Six native Windows V3 scenarios plus cross-platform process ownership and corruption cases. |
| risk.security_or_contract | high | Same-user tree enumeration, ancestry exclusion, diagnostic redaction and T0 compatibility require validation. |

## Phases

### Phase 1: Go Cutover Engine — Decoupled Termination Ladder, Quarantine-Aside, Minor Generalization & Structured Diagnostics

Concrete behavioral deliverables covering every Go trap class (A1–A5, B1–B5, C, D, E, G):

1. Decouple stage/reconcile from fragile stop/Ack ordering (`daemon_start.go:212-238`): once the (6730) OS census verifies zero in-scope survivors, allow staging/reconciliation without requiring original-consumer Ack (`holderhub/cutover_stop.go:515-516,592-596,651-762`) or brittle env/`0.55.x`/hash proof (`holder_cutover_stop.go:39-63`, `cutover_stop.go:128-157,862`).
2. Implement reboot-equivalent same-user process-tree enumeration & verified termination for consented cutover (Go `wsproctree` / Windows & POSIX process-tree kill covering `ws-mcp`, `ws-mcp-dashboard`, Go holders + child process trees / `exec.locked` jobs, CLI MCP-stdio `ws-mcp`, and legacy Python holders from `wsholder/preflight.go`; excluding self/ancestry), invoked automatically on graceful/targeted stop failure, Ack stall, unauthenticated/indeterminate holder, or transient live-writer race, with bounded internal retries and OS zero-survivor verification. Reclaim dead-pending records in quiescence (`holderhub/cutover_quiescent.go:110`).
3. Implement automatic timestamped quarantine-aside (`(6685)`) after verified 0-survivor state for corrupt/unreadable/malformed/future-schema session records (`holder_cutover_records_plan.go`), corrupt/truncated `daemon-cutover-intent` (`daemon_start.go`, `holder_cutover_recovery.go`), corrupt/unreadable `daemon-minor-floor` (`minor_floor.go`), corrupt/orphaned `hosted_exec` DB/sidecar (`execjob/hosted_preflight.go`, `hosted_cutover.go`), and legacy Python holder descriptors/dirs (`wsholder/preflight.go`), preserve affected SQLite records as raw quarantine artifacts before transactionally retiring their effective entries after floor commitment, retain healthy records, make retries idempotent, and handle hosted-exec databases/sidecars as a coordinated set under (6732). For floor quarantine, retain the original fence until a verified backup exists and atomically replace it with a trusted reconstructed floor, with no absent-floor window; integrate both Ensure early checks and locked StartDaemon admission under (6733). Log every quarantined artifact in an audit log and proceed cleanly subject to (6731): reconstruct the floor from trusted historical evidence without lowering it; if genuinely unknowable, refuse candidate admission with actionable forward-version recovery.
4. Parameterize minor-crossing version thresholds (`holder_cutover_start.go:16,115-124`, `cutover_stop.go:141-143`, `holder_cutover_recovery.go`) from the candidate binary's major.minor instead of hardcoded `0.55`/`0.56`, so `0.56 -> 0.57` and later minor transitions execute the exact same cutover & floor pipeline.
5. Preserve structured diagnostic sub-causes (`sub_reason`, surviving PIDs/images when OS refuses termination, quarantined backup path) as additive T0 fields on starter JSON (`cmd/ws-mcp/proxy.go:660-676`) and Go error logs, eliminating missing `reason` fields on unclassified failures and opaque catch-all collapses (`holder_cutover.go:50-68`).

**Verification boundary:** Go unit/integration tests covering dead-consumer Ack paradox, hung holder/child tree kill, CLI stdio `ws-mcp` survivor, dead-pending quiescence reclaim, single corrupt record / corrupt intent / corrupt floor / orphaned hosted_exec / legacy Python holder quarantine-aside (asserting files preserved in timestamped backup dir + audit log + clean boot), `0.56 -> 0.57` minor-crossing test, SQLite raw-row preservation plus effective-entry retirement/healthy-row retention and restart idempotence, coordinated hosted-exec DB/sidecar quarantine, crash injection before/after backup and atomic floor replacement proving both Ensure and StartDaemon never admit through a missing-floor gap, trusted floor reconstruction without lowering the historical fence, genuinely unknowable-floor admission refusal with actionable forward-version guidance, and T0 backward-compatibility check on starter JSON & floor/intent files.

### Result (c54a1b646fb1) - 2026-12-23

The Go starter separates graceful stop from proof of quiescence. After one confirmed minor crossing, it can stop verified same-user worker trees and proceed after the OS census proves zero survivors, without fabricating an original-consumer acknowledgement. The initiating starter and its ancestors are excluded. A stalled launcher-lock contender requires a stable identity and exact `daemon-start` argument across two observations. The helper rechecks the crossing before targeting that starter, then reacquires the original lock and checks again before the full stop. Windows access denial and ambiguous truncated macOS names cannot establish a clean census or authorize termination.

Both Ensure and locked StartDaemon enforce the historical floor. A trusted witness or verified earlier quarantine record allows atomic repair. Unknown provenance blocks admission with recovery guidance. After the floor commits, the recovery path preserves damaged session data and dead remnants in timestamped batches with an audit log. It preserves raw SQLite rows before retiring affected entries transactionally (`internal/wsmeta/holder_quarantine.go:1095–1198,1242–1405`) and treats hosted-exec databases and sidecars as one group (`internal/wsdashboard/holder_cutover_remnants.go:170–203`).

Compatibility is T0 against v0.56.0 (`6f8590f735d2`). Paths below are relative to `agents-plugin-tool/` except for the launcher.

- The old `cmd/ws-mcp/proxy.go:659–676` and new `:563–598` write the same outcome, identity and two refusal reasons. The optional fields are `sub_reason`, `survivors`, `quarantine_path` and `floor`. The old `desktop/electron/daemon-starter.cjs:62–67,121–131` selects known fields and `daemon-connect.cjs:40–46,244–259` maps the same two reasons. Running the actual old parser against synthetic success and both refusal classes gave identical results with and without additions. The new starter at `:138–152` accepts old messages without diagnostics.
- Both versions read and write `daemon-minor-floor` as a single numeric major.minor line with LF. Compare old `internal/wsdashboard/minor_floor.go:88,129–141,203` with new `:105,146–158,346–357` and unchanged `agents-plugin-wsflow/bin/ws-mcp-launcher.py:1368–1393`. The new writer rereads the physical floor before updating the witness (`:265–337`). Old binaries ignore the separate high-water witness (`:32`) and `quarantine/` (`internal/wsquarantine/quarantine.go:43`). Repair verifies the backup before atomically replacing the old file, so an interrupted repair leaves an admission fence.
- `internal/wsdashboard/holder_cutover_recovery.go` retains the v1 `daemon-cutover-intent` header, sorted IDs and counted end marker in both directions. Compare old `:47,225–237,273–366` with new `:47,229–241,277–370`. Source comparisons found identical floor parser/reader and intent writer/reader/floor parser/validator. No MCP hello, tool or database schema change. The scenario sheet entry belongs on the merge back to develop under (6686).

Final macOS verification at `c54a1b646fb1` passed 140 selected top-level Go tests across wsproctree (45), wsquarantine (9), wsmeta (10), holderhub (5), execjob (6), wsdashboard (39) and cmd/ws-mcp (26). Coverage includes `TestCutoverPOSIXPlatformCensusScenario`, the Ack and CLI survivor cases, 0.56 to 0.57, raw-row recovery, restart and crash injection at both floor admission points. `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `go vet` and Windows/amd64 test compilation passed for the applicable packages. Linux/amd64 wsproctree test compilation passed. No warnings.

The final process checks used injected synthetic tables. During earlier development an unfiltered wsproctree test run invoked the existing `TestSnapshotReadsThisProcess` and read the host process list with `ps -axo`. This exceeded the host safety restriction and was reported to the lead. It sent no signals and made no daemon calls. All subsequent process checks used targeted synthetic selectors.

### Phase 2: Electron Desktop, Full Quit Force-Kill Recovery, NSIS Cleanup & Native Windows V3 Acceptance

Depends on Phase 1 starter JSON contract and Go cutover ladder.

Concrete behavioral deliverables covering Desktop & NSIS traps (A–F):

1. Remove ALL OK-only upgrade dead-end modals (`runtime-manager.cjs:478-487,490-511,529`, `main.cjs:814-822`). Route pre-consent `cutover-records-unresolved` into the single consent flow ("세션 종료 후 업그레이드"), and upon consent run the unified automatic escalation ladder (`(6684)`): graceful HTTP stop -> targeted verified stop -> automatic same-user `ws-mcp`/`ws-mcp-dashboard`/holder tree force-kill fallback (resilient under Windows AV latency; never failing closed on missing proof or single PowerShell timeout) -> OS zero-survivor check -> automatic new-version launch & reload.
2. Extreme-exception dialog ONLY when OS-level termination fails (e.g. UAC/access denied): render detailed sub-reason + surviving PIDs/names + explicit "Force-stop all ws-mcp & Retry" action button (never OK-only). Ensure decline/failure paths (`_quitCutover` `runtime-manager.cjs:588`, `main.cjs:1099-1103`) do not silently leave a wedged daemon looping next launch without actionable choice.
3. Add actionable force-kill recovery option to ordinary Full Quit (`close.cjs:290-338`, `runtime-manager.cjs:921`) when graceful HTTP `/shutdown/all` fails or hangs (`(6684)`).
4. Harden `shell-updater.cjs` `preDrainDaemon` error handoff and update NSIS `agents-plugin-tool/desktop/installer/bridge.nsi` (`CloseRunningApp` / `un.CloseRunningApp`) to safely terminate `ws-mcp.exe` / `ws-mcp-dashboard.exe` trees (`/T`, name/PID-checked) during **uninstall** and on **install-directory file lock** during install, while preserving unlocked same-minor worker isolation.
5. Update all locales in `agents-plugin-tool/desktop/electron/i18n.cjs` with clear, transparent non-dead-end strings and update Desktop test suites (`runtime-manager.test.cjs`, `cutover-process.test.cjs`, `close.test.cjs`, `i18n.test.cjs`, etc.).

**Verification boundary:** Electron unit test suite + NSIS script lint/check + **6 mandatory native Windows (V3 AV) pre-ship acceptance scenarios**:

1. `0.55 -> 0.56.1` with active holder + dead-consumer Ack deadlock (live screenshot repro).
2. `0.55 -> 0.56.1` with concurrent standalone CLI/MCP-stdio `ws-mcp` process.
3. `0.55 -> 0.56.1` with hung/unresponsive prior daemon requiring auto tree force-kill + auto-reload.
4. `0.55 -> 0.56.1` with corrupt session record, corrupt `daemon-cutover-intent`, unreadable `daemon-minor-floor`, and legacy Python holder descriptor -> automatic quarantine-aside + clean startup when a trusted historical floor is recoverable; also verify genuinely unknowable-floor refusal with actionable forward-version recovery under (6731).
5. Ordinary Full Quit against a hung daemon -> force-kill recovery succeeds cleanly.
6. `0.56 -> 0.57` simulated minor crossing passes end-to-end.

#### Local implementation and unit verification (c54a1b646fb1) - 2026-12-23

Desktop now handles both cutover refusals with one consent, bounded recovery and automatic relaunch. OS termination failures offer a retry with sanitized survivor details. Full Quit can offer a separately confirmed force-stop after a failed or stalled shutdown. English and Korean strings, updater drain handling and NSIS cleanup changed together. The installer uses the staged helper only after confirmed lock failures. Uninstall uses the installed helper. The native test harness stubs recovery calls.

`node --check` passed on the changed CommonJS files. All 644 tests across 33 selected Desktop files passed with zero skips or warnings, including the isolated Chromium fixture, Windows packaging fixtures and static NSIS checks. The macOS run used the pinned resedit 3.1.1 dependency through NODE_PATH.

Full review covered `4354d005a45b..c54a1b646fb1`. All four independent reviewers checked the repairs after `4f93c67f1fff`. Round 2 cleared the three Important correctness findings with no Critical or Important issues remaining. Minor cleanup and two coverage gaps remain, including rollback after a partial group move and concurrent Desktop connection and watch restoration.

**All six Windows scenarios above remain required before closure and shipment.** Keep the ticket in `ready/` for the Office PC run under AhnLab V3. The Mac lacked makensis, so installer compilation and native bridge execution also remain unverified.

### Result (3304bc2c5fb0) - 2026-12-23

The Desktop, Full Quit, updater, localization and installer work described above landed on the implementation branch with the Go repairs. The combined Windows acceptance authorized under (6848)=a and (6849)=a supersedes the pending local-only status above. The two machines covered different parts of the release check.

- **Office PC, AhnLab V3, `dd3563b9cc59`** — Office reported zero-downtime native checks passing for wsmeta (28), holderhub (66), wsholdergo (15), wsdashboard (9, including all six stuck-0.56.0 first-launch cases), the three cmd/ws-mcp G1 regressions, Desktop (1,094) and NSIS 3.13 bridge-native (six variants, 16/16 checks).
- **Home ThinkPad, Windows 11 Pro 26300.10251, Defender** — Live S1–S6 ran here. The isolated Node 24.15.0 harness drove the real Desktop runtime manager with scripted consent and cookie callbacks. SHA-256 checks identified the Windows amd64 Go payloads from `v0.55.12` (`3eaa55f757e9`) and `3304bc2c5fb0` (0.56.1 and simulated 0.57.0). Each successful launch required a healthy endpoint, the expected floor and no remaining intent. Shutdown checks required zero survivors.

#### Windows image identity repair

S3 first failed at `dd3563b9cc59`. Windows kept PID 3492 alive when the publisher renamed the mapped dashboard executable. Toolhelp and the native image query still named the canonical executable. The Win32 path ended in `ws-mcp-dashboard.exe.ws-mcp-dashboard.2374073477.tmp.old`. Recovery reported success while the hung predecessor survived and the flagged launch failed.

`475759ac7561` and `30c34d287806` apply the same proof in List and Inspect. For the numeric publisher pattern under `dashboard\bin`, both image names must agree on the original directory and the drive's current device mapping on the same process handle. A directly launched aside stays excluded. Missing corroboration for a recognized candidate blocks authorization. SID, birth and ancestry checks remain in force. This is T0. The repair changes private process identity checks only, with no change to the Phase 1 readers, writers or wire formats.

`3304bc2c5fb0` added synthetic cases and the opt-in Windows running-rename fixture. On macOS 17 selected wsproctree tests passed both normally and with `-race`. TestTestwaitRatchet, TestWindowsTestStaticGuards, macOS and Windows vet and Windows amd64 test compilation passed. On the ThinkPad, Go 1.26.2 passed all 11 selected Windows tests with `WS_CUTOVER_ROTATION_NATIVE=1`, including real List and Inspect checks for both the renamed child and the directly launched lookalike. No verification warnings or skips in these checks.

#### Live acceptance at 3304bc2c5fb0

| Case | Observed result |
| --- | --- |
| S1 | A real 0.55.12 holder retained an unacknowledged exit (code 7) and a live sibling. One consent and a flagged dashboard starter cleared the orphan, holder and sibling, preserved quarantine evidence and started 0.56.1. |
| S2 | A concurrent initialized MCP stdio CLI exited during the upgrade. The owner proof was captured, the prior daemon stopped and the flagged launch succeeded after one consent. |
| S3 | The suspended predecessor (PID 18196) rotated to a locked numeric aside. Initial and last-known-good starts timed out. One consent triggered automatic recovery. Only the healthy 0.56.1 dashboard (PID 13320) remained, with floor 0.56. Total time was 5m35s, about 4.4s from consent to connection. |
| S4 | Trusted high-water evidence recovered 0.55. The malformed session row, intent, floor and legacy descriptor were preserved in quarantine. One consent advanced the floor to 0.56. With no trustworthy history, `floor_unknown` blocked fallback, preserved the floor and directed the user to install a current version without any force-stop. |
| S5 | A hung 0.56.1 daemon failed graceful Full Quit. The explicit force action stopped it, cleared the pin and watch and left zero processes. |
| S6 | Simulated 0.56.1 to 0.57.0 preserved the stale descriptor, prompted once and advanced the floor to 0.57. |

Both stuck-0.56.0 variants retained the 0.55.12 fallback, a 0.56 intent, stale registration and corrupt hosted-exec database. Separate seed, recovery and restart processes with zero live daemons between runs simulated cold startup without rebooting Windows. The 0.55 physical floor needed one consent with `proof=none`. The committed 0.56 floor recovered automatically. Both cleared stale host and holder references in SQLite, preserved the damaged database, published an endpoint, cleared the intent and restarted without another prompt or quarantine. The temporary observer counted both canonical starter names and checked the regenerated non-hosted worker row with omitted zero-valued fields.

Native NSIS 3.10 bridge-native passed six variants and 16 checks on the ThinkPad at `dd3563b9cc59`. At `3304bc2c5fb0` both production bridge installers compiled with zero warnings. Silent 0.55.12 install, 0.56.1 upgrade, unlocked same-minor replacement and uninstall all exited 0. Installed hashes, metadata and registry entries matched. Holder 19320 survived replacement and exited on uninstall. The silent fixtures used real daemon payloads and an inert executable in the unlaunched Electron slot. The run did not exercise the graphical shell. Teardown restored byte-identical exports of both HKCU keys, checked all 613 profile manifest entries including shortcuts, removed both temporary trees and confirmed zero target processes.

Full independent correctness, fit, test and performance reviews covered `4354d005a45b..c54a1b646fb1`, `fc5e02a29a95..dd3563b9cc59` and `dd3563b9cc59..3304bc2c5fb0`. The intervening `fc5e02a29a95` recorded ticket status only. The final repair received four clean large-tier receipts with no Critical, Important or escalation signals. Two minor test notes remain about canonicalizing temporary paths and isolating a native basename mismatch in one negative fixture.
