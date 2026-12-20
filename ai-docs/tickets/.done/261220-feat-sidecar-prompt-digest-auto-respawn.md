---
title: "사이드카 기본 프롬프트 변경 감지 시 다이제스트 불일치 기반 자동 교체(retire/respawn)"
related:
  261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression: related - updates whiteboard-executor.md and whiteboard.md sidecar prompts whose delivery benefits from automatic refresh
  261219-feat-whiteboard-sidecar-curator-and-board-index: origin - established persistent board sidecar curator binding and route reuse
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 61d14be85ca7154c
sage-review-completeness-reviewed: 61d14be85ca7154c
completed: 2026-12-20
---

# Auto-Refresh Persistent Board Sidecar via Prompt-Digest Mismatch Retire/Respawn

## Background

When a daemon binary updates with modified sidecar playbook resources (`agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` or `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`), an existing persistent `whiteboard-executor` sidecar continues running with its old prompts instead of picking up the new ones.

Read-only audit (`2026-12-20`) identified three prompt-reuse layers for the persistent public `whiteboard-executor` (source evidence below; this is not a repository-wide audit of every long-lived agent):

1. `ContinueBoardSidecar` (`agents-plugin-tool/internal/wsagent/board_sidecar.go:97-118`, `board_sidecar_route.go:68-76`) reuses the live child whenever route fields (backend/profile/tier/model/provider/effort/root/spawner) match, without checking prompt content.
2. The executor's system prompt is rendered once at spawn and written once to `system_prompt.md` (`runner_create.go:450-456, 622-625`, `record.go:291-295`), then loaded from that cached file when the resident system-prompt cache is empty (once per daemon, including holder reattachment) (`runner_process.go:297-302`). Plain worker compaction does **not** re-render `rsrc/` (`compaction.go:2191-2214` reuses `system_prompt.md` or returns `""` for `PromptPersists` harnesses; only leads re-render via `leadManual()`).
3. The `whiteboard` grammar arrives as a `playbook.read("whiteboard")` tool result in transcript history (`whiteboard-executor.md:24-26`) and the executor is instructed to fetch it again after launch or compaction (`whiteboard-executor/whiteboard-executor.md#L24-L26`); ordinary compaction does not refresh the executor system prompt.

Because `whiteboard-executor` is a curator over the persistent whiteboard DB (`board_index` + `whiteboard.query`) whose dispatches are self-contained keyed intents (`whiteboard_execute.go:162-167`), retiring and respawning it on an idle dispatch boundary retains board data while discarding conversational memory, requires zero summarizer LLM turns under (6198), and supplies fresh prompt inputs so that **both** `whiteboard-executor.md` (via fresh `Bind(key)`) and `whiteboard.md` (via fresh `playbook.read`) refresh cleanly.

Verified source boundaries (HEAD, 2026-12-20; sparse sources inspected with `git show HEAD:<path>`):

- `ContinueBoardSidecar` serializes busy checks inside `c.do` before continuation (`agents-plugin-tool/internal/wsagent/board_sidecar.go#L75-L94`), with further ownership checks in `sendPersistent` (`#L120-L145`). An MCP-side idle snapshot alone does not establish equivalent serialized admission.
- `BindBoardSidecar(boardKey, previousKey, childKey string)` currently has no digest parameter and returns early on an unchanged child key (`agents-plugin-tool/internal/wsagent/board_sidecar_binding.go#L13-L55`). The fresh-spawn path binds at admission, clears only its own failed binding, and retires a predecessor only after a successful CAS (`agents-plugin-tool/internal/mcp/whiteboard_execute.go#L352-L399`).
- `rsrcRoot` delegates to `wsrsrc.PackageResources` (`agents-plugin-tool/internal/mcp/process_env.go#L516-L518`; `agents-plugin-tool/internal/wsrsrc/package.go#L15-L23`). `wspackage.Open` defaults to embedded assets but supports an explicit disk-backed `WS_RSRC_DEV_CHECKOUT` (`agents-plugin-tool/internal/wspackage/package.go`); `ReadManifestFS` calls `fs.ReadFile` (`agents-plugin-tool/internal/wsrsrc/manifest.go#L21-L28`). No existing manifest cache is established by these reads.
- Related prompt-compression ticket `261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression` is ready, with no Result yet; its planned caller-sensitive whiteboard rendering has not landed. Origin `261219-feat-whiteboard-sidecar-curator-and-board-index` is done. Neither relation is declared a hard blocker or landing-order requirement here.

