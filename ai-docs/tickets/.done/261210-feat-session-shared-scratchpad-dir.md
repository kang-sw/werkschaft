---
title: 세션 공유 스크래치패드 디렉터리 및 read-only 자식 격리 쓰기 도입
related:
  261210-feat-ws-whiteboard-explore-subagent-tool: "its hosted read-only explorer keeps its narrowed surface without fs.write; the scratch carve-out never widens it; whichever lands second adds the explorer regression test; not a prerequisite"
  261115-feat-ws-permission-profile: "its child authority ceilings and lowering feed the per-call admitted authority that picks the scratch write boundary; not a prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b9edd600cb19e65c
sage-review-completeness-reviewed: b9edd600cb19e65c
completed: 2026-12-10
---

# Session-Shared Scratchpad Directory and Isolated Read-Only Child Writes

## Background

Multi-agent sessions currently lack a project-neutral, session-scoped workspace where a top-level lead and its descendant workers can exchange temporary files (scripts, images, traces, JSON dumps, intermediate artifacts) without polluting the git worktree or relying on host-specific manual conventions:

- `ws/path.generate` + `ws/path.write` (`agents-plugin-tool/internal/mcp/generated_path_write.go:44-83`) is designed for one-shot single `.md` review/report/prompt handoffs whose grants expire on daemon restart, not multi-file scratch exchange.
- Putting temporary files inside the git worktree risks accidental commits (and trips file-watcher/V3 noise).
- A harness's own scratch location, where one exists, is private to that harness and not a shared surface for Claude, Codex, AgY, or Werk child agents in the same session tree.
- Host temporary folders give the session tree no session-scoped layout or cleanup contract it can rely on.

We need a minimal, zero-new-tool session scratchpad rooted at `<cacheRoot>/scratch/<root-reply-id>/` that stays prompt-cache safe on normal turns, avoids hot-path filesystem I/O (protecting corporate Windows PCs with heavy security scanners such as AhnLab V3), enforces `read-only` child isolation across all harnesses, and auto-cleans inactive sessions via background 7-day LRU GC.

## Decisions

- **(3361)=a (confirmed):** Introduce a session-shared scratchpad directory under `<cacheRoot>/scratch/<root-reply-id>/` with zero new MCP tools: static 1-line path guidance in session instructions, automatic `ws/fs.*` access for the session tree, background 7-day LRU GC with fail-closed active-session protection, and once-per-compaction size warnings.
  - *Rejected:* `(3361)=b` extending `ws/path.generate` or relying on host-local temp conventions; `(3361)=c` deferring the feature.
- **(3362)=b (confirmed):** Lead and `workdir-write`/`full` workers may read and write anywhere inside `<cacheRoot>/scratch/<root-reply-id>/`. Hosted `read-only` children may read anywhere in `<cacheRoot>/scratch/<root-reply-id>/` and write **only** inside their own isolated subfolder `<cacheRoot>/scratch/<root-reply-id>/agents/<child-reply-id>/` via a daemon-side `ws/fs.write`/`ws/fs.edit` carve-out (keeping repository write refusal 100% intact across Claude, Codex, AgY, and Werk).
  - *Rejected:* `(3362)=a` read-only access to the entire scratchpad for `read-only` children; `(3362)=c` unrestricted read/write/delete across the entire session scratchpad for `read-only` children.
- **(3363)=a (confirmed):** Normal turns inject only the fixed 1-line scratchpad path and 7-day LRU rule (zero dynamic bytes, preserving prompt prefix cache). Only `<ws-restore cause="compaction">` appends an occupancy warning line, and only when the RAM-cached scratchpad size exceeds the threshold (`1 GiB`).
  - *Rejected:* `(3363)=b` always printing `currently n.n GB occupied` at session start and every compaction even below threshold.
