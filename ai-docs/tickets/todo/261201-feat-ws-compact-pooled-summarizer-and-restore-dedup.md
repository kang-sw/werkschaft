---
title: "복원 번들 중복 제거 및 EphemeralPool 압축 요약기 통합"
---

# Unify pooled compaction summaries and remove restore duplication

## Context

At base `dd9379dc260981ad6b4e93163581b06a70895a66`, hosted recovery repeats
mail, retains processed exec output and historical tool credentials, and spends
context on empty sections. Fix the rendering first, then use the resulting
bounded dialog as input to a shared pooled summarizer before rotation.

Verified findings (paths below are relative to `agents-plugin-tool/`):

1. `internal/mcp/workflow_manual.go:237-304` independently renders recent
   received mail bodies (up to five, 10 KiB total, 4096 bytes per entry).
   `internal/wscompact/ring.go` (`BuildRingDialog`, `ringToolItems`) projects
   RingMail, RingWake and tool ArgsPreview independently;
   `internal/wscompact/dialog.go:282-302,324-364` emits all of them without
   cross-entry deduplication. Received-mail wakes retain the delivered text at
   `internal/wsagent/runner_conv_input.go:182,195,222,977`. Thus recv mail plus
   mail wake, sent mail plus mailbox_send args, and recent-mail plus dialog
   can duplicate the same body. Restart prepends freshly rendered restore state
   at `internal/wsagent/compaction.go:2448-2479`; delivery separately formats
   the unread triggering mail at `internal/mcp/lead_mail.go:407` and following
   body assembly. These independent paths permit the observed 2x-3x repetition;
   multiplicity depends on which entries survive the dialog budget.
2. `internal/wsagent/exec_notice.go:42-50` puts the exec envelope's full body
   in a background_exit wake. `internal/wscompact/ring.go` copies wake text,
   and `dialog.go:345-364` renders it without checking later assistant replies.
   The 4096-byte inline budget is declared at `internal/execjob/execjob.go:28`;
   this is a bounded raw tail, not an inherently 4 KiB wake in every case.
3. `internal/wscompact/checkpoint.go:228-249` always writes lead-summary for
   leads and substitutes `(none)` for each empty prose field. Session agenda
   rendering (`internal/mcp/workflow_manual.go:135-165`) and appended dialog
   (`internal/wscompact/checkpoint.go:266`) carry no relative freshness hint.
4. `internal/wscompact/ring.go` (`ringToolItems`) passes names and ArgsPreview
   through; `dialog.go:282-302` only scrubs and elides generic argument text.
   There is no ToolSearch filter or session_key-specific omission. Elision
   does not guarantee old keys or verbose mailbox/whiteboard text disappear.
5. `internal/mcp/workflow_manual.go:210-236` uses `summarizeAgentChildren`.
   `internal/mcp/agent_list.go:14,37-85` already limits recent inactive children
   to ten and counts the rest. Inactive names lose status (`:17-26,74-76`).
   Active includes starting/background, held mail, awaiting reports and errors
   (`:53-56`), so this is a restore-specific tightening, not a new list cap.
6. `internal/mcp/workflow_manual.go:172-179,207-209` unconditionally writes
   requested Quick-Card, Todos and work-target scaffolding; absent work target
   becomes `none recorded` at `:308-310`. Permanent Whiteboard content follows
   `cmd/ws-mcp/dashboard.go:764-765` -> `cmd/ws-mcp/agent_mcp.go:158-166` ->
   `internal/mcp/hosted_render.go:105-124` (`RenderLeadManual`) ->
   `internal/mcp/workflow_manual.go:603-629` ->
   `internal/mcp/whiteboard_text.go:114-144`. The latter appends the full
   Whiteboard playbook beneath `### Whiteboard` when enabled, independent of
   harness name. `internal/wsagent/runner_lead_start.go:86,167-175` installs
   the manual, but companion roles other than work use their own prompt.
   `internal/wsagent/runner_instructions.go:138-147` also permits an absent or
   failed manual renderer to return empty text. Therefore universal redundancy
   across every hosted role is not proven:
   remove the card where permanent guidance is installed, preserving a compact
   fallback for custom/companion paths lacking it and knob changes after start.

## Decisions

- Owner `(1934)=b`, `(1935)=a`: one ticket, with deduplication as Phase 1
  prerequisite and pooled summarization as Phase 2. Earlier standalone scope
  is superseded. No implementation or ready promotion is authorized by this
  ticket-authoring commit.