## Decisions

- **Digest-mismatch retire/respawn at idle dispatch boundary (`(6198)=a`, Path B):** Detect base-prompt changes with a lightweight SHA-256 prompt digest covering both `whiteboard-executor/whiteboard-executor.md` and `whiteboard/whiteboard.md`, persist it alongside the sidecar binding on the lead `Record`, and on mismatch at the next idle `whiteboard.execute` dispatch, skip `ContinueBoardSidecar` and fall through to the existing fresh-spawn + predecessor-retire path (`whiteboard_execute.go:340-401`, `board_sidecar_route.go:290-301`, already used on `ErrBoardSidecarUnavailable` / quota exhaustion).
  - *Rejected:* `(b)` Path A — digest mismatch triggering `system_prompt.md` rewrite + in-place cache invalidation + forced WS-managed compaction (retains the in-place cache/compaction coordination that Path B avoids; LoC and LLM-cost estimates were not independently verified); `(c)` deferring to `idea/` backlog.
- **Additive T0 persistence on lead `Record` (`wsagent/record.go` + `board_sidecar_binding.go`):**
  - Add one optional `omitempty` field (e.g., `BoardSidecarPromptDigest string`) next to `BoardSidecarKey` (`agents-plugin-tool/internal/wsagent/record.go:105-122`, following the `CompanionSystemPrompt` T0 additive precedent at `:137-140`).
  - Persist the digest atomically inside the existing `BindBoardSidecar` CAS commit (`agents-plugin-tool/internal/wsagent/board_sidecar_binding.go:31-55`) whenever a sidecar is bound.
- **Fail-open busy safety & zero in-flight interruption:**
  - Never interrupt or retire a busy / in-flight sidecar dispatch (`board_sidecar.go:81-87`, `whiteboard-executor.md:37-38`).
  - Only check/trigger digest-based replacement when `ContinueBoardSidecar` would be admitted on an idle sidecar; if the sidecar is busy, keep normal busy conflict behavior, and if digest computation fails unexpectedly, fail open (dispatch to the existing sidecar rather than breaking `whiteboard.execute`) and recheck on the next dispatch.
- **Compatibility tier: T0 transparent:**
  - One additive `omitempty` JSON field on the lead `Record` (`agents-plugin-tool/internal/wsagent/record.go:105-122`). No MCP tool argument, schema, `/mcp` hello, tracker event, or manifest format change.
  - Existing Record readers retain unknown top-level fields across read-modify-write (`agents-plugin-tool/internal/wsagent/record.go#L402-L417,L463-L496`); newer binaries treat an empty stored digest on pre-existing sidecar bindings as a one-time mismatch so legacy pre-upgrade sidecars refresh cleanly once on the next idle dispatch.

