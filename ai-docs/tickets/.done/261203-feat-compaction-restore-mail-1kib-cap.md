---
title: "컴팩션 복원 메일 1 KiB 상한 및 mailbox.read 포인터 페어링"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b62b95c681a975a1
sage-review-design-reviewed: b62b95c681a975a1
completed: 2026-12-03
---

# Cap restored mail at 1 KiB and pair mailbox.read pointers

## Background

Large historical subagent reports consume the restored dialog budget and crowd
out the conversation needed to resume work. Bound historical mail previews and
retain a direct route to the full message, while preserving new unread input
per owner decision `(54)=a`.

### Verified source baseline

Evidence below was read in this worktree at develop `f8267cd3` (baseline
`f8267cd38`); the target source tree has no diff against that revision.
Paths below are relative to `agents-plugin-tool/internal/`. Line references
are evidence anchors; locate implementation by the named symbols.

- `wscompact/checkpoint.go:14-15` sets `DialogBytes = 40 << 10`.
  `wscompact/dialog.go:216-245` (`BuildDialog`) renders every item against
  the whole inner budget, then selects whole entries newest first and breaks
  at the first item exceeding the remaining budget. A large mail wake can
  consume nearly the entire allowance or stop selection before older recent
  dialog is included. `wslive/snapshot.go:78` defines the raw text limit as
  `TextBytes = 64 << 10`; that is not a restore preview limit.
- `wscompact/dialog.go:350-373` renders `DialogMail`, including an empty-body
  `<mail history-key="..."/>` stub. At `375-398`, `DialogWake` annotates mail
  envelope identities but bounds the wake against the full inner budget;
  it does not inherit the stub's history key or add a mailbox retrieval hint.
- `wscompact/ring.go:82-108` (`BuildRingDialog`) copies `HistoryKey` into
  mail items, but builds wake items independently. At `126` it calls
  `BuildDialog` with `DialogBytes`. Pair before rendering/budget selection
  so a separately omitted stub cannot strand a truncated wake.
