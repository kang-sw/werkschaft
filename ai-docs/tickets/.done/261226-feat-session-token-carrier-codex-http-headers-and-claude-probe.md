---
title: "전용 Codex 정적 http_headers 전환 및 Claude 세션 토큰 우회 탐색 ((7751))"
blocked-by:
  - 261226-bug-ws-mcp-pi-token-hardening-and-allowlist
related:
  261214-feat-codex-app-server-multiplexer: introduced codex-cli >=0.177.1 version probe and per-thread static http_headers for sharded Codex
  261222-feat-v056-codex-mux-default-on: preserved >=0.177.1 version gate for Codex multiplexer
  261226-bug-ws-mcp-pi-token-hardening-and-allowlist: parent worker-token hardening ticket (Phase 1 sets WS_MCP_WORKER on dedicated launches; Phase 3 owns transcript redaction; general live-session-view masking is deferred separately)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7912f8758b5b196e
sage-review-completeness-reviewed: 7912f8758b5b196e
promoted: 2026-12-26
completed: 2026-12-27
---

# Dedicated Codex Static `http_headers` Carrier and Claude Session-Token Feasibility Probe ((7751))

## Background

During the `WS_MCP_PI_TOKEN` hardening investigation (`261226-bug-ws-mcp-pi-token-hardening-and-allowlist`), we verified which hosted harness processes still expose `WS_MCP_SESSION_TOKEN` in their OS process environment (making it readable to native shells spawned by the harness):

- Shared Codex, shared AGY/ACP, shared Pi RPC, and Werk already avoid exposing `WS_MCP_SESSION_TOKEN` in the OS environment.
- **Dedicated (1:1 non-sharded) Codex** currently copies `spec.MCPSession.Token` into `WS_MCP_SESSION_TOKEN` (`codexEnv`, `agents-plugin-tool/internal/wsagent/codex.go:114-133`; `CodexBackend.Start`, `:168-190`) and emits `bearer_token_env_var = "WS_MCP_SESSION_TOKEN"` whenever `spec.Holder.shardKey == nil` (`codexThreadConfigWithDisabledMCP`, `codex.go:433-466`). Meanwhile, the codebase already has a `>=0.177.1` Codex CLI probe and binary-identity cache (`codexShardMinimum = 0.177.1`, `probeCodexShardVersion`, `shardVersionCache.supportsCodexShard`, `codex_shard_version.go:21-145`) used to gate sharded static `http_headers.Authorization`.
- **Dedicated Claude** emits an HTTP MCP config with `Authorization: Bearer ${WS_MCP_SESSION_TOKEN}` (`claudeMCPConfig` / `claudeHTTPServer`, `agents-plugin-tool/internal/wsagent/claude.go:572-597`) and overlays `WS_MCP_SESSION_URL` + `WS_MCP_SESSION_TOKEN` via `mcpSessionEnv` before `startChild` (`claude.go:819-841`; `mcp_session.go:43-51,1082-1090`). The whole MCP config is passed as an argument (`--mcp-config`, `claude.go:495`), so a literal token there would show in argv. No `headersHelper` integration or Claude-specific stdio-to-HTTP proxy exists in the repository today. The Claude docs describe `headersHelper` (recorded in `261120-research-ws-daemon-supervision-http-attach`), and the installed Claude Code `2.1.358` binary contains it, including a "headersHelper not run" message for folders without accepted trust. Its behavior in a hosted launch has not been tested.

Note on residual blast radius: even when a native shell reads `WS_MCP_SESSION_TOKEN`, `/mcp/session` still enforces caller binding, `allowedTools`, and permission admission. Therefore dedicated Codex can be cleaned up immediately at low risk (T0), while Claude warrants a bounded feasibility probe before committing to an extra proxy process or auth-helper architecture.

### Verified echo behavior

Measured on 2026-12-26 with `codex-cli 0.180.0` on macOS, using a synthetic token, an isolated `CODEX_HOME`, and a loopback MCP server. `thread/start` carried the token in static `http_headers`, and the MCP server received the correct bearer. The token did not appear in stdout, stderr, or any file under the isolated home, with `RUST_LOG` unset, `debug` and `trace`, both when the MCP server accepted the connection and when it answered 401. Logging was active: stderr held 586,552 bytes at `debug` and 754,674 at `trace` with the accepting server, and 347,290 and 406,339 with the 401 server. Not measured: `thread/resume` of a saved thread, a model turn, Windows, and versions `0.177.1` to `0.179.x`.