- Owner `(1931)=c`: summarize existing loaded ring dialog/mail plus current
  agenda/todo and reread paths. Defer tool-result buffer enrichment until real
  quality gaps justify a separate ticket. Reuse in-memory inputs; do not read
  more files for summarization.
- Owner `(1932)=a`, `(1933)=ok`: use EphemeralPool PureOneShot with a 60-second
  deadline and a dedicated `compaction-summary` role, default small, overridable
  in Tier Routing. Effective size is min(session tier, resolved summary tier);
  unknown session tiers clamp to small. Preserve the source effective tier
  across harness switches; route on destination harness/account slot.
- Provide a pooled/self-summary config toggle; default self-summary preserves
  existing behavior. Failure, timeout, malformed response or unsupported pool
  returns the existing mechanical checkpoint/worker_fallback with no error.
- Keep one canonical full mail body per delivered recovery payload and compact
  one-line references elsewhere. Match identity where available; conservative
  peer/direction/time/body matching must preserve separate identical messages.
  Select canonical bodies after budget selection so a surviving reference never
  points only at an entry dropped by truncation. Preserve mailbox.read guidance.
- Restore child view keeps running children in full, up to three most recent
  other children with explicit status, then counts by status. This display rule
  does not change agent.list's public schema or scheduling/lifecycle semantics.
- Compatibility target: T0 transparent, patch-safe. Keep existing MCP arguments,
  framing boundaries, record shapes and routing object members. New settings
  are additive keys; define the role through existing routing nodes, never a new
  top-level routing JSON member. Old readers may treat the role as an ordinary
  user node, preserve it, and retain their existing compaction behavior.

## Constraints

- Read `ai-docs/manuals/shipped-surface-boundary.md`, `performance.md` and
  `release-compatibility.md` before tooling edits, plus `ws-mcp.md` for MCP edits.
  Read `skill-authoring.md` and `wsflow-mirroring.md` before packaged prompt/role
  changes; apply the invariant checklist. Read `config-settings-ui.md` for config
  registry/manifests/settings, `dashboard-style.md` for dashboard assets, and
  `frontend-typescript.md` for TypeScript/generated frontend edits.
- Preserve XML escaping, byte budgets, chronology, worker original/latest task,
  recovery fallback, unread mail delivery and authoritative current session key.
  Omit historical tool argument keys only; do not erase the restore's current key.
- Storage choice: transient derived memory only; no new persisted summary store,
  tracker event, schema version or protocol envelope. Keep raw ring/mail records
  intact. Runtime delta budget is zero extra file reads, writes, opens or stats
  per rendering/summarization action; measure the delta, including timeout paths.
- Existing `compaction.go:1491-1495` calls ReadRingPage (RAM when pinned per
  `internal/wslive/ring.go:190-225`); reuse its returned records. Existing reread
  file loading at `compaction.go:1535-1553` remains outside the new summarizer;
  give it paths, without expanding or repeating those reads. Do not claim the
  whole existing rotation is I/O-free. Pool process startup is existing harness
  lifecycle cost; add no temp prompt/transcript files on its behalf.
- T0 writer/reader evidence: render-only writers are
  `internal/wscompact/checkpoint.go:180-271` and
  `internal/mcp/workflow_manual.go:193-305`; strings are consumed as turn text at
  `internal/wsagent/compaction.go:2373-2379,2448-2479`, not parsed as a new store.
  Ring append delegates unchanged at `internal/wslive/ring.go:175-176`;
  encoding stays at `internal/wslive/ring_store.go:705-710,850-872`, reading at
  `internal/wslive/ring.go:218-240`. Old and new versions read identical raw
  records; a new reopen recovers the unchanged history, with no migration.
  Config readers retain structured_overrides (`internal/wsconfig/config.go:47,94`)
  and writers decode/mutate/preserve members (`:864-881`). Routing already uses
  arbitrary node maps (`internal/wsconfig/tier_routing.go:80-94,139-150`), while
  its decoder rejects new top-level fields (`:122-130`), hence the existing-shape
  requirement. Verify downgrade rewrite/reopen with actual new settings and role
  values before asserting the complete feature T0; do not silently introduce T3.

## Phases

### Phase 1: Deduplicate restore and dialog payloads

Implement a shared in-memory projection coordinating final restore, dialog and
restart mail delivery. Retain each full mail body once; emit compact identity,
peer and location references at other occurrences. Keep unmatched recent mail
available when no dialog survives. Cover sent mail and mailbox_send arguments,
recv mail and mail wakes, and restart recent-mail versus triggering unread mail.
Do not mark unread mail consumed merely because it appears in a historical view.

