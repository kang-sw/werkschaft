---
title: "워커 능력 토큰(WS_MCP_PI_TOKEN) exec 스크러빙·정확값 마스킹 및 영속화 강화"
blocked-by: [261226-bug-by-token-endpoint-allowlist-enforcement]
related:
  261226-bug-by-token-endpoint-allowlist-enforcement: "must land first: split-out sibling (former item E1) that enforces the worker allowlist in serveToken; both edit wsagent/children.go, and Phase 2 here must keep the allowlist it reads"
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: "overlapping edits, no contract dependency: Phase 2 touches the same rejoin files (runner_reattach.go, runner_process.go, children.go, record.go), and Phase 1 touches the GOTMPDIR sites (scripts/dev_lib/launch.py, execjob/hosted_launch.go); whichever lands second re-reads the cited lines"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0043ab6a033976ee
sage-review-completeness-reviewed: 0043ab6a033976ee
promoted: 2026-12-26
completed: 2026-12-27
---

# Harden the worker capability token (WS_MCP_PI_TOKEN): exec scrubbing, persistence, exact-value redaction

## Background

A spawned worker that may delegate holds a capability token: 32 random bytes as
64 lowercase hex characters, drawn by `issueToken`
(`agents-plugin-tool/internal/wsagent/children.go:108`). The token is the bearer
credential for `POST /agents/by-token/<op>`, so whoever holds it acts as that
worker toward the daemon. Three leaks exist. All citations below were checked on
`b4f526f14f`; paths are relative to `agents-plugin-tool/`.

1. **Exec subprocesses inherit it (A).** `Server.environ()`
   (`internal/mcp/process_env.go:509-514`) returns the caller's whole
   environment, and every subprocess a tool starts runs under it.
2. **Removing it naively widens authority (B).** The nested `ws-mcp` CLI treats
   an empty token as a lead and grants the lead runner handle.
3. **It is stored in plaintext and passes redaction (D, C).** The worker record
   holds it twice, and `wsredact` masks `NAME=value` forms but not a bare
   64-hex value.

Allowlist enforcement on the token route (former item E1) is owned by
`261226-bug-by-token-endpoint-allowlist-enforcement`. The word "allowlist" in
this stem is historical.

### Threat boundary

This reduces accidental exposure (logs, transcripts, `env` dumps, remote hosts,
child tools). It is not a sandbox: a process running as the same user can still
unset the markers, or read a 0600 file.

### Verified `environ()` consumers

- The exported `Server.Environ()` (`internal/mcp/process_env.go:517`) has **no
  production caller**; only `internal/mcp/process_env_fallback_test.go:17` calls
  it. The other `.Environ()` hits in the tree are `ExecRunner.Environ` fields or
  `exec.Cmd.Environ()`.
- The leak runs through the unexported `s.environ`, including **method values**
  that a search for `environ()` misses.
- No production reader of `s.environ()` needs the token or endpoint from it.
  In-process credential reads go through `s.getenv` (see Constraints).

| Consumer | Site |
|---|---|
| `exec.run`, `exec.locked` with `exe` | `internal/mcp/server_exec_hosted.go:299` |
| `exec.shell`, `exec.locked` with `cmd` | `internal/mcp/server_exec_hosted.go:317` |
| Legacy non-hosted `exec.spawn` / `exec.shell` | `internal/mcp/server_exec_hosted.go:399` -> `internal/execjob/execjob.go:245` |
| Legacy launch run as a hosted job | `internal/mcp/server_exec_hosted.go:481` |
| Remote `exec.locked`: the local controller, and downstream its ssh/rsync/sftp children | `internal/mcp/server_exec_locked.go:333`; `internal/wslockremote/sync_direct.go:166`, `sync_sftp.go:320` |
| External sync command (downstream of the controller) | `internal/wslockremote/syncdriver.go:276-285` |
| `mode: hold` local payload (downstream of the controller) | `cmd/ws-mcp/lock_remote_hold.go:146-172` |
| Remote probe | `internal/mcp/server_exec_probe.go:137` |
| Git runners (method values) | `internal/mcp/process_env.go:559`, `:568`; `internal/mcp/ticket_index.go:50` |
| Tracker host, including `ssh-keygen` (method value) | `internal/mcp/tracker_host.go:38-39` |
| Worktree hooks | `internal/mcp/worktree_hooks.go:99-121`, fed by `worktree_provisioning.go:897`, `worktree_remove.go:148`, `worktree_release_notice.go:269` |
| Direct Git calls: code index, merge plan, commit search | `internal/mcp/fs_symbol_scope.go:284`, `fs_symbol_search.go:153`, `:234`, `:328`, `fs_symbol_prefetch.go:143`; `git_merge_plan.go:130`; `git_search.go:804` |
| `wsdoc`, `wsstate` and `wsconfig` options that may run Git | `internal/mcp/server_dispatch_tickets_playbook.go`, `server_tickets.go`, `server_dispatch_git_worktree.go`; `process_env.go:530`, `:535` |

