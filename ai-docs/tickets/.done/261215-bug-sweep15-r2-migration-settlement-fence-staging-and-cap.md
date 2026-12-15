---
title: "스윕 15 R2 세션 이동·복제 정산 펜스·스테이징·200건 가드 및 재검사 수선"
blocked-by:
  - 261215-bug-sweep15-cross-workspace-move-hardening
related:
  261211-feat-session-rail-cross-workspace-move: authority feature whose cross-workspace Move/Clone behavior is being hardened
  261215-bug-sweep15-cross-workspace-move-hardening: prior Sweep 15 R1 repair pass (14/18 findings closed; C03, C09, R01, T02, and C10 remain for R2)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2784623e6f3b6918
sage-review-completeness-reviewed: 2784623e6f3b6918
completed: 2026-12-15
---

# Sweep 15 R2: Migration Settlement Fencing, Old-Reader-Safe Clone Staging, 200-Envelope Guard, and Target Recheck Fix

## Background

Immediate Review Sweep 15 targeted repair re-review (`79829b8a2ecf7b0737ac7b5bcd2fb78e6b6eac6b..bfb70a7c0e80168fe8ea45f21f409988509b3377`, findings artifact `676807a9-01-findings.md`, original Sweep 15 range `8356e668325d64611dfb69362a63b9f6df955c84..6be83e9541b2df78f73c40485bd132f8dcee1590`) passed the full declared suite at `bfb70a7c0e80` and closed **14 of 18** original Sweep 15 findings (`C01`, original `C02` duplicate replay, `C04`–`C08`, `F01`, `P01`, `P02`, `T01`, and `T03`–`T05`).

Five blocking findings remain before Sweep 15 can clear and stamp `PASS`:

- **Critical (`C03`) — Chained Move retirement:** Startup retry tracks only the retired source `A` and does not fence recipient `B`. When startup transfer fails once, `B` can be admitted and complete `B -> C`; on a subsequent healthy restart, `A -> B` retry delivers acknowledged mail to permanently retired `B` (bypassing forwarding) and clears `A`'s claim, retry, and receipt.
- **Critical (`C09`) — Downgrade/upgrade Clone data loss:** Persisting an incomplete Clone as an ordinary open `Record` with `CloneIncomplete: true` lets `v0.55.8` (`3e8e6b207d60`) admit it, accept user input into its inbox, and preserve the unknown JSON field on rewrite; upgrading back to `v0.55.9` then unconditionally deletes that `v0.55.8` work.
- **Critical (`R01`) — Legacy 200-envelope truncation vs surviving receipt:** `v0.55.8` `wsmailbox/legacy.go` truncates any queue above 200 envelopes on startup import and persists the trim. If Move transfers `>200` envelopes (for example 1 claimed + 200 queued) and a downgrade/upgrade occurs while source settlement retry still holds the claimed text, the surviving receipt suppresses recovery of the trimmed prefix and clears the last recovery payload.
- **Important (`T02`) — Consumed prefix breaking FIFO on replay:** A failed second sweep still releases recipient `B`, and draining a queue removes entries without updating the receipt position; replay uses `min(savedPosition, currentQueueLength)` and can insert late source mail behind newer destination mail, violating `(4296)`.
- **Important (`C10`) — Recheck enabling wrong target after worktree becomes plain folder:** When an initial preview for workspace `/w/beta` and missing worktree `/w/gone` produces an empty displayed worktree, rechecking after `/w/beta` becomes a plain folder hits the `targetRoot(p.targets, S.sel)` shortcut in `rail-session-migrate.ts`, skipping explicit `S.want` validation and enabling Move/Clone onto `/w/beta` without deliberate reselection.

This cumulative R2 ticket closes all five findings on `impl/develop/diary-emit-gear` while maintaining strict `T0 transparent` compatibility with `v0.55.8`.

## Decisions

