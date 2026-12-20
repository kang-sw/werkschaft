---
title: "화이트보드 사이드카 ws/compact 노출 및 리드 동일 컴팩션 정책 적용"
related:
  261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression: related - edits whiteboard-executor.md and prompt tests
  261220-feat-sidecar-prompt-digest-auto-respawn: related - idle-boundary prompt-digest respawn serializes with compaction on ContinueBoardSidecar
  261220-feat-wb-granular-substep-panel-rule: related - edits whiteboard-executor.md and manifest.json
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 105b4031cbe40aa0
completed: 2026-12-20
---

# Expose `ws/compact` to Public Whiteboard Sidecar and Apply Lead-Parity Compaction Policy

## Background

The Owner reported that during live whiteboard dogfooding on 2026-12-20, the persistent public `whiteboard-executor` sidecar repeatedly received mid-dispatch worker compaction notices (`Checkpoint 1/3..3/3`, climbing to `~300.2k / 300k`) instructing it to call `ws/compact`, while `ws/compact` was not exposed in its toolset — leaving the sidecar unable to self-compact and emitting repeated `"ws/compact unavailable in this toolset"` issues until hitting the hard cap.

Source auditing rechecked at ticket HEAD (`5f67ee908c12`, atop develop `83ce5bc6c472`) identified both root causes:

1. **Single-source allowlist omission:** `BoardSidecarWSTools` (`agents-plugin-tool/internal/wsagent/board_sidecar.go:17-18`) lists exactly 6 tools (`whiteboard.update`, `whiteboard.query`, `whiteboard.explore`, `playbook.read`, `transcript.search`, `transcript.read`) and omits `"compact"`. Every discovery, launch-profile, approval, code-mode, and execution gate keys off `BoardSidecarWSTools` (`wsagent/agent_playbook.go:171-176`, `wsagent/builtin.go:132-138`, `mcp/whiteboard_sidecar.go:308-310`, `mcp/server_inventory.go:545-557`). Owner-confirmed policy (6276)=a permits **`compact` as the sole added tool**: `convention.read` is intentionally omitted because `playbook.read("whiteboard")` auto-appends the `ws-view` convention (`mcp/playbook_tools.go:310-318`), file/image reads intentionally route through `whiteboard.explore` → `whiteboard.read_referenced`, and write/exec/git/spawn/mailbox tools must stay hidden because `BoardSidecarWSTools` is the allowlist component guarding the sidecar's lead-scoped key alongside authenticated-caller and live-binding checks (`agents-plugin-tool/internal/mcp/server_inventory.go#L545-L557`).
2. **Worker-vs-Lead compaction mismatch:** `wsagent` compaction logic keys off `rec.Lead`. Because the public persistent executor record has `!rec.Lead` (`wsagent/board_sidecar_route.go:17-22`), it gets the worker compaction policy everywhere: mid-turn `checkpoint N/M` steers at tool boundaries (`compaction_steer.go:201-256`) that inject guidance into active dispatches without cancelling the turn (`agents-plugin-tool/internal/wsagent/compaction_steer.go#L61-L65`) and pre-empt the settle-time idle nudge (`compaction.go:1913-1922`), worker threshold/mode keys (`compaction.go:892-905,770-783`), and worker hard-steer text. By contrast, a Lead (`rec.Lead == true`) stays silent through soft mid-turn work, receives a standalone idle nudge between turns (`compaction.go:1908-1976`), and triggers hard compaction only at ≥ hard. Meanwhile, the private-router single-shot executor (`boardRoute != nil`) hard-errors on `compactSession` (`compaction.go:516-519`) and must keep `compact` excluded (`mcp/router_explore.go:78-84`).

## Decisions

