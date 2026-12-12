---
title: "범용 다권한 릴리즈 서브리드(ship-handler:large) 승격 및 레포 전용 ai-docs/ship/ws.md 분리"
related:
  261118-feat-ship-gate-facts: related - overlaps lead-ship/ship-handler prose; independent release-gate Go facts work
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bd988985cbb1f554
sage-review-completeness-reviewed: bd988985cbb1f554
completed: 2026-12-11
---

# Elevate ship-handler to a generic delegating release sublead and split repo ship policy into ai-docs/ship/ws.md

## Background

Today `ship-handler` (`agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md`) is a `tier: small`, `role: delegate`, `delegates: false` leaf worker that is prohibited from delegating fixes/prose or executing publication. As a result, `lead-ship` forces the top-level Lead to micromanage post-cut worktree leases, release-notes prose delegation, CI monitoring, CI-fix coordination, `main` promotion, tag pushes, release watch, and post-ship merge-back across dozens of turns—burning lead context and introducing handoff friction during every release.

At the same time, release topologies vary widely across downstream projects (single-branch vs frozen release branch, single-lead vs multi-authority `develop` owner, CI-gated vs manual release). Hardcoding this repository's `develop`-first Ready-to-Merge packet and cherry-pick mechanics into shipped `wsflow` playbooks would violate `AGENTS.md` Rule 4 (`ai-docs/manuals/shipped-surface-boundary.md`).

This ticket separates the two layers cleanly:
1. Elevate `ship-handler` in shipped `wsflow` into a **generic, downstream-first, multi-authority `large` release sublead** (`role: sublead`, `delegates: true`, `tier: large`) that owns the post-cut release checkout and configured release lifecycle—including delegated fixes/prose and, once Lead relays explicit Owner Final Gate approval pinned to the exact release head, publication and post-ship preparation.
2. Move all repository-specific multi-authority mechanics (Home Mac Main sole `develop` ownership, `impl/develop/<fix>` Ready-to-Merge fix handoffs, cherry-pick onto `release/<version>`, CI-GREEN-before-Final-Gate ordering, and post-ship merge-back handoff) exclusively into `ai-docs/ship/ws.md`.

## Decisions

- **Generic multi-authority `ship-handler:large` vs repo-specific `ai-docs/ship/<project>.md` split** (confirmed: owner comment on `e23561`, `(3038)=a`, `AGENTS.md` Rule 4): Shipped `lead-ship`, `ship-handler`, `ship-config`, and `lead-workflow-manual` define only the generic release-sublead contract (configured authorities, delegated execution, escalation of cross-authority or policy steps, exact-head Final Gate approval handoff, and post-approval execution). Every repository-specific branch topology, machine/lead role, command, and fix-packet format lives exclusively in `ai-docs/ship/<project>.md` (`ai-docs/ship/ws.md` here).
  - Rejected: baking `develop`-first Ready-to-Merge packets or `release/<version>` cherry-pick mechanics directly into shipped `ship-handler.md` (leaks devenv-only topology to downstream projects).
- **`develop` single-owner boundary in `ai-docs/ship/ws.md`** (confirmed: `(3035)=a`): In this repository, Home Mac Main Lead remains the sole `develop` merge owner so concurrent peer-lead and multi-host integrations cannot contend. When post-cut CI or preflight needs a fix on `develop`, the release sublead delegates implementation and independent `code-review-lite` CLEAR on `impl/develop/<fix>`, releases its fix worktree, sends Main Lead a concise Ready-to-Merge packet (`branch`, `base/head SHA`, `review report path`, `verification summary`), and cherry-picks the fix onto `release/<version>` once Main Lead lands it on `develop`. Post-ship merge-back follows the same boundary (sublead prepares the merge-back; Main Lead lands it on `develop`).
  - Rejected: granting the release sublead direct `develop` merge authority for test/CI fixes (introduces concurrent `develop` write contention with Main Lead).
