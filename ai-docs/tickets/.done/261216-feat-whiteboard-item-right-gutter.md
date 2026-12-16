---
title: "화이트보드 항목 카드 우측 빈 여백 UX 개선 (고지·기술·확인 2단 풀폭 레이아웃)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a03a5c5f6cd67539
sage-review-completeness-reviewed: a03a5c5f6cd67539
completed: 2026-12-16
---

# Full-Width Two-Tier Layout for Open Announced, Technical, and Check Item Cards

## Background

Open whiteboard item rows for the `announced` / `technical` classes (`node-ack`) and the `check` class (`node-check`) render their action controls — ask-jump timestamp chip, hold toggle, reject toggle (check rows), and note/edit toggle — as siblings of the wrapping `label.ack` / `label.ck` label inside a flex-wrap row (`.arow` / `.ckrow`, `page-items.css:280,306`). The short control stack sits at the top right while the label's rationale (`.why`) and links wrap over multiple lines, leaving an awkward empty right gutter below the controls. The `.card.policy` card already demonstrates the target shape: a two-tier card with a `.cbar` header row (id/tag/title plus inline actions) and a full-width `.cbody` (`page.tmpl:105-109`, `page-items.css:102-112`). This ticket aligns the open ack/check rows with that pattern while preserving answered/locked markup and the strict byte oracle comparison (`board_json_test.go:100-115`); intentional markup changes must also update the legacy mirror.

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

- **(5050) Technical (auto-confirmed, design autonomous issue):** Preserve scoped Ctrl+A for box-less open-row `.atext` blocks by updating `assets/select-all.js` visibility handling to recognize visible rendered descendants of `display: contents` blocks. Keep disconnected/hidden content rejected and modal, terminal and input boundaries unchanged. Rejected: switching to subgrid, because it would replace the explicitly confirmed display-contents layout in (5021)=a; leaving the current rect-only test clears selection on the new rows (`select-all.js:14-16,31,58,67-73`).
- **(5051) Technical (auto-confirmed, design autonomous issue):** Regenerate the board JSON golden fixture unconditionally after the intentional markup/asset changes, then run the authoritative Go parity test without update mode. Rejected: conditional regeneration based only on frontend replay or whiteboard tests, because neither invokes `wsdashboard.TestBoardJSONGoldenParity` (`board_json_golden_test.go:370-399`).
- **(5052) Technical (auto-confirmed, design autonomous issue):** Add open-row-specific replacements for the control styles lost by nesting in `.item-actions`, transfer label padding to visible child bands, and place the direct `.bpc-pill-slot` across the full grid row. Rejected: relying on existing direct-child flex selectors, which no longer match the new structure and would shrink label hit areas; preserve answered/assumed row rules.

- **(5053) Technical (auto-confirmed, design autonomous issue):** When regeneration uses a configured remote profile, fetch the changed golden fixture back with `fetch_paths` before local parity/replay verification. Rejected: leaving the regenerated file only in the remote workspace, which keeps the committed local fixture stale.
- **(5054) Technical (auto-confirmed, design autonomous issue):** Extend the existing targeted `TestScopedSelectAllBrowser` fixture/script with open-row `.atext` cases and run that test alone to verify (5050) repeatably. Rejected: relying solely on manual Ctrl+A checks, because the shared selection handler already has automated modal/hidden/terminal/input coverage to retain.

- **(5055) Technical (auto-confirmed, design autonomous issue):** New selection regression cases click a visible `.head` or `.item-body` band and assert the enclosing `.atext` range separately, accounting for native checkbox toggling. Rejected: using the existing `clickSelect` helper unchanged on box-less `.atext`, which cannot be clicked at a fixed offset.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)

