---
title: "Pi SDK JS+WASM 번들 및 Electron RunAsNode 다중 세션 격리 단독 PoC"
parent: 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4e8c5abd9444f8c7
sage-review-completeness-reviewed: 4e8c5abd9444f8c7
completed: 2026-12-14
---

# Pi SDK JS+WASM Bundle and Electron `ELECTRON_RUN_AS_NODE` Multi-Session Isolation Standalone PoC

## Background

Werkschaft currently runs `pi-rpc` sessions by downloading a platform-specific Bun-compiled standalone `pi` binary (`earendil-works/pi` `v1.5.2`, archive cap 512 MiB in `agents-plugin-tool/internal/wspiruntime/archive.go:18`, 6 OS/arch digests in `manifest.go:41-96`) and spawning one OS process per session (`agents-plugin-tool/internal/wsagent/pirpc_process.go`). Replacing that per-platform standalone binary with a single platform-neutral pre-bundled JavaScript + WASM runtime (`@earendil-works/pi-coding-agent@1.5.2` SDK) executed by Werkschaft Desktop's signed Electron binary (`ELECTRON_RUN_AS_NODE=1`, Electron `45.3.2` in `agents-plugin-tool/desktop/package.json:15`) or system `node >= 22.19` eliminates per-OS binary distribution and enables multi-session multiplexing inside a single Node shard host.

Before wiring Pi SDK into `wsholdergo` and replacing `PiRPCBackend` internals (Child 2), this Child 1 gate validates the two highest-risk technical assumptions in complete isolation (zero `wsholdergo`, zero `PiRPCBackend` cutover, zero production surface change):
1. `@earendil-works/pi-coding-agent@1.5.2` (and any WASM / grammar / dependency assets it requires) can be pre-bundled into a reproducible, platform-neutral JS+WASM artifact using the repo's existing `esbuild` toolchain pattern (`agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs`).
2. A single Node process running under `ELECTRON_RUN_AS_NODE=1` (and system `node >= 22.19`) can safely host multiple concurrent `createAgentSession` instances with strict isolation of `cwd` (no `process.chdir()`), programmatic per-session MCP `{url, token}` (no global `process.env.WS_MCP_SESSION_*`), per-session `--session-dir` / transcript persistence, `bash`/FS tool execution inside each session's own `cwd` with scrubbed `wsharnessenv` prefixes (`WS_HOSTED_*`, `WS_MCP_*`, `WS_MAILBOX*`, `WS_RSRC*`, `WS_SKILLS_ROOT*`, `WS_PI_*`), and OAuth/API provider auth (`PI_CODING_AGENT_DIR` / slot auth storage).

## Decisions

1. **Standalone PoC gate without `wsholdergo` (`(3966)=a`, `(3968)=b`).**
   - Child 1 does NOT touch `wsholdergo`, `holderhub`, `PiRPCBackend`, or the existing Bun `pi` downloader. It validates the SDK bundle, runtime launcher (`ELECTRON_RUN_AS_NODE=1` + system `node >= 22.19`), and 2+ concurrent session isolation contract directly via a self-contained PoC host harness (`pi-mux-host` prototype + verification harness) whose results gate Child 2.
   - *Rejected:* Building `wsholdergo` integration and `PiRPCBackend` cutover before proving `process.cwd()`/`process.env`/WASM/OAuth isolation inside `ELECTRON_RUN_AS_NODE=1`.
2. **Official SDK contract and ToS boundary.**
   - Use the official Pi SDK `createAgentSession` / `ModelRuntime` path (equivalent to `pi --mode rpc`, documenting provider-specific subscription OAuth caveats transparently as established in the epic audit).