All contracts from `261211-feat-session-rail-cross-workspace-move` and `261215-bug-sweep15-cross-workspace-move-hardening` (`(4290)=a`, `(4291)=a`, `(4293)=ok`, `(4294)=ok`, `(4296)=ok`, `(4297)`, and the additive `CloneIncomplete` JSON representation from `(4295)`) remain in force except where explicitly amended below:

- **`(4540)=a` (Owner confirmed — `C09` pure T0 staging + conservative quarantine, amending `(4295)` unconditional discard):**
  - Stage new incomplete Clones completely outside every `v0.55.8` admission surface (`wsagent/runner_startup.go:255-263,300-315` and live open `wsmeta` records). Do **not** publish an ordinary open `Record` until agenda, board, and attachment copies have committed. Track in-flight staged files via a staging/creation manifest so startup crash cleanup deletes **only** copies proven unpublished and untouched.
  - For any historical/pre-existing ordinary `Record` carrying `CloneIncomplete: true` where intervening `v0.55.8` writes cannot be excluded (missing inbox entries or unchanged record bytes are **not** proof of non-use because work may have been consumed or written elsewhere), preserve/quarantine the destination instead of deleting user data.
  - *Rejected:* Option b — keeping ordinary open `Record` publication with `CloneIncomplete: true` and enforcing a `T3` minor bump (`0.56.0`) blocking `v0.55.8`.
- **`(4541)=a` (Owner confirmed — `R01` fail-closed preflight/atomic 200-envelope Move admission guard):**
  - Before irreversible source retirement, atomically check combined undrained mail across claimed text + source reply queue + owned named queues + destination backlog against the `v0.55.8` legacy 200-envelope queue cap (`wsmailbox/store.go:114`, `wsmailbox/legacy.go:214-241,398-408,461-464`) and refuse Move with a clear actionable error (instructing the user to drain mailbox backlog below 200 messages before moving) whenever combined count exceeds 200. Recheck/reserve capacity through both Move sweeps so no Move can produce a `>200`-envelope queue vulnerable to `v0.55.8` legacy truncation before settlement clears retry state.
  - *Rejected:* Option b — supporting `>200`-envelope Moves via independent legacy-cap-immune overflow/recovery storage with separate atomic ownership and replay bookkeeping.
- **`(4542)=ok` (Owner confirmed, technical — `C03`/`T02` recipient settlement fence + conservative quarantine for pre-existing `A->B->C` chains):**
  - Derive incoming transfer obligations independently from durable `session_migration_retry` rows at startup **before** admitting recipients (including recipients discovered without a surviving source record).
  - Retain a recipient migration reservation and conversation/mailbox delivery fence across source retirement, second sweep, and durable source-claim/retry settlement — rejecting onward migration in **both** readiness/preview and `execute` reservation, and fencing **both** automatic drains and explicit `ClaimQueue(..., automatic=false)` receives. Reconstruct fences on startup (queue holds are in-memory only) and release only when **all** incoming obligations settle. Have startup retry completion return explicit settlement status instead of only logging errors.
  - For any pre-existing broken `A->B->C` chain encountered at startup from prior builds, identify the chain, fence its terminal recipient, retain retry/receipt state, and safely refuse/quarantine ambiguous delivery state without rewriting `(A:B, A, B)` receipt identity or mis-ordering delivery into `C`.
  - *Rejected:* Allowing `B` to migrate or consume mail while incoming `A->B` retry/second-sweep obligations remain unsettled, or rewriting `A`'s receipt identity to `(A:C, A, C)`.