- Implementation Conventions manuals:
  - `ai-docs/manuals/shipped-surface-boundary.md` — `agents-plugin-tool/` is a shipped surface; keep any downstream-facing text host-neutral.
  - `ai-docs/manuals/release-compatibility.md` — preserve the pure-T0 verdict; if implementation ever requires a cross-version wire, store, or config change, stop and re-grade before proceeding.
  - `ai-docs/manuals/performance.md` — the change is static template/CSS markup only; introduce no new render-time work and no changes to asset assembly beyond the byte-oracle mirrors.
  - `ai-docs/manuals/testing.md` — any new or modified Go test follows the unified wait criteria (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, no raw timers; `TestTestwaitRatchet`).
  - `ai-docs/manuals/dashboard-style.md` — canonical tokens, surfaces, and interaction patterns for dashboard/whiteboard styling.
  - `ai-docs/manuals/frontend-authoring.md` — frontend authoring and runtime contract; condition-based waits in any JS/TS test touched here.
  - `ai-docs/manuals/live-ui-workflow.md` — FE-first live-source worktree loop and generated-asset parity handoff.
- **Compatibility Tier:** pure **T0** — HTML template + CSS layout change only; no schema, JSON protocol, or storage changes. `agents-plugin-tool/frontend/src/board-json/assemble.ts` and `patch.ts` consume server-rendered HTML generically, so zero client renderer edits are required.
- **Synchronized byte oracle:** `TestBoardJSONParityAndLegacyBytes` (`board_json_test.go:100`) compares live projection HTML against `testdata/board-json-legacy/page.tmpl` (precedent `7bfac5282e`). Intentional `.node-ack` / `.node-check` markup edits MUST be mirrored in `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl` (`ack` `:100` / `check` `:113` definitions) rather than weakening the test. Regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` unconditionally per (5051) and precedent `08df10b786`; the authoritative staleness check is `wsdashboard.TestBoardJSONGoldenParity`, not the frontend replay.
- **CSS substring & LF-ending guard:** `TestExpandedQuietTopicCardCSS` (`stream_test.go:490-513`) runs exact LF-sensitive substring checks over the concatenated stylesheet bundle assembled from `pageStyleFiles` (`render_assets.go:31-42`; led by `page.css`, `page-items.css`, `page-stream.css`). Keep edits to `page-items.css` purely additive with LF line endings; never reflow or alter lines 2, 92, 94-95, or 98-99; never add `details.tdoc`; guard any new `.topic.quiet :has(...)` rule with `[data-size]`.
- **Unified test wait criteria:** follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` for every new or modified test.
- **Host-neutral heavy verification:** before running the Go tests below, inspect local `exec.lock_profiles` via `ws/config.get` or `local-machine-context.local.md`; use `ws/exec.locked` with the configured remote offload profile if one is present, otherwise omit `profile` and run locally. Never hardcode a machine-specific remote profile name in this ticket.

## Prior Decisions

- f1ec5da5d2 (2026-12-11, commit): "preserve the committed wire DTO and TS mirror, legacy bytes, and existing template entry names (T0 additive API)." — bearing: constrains
- 1cd52823ca (2026-12-05, commit): "A check uses item:<id> for both rejection and plain notes because the wire grammar has one note slot." — bearing: constrains
- be1709ba44 (2026-11-19, commit): "Recap-only (.msg) panels keep their bar and hide the mark (no fold state)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names assets/page.tmpl, assets/page-items.css and testdata/board-json-legacy/page.tmpl under agents-plugin-tool/internal/wswhiteboard/; select-all.js compatibility fix, regenerated frontend golden fixture, and existing scoped-selection browser fixture/script. |
| scope.surface | internal | Internal whiteboard template/CSS rendering; no exported API change planned. |
| scope.new_public_symbol | no | Phase 1 adds CSS classes and markup wrappers only. |
| scope.new_type_contract | no | No wire DTO, Go signature or TypeScript type change in Phase 1. |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/board_json_test.go#L100-L115 and stream_test.go#L490-L513; wsdashboard/board_json_golden_test.go#L370-L399; golden-steps.json requires regeneration; existing wsdashboard.TestScopedSelectAllBrowser gains open-row cases. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl#L105-L109 supplies the policy two-tier reference; existing labels and popup controls are retained. |
| complexity.side_effect_risk | moderate | Moving controls affects direct-child CSS selectors, held dimming and label hit areas. |
| risk.correctness | moderate | Grid across display: contents must preserve checkbox activation, held state and narrow wrapping. |
| risk.fit | moderate | Policy layout must fit native ack/check labels and existing popup slots without changing locked rows. |
| risk.test | moderate | Byte parity and exact CSS guards constrain edits; visual layout and native label activation require the planned live check. |
| risk.security_or_contract | moderate | Preserve label accessibility, item IDs, data-id and popup keys; no wire/store/schema change planned. |

