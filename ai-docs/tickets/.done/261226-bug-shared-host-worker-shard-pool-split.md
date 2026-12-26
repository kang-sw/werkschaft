---
title: "공유 호스트(Codex·AGY·Pi) 리드/워커 샤드 풀 분리 및 WS_MCP_WORKER 격리 ((7752))"
blocked-by:
  - 261226-bug-ws-mcp-pi-token-hardening-and-allowlist
related:
  261226-bug-ws-mcp-pi-token-hardening-and-allowlist: "must land first: defines the WS_MCP_WORKER contract and the hosted_cli.go/proxy.go refusal; this ticket replaces the shared-host exclusion in its (9309)"
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: "overlapping reload and rejoin code, no contract dependency; whichever lands second re-reads the cited lines"
  261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on: "owns the AGY multiplexer default; this ticket leaves that default false"
  261214-feat-codex-app-server-multiplexer: "its (4150) put Codex leads and workers in one shard pool, which this ticket splits; also the source of the shard memory measurements"
  261214-feat-agy-acp-single-process-multiplexer: "AGY primary-shard rule; its isolated profile axes now include the role"
  261224-bug-superseded-core-holder-tenant-drain-and-turn-recycle: "owns the superseded-Core recycle and its stop guards (7457)/(7460), which step 4 extends"
  261222-feat-v056-codex-mux-default-on: "made the Codex multiplexer default-on"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e396c1c35cf645b0
sage-review-completeness-reviewed: e396c1c35cf645b0
promoted: 2026-12-26
completed: 2026-12-27
---

# Split shared-host shard pools (Codex, AGY, Pi) by lead and worker so worker shards carry WS_MCP_WORKER=1 ((7752))

## Background

Paths are relative to `agents-plugin-tool/`. Citations were checked on `7ec72065c2`.

The nested `ws-mcp` CLI gives the lead runner handle to a caller without a
capability token (`cmd/ws-mcp/hosted_cli.go:124`, `cmd/ws-mcp/proxy.go:887`).
`261226-bug-ws-mcp-pi-token-hardening-and-allowlist` closes this for worker exec
jobs and dedicated worker processes by setting `WS_MCP_WORKER=1` and refusing the
handle when it is present.

Shared harness hosts stay open. One OS process serves leads and workers, so it
cannot carry the marker, and a worker's native shell inside it still gets the lead
handle from a bare `ws-mcp` call.

| Host | Shared environment and key today | Role in key |
|---|---|---|
| Codex | `codexShardEnv` drops all `WS_MCP_*` (`internal/wsagent/codex_shard.go:66-97`); key at `:145-147` | none |
| AGY (opt-in) | `agyScrubHostedSessionEnv` (`internal/wsagent/agy_shard.go:83-101`); key at `:126-137` | none |
| Pi `--mux` | `launchCommand` (`internal/wsagent/pirpc_shard.go:103-138`); every non-ephemeral worker uses it (`requiresShard`, `:26-40`) | none |

## Decisions

- **Owner `(7752)=a` (2026-12-26, verbatim `7751,7752=a`):** split the shared-host
  shard pool by role (`lead` or `worker`) on Codex, AGY and Pi. Worker shards carry
  `WS_MCP_WORKER=1`; lead shards do not, so leads keep their nested CLI handle. T0.
  `agy.acp_multiplexer` stays `false` by default.
  - Rejected: `(7752)=b`, an explicit lead credential for every CLI call, which
    breaks tokenless lead shells.
  - Rejected: `(7752)=c`, accepting the gap.
- **Supersedes the shared-host part of (9309)** in
  `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`, which kept the marker out of
  shared hosts because it would split them. The split is now intended. The rest of
  (9309) stands.
- **(9408) Supersedes `261214-feat-codex-app-server-multiplexer` (4150)**, which put
  Codex leads and workers in one shard pool: `(7752)=a` splits that pool by role. The
  rest of that ticket stands: one account per shard, dedicated special modes and the
  shared adapter. The role also becomes one of the "isolated profile axes" that
  `261214-feat-agy-acp-single-process-multiplexer` already allows.
- **(9400) [technical]** Use the marker name and helper that the blocker lands, and
  set the marker after each host's scrub. Rejected: a second Go literal, which could
  drift from the refusal check. `pi-mux-host.mjs` cannot import the Go constant, so it
  holds the one allowed copy, and a test compares the two.