- The pairing precedent `wslive/ctxbreakdown.go` (`45-50` bounds the backward
  scan to 64; `210-233` `pairMail` consumes the newest unpaired received-mail
  line for the wake's peer and maps anonymous `unknown` to `system`) is an
  accounting-only heuristic and can pair the wrong delivery when multiple mails
  from one peer exist. The stricter precedent is
  `wsdashboard/conversation_mail_wake.go:54-117` (`linkMailWakes`), which
  accepts only a unique match and explicitly forbids using claim time or
  proximity to choose between repeated/reclaimed records. Furthermore,
  `mcp/live_snapshot.go:983-998` (`mailRingLines`) records `Direction`, `Peer`,
  `Title` (scrubbed capped first line), `BodyBytes` (`len(e.Body)`, raw history
  body length), and `HistoryKey` on stubs (no full body or sent time). By
  contrast, `wslive/wake.go:20-26` sets a mail wake's `BodyBytes` to the length
  of the entire scrubbed wake text (batch head, `mail from ...:` envelope,
  relation line, and body), and `BuildRingDialog` (`wscompact/ring.go:100-107`)
  does not currently copy `e.BodyBytes` or `e.Truncated` onto wake items.
- `wsagent/children.go:1238-1258` (`ReportText`/`reportBody`) prefixes runner
  turn-done reports with `[subagent <addr> ...] turn <status>`, so a child's
  own `mailbox.send` message and a runner turn-done notice are distinct
  deliveries with different body hashes.
- `mcp/workflow_manual.go:189-190` retains five recent entries and a 10 KiB
  section budget. `renderRecentMailRestoreSection` at `252-313` computes
  per-entry space (`278`: currently 4096), then reserves a truncation hint
  with `mailbox.read(id: ...)` (`279-294`). Keep its section and count bounds.
- `wscompact/projection.go:14-17` makes `MailProjection` transient and
  read-free. `44-48` hashes the original escaped body before preview bounding.
  `109-140` collects mail blocks, mail wakes and recent mail; self-closing
  mail stubs do not match `mailBlockRE` (`35`). `169-205` matches stable keys
  first, otherwise requires cross-source, one-to-one agreement on timestamp,
  peer, direction and body identity. This explains why timestamp drift can
  defeat an otherwise identical duplicate. It also deliberately retains two
  identical messages within one source. `210-238` rewrites only derived text,
  choosing a canonical body and references; `243-259` repairs aliases.
- `wsagent/compaction.go:2433-2444` (`compactInput`) prepends the restored note
  to the real input, then projects the combined payload. Historical and live
  input therefore coexist at this boundary. `wscompact/projection.go:142-152`
  recognizes triggering mail outside protected historical sections, and
  `210-215` preserves its escaped body. Never apply a blanket cap here.
- `wsagent/native_session_recovery.go:43-76`
  (`queueNativeRecoveryRestore`) reads the transcript ring, omits compaction
  cuts, calls `BuildRingDialog`, and inserts its dialog in a checkpoint.
  Shared rendering changes must cover this crash/missing-history fallback too.

### Full-body retrieval and restart evidence

`wsmailbox/history.go:15-39` describes the full-body history window and declares
`HistoryCap = 100` (sent and received combined), with 30-day idle retention.
`trimHistory` at `146-151` keeps only the newest 100. Pointers promise retrieval
within existing retention, not indefinite archival.

The writer `wsmailbox/memstore.go:465-477` (`Tx.AppendHistory`) retains the body
in history entries; `658-671` (`instance.update`) appends the transaction to the
restore ring before applying it to memory. The history map belongs to snapshot
state (`523-532`). On daemon reopen `openInstance` (`568-599`) loads the ring;
`wsmailbox/ring.go:228-264` (`loadSegment`) decodes the snapshot and replays
committed deltas. `wsmailbox/memstore.go:935-948` applies history deltas and trims
the window. Thus history survives restart without relying on graceful export.
A torn uncommitted last record is outside that guarantee.

The reader `wsmailbox/memstore.go:389-399` (`Store.History`) copies the in-memory
window newest first. `mcp/mailbox_history.go:88-95` (`readMailboxHistory`) reads
that store; `276-337` (`handleMailboxRead`) resolves an exact ID (or unambiguous
prefix) and returns `matched.Body` without preview truncation. Use the full
history ID in hints to avoid ambiguous prefixes.

## Decisions

- Owner `(54)=a` settles a 1 KiB (1024-byte) limit for each restored mail wake
  and aligns each recent-mail entry to that same cap. Preserve an explicit
  `[truncated; call mailbox.read(id: "<id>") for full body]` pointer whenever
  a paired mail entry with a `HistoryKey` is shortened (for unmatched/legacy
  mail wakes without a recoverable `HistoryKey`, see `(58)=a`). Budget the
  rendered preview and hint/notice together; account for framing/identity
  overhead so the containing section still fits.
- **(58)=a (owner confirmed)** When an oversized (`> 1 KiB`) historical
  `<wake cause="mail">` has no recoverable `HistoryKey` (legacy record, absent
  stub, or ambiguous match), still cap it at 1 KiB and emit the generic
  pointer-free truncation notice
  `[mail body truncated at 1 KiB; full body not retained in mailbox history]`,
  budgeting the preview and notice together within the 1 KiB ceiling without
  fabricating an unresolvable `mailbox.read(id)` pointer. *Rejected:* leaving
  unmatched oversized wakes uncapped (governed only by the 40 KiB dialog
  budget), which allows legacy or unmatched large wakes to crowd out recent
  dialog.
- **(59)** Per `(54)=a`'s scope (`<wake cause="mail">` and `<recent-mail>`),
  outgoing `<mail>` blocks synthesized without a `HistoryKey` (e.g., from
  `mailbox.send` tool calls) remain governed by the existing 40 KiB dialog
  budget rather than the 1 KiB cap, avoiding shortening text without a retrieval
  pointer.
- **(60)** Pair received `<mail history-key="..."/>` stubs with corresponding
  `<wake cause="mail">` deliveries using unique-match provenance (`Peer`,
  `Title`, extracted body byte length vs stub `BodyBytes`, direction, and
  one-to-one ordering) following `wsdashboard/conversation_mail_wake.go`
  (`linkMailWakes`: extract the body from the wake envelope rather than
  comparing stub `BodyBytes` to raw wake `BodyBytes`; for 64 KiB-truncated
  wakes, derive body length from wake `BodyBytes` minus intact header/envelope
  bytes, and leave wakes whose length shifted under session-key scrubbing
  unpaired), leaving ambiguous matches unpaired rather than stealing an ID.
  Carry the ID into derived restore text without a new persisted field. Timer,
  exec and user wakes retain their existing behavior. *Rejected:* newest-unpaired
  same-peer selection (`wslive/ctxbreakdown.go` `pairMail`), which can assign
  the wrong stub across multiple same-peer deliveries.
- **(61)** Tighten projection deduplication only for duplicate representations
  of the same delivery across restore sources (e.g., one history entry or
  turn-done notice rendered across `<wake cause="mail">`, `<recent-mail>`, and
  `<mail>` blocks) where stable keys or demonstrable cross-source identity
  prove one delivery, with timestamp-drift tolerance bounded to the observed
  time sources (envelope `sent_at`, history `at=`, ring `rec.At`). A child's
  own `mailbox.send` report and a runner turn-done notice
  (`[subagent <addr> ...] turn <status>`) are distinct deliveries and must
  never be merged. Body equality alone must never merge distinct deliveries;
  retain ambiguous cases rather than discard messages. *Rejected:* unbounded
  timestamp-drift tolerance or merging distinct child `mailbox.send` and
  turn-done deliveries.
- Compatibility is **T0** under `ai-docs/manuals/release-compatibility.md`:
  this changes prompt/restore text only. The existing writer and reader paths
  above continue storing/replaying full bodies under the same history shape;
  old binaries read unchanged records and may render larger previews, while
  new binaries reopen those records and derive capped previews again. No
  hello, tool signature, protocol, raw ring shape or schema migration changes
  are authorized. Reconfirm this verdict against the implemented diff.
- Owner decisions `(54)=a` and `(58)=a` are settled; do not reopen them as
  design choices during implementation.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Unread mail arriving between compaction queueing and reload is triggering
  input outside `<ws-restore>` and is NEVER truncated, even when its body
  matches an older historical preview. Preserve delivery/acknowledgement state
  and full-body availability. Projection must not replace this only full live
  copy with a reference to a truncated historical canonical body.
- Keep mailbox restore-ring persistence and the existing 100-entry combined
  history window intact. Do not truncate stored bodies or change retention.
- Native recovery must carry usable `mailbox.read` pointers with shortened mail
  wakes when a `HistoryKey` is recovered; pointers must not depend on the
  separate stub surviving selection. Handle unmatched/legacy oversized wakes per
  `(58)=a` (cap at 1 KiB with the generic pointer-free notice) without
  fabricating an ID or pairing unrelated mail. Preserve UTF-8, redaction and
  closing-tag escaping.
- Keep the 40 KiB dialog budget, five-entry recent-mail count and 10 KiB
  recent-mail section budget. Shrinking eager MCP tool schemas is explicitly
  out of scope and belongs to a separate discussion/topic.
- Keep pairing/projection memory-only; do not add per-preview file reads or
  mailbox mutations.

## Prior Decisions

- 8af4e175 (2026-12-01, commit): "Use a transient MailProjection over the complete already-budgeted delivered string." — bearing: constrains
- 0af99b55 (2026-11-27, commit): "Compatibility tier: T0 transparent (prompt text formatting only; zero wire, schema, storage, or file-I/O changes)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wscompact/dialog.go, ring.go, projection.go; internal/mcp/workflow_manual.go; existing recovery tests |
| scope.surface | cross-module | Shared wscompact rendering feeds mcp restore and wsagent native recovery |
| scope.new_public_symbol | no | Phase 1 reuses BuildDialog, BuildRingDialog and MailProjection; no new exported symbol specified |
| scope.new_type_contract | no | Decisions retain persisted fields, tool signatures and schemas |
| scope.test_surface | existing | agents-plugin-tool/internal/wscompact/wscompact_test.go#L446-L482; existing mcp, wsagent and wsmailbox fixtures |
| complexity.reuse_points | confirmed | Read BuildDialog, BuildRingDialog, MailProjection, renderRecentMailRestoreSection, linkMailWakes and ctxAcc.pairMail |
| complexity.side_effect_risk | moderate | Derived rendering spans normal restore and native recovery; delivery state must remain intact |
| risk.correctness | high | Wrong pairing or deduplication can discard distinct mail or replace full live input |
| risk.fit | moderate | One-to-one provenance must hold across legacy wakes and cross-source timestamp drift |
| risk.test | high | Requires queue/reload ordering, UTF-8 budgets, recovery and restart retention verification |
| risk.security_or_contract | moderate | Preserve redaction, closing-tag escaping and full-body retrieval under unchanged retention |

## Phases

### Phase 1: Bound historical mail and preserve retrieval through recovery

Implement the shared dialog cap and stub/wake pairing in wscompact's derived
items/rendering, align `renderRecentMailRestoreSection` to 1024 bytes, and
make safe projection improvements as one reviewable behavior slice. Inspect
all callers/readers of changed shared helpers before editing. Reuse stable
history keys and original-body hashes, reserving hint/framing bytes before
newest-first selection and before projection changes the payload. Do not solve
selection pressure by globally truncating the final combined input.

Acceptance and verification:

- Reproduce a near-64 KiB mail wake among recent user/assistant/tool entries.
  Assert the capped mail preview retains its full ID pointer, preserves the
  surrounding recent dialog tail, and respects the 40 KiB dialog budget.
  Cover 1024-byte boundaries, multibyte UTF-8, escaping and projection overhead.
- Exercise paired stubs, multiple same-peer deliveries, anonymous/system
  senders, absent stubs, ambiguous matches and older records. Assert no ID is
  invented or stolen from another delivery, unmatched/legacy oversized
  (`> 1 KiB`) mail wakes are capped at 1 KiB with the generic pointer-free
  notice `[mail body truncated at 1 KiB; full body not retained in mailbox history]`
  and no `mailbox.read` pointer, non-mail wakes render as before, and outgoing
  `<mail>` blocks without a `HistoryKey` stay governed by the existing dialog
  budget.
- Exercise five large recent-mail bodies; assert each entry stays within
  1024 bytes with its complete retrieval hint and the section within 10 KiB.
- Cover duplicate representations of the same delivery across restore sources
  (including turn-done notices appearing in both dialog and recent-mail) and
  bounded cross-source timestamp drift when identity is proven. Keep separate
  keys, distinct child `mailbox.send` vs runner turn-done reports, same-source
  repeated bodies, different senders/directions and ambiguous equal-body
  deliveries distinct. Repeated projection must preserve valid references and
  retrieval hints.
- Queue compaction, then deliver a large unread report before reload. Assert
  the full triggering body remains outside historical restore sections,
  including when it duplicates an old capped preview; check no delivery state
  mutation occurs from rendering.
- Exercise native missing-history fallback and assert it receives the same
  capped, correctly paired dialog. Retrieve the original full body via
  mailbox.read before and after reopening the mailbox store/daemon, and cover
  101 entries to prove only the existing oldest-entry eviction occurs.
- Extend the existing `TestRecoveryMailProjectionWholePayload`,
  `TestRecoveryMailProjectionAfterBudget` and dialog tests in
  `wscompact/wscompact_test.go`, plus relevant mcp recent-mail/mailbox history,
  wsagent recovery and wsmailbox restart fixtures. Use event-driven ordering
  for queue/reload races. Run targeted changed-package tests on w5090 during
  iteration, then the project's required build/tests and a broader race gate
  once; record commands and actual output in the implementation Result.

### Result (7b01fe55) - 2026-12-03

Implemented Phase 1 across four commits (`aed7ac2e`, `a3644862`, `7c8cc55c`, `7b01fe55`):

- **Shared `wscompact` 1 KiB cap, pre-budget unique pairing, and `MailProjection` (`aed7ac2e`, `7b01fe55`):**
  - `agents-plugin-tool/internal/wscompact/ring.go`, `dialog.go`: propagated `RingMail`/`RingWake` `Truncated` and `BodyBytes` onto unexported `DialogItem` fields; implemented global one-to-one `pairMailWakes` (modeled on `linkMailWakes`) right after `FoldToolRuns` and before rendering/budget selection, covering multi-message batch headers, `[senders: ...]` legends, relation lines, 64 KiB-truncated wakes (`wake.BodyBytes - headerBytes`), peer-lead/Companion Brain title parity, anonymous `"unknown"` -> `"system"` normalization, and rejecting ambiguous/scrub-shifted/legacy `BodyBytes==0` pairs without stealing or fabricating IDs.
  - Capped historical `<wake cause="mail">` and keyed `<mail>` blocks to 1024 bytes (including framing, mandatory truncation notice, and surviving-envelope projection overhead), emitting paired `mail-id="<full-id>"` + `[truncated; call mailbox.read(id: "<full-id>") for full body]` (preserving `TestRecoveryMailProjectionAfterBudget`'s `!Contains("history-key")` invariant) or `(58)=a` pointer-free `[mail body truncated at 1 KiB; full body not retained in mailbox history]` for unmatched/legacy oversized wakes; left non-mail wakes and unkeyed outgoing `<mail>` blocks governed by the 40 KiB dialog budget per `(59)`.
  - `agents-plugin-tool/internal/wscompact/projection.go`: added `mail-id`/ring-clock extraction, `"unknown"` -> `"system"` peer normalization, trailing `<ws-ambient>` boundary handling, 3-pass grouping with bounded 10-second causal cross-source drift (`T_send <= T_recv <= T_ring`) and strict 1-to-1 ambiguity guards, reference-provenance reattachment for repeated-projection idempotency, and canonical precedence (`untruncated > truncated`, `triggering-mail > historical`, `mailbox.read hint > generic notice`) so live unread triggering mail outside `<ws-restore>` is never truncated or replaced by a reference to a truncated historical preview.
  - `agents-plugin-tool/internal/wscompact/wscompact_test.go`, `mail_restore_cap_test.go`: extended existing projection tests and added full boundary, UTF-8, escaping, pairing, batched 15-envelope wake, causal drift, negative-separation, idempotency, and zero-file-I/O regressions.
- **`mcp` recent-mail 1 KiB cap and mailbox history reopen/retention tests (`a3644862`):**
  - `agents-plugin-tool/internal/mcp/workflow_manual.go`: aligned `renderRecentMailRestoreSection` to 1024 bytes per entry with 80-byte projection reserve, exact multi-line 2-space indentation accounting, CRLF-trimmed `body-sha`, upfront max-footer reservation, and fixed the hint double-indent bug while retaining the 5-entry and 10 KiB section caps.
  - `agents-plugin-tool/internal/mcp/workflow_manual_state_test.go`, `mailbox_history_test.go`, `agents-plugin-tool/internal/wsmailbox/memstore_test.go`: verified five large Unicode/closing-tag/multiline recent-mail entries within 1024 B each and 10 KiB total, `mailbox.read` verbatim full-body retrieval before and after persistent store reopen/kill, and 101-entry combined history evicting only the single oldest entry.
- **`wsagent` compaction queue/reload and native missing-history recovery tests (`7c8cc55c`):**
  - `agents-plugin-tool/internal/wsagent/restore_bundle_test.go`, `native_session_recovery_test.go`: verified event-driven queued compaction + >4 KiB unread report delivery before reload (including equal/newer-timestamp duplicates of capped historical previews, unchanged queue/drain state, and idle non-redelivery) and missing-native-session fallback carrying capped paired ~60 KiB mail (including budget-evicted stubs), legacy unmatched generic truncation, preserved dialog tail within 40 KiB, and full-body retrieval before/after mailbox store reopen.
- **Lite code review (`code-review-lite`, one pass, `c84b5f4f-01-findings.md`):**
  - Found 1 Important issue: batched mail wakes with 13+ envelopes reserved projection allowance against all unbounded envelopes, exhausting the 1024 B budget and dropping preview/notice. Fixed in `7b01fe55` via `formatRestoredMailWake` reserving framing and notice first and charging projection overhead only for surviving envelopes, with 15-envelope `BuildDialog`/`BuildRingDialog` and repeated-projection regressions.
- **T0 compatibility reconfirmed:** diff touches only derived in-memory restore text formatting, unexported `DialogItem` fields, and tests; zero exported symbol, `/mcp` hello, tool schema, wire, persisted ring/store shape, or retention changes; zero file I/O added to pairing/projection.

Verification (run locally on darwin/arm64 `go1.26.2` from `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE`; `w5090` remote unavailable on macOS worktree):
- `git diff --check`: exit 0 (no output)
- `env -u WS_MCP_NAMESPACE go vet ./...`: exit 0 (no output)
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: exit 0 (no output)
- `env -u WS_MCP_NAMESPACE go build -o /dev/null ./cmd/ws-mcp`: exit 0 (no output)
- `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil`: `ok  github.com/kang-sw/devenv/internal/wstestutil 3.766s` (includes `TestTestwaitRatchet`)
- `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wscompact ./internal/wsmailbox ./internal/werk`:
  - `ok  github.com/kang-sw/devenv/internal/wscompact 8.489s`
  - `ok  github.com/kang-sw/devenv/internal/wsmailbox 8.224s`
  - `ok  github.com/kang-sw/devenv/internal/werk 8.219s`
- `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/mcp -run 'TestRecovery|TestRenderHostedRestoreBundle|TestHostedRestoreBundle|TestMailboxHistory|TestMailboxRead|TestLeadMail'`: `ok  github.com/kang-sw/devenv/internal/mcp 22.485s`
- `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsagent -run 'TestRecovery|TestMissingNativeSession|TestRestoreBundle|TestCompaction'`: `ok  github.com/kang-sw/devenv/internal/wsagent 25.412s`
- Pre-fix broader `-race` gate also ran the full `internal/wsagent` package (`ok  github.com/kang-sw/devenv/internal/wsagent 448.003s`).


## Resolution (2026-12-03)

Completed Phase 1 (commits aed7ac2e, a3644862, 7c8cc55c, 7b01fe55) on impl/track/v0.55.1/oink-kitty-truce; lite code review finding fixed, T0 compatibility reconfirmed, and build/vet/race tests verified.