For background_exit wakes with a subsequent completed assistant reply, replace
raw tails with one line containing exec_id, exit code, elapsed and exec.tail hint.
Retain trailing/unconsumed wakes; when completion/metadata cannot be established,
retain the bounded body. A later tool call alone is not consumption evidence.

Omit empty summary fields and the all-empty lead-summary. When agenda and newer
dialog coexist, add one short freshness hint. Filter harness ToolSearch variants
before tool folding/counts; remove session_key arguments before elision, including
nested/escaped or truncated previews (omit unsafe previews when parsing fails).
Summarize whiteboard_update as operation/target/size and mailbox_send as recipient
and mail reference, retaining failure markers and useful non-body metadata.

Apply the restore-specific child cap/status rule and omit empty Todos/work-target.
Remove Quick-Card only when permanent Whiteboard guidance is present; test shared
hosted lead paths across Claude, Codex, Pi, AgY and Werk plus companion/custom
prompt and knob-transition cases. Do not infer universality from one harness.

Verification: on `w5090`, run Go tests for `./internal/wscompact`,
`./internal/wsagent`, `./internal/mcp` and `./internal/wslive` from
`agents-plugin-tool/`. Extend existing `wscompact_test.go`, `ring_test.go`,
`restore_bundle_test.go`, `ws_managed_compaction_test.go` and restart/mail tests.
Assert body occurrence counts across the whole delivered payload, no lost distinct
identical messages, no dangling refs after budget cuts, unchanged raw input,
processed versus trailing wake behavior, no stale tool keys, child status/counts,
empty omission and freshness placement. Include malicious closing tags, Unicode,
malformed tool previews and tool-fold filtering. Record byte/token reduction and
zero incremental file-operation evidence. These are implementation expectations,
not tests claimed run during ticket creation.

### Phase 2: Summarize through EphemeralPool at the rotation boundary

Depends on Phase 1's landed result. Add one summary hook in
`internal/wsagent/compaction.go` (`rotateExternalSession`) before BuildCheckpoint
(currently line 1556; line 1502 builds ring dialog). Reuse loaded records and state
snapshots. Existing pool API is `internal/wsagent/ephemeral_pool.go`
(`AcquireSpec`, `PureOneShot`, `EphemeralPool`, `runTurn`); reuse its validated
one-shot response path and existing LeadSummary parsing rather than another pool.

Cover ws-mode lead /compact, hard-threshold crossing, forced Stage 2 rotation,
native failure/no-shrink fallback, SwitchHarness and pending account-slot rotation.
Pass destination harness from `harness_switch.go:169-180` and the authenticated
selected account slot for slot rotation/quota hop before acquiring the pool lease.
The slot switch is selected around `compaction.go:1082`; do not accidentally use
the old record's slot. `account_slots.go:401-430` coldRestartPendingAccountSlot
does not build a checkpoint and is explicitly out of scope.

Add the role and toggle in both ws and wsflow distributions; surface the role in
Tier Routing with translations in all 11 supported locales when exposed in UI.
Keep self-summary default. Enforce the effective tier ceiling after routing,
including cross-harness routes; do not upgrade through aliases or unknown tiers.
Bound summary work to 60 seconds including acquisition, honor cancellation and
release pool resources on every path. Validate response and fall back atomically
to existing prose/mechanical/worker_fallback without failing or double-rotating
the conversation. Snapshot mutable inputs before asynchronous summary work and
reconcile held mail arriving during the call through normal delivery.

Verification: on `w5090`, run Go tests for wsagent/wscompact/wsconfig/mcp and
affected dashboard/settings packages plus ws/wsflow manifest/mirroring tests.
Use fake pool/clock seams for success, unsupported pool, invalid JSON, failure,
timeout, cancellation, empty input, tier clamping, harness switch and slot/quota
routing. Extend `compaction_slot_integration_test.go`, `harness_switch_test.go`,
`ws_managed_compaction_test.go` and `ephemeral_pool_test.go` coverage. Assert one
summary invocation per actual rotation, old toggle behavior, fallback continuity,
no extra file I/O, and no tool-result/file enrichment. Exercise old-reader config
rewrite/new reopen preservation and existing ring fixtures to prove T0. Record
actual commands/results, compatibility verdict and per-action I/O counts in Result.