Two paths behave differently:

- **The dashboard composer** builds its environment in `composerEnviron`
  (`internal/wsagent/composer_exec.go:93-111`), not through
  `Server.environ()`. It accepts leads only (`ComposerRoot`, `:68-70`), so no
  worker token flows through it and it needs no scrub.
- **Read-only exec already drops the token.** `readOnlyEnvironment`
  (`internal/execjob/readonly_policy.go:732`) keeps an allowlist of names. It
  therefore drops any worker marker too, and its nested CLI looks like a lead's
  today.

## Decisions

- **`(7742)=a` [Owner, 2026-12-26]** The worker record persists a random
  association nonce in both legacy fields (`capability_secret` and
  `mcp_env["WS_MCP_PI_TOKEN"]`). The live capability token stays in RAM only and
  is minted again on rejoin. T0 against `v0.56.2`.
  - Rejected: keeping the plaintext token in the 0600 record.
  - Rejected: hashing `capability_secret` only. `mcp_env` still holds the
    plaintext, and it breaks `workerHolderMatches` on `v0.56.2`, which hashes the
    stored value and compares it with the holder's metadata. That is T3.
- **`(7743)=a` [Owner, 2026-12-26]** Block nested `ws-mcp` CLI `agent.*`
  forwarding inside worker exec jobs, as a T0 role tightening in this ticket.
  Native-shell exposure of `WS_MCP_SESSION_TOKEN` goes to a separate ticket.
  - Rejected: preserving nested CLI `agent.*` through a redesign.
- **Compatibility: T0 against `v0.56.2` for every phase.** Phase 1 refuses a role
  before any write and adds one environment variable that older binaries ignore.
  Phase 2 keeps field names and shapes; the skew behavior is in its Residual
  text. Phase 3 adds one rule name, which `v0.56.2` accepts per (9307).
- **(9300) [technical, auto-confirmed]** Scrub inside
  `Server.environ()`/`Environ()`, and repeat after the env overlay in the two exec
  launchers (`internal/execjob/hosted_launch.go:512-520`, and the legacy launcher
  at `internal/execjob/execjob.go:245`). `s.env` and `getenv` stay raw.
  - Rejected: patching each call site, which misses the method values and any
    later consumer.
- **(9301) [technical, auto-confirmed]** Scrub only when the source environment
  identifies a worker: a nonempty token, `WS_MCP_WORKER`, or
  `WS_MCP_AGENT_SESSION_KEY`. Rejected: always scrubbing, because a lead's exec
  jobs must keep their nested lead CLI.
- **(9302) [technical, auto-confirmed]** The launcher scrub runs after
  `OverlayEnv`. Rejected: scrubbing the base only, because a tool call's `env`
  argument could blank the sentinel by accident. Identification there uses all
  three names, since the overlay may already have blanked the token.
- **(9303) [technical, auto-confirmed]** The sentinel is one exported constant
  that is not 64 hex characters. Rejected: a random value per launch, which
  cannot be recognized and could be masked as a token.
- **(9304) [technical, auto-confirmed]** On rejoin, the fresh token and current
  endpoint go into a cloned RAM copy of `mcp_env` before `attachMCP`. Rejected:
  relying on per-call binding credentials, because only agy sets
  `RetainIdleShardMCP`; the others read the hello snapshot.
- **(9305) [technical, auto-confirmed]** Match live tokens by scanning lowercase
  hex runs and looking up each 64-byte window in an immutable set. Rejected:
  searching the body once per token, whose cost grows with the number of workers.
