---
title: Claude CLI --mcp-config 0600 임시 파일 기반 세션 베어러 토큰 전달 및 환경변수 제거
related:
  261226-feat-session-token-carrier-codex-http-headers-and-claude-probe: predecessor Codex static http_headers implementation and Claude 2.1.358 feasibility probe
  261226-bug-ws-mcp-pi-token-hardening-and-allowlist: related worker capability token hardening and deferred live-session-view masking boundary
  261226-feat-ws-prepare-timeout-and-config-foundation: shared edit surface on claude.go:573-598 and claude_lead_plugins.go:43-68 (orthogonal timeout field; build ws HTTP server entry in one shared helper)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 20e9452b45884f75
sage-review-completeness-reviewed: 20e9452b45884f75
promoted: 2026-12-27
---

# Carry Claude CLI MCP Session Bearer via Private 0600 --mcp-config File

## Background

Today, Claude CLI sessions launched by `wsagent` receive the MCP HTTP session bearer through child environment variables (`WS_MCP_SESSION_URL` and `WS_MCP_SESSION_TOKEN` injected by `mcpSessionEnv` in `agents-plugin-tool/internal/wsagent/mcp_session.go:1126-1134`) referenced from inline `--mcp-config <json>` headers (`agents-plugin-tool/internal/wsagent/claude.go:468-497,573-598,801-842`; lead path in `agents-plugin-tool/internal/wsagent/claude_lead_plugins.go:43-68`, called from `claude.go:186`). Because the bearer sits in the child environment, native Bash commands executed by Claude can read `WS_MCP_SESSION_TOKEN` directly.

In predecessor ticket `261226-feat-session-token-carrier-codex-http-headers-and-claude-probe` (merged as `62d4a8c8e6`), dedicated Codex launches moved to version-gated static `http_headers` (`codex.go:115-146,182-220,507-512`), and a controlled Claude Code `2.1.358` probe (synthetic tokens, loopback MCP, mock Anthropic API, isolated `HOME`/`CLAUDE_CONFIG_DIR`/untrusted `cwd`) verified that passing a private `0600` JSON file via `--mcp-config <path>` with a static `headers.Authorization: Bearer <token>` entry:

- requires no folder trust (unlike project `.mcp.json`),
- keeps the token out of `env`, `argv`, `stdout`/`stderr`, and native Bash,
- requires zero helper subprocesses and zero resident processes,
- continues succeeding across `mcp_reconnect` (4/4 verified) using the in-memory header even after the file is unlinked immediately following `system/init`.

Owner decision `(9679)=a` selected this scoped follow-up ticket to implement the `--mcp-config` `0600` file carrier, immediate post-init deletion, Windows ACL protection, and minimum Claude CLI version gating.

## Decisions

- **(7751)=a (Owner confirmed 2026-12-26):** Remove session bearer tokens from agent child environments where feasible; probe Claude before choosing a carrier rather than adding a per-session proxy.
  - **Rejected:** Immediate stdio-to-HTTP proxy for Claude (`b` — adds one resident process per conversation, violating `ai-docs/manuals/performance.md` Rule 6, and still needs an out-of-band token source); accepting residual child-env exposure permanently (`c`).
- **(9679)=a (Owner confirmed 2026-12-27):** Implement a scoped follow-up using a private `0600` temporary JSON file passed via `--mcp-config <path>` with static `headers.Authorization`, immediate deletion after `system/init` (and on close/failure/startup cleanup), Windows ACL validation, and minimum Claude CLI version gating, while removing `WS_MCP_SESSION_TOKEN` from Claude's child environment.
  - **Rejected:** `headersHelper` (`b` — executes a helper subprocess per call / on `401` and introduces cross-OS shell-quoting complexity); deferring Claude indefinitely and keeping only the Codex change (`c`).
