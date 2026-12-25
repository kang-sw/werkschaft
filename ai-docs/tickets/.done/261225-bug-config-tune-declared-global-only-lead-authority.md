---
title: "config.tune 선언형 전역 전용(GlobalOnly) 키 리드 권한 강제 누락 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8b272d62abe74701
sage-review-completeness-reviewed: 8b272d62abe74701
completed: 2026-12-25
---

# Enforce RequiresLeadAuthority on GlobalOnly Declared config.tune Keys

## Background

Dogfood `#417` identified a local privilege-boundary gap in MCP `config.tune` for config keys registered through `declaredConfigKey.entry()` (`agents-plugin-tool/internal/mcp/config_manifest.go:446-466`).

- **Defect:** `declaredConfigKey.entry()` sets `NoAgentVisible: true`, `ResolverBacked: true`, and `Declared` (`config_manifest.go:462-464`), but never populates `RequiresLeadAuthority` (leaving it `false`). By contrast, every hand-written `wsconfig.GlobalOnly` registry row explicitly sets `RequiresLeadAuthority: true` or `wsconfig.GlobalOnly(...)` (`config_registry.go:361,383,437,465,491,521,552,580,610`; `config_registry_tail.go:39,63,77,91,105,118,138,151,173,222,276,286,299,318,335`; `config_tier_routing_badges.go:15`). Sibling unit tests assert `RequiresLeadAuthority` (`config_lock_profiles_test.go:16`, `keep_awake_config_test.go:54`, `git_search_test.go:225`, `agent_tools_test.go:736`), whereas `computer_use_test.go:169-174` only asserted `GlobalOnly`.
- **Affected declared `GlobalOnly` keys:**
  - `computer_use.gotto_hando_path` and `computer_use.gotto_hando_mirror_url` (`config_registry.go:349-350` via `computerUsePathKey.entry()` / `computerUseMirrorKey.entry()`, declared at `computer_use_config.go:5,11` and `wsconfig/computer_use.go:14-16`).
  - All `manifestGlobalOnlyKeys` (`dashboard_config.go:84-119`: weather x5, `DashboardLANKey`, mailbox undelivered, onboarding completed, `lang_seeded`, `dev_source_swap_enabled`, `companion_*` keys, audit caps x5, `ExtMailArchiveDBPathKey`).
  - `dashboard.harness_binary_claude`, `dashboard.harness_binary_codex`, and `dashboard.harness_binary_agy` (`wsagent/harness_binary.go:43-66,109`, registered into `manifestGlobalOnlyKeys` at `dashboard_config.go:108-113`).
- **Exposure:** `handleConfigTune` enforces `RequiresLeadAuthority` via `requireLeadSessionKey` (`server_dispatch_config.go:98-108` -> `server_sessions.go:346-360`). Meanwhile, `server_dispatch.go:319-352` runs `sessionToolAccess` / `roleAllowsTool` (`server_inventory.go:755-780`) only when `callerKey` resolves to a registered session (`server_dispatch.go:293-304,411-426`). On a non-hosted local MCP connection holding the loopback endpoint Bearer token (`proxy.go:198-209`), omitting `session_key` or sending an unregistered/unknown key bypasses `roleAllowsTool` and reaches `handleConfigTune` (`server_dispatch.go:637-638`) — or enters the same path via `ws/do` inner `ws.config_tune` (`do_tool.go:118-119,358-461,664-722`) — allowing a global-scope write (`wsconfig/resolver.go:188,265`) to `computer_use.gotto_hando_path` or `dashboard.harness_binary_*` pointing at an arbitrary executable (arbitrary code execution on the next Computer Use or harness launch; `gotto_hando_mirror_url` is partially mitigated by embedded SHA-256 at `computer_use_config.go:14`).
- **Runtime caller safety:** A read-only codebase audit across Go, skills/playbooks, `agents-plugin-tool/frontend/src`, and `agents-plugin-tool/desktop` confirmed zero non-test runtime callers write declared `GlobalOnly` keys through MCP `config.tune` without a lead key:
  - Dashboard UI, onboarding, Rig Studio, companion stage, weather, and voice settings all call HTTP `POST /api/config/set` or `/reset`, gated by `TrustedWrite` (`wsdashboard/config_routes.go:459-463`), not MCP `config.tune`.
  - Skills and playbooks (`rsrc/lead-tune/lead-tune.md`, `rsrc/wsflow-guide-config-tuning.md`, `rsrc/exec-locked-setup.md`) require a lead `session_key`.
  - Hosted-lead MCP connections autofill an omitted, null, or blank `session_key` with the connection's own key via `hostedSessionKeyRule` (`server_dispatch.go:222-227`, `hosted_key.go:22-66`) because `config.tune` declares `session_key` (`toolsot/04_config.d.ts:53-56`). In `ws/do`, blank inner `session_key` is autofilled from a non-blank outer key (`do_tool.go:118-119,722`).