- **(9306) [technical, auto-confirmed]** Mask exec output on read. Rejected:
  masking at ingest, which must hold back live output and does not cover bytes
  already stored. Raw bytes then remain in the exec store until retention.
- **(9307) [technical, auto-confirmed]** Report masked live tokens under the rule
  name `live_token` in audit redaction metadata. Checked at tag `v0.56.2`:
  - `internal/wsaudit/envelope.go:304-322` requires a nonempty rule name and
    validates against no fixed set.
  - Go readers use only the number of redactions (`internal/wscompact/flatten.go`,
    `internal/wsagent/compaction_evidence.go`, `session_migration_snapshot.go`).
  - `auRedChipHtml` (`internal/wsdashboard/assets/dashboard-audit-window.js:128`)
    escapes and shows any name. It draws the chip only where the stored text has
    `***` at the offset, so audit masks must stay `wsredact.Mask`.
- **(9308) [technical, auto-confirmed]** `proxy.go` applies the marker and session
  key conditions only to a connection the daemon did not resolve from its own MCP
  bearer (`hello.Conversation == ""`). A worker's own hosted connection keeps
  today's rule.
  - Reason: a worker without a capability token still reaches the runner through
    its own connection, for example for `compact`
    (`internal/mcp/compaction.go:312`), which otherwise reports that compaction is
    unsupported.
  - Rejected: one rule for every connection, which would break such tools.
- **(9309) [technical, auto-confirmed]** Set `WS_MCP_WORKER=1` in a native harness
  environment only when the process is dedicated to one worker, over setting it
  for every worker. A shared Codex, agy or Pi host serves leads and workers in one
  process. `codexShardEnv` drops `WS_MCP_*`
  (`internal/wsagent/codex_shard.go:75-78`), while the agy and Pi shard keys hash
  the environment, so a marker there would split hosts.
- **(9310) [technical, auto-confirmed]** Where bytes next to a read are gone (ring
  eviction, a stored tail, output still being written), compare the hex run at
  that edge with live-token suffixes or prefixes, and mask a match of 16
  characters or more. Rejected: leaving the fragment, because 63 of 64 characters
  are as good as the whole token.
- **(9311) [technical, auto-confirmed]** Exec search matches raw bytes and masks
  only the lines it returns. Rejected: matching masked text, which would change
  the streaming matcher to hide a probe that is outside the threat boundary.

- **(8508) [technical, lead-approved, 2026-12-26]** Mask the final summary
  prompt in `summaryFold.attempt` after checking its byte budget. The prompt
  goes to an external model. All three constructors supply the lookup, so
  the same check covers every window, retry and repair. When a preview
  cuts a value, mask the retained digits at the cut with same-length stars.
  The source records and window budgets stay unchanged.
  - Rejected: masking each prompt field separately. This duplicates work and
    can miss a new input or a repair suffix.

## Constraints

- **Phase 1 is one landing.** Scrubbing (A) without the CLI gate (B) turns a
  token leak into a lead-authority grant.
- **`s.env` stays intact.** `workerForward`
  (`internal/mcp/worker_forward.go:45-59`) reads the token from it. The callers of
  `CallerBackend`, `CallerRootLeadHarness` and `CallerTierBundles` do too
  (`internal/mcp/agent_tools.go:198`, `tier_lead_context.go:23`, `:101`), and so
  does the caller-kind check in `server_web_research.go:132`.
- **The allowlist survives a re-mint.** `restoreToken` binds the fresh token to the
  recorded `rec.MCPEnv[EnvAllowedTools]`, which
  `261226-bug-by-token-endpoint-allowlist-enforcement` enforces. That ticket's
  treatment of an old record without the field stays as it lands there.
- **The worker record keeps other secrets.** `mcp_token_secret`
  (`internal/wsagent/record.go:404`), the hosted MCP bearer, stays in the same 0600
  record in plaintext. A rejoined harness still sends it, so it cannot become
  RAM-only the same way. `(7742)=a` removes the live capability token from disk,
  not every credential.
- **The nonce is still a secret.** A downgrade to `v0.56.2` registers the
  persisted nonce as a live credential, so it stays in the 0600 record and out of
  logs.