3. **Explicit multi-session isolation contract to prove in Child 1:**
   - **Zero `process.chdir()`:** Every session's resource loader, file tools, and bash/exec tools must honor an explicit per-session `cwd` without mutating process-global `process.cwd()`.
   - **Zero global `process.env.WS_MCP_SESSION_*`:** Inject per-session `{url, token}` programmatically into the MCP registration hook (replacing `agents-plugin-tool/internal/wspiruntime/pirpc_bridge.mjs:6-17`'s `process.env` reads), register concurrent sessions under the identical `"ws"` server name with ambient auto-discovery disabled (matching `agents-plugin-tool/internal/wsagent/pirpc_process.go:69-74`), and scrub the full `wsharnessenv` prefix set (`WS_HOSTED_` including bare `WS_HOSTED_SESSION`, `WS_MCP_`, `WS_MAILBOX`, `WS_RSRC`, `WS_SKILLS_ROOT`, `WS_PI_`, per `agents-plugin-tool/internal/wsharnessenv/env.go:12-16` and `agents-plugin-tool/internal/mcp/process_env.go:613-617`) from the shared process environment and `createBashTool` subprocesses (auditing `exposeSessionEnvironment`) so bash subprocesses spawned by Session A cannot observe Session B's MCP credentials or hosted session identity.
   - **Explicit outer framing + inner Pi RPC JSONL subset (`(4061)=a`):** Prototype the lightweight NDJSON outer envelope `{"vchild":"<id>","stream":"stdout","line":...}` (plus `open`/`stdin`/`close`/`exit` control frames) carrying a per-`vchild` `pirpc_mapper.go`-compatible Pi RPC JSONL subset (`prompt`/`abort`/`new_session` commands; `response`, `agent_start`, `message_*`, `tool_execution_*`, `agent_settled`, and `extension_ui_request`/`notify` for 429/529 warnings, without calling process-global `runRpcMode`) so Child 2 can plug `pi-mux-host.mjs` straight into `wsholdergo`'s `holders-go/shards/` virtual-stdio adapter without parsing internal `pi-rpc` JSONL in Go.
4. **Compatibility tier: T0 transparent (zero cross-version surface touched).**
   - Child 1 makes no changes to shipped MCP tools, `/mcp` hello (`agents-plugin-tool/internal/wsdashboard/proxy.go:59-115,230-248`), config manifests (`agents-plugin-tool/internal/mcp/config_manifest.go:64-68,174-200`), `account-slots.json`, `metadata.sqlite`, `holders-go/`, or `PiRPCBackend` (`agents-plugin-tool/internal/wsagent/pirpc.go:27,52`).
5. **Deterministic offline mock HTTP LLM & production-parity PoC test rigor (`(4092)`).**
   - Drive isolation Checks 2–5 through real `session.prompt()` turns against a local loopback mock HTTP LLM endpoint returning scripted native FS/bash tool calls, MCP tool calls, and HTTP `429` + `retry-after` responses (zero live paid API keys required).
   - Register both concurrent sessions' mock MCP servers under the identical `"ws"` server name (`exposure: "direct"`, `lifecycle: "eager"`, `clientInfo: { name: "ws-pi-rpc-bridge" }`, matching `agents-plugin-tool/internal/wspiruntime/pirpc_bridge.mjs:9-16`) with ambient extension/skill/prompt/theme/context auto-discovery disabled in `DefaultResourceLoader` (matching `agents-plugin-tool/internal/wsagent/pirpc_process.go:69-74`'s `-ne -ns -np --no-themes -na -nc`), and include `ModelRuntime.login()` / `logout()` / `listCredentials()` parity with `agents-plugin-tool/internal/wspiruntime/pi_login_bridge.mjs:51-152` in Check 5's gap report.
   - *Rejected:* Driving checks via direct JS `tool.execute()` shortcuts, distinct MCP server names, or live paid provider credentials — shortcuts miss module-global `"ws"` MCP collisions, real `session.prompt()` turn/hook wiring, and deterministic CI/local reproducibility.
6. **Active npm package & `1.5.2` version pin (`(4059)=a`).**
   - Use active `@earendil-works/pi-coding-agent` pinned at `1.5.2`, matching `agents-plugin-tool/internal/wspiruntime/manifest.go:11` (`PinnedVersion = "1.5.2"`), `pirpc_bridge.mjs`, `pi_login_bridge.mjs`, and `pirpc_mapper.go` to eliminate version-drift noise during the PoC.
   - *Rejected:* `@mariozechner/pi-coding-agent` (npm-deprecated at `0.73.1`, missing Pi `1.x` `ModelRuntime`/`builtin:mcp`/`after_provider_response`/`agent_settled` APIs) and pinning `@earendil-works/pi-coding-agent@1.10.0` (deferred so `1.5.2 -> 1.10.0` delta auditing does not confound the bundling/isolation gate).
