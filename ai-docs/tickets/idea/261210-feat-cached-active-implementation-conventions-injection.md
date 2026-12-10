---
title: "AGENTS.md Implementation Conventions 캐싱 기반 능동 주입"
related:
  261117-refactor-playbook-compression: related
  261125-feat-ws-daemon-prompt-injection-mcp-output-budget: related
---

# Cached Active Injection of AGENTS.md Implementation Conventions

## Background

`AGENTS.md` defines `### Implementation Conventions` (`| paths | manual |`) as a live obligation before editing matching files (`AGENTS.md:176-193`), currently enforced only via worker prose (`delegate-implementer.md:42-43`) and ticket fact population (`ticket-fact-populator.md:44-50`). No Go parser exists yet in `internal/mcp/` or `internal/wsdoc/`.

## Decisions

- Compatibility tier: **T0** (additive runtime text and optional inputs; existing render/route calls stay valid).
- Deterministic matching only (no prose heuristics): parse the `| paths | manual |` table supporting directory prefixes, exact file paths, glob wildcards (e.g. `dashboard-settings*`), and comma-separated multi-path cells.
- Injection payload (settled 2026-12-10, item `(51)=a`): inject **matched manual paths and required-reading obligation list only**, never inline full manual bodies. Preserve the existing `AGENTS.md` prose fallback when target paths are unspecified or expand mid-task.
- Rejected: inlining full manual contents into prompts (bloats prompts by tens of KB on multi-manual paths such as `internal/mcp/` and violates hot-path file I/O constraints).

## Constraints

- Must comply with `ai-docs/manuals/performance.md`: bounded per-canonical-worktree cache with idle eviction and V3-safe file access (`internal/wsstate/read_cache.go` `ReadFileCachedWithLease`, `internal/wsdoc/tickets_cache.go`, `internal/wsdashboard/file_cache.go` patterns); never `os.ReadFile` per hot render call.
- Must comply with `ai-docs/manuals/shipped-surface-boundary.md` (generic `AGENTS.md` hook, no devenv-only paths hardcoded in shipped code/text), `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/ws-mcp.md`, and `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Implement cached AGENTS.md conventions parser and render/route injection

Build a reusable cached parser + Windows-safe path/glob matcher modeled on `internal/wsreview/binding_anchor.go` + `read_cache.go`. Wire matched path + read-obligation injection into `internal/mcp/playbook_render.go` and `internal/mcp/session_state.go` (settle exact optional target-path input channel, cache eviction TTL/cap, and fallback behavior before `ready/` promotion).