- **(9401) [technical]** The role is `lead` when `StartSpec.Lead` is set and `worker`
  otherwise, so an unclassified launch is a worker. Add it as an explicit input to
  the existing `Profile` digest. Rejected: relying on the environment hash alone,
  which stops separating roles if a later filter drops the marker. Rejected: a new
  `ShardKey` field, because `wsholdergo.ShardKey` is sent to the Core holder
  (`internal/wsholdergo/tenant_types.go:17-22`) and would change that protocol.
- **(9402) [technical]** Drain pre-upgrade mixed shards without killing a turn or a
  native subagent. Rejected: force-stopping them. Rejected: reusing the
  `recycleStaleChild` guards for the restart before dispatch, because `idleNow()` does
  not see native subagents. See Phase 1, step 4.
- **(9403) [technical]** Accept up to twice as many shared harness processes while
  both roles are active. See Constraints. Rejected: a shorter idle grace for one
  role, which adds cold starts.
- **(9404) [technical]** T0 against `v0.56.2`: no MCP, store, manifest or holder
  protocol change.
- **(9405) [technical]** Verify each host separately, including the upgrade path.
  Rejected: one shared-helper test, because each host filters the environment in
  its own code.
- **(9406) [technical, auto-confirmed]** Pi receives its role as a host argument, not
  as an inherited variable, and `pi-mux-host.mjs` sets the marker after its own
  scrub. Three filters remove `WS_MCP_*` on the way to that process:
  `RuntimeStatus.Env` (`internal/wspiruntime/host.go:30-53`), the shard adapter
  (`internal/pishard/host.go:180`) and `pi-mux-host.mjs:10-17`. Rejected: exempting
  the marker in all three, because a retained `v0.56.2` Core still runs the old
  adapter and would drop it silently. Arguments pass through that adapter unchanged.
  In `--mux` mode, only an explicit `lead` role leaves the marker unset. A missing or
  unknown role counts as a worker, as in (9401), so a wiring mistake costs a lead its
  nested CLI handle instead of giving a worker the lead handle.
- **(9407) [technical, auto-confirmed]** `shardProfiles` tracks the active Codex
  profile per role. Today it keeps one per harness, slot and root
  (`internal/wsagent/shard_admission.go:60-92`) and drains the previous one when it
  changes, so lead and worker launches in one root would drain each other's shard.
  Rejected: dropping the observer, which keeps stale-binary shards until idle.

## Constraints

- **Sequencing:** build on the blocker's landed marker, helper and refusal logic.
- **`agy.acp_multiplexer` stays `false` by default**
  (`internal/wsconfig/scope.go`, `agents-plugin-wsflow/agy-config-manifest.json`).
- **Scrubbing is unchanged on both roles:** `WS_MCP_SESSION_TOKEN`,
  `WS_MCP_PI_TOKEN`, `WS_HOSTED_*`, `PWD` and `OLDPWD` stay out wherever they are
  removed today.
- **Processes:** the split adds no `ws-mcp` process, because adapter shards run inside
  the Core holder (`performance.md` Rule 6). It can add one harness process per
  otherwise identical key while both roles are active. A busy key can already
  overflow to 8 shards (`maxShardsPerKey`), and that limit now applies per role.
- **Memory:** a Codex app-server measured about 55.8 MiB RSS at start and 82.44 MiB
  with one thread (`261214-feat-codex-app-server-multiplexer`). AGY and Pi are not
  measured. The existing 10-minute idle grace ends the unused shard.
- **Threat boundary:** as in the blocker, this limits accidental authority. A process
  of the same user can still unset the marker.
- **Compatibility row:** Phase 1 adds a T0 row to the change table in
  `ai-docs/manuals/release-compatibility.md`. Number 116 is reserved. Set the final
  number and release marker at integration.
