---
title: "스윕 15 세션 레일 워크스페이스 간 이동·복제 내구성·락·호환성 하드닝"
related:
  261211-feat-session-rail-cross-workspace-move: authority feature whose Sweep 15 findings (1C/17I) this ticket remediates
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 96ffcbfd32ffbb61
sage-review-completeness-reviewed: 96ffcbfd32ffbb61
completed: 2026-12-15
---

# Sweep 15: Cross-Workspace Session Move/Clone Durability, Locking, and Test Hardening

## Background

Immediate Review Sweep 15 (`8356e668325d64611dfb69362a63b9f6df955c84..6be83e9541b2df78f73c40485bd132f8dcee1590`, findings `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/bcf24630-01-findings.md`) passed its full test suite on `6be83e9541b2` but returned `outcome: fix` with **1 Critical (`C01`)** and **17 Important (`C02..C10`, `F01`, `P01`, `P02`, `T01..T05`)** findings, all concentrated in the cross-workspace session Move/Clone implementation introduced by `261211-feat-session-rail-cross-workspace-move`.

This single `xlarge` hardening ticket remediates all 18 blocking findings in one cohesive pass while preserving T0 storage compatibility with `v0.55.8`, allowing Sweep 15 to clear via targeted repair-diff re-review and stamp `PASS`.

## Decisions

- **(4290)=a (Owner confirmed via Office `(4116)=a`):** Remediate all 18 Sweep 15 findings (`C01..C10`, `F01`, `P01`, `P02`, `T01..T05`) in a single `xlarge` T0 hardening ticket (`261215-bug-sweep15-cross-workspace-move-hardening`), drafted and promoted now without holding `exec.locked`, with elevated worker execution starting right after Sweeps 12 and 13 drain (Option A priority drain).
  - *Rejected:* Splitting backend/performance/test and frontend into two sequential tickets (delays single-pass Sweep 15 ledger closure) or starting worker execution immediately before Sweeps 12/13 drain.
