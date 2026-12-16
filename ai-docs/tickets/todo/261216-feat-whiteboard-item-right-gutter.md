---
title: "화이트보드 항목 카드 우측 빈 여백 UX 개선 (고지·기술·확인 2단 풀폭 레이아웃)"
---

# Full-Width Two-Tier Layout for Open Announced, Technical, and Check Item Cards

## Background

Open whiteboard item rows for the `announced` / `technical` classes (`node-ack`) and the `check` class (`node-check`) render their action controls — ask-jump timestamp chip, hold toggle, reject toggle (check rows), and note/edit toggle — as siblings of the wrapping `label.ack` / `label.ck` label inside a flex-wrap row (`.arow` / `.ckrow`, `page-items.css:280,306`). The short control stack sits at the top right while the label's rationale (`.why`) and links wrap over multiple lines, leaving an awkward empty right gutter below the controls. The `.card.policy` card already demonstrates the target shape: a two-tier card with a `.cbar` header row (id/tag/title plus inline actions) and a full-width `.cbody` (`page.tmpl:105-109`, `page-items.css:102-112`). This ticket aligns the open ack/check rows with that pattern without touching answered/locked markup or the byte oracle.

## Verified Source Evidence

- `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:119` — `node-ack`: the `.arow` row is `label.ack` (checkbox `<input>` + `.atext` holding `.head` with id / `.tag {{.Class}}` / title, one `.why` span per rationale line, and the links template) followed by controls outside the label: the `askjump` timestamp chip (`page.tmpl:84`), `wb-hold-toggle`, `note-toggle` (`data-bpc-trigger="ack-note"`), and a direct `.bpc-pill-slot` child.
- `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:133` — `node-check`: the open branch mirrors ack (`label.ck` + `.atext` with `checkhead` at `page.tmpl:135`) with sibling controls `askjump`, `wb-hold-toggle`, `no-toggle` (`data-bpc-trigger="check-reject"`), `note-toggle` (`check-note`), and a direct `.bpc-pill-slot`; the answered/locked `ckrow no|done` branch is the `{{else}}` on the same line.
- `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:105-109` — `node-policy`: the two-tier `.card.policy` reference layout (`.cbar` header with inline actions, full-width `.cbody`, `.bpc-pill-slot`).
- `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` — current row layout and test-pinned rules: `.card` / `.cbar` / `.cbody` at `:102-112`; `.atext .links` full-width wrap at `:241`; `.arow` / `.ckrow` flex-wrap rows at `:280` / `:306` (control band wrapping at narrow viewports) with row separators at `:286` / `:307`; `.ack .atext` / `.ck .atext` at `:293` / `:315`; held inset bar and dim/restore at `:274-276` (`.arow.wb-held .atext, .ckrow.wb-held .atext { opacity: .62; }` plus `:hover`/`:focus-within` restore) versus `.card.policy.wb-held .cbody` at `:272-273`; `.tag.technical` / `.tag.announced` at `:290-291`; answered/locked check styles at `:322-336`. Lines pinned by `TestExpandedQuietTopicCardCSS`: `:2` (`.topic`), `:92`, `:94-95`, `:98-99`.
- `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl:100` (`ack`) and `:113` (`check`) — the pre-split byte-oracle mirrors of the live rows (`policy` mirror at `:87`).
- `agents-plugin-tool/internal/wswhiteboard/board_json_test.go:100` — `TestBoardJSONParityAndLegacyBytes` embeds the legacy templates (`:22-30`) and byte-compares them against `AssembleBoardHTML()` for fixtures that include `technical`, `announced`, and `check` items plus held items (`:104-115`).
- `agents-plugin-tool/internal/wswhiteboard/stream_test.go:490-513` — `TestExpandedQuietTopicCardCSS` runs exact LF-sensitive substring checks over the assembled stylesheet bundle (`wantAll` `:497-505`, `wantNone` for `details.tdoc` `:506`, `:has` guard regex `:507-512`); the bundle is the ordered `pageStyleFiles` list at `render_assets.go:31-42`, led by `page.css`, `page-items.css`, `page-stream.css`, loaded through `whiteboardTestAsset` (`asset_source_test.go:10-13`).
- Item classes: `store.go:33-34` (`ClassTechnical`, `ClassAnnounced`); `board_json.go:83` enumerates the open card classes `policy/technical/announced/check`.

## Decisions

- **(5021)=a (Owner confirmed):** Align open announced / technical / check whiteboard item cards with the `.card.policy` two-tier layout (header + full-width body):
  - Open `.node-ack` and `.node-check` items currently keep the right-side controls column (`timestamp / hold / reject / edit`) spanning the entire vertical height alongside multi-line rationale and links, creating an awkward empty right gutter.
  - Restructure open `.node-ack` and `.node-check` rows into a two-tier layout matching `.card.policy`: row 1 holds checkbox + title + inline action controls; row 2 spans full width across the text and actions columns for the rationale (`.why`) and links.
  - Retain native `label.ack` / `label.ck` enclosing their direct `<input>`, title, and rationale (preserving click-to-toggle accessibility); keep row IDs, `data-id`, direct `.bpc-pill-slot` children, and answered/locked markup unchanged.
  - Wrap open-row rationale/links in `.item-body` and timestamp/hold/reject/edit in sibling `.item-actions`; use a checkbox/text/actions CSS grid across the `display: contents` label and `.atext`; apply held dim/restore rules to visible `.atext` child bands (since `display: contents` has no paint box); retain inset bars, rounded groups, separators, and narrow-viewport control band behavior.
  - *Rejected:* leaving the right-side controls column full-height with an empty gutter under the controls; shrinking or removing action buttons.

