---
title: wsflow-guide 읽기 전용 가이드 에이전트 및 초경량 lead-tune 디스패처
related:
  261210-feat-exec-locked-adaptive-elastic-pool: companion ticket adding rsrc/exec-locked-setup.md that wsflow-guide indexes
  261116-research-ws-hosted-session-first-tier: daemon-first hosted direction context
  261116-feat-orchestration-profile-foundation: shares the lead-workflow-manual.md edit surface (Phase 2 core/sub-lead split); whichever lands second rebases
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 46df1d02bff839f6
sage-review-completeness-reviewed: 46df1d02bff839f6
completed: 2026-12-10
---

# Read-Only Sustained wsflow-guide Playbook Agent and Compact lead-tune Dispatcher

## Background

Fresh downstream lead sessions currently have no low-footprint way to answer open-ended setup, configuration, and capability questions (such as configuring remote build servers, worktree profiles, permissions, whiteboard views, or workflow knobs) without bloating every lead's ambient prompt with hundreds of kilobytes of reference manuals. At the same time, `agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md` (107 lines) mixes knob explanation and catalog exploration prose directly with lead-owned write guardrails.

We will introduce a dedicated, strictly read-only sustained playbook agent (`wsflow-guide`) backed by modular, on-demand `ws/infra.read` reference documents and live read-only config inspection, add a single-line route in `lead-workflow-manual.md`, and slim `lead-tune.md` down to a compact daemon-first dispatcher that delegates exploration and proposal drafting to `wsflow-guide` while retaining `ws/config.list` visibility and lead-owned write safety gates.

## Decisions

1. **Dedicated read-only sustained playbook agent `wsflow-guide` (`(3273)=a`, `(3277)=ok`):**
   - Add `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md` as a bundled render playbook with exact frontmatter:

```yaml
kind: render
role: leaf
delegates: false
mailbox: true
no-repo-context: true
tier: small
tier-role: wsflow-guide
tier-parent: explore:*
```

   - **Sustained follow-up contract:** `delegates: false` removes spawn tools while keeping `mailbox` enabled (`agents-plugin-tool/internal/wsagent/agent_playbook.go:154`). The guide answers each query normally and ends its turn (never sleeping or polling); the hosted runner automatically delivers the final reply to the lead, parks the idle child (15-day default retention via `agent.child_waiting_days`), and wakes it when the lead sends follow-up questions via `ws/mailbox.send(to: "id:...")`.
   - **Strict read-only & lead-owned execution boundary:** `wsflow-guide` runs with `authority: "read-only"` and `role: leaf` (never `role: worker`, which maps to a lead-scoped credential). It inspects docs and live config and returns cited guidance, exact commands, or concrete Tuning/Repo-Scope Proposals, while the lead retains sole authority to confirm with the user and execute `ws/config.tune`, file edits, or commands.
   - **Harness-scoped catalog reads are provisional:** `config.list` builds its catalog from the caller connection's harness and appends that connection's declared adapter knobs (`agents-plugin-tool/internal/mcp/server_dispatch_config.go#L40-L45`), and `wsflow-guide` resolves through `tier-parent: explore:*`, so it may run on a different harness than the lead. The lead names its own harness in the guide prompt; the guide states the harness its catalog read ran under and marks harness-scoped values and proposals (`prompt.<pointId>`, `agents.tier`, harness-selected scalars, `adapter_setting` knobs) provisional whenever that harness differs from the lead's. Before confirming with the user, the lead checks the proposal's knob, writer, and selectors against its own `config.list`; the absent-adapter gate fires at that check.
   - **No new user-facing skill shim required:** Playbook-only agents do not require a `skills/wsflow-guide/SKILL.md` wrapper; packaged tier-role discovery picks up `tier-role: wsflow-guide` dynamically from manifest-listed `<name>/<name>.md` files (`agents-plugin-tool/internal/wsrsrc/tier_roles.go#L22-L58`).
   - *Rejected:* Injecting all existing `rsrc/` + `conventions/` docs (253,995 bytes of Markdown: recursive `*.md` byte totals for `agents-plugin-wsflow/rsrc/` and `agents-plugin-tool/internal/wsdoc/conventions/`) eagerly into the guide or lead prompt, or giving `wsflow-guide` write authority.