- **Out of scope: `WS_MCP_SESSION_TOKEN` in native shells.** Claude
  (`internal/wsagent/claude.go:839`, `mcpSessionEnv`) and dedicated Codex
  (`internal/wsagent/codex.go:129`) put the hosted MCP bearer in the harness
  process environment, where native shells inherit it. A separate follow-up ticket
  tracks it, per `(7743)=a`. The lead is drafting it; it had no stem when this
  ticket was promoted.
- **Out of scope: native shells of shared harness hosts.** They carry no marker
  (9309), so a nested CLI there keeps today's lead handle.
- **Out of scope: general redaction gaps.** The live session view and mail display
  mask only session keys (`internal/wslive/text.go:143-156`). Phase 3 adds the
  live-token rule to the surfaces it lists and no other rule to any of them.
- **Redaction never takes `r.mu` per body**, and `wsredact` keeps no mutable
  package state (documented at `internal/wsredact/redact.go:150-151`).
- **Scenario Sheet row.** Allocate it in `release-compatibility.md` at
  integration, not at drafting; new tickets take row 110 or later.
- **Tests use synthetic tokens only.** Never read a live session transcript or
  record to build a fixture.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- ce21c5bd54 (2026-11-13, commit): "a worker that now reaches the daemon through the launcher must not receive its lead runner handle" — bearing: supports
- 184452a152 (2026-11-13, commit): "Persist optional recovery fields and preserve unknown top-level agent JSON members with schema_version 1" — bearing: constrains
- a66f3eb828 (2026-11-29, commit): "A bare 64-hex session token matches no wsredact shape rule, so only exact-value masking via pirpcMapper.sessionToken hides it." — bearing: supports
- 261130-feat-ws-agent-spawn-inline-playbook / 677c3d6b2c (2026-12-01, commit): "Carry the allowlist in the existing in-memory token binding and recover it from the holder's recorded MCP environment." — bearing: supports
- f60c680a9d (2026-12-15, commit): "Full-body redaction and clipping before redaction were rejected for cost and partial-secret exposure respectively." — bearing: constrains
- 261224-feat-ws-curl-domain-auth-store-and-secret-modal / 2847f1bceb (2026-12-26, commit): "Straddling occurrences are dropped (not merged) to preserve TestCredentialsSentinelsStayAtomic semantics" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/mcp, internal/execjob, internal/wsagent, internal/wsredact, internal/wsauditstore, internal/wscompact, internal/wsdashboard, cmd/ws-mcp, scripts/dev_lib/launch.py |
| scope.surface | cross-module | exec environment contract, lead-handle grant in cmd/ws-mcp, redaction callback shared by five packages |
| scope.new_public_symbol | yes | exported sentinel constant (9303), WS_MCP_WORKER name, live-token lookup type |
| scope.new_type_contract | yes | injected lookup used by wsredact and store options; no on-disk shape change |
| scope.test_surface | existing | hosted_cli_token_test.go, hosted_session_test.go, worker_rejoin_test.go, redact_test.go, prepare_test.go, execjob ring and HUD tests |
| complexity.reuse_points | confirmed | workerHolderMatches and capabilityHash, wsredact piece list and MapOffset, DropHarnessSessionEnv, OverlayEnv |
| complexity.side_effect_risk | high | every tool subprocess environment and the lead-handle grant change; a wrong worker test removes a lead's nested CLI |
| risk.correctness | high | rejoin must hand the fresh token to four harness backends; masks must survive split reads with stable offsets |
| risk.fit | moderate | new callback seams in packages that do not import wsagent |
| risk.test | high | mixed-version fixtures, a consumer matrix and boundary cases; several tests read the record field as the live token |
| risk.security_or_contract | high | bearer credential handling and a role grant |

## Phases

### Phase 1: Scrub exec environments and close the nested CLI lead grant (A+B)

**The trap.** `cmd/ws-mcp/hosted_cli.go:124` and `cmd/ws-mcp/proxy.go:887` grant
`opts.Agents`, the lead runner handle, when the hello has no token. The proxy
also checks `forwardingBound`; the CLI does not. A marker variable alone is not
enough either: a `v0.56.2` daemon does not know it and widens on the empty token.
So both the sentinel and the marker are required.

**Exec environment of a worker:**