### Explicit Scope Split: Live Session View Masking

Code inspection confirmed that general live-session-view masking lives in `agents-plugin-tool/internal/wslive/text.go` (`ScrubSessionKeys`, `:143-156,221-232`), `agents-plugin-tool/internal/mcp/dashboard_mailbox_memo.go` (`readMailBodiesMemo`, `:305-343`), `agents-plugin-tool/internal/mcp/live_snapshot_intake.go` (`mailRingLines`, `:744-763`), and `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go` (`:59-63,99-103`), whereas transcript read/search (`wsdashboard/transcript_host.go`) is already owned by Phase 3 of `261226-bug-ws-mcp-pi-token-hardening-and-allowlist` (which explicitly marks general live-session-view masking out of scope at `:189-193`). Because live-session-view masking does not touch `codex.go`/`claude.go` or session-token carrier plumbing, it is explicitly out of scope here and belongs in a separate small follow-up ticket after Phase 3's `wsredact` live-token lookup lands.

## Decisions

- **Owner `(7751)=a` (2026-12-26, verbatim `7751,7752=a`) — Dedicated Codex static `http_headers` with `>=0.177.1` env fallback + bounded Claude feasibility probe:**
  - Switch dedicated (1:1 non-sharded) Codex launches to per-thread static `http_headers.Authorization = "Bearer <token>"` and omit `WS_MCP_SESSION_TOKEN` from the Codex OS process environment when the Codex CLI binary is verified `>=0.177.1`.
  - Fall back transparently (`T0`) to `bearer_token_env_var = "WS_MCP_SESSION_TOKEN"` plus OS env injection when Codex CLI is `<0.177.1`, version is unknown, unparseable, command execution fails, or `--version` times out.
  - For Claude, perform a bounded feasibility probe of `headersHelper` and minimal stdio-to-HTTP proxy options first (with an explicit stop condition) rather than unconditionally building a Claude proxy in this ticket.
  - *Supersedes* two earlier choices for dedicated launches: `45ad705ef1` ("Keep dedicated modes and reattach independent of the CLI version probe") and `261214-feat-codex-app-server-multiplexer` (keep `bearer_token_env_var` on 1:1 launches). Reattach stays independent of the probe.
  - *Rejected:* `(7751)=b` (build a Claude stdio-to-HTTP proxy unconditionally now); `(7751)=c` (skip investigating Claude altogether and accept residual env exposure without probing `headersHelper`/proxy).

- **(9420) [technical, confirmed]** Generalize `shardVersionCache` (`codex_shard_version.go:21-145`) into one Codex `>=0.177.1` capability probe for sharded and dedicated launches. Keep the 5 s `--version` timeout, the 4096-byte output cap, the `codexShardIdentity` stat-hash key, and the 64-entry bound.
  - *Rejected:* a second version probe in `codex.go`, which would repeat the subprocess cost.
- **(9421) [technical, confirmed]** On fallback (`<0.177.1`, or an unknown or unparseable version), log one daemon warning per completed probe of a binary identity through the existing log writer (`c.r.opts.Log`, passed as `h.shardLog`).
  - *Rejected:* a chat banner on every turn, which is noise; refusing the launch, which breaks T0.
- **(9422) [technical, confirmed]** With static `http_headers` active, omit `WS_MCP_SESSION_TOKEN` from the OS process environment and pass `Authorization: Bearer <token>` only in the JSON-RPC thread config, never in argv or a file. Keep `bearer_token_env_var` and the `codexEnv` injection when the version check is false or unknown.
- **(9423) [technical, confirmed]** Phase 2 is a bounded probe with the stop condition written in that phase. It never changes Claude's launch path.
  - *Rejected:* implementing a proven mechanism in this ticket, because that needs Owner approval.