## Phases

### Phase 1: Full-width 2-tier layout for open announced, technical, and check item cards

Restructure the open `.node-ack` and `.node-check` rows into the `.card.policy`-style two-tier layout per decision `(5021)=a`: header row with checkbox, title, and inline action controls; full-width body row for rationale (`.why`) and links wrapped in `.item-body`, with the timestamp/hold/reject/edit controls grouped in a sibling `.item-actions`. Keep the native `label.ack` / `label.ck` click-to-toggle semantics, row IDs and `data-id` anchors, direct `.bpc-pill-slot` children, and all answered/locked (`ckrow no|done`) markup unchanged. Mirror every intentional markup change in the legacy byte-oracle template so `TestBoardJSONParityAndLegacyBytes` stays strict.

Scope: `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (`node-ack` `:119`, `node-check` `:133`), `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` (additive-only edits per the guard above), `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl` (`ack` `:100` / `check` `:113`) — plus `agents-plugin-tool/internal/wswhiteboard/assets/select-all.js` for (5050) and `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` regenerated per (5051), plus `agents-plugin-tool/internal/wsdashboard/select_all_browser_test.go` and `agents-plugin-tool/internal/wsdashboard/testdata/select-all.browser.cjs` for the regression fixture and cases in (5054).

Preserve scoped Ctrl+A for open rows with the existing `.atext` selection boundary: `select-all.js` must treat connected `display: contents` blocks with visible rendered descendants as selectable while still rejecting hidden/disconnected content. Retain dialog/modal containment and native terminal/input shortcuts. This retires the rect-only visibility assumption for these box-less blocks, not the row selection behavior.

In additive CSS scoped to open rows, replace the direct-child control styling formerly supplied by `.arow > .wb-askjump` / `.ckrow > .wb-askjump`, hold-toggle rules, `.arow > .note-toggle`, and `.ckrow > .btn.mini` for the nested `.item-actions` controls. Transfer `.ack` / `.ck` padding to visible child bands so click targets remain usable. Give the direct `.bpc-pill-slot` explicit full-row grid placement; its existing flex-basis cannot do this in grid. Preserve answered/assumed row styling and existing pill behavior.

Verification (host-neutral):

1. `cd agents-plugin-tool/frontend && node build.mjs --install`
2. `npm run --prefix agents-plugin-tool/frontend typecheck` and `npm test --prefix agents-plugin-tool/frontend`
3. `python3 agents-plugin-tool/scripts/generate-package-assets.py` (run from the repository root)
4. Go tests via `ws/exec.locked` (configured remote offload profile if present per `ws/config.get`, else local; run from `agents-plugin-tool/`): `go test -run 'TestExpandedQuietTopicCardCSS|TestBoardJSONParityAndLegacyBytes' ./internal/wswhiteboard` and `go test -short ./internal/wswhiteboard/... ./internal/frontendcontract/...`
5. Via the same host-neutral `ws/exec.locked` procedure from `agents-plugin-tool/`, regenerate with `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test -count=1 -run '^TestBoardJSONGoldenParity$' ./internal/wsdashboard` (supply the environment variable using the host shell or exec environment map). If using a remote profile, use `fetch_paths` to return `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` to this worktree before the following non-update parity check and local frontend replay. Then unset the update variable and run `go test -count=1 -run '^TestBoardJSONGoldenParity$' ./internal/wsdashboard`. Run the frontend tests from step 2 again against the regenerated fixture.
6. Visual / native-label click verification on a live or rendered board: open announced/technical/check items, held state (dim plus hover/focus restore), narrow viewport (control band wrapping), and answered/assumed state. Check popup pills span the full row and nested controls retain their sizing. Click title and rationale bands to verify native checkbox toggling; click a link or action to verify its own behavior. After clicking text in each open class, Ctrl+A must select that row's title/rationale/links, including held and narrow layouts; verify hidden/collapsed rows are not selected and modal, terminal, and input boundaries retain current behavior.
7. Extend the production-rendered fixture and assertions in `wsdashboard/select_all_browser_test.go` and `wsdashboard/testdata/select-all.browser.cjs` with open announced/technical/check `.atext` Ctrl+A cases, preserving existing hidden/stale block, modal, terminal and composer assertions. Click a visible `.head` or `.item-body` band, then assert the enclosing `.atext` range separately; do not use the existing fixed-offset `clickSelect` helper unchanged on the box-less `.atext`, and account for the native checkbox toggle before later assertions. Via the same locked execution procedure, run only `go test -count=1 -tags browser -run '^TestScopedSelectAllBrowser$' ./internal/wsdashboard`. This targeted regression is explicitly in scope; no broad browser sweep. Follow the unified wait criteria for modified tests.
8. Independent full code review per project `review_phase=full`.

### Result (5e86a3bb29aa) - 2026-12-16

Open announced, technical and check rows now use two tiers: checkbox, title and `.item-actions` in the first, then a full-width `.item-body` for rationale and links. Labels still toggle the native checkbox, and answered/assumed markup is unchanged. The legacy byte-oracle template mirrors both markup edits. Commits: `2add257522` (markup, CSS, oracle), `3d0b5ea750` (select-all and browser cases), `8c806e23cc` (narrow control wrapping), `0ecc416d6c` (held and 350px cases), `544449826b` and `5e86a3bb29` (golden).

Decisions made during implementation:
- The control column is capped at `fit-content(50%)`. Without the cap, a check row at 350px left the title 0.347 of the row width; with it the title gets 0.411 and the controls wrap. At 1280px they stay on one line.
- Clicking a row label focuses its checkbox, and the old input guard then let the browser select the whole page. `select-all.js` now exempts only the clicked row's own checkbox. Other inputs, terminals and dialogs keep their previous behavior.
- Framed topic docs embed the page stylesheet, so any page CSS edit changes the board JSON golden. It was regenerated again after the last CSS edit.
- Two existing behaviors were kept: the pill text's 34px left inset, and ticking a held row's box releasing its hold.

Verification on Linux through `ws/exec.locked`:
- At `5e86a3bb29`: frontend build, package asset generation and `npm run verify` passed (4,267 passed, 0 failed, 3 skipped, no warnings), including the board JSON replay. The non-update `TestBoardJSONGoldenParity` passed.
- At `0ecc416d6c` plus the regenerated golden, which is the content of `5e86a3bb29`: `TestExpandedQuietTopicCardCSS`, `TestBoardJSONParityAndLegacyBytes`, `go test -short` for `./internal/wswhiteboard/...` and `./internal/frontendcontract/...`, and a focused `wsdashboard` subset passed. The test-wait and Windows static guards also passed.
- At `0ecc416d6c`: `TestScopedSelectAllBrowser` passed with `-tags browser`. Only the golden changed afterwards. It covers label toggling, Ctrl+A scope, links and actions not toggling, held appearance, pill span, and hidden rows at 1280, 640 and 350px.

Screenshots of the production-rendered fixture were inspected in light and dark at all three widths, and the held state in light. There was no live-board swap and no broad browser sweep.

Independent full review of `7724ee9cb4..5e86a3bb29` finished in one round. Correctness, test and performance were clean. Fit was clean with three Minor notes, left unfixed: a repeated label lookup in `select-all.js:58`, a duplicated checkbox-restore snippet in `select-all.browser.cjs`, and a focus `console.log` there that asserts nothing.