- **Post-Final-Gate publication execution by the release sublead** (confirmed: `(3036)=a`): Release Gate eligibility (review marker, follow-up dispositions, `/lead-review`, cut selection, overrides) and obtaining explicit Owner Final Gate approval remain Lead-owned. Once Lead relays Owner's explicit Final Gate approval pinned to the exact `<release-head>` SHA and scope, the release sublead executes `main` ff-only promotion, tag creation, remote pushes, release workflow monitoring, and post-ship preparation/cleanup directly from its dedicated release worktree. Any change to `<release-head>` after approval immediately invalidates the approval and requires re-confirmation via Lead.
  - Rejected: keeping mechanical `main` promotion and tag push on Lead after Final Gate approval (adds an unnecessary handoff across worktrees after approval is already bound to an exact SHA).
  - Supersedes `261117-refactor-playbook-compression`'s "publish and post-ship stay with the lead because the cleared-head pin and re-check must sit right before the merge" by moving that re-check with the step: Lead still reviews any post-cut delta against the pinned gate SHA before relaying approval (current `lead-ship.md` Execute step 2), and `ship-handler` re-checks that its release head equals the approved SHA immediately before target promotion; a moved head → stop and return to Lead for delta review and fresh approval (current `lead-ship.md` Execute step 3 rule, relocated).
  - Supersedes decision 43=a (commit `3254be9c`: "ship-handler stops at Lead steps and reports bounded verification summaries; it remains non-delegating and cannot publish") (confirmed: `(3547)=a`, with `(3036)=a` / `(3038)=a`; owner reversal stated 2026-12-11): the non-delegating and no-publish restrictions are lifted; its "stops at Lead steps" half survives through the retained `Lead steps:` channel (see Lead-retained step channel below).
  - Rejected: keeping 43=a (contradicts `(3036)=a` and `(3038)=a`).
- **CI-GREEN-before-Final-Gate ordering in `ai-docs/ship/ws.md`** (announced default per Owner `(3546)` and v0.55.7 ship policy; auto-confirmed under `pref.ticket-settlement-autonomy`): In `ai-docs/ship/ws.md`, the release sublead pushes `release/<version>` and achieves GHA CI GREEN on the exact `<release-head>` during pre-Final-Gate staging, then stops strictly before `main` promotion, `main` push, and `v<version>` tag push for explicit Owner Final Gate sign-off.
- **Sublead metadata and launch path (`playbook.render` → `agent.spawn`)** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `ship-handler.md` sets `role: sublead`, `delegates: true`, `tier: large` while preserving `kind: render`, `tier-role: ship-handler`, `tier-parent: orchestrate:*`, and `delegate-report`. Because `ws/agent.spawn_playbook` intentionally rejects `role: sublead` playbooks (`agents-plugin-tool/internal/mcp/agent_playbook.go:192`, `agent_playbook_test.go:272`), `lead-ship` MUST launch `ship-handler` through the workflow manual's explicit render path in every flow, never `agent.spawn_playbook`: `ws/playbook.render(name: "ship-handler[:<size>]")`, then hosted `ws/agent.spawn` with `system_prompt_path: <rendered-path>` and the returned tier (preserving dual-key render instructions at `playbook_render.go:268`), or, in native flows (including when daemon agent tools are disabled), the native subagent launch starting `Read <rendered-path> as your system prompt.` (`lead-workflow-manual.md:85`–`:93`).
  - Rejected: modifying `agent.spawn_playbook` to accept `role: sublead` (out of scope and breaks existing tested sublead key-minting contract).