- **(9425) [technical, dropped]** *Rejected:* keeping the environment carrier when `RUST_LOG` enables trace logging. `codex-cli 0.180.0` did not print the bearer at `RUST_LOG=trace`, so the exception has no measured reason and would narrow `(7751)=a`.
- **(9426) [technical, auto-confirmed]** Add no output masking to dedicated Codex launches. Rely on the measured absence of an echo (see "Verified echo behavior") and on a live regression check in Phase 1. Shards do mask the bearer (`internal/codexshard/wire.go:118-260`), and that stays.
  - *Rejected:* porting the shard scrubber. The holder keeps raw child output before the daemon sees it, so masking would need a holder-side filter plus the pre-mask steer identity of `646ad176db`, for an echo that was not observed.
- **(9427) [technical, auto-confirmed]** A timed-out or failed `--version` stays cached as unsupported until eviction, a binary change, or a daemon restart, as it does for shards today. Launches in that period use the environment carrier, which is today's behavior.
  - *Rejected:* retrying after a timeout, which could delay every launch by the full timeout on a slow machine.

## Constraints

- **Compatibility (`ai-docs/manuals/release-compatibility.md`):** T0 transparent against `v0.56.2` (`compat row reserved: 117, final number and marker set at integration`). Internal harness launch plumbing only; no MCP wire, persistent store, or manifest schema change.
- **Sequencing:** `blocked-by: 261226-bug-ws-mcp-pi-token-hardening-and-allowlist` because Phase 1 of that ticket modifies dedicated Codex and Claude launch env plumbing (`codex.go`, `claude.go`). Re-read the cited lines after it lands.
- **Performance (`ai-docs/manuals/performance.md`):** Preserve bounded 64-entry version-probe cache (no per-turn subprocess spawn); Phase 2 Claude evaluation must account for Rule 6 resident-process budget before proposing any per-session proxy process.
- **Testing (`ai-docs/manuals/testing.md`):** Follow unified waits and `policy.worker-race-test-scope` (targeted tests on `./internal/wsagent`; no unfiltered mega-package `-race`). Use synthetic tokens only, in unit tests and in the Phase 2 probe.
- **Threat boundary:** as in `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`, this reduces accidental exposure (`env` dumps, logs, transcripts). It is not a sandbox against a process of the same user.
- **Out of scope (9424, deferred):** live-session-view masking (`wslive/text.go`, `mcp/dashboard_mailbox_memo.go`, `mcp/live_snapshot_intake.go`, `wsdashboard/pageview_conversation.go`). It belongs in a separate follow-up ticket after Phase 3 of `261226-bug-ws-mcp-pi-token-hardening-and-allowlist` lands.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 45ad705ef1 (2026-12-16, commit): "Keep dedicated modes and reattach independent of the CLI version probe." — bearing: contradiction-candidate
- 261214-feat-codex-app-server-multiplexer (2026-12-16, Decisions): "replacing `bearer_token_env_var` on sharded launches while keeping `bearer_token_env_var: WS_MCP_SESSION_TOKEN` unchanged on 1:1 launches" — bearing: contradiction-candidate
- 261225-feat-agy-prelaunch-version-probe-cutover-gate (2026-12-25, Decisions): "Gate pre-launch `--version` probing behind an explicit per-harness registration capability (enabled for AGY only in `agy.go`;" — bearing: constrains
- a6754659de (2026-11-20, commit): "Applied filtering before explicit child overlays so hosted lead identity, Codex MCP tokens, Pi worker identity, and backend credentials remain authoritative." — bearing: constrains
- 261115-feat-ws-hosted-codex-adapter-contract (2026-11-17, Result): "(3) HTTP MCP injection: `thread/start` / `thread/resume` `config.mcp_servers.<name> = {url, bearer_token_env_var, required: true}`." — bearing: constrains
- 261117-feat-ws-harness-capability-catalog (2026-11-17, Result): "32 random bytes (hex) per process start; a new start voids the previous one; process end, close and a failed start void it (`revokeToken`)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent codex.go, codex_shard.go, codex_shard_version.go, mcp_session.go comment, their tests, ai-docs/manuals/codex-integration.md |
| scope.surface | internal | CodexBackend.Start, codexEnv, codexThreadConfigWithDisabledMCP, shardVersionCache are all inside package wsagent |
| scope.new_public_symbol | no | the probe, cache and carrier choice stay unexported |
| scope.new_type_contract | no | no record, wire or config shape changes |
| scope.test_surface | existing | codex_shard_version_test.go, codex_shard_test.go, codex_lead_test.go, codex_worker_test.go, worker_env_test.go |
| complexity.reuse_points | confirmed | shardVersionCache, codexShardIdentity, codexShardEnv, the sharded http_headers branch at codex.go:462-466 |
| complexity.side_effect_risk | moderate | every fresh dedicated Codex launch gains a cached version probe and a new auth carrier |
| risk.correctness | moderate | env and thread config must agree on one carrier or the session starts without ws tools |
| risk.fit | moderate | reuses the sharded carrier and cache, but dedicated output does not pass the shard router's bearer scrub; see (9426) |
| risk.test | moderate | several tests pin the environment carrier, and Codex stand-ins now receive a --version call |
| risk.security_or_contract | high | bearer credential handling |