- **Other `GlobalOnly` `config.tune` paths (grounded 2026-12-25):**
  - `agent.harness_instructions.*` is `GlobalOnly` by prefix (`wsconfig/scope.go:519-521`, `wsconfig/harness_instructions.go:28`) and `harnessInstructionsEntry` (`mcp/config_harness_instructions.go:3-7`) leaves `RequiresLeadAuthority` unset, but `handleConfigTune` refuses every `agent.harness_instructions.*` key before any write (`server_dispatch_config.go:157-159`); `wsconfig.ItemCompanionWorkBinding` is likewise refused outright (`server_dispatch_config.go:74-76`).
  - Every hand-written `configRegistry` row whose key is registered `GlobalOnly` (`wsconfig/scope.go:359,361,414-423`, `wsconfig/tier_routing*.go`, `wsconfig/companion_work.go:22`) sets `RequiresLeadAuthority` (`config_registry.go:352`; `config_registry_tail.go:68,83,100,110,130,148,159,270,281,291,310,326`; `config_tier_routing_badges.go:15`); `workflow.skeptical_posture` (`wsconfig/scope.go:147,414`) has no `configRegistry`/`extraDeclaredConfigKeys` row and is read only by `workflow_manual_render.go:120`.
  - The other `RequiresLeadAuthority` readers, `workflowPreferenceWriterTool` (`server_inventory.go:302-305`) and the lead-only tool switch (`server_schemas.go:142-144`), resolve through `configKeyEntryForTool`, which returns early for `config.tune` (`config_registry_lookup.go:86-87`), so setting the flag on declared entries changes only `handleConfigTune` gating (`server_dispatch_config.go:100-104`).

## Decisions

- `(7781)` **[technical, auto-confirmed]** Implement `#417` via a `ready/` bug ticket and `ticket-worker-elevated` (`large` tier, Security axis High) rather than a surgical delegate, because the fix spans >2 files (including `config_manifest.go`, dashboard companion tests, new regression/invariant tests, and the compatibility manual) and enforces a security/authority contract (`AGENTS.md` Delegation Gate).
- `(7800)` **[technical, auto-confirmed]** Set `RequiresLeadAuthority: wsconfig.GlobalOnly(k.Key)` generically inside `declaredConfigKey.entry()` (`agents-plugin-tool/internal/mcp/config_manifest.go:446-466`) rather than restricting the flag to executable-path keys or maintaining a per-key allowlist. This matches every hand-written `GlobalOnly` row, prevents future drift when new global-only manifest keys are added, and breaks zero non-test runtime callers (verified empirically).
  - `Rejected:` narrow `RequiresLeadAuthority` to executable-path keys (`computer_use.gotto_hando_path`, `dashboard.harness_binary_*`) only — leaves other `GlobalOnly` manifest keys inconsistent with hand-written rows and fragile against future executable/sensitive global keys.
  - `Rejected:` keep keyless `config.tune` permitted for declared keys and rely solely on `roleAllowsTool` — keyless and unknown-key local calls intentionally skip `roleAllowsTool` (`server_dispatch.go:319-352,411-426`).