- **(3397)=a (confirmed):** Keep existing `ws/path.generate` and `ws/path.write` completely independent: review/report/prompt use `proj/<worktreeKey>/{review,report,prompt}-paths/`, `plan` uses repository-local `ai-docs/.plans/YYYY-MM/`, and `clone` uses `proj/<projectKey>/shared/docs/` (14d generated-artifact / 30d shared-doc GC, 1-shot token protocol, `runtime.json` exact capability match; `agents-plugin-tool/internal/wsstate/generated_paths.go#L27-L55`, `agents-plugin-tool/internal/wsstate/generated_paths.go#L85-L118`, `agents-plugin-tool/internal/wsstate/paths.go#L197-L219`, `agents-plugin-tool/internal/wsstate/gc.go#L14-L28`, `agents-plugin-wsflow/runtime.json`). Do not relocate or deprecate `path.write`.
  - *Rejected:* `(3397)=b` relocating `review`/`report`/`prompt` into `<scratch>/`; `(3397)=c` T3 deprecation of `path.write` in `0.56`.
- **(3398) (auto-confirmed, announced):** Scratchpad GC treats a session as live exactly when the daemon's existing registry liveness rule holds for its registration (`regLive`: not ended and heartbeat within `LiveWindow`, or owned live by the daemon's runner). A scratchpad is protected while its root reply-id or any `agents/<child-reply-id>/` name is live; stopped-but-resumable and ended sessions follow the 7-day idle rule. Citation: `(3361)=a` confirms 7-day LRU cleanup, and the Goal 3 guidance tells agents files are auto-cleaned after 7 days idle.
  - *Rejected:* treating every retained registration (including stopped/ended ones, kept up to the 180-day `RegistryRetention`) as active, as `cache_gc.go`'s dead-worktree guard does - it would stretch scratch retention to registry retention and contradict the announced 7-day idle rule.
- **Non-secret ReplyID directory naming (security constraint):** Directory segments `<root-reply-id>` and `<child-reply-id>` MUST use deterministic, filename-safe `wsmailbox.ReplyID(key)` (`agents-plugin-tool/internal/wsmailbox/replyid.go:28-30`), NEVER raw secret `ws_session_key` values, so child instructions never expose the parent lead's secret session key.
- **Compatibility tier — T0 (transparent / additive):** Zero new MCP tools, zero removed tools, zero changes to `tools/list` schemas or `agents-plugin-wsflow/runtime.json`, and zero changes to `ws/path.generate`/`ws/path.write`. Sibling `<cacheRoot>/scratch/` is ignored by older binaries' `GCProjects` (which scans only `proj/`). Callers without a daemon file-write binding continue receiving no scratchpad and no write surface (the Rig Studio pack-root carve-out is unchanged).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

- **Required manuals:** Read before editing:
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Shipped-surface boundary:** All injected instruction text and compaction warning text ships to downstream projects and MUST be completely project-neutral (never reference host-local paths like `D:/Temp`, repo-specific names, or AhnLab V3).
- **Zero startup/hot-path disk I/O (`performance.md`):**
  - Never call `os.MkdirAll` for the scratchpad at session startup, child spawn, or compaction restore; rely on lazy parent-directory creation on first `ws/fs.write`/`ws/fs.edit` (`internal/wsfs/files.go:392-435`, `internal/wsfs/file_intent.go:230,268`).
  - Never run `filepath.WalkDir` or per-file `stat` on turn send, session start, or `<ws-restore>` rendering; compaction warnings MUST read strictly from the daemon's in-memory occupancy cache.
- **Prompt-cache invariance:** Normal turns and static `instructions.md` MUST contain zero dynamic byte counts (`injected_prompt_bytes_test.go`, `hosted_manual_parts_test.go`). Dynamic occupancy warnings appear ONLY in `<ws-restore cause="compaction">`.
- **Repository & daemon-state protection:**
  - `capability_grant.go:223-238` MUST continue refusing user/agent grants under `<cacheRoot>` and `<cacheRoot>/dashboard`; scratchpad access is wired directly by the daemon from the verified hosted session binding, never via `agent.grant`.
  - `wsfs.Files.writable` (`internal/wsfs/files.go:119-180`) MUST introduce a scratchpad exception to the current unconditional `AuthorityReadOnly` refusal (`agents-plugin-tool/internal/wsfs/files.go#L119-L125`), retaining refusal for every path outside the child's own `<scratch>/agents/<child-reply-id>/` (including repository files, `<scratch>/` root, sibling `<scratch>/agents/<other>/` folders, symlink escapes, and `..` traversal).
  - Callers without a daemon file-write binding (`s.conversation == ""` or `s.fileWrites == nil` in `fileWriteToolsForRole`, `agents-plugin-tool/internal/mcp/server_fs_write.go#L29-L47`) MUST continue having `fs.write`/`fs.edit` refused and hidden, and receive no scratchpad. The existing Rig Studio carve-out (`entry.companionRole == CompanionRoleRigStudio && s.fileWrites == nil`, writes confined to its pack root; `server_fs_write.go#L30-L31,L55-L74`) stays unchanged and gets no `ScratchWriteRoot`.
