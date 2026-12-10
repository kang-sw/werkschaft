---
title: "Wave 2 잔여 플레이북 소규모 정리 및 보조·샘플 점검"
related:
  261117-refactor-playbook-compression: related
---

# Wave 2 Residual Playbook Cleanup and Untouched Auxiliary Audit

## Background

Wave 1 (Branches 1–3) overhauled core worker, review, ticket, and ship playbooks, and active Wave 2 focus narrowed to `lead-coauthor-paged-document` because most other `lead-*` playbooks were recently reworked. Several small verified residuals remain across `lead-workflow-manual`, core sections, and untouched auxiliary/sample playbooks.

## Decisions

- Compatibility tier: **T0** (prose/clarity refinements preserving existing contracts, Go injection anchors, and harness goldens).

## Constraints

- Preserve Go literal injection anchors (e.g. `### Spawning helpers` at `internal/mcp/playbook_tools.go:54`), hash-matched lead sections (`TestCorePlaybookReadRequiresInstalledSection`, `TestCoreWrappersRenderCleanly`), `TestHarnessWordingGolden`, and `whiteboard.md:73` (`7930c8fc39` proactive assumed-answer rule).
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, and `ai-docs/manuals/testing.md` before editing.

## Phases

### Phase 1: Clean up verified Wave 2 residuals and audit remaining auxiliary playbooks

- Fix remaining blanket full-output read instruction at `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:23`.
- Clarify explicit `authority` (`"read-only" | "workdir-write" | "full"`) requirements for raw `agent.spawn` fallback (`lead-workflow-manual.md:81-82`, `delegate-section.md:21`).
- Re-verify `Maximum delegation` boundary for ticket authoring (`ticket-section.md:3,47` vs `ticket-handler.md:15`).
- Perform light contract/authoring audit on untouched small auxiliary and sample resources: `prose-writer`, `fresh-read-doc-auditor` (including scope vs description mismatch and `prose-writer` vs `delegate-report` adjacent-file tension), `reviewer`, `web-research`, `compaction-summary`, `delegate-sample`, `sample-conventions`, `sample-playbook` (default & codex).