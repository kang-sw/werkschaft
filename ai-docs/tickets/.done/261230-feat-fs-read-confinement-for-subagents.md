---
title: "호스티드 자식 서브에이전트 fs.* 읽기 경계 격리 및 agent.grant 안내 도입"
related:
  261230-feat-ws-fs-pipe-sandboxed-text-pipeline: parked future plugin that reuses this read-confinement layer
  261213-bug-exec-readonly-path-confinement: prior read-only exec reach boundary and refusal phrasing
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c96aad3e9c1bf4fe
sage-review-completeness-reviewed: c96aad3e9c1bf4fe
promoted: 2026-12-30
completed: 2026-12-30
---

# Confine Hosted Child Subagent fs.* Reads with Parent agent.grant Guidance

## Background

For ordinary callers, `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` (both
direct MCP calls and calls inside `ws/do` Code Mode) resolve relative paths
under the session root and clean absolute paths without a general worktree
read boundary (`agents-plugin-tool/internal/mcp/server_fs.go#L70-L110`,
`#L238-L245`). Rig Studio already uses a trusted hosted pack root and
`fsResolveRigStudioPath` to refuse escapes (`server_fs.go#L75-L100`,
`#L247-L276`). Existing `fsProtection` composes provider and native credential
protection with the daemon cache/state guard (`fs_cache_guard.go#L412-L468`).
Read-only `exec` already admits worktree paths, live `CurrentGrants().ReadRoots`,
sanctioned workflow artifacts, and `/dev/null`; its boundary checks launch
operands/flags and explicitly does not promise runtime protection against
recursive symlink traversal or later path swaps
(`agents-plugin-tool/internal/execjob/readonly_confine.go#L10-L23`, `#L63-L140`).
It directs children to ask their spawning parent for `ws/agent.grant extra_paths`.

Closing the accidental external-read gap in `fs.*` covers both direct and
`ws/do` reads without adding an interpreter or external dependencies. Zero
binary growth and off-mode response parity are implementation goals; neither
has been measured for this unimplemented feature.

## Decisions

- **(10754)=a — Reinforce `ws/do` + `fs.*` instead of building pure-Go `ws/bash`:** Close the accidental external-read gap directly inside `ws/fs.*` (which automatically covers `ws/do` Code Mode) with zero extra dependencies and zero binary bloat. *Rejected:* building pure-Go `ws/bash` Option B (`mvdan/sh`+`goawk`+`gojq`+custom `sed`, ~2.1 MiB) now, or pivoting immediately into OS-level `exec` sandboxing.
- **(10755)=a — Scope to hosted child subagents (`read-only` + `workdir-write`):** Enforce `fs.*` read confinement across `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` (both direct calls and `ws/do` inner calls) for hosted child subagents with `read-only` or `workdir-write` authority. Exclude top-level leads (`grantDescendant` forbids self-granting) and `full` authority. Reuse the exact read-reach set already proven by read-only `exec`: session/worktree root + parent-granted `CurrentGrants().ReadRoots` (`ws/agent.grant extra_paths`) + sanctioned `ws` workflow artifacts (`fsCacheGuard.execVerdict == CacheArtifact`: `review-paths`, `report-paths`, `prompt-paths`, `shared/docs`, `scratch/<id>` including `ws/do` spills, bound caller attachments/screenshots/imports). Out-of-reach reads emit a structured diagnostic naming the worktree/reach and instructing the child to ask its spawning parent for `agent.grant extra_paths`. *Rejected:* confining `read-only` children only; confining top-level leads.
- **(10756)=a — T0 opt-in staged rollout (`off | warn | enforce`, default `off`):** Ship disabled by default (`off`) with 3 explicit modes (`off | warn | enforce`) across session/project/repo/global scopes so single-session and project dogfooding can surface any legitimate external reads (e.g. `/tmp`, Playwright caches, sibling worktrees) before promoting to default-ON. *Rejected:* immediate default-ON `enforce`.
- **(10757)=a — Single focused core feature:** Keep this ticket strictly scoped to `fs.*` read confinement (`fs.read`, `fs.grep`, `fs.list`, `fs.glob` + `ws/do` integration); do not bundle `ws/fs.diff` or unrelated `fs.grep` cap changes (defer to separate tickets if needed). *Rejected:* bundling `ws/fs.diff`.

