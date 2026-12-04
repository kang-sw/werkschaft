---
title: "todo/ 경량 티켓 delegate 단축 실행 규약과 ready/ 원칙 문구 정합"
sage-review: skipped
sage-review-design: skipped
completed: 2026-12-03
---

# Align `todo/` Trivial-Ticket Delegate Shortcut with `ready/` Convention Wording

## Background

During workflow dogfooding on 2026-12-03 (`(36)=b`), a minor prose mismatch surfaced between our bundled ticket conventions and the `lead-run` / `lead-delegate` playbooks:

- `agents-plugin-tool/internal/wsdoc/conventions/ticket-conventions.md:27` states unconditionally: *"only `ready/` entries are direct implementation targets."*
- `agents-plugin-wsflow/rsrc/lead-run/lead-run.md:14-16` already authorizes a practical escape hatch: *"A trivial ticket may be delegated instead, then closed citing the commit."*
- `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md:20` states: *"A ticket already owns the work -> `lead-run`."*

This leaves leads unsure whether delegating a trivial 1–2 file `todo/` ticket without running the full 8–12 minute `ticket-handler` + Sage `ready/` promotion ceremony violates the workflow contract.

## Decisions

- **(36)=b (Owner 2026-12-03):** Keep `ready/` (with fact-population and configured Sage review) as the standard execution gate for normal/multi-module/design-sensitive tickets, while explicitly documenting the narrow trivial-ticket delegate exception across `ticket-conventions.md`, `lead-run.md`, and `lead-delegate.md` so all three documents agree without contradiction.
- **Compatibility tier: T0 transparent.** Shipped prose/playbook alignment only; zero MCP schema, store, or tool behavior changes.

## Constraints

- Follow `ai-docs/manuals/skill-authoring.md` (concise, current-model-friendly rules; no redundant prose bloat).
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral shipped text only; do not mention this repository's internal session split).
- Follow `ai-docs/manuals/wsflow-mirroring.md` (regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded package assets via `generate-package-assets.py` after editing `agents-plugin-wsflow/rsrc/`).
- Keep the trivial-ticket shortcut explicitly bounded (e.g., 1–2 files, clear scope, zero design/compatibility risk; closed via `ws/tickets.close` citing the commit) so normal tickets do not silently bypass `ready/` / Sage review.

## Phases

### Phase 1: Reconcile wording across convention and playbooks, and sync package assets

1. **Align `agents-plugin-tool/internal/wsdoc/conventions/ticket-conventions.md`:**
   - Right beside the `ready/` direct-implementation rule (~lines 23–31), add a concise one-sentence note matching `lead-run.md`: standard execution targets `ready/` (after fact-population and configured Sage review), with an explicit narrow exception that a trivial `todo/` ticket (bounded 1–2 file change with zero design/compatibility risk) may be executed directly via `lead-delegate` and closed citing the commit.
2. **Align `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md` and `agents-plugin-wsflow/rsrc/lead-run/lead-run.md`:**
   - Ensure `lead-delegate.md:20` ("A ticket already owns the work -> `lead-run`") notes the same trivial-ticket exception (`lead-run.md:14-16`), and verify `lead-run.md:14-16` clearly states that trivial `todo/` or `ready/` tickets may take the delegate-and-close shortcut without `ready/` promotion overhead.
3. **Sync mirrors and verify:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and embedded assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py`).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, `python3 -m unittest discover agents-plugin-wsflow/tests`, and targeted Go tests (`./internal/wsdoc`, `./internal/wsrsrc`, `./internal/wspackage`, `./internal/mcp`) on `w5090`.


## Resolution (2026-12-03)

Completed via Track B lightweight delegate fast-track: aligned `ticket-conventions.md`, `lead-delegate.md`, `lead-run.md`, and `rsrc/manifest.json` in commit `dadad11acf89` (merged to `develop` in `9dabe0fca9e9`). Verified with targeted remote Go tests, local asset generation check, focused Python contract tests, and clean `code-review-lite` (`e26320eb-01-findings.md`).
