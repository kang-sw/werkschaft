---
title: "ws:view 작성 가이던스 안티패턴 보강 및 .wsv-em code 이중 칩 리셋"
related:
  - 261203-feat-ws-view-schema-warnings-and-kv-block-layout
completed: 2026-12-03
---

# Strengthen `ws:view` Authoring Guidance and Reset Nested `.wsv-em` Code Chips

## Background

Dogfooding `p32` (`mcp-code-mode-ws-do`) exposed severe readability loss from authoring errors: hallucinated `<v:section>`/`<v:p>` silently dropped four section headings; 80–120 character prose was packed into scalar `<v:kv k="..." v="..."/>`; and a multi-word clause plus inline `` `ws/do` `` was wrapped in `<v:em>`. Two gaps remain outside `261203-feat-ws-view-schema-warnings-and-kv-block-layout`: `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (lines 10–24, 58–60) has only a syntax table, with no anti-pattern or component-selection guidance; and `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css` (lines 216–223, 1548–1555) nests `.wsv-view code`'s chip styling inside `.wsv-em` without a `.wsv-em code` reset, producing a double chip.

## Decisions

- **(62)=b:** Ship a Track B (`todo/`) two-file fix: authoring guidance in `ws-view.md` plus a `.wsv-em code` CSS reset, using lightweight `/lead-delegate` execution and closing with the implementation commit. Defer scalar `<v:kv>` CSS layout changes until `261203-feat-ws-view-schema-warnings-and-kv-block-layout` has been evaluated in practice.
- **Compatibility tier: T0.** This changes embedded convention prose and adds a CSS reset only; it changes no wire protocol, MCP schema, or on-disk store.

## Constraints

- Follow `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin-tool/`, `ai-docs/manuals/skill-authoring.md` for `agents-plugin-tool/internal/wsdoc/conventions/`, `ai-docs/manuals/dashboard-style.md` for `agents-plugin-tool/internal/wswhiteboard/assets/`, and `ai-docs/manuals/release-compatibility.md` plus `ai-docs/manuals/testing.md` for `agents-plugin-tool/internal/` and `agents-plugin-tool/`.
- Preserve the exact `.wsv-em-red` dark-theme CSS string asserted by `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs#L210`; add a separate `.wsv-em code` reset instead of changing any `.wsv-em-<tone>` block, and retain the existing hex-color bans at `ws-view.test.cjs#L207`.
- Keep `ws-view.md` crisp: composition/anti-pattern guidance must be 4–6 lines maximum, following `skill-authoring.md` conciseness.

## Phases

### Phase 1: Add `ws-view.md` Composition/Anti-Pattern Guidance & `.wsv-em code` Reset

- Update `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` with concise guidance: use `<v:beat num="01" title="...">` for article sections and `<v:lead>`/Markdown paragraphs for prose (never invent `<v:section>` or `<v:p>`); keep `<v:kv k="..." v="..."/>` for short scalar values such as numbers, flags, and paths; use `<v:grid>` + `<v:metric>` for headline stats, Markdown tables or `<v:card>` bullets for comparisons/explanations, and `<v:deep>` for detail; keep `<v:em>` to 1–3 punch words (a filled inline chip), avoiding multi-line clauses and inline `<code>`.
- Add `.wsv-em code { padding: 0; background: transparent; border-radius: 0; color: inherit; font-weight: inherit; }` (or a minimal equivalent) to `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css` without modifying existing tone rules.
- Add/update the focused CSS assertion in `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs`; run `node --test` and targeted `go test ./internal/wswhiteboard/... ./internal/wsdoc/...` on w5090.


## Resolution (2026-12-03)

Landed via Track B lightweight delegate in commit da3ab510051cc70ed5c7fab25f255a652eb9836b (merged to develop at 2a96a86b3a31389af4b05fe83fea96e9df1ef2f2). Added concise ws:view composition/anti-pattern guidance in ws-view.md, independent .wsv-em code double-chip reset in ws-view.css, and focused regression coverage in ws-view.test.cjs. Verified locally (node --test ws-view.test.cjs 15/15), remotely on w5090 (wsdoc & wswhiteboard), and passed code-review-lite (0920ed89-01-findings.md: clean).