## Phases

### Phase 1: Dedicated Codex Static `http_headers` With `>=0.177.1` Version-Gated Env Fallback

1. **Shared version capability helper (`codex_shard_version.go`, `codex_shard.go`, `codex.go`):**
   - Generalize the `>=0.177.1` version probe and stat-identity cache so dedicated `CodexBackend.Start` can query static-header support without sharding enabled.
   - Probe only a fresh launch that has an `MCPSession` and did not get a shard. Ephemeral and web-research launches have no `MCPSession`.
   - A reattach (`spec.Holder.id != ""`) must not probe. It starts no process and sends no thread config, so the running process keeps the carrier it was launched with. The environment that `Start` builds there only feeds `session.Started`, and `mcpHello` removes the token from it (`mcp_session.go:1030-1042`). Leave that path as it is.
   - If the command path is not absolute, or `codexShardEnv` resolves no home, treat support as unknown: use the environment carrier, log the warning once for each such launch, and start no probe. An unresolved home must not be cached as the result for that binary, because another launch may resolve it. Never run the probe with a nil environment, since the child would then inherit the daemon's.
   - Run the probe as the shard path does: the resolved executable and optional shim script without `app-server` or `-c` arguments, a neutral working directory, and an environment without `WS_MCP_*` (`codexShardEnv`, `codex_shard.go:69-101`). The `--version` child must never receive the token.
   - The first launch per binary identity waits for the probe, at most 5 s plus the 1 s `WaitDelay`. Later launches use the cache. If the start context is canceled during the probe, return the cancellation instead of falling back, and leave the canceled probe uncached, as the cache does today.
   - Log per (9421) for `<0.177.1`, an unknown or unparseable version, a command error, or a timeout. The current text names the multiplexer and "a dedicated process" (`codex_shard_version.go:114`), so reword it to fit both launch kinds. Never log the probe output. A launch that falls back from the shard path to the dedicated path produces one warning, not two. Silent report workers have an `MCPSession` but no holder (`runner_process.go:585-587`, `:626-631`), so pass them the runner's log and cache instead of the package-level `directCodexVersions`.
2. **Dedicated Codex launch config and env scrubbing (`codex.go`):**
   - Decide the carrier once per launch, and use that one result for both the process environment and the thread config.
   - When the probe verifies `>=0.177.1`, omit `WS_MCP_SESSION_TOKEN` from `codexEnv` and emit `http_headers.Authorization = "Bearer <token>"` in `codexThreadConfigWithDisabledMCP` even when `spec.Holder.shardKey == nil`. This includes board-explorer and Rig Studio launches, which stay dedicated.
   - When the probe returns false or unknown, retain `WS_MCP_SESSION_TOKEN` in `codexEnv` and `bearer_token_env_var = "WS_MCP_SESSION_TOKEN"` in the thread config.
   - Keep the `WS_MCP_WORKER=1` marker that `261226-bug-ws-mcp-pi-token-hardening-and-allowlist` Phase 1 adds to dedicated worker environments (pending `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`).
   - Never write the token to argv or to a disk file. The verification below covers both.
   - Update the text that describes the old carrier: the comments at `codex.go:114-117` and `mcp_session.go:38-41`, and the per-thread injection line in `ai-docs/manuals/codex-integration.md` (`## App-Server Protocol`).
