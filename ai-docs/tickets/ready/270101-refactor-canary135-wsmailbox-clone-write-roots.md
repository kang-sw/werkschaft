---
title: "Canary #135 Track B #1 — wsmailbox 쓰기 경로 cloneReplyEntries 전체 복제 제거 (T0)"
related:
  261231-refactor-canary135-backend-alloc-and-directory-churn: "sibling Track A #1"
  261231-refactor-canary135-render-wref-cache-and-region-split: "sibling Track A #2"
  261223-refactor-daemon-mailbox-spawn-and-index-idle-churn: prior mailbox idle-churn refactor
  270101-refactor-canary135-wb-snapshot-premarshal-alloc: "parallel Track B #2"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b8d0866d22a3ec7b
sage-review-completeness-reviewed: b8d0866d22a3ec7b
promoted: 2027-01-01
---

# Canary #135 Track B #1: Eliminate wsmailbox Write-Root cloneReplyEntries Full Clones (T0)

## Background

In Home Mac Canary `#135`–`#137` (`586462cd0c2f`) and the `+2m` post-reload startup profile on `193996d7fb63` (PID `78763`), `maps.clone` remained a leading cumulative `alloc_space` hotspot (`176.2 GiB` in `#136`, `198.32 GiB` in `#137`, `9.36 GiB` / `16.85%` in `+2m` startup), with ~80% attributed to `wsmailbox.cloneReplyEntries` (`agents-plugin-tool/internal/wsmailbox/memstore_instance.go:285`), which deep-clones the outer `Entries` map and every entry's nested `Contacts` map (`O(N + sum C_i)`).

A read-only audit on `develop @ 193996d7fb63c87e05aaefcaf55e3fcaaf104ea0` established that `Store.LoadReply` and `Store.LoadReplyIfChanged` have zero production callers and that dashboard/SSE/whiteboard read paths already use narrow projections (`LoadReplyEntry`, `LoadReplyEntryWithPeers`, `ContactsRevisionMatches`, `SessionMailSnapshotIfChanged`). The remaining production full-clone roots are write-path callers invoking `Tx.Reply()`:

1. **Root A (`claimMail`):** `agents-plugin-tool/internal/mcp/mailbox_tools.go:427` unconditionally calls `tx.Reply()` before claiming the own reply queue (`:428`) and before checking whether the claim is empty (`:430-431`) or senderless system-only (`:452-453`), causing empty and senderless-only drain attempts (explicit `mailbox.recv` and hosted `LeadMailbox.Drain`/`DrainRingOrdered`) to deep-clone the entire reply registry.
2. **Root C (per-entry publish / send / contact-bearing claim):** `publishReplyID` (`agents-plugin-tool/internal/mcp/mailbox_runtime.go:481-491`), `mailbox.send` delivery (`agents-plugin-tool/internal/mcp/mailbox_tools.go:257-310`, fanout `mailbox_fanout.go:212-229`), and contact-bearing `claimMail` (`mailbox_tools.go:452-453`) reach `publishReplyEntry` through `WithReplyLock` → `Tx.Reply()` for `publishReplyID`, or directly through `tx.Reply()` for send/claim, to mutate one caller entry (and optional contact updates / due expiry), yet clone all `N` nested `Contacts` maps on every delivery/publication.
3. **Root B (migration queue-only transactions):** `ReserveMoveMail` (`agents-plugin-tool/internal/wsmailbox/migration_reservation.go:171`), `ReleaseMoveMail` (`:215`), `TransferMigrationMail` (`agents-plugin-tool/internal/wsmailbox/session_migration.go:55/:66/:74/:79/:81`, `stageMail :165`, `unstageMail :182`), and `ClearMigrationReceipt` (`:241`) read/mutate queues and receipt envelopes only, yet invoke `Tx.Reply()` and deep-clone all `Entries` and `Contacts`.

### Grounded Source Facts

Verified on `develop @ 193996d7fb63c87e05aaefcaf55e3fcaaf104ea0`; the draft branch differs from that base only in this ticket.

