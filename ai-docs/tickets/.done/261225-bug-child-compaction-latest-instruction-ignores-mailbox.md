---
title: 호스트 자식 세션 컴팩션 시 부모 메일박스 후속 지시 누락 수정
related:
  261225-bug-wsagent-stop-tree-pre-barrier-mail-residual-flake: ready sibling inspecting the same mail delivery files (runner_conv_input.go, queued_mail_steer.go, durable_steer.go, runner_conv_kick_input.go); no ordering, expect merge overlap
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 313c695c36494549
sage-review-completeness-reviewed: 313c695c36494549
completed: 2026-12-25
---

# Fix Child Compaction Latest Instruction Ignoring Parent Mailbox Assignments

## Background

During live operation (dogfood `#499`), a long-lived hosted child session (push runner driven by sequential parent `ws/mailbox.send` follow-ups) underwent compaction and received a `<compaction-checkpoint>` whose `<task>` -> `### Latest instruction` section held an obsolete 2026-12-15 push target instead of its newest parent mailbox assignment, followed by `Continue the work that was pending.`. The worker re-executed the stale push; only OID preconditions prevented damage. Any long-lived hosted child driven by parent mailbox follow-ups is exposed to stale outward or destructive replays across compaction.

Root cause in `agents-plugin-tool/internal/wsagent/`:
- `Record.InitialPrompt` and `Record.LatestInstruction` (`internal/wsagent/record.go:267-274`) feed the worker-only `<task>` block (`### Original prompt` / `### Latest instruction`) via `compaction_evidence.go:379-380` and `wscompact/checkpoint.go:223-242`.
- `recordWorkerInstruction` (`internal/wsagent/compaction.go:386-401`) is called only at spawn (`spawn.go:177`), queued inbox turn kicks (`runner_conv_kick_input.go:607,735`), and steered inbox inputs (`children.go:546`).
- Mailbox delivery takes a separate path (`mailChanged` at `runner_conv_input.go:22` -> `Drain` returning `[]ClaimedMail` -> `steerMailBatch` [`steerDurableMail`, `steerConfirmedMail`, write-only inline loop in `queued_mail_steer.go:55-105`] or held `rec.Mail` -> turn kick `runner_conv_kick_input.go:87,453-454,597,726` or `<held-mail>` consumption `unanswered_continuation.go:82`). None of these paths ever call `recordWorkerInstruction`.
- The ring fallback `workerTaskFromRing` (`compaction.go:406-420`) reads only `RingUser` entries, while mailbox messages write title-only `RingMail` entries (`internal/mcp/live_snapshot_intake.go:746-764`) and `wakeEvent("mail","mailbox",...)`, so compaction rotation cannot recover parent mailbox assignments from the ring either.
- Separately, `recordWorkerInstruction` (`compaction.go:398-400`) writes `rec.LatestInstruction = trimmed` only when `trimmed != rec.InitialPrompt` and never clears `rec.LatestInstruction` when a later instruction matches `rec.InitialPrompt` (`Spawn='A' -> Mail1='B' -> Mail2='A'` leaves stale `'B'` stuck in `### Latest instruction`).

## Decisions

- **(8000) [technical] Record parent mailbox assignments into `Record.LatestInstruction` at claim time inside `mailChanged` via persisted `c.update`:**
  When `mailChanged` (`internal/wsagent/runner_conv_input.go`) drains a non-empty `[]ClaimedMail` batch for a non-lead, non-sidecar worker, extract parent-relation mail bodies in batch order, join multiple parent mails in the same batch with `"\n\n"` (matching steered inbox behavior at `internal/wsagent/children.go:546`), and call `recordWorkerInstruction(rec, joined)` inside a persisted `c.update(...)` before branching into `steerMailBatch` or held `rec.Mail`.
  - *Why:* One canonical recording point covers every mailbox delivery exit — direct steer (durable, confirmed, write-only), turn-kick delivery of `rec.Mail`, and `<held-mail>` delivery across compaction (`unanswered_continuation.go:82`, ensuring a subsequent compaction retains the assignment after `<held-mail>` is consumed) — avoids re-recording on `requeueSteered` (`children.go:869-937`, incl. `requeueSteerEntries`), and ensures `c.rec.LatestInstruction` is already updated and persisted (or marked `recordDirty` under `deferRecordPersist`) before `commitMailSteers` snapshots `next := c.record()` (`queued_mail_steer.go:160`) and copies fields back into `c.rec` (`:169-178`).
  - *Rejected:* (a) Updating only inside `steerMailBatch` and `runner_conv_kick_input.go` — misses `<held-mail>` delivery via `consumeCompactionMail` and duplicates persistence plumbing across four call sites (`commitMailSteers`, write-only `c.update`, kick `c.update`, and continuation); (b) Parsing `rec.Mail` strings on kick/replay — loses structural `Sender` after restart when `c.heldSenders` is empty and risks mutating on `requeueSteered`.

