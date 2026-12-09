---
title: 호스티드 전 하네스 ws/fs 이미지 읽기 패리티·fs.native_tool_removal 기본 ON 전환 및 압축 윈도우당 1회 리드 위임 게이트
related:
  261115-feat-ws-permission-profile: constraint (Decision 8 forbids adding fields to wsagent.Record/Profile)
  261209-feat-werkschaft-native-auto-permission-mode: constraint (preserves authority ceiling vs approval_strategy and per-tool --allowedTools split)
  261205-feat-agent-dynamic-capability-grant: related (descendant capability grants remain orthogonal)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 51c5af162ff56bfa
sage-review-completeness-reviewed: 51c5af162ff56bfa
completed: 2026-12-10
---

# Universal `fs.native_tool_removal` Default ON, `ws/fs.read` Image Parity, and Compaction-Window Lead Delegation Gate

## Background

During hosted dogfooding on `v0.55.4` and `develop`, hosted Claude lead sessions frequently ignored prompt-only delegation instructions (`workflow.prefer_subagent`), directly reading, grepping, and editing source code via native Claude tools (`Read`, `Edit`, `Write`, `Grep`, `Glob`, `MultiEdit`) instead of delegating to subagents or using `ws/do`.

Two structural gaps allow this drift:

1. `fs.native_tool_removal` (`agents-plugin-tool/internal/wsconfig/scope.go:296-300`, `internal/mcp/server_config.go:30`) currently defaults to `off`, leaving hosted Claude and Pi leads and workers with native file tools enabled by default. However, flipping it to `on` without image-read parity introduces a real multimodal regression: `internal/wsagent` currently sends user chat image attachments (`inbox/attachments/*.png`) to all five harnesses only as file-path text (agents-plugin-tool/internal/wsinbox/inbox.go#L382-L389; attachment storage: agents-plugin-tool/internal/wsdashboard/inbox_routes.go#L774-L805), and `ws/fs.read` rejects files containing a NUL byte in the first 8 KiB with `errFSBinary` (agents-plugin-tool/internal/mcp/server_fs.go#L75-L76, agents-plugin-tool/internal/mcp/server_fs.go#L490-L494). Removing native `Read` without `ws/fs.read` image support would prevent hosted Claude/Pi/Werk sessions from viewing both user-attached screenshots and on-disk Playwright mockup captures.
2. Even when all file access flows through daemon-controlled `ws/fs.*`, there is no deterministic daemon-side guardrail nudging a hosted lead back into delegation mode when it reaches directly into project source files outside lead-owned workflow artifacts.

This ticket solves both gaps cleanly in one cohesive change: adding bounded local-image MCP block support to `ws/fs.read`, flipping `fs.native_tool_removal` builtin default from `off` to `on` uniformly for hosted leads and workers, and adding a lightweight, RAM-only, once-per-compaction-window path-scoped lead delegation gate in `callToolInternal` across all harnesses.

## Decisions

- **(3151) Add bounded local-image MCP content-block parity to `ws/fs.read` (T0 additive).**
  - Extend `ws/fs.read` (`agents-plugin-tool/internal/mcp/server_fs.go:75-76,300,492-494`) so validated image files (**PNG, JPEG, GIF, WebP**, verified by magic bytes / content sniffing with extension sanity check, strictly capped at **10 MiB** matching `studio.view_attachment` at `internal/mcp/studio_attachment.go:16,78-107`) return an MCP `{Type: "image", MIMEType, Data: base64}` block via the existing `toolImageResponse` helper (`internal/mcp/server_util.go:339`) accompanied by concise metadata (`path`, `mime_type`, `bytes`, `sha256`), instead of failing with `errFSBinary`.
  - Non-image binary files (executables, archives, PDFs, arbitrary NUL-containing files) continue failing closed with `errFSBinary`; oversize images (> 10 MiB) fail closed with a clear size-cap error.
  - Reuse existing `ws/do` image forwarding (`doImages.collect/appendTo`, `internal/mcp/do_tool.go:223-236,249-281,494-495`) so direct `ws/fs.read` and `ws/do` `ws.fs_read(...)` return image blocks within the existing forwarding limits of four images and 12 MiB aggregate decoded bytes (agents-plugin-tool/internal/mcp/do_tool.go#L245-L279).
  - Ensure `internal/werk/` forwards MCP `image` tool-result blocks cleanly to vision-capable models (or degrades safely with a clear metadata fallback when a model does not accept image tool results or rejects oversize image blocks below the 10 MiB outer cap), verify how Claude and Pi handle large MCP image results (applying `(3157)` fail-closed provider-limit handling if a harness rejects blocks below 10 MiB without poisoning session history), and update `internal/mcp/toolsot/` + generated tool schemas/goldens.
  - *Rejected:* Flipping `fs.native_tool_removal` default ON without local image parity (regresses user chat screenshots and Playwright mockup verification); implementing ACP/stream-json inline prompt image delivery first (no existing image block code in `internal/wsagent`, and prompt-only delivery still cannot open on-disk Playwright screenshots or repo assets).

- **(3150) Flip `fs.native_tool_removal` builtin default from `off` to `on` uniformly for hosted leads and workers (T0 with opt-out).**
  - Change the builtin default of `fs.native_tool_removal` in `agents-plugin-tool/internal/mcp/server_config.go:30` from `off` to `on`, **and** flip the actual launch rollout gate `conv.fsRolloutOn` (`agents-plugin-tool/internal/wsagent/fs_cutover.go:37-59`, which resolves explicit config scopes via `wsconfig.NewResolver(cfg, nil, ...)` without consulting `builtinConfigDefaults`) so unset values and config read errors default to `on` (mirroring `execRolloutOn` at `internal/wsagent/exec_cutover.go:160-210`, returning `false` only on explicit `switchOff` values), updating its doc comment and registry/catalog descriptions plus all 11-locale Settings UI strings (`internal/mcp/config_registry.go:477-506`, `internal/wsdashboard/assets/dashboard-settings-catalog.json:44`, `internal/wsi18n/tables/*.json`) per `ai-docs/manuals/config-settings-ui.md`.
  - Applies uniformly to **both hosted leads and all spawned workers** on every harness that implements verified `FSCutover` (**Claude** `Since: 2.1.337` stripping `Read, Write, Edit, Grep, Glob, MultiEdit` at `claude.go:64-65,255-271`; **Pi/pi-rpc** `Since: 1.5.2` stripping `read, edit, write, grep, find, ls` at `pirpc.go:140-141,pirpc_process.go:67`; **Werk** already enforces `DaemonOnlyTools + NoNativeTools` at agents-plugin-tool/internal/wsagent/werk.go#L90-L100 (`NoNativeTools` belongs to `ExecCutover`, not `FSCutover`)).
  - Retain every existing safety guard in `fsCutoverFor` (`internal/wsagent/fs_cutover.go:63-101`): exact-binary version gate >= `Since`, trusted ws-mcp token binding, Rig Studio exclusion, resolved permission level, worker `WSTools` replacement coverage (which also keeps `support` sessions exempt since `SupportWSTools` has no `fs.*`), and daemon file-write binding at write levels. Users retain full opt-out via `config.tune` (`fs.native_tool_removal = off`).
  - Codex (`codex.go:68`) and AgY (`agy.go:111-118`) have no verified CLI native file-tool removal mechanism and remain out of scope for native stripping (their leads are still covered by the daemon `ws/fs.*` gate below).
  - *Rejected:* Stripping native file tools on leads only while keeping workers on native tools (breaks uniform daemon file-tool governance across leads and workers).

- **(3150) Enforce a RAM-only, once-per-compaction-window path-scoped Lead Delegation Gate at `callToolInternal` across ALL harnesses (T0).**
  - Insert one gate check in `callToolInternal` (`agents-plugin-tool/internal/mcp/server_dispatch.go:33-38,332-340`), placed **after all other refusals, schema inspection, argument validation, and `if opts.preflight { return ... }`** and immediately before handler dispatch, covering all six `ws/fs.*` tools (`fs.read`, `fs.grep`, `fs.list`, `fs.glob`, `fs.edit`, `fs.write`) across direct MCP calls, `ws/call`, and `ws/do` inner invocations.
  - **Trigger conditions (all must hold):**
    1. `!opts.preflight` and `!schemaOnly` (`server_dispatch.go:27-31,277-289,336-338`), and valid target path present for non-`fs.glob` tools (when `name != "fs.glob"` and `strings.TrimSpace(rawPath) == ""`, skip the gate so `callFS` returns `path is required` at `server_fs.go:96-97` without consuming the budget): preflight checks, schema inspection, missing-path calls, and calls rejected by earlier argument/permission/companion/plain-git refusals MUST NOT consume the compaction-window budget or emit the nudge.
    2. Top-level non-companion hosted orchestration lead caller (`(3156)`): `s.conversation != ""`, connection-owned `hosted, ok := s.hostedSessionEntry()` with `ok && hosted.isTopLevelLead() && hosted.companionRole == ""` (`server_dispatch.go:250`, `session_auth.go:36-38`, `server_fs.go:83`), confirmed against a **resident-only** in-memory runner lookup (never falling back to `loadClosedRecord` on disk at `runner_closed_cache.go:78-86`; skip if not resident). Using `s.hostedSessionEntry()` (not `caller` from `params.Arguments["session_key"]`) prevents a top-level lead from bypassing the gate by passing a descendant's `session_key`. Spawned workers, parented child leads (sub-leads and agent-card children), Rig Studio, Companions, Mini-Assistants, and non-leads are NEVER gated.
    3. User delegation preference active: `workflow.prefer_subagent` (`wsconfig.ItemWorkflowPreferSubagent`, default `on`, `server_config.go:23`) is not `off`.
    4. Target path is **outside** the lead artifact allowlist:
       - Resolve the handler root through the same `resolveToolRootEntry(params.Arguments, params.Meta)` seam used by `callFS` (`server_fs.go:80-99`), then resolve the target path via `fsResolvePath(root, raw)` (`server_fs.go:99,202-208`) and classify per `(3155)`.
       - **Lead allowlist (never nudged):**
         - Repo-relative `ai-docs/**` (tickets, `.plans/`, manuals, `ws-notes/`, `_review.local.md`, `.review-ledger.md`, mockups)
         - Repo-root workflow files `AGENTS.md` and `CLAUDE.md`
         - Daemon-managed session/project artifact and attachment directories: session inbox attachments dir (`wsinbox.AttachmentsDir`), and daemon-minted cache artifact roots (`prompt-paths/`, `review-paths/`, `report-paths/`).
       - **Directory / repo-wide scans:** `fs.glob` with empty/omitted `path` (which defaults to `"."` at `server_fs.go:93-95`), or `fs.list`/`fs.grep` targeting `"."` or any directory not strictly contained within an allowlisted subtree, MUST be classified as out-of-allowlist.
  - **Fail-once-per-compaction-window behavior:**
    - Reuse the RAM-only `AgentCompactionReader` / `Runner.CompactionCount(wsmailbox.ReplyID(key))` epoch-reset pattern from `WhiteboardSeen` (`internal/mcp/whiteboard_seen.go:12-17,45-72`, `internal/wsagent/runner_state.go:285-292`, wired via `cmd/ws-mcp/dashboard.go:310` → `proxy.go:246` → `process_env.go:308-310`). Zero disk I/O and zero fields added to `wsagent.Record`.
    - On the **first** out-of-allowlist `ws/fs.*` call for the session's current `CompactionCount`, mark the epoch as nudged in RAM and return a tool error containing a strong delegation nudge:
      - Remind the lead that it is an orchestration session and must prioritize token efficiency by delegating code reading, searching, and editing via subagents (`ws/agent.spawn_playbook` / `/lead-delegate` / `/lead-run`).
      - Explicitly instruct the top-level lead to **inform the user that it is switching to delegation mode and will delegate the majority of work to subagents**.
      - Note that if direct access to the path is genuinely required (for example, an explicit user request, a special playbook, or a harness-native subagent/sub-context sharing this connection), retrying the call will succeed for the remainder of the current compaction window.
    - Subsequent out-of-allowlist `ws/fs.*` calls within the same `CompactionCount` succeed normally without re-failing. When `CompactionCount` advances after compaction, the gate automatically re-arms.
  - *Rejected:* Permanent hard-block on out-of-allowlist paths (breaks legitimate special playbooks like `/lead-coauthor-paged-document` or `/lead-bootstrap` without extra mode state); LLM Haiku auditor per tool call (adds latency, cost, and failure modes); extending `ws/path.write` to accept `plan` paths (unnecessary because `ai-docs/.plans/**` is allowlisted for leads, and would open a repo-write channel to read-only children carrying `ChildSafeWSTools`).

- **(3154) Daemon-owned RAM compaction-epoch tracker for the Lead Delegation Gate (announced, auto-confirmed).**
  - Mirror `WhiteboardSeen` (`internal/mcp/whiteboard_seen.go:21-22,41-43`, `cmd/ws-mcp/dashboard.go:310` → `cmd/ws-mcp/proxy.go:246` → `internal/mcp/process_env.go:308-311`): construct one daemon-owned bounded RAM tracker keyed by session reply ID (`wsmailbox.ReplyID(s.conversation)`), inject it via `proxyHost` → `mcp.ServerOptions`, guard epoch refresh + consumption under one mutex, and fall back to a nil-safe standalone instance when omitted.
  - Because `proxyHost.Accept` creates a new `mcp.Server` per MCP connection (`cmd/ws-mcp/proxy.go:238-256`), per-`Server` state would reset on reconnects or concurrent connections and violate `(3150)`'s once-per-compaction-window-per-session contract.
  - *Rejected:* Storing the epoch tracker per `mcp.Server` instance (breaks once-per-session semantics across connections).

- **(3155) Two-stage lexical + conditional symlink canonicalization for the Lead Delegation Gate (technical, auto-confirmed).**
  - Keep all non-matching fast paths (`opts.preflight`, `schemaOnly`, non-lead, standalone/unhosted, `workflow.prefer_subagent == off`, already-nudged current compaction epoch, and lexically out-of-allowlist paths via `filepath.Clean` + `filepath.Rel`) strictly zero disk I/O in RAM, caching canonical allowlist base roots (`repoRoot`, `wsinbox.AttachmentsDir`, daemon cache artifact roots) rather than re-stating them per call.
  - Only when an **armed** hosted lead's target path lexically matches an allowlisted prefix (a path `ws/fs.*` is immediately about to touch on disk), confirm symlink confinement via `fsEvalWithMissingLeaf` (`internal/mcp/server_fs.go:241-267`) against the cached canonical allowlist roots so a symlink inside an allowlisted directory (e.g., `ai-docs/escape -> ../src/secret.go`) cannot spoof allowlist membership.
  - *Rejected:* Lexical-only allowlist checks (vulnerable to symlink escapes out of `ai-docs/`); unconditional `EvalSymlinks` on every `ws/fs.*` call regardless of armed state or lexical mismatch (adds unnecessary hot-path stats).

- **(3156) Restrict Lead Delegation Gate eligibility to top-level non-companion hosted leads using connection identity and resident-only lookup (announced, auto-confirmed).**
  - Decide gate eligibility from the connection's own hosted entry (`hosted, ok := s.hostedSessionEntry()` with `ok && hosted.isTopLevelLead() && hosted.companionRole == ""`, matching the canonical orchestration-lead predicate at `internal/mcp/server_dispatch.go:250`, `internal/mcp/session_auth.go:36-38`, and `(3154)`'s `s.conversation` key) paired with `s.conversation != ""` and a resident-only in-memory runner record check (e.g., `memoryRecordOf` / resident-only `AgentRecordReader` seam, skipping when not resident rather than calling `RecordByReplyID`'s `loadClosedRecord` disk fallback at `internal/wsagent/runner_closed_cache.go:78-86`). Use the call's resolved key (`resolveToolRootEntry(params.Arguments, params.Meta)`) only to locate the target root so a lead naming a descendant `session_key` still hits the gate against that descendant's worktree root.
  - Companions, Rig Studio (which legitimately reads/writes its pack root outside `ai-docs/`), Mini-Assistants, and parented child leads (sub-leads and agent-card children, which are already delegated and do not hold a direct user conversation for `(3150)`'s user-facing delegation-mode announcement) are excluded.
  - *Rejected:* Gating on bare `RecordByReplyID(s.conversation).Lead` (falsely catches Rig Studio, Companions, and parented child leads, and can fall through to `loadClosedRecord` disk I/O); checking `caller.isTopLevelLead()` from `params.Arguments["session_key"]` (lets a lead bypass the gate by passing any descendant's key).

- **(3157) Fail closed on harness/provider image limits below the 10 MiB outer cap (technical, auto-confirmed).**
  - Keep `(3151)`'s **10 MiB** cap as `ws/fs.read`'s outer bound (matching `studio.view_attachment`). If provider-limit verification confirms a harness/API rejects MCP image blocks below 10 MiB (for example, Anthropic's ~5 MB image limit on Claude/Pi, or a Werk provider limit), fail closed with a clear size error naming the effective provider limit (or emit the text metadata fallback in `internal/werk/` for models without image tool-result support) rather than returning an oversize image block that fails the turn or poisons session history.
  - *Rejected:* Runtime lossy downscaling/re-encoding (adds image codec dependencies and degrades pixel-accurate mockup inspection).

- **Compatibility tier: T0 (transparent).**
  - `ws/fs.read` image return is strictly additive on inputs that previously returned `errFSBinary`; text/JSON callers are unaffected (`internal/mcp/server_fs.go`).
  - `fs.native_tool_removal` is an existing config key (`internal/wsconfig/scope.go:296-300`); flipping its builtin default from `off` to `on` preserves explicit user overrides, version gates, and replacement guards with no on-disk schema migration.
  - The lead delegation gate stores state strictly in process RAM via `AgentCompactionReader` with zero changes to `wsagent.Record`, SQLite schema, `/mcp` hello, or wire protocol.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **No `wsagent.Record` / `Profile` fields:** Per `ready/261115-feat-ws-permission-profile` Decision 8 (`:126-148`), do NOT add gate or delegation fields to `wsagent.Record`, `Profile`, registration, or key records.
- **No `native_auto` interference:** Per `ready/261209-feat-werkschaft-native-auto-permission-mode`, do NOT bypass `permissionRefusal`, `admitFileWrite` (`Approve`/`Record`), or introduce a second authority/approval path; gate refusal surfaces as a standard MCP tool error.
- **Hot-path performance (`ai-docs/manuals/performance.md`):** Zero disk I/O for gate state, lead identity (connection-owned `s.hostedSessionEntry()` + resident-only runner lookup, never `loadClosedRecord`), compaction epoch (`Runner.CompactionCount`), config lookup (`workflow.prefer_subagent`), cached allowlist base roots, and all fast-path returns (preflight, non-lead, companion/child-lead, already-nudged, lexically out-of-allowlist). Symlink verification (`fsEvalWithMissingLeaf`) runs only on the narrow branch where an armed hosted lead targets a lexically allowlisted path (`(3155)`).
- **Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** Nudge text and schema descriptions must be downstream-first and project-neutral (no devenv-only paths or repository-specific rules).
- **Localization parity:** Any updated Settings UI description keys for `fs.native_tool_removal` must stay consistent across all 11 locale tables in `internal/wsi18n/tables/*.json`.
- **Path-traversal safety:** Lead allowlist matching MUST normalize lexically (`filepath.Clean` + `filepath.Rel`) and confirm symlink confinement (`fsEvalWithMissingLeaf`) against cached canonical allowlist roots on lexically allowlisted targets (`fsResolvePath` only cleans absolute paths or joins relative paths; it does not resolve symlinks or enforce confinement: agents-plugin-tool/internal/mcp/server_fs.go#L200-L208) so neither `ai-docs/../src/secret.go` nor a symlink inside `ai-docs/` can spoof an allowlisted path (`(3155)`).
- **Out of scope:** AgY/Codex native file-tool removal; ACP/stream-json inline prompt image delivery; Claude native coordination tool stripping (`ListAgents`/`SendMessage`/`TeamCreate`/`TeamDelete` handled separately under `(3149)=a`).

## Prior Art

- `internal/mcp/whiteboard_seen.go:12-72`: `AgentCompactionReader` interface and RAM-only compaction-epoch reset tracker (`WhiteboardSeen`), wired at `cmd/ws-mcp/dashboard.go:310` → `proxy.go:246` → `process_env.go:308-310`.
- `internal/mcp/studio_attachment.go:16,78-122` and `internal/mcp/server_util.go:339`: 10 MiB bounded image reader (`readConfinedStudioImage`) and `toolImageResponse` MCP image-block helper.
- `internal/mcp/do_tool.go:223-236,249-281,494-495` and `internal/mcp/do_images_test.go:16-60`: `ws/do` inner image-block collection and outer wire forwarding.
- `internal/wsagent/fs_cutover.go:38-130`: `fsCutoverFor` rollout check, version gate, trusted binding check, and worker `WSTools` coverage guard.

## Prior Decisions

- 472a5bbf4 (2026-12-06, commit): "Decide only at launch; require trusted token binding, replacement allowlist, and for write-capable launches FileWriteTools plus an admitted daemon write binding." — bearing: constrains
- 0136f0f3b (2026-12-06, commit): "Default off preserves the phased rollout." — bearing: supersedes 0136f0f3b: phased rollout graduates to default on
- e30dc9932 (2026-11-22, commit): "Reach matches Codex's read-only sandbox (whole filesystem readable): relative paths resolve under the session root, absolute paths as given." — bearing: constrains
- 261208-feat-daemon-shared-session-store-and-hot-stat-elimination (2026-12-09, commit): "All 3 phases landed in 71ede6241c and were live-verified on Office Win reload #12." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, internal/wsagent/, internal/werk/, internal/wsi18n/tables/ |
| scope.surface | cross-module | MCP image results, harness launch config, Werk model transport, settings catalog |
| scope.new_public_symbol | yes | Daemon-owned LeadDelegationGate constructor and ServerOptions field in internal/mcp/ (mirroring WhiteboardSeen) |
| scope.new_type_contract | yes | fs.read image content and metadata; Werk tool-result image transport |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/do_images_test.go, internal/wsagent/fs_cutover_test.go |
| complexity.reuse_points | confirmed | Read studio_attachment.go, doImages, fsCutoverFor, WhiteboardSeen |
| complexity.side_effect_risk | high | Default tool removal and dispatch refusal change hosted lead and worker behavior |
| risk.correctness | high | Concurrent epoch consumption, preflight exclusion and path classification |
| risk.fit | high | Shared daemon tracker lifetime and downstream-neutral artifact policy |
| risk.test | high | Five harnesses, image transport, concurrent dispatch and compaction epochs |
| risk.security_or_contract | high | Binary validation, symlink classification and existing write approval boundaries |

## Phases

### Phase 1: `ws/fs.read` Image Parity, `fs.native_tool_removal` Default ON, and Compaction-Window Lead Delegation Gate

1. **Local image reading parity in `ws/fs.read`:**
   - Extract or share a clean bounded image validator/reader (PNG, JPEG, GIF, WebP magic-byte verification, 10 MiB cap, fail-closed on non-image binary or oversize) and integrate it into `ws/fs.read` (`internal/mcp/server_fs.go`), returning an MCP image block via `toolImageResponse` plus concise metadata (`path`, `mime_type`, `bytes`, `sha256`).
   - Verify `ws/do` `ws.fs_read(...)` forwards the resulting MCP image block cleanly via `doImages` (`internal/mcp/do_tool.go`, `do_images_test.go`).
   - Inspect and update `internal/werk/` tool-result handling so MCP `{Type: "image"}` content blocks returned by `ws/fs.read` are forwarded cleanly to vision-capable models (or safely summarized when unsupported or above provider image limits, avoiding poisoned session history), and verify how Claude and Pi handle large MCP image results up to the 10 MiB outer cap (applying `(3157)`: fail closed with a clear size error naming the effective provider limit if a harness/API rejects blocks below 10 MiB, e.g. Anthropic's ~5 MB API limit).
   - Update `internal/mcp/toolsot/` `fs.read` documentation and regenerate `internal/mcp/tools_generated.go` and `internal/mcp/testdata/tools_golden.json`.

2. **Flip `fs.native_tool_removal` builtin default `off` → `on`:**
   - Update `internal/mcp/server_config.go:30` default to `on`.
   - Update `conv.fsRolloutOn` in `internal/wsagent/fs_cutover.go:37-59` so unset config and config read errors return `true` (mirroring `execRolloutOn` at `internal/wsagent/exec_cutover.go:160-210`, returning `false` only when the winning backend/`.all`/bare key matches `switchOff`), and update its doc comment from opt-in to default-on.
   - Update `internal/mcp/config_registry.go:477-506`, `internal/wsdashboard/assets/dashboard-settings-catalog.json:44`, and all 11 locale tables in `internal/wsi18n/tables/*.json` so Settings UI and `config.list` accurately reflect the new `on` default (while keeping opt-out via `config.tune`).
   - Update unit tests asserting the old `off` builtin default in `internal/wsagent/fs_cutover_test.go` and any config/registry tests in `internal/mcp/`, adding explicit assertions for unset -> `on`, backend/`.all`/bare `off` opt-out, and unreadable config -> `on` (`server_config_test.go` and `config_registry_test.go` do not exist: `rg --files agents-plugin-tool/internal/mcp` returns neither filename).

3. **RAM-only once-per-compaction-window Lead Delegation Gate in `callToolInternal`:**
   - Add a daemon-owned RAM-only compaction-epoch tracker (`LeadDelegationGate`, mirroring `WhiteboardSeen` at `internal/mcp/whiteboard_seen.go`), constructed in `cmd/ws-mcp/dashboard.go` with `AgentCompactionReader`, injected via `proxyHost` → `mcp.ServerOptions`, with bounded session capacity, single-mutex epoch refresh + consumption, and a nil-safe standalone/test fallback (`(3154)`).
   - Add a resident-only lead check (zero disk I/O, never calling `loadClosedRecord` at `internal/wsagent/runner_closed_cache.go:78-86`).
   - Add the path-scoped lead delegation check in `callToolInternal` (`internal/mcp/server_dispatch.go`) for `isFSReadTool(name) || isFSWriteTool(name)`, placed **after all other refusals, `schemaOnly`, argument validation, companion/plain-git refusals, and `if opts.preflight { return ... }`** (`server_dispatch.go:336-338`) immediately before handler dispatch:
     - Skip when `name != "fs.glob"` and `strings.TrimSpace(rawPath) == ""` (letting `callFS` return `path is required` at `server_fs.go:96-97` without consuming the window budget).
     - Decide caller eligibility from the connection's own hosted entry (`hosted, ok := s.hostedSessionEntry()`) rather than `params.Arguments["session_key"]`: skip unless `s.conversation != ""`, `ok && hosted.isTopLevelLead() && hosted.companionRole == ""` (excluding Rig Studio, Companions, Mini-Assistants, parented child leads, and spawned workers per `(3156)`), the conversation is resident in memory, and `workflow.prefer_subagent != off`.
     - Resolve the target root using `resolveToolRootEntry(params.Arguments, params.Meta)` (matching `callFS` at `server_fs.go:80-99`, so a lead passing a descendant `session_key` is still gated against that descendant's worktree root), then classify target path(s) in two stages (`(3155)`): first normalize lexically (`filepath.Clean` + `filepath.Rel`, treating empty `fs.glob` path as repo root `"."`) against cached allowlist roots (`ai-docs/**`, `AGENTS.md`, `CLAUDE.md`, session inbox attachments dir, and daemon-minted cache artifact roots `prompt-paths/`, `review-paths/`, `report-paths/`); only when an armed hosted lead passes the lexical allowlist check, confirm symlink confinement via `fsEvalWithMissingLeaf` against cached canonical allowlist roots.
     - On the first out-of-allowlist call in the current `CompactionCount`, mark the epoch fired and fail the call with the strong delegation-mode nudge (telling a top-level lead to inform the user it is switching to delegation mode and delegate the majority of work to subagents, and noting that if direct access is genuinely required — or if running inside a delegated sub-context sharing this connection — retrying will succeed for the remainder of the current compaction window).
     - Allow retries within the same compaction window across connections; automatically re-arm when `CompactionCount` increments.
   - Ensure `ws/do` inner `ws.fs_*` calls pass through the exact same gate without double-firing or bypassing preflight rules.

4. **Verification:**
   - Unit & `-race` tests on `w5090` (`ws/exec.locked`):
     - `ws/fs.read` valid PNG/JPEG/GIF/WebP returns MCP image block + metadata (direct AND via `ws/do`); > 10 MiB image fails closed; non-image binary (NUL bytes / fake `.png` extension with non-image magic) still fails with `errFSBinary`.
     - `internal/werk/` image tool-result handling test (including vision forwarding and safe fallback on unsupported models or provider size limits).
     - `fs.native_tool_removal` default `on` resolution in BOTH `builtinConfigDefaults` and `conv.fsRolloutOn` (unset -> `on`, unreadable config -> `on`, explicit `off` override at backend/`.all`/bare and global/project/session scopes, and version/replacement guards for Claude & Pi leads and workers).
     - Lead delegation gate unit tests:
       - Top-level non-companion hosted lead reading/grepping/editing out-of-allowlist path (including `fs.glob` with omitted path `"."`, `ai-docs/../src/foo.go` traversal, symlink `ai-docs/link -> ../src/foo.go`, and descendant `session_key` root resolution via `resolveToolRootEntry`) fails ONCE with the exact delegation-mode nudge; immediate retry succeeds in the same compaction window (including across a second `mcp.Server` sharing the daemon tracker and under concurrent calls with `-race`); after `CompactionCount` increments, next out-of-allowlist call fails ONCE again.
       - Allowlisted paths (`ai-docs/tickets/...`, `ai-docs/.plans/...`, `AGENTS.md`, `CLAUDE.md`, session `inbox/attachments/img.png`, `prompt-paths/...`) NEVER trigger the gate.
       - Preflight (`opts.preflight == true`), `ws/call` schema inspection (`schemaOnly`), empty `path` on non-`fs.glob` tools (`fs.read`/`fs.grep`/`fs.list`/`fs.edit`/`fs.write`), and earlier refusals (permission/write refusal) NEVER consume the once-per-window budget.
       - Spawned workers, parented child leads (`entry.parent != ""`), Rig Studio, Companions, Mini-Assistants (`entry.companionRole != ""`), and non-resident conversations are NEVER gated (and never trigger `loadClosedRecord` disk fallback).
       - `workflow.prefer_subagent == off` disables the gate.
       - `ws/do` inner `ws.fs_read` / `ws.fs_grep` triggers the exact same once-per-window gate.
     - `internal/wsi18n` key parity tests + `internal/mcp` toolsot/golden tests + `GOOS=windows go vet` across changed packages.

### Result (3238d11642) - 2026-12-10

Landed on `impl/develop/crepe-stony-dove` (`e13df71d27..3238d11642`):

- `bde4dc3ade` — `fs.native_tool_removal` defaults to `on` in `builtinConfigDefaults` (`internal/mcp/server_config.go`) and `conv.fsRolloutOn` (`internal/wsagent/fs_cutover.go`); registry wiring, `wsconfig` scope, and the 11 locale tables updated. Explicit `off` still overrides at every scope, and version/replacement guards are kept.
- `47ba8c21d4` — `ws/fs.read` returns an MCP image block plus `path`/`mime_type`/`bytes`/`sha256` metadata for magic-verified PNG/JPEG/GIF/WebP. It uses the shared bounded reader (`internal/mcp/local_image.go`, `server_fs_image.go`), which `studio.view_attachment` also uses. Images stay under the 10 MiB outer cap. Non-image binaries still return `errFSBinary`, and ws/do forwards image blocks. toolsot, golden, and return-shape baselines were regenerated.
- `f0ebb10d91` + `c6a8edb6e5` — RAM-only Lead Delegation Gate (`internal/mcp/lead_delegation_gate.go`), called in `callToolInternal` after preflight. The tracker is daemon-shared and wired through dashboard, proxy, and hosted CLI. It is bounded to 1024 sessions and 128 anchors. Arming and consuming happen under one epoch mutex, and cache misses for symlink resolution are resolved outside that mutex. Paths are checked lexically, then by symlink confinement. The one-time nudge fires once per `CompactionCount` window.
- `b52b2bda67` + `3238d11642` — Werk image transport (`internal/werk/tool_images.go`, `tool_calls.go`, `mcpclient.go`, `agent.go`). The OpenAI/ChatGPT and OpenRouter routes receive `function_call_output` content arrays (`input_text` + `input_image` data URL). Local/unknown routes get a text-metadata fallback. History persists only placeholders, and image payloads live in a RAM request overlay that is released on completion, failure, cancellation, or abort. Images in one pending request share a budget of 4 images / 12 MiB decoded. A provider image rejection, including a generic HTTP 413, triggers one text-only retry. OpenRouter `anthropic/*` caps encoded images at 5,000,000 bytes.
- `54d4eba9e7` — the provider image cap moved to `wsagent.ConnectionPolicy.ImageMaxBytes` (Claude and pi-rpc registrations: 3,932,160 raw bytes = 5 MiB base64). The retired `pi` bridge identity and the `CLAUDE.md` gate filename got exact `classExternal` harness-name allowlist entries.

Decisions:
- The gate key is `s.conversation` directly. It is already a reply ID, so `wsmailbox.ReplyID(s.conversation)` would derive it twice.
- The resident check is `AgentCompactionReader.CompactionCount` `ok` (resident-only, so there is no `loadClosedRecord` fallback).
- Gate eligibility (top-level, non-companion hosted lead) is a per-connection snapshot taken before `armed()`. A transient identity miss is not cached. Calls in a consumed window and calls from non-eligible sessions measured zero file operations.
- The `ai-docs` directory itself is allowlisted. The repo root and repo-wide scans are not. Stage 2 canonicalizes only the matched anchor.
- `ws/fs.read` image mode ignores pagination arguments. Claude, pi-rpc, and retired pi use the 3,932,160-byte cap; all other harnesses use 10 MiB.
- `CallUser` moved byte-for-byte from `cmd/ws-mcp/dashboard.go` to `dashboard_user_alert.go`, because `dashboard.go` was already over the 40,960-byte cap at base.
- All verification ran locally on the Home Mac, not `w5090`, per the lead's instruction.
- Lite review (code-review-lite + code-review-performance:medium) raised 0 Critical and 3 Important findings, all fixed in `c6a8edb6e5` and `3238d11642`: (1) a generic HTTP 413 skipped the Werk image fallback; (2) symlink resolution ran while the epoch mutex was held; (3) the pending-image overlay had no total budget.

Verification (WS_* stripped, local): `go build ./...` pass; `GOOS=windows GOARCH=amd64 go vet ./...` pass; `go vet` on the changed packages pass. Test suites:
- pass: `go test ./internal/werk/...`, `./internal/wsagent/...` (with `-skip TestDeadBindingCheckoutDeleteWhileReleasePublishesEndedRow`, a known pre-existing deadlock), `./internal/wsi18n/... ./internal/wsconfig/... ./internal/wsconfigservice/...`, and `TestTestwaitRatchet`.
- `go test ./internal/mcp/` fails only on the pre-existing TestListedToolSchemasFitByteCap, TestDevOnlyDiscovery, TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence, and TestRemoveOrphanPoolDirectory, each reproduced on the parent.
- `TMPDIR=/private/tmp go test ./cmd/ws-mcp/` fails only on environment issues: four rsync `-s` groups and TestPruneFailureHelperKeepsZeroExit.
- `go test ./internal/wsdashboard/...` has 9 frontend/asset failures. All 9 reproduce with the base locale tables restored (missing generated assets in this worktree, `.lk-m-pulse` CSS), so this branch did not cause them.
- Leaf-level `-race` runs passed for the gate (`LeadDelegation`), images (`FSRead`/`Image`), and Werk (`ToolImage|MCP|Responses|Durable`).


## Resolution (2026-12-10)

Phase 1 landed on impl/develop/crepe-stony-dove (e13df71d27..3238d11642): fs.native_tool_removal default on, ws/fs.read image parity with provider caps via ConnectionPolicy, RAM-only once-per-compaction-window Lead Delegation Gate, Werk image transport with bounded transient overlay; lite review fixed.