| Variable | Value | Purpose |
|---|---|---|
| `WS_MCP_PI_TOKEN` | fixed non-secret sentinel | nonempty, so a `v0.56.2` daemon does not grant the lead handle |
| `WS_MCP_PI_ENDPOINT` | empty | drops the callback address |
| `WS_MCP_WORKER` | `1` | explicit worker marker for the new daemon |

Blanking the endpoint does not stop forwarding by itself: `workerForward`
rediscovers the daemon from its state directory when a token is present, so
`workerForwards()` reports true for the sentinel. The token route would refuse
the sentinel because it was never issued, but with a generic invalid-token error.

**Required behavior:**

- Every consumer in the Background table receives the scrubbed environment, per
  (9300)-(9302).
- Read-only exec adds all three variables after its allowlist when the source
  environment identifies a worker.
- The launcher scrub changes only these three variables. In particular, a per-job
  `GOTMPDIR` still reaches the job, as
  `261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub` requires.
- Dedicated worker launches of Claude, Codex, agy and Pi set `WS_MCP_WORKER=1` in
  the native harness environment (9309). It never enters a shared host's
  environment or shard key.
- `hosted_cli.go` withholds the lead handle when any of these is present: a
  nonempty token, `WS_MCP_WORKER`, or `WS_MCP_AGENT_SESSION_KEY`. `proxy.go` does
  the same for connections covered by (9308).
- Nested calls that need the runner through the token route (`agent.*`, `pi.*`,
  `compact`) from a worker exec job fail before any network call or write, with a
  message directing the worker to its own MCP tools.
- Nested CLI commands that need no runner (`git`, `tickets`, `version`) keep
  working. `worktree.*` occupancy also keeps working, because `WorktreeChildren`
  is granted separately from `opts.Agents`.

**Keep the marker from reaching a lead.** A daemon can be started from a worker's
shell and inherit its environment.

- Add `WS_MCP_WORKER` to `DropHarnessSessionEnv`
  (`internal/mcp/process_env.go:691-695`), to the worker variables stripped in
  `hostedRenderServer` (`internal/mcp/hosted_render.go:82`), and to the strip list
  in `scripts/dev_lib/launch.py:187-201`.
- Blank `WS_MCP_WORKER` and `WS_MCP_AGENT_SESSION_KEY` in the lead MCP environment
  (`internal/wsagent/runner_lead_start.go:207-220`). It blanks the token today but
  not the session key, which now also decides the grant.
- `wsharnessenv.Drop` already removes the `WS_MCP_` prefix, so set the marker after
  that filter.

**Verification:**

- A table test asserts that no consumer receives a seeded token, covering the
  method-value git runners, tracker host, hooks, hold mode, external sync, probe,
  both legacy launch paths, code index, and an `env` argument that blanks the
  sentinel.
- Lead and composer environments are unchanged, and a lead's nested CLI still gets
  the lead handle.
- Grant matrix for `hosted_cli.go` and `proxy.go`: token, sentinel, marker only,
  session key only, none. For the proxy, repeat it with a daemon-resolved
  conversation, where a tokenless worker keeps `compact`.
- Skew test: the `v0.56.2` grant condition, ported as a fixture, sees both the
  normal and the read-only scrubbed environment as a worker.
- Launch-environment tests per backend: a dedicated worker carries the marker; a
  lead does not; a shared host's environment and shard key are the same as before.
- `TestHostedCLIWorkerTokenRouting` (`cmd/ws-mcp/hosted_cli_token_test.go`) drives
  the CLI with a real token and expects `agent.spawn` and `agent.list` to work.
  A real token is still honored, because only scrubbed exec environments are
  blocked. Keep it, and add a case with the scrubbed environment that expects the
  refusal.
- `internal/mcp/hosted_session_test.go:613` and `:626` list the dropped variables;
  add the marker.
- Regression: worker forwarding, and `worktree.release` through the worker's own
  MCP connection, still use the live token.

### Result (aaa4c976fe) - 2026-12-26

Workers now pass a fixed non-secret sentinel, blank endpoint and worker
marker to tool subprocesses. Both exec launchers restore that identity after
overlays, including read-only execution. The nested CLI and proxy withhold
the lead runner while preserving ordinary commands, worktree occupancy and
authenticated forwarding. Dedicated harness launches set the marker after
filtering. Shared hosts, leads and one-shot probes keep their existing roles.
These changes land together under (7743), T0.

