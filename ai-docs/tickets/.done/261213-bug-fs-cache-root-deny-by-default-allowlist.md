---
title: ws/fs.* 데몬 캐시·시크릿 기본 차단 및 좁은 아티팩트 허용목록 가드
related:
  261210-feat-session-shared-scratchpad-dir: defines shared scratchpad directory layout under CacheRoot/scratch/ that must remain readable
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 20e714ae271075d6
sage-review-completeness-reviewed: 20e714ae271075d6
completed: 2026-12-13
---

# CacheRoot Deny-by-Default and Narrow Artifact Allowlist Guard for ws/fs.*

## Background

Live dogfood testing exposed a security-boundary mismatch between `ws/agent.grant` and the four `ws/fs.*` read tools (`ws/fs.read`, `ws/fs.list`, `ws/fs.grep`, `ws/fs.glob`):

1. `ws/agent.grant` (`agents-plugin-tool/internal/wsagent/capability_grant.go:201-239`) explicitly protects both the daemon state directory (`r.opts.Dir`) and `wsstate.CacheRoot(...)` (`WS_CACHE_HOME` or `~/.cache/ws@<user>-<repo>`, `agents-plugin-tool/internal/wsstate/paths.go:103-115`), and `agents-plugin-tool/internal/wssensitive/paths.go:7-19` classifies `~/.cache/ws@.../dashboard` as sensitive.
2. However, all four `ws/fs.*` tools accept arbitrary absolute paths (`agents-plugin-tool/internal/mcp/server_fs.go:279-285`) and rely only on `NewFileCredentialProtection` (`agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go:117-119`), whose `nativeCredentialBases` intentionally skips `.cache/ws@.../dashboard` (`agents-plugin-tool/internal/wsdashboard/fs_denied.go:100-124`) so workflow artifacts remain readable.
3. `fsImportDenied` (`agents-plugin-tool/internal/mcp/server_fs.go:105-112,199-204,214-277`) protects only selected session import files for `fs.read` and `fs.grep`, leaving `fs.list` and `fs.glob` unguarded and leaving the rest of `CacheRoot` and `dashboard/` exposed.
4. As a result, a read-only subagent without any `ws/agent.grant` can list daemon directories and read raw bytes of `dashboard/localhost-secret`, `dashboard/endpoint.json`, `dashboard/dashboard.log`, audit trails, `sessions/`, `keys/`, and `slots/`.

Goal: close this security boundary cleanly under a **T0-compatible** centralized guard applied uniformly across `ws/fs.read`, `ws/fs.list`, `ws/fs.grep`, and `ws/fs.glob` — denying `CacheRoot` and daemon state by default while allowing only narrow, explicitly validated workflow artifact subtrees.

## Decisions

