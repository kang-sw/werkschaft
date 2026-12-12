---
title: "기존 Claude 채팅에서 이어받기: 픽커 모달·ephemeral 압축 핸드오프·읽기 전용 스냅샷"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a1bd527648758d16
sage-review-completeness-reviewed: a1bd527648758d16
completed: 2026-12-13
---

# Native Claude Code Session Import (Ephemeral Compaction Handoff & Read-Only Snapshot)

## Background

Users adopting Werkschaft alongside existing native Claude Code CLI workflows frequently have active, long-running conversations stored in native Claude Code JSONL transcripts (`~/.claude/projects/<mangled-workspace>/<session-id>.jsonl`). Today there is no way in the Werkschaft dashboard to bring that context into a fresh hosted lead session without manually copying summaries or losing cross-harness flexibility.

This feature adds a native Claude session import flow directly inside the dashboard **New Session** modal: users pick a workspace-matched native Claude transcript (with search, pagination, bounded tail-64 KiB preview, and manual path/session-ID fallback), let Werkschaft preprocess and summarize it through the ephemeral pool into a structured handoff, and launch a fresh hosted lead session on **any** selected harness (`claude`, `codex`, `agy`, `pi-rpc`, or `werk`) seeded with the handoff summary plus a nudge pointing to a session-private `0600` read-only snapshot of the raw transcript.

## Decisions

### User-Confirmed Decisions

- **Ephemeral compaction handoff + read-only raw snapshot nudge (`(2711)=a`):** Do not shell out to native `claude --resume` or `claude --fork-session`. Instead:
  1. Preprocess the selected native Claude JSONL transcript in Go into a bounded lightweight digest (stripping base64 images, binary payloads, thinking signatures, and oversized tool results).
  2. Run a structured summarization call through Werkschaft's ephemeral pool to produce a compact handoff summary.
  3. Copy the raw source JSONL to a session-private `0600` read-only snapshot file and start a fresh hosted lead session on the user's selected harness, model, effort, permission mode, isolation, and toggle choices from the New Session modal.
  4. Inject the handoff summary into the new session along with a prompt nudge referencing the read-only raw snapshot path for exact original wording if needed.
  - **Rejected:** Native `claude --resume` / `--fork-session` — locks the target session exclusively to the Claude harness, conflicts with Werkschaft's `--append-system-prompt-file` and hosted MCP session binding, and drags raw uncompacted transcript bloat into the new session.
- **Entry point & A-variant split preview picker (`(2714)=a`, `(2715)=c`, `(2716)=a`):** Place an `기존 Claude 채팅에서 이어받기` / `Import from Claude chat` button at the bottom-right of the New Session modal's footer/advanced area (opposite the `▸ 고급: 네이티브 권한 모드` disclosure). Clicking it opens a paginated picker modal with search, workspace-matched Claude transcript discovery, **A-variant split right-pane tail-64 KiB preview**, manual file path / session ID fallback, and a 4-step progress & handoff preview view.
  - **Rejected:** B-variant list-only picker without preview — harder to distinguish similarly titled prompts in the same workspace, while tail-64 KiB suffix seeking is cheap and strictly bounded.
  - **Rejected:** Top-level sidebar/rail button — duplicates New Session configuration because import inherits the modal's chosen workspace, harness, model, effort, permissions, isolation, and switches.
- **Approved visual reference (`(2715)=c`, `(2716)=a`):** Tracked interactive HTML mockup at `ai-docs/assets/mockups/261211/claude-native-session-import/index.html` (landed on `develop @ a5f0b3c537`). The mockup is a lightweight interaction prototype that omits the existing permission capsules and isolation switch in the New Session footer; production preserves the real `dashboard-new-session.{js,css}` footer controls and adds only the bottom-right import trigger button and picker modal.

### Technical Decisions (Auto-Confirmed)

- **Compatibility tier — `T0 transparent`:**
  - All new HTTP routes (`/api/claude-import/*`), frontend assets, i18n keys, and per-session files (`<sessionDir>/imported-claude-transcript.NNN.jsonl`, `<sessionDir>/import-handoff.json`) are strictly additive.
  - Existing lead-creation endpoints `/agents/leads` and `/agents/leads/permission` (`agents-plugin-tool/internal/wsagent/http.go:264-291`) and `LeadOptions.CompanionSystemPrompt` internal-only enforcement (`agents-plugin-tool/internal/wsagent/runner_create.go:59-99`) remain unchanged; no MCP tool signature, `/mcp` hello handshake, shared SQLite/JSON store format, tracker event, or config/rsrc manifest schema is changed or broken.
  - An older daemon binary opening a workspace or session directory containing `imported-claude-transcript.NNN.jsonl` parts or `import-handoff.json` ignores the unknown files without deleting or rewriting them individually, and reopening with the newer binary retains them intact. Whole-directory retention pruning (`registry.go#L547-L590`) removes them together with the session directory in every version, which is the intended lifecycle, not a compatibility break. Phase 1 verifies this with a test asserting no existing session-directory code path rewrites or deletes unknown individual files.