The pinned develop merge included the worker launch test in `scripts/test_dev.py`.
Python discovery ran 113 tests with two Windows-only skips. On Linux the integrated
run passed 68 focused tests including static guards, four harness environment
tests, two wsdev GOTMPDIR tests and 24 targeted race tests, all without skips.
The execjob and wslockremote short suites passed 756 top-level tests with
eight platform, tool or shell skips. The Darwin confinement rerun passed both
top-level tests with five tool or shell skips. Go emitted zero warnings.
SSH emitted one key-exchange warning on the integrated run. The lead requested
one combined review after Phase 3.

### Phase 2: Stop persisting the live capability token (D)

**Current state.** The token is stored in `capability_secret`
(`internal/wsagent/record.go:361`) and again in `mcp_env["WS_MCP_PI_TOKEN"]`
(`record.go:406`). `writeRecord` saves both at mode 0600
(`internal/wsagent/record_codec.go`).

**Design, per `(7742)=a`:**

- When a process start issues a token, also draw a random association nonce
  separate from it. Store the nonce in both legacy fields, and put its hash in the
  holder metadata (`runner_process.go:627`). The `v0.56.2` ownership check then
  matches unchanged. A start that issues no token leaves both fields empty, as
  today.
- Draw the nonce before registering the token. If either draw fails, the start
  issues no token. A live token with an empty `capability_secret` would lose
  forwarding on rejoin without being marked stale, because `restoreToken` returns
  early on an empty value.
- Keep the live token only in RAM: `Runner.tokens`, `tokenOf`, and the hello
  environment given to `attachMCP`. `recordHolder` stores `spec.WSMCP.Env`
  (`runner_process.go:766`), the same map given to `attachMCP`, so persist a clone
  rather than editing the shared map.
- On rejoin, `restoreToken` (`children.go:140`, called at
  `runner_reattach.go:330`) mints a fresh token instead of registering the stored
  value, and binds it to the recorded allowlist (see Constraints). It runs before
  `restoreWorkerMCP`, which builds the cloned environment of (9304) at
  `worker_rejoin.go:50`. The new daemon never accepts the nonce as a credential.
- All four worker backends attach ws tools over the daemon's HTTP route
  (`WorkerHTTPMCP`), also in `v0.56.2`. The token they forward with is the
  daemon-side hello snapshot, so a re-mint needs no change in the held process.
- If no random source answers, register no token and take the existing stale-route
  path (`mcpStale`). Never fall back to the nonce.
- Every place that clears `Capability` today keeps clearing the nonce.
- Old plaintext records remain readable: their stored value serves as the
  association value only. This keeps the change out of T4.

**Residual to document.** After a downgrade, `v0.56.2` registers whatever
`capability_secret` holds as a live token. The nonce then becomes a working
credential on that daemon. This is what keeps workers running across a downgrade.
Record it in this ticket's Scenario Sheet row in `release-compatibility.md`, when
the row is allocated.

**Verification:**

- After start, park, rejoin, and failed start, the serialized record contains no
  live token in any field.
- After rejoin, forwarding works for Claude, Codex, agy and Pi with the fresh
  token, while the nonce and the pre-restart token are both refused.
- The fresh token keeps the recorded allowlist: an op outside it is refused after
  a rejoin.
- Skew test, `v0.56.2` reading a new record: the ported ownership check matches,
  and forwarding works.
- Skew test, new code reading a `v0.56.2` plaintext record: the worker rejoins, and
  the old plaintext is refused as a credential.
- A failed mint on rejoin leaves the worker without forwarding and marks its route
  stale.
- A failed nonce draw at process start registers no token and leaves both fields
  empty.
- Tests that read `rec.Capability` as the live token move to the runner's binding:
  `internal/wsagent/agy_worker_recycle_test.go`, `pirpc_shard_test.go`, and
  `cmd/ws-mcp/agy_worker_recycle_live_test.go` with its discovery test.
- Targeted `-race` runs on the touched rejoin tests.

### Result (586af47a38) - 2026-12-26

A start now draws an independent association nonce before publishing the
capability. The record holds that nonce in both legacy fields and the holder
keeps its hash. After ownership checks, rejoin creates a fresh token and clones
the saved MCP environment for the current endpoint and token. A failed mint
marks the route stale. The saved allowlist still applies. A missing allowlist
retains its unrestricted legacy behavior.

