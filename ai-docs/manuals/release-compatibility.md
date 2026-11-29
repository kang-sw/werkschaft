---
summary: Required when a change touches a cross-version surface (MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, config/rsrc manifest field) - directional T0–T4 tiers, source-backed scenarios, and release rules
---

# Release Compatibility

Several ws versions run on one machine at once: Claude and Codex each
install their own plugin copy and update on their own schedule. Decide a
change's compatibility tier during discussion and record it in the ticket's
`## Decisions`; release confirms that decision against the implementation.

## How Versions Meet

- **One daemon per cache root.** Python launchers and holders connect to the
  dashboard daemon; starting or replacing it is the executable lifecycle
  exception. Newer numeric cores win. Equal cores keep the healthy daemon
  regardless of suffix, build time or content, unless LAN mode changes or an
  explicit `daemon-start --replace` requests one swap (`wsdashboard/ensure.go`,
  `keepRunning` and `Ensure`).
- **Daemon-owned playbooks, plugin-owned skills.** The daemon serves its
  embedded package's playbooks, manifests and includes, selecting wsflow from
  `WS_MCP_NAMESPACE` and ws otherwise. Caller `WS_RSRC_ROOT` no longer selects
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
  session" error and logs it once (`agents-plugin/bin/ws-mcp-launcher.py`,
  `DaemonNewerMinor`).
- **Reconnect is not compatibility negotiation.** The launcher replays
  initialization, not sent requests or tool discovery
  (`agents-plugin/bin/ws-mcp-launcher.py`, `StdioProxy`).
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

The current dispatcher refuses unknown tools (`mcp/server_dispatch.go:1662`),
and the argument precheck refuses missing required or undeclared top-level
arguments (`mcp/tool_arguments.go:65–128`). Thus discovery refresh or a migration
hint is not a behavior-preserving alias. These are wire-call refusals; they
perform no handler write, and reopening does not restore the old call.

## Scenario Sheet

Each verdict is limited to the path described. “Reopen” means reopening with
the new version, not reconnecting the transport.