- **(6210) [technical], auto-confirmed from fact-populator gap under the lead's technical-detail delegation:** Fingerprint the exact two canonical base-resource byte strings named by (6198), in fixed path order with a versioned, unambiguous path/length/content frame before SHA-256. Use actual daemon-selected resource bytes, not a manifest hash that could be stale in development. Caller substitutions, overlays, dynamic settings and renderer-code changes alone are not additional triggers in this base-resource change detector; preserve existing route/config handling. Rejected: hashing full per-child rendered prompts, which includes unstable credentials/caller inputs and causes unrelated rotations; concatenating unframed bodies; trusting a stale manifest.
- **(6211) [technical], auto-confirmed from fact-populator gap under the lead's technical-detail delegation:** Prepare a bounded in-memory digest snapshot from the daemon-selected resource source during initialization, before dispatch service starts; embedded resources are the production source and an explicit WS_RSRC_DEV_CHECKOUT is read only during this preparation. Detect that development source's changes across daemon initialization/restart, matching (6198)'s daemon-update trigger. Do not change existing live development rendering behavior or add a watcher; edits made after initialization do not update this feature's snapshot until the next initialization. If no valid snapshot is prepared, expose an unavailable digest and use the confirmed fail-open dispatch behavior; never fall back silently to different embedded bytes. Dispatch rechecks the available in-memory snapshot each time. Rejected: per-dispatch filesystem checks, a digest derived from a different source than the selected daemon package, or a new resource hot-reload subsystem.
- **(6212) [technical], auto-confirmed from fact-populator gap under the lead's technical-detail delegation:** Use a Runner-owned replacement admission guard, acquired on the predecessor's serialized loop after the complete existing busy/admission checks, before MCP skips continuation. Hold the guard through binding CAS and predecessor retirement; concurrent admission/wake paths must honor the guard so the predecessor cannot become busy between the check and retirement. Revalidate the expected binding at CAS, release on every cancellation/render/spawn/CAS failure, and keep an untransferred predecessor reusable after failure. Reject busy/transitioning predecessors using existing conflicts; only the CAS winner may retire the expected predecessor. Keep lead/child loop coordination nonblocking with no locks held while waiting on the other loop. Rejected: an MCP Record idle snapshot or a check-only helper, which leaves a race before CAS; routing a digest mismatch into in-place harness rotation, which retains stale prompts.

- **(6213) [technical], auto-confirmed from autonomous completeness review:** Make the single persisted digest binding-affine: derive its value as SHA-256 of an unambiguous versioned frame containing the prepared base-resource digest and the actual bound child key. Compare against the same derivation using the lead's current BoardSidecarKey; generate the value for the new child inside binding admission and clear it with the binding. Keep credentials out of logs and tool results. An older binary retaining an unknown digest while transferring the key then produces a mismatch, even when the new binary's base resources have not changed. Rejected: persisting only a resource hash, which can incorrectly authorize a different stale child after an old writer's binding transfer; adding a second persisted field when one optional string suffices.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

- **Hot-path performance (`performance.md`):** Digest computation must use in-memory embedded package resources (`wspackage` embedded resources or a preloaded in-memory snapshot; generic `wsrsrc` filesystem access alone does not prove zero disk I/O) with **zero** extra filesystem stat/read loops or LLM calls per `whiteboard.execute` dispatch.
- **Predecessor retirement & race safety:** Reuse the existing `BindBoardSidecar` CAS + post-CAS predecessor retirement path (`whiteboard_execute.go:395-399`, `board_sidecar_route.go:290-301`); never leak orphaned sidecars or retire a concurrently rebound winner.
- **Unified test wait criteria:** Follow `ai-docs/manuals/testing.md` for all new/modified Go tests.

## Prior Decisions

- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-20, commit): "T0 bidirectional compatibility verified; no Slot2 quota or multiplexer changes; full race/unit/python/manifest verification passed." — bearing: constrains
- a84e322d65 (2026-12-20, commit): "Clarified in whiteboard-executor.md that the daemon generates request_id UUIDs after input and validates unique keys" — bearing: constrains
- 261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression (2026-12-20, commit): "261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression" — bearing: supports
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Page input owns the Lead write lock. A nonblocking loop admission avoids waiting behind loop work that needs that lock." — bearing: constrains
- 7e3f83ccaa (2026-12-16, commit): "Undo a failed first launch with the existing persisted compare-and-swap against the admitted key because clearing unconditionally could revoke another writer." — bearing: constrains
- 261217-chore-sync-develop-into-track-056 (2026-12-17, commit): "Admission no longer synthesizes markers on unmarked keys; production issuance remains atomic in MintBoardSidecarChild/claimSession." — bearing: constrains
- c8b84e3768 (2026-12-17, commit): "Check the admitted account before minting and let only the marked binding CAS revoke authority." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names mcp/whiteboard_execute.go, wsagent/record.go, board_sidecar_binding.go and board_sidecar_route.go |
| scope.surface | cross-module | MCP dispatch crosses exported wsagent continuation and binding APIs |
| scope.new_public_symbol | yes | Planned exported Record.BoardSidecarPromptDigest field |
| scope.new_type_contract | yes | Optional board_sidecar_prompt_digest JSON field and binding digest plumbing |
| scope.test_surface | existing | Existing internal/mcp/whiteboard_execute_test.go and internal/wsagent/board_sidecar_inputs_test.go; new filenames unspecified |
| complexity.reuse_points | confirmed | ContinueBoardSidecar, BindBoardSidecar CAS and RetireBoardSidecar |
| complexity.side_effect_risk | high | Binding transfer revokes predecessor authority and retirement closes its conversation |
| risk.correctness | high | Mismatch admission must serialize with busy transitions and concurrent binding winners |
| risk.fit | moderate | Canonical base-resource snapshot in (6210)-(6211) must stay independent of dynamic caller rendering |
| risk.test | high | Requires concurrency, failed admission, legacy persistence and fail-open coverage across packages |
| risk.security_or_contract | moderate | Additive Record field must preserve T0 and marked-child CAS authority |