- **(8001) [technical] Extend in-memory `wsagent.ClaimedMail` with `Body` and `Relation` (with sender/envelope fallback for test fakes):**
  Add internal Go-only fields to `wsagent.ClaimedMail` (`internal/wsagent/runner.go:146-151`):
  ```go
  type ClaimedMail struct {
      Text     string
      Sender   string
      Body     string
      Relation string
  }
  ```
  Populate `Body` (raw message body prior to `formatMailEnvelope`) and `Relation` (computed `relations[i]`) in `internal/mcp/lead_mail.go` (`drain`, around `:427-446`). In `wsagent`'s parent-mail instruction extractor:
  1. Classify a `ClaimedMail` as parent mail iff `m.Relation == "parent"`, OR (`m.Relation == ""` and `c.r.mailRelation(c.rec, m.Sender) == "parent"`).
  2. Extract the instruction text as `strings.TrimSpace(m.Body)` when non-empty; if `m.Body == ""` (for example, test fakes implementing `Mail` that populate only `Sender` and `Text`), strip the leading `mail from ...:\n` header line and optional `[relation: ...]\n` line from `m.Text` and trim whitespace.
  - *Why:* Uses the daemon's authoritative structural parent check (`rec.Parent != nil && rec.Parent.ReplyID == sender` via `agent_delivery.go:124-143`) rather than trusting message body text, avoids fragile envelope parsing in production, and keeps existing test fakes compiling and working without churn.
  - *Rejected:* Parsing `[relation: parent]` solely from formatted `Text` — vulnerable to body-text spoofing or mis-stripping when message bodies quote mail envelopes.

- **(8002) [technical] Strict parent-only filter — non-parent mail never mutates `LatestInstruction`:**
  Only mail whose relation is `"parent"` updates `Record.LatestInstruction`. Mail with relation `"peer"`, `"child"`, `"remote"`, `"remote-owner"`, `"remote-room"`, or `""` (empty sender / system / cron / exec mail) MUST be ignored by the instruction recorder so subagent reports, peer updates, or system notices cannot overwrite the parent's active assignment.
  - *Rejected:* Recording all drained mailbox entries regardless of sender/relation — allows worker-owned child reports or peer pings to clobber the parent assignment.

- **(8003) [technical] Clear `Record.LatestInstruction` when incoming instruction equals `Record.InitialPrompt`:**
  Update `recordWorkerInstruction` (`internal/wsagent/compaction.go:386-401`) so that once `rec.InitialPrompt != ""`:
  ```go
  if trimmed == rec.InitialPrompt {
      rec.LatestInstruction = ""
      return
  }
  rec.LatestInstruction = trimmed
  ```
  - *Why:* Fixes the `A -> B -> A` staleness bug (`Spawn='A'`, `Mail1='B'`, `Mail2='A'`): previously `if trimmed != rec.InitialPrompt` left stale `'B'` in `rec.LatestInstruction`, causing `wscompact/checkpoint.go:237` to render obsolete `'B'` under `### Latest instruction`. Clearing `LatestInstruction` makes the renderer emit only `### Original prompt` (`'A'`), accurately reflecting that latest and original coincide.
  - *Rejected:* Keeping `if trimmed != rec.InitialPrompt` without clearing — leaves stale prior instructions active whenever a recurring assignment matches the spawn prompt.