- **(4291)=a (Owner confirmed via Office `(4117)=a`):** For `F01`, preserve the target selection dialog and attach the shared `WsHoldConfirm` controller (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js`, `attach(el, { duration: 1500, mode: "bar", onConfirm })`, release-after-ready confirmation on pointer and Space/Enter) **exclusively to the destructive Move confirmation button** per `ai-docs/manuals/dashboard-style.md:176-189`, cancelling on mode change or modal dismissal, while keeping **Clone immediate** (single click / keyboard activation).
  - *Rejected:* Keeping single-click permanent Move retirement as an accepted disposition.
- **Authority & Compatibility Contract (`261211-feat-session-rail-cross-workspace-move`, verified against tag `v0.55.8` and `develop` `963c444f8f40`):** Maintain **T0–T2 compatibility with SQLite schema version 1** (zero T3 minor boundary), fresh destination identity, permanent Move retirement, safe Clone snapshots, mailbox forwarding, and resource guards:
  - `wsmeta` SQLite stays at `SchemaVersion = 1` (`internal/wsmeta/store.go:813,837`, `live.go:611`).
  - `wsagent.Record` preserves unknown top-level JSON fields on both `v0.55.8` (`internal/wsagent/record.go:351,388`) and `develop` (`internal/wsagent/record.go:367,404`). Do **not** add metadata to registration JSON (`v0.55.8` `internal/wsdashboard/registry.go:380,497` drops unknown fields on re-encode).
  - `wsmailbox.ReplyStore.Queues` preserves non-empty queues verbatim across typed delta replay and snapshot rotation on both `v0.55.8` and `develop` (`internal/wsmailbox/replyid.go:111-117`, `memstore.go:759-764,881-915`, `ring.go:251-265,332-334`), skips envelopes with empty sender fields or `UndeliveredNotified: true` in undelivered scanners (`internal/wsmailbox/undelivered.go:186-187,229-230`), excludes non-entry queues from `lookup_peers` (`internal/mcp/mailbox_tools.go:475-477,553-560` at `v0.55.8`; `:584-586,:660-669` at `develop`), and prevents address collision when keys use characters outside `[a-z]{1,36}` (`internal/wsmailbox/address.go:31-35,79-83`).
  - `P01` in-memory redirect projection introduces zero on-disk changes (**T0**).
- **(4293)=ok (Owner confirmed via Office `(4143)=ok`, technical):** C02 atomic mailbox transfer receipt storage uses a reserved non-addressable key in `wsmailbox` `ReplyStore.Queues` (`_ws_migration_receipt:<opID>`, punctuation excluded from `[a-z]{1,36}` reply IDs at `internal/wsmailbox/address.go:31-35,79-83`, **no `ReplyEntry`**, single `Envelope` with empty `From`/`ReplyTo`, `UndeliveredNotified: true`, JSON payload `{op_id, src_reply_id, dst_reply_id, transferred_at}`), written atomically inside the same `Store.Update` transaction as `TransferMail` (`internal/wsmailbox/memstore.go:455-460,668-679,703-709`) and deleted only after both `rec.Mail` and the C03 retry obligation are durably cleared.
  - *Rejected:* (i) a new `ReplyStore` struct field (dropped by `v0.55.8` typed snapshot rotation at `internal/wsmailbox/ring.go:251-265,332-334`), (ii) a reserved `State.Named` key (triggers filesystem path/file-lock export semantics at `internal/wsmailbox/legacy.go:130-159,478-490` and `QueuePaths` discovery at `memstore.go:417-420`), or (iii) a SQLite-only receipt (not atomic with `Store.Update`).
- **(4294)=ok (Owner confirmed via Office `(4144)=ok`, technical):** C03 durable interrupted-Move startup retry obligation storage uses an additive schema-1 SQLite table `session_migration_retry` in `wsmeta` (excluded from `keyedTables` and `DeleteSession`, matching `session_redirects` at `internal/wsmeta/store.go:813,837` and `internal/wsmeta/live.go:611`) retaining `(op_id, src_reply_id, dst_reply_id, claimed_mail_json, created_at)` until receipt-backed transfer completion without reopening the retired source.
  - *Rejected:* Storing retry state only in a top-level `Record` field (which session purge can remove before a later restart completes retry).
- **(4297) (auto-confirmed, announced):** Enumerate `session_migration_retry` independently of decoded source records at startup. Under (4294) the obligation survives purge, while `wsmeta.Store.DeleteSession` removes the source records (`internal/wsmeta/live.go:611-615`) and the current reconciliation loop skips closed sources (`internal/wsagent/session_migration_startup.go:35-61`).
- **(4295)=ok (Owner confirmed via Office `(4145)=ok`, technical):** C09 incomplete Clone persistence marker uses an additive top-level optional `Record` JSON field (`CloneIncomplete bool`, `omitempty`; preserved by `v0.55.8` `internal/wsagent/record.go:351,388` and `develop` `:367,:404`) persisted before destination publication and cleared only after all external copies (agenda, board, attachments) commit, with startup reconciliation (`internal/wsagent/session_migration_startup.go`) closing/discarding any Clone destination still marked incomplete before admission.
  - *Rejected:* Relying on one-time `MigrationNotice` (bypassed for Clone at `session_migration_startup.go:65-68`) or enforcing a T3 boundary to block older daemons from ignoring the marker.
- **(4296)=ok (Owner confirmed via Office `(4146)=ok`, technical):** T02 cross-sweep mail delivery ordering contract is chronological FIFO across Move sweeps (`[first-sweep claimed -> first-sweep source/named queues -> second-sweep late source/named queues -> post-commit destination mail]`), enforced by fencing tentative routing through transfer, source shutdown, second sweep, and commit so sweep 2 appends after sweep 1 (and any pre-existing destination mail during recovery remains after transferred source mail).
  - *Rejected:* Current production double-prepend LIFO (`internal/mcp/session_migration_stores.go:992-1001,1031-1060`), which delivers later second-sweep messages ahead of earlier first-sweep claimed/queued mail.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Read the applicable manuals before editing each path. Follow the unified test wait rules (`wstestutil.Wait*`, no raw `time.Sleep` / `time.After` / positive `WaitFor`), OS/CI parity, and Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`). For the destructive hold, see `dashboard-style.md:176-189`.
