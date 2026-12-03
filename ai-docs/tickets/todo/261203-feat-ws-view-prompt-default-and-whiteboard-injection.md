---
title: "ws:view 프롬프트 기본값 전환 · 화이트보드 전용 ws-view.md 자동 주입 및 채팅 인라인 뼈대"
related:
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: splits out prompt-cleanup & WhiteboardOnly ws-view.md injection so prompt adoption lands immediately ahead of 3-tier diagram card UI
---

# Default `<ws:view>` Prompt Guidance, `WhiteboardOnly` Convention Injection, and Inline Chat Cheat-Sheet

## Background

Audit on `develop` (`f8ab405e` / `a2b9387`) shows that lead agents continue falling back to plain Markdown instead of `<ws:view>` for structured explanations and diagrams because of four compounding prompt and instruction gaps:

1. `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` (`(09)=a`) is still in `ready/` unimplemented, so its `WhiteboardOnly` `ws-view.md` injection and `whiteboard.md` prompt cleanup have not landed.
2. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26) uses weak conditional opt-in phrasing, and `workflow.prefer_diagram` defaults to `off` (`agents-plugin-tool/internal/mcp/server_config.go:23`).
3. Both `whiteboard.md:23` and `agents-plugin-tool/internal/wsagent/runner_instructions.go:118` impose a `convention.read(name: "ws-view")` tool-call gate (non-direct via `ws/call` on `agy`) without providing an inline syntax cheat-sheet in `instructions.md`.
4. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118) never mentions `<ws:view>`.

## Decisions

- **Compatibility tier: T0 transparent.** Shipped prompt text and hosted `instructions.md` assembly only; no MCP tool, wire protocol, persisted store, or config schema change.
- **D1 — Track B split (`(82)=b`, building on `(09)=a`):** Ship prompt adoption fixes immediately as a small standalone Track B change without modifying `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`'s reviewed body. When the 3-tier card ticket later executes, its `WhiteboardOnly` injection and `whiteboard.md` rewrite are already satisfied, leaving only `depth-lock` doc cleanup in `ws-view.md` alongside the 3-tier card UI.
- **D2 — Default-on `<ws:view>` guidance for structured explanations (`lead-workflow-manual.md` + `whiteboard.md`):**
  - In `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118): explicitly connect structured explanations, architecture walkthroughs, comparisons, diagnoses, and trade-offs (in dashboard chat or whiteboard panels; skip short 1–2 line confirmations) to authoring `<ws:view>` (`<v:article>`, `<v:beat>`, `<v:compare>`, `<v:deep>`, and `<v:mermaid>` for diagrams) as the default presentation rather than plain Markdown walls/bullets.
  - In `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26): make `<ws:view>` the default for structured explanation, comparison, architecture, and diagram panels (keeping brief status notes plain), and avoid requiring an extra `convention.read` call when the convention is already injected in instructions.
- **D3 — Zero-tool-call syntax access (`agents-plugin-tool/internal/wsagent/runner_instructions.go`, lines 116–118):**
  - When `rec.WhiteboardOnly && rec.CompanionRole == ""`: append the full embedded `ws-view.md` convention once into `instructions.md` (per `(09)=a`), eliminating the `convention.read` tool-call tax completely for whiteboard-only leads.
  - For non-`WhiteboardOnly` hosted leads (`rec.CompanionRole != companionRoleWork`): replace the bare `convention.read` gate line with a compact 3–4 line inline `<ws:view>` cheat-sheet (column-0 `<ws:view>` start, `<wb:raw>` wrapping inside panels, core tags `<v:article>` / `<v:beat num title>` / `<v:lead>` / `<v:compare>` / `<v:deep>` / `<v:mermaid>`, Markdown enabled inside `<v:article>`), noting `ws/convention.read(name: "ws-view")` only for advanced tags or state expressions.

## Constraints

- **Downstream-neutral wording:** All shipped prompt text and `instructions.md` additions must remain strictly downstream-neutral (no devenv-only ticket stems, paths, or internal references).
- **Resource & package asset sync:** Regenerate `agents-plugin-tool/internal/wsrsrc/manifest.json` (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and verify `generate-package-assets.py --check`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Phases

### Phase 1: Default `<ws:view>` prompt guidance, `WhiteboardOnly` convention injection, and inline chat cheat-sheet

Update `lead-workflow-manual.md`, `whiteboard.md`, and `runner_instructions.go` so hosted leads default to `<ws:view>` for structured explanations without paying a `convention.read` round-trip, regenerate `wsrsrc/manifest.json`, and verify with targeted Go and package-asset checks.

**Deliverables:**

- `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118): default-on `<ws:view>` authoring guidance for structured explanations, walkthroughs, comparisons, diagnoses, and trade-offs (skipping 1–2 line confirmations).
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26): default `<ws:view>` guidance for structured panels without mandating `convention.read` when already injected.
- `agents-plugin-tool/internal/wsagent/runner_instructions.go` (lines 116–118): full embedded `ws-view.md` append for `rec.WhiteboardOnly && rec.CompanionRole == ""`, and compact 3–4 line inline `<ws:view>` cheat-sheet for non-`WhiteboardOnly` hosted leads (`rec.CompanionRole != companionRoleWork`).
- `agents-plugin-tool/internal/wsrsrc/manifest.json`: regenerated via `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`.
- Tests:
  - `agents-plugin-tool/internal/mcp/whiteboard_playbook_test.go`
  - `agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go`
  - `agents-plugin-tool/internal/wsagent/companion_lead_instructions_test.go` (or dedicated `runner_instructions` test) verifying both `WhiteboardOnly` full `ws-view.md` injection and non-`WhiteboardOnly` compact inline cheat-sheet output.

**Verification:**

- On `w5090`: `go test ./internal/wsagent ./internal/mcp ./internal/wsrsrc -count=1` (targeted tests covering instructions composition, whiteboard playbook, workflow manual reply split, and rsrc manifest).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