- **(10760), revised by (10789)=b — Config key and hidden v1 Settings surface:** Name the key `fs.read_confinement` (`off | warn | enforce`, default `off`, default scope `project`, allowed scopes `session | project | repo | global`, `NoAgentVisible: true`). Keep its Dashboard catalog row and translations behind a new hidden surface so v1 renders no visible Settings control while preserving `/api/config` live tuning, bidirectional catalog parity and config transfer/export. Supersedes the original literal catalog-omission clause of (10760). *Rejected:* backend registry exclusion that loses snapshot/transfer coverage; visible Settings exposure in v1; `fs.read_boundary_mode`.
- **(10761), revised by (10790)=a — Warning visibility, shape and aggregation:** In `warn`, allow the read with a keyed structured diagnostic block separate from the handler payload, naming external paths and advising `agent.grant extra_paths`; share the diagnostic shape/prefix with enforce refusals. Parent visibility means caller response plus existing transcript access / child escalation, explicitly superseding immediate automatic parent notification. In `ws/do`, retain all distinct external requested paths independently of `prepare_warning` within existing response budgets with explicit overflow reporting. *Rejected:* automatic parent push notification/event; daemon-log-only warnings; prefixed text retaining only the first external read.
- **(10762)=ok — `code.symbols` exclusion & symlink/handle-recheck parity:** Leave `code.symbols` path policy unchanged (it already enforces Git worktree confinement and rejects `.git`/nested repos in `fs_symbol_scope.go`), and apply the read-confinement check both before `Stat` (lexical + symlink-resolved path) and on opened handles/directory walks (`fsWalk`) to prevent symlink escapes from inside the worktree. *Rejected:* pre-`Stat`-only checks.
- **(10763)=ok — Compatibility tier & ledger entry:** T0 transparent vs baseline `v0.57.1` (default `off` preserves byte-for-byte behavior; older binaries ignore the additive opt-in key). Record Compat Ledger row `#154` in `ai-docs/manuals/release-compatibility.md` if the config key crosses the compatibility surface.
- **(10764)=ok — Ticket placement & branch:** Keep `261230-feat-fs-read-confinement-for-subagents` as the actionable ticket and `261230-feat-ws-fs-pipe-sandboxed-text-pipeline` parked in `idea/` on branch `docs/fs-read-confinement-tickets-261230`.

- **(10786) — Trusted connection identity for confined children:** Use authenticated connection/session-record state, the bound file-write session root, and live authority/grants to select the hosted child and its config. Caller-supplied `session_key` cannot select an exempt identity or widen reach; `hostedSessionEntry()` alone does not identify child workers. Preserve Rig Studio's stricter pack-root boundary. Auto-confirmed technical correction from the design review. *Rejected:* classifying children solely through `hostedSessionEntry()` or request arguments, which can miss the child or admit a lead-key bypass.
- **(10787) — Preserve internal Git ignore metadata reads:** Keep the worktree's own resolved `gitdir`/`commondir`/`info/exclude` lookup working without granting a user-readable external subtree or emitting user-path grant warnings for internal lookups. Bound upward `.gitignore` search to the admitted root. Credential and cache protections still apply. Auto-confirmed technical correction from the design review. *Rejected:* applying user-path reach indiscriminately to internal ignore metadata, which breaks linked-worktree ignore behavior; searching parents above an admitted root.
- **(10788) — Cover early-return image warnings:** Attach the warn-mode diagnostic to successful image reads as well as text/JSON/list/grep/glob replies, including the `readFSImage` early-return path. Auto-confirmed technical correction from the design review. *Rejected:* attaching warnings only at the final text response return, which drops image diagnostics.

- **(10784)=a — Fail-closed verification priority:** In enforce mode, refuse unverifiable opened-handle reads with a structured diagnostic. In warn mode, allow unavailable-handle reads with a verification warning. Reject invalid/empty authority for active confinement and return a diagnostic error when the mode cannot be resolved. Resolved off preserves legacy behavior; an absent key uses the declared off default. *Rejected:* reduced lexical/symlink fallback in enforce and off fallback on config errors.
- **(10785)=a — Partial skips with aggregate diagnostics:** In enforce, omit escaping entries during directory walks/listings with an aggregate diagnostic and refuse an explicitly requested external target. In warn, retain existing traversal/listing behavior and attach external-path warnings. Credential/cache denials stay unconditional and directory symlink no-follow traversal rules remain intact. *Rejected:* aborting the whole enforce walk at the first escaping entry; silent omission.

## Constraints