- **Performance & locking invariants:**
  - `SessionMeta(replyID)` (`agents-plugin-tool/internal/wsagent/runner_operations.go:568`) MUST stay strictly memory-only per `agents-plugin-tool/internal/wsdashboard/agent_sessions.go:243-246` (zero per-row cold SQLite reads across repeated passes exceeding cache capacity).
  - `wsmailbox.Store.Update` (`agents-plugin-tool/internal/wsmailbox/memstore.go:282-322`) MUST NOT perform cold SQLite / `wsmeta` lookups while holding the shared mailbox mutex.
- **Compatibility & scope guardrails:**
  - Keep `wsmeta` at `SchemaVersion = 1`; do not introduce any T3 boundary or unknown fields in `wsdashboard/registry.go`.
  - Do not add `exec.Command("node")` in untagged Go test files (`//go:build browser` required).
  - Out of scope: Sweep 15 deferred minor/baseline follow-ups (`M01..M11`, `B01`, `B02` in `bcf24630-01-findings.md`) and `dashboard-rail-interactions.js` file split (deferred to `post_v0558_backlog` per `(4287)=b`).

## Prior Decisions

- 261211-feat-session-rail-cross-workspace-move (2026-12-15, commit): "an explicitly wanted worktree missing from admitted targets stays unselected (no_target) instead of silently selecting the workspace default." — bearing: supports
- 11207464f1e5 (2026-12-14, commit): "BlockMail treats Record.Mail as transferable and blocks Move only on untransferable in-flight state" — bearing: constrains
- 261212-feat-session-index-hot-archive-buckets-and-lazy-load (2026-12-15, Resolution): "Phase 1 (archive storage) and Phase 2 (rail Load More + gradual retention expiry) landed on impl/develop/step-badly-envy." — bearing: constrains
- 260913-feat-cross-session-mailbox-core (2026-09-13, Decisions): "The anchor is caller_session_key (not a host-process id) specifically so the contract is identical on Windows/macOS/Linux with zero OS-specific code." — bearing: constrains
- 1f7fbca7aac0 (2026-12-15, commit): "Kept the existing session_archive_catalog_seq index alongside the additive session_archive_catalog_seq_key index so schema version 1 and existing schema checks remain patch-compatible" — bearing: supports
- d310f8e7b83c (2026-12-15, commit): "Resolving before the tx (the old behavior) let a stale 'no redirect' enqueue into a retired, already-swept queue." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/{wsagent,wsmeta,wsmailbox,mcp,wsdashboard}/` and `agents-plugin-tool/frontend/src/lib/` named in Phase 1 Seams A-D |
| scope.surface | cross-module | `wsagent`, `wsmeta.Store`, `wsmailbox.Store`, `mcp.SessionMigrationStores`, `wsdashboard.SessionMigrationBridge`, and frontend `WsHoldConfirm` / `rail-session-migrate` |
| scope.new_public_symbol | yes | additive `Record.CloneIncomplete` (`internal/wsagent/record.go`), `wsmeta` `session_migration_retry` methods, `TransferMail` `opID` / `MailRedirect` state propagation |
| scope.new_type_contract | yes | additive `session_migration_retry` SQLite table, `Record.CloneIncomplete` JSON field, `_ws_migration_receipt:<opID>` queue payload, `TransferMail` / `MailRedirect` contracts |
| scope.test_surface | existing | `session_migration_{execute,readiness,seed}_test.go`, `session_redirect_rail_test.go`, `rail-session-migrate.test.ts`, plus JS handler tests in `T05` |
| complexity.reuse_points | confirmed | `WsHoldConfirm.attach` (`hold-confirm.js:231`, `dashboard-settings-tiers-bundle-modal.js:1023`), `wsmeta` schema-1 table pattern (`store.go:816`), `wsmailbox.Store.Update` (`memstore.go:316`), `Runner.SessionMeta` (`runner_operations.go:567`), `wstestutil.Wait*` |
| complexity.side_effect_risk | high | cross-store Move/Clone durability, permanent retirement tombstones, `wsmailbox.Store.Update` locking/fencing, startup retry/discard reconciliation, and T0 schema-1 compatibility |
| risk.correctness | high | concurrent Move cancel vs `mailbox.send` (`C01`), crash recovery idempotency (`C02`/`C03`/`C09`), turn/compaction snapshot race (`C07`), and cross-sweep FIFO ordering (`T02`) |
| risk.fit | moderate | `wsdashboard`-`wsagent` bridge boundary, `WsHoldConfirm` modal lifecycle (`F01`), and preserving existing rail DnD/menu behavior (`C10`/`T05`) |
| risk.test | high | concurrency and crash-boundary `-race` coverage (`C01..C09`, `P01`, `P02`), Windows JSON path parity (`T01`), deadlock-safe hooks (`T04`), and real JS handler tests (`T05`) |
| risk.security_or_contract | high | T0/T2 `v0.55.8` storage compatibility (`wsmeta` schema 1, `Record.unknown`, reserved `ReplyStore.Queues` key), fail-closed lease/redirect errors (`C06`/`C08`), and destructive Move confirmation guard (`F01`) |

## Phases

### Phase 1: Remediate Sweep 15 findings (C01..C10, F01, P01, P02, T01..T05)

Remediate all 18 Sweep 15 findings across four cohesive verification seams, preserving every settled contract from `261211-feat-session-rail-cross-workspace-move`.

#### Seam A — Mailbox Transfer Atomicity, Routing Fence, Redirect Performance, and Lease Safety (`C01`, `C02`, `C06`, `C08`, `P01`, `P02`, `T02`)

1. **`C01` (Critical — cancelled Move losing acknowledged mail):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_execute.go:245-288`, `agents-plugin-tool/internal/mcp/mailbox_tools.go:227-340`, `agents-plugin-tool/internal/mcp/session_migration_stores.go:982-989`.
   - Fence tentative Move routing through commit or rollback — including the sender nudge and direct-send admission — so no concurrent send can commit to a provisional destination and advertise its ID before transfer succeeds, or silently vanish if the Move context cancels before the mailbox transaction opens.
   - Verify by interleaving real concurrent `mailbox.send` calls with Move cancellation and asserting exactly one delivery to the surviving lead and zero stale redirect nudges.