- **No new MCP tools:** Do not add `fs.delete`, `fs.mkdir`, or scratchpad-specific MCP tools. Manual cleanup uses existing `exec_shell` (for write-authorized agents); automatic cleanup uses background 7-day LRU GC.
- **Fail-closed GC:** Background scratchpad GC MUST protect every live session's scratchpad directory per `(3398)`; if the session registry cannot be read in full (the `registeredUncertain` pattern of `cache_gc.go:481-491`), skip every deletion (fail closed).

## Prior Art

- Root-lineage parent walk: `internal/mcp/hosted_key.go:71-89` (`hostedDescendant`), `internal/mcp/session_sublead.go:44-46,120-142` (`subleadMaxDepth = 16`, `subleadBoardFor`), `internal/mcp/session_auth.go:24-38` (`isTopLevelLead`).
- Deterministic filename-safe ReplyID: `internal/wsmailbox/replyid.go:28-30`.
- Daemon-level in-memory caches: `internal/mcp/generated_path_write.go:78-83`, `internal/mcp/session_record_cache.go:21-62`.
- Background cache GC & fail-closed active-session guard: `internal/wsdashboard/cache_gc.go:35-43,443-543`, `internal/wsstate/gc.go:14-45,94-119`, `internal/wsdashboard/registry.go:82-138,418-428`.
- Static instruction injection & compaction restore bundle: `internal/wsagent/runner_instructions.go:26-183`, `internal/mcp/workflow_manual.go:183-227`, `internal/wsagent/compaction_restore.go:13-66`.
- File-write authority & lazy parent creation: `internal/wsfs/files.go:119-189,392-435`, `internal/wsfs/file_intent.go:57-69,200-268`, `internal/mcp/server_fs_write.go:20-142`, `internal/mcp/permission_gate.go:37-63`, `internal/wsagent/builtin.go:68-140`, `internal/wsagent/fs_cutover.go:29-101`.

## Prior Decisions

- 783ca9f720 (2026-12-06, commit): "Admission holds the permission-slot read lock through actual file mutation so a lowering cannot be acknowledged early." — bearing: constrains
- 1bb5f66c2e (2026-12-06, commit): "Git metadata protection applies to lexical and canonical targets before full-authority bypass; existing credential and daemon guards remain." — bearing: constrains
- 03a98e0073 (2026-12-10, commit): "Read the prepared support key once under the existing RLock and place it in codeCatalogKey before stableCodeModeKey(ck)" — bearing: constrains
- 0054270fcc (2026-12-10, commit): "Reuse the existing in-stream recovery and idle restart state machine for workers so daemon replacement does not strand their MCP tools" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsstate/paths.go, internal/wsfs/files.go, internal/mcp/server_fs_write.go, internal/wsagent/runner_instructions.go, internal/wsdashboard/cache_gc.go |
| scope.surface | cross-module | wsstate helpers, wsfs authority, MCP discovery/admission, harness adapters, dashboard GC |
| scope.new_public_symbol | yes | ScratchRootDir, SessionScratchDir, ChildScratchDir, GCScratch proposed in Phase 1 |
| scope.new_type_contract | yes | ScratchWriteRoot string added to wsfs.Files; verified hosted binding must supply it |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/injected_prompt_bytes_test.go, child_safe_mcp_tools_test.go; agents-plugin-tool/internal/mcp/hosted_manual_parts_test.go, doc_tool_test.go |
| complexity.reuse_points | confirmed | Read Files.writable and lazy parent creation, runCacheGC registry guard, ReplyID and hostedDescendant |
| complexity.side_effect_risk | high | Adds recursive background deletion and changes write admission across four harnesses |
| risk.correctness | high | Concurrent occupancy updates, lineage resolution and GC active-session protection must agree |
| risk.fit | moderate | Cross-module scratch binding must respect existing grants, daemon protection and static prompt assembly |
| risk.test | high | Symlink containment, authority revocation, restart, compaction and concurrent GC require integration coverage |
| risk.security_or_contract | high | Read-only sessions gain scoped writes outside the worktree; secret keys must never enter shared paths |