- **(8004) [technical] Store a single superseding latest parent instruction in existing `Record.LatestInstruction`:**
  Keep the existing single-string `Record.LatestInstruction` field (`record.go:271-274`) and existing `<task>` / `### Original prompt` / `### Latest instruction` layout (`wscompact/checkpoint.go:223-242`), joining multiple parent mails claimed in the same batch with `"\n\n"`.
  - *Why:* Matches existing inbox instruction semantics (`children.go:546`), prevents unbounded checkpoint growth on long-lived children, avoids re-surfacing older completed push targets alongside the active one, and leaves `wscompact` rendering and summary parsing untouched.
  - *Rejected:* Adding a persisted last-N parent mail list field — adds unnecessary schema/prompt surface and risks confusing workers with already-completed historical assignments.

- **(8007) [technical] Leave the worker-invoked `ws/mailbox.recv` drain path out of scope:**
  A hosted worker that calls `mailbox.recv` itself drains its own reply-id queue through `Server.handleMailboxRecv` -> `Server.claimMail` (`internal/mcp/mailbox_tools.go:345-377`, `:388`) without passing `conv.mailChanged`, so that path does not record `LatestInstruction`. This ticket records only daemon-claimed mail in `mailChanged`.
  - *Why:* The daemon claims a hosted child's mail on each mailbox signal in `mailChanged` regardless of turn state (steered at `runner_conv_input.go:123`, else held into `rec.Mail` at `:126-139`), so a self-`recv` only wins a narrow signal-to-drain race; covering it would need a second recording point in the `mcp` layer bound to the worker's `conv` record.
  - *Rejected:* Recording inside `handleMailboxRecv` — couples `internal/mcp` tool handling to `wsagent.Record` persistence for a race-window path.

- **(8008) [technical] Mailbox-originated recording never seeds `InitialPrompt`:**
  The `mailChanged` recording path updates only `LatestInstruction` (with (8003) clearing when the text equals a non-empty `InitialPrompt`). When `rec.InitialPrompt == ""` (pre-upgrade or legacy worker record), parent mail sets `LatestInstruction` and leaves `InitialPrompt` empty, so rotation still recovers the original prompt from `RingUser` entries via `workerTaskFromRing` (`internal/wsagent/compaction_rotate.go:59-66`, which keeps a non-empty record `LatestInstruction`). Implement this as a mail-specific variant or parameter of `recordWorkerInstruction`; spawn and inbox callers keep their current seeding behavior.
  - *Why:* Prevents a legacy worker from showing its first post-upgrade parent mail as `### Original prompt` and losing the real spawn prompt (design review, autonomous).
  - *Rejected:* Reusing `recordWorkerInstruction` unchanged for mail — its `InitialPrompt == ""` branch (`compaction.go:394-397`) would seed the original prompt from a follow-up mail.

- **(8009) [technical] Last recording wins between mail claims and inbox deliveries:**
  Mail records at claim time (8000), while queued/steered inbox inputs keep recording at delivery (`runner_conv_kick_input.go:607,735`, `children.go:546`). Whichever `recordWorkerInstruction` call runs last owns `LatestInstruction`; an older inbox input delivered after a newer mail claim may overwrite it. Accept this narrow window and pin the order with a test instead of adding sequence tracking.
  - *Why:* Both are genuine parent/user instructions, and the worker receives the inbox text in that later turn. Sequence stamps would add record schema for a narrow window (design review, autonomous).
  - *Rejected:* Persisting a per-instruction sequence number to keep the newest claim — new record surface beyond strict T0 minimalism (8004)/(8005).

- **(8010) [technical] Recording fails open with no new diagnostics:**
  A `c.update` persistence error during recording keeps the in-memory `LatestInstruction` and never blocks or reorders mail delivery (`recordDirty`/next write retries persistence as for the existing held-mail `c.update`, `runner_conv_input.go:130-139`). Non-parent or unclassifiable mail (`mailRelation` returning `""`), and an empty extracted body, leave `LatestInstruction` unchanged. A mis-stripped fake envelope in the `Body == ""` fallback at worst leaves stale text. No new log line, metric, or tool output is added.
  - *Why:* Recording is advisory continuity state. Delivery correctness must not depend on it (design review, autonomous).