## Phases

### Phase 1: Prompt-digest persistence, mismatch detection, and idle retire/respawn

1. **Prompt digest helper (`agents-plugin-tool/internal/mcp/`):**
   - Implement (6210)-(6211): prepare the two daemon-selected base-resource bytes and framed SHA-256 digest before serving dispatches; compare the cached digest in memory only. Either resource change across daemon updates/reinitialization changes the digest. Include a test seam for each resource and unavailable preparation. Keep existing live development rendering semantics and avoid new dispatch-time disk I/O.
   - Keep the helper fail-open: if digest resolution returns empty/error, log/fallback without blocking `whiteboard.execute`.
2. **Lead `Record` & binding CAS (`agents-plugin-tool/internal/wsagent/record.go`, `board_sidecar_binding.go`, `board_sidecar_route.go`):**
   - Add `BoardSidecarPromptDigest string` (`json:"board_sidecar_prompt_digest,omitempty"`) next to `BoardSidecarKey` in `record.go:105-122`.
   - Thread the digest through `BindBoardSidecar` CAS (`board_sidecar_binding.go:31-55`) so the active sidecar binding and its binding-affine prompt fingerprint from (6213) are stored atomically together. Clear both when that binding is cleared; retiring an old child must not alter a successor binding.
   - Put the digest eligibility decision in the serialized replacement admission guard from (6212), before ordinary continuation/route rotation; leave the local route-only `unchanged` closure in `(*Runner).boardSidecarTarget` responsible for its existing route fields. A digest mismatch selects a fresh child, never in-place rotation.
3. **Idle dispatch mismatch fall-through (`agents-plugin-tool/internal/mcp/whiteboard_execute.go`):**
   - In `dispatchBoardExecution` compare the stored `BoardSidecarPromptDigest` against the binding-affine derivation in (6213), using the prepared in-memory base digest and the currently bound child key. For a mismatch, obtain the serialized guard in (6212) before bypassing `ContinueBoardSidecar` (`whiteboard_execute.go:325-338`):
     - **Match:** proceed through `ContinueBoardSidecar` unchanged (digest resolution/comparison still adds work).
     - **Mismatch (including empty legacy digest on an already-bound sidecar) and sidecar is idle:** skip `ContinueBoardSidecar` and fall through to the existing fresh-spawn + CAS-bind + predecessor-retire path (`whiteboard_execute.go:340-401`), storing the new digest on the new binding.
     - **Sidecar is busy:** preserve existing busy conflict handling; never interrupt an active dispatch.
     - **Digest unavailable:** follow ordinary continuation/recovery without a digest-triggered replacement; on a new binding store an empty digest if unavailable, so a later available snapshot can refresh it.
   - Hold the replacement guard through CAS and cleanup, release on every exit, preserve quota/authentication checks, and retain only the existing CAS winner retirement path. Retire the obsolete route-only reuse eligibility for prompt identity: a matching route alone must no longer authorize reuse when a valid digest differs.