2. **`C02` (Important — recovery replaying claimed mail twice):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_execute.go:283-297`, `agents-plugin-tool/internal/wsagent/session_migration_startup.go:149`, `agents-plugin-tool/internal/mcp/session_migration_stores.go:1015-1060`, `agents-plugin-tool/internal/wsmailbox/`.
   - Assign a stable migration operation identity (`opID`) and commit a transfer receipt atomically inside `wsmailbox.Store.Update` alongside the transferred queues (per settled `(4293)`). On startup recovery / replay, consult the receipt before prepending/inserting claimed mail so already-committed transfers are not replayed, while preserving distinct real sends that happen to share identical message bodies. Delete the receipt only after both `rec.Mail` and the C03 retry obligation are durably cleared.
   - Verify crash-recovery restarts on **both sides** of mailbox commit and confirm distinct identical-body sends are preserved without duplication.
3. **`C06` (Important — unreadable worktree lease treated as absent):**
   - Sites: `agents-plugin-tool/internal/mcp/session_migration_stores.go:200-206,298-308`.
   - Distinguish verified lease absence from uncertain ownership on admin lookup failure, permission/read error, or malformed JSON in both the disk scan and RAM-backed validation. Block Move on unresolved lease reads (never evict a malformed lease to clear Move), while keeping safe Clone available.
   - Verify both RAM and restart paths with failed admin lookup, denied read, and invalid JSON.
4. **`C08` (Important — tombstone/redirect read error mistaken for missing redirect):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_startup.go:65-83,91-114`, `agents-plugin-tool/internal/wsagent/session_redirect_index.go:199-205`.
   - Propagate an explicit unknown/error lookup result instead of collapsing SQLite/store failures into "not found". Defer destructive startup reconciliation when redirect lookup fails, and retry or fail-closed (refuse delivery rather than acknowledging on the wrong queue) in `session_redirect_index` / `mailbox_tools` until routing is known.
   - Verify injected batch (`startupSessionRedirects`) and single-key (`MailRedirect`) read failures and recovery on subsequent healthy reads.
