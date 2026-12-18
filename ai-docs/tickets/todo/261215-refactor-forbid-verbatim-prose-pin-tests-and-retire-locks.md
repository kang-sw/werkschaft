---
title: "문구 원문 고정 테스트 금지 규칙 명문화 및 기존 Go·Python 원문 고정 검사 정리"
related:
  261215-feat-review-scope-envelope-rebalance-and-integration-sweep: Ticket 1 Phase 1 retires the 6 brittle assertions in implement_todos_test.go directly touched by Prose v3.1; this ticket codifies the general rule and retires the remaining ~70+ verbatim prose locks
---

# Codify Prohibition on Verbatim Prose-Pin Tests and Retire Existing Go and Python Prose Locks

## Background

During `84b1f825f5` (2026-09-09, `docs(manual): re-baseline skill-authoring on current-model readers`), an Owner precedent relaxed a doctrine-phrase pin in `agents-plugin-tool/internal/mcp/playbook_tools_test.go` to frontmatter-only inspection, but that precedent lived only in commit `## AI Context` and was never codified into project manuals. Three months later, `fd28daccf0` and `55ed0ff34d` (2026-12-09) added new verbatim prose locks back in (`agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-620`, `agents-plugin-tool/internal/mcp/implement_todos_test.go:166-172`).

Verbatim prose-pin tests force wording compressions and clarifications to either break unrelated tests or append redundant clauses behind legacy strings. An audit across Go and Python test suites identified ~70+ remaining verbatim prose locks outside the 6 `implement_todos_test.go` assertions handled in `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` Phase 1:

- `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-620`: 11 verbatim Lite checklist labels and 8 forbidden Fit label strings.
- `agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:84,92-94`: verbatim gate-heading prose locks (`"Gate 1 — contract and shape-change sweep"`, `"Gate 2 — deleted-invariant accounting"`, `"Gate 3 — non-vacuous verification"`), mixed alongside genuine safety and tool-name guards (`fs.grep`, `fs.read`, `ws.exec.shell` ban, no `{{`, no `\brg\b`).
- `agents-plugin-tool/internal/mcp/implement_todos_test.go`: any remaining verbatim prose locks outside the 6 assertions replaced in `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` Phase 1.
- `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`: 67 `assertIn` / `assertNotIn` assertions across 27 methods in 497 lines (e.g., `:74-82`, `:108`, `:113-123`, `:128-130`, `:296-314`, `:318-330`, `:363-443`).

## Decisions

- `(4786)=a`: Codify the `'no verbatim prose-pin tests (except option/config/mode branching, rendering/template-substitution, regenerable harness goldens, structural/manifest/i18n/tier parity, and security/tool-name guards)'` rule in project manuals and retire the ~70+ existing verbatim prose locks in a dedicated post-v0.55.9 ticket, separate from `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` (whose Phase 1 already cleans up the 6 `implement_todos_test.go` pins it directly touches).
- `(4792)=ok`: Placement & status — standalone 2-phase `refactor` ticket `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks` in `todo/` for the post-v0.55.9 queue, decoupled from `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` per `(4786)=a`.
- `(4793)=ok`: Compatibility tier **T0 transparent** — modifies repo-local manuals and Go/Python test suites only; zero shipped runtime, MCP, or on-disk store changes.
- `(4794)=ok`: Place the canonical `'no verbatim prose-pin tests'` rule in `ai-docs/manuals/testing.md` with a concise cross-reference next to `ai-docs/manuals/skill-authoring.md:46-48` (delegate-prompt exemption) — keeps `testing.md` as the single source of truth for test-authoring rules while surfacing the pointer where prompt/skill authors look (`AGENTS.md` `### Implementation Conventions` already binds both manuals).
  - *Rejected:* Duplicating the full rule prose in both `ai-docs/manuals/testing.md` and `ai-docs/manuals/skill-authoring.md` (creates a second copy that can drift from the single test-authoring authority).

## Constraints