- **(8005) [announced] Compatibility Tier: strict T0 (transparent, patch-eligible):**
  - `Record.InitialPrompt` and `Record.LatestInstruction` already exist on disk as additive top-level JSON fields (`internal/wsagent/record.go:267-274`).
  - `wsagent.ClaimedMail` (`internal/wsagent/runner.go:146-151`) is an in-memory Go struct with no JSON tags and is never serialized to disk, migration snapshots, or wire payloads.
  - `wscompact/checkpoint.go:223-242` and `wscompact/summary.go:400-406,438-460` (`<task>`, `### Original prompt`, `### Latest instruction`) are unchanged; `checkpointSummaryBlock` skips `<task>...</task>` without parsing its headings.
  - Old binary reading a record written by new binary reads the existing `latest_instruction` string transparently; new binary reading an old record reads it transparently (any pre-existing stale `latest_instruction` on a legacy record self-heals on the next parent mailbox assignment, as historical `RingMail` entries retain only title + `BodyBytes` and no body at `internal/mcp/live_snapshot_intake.go:746-764`).
  - Zero MCP tool, `/mcp` hello, wire protocol, or persistent store schema changes.

- **(8006) [announced] Preserve lead/board-sidecar exclusion and `requeueSteered` non-mutation:**
  Lead sessions and board sidecars remain skipped by `recordWorkerInstruction` (`internal/wsagent/compaction.go:386-401`; leads render no `<task>` block at `wscompact/checkpoint.go:223-242`). `requeueSteered` (`internal/wsagent/children.go:869-937`, incl. `requeueSteerEntries`) only requeues mail whose prior steer failed and must not re-record instructions.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/` — unified wait criteria, zero new raw sleeps/timeouts, OS/CI parity)
- **Lock discipline:** `c.mu` is not reentrant and `conv.update` runs its callback under `c.mu` (`internal/wsagent/runner_conv_state.go:304-316`); `Runner.mailRelation` takes `r.mu` (`agent_delivery.go:133-135`). Compute the parent instruction from the pre-drain `rec` snapshot (`runner_conv_input.go:40`) outside the callback and pass only the string into `c.update`; never call `c.record()` or `mailRelation` inside it (commit 34d07f2bf4).
- **Envelope fact for the `Body == ""` fallback:** production `Text` of batch index 0 is prefixed by the `formatMailBatch` head line `[<label>] N message(s) arrived ...` plus a blank line before `mail from ...:` (`internal/mcp/lead_mail.go:617-631`); `formatMailEnvelope` emits `mail from <handle>[ (<sent_at>)]:\n[relation: <r>]\n<body>` (`lead_mail.go:587-607`). The fallback only serves fakes that leave `Body` empty.
- **Out of scope (8007):** worker-invoked `ws/mailbox.recv` drains (`internal/mcp/mailbox_tools.go:345-377`) do not update `LatestInstruction`.
- **Persistence invariant across all delivery modes:** Updating `Record.LatestInstruction` on parent mail claim must survive daemon restarts across direct steer (`commitMailSteers` / `writeRecord`, `steerDurableMail`, write-only `c.update`), held mail (`rec.Mail`), and `deferRecordPersist` (`recordDirty` flush). Verify `commitMailSteers` (`queued_mail_steer.go:152-183`) and `steerDurableMail` (`durable_steer.go:113`) do not overwrite or drop `c.rec.LatestInstruction`.
- **No silent mutation on dead-session mail drain:** `drainDeadMail` (`dead_binding.go:451-464`) does not deliver to the worker and must not be altered to mutate `LatestInstruction`.
- **Legacy stale-record boundary:** Pre-existing records on disk whose `latest_instruction` froze before this fix cannot be retroactively reconstructed from title-only `RingMail` (`live_snapshot_intake.go:746-764`); they self-heal on the first post-upgrade parent mailbox assignment. Do not add ad-hoc mailbox-history disk scans to compaction rotation.
- **No `wscompact` format change:** Keep `<task>`, `### Original prompt`, and `### Latest instruction` formatting and parser behavior unchanged.

## Prior Art