- **(4547) Exclusive delivery ownership under (4541)/(4542).** Establish one durable owner for each claimed message before exposing it at the destination. A failed source write can leave an open `Record.Mail` on R1 (`wsagent/session_migration_startup.go:268-295`). On `v0.55.8`, startup kicks that source (`wsagent/runner_startup.go:337-339`) and watches B independently (`wsagent/runner_conversation.go:465-472`). Rejected: relying on the private receipt alone to prevent delivery by the old runner.
- **(4548) Protect unsettled mail during active downgrade under (4296)/(4541)/(4542).** Keep the admitted batch safe from old-reader claims and eviction until settlement. `v0.55.8` has no R2 holds, can drain B (`wsmailbox/queue_holds.go:110-122`) and trims the oldest envelope on ordinary enqueue at 200 (`queue_holds.go:47-55`, `store.go:304-314`). Rejected: inferring FIFO and exactly-once delivery from passive import and a saved prefix length. The 200-envelope admission limit stands.
- **Compatibility tier: `T0 transparent`.** `wsmeta` remains `SchemaVersion = 1`; zero `T3` minor bump; zero unknown fields in `wsdashboard/registry.go`; `v0.55.8` never admits newly staged incomplete Clones; pre-existing marked records with possible `v0.55.8` writes are preserved/quarantined; Moves never construct `>200`-envelope queues subject to `v0.55.8` legacy trimming.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Unified test wait criteria & Go 1.23.0 (`testing.md`):** Use `wstestutil.Wait*` / causal barriers; zero new raw `time.Sleep`, `time.After`, raw timers/tickers, or positive `WaitFor`; zero Go 1.24+ APIs (such as `t.Context()`); zero `exec.Command("node")` in untagged Go tests.
- **Performance & locking invariants (carried forward from `261215-bug-sweep15-cross-workspace-move-hardening`):**
  - `SessionMeta(replyID)` stays strictly memory-only (zero per-row cold SQLite reads).
  - `wsmailbox.Store.Update` MUST NOT perform cold SQLite / `wsmeta` lookups while holding the shared mailbox mutex.
- **File-size caps (`git_merge_size.go`: `40,960 B` soft / `81,920 B` hard, measured at `bfb70a7c0e80`):**
  - Already `> 40,960 B` — must remain strictly `< 81,920 B`: `internal/wsagent/record.go` (`42,957 B`), `internal/mcp/session_migration_stores_test.go` (`42,145 B`).
  - Near or under `40,960 B` — keep strictly `< 40,960 B` (place new helpers/tests in focused sibling files rather than crossing `40,960 B`): `internal/wsagent/runner_operations.go` (`40,251 B`), `internal/mcp/session_migration_stores.go` (`35,538 B`), `internal/wsagent/session_migration_execute_test.go` (`34,839 B`), `internal/wsagent/runner_create.go` (`34,468 B`), `internal/wsmailbox/memstore.go` (`32,001 B`), `internal/wsagent/session_migration_readiness_test.go` (`27,939 B`), `frontend/src/lib/rail-session-migrate.test.ts` (`26,998 B`), `internal/wsagent/session_migration_execute.go` (`24,893 B`), `frontend/src/lib/rail-session-migrate.ts` (`21,024 B`), `internal/wsagent/session_migration_readiness.go` (`16,502 B`), `internal/wsagent/session_migration_seed.go` (`15,587 B`), `frontend/src/lib/rail-session-migrate-model.ts` (`12,734 B`), `internal/wsagent/session_migration_startup.go` (`11,653 B`), `internal/wsagent/session_redirect_index.go` (`11,147 B`), `internal/wsmailbox/queue_holds.go` (`5,490 B`), `internal/wsmailbox/session_migration.go` (`3,582 B`).
- **Cumulative repair branch isolation & `.done/` immutability:** R1 is ready on the promotion base and completed at `bfb70a7c0e80` on the cumulative branch. Verify its completed Result there before dispatch. Execute cumulatively on `impl/develop/diary-emit-gear` (do NOT merge unrelated `develop` commits onto this branch), and NEVER edit `261215-bug-sweep15-cross-workspace-move-hardening` once in `.done/`; record all R2 evidence and T0 round-trip verification in this ticket's `### Result`.
- **Out of scope:** Deferred minor follow-ups from `676807a9-01-findings.md` (`session_migration_execute.go:106`, `session_migration_routing_test.go:44`, `session_migration_startup.go:225`, `execjob_test.go:477`) and earlier `M01..M11` / `B01..B02` / rail file split.

