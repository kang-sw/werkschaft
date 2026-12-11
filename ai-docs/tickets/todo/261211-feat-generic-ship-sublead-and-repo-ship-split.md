---
title: "범용 다권한 릴리즈 서브리드(ship-handler:large) 승격 및 레포 전용 ai-docs/ship/ws.md 분리"
related:
  261118-feat-ship-gate-facts: related - overlaps lead-ship/ship-handler prose; independent release-gate Go facts work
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
- **CI-GREEN-before-Final-Gate ordering in `ai-docs/ship/ws.md`** (announced default per Owner `(3546)` and v0.55.7 ship policy; auto-confirmed under `pref.ticket-settlement-autonomy`): In `ai-docs/ship/ws.md`, the release sublead pushes `release/<version>` and achieves GHA CI GREEN on the exact `<release-head>` during pre-Final-Gate staging, then stops strictly before `main` promotion, `main` push, and `v<version>` tag push for explicit Owner Final Gate sign-off.
- **Sublead metadata and launch path (`playbook.render` → `agent.spawn`)** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `ship-handler.md` sets `role: sublead`, `delegates: true`, `tier: large` while preserving `kind: render`, `tier-role: ship-handler`, `tier-parent: orchestrate:*`, and `delegate-report`. Because `ws/agent.spawn_playbook` intentionally rejects `role: sublead` playbooks (`agents-plugin-tool/internal/mcp/agent_playbook.go:190`, `agent_playbook_test.go:272`), `lead-ship` MUST launch `ship-handler` via `ws/playbook.render` followed by `ws/agent.spawn` (preserving dual-key render instructions at `playbook_render.go:268`) in both hosted and native flows, rather than `agent.spawn_playbook`.
  - Rejected: modifying `agent.spawn_playbook` to accept `role: sublead` (out of scope and breaks existing tested sublead key-minting contract).
- **Update `ship-config.md` template alongside `lead-ship` and `ship-handler`** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `agents-plugin-wsflow/rsrc/ship-config/ship-config.md:20` currently hardcodes old Lead-only Publish/Post-ship ownership and tag-before-build ordering; updating it prevents shipped onboarding templates from contradicting the new `lead-ship`/`ship-handler` contract.
- **No new config keys or `agent.tier_routing` fields** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`): `ship-handler` already resolves through packaged frontmatter (`agents-plugin-tool/internal/mcp/tier_routing.go:14`, `:271`) under `tier-parent: orchestrate:*`, and `agents-plugin-tool/internal/wsconfig/tier_routing.go:127` uses `DisallowUnknownFields`. Changing `tier: small` → `tier: large` in frontmatter sets the new default while preserving explicit caller size overrides (`agent_playbook.go:195`).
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
- **Conventions:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)

## Phases

### Phase 1: Elevate ship-handler to generic delegating release sublead and split repo ship policy into ws.md

Update the canonical `wsflow` release playbooks/templates, separate repository-specific release-sublead rules into `ai-docs/ship/ws.md`, regenerate manifests/embedded assets, and update/add Go and Python contract tests.

1. **Shipped `ship-handler` (`agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md`):**
   - Update frontmatter to `role: sublead`, `delegates: true`, `tier: large` while preserving `kind: render`, `tier-role: ship-handler`, `tier-parent: orchestrate:*`, and `delegate-report`.
   - Define the generic, downstream-first release sublead contract:
     - Pointer inputs from Lead (ship config path, pinned gate SHA, eligible cut SHA, resolved follow-up summary, authorized scope/worktree, and any Lead-relayed approvals).
     - Owns the post-cut release lifecycle declared by the project's ship config: acquiring/releasing its dedicated release checkout when configured, pre-flight checks, version derivation/bump, delegating release-notes prose (`prose-writer`) or bounded fixes/ops (`delegate-implementer` / `ops-runner`) within its delegated authority, running/watching pre-publication builds/CI, and stopping at the configured Final Gate boundary.
     - Escalates back to Lead (`ask-user` / `blocked`) whenever a step requires an authority outside the sublead's scope (e.g., integrating fixes into a Lead-owned shared branch, policy judgment, or Final Gate approval).
     - Executes publication (target promotion, tag creation, remote pushes, release watch, and post-ship preparation/cleanup) ONLY after Lead relays explicit Owner Final Gate approval tied to the exact `<release-head>` SHA and scope. Any change to `<release-head>` invalidates approval and requires a fresh round with Lead.
     - Closed stop list, explicit `omitted:` reporting, and fresh-reader audit per `ai-docs/manuals/skill-authoring.md`.
2. **Shipped `lead-ship`, skill shim, `ship-config`, and manual (`agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`, `agents-plugin-wsflow/skills/lead-ship/SKILL.md`, `agents-plugin-wsflow/rsrc/ship-config/ship-config.md`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`):**
   - Keep Config selection, Release Gate (follow-up disposition, review marker, `/lead-review`, cut selection, overrides), Owner Final Gate approval, and cross-authority coordination on Lead.
   - Update `lead-ship` to launch `ship-handler` via `ws/playbook.render` → `ws/agent.spawn` (`authority: "workdir-write"`, noting sublead exclusion from `agent.spawn_playbook`), passing pointer inputs and continuing the same sublead handle across fix-handoff, approval, and post-ship rounds.
   - Remove hardcoded Lead-only release-prose dispatch and post-approval mechanical publish steps from `lead-ship` where the config delegates them to `ship-handler`; keep Lead fallback/override behavior clear for configs that retain Lead-only publish steps.
   - Update `skills/lead-ship/SKILL.md` description and `ship-config/ship-config.md` template/questions so they reflect the delegating release sublead, clear authority split (pre-Final-Gate staging vs post-Final-Gate publication/post-ship), and build/CI-before-tag ordering where configured.
   - Clarify the sublead render-then-spawn note in `lead-workflow-manual.md` only if needed for consistency (do not bloat the manual).