Tests covered serialized records, start and rejoin draw failures, park and
failed starts, repeated rejoin for all four backends and skew in both
directions. The new daemon refuses the old token and the nonce. Downgrading
to v0.56.2 makes the saved association a working credential on that daemon,
so it still needs the record's 0600 protection. This is T0 under (7742).

The integrated Linux run passed 72 targeted race tests, three timing-tagged
offline recycle tests and nine forwarding and static checks. No tests skipped
and Go emitted zero warnings. SSH emitted one key-exchange warning. Live AGY
was excluded. The offline fake exercised the same recycle scenario.

### Phase 3: Redact live token values exactly (C)

**Gap.** The `secret_assignment` rule (`internal/wsredact/redact.go:94`, keyed by
`secretKey` at `:60`) masks `NAME=value`. A bare 64-hex token passes. A pattern
rule for all 64-hex text is not acceptable, because it would mask every SHA-256.
`wsredact.Credentials` masks known values but reports no offsets, and audit needs
the offsets from `Redact` to map `SeenBounds`.

**Design:**

- The runner publishes an immutable snapshot of live values on every issue,
  restore and revoke: `Runner.tokens`, `Runner.mcpTokens`, and the persisted MCP
  tokens waiting in `r.mcpPending` during startup. Readers load it without taking
  `r.mu`.
- Keep a revoked token in the snapshot for 10 minutes, at most 1,024 of them with
  the oldest dropped first, so output that arrives after revocation is still
  masked. Later reads of old output may show a revoked token, which no longer
  authenticates.
- Inject the lookup as a callback. None of the packages below except `wsagent`
  can reach the runner, so each takes it through its existing options or host
  interface (`wsauditstore.Options`, `execjob.HostedOptions`, the dashboard's
  `AgentHost`). `wsredact` gets no package-level setter. Without a lookup, every
  surface behaves as today. That fails open with no visible sign, so the wiring
  itself is tested (see Verification).
- In `Redact`, the live rule runs first and reports `live_token`. A later rule that
  swallows the mask, such as `secret_assignment`, is named instead, as for any
  other rule. The mask is `wsredact.Mask`, whose length `MapOffset` assumes.

**Surfaces:**

| Surface | Site | Redaction today |
|---|---|---|
| Audit bodies | `internal/wsauditstore/prepare.go:74` | `Redact` |
| Ephemeral call log | `internal/wsagent/ephemeral_log.go:521` | `Redact` |
| `ws/do` call preview | `internal/mcp/do_tool.go:658-664` | `Credentials` |
| Compaction checkpoints | `internal/wscompact/checkpoint.go:101` (`Scrub`) | literal secrets and `Secrets` |
| Transcript reads and search | `internal/wsdashboard/transcript_host.go:260-265` | `Scrub` |
| Mailbox send, single and fan-out | `internal/mcp/mailbox_tools.go:31` (`handleMailboxSend`) | none |
| Dashboard memos | `AddGlobalMemo`, `EditGlobalMemo` (`internal/wsdashboard/memos.go:424`, `:496`) | none |
| Exec output: replies, `exec.tail`, reads, search, notices, dashboard job view | `internal/execjob/hosted_ops.go:317-367`, `hosted_ring_runs.go:156-250`, `hosted_ring_search.go:276`, `:492`, `hosted_notice.go:117-150`, `hosted_hud.go:252-266`, `:436-455` | none |
| Legacy exec output | `internal/execjob/execjob.go:488-520`, `hosted_legacy.go:169`, `:185`, `:215` | none |

Surfaces with no redaction today gain only the live-token rule. Mail and memos are
masked once at entry, so the stored text is masked too.

**Exec output rules.**

- Mask in the shared read layer of `execjob`, so every caller inherits it,
  including the recovery notice (`RecoverModelJob`) and composer output.
- Use a mask of the same length as the token, so the byte offsets returned by
  `exec.tail` stay valid.
- A token can straddle a chunk or read boundary. Extend the window by 63 bytes on
  each side, mask, then cut and cap. Masking after the cap would leave a partial
  value that no longer matches. Where those bytes are gone, apply (9310).
