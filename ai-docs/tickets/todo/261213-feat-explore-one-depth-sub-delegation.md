---
title: "탐색(explore) 중형 이상 1단계 하위 explore:small 위임 허용"
---

# Allow one-depth sub-delegation for explore investigations

## Background

Broad `explore` investigations can exhaust the caller's context when one agent must inspect every independent branch itself. Allowing bounded helper delegation gives medium-and-larger exploration callers a way to split broad read-only discovery while preserving a strict recursion boundary and the existing runtime safety caps.

## Decisions

- `(3814)=a`: Allow `explore:medium` and higher to spawn 1-depth child `explore:small` helpers to avoid context bloat on broad investigations, while keeping `explore:small` and depth-2 (grandchild) explorers strictly leaf-only (no further delegation / zero recursion). Reuse the existing runtime tier cap (`child <= caller`, `wsagent/agent_spawn.go:243-253`) and authority cap (`read-only`, `wsagent/agent_spawn.go:136-142`).
- `(3815)=b`: Track as a `todo/` backlog ticket first; defer implementation until after the P0 compaction infinite-loop hotfix and chat-panel FE overhaul settle.

## Open Decision Queue

- `(3816) [open] [technical]`: T0 frontmatter representation — prefer a non-`"true"` frontmatter token or separate key (e.g., `delegates: shallow` or `delegates: false` + `delegate_max_depth: 1` + `delegate_min_tier: medium`) over setting `delegates: true` alone, because existing binaries parse `meta.Delegates = s == "true"` (`internal/wsrsrc/loader.go:326-329`) and would otherwise allow 4-level recursion on older binaries. With a non-`"true"` representation, older binaries safely stay leaf-only (Pure T0).
- `(3817) [open] [technical]`: Child target scope for `explore:large` — whether `explore:large` delegates strictly to leaf `explore:small` or any strictly lower read-only `explore` tier (`small`/`medium` with depth-2 forced leaf-only).

Last ID: (3817)

## Constraints

- Apply the matching implementation-convention manuals for `agents-plugin-wsflow/` and `agents-plugin-tool/internal/`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md`.
- Target compatibility tier: T0. The frontmatter representation must account for existing parsing at `internal/wsrsrc/loader.go:326-329`; older binaries must remain safely leaf-only.
- Preserve the existing resource model and source-of-truth flow. Relevant anchors are `agents-plugin-wsflow/rsrc/explore/explore.md:4,6` (`delegates: false`, `tier: small`), `agents-plugin-tool/internal/wsrsrc/wsrsrc.go:25`, `agents-plugin-tool/internal/wsrsrc/loader.go:315,326-329`, and `agents-plugin-tool/internal/mcp/playbook_render.go:315-317`.
- Preserve the existing playbook/profile and child-process enforcement paths at `agents-plugin-tool/internal/wsagent/agent_playbook.go:76-78,158-163`, `agents-plugin-tool/internal/wsagent/runner_process.go:273-275`, and `agents-plugin-tool/internal/wsagent/children.go:63-65,84-101,211-224`.
- Preserve the runtime spawn bounds at `agents-plugin-tool/internal/wsagent/agent_spawn.go:58-68,136-142,243-253` and the built-in profile wiring at `agents-plugin-tool/internal/wsagent/builtin.go:110-112`.
- Do not widen authority beyond `read-only`, bypass the caller tier cap, or permit recursion from `explore:small` or depth-2 explorers.

## Phases

### Phase 1: Runtime 1-depth / min-tier delegation gate, explore playbook update, and tests

Implement the resolved frontmatter representation and parsing, enforce the delegation marker/profile policy for depth-2 and `explore:small` callers, update `explore.md`, and synchronize its manifest and embedded package assets. Add focused unit tests covering frontmatter compatibility, minimum-tier and depth limits, leaf-only behavior, and the existing tier and authority caps. Verify the changed package with the applicable type/build checks and isolated tests.
