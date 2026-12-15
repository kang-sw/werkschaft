---
title: "스윕 15 R2 세션 이동·복제 정산 펜스·스테이징·200건 가드 및 재검사 수선"
blocked-by:
  - 261215-bug-sweep15-cross-workspace-move-hardening
related:
  261211-feat-session-rail-cross-workspace-move: authority feature whose cross-workspace Move/Clone behavior is being hardened
  261215-bug-sweep15-cross-workspace-move-hardening: prior Sweep 15 R1 repair pass (14/18 findings closed; C03, C09, R01, T02, and C10 remain for R2)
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
  - Before irreversible source retirement, atomically check combined undrained mail across claimed text + source reply queue + owned named queues + destination backlog against the `v0.55.8` legacy 200-envelope queue cap (`wsmailbox/legacy.go:214-241,398-408`) and refuse Move with a clear actionable error (instructing the user to drain mailbox backlog below 200 messages before moving) whenever combined count exceeds 200. Recheck/reserve capacity through both Move sweeps so no Move can produce a `>200`-envelope queue vulnerable to `v0.55.8` legacy truncation before settlement clears retry state.
  - *Rejected:* Option b — supporting `>200`-envelope Moves via independent legacy-cap-immune overflow/recovery storage with separate atomic ownership and replay bookkeeping.
- **`(4542)=ok` (Owner confirmed, technical — `C03`/`T02` recipient settlement fence + conservative quarantine for pre-existing `A->B->C` chains):**
  - Derive incoming transfer obligations independently from durable `session_migration_retry` rows at startup **before** admitting recipients (including recipients discovered without a surviving source record).
  - Retain a recipient migration reservation and conversation/mailbox delivery fence across source retirement, second sweep, and durable source-claim/retry settlement — rejecting onward migration in **both** readiness/preview and `execute` reservation, and fencing **both** automatic drains and explicit `ClaimQueue(..., automatic=false)` receives. Reconstruct fences on startup (queue holds are in-memory only) and release only when **all** incoming obligations settle. Have startup retry completion return explicit settlement status instead of only logging errors.
  - For any pre-existing broken `A->B->C` chain encountered at startup from prior builds, identify the chain, fence its terminal recipient, retain retry/receipt state, and safely refuse/quarantine ambiguous delivery state without rewriting `(A:B, A, B)` receipt identity or mis-ordering delivery into `C`.
  - *Rejected:* Allowing `B` to migrate or consume mail while incoming `A->B` retry/second-sweep obligations remain unsettled, or rewriting `A`'s receipt identity to `(A:C, A, C)`.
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
- **Cumulative repair branch isolation & `.done/` immutability:** Execute cumulatively on `impl/develop/diary-emit-gear` (do NOT merge unrelated `develop` commits onto this branch), and NEVER edit `261215-bug-sweep15-cross-workspace-move-hardening` once in `.done/`; record all R2 evidence and T0 round-trip verification in this ticket's `### Result`.
- **Out of scope:** Deferred minor follow-ups from `676807a9-01-findings.md` (`session_migration_execute.go:106`, `session_migration_routing_test.go:44`, `session_migration_startup.go:225`, `execjob_test.go:477`) and earlier `M01..M11` / `B01..B02` / rail file split.

## Phases

### Phase 1: Remediate Sweep 15 R2 Findings (C03, T02, C09, R01, C10)

1. **`C03` & `T02` — Recipient settlement fencing and conservative `A->B->C` chain handling (`(4542)=ok`, `(4296)=ok`):**
   - Inspect `agents-plugin-tool/internal/wsagent/session_migration_startup.go`, `session_migration_readiness.go`, `session_migration_execute.go`, `session_migration_routing.go`, `session_redirect_index.go`, and `agents-plugin-tool/internal/wsmailbox/queue_holds.go`, `session_migration.go`.
   - At startup, enumerate durable `session_migration_retry` rows independently **before** admitting recipients (including when source records were purged) and install refcounted recipient fences covering onward migration and mail delivery.
   - During live execution, retain recipient reservation and delivery hold across source retirement, second sweep, and durable source-claim/retry settlement; have retry completion return explicit settlement status rather than only logging errors; release fences only after **all** incoming obligations targeting that recipient durably settle.
   - Enforce incoming-obligation rejection in **both** preview/readiness AND `execute` reservation (`r.mu`), and fence **both** automatic drains AND explicit `ClaimQueue(..., automatic=false)` receives while incoming obligations remain unsettled (so a failed second sweep or failed first startup transfer can never allow recipient `B` to consume mail or migrate onward before FIFO settlement completes).
   - For any pre-existing `A->B->C` chain found at startup (where `B` was already retired by an earlier build while `A->B` retry remains), detect the chain/cycle, fence the terminal recipient, retain retry and receipt intact, and safely refuse/quarantine without rewriting `(A:B, A, B)` receipt identity or delivering into retired `B`.
   - Regression tests:
     - Extend `agents-plugin-tool/internal/wsagent/session_migration_retry_test.go` to exercise a real `B -> C` attempt between restarts (both retained and purged `A`) and a second healthy restart, verifying safe refusal of `B -> C` while `A -> B` is unsettled and exact single delivery with retired queues empty after healthy settlement, plus conservative quarantine on a seeded pre-existing `A -> B -> C` chain.
     - Extend `agents-plugin-tool/internal/mcp/session_migration_receipt_test.go` (and align test fakes in `wsagent`) to cover failed second sweep / failed first startup transfer, explicit receive attempts while fenced, newer destination mail arrival, and replay across reopen, asserting strict FIFO ordering `[claimed -> first sweep -> second sweep late -> newer destination]` with zero loss or inversion.
