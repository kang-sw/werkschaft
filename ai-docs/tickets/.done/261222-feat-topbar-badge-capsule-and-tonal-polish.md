---
title: 상단 바 배지 정리 — 브랜치·변경수 단일 캡슐 결합, 지침 확인 불가 숨김 및 22px 보더리스 톤 통일
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8df4322bf1e18465
sage-review-completeness-reviewed: 8df4322bf1e18465
completed: 2026-12-22
---

# Topbar Badge Polish — Unified Branch+Diff Capsule, Hide Unknown Instructions Chip, and 22px Borderless Tonal Parity

## Background

In the dashboard session topbar (both IDE shell and classic chrome), four adjacent status badges currently use inconsistent heights, radii, borders, and visual weight:

1. **Branch chip + sibling git-diff summary (`develop` + `?38`):** The server template renders `.tph.tph-branch`; IDE-shell CSS gives it a `5px` radius (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css#L412-L420`), while classic chrome inherits the `36px` hanging handle with `0 0 8px 8px` corners (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.css#L135-L143`). Meanwhile, `frontend/src/lib/topbar-git-diff.ts` injects `.tph.tph-gdiff` as a separate floating sibling outside the branch pill, visually detaching the working-tree counters from the branch name.
2. **Stuck `hi-chip` (`is-unknown` / "지침 확인 불가"):** The Owner reported persistent unknown-state noise after daemon reloads/holder swaps. Resumed AGY sessions declare `ResumeReappliesInstructions = false`; `.chip.hi-chip.is-unknown` currently renders as a non-interactive badge with a `1px` inset ring that also violates the borderless Material tonal surface guide (`ai-docs/manuals/dashboard-style.md`).
3. **Topbar ack count chip (`✓ N`):** Inherits the global whiteboard `.chip.ok` (`20px` tall, heavy solid `--wb-technical` background), overpowering neighboring `22px` soft tonal badges.
4. **Live stream indicator (`#sse`):** In classic chrome, `.tph` handles and `#sse` hang at full topbar height (`36px`) instead of matching the `22px` borderless pill system.

An Office PC live-source preview implementing the CSS-only polish was visually verified and approved by the Owner under `(6498)=a`. The durable approved CSS specification is [Phase 1](261222-feat-topbar-badge-capsule-and-tonal-polish.md#phase-1-apply-approved-topbar-badge-css-polish-and-update-affected-browser-tests); no standalone mockup was made before that approval, consistent with `ai-docs/manuals/live-ui-workflow.md#L15-L22`. Parent confirmation on 2026-12-22 specifies classic/IDE shell × light/dark, narrow `<=820px`, and `#sse.off` visual checks: classic branch/SSE are free `22px` pills, while `.tph-chips` remains a hanging card tab around pending/ack. A later [approved static visual reconstruction](../../assets/mockups/261222/topbar-badge-polish/index.html) was committed at `269c98306fa0bf0b0815c6504295a46337fe76d8` and approved as `(6517)=ok`; it is not an original preview capture. Original preview capture provenance remains unavailable; lifecycle persistence across every reload/holder transition was not independently reproduced during fact population.

## Decisions

- **(6482)=a — Hide `hi-chip` `unknown` state, preserve `pending` as borderless tonal pill:** Hide `.chip.hi-chip.is-unknown` in the topbar (and collapse any `.tph-chips` strip containing nothing else, including in `.top.tch` compact mode), while keeping `.chip.hi-chip.is-pending` visible as a borderless `22px` `999px` semantic warn-wash pill when real default-instruction drift is pending.
  - *Rejected:* Removing `hi-chip` completely (loses actionable `pending` drift warnings); keeping `unknown` visible with borderless styling (still permanent noise on every resumed AGY session).
- **(6483)=a — Unified `develop · ?N` capsule and `22px` borderless tonal parity:** Visually join `.tph.tph-branch` and its adjacent `.tph.tph-gdiff` into a single `22px` `999px` borderless tonal capsule with an internal hairline divider (closing cleanly into a standalone `999px` pill whenever the tree is clean, in classic `.top.tch`, or at `<=820px` when all rendered counters are hidden), and unify topbar `.tph-chips .counts > .chip.ok` and `#sse` to the same `22px` `999px` borderless Material tonal system across IDE shell and classic chrome in both light and dark themes.
  - Preserve existing IDE-shell `.top.tch` branch hiding (`dashboard-ide-shell.css:467-469`); the standalone compact pill applies only to classic chrome. Owner reconfirmed `6483=a` on 2026-12-22 after reviewing Option A/B.
  - *Rejected:* Option B (unhiding the IDE-shell compact branch, which crowds/truncates the project name at 360px); Authoring standalone HTML mockups first; jumping straight to implementation without live-source visual sign-off.
- **(6498)=a — Lock approved live-source CSS specification verbatim and update browser tests:** Ship the exact Owner-approved CSS layout and token specification from the Office PC live-source preview (detailed literally in Phase 1 below), updating `harness-instructions.browser.cjs` and running targeted topbar geometry browser tests.
  - *Rejected:* Further visual iteration or reverting the preview.
- **(6499)=ok [announced] — Compatibility tier `T0` (transparent) and standalone ticket placement:** `261222-feat-topbar-badge-capsule-and-tonal-polish`.
  - Citation: Pure dashboard CSS edits and browser-test assertion updates; zero MCP tool, `/mcp` hello, wire protocol, or shared store changes (`ai-docs/manuals/release-compatibility.md`).
- **(6500)=ok [technical] — CSS-only implementation:** (`dashboard-rail-leads.css`, `dashboard.css`, `dashboard-topbar-git-diff.css`) preserving `dashboard.tmpl` DOM and bare whiteboard `.chip.ok`, plus updating `harness-instructions.browser.cjs` to assert `.hi-chip.is-unknown` attached-and-hidden and running targeted `shell-topbar.browser.cjs` and `ide-shell-phase3.browser.cjs` checks.
  - Keeping `dashboard.tmpl` unchanged preserves server-rendered HTML contracts (`harness_instructions_session_test.go`, `policy_chip_presentation_test.go`, `pages_render_test.go`), and scoping topbar ack styling strictly to `.dwrap > .top .tph-chips .counts > .chip.ok` prevents regressions on whiteboard topic bars and overview clones.

- **(6516) [technical] — Use cascade-winning selectors for the approved values:** Apply shell SSE padding/background/offline wash and narrow branch restoration with selectors that win against existing shell and joined-capsule rules. Preserve all approved CSS values and DOM.
  - Rejected: Generic selectors overridden by existing shell specificity; they would not deliver the confirmed appearance. Auto-confirmed from the design review's autonomous cascade issue.

- **(6517)=ok [technical] — Durable visual reference:** Use the [approved static visual reconstruction](../../assets/mockups/261222/topbar-badge-polish/index.html) (commit `269c98306fa0bf0b0815c6504295a46337fe76d8`, whiteboard panel `visual-ref`). The Owner explicitly approved this reconstruction with `6517=ok` on 2026-12-22; it is linked to the live-source approval `(6498)=a` and includes the compact Option A/B comparison, of which Option A is selected by `(6483)=a`. This is a later static reconstruction, not an original live-source capture.
  - Rejected: Claiming nonexistent original capture provenance; an unavailable original cannot serve as a checkable comparison artifact.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Strict `.chip.ok` scoping:** Bare `.chip.ok` in `agents-plugin-tool/internal/wswhiteboard/assets/page.css` is shared by whiteboard topic-bar ack buttons (`button.chip.ok[data-tbar-ask="ack"]`) and overview clones. Do NOT modify bare `.chip.ok` or `page.css`; scope all topbar ack styles to `.dwrap > .top .tph-chips .counts > .chip.ok`.
- **Visual reference scope:** Use the approved reconstruction above for visual comparison. Its dark-theme static strips and compact Option A are the selected reference; Option B is rejected. It does not implement responsive media queries or a light-theme matrix, so verify light/dark, actual `<=820px` responsive behavior, and `#sse.off` in the real dashboard against the approved token/geometry specification; do not claim those runtime states were captured in the static artifact.
- **DOM & Go template stability:** Do not alter `dashboard.tmpl`, `frontend/src/lib/topbar-git-diff.ts`, or server Go handlers; CSS load order guarantees `dashboard-topbar-git-diff.css` loads after `dashboard-ide-shell.css` and `dashboard-rail-leads.css`.
- **Unified test wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` for all test changes (no fixed sleeps or per-test timeout literals).

## Prior Decisions

- 22eba964425c (2026-12-12, commit): "Visual styling follows dashboard-style.md borderless Material tonal surfaces with canonical CSS tokens" — bearing: constrains
- 60347cacc974 (2026-12-03, commit): "Unmerged entries still count in Modified (Git page parity) and additionally in Conflicted." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three dashboard CSS assets and testdata/harness-instructions.browser.cjs. |
| scope.surface | internal | Dashboard presentation; no exported API changes. |
| scope.new_public_symbol | no | Phase 1 changes CSS and an existing browser assertion only. |
| scope.new_type_contract | no | DOM, TypeScript, and Go handlers remain unchanged under decision 6500. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/harness-instructions.browser.cjs#L225-L227 |
| complexity.reuse_points | confirmed | Existing .tph-branch, .tph-gdiff, .hi-chip, .counts and #sse; agents-plugin-tool/internal/wsdashboard/pages.go#L313-L337 loads the diff stylesheet after rail and shell styles. |
| complexity.side_effect_risk | moderate | Shared chip selectors and shell/classic cascade can affect adjacent badges. |
| risk.correctness | moderate | Joined halves close on clean trees, classic compact mode and narrow hidden counters; IDE-shell compact branch remains hidden. |
| risk.fit | moderate | Exact approved CSS must coexist with hanging chip-strip geometry across both shells and themes. |
| risk.test | moderate | Existing browser assertion requires visible unknown; hidden must also remain attached. |
| risk.security_or_contract | low | CSS-only scope preserves template DOM and all protocol/store surfaces under decision 6500. |

## Phases

### Phase 1: Apply Approved Topbar Badge CSS Polish and Update Affected Browser Tests

#### 1. Hide `hi-chip.is-unknown` and Empty Chip Strips

- In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`:
  - Replace the `.chip.hi-chip.is-unknown` inset-ring styling with:
    ```css
    /* An unverifiable state is not actionable and a resumed session keeps it for
       good, so it takes no room; a strip holding nothing else goes with it. */
    .chip.hi-chip.is-unknown { display: none; }
    .tph-chips:not(:has(> :not(.hi-chip.is-unknown))) { display: none; }
    ```
- In `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css`:
  - Update the `.top.tch` strip hide selector from `:has(> .fail, > .mcpbad, > .hi-chip)` to `:has(> .fail, > .mcpbad, > .hi-chip.is-pending)` so hiding `.is-unknown` does not leave an empty visible `.tph-chips` strip in compact/touch mode.

#### 2. Unified `develop · ?N` Capsule & `22px` Borderless Tonal Parity (`dashboard-topbar-git-diff.css`)

- In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-topbar-git-diff.css` (which loads after `dashboard-ide-shell.css`, serving both IDE shell and classic chrome cleanly):
  - Remove the redundant `padding: 0 4px;` inside `:root[data-shell] .dwrap > .top .tph.tph-gdiff` so the unified capsule padding rules below govern consistently.
  - Apply the Owner-approved unified topbar badge rules verbatim:
    - **Branch + git-diff shared pill base:** `height: 22px`, `border-radius: 999px`, `background: var(--wb-wash)`, `box-shadow: none`; classic chrome aligns `align-self: flex-start; margin-top: 8px;`, IDE shell (`:root[data-shell]`) aligns `align-self: center; margin-top: 0;`. `.tph.tph-branch` uses `padding: 0 9px; color: var(--wb-muted-fg);`, `.worktree-branch` uses `display: inline-flex; align-items: center; gap: 4px; min-width: 0; font: 600 11px/1.2 var(--wb-mono); color: var(--wb-muted-fg);` with `12px` `--wb-primary` icon.
    - **Joined capsule halves (when `.tph-gdiff` has `> b` and topbar is `:not(.tch)`):**
      - `:root .dwrap > .top:not(.tch) .tph.tph-branch:has(+ .tph-gdiff > b)` -> `padding-right: 6px; border-radius: 999px 0 0 999px;`
      - `:root .dwrap > .top .tph.tph-branch + .tph-gdiff` -> `margin-left: -6px; padding: 0 9px 0 0; border-radius: 0 999px 999px 0;` (`margin-left: -4px` under `:root[data-shell]` to match the shell's `4px` flex gap)
      - Internal hairline divider via `:root .dwrap > .top .tph.tph-branch + .tph-gdiff::before`: `content: ""; flex: none; width: 1px; height: 11px; margin-right: 1px; background: color-mix(in srgb, var(--wb-fg) 18%, transparent);`
      - When `.gd-op:last-child` is present (`:has(> .gd-op:last-child)`): `padding-right: 3px;`
    - **Compact mode (6483):** Preserve the IDE-shell `.top.tch` branch hide rule; restore a standalone branch pill only in classic compact chrome. Do not add an IDE-shell compact unhide override.
    - **Responsive narrow collapse (`@media (max-width: 820px)`):** when all rendered entries in `.tph-gdiff` are hidden at `<=820px` (`:not(:has(> :not(.gd-add, .gd-del, .gd-ahead, .gd-behind, .gd-new)))`), hide `.tph-gdiff` and restore full `padding-right: 9px; border-radius: 999px;` on `.tph.tph-branch`.
    - **Pending instructions chip (`.dwrap > .top .tph-chips > .chip.hi-chip.is-pending`):** `height: 22px; padding: 0 9px; border: 0; border-radius: 999px; box-shadow: none; font-size: 11.5px; font-weight: 700; line-height: 22px; display: inline-block;` (retaining existing semantic `--wb-warn` 16% tonal wash from `dashboard-rail-leads.css`).
    - **Scoped topbar ack count chip (`.dwrap > .top .tph-chips .counts > .chip.ok`):** `height: 22px; padding: 0 9px; gap: 4px; border-radius: 999px; background: color-mix(in srgb, var(--wb-primary) 14%, transparent); color: color-mix(in srgb, var(--wb-primary) 78%, var(--wb-fg)); font-size: 11.5px; font-weight: 700; line-height: 1; font-variant-numeric: tabular-nums;`, with `.i { width: 12px; height: 12px; }`.
    - **Stream dot (`#sse.sse`):** `flex: none; box-sizing: border-box; align-self: flex-start; justify-content: center; width: 22px; height: 22px; margin-top: 8px; padding: 0; border-radius: 999px; background: color-mix(in srgb, var(--wb-ok) 12%, transparent);` (`align-self: center; margin-top: 0;` under `:root[data-shell] .dwrap > .top .top-left > #sse.sse`), `.off` background `var(--wb-wash)`, and refined `2px` halo (`color-mix(in srgb, var(--wb-ok) 22%, transparent)` online / `color-mix(in srgb, var(--wb-muted-fg) 18%, transparent)` offline).

- **Cascade execution requirement (6516):** The final selectors must deliver every approved value. Explicitly restate winning shell SSE padding/background and offline wash, and ensure the narrow branch padding/radius restoration beats the joined selector; do not rely on lower-specificity generic rules.

#### 3. Browser Test Updates & Verification

- Update `agents-plugin-tool/internal/wsdashboard/testdata/harness-instructions.browser.cjs` (around lines 225-227) so that for the `unknown` state, `#r-head .hi-chip.is-unknown[data-hi-state="unknown"]` is verified as **attached to DOM and hidden** (`state: 'hidden'` / not visible) while `.is-pending` continues to be asserted visible.
- Run fast quantitative verification (commands below are from `agents-plugin-tool/`; frontend paths are relative to that package):
  - `node frontend/build.mjs --install` and `npm run --prefix frontend verify`
  - `python3 scripts/generate-package-assets.py` for package asset parity (`ai-docs/manuals/frontend-authoring.md#L216`)
  - The preceding `verify` already runs the source contract and JS wait ratchet; if post-write reads or parsing change, run `go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract` (`ai-docs/manuals/frontend-authoring.md#L217-L221`)
  - Targeted untagged `go test ./internal/wsdashboard/...` covering assets, CSS, `HarnessInstructions`, `Policy`, `IDEShell`, `GitDiff`, `TopBar`, `Render`, `Style`
  - Targeted browser tests: `go test -tags browser -run '^(TestHarnessInstructionsUIBrowser|TestShellTopbarBrowser|TestIdeShellPhase3Browser)$' ./internal/wsdashboard` (do NOT run unfiltered `-tags browser ./internal/wsdashboard` per fast-verification policy).
- Compare result captures side by side with the [approved static visual reconstruction](../../assets/mockups/261222/topbar-badge-polish/index.html) selected by (6517), recording checkable result capture paths and the visual matrix above. Select compact Option A; exclude rejected Option B. Compare dark reference strips directly, and verify light-theme tokens, real narrow-width collapse, clean-tree closure, and offline SSE states against the approved Phase 1 specification in the live dashboard. Record the reconstruction commit and approval linkage; do not describe the artifact as an original preview capture.

### Result (dbb22591ca00) - 2026-12-22

- **Landed (`704ec7cdbf7ea305f5e767ab05fc0287d2a7ea30..dbb22591ca009af4776a78c2ab9ac672da98e656`, T0 CSS-only + 1 browser test assertion):**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`: replaced `.chip.hi-chip.is-unknown` inset-ring rule with `display: none` and collapsed empty `.tph-chips` via `:not(:has(> :not(.hi-chip.is-unknown)))`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css`: narrowed compact `.top.tch` strip visibility selector to `:has(> .fail, > .mcpbad, > .hi-chip.is-pending)`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-topbar-git-diff.css`: fixed line-1 comment path (`frontend/src/lib/topbar-git-diff.ts`), removed redundant IDE-shell `:root[data-shell] .dwrap > .top .tph.tph-gdiff` padding, applied unified `22px` borderless `999px` `.tph-branch` + `.tph-gdiff` capsule with hairline divider and `.gd-op:last-child` trim, preserved IDE-shell `.top.tch` branch hiding (Option A, `(6483)=a`), restored standalone pill only in classic compact chrome, added non-nested `:has()` `<=820px` collapse and branch restore/re-join selectors (`(6516)`), unified `.chip.hi-chip.is-pending`, scoped `.dwrap > .top .tph-chips .counts > .chip.ok` (leaving bare `.chip.ok` in `page.css:423` untouched), and beat shell `#sse` (`1,5,0`) with `#sse.sse` (`1,6,0`) / `.off` (`1,7,0`) without setting `display` (preserving `.r-head:empty + #sse { display: none; }`).
  - `agents-plugin-tool/internal/wsdashboard/testdata/harness-instructions.browser.cjs`: asserted `#r-head .hi-chip.is-unknown[data-hi-state="unknown"]` is attached and hidden with expected text after real pending-to-unknown SSE transition, while retaining `.is-pending` visible assertions and zero new timeout literals (existing `setDefaultTimeout(10000)` at lines 19 and 187 remain frozen in `jstestwait-baseline.tsv:970-971`).
  - Kept `dashboard.tmpl`, `frontend/src/lib/topbar-git-diff.ts`, Go handlers, bare `.chip.ok` (`page.css:423`), and IDE-shell `.top.tch` branch hiding untouched.
- **Verification:**
  - `node frontend/build.mjs --install && npm run --prefix frontend verify && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`: PASS (typecheck, unit tests, 57+1 node suites, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`, asset parity).
  - `go test -count=1 -run 'Asset|CSS|HarnessInstructions|Policy|IDEShell|GitDiff|TopBar|Render|Style' ./internal/wsdashboard/...`: PASS (`102.992s`).
  - `go test -v -count=1 -tags browser -run '^(TestHarnessInstructionsUIBrowser|TestShellTopbarBrowser|TestIdeShellPhase3Browser)$' ./internal/wsdashboard`: `TestHarnessInstructionsUIBrowser` PASS (`3.61s`), `TestShellTopbarBrowser` PASS (`9.50s`); `TestIdeShellPhase3Browser` FAIL on pre-existing stale 4-child bottom-bar expectation at `ide-shell-phase3.browser.cjs:197` (unexpected `bot-btn camera-toggle` added in `73a11c7b0f`; `shell-topbar.browser.cjs:650` already expects 5 children). Note: that early failure skips branch/SSE/overlap assertions at lines 204-235, remaining widths, and light-theme iterations in Phase 3; kept untouched out-of-scope.
  - Real-CSS Playwright matrix (`verify-topbar.cjs`, loading `page.css` + `dashboard*.css` in `pages.go` load order): PASS across classic/IDE × dark/light, online/offline `#sse` (without setting `display`), `.r-head:empty + #sse` hidden, bare `.chip.ok` untouched, IDE-shell `.top.tch` branch hidden (Option A), classic `.top.tch` standalone pill, and classic-dark `760px` narrow collapse & `*2`/rebase re-join.
  - Visual comparison: compared `topbar-badge-polish-shots/verify/matrix-{classic,ide}-{dark,light}.png`, `narrow-760.png`, and `shell/{dark,light}-wide-strip.png` vs `mockup-reference.png` (static reconstruction `ai-docs/assets/mockups/261222/topbar-badge-polish/index.html`, commit `269c98306fa0bf0b0815c6504295a46337fe76d8`, approved `(6517)=ok`, not an original preview capture): match (note: `matrix-*` omits `dashboard-layout.css` `.i` stroke defaults in scratch harness only).
- **Review (`full`, clamped `:large` -> `:medium` to worker tier, 4 independent read-only receipts on `704ec7cdbf7ea305f5e767ab05fc0287d2a7ea30..dbb22591ca009af4776a78c2ab9ac672da98e656`):**
  - `correctness` (`id:rotundaestimatetrophysappy`): clean (`647457c6-01-findings.md`), no escalation.
  - `fit` (`id:transfersettlingspellingpetted`): clean (`0f4866fb-01-findings.md`), no escalation.
  - `test` (`id:retractboringsnacksteadfast`): clean (`cddbf379-01-findings.md`), no escalation.
  - `performance` (`id:dropoutgraycopiousclip`): clean (`f621dcb4-01-findings.md`), no escalation.
- **Decisions:** Cascade-winning selectors (`(6516)`) verified without overriding `#sse` `display`; non-nested `:has()` used for `@media (max-width: 820px)` since nested `:has()` is invalid in CSS Selectors 4 (`dbb22591ca00`).