- `internal/wsagent/compaction.go` — `recordWorkerInstruction` and `workerTaskFromRing`
- `internal/wsagent/children.go` — steered inbox multi-instruction `"\n\n"` join calling `recordWorkerInstruction`
- `internal/wsagent/agent_delivery.go` — `mailRelation(rec, sender)` authoritative parent relation check
- `internal/mcp/lead_mail.go` — `drain`, `formatMailBatch`, `formatMailEnvelope` producing `[]wsagent.ClaimedMail`
- `internal/wsagent/compaction_lossless_prose_test.go` and `internal/wsagent/worker_compaction_test.go` — existing worker compaction and instruction recording tests

## Prior Decisions

- 0b574dc36d (2026-11-27, commit): "Preserve worker Original prompt and Latest instruction in a bounded (16 KiB) XML-framed <task> block across 1..N compactions via additive T0 Record fields (InitialPrompt, LatestInstruction, zero ex" — bearing: supports
- 261213-bug-compaction-lossless-prose-detailed-prompts (2026-12-13, commit a617fa79da): "no cut on agent/model-authored continuity prose; Scrub and EscapeFramingCloseTags kept." — bearing: supports
- 261214-feat-trim-compaction-mechanical-context (2026-12-14, Decisions): "(2904)=b — Trim mechanical compaction replay while preserving live subagents and running exec jobs: When an LLM compaction summary succeeds, omit <failed-tools>, <dialog>, <recent-mail>" — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-14, commit be0caaf4c8): "mailChanged flushes existing c.rec.Mail in FIFO order before steering newly drained mail and blocks new mail steering whenever c.rec.Mail remains non-empty" — bearing: constrains
- ac2c5da9cd (2026-12-17, commit): "Keep immutable snapshots and batch native and durable mail staging. Only genuine inbox batches and claimed mail supply candidates." — bearing: constrains
- 261225-bug-wsagent-conv-rec-unsynchronized-read-race (2026-12-25, commit 34d07f2bf4): "Never call c.record() inside a c.mu-held callback (c.update, c.setStatus, commitDurableRecordIf stage/done, commitRecordPublishAfterPersist stage) — c.mu is not reentrant." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/mcp/lead_mail.go, internal/wsagent/runner.go, internal/wsagent/runner_conv_input.go, internal/wsagent/compaction.go plus tests |
| scope.surface | cross-module | internal/mcp drain populates wsagent.ClaimedMail consumed in internal/wsagent mailChanged; no MCP tool or wire change |
| scope.new_public_symbol | yes | exported fields ClaimedMail.Body and ClaimedMail.Relation on exported type in internal package runner.go:146-151 |
| scope.new_type_contract | yes | in-memory ClaimedMail gains Body and Relation; never serialized per (8005) |
| scope.test_surface | existing | worker_compaction_test.go, compaction_lossless_prose_test.go, mail_routing_test.go, internal/mcp/lead_mail_test.go; about 30 test files construct ClaimedMail by field name |
| complexity.reuse_points | confirmed | recordWorkerInstruction compaction.go:386-401, Runner.mailRelation agent_delivery.go:124-143, conv.update runner_conv_state.go:304-316, children.go:546 join precedent |
| complexity.side_effect_risk | moderate | adds a persisted record write in mailChanged for every worker parent-mail claim ahead of steerMailBatch and held rec.Mail paths runner_conv_input.go:123-139 |
| risk.correctness | moderate | four delivery exits plus deferRecordPersist and restart reload must all keep LatestInstruction; commitMailSteers copies c.record() queued_mail_steer.go:152-183 |
| risk.fit | low | mirrors steered inbox recording precedent children.go:543-547 and existing Record fields record.go:267-274 |
| risk.test | moderate | persistence across restart, held-mail compaction replay, and race-mode runs under unified wait criteria |
| risk.security_or_contract | moderate | parent-only filter is a provenance boundary against peer/child/remote body spoofing; strict T0 per (8005) |

## Phases

### Phase 1: Record Parent Mailbox Assignments into Worker LatestInstruction and Fix Equal-to-Original Clearing

Update `internal/mcp/lead_mail.go`, `internal/wsagent/runner.go`, `internal/wsagent/runner_conv_input.go`, and `internal/wsagent/compaction.go` (plus any helper files under `internal/wsagent/`) so every parent mailbox assignment claimed for a hosted worker updates and persists `Record.LatestInstruction`, and clearing `LatestInstruction` when a new instruction equals `InitialPrompt` prevents stale replay.

