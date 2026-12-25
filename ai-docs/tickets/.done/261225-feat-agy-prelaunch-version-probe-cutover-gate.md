---
title: "AGY 최초 실행·업그레이드 직후 전환 구간 해소를 위한 실행 전 사전 버전 확인 도입"
related:
  261223-bug-agy-mux-worker-recycle-mcp-token-stability: follow-up closing the cold-discovery and post-AGY-upgrade OFF->ON cutover transition window discovered during Step 6 Run 2
  261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on: Phase 2 agy.acp_multiplexer default-ON gate per Owner (7539)=b / (7946)=b
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2a9988a19849211f
sage-review-completeness-reviewed: 2a9988a19849211f
completed: 2026-12-25
---

# Pre-Launch AGY Version Probe for Cutover Policy Gate

## Background

During `#320` (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`) Step 6 live verification, an offline reproduction exposed a cold-discovery and post-AGY-upgrade transition window:

1. `NewRunner` loads `<opts.Dir>/harness-versions.jsonl` once per daemon directory (`internal/wsagent/runner_startup.go:102`, `harness_versions.go:27-29,52-76`). Each record stores `harnessSeen{backend, version, binary}` (`harness_versions.go:38-42`), where `binary` is a `real|size|mtimeNano` fingerprint computed by `harnessBinaryOfFor` / `harnessBinaryFingerprint` (`harness_versions.go:158-222`).
2. Before launching a fresh lead (`runner_lead_start.go:364`) or worker (`runner_process.go:629`), `decideExecCutover` (`exec_cutover.go:270-284`) computes the launch fingerprint via `harnessBinaryOfFor` (`exec_cutover.go:272-274`) and, through `execCutoverFor` (`exec_cutover.go:97-133`, call at `:102`), calls `cutoverVersionFor` (`exec_cutover.go:137-151`), which currently performs no version subprocess (`exec_cutover.go:135-136`). When the daemon has no stored version matching the current AGY executable fingerprint — fresh daemon directory, missing/cleared `harness-versions.jsonl`, or after an AGY binary upgrade changes `real|size|mtimeNano` — `cutoverVersionFor` returns false and launches the session with native-tool-removal cutover `OFF`.
3. AGY only reports `agentInfo.version` (e.g. `1.6.4`) *after* launch over ACP (`acp_mapper_session.go:24-49` -> `runner_events_state.go:307-308` -> `noteHarnessVersion` at `exec_cutover.go:367-368`).
4. When any early worker launched before that first ACP version report later idles and recycles, `decideExecCutover` recomputes cutover `ON` against AGY's `Since: "1.5.14"` gate (`agy.go:115-116`). Under settled rule `(6659)` (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`), any cutover change forces a fresh MCP auth token and a second MCP server — exposing every early worker (including a parallel wave of workers spawned right after an AGY upgrade) to a one-time mid-session auth rotation and `#441`-class tool-namespace risk.
5. Local measurement on Home Mac (`/Users/kang-sw/.local/bin/agy`, 315,470,000-byte native Mach-O arm64 executable, not a symlink or wrapper) verified that `agy --version` with `HOME` isolated to an empty temp directory and stdin from `/dev/null` exits `0` in `67–69 ms`, writes bare `'1.6.4\n'` to stdout with empty stderr, and creates zero files under `HOME`.

Per Owner decision `(7539)=b` (Home Main `(7946)=b`), this follow-up closes the pre-launch version discovery window cleanly in a standalone ticket while keeping `(6659)` intact and holding `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` Phase 2 (`agy.acp_multiplexer` default-ON) until this ticket lands.

## Decisions

- **(7539)=b / (7946)=b [policy, Owner-confirmed]:** Close the first-discovery and post-AGY-upgrade `OFF -> ON` cutover transition window via this standalone follow-up ticket obtaining trusted pre-launch AGY version evidence for the actual launch binary before the first cutover policy selection. Keep `#320` scoped as-is, keep `(6659)` cutover-equality invariant intact (never ignore cutover equality on recycle, and keep fallback + rotation for unknown/changed binaries and real static policy changes), and hold `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` Phase 2 (`agy.acp_multiplexer` default-ON) until this ticket lands.
  - *Rejected:* Folding pre-launch version detection into `#320`; letting `261222` default-ON ship before this lands; accepting the post-upgrade window permanently.
- **(7955) [technical]: AGY-only opt-in scope.** Gate pre-launch `--version` probing behind an explicit per-harness registration capability (enabled for AGY only in `agy.go`; Claude, Codex, and Pi untouched). Structure the helper cleanly on `BackendRegistration` (`registration.go:30`; its `ExecCutover *ExecCutoverSupport` field is at `registration.go:119`) so future harnesses can opt in without rewriting the runner.
  - *Rejected:* Probing every `ExecCutover`-capable harness unconditionally (unmeasured latency/output format risk on Claude/Pi; Codex already probes at shard admission in `codex_shard_version.go`).