2. **`C09` — Old-reader-safe Clone staging and conservative upgrade quarantine (`(4540)=a`):**
   - Inspect `agents-plugin-tool/internal/wsagent/runner_create.go`, `session_migration_execute.go`, `session_migration_seed.go`, `session_migration_startup.go`, `agents-plugin-tool/internal/mcp/session_migration_stores.go`, and `v0.55.8` (`3e8e6b207d60`) `wsagent/runner_startup.go:255-263,300-315` and `wsagent/runner_operations.go:311-353`.
   - Stage new incomplete Clones completely outside every `v0.55.8` admission path: do **not** persist an ordinary open `Record` into live `wsmeta` / session discovery until agenda, board, and attachment copies commit. Record staged artifacts in a staging manifest (outside `v0.55.8` open-session admission) and publish the ordinary `Record` only as the final commit step after external copies succeed, then remove the staging manifest.
   - On startup cleanup:
     - Automatically discard **only** staged copies tracked by the staging manifest that are proven unpublished and untouched.
     - For any historical/pre-existing ordinary `Record` carrying `CloneIncomplete: true` where intervening `v0.55.8` writes cannot be excluded, preserve/quarantine it (do NOT delete its board, attachments, agenda, metadata, or session directory).
   - Regression tests: exercise (i) interrupted new Clone before publication (verified invisible to `v0.55.8` admission criteria and cleanly garbage-collected on startup), (ii) completed Clone published cleanly, and (iii) historical `CloneIncomplete: true` ordinary `Record` with simulated `v0.55.8` inbox input/rewrite surviving upgrade reconciliation intact with zero data loss.
3. **`R01` — Atomic 200-envelope Move admission guard (`(4541)=a`):**
   - Inspect `agents-plugin-tool/internal/wsmailbox/session_migration.go`, `agents-plugin-tool/internal/wsmailbox/legacy.go`, `agents-plugin-tool/internal/mcp/session_migration_stores.go`, and `agents-plugin-tool/internal/wsagent/session_migration_readiness.go`, `session_migration_execute.go`.
   - Enforce the `v0.55.8` legacy 200-envelope queue cap fail-closed before irreversible source retirement:
     - Surface backlog exceedance in Move preview/readiness AND atomically validate/reserve inside `TransferMail` (under `wsmailbox.Store.Update` across claimed text + source reply queue + owned named queues + destination backlog) before committing retirement/transfer so racing arrivals cannot push combined mail over 200 across sweeps.
     - Return a clear actionable error when combined undrained envelopes exceed 200 (Clone remains unaffected because Clone does not transfer mail).
     - Ensure a Move that passes the 200-envelope guard survives `v0.55.9 -> v0.55.8` legacy export/import (`legacy.go:214-241,398-408`) -> `v0.55.9` return even after failed source settlement with intact retry + receipt, delivering every accepted message exactly once.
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

## Verification

Run from `agents-plugin-tool/` via `ws/exec.locked` for heavy work (no `lane`, no `exclusive: true`):

1. `go vet ./...` natively plus `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...` (Go 1.23.0).
2. `go test -race -count=1 ./internal/wsagent/... ./internal/wsmeta/... ./internal/wsmailbox/... ./internal/mcp/... ./internal/wsdashboard/...` (split packages per `policy.exec-locked-discipline` as needed; all targeted migration, receipt, retry, lifecycle, interleaving, and queue-hold tests must pass with zero skips).
3. `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`.
4. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
5. File-size cap check (`wc -c` / `git diff --check`) confirming no touched `< 40,960 B` file crosses `40,960 B` and no existing soft-cap file crosses `81,920 B`.
6. Independent `code-review-lite` and `code-review-performance` over the R2 diff before moving this ticket to `.done/` with `### Result`. Post-repair targeted `review-handler` with the full declared suite is reserved for Home Main.