**Intended behavior:**
1. `wsagent.ClaimedMail` carries in-memory `Body` and `Relation` populated by `mcp/lead_mail.go` (`drain`) from the raw mail body and computed relation (`relations[i]`).
2. A helper in `internal/wsagent/` extracts parent-only instruction text from `[]ClaimedMail` for a non-lead, non-sidecar `Record`:
   - Accepts only entries where `m.Relation == "parent"`, or (`m.Relation == ""` and `mailRelation(rec, m.Sender) == "parent"`).
   - Rejects `"peer"`, `"child"`, `"remote"`, `"remote-owner"`, `"remote-room"`, and empty-sender/system mail — even if a non-parent message body contains literal `[relation: parent]`.
   - Uses `strings.TrimSpace(m.Body)` when non-empty; otherwise strips leading `mail from ...:\n` and optional `[relation: ...]\n` envelope lines from `m.Text` and trims whitespace.
   - Joins multiple non-empty parent instruction bodies in batch order with `"\n\n"`.
3. In `mailChanged` (`internal/wsagent/runner_conv_input.go`), before branching to `steerMailBatch` or appending to held `rec.Mail`, when parent instruction text is non-empty for a non-lead, non-sidecar worker, update `rec` via `c.update(func(rec *Record) { <mail variant of recordWorkerInstruction>(rec, parentInstruction) })` (mail never seeds `InitialPrompt`, (8008); fails open, (8010)) so `rec.LatestInstruction` is mutated under lock and persisted (`persistRecord` / `recordDirty`). Verify `commitMailSteers` (`queued_mail_steer.go`) and `steerDurableMail` (`durable_steer.go`) preserve `c.rec.LatestInstruction` in both the written record and in-memory `c.rec`.
4. In `recordWorkerInstruction` (`internal/wsagent/compaction.go`), when `rec.InitialPrompt != ""` and `trimmed == rec.InitialPrompt`, clear `rec.LatestInstruction = ""` instead of retaining an older `LatestInstruction`.
5. Keep `requeueSteered`, `drainDeadMail`, lead sessions, board sidecars, and `wscompact` rendering unchanged.

**Deferred scope:**
- Retroactive backfill of pre-upgrade stale `Record.LatestInstruction` from archived mailbox history on disk (self-heals on next parent mail).
- Changing `<task>` XML structure or adding multi-history last-N instruction lists.

**Verification:**
- Unit and integration tests in `internal/wsagent/` and `internal/mcp/` covering:
  1. Single parent mailbox follow-up updates `Record.LatestInstruction` and renders under `### Latest instruction` in `<compaction-checkpoint>` instead of leaving only the original spawn prompt or an older inbox prompt.
  2. Sequential parent mailbox assignments (`Spawn -> ParentMail1 -> ParentMail2`) supersede `LatestInstruction` with `ParentMail2` on compaction.
  3. Same-batch burst of multiple parent mails joins bodies with `"\n\n"` in order while excluding interleaved non-parent mails.
  4. Non-parent mail (`peer`, `child`, `remote`, empty-sender/system) does NOT overwrite `LatestInstruction`, including an adversarial peer mail whose body begins with `[relation: parent]`.
  5. Equal-to-original recurrence (`Spawn='A' -> ParentMail1='B' -> ParentMail2='A'`) clears `LatestInstruction` so `<compaction-checkpoint>` renders only `### Original prompt` (`'A'`) and NOT stale `'B'`.
  6. Persistence across direct steer (`steerMailBatch` / `commitMailSteers` / write-only / durable steer), held `rec.Mail` across compaction (`<held-mail>` consumed then a second compaction runs), and simulated record reload from disk.
  7. `requeueSteered` does not overwrite a newer `LatestInstruction`; leads and board sidecars remain unaffected (`LatestInstruction == ""`).
  8. `mcp/lead_mail.go` `drain` populates `ClaimedMail.Body` (unwrapped raw body) and `ClaimedMail.Relation` accurately for parent vs non-parent mail.
  9. Legacy worker record with empty `InitialPrompt` receiving parent mail keeps `InitialPrompt == ""`, sets `LatestInstruction`, and the rotated checkpoint renders the ring-recovered original prompt plus the mail as `### Latest instruction` (8008).
  10. Ordering pin (8009): a parent mail claimed after an inbox input was queued but before that input's delivery ends with the inbox text as `LatestInstruction` (last recording wins); a parent mail claimed after the inbox delivery ends with the mail text.
