---
title: "컴팩션 복원 메일 1 KiB 상한 및 mailbox.read 포인터 페어링"
---

# Cap restored mail at 1 KiB and pair mailbox.read pointers

## Background

Large historical subagent reports consume the restored dialog budget and crowd
out the conversation needed to resume work. Bound historical mail previews and
retain a direct route to the full message, while preserving new unread input.
This is accepted backlog for owner decision `(54)=a`, not implementation work.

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
- The pairing precedent is actually `wslive/ctxbreakdown.go`, not wsagent:
  `45-50` bounds the backward scan to 64; `210-233` (`pairMail`) consumes the
  newest unpaired received-mail line for the wake's peer and maps anonymous
  `unknown` to `system`. This is an accounting precedent, not proof that
  arbitrary messages with the same sender are interchangeable.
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
  mail is shortened. Budget the rendered preview and hint together; account
  for framing/identity overhead so the containing section still fits.
- Pair received `<mail history-key="..."/>` stubs with corresponding
  `<wake cause="mail">` deliveries using existing delivery provenance and
  one-to-one ordering. Carry the ID into derived restore text without a new
  persisted field. Timer, exec and user wakes retain their existing behavior.
- Tighten projection deduplication where stable keys or demonstrable
  cross-source identity prove one delivery: include duplicate child report /
  turn-done representations and timestamp drift with matching body SHA.
  Body equality alone must never merge distinct deliveries; retain ambiguous
  cases rather than discard messages.
- Compatibility is **T0** under `ai-docs/manuals/release-compatibility.md`:
  this changes prompt/restore text only. The existing writer and reader paths
  above continue storing/replaying full bodies under the same history shape;
  old binaries read unchanged records and may render larger previews, while
  new binaries reopen those records and derive capped previews again. No
  hello, tool signature, protocol, raw ring shape or schema migration changes
  are authorized. Reconfirm this verdict against the implemented diff.
- No decisions remain open. The next conversation decision ID is `(55)`;
  do not reopen `(54)` as a design choice during implementation.

## Constraints

- Unread mail arriving between compaction queueing and reload is triggering
  input outside `<ws-restore>` and is NEVER truncated, even when its body
  matches an older historical preview. Preserve delivery/acknowledgement state
  and full-body availability. Projection must not replace this only full live
  copy with a reference to a truncated historical canonical body.
- Keep mailbox restore-ring persistence and the existing 100-entry combined
  history window intact. Do not truncate stored bodies or change retention.
- Native recovery must carry usable mailbox.read pointers with shortened mail
  wakes; pointers must not depend on the separate stub surviving selection.
  Handle unmatched/legacy wakes without fabricating an ID or pairing unrelated
  mail. Preserve UTF-8, redaction and closing-tag escaping.
- Keep the 40 KiB dialog budget, five-entry recent-mail count and 10 KiB
  recent-mail section budget. Shrinking the 40 eager MCP tool schemas is
  explicitly out of scope and belongs to a separate discussion/topic.
- Applicable AGENTS.md Implementation Conventions for implementation paths:

  | paths | manual |
  |---|---|
  | `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
  | `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
  | `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |

  Read these before implementation. Keep pairing/projection memory-only;
  do not add per-preview file reads or mailbox mutations.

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
  senders, absent stubs and older records. Assert no ID is invented or stolen
  from another delivery and non-mail wakes render as before.
- Exercise five large recent-mail bodies; assert each entry stays within
  1024 bytes with its complete retrieval hint and the section within 10 KiB.
- Cover duplicate child report / turn-done and cross-source timestamp drift
  when identity is proven. Keep separate keys, same-source repeated bodies,
  different senders/directions and ambiguous equal-body deliveries distinct.
  Repeated projection must preserve valid references and retrieval hints.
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

This ticket drafting change requires ticket guardrail verification only;
implementation tests above remain future work. No production code changes or
schema-size work belong to the drafting commit.