- **(6276)=a Policy, Owner-confirmed (whiteboard topic `wb-sidecar-reply-panel-rule`) — Expose `ws/compact` to the public persistent `whiteboard-executor` only, keep private-router excluded, and keep all other tools unchanged:**
  - Append `"compact"` to `BoardSidecarWSTools` (`agents-plugin-tool/internal/wsagent/board_sidecar.go:18`), automatically admitting it across launch profiles, MCP discovery, execution, and read-only approval projection for the public persistent board sidecar.
  - Explicitly exclude `"compact"` in `routerTool()` (`agents-plugin-tool/internal/mcp/router_explore.go:78-84`) for private-router single-shot board workers so an always-busy-error tool is never advertised or callable on a board route (`compaction.go:516-519`).
  - Do **not** expose `convention.read`, `fs.*`, `whiteboard.read_referenced`, `do/doc/call`, `todo.*`, `note.*`, `config.*`, `exec.*`, `git.*`, `agent.spawn*`, or `mailbox.*` to the executor (preserving intentional design and the lead-scoped-key security boundary).
  - *Rejected:* `(b)` Keeping `ws/compact` unexposed and implementing host-side deterministic auto-compaction inside `ContinueBoardSidecar` with steer suppression (larger `wsagent` state-machine scope and dispatch-start latency).
- **Lead-parity compaction policy for the public persistent board sidecar (Owner directive accompanying `(6276)=a`: apply the same soft idle-nudge + hard force-start compaction rules as Leads):**
  - Add a dedicated predicate on `conv`, e.g., `leadLikeCompaction() bool` returning `c.rec.Lead || (c.rec.isBoardSidecar() && c.boardRoute.Load() == nil)` — **never** flipping `rec.Lead` itself — and apply it **only** to these 7 compaction policy branches:
    1. Threshold role + legacy `AdvisoryEnabled` (`agents-plugin-tool/internal/wsagent/compaction.go:892-899`): use `compaction.lead_advisory` / `compaction.lead_hard` and honor `AdvisoryEnabled` (which also flows into launch env thresholds at `runner_process.go:450-453`).
    2. Mode selection (`compaction.go:764-776`): use `compaction.lead_mode` (`wsManagedLeadCompaction` / `wsManagedCompaction`, flowing into `compactUnsupported:704,720`, `compactHintReaches:613-615`, boundary cut `compaction_turn_cut.go:98-101`, and hard `req.rotate` `compaction_hardcap.go:73-75`).
    3. Native command gate (`compaction.go:715`): check `LeadCommand` rather than `WorkerCommand`.
    4. Soft idle-nudge action text (`compaction.go:1970-1973`): emit the Lead action clause (`"Call ws/compact at a safe boundary."`).
    5. Mid-turn worker milestone band steers (`compaction_steer.go:202,81`): exclude `leadLikeCompaction()` so public persistent sidecars receive **no** mid-dispatch `checkpoint N/M` steers, allowing `stageCompactionNudge()` (`compaction.go:1908-1976`) to fire cleanly as a standalone unreported idle turn between dispatches (`band` stays `0`, `compaction.go:1913` inert).
    6. Hard steer eligibility and text (`compaction_steer.go:36,108-111`): ignore `NoWorkerCompactionSteer` and use the Lead hard-steer text at ≥ hard.
    7. Summary admission (`compaction.go:529-534,781-782`): public persistent sidecars evaluate `lead_mode` through the same `leadLikeCompaction()` helper; ordinary workers retain `worker_mode` (6277).
  - **Explicitly preserve worker branches (do NOT switch these to Lead):**
    - **No-delivered-steer hard fallback** (`compaction_hardcap.go:282-283`): retain `!rec.Lead && NoWorkerCompactionSteer` and its 120%-only trigger as an intentional fail-safe. A delivered hard steer selects the earlier two-model-step/120% branch (`:277-281`), preserving normal Lead-parity escalation (6278).
    - **Natural-end hard `resume=false`** (`compaction_hardcap.go:60-65`): dispatch report settles to the lead first, then rotation runs at idle without reopening an already-settled dispatch (Stage-2 forced interrupts via `compactHardForce` at `:65` still resume if interrupted mid-work).
    - **Restore instructions & fallback note** (`compaction.go:2191-2215,2279-2285`): keep worker branch so rotation reinstalls the executor's cached `system_prompt.md` rather than re-rendering `leadManual()` or referencing `workflow_state`.
    - **Read-only state instruction** (`compaction.go:1892-1904`): keep read-only worker branch (`"put state in your report"`, since the executor has no agenda/todo tools).
    - **Rotation capture, pending persistence, account-slot retire, failed-cut abandon, budget error text** (`compaction.go:588-592,1240,1342-1351,1551,1584,1840,2046-2055`; `compaction_hardcap.go:95-98`), and `LeadDelegationGate` (strictly top-level-lead-only).
  - Keep existing `ContinueBoardSidecar` busy-rejection during an active idle-nudge turn or rotation (`board_sidecar.go:81-87`) unchanged; this matches `whiteboard.execute`'s existing non-queued busy contract. Integration with `261220-feat-sidecar-prompt-digest-auto-respawn`'s pending replacement guard must be checked when both changes are available; HEAD alone does not establish their race safety.