- **Implementation Conventions (read before editing matching paths):**
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
- **Preserved legitimate contract tests (MUST NOT be weakened or retired):**
  - **Option, config, and mode branching:** e.g., review mode selection (`lite`, `full`, `single`, `none`), config override precedence, and capability gating.
  - **Rendering and template-substitution checks:** `{{.` variable substitution, no unsubstituted placeholders (`strings.Contains(body, "{{")`), and credential-splice verification (`TestRenderGoldenShippedPhase4Delegates` in `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:531-566`, `playbook_audit_rules_test.go:78`).
  - **Regenerable harness goldens:** `agents-plugin-tool/internal/mcp/testdata/harness-wording/*.golden` (`playbook_harness_golden_test.go`).
  - **Structural, manifest, i18n, and tier parity:** `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`, `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go`, `agents-plugin-tool/internal/wsi18n/playbook_test.go` (frontmatter description ↔ 11-locale parity), `agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go` (`generate-package-assets.py --check`), and `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`.
  - **Security, read-only, and tool-name guards:** MCP tool-response schema contracts, required MCP tool-name presence (`fs.grep`, `fs.read`), `ws.exec.shell` ban during read-only reviews, and `\brg\b` ban (`playbook_audit_rules_test.go:34-36,84`).
- **Go test discipline (`ai-docs/manuals/testing.md`):** Any modified Go test must comply with `wstestutil` unified wait criteria and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` with zero new baseline entries.
- **Host-neutral verification execution (`(3909)=a`):** Never hardcode machine-specific remote profile names in commands or notes. Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use `ws/exec.locked` with a configured remote offload profile when present, or omit `profile` for local `ws/exec.locked` when none is configured.

## Phases

### Phase 1: Codify the no-verbatim-prose-pin rule in project manuals

Record the `'no verbatim prose-pin tests'` policy and its explicit allowlist of exempted contract categories in project manuals per `(4794)=ok`:

1. **Canonical test-authoring rule:** Add the prohibition on verbatim prose-pin tests and the exact six-category allowlist from `(4786)=a` (option/config/mode branching, rendering/template-substitution, regenerable harness goldens, structural/manifest/i18n/tier parity, and security/tool-name guards) to `ai-docs/manuals/testing.md`, citing why verbatim prose locks block legitimate playbook compression without validating behavior.
2. **Skill-authoring pointer:** Add a concise cross-reference next to the delegate-prompt exemption in `ai-docs/manuals/skill-authoring.md:46-48` pointing authors and reviewers to the canonical test-authoring rule so prompt-change tests verify structural, mode, or tool contracts rather than prose wording.
3. **Verification:** Confirm manual cross-references match `AGENTS.md` `### Implementation Conventions` and run any doc/manual lint or contract tests if applicable (manual-only phase; no Go/Python test behavior changed yet).

### Phase 2: Audit and migrate ~70+ existing Go and Python verbatim prose locks to structural and behavioral contracts

Builds on Phase 1's codified manual rule to audit and retire or migrate existing verbatim prose locks across Go and Python test suites while leaving every preserved contract category intact:

1. **`agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-620`:**
   - Retire the 11 verbatim Lite checklist label pins and 8 forbidden Fit label pins; replace with structural verification that `code-review-lite` renders non-empty `## Checklist` and `## Out of scope` sections, carries medium tier and `review:*` parent metadata, and includes `code-reviewer` without leaking unsubstituted `{{.` placeholders.
2. **`agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:84,92-94`:**
   - Replace verbatim gate-heading string pins (`"Gate 1 — contract and shape-change sweep"`, `"Gate 2 — deleted-invariant accounting"`, `"Gate 3 — non-vacuous verification"`) with structural gate presence / non-duplication checks, while retaining real safety and tool-name guards (`fs.grep`, `fs.read`, `ws.exec.shell` ban, `agent.spawn_playbook` hosted-only boundary, no `{{`, no `\brg\b`).
3. **`agents-plugin-tool/internal/mcp/implement_todos_test.go`:**
   - Audit every assertion outside the 6 retired in `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` Phase 1 and migrate any remaining verbatim prose locks to behavioral/structural checks (mode branching, role names, protocol tokens).
4. **`agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`:**
   - Audit all 67 `assertIn` / `assertNotIn` assertions across the 27 test methods (including `:74-82`, `:108`, `:113-123`, `:128-130`, `:296-314`, `:318-330`, `:363-443`).
   - Retire pure verbatim prose locks and migrate true contract assertions to frontmatter fields, role/tier/authority invariants, structural section/schema presence, or tool-name/placeholder guards without duplicating prose sentences.
5. **Verification:**
   - Run host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `go -C agents-plugin-tool test -race ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/mcp/...`
     - `go -C agents-plugin-tool vet ./...`