2. **Direct read-only `ws/config.list` and `ws/config.get` access for child roles (`(3276)=a`):**
   - Permit `config.list` for child roles (`delegate` and `leaf` in `agents-plugin-tool/internal/mcp/server_inventory.go`) and add both `config.get` and `config.list` to `ChildSafeWSTools` (`agents-plugin-tool/internal/wsagent/builtin.go`) so `read-only` hosted children can discover effective settings, scopes, and the tuning catalog directly without extra lead round-trips.
   - Keep `config.tune` and all config write surfaces blocked for child keys (the existing role gate denies child config writes; handler key requirements vary by knob: `agents-plugin-tool/internal/mcp/server_inventory.go#L599-L618`, `agents-plugin-tool/internal/mcp/server_dispatch_config.go#L86-L99`). Both read handlers accept non-lead keys internally, while the outer role gate currently permits child `config.get` and denies child `config.list` (`agents-plugin-tool/internal/mcp/server_dispatch_config.go#L11-L50`, `agents-plugin-tool/internal/mcp/server_dispatch_config.go#L290-L317`, `agents-plugin-tool/internal/mcp/server_inventory.go#L599-L618`). They expose no write operation, but have no general handler-level secret redaction: config.get returns resolved values and config.list filters registry-hidden entries rather than arbitrary sensitive contents (`agents-plugin-tool/internal/mcp/config_manifest.go#L537-L600`, `agents-plugin-tool/internal/mcp/server_config.go#L276-L316`). The specific Werk endpoint and computer-use mirror URL validators reject embedded credentials, queries, and fragments; this does not establish secret safety for arbitrary config values (`agents-plugin-tool/internal/wsconfig/werk_endpoints.go#L53-L56`, `agents-plugin-tool/internal/wsconfig/computer_use.go#L37-L39`).
   - **Secret exposure guard (`(3294)`, technical):** a credential-bearing key audit test over per-key redaction machinery. Child keys already read any resolved value through direct-dispatch `config.get` today (`roleAllowsTool`, `server_inventory.go#L604-L611`); adding `config.get` to `ChildSafeWSTools` only extends that same read-only reach to `ws/do` code mode, so child `config.list` adds a catalog view but no new value class; no built-in config key stores a credential (the daemon notify bearer token lives in the notify endpoint record, not a config key: `agents-plugin-tool/internal/wsconfig/notify.go#L81-L84`). Phase 1 adds a test enumerating every built-in config key plus every shipped adapter-declared knob that fails when a key id matches a credential pattern (`token`, `secret`, `password`, `credential`, `api_key`, `apikey`) outside an explicit allowlist of non-secret ids (for example `compaction.idle_nudge_tokens`), so a future secret-bearing key forces a redaction decision before children can read it. *Rejected:* per-key redaction in the read handlers - nothing currently needs redacting, and it would add a contract with no data behind it.
   - *Rejected:* Narrow playbook-only special-case exceptions (adds policy branching complexity) or zero policy change (forces lead round-trips for every "check my current settings" question).