3. **Verification:**
   - Unit tests in `agents-plugin-tool/internal/wsagent/` covering: (a) dedicated Codex with `>=0.177.1` -> static `http_headers.Authorization` present, `bearer_token_env_var` absent, `WS_MCP_SESSION_TOKEN` absent from child OS env; (b) dedicated Codex with `<0.177.1` -> fallback to `bearer_token_env_var` + `WS_MCP_SESSION_TOKEN` in child OS env + single diagnostic warning logged; (c) unknown/unparseable/failing/timeout `--version` -> identical safe fallback + single diagnostic warning; (d) sharded Codex behavior unchanged; (e) board-explorer and Rig Studio launches, which add `-c` flags -> static headers, and probe argv without those flags; (f) reattach, ephemeral and web-research launches -> no probe, and a reattached session still resolves its ws tools whichever carrier it was launched with; an unresolved command path or home -> no probe, environment carrier, warning; (g) a second launch of the same binary -> no second probe; (h) the probe child's environment has no token; (i) cancellation during the probe -> start fails, no fallback launch.
   - Update the tests that pin the environment carrier for dedicated launches: `codex_shard_test.go:122-135`, `codex_lead_test.go:70`, `:423`, `:434-436`, `:447`, the stand-in in `codex_worker_test.go:40-75`, and `worker_env_test.go:32`. `codex_lead_test.go:434-436` rejects the token in argv or in protocol input; keep the argv half, and allow the token only in the thread config's `Authorization` header.
   - Codex stand-ins now receive a `--version` call. Give them an explicit version, so no test depends on an installed Codex CLI.
   - Extend the opt-in live tests, which stay opt-in and outside CI (`codex_shard_live_test.go` behind `CODEX_SHARD_LIVE=1`, `codex_live_test.go` behind `WS_CODEX_LIVE=1`): a dedicated launch on the installed CLI starts a thread, runs a turn and resumes it with static headers, then the test searches stdout, stderr, the thread's rollout and the other files written under `CODEX_HOME` during the run for the session's token. Repeat the start at `RUST_LOG=debug` and `trace`, and require non-empty log output before counting an absent token as a pass. If the token appears anywhere, stop and report to the lead, because the shard path already uses the same carrier.
   - Run that live check once on an installed CLI `>=0.177.1` before closing Phase 1, and record the CLI version and the result in `### Result`. It needs authorization, so ask the lead for it. Phase 1 stays open until the run is done, because (9426) relies on it.

### Result (eb6f4e07c3) - 2026-12-27

- **Landed commits on `impl/develop/wipe-slate-elite`:**
  - `e702b0169c` — Phase 1 spine (`backend.go`, `runner_create.go`, `codex_shard_version.go`, `codex_shard.go`, `codex.go`, `mcp_session.go`, `ai-docs/manuals/codex-integration.md`): generalized `shardVersionCache` (`supportsCodexStaticHeaders`), added `StartSpec.shardVersions`/`shardLog` for holderless silent workers, added `prepareCodexShardWithProbe` (single warning on shard-to-dedicated fallback), wired single per-launch carrier decision (`codexEnvForCarrier` + `codexThreadConfigWithCarrier`) omitting `WS_MCP_SESSION_TOKEN` from child OS env when `codex-cli >= 0.177.1` and falling back transparently (T0) to `bearer_token_env_var` + OS env on `<0.177.1`/unknown/error/timeout/unresolved path or home; kept reattach, ephemeral, and web-research launches probe-free.
  - `f2f663c0ee` — Phase 1.3 unit tests (a)–(i) in `codex_carrier_test.go`, updated carrier-pinning tests (`codex_shard_test.go`, `codex_lead_test.go`, `codex_worker_test.go`, `worker_env_test.go`, `superseded_core_test.go`, `standin_test.go`, `worker_exec_identity_test.go`, `harness_binary_environment_test.go`), and recorded **Compatibility Row 117** (T0 vs `v0.56.2`) in `ai-docs/manuals/release-compatibility.md` (`Next new row number: 122`).
  - `8f51875ca7` — Extended opt-in live Codex echo tests (`codex_shard_live_test.go` `TestCodexDedicatedStaticHeadersLiveProbe` behind `CODEX_SHARD_LIVE=1`; `codex_live_test.go` `TestCodexInstalledAcceptance` behind `WS_CODEX_LIVE=1`).
  - `eb6f4e07c3` — Isolated `TestCodexSilentReportUsesRunnerVersionCache` from package-global `directCodexVersions` via runner probe wrapper.