## Prior Decisions

- 261211-feat-session-rail-cross-workspace-move (Phase 1 Result, `fc86b904b0`) requires fresh destination identity, durable post-purge retirement and transfer of `Record.Mail`. Its (3943) downgrade limitation still applies to old-binary redirect enforcement.
- 261211-feat-session-rail-cross-workspace-move (Phase 2 Result, `fc86b904b0`) requires `no_target` for an explicit missing worktree. The default selection applies to menu opens without an explicit request.
- 261215-bug-sweep15-cross-workspace-move-hardening (R1 at `bfb70a7c0e80`) establishes (4293) receipt identity and cleanup order, (4294)/(4297) purge-independent retries, (4296) cross-sweep FIFO and (4291) Move-only hold. Review `676807a9-01-findings.md` supersedes the R1 Result's closure assessment. (4540) replaces the (4295) publication and deletion rules while retaining marker decoding.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/{wsagent,wsmailbox,mcp}/` and `agents-plugin-tool/frontend/src/lib/rail-session-migrate{,.test}.ts` named in Phase 1 |
| scope.surface | cross-module | `wsagent` startup/readiness/execute/routing, `wsmailbox` queue holds and transfer guard, `mcp.SessionMigrationStores`, `wsdashboard` refusal handling, `wsi18n` and `frontend` dialog recheck |
| scope.new_public_symbol | unknown | R2 may add or extend `wsmailbox` or `wsagent` migration helpers depending on staging manifest and fence placement |
| scope.new_type_contract | yes | Clone staging manifest outside `v0.55.8` admission, `TransferMail` 200-envelope guard error, recipient settlement fence, and explicit retry completion status |
| scope.test_surface | existing | `internal/wsagent/session_migration_retry_test.go`, `internal/mcp/session_migration_receipt_test.go`, and `frontend/src/lib/rail-session-migrate.test.ts` |
| complexity.reuse_points | confirmed | `session_migration_retry` in `wsmeta`, `TransferMigrationMail` in `wsmailbox`, `ClaimQueue` in `queue_holds.go`, `r.migrating`, and `selectTarget` in `rail-session-migrate-model.ts` |
| complexity.side_effect_risk | high | cross-store Move/Clone durability, permanent retirement tombstones, `wsmailbox.Store.Update` locking/fencing, startup quarantine/GC, and `T0` `v0.55.8` compatibility |
| risk.correctness | high | `A->B->C` chain fencing, FIFO replay/consumption across failed sweeps, Clone staging untouched-proof GC, atomic 200-envelope Move cap, and `S.want` recheck |
| risk.fit | moderate | keeping `wsagent`, `wsmailbox`, and `mcp` migration contracts aligned under `T0`, `40,960 B` file-size caps, and `S.want`/`S.sel` UI invariants |
| risk.test | high | cross-package `-race` crash/restart simulation, simulated `v0.55.8` legacy import/admission round-trips, `TestTestwaitRatchet`/`TestWindowsTestStaticGuards`, and JS Move/Clone recheck tests |
| risk.security_or_contract | high | strict `T0 transparent` `v0.55.8` compatibility with zero schema bump, zero `wsdashboard/registry.go` additions, safe quarantine of pre-existing marked Clones, and fail-closed 200-envelope guard |

## Phases

### Phase 1: Remediate Sweep 15 R2 Findings (C03, T02, C09, R01, C10)