- Compatibility tier: T0 transparent (default `off` preserves existing behavior byte-for-byte; additive opt-in config key).
- Preserve existing `fsProtection` (provider and native credentials + protected daemon cache/state) unconditionally in all modes (`off`, `warn`, `enforce`); confinement only tightens reads outside the worktree/reach and never weakens `fsProtection`.
- Keep all sanctioned `ws` workflow artifact exemptions (`review-paths`, `report-paths`, `prompt-paths`, `shared/docs`, `scratch/<id>` incl. `ws/do` spills, bound caller attachments/screenshots/imports) intact so handoffs and `ws/do` spills never break.
- Config changes must take effect live via config-generation invalidation (no daemon restart or reconnect required), matching `prepare.mode`.
- Shipped refusal/warning messages must stay downstream-first (never cite devenv-only paths or rules).
- Matching manuals (read before editing matching paths):
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/mcp/config_registry*.go`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go)

- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Implementation Evidence

- Dispatch: direct reads and inner reads have separate admission predicates, then share `callFS`; inner calls use `callToolInternal` with `doInner: true` (`agents-plugin-tool/internal/mcp/server_dispatch.go#L384-L392`, `#L783`; `do_tool.go#L841-L855`). Text, JSON and image reads open separately; list, glob, grep and ignore-file reads also use guarded open paths (`server_fs_read.go#L34-L52`; `server_fs.go#L431-L449`; `server_fs_image.go#L49-L68`; `server_fs_walk.go#L182-L197`, `#L363-L393`, `#L552-L623`; `fs_gitignore.go#L362-L389`).
- Reach: `fsCacheGuard.execVerdict` maps outside, allowed artifact/exact file, and protected verdicts to `CacheOutside`, `CacheArtifact`, and `CacheProtected` (`agents-plugin-tool/internal/mcp/fs_cache_guard.go#L378-L391`). Existing exact-file allowances depend on caller binding and relation: imports require the own caller, attachments permit own/lineage callers, and screenshots have exact-file rules (`#L285-L327`). Exact-file grants do not permit enumeration and require regular opened files (`#L394-L409`). The live Explore owning-lead attachment exception is attached only to `fs.read`, not exec or directory reads (`server_fs.go#L106-L110`; `server_exec_hosted.go#L252-L265`; `server_fs_cache_guard_test.go#L661-L694`). These are existing protection facts, not a broader subtree grant.
- Identity and live grants: hosted child connections can have an empty `hostedSessionKey()`; `hostedSessionKeyRule` then leaves request keys unchanged (`agents-plugin-tool/internal/mcp/process_env.go#L662-L676`; `hosted_key.go#L16-L25`). `callFS` currently resolves root from caller arguments (`server_fs.go#L75-L91`). Trusted connection record and live file authority are available through the `curlAccessWhy` pattern (`curl.go#L59-L77`); `readOnlyAuthority` distinguishes only read-only from other authorities (`permission_gate.go#L35-L43`). Current root/authority/grants bindings are in `agents-plugin-tool/internal/wsfs/file_intent.go#L152-L175` and `agents-plugin-tool/internal/wsagent/mcp_session.go#L383-L408,#L471-L506`; `grantDescendant` rejects self and requires a strict non-lead descendant (`capability_grant.go#L112-L118`).
- Config precedent: `NoAgentVisible` means visible in the agentless catalog, not a Dashboard exclusion (`agents-plugin-tool/internal/mcp/config_registry.go#L94-L99`). Existing `prepare.mode` has four modes and session/project/global scopes; it excludes repo and appears in Dashboard Settings (`config_registry_tail.go#L245-L262`; `agents-plugin-tool/internal/wsconfig/scope.go#L508`; `dashboard_settings_ui_catalog_test.go#L308-L313`). The three modes, repo support and hidden Settings surface with a retained catalog row in (10760)/(10789)=b are the requested new contract. All registry entries currently feed the Dashboard config catalog (`dashboard_settings_config.go#L207`). Live generation precedent: `prepare_handler.go#L25-L82`, `server_dispatch_config.go#L54-L55`, `session_config_adapter.go#L27-L33`.
- Warning precedent: `appendPrepareWarning` adds a separate text content block on a successful response, preserving the handler value; `ws/do` retains the first successful inner prepare warning and appends it to the outer reply (`agents-plugin-tool/internal/mcp/prepare_warning.go#L5-L17`; `do_tool.go#L584`, `#L841-L855`; `prepare_gate_test.go#L99-L120`). Those paths do not send parent mail or define a typed diagnostic object; (10761)'s requested visibility must be verified rather than inferred from this precedent.
- Internal Git metadata: linked-worktree `.git` pointers lead to external `commondir` and common-directory `info/exclude` reads through the existing protection layer (`agents-plugin-tool/internal/mcp/fs_gitignore.go#L409-L443`, `#L362-L389`).
- Walk and symbol boundaries: `fsWalk` skips directory symlinks and checks opened directory paths; below-root failures can be skipped (`agents-plugin-tool/internal/mcp/server_fs_walk.go#L42-L154`). Handle-path lookup is platform-specific, and existing `CheckOpened` returns nil when no handle path is available (`fs_cache_guard.go#L454-L468`; `fs_handle_path_darwin.go`; `fs_handle_path_linux.go`; `fs_handle_path_windows.go`; `fs_handle_path_other.go`). `code.symbols` separately rejects out-of-worktree, `.git` and nested-repository paths (`fs_symbol_scope.go#L278-L320`).
- Existing regression anchors: `TestFSProjectionDirectAndInner`, `TestFSGlobRigStudioConfinementAndOmittedKey`, `TestFSJSONDocumentationAndDoParity`, `TestFSCacheGuardSymlinkEscapes`, `TestFSCacheGuardOpenedHandleReverification`, `TestFSCacheGuardExploreLeadRelation`, `TestFSNativeCredentials`, `TestPrepareProgressiveUnlock`, `TestAgentGrantServerReach`, `TestAgentGrantServerRevokeReach` (`agents-plugin-tool/internal/mcp/fs_projection_test.go`; `server_fs_search_test.go`; `server_fs_json_test.go`; `server_fs_cache_guard_test.go`; `server_fs_native_credential_test.go`; `prepare_gate_test.go`; `agent_grant_test.go`). Current revoke coverage targets fs writes and exec, not these new fs-read checks (`agent_grant_test.go#L151`). No feature tests were run during fact population. Ledger row 153 is the last existing row; literal `| 154 |` has no match in this checkout (`ai-docs/manuals/release-compatibility.md#L305-L307`).