- **Verification (on `eb6f4e07c3`):**
  - `go vet ./internal/wsagent/...` and `GOOS=windows go vet ./internal/wsagent/...`: pass.
  - `go test -count=1 ./internal/wsagent -run '^(TestCommonCodeHasNoHarnessNameBranch|TestConvRecStaticGuard)$'`: pass (3.2s).
  - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: pass (4.8s, 0 new ratchet baseline rows).
  - `go test -race -count=1 ./internal/wsagent -run '^(TestCodexDedicatedCarrier|TestCodexSilentReport|TestCodexVersionProbe|TestCodexShard|TestCodexLeadSynthetic|TestCodexWorkerLaunch|TestWorkerBackendsDropInheritedHarnessSessionEnv|TestWorkerExecMarkerRealLaunch|TestHarnessBinaryEnvironment|TestSupersededCoreSharedWorkerSkipsDedicatedWorkerAndSharedLead|TestRigStudioCodexIsolatedToolConfig|TestBoardExplorer)'`: pass (25.9s, 0 races).
- **Live Codex static `http_headers` echo check (Owner-authorized `(9582)=a -> (7751)=a`, local Home Mac Darwin):**
  - Command: `CODEX_SHARD_LIVE=1 go test -v -count=1 ./internal/wsagent -run '^TestCodexDedicatedStaticHeadersLiveProbe$'`
  - CLI: `codex-cli 0.180.0` (`/opt/homebrew/bin/codex`); invented synthetic tokens, isolated `HOME`/`CODEX_HOME`, loopback MCP server + mock Responses API (no live daemon or account state touched).
  - Result: **PASS** — exercised `thread/start`, `turn/start`, rollout write, and `thread/resume` with a fresh synthetic token on a fresh dedicated launch across all three log levels, with **0 token matches** (exact and any 16-char substring) in stdout, stderr, child OS env, spawn env, daemon diagnostics, model request headers/bodies, and all 81–82 files (1.69–2.28 MB, including 1 rollout per run) under `CODEX_HOME`, `HOME`, and `cwd`:
    - `RUST_LOG` unset: stdout 23,770 / 23,652 B; stderr 0 / 0 B (3 MCP requests, 1 model call per launch).
    - `RUST_LOG=debug`: stdout 23,827 / 23,689 B; stderr 661,659 / 631,435 B (non-empty logging confirmed).
    - `RUST_LOG=trace`: stdout 23,826 / 23,689 B; stderr 1,348,313 / 1,281,477 B (non-empty logging confirmed).
  - Note: `TestCodexInstalledAcceptance` (`WS_CODEX_LIVE=1`) was extended and compiled cleanly but not executed (uses real Codex login; not authorized).
- **Pre-review (`full`, 4 `:large` read-only lenses over `72fc7ebc7e..eb6f4e07c3`):** `correctness` (clean), `fit` (clean, 6 optional Minor), `test` (clean, 1 Minor on reattach vacuous runner-cache assertion), `performance` (clean). 0 Critical, 0 Important, 0 escalation signals; clean receipts recorded on `eb6f4e07c3`.

### Phase 2: Bounded Claude `headersHelper` / Stdio-to-HTTP Proxy Feasibility Probe

Depends on Phase 1 (same security surface, keeps Phase 1 code shippable independently of probe findings).

Both probes use a synthetic token, a throwaway loopback MCP server, and an isolated Claude config directory. A mechanism hides the token when the value is absent from the environment and argv of the Claude process, and from the environment of its native Bash tool. Also record where the mechanism itself gets the token, and judge that source against the threat boundary in `## Constraints`.

To read the environment of the native Bash tool without account credentials, point Claude at a loopback stand-in for the model API that answers with one Bash call. If the CLI refuses that setup, record it and ask the lead before using a real account.