5. **`P01` (Important — `SessionMeta` synchronous per-row SQLite reads):**
   - Sites: `agents-plugin-tool/internal/wsagent/runner_operations.go:567-568`, `agents-plugin-tool/internal/wsagent/session_redirect_index.go:151-211`, `agents-plugin-tool/internal/wsdashboard/agent_sessions.go:243-246`.
   - Keep `SessionMeta` / `MailRedirect` projection strictly in memory; batch any needed durable redirect overlays at admission/startup rather than issuing primary-key SQLite reads per uncached nonresident ID during rail rendering or insights backfill.
   - Verify with a test asserting **zero** per-row cold SQLite reads across two full `SessionMeta` passes over > 1,024 nonresident IDs (exceeding the negative-cache cap).
6. **`P02` (Important — cold redirect resolution stalling unrelated mailbox traffic):**
   - Sites: `agents-plugin-tool/internal/mcp/mailbox_tools.go:227-286`, `agents-plugin-tool/internal/wsmailbox/memstore.go:282-322`.
   - Move cold redirect / slug-owner SQLite reads **outside** `wsmailbox.Store.Update`. Inside `Store.Update`, atomically validate routing generation / owner / tentative-fence state before enqueuing; if routing changed concurrently, release the lock and retry lookup outside the mutex (bounded).
   - Verify an unrelated `mailbox.recv` completes promptly while a cold redirect lookup is stalled, while retaining racing-Move safety tests.
7. **`T02` (Important — fake vs production second-sweep ordering mismatch):**
   - Sites: `agents-plugin-tool/internal/mcp/session_migration_stores.go:992-1001,1031-1060`, `agents-plugin-tool/internal/wsagent/session_migration_readiness_test.go:181-186`, `agents-plugin-tool/internal/wsagent/session_migration_execute_test.go:292-330`.
   - Implement the settled ordering contract `(4296)` in production `TransferMail`, align the test fake, and add a real-store test exercising **two nonempty real transfers** covering claimed texts, source/named queued texts, second-sweep late mail, and redirected/post-commit destination mail.

#### Seam B — Migration Lifecycle, Resource Guards, Clone Snapshot Safety, and Startup Recovery (`C03`, `C04`, `C05`, `C07`, `C09`)

1. **`C03` (Important — failed startup transfer leaves retired source with no retry):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_startup.go:56,121-160`.
   - Persist a durable retry obligation (per settled `(4294)`) before or alongside Move retirement/recovery so that if an interrupted Move's startup mail transfer fails, the source stays retired (`ClosedAt` remains set) while subsequent restarts retry transfer using the durable obligation and C02 receipt until delivery succeeds.
   - At startup, read pending operations independently of the decoded record list per (4297), including when the retired source is closed or has been purged.
   - Test a failed startup transfer followed by a healthy restart twice, once with the closed source retained and once with the source purged between restarts. In each case assert exactly one delivery, no source revival, and cleanup of both the retry row and the C02 receipt in the order required by (4293).
2. **`C04` (Important — provisional destination accepts close and input before commit):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_execute.go:159-220`, `agents-plugin-tool/internal/wsagent/runner_conversation.go:469-482`, `agents-plugin-tool/internal/wsagent/runner_operations.go:706-739`.
   - Keep the provisional destination private or fence lifecycle (`closeConversation`) and user/mail input admission until commit completes, and revalidate destination live identity under lock before committing Move or returning Clone (preventing permanent redirect to a closed destination or discarding admitted input on rollback).
   - Verify concurrent close and input attempts during a paused copy in **both** Move and Clone modes.