## Phases

### Phase 1: Session-shared scratchpad path, isolated `read-only` writes, prompt guidance, and 7-day LRU GC

#### Goals

1. **Root-session scratchpad path helper (`internal/wsstate/paths.go`, `internal/mcp/session_auth.go` / lineage helper)**
   - Add `<cacheRoot>/scratch/` path helpers in `wsstate`:
     - `ScratchRootDir(cacheRoot)` -> `<cacheRoot>/scratch`
     - `SessionScratchDir(cacheRoot, rootReplyID)` -> `<cacheRoot>/scratch/<root-reply-id>`
     - `ChildScratchDir(cacheRoot, rootReplyID, childReplyID)` -> `<cacheRoot>/scratch/<root-reply-id>/agents/<child-reply-id>`
     - Validate `rootReplyID` and `childReplyID` as safe single path segments (reject empty, slashes, `..`, non-alphanumeric).
   - Add a depth-capped (`subleadMaxDepth = 16`), cycle-safe, RAM-memoized resolver that yields the root session's **reply ID** directly, never a root key: on the local chain it walks `sessionEntry.parent` and converts each hop with `wsmailbox.ReplyID` in memory; on daemon-runner lineage (`hostedDescendant` -> `lookupHostedDescendant`, `internal/mcp/hosted_key.go`) it follows the runner's `ParentReplyID` chain and never fetches a raw parent key. `childReplyID` is the session's own reply ID (`s.conversation` / `rec.ReplyID`). Unresolvable lineage (cap hit, cycle, missing hop) yields no scratchpad (write boundary empty), never a guessed root.
   - The write boundary is chosen **per call, not per binding** (see Goal 2): read-only -> `ChildScratchDir(cacheRoot, rootReplyID, childReplyID)`; `workdir-write`/`full` -> `SessionScratchDir(cacheRoot, rootReplyID)`; no daemon file-write binding -> none.