## Prior Decisions

- 23e3a6279d (2026-12-29, commit): "resolvePrepareMode now passes warn through." — bearing: supports
- 261226-feat-code-symbols-tool-split-and-fixes (2026-12-26, commit 42ff651ab5): "fs.grep kind/match_in: handler-owned retired args (handlerOwnedArguments + fsGrepRetiredSymbolArgs) returning an error naming code.symbols" — bearing: constrains
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-25, commit 07a787d65e): "Relation is attached only to fs.read guards in callFS (guard.exploreLead), so fs.list/fs.grep/fs.glob and exec reach never see it; listings already hide fsGuardFile entries." — bearing: constrains
- 744913bc27 (2026-12-17, commit): "Rejected a separate binary attachment branch or subtree grant because it would widen the approved read surface" — bearing: constrains
- 261213-bug-exec-readonly-path-confinement (2026-12-13, commit 4132eb9062): "No filepath.Clean before physical resolution: the kernel resolves link/.. through the link target, Clean collapses it lexically" — bearing: constrains
- 261213-bug-fs-cache-root-deny-by-default-allowlist (2026-12-13, commit ad2430eb7f): "classify picks the longest matching root; on equal length a state root wins (more restrictive)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 covers fs dispatch/protection/walks, config registry/resolver, ws/do warnings and regression tests; agents-plugin-tool/internal/mcp/server_fs.go, fs_cache_guard.go, do_tool.go, config_registry.go; internal/wsconfig/scope.go. |
| scope.surface | cross-module | Hosted child authority/grants cross internal/wsagent and internal/wsfs into internal/mcp; mcp_session.go#L383-L408; file_intent.go#L152-L175. |
| scope.new_public_symbol | yes | New caller-visible config key fs.read_confinement and warning/refusal diagnostics per (10760)-(10761); no Go-source key matches under agents-plugin-tool at fact population. |
| scope.new_type_contract | yes | Three-mode config enum and scoped live resolution plus structured warning/refusal contract per (10755)-(10761). |
| scope.test_surface | existing | Extend fs_projection_test.go, server_fs_cache_guard_test.go, server_fs_native_credential_test.go, prepare_gate_test.go and agent_grant_test.go; new feature coverage is not present yet. |
| complexity.reuse_points | confirmed | callFS, fsProtection, fsCacheGuard.execVerdict, FileWriteSession.CurrentGrants, prepare warning and config generation paths cited in Implementation Evidence. |
| complexity.side_effect_risk | moderate | An enabled guard can refuse legitimate external reads or handoff artifacts; default off and live grants are required; fsCacheGuard exact-file and Explore exceptions have existing callers/tests. |
| risk.correctness | high | Direct/inner dispatch, lexical/resolved/opened paths, all four tools and live revocation must agree; server_fs.go#L127-L223; fs_cache_guard.go#L429-L498. |
| risk.fit | moderate | Existing prepare.mode differs in enum, repo support and UI presence; new hosted-child selection includes workdir-write, beyond readOnlyAuthority; preserve existing Rig Studio and exact-file policies. |
| risk.test | high | Existing grant revoke test lacks fs read coverage; text/JSON/image, walks, symlink swaps, authority matrix, live config and platform handle paths need new coverage per Phase 1. |
| risk.security_or_contract | high | New security boundary and additive T0 config/diagnostic surface; must retain credential/cache denials and caller-bound artifact rules in all modes. |