| # | Situation and direction | Reads/writes and reopen result | Grade and evidence |
|---|---|---|---|
| 1 | A plugin updates a patch; another session uses old skill text against the new daemon | The old caller sends legacy tool or argument names and the new dispatcher checks them. A precheck or unknown-tool refusal writes nothing. Reopening cannot restore a removed call | T0 when the old call still works. T3 for removal without a working alias. `mcp/server_dispatch.go`, `mcp/tool_arguments.go` |
| 2 | A 0.51 Pi caller meets the 0.52 retirement boundary, or the operator rolls back to a matched v0.51.2 plugin and daemon | The 0.52 daemon archives retained Pi history and reconstructs it after rollback; older execution boundaries remain refused. | T3 for the minor and execution boundaries. T2 for pruning history archived by 0.52, because it reconstructs that history from the retained copy. T0 for the pending deletion table, which v0.51.2 ignores. v0.51.2 `agents-plugin/bin/ws-mcp-launcher.py:1882–1890` and `wsdashboard/registry.go:386–425,461–472`; current `wsdashboard/proxy.go:250–275`, `mcp/server_harness.go:155–174`, `mcp/pi_tools.go:15–59`, `wsagent/pi_history_archive.go:28–119,146–183,235–369`, `wslive/ring_store.go:588–625`, `wsagent/runner_startup.go:98–99,129–144`, `wsdashboard/registry.go:386–425`, `wsagent/pi_history_purge.go:35–97`, `wsmeta/pi_history.go:8–46`, `wsdashboard/railworktreedelete.go:603–631` |
| 3 | Another harness replaces the daemon mid-session | The launcher forwards old requests to the successor; already-sent calls fail with unknown outcome and are not replayed. A handler may already have written data, so reconnect proves no rollback or reopen recovery. Discovery refresh alone says nothing about those writes | No standalone tier for replacement: grade each call/store path. Compatible discovery can be T0/T1 only under the mapping above; removed calls are T3. `agents-plugin/bin/ws-mcp-launcher.py:1473–1481,1642–1683`, row 1 |
| 4 | Old plugin connects across a minor/protocol boundary | The daemon reads its hello and refuses before handing it to the session handler. No session/store write on this path; reopening stored data is not a remedy for connection refusal | T3. `wsdashboard/proxy.go:232–254` |
| 4a | A newer-minor starter (dev rebuild, upgraded plugin, Werkschaft) replaces a previous-minor daemon | Ensure drains any older numeric core, never a newer one. The previous-minor launcher then finds a healthy newer-minor daemon. It sends no hello, writes nothing, and starts nothing. From 0.50.6 it errors each MCP request at once, logs once, and exits a CLI call non-zero at once; it reconnects if a same-minor daemon returns. Reopen does not apply: no data is touched | T0 behaviour over the row 4 boundary; recovery is the updated plugin plus a session restart. `wsdashboard/ensure.go:210–217`, `agents-plugin-tool/desktop/src/daemon.rs` (`replacement`:100–107, `connect_with`:192–225, `launch`:309–361), `agents-plugin/bin/ws-mcp-launcher.py:1530,1773–1776,1831–1843,1904–1905,1988–1990,2003,2116–2118` |
| 5 | Equal numeric core, different release/dev build | Ordinary connection retains the healthy daemon regardless of suffix, build time or hash. Explicit replacement and LAN changes still use authenticated drain. Selection is not a shared-data writer; reopening cannot establish handler compatibility | No independent grade from the version label; grade the content change. `wsdashboard/ensure.go`, `keepRunning` and `Ensure` |
| 6 | Local source changes without a version change | The launcher reads source stat metadata, including embedded assets, into its fingerprint. Drift is advisory while a compatible runtime exists; reuse retains the old source stamp. No shared-store write or recovery path changes | No standalone tier; grade any explicitly selected build's content. `agents-plugin/bin/ws-mcp-launcher.py`, `local_devenv_source_fingerprint` and `main` |
| 7 | New tracker event reaches an older reader on another machine | The new writer appends an event; the older domain reader flags its unknown type in a derived view without rewriting the event. New reopen reads and replays retained events; restoration of a particular new value is unverified until its new handler and intervening writes are traced | T1 for this read-only unknown-event display, not an automatic T2/T3 event rule. `wstracker/check.go:1471–1473`, `wstracker/replay.go:263–294`, `wsledger/store.go:725–763,1455–1472`, `wstracker/tracker.go:33–64` |
| 8 | New optional memo fields meet the current writer, which does not know them | The newer side writes extra root/item fields in schema 1; the current side reads raw maps and edits known memo text while preserving extras. New reopen still has those raw fields; no lost field needs reconstruction | T0 for those additions. `wsdashboard/memos.go:23–50,67–85`; preservation fixture: `wsdashboard/memos_test.go:22–42` |
| 9 | A newer memo schema meets the current writer | The newer side writes schema 2; the current reader projects known memo fields but save refuses before writing. New reopen sees the unchanged file | T3 write boundary, even though reads remain possible. `wsdashboard/memos.go:67–72`, `wsdashboard/memos_test.go:44–58` |
| 10 | A new field in `registration.json` meets a struct-only older writer | The newer side writes an unknown field; the current-style reader drops it during struct decode, and the writer replaces the whole JSON file. New reopen reads the replacement, not the lost bytes; this path provides no recovery | Not T2 and not patch-safe as-is: preserve unknown fields or enforce a T3 boundary. `wsdashboard/registry.go:75–140,236–254,280–316`, `wsstate/replace_file_unix.go:7–12`, `wsstate/replace_file_windows.go:13–32` |
| 11 | New config-manifest field or newer whiteboard folder schema meets the current reader | The newer side writes the manifest/folder; the current reader refuses unknown manifest fields or unsupported folder schema before normal use. No rewrite in these checks; new reopen retains the original bytes, but does not unblock the old reader | T3 read boundary. `mcp/config_manifest.go:172–185`, `wswhiteboard/folders.go:231–246` |
| 12 | A daemon without the `/mcp/session` route (v0.50.2 and earlier) rejoins a held hosted lead that a route-serving daemon started over HTTP MCP | The lead posts its token to `/mcp/session`, which the old daemon answers `401 login_required`; Claude keeps reporting the server connected, so the old daemon's MCP recovery never restarts it and the lead's ws tools fail until the process restarts. The old daemon keeps the record's unknown `mcp_*` members and writes nothing new; a new daemon's rejoin restores the token, or forgets it when another holder restarted the process. No data loss; reopening with the new version recovers fully. Arises only on a downgrade to a route-less build (an older ws-mcp never replaces a newer daemon), never on a forward update: a same-port rejoin restores the token and a moved port restarts the lead at its first idle point | Accepted downgrade-only functional degradation, patch-safe (owner (92)=a, 2026-11-18). `wsagent/runner_process.go` 322–340; v0.50.2 `localhost_auth.go` 150, `daemon.go` 753; `wsdashboard/ensure.go` 100–102 |
| 13 | A released config key or enum value is replaced by a later release (v0.51.0 `dashboard.companion_mode` off/visual/full and the director values `sidecar`/`lead-tool`, replaced by `dashboard.companion_enabled` and `rules`/`agent`) | The legacy key remains declared and locked rewrites update both keys; removed director values normalize to `rules`, while older readers ignore new keys. | T0 for the old calls, the old reader's mode and a stored legacy value; T1 for the unknown director value `agent` on a 0.51.0 reader. Without the alias, T3. `wsdashboard/companion_legacy.go`, `wsconfig/override_compat.go`, `wsconfig/resolver.go` (`setOverrideInFileRMW`, `deleteOverrideInFile`), `wsconfig/global.go` (`loadGlobalConfig`), `mcp/config_legacy.go`; v0.51.0 `mcp/dashboard_settings_config.go` `dashboardCompanionConfig` (reads the stored mode, default off), `wsdashboard/assets/dashboard-lifecycle.js` `shCompanionConfigure`; tests `mcp/dashboard_companion_compat_test.go` |
| 14 | (Historical — retired in `(1777)=a`, see row 19) A legacy 2D `ws-companion/v1` pack used optional closed-eye raster keys (`closedL`/`closedR`) against an older 2D-capable dashboard | The older 2D validator ignored unknown eye keys and collected only known rasters; zip install refused files outside that set, so plain `closedL`/`closedR` failed while registering each plate under `head.mouths` as `eyeclosed-*` let older 2D builds install the pack and ignore the extra mouth. Hand-placed directories read by file list only; no data was rewritten. The 2D schema (`ws-companion/v1`), built-in `default` pack, and closed-eye symbols were retired in `(1777)=a` (`450edf53`) | Historical T3 for the plain key (refused write); T1 with `head.mouths` registration. Pre-retirement (`77d7f2a5`): `wsdashboard/companion_pack_schema.go` (`companionEyeAssets`, `head` mouths loop), `wsdashboard/companion_pack_zip.go` ("file is not referenced by pack.json"), `wsdashboard/companion_pack_store.go` (`loadCompanionPack`), `companion_pack_install_test.go` (`TestCompanionPackInstallClosedEyePlates`). Superseded by row 19 |
| 15 | A v0.51.0 or v0.51.1 launcher starts the retained v0.51.2 build after daemon absence | The launcher reads `last-running-executable.json`, then starts the recorded build synchronously while holding `launcher-start.lock`. The new starter leaves lock ownership with the launcher and prepares a successor before drain when replacing an incumbent. The daemon writes the same executable record shape for later restarts | T0. v0.51.0 `agents-plugin/bin/ws-mcp-launcher.py:1071–1091,1752–1764,1783–1806,1847–1877`, v0.51.1 `agents-plugin/bin/ws-mcp-launcher.py:1072–1092,1753–1765,1784–1807,1848–1878`. `agents-plugin-tool/cmd/ws-mcp/proxy.go:545–570`, `wsdashboard/ensure.go:162–171,198–205`, `wsdashboard/running_executable.go:12–20,38–42` |
| 16 | A v0.51.2 launcher starts a retained v0.51.0 or v0.51.1 build | The launcher holds the same lock and uses the existing `daemon-start` arguments. The added ownership marker is an environment variable. The older binary ignores it and leaves the lock with the plain starter's parent. Later restarts read the same record shape | T0. `agents-plugin/bin/ws-mcp-launcher.py:1072–1092,1784–1808,1850–1880`. v0.51.0 `agents-plugin-tool/cmd/ws-mcp/proxy.go:407–414,469–477` and v0.51.1 `agents-plugin-tool/cmd/ws-mcp/proxy.go:422–429,484–492`. Both tags use `wsdashboard/ensure.go:161–173` and write the schema 1 record via `wsdashboard/running_executable.go:12–20,38–42` |
| 17 | Daemon metadata switches to `metadata.sqlite` via one-time cutover, then a same-root downgrade to a pre-cutover binary runs and later re-upgrades | Under `dashboard.lock`, cutover atomically imports legacy bundles into SQLite, fences invalid permissions, disabled hiring, open support/child records, and tracker hooks, then routes direct calls via `/meta/*`. Downgraded binaries block fresh starts, hiring, hooks, and fenced writes; surviving holders may reattach, but stale old-side edits can be pruned or replayed. Re-upgrade restores SQLite and discards old-side edits (no T2 promise). | Patch-shipped under owner exception `(2125)=a` (2026-11-22) and `(2137)=b`; `wsmeta/cutover.go`, `wsmeta/capture.go`, `wsmeta/import.go`, `wsdashboard/daemon_start.go`, `wsdashboard/daemon_runtime.go`, `wsdashboard/meta_routes.go`, `wsagent/runner_meta.go`, `wsagent/support.go`, `wstrackerhook/runner.go`, `mcp/meta_client.go`; pre-cutover `b118102ab` `wsagent/permission_store.go`, `wsagent/profile.go`, `mcp/tracker_support.go`, `wsdashboard/registry.go`, `wsdashboard/session_hire.go`, `wstrackerhook/config.go` |
| 18 | A VRM pack carrying the new optional `pack.json` keys (`actions`, `sentinels`, `calibration`, `props`) and a `clips/` directory meets an older daemon | The older validator ignores the unknown manifest keys and reads only the flat files it lists, so the pack loads, serves and renders with its legacy `animations`. It never lists `clips/`, so the clip files are not read. A Studio write updates only `pack.json` and `clips/<key>.*` with a handle-relative pinned write, keeping the other manifest keys and their bytes. A clipless pack keeps its pre-change revision. Residual: on a downgraded daemon, a same-ID zip re-upload of a Studio-authored local pack replaces the directory and drops `clips/` and the new keys. The new daemon refuses that re-upload. Arises only on a downgrade | T0 for the read path; accepted downgrade-only data-loss residual on the same-ID zip re-upload, patch-safe (owner (1786)=a, 2026-11-28). Old read path (at `090ad7b06`): `wsdashboard/companion_pack_vrm.go:63-81` (`validateCompanionVRMManifest` binds only its known keys), `wsdashboard/companion_pack_schema.go:169-187` (`companionObject.field`/`fields` skip absent and unknown keys), `wsdashboard/companion_pack_store.go:277-335` (`loadCompanionPackWithValidator` reads `pack.json` plus the validator's flat `files` only). New: `wsdashboard/companion_pack_clips.go` (`parseCompanionClipCatalog`, `companionPackRevision`, `loadCompanionLocalClips`), `wsdashboard/companion_pack_clip_routes.go` (`editPack`), `wsdashboard/companion_pack_install.go` (Studio-authored refusal); tests `companion_pack_clips_test.go`, `companion_pack_clip_routes_test.go` |
| 19 | Legacy 2D companion packs (`ws-companion/v1`) are retired in favor of VRM-only (`ws-companion-vrm/v1`), changing `dashboard.companion_pack` default (`"default"` -> `""`) and pattern (`^[a-z0-9][a-z0-9_-]{0,63}$` -> `^([a-z0-9][a-z0-9_-]{0,63})?$`), and marking the six 2D wardrobe keys deprecated in Settings (`(1777)=a`) | Existing defaults and legacy IDs remain valid; unmatched packs degrade to an empty rail. Local scans skip `ws-companion/v1` without deleting files, and imports reject it before disk writes. Legacy keys stay declared for old calls but are deprecated and hidden. On downgrade, unset/empty values fall back to the old default without rewriting, and old directories remain readable. | T0 for config compatibility and legacy key retention; T1 for legacy 2D local-pack display degradation to empty-state (patch-safe, owner `(1777)=a`, 2026-11-28). Manifests: `agents-plugin/dashboard-config-manifest.json:97-151`, `agents-plugin-wsflow/dashboard-config-manifest.json:97-151`, `wsdashboard/assets/dashboard-settings-catalog.json:79-84`. Config fallback (both old and new): `mcp/dashboard_settings_config.go:250-273` (`resolved` falls back to `entry.Default` when `Validate` rejects an override). Local-scan skip and zip rejection: `wsdashboard/companion_pack_store.go:190-200`, `wsdashboard/companion_pack_schema.go:17-20,66-70`; tests `companion_pack_store_test.go`, `companion_pack_install_routes_test.go`, `companion_pack_source_routes_test.go`, `companion_settings_browser_test.go` (`TestCompanionEmptyStateBrowser`) |
| 20 | `agent.tier_routing` may also be stored in the project file (`config.tune scope:"project"`, whole value replaces the global one) and, in the project value only, carries a `bare` map that re-points bare sizes (`{"bare":{"large":"claude.large"}}`), and an `agents.tier` write whose backend names another harness than its own bucket is refused (`(1705)=a`) | Project routing may replace the global value and may alias bare sizes; older readers ignore additive routing metadata, while mismatched harness backends are refused. | T0 for stored data, the older reader, and old calls (the project value is an unknown addition; every write preserves it). The new `agents.tier` refusal is a caller-visible validation change on a mapping `agent.spawn` ignored, not a removed call or argument. `wsconfig/tier_routing.go:889-913` (`LoadTierRoutingScoped`; the older loader, `2b3307fc4:wsconfig/tier_routing.go:721-750`, read `loadGlobalConfig` alone), `wsconfig/tier_routing_scope.go:9-46` (`TierRoutingStored`, `LoadTierRoutingStored`: one scope's own stored value, for the dashboard editor), `wsconfigservice/catalog.go:139-171` (`scopeReason`/`scopeMayResolve`/`projectStored`: a global-only structured, editable rule flagged `ProjectStored` (`agent.tier_routing`) is also settable at project scope), `wsdashboard/config_routes.go:503-560` (`handleTierRouting`: GET and preview read `scope`, default `global`; a stale revision answers 409 `stale_revision`, `config_routes.go:100`), `mcp/dashboard_tier_routing.go:19-23,157-314` (`dashboardTierView.Scope`: an additive view field, always written; a reader without scopes ignores it and means global, and the project-only `project_override` is `omitempty`), `wsconfig/config.go:36-48` (`StructuredOverrides` member), `wsconfig/config.go:859-870` (`updateConfigFileBeforeReplace` decode-mutate-encode with `preserveConfigMembers`, `wsconfig/preserve.go:14`), `wsconfig/tier_routing.go` (`TierRouting.Bare`, `ValidateTierRoutingScope`, `resolveBare`, and the bare fallthrough in `walk`), `wsconfig/tier_slot_backend.go` (`resolveSlotBackend`, `ownSlotBackend`, `normalizeOwnSlot`), `wsconfig/snapshot.go` (`InspectTier`), `wsconfig/config.go:398,440-443,498,544`, `wsagent/agent_tools.go:670-680` (`harnessSlot`), `mcp/config_registry.go:521-535` (scope enum), `mcp/config_tier_routing.go:103`; tests `wsconfig/tier_routing_test.go` (`TestLoadTierGraphProjectReplacesGlobalAndKeepsLegacyTokensOnAParseError`), `wsconfig/tier_routing_bare_test.go`, `wsconfig/tier_slot_normalize_test.go`, `mcp/config_tier_routing_bare_test.go`, `wsdashboard/config_routes_legacy_slot_test.go`, `wsconfig/config_test.go` (`TestSetAgentsTierForHarnessSlotBackend`, `TestResolveAgentTierForHarnessReportsTheLaunchedHarness`), `mcp/config_tier_routing_project_test.go`, `wsagent/agent_tier_project_scope_test.go` |
| 21 | `ws/daemon.highlight` gains optional hybrid-tutorial fields (`interaction`, `next_label`, `after_click_message`, `off_target_message`, `next_prep_message`, `finish_label`, `is_final`, `steps[]`), the `guide.highlight` bridge op carries them, and `ws/daemon.monitor` accepts the opt-in events `guide_step` and `guide_finished` (`(1803)`, 2026-11-29) | Older readers ignore the optional tutorial fields and events; existing highlight and monitor behavior remains unchanged unless the new opt-in events are used. | T0 (patch-safe, owner `(1803)`, 2026-11-29). Request and bridge fields: `wsdashboard/daemon_guide.go`, `wsdashboard/daemon_guide_steps.go`; monitor events and clamps: `wsdashboard/daemon_guide_monitor.go`; MCP schema and parsing: `mcp/daemon_guide.go`, `mcp/daemon_guide_steps.go`; client script: `wsdashboard/assets/dashboard-daemon-guide-steps.js`; tests `daemon_guide_steps_test.go` (`TestDaemonHighlightSingleStepParamsAreUnchanged`, `TestGuideMonitorScriptEventsAreOptInAndStructural`), `mcp/daemon_guide_steps_test.go` (`TestDaemonHighlightLegacyArgsUnchanged`) |
| 22 | `git.merge`'s source-file size warning moves from lines (`git.merge_size_soft_lines` 1000 / `git.merge_size_hard_lines` 2000, `.gitattributes` `ws-size-guard=<N>`) to bytes (`git.merge_size_soft_bytes` 40960 / `git.merge_size_hard_bytes` 81920, `.gitattributes` `ws-size-guard-bytes=<N>[K\|KiB]`), owner `(1720)=a` | New readers use byte thresholds while preserving old line keys and attributes; malformed values retain the existing skip behavior. | T0: the older reader ignores the additions and nothing is rewritten, and the new binary reads old config/attributes unchanged. The advisory never fails or blocks a merge. `mcp/git_merge_size.go:20-73` (key declarations, `gitMergeSizeKeys`), `:99-117` (`resolveMergeSizeGuard` reads bytes only), `:134-260` (`mergeSizeWarnings`), `mcp/git_merge_size_git.go:48-82` (`resolveSizeRule`), `:85-110` (`parseSizeGuardValue`), `:180-205` (`mergeSizeBlobSizes`), `mcp/server_config.go:38-42` (builtin defaults), `wsconfig/scope.go:243-247,378-382`, `mcp/config_manifest.go:49` (`git.` reserved), `wsdashboard/assets/dashboard-settings-catalog.json:40-44`; older reader `wsconfig/config.go:37-40` (`Overrides`); tests `mcp/git_merge_size_test.go`, `mcp/git_merge_size_bytes_test.go` (`TestMergeSizeByteGuardDefaults`, `TestMergeSizeAttributeOverrides`, `TestMergeSizeLegacyLineAttribute`, `TestGitMergeSizeConfigKeys`) |
| 23 | The dashboard context meter gains a click popover with an estimated active-context token breakdown donut (`(1719)=a`); `UsageContext` gains the optional `breakdown` member | Forward (older snapshot/ring -> new daemon): nothing is read from disk; the daemon folds ring records already in RAM (`RegisterRingObserver`, seeded at the ring's own one-time load), so old rings need no migration, and a ring with no byte telemetry (external adapters, pre-telemetry sessions) renders only the numeric summary plus a localized "breakdown unavailable" note. Backward (new daemon -> older binary): `breakdown` is attached to a render-time copy of the snapshot, never persisted and never accepted from adapters (an adapter-sent value is ignored and replaced); an older reader ignores the unknown member and the popover markup, and renders the meter exactly as before | T0 (additive JSON member, derived daemon-side). `wslive/ctxbreakdown.go:80` (`RegisterRingObserver(observeCtxBreakdown)`), `wslive/ctxbreakdown.go:98-117` (owner-token seed and drop, so a re-pin's accumulator survives the old ring's close), `wslive/ring_store.go:410` (seed at the ring's one-time lazy load), `wslive/ring_store.go:306` (drop on close), `wslive/snapshot.go:291-293` (`UsageContext.Breakdown`), `wslive/state.go:1646-1665` (`normalizeUsage` rebuilds `UsageContext` field by field, so an adapter-sent `breakdown` is never copied), `wsdashboard/pageview_ctxbreakdown.go:260-273` (`withCtxBreakdown` copy-on-write attach), `wsdashboard/page_reader.go:351` (attached after the page's ring read has seeded a cold pinned ring); tests `wslive/ctxbreakdown_test.go`, `wsdashboard/pageview_ctxbreakdown_test.go`, `ctx_breakdown_browser_test.go` |
| 24 | Antigravity (`agy`) gains swapless parallel multi-account slots: `account-slots.json` may now hold `harness:"agy"` rows (`managed:true`, `config_dir` = `<slots dir>/agy/<id>`, the slot home whose `.gemini` is the agy `--gemini-dir`) and `active["agy"]`; a hosted `agy acp` launch for a named slot appends `--gemini-dir <home>/.gemini` and sets `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`; the agy quota probe runs with `HOME`/`USERPROFILE` set to the active slot home; sessions of such a slot persist their id in the existing record field `account_slot_id` | Older registries preserve agy rows and active entries; an unsupported older binary falls back to the default Antigravity account for a record carrying an agy slot ID. | T0 for `account-slots.json` (additive rows and one more `active` key under the unchanged schema, preserved across an older rewrite); T1 residual when an older binary resumes a session whose `account_slot_id` names an agy slot (it falls back to the default Antigravity account, patch-safe and reversible by resuming on the newer binary). `wscred/account_slots.go:125-127` (`SupportedSlotHarness`), `wscred/account_slots.go:330-389` (`decodeAccountSlotsDocument` keeps every `active` and `slots` entry, `encode` keeps `schema_version`), `wscred/account_slots.go:630-639` (`ActiveSlots`), `wscred/slot_login_agy.go:14` (`AgyGeminiDir`), `wscred/slot_login_agy.go:46` (`AgySlotLoginSpec`), `wscred/slot_login_agy.go:85` (`agySlotAuthReady`), `wscred/slot_login_agy.go:109` (`RestrictAgySlotToken`), `wscred/slot_login.go:40-48,181-182` (login harnesses, modes, auth readiness), `wsagent/agy_slots.go:31,56,74` (`agyLaunchArgs`, `agyApplySlotEnv`, `agyLogDirFor`), `wsagent/agy.go:234,291` (env and argv wiring), `wsagent/account_slots.go:30-43` (`resolveAccountSlotConfigDir`, the older unsupported-harness fallback), `wsagent/record.go:108` (`account_slot_id,omitempty`), `wsdashboard/plan_usage_agy.go:212,266,278` (`syncAgySlotLocked`, `agyProbeEnv`, `saveAgyLocked` skipping non-default slots), `wsdashboard/account_slot_signin.go:631` (`completeAgySlotSignIn`); tests `wscred/account_slots_agy_test.go` (`TestAgySlotRegistryAndOldBinaryRoundTripT0`), `wsagent/agy_slots_test.go`, `wsdashboard/account_slots_agy_signin_test.go` |
| 25 | `conv.sessions` rows gain the optional JSON members `hosted` and `mailbox` (`"id:<reply-id>"`, emitted only for an active, hosted, listed session), `wsdashboard.ConvSessionsRequest` gains the in-process flag `CallerCompanion`, and a companion-work session may call and is advertised `conv.sessions` alone without `conv_history_access` (Companion Brain peer discovery) | Older readers ignore the optional response members. Companion-work is limited to `conv.sessions`; against an older server it falls back to `mailbox.lookup_peers`. | T0 (additive JSON members; role-authority change with no removed call or argument). `wsdashboard/conv_host.go:34-37` (`CallerCompanion`), `:54-57` (`Hosted`, `Mailbox`), `:579-580,612` (`unlisted` carried from `Session.Unlisted`), `:752-754` (companion skip), `:825-844` (row build and mailbox rule), `mcp/conv_tools.go:55-61` (`companionWorkConvCaller`), `:66-71` (`convToolListedFor`), `:77-96` (`convAccessRefusal`), `:305-308` (companion default `workspace` all), `:613-617` (text note), `mcp/server_inventory.go:152` (no-approval allowlist), `:349` (listing), `mcp/server_exec_cutover.go:40` (direct tools); untouched boundary `mcp/mailbox_tools.go:507-524`; tests `mcp/conv_tools_test.go` (`TestConvSessionsCompanionWorkNarrowAccess`, `TestConvSessionsNotGrantedToOtherCallers`, `TestConvSessionsOptedInLeadKeepsAllToolsAndMailboxFields`), `wsdashboard/conv_host_mailbox_test.go` |
| 26 | The OpenRouter voice model becomes selectable (`(1728)=a`..`(1730)=a`): new global key `dashboard.voice_openrouter_model` (same pattern as `dashboard.voice_model`, default empty), a `diarize` member on `VoiceModelCapability`, new `GET /api/voice/openrouter/models` (memory-only 10-minute catalog cache), and the OpenRouter default moves from `openai/whisper-1` to `openai/gpt-4o-transcribe` | Forward (old config -> new daemon): a missing key is empty, so OpenRouter resolves the legacy `dashboard.voice_model` only while the legacy backend is OpenRouter, else the new default; direct `openai_api`/`groq` never read the new key, so no slug collides. Backward (new config -> older binary): the key is one more `overrides` entry that an older reader never looks up and a rewrite preserves (it mutates only its own key in the loaded map); the older daemon serves its own embedded manifest and UI, so neither lists the key. An older dashboard against a new daemon ignores the `omitempty` `diarize` member and never calls the new route. A new dashboard against an older daemon gets `404 not_found` from the route and renders the built-in offline presets. Accepted residual: an OpenRouter user with no stored model sees transcription move from `openai/whisper-1` to `openai/gpt-4o-transcribe` after upgrading, and back after a downgrade | T0 (additive key, additive JSON, additive route; changed default only). `wsconfig/config.go:37-40` (`Overrides` map, additive), `wsconfig/resolver.go:339-348` (`setOverrideInFileRMW` writes only its key into the loaded map), `wsdashboard/voice_routes.go:118-126` (`modelForBackend` precedence), `wsdashboard/voice_routes.go:216,246` (route dispatch), `wsdashboard/voice_routes.go:271` (reads the key beside `VoiceModelKey` at `:270`), `wsdashboard/voice_openrouter_models.go:23` (new default), `:114-145` (TTL cache, no disk I/O, no entry cached when the caller's context is cancelled), `:156` (`/models?output_modalities=transcription`); tests `voice_openrouter_models_test.go`, `frontend-settings-voice.test.js` |

For tracker changes, append preserves earlier event bytes
(`wsledger/store.go:725–763`), and a new
open refreshes the ledger (`wsledger/store.go:319–336`) before tracker replay
(`wstracker/tracker.go:33–64`); a proposed T2 change must additionally trace the
specific value through the old write and the new handler's reconstruction.
Likewise, a new reader that rejects old history is T4 until a migration is
implemented and its old-data read path verified; no such change is approved by
this sheet.

## Release Rules

1. **Patches may carry T0–T2.** Retain legacy call behavior and cite any T2
   overwrite/reopen reconstruction before settling the tier. Whole-file loss
   without that reconstruction needs preservation or a T3 boundary.
   **Owner exception, 2026-11-20, (1855)=a:** the workers-under-holders
   surface ships as T2 in a patch. Conversation-parent convergence on re-upgrade
   retires the downgrade-fenced child into a wakeable sleeping record rather
   than restoring its pre-downgrade held state. An old-daemon downgrade beyond
   the 7-day `RegistryRetention` may irrecoverably lose that child's session
   history. The owner explicitly accepted both outcomes. T1 describes only
   the surviving fenced child row; it does not cover parent rewrites or pruning.
   See `261120-refactor-ws-agent-workers-under-holders` and the daemon replacement
   section of `ws-mcp.md` for the directional evidence and recovery guards.
   **Owner exception, 2026-11-22, (2125)=a (and (2137)=b):** the daemon
   metadata SQLite cutover ships in a patch with one-time legacy fences and no
   write-through. Once the completion marker commits, re-upgrade restores from
   `metadata.sqlite` alone and discards bundled-store edits made while
   downgraded (no T2 recovery promise). Same-root downgrade keeps the disclosed
   mixed-version prune, stale holder replay/orphan, `hire-proposals.json`
   replay, post-cutover nested-CLI hiring toggle, post-downgrade new support
   record, and fenced-child fresh-launch residuals documented in row 17 above
   and in `ws-mcp.md` under "Metadata lock/drain barrier and downgrade
   residuals".

2. **T3 requires a minor bump and explicit owner approval.** Raise the affected
   protocol or store schema where that enforces the boundary. Verify the old
   side actually refuses before damaging writes; merely adding a schema number
   to a reader that ignores it does not protect data.
3. **T4 never ships.** Add migration in the new reader so old data remains
   readable, then grade its effect on the old side as T3 or below.
4. **The daemon judges skew.** The planned mechanism records each session's
   hello version. A minor mismatch gets a strong update notice in tool results
   and the workflow manual, plus a dashboard badge; a patch difference gets a
   quiet badge. Sessions may continue only where calls and stores meet the
   chosen tier; a notice does not waive a T3 refusal. Inspection uses `/health`
   or existing hello information, with no direct-execution fallback or daemon
   startup just to obtain a version.
5. **A daemon replacement refreshes the tool list.** The planned mechanism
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