3. **Modular on-demand `infra.read` corpus + auto-generated topic index & intent trigger in `lead-workflow-manual` (`(3277)=ok`, `(3281)=a`):**
   - Because `ws/infra.read` loads an exact bare stem with no directory-listing API (`agents-plugin-tool/internal/wsdoc/project_tree.go#L40-L67`), use a single-source-of-truth auto-generated topic index driven by `guide_summary:` frontmatter on shipped `rsrc/*.md` guide docs (rendered at playbook render time in `internal/mcp/playbook_vars.go` / `internal/wsrsrc`):
     - `{{.GuideTopics}}`: compact 1-line CSV/list of bare topic stems (~15 tokens) rendered into `lead-workflow-manual.md`.
     - Mechanism: `GuideTopics` and `GuideIndex` join `wsrsrc.ImplicitVariableNames` (`agents-plugin-tool/internal/wsrsrc/wsrsrc.go#L77-L81`) and are computed from the same resolved rsrc root the render reads, then supplied through `buildPlaybookVars` (`agents-plugin-tool/internal/mcp/playbook_vars.go#L240`) and the `lead-workflow-manual` composition path in `agents-plugin-tool/internal/mcp/workflow_manual.go`, so both surfaces read one index. Implicit vars over per-playbook declared vars - both consumers (and any future one) get the index without frontmatter edits, and the add/remove-doc test exercises one builder.
     - `infra.read` performs no variable substitution (`agents-plugin-tool/internal/wsdoc/project_tree.go#L62` passes nil vars to `wsrsrc.LoadFS`), so `guide_summary:` docs use bare tool names (for example `config.tune`, never `{{.McpNamespace}}/config.tune`).
     - `{{.GuideIndex}}`: 1-line-per-doc `<stem>: <guide_summary>` table rendered into `rsrc/wsflow-guide/wsflow-guide.md` so `ws/infra.read` stems stay automatically synchronized with zero 2x maintenance drift and zero broken links (e.g., when companion ticket `261210-feat-exec-locked-adaptive-elastic-pool` ships `rsrc/exec-locked-setup.md` with `guide_summary:`, it appears automatically in both `lead-workflow-manual` and `wsflow-guide` without editing either file).
   - Initial `guide_summary:`-tagged corpus docs under `agents-plugin-wsflow/rsrc/`:
     - `wsflow-guide-config-tuning` (`agents-plugin-wsflow/rsrc/wsflow-guide-config-tuning.md`) — config discovery, scope precedence (`session`/`project`/`repo`/`global`), `config.tune` contract, `prompt.<pointId>` overrides, `agents.tier` set/reset semantics, repo-scope commit rules, and knob explanations absorbed from `lead-tune.md`.
     - `wsflow-guide-worktrees` (`agents-plugin-wsflow/rsrc/wsflow-guide-worktrees.md`) — worktree profiles, sparse/full checkouts, acquire/release lifecycle, and key binding.
     - `wsflow-guide-capabilities-and-flows` (`agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md`) — core workflows, permissions/child authority boundaries, whiteboard/interactive views, trackers/wiki boundaries, and runtime capability diagnosis (`doc`, `runtime.read`, `project_tree`).
     - `exec-locked-setup` (authored by companion ticket `261210-feat-exec-locked-adaptive-elastic-pool`) — automatically indexed once shipped with `guide_summary:`; `wsflow-guide.md` instructs falling back gracefully to `config.list` + `ws/doc` if a topic stem is unavailable on an older daemon.
   - Add an intent-category trigger under `### Lookups and artifacts` in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (~1–2 lines, ~40 tokens total): instruct the lead that before claiming a Werkschaft/wsflow setup, config, remote build, worktree, permission, UI/companion, or workflow capability is unsupported — or improvising a manual workaround — it MUST consult `wsflow-guide:small` (`read-only`, reuse via `mailbox.send`), listing `{{.GuideTopics}}`.
   - Reconcile the manifest-regeneration command discrepancy noted in `ai-docs/manuals/wsflow-mirroring.md` against `agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go` (`WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`).
   - *Rejected:* Hand-maintaining duplicate feature lists in `lead-workflow-manual.md` and `wsflow-guide.md` (causes token bloat and 2x maintenance drift) or keeping only a bare 1-line pointer without an unsupported-claim trigger.