1. **`C03` & `T02` — Recipient settlement fencing and conservative `A->B->C` chain handling (`(4542)=ok`, `(4296)=ok`):**
   - Inspect `agents-plugin-tool/internal/wsagent/session_migration_startup.go`, `session_migration_readiness.go`, `session_migration_execute.go`, `session_migration_routing.go`, `session_redirect_index.go`, and `agents-plugin-tool/internal/wsmailbox/queue_holds.go`, `session_migration.go`.
   - Replace R1's unconditional destination release (`session_migration_execute.go:177-182,405-424`) and source-only pending tracking (`session_migration_startup.go:53-76,268-315`). Preserve (4293) cleanup order across failure and restart, clearing source claims or verifying purge, then clearing the retry and finally the receipt.
   - At startup, enumerate durable `session_migration_retry` rows independently **before** admitting recipients (including when source records were purged) and install refcounted recipient fences covering onward migration and mail delivery.
   - During live execution, retain recipient reservation and delivery hold across source retirement, second sweep, and durable source-claim/retry settlement; have retry completion return explicit settlement status rather than only logging errors; release fences only after **all** incoming obligations targeting that recipient durably settle.
   - Enforce incoming-obligation rejection in **both** preview/readiness AND `execute` reservation (`r.mu`), and fence **both** automatic drains AND explicit `ClaimQueue(..., automatic=false)` receives while incoming obligations remain unsettled (so a failed second sweep or failed first startup transfer can never allow recipient `B` to consume mail or migrate onward before FIFO settlement completes).
   - Enforce (4547) across live Move and recovery. At every crash boundary, prevent a deliverable source claim from coexisting with a deliverable destination copy. Keep the durable recovery payload until ownership is settled, including on record-write or retry-deletion failure.
   - For any pre-existing `A->B->C` chain found at startup (where `B` was already retired by an earlier build while `A->B` retry remains), detect the chain/cycle, fence the terminal recipient, retain retry and receipt intact, and safely refuse/quarantine without rewriting `(A:B, A, B)` receipt identity or delivering into retired `B`.
   - Regression tests:
     - Extend `agents-plugin-tool/internal/wsagent/session_migration_retry_test.go` to exercise a real `B -> C` attempt between restarts (both retained and purged `A`) and a second healthy restart, verifying safe refusal of `B -> C` while `A -> B` is unsettled and exact single delivery with retired queues empty after healthy settlement, plus conservative quarantine on a seeded pre-existing `A -> B -> C` chain.
     - Extend `TestSessionMigrationRetrySettlementWriteFailures` (`wsagent/session_migration_retry_test.go:131-196`) with a simulation of the v0.55.8 startup kick for an open source session and its independent destination mail watcher between the injected failure and R2 restart. Count actual deliveries across both versions and assert exactly one per claim, including identical texts.
     - Extend `agents-plugin-tool/internal/mcp/session_migration_receipt_test.go` (and align test fakes in `wsagent`) to cover failed second sweep / failed first startup transfer, explicit receive attempts while fenced, newer destination mail arrival, and replay across reopen, asserting strict FIFO ordering `[claimed -> first sweep -> second sweep late -> newer destination]` with zero loss or inversion.