2. **Daemon-side `ws/fs.write` & `ws/fs.edit` scratchpad carve-out (`internal/wsfs/files.go`, `internal/mcp/server_fs_write.go`, `internal/mcp/permission_gate.go`, `internal/wsagent/builtin.go`, harness adapters)**
   - Add `ScratchWriteRoot string` to `wsfs.Files`, set inside `callFSWrite` **after** `admitFileWrite` from the admitted `call.Authority` (read-only -> child folder, workdir-write/full -> session folder), independent of `agent.grant` and `ExtraWriteRoots`. Because the boundary follows each call's admitted authority (`CurrentAuthority`/`PerCallAuthority`, permission lowering under the admission lock held through the mutation per 783ca9f720), a `workdir-write` child lowered to `read-only` writes only its own `agents/<child-reply-id>/` folder from its next call on. `fileWriteToolsForRole` visibility reads the same live authority.
   - Boundary containment, no re-resolution: build the boundary once from a canonicalized `cacheRoot` plus the validated segments appended lexically, compare it **as stored** the way `ExtraWriteRoots` already is (`files.go:165-172`, "compared as stored, never re-resolved"), and refuse the write when any existing component of the boundary below `cacheRoot` (`scratch/`, `<root-reply-id>/`, `agents/`, `<child-reply-id>/`) is a symlink, junction, or other reparse point. Targets inside the boundary still go through the existing mutation-target canonicalization, so links inside the folder that point outside it are refused.
   - Update `Files.writable` (`internal/wsfs/files.go:119-180`):
     - When `AuthorityReadOnly`: refuse all paths UNLESS `ScratchWriteRoot != ""` and the canonicalized target path lies strictly inside `ScratchWriteRoot` under the containment rule above.
     - When `AuthorityWorkdirWrite`: allow paths inside `Root`, `ExtraWriteRoots`, OR `ScratchWriteRoot`.
     - Keep `AuthorityFull` unchanged, and keep `fs_model_write_protection.go` daemon-state/credential guards enforced on every write path.
   - Update `fileWriteToolsForRole` (`server_fs_write.go:20-47`), `admitFileWrite` (`server_fs_write.go:122-142`), `readOnlyChildSafeRefusal` (`permission_gate.go:52-63`), and harness tool allowlists (`builtin.go`, `claude.go`, `codex.go`, `fs_cutover.go`, `agy.go`, `werk.go`) so hosted `read-only` children with a resolvable scratchpad can invoke `ws/fs.write` and `ws/fs.edit` (strictly confined to their own `<scratch>/agents/<child-reply-id>/` subfolder) without elevating their authority to `workdir-write` and without exposing `fs.write`/`fs.edit` to sessions without a daemon file-write binding.
   - **Narrower surfaces win:** the carve-out intersects with, and never widens, an explicit narrower tool surface: marker-filtered playbook children (e.g. the hosted `read-only` explorer of `261210-feat-ws-whiteboard-explore-subagent-tool`, whose constraints forbid `fs.write`), `WS_MCP_ALLOWED_TOOLS`, and ephemeral/web-research launches. A session whose surface excludes `fs.write`/`fs.edit` gets no scratch write admission and no writable-folder guidance line. Whichever of this ticket and the explorer ticket lands second adds the explorer-specific regression test.
   - Confirm `ws/fs.read`, `ws/fs.list`, `ws/fs.grep`, and `ws/fs.glob` continue reading `<cacheRoot>/scratch/<root-reply-id>/` cleanly for all agents in the session tree.
   - Do NOT alter `capability_grant.go:223-238` protection or `ws/path.generate`/`ws/path.write`.

3. **Prompt-cache-safe 1-line guidance & once-per-compaction occupancy warning (`internal/wsagent/runner_instructions.go`, `internal/mcp/workflow_manual.go`, `internal/mcp/hosted_render.go`, `internal/wsagent/compaction_restore.go`)**
   - Emit the scratchpad guidance line only when the session's effective tool surface includes `ws/fs.write`/`ws/fs.edit` (e.g. not for an AgY hosted lead whose authority resolver yields no daemon write level, not for a Codex launch whose authority does not pre-approve `fs.write`, not for narrowed surfaces per Goal 2), and only when the root reply ID resolves.
   - In `composeLeadInstructionsWithBytes` (`runner_instructions.go:133-183`), emit one concise, static, project-neutral line naming the session scratchpad path (`<cacheRoot>/scratch/<root-reply-id>/`) for temporary files/handoffs (lazy creation on first write, auto-cleaned after 7 days idle).
   - In `composeInstructionsWithBytes` (`runner_instructions.go:26-131`), emit one concise, static, project-neutral line:
     - For `workdir-write`/`full` children: shared session scratchpad `<cacheRoot>/scratch/<root-reply-id>/` (read/write, 7d idle cleanup).
     - For `read-only` children: shared session scratchpad `<cacheRoot>/scratch/<root-reply-id>/` (read-only) and own writable subfolder `<cacheRoot>/scratch/<root-reply-id>/agents/<child-reply-id>/` via `ws/fs.write`/`ws/fs.edit`.
   - Zero dynamic byte counts in `instructions.md`, `LeadManualParts.Static`, or normal turns.
   - In `renderHostedRestoreBundleWithMail` (`agents-plugin-tool/internal/mcp/workflow_manual.go#L196-L227`, `cause == "compaction"` branch; `MailProjection.Project` runs later in `agents-plugin-tool/internal/wsagent/compaction_restore.go#L65-L66`), read the cached byte count for `<root-reply-id>` from the in-memory occupancy cache (zero disk I/O). If and only if `cachedBytes > 1 GiB` (`1 << 30`), include one concise warning line naming the scratchpad path and approximate current usage in GiB.

