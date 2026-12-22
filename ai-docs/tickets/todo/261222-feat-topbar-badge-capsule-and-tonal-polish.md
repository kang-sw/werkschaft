---
title: 상단 바 배지 정리 — 브랜치·변경수 단일 캡슐 결합, 지침 확인 불가 숨김 및 22px 보더리스 톤 통일
---

# Topbar Badge Polish — Unified Branch+Diff Capsule, Hide Unknown Instructions Chip, and 22px Borderless Tonal Parity

## Background

In the dashboard session topbar (both IDE shell and classic chrome), four adjacent status badges currently use inconsistent heights, radii, borders, and visual weight:

1. **Branch chip + sibling git-diff summary (`develop` + `?38`):** The server template renders `.tph.tph-branch` as a `5px`-radius rounded rectangle while `frontend/src/lib/topbar-git-diff.ts` injects `.tph.tph-gdiff` as a separate floating sibling outside the branch pill, visually detaching the working-tree counters from the branch name.
2. **Stuck `hi-chip` (`is-unknown` / "지침 확인 불가"):** Because resumed AGY sessions keep `ResumeReappliesInstructions = false`, `.chip.hi-chip.is-unknown` stays permanently visible after daemon reloads/holder swaps as a non-interactive badge with a `1px` inset ring that also violates the borderless Material tonal surface guide (`ai-docs/manuals/dashboard-style.md`).
3. **Topbar ack count chip (`✓ N`):** Inherits the global whiteboard `.chip.ok` (`20px` tall, heavy solid `--wb-technical` background), overpowering neighboring `22px` soft tonal badges.
4. **Live stream indicator (`#sse`):** In classic chrome, `.tph` handles and `#sse` hang at full topbar height (`36px`) instead of matching the `22px` borderless pill system.

An Office PC live-source preview implementing the CSS-only polish was visually verified and approved by the Owner under `(6498)=a`.

## Decisions

- **(6482)=a — Hide `hi-chip` `unknown` state, preserve `pending` as borderless tonal pill:** Hide `.chip.hi-chip.is-unknown` in the topbar (and collapse any `.tph-chips` strip containing nothing else, including in `.top.tch` compact mode), while keeping `.chip.hi-chip.is-pending` visible as a borderless `22px` `999px` semantic warn-wash pill when real default-instruction drift is pending.
  - *Rejected:* Removing `hi-chip` completely (loses actionable `pending` drift warnings); keeping `unknown` visible with borderless styling (still permanent noise on every resumed AGY session).
- **(6483)=a — Unified `develop · ?N` capsule and `22px` borderless tonal parity:** Visually join `.tph.tph-branch` and its adjacent `.tph.tph-gdiff` into a single `22px` `999px` borderless tonal capsule with an internal hairline divider (closing cleanly into a standalone `999px` pill whenever the tree is clean, in `.top.tch`, or at `<=820px` when all rendered counters are hidden), and unify topbar `.tph-chips .counts > .chip.ok` and `#sse` to the same `22px` `999px` borderless Material tonal system across IDE shell and classic chrome in both light and dark themes.
  - *Rejected:* Authoring standalone HTML mockups first; jumping straight to implementation without live-source visual sign-off.
- **(6498)=a — Lock approved live-source CSS specification verbatim and update browser tests:** Ship the exact Owner-approved CSS layout and token specification from the Office PC live-source preview (detailed literally in Phase 1 below), updating `harness-instructions.browser.cjs` and running targeted topbar geometry browser tests.
  - *Rejected:* Further visual iteration or reverting the preview.
- **(6499)=ok [announced] — Compatibility tier `T0` (transparent) and standalone ticket placement:** `261222-feat-topbar-badge-capsule-and-tonal-polish`.
  - Citation: Pure dashboard CSS edits and browser-test assertion updates; zero MCP tool, `/mcp` hello, wire protocol, or shared store changes (`ai-docs/manuals/release-compatibility.md`).