1. **Probe (1) — Claude `headersHelper` / non-env auth header capability:**
   - Verify against the installed Claude Code CLI and official documentation whether an HTTP MCP server entry passed through `--mcp-config` runs a `headersHelper` (or equivalent) command, in both the worker launch shape (`--strict-mcp-config`) and the lead launch shape.
   - Record how the helper receives its inputs and returns headers, when it runs again (start, reconnect, 401), and its timeout.
   - Record whether it needs an accepted folder trust, since hosted launches have no interactive trust dialog.
2. **Probe (2) — Minimal stdio-to-HTTP MCP proxy trade-offs:**
   - Assess a minimal daemon-managed stdio-to-HTTP bridge for Claude: lifecycle, latency, process footprint under `performance.md` Rule 6, and how the bridge would get the token without the `--mcp-config` argument carrying it.
   - Assess reconnect and reload recovery against `#593`, the loss of Claude's ws tools across a daemon reload (drafted as `261226-bug-claude-reload-ws-tool-loss-recovery`, pending on its own branch).
   - An assessment on paper is enough where probe (1) succeeds. No proxy code lands in this phase.
3. **Stop condition & handoff:**
   - A regression is either of these: Claude recovers its ws tools after a daemon reload or a reconnect less reliably than it does with the current carrier, or the mechanism needs a resident process outside the closed exceptions in `performance.md` Rule 6.
   - Record cited evidence and test output in Phase 2 `### Result` (and optional `ai-docs/ref/` note if durable external CLI behavior is worth retaining).
   - If neither option cleanly removes `WS_MCP_SESSION_TOKEN` from Claude's native shell without a regression, STOP and close Phase 2 leaving Claude on `${WS_MCP_SESSION_TOKEN}`. Document the residual risk, citing the `/mcp/session` `allowedTools` and caller-binding enforcement.
   - If a viable mechanism is proven, STOP before altering Claude's launch path and report the concrete contract so the lead can open a scoped implementation ticket and get Owner approval.

### Result (eb6f4e07c3) - 2026-12-27

