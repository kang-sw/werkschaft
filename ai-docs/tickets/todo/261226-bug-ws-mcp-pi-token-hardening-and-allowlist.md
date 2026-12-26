---
title: "워커 능력 토큰(WS_MCP_PI_TOKEN) exec 스크러빙·정확값 마스킹 및 영속화 강화"
related:
  261226-bug-by-token-endpoint-allowlist-enforcement: "split-out sibling (former item E1); enforces the worker allowlist in serveToken and ships independently of this ticket"
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: "Phase 2 touches the same rejoin files (worker_rejoin.go, runner_reattach.go, mcp_session.go, runner_process.go); coordinate landing order"
---

# Harden the worker capability token (WS_MCP_PI_TOKEN): exec scrubbing, persistence, exact-value redaction

## Background

A spawned worker that may delegate holds a capability token: 32 random bytes as
64 hex characters, drawn by `issueToken`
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

| Consumer | Site |
|---|---|
| `exec.run`, `exec.locked` with `exe` | `internal/mcp/server_exec_hosted.go:299` |
| `exec.shell`, `exec.locked` with `cmd` | `internal/mcp/server_exec_hosted.go:317` |
| Legacy non-hosted `exec.spawn` / `exec.shell` | `internal/mcp/server_exec_hosted.go:399` -> `internal/execjob/execjob.go:245` |
| Legacy launch run as a hosted job | `internal/mcp/server_exec_hosted.go:481` |
| Remote `exec.locked`: the local controller and its ssh/rsync/sftp children | `internal/mcp/server_exec_locked.go:333`; `internal/wslockremote/sync_direct.go:166`, `sync_sftp.go:320` |
| External sync command | `internal/wslockremote/syncdriver.go:276-285` |
| `mode: hold` local payload | `cmd/ws-mcp/lock_remote_hold.go:146-172` |
| Remote probe | `internal/mcp/server_exec_probe.go:137` |
| Git runners (method values) | `internal/mcp/process_env.go:559`, `:568`; `internal/mcp/ticket_index.go:50` |
| Tracker host, including `ssh-keygen` (method value) | `internal/mcp/tracker_host.go:38-39` |
| Worktree hooks | `internal/mcp/worktree_hooks.go:99-121`, fed by `worktree_provisioning.go:897`, `worktree_remove.go:148`, `worktree_release_notice.go:269` |

Two paths behave differently:

- **The dashboard composer bypasses `Server.environ()`.** `composerEnviron`
  (`internal/wsagent/composer_exec.go:93-111`) copies the session's hello
  environment, and `cmd/ws-mcp/composer_exec.go:83` launches with it. Only a
  second choke point in `internal/execjob/hosted_launch.go:512-520` covers it.
- **Read-only exec already drops the token.** `readOnlyEnvironment`
  (`internal/execjob/readonly_policy.go:732`) keeps an allowlist of names. It
  therefore drops any worker marker too.

## Open Decision Queue

Last ID: (9307)

Reserved band `(9300)`-`(9315)`. `(7742)` and `(7743)` are whiteboard policy items
and keep their board IDs.

- `(7742) [open] [policy]` On-disk persistence of worker capability token.
  - Option a [Recommended]: random non-secret association nonce persisted in both legacy fields + live capability token RAM-only minted on rejoin, T0.
  - Option b: keep existing 0600 plaintext worker record, T0.
  - Note: hashing `capability_secret` alone is rejected as ineffective & T3.
- `(7743) [open] [policy]` Blocking nested ws-mcp CLI `agent.*` forwarding inside worker exec jobs (T0 role-permission tightening vs `hosted_cli_token_test.go`) and splitting native-shell `WS_MCP_SESSION_TOKEN` exposure (Claude/dedicated Codex) into a separate follow-up ticket.
  - Option a [Recommended]: block nested CLI `agent.*` as T0 + separate `WS_MCP_SESSION_TOKEN` follow-up ticket.
  - Option b: block nested CLI only, defer `WS_MCP_SESSION_TOKEN`.
  - Option c: preserve nested CLI `agent.*` compatibility via redesign.
- `(9300) [open] [technical]` Scrub inside `Server.environ()`/`Environ()` and repeat at the `hosted_launch.go` choke point, over patching each exec call site - per-site edits miss the method values and any later consumer. `s.env` and `getenv` stay raw.
- `(9301) [open] [technical]` Apply the scrub only when the source environment identifies a worker (nonempty token, `WS_MCP_WORKER`, or `WS_MCP_AGENT_SESSION_KEY`), over applying it always - a lead's exec jobs must keep their nested lead CLI.
- `(9302) [open] [technical]` Run the choke-point scrub after `OverlayEnv`, over scrubbing the base only - a tool call's `env` argument could otherwise blank the sentinel by accident.
- `(9303) [open] [technical]` Fix the sentinel as one exported constant that is not 64 hex characters, over a per-launch random value - it must be recognizable, never match a live token, and never be masked as one.
- `(9304) [open] [technical]` On rejoin, put the fresh token and current endpoint into a cloned RAM copy of `mcp_env` before `attachMCP`, over relying on per-call binding credentials - only agy sets `RetainIdleShardMCP`; other harnesses read the hello snapshot. Applies under `(7742)=a`.
- `(9305) [open] [technical]` Match live tokens by scanning 64-hex runs and looking each up in an immutable set, over searching the body once per token - cost stays linear in the body however many workers are live.
- `(9306) [open] [technical]` Mask exec output on read (extend the window by 63 bytes each side, mask, then cut and cap), over masking at ingest - ingest must hold back live output, and a read-side mask covers bytes already stored. Raw bytes then remain in the exec store until retention.
- `(9307) [open] [announced]` Report masked live tokens under a new rule name `live_token` in audit redaction metadata - confirm at implementation that a `v0.56.2` reader accepts an unknown rule name.