7. **Mandatory dual-runtime Electron `45.3.2` + Node `>= 22.19` Go gate (`(4060)=a`).**
   - A Child 1 **Go** verdict requires passing ALL isolation checks under BOTH real Electron `45.3.2` (`ELECTRON_RUN_AS_NODE=1`, resolved via `agents-plugin-tool/desktop/node_modules`, an installed Werkschaft Desktop binary, or explicit `WS_POC_ELECTRON_BINARY` env override) AND system `node >= 22.19`. If no Electron `45.3.2` binary is available, the harness must fail/block rather than passing on system Node alone (Electron links BoringSSL and its own embedded Node/V8 runtime, per `agents-plugin-tool/desktop/scripts/smoke-update-verify.cjs:3-5`).
   - *Rejected:* Allowing a system `node >= 22.19`-only Go verdict and deferring real `ELECTRON_RUN_AS_NODE=1` verification to Child 2 / Desktop smoke.
8. **Per-`vchild` Pi RPC JSONL adapter subset over `createAgentSession()` (`(4061)=a`).**
   - `pi-mux-host.mjs` must implement a per-`vchild` `pirpc_mapper.go`-compatible Pi RPC JSONL adapter subset (`prompt`, `abort`, and `new_session` commands; `response`, `agent_start`, `message_*`, `tool_execution_*`, `agent_settled`, and `extension_ui_request`/`notify` for 429/529 warnings, matching `agents-plugin-tool/internal/wsagent/pirpc_mapper.go:288-340`) carried inside outer `{vchild, stream, line}` frames, without invoking Pi's process-global `runRpcMode`.
   - *Rejected:* A PoC-only inner JSON command/event protocol deferring `pirpc_mapper.go`-compatible RPC JSONL dispatch to Child 2.
9. **Gitignored PoC bundle output location (`(4062)=a`).**
   - Emit the generated PoC JS+WASM bundle and WASM assets to gitignored `agents-plugin-tool/dist/pi-sdk-poc/` (`.gitignore:25`); commit ONLY the reproducible build script, `pi-mux-host.mjs` source, standalone `.mjs` verification harness, and pinned version/SHA/license/native-addon audit manifest (leaving final embedded/packaged artifact placement to Child 2).
   - *Rejected:* Committing the multi-MiB generated JS+WASM PoC bundle artifact into git history during Child 1.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **CI-parity & static-guard compliance (`ai-docs/manuals/testing.md:248-288`, `agents-plugin-tool/internal/wstestutil/ciparity_guard_test.go:520-649`):**
  - Never add `exec.Command`/`LookPath`/`Stat` calls targeting `node`, `npm`, `npx`, `esbuild`, or `node_modules` inside normal (non-`//go:build browser`) `*_test.go` files; `TestWindowsTestStaticGuards` fails immediately on unguarded Node toolchain usage.
  - Keep Node/Electron PoC verification tests under standalone `.mjs` scripts (or `//go:build browser` / explicit opt-in verification scripts) so standard `go test ./...` stays 100% Node-free and Windows-CI green.
- **No native `.node` addons in the platform-neutral bundle:** If `@earendil-works/pi-coding-agent@1.5.2` pulls optional native addons or platform-specific binaries, verify whether pure-JS/WASM fallbacks work cleanly across macOS/Linux/Windows or record exact blockers in `### Result` before Child 2 proceeds.
- **Host-neutrality:** Never hardcode machine-specific SSH/lock profiles or machine-local paths in code, scripts, or docs.

## Prior Art

- Self-contained npm -> esbuild runtime bundle builder: `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs:1-160` and `agents-plugin-tool/internal/wsdashboard/companion_vrm_asset.go:20-52`.
- Existing embedded Pi bridges: `agents-plugin-tool/internal/wspiruntime/pirpc_bridge.mjs:5-63`, `pi_login_bridge.mjs:1-154`, `bridge.go:14-71`.
- Existing Electron packaging & `ELECTRON_RUN_AS_NODE=1` usage: `agents-plugin-tool/desktop/package.json:15` (`electron: 45.3.2`), `agents-plugin-tool/desktop/scripts/smoke-electron.cjs:27`, `agents-plugin-tool/desktop/scripts/smoke-update-verify.cjs:3-5` (BoringSSL/embedded Node parity), `desktop/electron/daemon-launch.cjs:14-111`.
- Existing `pi-rpc` flags, RPC JSONL event contract, session-dir layout, and env scrubbing: `agents-plugin-tool/internal/wsagent/pirpc_process.go:28-114`, `agents-plugin-tool/internal/wsagent/pirpc_mapper.go:288-340`, `internal/wsharnessenv/env.go:12-40`.