- **Dedicated ephemeral summarization seam:** Implement import summarization as a dedicated operation over `wsagent.EphemeralPool.Execute` (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go:91-119,475-480`) using structured `ResponseSchema` validation, two-phase timeouts (`30s` response start, `180s` inference), cancellation on client cancel or daemon shutdown, and RAM ephemeral call log attribution (`EphemeralAttribution.Role: "claude-import"`; `agents-plugin-tool/internal/wsagent/ephemeral_log.go#L22-L27` has Role/Tier/Session, no Source field). Resolve the summarizer harness/model over the same tier graph (`CompactionSummaryRole`) the compaction path uses, falling back to the user's selected target harness/model when no compaction tier is configured.
  - **Standalone resolver + dedicated typed bridge method `(2728)`:** The existing resolution (`agents-plugin-tool/internal/wsagent/pooled_compaction.go:45-90`) is the unexported `(*conv).loadCompactionSummary`, bound to a live conversation. Extract or add a standalone resolver over `CompactionSummaryRole` callable without a conversation, and add a dedicated typed daemon-bridge method that forwards `ResponseSchema` and both timeouts to `EphemeralPool.Execute` (`companionPoolAdapter` / `CompanionEphemeralRequest` drop them: `cmd/ws-mcp/dashboard.go:708-732`, `companion_director.go:56-73`). Dedicated method over extending the companion adapter - keeps the companion request type unchanged.
  - **Rejected:** Calling `pooled_compaction.go`'s external rotation coordinator directly — couples import to live actor rotation state and `finishExternalSessionRotation`.
  - **Rejected:** Reusing `companionPoolAdapter.Execute` as-is (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:708-732`) without schema/two-phase timeout forwarding — loses pool-level `ResponseSchema` validation and response-start timeout protection; a dedicated typed bridge method is chosen per `(2728)`.
- **5-harness handoff delivery & idle session open:** Persist the structured handoff in `<sessionDir>/import-handoff.json` (`0600`) and deliver it through the shared 5-harness composed lead-instruction seam (`ComposedLeadInstructions`, enabled by all of `claude`, `codex`, `agy`, `pi-rpc`, and `werk`; see `(2725)`). Open the created session ready/idle so the user reviews the handoff summary and sends their next instruction without triggering an unprompted LLM greeting turn, matching the lazy process-start lifecycle documented at `agents-plugin-tool/internal/wsagent/runner_create.go#L105-L121`. Preserve the carried handoff summary across subsequent compactions.
  - **Delivery seam `(2725)`:** Render `import-handoff.json` into the session's composed lead instructions at process start; composed lead instructions are the only content that survives compaction (`runner_instructions.go:147-156`; first-turn `compactNote` restore is rebuilt from `RestoreBundle` and carries no extra files, `compaction.go:127-193`, `compaction_restore.go:14-55`). All five harnesses deliver composed instructions (claude `claude.go:211-215`, codex `codex.go:297-323`, agy `acp_process.go:142-180`, pi-rpc `pirpc_process.go:69-111`, werk `werk_loop.go:195-264`). The snapshot read nudge (harness-specific per `(2724)`) is part of the same rendered block. Composed lead instructions over first-turn restore - the restore marker is lost on the next compaction.
    - **Rejected:** First-turn restore (`compactNote`) as the handoff carrier.
  - **Persist before publish `(2726)`:** The job stages snapshot parts and `import-handoff.json` under `<daemonDir>/claude-import-staging/<job_id>/` (same volume, `0700` dir, `0600` files) during `create_session`, then passes the staged directory to `CreateLead` through a new internal-only `LeadOptions` field (not decodable from public `/agents/leads`, same boundary as `CompanionSystemPrompt`). `CreateLead` renames the staged files into the session directory as its last step before publication (after label selection and permission-selection writes, `runner_create.go:476-544`), before the session is published to the registry/dashboard or can accept a send; if the move or any later step fails, `CreateLead` removes `<sessionDir>` and fails, and no session is registered. `ImportHandoff.SnapshotPaths` stores part file names relative to the session directory (the reply ID does not exist while staging); instruction rendering and the job response resolve them against `SessionDir(daemonDir, replyID)`. Stale staging directories are removed on daemon start and on job eviction. Staging + internal option over create-then-rollback - no existing helper removes a created session directory (`CloseConversation` keeps it, `runner_operations.go:641-650`; `RemoveAll` is private in `agent_delivery.go:777-803`), and the session would otherwise be visible before its handoff exists.
    - **Rejected:** Create the session first and roll back with a new close + forget + remove helper.
  - **Rejected:** Adding an arbitrary client-supplied `system_prompt` field to public `/agents/leads` — weakens the internal-only boundary on `LeadOptions.CompanionSystemPrompt`.
  - **Rejected:** Auto-sending a kickoff user turn on session open — wastes a full lead turn before the user states their next goal.
- **Snapshot storage & session-private read boundary:** Store the raw source transcript copy as Type 5 plain files at `<sessionDir>/imported-claude-transcript.NNN.jsonl` (`NNN` = `001`, `002`, ...; `0600`, atomic temp-file write + rename per part, `256 MiB` hard source size cap, removed when the containing session directory is pruned (`agents-plugin-tool/internal/wsdashboard/registry.go#L547-L590`; active hosted and retained Pi history directories are exempt)). Expose read-only MCP access with an explicit **session-ownership guard** in `agents-plugin-tool/internal/mcp/server_fs.go`: a session may read its own `<sessionDir>/imported-claude-transcript.*.jsonl` parts (and never another session's snapshot), while preserving the existing MCP `ProviderCredentialProtection` (`server_fs_read.go:26-45`; dashboard `fs_denied.go` is a separate policy not applied on this surface).
  - **Harness-specific read nudge & guard scope `(2724)`:** Direct `ws/fs.read` is admitted only for harnesses with `ExecReadTools` (codex, pi-rpc, werk) or with native reads removed (Claude under FSCutover) (`server_exec_cutover.go:112-135`, `server_dispatch.go:188-196`); agy reaches it only as `ws.fs.read` inside `ws/do` (code mode), and Claude without FSCutover keeps native `Read` (`claude.go:293-317`). The rendered nudge names the read route the target harness actually has (direct `ws/fs.read`, `ws/do` inner `ws.fs.read`, or native read with bounded offset/limit). The ownership guard protects the MCP read surface only; it is defense in depth, not an isolation boundary against native file reads - consistent with the source transcript under `~/.claude/projects` already being readable by absolute path. Harness-specific nudge over one uniform `ws/fs.read` nudge - the uniform form fails on agy. On every route the nudge instructs bounded line ranges/offsets rather than dumping the entire file; for MCP routes it respects `server_fs.go`'s `64 MiB` scan cap / `262,144 B` JSON chunk limit; text reads cannot reach lines beyond the first 64 MiB (`agents-plugin-tool/internal/mcp/server_fs_read.go#L49-L99`); JSON reads still scan/hash the whole file and reject files over 64 MiB regardless of offset (`agents-plugin-tool/internal/mcp/server_fs.go#L315-L356`).
  - **Line-boundary snapshot parts `(2717)`:** Split the raw copy at JSONL line boundaries into ordered parts of at most `48 MiB` each (a single line larger than `48 MiB` occupies its own part), so every part stays inside `fs.read`'s `64 MiB` scan cap. Concatenating parts in order reproduces the source byte-for-byte. A pathological single line over `64 MiB` remains only partially reachable via text-mode `fs.read`; the nudge states this and the job records it in `caveats`. Chunked parts over lowering the cap to `64 MiB` - keeps the confirmed raw-copy decision and the `256 MiB` source cap without rejecting 64-256 MiB transcripts; chunked parts over extending `fs.read` to offset-seek large files - avoids changing a shipped MCP tool's whole-file scan/sha256 semantics.
    - **Rejected:** Lowering the snapshot cap to `64 MiB`; extending `fs.read` large-file seeking.
  - **Ownership lookup `(2718)`:** The `server_fs.go` guard derives the caller's hosted reply ID from its bound session key via the existing `s.mailboxReplyID(key)` / `wsmailbox.ReplyID(key)` (`agents-plugin-tool/internal/mcp/agent_tools.go:84`, `agent_keys.go:157-167`) and permits reads of `<daemonDir>/sessions/<replyID>/imported-claude-transcript.*.jsonl` and `import-handoff.json` only when that reply ID equals the path's session directory name (`wsdashboard.SessionDir`). Any other caller, including the owner's spawned children, is refused. Existing key-to-reply-ID derivation over adding a reply ID field to `sessionEntry` - reuses the trusted mapping already used by mailbox and agent tools without changing session binding state.
    - **Rejected:** Adding a hosted reply ID field to `sessionEntry`.
  - **Rejected:** Broadening `agent.grant` to daemon/cache directories — `agents-plugin-tool/internal/wsagent/capability_grant.go:223-237` forbids cache grants; lead targets are excluded separately at `agents-plugin-tool/internal/wsagent/capability_grant.go:115`.
- **Claude workspace discovery & mangling:** Resolve native Claude project roots from `$HOME/.claude/projects` plus inherited process `CLAUDE_CONFIG_DIR/projects` (canonicalized and deduplicated; exclude Werkschaft-managed account slot config directories from automatic discovery). Match the selected workspace by mangling both its raw path and `filepath.EvalSymlinks` path (`[^a-zA-Z0-9-]` → `-`) and, when multiple candidate project folders match or symlink casing differs, verifying against the JSONL `cwd` field extracted during bounded head reads. Support manual file path and manual session ID fallback under strict validation.
- **Frontend module boundary (`frontend-typescript.md`):** Keep modifications to classic `dashboard-new-session.{js,css}` minimal (the bottom-right trigger button in `.ns-foot` / `.ns-adv` and the modal launch hook) so `new-session.test.js` and `new-session-fixture.cjs` stay clean; author all new picker modal state, API client, pagination, preview rendering, and 4-step progress UI in TypeScript under `agents-plugin-tool/frontend/` compiled into `agents-plugin-tool/internal/wsdashboard/assets/generated/`.

Verified integration facts (2026-12-11):

- Session files live under `wsdashboard.SessionDir(daemonDir, replyID)`, which joins `daemonDir/sessions/replyID` (`agents-plugin-tool/internal/wsdashboard/registry.go#L268-L272`). Whole-directory retention uses `os.RemoveAll`, subject to hosted/Pi exemptions (`registry.go#L547-L590`).
- `callFS` already resolves a bound session entry (`agents-plugin-tool/internal/mcp/server_fs.go#L71-L85`), but `sessionEntry` contains only root, scope, parent and companionRole, no hosted reply ID (`agents-plugin-tool/internal/mcp/session_auth.go#L24-L29`). The import ownership lookup is settled by `(2718)` (reply ID derived from the session key). Existing MCP reads apply provider-credential protection; dashboard `fs_denied.go` is a separate broader deny policy, not an existing universal MCP snapshot guard.
- All five backend declarations enable ComposedLeadInstructions: `agents-plugin-tool/internal/wsagent/claude.go:49`, `codex.go:58`, `agy.go:99`, `pirpc.go:120`, `werk.go:84`. Import handoff delivery itself is new work, not already implemented by this seam.
- New Session constructs `.ns-foot` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js:197` and `.ns-adv` at line 263. Generated classic bundle loading uses the allowlist in `agents-plugin-tool/internal/wsdashboard/pages.go#L694-L712`; the new bundle also needs build registration. Existing test paths are `agents-plugin-tool/internal/wsdashboard/new-session.test.js`, `new-session-fixture.cjs`, `new_session_modal_browser_test.go` (browser build tag), and `testdata/new-session-modal.browser.cjs`.
- `agents-plugin-tool/frontend/package.json` defines verify as TypeScript checking plus node tests; building assets is the separate build script. Translation key coverage is checked in `agents-plugin-tool/internal/wsi18n/keys_test.go`; both `tables/en.json` and `tables/ko.json` exist.
- Bounded search for claude-import and import-handoff under `agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/wsdashboard/`, and `agents-plugin-tool/frontend/` finds no import implementation. Endpoint and schema sketches below are planned contracts.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Performance & file-access rules (`ai-docs/manuals/performance.md`):**
  - **Storage classification:** `imported-claude-transcript.NNN.jsonl` parts and `import-handoff.json` are Type 5 plain files (immutable once written atomically; whole-file cleanup with session retention; zero delta mutation on idle reads).
  - **Zero full-file hydration on list:** Listing reads directory entries (`os.ReadDir`), filters regular `.jsonl` files (skipping symlinks and `agent-*.jsonl` subagent files by default), sorts by `ModTime` descending, paginates, and reads only a bounded **16 KiB head** for the current page's items (or search-filtered candidates up to a bounded scan cap), cached in a bounded LRU (`max_entries: 512`, `max_bytes: 2 MiB`, idle eviction, keyed by `(canonical_path, size, mtime_ns)`).
  - **Bounded suffix seek on preview:** Preview opens the file once and performs `Seek(max(0, size - 65536), io.SeekStart)`, discarding the first partial line when `offset > 0`, parsing only valid trailing JSONL turns while stripping base64/binary blobs. Zero whole-file reads during list or preview.
  - **Streaming in-process preprocessing:** Preprocessing runs in-process in Go using a streaming line reader (`bufio.Reader`, no subprocess spawn, no whole-file `io.ReadAll`), enforcing a per-line read safety cap (skipping/truncating multi-MB base64 lines without OOM) and packing a bounded UTF-8 digest (`192 KiB` hard budget, preserving earliest user goal + latest turns while compressing middle turns when oversized).
  - **Measurement requirement:** Record file-operation counts per action (list, preview, import), cold-directory latency (500 transcripts + 50 MiB JSONL fixture), peak/steady memory, and LRU eviction behavior in the Phase 1 Result.
- **Security rules:**
  - Route gates `(2723)`: `GET /api/claude-import/sessions`, `/preview`, and `/jobs/{id}` enforce `localViewer(r)` (matching `agents-plugin-tool/internal/wsdashboard/ephemeral_calls.go:112-143`). `POST /api/claude-import/jobs` and `DELETE /api/claude-import/jobs/{id}` enforce `wsdashboard.TrustedWrite` (`access.go:318-327`: `localViewer` 404 + same-origin 403) plus the JSON-body POST rule, exactly as `/agents/leads` and `/agents/leads/permission` do; user permission authority (`user=true` in `authorizePermission`, `permission.go:42-52`) is passed to `CreateLead` only after `TrustedWrite` passes. TrustedWrite over localViewer-only for writes - the POST spawns a hosted lead, possibly with `full` permission, and must not have a weaker gate than `/agents/leads`.
  - Manual session ID input MUST match `^[A-Za-z0-9_-]{8,128}$` and resolve strictly beneath `<nativeClaudeProjectsDir>/*/<id>.jsonl` with canonical `EvalSymlinks` containment and regular-file checks.
  - Manual file path input MUST resolve to an existing regular `.jsonl` file, pass `EvalSymlinks` check against both `wsdashboard/fs_denied.go` (blocking `CLAUDE_CONFIG_DIR/.credentials.json`, `.ssh`, `.aws`, daemon secrets, etc.) and `fs_provider_credentials.go`, and reject files exceeding `256 MiB`.
  - Cross-session snapshot isolation: `internal/mcp/server_fs.go` MUST reject reads of `<otherSessionDir>/imported-claude-transcript.*.jsonl` and `<otherSessionDir>/import-handoff.json` from any session other than the owning session (ownership per `(2718)`).
- **External format tolerance `(2722)`:** Native Claude Code's project-directory mangling and JSONL record layout are an external producer contract not pinned by this repository. Discovery and parsing are best-effort: unknown record types and fields are skipped, a transcript whose head yields no parseable user turn is still listed (with an empty `first_prompt`) and importable via manual path, and the `cwd` head check plus manual path / session ID fallback cover mangling drift. Tests use fixtures captured from the current Claude Code format.
- **Shipped surface & downstream-first boundary:** All user-facing strings go through `internal/wsi18n/tables/{en,ko}.json` with parity tests; no repo-specific assumptions in prompts or UI copy.

## Contracts (Literal API & Schema Sketches)

### HTTP Endpoints (Phase 1 Backend → Phase 2 Frontend Contract)

```text
GET /api/claude-import/sessions?workspace=<absPath>&q=<query>&page=<1..N>&page_size=<1..50>
  200 OK
  {
    "workspace": "/abs/path/to/repo",
    "source_dirs": ["/Users/alice/.claude/projects/-Users-alice-repo"],
    "total": 27,
    "page": 1,
    "page_size": 8,
    "items": [
      {
        "session_id": "9f3a12bc-...",
        "file_path": "/Users/alice/.claude/projects/-Users-alice-repo/9f3a12bc-....jsonl",
        "first_prompt": "Fix the palm IK snap when dragging ...",
        "updated_at": "2026-12-11T10:30:00Z",
        "size_bytes": 7421900,
        "large_transcript": true,
        "cwd": "/abs/path/to/repo"
      }
    ]
  }
```

- `large_transcript`: `true` when `size_bytes > 5 * 1024 * 1024` (matches mockup `대용량 · 자동 경량 압축` badge).
- `page_size`: default `8`, clamped to `[1, 50]`; `page`: default `1` `(2720)`.

```text
GET /api/claude-import/preview?path=<absPath>
GET /api/claude-import/preview?session_id=<id>&workspace=<absPath>
  200 OK
  {
    "session_id": "9f3a12bc-...",
    "file_path": "/Users/alice/.claude/projects/-Users-alice-repo/9f3a12bc-....jsonl",
    "size_bytes": 7421900,
    "preview_bytes": 65536,
    "truncated_head": true,
    "turns": [
      { "role": "user", "text": "...", "timestamp": "2026-12-11T10:28:12Z" },
      { "role": "assistant", "text": "...", "timestamp": "2026-12-11T10:29:45Z" }
    ]
  }
```

```text
POST /api/claude-import/jobs
  Request:
  {
    "source": {
      "file_path": "/abs/path/to/9f3a12bc-....jsonl",
      "session_id": ""
    },
    "launch": {
      "root": "/abs/path/to/repo",
      "harness": "codex",
      "provider": "",
      "model": "gpt-5.4",
      "effort": "medium",
      "label": "",
      "permission_level": "workdir-write",
      "permission_full_ack": false,
      "approval_strategy": "",
      "permission_mode": "",
      "isolation": false,
      "whiteboard_first": true,
      "conversation_history": false,
      "dashboard_control": false,
      "tier_bundle": ""
    }
  }
  202 Accepted
  { "job_id": "imp_01...", "status": "running", "step": "preprocess", "progress_pct": 10 }

GET /api/claude-import/jobs/{job_id}
  200 OK
  {
    "job_id": "imp_01...",
    "status": "running | done | failed | cancelled",
    "step": "preprocess | summarize | create_session | done",
    "progress_pct": 65,
    "summary_preview": {
      "goal_and_context": "...",
      "current_work": "...",
      "decisions": ["..."],
      "files_and_artifacts": ["..."],
      "open_questions_or_next_steps": ["..."],
      "caveats": ["..."]
    },
    "snapshot_paths": ["/Users/alice/.cache/ws@.../dashboard/sessions/<id>/imported-claude-transcript.001.jsonl"],
    "session_id": "<new-reply-id>",
    "session_url": "/s/<new-reply-id>",
    "error": ""
  }

DELETE /api/claude-import/jobs/{job_id}
  200 OK
  { "job_id": "imp_01...", "status": "cancelled" }
  409 Conflict   (job already in create_session, done, failed, or cancelled)
  { "job_id": "imp_01...", "status": "running | done | failed | cancelled", "step": "create_session | done" }
```

- `permission_full_ack` `(2719)`: forwarded and validated exactly as `/agents/leads/permission` validates it (`agents-plugin-tool/internal/wsagent/http.go:107,133-136`, `permission.go:42-52`) before any preprocessing starts, with the same status codes (`400` from request `selection()` for `permission_level: "full"` without `permission_full_ack: true`; `403` from `authorizePermission`).
- Launch field names `(2727)`: `launch` mirrors the existing lead API field names and values exactly - `permission_level` (`read-only | workdir-write | full`), `permission_full_ack`, `approval_strategy` (`"" | manual | native_auto`, `http.go:108,115-124`), and the Claude native `permission_mode` from the `고급: 네이티브 권한 모드` disclosure (`/agents/leads`, `http.go:29-31`); invalid values fail with the same errors as those routes. The job's launch decoder treats an empty string for `approval_strategy` or `permission_mode` as omitted before applying the routes' validation (the routes reject a present `""`, `http.go:115-124`). As in `CreateLead`, a set `permission_level` overrides `permission_mode` with its derived native mode (`runner_create.go:476-488`).
- Cancellation boundary `(2721)`: `DELETE` cancels during `preprocess` and `summarize` (ephemeral call context cancelled; no session and no files created). Once `create_session` starts the job is non-cancellable and `DELETE` returns `409`. Inside `create_session`, staging-write or `CreateLead` failure removes the staging directory and reports `failed`; because files are persisted before the session is published `(2726)`, no half-imported session survives. Non-cancellable commit section over mid-create cancellation - no race between user cancel and session registration.

### Persisted Session Handoff Schema (`<sessionDir>/import-handoff.json`)

```go
type ImportHandoff struct {
    Version                  int      `json:"version"` // 1
    SourceHarness            string   `json:"source_harness"` // "claude"
    SourceSessionID          string   `json:"source_session_id"`
    SourceWorkspace          string   `json:"source_workspace"`
    ImportedAt               string   `json:"imported_at"` // RFC3339
    SnapshotPaths            []string `json:"snapshot_paths"` // ordered part file names relative to <sessionDir>, see (2717), (2726)
    SnapshotSizeBytes        int64    `json:"snapshot_size_bytes"`
    GoalAndContext           string   `json:"goal_and_context"`
    CurrentWork              string   `json:"current_work"`
    Decisions                []string `json:"decisions"`
    FilesAndArtifacts        []string `json:"files_and_artifacts"`
    OpenQuestionsOrNextSteps []string `json:"open_questions_or_next_steps"`
    Caveats                  []string `json:"caveats,omitempty"`
}
```

## Prior Art

- Lead creation & permission validation: `agents-plugin-tool/internal/wsagent/http.go` (`CreateLead`), `runner_create.go`, `runner_lead_start.go`, `runner_instructions.go`.
- 5-harness lead instructions & first-turn restore delivery: `agents-plugin-tool/internal/wsagent/compaction_restore.go`, `compaction.go`, `claude.go`, `codex.go`, `acp_process.go` (`agy_dialect.go`), `pirpc_process.go`, `werk_loop.go`.
- Ephemeral pool & audit log: `agents-plugin-tool/internal/wsagent/ephemeral_pool.go`, `ephemeral_log.go`, `pooled_compaction.go`, `wsdashboard/insights_report_llm.go`, `cmd/ws-mcp/dashboard.go`.
- Credential deny & filesystem guards: `agents-plugin-tool/internal/wsdashboard/fs_denied.go`, `fs_provider_credentials.go`, `internal/mcp/server_fs.go`.
- Existing New Session modal & tests: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.{js,css}`, `pages.go`, `new-session.test.js`, `new-session-fixture.cjs`, `new_session_modal_browser_test.go`, `testdata/new-session-modal.browser.cjs`.

## Prior Decisions

- a5f0b3c537 (2026-12-11, commit): "verified single-file HTML mockup" — bearing: supports
- 261209-feat-universal-fs-cutover-and-lead-delegation-gate (2026-12-09, commit): "Werk transport and the lead delegation gate remain separate leaves." — bearing: constrains
- 261206-feat-code-mode-shared-fs-and-raw-blobs (2026-12-06, commit): "Decisions 6/7/8 retain T0 defaults, native-equivalent reads and existing credential/Rig Studio protections." — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit): "for ephemeral isolation and warm in-stream reset" — bearing: supports
- 261201-feat-ws-ephemeral-pool-audit-ui (2026-12-01, commit): "Added localViewer-gated GET /api/ephemeral/calls[?session=]" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent, mcp, wsdashboard, frontend and wsi18n paths in both unfinished phases |
| scope.surface | cross-module | daemon/dashboard bridge plus public HTTP endpoints and MCP read guard |
| scope.new_public_symbol | yes | proposed ImportHandoff type and /api/claude-import endpoints |
| scope.new_type_contract | yes | ImportHandoff and job/list/preview JSON sketches |
| scope.test_surface | new-files | new TypeScript picker tests plus existing Go and node browser suites |
| complexity.reuse_points | confirmed | EphemeralPool.Execute, CreateLead, ComposedLeadInstructions, localViewer |
| complexity.side_effect_risk | high | creates hosted sessions and copies private transcripts into retained session directories |
| risk.correctness | high | asynchronous cancellation, streaming budgets and five harnesses share handoff state |
| risk.fit | moderate | modal inherits launch settings; permission acknowledgement mapping settled by (2719) |
| risk.test | high | five harness delivery plus browser lifecycle and filesystem boundary coverage |
| risk.security_or_contract | high | private transcript ownership and credential guards cross MCP and dashboard boundaries |

## Phases

### Phase 1: Go Backend — Discovery, Tail Preview, Streaming Digest, Ephemeral Job API, 0600 Snapshot & 5-Harness Handoff

Implement the complete backend pipeline and locked HTTP contract:

1. **Native Claude transcript discovery & bounded preview (`internal/wsdashboard/` or dedicated subpackage):**
   - Resolve native `$HOME/.claude/projects` + inherited `CLAUDE_CONFIG_DIR/projects` (excluding Werkschaft-managed slot directories).
   - Workspace mangling (`[^a-zA-Z0-9-]` → `-`) over raw + `EvalSymlinks` paths with optional head-`cwd` confirmation.
   - Paginated list endpoint (`GET /api/claude-import/sessions`) with bounded 16 KiB head reads and bounded LRU cache (`max_entries: 512`, `max_bytes: 2 MiB`, idle eviction, keyed by `(path, size, mtime_ns)`).
   - Bounded tail-64 KiB suffix-seek preview endpoint (`GET /api/claude-import/preview`) with partial-line skipping and base64/tool blob stripping.
   - Strict manual path / session ID validation (`localViewer(r)`, regular `.jsonl`, `EvalSymlinks` containment, `fs_denied.go` + `fs_provider_credentials.go` deny check, `256 MiB` cap).
2. **In-process streaming JSONL digest preprocessor:**
   - Single-pass `bufio.Reader` stream with per-line safety cap (handles multi-MB base64 lines without OOM).
   - Strips base64 images, binary blobs, thinking signatures, telemetry noise, and truncates oversized `tool_result` bodies to head+tail with byte-count markers.
   - Packs a `192 KiB` UTF-8 budget preserving earliest user goal + latest turns and summarizing/eliding middle noise when oversized.
3. **Ephemeral summarization job lifecycle (`POST/GET/DELETE /api/claude-import/jobs`):**
   - Extend daemon/dashboard ephemeral bridge to call `wsagent.EphemeralPool.Execute` with structured `ResponseSchema` matching `ImportHandoff` summary fields, two-phase timeouts (`30s` start / `180s` inference), cancellation support, and `EphemeralAttribution.Role: "claude-import"` RAM audit attribution (`agents-plugin-tool/internal/wsagent/ephemeral_log.go#L22-L27`).
   - Report step transitions (`preprocess` → `summarize` → `create_session` → `done`) with bounded in-memory job retention (evict completed/failed/cancelled jobs after TTL and cap concurrent/stored jobs).
4. **0600 snapshot & 5-harness session creation/injection:**
   - Gate `POST`/`DELETE` with `TrustedWrite` and `GET` with `localViewer` `(2723)`; validate `launch` with the exact lead API field names and status codes `(2719)`, `(2727)`.
   - Stage the raw source JSONL as line-boundary `48 MiB` parts `imported-claude-transcript.NNN.jsonl` (`0600`, `(2717)`) plus `import-handoff.json` (`0600`) under `<daemonDir>/claude-import-staging/<job_id>/`, then create the hosted lead via `Runner.CreateLead` with the new internal-only staged-import `LeadOptions` field, which moves the files into `<sessionDir>` before the session is published `(2726)`; staging cleanup on failure per `(2721)`.
   - Render `<sessionDir>/import-handoff.json` into the session's composed lead instructions `(2725)` with the harness-specific snapshot read nudge `(2724)`, so the new session opens idle/ready and carries the handoff across later compactions on `claude`, `codex`, `agy`, `pi-rpc`, and `werk`.
   - Enforce session-ownership isolation in `internal/mcp/server_fs.go` (reply-ID derivation per `(2718)`) so only the owning session can read its `<sessionDir>/imported-claude-transcript.*.jsonl` / `import-handoff.json`, while keeping MCP `ProviderCredentialProtection` intact.
5. **Verification (Phase 1):**
   - Go unit and HTTP handler tests covering: mangling (macOS/Linux/Windows punctuation + symlinks), pagination + search + LRU cache hits/evictions, tail-64 KiB preview boundary, streaming preprocessor (base64 removal, multi-MB line OOM guard, 192 KiB packing), ephemeral job lifecycle + cancellation + schema validation + error propagation, security tests (traversal, symlink escape, `CLAUDE_CONFIG_DIR/.credentials.json` rejection, non-local viewer rejection, `256 MiB` cap, cross-session and owner-child snapshot read refusal in `server_fs.go`), snapshot part splitting (line boundaries, `48 MiB` parts, oversize single line, byte-exact concatenation), route gates (`TrustedWrite` cross-origin `403` / non-local `404` on `POST`/`DELETE`; `localViewer` on `GET`), launch field and status-code parity with `/agents/leads` and `/agents/leads/permission` (`400`/`403` before preprocessing), cancellation boundary (`DELETE` during `summarize` leaves no session/files; `409` once `create_session` starts; staging or `CreateLead` failure leaves no registered session and no staging residue), handoff files present in `<sessionDir>` before the session is published, unknown-file retention in session directories, and 5-harness handoff injection tests (composed instructions on `claude`, `codex`, `agy`, `pi-rpc`, `werk`; harness-specific read-route nudge; handoff still present after a forced compaction).
   - Record performance measurements (file-op counts per action, 500-file + 50 MiB cold fixture latency, peak memory, LRU eviction) in `### Result`.

### Result (fc33d5c931) - 2026-12-12

Landed on `impl/develop/finch-deck-woven` (`c2e266ef0d..fc33d5c931`):

- `06461fd9fa` contract spine: stdlib-only `internal/wsclaudeimport` (limits, `ImportHandoff`, `Summary`, list/preview/job shapes, `ReadRoute`, part naming) and the dashboard `ClaudeImportBridge` seam (wsdashboard cannot import wsagent).
- `02b284203a` discovery (`$HOME/.claude/projects` + `CLAUDE_CONFIG_DIR/projects`, managed slot dirs excluded, raw + `EvalSymlinks` mangling with head-`cwd` confirmation), paginated list with 16 KiB head reads and a bounded LRU (512 entries / 2 MiB / idle eviction, keyed by canonical path, size, mtime_ns), tail-64 KiB preview, strict source / session-ID validation.
- `2eb34cf9e1` streaming preprocessor (single `bufio` pass, 4 MiB per-line cap, 192 KiB digest keeping the first user goal + latest turns, line-boundary 48 MiB part plan), atomic 0600 snapshot parts and handoff, harness-route instruction rendering, summary schema / prompt / parser.
- `ee9a01bad6` wsagent: `PrepareImportLaunch` (shared pre-create validation, same 400/403 as `/agents/leads[/permission]`), `ImportSummaryTarget` (standalone `CompactionSummaryRole` resolver with launch fallback), `CreateImportedLead` (staged files renamed into the session dir before `persistAgentRecord` / `startConvWith`; full rollback on failure), handoff appended to composed lead instructions on every launch, including compaction restarts. The route is chosen from `ExecReadTools` / the FS cutover decision / agy code mode.
- `54c8631ede` `/api/claude-import/{sessions,preview,jobs,jobs/{id}}` (GET `localViewer`; POST/DELETE `TrustedWrite` + JSON rule), bounded job manager (2 running, 16 stored, 30 min TTL), staging under `<daemonDir>/claude-import-staging/<job_id>` (removed on failure, on eviction and at daemon start), jobs cancelled at daemon stop, dedicated `cmd/ws-mcp` adapter forwarding schema, both timeouts and `claude-import` attribution to `EphemeralPool.Execute`.
- `26ca531094` `internal/mcp` ownership guard: `fs.read` (text/JSON/image) and `fs.grep` (both walkers), direct and code-mode, admit `<stateDir>/sessions/<id>/{imported-claude-transcript.NNN.jsonl,import-handoff.json}` only when `wsmailbox.ReplyID(session_key) == <id>`, and refuse the staging tree; `ProviderCredentialProtection` unchanged.
- `fc33d5c931` review repairs: linear, bounded tool-result accumulation; head-cache string ownership + full byte accounting; snapshot bound to the summarized bytes (streaming SHA-256 of `[0, SourceSize)` computed during preprocessing and verified while copying, source revalidated and `os.SameFile` identity required before `CreateLead`).

Verification (w5090, Linux):

- Integrated at `26ca531094`: gofmt clean on every touched file; `go build ./...` 0; `go vet` and `GOOS=windows go vet` over `wsclaudeimport wsagent wsdashboard mcp cmd/ws-mcp` 0 with no output; `-race` `./internal/wsclaudeimport` ok; `-race -run 'Import|ClaudeImport'` over `wsagent wsdashboard cmd/ws-mcp mcp` ok.
- After repairs at `fc33d5c931`: scoped vet (Linux + Windows), gofmt, build, `wsclaudeimport` race suite, filtered dashboard/wsagent/ws-mcp race suites and the timing suite all exit 0; 0 warnings.
- Per-leaf full package runs: `wsagent` + `wsclaudeimport` 5,103 passes (4 existing skips) with the one pre-existing failure skipped; `wsdashboard` and `internal/mcp` full suites green except the pre-existing failures below.
- Pre-existing failures on base `c2e266ef0d` (none touched by this change): wsagent `TestCommonCodeHasNoHarnessNameBranch` (`spawn_live.go` count; fixed on `impl/develop/fix-hf-wsdoc-wsremote-wsagent-regressions @ 8770d71a60`); wsdashboard `TestAuditLiveRingCutAndStaleCursors`, `TestAuditCaptureKeepsUpDuringALongSearch`, `TestAuditSessionSeenDoesNotPreloadRings` (reproduced with this change removed; fixed on develop `0e666bc6cd`); wsdashboard `TestFSWatchAtomicSaveAndDelete` (w5090 inotify instance exhaustion from a concurrent job; passes in isolation); internal/mcp `TestToolCatalogTiersAndBudget` (30,011 > 30,000 B; fixed on develop `4148c0931e`). gofmt drift in untouched files left as is.
- Covered by tests: mangling (Unix/Windows punctuation, symlinks, case), pagination/search/LRU hits and evictions, preview boundary, preprocessor (base64, oversized lines, 192 KiB packing), part splitting (boundaries, oversize line, byte-exact concatenation), job lifecycle/cancel/409/failure cleanup/caps/TTL/shutdown, route gates, launch parity, source security (traversal, symlink escape, `.credentials.json`, 256 MiB cap, session-ID regex), rewrite/replacement/append binding, 5-harness injection plus forced compaction, persist-before-publish and rollback, unknown-file retention (wsagent lifecycle and dashboard registry), MCP cross-session / owner-child / staging refusal.

Performance measurements (w5090 Linux; `//go:build timing`; supporting evidence only, as no Windows + scanner baseline was measured):

| Action | Latency | File operations |
|---|---|---|
| List, cold (500 transcripts, page of 8) | 3.38 ms | 1 ReadDir, 501 Info, 8 opens, 30,660 B read |
| List, warm repeat | 2.35 ms | 1 ReadDir, 501 Info, 0 opens, 0 B read |
| Search over 500 | 44.3 ms | 1 ReadDir, 501 Info, 492 opens (16 KiB heads), 3,679,037 B read |
| Preview, 50 MiB transcript | 2.05 ms | 1 open, 65,536 B read |
| Preprocess, 52,455,359 B fixture | 1,087 ms (incl. SHA-256) | 1 open, 2,175 reads, 102,470 B digest |
| Snapshot copy, same fixture | 47.4 ms | 2 parts |
| Import job pipeline | — | source open 2, stat 2, close 2; 1 handoff write; 1 write per part |

- Memory: list run HeapAlloc peak 3.67 MB sampled, steady 0.79 MB after GC; preprocess of 50 MiB peak HeapAlloc 3.62 MB sampled, steady 0.72 MB (`TotalAlloc` delta 251 MB of short-lived per-line garbage).
- LRU: measurement run 16 hits / 500 misses, 500 entries, 140,844 B, no evictions; entry-cap, byte-cap and idle eviction are asserted by correctness tests.

Review (lite): `code-review-lite` and `code-review-performance:medium` found no Critical findings and 3 Important findings, all fixed in `fc33d5c931`: quadratic tool-result concatenation, head-cache substring retention, and a snapshot not bound to the summarized source.

Decisions:

- The `launch` object accepts exactly the ticket's 15 fields. `isolation` maps to plugin isolation `isolated` / default, and empty `approval_strategy` / `permission_mode` mean omitted. Any permission field selects `/agents/leads/permission` semantics with user authority. Computer-use and external-chat access are not accepted and stay at the default (off).
- The summary schema uses only `type` / `properties` / `required` / `additionalProperties` / `items` (all six fields required). `ParseSummary` enforces the length caps.
- A nil bridge returns 404 on all routes and an ambiguous session ID returns 409. A DELETE without a body needs no Content-Type; one with a body follows the POST JSON rule.
- MCP guard residual (accepted): the guard canonicalizes only import-named or state-dir-prefixed paths. An ordinary-named symlink to another session's import file is outside this defense-in-depth guard.
- Handoff presence is read once per conversation (the file is immutable) and appended inside the existing atomic `instructions.md` write.

### Phase 2: Frontend Picker Modal, New Session Hook, i18n & Visual Verification

Build the interactive dashboard UI against Phase 1's landed HTTP contract and approved mockup (`ai-docs/assets/mockups/261211/claude-native-session-import/index.html`):

1. **TypeScript picker module (`agents-plugin-tool/frontend/` → `internal/wsdashboard/assets/generated/`):**
   - Implement the paginated Claude transcript picker modal in TypeScript (`frontend-typescript.md`), styled with Werkschaft's borderless tonal surface tokens (`dashboard-style.md`):
     - Header showing target workspace, discovered source count, and `수동 파일 경로 / 세션 ID 입력` disclosure fallback.
     - Debounced search + paginated list (8 items/page, `이전` / `page / total` / `다음`), 2-line clamped prompt, relative timestamp, file size, `대용량 · 자동 경량 압축` badge (> 5 MiB), and 8-char session ID prefix.
     - **A-variant split right pane** fetching `GET /api/claude-import/preview` lazily on row selection with tail-64 KiB indicator, loading skeleton, and empty/error states.
     - Empty-match state with clear explanation and expanded manual path / session ID input fallback.
     - Footer reflecting the New Session modal's active target harness/model badge, `취소`, and `압축해서 이어받기` (disabled until a row or valid manual source is selected).
     - 4-step live progress view polling `GET /api/claude-import/jobs/{id}` with working `취소` (`DELETE`), error retry state, and completion view displaying the generated handoff summary, read-only snapshot path(s) (`0600`, from `snapshot_paths`), `다시 보기`, and `세션 열기` (navigating to `session_url`).
2. **Minimal New Session modal hook & i18n:**
   - Add the `기존 Claude 채팅에서 이어받기` / `Import from Claude chat` button at the bottom-right of `.ns-foot` / `.ns-adv` in `dashboard-new-session.{js,css}` without altering existing permission capsules, isolation switch, or advanced native permission disclosure.
   - Pass the current New Session modal launch spec (`root`, `harness`, `provider`, `model`, `effort`, `label`, `permission_level`, `permission_full_ack`, `approval_strategy`, `permission_mode`, `isolation`, `whiteboard_first`, `conversation_history`, `dashboard_control`, `tier_bundle`) into the picker; preserve full-permission confirmation parity when full permission is selected.
   - Add complete English and Korean translations to `agents-plugin-tool/internal/wsi18n/tables/{en,ko}.json` and register generated bundle loading in `pages.go`.
3. **Verification (Phase 2):**
   - Frontend build (`npm run verify` / esbuild bundle check) + TypeScript unit tests for picker state, pagination, debounce, error/cancel handling, and manual fallback.
   - Extend `new-session.test.js` (`node:test`) to verify the bottom-right button hook, modal launch spec handoff, and zero regression on existing New Session tests.
   - Extend/add Go `browser`-tagged Playwright E2E test (`new_session_modal_browser_test.go` or sibling browser test) exercising New Session → button click → paginated picker → search → A-variant preview → manual fallback → mocked/live 4-step import → session open.
   - Capture live Chromium screenshots of the implemented New Session modal + picker (list + A-variant preview + empty/manual fallback + 4-step completion) and perform a **side-by-side visual comparison against `ai-docs/assets/mockups/261211/claude-native-session-import/index.html`**, recording the comparison result in `### Result`.

### Result (fdc9515ac6) - 2026-12-13

Landed on `impl/develop/finch-deck-woven` (`1a5848a636..fdc9515ac6`):

- `3ef622dbe2` adds the picker UI, the New Session hook and translations:
  - A TypeScript picker module: `frontend/src/claude-import-picker.ts` is the entry, `lib/claude-import-picker.ts` holds the controller and DOM, and `lib/claude-import-picker-model.ts` holds state and URL builders. It compiles to a generated ESM bundle served at `/s/claude-import-picker-<sha>.mjs`.
  - The session, shell and index pages inject the bundle only when it was built (`ClaudeImportPickerFile`). Without a build there is no script tag and the open event does nothing.
  - `dashboard-claude-import.css` is added to `dashboardStyleFiles`.
  - In New Session, a `.ns-foot-bot` row places the `기존 Claude 채팅에서 이어받기` trigger opposite the advanced disclosure. The trigger is disabled whenever Start is. It maps the form through `WsRail.leadBody` into the 15-field `launch` object, runs the full-permission confirmation through `permFullAsk`, then dispatches `ws:claude-import-open` on `document`.
  - 68 `js.claude_import.*` keys are added to all 11 locale tables.
- `b5e1309b6c` runs gofmt on `pageAssetsData`.
- `a91bd9058f` aligns the picker with the mockup and fixes two problems found by the E2E test:
  - Mockup alignment: surface, radius and rim; header metadata; recessed search field and preview pane; selection bar; step cards; completion card; tonal trigger button.
  - Fix: the header no longer overflows horizontally at 480 px.
  - Fix: the rail popover's outside-click and Escape handlers now skip the open picker (`.ci-scrim`, like `.pmdlg`). Clicking or pressing Escape in the picker no longer closes New Session.
- `9abaf59831` adds the browser test `TestClaudeImportPickerBrowser` (`//go:build browser`) with `testdata/claude-import-picker.browser.cjs`. It drives rail → New Session → trigger → picker and checks:
  - 11 mocked sessions, paging 1/2 ↔ 2/2 with the query parameters asserted;
  - debounced search;
  - a preview requested only when a row is selected, with the tail indicator;
  - a zero-match empty state, then a manual source;
  - the POST body (source plus the full launch object);
  - the polled four-step transitions (`data-state`), then the done view, then navigation to `session_url`;
  - DELETE cancellation.

  `WS_CLAUDE_IMPORT_SHOTS` and `WS_CLAUDE_IMPORT_MOCKUP` are registered in `fixture_env_test.go`.
- `fdc9515ac6` fixes the review findings:
  - Submission tokens discard stale POST results after close/reopen or a newer submit.
  - A DELETE 409 re-fetches the full job and applies the normal transition, so a job that finished during cancellation reaches the done view.
  - A 404 or other permanent error stops polling and offers Back. Retryable failures back off exponentially up to 15 s and reset on success.
  - Unchanged progress rows are reused rather than rebuilt.

Verification (w5090, integrated at `fdc9515ac6`): every command exited 0 with 0 warnings. A grep for "warning" matched 10 lines, all of them test names.

- `node frontend/build.mjs --install` (60 bundles), `generate-package-assets.py`, `npm run --prefix frontend verify` (typecheck; 3,207 pass, 0 fail, 0 skip), `node frontend/build.mjs --check`, `node --test internal/wsdashboard/new-session.test.js` (20/20).
- gofmt on the touched Go files, `go build ./...`, `go vet` (wsdashboard, wsi18n), `go vet -tags browser` and `GOOS=windows go vet ./internal/wsdashboard` all produced no output.
- `go test ./internal/wsi18n` ok.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -run 'Page|Asset|Script|Style|Generated|NewSession|I18n|Inline|ClaudeImport' ./internal/wsdashboard` ok (62.4 s).
- `go test -tags browser -run 'ClaudeImport|NewSessionModal' ./internal/wsdashboard`: `TestClaudeImportPickerBrowser` and `TestNewSessionModalBrowser` pass.

Visual comparison: Chromium on w5090 in Korean and dark theme, at 1280×800 and 480×800. Production screenshots come from the browser test and reference screenshots from the mockup opened via `file://`; each pair was reviewed side by side.

- compared ns-foot-prod.png vs ns-foot-mock.png: match
- compared list-preview-prod.png vs list-preview-mock.png: match. Differences: the data comes from the test fixture; the assistant label reads `어시스턴트` (mockup: `Claude`); the long fixture path wraps the header metadata onto two lines.
- compared list-preview-480-prod.png vs list-preview-480-mock.png: match. List and preview stack, with no horizontal overflow.
- compared empty-manual-prod.png vs empty-manual-mock.png: match. Production shows a zero-match search where the mockup shows an empty workspace, so the copy differs. Production also leaves out the second manual-input button because the manual panel is already open.
- compared progress-prod.png vs progress-mock.png: match in structure. The step labels (대화 기록 정리 / 핵심 맥락 요약 / 새 세션 생성 / 완료) follow the job contract `preprocess → summarize → create_session → done`, not the mockup's sample order. The mockup copies the snapshot first, but snapshots are actually staged during `create_session`. The footer shows a working `이어받기 취소` button instead of a disabled submit button.
- compared done-prod.png vs done-mock.png: match in structure. The summary renders as its six schema sections plus a read-only snapshot-path card, where the mockup shows raw handoff text.

Review (lite): `code-review-lite` and `code-review-performance:medium` over `1a5848a636..9abaf59831` reported no Critical or Minor findings and 3 Important findings, all fixed in `fdc9515ac6`:

- a stale POST result was taken over by the picker after close/reopen;
- a race between cancellation and completion left a finished import stuck in the progress view;
- error responses were polled every 900 ms with no bound.

Decisions:

- The translation keys use the `js.claude_import.*` snake-case prefix, matching the tables, and exist in all 11 locales because `wsi18n` enforces key parity.
- The picker is an event-opened ESM module. `dashboard-new-session.js` gains only the trigger, the launch mapper and the event dispatch, and the trigger does nothing when the bundle is absent.
- `new-session-fixture.cjs` gains `window`, a `CustomEvent` polyfill and dispatch recording; no defensive checks were added to production JS.