3. **`C05` (Important — Move terminates active harness work between turns):**
   - Sites: `agents-plugin-tool/internal/wsagent/runner_conv.go:738-746`, `agents-plugin-tool/internal/wsagent/session_migration_readiness.go:213-219`, `agents-plugin-tool/internal/wsagent/session_migration_execute.go:413-455,536-550`.
   - Enforce Move blockers for both `bgTasks > 0` and running native agents (`live.hasRunningNativeAgents()`) at **both** preview readiness and commit revalidation (`revalidateMoveInActor`, `moveStillPermittedLocked`), while preserving idle Clone.
   - Verify `bgTasks > 0` and running native agents independently, including activation mid-copy.
4. **`C07` (Important — Clone can cross a turn or compaction boundary):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_execute.go:81-82,200-207`, `agents-plugin-tool/internal/wsagent/session_migration_readiness.go:329-343`, `agents-plugin-tool/internal/wsagent/session_migration_seed.go:81-138`.
   - Check full snapshot safety at capture (not closure only), hold or validate the source across the lease scan, actor checkpoint capture, and off-actor ring/audit reads, and reject/abort Clone if `turnSnap` / compaction generation changes across capture.
   - Verify by racing a live turn start and a compaction against both the lease scan and snapshot capture.
5. **`C09` (Important — restart can admit a partially copied Clone):**
   - Sites: `agents-plugin-tool/internal/wsagent/runner_create.go:597-612`, `agents-plugin-tool/internal/wsagent/session_migration_execute.go:188-201`, `agents-plugin-tool/internal/wsagent/session_migration_startup.go:63-68`.
   - Persist incomplete Clone status (per settled `(4295)`) before destination publication and clear it only after agenda, board, and attachment copies commit. Reconcile and discard incomplete Clone destinations at startup before admission, while leaving completed unused Clones intact.
   - Verify simulated crashes at each copy boundary (agenda, board, attachments) alongside a complete unused Clone.

#### Seam C — Frontend Target Validation, Destructive Move Hold-Confirm, and Real Dispatch Tests (`C10`, `F01`, `T05`)

1. **`C10` (Important — missing drop target silently substitutes another workspace):**
   - Sites: `agents-plugin-tool/frontend/src/lib/rail-session-migrate-model.ts:297-301`, `agents-plugin-tool/frontend/src/lib/rail-session-migrate.ts:434,443-453`.
   - When an explicit target workspace or explicit target worktree is missing from preview targets, preserve the unresolved explicit selection (do not fall back to the first enabled workspace), surface clear unresolved state, and block Move/Clone submission until the user chooses a valid target. Keep menu-opened default selection unchanged when no explicit drop target was supplied.
   - Verify stale workspace drops, stale worktree drops, and menu default selection separately.
2. **`F01` (Important — Move bypasses destructive-action hold):**
   - Sites: `agents-plugin-tool/frontend/src/lib/rail-session-migrate.ts:234,371-381`, `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:2,73,125-168,186-205,231-256`.
   - Follow `ai-docs/manuals/dashboard-style.md:176-189` and existing modal usage (`dashboard-settings-tiers-bundle-modal.js:1023-1032`): attach `WsHoldConfirm.attach(el, { duration: 1500, mode: "bar", onConfirm })` exclusively when the dialog is in **Move** mode; keep **Clone** instant single-click / keyboard submit. Cancel any active hold immediately on mode toggle (Move <-> Clone), target change invalidating readiness, or modal dismissal, and clean up (`destroy`) on unmount.
   - Verify pointer press/release-early/release-after-ready, Space/Enter keyboard hold/release, cancel on mode switch, cancel on close, and instant Clone activation.
3. **`T05` (Important — menu and drag dispatch paths untested):**
   - Sites: `agents-plugin-tool/frontend/src/lib/rail-session-migrate.test.ts:408-421`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-row-menu.js:193-201`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions.js:642-650,845`.
   - Add real handler tests (VM/script harness exercising production `dashboard-rail-row-menu.js` and `dashboard-rail-interactions.js`) covering eligible and excluded rows, Move and Clone menu items opening the modal in the matching mode, and cross-group pointer release dispatching `mig.open` with prefilled Move target and **zero** layout-save requests.

#### Seam D — Go Test Hardening, Windows Parity, Concurrency Deadlock Guards, and Full Verification (`T01`, `T03`, `T04`)

1. **`T01` (Important — Windows invalid JSON in purge fixtures):**
   - Site: `agents-plugin-tool/internal/wsdashboard/session_redirect_rail_test.go:140-200` (`:149`, `:194`).
   - Marshal both fixture records with `encoding/json` instead of raw string interpolation of `t.TempDir()` (avoids unescaped `C:\Users\...` backslashes on Windows).
2. **`T03` (Important — missing first-restore agenda ordering regression test):**
   - Sites: `agents-plugin-tool/internal/wsagent/session_migration_execute_test.go:62,119-166`, `agents-plugin-tool/internal/wsagent/session_migration_seed_test.go:155-160`.
   - Add a regression test that pauses `CopyAgenda` publication, attempts destination input while paused, synchronizes with the actor to confirm no premature turn runs, and asserts the first accepted restore bundle (after commit / retry per `C04`) carries a distinctive agenda entry under the destination session key.
3. **`T04` (Important — concurrency fixtures can deadlock or leak a worker):**
   - Site: `agents-plugin-tool/internal/wsagent/session_migration_execute_test.go:684-824`.
   - Fix both `TestExecuteSessionMigrationConcurrentAndDestinationInFlightGuards` and `TestExecuteSessionMigrationMoveAbortsWhenTurnStartsBeforeRetirement` under `ai-docs/manuals/testing.md`: gate only the first hook invocation (preventing synchronous second-migration deadlock), bound hook entry and completion via `wstestutil.Wait*`, and guarantee idempotent release and goroutine join in `t.Cleanup` even on early `t.Fatal`.

#### Verification

- Go formatting, vetting, and static guards:
  - `gofmt -l` clean on all modified Go files; `git diff --check` clean.
  - Native `go vet ./...` and `GOOS=windows go vet ./...` (from `agents-plugin-tool/`).
  - `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (includes `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`).