4. **Compact daemon-first `lead-tune.md` dispatcher (`(3278)=a` + owner daemon-only & `config.list` visibility confirmation):**
   - Shrink `agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md` (~25–35 lines) by moving verbose knob explanations, scope tutorials, and exploration/proposal-drafting prose into `wsflow-guide-config-tuning.md` and `wsflow-guide`.
   - Keep inside `lead-tune.md`:
     1. Exact H1 `# Workflow Tuning` (matching `skills/lead-tune/SKILL.md`).
     2. Explicit awareness of `{{.McpNamespace}}/config.list` (owner confirmed keeping `config.list` visibility even under the daemon-only product direction).
     3. Primary hosted path: spawn or reuse `wsflow-guide:small` (`authority: "read-only"`) to inspect `config.list` + `wsflow-guide-config-tuning` and draft a concrete Tuning Proposal or Repo-Scope Proposal (with direct `{{.McpNamespace}}/config.list` + `infra.read("wsflow-guide-config-tuning")` fallback when direct inspection is faster or spawn is unavailable).
     4. Lead-owned write safety gate:
        - Never edit shipped rsrc playbook text; tuning tools require the lead `session_key`.
        - Confirm the exact proposal (knob, writer, selectors, scope, value) with the user before any write; never infer unstated values.
        - Preserve the absent-adapter gate verbatim: “Such knobs are listed only in sessions of the adapter that declares them” and “so say so instead of writing it” are the exact test-pinned phrases (`agents-plugin-tool/internal/mcp/playbook_golden_test.go#L29-L31`); the full current gate routes another harness's adapter setting to a lead on that harness (`agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md#L20-L20`).
        - Execute `{{.McpNamespace}}/config.tune` (using only catalog-exposed fields/writers) or draft/commit the `repo_key` entry in the repo-scope file `config.list` names.
   - **Homes for the semantics `85932161b` preserved (`(3295)`, technical, per the lead's direction):** the compact `lead-tune.md` keeps the `adapter_setting` gate (test-pinned phrases verbatim), confirm-before-write, `config.list` visibility, and the `config.tune` / repo-scope commit steps; `wsflow-guide-config-tuning.md` receives verbatim the `(pointId, harness)` replace / empty-seed append semantics of the prompt-override row, `judge: proactive-propose`, `judge: tune-target`, the model-tier set/reset rules, and both Proposal templates (`Tuning Proposal`, `Repo-Scope Proposal`; current text `agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md#L54`, `#L55-L58` (model-tier set/reset rules), `#L74-L81` (`judge: tune-target`), `#L83-L86`, `#L90-L107`), with `{{.McpNamespace}}/` tool prefixes rewritten to bare tool names (the semantics stay verbatim; see the `infra.read` substitution note in Decision 3), and `wsflow-guide.md` points to that doc for drafting proposals. `lead-tune.md` also carries the harness check from Decision 1: the lead passes its harness to the guide and verifies a guide-drafted proposal against its own `config.list` before confirming. The lead reads the same doc on the direct fallback path, so both paths draft against one template source. Proactive-propose moves because it already runs only inside a `lead-tune` invocation (step 2 of `On: invoke`), where the dispatcher hands drafting to the guide. *Rejected:* duplicating the templates in both files (2x drift); keeping proactive-propose in `lead-tune.md` while the guide drafts (splits one flow across two documents).
   - Product-mode direction: Werkschaft is moving daemon-first/daemon-only (`261116-research-ws-hosted-session-first-tier`); do not add new standalone/agentless distribution machinery, while keeping existing `lead-tune` render/golden/skill-bundle tests passing (updating golden assertions in `playbook_golden_test.go` / `lead-workflow-manual` goldens cleanly if headings tighten; `TestLeadTuneRenderGatesAdapterSettingOnConfigCatalog` also pins invoke/explain and scalar/repo-scope heading boundaries plus `config.list`, `using only catalog-provided writer`, ``Call `config.tune` ``, and `catalog exposes`: `agents-plugin-tool/internal/mcp/playbook_golden_test.go#L16-L39`; shim/playbook H1 equality is checked in `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py#L130-L157`).
   - *Rejected:* Pure 1-line spawn shim dropping lead write safety gates, or keeping the full 107-line `lead-tune.md` duplicated alongside `wsflow-guide`.

5. **Compatibility Tier — T0 transparent (`(3276)=a`, `(3277)=ok`):**
   - Adding `config.get` and `config.list` to `ChildSafeWSTools` and child-role allowlists is strictly additive and read-only; no schemas, on-disk stores, `/mcp` hello fields, or existing call behaviors change. Older daemons simply retain their prior restrictions; `wsflow-guide` degrades gracefully if a read fails on an older daemon.
   - Adding embedded playbook/infra files in `agents-plugin-wsflow/rsrc/` and regenerating `manifest.json` is T0 because the daemon serves its own embedded playbooks to callers (`ai-docs/manuals/release-compatibility.md`).
   - Patch-compatible (`0.55.x`); no minor bump or T3 boundary required.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation convention manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — `wsflow-guide.md`, all `wsflow-guide-*.md` corpus docs, `lead-tune.md`, and `lead-workflow-manual.md` MUST be strictly downstream-first (zero references to this repo's private layout, private hostnames, or `ai-docs/manuals/`).
  - `ai-docs/manuals/skill-authoring.md` — follow reader model, explicit identity/inputs/constraints/stop conditions/report shape for `wsflow-guide.md`, pointers over duplicated tool schemas, and complete a fresh-reader audit before landing.
  - `ai-docs/manuals/wsflow-mirroring.md` — regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest` and keep `skills/lead-tune/SKILL.md` H1 aligned with `rsrc/lead-tune/lead-tune.md`.
  - `ai-docs/manuals/ws-mcp.md` & `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility and update harness-wording goldens (`internal/mcp/testdata/harness-wording/*.golden`) when `lead-workflow-manual.md` changes.
  - `ai-docs/manuals/testing.md` — keep all Go tests deterministic without fragile sleeps.
- **No unintended privilege escalation:**
  - `ws/config.tune` and all write tools MUST remain blocked for `delegate` and `leaf` child keys and absent from `ChildSafeWSTools`.
  - `wsflow-guide` MUST keep `role: leaf` and `delegates: false` (never `role: worker`).
- **Merge coordination:** `261116-feat-orchestration-profile-foundation` Phase 2 splits `lead-workflow-manual.md` into core/sub-lead includes with a byte-identical `direct` render baseline. Whichever ticket lands second rebases: the guide trigger line goes in the core part, and the byte-identity baseline includes it.
- **Out of scope:**
  - Authoring `rsrc/exec-locked-setup.md` itself (owned by `261210-feat-exec-locked-adaptive-elastic-pool`; `wsflow-guide` only indexes its stem gracefully).
  - Removing `WS_MCP_NO_AGENT` or standalone packaging across the repo (tracked separately in `261029-chore-wsflow-no-agent-env-rename-and-setup-tool-removal` / `261116-research-ws-hosted-session-first-tier`).

## Prior Decisions

- 85932161b (2026-12-09, commit): "lead-tune: kept adapter_setting (test-pinned phrases verbatim), the (pointId, harness) replace/append semantics, proactive-propose, and both Proposal templates verbatim." — bearing: constrains
- bad79ca75 (2026-12-09, commit): "Persist delegates=false as an additive Markdown comment like mailbox=false; older runners ignore these comments (T0)." — bearing: supports
- 1e2859992 (2026-12-02, commit): "The owner settled a T0 opt-out: omitted mailbox frontmatter remains enabled." — bearing: supports
- 218c0d741 (2026-12-10, commit): "Keep exact child authority enums downstream-neutral and regenerate resource manifest and embedded assets." — bearing: constrains
- 261002-feat-ws-config-adapter-schema-extension (2026-10-02, Result (1949b0e50)): "`lead-tune` handles `adapter_setting` knobs; rsrc manifest plus the wsflow and Pi rsrc mirrors are regenerated." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/builtin.go, agents-plugin-tool/internal/wsrsrc/ and existing tests |
| scope.surface | cross-module | Child authorization, hosted profiles, resource metadata and playbook rendering |
| scope.new_public_symbol | yes | Discoverable wsflow-guide playbook and three infra stems; GuideTopics and GuideIndex render variables |
| scope.new_type_contract | yes | New guide_summary frontmatter contract drives both generated index surfaces |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/playbook_golden_test.go, playbook_render_test.go; agents-plugin-tool/internal/wsrsrc/tier_roles_test.go; agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py |
| complexity.reuse_points | confirmed | Read TierRoles, ReadInfra, buildPlaybookVars, ChildSafeWSTools, roleAllowsTool and lead-tune |
| complexity.side_effect_risk | moderate | Shared child config discovery and playbook rendering change for existing callers |
| risk.correctness | moderate | Generated topics must match manifest-backed readable resources and preserve tuning semantics |
| risk.fit | moderate | Compact dispatcher and sustained guide split existing proposal and preference behavior |
| risk.test | moderate | Heading-sensitive tests, new metadata indexes and harness goldens require coordinated updates |
| risk.security_or_contract | high | Child config access expands an authority boundary without general secret redaction |

## Phases

### Phase 1: Child Read-Only Config Access, `wsflow-guide` Playbook & Modular Corpus, and Compact `lead-tune` Dispatcher

1. **Read-only child config access (`internal/mcp`, `internal/wsagent`):**
   - Permit `config.list` for child roles (`delegate` and `leaf`) in `internal/mcp/server_inventory.go`.
   - Add `config.get` and `config.list` to `ChildSafeWSTools` in `internal/wsagent/builtin.go` so `read-only` code-mode discovery and execution expose them while keeping `config.tune` strictly denied.
   - Add targeted permission tests verifying: (a) a `read-only` `leaf` child can call `config.get` and `config.list` via `ws/do` and direct dispatch, and (b) `config.tune` remains rejected for `leaf` and `delegate` keys.
   - Add the credential-bearing key audit test from Decision 2 (`(3294)`): enumerate built-in config keys and shipped adapter-declared knobs, fail on a credential-pattern id outside the explicit non-secret allowlist.

2. **`wsflow-guide` playbook & modular downstream-safe corpus (`agents-plugin-wsflow/rsrc/`):**
   - Author `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md` with the exact frontmatter in `## Decisions`, explicit read-only/sustained-continuation operating contract, live discovery tools (`config.list`, `config.get`, `infra.read`, `convention.read`, `playbook.read`, `doc`, `runtime.read`, `project_tree`, `note.query`), and `{{.GuideIndex}}` for on-demand `ws/infra.read` lookup (with graceful fallback to `config.list` + `ws/doc`).
   - Author the three curated downstream-safe infra reference docs under `agents-plugin-wsflow/rsrc/`, each with `guide_summary:` frontmatter:
     - `wsflow-guide-config-tuning.md`
     - `wsflow-guide-worktrees.md`
     - `wsflow-guide-capabilities-and-flows.md`
   - Ensure zero repo-private leakage (`shipped-surface-boundary.md`) and run a fresh-reader audit per `skill-authoring.md`.

3. **Auto guide index rendering, compact `lead-tune.md` dispatcher, `lead-workflow-manual.md` route, and manifest/tests:**
   - Scan shipped `rsrc/` markdown frontmatter for optional `guide_summary:` (deterministic sorted order) in `internal/wsrsrc` / `internal/mcp/playbook_vars.go` to populate `{{.GuideTopics}}` and `{{.GuideIndex}}` (no leftover `{{.` tokens in renders or in `infra.read` output of any `guide_summary:` doc; empty/omitted cleanly if none), adding both names to `wsrsrc.ImplicitVariableNames` and feeding the same map to `workflow_manual.go` composition.
   - Refactor `agents-plugin-wsflow/rsrc/lead-tune/lead-tune.md` into the compact ~25–35-line dispatcher preserving `# Workflow Tuning`, `{{.McpNamespace}}/config.list` awareness, `wsflow-guide:small` delegation (the lead's harness named in the guide prompt) + direct fallback, the lead's own-`config.list` check of a guide-drafted proposal's knob, writer, and selectors before confirmation, and the full lead-owned write safety gate (explicit confirmation, absent-adapter refusal, `config.tune` / repo-scope commit); move the `(3295)` items verbatim (with the `(3295)` `{{.McpNamespace}}/`-to-bare-name prefix rewrite) into `wsflow-guide-config-tuning.md`, and add a test asserting the infra doc carries both Proposal template headings and field lines, `judge: proactive-propose`, and the `(pointId, harness)` replacement sentence; a render assertion that `lead-tune.md` names the harness hand-off and the own-catalog check, and that `wsflow-guide.md` instructs labeling the catalog harness and marking harness-scoped proposals provisional.
   - Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Lookups and artifacts`) with the ~1–2 line intent-category trigger + `{{.GuideTopics}}` (~40 tokens total), and update affected harness-wording goldens under `internal/mcp/testdata/harness-wording/`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`, update `internal/wsrsrc/tier_roles_test.go` for `wsflow-guide`, and reconcile the manifest-regen command in `ai-docs/manuals/wsflow-mirroring.md`.
   - Update/add focused contract tests covering: `wsflow-guide` render markers (`delegates=false`, `no-repo-context=true`, mailbox retained), `tier-role` / `tier-parent: explore:*` resolution, every `guide_summary:`-tagged rsrc doc appearing in both `{{.GuideTopics}}` and `{{.GuideIndex}}` and resolving cleanly via `ws/infra.read`, adding/removing a `guide_summary:` doc updating both rendered surfaces automatically without manual TOC edits, and `lead-tune` write-gate / absent-adapter / namespace invariants (`playbook_golden_test.go`, `playbook_render_test.go`, `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`).

4. **Verification:**
   - Run Go tests (`-race`) on w5090 across `./internal/mcp/...`, `./internal/wsagent/...`, `./internal/wsrsrc/...`, and `./internal/wsdoc/...` (including `TestShippedManifestUpToDate`, `TestLeadTune*`, tier-role tests, and child permission tests).
   - Run Python skill-bundle contract tests (`pytest agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`).
   - Run `GOOS=windows go vet ./...` and verify package asset generation (`agents-plugin-tool/scripts/generate-package-assets.py`) stays clean.

### Result (e1bf38c7bf) - 2026-12-10

Landed on `impl/develop/lard-fable-aloe` (`bac9b03526..e1bf38c7bf`):

- `9d44b58419` — child roles (`delegate`, `leaf`) may call `config.get` and `config.list` directly and through `ws/do` (`ChildSafeWSTools`); `config.tune` stays lead-only. `TestChildConfigReads` pins direct + code-mode reads and child `config.tune` rejection (direct dispatch returns JSON-RPC `-32601`). `TestChildConfigCredentialKeyAudit` scans built-in keys and shipped config-manifest knobs for credential-shaped ids against an explained, stale-checked allowlist.
- `5a6c953008` — `wsrsrc.GuideTopics`/`GuideVars` build `{{.GuideTopics}}` (comma list) and `{{.GuideIndex}}` (``- `<stem>`: <summary>`` lines) from root-level rsrc `*.md` docs with `guide_summary:` frontmatter; both names joined `ImplicitVariableNames`. `buildPlaybookVars` takes the guide map as a layer; `renderPlaybookBodyGrouped` computes it lazily (only when the body references either placeholder) from the same rsrc root. `infra.read` stays substitution-free.
- `4f9aca8fbe` — `rsrc/wsflow-guide/wsflow-guide.md` (frontmatter per Decision 1 plus a `description:` line), corpus docs `wsflow-guide-config-tuning`, `wsflow-guide-worktrees`, `wsflow-guide-capabilities-and-flows`; `lead-tune.md` compacted to a 32-line dispatcher (write gate, test-pinned adapter phrases, guide hand-off naming the lead's harness, own-catalog check, direct fallback); the `(3295)` items moved to `wsflow-guide-config-tuning` with bare tool names; one-line `{{.GuideTopics}}` trigger in `lead-workflow-manual.md` `### Lookups and artifacts`; `ai-docs/manuals/wsflow-mirroring.md` now names `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`.
- `e1bf38c7bf` — regenerated `rsrc/manifest.json` and three `harness-wording/*-workflow-manual.golden` files (diff is only the trigger line); tier-role inventories gain `wsflow-guide` → `explore:*`; contract tests `TestGuideRenderContracts`, `TestGuideSurfacesFollowManifest`, `TestShippedGuideDocumentsLoadWithoutVars`, `TestGuideTuningProposalContracts` plus lead-tune hand-off/own-catalog assertions.

Verification (Home Mac, local; remote `w5090` skipped — unreachable from this host):

- `go build ./...`, `go vet` (mcp, wsrsrc, wsdoc, wsagent), `GOOS=windows go vet ./...`: pass, 0 warnings.
- `go test -count=1` wsrsrc/wsdoc/wsagent: 5,634 pass, 0 fail, 7 skip. Full `./internal/mcp/...`: all pass except pre-existing `TestToolCatalogTiersAndBudget` (full lead catalog 30,025 > 30,000; reproduced at base `bac9b03526` with original production files; budget untouched).
- `go test -race -count=1` wsagent/wsrsrc/wsdoc: ok. Full `-race ./internal/mcp/...` hit the 60m timeout (git-heavy merge/worktree tests parked 38m under load) plus a `WaitDelay expired` git-reset flake in `TestProvisionWorktreeHiddenTicketBoardFails`; targeted `-race` over every test in the 8 changed mcp test files plus `TestLeadTune*|TestPlaybook*|TestHarnessWording*|TestWorkflowManual*` and that worktree test: 196 top-level / 350 total pass, 0 fail, no data race.
- Python skill-bundle, dispatch-contract, and downstream-neutral surface tests: 36 pass. `generate-package-assets.py` drift check clean.
- Review (lite): `code-review-lite` and `code-review-performance:medium` both clean.

Decisions: added a `description:` frontmatter line to `wsflow-guide.md` (sibling playbooks and tier-role listings carry one; additive to the exact Decision 1 block). Guide index scans root-level base docs only (no variants, no playbook directories).