4. **Background 7-day LRU GC & RAM occupancy cache (`internal/wsstate/gc_scratch.go`, `internal/wsdashboard/cache_gc.go`, `internal/mcp/server_fs_write.go`)**
   - Add a process-level mutex-guarded in-memory scratchpad occupancy tracker (e.g., `map[rootReplyID]int64`) in `internal/wsstate` (beside `GCScratch`), since `internal/mcp` (`callFSWrite`, compaction restore render) and `internal/wsdashboard` (`runCacheGC`) both use it and `wsdashboard` cannot import `mcp`. It is updated in two zero-hot-scan ways:
     - Refreshed with exact byte totals per surviving `<root-reply-id>` during each background GC sweep.
     - Updated by exact net written-byte delta on `ws/fs.write`/`ws/fs.edit` calls targeting `<scratch>/<root-reply-id>/` inside `callFSWrite` (clamped at `>= 0`, no directory walks).
   - Add `wsstate.GCScratch` invoked from `runCacheGC` (`internal/wsdashboard/cache_gc.go:443-522`, existing 6-hour timer + 45s start delay + `Stop` channel):
     - Inspects `<cacheRoot>/scratch/<root-reply-id>/` directories. The size walk, mtime scan, and recursive removal never descend a symlink, junction, or other reparse point: a link is measured and removed as the link itself, and its target is never touched.
     - Determines the live reply-id set per `(3398)`: `readRegistrations(d.dir, ...)` (`registry.go:418`), keeping each `Registration.ReplyID` for which the daemon's existing `regLive(reg, now)` (`agents-plugin-tool/internal/wsdashboard/index.go#L1124-L1130`; `Registration.Live`, `registry.go#L243-L255`) holds. If the registry cannot be read in full, **fail closed** (perform zero deletions).
     - Never deletes a scratchpad directory, regardless of age, whose `<root-reply-id>` or any `agents/<child-reply-id>/` subdirectory name is in the live set.
     - Stopped-but-resumable or ended sessions are not live: their scratchpads follow the 7-day idle rule below.
     - For inactive sessions whose latest mtime (directory + contained entries) is older than `7d` (respecting a `24h` grace window), recursively removes the scratchpad directory and clears its RAM cache entry.
     - Updates the RAM occupancy cache for every surviving `<root-reply-id>` directory.

#### Verification