## Constraints

- **Phase 1 is one landing.** Scrubbing (A) without the CLI gate (B) turns a
  token leak into a lead-authority grant.
- **`s.env` stays intact.** `workerForward`
  (`internal/mcp/worker_forward.go:45-59`) reads the token from it. The callers of
  `CallerBackend`, `CallerRootLeadHarness` and `CallerTierBundles` do too
  (`internal/mcp/agent_tools.go:198`, `tier_lead_context.go:23`, `:101`).
- **Redaction never takes `r.mu` per body**, and `wsredact` keeps no mutable
  package state (its documented contract).
- **Compatibility, graded against `v0.56.2`.** Phase 1 is assessed T0: a role
  refusal before any write, with no schema change. Phase 2 is T0 under either
  `(7742)` option. Phase 3 is assessed T0, subject to `(9307)`. Record the final
  tier in `## Decisions` once the policy items settle.
- **Scenario Sheet row.** Allocate it in `release-compatibility.md` at
  integration, not at drafting; new tickets take row 110 or later.
- **Tests use synthetic tokens only.** Never read a live session transcript or
  record to build a fixture.

| paths | manual |
|---|---|
| `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |

## Out of Scope

- **Native harness shells carrying `WS_MCP_SESSION_TOKEN`.** Claude
  (`internal/wsagent/claude.go:839`, `mcpSessionEnv`) and dedicated Codex
  (`internal/wsagent/codex.go:129`) put the hosted MCP bearer in the harness
  process environment, where native shells inherit it. Tracked through `(7743)`
  for a dedicated follow-up ticket.
- **The persisted MCP bearer.** `mcp_token_secret`
  (`internal/wsagent/record.go:404`) is a second plaintext credential in the same
  0600 record. A rejoined harness still sends it, so it cannot become RAM-only
  the same way. `(7742)=a` removes the capability token from disk, not every
  credential.
- **Token-route allowlist enforcement.** Owned by the sibling ticket.

## Phases

### Phase 1: Scrub exec environments and close the nested CLI lead grant (A+B)

The nested CLI block depends on `(7743)`; option c would redesign this phase.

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
rediscovers the daemon from its state directory when a token is present. The
sentinel is refused because it was never issued.

**Required behavior:**

- Every consumer in the Background table, plus the composer path, receives the
  scrubbed environment. Read-only exec adds `WS_MCP_WORKER=1` after its allowlist.
- Set `WS_MCP_WORKER=1` in worker native harness environments as well. This closes
  the existing gap where a native shell has no token and its nested CLI gets the
  lead handle.
- Both grant sites withhold the lead handle when any of these is present: a
  nonempty token, `WS_MCP_WORKER`, or `WS_MCP_AGENT_SESSION_KEY`.
- Nested `agent.*` calls from a worker exec job fail before any write, with a
  message directing the worker to its own MCP tools.
- Nested CLI commands that need no runner (`git`, `tickets`, `version`) keep
  working.

**Keep the marker from reaching a lead.** A daemon can be started from a worker's
shell and inherit its environment. Add `WS_MCP_WORKER` to `DropHarnessSessionEnv`
(`internal/mcp/process_env.go:691-695`) and to the worker variables stripped in
`hostedRenderServer` (`internal/mcp/hosted_render.go:82`). `wsharnessenv.Drop`
already removes the `WS_MCP_` prefix, so set the marker after that filter.

**Verification:**

- A table test asserts that no consumer receives a seeded token, covering the
  method-value git runners, tracker host, hooks, hold mode, external sync, probe,
  legacy launch, and composer.
- Lead exec environments are unchanged, and a lead's nested CLI still gets the
  lead handle.
- Grant matrix for `hosted_cli.go` and `proxy.go`: token, sentinel, marker only,
  session key only, none.
- Skew test: the `v0.56.2` grant condition, ported as a fixture, sees the scrubbed
  environment as a worker.
- `TestHostedCLIWorkerTokenRouting` (`cmd/ws-mcp/hosted_cli_token_test.go`) drives
  the CLI with a real token and expects `agent.spawn` and `agent.list` to work.
  Update it only as `(7743)` settles.
- Regression: worker forwarding, and `worktree.release` through the worker's own
  MCP connection, still use the live token.

### Phase 2: Stop persisting the live capability token (D)

Gated on `(7742)`. Under option b this phase is dropped. The text below applies
to option a.

**Current state.** The token is stored in `capability_secret`
(`internal/wsagent/record.go:361`) and again in `mcp_env["WS_MCP_PI_TOKEN"]`
(`record.go:406`). `writeRecord` saves both at mode 0600
(`internal/wsagent/record_codec.go`).

**Rejected: hashing `capability_secret` only.** `mcp_env` still holds the
plaintext, so nothing is gained. It also breaks `workerHolderMatches`
(`internal/wsagent/worker_rejoin.go:11-17`) on `v0.56.2`, which hashes the stored
value and compares it with the holder's metadata. That is T3.

**Design under option a:**

- At process start, draw a random association nonce separate from the live token.
  Store the nonce in both legacy fields, and put its hash in the holder metadata
  (`runner_process.go:627`). The `v0.56.2` ownership check then matches unchanged.
- Keep the live token only in `Runner.tokens`. `recordHolder` stores
  `spec.WSMCP.Env` (`runner_process.go:766`), the same map given to `attachMCP`,
  so persist a clone rather than editing the shared map.
- On rejoin, `restoreToken` (`children.go:140`, called at
  `runner_reattach.go:330`) mints a fresh token instead of registering the stored
  value. The new daemon never accepts the nonce as a credential.
- Old plaintext records remain readable: their stored value serves as the
  association value only. This keeps the change out of T4.

**Residual to document.** After a downgrade, `v0.56.2` registers whatever
`capability_secret` holds as a live token. The nonce then becomes a working
credential on that daemon. This is what keeps workers running across a downgrade,
and it means the nonce must stay in the 0600 record and out of logs.

**Coordination.** Rebase over
`261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub` or agree on landing
order before editing the shared rejoin files.

**Verification:**

- After start, park, rejoin, and failed start, the serialized record contains no
  live token in any field.
- After rejoin, forwarding works for Claude, Codex, agy and Pi with the fresh
  token, while the nonce and the pre-restart token are both refused.
- Skew test, `v0.56.2` reading a new record: the ported ownership check matches,
  and forwarding works.
- Skew test, new code reading a `v0.56.2` plaintext record: the worker rejoins, and
  the old plaintext is refused as a credential.
- Targeted `-race` runs on the touched rejoin tests.

### Phase 3: Redact live token values exactly (C)

**Gap.** The `secret_assignment` rule (`internal/wsredact/redact.go:94`, keyed by
`secretKey` at `:60`) masks `NAME=value`. A bare 64-hex token passes. A pattern
rule for all 64-hex text is not acceptable, because it would mask every SHA-256.
`wsredact.Credentials` masks known values but reports no offsets, and audit needs
the offsets from `Redact` to map `SeenBounds`.

**Design:**

- The runner publishes an immutable snapshot of live values from `Runner.tokens`
  and `Runner.mcpTokens` on every issue and revoke. Readers load it without
  taking `r.mu`.
- Keep a revoked token in the snapshot for a short bounded period, so output that
  arrives after revocation is still masked. Bound it by time and count.
- Inject the lookup into `Redact` as a callback. Matches carry offsets like any
  other rule, so `MapOffset` stays correct.

**Surfaces:**

| Surface | Site |
|---|---|
| Audit bodies | `internal/wsauditstore/prepare.go:74` |
| Ephemeral call log | `internal/wsagent/ephemeral_log.go:521` |
| `ws/do` call preview | `internal/mcp/do_tool.go:658-664` |
| Compaction checkpoints | `internal/wscompact/checkpoint.go:101` (`Scrub`) |
| Transcript reads and search | `internal/wsdashboard/transcript_host.go:260-265` |
| Mailbox send | `internal/mcp/mailbox_tools.go:31` |
| Dashboard memos | `internal/wsdashboard/memos.go:343` |
| Exec output, `exec.tail`, search, completion notices | `internal/execjob/hosted_ops.go:317-345`, `hosted_ring_runs.go:156-206`, `hosted_ring_search.go`, `hosted_notice.go:134` |

**Exec output rules.** Use a mask of the same length as the token, so the byte
offsets returned by `exec.tail` stay valid. A token can straddle a chunk or read
boundary, so overlap by 63 bytes. Mask before capping; otherwise a cut token
leaves a partial value that no longer matches.

**Verification:**

- Each surface masks a bare synthetic token, and leaves an unrelated 64-hex
  digest unchanged.
- `SeenBounds` maps correctly when the bound falls before, inside and after a
  masked token.
- Exec: a token split at every boundary position from 1 to 63 is masked in tail,
  forward reads, search and notices, with offsets and lengths unchanged.
- A token revoked just before late output is still masked, and the retained set
  stays within its bound.
- Benchmark `Redact` on a large ordinary body with an empty snapshot and with many
  live tokens. Report before and after per `performance.md`.
