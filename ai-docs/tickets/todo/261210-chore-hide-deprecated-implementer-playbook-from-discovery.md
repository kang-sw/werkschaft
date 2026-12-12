---
title: "Deprecated implementer 플레이북 발견·티어 UI 비노출화 (리다이렉트 포인터 유지)"
related:
  261117-refactor-playbook-compression: related
---

# Hide Deprecated implementer Playbook From Discovery While Retaining Redirect Pointer

## Background

During the 2026-12-09/10 playbook overhaul, `agents-plugin-wsflow/rsrc/implementer/implementer.md` was kept as a deprecated redirect pointing callers to `delegate-implementer`. The owner chose to keep `implementer.md` indefinitely as a non-exposed redirect pointer (rather than a T3 deletion in 0.56).

Source inspection shows it is currently NOT hidden: `agents-plugin-wsflow/rsrc/implementer/implementer.md:6-8` still declares `tier: medium`, `tier-role: implementer`, `tier-parent: implement:*`, which `agents-plugin-tool/internal/wsrsrc/tier_roles.go:33` loads into `agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:187` (UI nodes) and `agents-plugin-tool/internal/wsagent/agent_tools.go:287` (`agent.tiers`), alongside `agents-plugin-tool/internal/wsi18n/tables/*.json:5245` descriptions.

## Decisions

- Compatibility tier: **T0** (direct `playbook.read` / `playbook.render` of `implementer` continues to work via the redirect pointer; only discovery/tier-UI exposure is removed).
- Rejected: T3 full deletion of `implementer.md` on `track/0.56` (unnecessary breaking boundary when a hidden redirect pointer suffices).
- Preserve credential role `implementer` in `agents-plugin-tool/internal/mcp/playbook_vars.go:394` (still used by `delegate-implementer` and `prose-writer`).

## Constraints

- Existing direct `playbook.read(name: "implementer")` / `playbook.render(name: "implementer")` calls must continue returning the redirect pointer without error.
- Stored user tier-routing configs that still reference `implementer` must degrade gracefully without breaking settings load/save.
- Read `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/config-settings-ui.md`, and `ai-docs/manuals/testing.md` before editing.

## Phases

### Phase 1: Hide deprecated implementer stem from tier routing and dashboard discovery

Remove or filter deprecated discovery metadata for `implementer` across `implementer.md`, `tier_roles.go`, `dashboard_tier_routing.go`, `tier_routing.go`, `wsi18n`, and packaged-role tests (`tier_roles_test.go`, `tier_groups_packaged_test.go`, `playbook_render*_test.go`) while keeping the redirect file, manifest entry, credential `role: implementer`, and stored-config regression test coverage.