- **Lead-retained step channel and silent-config default** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): The task-block field `Lead steps: <step names> | none` survives as the channel for config steps that need a Lead-only capability or authority (the part of 43=a's "stops at Lead steps" that still holds); `ship-handler` returns `blocked` at such a step and continues on the same handle after Lead relays the result. A config marks a step Lead-owned explicitly (e.g. a `**Lead:**` prefix, as `ai-docs/ship/ws.md` Pre-flight step 2 already does); a config silent on authority defaults to `ship-handler` running Publish and Post-ship after Lead relays exact-head Final Gate approval, per `(3036)=a`.
  - Rejected: treating silent configs as Lead-only publish (would make the `(3036)=a` contract opt-in and keep the per-release handoff the ticket removes).
- **Pre-Final-Gate staging pushes** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): Before Final Gate approval `ship-handler` may push only non-target staging branches that the user-confirmed config declares as pre-Final-Gate steps (e.g. `release/<version>` for CI in `ai-docs/ship/ws.md`); release-target promotion pushes and tag pushes run strictly after approval. `lead-ship`'s Stops list, `ship-handler`'s stop list, and the `ship-config` template state the same split.
  - Rejected: forbidding every remote push before approval (blocks the `(3546)` CI-GREEN-before-Final-Gate ordering); allowing any push before approval (lets an unconfirmed step publish).
- **Re-launch when the same sublead cannot continue** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): A fresh `ship-handler` launch (native flow, daemon restart, lost handle) receives the release checkout path, current `<release-head>`, version, and last completed stage in addition to the normal pointer inputs; Final Gate approval never carries over — Lead re-relays it for the exact current head. Checkout ownership moves by the manual's existing ancestor rule (`lead-workflow-manual.md:150`: ancestors reuse children's unreleased paths or release them): Lead renders with `root_override` and launches with `worktree` set to the unreleased release checkout path; if that path is unusable, Lead releases it via ancestor `worktree.release(path)` while keeping the `release/<version>` branch (pushed or local), and the fresh sublead re-acquires a checkout on that branch, so unpushed release commits survive.
  - Rejected: passing the prior sublead's lease/key to the fresh sublead (keys never rebind; pooled leases belong to the acquiring key).