- Full-read API search found zero production calls to `LoadReply` or `LoadReplyIfChanged` in `agents-plugin-tool/**/*.go` excluding `*_test.go`. Narrow readers remain at `agents-plugin-tool/internal/mcp/dashboard_page_board.go#L364`, `whiteboard_panels.go#L149`, `mailbox_tools.go#L651`, and `dashboard_mailbox_memo.go#L137-L384`.
- `claimMail` has two production callers: explicit receive at `agents-plugin-tool/internal/mcp/mailbox_tools.go#L357` and hosted drain at `agents-plugin-tool/internal/mcp/lead_mail.go#L383`. `publishReplyEntry` has three production call sites: `mailbox_runtime.go#L485` and `mailbox_tools.go#L289-L453`.
- `Tx.stagedReplyQueues` already stages queues without entries and is adopted by generic `Tx.Reply`; callers must reacquire its pointer after that adoption (`agents-plugin-tool/internal/wsmailbox/memstore.go#L510-L544`). Queue-only records use `replyDelta{Queues: ...}` (`memstore_instance.go#L235-L243`). `diffReply` scans both entry maps, while `applyReply` clones the outer map only on actual entry deltas (`memstore_instance.go#L430-L482`).
- Migration `readReceipt` and `moveQueues.capacity` accept `*ReplyStore` but read queues only (`agents-plugin-tool/internal/wsmailbox/session_migration.go#L27-L47`, `migration_reservation.go#L126-L147`). Migration also accesses `tx.reply.Queues` directly after the cited `Tx.Reply()` calls (`session_migration.go#L92-L143`, `#L256-L263`); those uses are part of the same queue-only refactor.
- Callback errors and ring append failures return before committed state application and hold callbacks (`agents-plugin-tool/internal/wsmailbox/memstore_instance.go#L192-L205`). Existing `state.reapReply` instead mutates committed expiry metadata, entries, and revisions in memory, and `Store.ReapReply` appends no ring record (`reply_expiry.go#L16-L75`); it is not an existing staged transaction reaper. Current expiry predicates protect nonempty direct `Queues[id]` and use malformed-or-strictly-after age checks (`replyid.go#L245-L252`).
- All eight wsmailbox and twelve MCP test files named in Phase 1 exist. In-place contact persistence and reopen are covered at `agents-plugin-tool/internal/wsmailbox/memstore_test.go#L714-L740`; queue rollback, mixed ordering, and holds/restart at `reply_queue_tx_test.go#L35-L192`.
- The existing idle-churn fixture is fixed at 2,000 entries, 8,016 contacts, and one queued envelope, with LastSeen one hour old (`agents-plugin-tool/internal/wsmailbox/idle_churn_test.go#L18-L62`). Its queue-stage benchmark does not append or commit (`#L172-L191`); N=0 and operation-specific committed before/after benchmarks are new verification work.

## Decisions

- **Track B #1 scope (`(10892)=a`, `(10898)=a`):** Deliver all three verified production write roots (Root A + Root C + Root B) in one pure-Go strict-T0 ticket:
  1. **Root A — Defer `tx.Reply()` in `claimMail`:** Remove the unconditional early `tx.Reply()` call in `claimMail` (`agents-plugin-tool/internal/mcp/mailbox_tools.go:427`). Claim named and reply queues via existing queue-only staging first; invoke reply-entry mutation only inside the `len(contacts) > 0` publication branch (`:452-453`) through Root C's targeted entry mutation path. Do not move contact/metadata reads outside the transaction and do not skip `ClaimQueue` using an external precheck.
  2. **Root C — Internal targeted per-entry reply mutation on `wsmailbox.Tx`:** Keep generic `Tx.Reply()` and `WithReplyLock` deep-copy semantics unchanged (preserving `TestMemStoreInPlaceContactWritePersists`), and add an internal Go targeted reply-entry mutation path on `wsmailbox.Tx` consumed by `publishReplyID`, `mailbox.send` delivery, and contact-bearing `claimMail`. The targeted path clones only the `Contacts` map(s) of entries actually accessed/edited (never all `N` nested `Contacts` maps), stages explicit per-ID upserts/deletions, merges with staged reply queues in the same ring record commit, and reuses existing expiry metadata without introducing a new `O(N)` sweep per mutation; any due expiry pass must stage deletions until ring append succeeds rather than mutating committed state before a potentially failing append. Note that committed `applyReply` still clones the outer `Entries` map on actual entry changes, so Root C removes the `N` nested `Contacts` clones and full-registry diff without claiming `O(1)` outer-map writes.
  3. **Root B — Queue-only migration transactions:** Refactor `ReserveMoveMail`, `ReleaseMoveMail`, `TransferMigrationMail` (`stageMail`/`unstageMail`), and `ClearMigrationReceipt` off `Tx.Reply()` onto `stagedReplyQueues` with coordinated receipt/capacity helper updates so migration lifecycle and idempotent recovery paths never clone `Entries` or `Contacts`.