2. **`C09` — Old-reader-safe Clone staging and conservative upgrade quarantine (`(4540)=a`):**
   - Inspect `agents-plugin-tool/internal/wsagent/runner_create.go`, `session_migration_execute.go`, `session_migration_seed.go`, `session_migration_startup.go`, `agents-plugin-tool/internal/mcp/session_migration_stores.go`, and `v0.55.8` (`3e8e6b207d60`) `wsagent/runner_startup.go:255-263,300-315` and `wsagent/runner_operations.go:311-353`.
   - Retire R1's early marked publication (`runner_create.go:621-623`), marker-clearing commit (`session_migration_execute.go:454-476`) and unconditional `discardIncompleteClone` (`session_migration_startup.go:19-28,149-168`). Adapt `session_migration_interleaving_test.go:385-486` and `session_migration_lifecycle_test.go:55-178` to (4540), retaining copy-boundary, archive, durable projection and publication failure coverage.
   - Stage new incomplete Clones completely outside every `v0.55.8` admission path: do **not** persist an ordinary open `Record` into live `wsmeta` / session discovery until agenda, board, and attachment copies commit. Record staged artifacts in a staging manifest (outside `v0.55.8` open-session admission) and publish the ordinary `Record` only as the final commit step after external copies succeed, then remove the staging manifest.
   - On startup cleanup:
     - Automatically discard **only** staged copies tracked by the staging manifest that are proven unpublished and untouched.
     - For any historical/pre-existing ordinary `Record` carrying `CloneIncomplete: true` where intervening `v0.55.8` writes cannot be excluded, preserve/quarantine it (do NOT delete its board, attachments, agenda, metadata, or session directory).
   - Regression tests: exercise (i) interrupted new Clone before publication (verified invisible to `v0.55.8` admission criteria and cleanly garbage-collected on startup), (ii) completed Clone published cleanly, and (iii) historical `CloneIncomplete: true` ordinary `Record` with simulated `v0.55.8` inbox input/rewrite surviving upgrade reconciliation intact with zero data loss.
3. **`R01` — Atomic 200-envelope Move admission guard (`(4541)=a`):**
   - Inspect `agents-plugin-tool/internal/wsmailbox/session_migration.go`, `agents-plugin-tool/internal/wsmailbox/legacy.go`, `agents-plugin-tool/internal/mcp/session_migration_stores.go`, and `agents-plugin-tool/internal/wsagent/session_migration_readiness.go`, `session_migration_execute.go`.
   - Enforce the `v0.55.8` legacy 200-envelope queue cap fail-closed before irreversible source retirement:
     - Check the available source counts at preview. At execute, reserve combined capacity including the fresh destination **before** `beginMoveTransfer` writes a durable roll-forward obligation (`session_migration_execute.go:267-276,315-322`). The first R1 `TransferMail` alone is too late. Revalidate inside each `TransferMail` under `wsmailbox.Store.Update`, counting each claim only once on receipt replay. Preserve the reservation through settlement so a racing enqueue cannot trim the accepted prefix or exceed the cap (`queue_holds.go:45-93,100-115`).
     - Verify (4541)'s drain instruction in both Move preflight and execute refusal, preserving Clone availability and ordinary mail blockers. Trace `wsdashboard/session_migration_routes.go:184-250`, `wsi18n/supplemental/session_migration.json` and `migrationReasonKey` in the frontend. The current generic mail message omits the remedy.
     - Update `TestSessionMigrationReceiptPreservesFullQueueOnReopen` (`mcp/session_migration_receipt_test.go:248-278`), which currently expects a successful 202-envelope Move. Preserve independent unchanged-export coverage for existing data.
     - Ensure a Move that passes the 200-envelope guard survives `v0.55.9 -> v0.55.8` legacy export/import (`legacy.go:214-241,398-408`) -> `v0.55.9` return even after failed source settlement with intact retry + receipt, delivering every accepted message exactly once.
     - Apply (4548) to the unsettled batch even when R2's in-memory fences are absent. During simulated downgrade, exercise an old-reader drain attempt followed by newer destination mail with a late source sweep pending, and separately enqueue once with 200 accepted envelopes outstanding. On return, verify the protected prefix survived, every accepted message is accounted for once, FIFO holds and no Move queue exceeded 200. Use the pinned legacy behavior, including its trimming path, independently of R1's unchanged-export shortcut.
   - Regression tests: extend `agents-plugin-tool/internal/mcp/session_migration_receipt_test.go` (or focused sibling test) to verify (i) refusal before source retirement when combined mail (`claimed + queued + destination`) is 201 (and pass at 200), (ii) racing mail pushing combined count over 200 before commit refuses safely leaving source intact, and (iii) simulated `v0.55.8` legacy import round-trip at `<=200` with failed settlement + intact retry/receipt delivers every message exactly once on return.