- **Tests:** targeted `-race` runs on touched tests only.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261226-bug-ws-mcp-pi-token-hardening-and-allowlist (2026-12-26, Decisions): "Set `WS_MCP_WORKER=1` in a native harness environment only when the process is dedicated to one worker, over setting it for every worker." — bearing: contradiction-candidate
- 261214-feat-codex-app-server-multiplexer (2026-12-14, Decisions): "share one unified Codex shard adapter on the same `1 account slot = 1 primary shard` pool in a single phase" — bearing: contradiction-candidate
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-14, Decisions): "secondary shards created only for distinct binary/isolated profile axes" — bearing: constrains
- 2d00631415 (2026-12-25, commit): "shard-host sharing between distinct workers is not part of the contract" — bearing: supports
- a990c0c0a0 (2026-12-16, commit): "Each root observes reloads independently, so a slot-wide drain can retire the replacement and other binaries" — bearing: constrains
- 4c8dbae4df (2026-12-16, commit): "Reconfiguring the live SDK dispatcher would redirect active siblings." — bearing: supports
- 5a63a1149b (2026-12-16, commit): "Fresh hosted Pi workers and standard leads require the existing shard admission path." — bearing: constrains
- c2e9246c6a (2026-12-24, commit): "Layer 1 hub ShardDrain + Layer 2 superseded-Core turn-boundary recycle with running children" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent shard files, shard_admission.go, runner_conv_kick_input.go, scripts/pi-sdk-poc/pi-mux-host.mjs and its embedded bundle |
| scope.surface | cross-module | wsagent launch keys, wspiruntime bundle, cmd/ws-mcp grant behavior |
| scope.new_public_symbol | no | role is package-internal; the marker helper comes from the blocker |
| scope.new_type_contract | no | ShardKey and the holder protocol are unchanged (9401) |
| scope.test_surface | existing | codex_shard_test.go, agy_shard_test.go, agy_shard_lead_test.go, pirpc_shard_test.go, superseded_core_test.go, hosted_cli_token_test.go |
| complexity.reuse_points | confirmed | shardProfile, supersededHolder, supersededStopBlocker, restartProcess, DrainShardProfile |
| complexity.side_effect_risk | high | changes process sharing for every Codex and Pi session and restarts idle workers after an upgrade |
| risk.correctness | high | the profile observer can drain the other role; Pi drops the marker in three places |
| risk.fit | low | extends existing digest inputs and the existing recycle path |
| risk.test | high | three hosts, native-shell environment checks and an upgrade fixture |
| risk.security_or_contract | high | decides whether a worker shell gets the lead runner handle |

## Phases

### Phase 1: Role-partitioned shard pools with a marked worker shard

1. **Split the key.** Add the role to the profile digest in `prepareCodexShard`,
   `agyBuildShardKey` and `pirpcShardProfile` (9401). Sessions of the same role keep
   sharing as today.
2. **Mark worker shards.** For Codex and AGY, add the marker to the worker
   environment after the scrub and before hashing. Their shard adapters pass it
   through (`internal/codexshard/host.go:94-120`,
   `internal/acpshard/host.go:1050-1092`), also in `v0.56.2`. For Pi, pass the role
   as an argument after `--mux` and set the marker in the host (9406), then rebuild
   the embedded bundle with `scripts/pi-sdk-poc/build.mjs`. A lead shard never
   carries the marker, even when the daemon inherited one.
3. **Observe per role (Codex only; AGY and Pi do not use this observer).** Key
   `shardProfiles` by role (9407). A profile change drains only that role's previous
   profile. When Codex sharing is turned off or the Codex version is unsupported
   (`codex_shard.go:36`, `:133`), drain the previous profile of both roles.
4. **Leave pre-upgrade shards.**
   - New launches never join one: Core buckets are keyed by daemon boot
     (`tenantBucketKey`), and a restarted daemon uses a new boot nonce.
   - A rejoined worker keeps its running process. An open turn finishes there.
   - After the turn, or right after replay when idle, the existing superseded-Core
     recycle (`internal/wsagent/superseded_core.go`) stops the process, and the next
     wake starts on a worker shard.
   - That recycle waits 30 seconds after a turn. Input arriving in between must not
     start another turn on the old shard: before dispatch, beside `recycleStaleChild`
     (`internal/wsagent/runner_conv_kick_input.go:48`), restart an idle worker whose
     shared holder is superseded.
   - Guard that restart with `supersededStopBlocker`, not `idleNow()`. Ignore only the
     reasons that report input waiting to be dispatched: `queued_input`,
     `queued_signal`, `mail_debounce`, `held_input`, and the held-input, mail and
     child-report parts of `holding`. Every other reason still blocks, including a
     running native subagent, a pending approval, a live exec job and a session that
     cannot resume. Skip the ignored checks inside the evaluation: the function returns
     only its first match, so discarding that result would hide a later blocker.
     The waiting input must survive the restart and be delivered once.
   - Share the recycle's loop guard, which is per conversation. Skip the restart while
     `stoppedFrom` is set, and set `stoppedFrom` before restarting, because
     `restartProcess` does not. The guard clears once the conversation is seen on a
     holder that is not superseded.
   - A worker that a guard keeps busy, for example by a live exec job, stays on the
     old shard until the guard clears. This is an accepted residual.