- **(10921) (technical, auto-confirmed; design autonomous finding):** Evaluate expiry for directly accessed caller and contact-peer IDs against the transaction's staged queues using the publication caller's `mailboxNow()`, even when the committed expiry bound says no global pass is due. A queue emptied by the same claim can make an old entry newly eligible; preserve generic drop-and-recreate behavior, including removal of old Contacts and Hidden. Rejected: committed-bound-only eligibility, which misses previously queued expired entries (`agents-plugin-tool/internal/mcp/mailbox_tools.go#L428`, `mailbox_runtime.go#L501`, `agents-plugin-tool/internal/wsmailbox/reply_expiry.go#L49-L65`, `#L105-L108`).
- **(10922) (technical, auto-confirmed; design autonomous finding):** Stage the expiry bound recomputed by a due or uninitialized pass and publish it only after successful ring append, including a pass with no deletions. Fold in the transaction's own deltas and preserve any fresher bound recomputed by `maybeRotate`, which runs before `commitHolds`. Rejected: retaining a stale due bound after the pass, which would force repeated full scans, or publishing it before append succeeds (`agents-plugin-tool/internal/wsmailbox/memstore_instance.go#L192-L205`, `reply_expiry.go#L65-L66`, `#L91-L119`).
- **(10923) (technical, auto-confirmed; design autonomous finding):** Generic `Tx.Reply()` adopts any staged targeted-entry overlay, and targeted entry access uses `tx.reply` once it exists, so both call orders preserve the same edits and queue map. Rejected: an independent overlay lost by `Tx.record()`'s exclusive full-reply and queue-only branches. Extend mixed-order coverage to both targeted/generic orders (`agents-plugin-tool/internal/wsmailbox/memstore.go#L510-L544`, `memstore_instance.go#L227-L243`, `reply_queue_tx_test.go#L100-L160`).
- **Compatibility Tier (`release-compatibility.md`):** **T0 transparent.** No MCP tool/argument, `/mcp` hello, on-disk mailbox ring/snapshot record shape, receipt/prefix serialization format, or config/rsrc manifest field changes. Existing exported Go APIs (`Store.LoadReply`, `Store.LoadReplyIfChanged`, `Tx.Reply`, `WithReplyLock`) retain their exact private-copy and in-place mutation persistence semantics.
- **Rejected alternatives:**
  - *Root A + Root B only, deferring Root C (`(10898)` option `b`)*: rejected because `mailbox.send` fanout and contact-bearing `claimMail` remain steady-state write roots under multi-agent load.
  - *Shallow-cloning `Tx.Reply()` or returning aliased committed `Contacts` maps*: rejected because `TestMemStoreInPlaceContactWritePersists` (`memstore_test.go:714-740`) and rollback/diff persistence require private mutable `Contacts` on generic `Tx.Reply()`.
  - *Adding a new read cache or COW snapshot wrapper (Options D/E)*: rejected because `LoadReply`/`LoadReplyIfChanged` have zero production callers and dashboard/SSE/WB reads already use narrow projections.
  - *Residency / `literalStore` / FD work (`(10892)=a`)*: explicitly dropped from Track B scope.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Binding manuals: `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`.
