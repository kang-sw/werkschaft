---
summary: Cross-version surface changes (MCP, hello, stores, events, manifests) - T0–T4, scenarios
---

# Release Compatibility

Several ws versions run on one machine at once: Claude and Codex each
install their own plugin copy and update on their own schedule. Decide a
change's compatibility tier during discussion and record it in the ticket's
`## Decisions`; release confirms that decision against the implementation.

## How Versions Meet

- **One daemon per cache root.** Python launchers and holders connect to the
  dashboard daemon; starting or replacing it is the executable lifecycle
  exception. Full SemVer 2.0 precedence (`MAJOR.MINOR.PATCH` plus prerelease
  ordering; `+build` metadata ignored) determines version winner. Equal
  SemVer builds keep the healthy daemon when `ContentHash` matches or when the
  candidate lacks a strictly newer positive `BuildTime`, replacing only on a
  differing `ContentHash` with a strictly newer positive `BuildTime`, a LAN
  mode change, or an explicit `daemon-start --replace` (`wsdashboard/version.go`,
  `CompareVersions`; `wsdashboard/ensure.go`, `keepRunning` and `Ensure`;
  `agents-plugin-tool/desktop/electron/daemon-connect.cjs`, `replacement`).
- **Daemon-owned playbooks, plugin-owned skills.** The daemon serves its
  embedded wsflow package's playbooks, manifests and includes for every caller
  namespace, including legacy `ws` and unset values. Caller `WS_RSRC_ROOT` no longer selects
  text. Harnesses still discover skills in their plugin directories, so old
  skill shims can call a newer daemon. `WS_RSRC_DEV_CHECKOUT` is an explicit
  daemon-process-only source override.
- **Connection guards are strict today.** The hello accepts only its exact
  protocol and, when supplied, the daemon's major.minor
  (`wsdashboard/proxy.go`). Since 0.50 a minor
  mismatch does not create a second server: when any starter (dev rebuild,
  upgraded plugin, Werkschaft) replaces the daemon with a newer minor,
  previous-minor sessions fail their calls until the updated plugin's session
  restarts. 0.48/0.49 launchers instead fell back to a direct server.
  0.50.0–0.50.5 launchers fail each call only after a 75 s wait; from 0.50.6
  the launcher fails at once with an "update this plugin and restart this
  session" error and logs it once (`agents-plugin-wsflow/bin/ws-mcp-launcher.py`,
  `DaemonNewerMinor`).
- **Reconnect is not compatibility negotiation.** The launcher replays
  initialization, not sent requests or tool discovery
  (`agents-plugin-wsflow/bin/ws-mcp-launcher.py`, `StdioProxy`).
- **Store behavior is per writer.** Some writers preserve unknown raw fields;
  others serialize a fixed struct and lose them. Some readers/writers refuse
  newer schemas. The scenario sheet audits examples; a schema field alone
  establishes neither preservation nor refusal.

Go source references in this manual are relative to `agents-plugin-tool/internal/`;
other paths are repository-relative. They describe this checkout, not an
uninspected historical binary.

## Tiers

Grade directionally: identify the old and new versions, which side writes what,
which side reads or rewrites it, and what remains when the new version reopens.
Cite source lines for each concrete verdict, including the recovery path.
The highest tier across the affected paths controls the release.

| Tier | Old/new behavior | Release |
|---|---|---|
| **T0 transparent** | The old binary ignores unknown additions and works normally; any write preserves the additions | Patch allowed |
| **T1 display-degraded** | The old binary shows unknown/default values and changes no data | Patch allowed |
| **T2 recoverable overwrite** | The old binary may overwrite new data; reopening with the new version restores it from retained raw or append-only data | Patch allowed |
| **T3 old-version boundary** | The old binary is blocked from running or connecting, or the affected read/write is refused (hello/protocol or schema boundary) | Minor + explicit owner approval |
| **T4 unreadable history** | The new binary cannot read old data | Never ship; migration must lower it to T3 or below |

A migration executed by the new binary is fine if it reads the old data and
makes it usable. Its effect on subsequent old readers/writers still determines
the tier. For T2, retained bytes and the new reader's actual reconstruction are
both evidence: an append-only store alone does not prove that a particular
new value survives intervening old writes.

### Tools and Protocol Mapping

- A new tool, optional argument, or defaulted field is T0 when legacy calls
  still work normally. New callers using new arguments against old servers
  need capability gating or a compatible fallback; optional in the new schema
  does not mean accepted by an old server.
- A rename keeping the old name with the same behavior is normally T0, not
  automatically T1. T1 applies only when the old side merely displays
  unknown/default values and changes no data.
- Tool-list refresh is T0 if transparent, or T1 if its only degradation meets
  that display-only criterion, **provided old calls remain compatible**.
  Reconnection cannot repair a removed call or argument. Removal without a
  working alias is T3 because old clients break; retain the alias through any
  patch and require the minor boundary and approval for its removal.
  Refusing a call for the caller's role authority (e.g. read-only), with tool, arguments, schema and stored data unchanged and the refusal raised before any write, is a permission policy, not a removal: T0.
- A hello/protocol bump that refuses old connections is T3. Store or tracker
  event changes take their tier from the actual reader/writer behavior, not
  from being called a protocol change.

The current dispatcher refuses unknown tools (`mcp/server_dispatch.go:711`),
and the argument precheck refuses missing required or undeclared top-level
arguments (`mcp/tool_arguments.go:84–172`). Thus discovery refresh or a migration
hint is not a behavior-preserving alias. These are wire-call refusals; they
perform no handler write, and reopening does not restore the old call.

### LLM 1-Turn Self-Recoverable MCP Tool Input Refusals

Approved under Owner decision `(6510)=a` (with Home Mac Main alignment).
This is a **narrow sub-rule**, NOT a new compatibility tier and NOT a silent
T3 bypass: the T0–T4 ladder and cross-minor plugin lockout (`0.50+` /
`0.56 -> 0.57`) remain unchanged, and every qualifying change still requires
an explicit source-backed row in `## Scenario Sheet` citing the guardrails
and tests.

A refusal may qualify for same-minor patch delivery only when all eight
mandatory guardrails hold:

1. **LLM-only caller boundary:** Applies exclusively to LLM-facing MCP tool
   call inputs; never applies to on-disk stores, `/mcp` hello, Desktop IPC,
   `worker_forward`, tracker events, config/rsrc manifests, or deterministic
   hooks/scripts (those remain under strict T0–T4 rules).
2. **Zero side effects pre-handler + corrective refusal output:** The refusal
   must fire before any state mutation or tool side effect
   (`agents-plugin-tool/internal/mcp/server_dispatch.go:364-398`,
   `agents-plugin-tool/internal/mcp/tool_arguments.go:84-172,209-227`),
   returning actionable corrective guidance.
3. **Same-minor reachability only:** Applies only within a patch line where
   older clients can still connect to the upgraded daemon (e.g., `0.56.x`
   after `v0.56.0` cut); does not relax cross-minor plugin lockout or
   cross-minor boundaries.
4. **Bidirectional semantics-preserving retry:** The corrective retry must
   preserve caller intent in both directions — never permit a change whose
   new-client retry against an older daemon silently falls back to the wrong
   target or semantics (e.g., passing a new argument rejected by an older
   daemon so the LLM strips it and silently operates on a different base).
5. **Bundled playbook and schema-doc sync in the same PR:** Update affected
   bundled playbooks, instructions, and tool schema docs in the same change
   so small models do not enter retry loops.
6. **No deterministic or programmatic MCP caller breakage:** Explicitly
   verify that no shipped deterministic or programmatic caller without an LLM
   retry loop (hooks, CLI shims, `ws-mcp` internal callers, `ws-ext-python`,
   or workflow scripts) invokes the tightened tool in the refused shape.
7. **Concrete replacement guidance, unit test, and `ws/do` propagation /
   schema gate:** Refusal text must print concrete actionable replacement
   values (e.g., exact `root` and `cwd` paths, not vague prose) pinned by a
   unit test. For `ws/do` scripts
   (`agents-plugin-tool/internal/mcp/do_tool.go:136-198,391-410`,
   `agents-plugin-tool/internal/wsdo/run.go:70-106`), verify the refused call
   has zero side effects, surfaces the refusal message verbatim, and catches
   literal violations in static preflight before line 1 executes; **any
   future schema-shape tightening** (adding required arguments, narrowing
   types/enums, or closing open objects) remains strictly gated until the
   companion `ws/do` schema-refusal and dynamic-preflight hardening lands
   (zero-schema-growth pre-dispatch input guards may qualify beforehand when
   they verify verbatim `ws/do` propagation and literal preflight).
8. **Never silently regress the common default path:** Reserve this sub-rule
   for narrow mismatched, ambiguous, or opt-in input shapes (e.g.,
   `cwd != root`); tightening a common default path (e.g., `cwd == root`)
   does not auto-qualify and still requires explicit Owner approval and
   migration assessment.

## Released Baseline

Owner decision `(65)=a`. Grade `T0–T3` against the **latest officially
released stable version** (`main` / latest stable release tag, currently
`v0.56.2`) as the "old binary". Develop snapshots between release tags are not
baselines.

- **Post-release surfaces are exempt from `T0–T3`.** A surface introduced on
  `develop` after the latest release tag (new MCP tool, argument or enum value,
  config key, cache file or schema) owes no `T0–T3` compatibility to earlier
  unreleased `develop` snapshots. It may be renamed, reshaped or removed until
  its first release tag ships.
- **Release locks the baseline.** When a tag ships on `main` (e.g. `v0.57.0`),
  every surface in that tag joins the official baseline and takes full
  `T0–T4` governance for later patches and minors, including cross-minor plugin
  lockout and the `@dev_only` rules in `## Dev-only MCP schemas`.