- **(6500)=ok [technical] — CSS-only implementation:** (`dashboard-rail-leads.css`, `dashboard.css`, `dashboard-topbar-git-diff.css`) preserving `dashboard.tmpl` DOM and bare whiteboard `.chip.ok`, plus updating `harness-instructions.browser.cjs` to assert `.hi-chip.is-unknown` attached-and-hidden and running targeted `shell-topbar.browser.cjs` and `ide-shell-phase3.browser.cjs` checks.
  - Keeping `dashboard.tmpl` unchanged preserves server-rendered HTML contracts (`harness_instructions_session_test.go`, `policy_chip_presentation_test.go`, `pages_render_test.go`), and scoping topbar ack styling strictly to `.dwrap > .top .tph-chips .counts > .chip.ok` prevents regressions on whiteboard topic bars and overview clones.

## Constraints

- **Required Implementation Convention manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **Strict `.chip.ok` scoping:** Bare `.chip.ok` in `agents-plugin-tool/internal/wswhiteboard/assets/page.css` is shared by whiteboard topic-bar ack buttons (`button.chip.ok[data-tbar-ask="ack"]`) and overview clones. Do NOT modify bare `.chip.ok` or `page.css`; scope all topbar ack styles to `.dwrap > .top .tph-chips .counts > .chip.ok`.
- **DOM & Go template stability:** Do not alter `dashboard.tmpl`, `frontend/src/lib/topbar-git-diff.ts`, or server Go handlers; CSS load order guarantees `dashboard-topbar-git-diff.css` loads after `dashboard-ide-shell.css` and `dashboard-rail-leads.css`.
- **Unified test wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` for all test changes (no fixed sleeps or per-test timeout literals).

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
    - **Responsive narrow collapse (`@media (max-width: 820px)`):** when all rendered entries in `.tph-gdiff` are hidden at `<=820px` (`:not(:has(> :not(.gd-add, .gd-del, .gd-ahead, .gd-behind, .gd-new)))`), hide `.tph-gdiff` and restore full `padding-right: 9px; border-radius: 999px;` on `.tph.tph-branch`.
    - **Pending instructions chip (`.dwrap > .top .tph-chips > .chip.hi-chip.is-pending`):** `height: 22px; padding: 0 9px; border: 0; border-radius: 999px; box-shadow: none; font-size: 11.5px; font-weight: 700; line-height: 22px; display: inline-block;` (retaining existing semantic `--wb-warn` 16% tonal wash from `dashboard-rail-leads.css`).
    - **Scoped topbar ack count chip (`.dwrap > .top .tph-chips .counts > .chip.ok`):** `height: 22px; padding: 0 9px; gap: 4px; border-radius: 999px; background: color-mix(in srgb, var(--wb-primary) 14%, transparent); color: color-mix(in srgb, var(--wb-primary) 78%, var(--wb-fg)); font-size: 11.5px; font-weight: 700; line-height: 1; font-variant-numeric: tabular-nums;`, with `.i { width: 12px; height: 12px; }`.
    - **Stream dot (`#sse.sse`):** `flex: none; box-sizing: border-box; align-self: flex-start; justify-content: center; width: 22px; height: 22px; margin-top: 8px; padding: 0; border-radius: 999px; background: color-mix(in srgb, var(--wb-ok) 12%, transparent);` (`align-self: center; margin-top: 0;` under `:root[data-shell] .dwrap > .top .top-left > #sse.sse`), `.off` background `var(--wb-wash)`, and refined `2px` halo (`color-mix(in srgb, var(--wb-ok) 22%, transparent)` online / `color-mix(in srgb, var(--wb-muted-fg) 18%, transparent)` offline).

#### 3. Browser Test Updates & Verification

- Update `agents-plugin-tool/internal/wsdashboard/testdata/harness-instructions.browser.cjs` (around lines 225-227) so that for the `unknown` state, `#r-head .hi-chip.is-unknown[data-hi-state="unknown"]` is verified as **attached to DOM and hidden** (`state: 'hidden'` / not visible) while `.is-pending` continues to be asserted visible.
- Run fast quantitative verification:
  - `node agents-plugin-tool/frontend/build.mjs --install` and `npm run --prefix agents-plugin-tool/frontend verify`
  - `go test ./internal/frontendcontract/...`
  - Targeted untagged `go test ./internal/wsdashboard/...` covering assets, CSS, `HarnessInstructions`, `Policy`, `IDEShell`, `GitDiff`, `TopBar`, `Render`, `Style`
  - Targeted browser tests (`-tags browser -run`) covering `harness-instructions`, `shell-topbar`, and `ide-shell-phase3` (do NOT run unfiltered `-tags browser ./internal/wsdashboard` per fast-verification policy).