- **Unit & integration tests (run on `w5090` via `ws/exec.locked` — never local `go test`):**
  - Root-session lineage resolution: top-level lead, direct child, nested sublead/grandchild (depth <= 16), cycle guard, non-secret `ReplyID` naming (assert raw session key never appears in scratch path or child instructions).
  - Lazy creation: starting a lead or spawning a child creates **zero** directories under `<cacheRoot>/scratch/` until the first `ws/fs.write`.
  - `read-only` child isolation (`(3362)=b`):
    - Hosted `read-only` child CAN `ws/fs.write` and `ws/fs.edit` inside `<scratch>/agents/<child-reply-id>/` and CAN `ws/fs.read`/`fs.list`/`fs.grep` `<scratch>/` and sibling folders.
    - Hosted `read-only` child is REFUSED on `ws/fs.write`/`ws/fs.edit` to: (a) repository worktree files, (b) `<scratch>/` root, (c) sibling `<scratch>/agents/<other-child-reply-id>/`, (d) `..` traversal escaping `<child-reply-id>/`, and (e) symlink inside `<child-reply-id>/` pointing outside it (to repo or sibling).
    - Boundary links: when `<scratch>/<root-reply-id>` or `<scratch>/<root-reply-id>/agents/<child-reply-id>` is itself a symlink/junction to the repository (planted by a write-capable sibling before the read-only child's first write), the read-only child's write is REFUSED and nothing lands in the repository.
    - Authority lowering: a `workdir-write` child lowered to `read-only` mid-session can write only inside its own `agents/<child-reply-id>/` from the next call on, and is refused at the `<scratch>/<root-reply-id>/` level.
    - Narrowed surfaces: a hosted `read-only` session whose surface excludes `fs.write`/`fs.edit` (marker filter or `WS_MCP_ALLOWED_TOOLS`) still has them hidden and refused, and receives no writable-folder guidance line.
    - Hosted `workdir-write` child CAN write anywhere inside `<scratch>/` and its worktree, and is still refused outside both (and still refused inside `<cacheRoot>/dashboard` / `proj/`).
    - Unhosted/standalone `read-only` callers still have `fs.write`/`fs.edit` hidden and refused (`doc_tool_test.go`, `child_safe_mcp_tools_test.go` updated and passing).
  - Prompt-cache & compaction warning (`(3363)=a`):
    - Existing `injected_prompt_bytes_test.go` and `hosted_manual_parts_test.go` remain green; static instructions do not change when scratchpad byte occupancy changes.
    - `<ws-restore cause="compaction">` emits **no** scratchpad warning when cached occupancy is `0` or `<= 1 GiB`, and emits the warning line when cached occupancy `> 1 GiB` (verified with zero filesystem calls when the directory is absent/untouched).
    - Non-compaction restores do not emit the compaction warning.
  - Background 7d LRU GC:
    - Inactive scratchpad older than 7 days is removed and cleared from RAM cache.
    - Inactive scratchpad newer than 7 days (or within 24h grace) is retained and its exact byte total populates the RAM cache.
    - Live session scratchpad older than 7 days is **retained** (never deleted), including one whose root registration is not live but an `agents/<child-reply-id>/` registration is (`(3398)`).
    - Stopped-but-resumable or ended session scratchpad older than 7 days (past grace) is removed (`(3398)`).
    - Unreadable registry triggers **fail-closed** behavior (zero deletions).
    - A removed scratchpad containing a symlink/junction to an outside directory leaves that outside directory and its contents intact, and the size walk does not count the link target.
    - Incremental RAM delta from `callFSWrite` advances cached occupancy past `1 GiB` without running GC.
  - Regression: existing `ws/path.generate` / `ws/path.write` / `GCProjects` / `capability_grant` / `tools_golden` tests pass unchanged (`(3397)=a`).
  - Final gate on `w5090` (`lane: "parallel"`): Linux + Windows `go vet ./...` for touched packages and `go test -race -timeout 30m` across touched packages (`./internal/wsstate`, `./internal/wsfs`, `./internal/mcp`, `./internal/wsagent`, `./internal/wsdashboard`).

### Result (0fbe82d08) - 2026-12-10

Landed on `impl/develop/user-finch-cling`, `56804d5c7..0fbe82d08`:

- **Spine (`9bee0085a`):**
  - `internal/wsstate/scratch.go` holds the scratch constants, the `ValidScratchSegment` check, the path helpers (`ScratchRootDir` / `SessionScratchDir` / `ChildScratchDir`) and a process-global RAM occupancy tracker.
  - `wsfs.FileWriteSession.Scratch` (`ScratchBinding{NoReadOnlyWrites, CacheRoot, RootReplyID, ReplyID}`) provides `WriteRoot(level)`: read-only maps to the child dir, and `workdir-write` or `full` maps to the session dir.
- **wsfs carve-out (`d8a01037e`):**
  - `Files.writable` admits a read-only call only strictly inside a validated scratch write root, after `checkScratchBoundary`. That check refuses symlinks, junctions and reparse points on every existing boundary component below `cacheRoot`.
  - `workdir-write` also admits its scratch root.
  - Write and Edit report byte deltas to the RAM occupancy tracker.
- **GC (`1c7579cb4`):**
  - `wsstate.GCScratch` is called from `wsdashboard.runCacheGC`, which reads the registry once per pass and shares the result.
  - Deletion uses a 7-day idle TTL and a 24h grace period. Liveness is `regLive` plus the `OwnedLive` superset, so a live `agents/<child>` keeps its root.
  - An uncertain registry read deletes nothing (fail-closed).
  - Size walks do not follow links.
- **mcp gating (`639bdbe1b`):** `scratchWritesAdmitted()` lists and admits `fs.write`/`fs.edit` only for hosted callers that satisfy all of these:
  - They have a daemon file-write binding.
  - Their per-call authority is read-only.
  - Their binding has a non-empty read-only write root.

  `WS_MCP_ALLOWED_TOOLS` and the marker filters still apply. Unhosted callers and Rig Studio are unchanged and get no scratch root.
- **wsagent (`ea148e38b`):**
  - The runner resolves the root lineage from in-memory records: depth 16, cycle guard, memoized, and reply IDs only. A `ParentLead` hop with no record is the root. A `ParentConversation` hop with no record gets no scratch.
  - All three MCP binding paths install the scratch binding.
  - The Claude and Codex composers get one static guidance line with no byte counts.
  - Codex read-only workers get `fs.write`/`fs.edit` preapproval.
  - The `>1 GiB` warning is read from RAM only, and only inside `<ws-restore cause="compaction">` (`compaction_restore.go` `renderPendingNote`).
- **Review repairs (`d9ee9cdd1`, `f8eefe5ee`):**
  - Non-`full` writes always publish a replacement inode, so a hard link cannot carry a scratch write into the repo.
  - GC refuses to delete through a linked or non-directory `scratch/` root, and rechecks before each removal.
  - Codex read-only leads (`Lifecycle.ReadOnlyLeadWriteApproval`) get `NoReadOnlyWrites`, so they have no scratch writes and no guidance line.
  - An absent scratch area clears the cached occupancy.
- **Test expectations (`0fbe82d08`):** the cmd/ws-mcp external lead and worker tests now assert that read-only sessions list `fs.write`/`fs.edit` confined to their own child dir. Worktree writes and session-dir sibling writes stay refused.

Verification (w5090, `go test` never run locally):

- At `f8eefe5ee`, full `-race` gate over wsstate, wsfs, mcp, wsagent, werk, wsdashboard and cmd/ws-mcp:
  - Linux and Windows `go vet` returned 0.
  - wsstate, wsfs and werk passed.
  - The cmd/ws-mcp external lead and worker failures were expectations made stale by this change; `0fbe82d08` fixed them. The focused rerun `-race -run '^(TestExternalLeadFS|TestExternalWorker)' ./cmd/ws-mcp` passed, and gofmt and Linux/Windows vet were clean.
- These failures were classified as unrelated to this change:
  - The exec.locked schema baselines (`TestDocReturnShapePreservesExistingSurfaces`, `TestDevOnlyDiscovery`: exec_locked is 1665 B against a 1450 B budget) and the playbook site inventory (`TestSpawnIdiomSitesListIsComplete`). This range touches neither.
  - `TestRsyncBridgeSpike` (w5090 rsync is missing `libpopt`) and `TestSmokeCommandRunsExecutableChecksInOneProcess` (`AGENTS.md` is not in `sync_dirs`).
  - `TestCodexModelProbeHandshakeAndWireContract`, `TestBootstrapStaleAlarmOff` (a data race between a test write and `reloadAgentGlobalConfig`; both files untouched), `TestDaemonCloseUnregistersNotifySuppressionAndClosesWatchers`, `TestTransientReadRegistrationRetainedButMismatchRemoved` and `TestCompanionBrainPersonaDriftPropagatesWithoutHandoff`. Each passed `-race -count=3` in isolation at HEAD, so these were load flakes.
- Per-leaf runs:
  - wsfs and wsstate: 208 pass.
  - wsagent and werk at `ea148e38b`: 5226 pass, 0 fail.
  - After the repair:
    - wsfs: 85 pass.
    - wsstate: 144 pass.
    - Selected wsagent tests: 693 pass.
    - Selected mcp tests: 321 pass.
  - 0 warnings were introduced by this change.
- Reviews (lite):
  - Performance review: clean.
  - Correctness review: 3 Important findings (the hard-link in-place write, the GC scratch-root link, and the binding for read-only Codex leads), all fixed in `d9ee9cdd1` and `f8eefe5ee`.
  - Per the lite policy, there was no re-review.
- Windows junction behavior was checked only by vet, since the runtime tests run on Linux.

Decisions:

- The compaction warning lives in the wsagent restore renderer, which owns the binding, rather than in the mcp restore bundle.
- A lowered, non-live durable binding fails closed: `AuthorityForCall` returns empty.
- WebResearchOnly, ephemeral and dashboard-runner synthetic bindings get no scratch.
- A regression specific to the explorer ticket (`261210-feat-ws-whiteboard-explore-subagent-tool`) is deferred to whichever ticket lands second.