**Out of scope:** the AGY default, dedicated launches, and `WS_MCP_SESSION_TOKEN` in
native shells.

**Verification:**

- For Codex, opt-in AGY and Pi: a lead and a worker with otherwise equal inputs run
  in different processes, while two workers share one and two leads share one.
- For each host, the environment that a native shell receives has the marker in a
  worker shard and not in a lead shard, and has no session or capability token. For
  Pi, check the real bundled host, since fixtures skip its scrub.
- With each of those environments, a tokenless nested CLI call is refused the lead
  handle from a worker shard and gets it from a lead shard.
- A Pi worker launched through the `v0.56.2` adapter filter still ends up marked. A
  `--mux` host started with no role or an unknown role is marked, and the marker name
  in the bundled host equals the Go constant.
- Alternating lead and worker Codex launches in one root starts two processes in
  total and drains neither. Replacing the binary drains each role's old profile once.
  Turning sharing off drains both.
- Upgrade: an in-flight worker turn on an old shard finishes; the worker's next input,
  sent inside the 30-second grace, runs once on a marked shard; the old shard then
  closes. The same holds when that input is a child's report. A worker whose
  replacement also lands on a superseded Core is not restarted again. Input that
  arrives while a native subagent runs on the old shard does not restart the worker or
  stop the subagent.
- `TestAgyShardDefaultAndOptInCallThrough` still passes.
- Update tests that assert the old sharing: `TestCodexShardProfileAndThreadAuth`
  ("role split the profile"), `TestPiRPCShardSharedAndDedicatedIsolation` (lead and
  worker share a PID), and the blocker's check that a shared host's environment and
  key are unchanged.

### Result (6cffbbe906) - 2026-12-27

Landed on `impl/develop/syrup-swell-hardy` (integrated with `develop` `91b266b30d` in `09155dde3e`):

- **Role-partitioned shard keys & markers** (`45db5794d8`, `4cd07a369e`, `e5b10b00ab`):
  - Added role (`lead` when `StartSpec.Lead != nil`, else `worker`) explicitly into the profile digest in `shardProfile` / `prepareCodexShard`, `agyBuildShardKey`, and `pirpcShardProfile` without changing `wsholdergo.ShardKey` (T0).
  - Marked Codex and AGY worker shard environments with `wsharnessenv.WorkerMarker=1` after scrub and before hashing; lead shards never carry the marker. Scrubbing of `WS_MCP_SESSION_TOKEN`, `WS_MCP_PI_TOKEN`, `WS_HOSTED_*`, `PWD`, and `OLDPWD` is unchanged; `agy.acp_multiplexer` default stays `false`.
  - Passed Pi's role as an argument after `--mux` (`lead` | `worker`) and set `WS_MCP_WORKER=1` inside `scripts/pi-sdk-poc/pi-mux-host.mjs` after its scrub for any role other than `lead` (missing/unknown defaults to worker), keeping `v0.56.2` Core adapter compatibility; rebuilt `internal/wspiruntime/sdk/pi-mux-host.mjs.gz` and updated `scripts/pi-sdk-poc/manifest.json` + `verify.mjs`.
  - Keyed Codex `shardProfiles` by role (`shard_admission.go`) so alternating lead/worker launches do not drain each other, while disabling sharing or encountering an unsupported Codex version drains both roles.
- **Pre-dispatch superseded shared-worker recycle & compatibility** (`fb676b4962`, `6cffbbe906`):
  - Added `recycleSupersededSharedWorker`, `hasSupersededDispatchInput`, `supersededStopBlockerMode` (`superseded_core.go`), and `supersededHoldingMode` (`spawn.go`), invoked from `kickInput` (`runner_conv_kick_input.go`) beside `recycleStaleChild`.
  - Evaluates `supersededStopBlockerMode(true)` before `hasSupersededDispatchInput`, shares the `stoppedFrom` loop guard, stops via `stopProcessLabelled("idle_timeout", supersededStopLabel)`, and delegates the fresh start to `c.kick()` so publication deferral (`StartForPublication`), admission refusal, pending slot rotation, and `TurnFailed` settlement on failed replacement starts follow the standard processless-kick contract.
  - Added T0 compatibility row 116 in `ai-docs/manuals/release-compatibility.md`, preserving `develop`'s `Next new row number: 120`.