3. **Repository ship config (`ai-docs/ship/ws.md`):**
   - Codify this repository's concrete multi-authority operating rules cleanly without leaking them into `wsflow`:
     - Release sublead acquires/owns/releases the pooled `release/<version>` worktree (`ws/worktree.acquire` / `ws/worktree.release`) and drives pre-flight, 3-OS verification, version bump, 11-locale release notes delegation, `release/<version>` push, and exact-SHA GHA CI GREEN verification before Final Gate.
     - Home Mac Main Lead remains the sole `develop` integration owner: post-cut CI/test fixes run on `impl/develop/<fix>` with independent `code-review-lite` CLEAR, release their fix worktree, and are handed to Main Lead as a Ready-to-Merge packet (`branch`, `base/head SHA`, `review report path`, `verification summary`); once landed on `develop`, the release sublead cherry-picks onto `release/<version>` and re-verifies CI.
     - Final Gate stops strictly after GHA CI GREEN on exact `<release-head>` and strictly before `main` ff-only promotion, `main` push, and `v<version>` tag push; any `<release-head>` change invalidates prior approval.
     - After Main Lead relays Owner's explicit Final Gate approval for the exact `<release-head>`, the release sublead executes `main` ff-only promotion, `v<version>` tag, remote pushes, `ws-mcp release` watch, post-ship merge-back preparation (handed to Main Lead for `develop` merge), and scoped worktree cleanup.
4. **Manifest regeneration and tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded assets per `ai-docs/manuals/wsflow-mirroring.md`.
   - Update existing conflicting tests:
     - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py` (sublead metadata, `playbook.render` → `agent.spawn` launch, removal of old non-delegating / `Lead steps:` assumptions)
     - `agents-plugin-tool/internal/mcp/prose_dispatch_render_test.go` (updated release-prose delegation ownership)
     - `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go` (`ship-handler` default `large`, still under `orchestrate:*`)
     - Any rendered golden files affected by `lead-ship`/`ship-handler`/`lead-workflow-manual` wording (`agents-plugin-tool/internal/mcp/playbook_golden_test.go`, `testdata/harness-wording/*.golden`).
   - Preserve and extend behavioral/contract tests:
     - `agents-plugin-tool/internal/mcp/playbook_render_plan_test.go` (no plan reservation, includes `delegate-report`)
     - `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go` (sublead key/marker rendering for `ship-handler`)
     - `agents-plugin-tool/internal/mcp/agent_playbook_test.go` (sublead rejection on `agent.spawn_playbook` includes `ship-handler`)
     - `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go` (`orchestrate:*` group membership)
     - `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` (zero repo-specific leaks in shipped surfaces).
   - Verification:
     - `pytest agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` passes.
     - `go test -race ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/...` passes (iterate narrow during edits, run touched packages once before handoff).
     - `ws/tickets.verify` and `ai-docs/manuals/wsflow-mirroring.md` manifest/asset checks pass cleanly.