- **Scope boundary (inherited from `261226-feat-session-token-carrier-codex-http-headers-and-claude-probe`):** Live-session-view masking stays out of scope (tracked separately after Phase 3 of `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`). Compatibility is `T0` against `v0.56.2` (internal launch plumbing only; no MCP wire, persistent-store, or manifest schema changes).
- **(9698)=ok (Owner confirmed 2026-12-27 12:41 KST; announced):** Keep this as a standalone `feat` ticket, `261227-feat-claude-mcp-config-0600-session-token-carrier`, with compatibility tier `T0` against `v0.56.2` for internal launch plumbing only.
- **(9699)=ok (Owner confirmed 2026-12-27 12:41 KST; technical):** Apply the `--mcp-config <0600-file>` static-header carrier and `WS_MCP_SESSION_TOKEN` child-environment omission to both Claude worker launches (`claude.go`) and Claude lead launches (`claude_lead_plugins.go`), while the lead remains non-strict for user MCP server loading. The temporary config file is unlinked on `system/init`, child exit/close, start failure, and daemon startup orphan sweep.
  - **Rejected:** A worker-only rollout; it would leave hosted Claude lead sessions' native Bash able to read `WS_MCP_SESSION_TOKEN`.
- **(9700)=ok (Owner confirmed 2026-12-27 12:41 KST; technical):** Probe and cache the Claude CLI binary version before launch, gate the file carrier on a verified minimum of `>=2.1.358` (or a lower version if verified during implementation), and use a clean fallback to the existing `WS_MCP_SESSION_TOKEN` environment-variable carrier when the CLI is older or version probing fails.
  - **Rejected:** Unconditionally passing `--mcp-config` without a version gate; that could break older local Claude CLI installations instead of preserving the environment-variable fallback.
- **(9701)=ok (Owner confirmed 2026-12-27 12:41 KST; technical):** Create the per-session temporary config file with POSIX chmod-before-write `0600`, an in-process Win32 current-user-only DACL (without an `icacls` subprocess), and a startup orphan-file sweep.
  - **Rejected:** Spawning an `icacls` subprocess or relying on the default umask; neither provides the required cross-platform, in-process ownership guarantee.
- **(9702)=a (Owner confirmed 2026-12-27 12:41 KST; policy):** Promote this ticket to `ready/` via `ticket-handler` now. This edit leaves the file in `todo/` for that handler's Sage review, `populate-facts`, and status move.
- **(9706) [technical, auto-confirmed]:** Fail closed (refuse the launch with a token-free diagnostic) when a supported Claude CLI fails temp-directory symlink/ownership validation, private file creation, write, or Windows DACL setup, keeping the `WS_MCP_SESSION_TOKEN` env fallback strictly scoped to `<minVersion` or failed/unparseable version probes per `(9700)`. On unlink failure (e.g., transient lock), emit a token-free diagnostic without killing the running session and retry on `Close()`/`finish()` and startup orphan sweep.
  - **Rejected:** Silently falling back to `WS_MCP_SESSION_TOKEN` on directory/ACL/write errors, which would silently re-expose the bearer in child env for supported CLIs.
- **(9707) [technical, auto-confirmed]:** Store per-session temp config files in a dedicated private subdirectory under `r.opts.Dir` (scoped per daemon/runner instance so sibling daemons never collide) and tag each filename with the runner's per-instance nonce (`r.instance`, `runner_startup.go:102`). Unlink on the earliest verified post-read signal: `system/init` for workers, and either the `initialize` control response (after confirming via synthetic loopback probe that Claude has already loaded `--mcp-config` before answering `initialize`) or `system/init` for leads, plus `startChild` failure, child exit, and `Close()`. Run the startup orphan sweep inside `r.opts.Dir`'s temp-config subdirectory on both the no-holder early return (`runner_startup_run.go:338-344`) and the holder-reconciliation path, skipping files tagged with the current `r.instance` so fresh launches during a plain `Runner.Start` holder scan are never deleted prematurely.
  - **Rejected:** A shared per-user global temp directory (cross-daemon sweep collision risk), skipping detached held-child leftovers indefinitely, or an un-tagged sweep that races fresh launches under plain `Runner.Start`.