- **Verification & merge interaction tests** (`fb676b4962`, `8095aa4cfb`, `6cffbbe906`):
  - Added/updated per-host role split, native-shell environment, nested CLI refusal (`TestHostedCLISharedHostWorkerAndLeadNativeShellEnv`), Pi bundled host/v0.56.2 filter (`internal/pishard/host_test.go`, `internal/wspiruntime/sdk_test.go`), Codex observer (`TestCodexShardRoleObserver`), AGY (`TestAgyShardRoleSplitPools`, `TestAgyShardEnvRoleMarker`, `TestAgyShardDefaultAndOptInCallThrough`), and superseded-Core upgrade tests including `#589` open-turn recovery/requeue, `ErrExitAckPending`/joined stop failures, pending final result (`pendingSettlement`/`awaitExec`) and reported child checkpoints, failed replacement start settlement, publication deferral, and dedicated-worker/shared-lead skip checks (`superseded_core_test.go`).
  - Verified on `8095aa4cfb` and post-repair `6cffbbe906` (local Mac, `env -u GOTMPDIR`; `wsl-build` closed for quiet hours):
    - Darwin & `GOOS=windows` `go vet` across touched packages: PASS.
    - `go test -count=1 ./internal/wstestutil`: PASS (8.8s).
    - `go test -race -count=1 ./internal/wsharnessenv ./internal/codexshard ./internal/acpshard ./internal/pishard ./internal/wspiruntime` (unchanged since `8095aa4cfb`): PASS.
    - `go test -count=1 -run '^TestHostedCLI.*$' ./cmd/ws-mcp` (unchanged since `8095aa4cfb`): PASS (20.6s).
    - `go test -count=1 -run '^(TestCommonCodeHasNoHarnessNameBranch|TestCodexShard.*|TestAgyShard.*|TestPiRPC.*|TestWorkerExec.*|TestSupersededCore.*)$' ./internal/wsagent` (`8095aa4cfb`: PASS 101.1s; `TestCommonCodeHasNoHarnessNameBranch|TestSupersededCore.*` re-run on `6cffbbe906`: PASS 8.8s).
    - `go test -race -count=1 -run '^(TestCommonCodeHasNoHarnessNameBranch|TestReportedChild.*|TestCodexWorker.*|TestHeldChildOpenTurn.*|TestExitAckPending.*|TestLeadExitAckPending.*|TestShardWorkerExitAckPending.*|TestStopProcessExitAckPending.*|TestRetireHolderExitAckPending.*|TestDowngradeRetirementExitAckPending|TestCrossHarnessRetirementExitAckPending|TestSupersededCoreSharedWorker.*|TestSupersededCoreStopBlockerModeSkipsOnlyWaitingInput)$' ./internal/wsagent` (`6cffbbe906`): PASS (93.4s).
    - Pi bundle build (`node scripts/pi-sdk-poc/build.mjs --refresh`) & `verify.mjs` passed on `e5b10b00ab`; real bundled `pi-mux-host.mjs.gz` exercised by `wspiruntime`/`pishard` `-race` tests.
- **Review:** Full 4-lens `:large` review over `baac5711fa..6cffbbe906` (Round 1 Performance/Fit/Test clean; Correctness 1 Important + 1 Minor fixed in `6cffbbe906`, along with Performance Minor, Fit Minor doc typo, and Test Minor #2/#4a; Round 2 Correctness & Test clean on `6cffbbe906`, 0 Critical, 0 Important, 0 escalations). Remaining non-blocking Minors noted in review artifacts (dead `supersededHolding` wrapper, dead `observe` empty-profile branch, cross-package test-helper duplication, direct Codex/AGY `shardProfile` role-only check, AGY/Pi upgrade fixtures, four `hasSupersededDispatchInput` edge branches).
- **Omitted:** Linux (`wsl-build` closed by Owner quiet-hours order) and native Windows runtime runs; unfiltered full-package `wsagent` `-race` (per worker policy).