- Targeted & race Go tests:
  - `go test -race -count=1 ./internal/wsmailbox/... ./internal/wsmeta/...`
  - `go test -race -count=1 ./internal/wsagent/... -run 'Test.*Migration|Test.*Redirect|Test.*Clone|Test.*Move'` and full `go test -race -count=1 ./internal/wsagent/...`
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/mcp/... -run 'Test.*Migration|Test.*Mailbox|Test.*Redirect|Test.*Transfer|Test.*Worktree'`
  - `go test -race -count=1 ./internal/wsdashboard/... -run 'Test.*Redirect|Test.*Migration|Test.*SessionMeta|Test.*Rail'`
- Frontend build, typecheck, tests, and asset parity:
  - `node agents-plugin-tool/frontend/build.mjs`
  - `npm run --prefix agents-plugin-tool/frontend typecheck`
  - `npm run --prefix agents-plugin-tool/frontend verify`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Independent pre-closure review (`code-review-lite` + `code-review-performance:medium`) on the repair branch before recording `### Result` and closing to `.done/`.

### Result (26fb5c1339) - 2026-12-15

The repair range `79829b8a2e..26fb5c1339` addresses all 18 blocking findings.

- **Mail delivery and recovery (C01–C03, C08, P01–P02, T02).** Each Move uses the fresh source/destination pair as its operation ID. The redirect and retry commit together. A private mailbox receipt stores the insertion position across sweeps so recovery can distinguish replay from a second identical message. Cleanup clears durable source claims or verifies purge, then clears the retry, then the receipt. Failed reversal keeps both identities unavailable until healthy startup can finish recovery. Named-owner and redirect reads precede the mailbox transaction, which checks owner and generation before enqueue. A routing change restarts from the original address, up to eight attempts with a 30-second limit per tentative wait. Two passes over 2,048 nonresident IDs made zero cold projection reads.
- **Lifecycle (C04–C07, C09, T01, T03–T04).** Provisional destinations reject lifecycle changes and input. An uncertain lease blocks Move while allowing safe Clone. Move rechecks background and native work through retirement. Clone validates the source across capture without suspending it. Startup discards incomplete copies before admission. Tests exercise first-restore agenda ordering, crash boundaries, joined concurrency fixtures and JSON-encoded purge paths.
- **Rail (C10, F01, T05).** Missing explicit targets stay unresolved until a valid selection. Separate buttons prevent a cancelled Move gesture from activating Clone. Only Move binds the 1,500 ms hold controller. Handler tests exercise the actual rail menu and pointer dispatch, with a same-group reorder as a positive control for layout saves.