- `(7801)` **[announced, auto-confirmed]** Compatibility tier is **T0** (`ai-docs/manuals/release-compatibility.md:88`: refusing a call for the caller's role authority, with tool, arguments, schema, and stored data unchanged and the refusal raised before any write, is a permission policy, not a removal: T0). The 8 narrow LLM-input-refusal guardrails (`release-compatibility.md:99-132`) do not apply. Add Scenario Sheet **Row 91** in `ai-docs/manuals/release-compatibility.md` (following Row 86 precedent; rows 85–90 are reserved in flight across `#375`, `#364`, `#320`, Slice 1, `#400`, and `wb-held-leak` — verify the highest row number before inserting at implementation/merge time).
- `(7802)` **[technical, auto-confirmed]** Update existing keyless `config.tune` unit tests that mutate declared `GlobalOnly` companion keys (`agents-plugin-tool/internal/mcp/dashboard_companion_compat_test.go` `tuneCompanion` helper/sites and `:157-158,:194,:339-341,:439`, plus `agents-plugin-tool/internal/mcp/dashboard_companion_test.go` `TestCompanionStdioHandoff` stdio `tune` helper `:319-335` and sites `:336-379`, plus any other keyless `mcp/*_test.go` callers uncovered by the full suite) to supply a registered lead `session_key` so existing enum/scope/persistence assertions continue testing their intended validation paths rather than failing on auth or passing vacuously on an auth error.
- `(7803)` **[technical, auto-confirmed]** Keep `#417` strictly scoped to `config.tune` / `declaredConfigKey.entry()`, its tests, and its compatibility/MCP docs. Do not widen this ticket to add handler-level `requireLeadSessionKey` checks to other lead-only MCP handlers (`handleGitMerge`, `tickets.index_init`, `tickets.sage_stamp`, `workflow_manual`, `workflow_state`); track that broader audit as a separate follow-up.
- `(7804)` **[technical, auto-confirmed]** Verify during implementation whether `workflow.skeptical_posture` (`wsconfig/scope.go:414`) is intentionally unexposed/unwritable via `config.tune`; do not expose it in `#417`. The new generic `GlobalOnly -> RequiresLeadAuthority` invariant test must cover every registered and manifest-declared `config.tune` entry (hand-written rows, `extraDeclaredConfigKeys`, and embedded manifests) and explicitly account for any unexposed `wsconfig` global-only keys if enumerating `wsconfig`.
- `(7805)` **[announced, auto-confirmed]** Ticket placement: `261225-bug-config-tune-declared-global-only-lead-authority` promoted to `ready/` on `ticket/develop/261225-bug-config-tune-declared-global-only-lead-authority` for `linear_docs` landing onto `develop` and priority `/lead-run` dispatch.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/computer_use_config.go)
- **No schema, tool-list, or HTTP-route changes:** `tools/list`, `config_registry_lookup.go:86-87`, `config_manifest.go:450` (`WriterTool: "config.tune"`), `workflowPreferenceWriterTool`, and `POST /api/config/set` (`TrustedWrite`) remain unchanged.
- **Preserve hosted-lead and `ws/do` autofill semantics:** Hosted-lead connections omitting `session_key` continue to succeed via `hostedSessionKeyRule` (`server_dispatch.go:222-227`, `hosted_key.go:22-66`), and `ws/do` continues to autofill blank inner `session_key` from a non-blank outer key (`do_tool.go:118-119,722`). Non-`GlobalOnly` declared keys (e.g., `dashboard.lead_idle_timeout`, `acme.*`, `dashboard.enabled`, `dashboard.port`) keep `RequiresLeadAuthority == false`.
- **Zero-write pre-handler refusal:** Any refused `config.tune` call must fail before mutating config files or resolver state.
- **Testing & static guards:** Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`, no new raw sleeps/timeouts, OS/CI parity); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- **Concurrent branch overlap:** Slice 1 (`impl/develop/share-clasp-chunk`) adds `code_index.*` rows to `config_registry*.go` (with `RequiresLeadAuthority` set explicitly). Expect at most a trivial merge or coordinate landing order on `develop`.

## Prior Decisions

- 260814-refactor-config-collapse-tuning-knobs-to-list-tune (2026-08-14, Decisions): "Authority gate survives the collapse. config.* stays lead-only via the prefix gate; global-only keys additionally require lead-key authority. Driven per-key by the registry's authority flag." — bearing: supports
- 260814-refactor-config-collapse-tuning-knobs-to-list-tune (2026-08-23, Result): "Authority derives from wsconfig.GlobalOnly, not a duplicated hardcoded list; gating table 4 (workflowPreferenceWriterTool) collapses into a derived view (Decision 6)." — bearing: supports
- 261002-feat-ws-config-adapter-schema-extension (2026-10-02, Decisions): "Schema extension, not a new scope layer. An adapter ships a declaration manifest of its own keys — key, type (integer with range, enum, string, boolean), default, default scope" — bearing: constrains
- 641d0cc6ea (2026-11-22, commit): "The registry entry carries Declared (a boolean declaredConfigKey with DefaultScope global), so config.tune validates true/false and the settings catalog projects Type boolean" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | mcp/config_manifest.go, mcp/dashboard_companion_compat_test.go, mcp/dashboard_companion_test.go, new mcp authority/invariant test, ai-docs/manuals/release-compatibility.md, ai-docs/manuals/ws-mcp.md |
| scope.surface | public-interface | MCP config.tune authority contract for declared GlobalOnly keys, server_dispatch_config.go:100-104; tool schema and tools/list unchanged |
| scope.new_public_symbol | no | one field set inside existing declaredConfigKey.entry() at config_manifest.go:446-466 |
| scope.new_type_contract | no | configKeyEntry shape unchanged, config_registry.go:102-108 |
| scope.test_surface | new-files | new authority/invariant test in internal/mcp plus edits to dashboard_companion_compat_test.go:99-110 and dashboard_companion_test.go:319-379 |
| complexity.reuse_points | confirmed | wsconfig.GlobalOnly at wsconfig/scope.go:519-525; requireLeadSessionKey at server_sessions.go:346-360; pattern config_tier_routing_badges.go:15 |
| complexity.side_effect_risk | moderate | keyless config.tune test callers of declared GlobalOnly keys start failing; hosted autofill and ws/do outer-key autofill must keep working |
| risk.correctness | moderate | refusal matrix spans direct, ws/do inner, hosted autofill, and unknown/delegate/leaf keys with zero-write proof |
| risk.fit | low | mirrors every hand-written GlobalOnly row, e.g. config_registry_tail.go:68 and config_tier_routing_badges.go:15 |
| risk.test | moderate | invariant must enumerate configRegistry, extraDeclaredConfigKeys, and manifestGlobalOnlyKeys since the dashboard manifest is launcher-loaded at dashboard_config.go:61-64; existing keyless tests need a registered lead key |
| risk.security_or_contract | high | closes keyless global write of executable paths computer_use.gotto_hando_path and dashboard.harness_binary_*; T0 refusal per release-compatibility.md:88 |

## Phases

### Phase 1: Enforce RequiresLeadAuthority on GlobalOnly declared config keys and add authority regression coverage

**Implementation:**
1. Update `declaredConfigKey.entry()` in `agents-plugin-tool/internal/mcp/config_manifest.go:446-466` to set:
   ```go
   RequiresLeadAuthority: wsconfig.GlobalOnly(k.Key),
   ```
   Verify all lookup and dispatch paths that resolve declared keys (`config_registry_lookup.go:106-116,124-151`, `config_manifest.go:512`, `server_dispatch_config.go:66-73,98-108`) preserve `RequiresLeadAuthority` without dropping or bypassing it.
2. Confirm `workflow.skeptical_posture` (`wsconfig/scope.go:414`) is unwritable via `config.tune` (unregistered in registry and manifests; grounded 2026-12-25: no `configRegistry`/`extraDeclaredConfigKeys` row, sole reader `workflow_manual_render.go:120`) and leave it unexposed.
3. Update existing keyless `config.tune` test helpers/call sites that mutate declared `GlobalOnly` keys so they pass a valid registered lead `session_key`:
   - `agents-plugin-tool/internal/mcp/dashboard_companion_compat_test.go` (`tuneCompanion` `:99-110` and call sites `:133..444`, ensuring enum/scope negative tests at `:157-158`, `:194`, `:339-341`, `:439` continue exercising enum/scope validation rather than failing or passing vacuously on the `session_key` gate).
   - `agents-plugin-tool/internal/mcp/dashboard_companion_test.go` (`TestCompanionStdioHandoff` stdio `tune` helper `:319-335` and sites `:336-379`).
   - Any additional keyless `config.tune` tests in `agents-plugin-tool/internal/mcp/*_test.go` uncovered by running the full package test suite.
4. Add focused regression and invariant tests in `agents-plugin-tool/internal/mcp/`:
   - **Direct `config.tune` negative refusal with zero-write proof:** verify keyless (omitted/blank `session_key`), unknown/unregistered `session_key`, registered `delegate` `session_key`, and registered `leaf` `session_key` calls targeting `computer_use.gotto_hando_path`, `computer_use.gotto_hando_mirror_url`, `dashboard.harness_binary_codex`, and a representative `manifestGlobalOnlyKeys` key (e.g., `dashboard.companion_mode` or `dashboard.lan`) are refused (`session_key is required` for omitted/blank; lead-authority/role refusal for unknown/delegate/leaf) and leave persisted global config unchanged (zero write).
   - **`ws/do` inner `ws.config_tune` matrix:** verify blank outer + blank inner key, unknown inner key, and non-lead key are refused with zero write, while a valid lead outer key (autofilling blank inner key) or explicit lead inner key succeeds.
   - **Positive lead-authority paths:** verify direct `config.tune` with a registered lead `session_key` succeeds for declared `GlobalOnly` keys, hosted-lead omitted `session_key` autofill succeeds via `hostedSessionKeyRule`, and non-`GlobalOnly` declared keys (e.g., `acme.*` or `dashboard.lead_idle_timeout`) keep `RequiresLeadAuthority == false`.
   - **Generic `GlobalOnly -> RequiresLeadAuthority` invariant test:** iterate over all hand-written `configRegistry` entries (including `computer_use.*`), `extraDeclaredConfigKeys()`, and every key in `manifestGlobalOnlyKeys` (which `init` extends with `wsagent.HarnessBinaryConfigKeys()`, `dashboard_config.go:107-113`), and assert that every entry where `wsconfig.GlobalOnly(entry.Key)` is true has `entry.RequiresLeadAuthority == true`. The `dashboard.*` manifest is loaded by the launcher from a shipped file, not embedded (`dashboard_config.go:61-64`), so build each manifest-key row as `declaredConfigKey{Key: k}.entry()` (the flag derives from the key name alone). If the test also walks the full `wsconfig` global-only set, exempt explicitly: `workflow.skeptical_posture` (no `config.tune` row), the `agent.harness_instructions.*` prefix (refused at `server_dispatch_config.go:157-159`), and `wsconfig.ItemCompanionWorkBinding` (refused at `server_dispatch_config.go:74-76`).
5. Documentation & compatibility matrix:
   - Add **Scenario Sheet Row 91** (T0; re-checking the highest existing row number on `develop` first) in `ai-docs/manuals/release-compatibility.md` citing `config_manifest.go` (`declaredConfigKey.entry()`), `server_dispatch_config.go`, `hosted_key.go`, and `do_tool.go`.
   - Add a brief note in `ai-docs/manuals/ws-mcp.md` (at or beside the `WS_MCP_CONFIG_MANIFESTS` launcher-environment row, `:3526` as of 2026-12-25) stating that manifest-declared and `extraDeclaredConfigKeys` `GlobalOnly` entries automatically inherit `RequiresLeadAuthority`.

**Verification:**
- Run targeted `go test` on affected tests (`TestCompanion*`, `TestConfigManifest*`, `TestDisabledHarnesses*`, `TestComputerUse*`, plus new authority/invariant tests) and full package `go test -race ./internal/mcp/... ./internal/wsconfig/... ./internal/wsdashboard/...` via `exec.locked` in `agents-plugin-tool/`.
- Confirm `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new violations.

**Done when:** `declaredConfigKey.entry()` derives `RequiresLeadAuthority` from `wsconfig.GlobalOnly`, the refusal/positive/`ws/do`/invariant tests above pass alongside the updated companion tests, the full-package `-race` runs and static guards are green, and Scenario Sheet Row 91 plus the `ws-mcp.md` note are committed.

### Result (733fee25c8) - 2026-12-25

**Landed** (`c8f5d4b3a5..733fee25c8`):
- `89fb2a4f24` — `declaredConfigKey.entry()` (`agents-plugin-tool/internal/mcp/config_manifest.go`) sets `RequiresLeadAuthority: wsconfig.GlobalOnly(k.Key)`; the only reader for `config.tune` is `handleConfigTune` (`server_dispatch_config.go:100`). Static `configRegistry` rows built via `entry()` (`computer_use.*`) see their GlobalOnly registration because `wsconfig` `init` runs before `mcp` var init; `mcp`-registered manifest keys resolve `entry()` at call time.
- `7931f1a95b`, `733fee25c8` — keyless companion tests (`dashboard_companion_compat_test.go`, `dashboard_companion_test.go` `TestCompanionStdioHandoff`) pass a registered lead key; enum/scope negatives assert the enum or `is global-only` text and the absence of `session_key`, and the project-scope refusal proves zero write to both global and project files; the stdio child moved to `wstestutil.WaitContext`. No other keyless GlobalOnly `config.tune` test callers were found. New `config_tune_declared_lead_authority_test.go`: `TestDeclaredGlobalOnlyEntriesRequireLeadAuthority` (invariant over `configRegistry`, `extraDeclaredConfigKeys`, `manifestGlobalOnlyKeys`, the shipped dashboard manifest, and `wsconfig.RegisteredItemKeys()`, with exemptions `workflow.skeptical_posture` / `agent.harness_instructions.*` / `ItemCompanionWorkBinding` asserted refused with zero write), `TestConfigTuneDeclaredGlobalOnlyRefusalMatrix`, `TestConfigTuneDeclaredGlobalOnlyLeadPaths` (lead key, hosted autofill omitted/blank, keyless non-GlobalOnly), `TestDoConfigTuneDeclaredGlobalOnlyMatrix`.
- `26b8dfcadb`, `ded5bb545a` — `release-compatibility.md` Row 91 (T0; Rows 85/87/88/90 reserved in flight, 86/89 landed) and the `ws-mcp.md` `WS_MCP_CONFIG_MANIFESTS` note.

**Verification:** focused `go test` (new authority tests, `TestCompanion*`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`) 35 top-level PASS / 0 FAIL at HEAD; focused `-race` of the new tests + `TestCompanion*` + deadline-clamped tests 116 PASS / 0 FAIL; full `go test ./internal/mcp/` (non-race) only `TestCodeModeCatalogVisibilityParityAndMemoryCache` failed — intermittent, reproduced 1/6 on base via `-overlay`; `go test -race ./internal/wsconfig/...` ok. Full `-race` runs of `internal/mcp` and `internal/wsdashboard` hit 45m/40m package deadlines under lock-pool saturation; failures near the deadline pass in isolation. `TestDaemonCloseUnregistersNotifySuppressionAndClosesWatchers` fails only with `XDG_CONFIG_HOME`/`XDG_CACHE_HOME` overridden and passes with temp `TMPDIR` only (test-env artifact, not this change).

**Decisions:** `workflow.skeptical_posture` stays unexposed (not resolvable via `resolveConfigEntryForKey` or manifests; `config.tune` refuses it as an unknown key). Review: full (four `:large` lenses) clean on `c8f5d4b3a5..7931f1a95b` with 5 Minor, all closed in Round 2 (`7931f1a95b..733fee25c8`, clean).