- **(9708) [technical, auto-confirmed]:** Parameterize the version probe/cache helper (parser, minimum version, and token-free log text) rather than calling Codex-specific `supportsCodexStaticHeaders`/`codexShardVersionOK` unchanged; parse Claude's real `"2.1.358 (Claude Code)"` output format per `catalog.go:321` and keep holder reattach unprobed per `45ad705ef1`.
  - **Rejected:** Calling `supportsCodexStaticHeaders` verbatim, whose Codex parser rejects `"2.1.358 (Claude Code)"` and would silently force Claude onto the env fallback.
- **(9709) [technical, auto-confirmed]:** Omit both `WS_MCP_SESSION_TOKEN` and `WS_MCP_SESSION_URL` from Claude's child environment in file-carrier mode (matching `codexEnvForCarrier`; Claude reads `spec.MCPSession.URL` directly from JSON and `mcpHelloForOS` strips both at `mcp_session.go:1076-1077,1084-1085`), keeping `mcpSessionEnv` only on the env-carrier fallback path.
  - **Rejected:** Retaining `WS_MCP_SESSION_URL` in file-carrier mode when no Claude runtime caller reads it.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Process budget (`performance.md` Rule 6):** Zero helper subprocesses and zero resident proxy processes per session; Windows ACL setup must use in-process Win32/Go syscalls rather than spawning external binaries.
- **Security & threat boundary:** Same-user filesystem reads during the file lifetime prior to unlink are acknowledged residual risk (minimized by a daemon-scoped private subdirectory under `r.opts.Dir`, `0600`/user-only DACL, and immediate unlink on post-read signal, close, failure, and startup orphan sweep; note that an idle lead prior to its first turn—or a lead detached before init via `stream.go:664-676`—retains its file until the earliest verified post-read signal such as `initialize` response/`system/init` or the next daemon startup sweep). Never pass the raw token in `argv`, never log the file contents or token, enforce symlink/ownership checks on the temp config directory, and fail closed on guard/write/ACL errors per `(9706)`.
- **Compatibility (`release-compatibility.md`):** `T0` against `v0.56.2` (internal launch plumbing only; update `release-compatibility.md` table if required during implementation).
- **Test hygiene (`testing.md`):** Deterministic condition waits (`wstestutil.Wait*`, channels/barriers; zero raw positive sleeps/timeouts), synthetic loopback tokens only (never real Claude account/API turns), targeted `go test -race -run '^<touched-tests>'`, and Windows parity via `TestWindowsTestStaticGuards` plus Windows ACL verification.

## Prior Decisions