- **Scope & safety:** Bounded feasibility probe completed with **zero edits to Claude's launch path** (`agents-plugin-tool/internal/wsagent/claude.go` untouched) and **zero real Claude account or API turns**. All empirical checks ran locally against `/Users/kang-sw/.local/bin/claude` (`2.1.358 (Claude Code)`) using synthetic invented tokens, isolated `HOME`/`CLAUDE_CONFIG_DIR`/untrusted `cwd`, a throwaway loopback HTTP MCP server, and a throwaway loopback mock Anthropic Messages API (`ANTHROPIC_BASE_URL` + synthetic `ANTHROPIC_API_KEY`) returning one `Bash` tool call (`env | sort`) followed by `end_turn`.
- **Probe (1) — Non-env HTTP auth carrier on Claude Code `2.1.358`:**
  1. **`headersHelper` via `--mcp-config` (proven viable):**
     - Runs in **all** hosted launch shapes: worker (`--strict-mcp-config --setting-sources ""`), lead (non-strict `--mcp-config`), and Rig Studio (`--restricted --strict-mcp-config --setting-sources ""`).
     - **No folder trust required for `--mcp-config`:** `--mcp-config` entries load with `"source": "dynamic"` and execute `headersHelper` cleanly even in an untrusted directory (`hasTrustDialogAccepted` absent). By contrast, an identical entry in a workspace `.mcp.json` (`"source": "project"`) had `helper_calls=0` in an untrusted folder, confirming the binary's `tengu_mcp_headersHelper_missing_trust` gate applies to project `.mcp.json`, not operator-supplied `--mcp-config`.
     - **Hides token from Claude env, argv, stdout, stderr, and native `Bash`:** `token_in_bash=False`, `token_in_stdout=False`, `token_in_stderr=False`, `token_in_argv=False` (30 env lines in `Bash`), compared against the `${WS_MCP_SESSION_TOKEN}` baseline (`token_in_bash=True`, `token_in_stdout=True`, 31 env lines).
     - **Contract:** Executed via shell in session `cwd` with `CLAUDE_CODE_MCP_SERVER_NAME=ws` and `CLAUDE_CODE_MCP_SERVER_URL=<url>`; reads JSON header map from stdout (`{"Authorization":"Bearer <token>"}`). Works directly with `cat '<0600-file>'` including paths containing spaces.
     - **Re-invocation & timeout:** Re-runs automatically on HTTP `401` during `tools/call` (re-runs `headersHelper`, re-initializes MCP, retries `tools/call`, and returns `PONG-2` seamlessly); re-runs on stream-json `control_request` `mcp_reconnect` (`subtype: "success"`). Helper timeout measured at **10 s** (`elapsed=10.18s` on a 20 s sleeping helper).
  2. **Simpler non-env sibling discovered — `--mcp-config <0600-file>` with static `headers` (proven viable, recommended):**
     - `--mcp-config` accepts a JSON file path (`0600`) containing `"headers": {"Authorization": "Bearer <token>"}` instead of inline JSON or `headersHelper`.
     - Verified on `2.1.358`: `token_in_bash=False`, `token_in_stdout=False`, `token_in_argv=False`, **zero helper subprocesses**, **zero resident processes**, **no OS shell-quoting differences** (macOS/Linux/Windows uniform), **no folder trust required**.
     - **Survives unlink across `mcp_reconnect`:** Deleting (`os.unlink`) the `0600` config file immediately after the first turn and issuing `control_request` `mcp_reconnect` still succeeded (`subtype: "success"`), sending all 4 reconnect requests (`server/discover`, `initialize`, `notifications/initialized`, `tools/list`) with the in-memory `Authorization: Bearer <token>`. Thus the `0600` file can be unlinked right after `system/init` (or launch failure/close), leaving zero token on disk at steady state.
  3. **Token source vs Threat Boundary (`## Constraints`):** Both mechanisms pass the token via a mode-`0600` file under the daemon's private state directory (never in OS env, argv, `Bash` env, or transcripts). A same-user process could read the file during its lifetime, which is explicitly outside the stated threat boundary (accidental exposure in `env` dumps, logs, and transcripts); `--mcp-config <0600-file>` + unlink-after-init shrinks disk residency to launch startup only.
- **Probe (2) — Minimal stdio-to-HTTP MCP proxy assessment (rejected under Stop Condition):**
  - **Process budget (`performance.md` Rule 6 violation):** Claude spawns one stdio MCP child per active Claude conversation (leads + workers). Hosting it via `ws-mcp` violates Rule 6's hard 3-process steady-state `ws-mcp` ceiling (and trips `TestSelfSpawnGuard` / `TestThreeProcessLiveGuard`); any non-`ws-mcp` resident proxy still adds 1 resident process per Claude conversation outside Rule 6's closed exceptions when non-resident HTTP routes exist.
  - **Token delivery:** A stdio proxy still cannot receive the token via `--mcp-config` `env` (argv leak) or Claude OS env (`Bash` leak), so it requires the same out-of-band `0600` file or UDS source while paying per-session resident process cost and stdio framing complexity.
  - **Reload/reconnect vs merged `#593` (`ws_tool_loss.go`, landed `04ae986217` + `182ffd47e3`, compat row 115):** Merged `#593` already detects Claude `ws` tool loss across daemon reloads, holds parent mail, restarts the Claude process (`restartProcess`), and executes one automatic continuation. Both `--mcp-config <0600-file>` and `headersHelper` preserve 100% `#593` parity (both survive `mcp_reconnect`, and `headersHelper` additionally auto-recovers HTTP 401 on `tools/call`) with zero extra resident processes.
- **Stop condition & handoff:** Viable zero-resident-process mechanisms are proven with no reload/reconnect or Rule 6 regression. Stopped before modifying `claude.go`. Recommended follow-up contract for a scoped implementation ticket (pending Owner approval): pass Claude's MCP config via a private `0600` `--mcp-config <path>` file (static `headers.Authorization`, unlinked on `system/init` / close / startup sweep, omitting `WS_MCP_SESSION_TOKEN` from `claudeEnv`), verifying Windows file ACLs and minimum Claude CLI version in that follow-up ticket; keep `headersHelper` as the documented alternative if mid-process token rotation without restart is ever required.