- **(6277) [technical], confirmed by lead (2026-12-20):** Extend the draft policy-branch list to include summary admission (`compaction.go:529-534,781-782`): public persistent board sidecars evaluate `lead_mode` through `leadLikeCompaction()` without changing `rec.Lead`. Verify divergent lead/worker configurations so mode selection and accepted summaries agree. Rejected: retaining `worker_mode` for this gate while rotation uses `lead_mode`, which creates inconsistent summary acceptance.
- **(6278) [technical], confirmed by lead (2026-12-20):** Retain the no-delivered-steer worker fallback (`compaction_hardcap.go:282-283`) outside the helper as a fail-safe safety boundary. Delivered hard steer already selects the earlier two-step/120% branch (`:277-281`); verify both paths. Rejected: widening the helper into this fallback, which would remove the existing 120%-only safety path when no steer lands.
- **Executor prompt timing rule (`agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` + `rsrc/manifest.json`):**
  - Add `compact` to the executor's allowed tool list with a concise, downstream-neutral timing rule: on a standalone compaction reminder turn between dispatches, call `compact` immediately; during an active dispatch, call `compact` only as the final tool call **after** all `whiteboard.update` writes for that dispatch have committed — never mid-intent before writes (protecting verbatim quotes).
- **Compatibility tier: T0 transparent:**
  - `compact` already exists wire-side (`agents-plugin-tool/internal/mcp/tools_generated.go:198`). This change updates only per-role allowlisting, internal daemon compaction policy selection, and the daemon-served executor prompt (`manifest.json` hash update; `runtime.json` unchanged).
  - Zero changes to MCP tool schemas/arguments, `/mcp` hello, persisted SQLite/folder board state, or session-DB schema. Old daemons simply filter `compact` out of sidecar discovery; the plan changes no record or checkpoint schema. The cited compatibility guidance (`ai-docs/manuals/release-compatibility.md:62,76-88`) supplies the T0 criteria; verify unchanged reader/writer paths and retained checkpoint readability during implementation rather than treating the guidance itself as round-trip evidence.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Never flip `rec.Lead` for board sidecars:** Only the 7 listed compaction policy branches use `leadLikeCompaction()`. Restore (`leadManual()`), natural-end `resume`, agenda instructions, and `LeadDelegationGate` must remain strictly non-lead for the sidecar. Preserve the no-delivered-steer `NoWorkerCompactionSteer` 120% fallback outside the helper (6278).