- **Dogfooding guardrail: `T4` stays forbidden on `develop`.** Home/Office
  canaries run `develop` (`-dev`) continuously, so the exemption never covers
  loss of user data.
  - *Durable user-data stores* (tickets, sessions, credentials, whiteboard,
    tracker/wiki, user config) must stay forward-readable across `develop`
    commits or migrate forward cleanly. Unreadable history or forward data loss
    is `T4` even for unreleased shapes.
  - *Regenerable caches* (e.g. `code-index.sqlite`, grammar caches) may bump
    their schema version and auto-rebuild or wipe cleanly on version mismatch
    instead of adding parallel versioned files (`*-v2.sqlite`). A rebuild must
    cost only recompute time and lose no durable data.
- **Scenario-sheet marking, `(66)=a`.** Mark a row *Unreleased as of
  `<latest tag>`* only when git history shows its introducing commits are not
  ancestors of that tag. Such rows keep their direction analysis against the
  released baseline (additive `T0` behavior against `v0.56.2` stays preserved)
  but do not bind later `develop` snapshots. On release, drop the mark; the row
  then governs. Never mark a row from memory or guesswork.

## Scenario Sheet

Rows marked *Unreleased as of `v0.56.2`* follow the marking rule in
`## Released Baseline`.

Each verdict is limited to the path described. “Reopen” means reopening with
the new version, not reconnecting the transport.

Rows shipped by `v0.56.2` are archived verbatim in
`ai-docs/.old/release-compatibility-history-pre-v0562.md`: 2, 8, 12, 14, 15, 16, 18, 19, 21, 22, 23, 24, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 54, 55, 57, 58, 59, 60, 61, 65, 67, 68, 69, 71, 72, 73, 74, 75, 76.
Row numbers are permanent; never renumber or reuse them. Next new row number: 120 (111-117 and 119 are allocated to pending work).