- Mask the command text as well as the output. `displayCommand`
  (`internal/execjob/hosted_notice.go:176`) feeds the notices, the dashboard job
  summary (`hosted_hud.go:90`) and the lock metadata (`hosted_lock.go:288`,
  `hosted_lock_outcome.go:106`), so mask there. The exec reply and `exec.list`
  print the command separately (`internal/mcp/server_exec_hosted.go:742-746`,
  `:817-824`) and need their own mask. `exec.list` cuts the command to 80
  characters, so mask before the cut.

**Verification:**

- Each surface masks a bare synthetic token, and leaves an unrelated 64-hex
  digest unchanged.
- A wiring test on the production daemon construction proves that each listed
  surface received the lookup.
- A token typed into an exec command is masked in the reply, `exec.list`, the
  notices, the dashboard job summary and the lock metadata. In `exec.list`, repeat
  with the token straddling the 80-character cut.
- `SeenBounds` maps correctly when the bound falls before, inside and after a
  masked token.
- A record with a `live_token` redaction passes the `v0.56.2` envelope checks,
  ported as a fixture.
- Exec: a token split at every boundary position from 1 to 63 is masked in tail,
  forward reads, search and notices, with offsets and lengths unchanged. Repeat at
  an evicted ring start, a stored tail and a growing output end: fragments of 16
  characters or more are masked.
- A token revoked just before late output is still masked, and the retained set
  stays within its time and count bounds.
- A persisted MCP bearer that has not been restored yet is masked during startup.
- Benchmark `Redact` on a large ordinary body and on a hex-heavy body, with an
  empty snapshot and with many live tokens, and an `exec.tail` read. Report before
  and after per `performance.md`.

### Result (267deffe44) - 2026-12-27

The runner publishes immutable snapshots of live values, including MCP
bearers waiting for startup recovery. It masks up to 1,024 recently revoked
values for ten minutes. Audit preserves SeenBounds. Exec reads mask across
a 63-byte margin and preserve offsets. At missing edges they mask fragments
of at least 16 digits. Production wiring tests cover the listed surfaces.
All three summary constructors supply the lookup. Every attempt checks
the raw byte budget before masking, including retries and split folds (8508).
Preview cuts conceal retained digits.

The shared ws/do sanitizer masks errors, previews, traces and spill diagnostics.
Explicit JavaScript return values and their spill files stay exact (9557).
Exec output stays masked, including a ws/curl answer passed through exec.
The existing ws/curl path also masks echoed injected credentials in headers
and body and refuses a saved stream on a match (http_auth.go:472-488,
curl_host.go:172-174 and 226-228, curl_response.go:45-60, 103-140 and 321-323).
Lock reason, cwd, sync and fetch paths, previous lock history and the
exec.tail pattern echo remain outside this change. T0 scenario 113 records
the v0.56.2 downgrade exposure.

Five alternating Linux runs compared e7ff68fdfb with 77b0632364. The table
shows median ns/op and the ratio to the base.

| Case | Base | Empty snapshot | 1,024 values |
|---|---:|---:|---:|
| Redact ordinary | 420230 | 489298 (1.16x) | 497510 (1.18x) |
| Redact hex | 435078 | 486591 (1.12x) | 954231 (2.19x) |
| Tail 32 MiB | 39554 | 38832 (0.98x) | 44031 (1.11x) |

Before integration, build and vet passed. Seven short suites passed 1,435
tests. Other targeted checks passed 309, with 178 more under the race
detector. Ten skips covered platform, tool, live and opt-in checks. The
harness-name guard flagged the existing literal in plan_usage_burn.go:154.
Upstream fix 4a07bbe6a5 arrived with d4169fc8cf. The benchmark and Linux
verification each emitted one SSH key-exchange warning and no Go warnings.

The final Mac run at 267deffe44 passed vet on 12 packages and all 489
tests, including wsredact, wsdo, MCP TestDo, token tests and the harness
and static guards. No skips or warnings. A relative fixture path keeps the
omission marker inside the 200-character live preview on long temp paths.
The interleaved search test now requires a match at all 63 split positions.

Four independent large reviewers cleared e7ff68fdfb..60bfab46d3.
Correctness, fit and test reviewers cleared the integration through
267deffe44. Two optional follow-ups remain. Reuse mcp.EnvFromMap in place
of the test helper envList and combine a raw over-budget prompt with a live
lookup in the fold test.