## Phases

### Phase 1: Enforce opt-in fs.* read confinement for hosted child subagents

Implement the target behavior as a single focused phase: hosted child
subagents with `read-only` or `workdir-write` authority use the shared read
reach of the session/worktree root, parent-granted `CurrentGrants().ReadRoots`,
and sanctioned workflow artifacts identified by
`fsCacheGuard.execVerdict == CacheArtifact`. Top-level leads and `full`
authority remain exempt. The same policy must cover direct MCP calls and inner
`ws/do` calls for `fs.read`, `fs.grep`, `fs.list`, and `fs.glob`.

Use the authenticated connection's child record, bound worktree root and live
file authority/grants for confinement and config resolution per (10786). A
caller-supplied lead or sibling `session_key` must not disable the guard or
widen the child's reach, and an empty `hostedSessionEntry()` must not exempt
hosted children. Preserve Rig Studio's stricter pack-root checks. Verify direct
and `ws/do` calls with omitted, own and substituted keys.

Preserve linked-worktree internal Git ignore metadata lookup per (10787),
including the worktree's own resolved `gitdir`/`commondir`/`info/exclude` reads
used by `fs_gitignore.go`, and bound upward `.gitignore` discovery to the
admitted root. Keep credential/cache checks active and do not turn internal
reads into an external user-path grant. Verify grep/glob ignore parity in a
linked worktree without extra path grants or spurious external-read warnings.
Cover the `readFSImage` early return in warn-mode diagnostics per (10788),
with a successful image read regression.

Use the settled config key `fs.read_confinement` (`off | warn | enforce`,
default `off`, default scope `project`, allowed scopes `session | project |
repo | global`, `NoAgentVisible: true`). Per (10760)/(10789)=b, keep the
Dashboard catalog row and translations behind a new hidden surface; render
no visible Settings control in v1. Preserve `/api/config` tuning, exact
bidirectional catalog parity and config transfer/export coverage. This
requires the matching hidden-surface handling and guard updates, including
`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`.

Implement (10761)/(10790)=a with keyed structured diagnostic data in a separate
response block, preserving successful handler payloads including images. Warn
allows external reads with path/grant guidance; enforce returns the same
diagnostic shape/prefix for refusals. Caller response plus existing transcript
access / child escalation satisfies parent visibility; no automatic parent
push notification/event is required. Within `ws/do`, aggregate all distinct
external requested paths independently of `prepare_warning`, respect existing
response budgets, and report overflow explicitly rather than silently dropping
later external paths.

Apply the failure matrix in (10784)=a: enforce refuses reads when an opened
handle cannot be verified; warn permits unavailable-handle reads with a
verification warning. Invalid/empty live authority refuses active confinement;
an unreadable/invalid mode returns a diagnostic error. A missing key resolves
to off, and resolved off preserves legacy behavior. Preserve existing
credential/cache protection in every mode.

Apply (10785)=a to directory results: enforce omits escaping entries with an
aggregate diagnostic and refuses an explicitly requested external target;
warn keeps existing traversal/listing behavior plus external-path warnings.
Preserve unconditional credential/cache denials and existing no-follow rules
for directory symlinks.

Leave `code.symbols` path policy unchanged. Check lexical and symlink-resolved
paths before `Stat`, then recheck opened handles and directory walks (`fsWalk`).
Record Compat Ledger row `#154` in
`ai-docs/manuals/release-compatibility.md`.

#### Verification