## Prior Decisions

- 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement (2026-12-14, Cross-Child Decisions): "Child 1 runs completely standalone (no wsholdergo dependency) to retire Pi SDK bundling and Node/Electron isolation risks first." — bearing: supports
- 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover (2026-12-14, Decisions): "Plug a framed-envelope Pi shard adapter (pi-mux-host.mjs outer {vchild, stream, line} protocol) into the <CacheRoot>/holders-go/shards/ virtual-stdio Starter/Process seam" — bearing: constrains
- 261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup (2026-12-14, Decisions): "Keep BackendPiRPC = 'pi-rpc', LeadProfilePiRPC = 'lead-pi-rpc', slots/pi-rpc/, and retired_pi_tiers.go untouched; presentation-only updates" — bearing: supports
- f878847ba0 (2026-12-14, commit): "Child 1 is an independent standalone JS+WASM bundle + ELECTRON_RUN_AS_NODE=1 / Node >= 22.19 multi-session isolation PoC gate" — bearing: supports
- 261128-feat-ws-pi-rpc-managed-runtime-and-backend (2026-11-29, Result): "Live-verified Pi v1.5.2 (pi --help, RPC protocol, and registerMcpServer with exposure: 'direct', lifecycle: 'eager', clientInfo: { name: 'ws-pi-rpc-bridge' })" — bearing: constrains
- 0e8b5c26db (2026-11-29, commit): "Added regression tests in wspiruntime/manager_test.go (chained symlink traversal, forward-referenced symlink chains, hardlink via symlink parent, and waiter-cancellation recovery)" — bearing: supports
- 261129-feat-ws-pi-rpc-account-ui-and-pty-login (2026-11-29, Decisions): "Hoist piRuntime := wspiruntime.NewManager(wspiruntime.Options{}) ... into dashboardCommand so the daemon, PiRPCBackend, and HTTP routes share one readiness cache" — bearing: constrains
- 261128-feat-ws-companion-control-rig-studio-and-action-catalog (2026-11-28, Result): "Added second esbuild entry assets/companion-rig-studio-runtime.mjs ... modeled on scripts/build-companion-vrm-runtime.mjs" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | PoC bundle builder script, pi-mux-host.mjs source, standalone .mjs verification harness, and audit/license manifest (generated JS+WASM bundle emitted to gitignored agents-plugin-tool/dist/pi-sdk-poc/) |
| scope.surface | internal | none; standalone PoC scripts and .mjs verification harness with zero wsholdergo, PiRPCBackend, or shipped MCP surface changes |
| scope.new_public_symbol | no | none; zero Go packages or exported production symbols added |
| scope.new_type_contract | yes | NDJSON outer virtual-child envelope {vchild, stream, line} and open/stdin/close/exit control frames carrying a per-vchild pirpc_mapper.go-compatible Pi RPC JSONL subset in pi-mux-host.mjs |
| scope.test_surface | new-files | new standalone .mjs PoC verification harness plus existing go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' |
| complexity.reuse_points | confirmed | agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs esbuild bundler pattern and agents-plugin-tool/desktop/package.json Electron 45.3.2 ELECTRON_RUN_AS_NODE=1 |
| complexity.side_effect_risk | low | isolated temp npm workspace and gitignored agents-plugin-tool/dist/pi-sdk-poc/ output leave existing wspiruntime, PiRPCBackend, and wsholdergo production paths untouched |
| risk.correctness | high | must prove @earendil-works/pi-coding-agent@1.5.2 JS+WASM bundles without native .node blockers and isolates concurrent cwd/env/sessionDir/auth under real Electron 45.3.2 ELECTRON_RUN_AS_NODE=1 and system node >= 22.19 |
| risk.fit | moderate | pi-mux-host.mjs outer framing, per-vchild pirpc_mapper.go RPC JSONL subset (avoiding global runRpcMode), and SDK MCP/after_provider_response/agentDir hooks must align with Child 2 wsholdergo shard expectations and ciparity_guard_test.go:520-649 |
| risk.test | moderate | automated .mjs suite must pass under BOTH real Electron 45.3.2 (ELECTRON_RUN_AS_NODE=1) and system node >= 22.19 against a loopback mock HTTP LLM and two mock MCP servers while keeping Go tests node-free |
| risk.security_or_contract | moderate | must verify zero WS_MCP_*, WS_HOSTED_* (including bare WS_HOSTED_SESSION), WS_MAILBOX*, WS_RSRC*, WS_SKILLS_ROOT*, or WS_PI_* leakage across concurrent sessions and bash subprocesses, plus OAuth/ToS boundary reporting |