- **Private-router exclusion:** Private-router single-shot board workers (`boardRoute != nil`) must neither advertise/execute `compact` nor enter `leadLikeCompaction()`.
- **Preserved executor prompt & manifest invariants:** Keep `'Reuse remembered board context across dispatches, and confirm'` (`whiteboard_router.go:147`), keep wording downstream-neutral (`shipped-surface-boundary.md`), regenerate `agents-plugin-wsflow/rsrc/manifest.json` (leaving `runtime.json` untouched), and record one independent fresh-reader audit of `whiteboard-executor.md` in `### Result` per `skill-authoring.md#L136-L153`.
- **Unified test wait criteria:** All new or modified Go tests must follow `ai-docs/manuals/testing.md` (`TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green).

## Verified Facts and Unsettled Details

Fact population used git show HEAD:<path> and git grep HEAD in the sparse checkout at 5f67ee908c12 (parent develop 83ce5bc6c472), 2026-12-20. Implementation and tests were inspected, not executed.

- **Relations and prerequisites:** 261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression is done (Result 974465f4b8; merged 8a923b031bb6). 261220-feat-sidecar-prompt-digest-auto-respawn and 261220-feat-wb-granular-substep-panel-rule are ready without Results. All three are related links, not declared hard blockers, predecessors, or landing-order prerequisites. No hard prerequisite is declared. Prompt/manifest overlap with granular panels requires integration care; digest replacement integration remains pending 261220-feat-sidecar-prompt-digest-auto-respawn.
- **Confirmed boundary:** (6276)=a and the Owner's soft idle-nudge + hard force-start directive remain authoritative. No alternative or new decision ID is selected by this audit.
- **Unverified live observation:** the reported checkpoints, ~300.2k/300k usage and repeated unavailable-tool issues are incident reports; no live transcript was supplied for independent reproduction.
- **Unverified pending integration:** the claim that compaction serializes cleanly with digest replacement is not established by HEAD. The related ready ticket's (6212) replacement guard must serialize on the predecessor loop through CAS/retirement and be honored by wake/admission paths (pending 261220-feat-sidecar-prompt-digest-auto-respawn).
- **Compatibility evidence limit:** tools_generated.go#L197-L199 already defines compact, and this plan adds no schema or persisted fields. release-compatibility.md#L76-L88 supports unchanged-call/permission-policy T0 reasoning; it does not itself prove the blanket checkpoint downgrade claim. The confirmed explicit-summary/effective-mode contract (6277) and old/new checkpoint round-trip evidence remain to be checked during implementation.

## Prior Decisions

- 261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression (2026-12-20, commit): "Merged --no-ff with pre_review: full" — bearing: constrains
- b9959ca27b (2026-12-20, commit): "Restored the explicit executor tool allowlist with own session_key only" — bearing: constrains
- 261219-bug-idle-compaction-nudge-once-per-window (2026-12-20, commit): "Owner decision (6144)=a: T0 additive compaction_epoch / idle_nudge_fired_epoch / source-minted reset sequence persisted atomically with DurableTurn" — bearing: constrains
- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-20, commit): "T0 bidirectional compatibility verified; no Slot2 quota or multiplexer changes" — bearing: constrains
- 261214-feat-worker-compaction-steer-reliability-and-wording (2026-12-14, commit): "Removed agenda.set/agenda.clear pre-save directives from workerCompactCallHint, workerHardSteerText, compactionStateInstruction" — bearing: constrains
- 261124-feat-ws-managed-compaction (2026-11-25, commit): "Preserved (1539)=a (opt-in native default) and (119)=b (direct no-arg ws/compact bypasses Stage 1 steer straight to native /compact)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent/board_sidecar.go, compaction.go, compaction_steer.go, mcp/router_explore.go, executor Markdown, manifest and tests |
| scope.surface | cross-module | Exported BoardSidecarWSTools feeds wsagent launch profiles and MCP admission; shipped executor instructions change |
| scope.new_public_symbol | no | Planned leadLikeCompaction is unexported; compact and BoardSidecarWSTools already exist |
| scope.new_type_contract | no | Phase 1 changes policy selection and allowlist contents without new wire signatures or persisted fields |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_sidecar_test.go and internal/wsagent/router_board_test.go; new filenames unspecified |
| complexity.reuse_points | confirmed | BoardSidecarWSTools, routerTool, stageCompactionNudge, wsManagedCompaction and ContinueBoardSidecar |
| complexity.side_effect_risk | high | Compaction can stop and rotate an active holder while dispatch writes and settlement must survive |
| risk.correctness | high | Role policy must change without changing worker restoration or natural-end settlement; summary admission and delivered/no-delivered hard steer both need coverage |
| risk.fit | high | Seven policy branches use Lead parity; no-delivered-steer fallback remains a worker safety boundary; related digest replacement remains pending |
| risk.test | high | Requires public/private discovery and execution, active/idle compaction, write preservation and report/restore coverage |
| risk.security_or_contract | high | Lead-scoped executor authority depends on caller/binding gates and restricted tools; private-router compact must remain denied |

## Phases

### Phase 1: Expose `compact` to public whiteboard sidecars, apply lead-parity compaction policy, and update executor prompt & tests

1. **Allowlist & private-router exclusion (`internal/wsagent/board_sidecar.go`, `internal/mcp/router_explore.go`):**
   - Append `"compact"` to `BoardSidecarWSTools` in `agents-plugin-tool/internal/wsagent/board_sidecar.go:18`.
   - Explicitly exclude `"compact"` in `routerTool()` (`agents-plugin-tool/internal/mcp/router_explore.go:78-84`) so private-router board workers cannot discover or invoke `compact`.
2. **Lead-parity compaction policy (`internal/wsagent/compaction.go`, `compaction_steer.go`):**
   - Add `leadLikeCompaction()` returning `c.rec.Lead || (c.rec.isBoardSidecar() && c.boardRoute.Load() == nil)`.
   - Apply `leadLikeCompaction()` to the 7 policy branches only: threshold role + `AdvisoryEnabled` (`compaction.go:892-899`), mode selection (`compaction.go:764-776`), native command gate (`compaction.go:715`), soft idle-nudge action text (`compaction.go:1970-1973`), mid-turn worker band-steer exclusion (`compaction_steer.go:202,81`), hard-steer eligibility/text (`compaction_steer.go:36,108-111`), and summary admission (`compaction.go:529-534,781-782`, 6277).
   - Verify all worker-only safety branches (`compaction_hardcap.go:60-65` natural-end `resume=false`, `compaction.go:2191-2215,2279-2285` worker restore/fallback, `compaction.go:1892-1904` read-only state instruction, rotation/persistence branches, and the no-delivered-steer 120%-only fallback at `compaction_hardcap.go:282-283` per 6278) stay unchanged for board sidecars.
3. **Executor prompt & manifest (`agents-plugin-wsflow/rsrc/`):**
   - Update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` to include `compact` in the allowed tool list with the concise timing rule (call immediately on a standalone idle compaction reminder; during a dispatch, call only after all `whiteboard.update` writes for the dispatch have committed, never mid-intent before writes). Preserve `'Reuse remembered board context across dispatches, and confirm'` and downstream-neutral phrasing.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (`runtime.json` untouched).
4. **Tests & fresh-reader audit:**
   - Update existing allowlist/profile expectations in `agents-plugin-tool/internal/mcp/whiteboard_sidecar_test.go` and `agents-plugin-tool/internal/wsagent/router_board_test.go` (and verify private-router discovery/execution still rejects `compact`).
   - Add unit/integration tests in `agents-plugin-tool/internal/wsagent/` and `internal/mcp/` covering:
     - Public persistent board sidecar discovers and can call `compact`, while private-router board worker cannot.
     - Public persistent board sidecar receives NO mid-turn worker `checkpoint N/M` steers below hard, uses Lead thresholds/mode/hard-steer text, admits summaries according to `lead_mode` even when `worker_mode` differs (6277), and receives the standalone soft idle nudge between dispatches with Lead action text.
     - Delivered hard steer escalates at two model steps or 120%; without a delivered steer, a `NoWorkerCompactionSteer` sidecar retains the 120%-only worker fallback (6278).
     - Natural-end hard compaction on a board sidecar settles the dispatch report without Lead `resume=true`, and rotation restores the executor's cached worker system prompt (never `leadManual()` or `workflow_state`).
     - Queued `compact` called after `whiteboard.update` settles the dispatch cleanly without losing committed board writes.
     - Verify unchanged record/checkpoint reader and writer paths for the T0 claim; record downgrade-readability evidence. When digest replacement is available, exercise its serialized guard against idle-nudge/rotation admission while preserving the busy conflict contract.
   - Run 1 independent fresh-reader audit on `whiteboard-executor.md` and record findings/dispositions in `### Result`.
5. **Verification:**
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
   - `python3 -m unittest discover agents-plugin-wsflow/tests`
   - `go -C agents-plugin-tool test -count=1 ./internal/wsrsrc/...`
   - Targeted `go -C agents-plugin-tool test -count=1` on new/modified tests in `./internal/wsagent` and `./internal/mcp` (including `TestWhiteboard`, `TestRouterBoard`, `TestCompaction` suites) plus `-race` via `ws/exec.locked`
   - `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`
   - `git diff --check`

### Result (fbb199d456) - 2026-12-20

- Added only `compact` to the public persistent executor. Discovery and execution require the live marker, authenticated session and binding. Foreign keys/targets and legacy agenda writes are refused. The private single-shot profile keeps its existing six entries and its MCP router denies compact, including hidden arguments and code-mode calls. The existing private profile assertion in `router_board_test.go:195` therefore stays unchanged.
- Applied lead thresholds, effective mode (including Pi), command support, idle action, milestone exclusion, hard steer and summary admission (6277) without changing `Record.Lead`. Preserved worker recovery, read-only instructions, settlement and the undelivered-steer 120% fallback (6278). Tests exercise real MCP updates, compaction, report settlement, retained write IDs and revision, and a subsequent dispatch. Rotation assertions wait for publication or consumption of the checkpoint.
- The shipped prompt calls for immediate compaction on standalone reminders and final-call compaction only after dispatch writes commit. Integrated develop `521ee4559aad` in `32ab81dc5b`, preserving granular panel guidance and regenerating the combined executor digest. The replacement reservation rejects compact with `conversation_busy`. The reverse tests inject the nudge/rotation busy states on the predecessor loop and verify both reservation and continuation refuse until idle. The revocation fixture restores the prompt digest along with the key so it exercises reuse.
- T0 transparent. Both builds use `internal/wsagent/runner_meta.go:94`, `record.go:152,580`, `compaction.go:100,111` and `internal/wsmeta/records.go:75,270`. A temporary Go overlay built the two versions of wsagent against the synced tree. In the same SQLite store, `521ee4559aad` wrote a completed no-resume sidecar checkpoint, the candidate (wsagent production sources at `32ab81dc5b`, unchanged at `fbb199d456`) read/restored and rewrote it, the base read/restored and rewrote it, and the candidate reopened it. The probe verified lineage, sends, compaction and nudge epochs, pending fields and exact restored note (663 bytes, SHA-256 `775a1f2dd0defeca5df49e86402a4d8451cde5b6910ffc41cebe1d883b9d5990`). No wire, runtime manifest or schema change relative to the synced base.
- Independent prompt-only audit by `baskethandcuffnurserycylinder` found no issue in the added timing or allowlist wording. Five existing passages were unchanged. Line 22 (low, risk accepted) uses terse post-restore grammar guidance that may require inferring when to read the playbook. Lines 28 (medium, intentional difference) and 47 (low, intentional difference) retain `b9959ca27b` dispatch framing and the exact private-router context anchor. Lines 44 (medium, lead quote provenance) and 46 (low, untrusted quote handling) are out of scope for compaction. The existing missing-quote refusal and current-dispatch authorization remain in force.
- Verified with `GOMAXPROCS=2` targeted Go tests including Whiteboard, RouterBoard, BoardSidecar, Compact and Compaction, both ordinary and `-race` (274 wsagent and 366 MCP passes, 6 opt-in MCP skips per run). `wsrsrc/...` passed ordinary and race (113 passes, 2 generation skips under race). `go vet ./internal/wsagent`, `TestTestwaitRatchet|TestWindowsTestStaticGuards`, package generation `--check` and `--inventory` (100 files), Python unittest discovery (271 tests, 5 skips), and `git diff --check` passed. Zero warnings.
- Full review of `521ee4559aad..fbb199d4563b` returned four clean independent large-tier receipts (correctness, fit, test and performance) in round 1. No escalation was requested.