- Preserve `instance.mu` serialization and atomic rollback: any callback error or ring append failure must leave committed `Entries`, `Contacts`, queues, expiry state, and revisions untouched.
- Preserve all existing contracts: `TestMemStoreInPlaceContactWritePersists`, nil-vs-empty `Contacts` handling, self/hidden/companion/contact filters, `RecordContact` replacement-before-write behavior (update stale comment at `wsmailbox/replyid.go:93-95` if touched), strict 30-day expiry boundaries, malformed-timestamp expiry, queued/held entry protection, private witness/receipt serialization, receipt ordering, prefix recovery, holds, capacity/guard charges, claim hooks, named presence updates, history recording, and mixed queue-first / reply-first transaction ordering (`reply_queue_tx_test.go`).
- Introduce zero new retained caches or generation-history lists (`performance.md`); transaction overlays must live strictly for the transaction and clear on commit/abort.
- Pure Go backend scope only (`agents-plugin-tool/internal/wsmailbox/`, `agents-plugin-tool/internal/mcp/`); zero frontend/JS/TS/CSS/whiteboard edits.
- Follow `rule.unified-test-wait-criteria` (`testing.md`) and `policy.worker-race-test-scope` (targeted `-race -run`, not mega-package `-race`).

## Prior Decisions

- 261224-refactor-split-core-stores-docs-xml-mail-wave2 (2026-12-24, commit 040dda624f): "Pure mechanical zero-behavior-change same-package split per 261224-refactor-split-core-stores-docs-xml-mail-wave2 (T0 transparent)." — bearing: supports
- 261223-refactor-daemon-mailbox-spawn-and-index-idle-churn (2026-12-23, Decisions): "Keep `wsmailbox`'s `ReplyRetention = 30*24h` (`replyid.go:226-228`) unchanged and eliminate churn purely by removing full-registry clone overhead." — bearing: constrains
- 376b74b58e (2026-12-23, commit): "Alternatives rejected: feeding a nil/empty-Entries ReplyStore into diffReply (would delete every entry)" — bearing: constrains
- 1aed737c19 (2026-12-23, commit): "Why: hot dashboard sweep/page, whiteboard panel, and mailbox correspondents paths cloned the whole 30-day reply registry via LoadReply() per session/read" — bearing: supports
- 24a6c105f6 (2026-12-15, commit): "Cold redirect reads must leave the shared mailbox mutex free." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Root A/C: agents-plugin-tool/internal/mcp/mailbox_tools.go#L427-L453 and mailbox_runtime.go#L481-L531; Root B: agents-plugin-tool/internal/wsmailbox/session_migration.go#L55-L263 and migration_reservation.go#L171-L218 |
| scope.surface | cross-module | wsmailbox.Tx mutation path consumed by mcp; existing Store.Update and WithReplyLock at agents-plugin-tool/internal/wsmailbox/memstore.go#L314-L392 |
| scope.new_public_symbol | yes | Internal-package Go Tx mutation access is required across wsmailbox and mcp by Root C; no new MCP or wire symbol; exact Go signature remains implementation work |
| scope.new_type_contract | unknown | The confirmed targeted mutation contract does not prescribe whether a new named Go type is introduced |
| scope.test_surface | existing | All 20 named Phase 1 test files exist; agents-plugin-tool/internal/wsmailbox/reply_queue_tx_test.go#L35-L192 and internal/mcp/mailbox_recv_concurrency_test.go#L21; new test filenames are unspecified |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsmailbox/memstore.go#L510-L544 stagedReplyQueues; memstore_instance.go#L235-L243 queue-only delta; reply_expiry.go#L81-L119 expiry metadata |
| complexity.side_effect_risk | high | Transaction edits touch queues, history, receipt recovery, hold callbacks and ring replay; agents-plugin-tool/internal/wsmailbox/memstore_instance.go#L192-L205 and session_migration.go#L55-L263 |
| risk.correctness | high | Private Contacts, mixed entry/queue staging, append rollback, and due-expiry staging must preserve committed state; agents-plugin-tool/internal/wsmailbox/memstore_instance.go#L192-L243 and reply_queue_tx_test.go#L35-L192 |
| risk.fit | moderate | Three confirmed production roots span migration helpers and MCP publication; agents-plugin-tool/internal/mcp/mailbox_runtime.go#L481-L531 and internal/wsmailbox/migration_reservation.go#L126-L218 |
| risk.test | high | Existing N=2000 staging benchmarks do not commit; new operation-separated N=0/N=2000 benchmarks and transactional expiry rollback tests are required; agents-plugin-tool/internal/wsmailbox/idle_churn_test.go#L18-L62 and #L172-L191 |
| risk.security_or_contract | high | Mail claim uniqueness, private receipts, migration capacity, durable replay and T0 formats must remain unchanged; agents-plugin-tool/internal/wsmailbox/session_migration.go#L12-L47 and remote_admission_test.go#L491 |