## Phases

### Phase 1: Reproducible Pi SDK JS+WASM Bundle Builder and Standalone Multi-Session Isolation PoC

#### Goals
1. **Reproducible SDK bundle script & artifact layout (`(4059)=a`, `(4062)=a`):**
   - Add a dedicated build script (modeled on `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs`) that installs pinned `@earendil-works/pi-coding-agent@1.5.2` in an isolated temp workspace, bundles the Pi SDK + `pi-mux-host.mjs` runtime entry point + any required WASM assets via `esbuild`, records exact pinned package version / SHA / license notices, and audits transitive dependencies for native `.node` addons (confirming pure JS+WASM portability).
   - Emit the generated JS+WASM bundle and WASM assets to gitignored `agents-plugin-tool/dist/pi-sdk-poc/` (`.gitignore:25`); commit only the reproducible build script, `pi-mux-host.mjs` source, standalone `.mjs` verification harness, and pinned version/SHA/license/native-addon audit manifest without modifying existing `wspiruntime` Bun downloader or `PiRPCBackend` production paths yet.
2. **Prototype `pi-mux-host.mjs` with outer virtual-child framing & inner Pi RPC JSONL subset (`(4061)=a`):**
   - Implement a standalone `pi-mux-host.mjs` supporting explicit NDJSON outer envelopes (`open`, `stdin`, `close`, `stdout`, `stderr`, `exit`) keyed by `vchild` ID, hosting multiple concurrent `createAgentSession` instances in one Node process without calling process-global `runRpcMode`.
   - Implement a per-`vchild` `pirpc_mapper.go`-compatible Pi RPC JSONL adapter subset inside `stdin`/`stdout` `line` payloads (`agents-plugin-tool/internal/wsagent/pirpc_mapper.go:288-340`): handle `prompt`, `abort`, and `new_session` commands and emit `response`, `agent_start`, `message_*`, `tool_execution_*`, `agent_settled`, and `extension_ui_request`/`notify` (carrying `ws_pi_event: "provider_response"` for HTTP 429/529 warnings).
   - Inject per-session MCP `{url, token}` programmatically per virtual child (zero `process.env.WS_MCP_SESSION_*` usage), disable ambient extension/skill/prompt/theme/context auto-discovery in `DefaultResourceLoader` (matching `agents-plugin-tool/internal/wsagent/pirpc_process.go:69-74`'s `-ne -ns -np --no-themes -na -nc`) while wiring the MCP extension factory explicitly, and scrub the full `wsharnessenv` prefix set (`WS_HOSTED_` including bare `WS_HOSTED_SESSION`, `WS_MCP_`, `WS_MAILBOX`, `WS_RSRC`, `WS_SKILLS_ROOT`, `WS_PI_`, per `agents-plugin-tool/internal/wsharnessenv/env.go:12-16` and `agents-plugin-tool/internal/mcp/process_env.go:613-617`) from the host environment and `createBashTool` subprocesses (auditing `exposeSessionEnvironment`).
   - Pass explicit per-session `cwd`, `--session-dir` equivalent (`sessionDir`), and account-slot auth dir (`agentDir` / `PI_CODING_AGENT_DIR` equivalent) per virtual child without calling `process.chdir()`.
3. **Live standalone PoC verification harness (mandatory Electron `ELECTRON_RUN_AS_NODE=1` + system `node >= 22.19`, `(4060)=a`, `(4092)`):**
   - Run an automated offline Node `.mjs` verification suite driving real `session.prompt()` turns over the framed outer `{vchild, stream, line}` + inner Pi RPC JSONL protocol against a local loopback mock HTTP LLM endpoint (returning scripted FS/bash tool calls, MCP tool calls, and HTTP `429` + `retry-after` responses; zero live API keys), two local mock HTTP MCP servers (Server A with Token A, Server B with Token B), and two distinct temporary worktree directories (`cwdA`, `cwdB`) inside ONE host process:
     1. **Mandatory dual-runtime parity (`(4060)=a`):** Passes under BOTH real Electron `45.3.2` with `ELECTRON_RUN_AS_NODE=1` (resolved from `agents-plugin-tool/desktop/node_modules`, an installed Werkschaft Desktop binary, or explicit `WS_POC_ELECTRON_BINARY` env override; fails/blocks cleanly if absent rather than silently skipping) AND system `node >= 22.19`; records exact Node version inside Electron `45.3.2`, bundle size, and RSS per session (S1 baseline and S2 delta).
     2. **Concurrent `cwd` isolation & RPC stream framing:** Two concurrent sessions send `prompt` over distinct `vchild` frames, read/write files and run `pwd` via native FS/bash tools in `cwdA` and `cwdB` simultaneously with zero cross-contamination and `process.cwd()` unchanged, emitting valid `pirpc_mapper.go`-compatible `response`/`agent_start`/`message_*`/`tool_execution_*`/`agent_settled` JSONL events (plus `abort` and `new_session` command smoke).
     3. **Concurrent MCP & env isolation:** Register BOTH concurrent sessions' mock MCP servers under the identical server name `"ws"` (`exposure: "direct"`, `lifecycle: "eager"`, `clientInfo: { name: "ws-pi-rpc-bridge" }`, matching `agents-plugin-tool/internal/wspiruntime/pirpc_bridge.mjs:9-16`); Session A calls mock MCP Server A with `Authorization: Bearer <tokenA>` while Session B calls mock MCP Server B with `Authorization: Bearer <tokenB>`, proving zero module-global `"ws"` server collision; bash subprocesses in both sessions observe none of `WS_HOSTED_*` (including bare `WS_HOSTED_SESSION`), `WS_MCP_*`, `WS_MAILBOX*`, `WS_RSRC*`, `WS_SKILLS_ROOT*`, or `WS_PI_*`.
     4. **Session persistence & resume:** Closing one virtual child (`vchild` close) preserves the sibling virtual child uninterrupted and writes resumable session history under each session's own `sessionDir`.
     5. **Auth / provider smoke, 429 hook, & login-bridge SDK parity:** Verify how slot-scoped credential storage (`auth.json` / `PI_CODING_AGENT_DIR`) loads in the SDK, exercise the `after_provider_response` 429 + `retry-after` hook against the mock HTTP LLM server (verifying `extension_ui_request`/`notify` emission), audit `ModelRuntime.login()` / `logout()` / `listCredentials()` parity with `agents-plugin-tool/internal/wspiruntime/pi_login_bridge.mjs:51-152`, and document exact OAuth / login / 429-hook capabilities and any gaps for Child 2 in `### Result`.

#### Verification
- Automated `.mjs` PoC verification suite passes cleanly (0 failures) under BOTH real Electron `45.3.2` (`ELECTRON_RUN_AS_NODE=1`) AND system `node >= 22.19` (a Go verdict requires both runtimes to pass; missing Electron fails/blocks rather than silently passing on Node alone), reporting exact bundle size, native-addon audit verdict, Electron embedded Node version, S1/S2 RSS delta, and pass/fail for all 5 isolation checks (including inner Pi RPC JSONL framing parity) in `### Result`.
- Generated JS+WASM PoC bundle is emitted strictly under gitignored `agents-plugin-tool/dist/pi-sdk-poc/` (only reproducible build script, `pi-mux-host.mjs`, `.mjs` verification harness, and pinned version/SHA/license/native-addon audit manifest are committed).
- Standard Go tests and static guards remain green (`go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`), confirming zero Node/npm/esbuild leakage into non-browser Go tests.
- Clear Go/No-Go gate verdict recorded in `### Result` confirming Child 2 can proceed (or documenting any upstream SDK blocker requiring epic adjustment).

### Result (cde8733a2b) - 2026-12-14

**GO for the standalone Child 1 gate.** Child 2 still depends on the shared shard infrastructure. No production Go, holder, downloader, login bridge, or installed surface changed (T0).

From `agents-plugin-tool/`, run `node scripts/pi-sdk-poc/build.mjs` and `node scripts/pi-sdk-poc/verify.mjs`. The latter uses Desktop's Electron dependency or an explicit `WS_POC_ELECTRON_BINARY`. An absent binary failed with exit 1. Substituting system Node for Electron also failed the version check. The generated five-file directory is ignored. Two independent builds compared byte for byte. The npm v3 lock in `manifest.json` pins tarball integrity and licenses. Its audit pins the JS and WASM SHA-256 values. The host is 8,054,605 bytes, QuickJS 637,405 and Photon 1,881,634. Including package metadata and notices, the directory totals 11,065,529 bytes. The only six installed native addons are optional Pi TUI clipboard/display helpers for Darwin, Linux and Windows on x64 and arm64. All are excluded. Both relocated hosts ran with `--no-addons`, compiled QuickJS and instantiated Photon. esbuild runs only during build. No runtime grammars were needed.

| macOS arm64 runtime | Checks 1–5 | RSS after S1 (bytes) | After S2 | S2 delta |
|---|---|---:|---:|---:|
| System Node 25.9.0 | 5/5 | 165806080 | 181583872 | 15777792 |
| Electron 45.3.2 RunAsNode, embedded Node 24.22.2 | 5/5 | 157450240 | 166952960 | 9502720 |

These are single observations immediately after opening each session. Linux, Windows, signed Desktop packaging and production load were outside this run. `node --check` passed for all three scripts. `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` passed. The final build and suite emitted zero warnings. The initial install emitted one deprecation for the pinned Google SDK's indirect `node-domexception@1.0.0` shim. Only its temporary lock deprecation flag is suppressed because the shim returns native DOMException here.

- The mock provider held both live prompts until both arrived. The same PID served both workspaces, with distinct native read/write and bash results, MCP calls, credentials, and transcripts. No inherited ws or Pi session variables reached bash. Closing A while B had an outstanding HTTP request preserved B. Reopening both replayed the correct history to the provider. Abort interrupted an in-flight turn and new_session reset the context. Inner lines use the SDK's own RPC event serializer.
- In the pinned npm package, `dist/extensions/mcp/runtime.js:281-286` always initializes the client as `pi` even with `clientInfo` supplied to registration. Keep the scoped transport adapter for the exact `ws-pi-rpc-bridge` identity expected by `internal/wsagent/pirpc.go:30-32`. Override MCP config discovery since a file entry otherwise wins over inline registration. Both servers verified the name and their own bearer on the wire.
- The runtime uses each slot's auth.json and models.json. A separate disposable runtime exercised API-key login with a secret prompt, credential listing after reopen and logout. In `dist/core/model-runtime.d.ts:100`, listCredentials returns a Promise. The synchronous map in `internal/wspiruntime/pi_login_bridge.mjs` can silently fall back to an empty list. Await it before projecting provider IDs and types in Child 2. Keep interactive OAuth in its own PTY process, including prompt cancellation and the slot-derived OpenAI device ID. No browser login, live subscription, token refresh or provider entitlement was tested. Check each provider's third-party subscription terms separately.
- Both HTTP 429 and 529 reached `after_provider_response` with distinct Retry-After values and produced mapper-compatible warning notifications. This proves the `pi-messages` transport (`pi-ai/dist/api/pi-messages.js:296`). Other adapters can throw before that callback, including `openai-completions.js:198-203`. Verify warning coverage per provider before cutover. This PoC accepts trusted local fixtures. Session routing provides no filesystem sandbox.

Independent performance review was clean. Correctness review found two minor limitations. A malformed provider header record could make the warning handler throw, and stale files in the output directory cause verification to fail until removed. Neither occurred in either runtime. Handle malformed headers before broadening provider support.