4. **Tests & verification:**
   - Add unit tests in `agents-plugin-tool/internal/wsagent/` and `agents-plugin-tool/internal/mcp/` covering:
     - Matching digest reuses the existing sidecar via `ContinueBoardSidecar` (no respawn).
     - Changed digest (simulating updated `whiteboard-executor.md` or `whiteboard.md`) triggers idle fresh-spawn + CAS update of `BoardSidecarPromptDigest` + retirement of the predecessor sidecar.
     - Legacy binding with empty `BoardSidecarPromptDigest` triggers a one-time refresh and records the new digest.
     - Busy sidecar with mismatched digest returns the normal busy error without interrupting or retiring the in-flight execution.
     - Fail-open digest error/empty result continues normal reuse and existing busy/closed/quota handling; a later available in-memory digest is rechecked.
     - Deterministic framed digest changes independently for either base resource; caller-only rendering changes do not change this base-resource identity. Preparation honors the explicit development source without digest-time hot-path filesystem reads; simulate a filesystem that refuses reads after preparation.
     - Barrier-controlled races cover predecessor becoming busy before guard acquisition, concurrent dispatch/binding winners, cancellation and rendering/spawn/CAS failures. No busy child is retired, failed admission releases its guard, failed fresh children are cleaned up, and successful retirement cannot close a newer winner.
     - Key and digest persist/clear in the same CAS, including first-spawn rollback; clearing an old predecessor must not clear a newer binding digest.
     - Record JSON round-trip preserves T0 `omitempty` compatibility, including new-writer to old-reader/rewriter to new-reader unknown-field retention, legacy empty-digest refresh, and an old writer changing the child key while retaining the old unknown digest: the new binary must reject that fingerprint and refresh the idle replacement child once.
   - Run `go -C agents-plugin-tool test -race -timeout 40m ./internal/wsagent/...` and `go -C agents-plugin-tool test -race -timeout 40m ./internal/mcp/...` as separate heavy-package runs through `ws/exec.locked` (following `testing.md`; full MCP race coverage exceeds Go’s default 10m timeout).

### Result (b2f0c94b3f) - 2026-12-20

- Agent hosts prepare one SHA-256 snapshot of the two daemon-selected canonical resources. An unavailable snapshot leaves ordinary continuation and recovery intact. The snapshot excludes caller-specific rendering and changes in the development checkout after initialization. Standalone stdio startup skips preparation so package diagnostics cannot precede its JSON response.
- The lead's binding CAS stores or clears the optional T0 fingerprint with its executor key. Binding affinity makes legacy empty fingerprints and older writers' key transfers refresh once, while unchanged bindings retain their original identity. Existing unknown-field retention and reopen behavior are covered by the Record and SQLite tests.
- An idle mismatch reserves the predecessor on its Runner loop through fresh admission, CAS and retirement. Competing work gets the usual busy conflict. Failed transfers release the guard and preserve the previous executor. Rollback after a successful transfer clears only the failed binding. Persistent admission drops the parent and durable holds before waiting on the lead and rechecks generation, permissions, slot revision and quota without another credential probe.
- Verification passed for both packages' vet checks, gofmt, git diff --check, internal/wstestutil, focused sidecar and recovery tests and GOMAXPROCS=2 focused -race -count=5 in each package, including the final repair (wsagent 25.892s, mcp 110.644s, zero warnings). The MCP failure fixture now installs one stable host, resolving the initial race detector reports.
- Full -race -timeout 40m attempts in separate nonexclusive jobs did not finish. Both wsagent attempts and the MCP suite including two complementary retry groups hit the macOS TSan Git subprocess failures documented in testing.md:540–553 (syscall.readlen inside forkExec). Per the lead-approved procedure, isolated GOMAXPROCS=2 -race -count=2 reruns passed for the affected wsagent groups (7 and 4 tests) and MCP groups (10, 8 and 3 tests). The standalone TestCompanionStdioHandoff regression was reproduced and fixed. No full-suite pass is claimed.
- Full correctness, fit, test and performance review covered `991ec53831..b2f0c94b3f` with four independent large reviewers per round. Round 1 covered `991ec53831..5ace99defc`. The immediate account-switch path could start work on a reserved executor. The repair returns the existing busy conflict until release, with a regression that failed on the old behavior and passed after the fix. Round 2 verified `5ace99defc..b2f0c94b3f` and closed the finding. Two minor coverage limits remain. The wake test observes queued signals draining without a payload, and the quota recheck test calls the gate directly instead of changing quota during a real spawn.