4. **`C10` — Reconcile explicit `S.want` before `targetRoot` shortcut on recheck:**
   - Update `agents-plugin-tool/frontend/src/lib/rail-session-migrate.ts` (around line 535) so recheck reconciles explicit `S.want` through `selectTarget` before reusing displayed `S.sel`, preserving the separate menu-default branch:
     ```ts
     S.sel = S.want.workspace || S.want.worktree
       ? selectTarget(p.targets, S.want)
       : targetRoot(p.targets, S.sel)
         ? S.sel
         : selectTarget(p.targets);
     ```
   - Rebuild embedded frontend bundles (`node frontend/build.mjs --install`) and package assets (`python3 scripts/generate-package-assets.py --check`).
   - Regression tests: add the combined missing-worktree -> plain-folder recheck test in `agents-plugin-tool/frontend/src/lib/rail-session-migrate.test.ts` covering **both** Move (1,500 ms hold) and Clone (immediate) and asserting zero execution until deliberate reselection.

### Result (72e3f6224a) - 2026-12-15

- **C03, T02, (4547).** Before retiring the source, the runner reserves mail and transfers the exact ordered claims to the retry in the same SQLite transaction as the redirect (`wsagent/session_migration_execute.go:286`, `wsmeta/session_migration_claims.go:16–58`). An abort before transfer restores claims atomically. After transfer, reversal returns mail through the queue and keeps a receipt until cleanup. Startup inventories retries and orphan receipts before admission, including purged sources, and fences each recipient per operation (`wsagent/session_migration_settlement.go:83–195`). Both delivery paths and onward migration wait for the last obligation. Ambiguous chains and cycles retain their identities and require reconciliation.
- **R01, (4548).** The Move-only `mail_capacity` blocker gives the drain instruction in preview and on execute refusal in all 11 locales. The reservation covers claims, reply, owned named queues and destination backlog. New sends charge the reservation under the mailbox lock. Every new Move stays within 200. Private queues protect the admitted prefix. A durable admission record covers crashes before the first sweep. Receipt cleanup publishes the ordered batch after retry deletion. A suffix independently accepted by an old daemon at capacity stays separate so neither physical queue exceeds 200 (`wsmailbox/migration_reservation.go:126–192`, `session_migration.go:50,239`).
- **C09.** Clone holds an in-memory actor while staging private numbered files. Startup requires an intact creation journal, exact membership, matching identity and digests, and an unused destination before removal. Rename to a publishing journal precedes installation. Only then can a no-replace link or insert publish the record (`wsagent/session_migration_clone_stage.go:178–269`, `session_migration_clone.go:97–219`, `wsmeta/session_migration_clone.go:42`). Startup retains historical marked records and ambiguous publications for manual recovery. Even after a purge it preserves any remaining publication journal. File-based publication and attachment installation require hard-link support.
- **C10.** Recheck validates explicit intent first (`frontend/src/lib/rail-session-migrate.ts:535`). A missing worktree whose workspace becomes a plain folder still requires deliberate reselection for Move and Clone. Menu defaults remain available.

**T0 round trip.** At `3e8e6b207d60`, `wsagent/runner_startup.go:205–263,300–315,337–339` discovers ordinary and private records and kicks source mail. Old `runner_operations.go:311–353` can accept input on an open record. Staged Clones have no such authority, and upgrade preserves older marked records and associated work. R2 clears deliverable source mail at Begin. Old `wsmailbox/legacy.go:214–241,398–408,461–464` and `queue_holds.go:47–55,110–122` can import, trim, enqueue and claim without live R2 holds. A temporary Go overlay ran the pinned mailbox production sources between R2 export and reopen. Both old claim modes returned no protected mail. The return recovered 2, 199 and 200 messages in order, each followed by one old-writer suffix, with empty second claims. Committed `TestSessionMigrationLegacyTrimControl` reproduces 202 → 200 and eviction. `TestSessionMigrationActiveDowngrade` and `TestSessionMigrationFailedSweepsFIFO` cover real retry and receipt recovery. `wsmeta/store.go:43` remains schema 1 and `wsdashboard/registry.go` is unchanged.