- **Update `ship-config.md` template alongside `lead-ship` and `ship-handler`** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `agents-plugin-wsflow/rsrc/ship-config/ship-config.md:20` currently hardcodes old Lead-only Publish/Post-ship ownership and tag-before-build ordering; updating it prevents shipped onboarding templates from contradicting the new `lead-ship`/`ship-handler` contract.
- **No new config keys or `agent.tier_routing` fields** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `ship-handler` already resolves through packaged frontmatter (`agents-plugin-tool/internal/mcp/tier_routing.go:14`, `:271`) under `tier-parent: orchestrate:*`, and `agents-plugin-tool/internal/wsconfig/tier_routing.go:133` uses `DisallowUnknownFields`. Changing `tier: small` → `tier: large` in frontmatter sets the new default; an explicit caller size override travels as `playbook.render(name: "ship-handler:<size>")` (`playbook_render.go:212`–`:213` `resolveEffectiveTier` replaces the frontmatter tier) and the launch passes the tier the render returns (`lead-workflow-manual.md:85`–`:86`).
- **Compatibility tier: T0 transparent (bounded to v0.55.6 baseline)** (technical verdict; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - **Old binary (`v0.55.6`) reading new packaged/rendered surfaces:** `v0.55.6` already parses `delegates`, `role`, `tier`, `tier-role`, and `tier-parent` (`agents-plugin-tool/internal/wsrsrc/loader.go:310`), maps `role: sublead` to lead scope (`agents-plugin-tool/internal/mcp/playbook_vars.go:393`), enforces `playbook.render` → `agent.spawn` for subleads (`v0.55.6` `agent_playbook.go:181`, current `agent_playbook.go:192`), derives packaged role routing from frontmatter (`tier_routing.go:14`, `:271`), and stores sublead markers outside rewritten key parts (`session_sublead.go:19`). No new MCP tool, argument, store field, or `config-manifest.json` knob is added.
  - **New binary reading old configs/callers:** Existing downstream `ai-docs/ship/<project>.md` files without release branches, CI, or multi-authority sections continue to work unchanged; existing `agent.tier_routing` configs remain valid with no schema change.
  - **Scope caveat:** Bounded to `v0.55.6` (not `v0.51.0`, which predates role-tier tokens as noted in `tier_routing.go:90`).

## Constraints

- **Downstream-first shipped boundary (`AGENTS.md` Rules 4 & 5):** No shipped file under `agents-plugin-wsflow/` or non-test Go string literal may reference `devenv`, `werkschaft`, Home Mac Main, `develop` single-owner topology, Ready-to-Merge packet schemas, or repo-specific scripts. `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` must pass cleanly.
- **Generic ship config compatibility:** Downstream projects without frozen release branches, without CI gates, or with single-authority linear releases must remain cleanly supported by `lead-ship`, `ship-handler`, and `ship-config`.
- **Approval vs permission separation:** A larger tier (`large`) or sublead key NEVER substitutes for explicit Owner Final Gate approval. `ship-handler` must treat Lead-relayed Owner approval as strictly bound to one exact `<release-head>` SHA and scope; any subsequent commit/rebase/cherry-pick invalidates approval.
- **Dual-key render preservation:** Preserve hosted sublead render key semantics (`playbook_render.go:268`) and worktree ownership rules (`lead-workflow-manual.md:150` — non-leaf write agents own pooled checkouts; forced release remains root-lead-only).
- **Packaging regeneration:** Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded assets per `ai-docs/manuals/wsflow-mirroring.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- e6045a72 (2026-12-10, commit): "Incorporate returned lead-step results on resume and align lead-ship with bounded verification reports." — bearing: constrains
- 3254be9c (2026-12-10, commit): "Honor decision 43=a: ship-handler stops at Lead steps and reports bounded verification summaries; it remains non-delegating and cannot publish." — bearing: superseded by `(3547)=a` (see `(3036)=a` in Decisions)
- 261206-feat-prose-writer-playbook-and-design-group-expansion (2026-12-06, commit): "ship-handler remains unchanged." — bearing: constrains
- 261117-refactor-playbook-compression (2026-11-18, commit): "publish and post-ship stay with the lead because the cleared-head pin and re-check must sit right before the merge." — bearing: constrains
- 261118-feat-ship-gate-facts (2026-11-18, commit): "the follow-up re-check into ship-handler; the lead keeps the bootstrap choice, lead-review, and overrides." — bearing: constrains
- a5f907a0 (2026-12-10, commit): "verdict-only release CI check, artifact-based windows-smoke gating the new publish job and tauri-desktop." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names shipped playbooks, ai-docs/ship/ws.md, manifests and existing tests. |
| scope.surface | cross-module | Release playbook orchestration, packaged tier routing and repo ship config interact. |
| scope.new_public_symbol | no | Phase 1 changes existing playbooks and tests; no new MCP tool or Go export. |
| scope.new_type_contract | no | Existing role: sublead metadata and render/spawn signatures are reused. |
| scope.test_surface | existing | agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py; agents-plugin-tool/internal/mcp/agent_playbook_test.go; agents-plugin-tool/internal/wsrsrc/tier_roles_test.go. |
| complexity.reuse_points | confirmed | agent_playbook.go#L192-L198 rejects inline subleads; playbook_vars.go#L393-L404 maps sublead to lead scope; playbook_render.go#L268-L279 mints and marks its key. |
| complexity.side_effect_risk | high | Delegated release execution gains branch pushes, tags and publication after approval. |
| risk.correctness | high | Approval must remain bound to the release SHA across fixes, CI and promotion. |
| risk.fit | high | Existing configs and standalone native delegation must retain supported launch paths. |
| risk.test | moderate | Existing prose/tier/render tests require updates; publication authority and resumption need coverage. |
| risk.security_or_contract | high | Lead-scoped sublead credentials and relayed approval govern remote publication. |

## Phases

### Phase 1: Elevate ship-handler to generic delegating release sublead and split repo ship policy into ws.md

Update the canonical `wsflow` release playbooks/templates, separate repository-specific release-sublead rules into `ai-docs/ship/ws.md`, regenerate manifests/embedded assets, and update/add Go and Python contract tests.

1. **Shipped `ship-handler` (`agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md`):**
   - Update frontmatter to `role: sublead`, `delegates: true`, `tier: large` while preserving `kind: render`, `tier-role: ship-handler`, `tier-parent: orchestrate:*`, and `delegate-report`.
   - Define the generic, downstream-first release sublead contract:
     - Pointer inputs from Lead (ship config path, pinned gate SHA, eligible cut SHA, resolved follow-up summary, `Lead steps:`, authorized scope/worktree, and any Lead-relayed approvals); on re-launch also the release checkout path (adopted via `worktree`/`root_override` or re-acquired on the retained `release/<version>` branch), current `<release-head>`, version, and last completed stage, with no carried-over approval.
     - Lead-retained steps: returns `blocked` at a step listed in `Lead steps:` and resumes on the same handle with the relayed result; config steps marked Lead-owned stay with Lead, silent steps follow this contract.
     - Owns the post-cut release lifecycle declared by the project's ship config: acquiring/releasing its dedicated release checkout when configured, pre-flight checks, version derivation/bump, delegating release-notes prose (`prose-writer`) or bounded fixes/ops (`delegate-implementer` / `ops-runner`) within its delegated authority, running/watching pre-publication builds/CI, and stopping at the configured Final Gate boundary. Before approval it pushes only non-target staging branches the confirmed config declares as pre-Final-Gate steps; release-target promotion and tag pushes wait for approval.
     - Escalates back to Lead (`ask-user` / `blocked`) whenever a step requires an authority outside the sublead's scope (e.g., integrating fixes into a Lead-owned shared branch, policy judgment, or Final Gate approval).
     - Executes publication (target promotion, tag creation, remote pushes, release watch, and post-ship preparation/cleanup) ONLY after Lead relays explicit Owner Final Gate approval tied to the exact `<release-head>` SHA and scope. Any change to `<release-head>` invalidates approval and requires a fresh round with Lead; re-check the release head against the approved SHA immediately before target promotion and stop on mismatch.
     - Closed stop list, explicit `omitted:` reporting, and fresh-reader audit per `ai-docs/manuals/skill-authoring.md`.
2. **Shipped `lead-ship`, skill shim, `ship-config`, and manual (`agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`, `agents-plugin-wsflow/skills/lead-ship/SKILL.md`, `agents-plugin-wsflow/rsrc/ship-config/ship-config.md`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`):**
   - Keep Config selection, Release Gate (follow-up disposition, review marker, `/lead-review`, cut selection, overrides), post-cut delta review against the pinned gate SHA before approval, Owner Final Gate approval, and cross-authority coordination on Lead.
   - Update `lead-ship` to launch `ship-handler` via `ws/playbook.render` → hosted `ws/agent.spawn` (`authority: "workdir-write"`, `system_prompt_path`) or the native render launch, noting sublead exclusion from `agent.spawn_playbook`, passing pointer inputs and continuing the same sublead handle across fix-handoff, approval, and post-ship rounds.
   - Remove hardcoded Lead-only release-prose dispatch and post-approval mechanical publish steps from `lead-ship` where the config delegates them to `ship-handler`; keep Lead fallback/override behavior clear for configs that retain Lead-only publish steps.
   - Update `lead-ship`'s Stops ("any other push of a tag or branch") to exempt config-declared pre-Final-Gate staging-branch pushes run by `ship-handler`, keeping target-promotion and tag pushes behind the Final Gate.
   - Update `skills/lead-ship/SKILL.md` description and `ship-config/ship-config.md` template/questions so they reflect the delegating release sublead, clear authority split (pre-Final-Gate staging vs post-Final-Gate publication/post-ship), and build/CI-before-tag ordering where configured.
   - Clarify the sublead render-then-spawn note in `lead-workflow-manual.md` only if needed for consistency (do not bloat the manual).