| # | Situation and direction | Reads/writes and reopen result | Grade and evidence |
|---|---|---|---|
| 1 | Plugin patch update; another session's old skill text calls the new daemon | Legacy names hit the new dispatcher; precheck or unknown-tool refusal writes nothing; reopen cannot restore a removed call | T0 if the old call still works; T3 for removal without a working alias. `mcp/server_dispatch.go`, `mcp/tool_arguments.go` |
| 3 | Another harness replaces the daemon mid-session | Launcher forwards to the successor; sent calls fail with unknown outcome, not replayed; reconnect proves no rollback | No standalone tier: grade each call/store path; removed calls T3. `ws-mcp-launcher.py:1473–1481,1642–1683`, row 1 |
| 4 | Old plugin connects across a minor/protocol boundary | Daemon refuses the hello before the session handler; no write; reopen is no remedy | T3. `wsdashboard/proxy.go:232–254` |
| 4a | Newer-minor starter replaces a previous-minor daemon | Ensure drains only older cores. Old launcher sends no hello, writes nothing; from 0.50.6 fails each call at once, logs once; reconnects if a same-minor daemon returns | T0 over the row 4 boundary; recovery: updated plugin + session restart. `wsdashboard/ensure.go:210–217`, `ws-mcp-launcher.py` (`DaemonNewerMinor`) |
| 5 | Equal SemVer or numeric core across release/prerelease/dev builds | Equal SemVer keeps the healthy daemon unless `ContentHash` differs with strictly newer `BuildTime`, `--replace`, or LAN change; no ping-pong; not a data writer | No grade from the label; grade the content. `wsdashboard/version.go` (`CompareVersions`), `ensure.go` (`keepRunning`) |
| 6 | Local source changes without a version change | Launcher fingerprints source stat metadata; drift is advisory; no store write | No standalone tier; grade the selected build. `ws-mcp-launcher.py` (`local_devenv_source_fingerprint`) |
| 7 | New tracker event reaches an older reader | Old reader flags the unknown type in a derived view, no rewrite; new reopen replays retained events (value restoration unverified until traced) | T1 display, not an automatic T2/T3 event rule. `wstracker/check.go:1471–1473`, `wstracker/replay.go:263–294`, `wsledger/store.go:725–763` |
| 9 | Newer memo schema meets the current writer | Reader projects known fields; save refuses before writing; file unchanged | T3 write boundary (reads work). `wsdashboard/memos.go:67–72`, `memos_test.go:44–58` |
| 10 | New `registration.json` field meets a struct-only older writer | Struct decode drops it; whole-file replace; no reopen recovery | Not T2, not patch-safe: preserve unknown fields or enforce T3. `wsdashboard/registry.go:75–140,280–316`, `wsstate/replace_file_unix.go:7–12` |
| 11 | New config-manifest field or newer whiteboard folder schema meets the current reader | Reader refuses before use; no rewrite; reopen keeps bytes but does not unblock old readers | T3 read boundary. `mcp/config_manifest.go:172–185`, `wswhiteboard/folders.go:231–246` |
| 13 | v0.51.0 `dashboard.companion_mode` and director `sidecar`/`lead-tool` replaced by `dashboard.companion_enabled`, `rules`/`agent` | Alias kept: writing either key writes both in one locked rewrite; old director values store as `rules`. Residual: 0.51.0 reset leaves the new key | T0 old calls/reader; T1 `agent` on 0.51.0; T3 without alias. `wsdashboard/companion_legacy.go`, `mcp/config_legacy.go`; test `mcp/dashboard_companion_compat_test.go` |
| 17 | One-time cutover to `metadata.sqlite`, then same-root downgrade and re-upgrade | Under `dashboard.lock`: stage `legacy_captures`, four fences (`permission.json`, hiring `Enabled=false`, `closed_at`/`!cutover-fenced` on `agent.json`, `tracker-hooks-v2.json`), atomic marker; no later legacy writes. Downgrade residuals: stale-`agent.json` prune, holder replay/orphan, `hire-proposals.json` replay, nested-CLI hiring toggle, open new support record, fenced-child fresh launch. Re-upgrade discards old-side edits | Patch-shipped, Owner `(2125)=a`/`(2137)=b`; no T2. `wsmeta/cutover.go`, `wsmeta/capture.go`, `mcp/meta_client.go`; pre-cutover `b118102ab` |
| 20 | `agent.tier_routing` in the per-clone project file (row 37) with project-only `bare`; cross-harness `agents.tier` write refused (`(1705)=a`) | Project member preferred, global fallback; round-trips in `structured_overrides`; old reader uses global. Global `bare` refused (old `DisallowUnknownFields`) | T0; the refusal is validation, not removal. `wsconfig/tier_routing.go` (`LoadTierRoutingScoped`); test `mcp/config_tier_routing_project_test.go` |
| 25 | `conv.sessions` optional `hosted`/`mailbox`; companion-work gets `conv.sessions` without `conv_history_access` | Old readers ignore members; old server: fall back to `mailbox.lookup_peers` | T0 (additive; role authority). `wsdashboard/conv_host.go`, `mcp/conv_tools.go`; test `mcp/conv_tools_test.go` |
| 36 | Built-in tier group added or packaged role regrouped (first: `triage`, `(2126)=a`) | Nothing rewritten; same-named stored bundles/nodes keep loading (`tierGroupsAfterBundles`, `healLegacyGroupParents`; else T4). Residual: Global pointer at an unstored new-group node makes pre-group binaries refuse tokens; no bytes lost | T1. Rule: register each `TierGroups` addition in `tierGroupsAfterBundles` and `legacyTierGroupParent` with bundle/cycle/hop tests. `wsconfig/tier_routing_compat.go`; test `wsconfig/tier_routing_groups_test.go` |
| 37 | Project config moves to per-clone `<CacheRoot>/proj/<rootID>/config.json` via one-time copy (`(2151)`–`(2153)`, `(2160)`–`(2165)`) | First anchored read copies once per clone (`legacy_copy`); legacy file untouched; old binary uses it only. Residuals: later legacy writes miss copied clones; R1–R6 stay daemon-wide | T0 forward (avoids T4); T1 backward; no T2. `wsconfig/project_scope.go`, `wsstate/clone_dir.go`; test `wsconfig/project_scope_test.go` |
| 53 | Core/PTY holder `live/` namespace: new generations under `<dashboard dir>/live/holders-go[/pty]`; old `holders-go[/pty]` drain-only (`(3794)=b`) | Wire/records unchanged; one census spans both; survivors adopted, retired after `finalInventory`. Old daemon cannot see `live/` | T0 forward; backward disclosed exception (Rule 1), not T2. `holderhub/events.go`, `holderhub/operations.go`; test `holderhub/legacy_drain_test.go` |
| 56 | Desktop window camera: `capture.window.v1`, `ws:window-camera:*`, idle shortcut, `payload.capture.context`, protected IndexedDB `ws.dashboard.recovery.capture` | Old host: unavailable; new renderer falls back `capture`->`arm`. New host + old renderer swallows idle `Ctrl/Cmd+Shift+A`. Downgraded renderer cannot see protected captures; reopen restores | T0 legacy; T1 protected; (36) owner-acknowledged card-context omission; no T3. `desktop/electron/window-camera.cjs`, `dashboard-drafts.js`; test `window-camera.electron.cjs` |
| 62 | Non-daemon `ws-mcp` session execution (`DirectStdio`/`DirectCall`) retires; session keys move from `sessions/`, `keys/`, `session-lineage.db` into daemon-exclusive `sessions.db`; unified retention GC (`sessions.db`, `do-state.db`, `mailbox-history/`) at `dashboard.session_retention_days` (180 d) | Forward: `EXCLUSIVE` WAL `sessions.db`; cursored import with read-through until `import_complete`; legacy files never written. GC fails closed until ready, expires only `(3748)=a` classes. Fence: `daemon-minor-floor`, `SameMinor`, `DaemonNewerMinor`. Backward: 0.55.x ignores `sessions.db`; re-upgrade `INSERT OR IGNORE`, no re-import | T3 (0.56.0, `(4055)=c`, `(4057)=a`, `(4058)=a`); no T4; no T2 for downgrade writes or GC deletions. `mcp/session_db*.go`, `wsdashboard/session_gc.go`, `minor_floor.go` |
| 63 | Core multitenant shards: Core `ProtocolVersion = 1` hosts all production `gs-` tenants; `codex.app_server_multiplexer=true` default (`(6518)`, explicit `false` honored, no session override `(6528)=a`); `agy.acp_multiplexer=false` | v0.55.11 history reopens preserved. First crossing needs `--cutover-stop-holders` consent (else read-only preflight refuses); then stop/stage, `daemon-minor-floor=0.56`, repair. Backward: hello and floor refuse 0.55.11 and below-floor LKG; `--below-floor` unsupported | T3 (0.56.0, `(5792)=a`); codex default T0 within it; fixture evidence predates 2026-12-21. `wsdashboard/daemon_start.go`, `holder_cutover*.go`, `holderhub/core_shards.go`; [CLI recovery](ws-mcp.md#standalone-cli-only-recovery-runbook) |
| 64 | Separate `mail-archive.sqlite`, global `dashboard.ext_mail_archive_db_path`, `mail_archive_stream` capability, `batch_hook_pending:v1:` receipts | Old binaries preserve the key, never open the archive; `ext-cache` stays v1; downgraded mail stays unarchived. Re-upgrade adopts v1, refuses newer | T0/T1 patch-safe. `wsmailarchive/store.go`, `wsext/cache_hooks.go`; test `wsmailarchive/store_test.go` |
| 66 | `ws/do` schema refusals and closed-literal preflight (vs `802eb65503`) | Refusals append compact `inputSchema`; invalid closed literals abort before line 1 (already runtime-invalid); dynamic args unchanged; no store change | T0. `wsdo/literal.go`, `wsdo/validate.go`, `mcp/do_tool.go`; test `TestDoSchemaStaticVsDynamicSideEffects` |
| 70 | `workflow.mode` override, plain-folder fallback, additive snapshot (vs `v0.56.0`) | Plain `overrides` string, `session > project > repo > global > builtin`; preserved; absent `"wsflow"`, plain folder `"vanilla"`; `v0.56.0` refuses `config.tune` pre-write | T0. `wsconfig/config.go`, `wsflowmode/registry.go`, `wsdashboard/config_workflow_mode.go` |
| 77 | Per-session `workflow_mode` at lead creation, `SupportHarness.workflow_mode` (extends Row 70, vs `ecbc90af7f`) | UI sends `workflow_mode` only when advertised, so strict old allowlists never see it; stored in existing session `Overrides`; projections RAM-only | T0. `wsagent/http.go`, `wsagent/runner_create_flow.go:442-489`; test `wsagent/workflow_mode_create_test.go` |
| 78 | **[Unreleased as of `v0.56.2`]** Shared OpenRouter key fallback for `pi-rpc` and voice STT (vs `b938ebff47d5`) | `dashboard.voice_openrouter_shared_key` default -> `true`, stored `false` honored; voice dedicated-first; `pi-rpc` key only on private stdin `open` frame; RAM-only invalidation | T0 (`(7172)`, `(7220)`, `(7223)`–`(7225)`). `wsdashboard/voice_routes.go`, `wsagent/pirpc.go`; test `wsagent/pirpc_openrouter_fallback_test.go` |
| 79 | **[Unreleased as of `v0.56.2`]** Session `curl_access` (lead-only) and Tier 2 `ws/curl` (vs `v0.56.1` `c448fa11a5`) | `Record.CurlAccess` `omitempty`, kept by old unknown retention; UI sends only when advertised; `ProxyHello.CurlAccess` `json:"-"`; old daemon refuses `curl` as unknown, zero writes | T0. `wsagent/curl_access.go`, `mcp/curl.go`; test `wsagent/curl_access_test.go` |
| 80 | Bundle-first `@caller`/`@lead` tier targets (post-`v0.56.2`, vs `c9a1200325`) | Launch bundle first, else harness with `bundle_fallback`; `Record.RootLeadTierBundle` kept by old `rec.unknown`; view members `omitempty` | T0; stamped callers intentionally bundle-first (`(7267)=a`, `(7268)=a`). `wsconfig/tier_routing_resolve.go`; test `wsconfig/tier_routing_bundle_first_test.go` |
| 81 | Superseded Core tenant drain and turn-boundary recycle; new Hub -> old Core | Only shipped capability-gated `shard_inventory`/`shard_drain` (`CredGen: 0`); recycle persists `idle_timeout`, so both daemons show asleep | T0. `holderhub/core_shard_supersede.go`, `wsagent/superseded_core.go`; test `holderhub/core_shard_supersede_test.go` |
| 82 | Standalone `dashboard/auth/secret-keyring.json` schema 1 | `a8edcd68cd` never reads it; reads never mint; keyring never replaced | T0, file alone. No same-user protection. `wssecret/keyring.go`; test `wssecret/keyring_test.go` |
| 82a | `credentials.json` v1 -> v2 envelope (`(7181)`, superseding `(7441)` T0) | 0.57 reads v1 read-only, seals on change; `a8edcd68cd` keeps envelope, refuses schema-2 writes; reopen fails closed | T3 / 0.57.0, never T4; floor, hello, LKG guard. `wscred/store_envelope.go` |
| 82b | `remote-bridge.sqlite` AEAD v1 -> v2 (`user_version` 2) + keyed pairing digest (`(7181)`) | One-transaction seal, `VACUUM`, rollback to v1 on failure; `a8edcd68cd` refuses `version > 1`; `reset-keyring --confirm` renames, never deletes | T3 / 0.57.0, never T4; 82a guards. `wsremote/bridge_secrets.go` |
| 83 | **[Unreleased as of `v0.56.2`]** Pre-router direct steer, attachments, `router_card_id`, `answer_html`, `lead_delivery` (vs `da72242f550a`) | Structured sends omit `X-WS-Router: 1`; old `decodeMessage` ignores unknowns; gist-prefixed handoffs; `answer_html` `omitempty`; inbox schema 1 | T0 (`(7306)=a`–`(7308)=a`, `(7311)=a`, `(7312)=b`, `(7313)=a`, `(7390)`–`(7405)`). `wsdashboard/router_handoff.go`, `router_http.go` |
| 84 | **[Unreleased as of `v0.56.2`]** Full-scope `workflow.prefer_subagent`, `workflow_prefer_subagent` launch arg, default-ON `whiteboardSidecar` (vs `3de5a2f220`) | Strict allowlist added; UI emits only on explicit capable toggle; old daemons resolve global/builtin; writers preserve unknown keys | T0 (extends Rows 70, 77). `wsagent/http.go`, `wsconfig/scope.go`; test `mcp/session_prefer_subagent_reopen_test.go` |
| 85 | **[Unreleased as of `v0.56.2`]** `whiteboard.execute` zero-commit failure promotion, optional `failure_reason` (vs `29068b82e0`) | Old lead gets `failed`+`error` not silent `noop` (`(7519)=a`); new lead on old daemon may see `noop`; `retryable` unchanged (recovery-only, unset on dispatch); nothing persisted | T0 `(7673)`. `mcp/whiteboard_execute_result.go`; test `mcp/whiteboard_execute_compat_test.go` |
| 86 | **[Unreleased as of `v0.56.2`]** Foreign `session_key` relative `fs.write`/`fs.edit` guard (`#364`), extending the 0.56.1 `cwd != root` refusal | Refused pre-handler when the key's root differs from the write base, printing an absolute-path retry; old daemons silently misdirected; others unchanged | T0 under `(6510)=a` 1-turn refusal sub-rule. `mcp/split_base.go`; test `TestSplitBaseForeignWriteRefusalMatrix` |
| 87 | **[Unreleased as of `v0.56.2`; fix landed after the tag]** AGY sharded-worker idle-recycle MCP token stability (vs `29068b82e0cf`; Rows 85/86 reserved) | Same `Record` fields; `HolderID` cleared before parking, so token recovery is refused and reopen starts fresh | T0. `wsagent/runner_events_process.go:382-387`, `wsagent/mcp_session.go:595-597` |
| 88 | **[Unreleased as of `v0.56.2`]** Code index (vs `dddbc09ac9`; ticket names Row 83): regenerable `code-index.sqlite`, Core98 grammar cache, local MIT `wsruntime` (`(7782)=a`), global-only `code_index.*` keys, symbol search as tier-2 `ws/code.symbols` (`(7706)=a`, `(7708)=a`; `kind`/`match_in` moved off `fs.grep` T0-exempt pre-`v0.57.0`, superseding the additive-`fs.grep` part of `(26)=ok`, `(42)=ok`; `fs.grep` returns `TextGrep`, `code.symbols` returns `SymbolGrep`); may rebuild in place before `v0.57.0` (`(66)=a`); grammars load via the embedded `wsruntime` path (repairs + profile, `(73)=a`) and `extractor-v2` re-extracts every row; C/C++ rows carry a per-language `parser_version` suffix (`+r2`, `(65)=a`, `(72)`), `.h`/`.H` index as `cpp` (`(62)=a`), and rows may add `meta` keys `macro_masked`/`guarded`/`template` (`(75)`). Slice 2 extends `kind` additively with Group B `possible_call`/`import`/`type_ref`/`ref` and Group C `code`/`comment`/`string` (hybrid live-file prefilter + on-demand AST, no new store/schema; tuned Go/TS/TSX/JS/Python, generic other code grammars, text otherwise); `SymbolGrep` `k` gains those values and meta flags `syntactic-call`/`possible-call` (`(49)`–`(58)`) | Old binaries ignore store and cache; newer schema fails closed; old writers preserve `code_index.*`; global keys need lead authority. `fs.grep` refuses `kind`/`match_in` naming `code.symbols`, with zero writes either way: pre-handler in `ws/do` (`strictDoArguments`), in the handler after path resolution for direct MCP calls (`handlerOwnedArguments`, `callFS`), so a bad path reports its path error first; `code.symbols` to old daemons is an unknown tool, zero writes; old daemons reject the new Slice 2 kind values pre-handler with zero side effects. Schema 1 unchanged; other-version rows GC'd | T0. `wscodeindex/store.go`, `wscodeindex/grammar.go`, `wscodeindex/grammar_runtime.go`, `wscodeindex/extract_cpp*.go`, `wscodeindex/usage*.go`, `wsconfig/code_index.go`, `mcp/fs_symbol_*.go`, `mcp/toolsot/24_code.d.ts`; return-shape baseline `mcp/testdata/return-shapes/baseline.json`; tests `wscodeindex/*_test.go`, `mcp/fs_symbol_*_test.go` |
| 89 | macOS `bin/ws-mcp-dashboard` publish lock and holder self-heal (`0.56.2`/`0.57.0`) | `0.56.2` ignores the empty lock; `0.57.0` publishes under `flock` from a verified twin, retries holders; no migration | T0. `wsdashboard/spawn_launch_canonical.go`, `holder_launch_darwin.go` |
| 90 | **[Unreleased as of `v0.56.2`]** Whiteboard holds: non-reask patch keeps hold, `held` status, `all_open` Hold-all (vs `97a5e655f9`) | `item_holds` unchanged; old binaries keep rebound holds; additive `omitempty` output; old daemon 400s `all_open`, nothing held | T0 (`(7524)=a`, `(7770)`–`(7779)`). `wswhiteboard/board_db_holds.go`; test `TestBoardDBHoldsPrunedAfterSimulatedOlderBinaryWrite` |
| 91 | **[Unreleased as of `v0.56.2`]** Declared `GlobalOnly` `config.tune` lead authority (`#417`) | Keyless/unknown/non-lead writes refused before any write; schema, args, stored config unchanged; lead-keyed calls work on old daemons | T0 permission policy (Tools and Protocol Mapping). `mcp/config_manifest.go:446-472`; test `config_tune_declared_lead_authority_test.go` |
| 92 | **[Unreleased as of `v0.56.2`]** Sidecar `playbook.read("whiteboard")` split into `whiteboard-views` (`#376`, vs `47e5bc15dc`) | Inline `ws-view` recipes move to a proof-gated read; digest rotates, replacing old executors; `playbook.read` schema unchanged | T0 `(7723)`. `mcp/playbook_tools.go`; test `mcp/whiteboard_views_read_test.go` |
| 93 | **[Unreleased as of `v0.56.2`]** Owner-approved external-directory lead write grants (`@owner` persisted `By` sentinel, optional `open_gen,omitempty`, `leadControl` route `POST /agents/<id>/grants/revoke`) | No schema bump (`capability_grants` store, MCP schema unchanged; `AgentGrantView.By` `"owner"`). Legacy-unaware rollback to `v0.56.2`: recovery fails closed, purges `"@owner"` (`granter-closed`), cascades to uncovered descendants (`granter-narrowed`); `grants/revoke` 404s, zero writes; returning to newer binary requires reapproval (not T2) | T0 additive (`(7004)=a`, `(7005)=a`, `(7336)`–`(7338)`). `wsagent/owner_grant.go`, `wsagent/owner_grant_revoke.go`, `wsagent/capability_grant_lifecycle.go`, `wsagent/http.go`; tests `TestOwnerGrantSurvivesRestart`, `TestOwnerGrantRevokeTakesTheTrustedRouteAndCascades` |
| 94 | **[Unreleased as of `v0.56.2`]** `promoted: YYYY-MM-DD` ticket frontmatter on `ready/` landing, soft unstarted-ready `tip:` lines, `tickets.close` `dependents:` line, optional `tickets.query` `promoted` field, `.dropped/` dispatch reason, whiteboard blocker-dropped marker | `v0.56.2` ignores `promoted:` on read, keeps it verbatim on writes, and leaves it out of Sage digests. Extra text lines appear only above thresholds or with open dependents. Return shapes, schemas and descriptions unchanged; JSON field `omitempty`. Nudge text only; receipts unchanged | T0 `(7560)`. `wsdoc/tickets_ready_advisory.go`, `mcp/server_tickets.go`, `wswhiteboard/waiting_on.go`; tests `wsdoc/tickets_ready_advisory_test.go`, `mcp/tickets_ready_advisory_test.go`, `wswhiteboard/waiting_dropped_test.go` |
| 95 | **[Unreleased as of `v0.56.2`]** `waiting_ready_unstarted` structural warning on `whiteboard.update` `info:`; executor relays `info:` structural warnings; lead promotion-disposition and whiteboard state rules (vs `6b1c9111aa`) | Response-only `Outcome.Info` text, never refuses or synthesizes asks; executor (sidecar) results gain additive `info:` structural-warning lines; leases read cache-only after the board lock, fail open to an implementing-topic fallback; prompt-only wording rotates the sidecar digest, replacing old executors; tool descriptions, schemas, return shapes, stores unchanged | T0 `(7560)`. `wswhiteboard/topic_state.go`, `mcp/whiteboard_apply_tickets.go`; tests `wswhiteboard/topic_state_ready_unstarted_test.go`, `mcp/whiteboard_apply_tickets_test.go` |
| 96 | **[Unreleased as of `v0.56.2`]** Sidecar Explore `router.escalate_to_lead` and `RouterCard.escalation_state` (post-`v0.56.2` diff vs tag; same-daemon additive private tool) | RAM-only one-shot history (gone on restart, cannot recreate card); no new store. Deterministic `wsinbox` v1 entry (`entryNamePattern`) with plain `Parts` readable unchanged after downgrade. Derived optional `escalation_state` via GET + SSE revision invalidations ignored by older UI and omitted by old backend | T0 (`(7697)`). `wsagent/router_silent.go`, `wsagent/router_history.go`, `wsagent/passive_router.go`, `wsinbox/inbox.go`, `mcp/router_explore.go`, `wsdashboard/router.go`, `frontend/src/router-stack.ts` |
| 97 | **[Unreleased as of `v0.56.2`]** `exec.locked` `race_group` hedged siblings (ticket `261225-feat-exec-locked-race-group-multi-host`) and global-only config key `exec.race_group_max_siblings` | Optional `race_group` string arg (1-64 `[A-Za-z0-9._-]`, requires `async: true`, rejected with `mode: "hold"`); omitted keeps prior behavior; older daemons do not advertise it. Hidden lock-controller flags `--race-address`/`--race-token` pass only on daemon->controller argv of the same binary. Additive `execjob` store columns `race_group`/`race_outcome` (`TEXT NOT NULL DEFAULT ''`, no schema version bump; older binaries ignore them). `exec.race_group_max_siblings` is additive global-only integer (default 2, range 2-4; older binaries ignore it). `formatHostedLock` adds optional `race_group:`/`race_outcome:` lines (omitted when empty). Losers reuse closed `OutcomeCancelled` with `lock_notice: race_lost: winner=<exec_id>`; no new Lock Monitor enum value. `exec.locked` wire description reworded within the schema byte cap | T0 (`(8087)=a`, `(8085)`). `wsracegroup` `TestRaceGroup*`, `execjob/hosted_race_test.go`, `cmd/ws-mcp/lock_race_group_test.go`, `mcp/server_exec_locked_race_group_test.go` |
| 98 | **[Unreleased as of `v0.56.2`]** Window-camera clipboard copy + composer smart paste restore (vs `372f1c0b6a`): optional `ws:window-camera:copy` / `wsWindowCamera.copy`, `capture.clipboard.v1`, `CAMERA_EVENT` `{ type: 'copy', id, mode }`, `WsCaptureSerialization.projectCaptureContext`/`captureLineageState` | `isWindowCamera()` required list unchanged; new renderer hides copy without `copy` + token. Old renderer ignores token/event; main still swallows review-stage `Cmd/Ctrl+(Shift+)C` (`(7602)`). Old dashboard pastes the block as image + textref | T0 `(7590)`. `desktop/electron/window-camera.cjs`, `lib/window-camera-copy.ts`, `capsules-render.js`; tests `window-camera.test.cjs`, `window-camera.test.ts`, `composer_capture_browser_test.go` |
| 99 | **[Unreleased as of `v0.56.2`]** Phase 1 HTTP auth store, consumer API, optional `ws/curl` `slot`, `Record.CurlSlotGrants`, and redaction/denylist hygiene (ticket `261224-feat-ws-curl-domain-auth-store-and-secret-modal`; extends Rows 79, 82, 82a, 82b on Track 2 `0.57.0`; Phase 2 registration MCP tool, proposal/OAuth routes, UI, and slot-grant refusal recorded in Row 108; v2 request-body injection deferred) | New sealed `auth/http-auth.json` (`+ .staged`, `schema_version: 1`, `wssecret.PurposeHTTPAuth` `"http-auth"`, `StoreHTTPAuth`, `sealedFrom: 1`; shared `secret-keyring.json`, `credentials.json` untouched; fails closed on `schema_version > 1` or keyring error, never rewrites on error); older binaries ignore the file; linked OpenRouter slot (`provider:openrouter`) stays read-only/zero-copy. No new config field (zero config/manifest diff). Existing `managed_provider` string stays `"openrouter"` for the linked slot and emits `"http_auth:<immutable slot ID>"` for new stored slots. Optional `ws/curl` `slot` (`@additionalProperties false`): omitted preserves prior single/unmanaged behavior; callers must know the daemon supports `slot` before sending because older schemas reject unknown arguments pre-handler with zero writes (`mcp/tool_arguments.go:84-172`). Additive `Record.CurlSlotGrants` (`json:"curl_slot_grants,omitempty"`, immutable slot IDs purged on slot delete across live/parked/durable rows); old `wsagent/record_codec.go` writers preserve unknown top-level members in `rec.unknown` on rewrite (`v0.56.2` and `HEAD`). Settings/create endpoints accept `curl_slot_grants` with top-level-lead 403 gates; strict permission variants reject unknown fields via `decodePermissionRequest` (`v0.56.2:846`, `HEAD:969`), so callers must know the daemon supports it before sending. `wsredact` adds `RulePrivateTokenHeader`; `wsdashboard.RedactCredentials` delegates to `wsredact.Credentials` with JS/TS fixture parity; `.config/glab-cli`, `GLAB_CONFIG_DIR`, `glab-cli`, and `http-auth.json{,.staged}` join sensitive/denied paths | T0 relative to `0.57.0` on Track 2 (`(7266)=ok`, `(8125)`, `(8127)`, `(8128)`; Track 2 owns the `0.57.0` T3 boundary). Verified ancestry: `v0.56.2` (`c2be2aeadc`) is an ancestor of `HEAD`; branch commits (`c3fc37e539..2847f1bceb`) are not in `v0.56.2`, and `22_curl.d.ts`, `wssecret/registry.go`, and `wsmeta/curl_grants.go` are absent in `v0.56.2`. `wssecret/sealer.go:25,41`, `wssecret/registry.go:22,58-63`, `wshttpauth/store.go:35-37,455-550,551-631`, `wshttpauth/profile.go:27,32-42`, `wsdashboard/http_auth.go:158,575`, `wsdashboard/http_auth_consumer.go:45,61,67`, `wsdashboard/curl_managed.go:20-25`, `wsdashboard/curl_types.go:29,59`, `wsdashboard/curl_target.go:17,40`, `wsdashboard/curl_transport.go:24-27,154`, `wsdashboard/curl_host.go:86`, `mcp/toolsot/22_curl.d.ts:10,34`, `mcp/tools_generated.go:737`, `mcp/testdata/tools_golden.json:6932`, `mcp/curl.go:66,79,169`, `wsagent/record.go:148-151`, `wsagent/record_codec.go:26-85,89-114`, `wsagent/runner_state.go:133`, `wsagent/runner_create.go:166`, `wsagent/runner_create_flow.go:78,419`, `wsagent/curl_grants.go:119,139,156,210`, `wsagent/http.go:244,270,379,562,587-592,680,695-705,750-766,807-811,969`, `wsmeta/curl_grants.go:14,43,104`, `wsredact/redact.go:99,106,152`, `wsdashboard/daemon_curl.go:262`, `wssensitive/paths.go:12`, `wsdashboard/fs_denied.go:59,109,157,161-162`, `wsdashboard/assets/dashboard-settings.js:255-274`, `wsdashboard/assets/dashboard-daemon-bridge-frame.js:7-8,110`, `frontend/src/frontend-recovery/wire.ts:38-50` |
| 100 | **[Unreleased as of `v0.56.2`]** Playbook frontmatter `tier-hidden: true` (only `implementer`) hides a deprecated redirect role from tier discovery (ticket `261210-chore-hide-deprecated-implementer-playbook-from-discovery`) | `agent.tiers`, `config` tier listings, and dashboard Tier Routing cards omit hidden roles; the role node stays in the graph, so `playbook.read/render(implementer)` redirects and explicit `implementer:<size>` spawns resolve unchanged. Stored `agent.tier_routing` pointers/overlays at `implementer` are preserved verbatim and keep resolving; `TierNodeInfo.Hidden` is `json:"-"` (non-hidden payloads byte-identical). Dashboard edges into a hidden role gain additive `hidden_target` (`omitempty`): old UI renders it as a cardless node edge; new UI shows the raw label with no dangling error or wire. Older daemons ignore the unknown frontmatter key and list `implementer` | T0 `(8641)`, `(8642)`, `(8644)`. `wsrsrc/loader.go`, `wsrsrc/tier_roles.go`, `wsconfig/tier_routing.go`, `mcp/dashboard_tier_routing.go`, `wsdashboard/assets/dashboard-settings-tiers-model.js`; tests `TestPackagedTierRolesHideOnlyImplementer`, `TestHiddenImplementerOmittedFromDashboardAndConfigListings`, `TestAgentTiersOmitsHiddenRoleButResolvesIt`, `tier-routing-ui.test.cjs` |
| 101 | **[Unreleased as of `v0.56.2`]** Explore one-depth sub-delegation (ticket `261213-feat-explore-one-depth-sub-delegation`): additive playbook frontmatter `delegate-min-tier` / `delegate-target` beside `delegates: false`, and the scoped render marker `<!-- ws:playbook delegate-scope=explore:small -->` beneath the retained `<!-- ws:playbook delegates=false -->` line; new binary -> old runner and old binary -> new runner | No store, schema, tool signature, or return shape changes. Older loaders read `delegates` via `s == "true"`, so explore stays a leaf and the new keys are ignored (land in `Extra`, unread). A scoped render handed to an older runner matches only the legacy line and strips `agent.spawn`, `agent.spawn_playbook`, and `agent.spawn_batch` (fail-safe leaf). An older renderer never emits the scoped line, so a newer runner keeps stripping all three. Delegation renders only at resolved size >= `medium` from a non-explore caller through the daemon; runner admission refuses (403) every explore-holder spawn other than an `explore:small` `agent.spawn_playbook` child, all `agent.spawn_batch` calls, and any spawn by an explore holder below `medium` or whose parent is an explorer (untraceable parent fails closed), and any explore-holder child above `read-only`. Consequence (`(8765)`): a config tier override that raises explore's default size above `small` makes default explore spawns delegating; no extra gate | T0 both directions `(3816)`, `(8760)`-`(8766)`. `wsrsrc/loader.go`, `wsrsrc/wsrsrc.go`, `wsagent/explore_delegation.go`, `wsagent/agent_spawn.go`, `wsagent/agent_batch.go`, `wsagent/agent_playbook.go`, `mcp/playbook_delegate_scope.go`, `mcp/playbook_render.go`, `agents-plugin-wsflow/rsrc/explore/explore.md`; tests `TestDelegateScopeFrontmatter`, `TestShippedExploreDelegateScope`, `TestExploreDelegationAdmission`, `TestExploreDelegateScopeProfile`, `TestExploreDelegateScopeInlineRender`, `TestExploreDelegateScopeMarkerConditions`, `TestSelectDelegateScopeBlocks`, `TestExploreDelegationWaitingTurnHeld` |
| 102 | **[Unreleased as of `v0.56.2`]** `<wb:topic recap="...">` reuses legacy `TopicDoc.Recap`/`RecapChanged`/`RecapAt` (`recap`, `recap_changed`, `recap_at`, `omitempty`) in BoardDB schema v1 (`summaryFormat` 7 -> 8; `recap=""` clears; recap-only group allowed; fail-open missing-recap warning on panel/state/close, capped at 16) | Older binary reads defaults/fallback summary and its grammar rejects `recap` on `<wb:topic>`; its recap-less writes preserve stored keys intact on round-trip. Reopen reads stored recap before `LatestSummary` | T1 `(8290)`. `wswhiteboard/recap_topic.go`, `wswhiteboard/store.go`, `wswhiteboard/board_db_display.go`; test `wswhiteboard/recap_topic_test.go` (`TestTopicRecapOlderBinaryWriteSafety`) |
| 103 | **[Unreleased as of `v0.56.2`]** `<wb:panel title="...">` canonical rename with hidden `recap=` alias (fail-open deprecation warning; `title` wins if both given) | Both populate `Entry.Recap` (JSON key `recap` unchanged; `testdata/pre_reply`, `testdata/pre_pairing` pinned). Old callers sending `recap=` keep working; stored shape unchanged | T0 `(8290)`. `wswhiteboard/commands.go`, `wswhiteboard/entries.go`, `wswhiteboard/panel_title.go`; test `wswhiteboard/panel_title_test.go` (`TestPanelTitleCanonicalCreateAndPatchInherit`, `TestPanelRecapAliasWarnsAndStores`, `TestPanelTitleAndRecapBothTitleWins`) |
| 104 | **[Unreleased as of `v0.56.2`]** `<wb:reply about="...">` missing-`about` soft warning (fail-open, `Out.Warnings`, capped at 16) | Tag, attribute, schema, and store unchanged; fires only when stamped `Entry.Inputs` decodes to >=1 element (raw `[]` and unstamped batches do not warn). Old callers work unchanged | T0 `(8290)`, `(8403)`. `wswhiteboard/panel_title.go` (`ReplyAboutWarnings`), `wswhiteboard/board_db_write.go`, `mcp/whiteboard_store.go`; test `wswhiteboard/panel_title_test.go` (`TestReplyAboutWarning`, `TestReplyAboutWarningFloorAndCap`) |
| 105 | **[Unreleased as of `v0.56.2`]** `/shutdown/all` 202/409 body gains additive integer `proxy_sessions` (open launcher raw-stream `/mcp` sessions at the answer, before `Close` drains; token `/mcp/session` harness sessions excluded); Desktop Full Quit polls `successor()` every 1 s for up to 25 s after the confirmed exit only when the 202 reported `proxy_sessions > 0` (ticket `261213-bug-full-quit-successor-probe-timing`) | Old shell ignores the unknown field and keeps its single 1.5 s probe. New shell against an older daemon (field absent) or a malformed value reads the count as unknown and keeps the single 1.5 s probe (a late launcher-recovered successor goes unreported, as before). No existing field changes meaning; no MCP wire, store, or launcher change | T1 `(8800)=a`. `wsdashboard/daemon_http.go` (`FullStopResult`, `handleShutdownAll`), `wsdashboard/proxy.go` (`launcherProxySessions`), `desktop/electron/daemon-endpoint.cjs` (`classifyFullStop`), `desktop/electron/runtime-manager-recovery.cjs` (`_stopDaemon`, `_pollSuccessor`); tests `wsdashboard/full_stop_test.go` (`TestFullStopAnswerCountsOpenLauncherSessions`, `TestFullStopConflictAndQuietAnswersCarryProxySessions`), `desktop/test/daemon-endpoint.test.cjs`, `desktop/test/runtime-manager.test.cjs` |
| 106 | **[Unreleased as of `v0.56.2`]** Loopback-only `GET /api/self/metrics` `current` gains additive `*_bytes` fields for the remaining Go `runtime/metrics` memory classes: `runtime_total_bytes`, `heap_sys_bytes`, `mspan_inuse_bytes`, `mspan_free_bytes`, `mcache_inuse_bytes`, `mcache_free_bytes`, `metadata_other_bytes`, `os_stacks_bytes`, `profiling_buckets_bytes`, `other_sys_bytes` (ticket `261226-chore-self-metrics-full-runtime-memory-classes`) | Existing fields and `series` keys unchanged; old consumers (`scripts/live-session-probe.mjs` stores `current` opaquely) ignore unknown keys; fields read 0 on a runtime lacking a metric. No store, MCP wire, or ring-slot change (`selfEntry` stays 72 B) | T0 `(9182)`. `wsostelemetry/self_runtime.go`, `wsostelemetry/self.go`, `wsdashboard/self_metrics.go`; tests `wsostelemetry/self_core_test.go` (`TestSelfRuntime` 13-leaf class-sum), `wsdashboard/self_metrics_test.go` (`TestSelfMetricsSchemaAndHead`) |
| 107 | **[Unreleased as of `v0.56.2`]** macOS per-launch `launchd` Interactive relay (`dashboard-relay`), private Unix socket FD handoff, and starter-ancestry attestation descriptor (ticket `261224-bug-macos-launchd-qos-cutover-ancestry`) | Same-image private macOS relay only: starter, relay, and daemon run the same content-addressed canonical binary published by the starter. No change to `daemon-start` flags/stdin/stdout JSON, `/mcp`, stores, or durable records; pre-handoff relay failures fall back to direct `setsid` | T0 `(8886)`. `wsdashboard/spawn_launch_canonical.go`, `wsdashboard/spawn_launchd_darwin.go`, `wsdashboard/spawn_relay_darwin.go`, `wsdashboard/spawn_relay_main_darwin.go`, `wsdashboard/spawn_relay_intake.go`, `wsdashboard/spawn_relay_intake_darwin.go`, `wsproctree/cutover_scope.go`, `wsproctree/cutover_darwin.go`, `cmd/ws-mcp/main.go`; tests `wsdashboard/spawn_launchd_darwin_test.go`, `wsdashboard/spawn_relay_failure_darwin_test.go`, `wsdashboard/spawn_relay_handoff_darwin_test.go`, `wsdashboard/spawn_relay_intake_darwin_test.go`, `wsdashboard/spawn_relay_live_darwin_test.go` |
| 108 | **[Unreleased as of `v0.56.2`]** Phase 2 HTTP auth async secret registration, OAuth/owner routes, UI navigation, and `slot_grant_owner_only` refusal (ticket `261224-feat-ws-curl-domain-auth-store-and-secret-modal`; extends Row 99 on Track 2 `0.57.0`; v2 request-body injection deferred). New Tier-2 top-level-lead tool `http_auth.request_secret` (`@additionalProperties false`, recipe-only args `session_key`, `target_url`, `slot`, `auth_method`, `reason`, optional `alias`, `target_slot_id`, `field`, `prefix`, `token_endpoint`, `visibility`; interactive OAuth methods refused in proposals); `daemon.ui` `open_settings` accepts `section=http_auth` (navigation); additive `wsmeta` `http_auth_proposals` table in daemon-private `metadata.sqlite` (schema version unchanged); dashboard `/api/http-auth/*` owner routes (store list/create/edit/rotate/delete, proposal decisions, single-use nonce, grant-on-save, OAuth config/flows/start/authorize/callback/cancel, session slot controls); `daemon.curl` refusal `slot_grant_owner_only` on session creation/settings carrying `curl_slot_grants` even if approved. No new config key; `runtime.json` advertises the new tool | Old daemons reject `http_auth.request_secret` as an unknown tool (`mcp/server_dispatch.go`) and `section=http_auth` with zero writes, and ignore the additive `http_auth_proposals` table; old consumers ignore the new `/api/http-auth/*` routes and UI surfaces. New callers must discover tool/section support before invoking `http_auth.request_secret` or `open_settings` `section=http_auth`. `slot_grant_owner_only` fires pre-handler with zero writes on `daemon.curl` requests carrying `curl_slot_grants` (permission policy, even when owner-approved). Phase 1 `auth/http-auth.json`, `ws/curl` `slot`, and `Record.CurlSlotGrants` remain as recorded in Row 99; `runtime.json` changes only to add `http_auth.request_secret` | T0 additive relative to Track 2 `0.57.0` (`(7264)=a`, `(7266)=ok`, `(7585)=ok`, `(7591)=a`, `(7711)=a`, `(8124)`, `(8132)=a`, `(8149)`, `(8325)`). `mcp/toolsot/24_http_auth.d.ts`, `mcp/toolsot/17_daemon.d.ts`, `wsmeta/http_auth_proposals.go`, `wsmeta/store_schema.go`, `wsdashboard/http_auth_proposals.go`, `wsdashboard/daemon_curl_slot_grant.go`, `wsdashboard/daemon_dom_ui.go`, `wsdashboard/assets/dashboard-http-auth-requests.js`, `agents-plugin-wsflow/runtime.json` |
| 109 | **[Unreleased as of `v0.56.2`]** `review.marker` gains optional `candidate` (revision, resolved locally to a full SHA); with it, `format: json` adds flat omitempty `candidate`, `unreviewed_count` (always present with `candidate`, including `0`), and `eligible_cut`, and text mode appends one `gate facts:` line. The shipped `lead-ship` release gate branches on these facts and `ship-handler` takes a `Follow-ups:` range in place of `Resolves:` (ticket `261118-feat-ship-gate-facts`) | Calls without `candidate` return byte-identical JSON and text. Both playbooks are daemon-owned and render from the same embedded package as the handler, so the new gate prose never reaches a daemon lacking `candidate`; an older daemon would refuse the undeclared argument before any handler work (no write). The facts are read-only: no ledger write, fold errors and unresolvable candidates fail closed with a visible error | T0 `(7688)`, `(8780)`. `mcp/server_dispatch_tickets_playbook.go` (`handleReviewMarker`), `mcp/server_git.go` (`reviewMarkerJSON`, `computeReviewGateFacts`), `wsreview/ancestry.go` (`CountCommitsLocal`), `mcp/toolsot/11_tickets_review_path.d.ts`; tests `mcp/review_marker_gate_facts_test.go` (`TestServeStdioReviewMarkerGateFacts*`), `wsreview/ancestry_test.go` (`TestCountCommitsLocal`) |
| 110 | **[Unreleased as of `v0.56.2`]** `POST /agents/by-token/<op>` refuses an op whose ws tool is outside the token holder's launch allowlist (ticket `261226-bug-by-token-endpoint-allowlist-enforcement`) | 403 before any body read or write (`worktree.children` with `close_owned_idle` is refused after the body read, before any close); an unknown op keeps its 404, so callers do not mistake a refusal for an older daemon. Ops, bodies, response shapes and stored records unchanged. A `v0.56.2` worker's `mcp_env` already saves the allowlist its own ws-mcp filters by, so its forwarded calls keep working after an upgrade. A holder whose record saved no allowlist stays unrestricted | T0 permission policy (Tools and Protocol Mapping). `wsagent/children.go` (`tokenOpTools`, `checkTokenTools`, `serveToken`); tests `wsagent/children_test.go` (`TestTokenAllowlistPerOp`, `TestTokenAllowlistSurvivesDaemonRestart`, `TestTokenAllowlistEmptyIsUnrestricted`) |
| 111 | **[Unreleased as of `v0.56.2`]** Bounded `/audit` archive scans: `GET /audit/events` (pages and `call=`) and the 404 of `GET /audit/event/{id}` gain optional `incomplete: true` when the scan budget (8 archives or 128 MiB inflated past the cursor) runs out; an incomplete page sets `before` or `after` to the last scanned event and adds `cursor_position`, which the optional query parameter of the same name accepts back beside that cursor so that a walk keeps its place when generations reuse an event ID; a stale position falls back to the ID alone, except on a forward walk whose archive was deleted, which answers 410. `events?call=` returns the newest occurrence of a reused call ID and at most 16 MiB of encoded records: the call always, then the newest attached events. A cut answer carries `incomplete: true` with `truncated: true`, which no retry changes; `incomplete` alone may finish on a retry. Loopback `serverLatency` ring entries gain optional `queue_wait_ms`, `attempts`, `segments_visited`, `archives_opened`, `bytes_inflated`, `phases`, and four fixed audit route labels (ticket `261226-bug-audit-call-archive-scan-and-latency-observability`) | Fields are omitted when false or not applicable, and `/audit/events` without `include_archived` still includes archives. A dashboard tab loaded before the upgrade ignores `incomplete`: it can show a deep archived call as empty or stop a forward walk early until it is reloaded. A `v0.56.2` page likewise ignores `truncated` and shows a cut call as if it were whole, and it never sends `cursor_position`: its cursor then resolves by ID alone, so a walk over reused IDs can skip or repeat events. A `v0.56.2` daemon ignores the parameter and returns neither field. `/audit/search` and the transcript tools keep whole-history results. The call index and both read caches are RAM-only; no store, index-file, or MCP wire change | T0 `(7736)=a`, `(9240)`. `wsauditstore/scan_bound.go`, `wsauditstore/event_page.go`, `wsauditstore/call_index.go`, `wsauditstore/page_flight.go`, `wsauditstore/page_slots.go`, `wsdashboard/audit_read_routes.go`, `wsdashboard/audit_routes.go`, `wsdashboard/latency_log.go`; tests `wsauditstore/scan_bound_test.go`, `wsauditstore/call_selection_test.go`, `wsauditstore/call_index_test.go`, `wsdashboard/audit_scan_bound_test.go`, `wsdashboard/latency_audit_test.go` |
| 112 | **[Unreleased as of `v0.56.2`]** Optional top-level `Record` fields `turn_start_holder_id`, `turn_prompt_seq`, and `worker_turn` (`id`, `holder_id`, `start_seq`, optional `echoes`), plus optional nested `steered_reports[].senders`, refine open worker-turn replay and Codex recovery (`261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub`). Applies in both directions with `v0.56.2` (`c2be2aeadc`). | `v0.56.2` persists `TurnStartSeq` (`v0.56.2:wsagent/record.go:408`) and `steered_reports` (`v0.56.2:wsagent/record.go:410`). Its codec keeps unknown top-level fields and merges them back on rewrite (`v0.56.2:wsagent/record_codec.go:26–85`, `:89–114`). Older writes ignore and preserve `turn_start_holder_id`, `turn_prompt_seq`, and `worker_turn`, including stale values after `HolderID` or `TurnStartSeq` changes. Reopen trusts `TurnStartSeq` only when `turn_start_holder_id` matches a non-empty `HolderID` and stays conservative past the attach cursor while a journaled steer is pending. It trusts `turn_prompt_seq` only when nonzero, equal to `TurnStartSeq`, and bound to that `HolderID`. It trusts `worker_turn` only when `id` is non-empty, `holder_id` matches that bound `HolderID`, and `start_seq` equals `TurnStartSeq` (0 is valid). Absent, stale, or mismatched bindings are discarded. Optional bounded `echoes` (`items` max 32, `truncated`, `settled`, `guidance` max 16, `held`) avoids consuming an already applied identical steer, flags incomplete evidence after an older steer write, and keeps history recovery required when held. Nested `steered_reports[].senders` carries only trusted `deliverySenders` and `mail.Sender` reply ids, never text-derived identity. `v0.56.2` decodes `steeredReport` as a fixed struct (`v0.56.2:wsagent/children.go:438`), so older writers ignore and drop `senders` on rewrite and those entries fall back to the parent failure report. On genuine mid-turn loss, Pi and Codex reconcile while Claude and agy report recovery failure. | T0 (`9e9260dd04` is not an ancestor of `v0.56.2`). `wsagent/record.go`, `record_codec.go`, `holder.go`, `runner_reattach.go`, `children.go`, `queued_mail_steer.go`, `codex_worker_steers.go`, `codex_worker_recovery.go`, `codex_worker_unconfirmed.go`. Tests `TestRecordTurnStartBindingT0RoundTrip`, `TestWorkerReplayLossBoundary`, `TestCodexWorkerIdentityOlderWriter`, `TestCodexWorkerSteerOlderWriter`, `TestCodexWorkerUnconfirmedMixedVersions`. |
| 113 | **[Unreleased as of `v0.56.2`]** Worker token hardening for exec scrubbing, RAM-only live tokens, and `live_token` redaction (`261226-bug-ws-mcp-pi-token-hardening-and-allowlist`) | Worker exec receives a non-secret sentinel, blank `WS_MCP_PI_ENDPOINT`, and `WS_MCP_WORKER=1`. The CLI and proxy withhold the lead handle while keeping ordinary commands and forwarding. An older `v0.56.2` daemon treats the nonempty sentinel as a worker. Legacy fields store a random association nonce while live tokens stay in RAM. Old records remain readable for association only. Rejoin mints a fresh token with the saved allowlist, and missing allowlists stay unrestricted. Downgrading to `v0.56.2` treats the nonce as a working credential, so both fields and the required hosted bearer stay secret in the 0600 record. Audit validation accepts `live_token` as a free-form rule. | T0 across all phases (`(7742)=a`, `(7743)=a`, `(9307)`). |
| 114 | **[Unreleased as of `v0.56.2`]** Rotting-topic hygiene: board DB tables `hygiene_receipts` (`reply_id`, `sent_at`, `loaded_at`) and `topic_hygiene` (`topic_dir`, `loaded_at`, `snooze`, `user_at`), board command `<wb:snooze for="..."/>`, additive `info` lines (JSON `info` array) and an additive per-key `snoozes` array in the `whiteboard.execute` result, and `summaryFormat` 8 -> 9 (topic `ActivityAt`) (ticket `261226-feat-whiteboard-rotting-topic-hygiene-and-wakeup-ambient`) | Tables are created with `CREATE TABLE IF NOT EXISTS`, no foreign keys, `schema_version` unchanged. The old daemon ignores both; they survive its writes and its archive load, and the new reader drops rows whose `loaded_at` differs from the board's `LoadedAt`. Hygiene writes touch no topic stream, board state JSON, board revision, or `board_notice.reasons`, so hourly and overdue dedup is the same on both sides. While the old daemon runs no hygiene notice is sent, and it refuses a `wb:snooze` command as unknown; on reopen the window is simply overdue. The legacy export omits both tables, so a board restored from it starts with no exceptions and a due window. A topic closed and reopened under the old daemon keeps its old snooze; `whiteboard.query` shows it and `for="none"` clears it. The display summary is derived data: each side treats the other's format stamp as a mismatch and rebuilds it once on open. Old readers ignore the `info` and `snoozes` members | T0. `wswhiteboard/board_db_hygiene.go`, `wswhiteboard/board_db_hygiene_plan.go`, `wswhiteboard/topic_snooze.go`, `wswhiteboard/board_db_display.go`, `mcp/whiteboard_execute_result.go`, `mcp/whiteboard_execute_nudges.go`, `mcp/whiteboard_nudges_hygiene.go`; tests `wswhiteboard/board_db_hygiene_test.go`, `wswhiteboard/topic_snooze_test.go`, `mcp/whiteboard_execute_nudges_test.go`, `mcp/whiteboard_nudges_hygiene_test.go` |
| 115 | **[Unreleased as of `v0.56.2`]** Optional top-level `Record` member `ws_tool_loss` (`Record.WSToolLoss`: `boot_id`, `turn`, `stage` `held`/`attempted`/`continuing`/`deliver`, optional `continuation_turn`, `attempt_holder_id`, `attempt_after_seq`, `attempt_started_at`, `mail`) carries one recovery of a turn that lost its ws MCP tools across a daemon reload: the turn's parent mail is held, the process restarts, and one automatic continuation runs (ticket `261226-bug-claude-reload-ws-tool-loss-recovery`) | Absent unless a recovery is open, so a record without it reads the same on both sides. The `v0.56.2` codec keeps unknown top-level members and merges them back on rewrite (`v0.56.2:wsagent/record_codec.go:26–85`, `:89–114`), so an older daemon ignores and preserves the entry. Accepted downgrade window `(9381)`: while the older daemon runs, it does not deliver the held mail, and its parent sees no report for that turn. Reopening on a newer daemon resumes the recovery or delivers the mail with the `[ws daemon warning]` text. The exception is an older daemon that ran a newer turn: the turn identity (`turn_start_holder_id`, `turn_start_seq`, `last_turn_started_at`) then matches neither the held turn nor its continuation, so the stale entry is dropped with a log line and never delivered. An entry in stage `deliver` is never stale, since the input that superseded it already advanced the turn identity. The mail keeps its original admission key, so a repeated delivery after a crash is one mail | T0 `(9381)`. `wsagent/ws_tool_loss.go`, `wsagent/record.go`, `wsagent/child_mail_cleanup.go`; tests `wsagent/ws_tool_loss_test.go` (`TestRecordWSToolLossT0RoundTrip`, `TestWSToolLossStaleEntryDropped`, `TestWSToolLossCrashBeforeContinuationSettles`, `TestWSToolLossCrashDuringDelivery`) |
| 116 | **[Unreleased as of `v0.56.2`]** Shared harness hosts split by role: Codex, AGY (`agy.acp_multiplexer`, still `false` by default) and Pi keep separate shard pools for `lead` and `worker`. Only a worker shard carries `WS_MCP_WORKER=1`. Pi passes the role as a host argument (`pi-mux-host.mjs --mux <role>`), and a missing or unknown role counts as worker. Codex `shardProfiles` are tracked per role. A shared worker still on a superseded Core is restarted before its next input is dispatched, not only after the 30 s turn-end grace (ticket `261226-bug-shared-host-worker-shard-pool-split`) | `wsholder.ShardKey`, MCP wire, stores and manifests are unchanged: the role only changes the `Profile` fingerprint. A holder started by `v0.56.2` keeps its conversations until they move; `v0.56.2` `pishard` passes the host argv through unchanged, so the role argument reaches the host under it. A downgraded daemon computes unsplit profiles and launches new shared hosts as before; its older bundle launches `--mux` with no role. The early restart is skipped while any other stop blocker holds (`supersededStopBlockerMode(true)` ignores only waiting input), leaves the waiting input queued for the replacement, and shares the `stoppedFrom` loop guard with the turn-end recycle | T0 `(7752)=a`, `(9400)`-`(9408)`. `wsagent/shard_admission.go`, `wsagent/codex_shard.go`, `wsagent/agy_shard.go`, `wsagent/pirpc_shard.go`, `scripts/pi-sdk-poc/pi-mux-host.mjs`, `wsagent/superseded_core.go`, `wsagent/runner_conv_kick_input.go`, `wsagent/spawn.go`; tests `wsagent/worker_exec_identity_test.go` (`TestWorkerExecSharedHostRoleSplit`), `wsagent/superseded_core_test.go` (`TestSupersededCoreStopBlockerModeSkipsOnlyWaitingInput`, `TestSupersededCoreSharedWorker*`), `pishard/host_test.go` (`TestBundledHostRoleSelectsWorkerMarker`), `cmd/ws-mcp/hosted_cli_token_test.go` (`TestHostedCLISharedHostWorkerAndLeadNativeShellEnv`) |
| 118 | **[Unreleased as of `v0.56.2`]** Loopback-only `GET /api/self/metrics` gains GC and allocation history: `current` adds `gc_heap_live_bytes` and `alloc_bytes_total`; each `series` point adds `rss_max_bytes`, `gc_heap_goal_bytes`, `gc_heap_live_bytes` and `alloc_bytes_delta`. With `WS_MCP_DASHBOARD_PPROF` on, the daemon also writes heap profiles and `.meta.json` sidecars under `profiles/` in its state directory (ticket `261226-feat-daemon-memory-step-attribution-and-pprof-dump`) | The route shipped in `v0.56.2`; existing fields keep their names and meaning, and old consumers (`scripts/live-session-probe.mjs`) ignore unknown keys. New fields read 0 on a runtime lacking a metric. This row changes two statements of row 106: `series` keys do grow, and `selfEntry` is 96 B, not 72 B (in-memory ring only). `profiles/` is a new, opt-in, regenerable cache that no other version reads or cleans; a downgrade leaves the bounded files in place. No store, MCP wire, tool or hello change | T0 `(9500)`. `wsostelemetry/self_runtime.go`, `wsostelemetry/self_deltas.go`, `wsostelemetry/self_ring.go`, `wsdashboard/self_metrics.go`, `wsdashboard/profile_detector.go`, `wsdashboard/profile_writer.go`, `mcp/call_tracker.go`; tests `wsostelemetry/self_core_test.go` (`TestSelfRing`, `TestSelfRingRSSSpikeSurvivesDownsampling`), `wsdashboard/self_metrics_test.go` (`TestSelfMetricsSchemaAndHead`), `wsdashboard/profile_writer_test.go` |
| 120 | **[Unreleased as of `v0.56.2`]** Dashboard script source-map line-start field renamed from `lineDeltas` (comma-separated base-36 deltas, shipped in `v0.56.2`) to `lineCodes` (mixed-radix `[0-9a-z]*[A-Z]` without separators) across daemon-emitted `window.wsSourceMap` / `window.__wsJankMap` JSON and browser `dashboard-jank-core.js` readers meeting across shell/iframe reloads (`261227-bug-script-line-start-map-over-size-ceiling`). Applies in both directions with `v0.56.2`. | In-memory read-only display metadata; zero store, config, or MCP wire writes, and no reopen state. Both mixed-version directions degrade explicitly to `approx-fallback` (`localLine: null`, `~` approximate line `<file>:~<approxLine>+<charOffset>`), never an exact-looking wrong line: a `v0.56.2` browser reader checks `typeof entry.lineDeltas !== "string"` and returns `null` on a `lineCodes`-only map; the new reader drops `lineDeltas` (keeping legacy `lineStarts` array support), checks `typeof entry.lineCodes !== "string"` (and rejects malformed/unterminated codes), and returns `null` on a `v0.56.2` `lineDeltas`-only map, entering `resolveRangeList`'s existing proportional fallback. Reloading both shell and iframe on the same build restores exact line attribution. | T1 (`(8618)`–`(8621)`). `wsdashboard/pages_script_map.go:60-68,153-163,228-242` (`scriptFileRange.LineCodes`, `assembleScriptParts`, `lineStartCodes`; vs `v0.56.2:wsdashboard/pages_script_map.go:67,230`), `wsdashboard/assets/dashboard-jank-core.js:168-177,190-206,275-282,289-328` (`scriptContext`, `lineIndex`, `resolveRangeList`, `mapLocation`; vs `v0.56.2:wsdashboard/assets/dashboard-jank-core.js:190-198,267-274`); tests `wsdashboard/jank_sourcemap_test.go` (`TestScriptLineStartMetadata`, `TestLineStartCodesRoundTrip`, `TestLineStartCodesRejectsMalformed`, `TestScriptLineStartMetadataMissingModuleGuard`), `wsdashboard/testdata/jank-recorder.test.cjs` (mixed-radix boundary/malformed and bidirectional `approx-fallback` tests). |

For tracker changes, append preserves earlier event bytes
(`wsledger/store.go:725–763`), and a new
open refreshes the ledger (`wsledger/store.go:319–336`) before tracker replay
(`wstracker/tracker.go:33–64`); a proposed T2 change must additionally trace the
specific value through the old write and the new handler's reconstruction.
Likewise, a new reader that rejects old history is T4 until a migration is
implemented and its old-data read path verified; no such change is approved by
this sheet.

## Dev-only MCP schemas

MCP tools annotated `@dev_only` and never shipped in an official release are
exempt from T0–T4 tool-schema constraints while the annotation remains set:
names, arguments, and schemas may change without aliases or T3 minor bumps.
Removing `@dev_only` graduates the tool into releases and starts standard
T0–T4 governance. Shared persistent on-disk stores that these tools mutate
and released binaries read still follow T0–T4 throughout development.

## Release Rules

1. **Patches may carry T0–T2.** Retain legacy call behavior and cite any T2
   overwrite/reopen reconstruction before settling the tier. Whole-file loss
   without that reconstruction needs preservation or a T3 boundary.
   Owner exceptions below; file:line evidence lives in the appendix of
   `ai-docs/.old/release-compatibility-history-pre-v0562.md`.
   - **(1855)=a, 2026-11-20:** workers-under-holders ships as T2 in a patch.
     Accepted: re-upgrade retires the downgrade-fenced child into a wakeable
     sleeping record (pre-downgrade held state not restored); a downgrade beyond
     7-day `RegistryRetention` may irrecoverably lose that child's history. T1
     covers only the surviving fenced child row, not parent rewrites or pruning.
     See `261120-refactor-ws-agent-workers-under-holders` and the daemon
     replacement section of `ai-docs/.old/ws-mcp-pre-audit.md`.
   - **(2125)=a and (2137)=b, 2026-11-22:** metadata SQLite cutover ships in a
     patch with one-time legacy fences, no write-through. Re-upgrade restores
     from `metadata.sqlite` alone and discards downgraded bundled-store edits
     (no T2 promise). Same-root downgrade residuals: row 17 (full list also in
     `ai-docs/.old/ws-mcp-pre-audit.md`, "Metadata lock/drain barrier and
     downgrade residuals").
   - **(2009)=a, 2026-12-02:** Core pipe-consumer cutover ships in a patch,
     forward T0. Pre-cutover downgrade accepts: (1) Core children invisible,
     relaunched on demand, originals orphaned; (2) running Core exec rows lost,
     still lost after re-upgrade; (3) old `/shutdown/all` cannot stop Core
     children. Re-upgrade orphan sweep stops them. Disclosed downgrade
     exception, not T2 (Decision 9, `261202-feat-ws-holder-pipe-consumers-go-core-cutover`).
   - **(2295)=a, 2026-12-05:** `web_research_only` workers stay on the `0.55.x`
     patch line for `0.55.1`. A persisted direct worker resumed on `0.55.0`
     keeps read-only authority and scratch CWD but loses WS/MCP isolation;
     accepted residual risk to avoid a T3 lock-out.
   - **(2518), 2026-12-06:** purely cosmetic Companion/Avatar surfaces (VRM pack
     metadata, Clip V2, Rig Studio formats, scenery) cap at T1, never a T3
     blocker, when they cannot crash the daemon or corrupt core MCP, session,
     worktree, or whiteboard stores. Keep 0.55.0/0.55.1 clips loading and
     parsers forward-tolerant. Clone note `policy.cosmetic-avatar-max-t1`.
   - **(3794)=b, 2026-12-13:** Core/PTY holder `live/` namespace (row 53) ships
     in a patch, forward T0. Same-root `v0.55.7 -> v0.55.6` rollback accepts:
     (1) `live/` Core and PTY children invisible, agents relaunched, originals
     orphaned; (2) running `live/` exec rows lost, still lost after re-upgrade;
     (3) old `/shutdown/all` cannot stop `live/` holders. Re-upgrade sweep stops
     orphans. Disclosed downgrade exception, not T2.

2. **T3 requires a minor bump and explicit owner approval.** Raise the affected
   protocol or store schema where that enforces the boundary. Verify the old
   side actually refuses before damaging writes; merely adding a schema number
   to a reader that ignores it does not protect data.
3. **Minor-bump work uses a track branch.** Keep T3/minor-bump changes off
   `develop` on `track/<minor>` while the current minor line still needs T0–T2
   patch releases, so `develop` remains patch-releasable. Keep `track/<minor>`
   separate from the frozen `release/<version>` shipping cut; integrate it into
   `develop` only when the owner approves advancing to that minor release. Push
   `track/*` and `develop` immediately after landing commits or merges.
4. **T4 never ships.** Add migration in the new reader so old data remains
   readable, then grade its effect on the old side as T3 or below.
5. **The daemon judges skew.** The planned mechanism records each session's
   hello version. A minor mismatch gets a strong update notice in tool results
   and the workflow manual, plus a dashboard badge; a patch difference gets a
   quiet badge. Sessions may continue only where calls and stores meet the
   chosen tier; a notice does not waive a T3 refusal. Inspection uses `/health`
   or existing hello information, with no direct-execution fallback or daemon
   startup just to obtain a version.
6. **A daemon replacement refreshes the tool list.** The planned mechanism
   sends `tools/list_changed` first, with forced reconnect where a host ignores
   it. The planned Claude mod watchdog also reacts to version and content
   changes. Legacy calls still need a compatible handler.

## Enforcement State

Existing connection refusals are cited above. `SameMinor` compares version
components, not compatibility tiers (`wsdashboard/version.go:51–61`). This
change updates its explanatory comment only; runtime enforcement is unchanged.

Ticket `261112-feat-ws-mixed-version-compat-guards` tracks remaining mechanisms:
legacy tool-surface checks, shared-store guards, per-session skew notices and
badges, and tool-list refresh. Its older tier labels and decisions need a
separate re-grade under this policy. In particular, cross-minor notices cannot
replace a T3 refusal while an old writer can irrecoverably drop new fields.
The discussion record and release review remain the checks for a change's
source-backed tier until those mechanisms land.