- Run `go test -race ./internal/wsagent/... ./internal/mcp/... ./internal/wscompact/...` via `ws/exec.locked` (splitting heavy `-race` packages per worker hygiene) and confirm zero regressions and `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` pass.

### Result (e091feb8b1) - 2026-12-25

Landed on `impl/develop/arise-wise-hurt`, range `372f1c0b6a..e091feb8b1`:
- `dba31bc359` (production):
  - `ClaimedMail` gains in-memory `Body` and `Relation`. `internal/mcp/lead_mail.go` `drain` fills them from the raw `Content` and `relations[i]`.
  - New `internal/wsagent/mail_instruction.go` adds `parentMailInstruction`, a parent-only filter on the structural relation (`m.Relation`, else `mailRelation(sender)`). Body text never classifies a message. Same-batch parent bodies are joined with `"\n\n"`. `claimedMailBody` falls back to envelope stripping for fakes that leave `Body` empty.
  - `mailChanged` records the instruction through `c.update(recordWorkerMailInstruction)` right after the drain, before `steerQueuedMail`, `steerMailBatch`, or the held `rec.Mail` path. The relation is computed outside `c.mu`.
  - `recordWorkerInstruction` and the mail variant share `setLatestInstruction`, which clears `LatestInstruction` when the text equals a non-empty `InitialPrompt` (8003). The mail variant never seeds `InitialPrompt` (8008).
- `d147f12040` (review repair): the `mailChanged` gate also skips board sidecars, so they no longer get a no-op persist. `ClaimedMail` and `Drain` doc comments clarified.
- `e006111b25` and `e091feb8b1` (tests):
  - `internal/wsagent/mail_instruction_test.go` (setter and filter units).
  - `worker_mail_instruction_test.go`: real `mailChanged` chains through confirmed steer, write-only steer, held `rec.Mail`, `<held-mail>` followed by a second compaction, legacy ring rotation, `requeueSteered`, lead, and inbox/mail ordering.
  - `worker_mail_instruction_durable_test.go`: `steerDurableMail` path, including a peer `[relation: parent]` spoof.
  - `internal/mcp/lead_mail_claimed_body_test.go`: `drain` `Body`/`Relation`.
  - Persistence is proven by reading the persisted record from the meta store or record file, not by a runner restart.

Verification:
- wsl-build: `go test -count=1 ./internal/wsagent/` ok at the final head.
- Local: targeted `go test -race -run '^(Test[A-Za-z0-9_]*(Mail|Steer|Instruction|Held|Requeue)[A-Za-z0-9_]*)$' ./internal/wsagent/` ok at `e006111b25`. At the final head the only failure was the known flake `TestDeliverCronSteersMidTurnAndDrainsWhenIdle`, which passed 5 of 5 in isolation.
- Local: `go test ./internal/mcp/ ./internal/wscompact/` — wscompact ok. internal/mcp had only `TestAlarmBoardSnapshotNoActivityIO` and `TestCodeModeCatalogVisibilityParityAndMemoryCache` failing; both are FileIOCounters load flakes and reproduce on base `372f1c0b6a`.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass.
- Full-package `-race` was not run, per Owner policy (7569)=a.

Review: full, with four `:large` lenses in round 1 and a correctness round 2 on the repair range. All were clean, with no escalation.

Deferred Minors (lead-accepted):
- The extra persist per parent-mail claim, which (8000) mandates.
- The `requeueSteered` redelivery leg is not driven by a test.
- The `Body == ""` fallback does not strip `fakeMail`'s `(rel) ` prefix (8010).
- The test harness duplicates `wsWorkerHarnessWith`.

Observation (pre-existing, out of scope): inbox kick and steer recordings store `<ws:user at=...>`-wrapped text. A worker's first turn therefore sets `LatestInstruction` to the wrapped spawn prompt, and the (8003) clear fires only for mail, which compares raw bodies.