3. **Repository ship config (`ai-docs/ship/ws.md`):**
   - Codify this repository's concrete multi-authority operating rules cleanly without leaking them into `wsflow`:
     - Release sublead acquires/owns/releases the pooled `release/<version>` worktree (`ws/worktree.acquire` / `ws/worktree.release`) and drives pre-flight (including the pre-cut local sanity gate on the eligible cut in that freshly acquired worktree, before the branch freezes), 3-OS verification, version bump, 11-locale release notes delegation, `release/<version>` push, and exact-SHA GHA CI GREEN verification before Final Gate.
     - Home Mac Main Lead remains the sole `develop` integration owner: post-cut CI/test fixes run on `impl/develop/<fix>` with independent `code-review-lite` CLEAR, release their fix worktree, and are handed to Main Lead as a Ready-to-Merge packet (`branch`, `base/head SHA`, `review report path`, `verification summary`); the packet travels through the release sublead's `blocked` return to its launching Lead, which forwards it to Main Lead when they differ; once Main Lead confirms it landed on `develop`, the release sublead cherry-picks onto `release/<version>`, records the new `<release-head>`, and re-verifies CI.
     - Pre-flight steps that write `develop` or the shared checkout (current Pre-flight step 1 "merge origin/develop, fast-forward main" reconcile, step 4 "repair baseline drift on `develop`") route to Main Lead: the sublead verifies against fetched `origin/*` refs, and any baseline-drift repair uses the same `impl/develop/<fix>` Ready-to-Merge path before the cut is revalidated.
     - Final Gate stops strictly after GHA CI GREEN on exact `<release-head>` and strictly before `main` ff-only promotion, `main` push, and `v<version>` tag push; any `<release-head>` change invalidates prior approval.
     - After the launching Lead relays Owner's explicit Final Gate approval for the exact `<release-head>` (Main Lead when it launched the sublead; otherwise the peer Lead forwards it, matching the packet route), the release sublead executes `main` ff-only promotion, `v<version>` tag, remote pushes, `ws-mcp release` watch, post-ship merge-back preparation (handed to Main Lead for `develop` merge), and scoped worktree cleanup.