- 261226-feat-session-token-carrier-codex-http-headers-and-claude-probe (2026-12-27, Result): "--mcp-config accepts a JSON file path (0600) containing headers.Authorization... Survives unlink across mcp_reconnect" — bearing: supports
- e702b0169c (2026-12-27, commit): "StartSpec now receives the runner's shardVersions cache and shardLog on all !attach starts (runner_create.go) so holderless/silent report workers share the runner cache and log" — bearing: supports
- f9e00a1f4e (2026-12-27, commit): "Route eligibility through LifecyclePolicy.WSToolLossRecovery in backend_policy.go with harness-neutral JSON field names (ws_tool_loss) to preserve TestCommonCodeHasNoHarnessNameBranch." — bearing: constrains
- 45ad705ef1 (2026-12-16, commit): "Keep dedicated modes and reattach independent of the CLI version probe. Fingerprint the actual executable and any script and shim with file identity, size and mtime" — bearing: constrains
- 00e68753a0 (2026-11-18, commit): "startLead cannot return early there (c.spawning is already set and the deferred registration write runs only after startBackend), so the cause rides the spec to the backend's refusal." — bearing: constrains
- 4e8add8d30 (2026-11-17, commit): "Decision 12 mechanism chosen by probe on Claude Code 2.1.326: --strict-mcp-config drops every plugin/user/claude.ai server (rejected); a variant without mcpServers plus --mcp-config renames the server" — bearing: constrains
- 85b9da5fd1 (2026-11-08, commit): "Claude emits system/init only per user turn, so the init check runs at the first turn's init and kills the child on mismatch" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent/claude.go, claude_lead_plugins.go, claude_events.go, stream.go, runner_startup_run.go, new temp-config and version-probe helpers, and internal/wsagent/*_test.go |
| scope.surface | internal | carrier selection, Claude version probe cache, 0600/ACL temp-file writer, unlink hooks, and startup sweep stay unexported inside package wsagent (reusing existing internal/wsprivfile) |
| scope.new_public_symbol | no | no exported functions, methods, or package symbols are added |
| scope.new_type_contract | no | T0 internal launch plumbing only; no MCP wire, persistent-store, or manifest schema changes |
| scope.test_surface | new-files | new unit, lifecycle, and Windows DACL tests (including //go:build windows test) plus updates to existing env-carrier tests (mcp_session_test.go, claude_lead_plugins_test.go, claude_test.go) |
| complexity.reuse_points | confirmed | internal/wsprivfile/wsprivfile_{other,windows}.go (CreateExclusive, BuildOwnerOnlyDACL), codex_shard_version.go:22-176 (shardVersionCache, codexShardIdentity), prelaunch_version_probe.go:64-331, internal/wscred/private_file_windows.go:19-61,129-137, record.go:486-512 |
| complexity.side_effect_risk | high | creates and unlinks credential-bearing temp files on disk per fresh Claude launch, adds startup orphan-file sweep, and modifies both worker and lead launch/env plumbing across Unix and Windows |
| risk.correctness | high | carrier selection, --mcp-config file lifecycle, reattach/reconnect paths, and env scrubbing must agree across worker and lead launches or Claude sessions lose ws tools or leak temp files |
| risk.fit | moderate | must preserve harness-neutral common code (TestCommonCodeHasNoHarnessNameBranch), lead non-strict MCP loading, and zero-subprocess performance.md Rule 6 process budget |
| risk.test | high | existing tests pin inline --mcp-config and EnvMCPSessionToken/EnvMCPSessionURL (mcp_session_test.go, claude_lead_plugins_test.go, lead_fake_test.go); Windows DACL and TestWindowsTestStaticGuards require cross-platform verification |
| risk.security_or_contract | high | bearer credential carrier on disk requiring 0600/Win32 owner-only DACL, symlink/ownership checks, zero token in argv/logs, and immediate post-init unlink |

## Phases

### Phase 1: Private 0600/ACL --mcp-config carrier, version-gated fallback, and unlink lifecycle

1. **Claude CLI version gate & carrier selection (`internal/wsagent/claude*.go`):** Mirror the Codex carrier-selection pattern (`codex.go:182-220`; probe/cache helpers in `codex_shard_version.go:22-176`, `codex_shard.go:108-188`, `runner_create.go:484-490`, alongside `prelaunch_version_probe.go:64-331`) by parameterizing the version parser, minimum version, and token-free fallback log text per `(9708)` so Claude's `"2.1.358 (Claude Code)"` output parses cleanly (`catalog.go:321`) while keeping holder reattach unprobed (`45ad705ef1`). When a fresh launch meets the verified minimum version, select the private `--mcp-config <file>` static-header carrier and omit both `WS_MCP_SESSION_TOKEN` and `WS_MCP_SESSION_URL` from Claude's child environment per `(9709)`. When the CLI is older or unparseable, fall back cleanly to the existing inline `--mcp-config` + `mcpSessionEnv` carrier with a clear token-free diagnostic log.
2. **Private 0600 / Windows-ACL temporary config file writer & orphan sweep:** Implement a dedicated helper in `internal/wsagent/` that creates a per-session private temporary JSON file (tagged with `r.instance`, `runner_startup.go:102`) in a dedicated subdirectory under `r.opts.Dir` per `(9707)` containing the `ws-mcp` HTTP server entry with static `headers.Authorization: Bearer <token>` (supporting both worker `--strict-mcp-config` and lead non-strict `claudeLeadMCPArgs` paths). Build the `ws` HTTP server entry in one shared helper so fields added by `261226-feat-ws-prepare-timeout-and-config-foundation` reach both the file carrier and the inline fallback, and update the outdated comment at `claude.go:588-591`. Enforce symlink-safe per-user private directory checks, POSIX `0600` mode set before writing sensitive bytes (reusing `internal/wsprivfile/wsprivfile_{other,windows}.go` `CreateExclusive`/`BuildOwnerOnlyDACL`, `internal/wscred/private_file_windows.go:19-61,129-137`, or modeled on `record.go:486-512`), and an explicit current-user-only Windows DACL in-process (zero subprocess spawns), failing closed with a token-free diagnostic on guard/create/write/DACL errors per `(9706)`. On daemon/manager startup (`Runner.Start`/`StartForPublication` -> `startWithServing` in `runner_startup.go:125-151`, `runner_startup_run.go:16-412`, invoked from `wsdashboard/daemon_start.go:940-941`), sweep leftover files in `r.opts.Dir`'s temp-config subdirectory on both the no-holder early return (`runner_startup_run.go:338-344`) and the holder-reconciliation path, skipping files tagged with the current `r.instance` per `(9707)`.
3. **Deterministic unlink lifecycle:** Hook the Claude child stream lifecycle (`claude.go`, `claude_events.go:77-124`, `stream.go:130-158,446-471,629-659`, `backend.go:894-925`) so the temporary config file is unlinked idempotently on the earliest verified post-read signal (`system/init` for workers; `initialize` control response—after verifying via synthetic loopback probe that Claude has already loaded `--mcp-config`—or `system/init` for leads per `(9707)`), as well as on `startChild` failure, child exit, and `Close()` (reattach replays init and starts no fresh process/file). Log a token-free diagnostic on unlink failure without killing an active session per `(9706)`. Preserve reconnect compatibility (no re-creation needed unless a fresh process launch occurs, where a new temp file is written and unlinked).
4. **Verification:** Add unit and targeted `-race` tests in `internal/wsagent/` covering:
   - Version-gate selection and env-var fallback using Claude's real `"2.1.358 (Claude Code)"` format (supported version, older version, unparseable/missing probe output, plus unprobed reattach), verifying `WS_MCP_SESSION_TOKEN` and `WS_MCP_SESSION_URL` are absent from child env in file-carrier mode and present only in fallback mode, and token is never present in `argv`.
   - Worker (`--strict-mcp-config`) and lead (non-strict) `--mcp-config <path>` file contents, POSIX `0600` permissions, Windows DACL enforcement (`//go:build windows` / platform test verifying owner-only access without `icacls.exe`), fail-closed symlink/ownership/create/DACL errors (no silent env fallback, token-free diagnostic), and startup orphan-file sweep scoped to `r.opts.Dir` (including detach-before-init followed by restart, no-holder startup path, and a fresh launch concurrent with holder scan preserving `r.instance`-tagged files).
   - Lifecycle unlink on `system/init` / lead post-read signal, start error, and `Close()` (idempotent, unlink error diagnostic without killing session, zero leaks, deterministic barrier synchronization under `-race`).
   - Update existing env-carrier-pinning tests where needed (`mcp_session_test.go:220-295,356-455`, `claude_lead_plugins_test.go:139-162`, `lead_fake_test.go:1332`).
   - Run `go vet ./internal/wsagent/...`, targeted `go test -race ./internal/wsagent -run '^TestClaude.*'` (note: `^TestClaude.*` currently matches 189 tests across 50 files; narrow to touched/carrier tests if needed per `policy.worker-race-test-scope`), and `TestWindowsTestStaticGuards` (`internal/wstestutil/wstestutil_test.go:206-220`, plus Windows host verification via ThinkPad if needed during execution).