- **(7956) [technical]: Synchronous bounded pre-launch probe on cold/mismatched fingerprint.** Run the bounded probe synchronously on the lock-free `decideExecCutover` path (`exec_cutover.go:270-284`, covering both fresh leads at `runner_lead_start.go:364` and fresh workers at `runner_process.go:629`, never rejoins at `runner_lead_start.go:355` / `runner_process.go:622` and never forced-true/forced-false cutover paths that bypass the version gate) ONLY when:
  1. The harness opted into pre-launch version probing,
  2. The resolved executable fingerprint is valid (non-empty, not `"-"`, does not start with `"unresolved:"`, and does NOT contain `"|missing"` — avoiding needless ENOENT spawns on test fixtures such as `fakeHarness("/opt/harness/agy")`), and
  3. `harnessVersions` has NO stored entry matching that exact fingerprint (so steady-state launches and pre-seeded tests perform zero subprocesses).
  - *Rejected:* Async background cache-warming (still launches the first wave of post-upgrade workers with cutover `OFF`, leaving the exact window open).
- **(7957) [technical]: Strict T0 on-disk compatibility (`harness-versions.jsonl` unchanged) and ACP authority.** Reuse the existing 3-field `harnessSeen{backend, version, binary}` schema in `<opts.Dir>/harness-versions.jsonl` (`harness_versions.go:38-42`) with NO new persisted field.
  - *Compatibility tier (strict T0 transparent; no `release-compatibility.md` row needed):* `harness_versions.go:38-42` defines the 3-field struct, `:54-79` (`loadHarnessVersions`) decodes last-valid-line-per-backend, `:82-92` compacts (>256 lines, `harnessVersionsCompactAt` at `:33`) via `writeFileAtomic` re-marshalling the struct, and `:104-126` (`note`) appends one JSONL line under `s.mu`. Because zero on-disk fields are added or modified, older and newer binaries read, append, and compact identically with zero data loss or lockout.
  - *Write & precedence rules:* Persist a probed version via an atomic `noteIfAbsentForBinary(backend, version, binary)` check under `s.mu` so a probe NEVER overwrites an existing valid record for the exact same `binary` fingerprint (preserving both seeded unit tests and live ACP reports). Live ACP `agentInfo.version` (`acp_mapper_session.go:24-39` -> `runner_events_state.go:307-308`) remains authoritative runtime truth: if ACP later reports a version for the same `binary` fingerprint that differs from the stored probed version, `note` updates the record to ACP's version and logs a structured diagnostic warning (recording fingerprint and reason without raw untrusted stdout).
  - *Rejected:* Adding a persisted `source` field to `harness-versions.jsonl` (silently stripped on `compact()` >256 lines by older binaries for zero user benefit).