4. **Manifest regeneration and tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded assets per `ai-docs/manuals/wsflow-mirroring.md`.
   - Update existing conflicting tests:
     - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py` (sublead metadata, `playbook.render` → `agent.spawn` launch, removal of old non-delegating / no-publish assumptions; `Lead steps:` retained as the Lead-retained step channel)
     - `agents-plugin-tool/internal/mcp/prose_dispatch_render_test.go` (updated release-prose delegation ownership)
     - `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go` (`ship-handler` default `large`, still under `orchestrate:*`)
     - If the `ship-handler` frontmatter `description` changes: the `js.tiers.playbook.ship-handler.description` entry in all 11 `agents-plugin-tool/internal/wsi18n/tables` locales (`wsi18n/playbook_test.go:24`–`:29` `TestPlaybookDescriptions` requires en parity with frontmatter and real translations).
     - Any rendered golden files affected by `lead-ship`/`ship-handler`/`lead-workflow-manual` wording (`agents-plugin-tool/internal/mcp/playbook_golden_test.go`, `agents-plugin-tool/internal/mcp/testdata/harness-wording/*.golden`).
   - Preserve and extend behavioral/contract tests:
     - `agents-plugin-tool/internal/mcp/playbook_render_plan_test.go` (no plan reservation, includes `delegate-report`)
     - `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go` (sublead key/marker rendering for `ship-handler`)
     - `agents-plugin-tool/internal/mcp/agent_playbook_test.go` (sublead rejection on `agent.spawn_playbook` includes `ship-handler`)
     - `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go` (`orchestrate:*` group membership)
     - `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` (zero repo-specific leaks in shipped surfaces).
   - Verification:
     - `pytest agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` passes.
     - `go test -race ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsi18n/...` passes (iterate narrow during edits, run touched packages once before handoff).
     - `ws/tickets.verify` and `ai-docs/manuals/wsflow-mirroring.md` manifest/asset checks pass cleanly.

### Result (8e91272) - 2026-12-11

- **Landed (`73cfbb5efd..8e91272`):**
  - `ship-handler` is a generic delegating release sublead (`role: sublead`, `delegates: true`, `tier: large`; keeps `kind: render`, `tier-role: ship-handler`, `tier-parent: orchestrate:*`, `includes: [delegate-report]`; adds `variables: [SpawnIdiom]`). It acquires its own checkout, runs pre-flight through exact-head CI, stops at the Final Gate, and publishes only after an `Approved: <release-head>; scope: <publish sequence>` relay on the same handle. Pre-approval pushes are limited to non-target branches a pre-Final-Gate step names, and stops follow a closed `ask-user`/`blocked` list (a5b47b6, 0a9b772, 64853a7).
  - `lead-ship` launches it via `playbook.render` → `agent.spawn` (hosted `workdir-write`), continues the same handle for delta review and approval, and relaunches with `Resume:`. `SKILL.md`, `ship-config` (questions, authority paragraph, template), the guide Ship bullet and all 11 wsi18n description tables were updated to match (f2f3de9).
  - `ai-docs/ship/ws.md` alone carries the repo multi-authority rules: the sublead-owned pooled `release/<version>` worktree, Main Lead as sole `develop` owner, `impl/develop/<fix>` Ready-to-Merge packets with cherry-pick after landing, exact-SHA CI GREEN before the Final Gate, post-approval ff-only promotion/tag/push/release watch, and the merge-back packet (d6a919e, 38ff949, c8375d2).
  - Tests: tier inventory → `large`; Python dispatch contracts; prose dispatch render; no-plan plus no-delegates-marker absence; real packaged `ship-handler` hosted/native key block and sublead marker; `agent.spawn_playbook` refusal; `ship-handler` added to the SpawnIdiom render sites (8e91272). `manifest.json` regenerated.
- **Verification:**
  - `python3 -m unittest` for 42 dispatch-contract and downstream-neutral tests: pass (at f2f3de9; shipped rsrc unchanged since). `pytest` is not installed here.
  - Claude mod suite: 850 pass / 0 fail. `generate-package-assets.py --check`, manifest regeneration, `go vet`, `gofmt` and `git diff --check`: pass, 0 warnings (at f2f3de9).
  - `go test -race -count=1 ./internal/wsrsrc/... ./internal/wspackage/... ./internal/wsi18n/...`: ok, 0 warnings (at 8e91272).
  - `go test -race -count=1 -timeout 40m ./internal/mcp/...` (at 8e91272) took about 20.5 minutes, so the default 10-minute timeout is too short. Everything passes except:
    - three pre-existing environment failures that fail identically on base `73cfbb5efd`: `TestWerkReadOnlyWorkerResolvesGitFromHelloEnv`, `TestScopedFileToolsLeaveExternalHardLinkUnchanged` and `TestModelFileToolsKeepDaemonStateReadOnly`;
    - `TestMergeSizeWarningRules`, which hit a transient git child-process segfault and passes on targeted rerun.
  - The run emitted 0 compiler/vet warnings; the 8 `warning` grep hits are test names.
  - `code-review-lite` raised one Important finding: the pre-approval push allowance in `ws.md` conflicted with the cross-clone fix push. It was fixed in c8375d2. `code-review-performance`: clean.
- **Decisions:**
  - Added a `Lead results:` task-block line, so Lead-owned steps settled before launch (such as the ws long-test choice) reach the sublead without a `blocked` round trip.
  - `lead-workflow-manual` is unchanged: it already routes spawn-excluded playbooks through explicit render then spawn.
  - The `ship-config` template gains an optional `## Release Notes` section and orders Build before Tag.
  - wsi18n: the Korean description is translated and other locales carry the English text, per the existing `TestPlaybookDescriptions` convention.
  - Fresh-reader audits of `ship-handler` and `lead-ship`: meaning-preserving clarity fixes were applied. Findings that targeted unchanged Config/Release gate/Output sections, or that proposed policy changes, were classified out of scope.