- **Centralized CacheRoot / daemon-state deny-by-default with narrow allowlist (`(2802)=a`):**
  - Replace the implicit omission of `dashboard/` from `ws/fs.*` path checks with a centralized cache/daemon-state guard enforced uniformly across all four `ws/fs.*` tools (`ws/fs.read`, `ws/fs.list`, `ws/fs.grep`, `ws/fs.glob`) at:
    - requested target path validation,
    - symlink/alias canonicalization and opened-handle checks, and
    - recursive directory traversal (`fs.list`, `fs.grep`, `fs.glob`) so denied entries are neither opened nor enumerated.
  - **Default-deny scope:** Deny all paths under `wsstate.CacheRoot(...)` and the daemon state directory (when distinct), including:
    - `CacheRoot/dashboard/**` (`localhost-secret`, `endpoint.json`, `dashboard.log`, `audit*`, `slots/**`, `sessions/**`, ring/live stores, SQLite/state files, sockets, PIDs, and any future daemon-internal files),
    - `CacheRoot/sessions/**` (`key.json`, `agenda.json`, `todos.json`, `whiteboard.json`, `key.json.lock`),
    - `CacheRoot/keys/**`, and
    - non-artifact `CacheRoot/proj/<key>/{project.json,worktree.json,agents,sessions,locks,tmp}/**`.
  - **Narrow allowlist:** Permit only explicitly validated workflow artifact targets beneath `CacheRoot`:
    1. Generated workflow artifact directories (`ws/path.generate`, `ws/playbook.render`, `agents-plugin-tool/internal/wsstate/paths.go:198-220`, `generated_paths.go:144-153`):
       - `CacheRoot/proj/<worktree-key>/review-paths/**`
       - `CacheRoot/proj/<worktree-key>/report-paths/**`
       - `CacheRoot/proj/<worktree-key>/prompt-paths/**`
       - `CacheRoot/proj/<project-key>/shared/docs/**`
       - Key matching: worktree keys and project keys are sibling directories under `CacheRoot/proj/` (`wsstate/paths.go` `layoutFor`). The guard matches lexically on the second and third segments of the canonicalized path relative to `CacheRoot` — any non-empty, non-`.`/`..` key followed by `review-paths`, `report-paths`, `prompt-paths`, or `shared/docs` — the same shape `lead_delegation_gate.go` `allowlistAnchor` already uses. The allowance is caller-independent (any key, not only the caller's own worktree), matching the owner-confirmed `proj/*/…` scope of `(2802)=a`.
       - **No legacy `dashboard/{review,report,prompt}-paths/**` or top-level `CacheRoot/{review,report,prompt}-paths/**` allowance (`(2803)`):** the legacy-preservation condition of `(2802)=a` resolved negative. Audit (2026-12-13): no non-test Go writer of `dashboard/{review,report,prompt}-paths` exists in current code or history (search `(review|report|prompt)-paths` over `agents-plugin-tool/` non-test `*.go` finds only `wsstate/paths.go:215-217` for `proj/<worktree-key>/…`, `wsstate/gc.go:116`, and `mcp/lead_delegation_gate.go:232`; `git log -G` finds the `dashboard/prompt-paths` spelling only in fixture commit 13931bd2f3). Both synthetic locations exist only in the fixture at `server_fs_native_credential_test.go:58`; move that fixture's public-artifact paths to `proj/<worktree-key>/{prompt-paths,review-paths}/` instead of allowlisting paths no writer produces. Rejected: allowlisting the two fixture-only spellings — it widens the boundary for paths no ws writer has ever produced.
       - Ad-hoc agent-created top-level directories such as `CacheRoot/briefs/` (no Go writer; search `"briefs"` over `agents-plugin-tool/internal`) are not sanctioned artifacts and stay denied; `scratch/` is the sanctioned shared location.
    2. Shared scratchpad directories (`agents-plugin-tool/internal/wsstate/scratch.go:12-27,47-71`, `261210-feat-session-shared-scratchpad-dir`):
       - `CacheRoot/scratch/<valid-reply-id>/**` (including nested `agents/<child-reply-id>/**`), where each segment passes `wsstate.ValidScratchSegment`.
       - Read access is not bound to the caller's scratch occupancy (`binding.Scratch`, `server_fs_write.go:133` governs writes only): any caller, keyed or keyless, may read any valid `scratch/<id>/**`, matching the owner-confirmed `scratch/*` scope of `(2802)=a` (`(2804)`).
    3. Caller or ancestor session inbox attachments (and existing caller-owned recognized session import files governed by `fsImportDenied` at `server_fs.go:214-277`):
       - Exact validated file path `CacheRoot/dashboard/sessions/<caller-or-ancestor-reply-id>/inbox/attachments/<validated-file>` (and exact owner-matched recognized session import file).
       - Recognized session import files (current `fsImportDenied` shape): `<stateDir>/sessions/<owner-reply-id>/<name>` where `wsclaudeimport.IsImportFileName(name)` — readable only when `<owner-reply-id>` equals the bound caller's `mailboxReplyID(key)`. `<stateDir>/<wsclaudeimport.StagingDirName>/**` stays denied for every caller.
       - ID note: `(2802)` is the owner's whiteboard decision; `(2803)`–`(2812)` are this ticket's handler-settled items. Each cited ID's content is stated inline where it appears.
       - Never allow directory listing/globbing of `dashboard/sessions/`, sibling sessions, or unauthenticated/unrelated `inbox/attachments/` directories.
       - **Ancestor resolution (`(2805)`):** resolve the caller's bound session key, then accept an attachment owner reply ID only when it equals the caller's own (`mailboxReplyID(key)`) or belongs to a session on the caller's lineage as walked by `sessionStore.walkLineage` (the walk behind `isAncestor`, `agents-plugin-tool/internal/mcp/session_auth.go:681`; record `Parent`, else policy parent). `isAncestor` compares session keys while the path carries a reply ID, so walk the caller's lineage and compare each hop's reply ID (`mailboxReplyID` / `wsmailbox.ReplyID` of the hop key) with the path owner; never pass the path segment to `isAncestor`. Reuse that lineage walk rather than inventing a second ancestry model. Rejected: allowing any `ValidReplyID` session's attachments (the current lexical exception in `wsdashboard/fs_attachment.go:46-47`) — it exposes sibling sessions, contradicting `(2802)=a`.
       - **Ancestor access covers inbox attachments only (`(2805)`):** recognized session import files keep the bound-caller-only ownership of `fsImportDenied` — commit 26ca531094 (`261211-feat-claude-native-session-import`): "Children and keyless callers do not inherit ownership."
       - **Keyless callers (`(2806)`):** a call with no bound session key gets no `dashboard/sessions/**` access (no attachments, no import files; the only exception is its own connection-conversation screenshots per `(2809)`), consistent with `fsImportDenied` denying all import files when `owner == ""` and with 26ca531094; keyless callers keep the caller-independent `proj/*/…-paths`, `shared/docs`, and `scratch/*` allowances.
    4. `ws/daemon.screenshot` captures (`(2809)`, T0 continuity): the tool returns only a JSON `path` (`internal/mcp/daemon_tools.go:138-150`), so `fs.read` (image branch) is the only way to see the pixels. The daemon writes `dashboard/sessions/<conversation-reply-id>/screenshots/shot-<unixms>-<16 hex>.png`, or `dashboard/screenshots/shot-…png` when the conversation id is not a valid reply ID (`wsdashboard/daemon_screenshot.go:222-239`, `SessionID: s.conversation`).
       - Exact-file reads only (never list/glob/grep-walk of either `screenshots/` directory), filename matching `^shot-[0-9]+-[0-9a-f]{16}\.png$`.
       - `dashboard/sessions/<id>/screenshots/<shot>` is readable when `<id>` is the caller's own connection conversation ID or bound reply ID, or on its reply-ID lineage (same walk as attachments).
       - `dashboard/screenshots/<shot>` (keyless/no-conversation fallback) is readable by exact filename for any caller: the 64-bit random suffix makes the returned path a capability, and denying it would break keyless screenshot callers.
       - Rejected: leaving screenshots denied — it silently breaks a live tool and contradicts the T0 "sanctioned artifacts keep working" decision.
  - **Guard placement (`(2807)`):** implement the guard in the `internal/mcp` fs layer as one policy composed with the existing `wsdashboard.NewFileCredentialProtection` checks at every `ws/fs.*` path-check site — `fs.read` text (`server_fs_read.go`) and image (`server_fs_image.go:50`) branches, `fs.list`, `fs.grep` (including the walk-time file opens in `fs_gitignore.go:334`), and `fs.glob`. Do not embed it inside `wsdashboard.ProviderCredentialProtection`: that type is also used by non-`fs.*` consumers (e.g. `whiteboard_read_referenced.go:163`, already confined to pinned worktree roots) that have no caller session identity for the ancestor check. Rejected: embedding in `ProviderCredentialProtection` — it forces caller identity into a dashboard-wide type and changes unrelated consumers.
  - **Guarded roots (`(2810)`):** guard the resolved `wsstate.CacheRoot(...)`, the daemon state directory when distinct, and — when `WS_CACHE_HOME` relocates the cache — also the default-home spelling `~/.cache/<wsstate.DefaultCacheDirName>` (which `nativeCredentialBases` deliberately skips, `fs_denied.go:119-121`), applying the same deny-by-default + allowlist to each. Resolve these roots once per call, not per walked entry.
  - **Hardlinks (`(2811)`):** the guard is path-based on canonicalized (symlink-resolved) paths plus opened-handle path re-verification where supported; it does not extend the 2d74dee434 directory-contained identity scan across all of `CacheRoot` (that scan's 4096-entry fail-closed cap would refuse legitimately multi-linked worktree files). Planting a hardlink into a secret needs same-filesystem write access, which read-only callers lack; the existing native-credential identity scan stays as is. Rejected: CacheRoot-wide identity scan — fail-closed false positives on ordinary hardlinked dependencies.
  - **Deny semantics:** Match existing `NewFileCredentialProtection` / `fsImportDenied` caller-visible behavior — direct reads/lists/greps/globs targeting a denied path fail with an access-denied error, while recursive walks spanning a permitted parent omit/skip denied descendants without leaking their names or contents.
  - **Rejected:**
    - `(2802)=b` (filename/subdir denylist for `localhost-secret`, `endpoint.json`, `sessions/`, `keys/`, `slots/`, `dashboard.log`): fails open whenever new daemon state files, SQLite stores, or slot directories are added.
    - `(2802)=c` (deferring live secret exposure to unscheduled `todo/` backlog): unacceptable for an active read-only credential/secret boundary leak.
    - Naively adding all of `CacheRoot` or `dashboard/` to `nativeCredentialBases` without the narrow allowlist: breaks legitimate `path.generate` artifacts, rendered playbooks, shared scratchpads, and caller/ancestor inbox attachments.
- **Compatibility Tier: T0 transparent (`(2802)=a`):**
  - Zero changes to MCP tool schemas, arguments, `/mcp` hello, config/rsrc manifests, or on-disk store formats.
  - Older and newer binaries remain interoperable; sanctioned workflow artifact paths continue working identically while unauthorized reads/enumerations of daemon secrets and internal state are blocked across all four `ws/fs.*` tools.
- **Explicitly out of scope (verified non-bugs / separate tracks):**
  - Keep `agents-plugin-tool/internal/mcp/permission_gate.go:120-127` presence check on `profile` (including `profile: ""`) unchanged; `server_exec_probe_test.go:76-89` intentionally tests that presence of `profile` requires write authority.
  - Keep `ai-docs/ws-notes/` `ws/fs.list` child-name formatting (`server_fs.go:1139-1141,1176-1187`) and `ws/fs.read` directory error (`server_fs_read.go:30-35`) unchanged (verified normal).
  - Keep `ws/agent.grant` protected-directory refusal (`internal/wsagent/capability_grant.go:201-239`) intact; do not weaken `agent.grant` or allow `agent.grant` to punch holes into denied `CacheRoot` secrets.
  - Unrelated `ws/fs.read` 4 KiB text cap and `ws/exec.shell` read-only `printf` allowlist are outside this ticket.
  - Non-`fs.*` readers of `NewFileCredentialProtection` (`whiteboard_read_referenced.go`, dashboard file providers) are outside this ticket (`(2807)`).
  - **Residual vector, separate track (`(2812)`):** read-only `ws/exec.shell` permits `cat`/`head`/`grep`/`find` (`execjob/readonly_policy.go:35-41`) and `ReadOnlyShellLaunchReach` (`:780-786`) restricts only `cwd`, not absolute path arguments, so Background item 4 remains reachable through `ws/exec.shell` after this ticket lands. This ticket closes the `ws/fs.*` vector only; the Result must not report the whole boundary as closed, and the exec.shell vector is routed to the lead as a follow-up.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

- **Symlink, alias, and traversal safety:** Canonicalize paths (including symlink targets, macOS `/var` -> `/private/var` or home-dir aliases, and `..` segments) and verify opened handles where supported so a symlink inside a worktree or inside an allowed artifact directory pointing at `dashboard/localhost-secret` or `sessions/<other>/` is denied.
- **Uniform four-tool enforcement:** Apply the centralized guard identically in `fs.read`, `fs.list`, `fs.grep`, and `fs.glob` (both root target check and recursive traversal filter); retire any gap where `fs.list`/`fs.glob` bypasses protections enforced by `fs.read`/`fs.grep`.
- **Audit of legitimate `CacheRoot` readers:** Before finalizing the allowlist, audit all legitimate internal writers/readers targeting `CacheRoot` (`internal/wsstate/`, `internal/mcp/`, `internal/wsdashboard/`, `internal/wsagent/`) so rendered playbooks, `path.generate` artifacts, shared scratchpads, caller/ancestor inbox attachments, and `fsImportDenied` imports remain unbroken.
- **Performance (`performance.md`):** Avoid redundant per-entry filesystem I/O or repeated config/home resolution inside recursive directory walks; reuse resolved roots and existing stat/symlink data.

## Prior Art

- `agents-plugin-tool/internal/wsagent/capability_grant.go:201-239` and `worktree_release.go:242-253`: existing `wsstate.CacheRoot` / daemon-dir `pathWithin` boundary protection for `ws/agent.grant`.
- `agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go:117-119` and `fs_denied.go:100-124`: existing credential-deny checker and alias normalization shared by `ws/fs.*`.
- `agents-plugin-tool/internal/mcp/server_fs.go:105-112,199-204,214-277`: existing caller-session ownership gate (`fsImportDenied`) for recognized session import files.
- `agents-plugin-tool/internal/mcp/server_fs_native_credential_test.go:58-67`: existing positive regression for public workflow artifacts under the cache.

## Prior Decisions

- 261211-feat-claude-native-session-import (2026-12-12, commit 26ca531094): "only the bound session reply ID may read its import parts and handoff. Children and keyless callers do not inherit ownership." — bearing: constrains
- 13d86fef91 (2026-12-11, commit): "Peer Lead Ready-to-Merge packet (impl/develop/fix-fs-read-native-cred-deny @ 2d74dee434, Owner (2717)=a, T0 security hardening)." — bearing: supports
- 2d74dee434 (2026-12-11, commit): "Scan directory-contained identities only for regular files with multiple links or unavailable link counts; ordinary single-link files perform zero credential directory walks." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | server_fs.go, server_fs_read.go, server_fs_image.go, fs_gitignore.go, session_auth.go (lineage reuse), server_fs_native_credential_test.go; wsdashboard/fs_attachment.go exception narrowed or bypassed |
| scope.surface | cross-module | guard spans internal/mcp, internal/wsdashboard, internal/wsstate; no MCP schema change (T0) |
| scope.new_public_symbol | no | guard is an unexported internal/mcp helper (decision (2807)) reusing exported wsstate/wsdashboard/wsinbox helpers |
| scope.new_type_contract | no | internal-only guard; no MCP schema, store, or wire change (T0) |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_fs_native_credential_test.go, server_fs_import_test.go |
| complexity.reuse_points | confirmed | fsImportDenied server_fs.go#L218-L277, wsdashboard/fs_attachment.go#L46-L47, wsstate.ValidScratchSegment, ScratchRootReplyIDOf, lead_delegation_gate.go#L228-L236 |
| complexity.side_effect_risk | high | every agent's fs.* reads under CacheRoot change behavior; fixture public-artifact paths move to proj/<key>/ (decision (2803)) |
| risk.correctness | high | symlink, alias, opened-handle and walk-prune checks across four tools plus image and gitignore paths |
| risk.fit | moderate | fs.read image path (server_fs_image.go#L50) and fs_gitignore.go#L334 are fs.* internal check sites covered by decision (2807) |
| risk.test | high | negative and symlink matrices across four tools; macOS /var alias cases |
| risk.security_or_contract | high | secret-boundary change on a live read path; T0 compatibility required |

## Phases

### Phase 1: Centralized CacheRoot Deny-by-Default Guard and Narrow Artifact Allowlist for ws/fs.*

Implement the centralized `CacheRoot` / daemon-state deny-by-default path policy with the narrow workflow-artifact allowlist and wire it uniformly across all four `ws/fs.*` tools (`fs.read`, `fs.list`, `fs.grep`, `fs.glob`).

**Implementation scope:**
- Audit all legitimate `CacheRoot` artifact paths across `internal/wsstate/`, `internal/mcp/`, `internal/wsdashboard/`, and `internal/wsagent/` (generated paths, rendered playbooks, shared scratchpads, caller/ancestor inbox attachments, recognized session imports, and `server_fs_native_credential_test.go` fixtures) and document the exact verified allowlist in the phase `### Result`.
- Add a centralized `CacheRoot` / daemon-state guard (evaluating canonicalized/symlink-resolved paths against `wsstate.CacheRoot(...)` and daemon state roots) that denies by default and permits only:
  1. `proj/<worktree-key>/{review-paths,report-paths,prompt-paths}/**` and `proj/<project-key>/shared/docs/**` (no legacy `dashboard/*-paths` or top-level `CacheRoot/*-paths` allowance — `(2803)`),
  2. `scratch/<valid-reply-id>/**`, and
  3. exact caller-or-ancestor `dashboard/sessions/<reply-id>/inbox/attachments/<validated-file>` files and caller-owned recognized session import files (consolidating `fsImportDenied` uniformly across all four `fs.*` tools), and
  4. exact-file `ws/daemon.screenshot` captures per `(2809)`.
- Guard every root named in `(2810)`; keep hardlink handling per `(2811)`.
- Wire the guard into `fs.read` (`server_fs_read.go`, `server_fs.go`), `fs.grep`, `fs.list`, and `fs.glob` — covering direct targets, symlink escapes, opened-handle verification, and recursive directory traversal filtering.
- Keep `ws/agent.grant` (`capability_grant.go`), `permission_gate.go` empty-`profile` contract, and `ai-docs/ws-notes/` `fs.list` behavior unchanged.

**Done when** every verification and acceptance check below passes and the phase `### Result` lists the audited `CacheRoot` allowlist entries and confirms T0 compatibility.

**Verification and acceptance criteria:**
- **Negative security regressions across all four tools (`fs.read`, `fs.list`, `fs.grep`, `fs.glob`):**
  - Fixtures use real daemon filenames (`dashboard/localhost-secret` per `localhost_auth.go:21`, `dashboard/endpoint.json` per `endpoint.go:43`, `dashboard/dashboard.log`, `dashboard/audit/`, `dashboard/sessions/<id>/ring/`, `CacheRoot/mailbox-secret`, `CacheRoot/config.json`) plus one synthetic unknown file under `CacheRoot/` and under `dashboard/` to prove default-deny (`(2808)`).
  - Direct access and recursive walks deny `dashboard/localhost-secret`, `dashboard/endpoint.json`, `dashboard/dashboard.log`, `dashboard/audit*`, `dashboard/slots/**`, `dashboard/sessions/` (directory listing), `dashboard/sessions/<other-session>/**`, `dashboard/sessions/<self>/ring*`, `CacheRoot/sessions/<key>/key.json`, `CacheRoot/keys/**`, and `CacheRoot/proj/<key>/{project.json,worktree.json,agents,sessions,locks,tmp}/**`.
  - Symlink escape tests: a symlink inside a worktree or inside an allowed `review-paths/` or `scratch/` directory pointing to `dashboard/localhost-secret` or `sessions/<other>/inbox/attachments/secret.txt` is denied by all four tools.
  - Parent-directory traversal (`../`) and sibling-session attachment enumeration (`dashboard/sessions/<caller>/inbox/attachments/` listing or `<sibling>/inbox/attachments/<file>`) are denied.
- **Positive workflow-artifact regressions:**
  - `proj/<worktree-key>/{review-paths,report-paths,prompt-paths}/**` and `proj/<project-key>/shared/docs/**` remain accessible via `fs.read`, `fs.list`, `fs.grep`, and `fs.glob`.
  - `scratch/<valid-reply-id>/**` (including `agents/<child-reply-id>/**`) remains accessible.
  - Exact file read of caller's own and ancestor lead's `dashboard/sessions/<reply-id>/inbox/attachments/<file>` succeeds while sibling session attachments are denied.
  - Existing `server_fs_native_credential_test.go` stays green after its public-artifact fixture paths move to `proj/<worktree-key>/{prompt-paths,review-paths}/` (`(2803)`); a new negative case proves the old fixture-only spellings (`<cache>/review-paths/`, `<cache>/dashboard/prompt-paths/`) are now denied.
  - Keyless callers: `proj/*/…-paths`, `shared/docs`, and `scratch/*` reads succeed; attachment, import-file, and other-session `dashboard/sessions/**` reads are denied (`(2806)`).
  - Image-format `fs.read` of a denied path is refused like the text branch (`(2807)`).
  - `fs.read` (image) of a `ws/daemon.screenshot`-returned path succeeds for the calling session (session-scoped and fallback `dashboard/screenshots/` forms), while `fs.list`/`fs.glob` of either `screenshots/` directory and a sibling session's screenshot are denied (`(2809)`).
  - With `WS_CACHE_HOME` set to a relocated root, both that root's and `~/.cache/<DefaultCacheDirName>/dashboard/localhost-secret` are denied (`(2810)`).
  - `TestExecProbeHostedAuthorityBeforeSSH` remains green.
- **Standard build & suite gates (via `ws/exec.locked`):**
  - `go build ./...`
  - `go vet ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsstate/... ./internal/wssensitive/...`
  - `go test -race -count=1 -timeout=40m ./internal/wsdashboard/... ./internal/wsstate/... ./internal/wssensitive/...` and targeted/full `go test -race -count=1 -timeout=40m ./internal/mcp/...` (split cleanly per `policy.exec-locked-discipline`).

### Result (9820f66a0a) - 2026-12-13

Landed on `impl/develop/epic-dusk-smoky` (`b96172c7c4..9820f66a0a`), all under `agents-plugin-tool/internal/mcp/`:

- `ad2430eb7f` spine: `fs_cache_guard.go` (`fsCacheGuard` deny-by-default classifier; `fsProtection` composes it with provider-credential protection), `fs_handle_path_{darwin,linux,windows,other}.go` opened-handle path helpers (darwin `F_GETPATH`), `session_auth.go` `lineageKeys`, now shared with `isAncestor`.
- `f798475979` wiring: one guard per fs.* call (from the call's `session_key`, or the hosted session key for Rig Studio) across `server_fs_read.go` (fs.read), `server_fs_image.go` (fs.read_image), `server_fs.go` (fs.grep / fs.list / fs.glob walks) and `fs_gitignore.go` (ignore inputs); the import-only gate `fsImportDenied` is retired; existing tests updated to the new contract.
- `a0a8b8365b` regression matrix `server_fs_cache_guard_test.go` (`TestFSCacheGuard*`): four-tool negative matrix, symlink escapes, traversal and missing-path oracle, attachment lineage and imports, allowed artifacts, keyless policy, images and screenshots, relocated and default roots, canonical aliases, opened-handle re-verification, classifier, notes formatting.
- `1c5f026982` review repairs: scan-stop `scan_frontier` and the grep stop notice never name a denied entry (deny filter runs before stop bookkeeping; `TestFSCacheGuardStopFrontier`); root spellings are deduplicated per request before resolution.
- `9820f66a0a` stale expectation: `TestModelFileToolsKeepDaemonStateReadOnly` now asserts that ordinary daemon-state reads are refused; its write-denial intent is unchanged.

Audited allowlist (everything else under CacheRoot and the daemon state dirs is denied, including staging and briefs):

- Cache: `proj/<k>/{review,report,prompt}-paths/**` (path.generate, and playbook.render prompts), `proj/<k>/shared/docs/**` (clone docs), `scratch/<valid-segment>/**`. Plans are repo-local `ai-docs/.plans`, not cache.
- State, exact regular files only and never enumerable by list/glob/grep: own and lineage attachments by reply-ID lineage (2805); import files for the bound caller only, keyless denied (2806); screenshots for the conversation, own session and lineage, plus the fallback `screenshots/<shot>` (2809, `ws/daemon.screenshot` continuity).
- Roots: caller and process CacheRoot plus every HOME `~/.cache/<DefaultCacheDirName>`, so both roots stay guarded when `WS_CACHE_HOME` relocates the cache (2810); the dashboard state dir and each cache root's state dir; literal and resolved spellings; longest match wins, a state root wins ties.

T0: no tool schema, argument, store-shape or tool-surface change; refusals use existing error paths. Placement in `internal/mcp` per (2807).

Verification (from `agents-plugin-tool`, Go commands under `env -u WS_RSRC_DEV_CHECKOUT -u WS_MCP_NAMESPACE`, after `python3 agents-plugin-tool/scripts/generate-package-assets.py`):

- `go build ./...`: pass at `a0a8b8365b` and at `1c5f026982`.
- `go vet ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsstate/... ./internal/wssensitive/...`, plus `GOOS=windows` and `GOOS=linux go vet ./internal/mcp/...`: pass, 0 warnings.
- Focused selector `TestFSCacheGuard|TestFS|Glob|Grep|Gitignore|Credential|Import|Image|ReaderPool|Composer|Stop|Frontier|Deadline`, normal and `-race`, at `1c5f026982`: 147 top-level tests and 479 pass events, 1 Windows-only skip, 0 warnings.
- `go test -race -count=1 -timeout=40m ./internal/mcp/...` at `1c5f026982`: one failure, `TestModelFileToolsKeepDaemonStateReadOnly` (stale expectation, fixed in `9820f66a0a`); `toolgen` pass; no race warnings or panics. After the fix: that test passes under `-race -count=3`, the other 13 tests in `server_fs_write_test.go` pass under `-race`, and native and Windows vet pass.
- `go test -race ./internal/wsstate/...`: pass. `./internal/wssensitive/...`: no tests. `./internal/wsdashboard/...`: 6 failures unaffected by this change, since the range has no dashboard or frontend diff and the package does not import `internal/mcp`. Deterministic: `TestBoardJSONGoldenParity`, `TestClaudeImportListPreviewAndValidation`, `TestAssembleDashboardScriptsUTF16SourceMap`, and `TestDevLiveRigStudioErrors` (generated `companion-rig-studio-author.mjs` missing). Flaky, both passing 3/3 when run alone: `TestCompanionBrainUnreadRailSSE` (fixture DATA RACE, `companion_brain_unread_test.go:190` vs `lock_history.go:146`) and `TestSessionStampFoldsContactLapseFromMemory`.
- Review: code-review-lite and code-review-performance over `b96172c7c4..a0a8b8365b`; both Important findings were fixed in `1c5f026982`.

Decisions:

- `fsCheckOpened` takes a narrow `CheckOpened` interface, so `whiteboard_read_referenced.go` keeps credential-only protection and is untouched.
- Windows only: relative segments are lowercased before classification (case-insensitive filesystem). Other hosts compare artifact names and reply IDs exactly and fail closed.
- `OpenedPath` is captured right after a directory handle passes its check, before `.gitignore` reads replace the remembered handle.
- A missing name under a link into a guarded root is judged at its deepest existing ancestor, so missing paths reveal no existence oracle.

Residual: (2812) read-only `ws/exec.shell` can still read CacheRoot contents. This ticket does not close that path; it is routed to the lead. Pre-existing and unrelated: `GOOS=freebsd go vet` fails in `internal/wsholdergo`.