- Cover both direct MCP and `ws/do` calls across hosted child read-only/workdir-write, full and top-level lead exemptions, omitted/own/substituted session keys, all three modes, and live config/grant grant-revoke behavior. Include resolved-off payload parity and absent-key default behavior.
- Verify text/JSON/image reads and list/grep/glob, sanctioned artifact exact-file/lineage rules, Explore attachment ownership, Rig Studio boundaries, lexical/symlink/opened-handle escapes, and linked-worktree ignore parity without external grants or spurious internal Git metadata warnings.
- Inject unavailable handle paths, empty/invalid authority and config-resolution failures; assert the (10784) mode-specific result and diagnostic. Verify (10785) partial directory results with aggregate diagnostics, explicit-target refusal, warn behavior, and unchanged credential/cache denials and directory symlink traversal.
- Assert keyed diagnostics in separate response blocks for warn and enforce, including image early returns; multiple distinct external paths plus a concurrent prepare warning in one `ws/do` script must survive independently, with deduplication and explicit overflow reporting at the response budget. Caller response/transcript visibility is sufficient; no parent push event is expected.
- Extend `TestDashboardSettingsUICatalog` and `TestDashboardSettingsUICatalogSurface` for the new hidden surface, retained row/translations, no rendered Settings control, and preserved `/api/config` and transfer/export coverage. Run the `config-settings-ui.md` and `testing.md` guards. Use unit tests and targeted `-race` verification for touched live authority/config/grant synchronization paths, following the existing regression anchors above.

### Result (8353d71fae) - 2026-12-30

Hosted read-only and workdir-write children now share one admission check for
direct and `ws/do` calls to `fs.read`, `fs.list`, `fs.grep` and `fs.glob`.
Each call uses the authenticated child, bound root, live authority and
grants, and existing artifact rules. Silent Explore workers prove their
owner relationship for config lookup and keep their own attachment
identity. Rig Studio retains its pack boundary.

`fs.read_confinement` defaults to `off`. In `warn` and `enforce`, separate
diagnostics preserve results, including images, and report paths, overflow
and `agent.grant extra_paths` guidance. Enforced walks skip escaping entries
and reject explicit external requests. Linked worktrees can still read their
verified Git ignore metadata. The hidden catalog row retains live API tuning,
transfer and all 11 locales. Compatibility ledger row #154 records T0 against
`v0.57.1`.

Round 1 led to two repairs. Darwin verifies stored authority spelling and
identity without following replaced links. Opened-handle credential checks
reuse the resolved path and retain name, ancestor and identity checks.

- Final macOS checks passed 178 MCP tests (1,150 including subtests), 33
  dashboard credential tests, 80 targeted MCP race runs, `TestWindowsTestStaticGuards`
  and `TestTestwaitRatchet`. Linux passed `TestCommonCodeHasNoHarnessNameBranch` and 73
  MCP tests including distinct case-sensitive siblings. Darwin-only cases
  ran on macOS. The Windows-only import alias subtest was skipped.
- All 42 localization tests and 32 Settings and manifest tests passed,
  along with the frontend build, `npm run --prefix frontend verify`, package
  asset generation and `--check`, and `go vet ./...` for Darwin, Linux and
  Windows. Six optional browser cases were skipped in the frontend suites.
  No test, build or vet warnings. Four remote jobs each emitted one SSH
  transport warning.

#### Review and follow-ups

Four independent read-only reviewers recorded receipts in each round.
Round 1 covered `d91c6c922d..cfdd811120`. Fit and Test were clean.
Correctness and Performance each found one Important issue. Round 2
checked the repair delta `cfdd811120..8353d71fae` and recorded receipts
for the full candidate `d91c6c922d..8353d71fae`. It confirmed both repairs.
Correctness, Fit and Test were clean. Performance reported one new
Important issue. Neither round found a Critical issue.

The lead accepted these two follow-ups for closure.

- **Performance, Important** at `agents-plugin-tool/internal/mcp/fs_read_confinement.go:269`.
  On case-insensitive Darwin volumes, an absolute request whose capitalization
  differs from both the authority and stored spellings can repeat prefix
  checks for every entry in a large scan. Ordinary relative paths and matching
  spellings avoid that repeated work. Reuse the proven exact request prefix
  only for entries derived from a verified directory. Keep fresh physical
  path and handle checks for retargeted links.
- **Fit, Minor** at `agents-plugin-tool/internal/mcp/fs_read_diagnostic_test.go:61`.
  Remove four wording assertions while retaining the structural checks and
  the `agent.grant extra_paths` protocol token.