**Compatibility and limits.** The additive formats remain T0 with schema 1. `wsmeta/store.go:43,824` and `wsmeta/session_migration_retry.go:23–86` add the independent retry table. The v0.55.8 schema and session deletion lists leave it intact (`wsmeta/store.go:43,812`, `wsmeta/live.go:611`). The optional `CloneIncomplete` marker (`wsagent/record.go:356`, `runner_create.go:621`) survives older Record writers through their unknown-field handling (`v0.55.8 wsagent/record.go:351,388`). The receipt uses a non-addressable queue (`wsmailbox/session_migration.go:15–94`) retained by the v0.55.8 ring (`wsmailbox/ring.go:251–265,332–334`). Registration JSON is unchanged. A reproduced 202-to-200 truncation on unchanged legacy import led to `45f7380f1b` (`wsmailbox/legacy.go:407–412`). Ordinary send limits remain. An actual v0.55.8 legacy import can still trim over-limit queues (`legacy.go:461–464`). Receiptless historical transfers cannot establish whether identical claims already arrived.

**Verification.** All commands in the phase verification list passed. Go test counts are top-level passes.

- Clean `gofmt -l` and `git diff --check`, native and Windows `go vet ./...`, 75 static and frontend contract checks, including all three named guards.
- Race runs passed for mailbox and metadata (271), focused agent (64), full agent (2,754), targeted MCP (370) and dashboard (213). Full agent and targeted MCP first hit Go's default package timeout during unrelated active subtests and passed with `-timeout 90m` and `-timeout 40m` respectively. Full agent skipped six CLI, helper or Python-dependent cases and emitted seven expected compaction diagnostics. MCP emitted one no-matching-tests warning in `toolgen`. The initial timed-out attempts emitted the same seven and one warnings respectively. Other successful checks had zero warnings.
- Frontend build, typecheck, verify (4,174 passed, three unrelated opt-in browser skips), 53 focused migration tests and package asset generation plus `--check` passed. Isolated Chromium with the generated bundle and fixture responses verified stale-target refusal, short-click suppression, Space hold and release, immediate Clone Enter and no horizontal overflow. No live dashboard swap.
- Independent `code-review-lite` and `code-review-performance:medium` found no outstanding issues. The performance reviewer corrected source citations without changing the verdict. The review-track sweep and stamp belong to the lead. The deferred minor and baseline findings and rail file split remain outside this ticket.
