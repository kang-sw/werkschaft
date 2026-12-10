---
title: "결정론적 tickets.select Go 도구(리드 비노출) 및 Route Facts 스키마화"
related:
  261118-feat-ship-gate-facts: related
  261117-refactor-playbook-compression: related
---

# Deterministic Non-Lead tickets.select Tool and Route Facts Schema Projection

## Background

Currently `/lead-run` delegates queue selection to `ticket-selector` and `ticket-batch-selector` LLM subagents that paginate `tickets.query` and apply `blocked-by:`, lease, and ranking rules in prose (`rsrc/ticket-selector/ticket-selector.md:16-52`, `rsrc/ticket-batch-selector/ticket-batch-selector.md`). Mechanical queue pagination, dependency filtering, cycle detection, and ranking can be computed deterministically in Go by reusing existing helpers (`TicketsFindPage`, `AssigneeGateFor`, `loadOwnershipView`, `DispatchBlockForEnv`, `route_facts_parser.go`), while keeping semantic judgments explicit.

## Decisions

- Compatibility tier: **T0** for additive tool and optional structured outputs (preserve existing selector playbooks; any future retirement of old playbooks requires separate T3 assessment).
- MCP surface (settled 2026-12-10, item `(52)=a`): single `ws/tickets.select(mode: "single" | "batch")` tool, **hidden from leads (non-lead / worker-scoped visibility)** so it consumes 0 bytes of the lead tool-catalog budget (`29,876B / 30,000B`).
- Rejected: exposing `tickets.select` in the lead catalog, or splitting into two separate tools (`tickets.select` + `tickets.select_batch`).
- Preserve current semantics: surface `blocked_headings` on candidate records without auto-rejecting stale `## Blocked` sections (`internal/wsdoc/tickets.go:849-855`), and permit overlapping files in `batch` mode (`rsrc/ticket-batch-selector/ticket-batch-selector.md:40-42`).

## Constraints

- Do not break `internal/mcp/implement_resolver.go:195` (`facts are not a caller argument`) silently; any runtime Route Facts derivation/projection must intentionally update its contract and tests while leaving non-derivable judgments (`risk.*`, semantic anchor topic matching, prose prerequisites) explicit.
- Read `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/shipped-surface-boundary.md`, and `ai-docs/manuals/testing.md` before editing.

## Phases

### Phase 1: Implement non-lead tickets.select Go tool and deterministic Route Facts projection

Add non-lead/worker-scoped `tickets.select(mode: "single" | "batch")` tool handling full pagination, `impl/*` precedence, lease/assignee/dispatch-block checks, typed `blocked-by:` dependency & cycle checks, deterministic ranking, and `blocked_headings` reporting. Project deterministic Route Facts fields (explicit target paths -> manuals, anchor declarations, structured validation) cleanly alongside explicit semantic fields.