## Constraints

- Implementation Conventions manuals:
  - `ai-docs/manuals/shipped-surface-boundary.md` — `agents-plugin-tool/` is a shipped surface; keep any downstream-facing text host-neutral.
  - `ai-docs/manuals/release-compatibility.md` — preserve the pure-T0 verdict; if implementation ever requires a cross-version wire, store, or config change, stop and re-grade before proceeding.
  - `ai-docs/manuals/performance.md` — the change is static template/CSS markup only; introduce no new render-time work and no changes to asset assembly beyond the byte-oracle mirrors.
  - `ai-docs/manuals/testing.md` — any new or modified Go test follows the unified wait criteria (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, no raw timers; `TestTestwaitRatchet`).
  - `ai-docs/manuals/dashboard-style.md` — canonical tokens, surfaces, and interaction patterns for dashboard/whiteboard styling.
  - `ai-docs/manuals/frontend-authoring.md` — frontend authoring and runtime contract; condition-based waits in any JS/TS test touched here.
  - `ai-docs/manuals/live-ui-workflow.md` — FE-first live-source worktree loop and generated-asset parity handoff.
- **Compatibility Tier:** pure **T0** — HTML template + CSS layout change only; no schema, JSON protocol, or storage changes. `agents-plugin-tool/frontend/src/board-json/assemble.ts` and `patch.ts` consume server-rendered HTML generically, so zero client renderer edits are required.
- **Synchronized byte oracle:** `TestBoardJSONParityAndLegacyBytes` (`board_json_test.go:100`) compares live projection HTML against `testdata/board-json-legacy/page.tmpl` (precedent `7bfac5282e`). Intentional `.node-ack` / `.node-check` markup edits MUST be mirrored in `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl` (`ack` `:100` / `check` `:113` definitions) rather than weakening the test. If `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` fails on asset hash drift, regenerate it per precedent `08df10b786`.
- **CSS substring & LF-ending guard:** `TestExpandedQuietTopicCardCSS` (`stream_test.go:490-513`) runs exact LF-sensitive substring checks over the concatenated stylesheet bundle assembled from `pageStyleFiles` (`render_assets.go:31-42`; led by `page.css`, `page-items.css`, `page-stream.css`). Keep edits to `page-items.css` purely additive with LF line endings; never reflow or alter lines 2, 92, 94-95, or 98-99; never add `details.tdoc`; guard any new `.topic.quiet :has(...)` rule with `[data-size]`.
- **Unified test wait criteria:** follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` for every new or modified test.
- **Host-neutral heavy verification:** before running the Go tests below, inspect local `exec.lock_profiles` via `ws/config.get` or `local-machine-context.local.md`; use `ws/exec.locked` with the configured remote offload profile if one is present, otherwise omit `profile` and run locally. Never hardcode a machine-specific remote profile name in this ticket.

## Phases

### Phase 1: Full-width 2-tier layout for open announced, technical, and check item cards

Restructure the open `.node-ack` and `.node-check` rows into the `.card.policy`-style two-tier layout per decision `(5021)=a`: header row with checkbox, title, and inline action controls; full-width body row for rationale (`.why`) and links wrapped in `.item-body`, with the timestamp/hold/reject/edit controls grouped in a sibling `.item-actions`. Keep the native `label.ack` / `label.ck` click-to-toggle semantics, row IDs and `data-id` anchors, direct `.bpc-pill-slot` children, and all answered/locked (`ckrow no|done`) markup unchanged. Mirror every intentional markup change in the legacy byte-oracle template so `TestBoardJSONParityAndLegacyBytes` stays strict.

Scope: `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (`node-ack` `:119`, `node-check` `:133`), `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` (additive-only edits per the guard above), `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl` (`ack` `:100` / `check` `:113`) — plus `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` only if asset hash tests require regeneration.

Verification (host-neutral):

1. `cd agents-plugin-tool/frontend && node build.mjs --install`
2. `npm run --prefix agents-plugin-tool/frontend typecheck` and `npm test --prefix agents-plugin-tool/frontend`
3. `python3 agents-plugin-tool/scripts/generate-package-assets.py` (run from the repository root)
4. Go tests via `ws/exec.locked` (configured remote offload profile if present per `ws/config.get`, else local; run from `agents-plugin-tool/`): `go test -run 'TestExpandedQuietTopicCardCSS|TestBoardJSONParityAndLegacyBytes' ./internal/wswhiteboard` and `go test -short ./internal/wswhiteboard/... ./internal/frontendcontract/...`
5. Visual / native-label click verification on a live or rendered board: open announced/technical/check items, held state (dim plus hover/focus restore), narrow viewport (control band wrapping), and answered state.
6. Independent full code review per project `review_phase=full`.