- **(7958) [technical]: Trust boundary, TOCTOU double-fingerprint binding, strict parsing, and subprocess hygiene.**
  - Resolve the actual launch command via the runner's injected `registeredHarnessCommandFor(exe, name, r.lookPathFn(), r.harnessResolver())` (defined `harness_binary.go:169`; invoked inside `harnessBinaryOfFor` at `harness_versions.go:186`, which also handles bundled runtimes at `:166-174` and bare-name `lookup` at `:190-196`) so Windows `.cmd` shim unwrapping and test resolvers match the real launch path (never the global `harnessBinaryResolver`).
  - Compute `fpBefore` via `harnessBinaryFingerprint` (`harness_versions.go:200-222`); skip without spawning if invalid (`""`, `"-"`, `unresolved:`, or contains `|missing`).
  - Spawn `<prog> <pre...> --version` with:
    - Bounded timeout `5s` derived from runner shutdown/quit lifecycle context (if available, else `context.Background()`; existing runner-scoped candidate: `r.startCtx` at `runner.go:350-354`, created by `context.WithCancel` at `runner_startup.go:104`, nil on literal-built test runners), `WaitDelay: 1s`, `HideWindow` (matching `harness_binary.go:278-295` and `codex_shard_version.go:129-140`).
    - `cmd.Stdin = nil` (`/dev/null`, guaranteeing stdin-reading test scripts exit immediately instead of hanging).
    - `cmd.Stdout` capped by a `4096`-byte `oneShotBuffer` with `onOverflow: cancel`; `cmd.Stderr = nil` (discarded, never parsed, matching `codex_shard_version.go:132-136`).
    - Process environment `harnessBinaryEnvironmentFor(os.Environ(), res, r.harnessResolver())` (`harness_binary.go:193`, the resolver's `ChildEnv` adjustment as used by the dashboard probe at `harness_binary.go:285`) per (7967); never `StartSpec.Env` or test-only standin trigger vars such as `WSAGENT_AGY_WORKER_LOG` so `os.Executable()` test binaries cannot accidentally enter ACP stand-in mode.
  - Parse stdout strictly (modeled on `codexShardVersionOK` at `codex_shard_version.go:120-126`): trim whitespace; accept ONLY a single dotted version token (optionally preceded by a single literal `agy` token, e.g. `1.6.4` or `agy 1.6.4`; reject multi-line banners, flags, extra tokens, or empty output) that parses cleanly under the same version comparator used by `cutoverVersionFor` (`versionInRange` at `catalog.go:303`, built on `parseHarnessVersion` at `catalog.go:323`). Never log raw untrusted stdout; log only the fingerprint and coarse error class.
  - Recompute `fpAfter` via `harnessBinaryFingerprint` on the same resolved paths after the subprocess exits; record into `harnessVersions` ONLY IF `fpAfter == fpBefore` and still valid (closes mid-probe binary-replacement TOCTOU).
- **(7959) [technical]: Concurrency (singleflight) and resilient failure/timeout fallback.**
  - Add a runner-scoped in-memory `preLaunchVersionCache` keyed by `binary` fingerprint (modeled on `shardVersionCache` in `codex_shard_version.go:54-118`, bounded FIFO cap `64` entries as `maxShardVersions` at `codex_shard_version.go:23`).
  - Concurrent AGY starts on the same unseen fingerprint wait on one shared `ready` channel (respecting context cancellation) so at most ONE `agy --version` subprocess runs during a parallel post-upgrade spawn burst.
  - Never hold `r.mu` or `c.mu` while executing the subprocess or waiting on `ready`.
  - Probe failure, timeout, overflow, TOCTOU mismatch, or unparseable output MUST fall back to today's behavior (unknown version -> cutover `OFF`, launch proceeds unblocked, nothing written to `harness-versions.jsonl`).
  - Context-cancelled or runner-shutdown probes are evicted immediately so subsequent launches retry.
  - Non-cancelled probe failures are negatively cached in-memory per fingerprint with a bounded short TTL (`60s`, injectable clock for deterministic tests) and cleared immediately whenever `noteHarnessVersion` records a valid live ACP version for that fingerprint — preventing repeated 5s stalls during a spawn burst on a broken binary while allowing automatic recovery after a transient startup load spike without daemon restart.
  - *Rejected:* Blocking worker launch on probe failure; uncached retry on every launch (causes 5s stall per spawn on a broken binary); permanent negative cache until restart (cannot recover from a transient high-load timeout).
- **(7960) [technical]: Injectable test seam, cross-platform verification, and `#320` test-alignment contract.**
  - Add an unexported test seam on `RunnerOptions` (e.g., `probeHarnessVersion` alongside existing `lookPath` and `binaryResolver` fields at `runner_options.go:292-294`, read through `lookPathFn` / `harnessResolver` at `runner.go:562-570`) plus an injectable clock (`nowFn`) for deterministic unit testing of concurrency, timeout, TOCTOU mismatch, and negative-TTL recovery without `time.Sleep`.
  - Include real-subprocess offline tests using a cross-platform Go test-binary helper (`TestMain` env sentinel handled before `os.MkdirTemp`, never argv-triggered per (7966) — the package's existing `TestMain` is at `standin_test.go:27`, compliant with `testing.md` Windows static guards — no POSIX-only `#!/bin/sh` or `Mode().Perm()` assumptions).
  - *Scope & `#320` boundary:* Do NOT assume earlier version discovery prevents provider-added tool-name suffixes; namespace stability across real turns stays verified separately. Once both this ticket and `#320` (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`) are on `develop`, `#320`'s cold-launch recycle test expectations align so verified cold launches assert `ON -> ON` retention with zero rotation while failed-probe discovery continues to test `OFF -> ON` single rotation.
- **(7961) [announced]: Ticket graph update and `performance.md` Rule 6 record.**
  - Add `261225-feat-agy-prelaunch-version-probe-cutover-gate` to `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on`'s frontmatter `blocked-by:` and `related:` (frontmatter-only edit preserves `261222`'s body-hashed Sage stamps per `internal/wsdoc/tickets_sage_freshness.go:278-286,393-460`).
  - Supersedes 6e99c2a596 (partially): its fingerprint-only cost choice over spawning `<harness> --version` stays for every steady-state start; this ticket adds `--version` only for opt-in harnesses on a cold or mismatched fingerprint, because Owner policy (7539)=b requires pre-launch version evidence and no in-process route exists for AGY.
  - Document `performance.md` Rule 6 compliance explicitly: `/Users/kang-sw/.local/bin/agy` is a compiled 315 MB native Mach-O executable with no sibling version manifest file, so no in-process route exists to learn its version before launch; the probe runs at most once per unseen binary fingerprint (deduped via singleflight, measured ~67–69 ms cold-miss cost, 0 file writes, 0 steady-state spawns), following the existing `codex_shard_version.go` precedent.
- **(7962) [announced]: Explicit supersedes record for 6e99c2a596.** (7961) carries the partial-supersession line for 6e99c2a596 (fingerprint-only cost choice), citing (7539)=b and Rule 6.
- **(7963) [technical]: One shared launch-command resolver.** Extract from `harnessBinaryOfFor` (`harness_versions.go:158-198`: bundled runtime `:166-174`, `builtinRegistrations()` name match `:179-184`, `registeredHarnessCommandFor` `:186`, bare-name `lookup` `:190-196`) a single helper returning `(prog, pre, res, fingerprint)`; `harnessBinaryOfFor` and the probe both call it, and the probe's `fpBefore` is the same value as `in.binary` computed at `exec_cutover.go:272-274`.
  - *Rejected:* Re-deriving the command separately in the probe (may run a different command from the one the cutover gate fingerprints).
- **(7964) [technical]: Positive cache hits re-persist into the store.** Because `cutoverVersionFor` reads only `r.versions.get(backend)` and the store keeps one record per backend, a late ACP report from an old-binary process can overwrite the probed record via `note()` (`harness_versions.go:108-126`). Every positive `preLaunchVersionCache` hit and every singleflight waiter released with a positive result therefore also calls `versions.noteIfAbsentForBinary(backend, ver, fp)` before the gate evaluates `seen`, so the hit re-establishes `seen.Binary == fp` for that launch.
  - *Rejected:* Returning the cached version without writing the store (cutover stays `OFF` and the window reopens).
- **(7965) [technical]: FIFO eviction skips in-flight probes.** Evict only completed entries (positive or negative), following `shardVersionCache` (`codex_shard_version.go:78-85`); when all 64 entries are in flight, skip probing for this launch (unknown -> cutover `OFF`) instead of evicting a running probe, preserving the at-most-one-subprocess-per-fingerprint promise of (7959).
- **(7966) [technical]: Test-binary-as-AGY safety.** Existing tests that register `AgyBackend{Command: os.Executable()}` (e.g. `TestAgyWorkerLaunchApprovalAndResume`, `agy_worker_test.go:150-161`) have a valid fingerprint and no seeded version, so they would now spawn the test binary with `--version`, fail flag parsing in `TestMain` (`standin_test.go:27-84`) with exit 2 and leak a `wsagent-test-homes-*` temp dir. The real-subprocess helper is gated by an env sentinel (never by argv `--version`), handled in `TestMain` before `os.MkdirTemp`; existing test-binary-as-AGY tests inject the `probeHarnessVersion` seam (or seed a matching version) so their cutover expectations stay unchanged.
  - *Rejected:* An argv-triggered helper (silently flips existing tests to cutover `ON`).
- **(7967) [technical]: Probe child environment via the runner resolver.** The probe uses `harnessBinaryEnvironmentFor(os.Environ(), res, r.harnessResolver())` (`harness_binary.go:193`; `ChildEnv` at `:182-195`) instead of bare `os.Environ()`, so resolver-managed or Windows shim installs get the same child-env adjustment as the dashboard probe (`harness_binary.go:285`); still never `StartSpec.Env` or stand-in trigger vars. The failure diagnostic names the fallback taken (coarse reason class plus fingerprint).
  - *Rejected:* Bare `os.Environ()` (probe may fail permanently on shim installs, silently leaving the window open).
- **(7968) [technical]: Phase 1 completion boundary.** Phase 1 is done when verification items 1-7 and 9, the regression commands and the static guards pass. Item 8 is required only if `#320`'s recycle tests exist on `develop` at implementation time; otherwise the Phase 1 `### Result` records the pending `#320` alignment as a follow-up and Phase 1 still completes. The placement of the `PreLaunchVersionProbe` field (`ExecCutoverSupport` or `BackendRegistration`) is left to implementation.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md` (Strict T0; `harness-versions.jsonl` 3-field schema unchanged; no compatibility row required)
- Convention: `ai-docs/manuals/performance.md` (Rule 1 bounded cache cap 64; Rule 6 one-time cold-miss subprocess only when no in-process route exists, zero steady-state spawns, ~67–69 ms measured)
- Convention: `ai-docs/manuals/testing.md` (Unified wait criteria `wstestutil.Wait*`, fake clock for TTL tests, zero `time.Sleep`, OS/CI parity `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`, `TestSelfSpawnGuard`)
- `(6659)` cutover-equality invariant MUST remain intact: never weaken cutover equality checks on recycle, and preserve fallback + single rotation when a binary is unknown, changes, or experiences a real static policy change.
- Never hold `r.mu` or `c.mu` while executing `--version` or waiting on singleflight `ready`.
- Never overwrite an already-stored valid `harnessVersions` entry for the exact same `binary` fingerprint from a probe (preserves seeded unit tests and live ACP authority).
- Update the stale comment in `internal/wsagent/exec_cutover.go` (`"It performs no version subprocess"`) to document the opt-in pre-launch probe on cold/mismatched fingerprints.
- Do not assume pre-launch version discovery prevents provider-added tool-name suffixes; keep namespace verification independent.

## Prior Art

- `agents-plugin-tool/internal/wsagent/codex_shard_version.go`: `shardVersionCache` (`ready`-channel singleflight, FIFO cap 64, context-cancel eviction, 5s timeout, `WaitDelay: 1s`, `HideWindow`, stdout-only 4096-byte `oneShotBuffer`, strict `codexShardVersionOK` parser, untrusted-output logging hygiene).
- `agents-plugin-tool/internal/wsagent/harness_binary.go:242-302`: `probeHarnessBinaryVersion` (dashboard `Rescan` `--version` probe, `:229-238`) with process-global `binaryVersions` cache keyed by `candidateBinaryIdentity` (`harnessCommand` + `harnessBinaryFingerprint`, `:248-254`), `HideWindow`, `WaitDelay`, 5s timeout, `cmd.Env = harnessBinaryEnvironment(os.Environ(), res)` (`:285`), stdout+stderr merged into one `oneShotBuffer` (`:288-289`). `oneShotBuffer` type: `oneshot.go:209`; `harnessCommand`: `backend.go:897`.
- `agents-plugin-tool/internal/wsagent/harness_versions.go:44-126`: `harnessVersions` store (`get`, `note`; one record per backend in `seen map[string]harnessSeen`); `:158-222`: `harnessBinaryOfFor`, `harnessBinaryFingerprint`; `harness_binary.go:169`: `registeredHarnessCommandFor`.

## Prior Decisions

- 6e99c2a596 (2026-11-22, commit): "Cost: one LookPath + EvalSymlinks + Stat per cutover-capable process start, next to the process spawn itself; chosen over spawning `<harness> --version` (performance.md Rule 6)." — bearing: contradiction-candidate
- a257e33c47 (2026-11-22, commit): "harnessUnresolved prefix: note() drops such reports, and execCutoverFor refuses before comparing versions" — bearing: supports
- 261117-feat-ws-hosted-antigravity-adapter (2026-11-17, Result): "Version source: `initialize` `agentInfo.version` (`\"1.5.9\"`, a bare dotted version that `parseHarnessVersion` reads; `agy --version` prints the same *(probe log)*)." — bearing: supports
- 472a5bbf4b (2026-12-06, commit): "P3-B of 261206-feat-code-mode-shared-fs-and-raw-blobs, based on P3-A config at 0136f0f3b. Default remains off. Only Claude and pi-rpc register support; codex/agy/werk/legacy pi keep native tools." — bearing: constrains
- 261206-feat-code-mode-shared-fs-and-raw-blobs (2026-12-06, Decisions): "Phase 3 removal is version-gated after a live probe (`(2564)`)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agy.go, registration.go or exec_cutover.go ExecCutoverSupport, new prelaunch_version_probe.go, harness_versions.go, exec_cutover.go, runner_events_state.go, runner_options.go, runner_startup.go plus tests under agents-plugin-tool/internal/wsagent |
| scope.surface | internal | all edits inside Go internal package agents-plugin-tool/internal/wsagent; harness-versions.jsonl on-disk schema unchanged per (7957) |
| scope.new_public_symbol | yes | exported PreLaunchVersionProbe type and field on ExecCutoverSupport (exec_cutover.go:37-42) or BackendRegistration (registration.go:30, ExecCutover field at :119), inside internal package |
| scope.new_type_contract | yes | PreLaunchVersionProbe Args/Parse contract, preLaunchVersionCache, harnessVersions.noteIfAbsentForBinary |
| scope.test_surface | new-files | new prelaunch probe tests plus existing agy_cutover_test.go, exec_cutover_test.go, codex_shard_version_test.go patterns, TestMain at standin_test.go:27, test-binary-as-AGY tests such as agy_worker_test.go:150-161 per (7966) |
| complexity.reuse_points | confirmed | shardVersionCache codex_shard_version.go:54-118, oneShotBuffer oneshot.go:209, harnessBinaryOfFor harness_versions.go:158-198, probeHarnessBinaryVersion harness_binary.go:256-302, versionInRange catalog.go:303 |
| complexity.side_effect_risk | moderate | adds a synchronous bounded subprocess on the fresh-launch cutover path (exec_cutover.go:270-284) and new writes to harness-versions.jsonl; fallback keeps today's OFF behavior |
| risk.correctness | high | singleflight, negative TTL cache, TOCTOU fingerprint recheck, ACP-authority overwrite and (6659) rotation interplay across concurrent launches |
| risk.fit | moderate | reverses 6e99c2a596 choice of fingerprint-only over --version spawn; parallel dashboard probe cache binaryVersions at harness_binary.go:242-302 merges stderr while this probe discards it; env aligned per (7967) |
| risk.test | moderate | real-subprocess cross-platform helper, fake clock, unified waits; #320 recycle alignment pending 261223-bug-agy-mux-worker-recycle-mcp-token-stability |
| risk.security_or_contract | moderate | spawns the resolved harness binary and parses untrusted stdout; persisted store contract claimed strict T0 with unchanged 3-field harnessSeen |

## Phases

### Phase 1: Bounded Pre-Launch AGY Version Probe and Cutover Gate Integration

Implement opt-in pre-launch AGY CLI version discovery before the first cutover policy decision so fresh daemons and post-AGY-upgrade starts enter steady-state cutover `ON` from turn 1 without altering `harness-versions.jsonl` on-disk compatibility.

#### Intended Behavior & Interface Sketch

1. **Harness registration opt-in (`internal/wsagent/registration.go` / `agy.go`):**
   Extend `ExecCutoverSupport` (`exec_cutover.go:37-42`) or `BackendRegistration` (`registration.go:30`) with an explicit pre-launch probe descriptor (enabled on AGY only):

   ```go
   type PreLaunchVersionProbe struct {
       Args  []string                     // e.g. []string{"--version"}
       Parse func(stdout string) (string, bool)
   }
   ```

   Wire `AgyBackend` (`agy.go:49`; its registration with `ExecCutover: &ExecCutoverSupport{Since: "1.5.14", ...}` is at `agy.go:56`, `:115-116`) with `Args: []string{"--version"}` and `Parse: parseAgyProbeVersion`:
   - `parseAgyProbeVersion` trims whitespace, rejects empty or multi-line input, accepts either `<semver>` (e.g. `1.6.4`) or `agy <semver>` (case-sensitive literal `agy` prefix + single token), and validates the token through the exact version parser/comparator used by `cutoverVersionFor`.

2. **Runner-scoped singleflight + bounded negative cache (`internal/wsagent/prelaunch_version_probe.go`):**

   ```go
   type preLaunchVersionCache struct {
       mu      sync.Mutex
       entries map[string]*preLaunchProbeEntry // keyed by binary fingerprint
       order   []string                        // FIFO eviction at max 64
       negTTL  time.Duration                   // default 60s
       now     func() time.Time                // injectable clock
   }

   type preLaunchProbeEntry struct {
       ready    chan struct{}
       version  string
       ok       bool
       failedAt time.Time
   }
   ```

   - `lookupOrProbe(ctx, binary, probeFn)`:
     - Fast path: if an entry exists and (`ok == true` or `now().Sub(failedAt) < negTTL`), return its cached result (waiting on `ready` with `ctx.Done()` if still in flight); a positive result (hit or released waiter) is re-persisted via `versions.noteIfAbsentForBinary` before the gate reads `seen` (7964).
     - Otherwise insert a new in-flight entry (evicting the oldest completed FIFO entry when `len(entries) >= 64`; if every entry is in flight, skip probing and return unknown per (7965)), unlock `mu`, and execute `probeFn(probeCtx)`.
     - If `probeCtx` was cancelled (e.g. runner shutdown), delete the in-flight entry under `mu` before closing `ready` so the next launch retries.
     - Otherwise populate `version`/`ok`/`failedAt` under `mu` and close `ready`.
   - `clearNegative(binary)`: called when `noteHarnessVersion` records a valid live ACP version for `binary`, clearing any cached negative failure entry immediately.

3. **Subprocess execution & TOCTOU fingerprint binding:**
   - Resolve `(prog, pre, res, fpBefore)` via the shared resolver helper extracted from `harnessBinaryOfFor` (7963) using the runner's injected `lookPathFn()` / `harnessResolver()`; `fpBefore` equals `in.binary` from `decideExecCutover`.
   - Return early (no spawn) if `fpBefore == "" || fpBefore == "-" || strings.HasPrefix(fpBefore, "unresolved:") || strings.Contains(fpBefore, "|missing")`.
   - Fast path before touching `preLaunchVersionCache`: check `versions.get(backend)` — if a valid version already exists for `seen.Binary == fpBefore`, return immediately (zero spawns on steady state and seeded tests).
   - Run probe via `r.opts.probeHarnessVersion` when injected in tests, else spawn `exec.CommandContext(probeCtx, prog, append(pre, probe.Args...)...)` with `5s` timeout, `WaitDelay: 1s`, `HideWindow`, `Stdin: nil`, `Stdout: &oneShotBuffer{remaining: 4096, onOverflow: cancel}` (as at `codex_shard_version.go:135`), `Stderr: nil`, and `Env: harnessBinaryEnvironmentFor(os.Environ(), res, r.harnessResolver())` (7967).
   - After exit `0` and `Parse(stdout)` success, recompute `fpAfter := harnessBinaryFingerprint(paths)`. Persist via `versions.noteIfAbsentForBinary(backend, ver, fpAfter)` ONLY IF `fpAfter == fpBefore` and `isValidProbeFingerprint(fpAfter)`.
   - On any error, timeout, overflow, parse rejection, or `fpAfter != fpBefore`, log structured diagnostic with fingerprint and reason class only (never raw stdout), write nothing to `harness-versions.jsonl`, and return unknown (cutover `OFF`, launch unblocked).

4. **Cutover & ACP integration (`exec_cutover.go`, `harness_versions.go`, `runner_startup.go`, `runner_events_state.go`):**
   - Call `r.ensurePreLaunchVersion(reg, binary, ...)` on the lock-free `decideExecCutover` path before `cutoverVersionFor` evaluates `seen` (skipped on rejoins — `runner_lead_start.go:355`, `runner_process.go:622` — and forced-true/forced-false paths — explorer/silent forced-true at `runner_process.go:611-616`, `WebResearchOnly` forced-false at `runner_process.go:617-618`).
   - Add `noteIfAbsentForBinary(backend, version, binary string) bool` to `harnessVersions` (`harness_versions.go:44-50`) under `s.mu` (writes only when no entry with the same `binary` already exists; the store keeps one record per backend, so this means `seen[backend]` is absent or has `Binary != binary`).
   - In `noteHarnessVersion` (live ACP path), call `preLaunchCache.clearNegative(binary)` and log a diagnostic warning if an existing record for the exact same `binary` had a different version before overwriting with the authoritative ACP version.
   - Update `exec_cutover.go:135-136` doc comment to reflect the opt-in pre-launch probe accurately.

5. **Deferred / Out-of-Scope:**
   - Extending pre-launch `--version` probing to Claude, Codex (non-shard), or Pi.
   - Modifying `harness-versions.jsonl` on-disk schema or adding a `source` field.
   - Relaxing `(6659)` cutover-equality checks or assuming discovery prevents provider-added tool suffixes.

#### Verification

- Unit tests (`internal/wsagent/`, `-race`, unified `wstestutil` waits, fake clock, zero `time.Sleep`):
  1. **Cold launch succeeds pre-launch probe -> `ON` from turn 1:** cold store + fake AGY returning `1.6.4` -> `decideExecCutover` returns `true` on launch 1, persists `harnessSeen{backend: "agy", version: "1.6.4", binary: fp}` to `harness-versions.jsonl`, and a subsequent `decideExecCutover` (recycle) produces zero cutover transition (`ON -> ON`) and zero second subprocess.
  2. **Probe failure / timeout / overflow / unparseable fallback:** launch proceeds unblocked with cutover `OFF`, nothing written to `harness-versions.jsonl`; subsequent live ACP `noteHarnessVersion` records `1.6.4` and clears negative cache, producing the expected single `OFF -> ON` transition.
  3. **Real subprocess offline fake-AGY test (cross-platform Go `TestMain` helper, no POSIX-only scripts):** verifies real `exec.CommandContext`, `Stdin=nil`, stdout-only parsing (ignoring stderr noise), exit 0 vs non-zero, and Windows-parity guards.
  4. **Concurrent burst singleflight:** N parallel cold starts on the same fingerprint invoke the probe exactly once; all N callers observe `ON` without holding `r.mu`/`c.mu`.
  5. **TOCTOU fingerprint mismatch:** binary modified (size/mtime changed) while probe is in flight -> result rejected, not persisted, cutover falls back to `OFF`.
  6. **Negative-cache TTL & cancellation eviction:** failed probe skips re-probing within `60s` (fake clock), retries after TTL expiry, clears immediately on live ACP report, and evicts immediately on context cancellation.
  7. **Non-overwrite & fixture safety:** pre-seeded matching `harnessVersions` entry is never overwritten and spawns zero probes; `fakeHarness` (`|missing`) and `unresolved:` fingerprints skip probing without spawning; ACP version mismatch on same fingerprint overwrites with ACP version and logs diagnostic.
  8. **Post-`#320` recycle test alignment (if `worker_mcp_recycle` / `agy_worker_recycle_live_test.go` is present on `develop` at implementation time; absent on `develop` at promotion, pending 261223-bug-agy-mux-worker-recycle-mcp-token-stability):** update/add offline cold-start recycle test asserting verified cold launch keeps `ON -> ON` with zero token rotation while failed-probe discovery still verifies `OFF -> ON` single rotation.
  9. **Test-binary-as-AGY safety and probe env:** existing `os.Executable()`-as-AGY tests (e.g. `agy_worker_test.go:150-161`) keep their cutover expectations with the injected seam and leak no `wsagent-test-homes-*` dir; the env-gated real-subprocess helper never triggers on argv `--version`; the probe child env comes from `harnessBinaryEnvironmentFor` (7966, 7967).
- Regression & static guards:
  - `go test -race ./internal/wsagent -run 'Test.*Cutover|Test.*HarnessVersion|Test.*PreLaunch|TestAgy'`
  - `go test ./cmd/ws-mcp -run 'TestSelfSpawnGuard'`
  - `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (both defined in `internal/wstestutil`: `testwait_guard_test.go:98`, `wstestutil_test.go:206`; see `ai-docs/manuals/testing.md`)
  - Verify `ws/tickets.verify` passes on both this ticket and updated `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on`.

### Result (a6548b2839) - 2026-12-25

- **Landed (cdb516b296..a6548b2839):** 1a1526977c spine; 33ebe43d6a probe implementation and AGY opt-in; c180da19e7 real-subprocess, test-binary safety and `#320` recycle tests; 9f7423e15f and 04a5dae627 review repairs; a6548b2839 Round 2 minors.
- **Opt-in:** `ExecCutoverSupport.PreLaunchVersion *PreLaunchVersionProbe{Args, Parse}` (exec_cutover.go). Only AGY sets it, as `--version` + `parseAgyProbeVersion` (agy.go). Claude, Codex and Pi are untouched.
- **Shared resolver (7963):** `harnessLaunchFor` returns `harnessLaunch{prog, pre, res, binary}`, and `harnessBinaryOfFor` delegates to it. The probe runs exactly the fingerprinted command.
- **Probe (prelaunch_version_probe.go):**
  - Runs only from `decideExecCutover`, on fresh starts, and only when the fingerprint is valid and has no stored version.
  - `spawnHarnessVersionProbe`: 5s timeout under `r.startCtx`, `WaitDelay` 1s, `HideWindow`, stdin nil, 4096-byte stdout cap that cancels on overflow, stderr discarded. Env is `harnessBinaryEnvironmentFor(r.environ(), res, r.harnessResolver())`.
  - TOCTOU: a result counts only if `fpAfter` equals `fpBefore`.
  - Diagnostics carry the backend, fingerprint and a coarse reason only; raw output is never logged.
- **Cache:** runner-scoped `preLaunchVersionCache`.
  - One probe per fingerprint at a time (singleflight).
  - Cap 64; FIFO evicts only completed entries; when all 64 are in flight, the start is not probed.
  - Failed probes are cached for 60s (clock injectable).
  - A cancelled probe is evicted before `ready` closes, and its waiters retry.
  - A positive hit is re-saved through `noteIfAbsentForBinary` (7964).
- **Store:** `harnessVersions.noteIfAbsentForBinary` never overwrites a record for the same fingerprint, and the 3-field `harness-versions.jsonl` schema is unchanged. Strict T0, so no compatibility row.
- **Live ACP authority:** `noteHarnessVersion` calls `preLaunch.noteLive`.
  - A completed cache entry for the binary is replaced by the live version.
  - An in-flight probe adopts the live version when it finishes.
  - If the stored version for the same binary differed, one diagnostic line is logged (fingerprint and reason, no versions).
- **Test safety (7966):** `TestMain` saves the production probe and installs an always-error default before `m.Run`. The fake-AGY stand-in is selected only by the env var `WSAGENT_PRELAUNCH_PROBE_STANDIN`, never by argv; an AST guard enforces this.
- **Item 8 (`#320` alignment, present on develop):**
  - wsagent: `TestAgyWorkerMCPRecyclePreLaunch*` covers a verified cold launch (ON -> ON, zero rotation) and a failed probe (OFF -> ON, one rotation).
  - cmd/ws-mcp timing: `TestAgyWorkerRecycleColdDiscoveryRotation` now uses a per-fixture fake agy whose `--version` fails, keeping OFF -> ON with one rotation. New `TestAgyWorkerRecycleVerifiedColdRetention` checks verified ON -> ON. `runRecycleDiscovery` now expects verified mode.
- **Verification:**
  - `go build` and `go vet ./internal/wsagent`: clean.
  - Targeted `go test -race ./internal/wsagent -run '^(TestPreLaunch.*|TestAgyWorkerMCPRecycle.*|Test.*Cutover.*|Test.*HarnessVersion.*)$'`: ok (local).
  - Targeted `-race` with `TestAgy.*` added: ok (local, at c180da19e7).
  - Full non-race `go test ./internal/wsagent`: ok in 274.8s (wsl-build, at a6548b2839).
  - `go test -tags timing ./cmd/ws-mcp -run '^(TestAgyWorkerRecycleColdDiscoveryRotation|TestAgyWorkerRecycleFakePhysicalRehearsal|TestAgyWorkerRecycleVerifiedColdRetention)$'`: ok. Before the fix, the cold-start assertion failed, as the review predicted.
  - `TestSelfSpawnGuard`, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`: ok.
  - Full non-race `go test ./cmd/ws-mcp` (local Mac): 2 failures, neither caused by this change:
    - `TestLauncherServesThroughTheDaemonItStartsFromTheStagedCopy` also fails at base cdb516b296 (stray `publish.lock` staging entry, launcher_proxy_test.go:380).
    - `TestLockRemoteControllerRetainedTerminalBeforeWriteError` passes in isolation; it was a load timeout.
- **Review:** full, four `:large` lenses over cdb516b296..c180da19e7, then Round 2 (correctness and test) over c180da19e7..04a5dae627.
  - Round 1: performance clean; fit clean with 4 Minors (3 fixed); test raised one Important (post-upgrade coverage, fixed); correctness raised one Important (cmd/ws-mcp `#320` timing tests, fixed).
  - Round 2: clean; its 2 Minors were fixed in a6548b2839.
- **Follow-ups:**
  - A shared capped `--version` spawn helper and a generic singleflight cache across codex_shard_version.go, harness_binary.go and prelaunch_version_probe.go (fit Minor, deferred).
  - The env-gated live `TestAgyShardLiveWorkerIdleRecycleMCPTokenStability` (real agy, Owner-supervised) now expects verified ON -> ON but has not been run.
- `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` already carried this ticket in `blocked-by` and `related` on develop (7961), so no edit was needed. The `agy.acp_multiplexer` default is unchanged.