**Regression coverage and verification** (`0a7466bc5e..b2b81f67e6`)

- Tests exercise real onward preview and execution with retained and purged sources, old startup kicks and independent watchers during injected failures, duplicate texts, a second healthy restart, reverse and orphan receipts, last-fence release, and admission races at 200/201. Four Clone interruptions restore the actual stage bytes for a fresh startup. The historical input/rewrite simulation exercises edited agenda, board, notes, attachments and a consumed inbox. No old daemon binary or forced process kill was required.
- Go 1.23.0 native Darwin/arm64, Windows and Linux `go vet ./...` passed. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed with 4,015 test files and 1,176 existing exceptions. Size and whitespace checks passed. Only `record.go` (43,081 B) and `session_migration_stores_test.go` (42,825 B) exceed the soft limit, as before.
- Separate Go 1.23.0 `-race -count=1` processes reported passes/skips including subtests for wsagent 5,993/6, wsmeta 270/0, wsmailbox 145/0 and wsdashboard 7,498/29. No migration skips. The dashboard package passed, but a broad output filter exited 1 for three opt-in terminal lifecycle measurements. Rechecking the 29 skips against their actual scope and rerunning the seven dashboard migration tests with 16 subtests confirmed no migration skip or failure. The wsagent warning filter found 33 expected compaction diagnostics and two passing names. The dashboard match was one passing name.
- After two aggregate 40-minute timeouts, the lead explicitly authorized extending Verification item 2 from `-timeout 40m` to `-timeout 90m` for MCP on unchanged `b2b81f67e6`. With `WS_MCP_NAMESPACE` unset, the unfiltered `GOTOOLCHAIN=go1.23.0 go test -race -count=1 -timeout 90m ./internal/mcp/...` ran in one lock with JSON output for counts. Both MCP and toolgen passed (6,333 passes including subtests, 13 unrelated skips, 0 failures). All 115 targeted migration, receipt, retry, lifecycle, interleaving and queue-hold checks passed without skips. All six warning matches were passing test names.
- `node frontend/build.mjs --install` built 80 bundles with one existing esbuild size warning for `remote-chat.mjs` (1.1 MB). `npm run --prefix frontend verify` passed typecheck, contracts, wait ratchet and tests (4,177 passed, 3 skipped). All 56 migration tests passed separately without skips. Package asset generation and `--check` passed. No live daemon swap or browser suite for this dialog logic change.
- Independent `code-review-lite` (`b2796107-01-findings.md`) and `code-review-performance:medium` (`747b0c41-01-findings.md`) found no Critical, Important or Minor issues. Home Main owns the subsequent targeted Sweep 15 review and full suite.

## Verification

Run from `agents-plugin-tool/` via `ws/exec.locked` for heavy work (no `lane`, no `exclusive: true`):

1. `go vet ./...` natively plus `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...` (Go 1.23.0).
2. Run `go test -race -count=1` in separate locks for `-timeout 90m ./internal/wsagent/...`, `./internal/wsmeta/...`, `./internal/wsmailbox/...`, `-timeout 40m ./internal/mcp/...` and `-timeout 90m ./internal/wsdashboard/...`. Clear `WS_MCP_NAMESPACE` for the MCP run. All targeted migration, receipt, retry, lifecycle, interleaving and queue-hold tests must pass with zero skips.
3. `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`.
4. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
5. File-size cap check (`wc -c` / `git diff --check`) confirming no touched `< 40,960 B` file crosses `40,960 B` and no existing soft-cap file crosses `81,920 B`.
6. Independent `code-review-lite` and `code-review-performance` over the R2 diff before moving this ticket to `.done/` with `### Result`. Post-repair targeted `review-handler` with the full declared suite is reserved for Home Main.