## Phases

### Phase 1: Eliminate full cloneReplyEntries on claim, publish/send, and migration write roots

Implement Root A (`claimMail` deferred reply access), Root C (internal targeted per-entry reply mutation on `wsmailbox.Tx` + MCP publish/send/contact-bearing claim callers), and Root B (migration queue-only `stagedReplyQueues` refactor) while keeping generic `Tx.Reply()` / `WithReplyLock` / `LoadReply*` semantics and all on-disk T0 shapes unchanged.

**Verification boundary:**
- Run existing `wsmailbox` suites (`memstore_test.go` incl. `TestMemStoreInPlaceContactWritePersists`, `reply_projection_test.go`, `reply_queue_tx_test.go`, `reply_expiry_test.go`, `snapshot_test.go`, `session_migration_test.go`, `remote_admission_test.go`, `queue_holds_test.go`) and `mcp` mailbox suites (`mailbox_recv_concurrency_test.go`, `lead_mail_test.go`, `hosted_login_test.go`, `hosted_ring_test.go`, `do_tool_test.go`, `return_shape_struct_test.go`, `mailbox_history_test.go`, `mailbox_tools_test.go`, `mailbox_legend_test.go`, `dashboard_reply_entry_test.go`, `dashboard_mailbox_memo_test.go`, `dashboard_read_cache_test.go`).
- Add focused unit, parity, rollback, and restart tests covering:
  1. Empty and senderless-system-only `claimMail` avoiding full `Entries`/`Contacts` clones while preserving named presence, queue holds, claim hooks, history, and receipt/prefix normalization.
  2. Targeted per-entry publish/send/contact-bearing claim parity with generic `Tx.Reply()`, callback/append rollback, due-expiry staging + rollback without premature committed-state mutation, mixed queue+entry staging, and reopen persistence. Include a claim that empties an expired caller queue and recreates the entry without its old Contacts/Hidden, expired directly accessed peers, and parity when mailboxNow differs from storeNow. Verify that a due/uninitialized pass refreshes the expiry bound after successful commit even when it deletes nothing, avoids repeated full scans, preserves a bound recomputed by maybeRotate, and leaves metadata unchanged on append failure. Extend TestReplyQueueTxMergesEntriesAndQueuesEitherOrder for targeted/generic entry access in both orders together with queue edits.
  3. Migration reserve/release/transfer/clear queue-only parity (witness/receipt serialization, ordering, prefix recovery, holds, capacity/guard charges, idempotent recovery, rollback).
- Run targeted `-race` tests for concurrent explicit/automatic `claimMail`, concurrent send/publish with targeted entry mutation, and migration transactions.
- Add matched before/after `go test -bench -benchmem` benchmarks (`N=0` new empty-registry case and `N=2000` matching the existing fixed fixture in `wsmailbox/idle_churn_test.go`; include actual transaction commits rather than only the existing discarded queue-staging benchmark) separating empty claim, senderless-system-only claim, contact-bearing claim, single-entry publish/send, and migration queue-only transactions, reporting B/op and allocs/op deltas directly.
