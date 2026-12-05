---
title: "설정 티어 라우팅 그래프 비주얼 인코딩·호출자 통합 및 상단 바·시뮬레이션 UI 정리"
---

# Settings Tier Routing Graph Name-First Visual Encoding, Caller Unification & Top-Bar Cleanup

## Background

In the Settings `agent.tier_routing` graph editor (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js`, `dashboard-settings-tiers-graph.js`, `dashboard-settings-tiers.css`, `dashboard-settings-tiers-graph.css`), three compounding UI density and conceptual clarity defects degrade usability:

1. **Node title truncation from redundant inline text badges:** Depth columns default to shrinkable `minmax(0, 1.08fr)` tracks with a `minWidth = plan.max * 195 + 230px` budget (`dashboard-settings-tiers-graph.js:410-412`). Meanwhile, every node row renders non-shrinking inline text badges (`@LEAD · AGY` ~82px, `→ 호출자`, `그룹` ~38px, `사용자 그룹` ~66px) alongside `.nm` (`flex: 1 1 auto; min-width: 0; text-overflow: ellipsis`). As soon as users add custom groups or inspect medium-width panes, redundant destination and kind badges consume 65–80% of node width and crush primary group/role names down to 2 characters (`or...`, `revie...`, `ticket...`), even though SVG wires and the right-hand Terminal Palette already depict routing destinations visually.
2. **Duplicate caller cards in the Terminal Palette:** The Terminal Palette currently exposes two near-identical caller cards side by side: implicit `호출자 · {harness}.*` (fallthrough / omitted pointer) and explicit `호출자 하네스` (`@caller.*`). Unless a project configures `bare` size remapping, both behave identically at runtime, and dropping a built-in node onto the implicit `호출자` card already persists `@caller.*` (`dashboard-settings-tiers-model.js:204-217`), causing unnecessary conceptual confusion alongside the genuinely distinct `루트 리드 하네스` (`@lead.*`) terminal.
3. **Cluttered 3-row top header & misleading 11-button simulation toolbar:** Above the graph canvas, the card stacks three dense chrome rows: `.tr-head` (repeating the `티어 라우팅` section title and an always-on green `[유효]` pill), `.bar.scope-bar` (repeating the current scope name up to three times across `.tr-scope-ident`, `.scope-badge.glob`, and the 3-pill `.prec` precedence chain `프로젝트 → 전역 → 패키지 기본`), and `.bar.tool-bar` (11 segmented buttons for `호출자` [5] and `루트 리드 하네스` [6] plus a 7-item legend). Code inspection confirms `agent.tier_routing` is a single non-selector config key (`selectors: []`, `dashboard-settings-catalog.json:21`) and those 11 buttons never affect saved payloads (`dashboard-settings-tiers.js:196-221`, `310-319`) — they only mutate browser `localStorage` to simulate dynamic resolution. Because they look like per-harness override tabs and inject an arbitrary simulated harness (`codex.*`) into dynamic `호출자` / `루트 리드` cards, they actively confuse ordinary users while power users already inspect harness model buckets in Agent Models or `ws/config.resolve_agent`.

## Approved Visual Reference

- **Interactive HTML Mockup (approved by owner `(2299)=ok`):** `ai-docs/assets/mockups/261205/tier-routing-graph-v1/index.html` (with companion `styles.css`, `app.js`, `data.js`, merged to `develop` in `45743923573a55bae58b64e946432c517834038c`).
- Note that the tracked mockup v1 establishes the exact Option A node visual anatomy, column width budget, legend/wire styling, below-node hover tooltip, and chain highlighting; this ticket incorporates the owner-confirmed Terminal Palette `호출자` unification (`(2300)=a`), single-row slim top header (`(2301)=a`), and UI simulation selector removal (`(2302)=a`) on top of that visual baseline.
- Verification MUST capture live Chromium screenshots in both Dark and Light themes (including expanded 4-level/multi-group scenarios and narrow `780px` containers) and compare the graph area side by side against the tracked mockup v1 baseline, asserting zero truncated node names (`0 / N`), the single slim header, and absence of simulation selector buttons.

## Decisions

### 1. Option A — Name-First Pure Visual Encoding (`(2298)=a`, `(2299)=ok`)
- **Decision:** Remove redundant inline text badges (`@LEAD · AGY`, `→ 호출자`, `그룹`, `사용자 그룹`) from resting graph nodes and encode node kind and resolved destination purely through visual cues, color-coded wires, an interactive destination legend, and hover/pinned path highlighting:
  - **Node resting anatomy:** `[Left Kind+Hue Indicator] [Full Name (.nm, 100% priority)] [Optional muted trailing count / size letter / exception ring] [Right Wire Port]`
    - **Built-in group:** solid `3px` left accent bar tinted to its resolved destination hue + muted trailing child count numeral.
    - **User custom group:** dashed `3px` left accent bar + small hollow diamond indicator + subtle tonal ring (visually distinct from built-in groups without a 66px text pill).
    - **Leaf role / playbook:** `6px` colored left dot + plain background-less muted size letter (`S`/`M`/`L`/`XL`) when applicable.
    - **Size exception marker:** small ring tinted to the exception destination's hue (replacing bulky inline text).
  - **Destination hue & wire styling:**
    - Assign distinct, accessible Dark and Light semantic hues for each destination class: `호출자` (amber, dashed wire), `@lead` / `루트 리드` (violet, dashed wire), plus distinct solid-wire hues for concrete harnesses (`Codex`, `Claude`, `Antigravity/AGY`, `Pi`, `Werk`, etc.) and `번들` (bundle). Size-exception wires render dotted in the exception target's hue.
    - Verify Dark and Light hue palettes meet WCAG AA readability/distinguishability against Werkschaft's canonical `--wb-*` surfaces (`ai-docs/manuals/dashboard-style.md`).
  - **Interactive Destination Legend & Chain Highlighting:**
    - Render a compact 6-item legend bar reflecting `(2300)=a` (`기본 · 사용자 · 예외 · 번들 · 호출자 · 루트 리드`, plus concrete harness destination swatches as applicable for chain filtering).
    - Hovering any node, SVG wire, terminal card, or legend swatch highlights the entire connected upstream + downstream chain (including size-exception routes) at 100% emphasis while dimming unrelated nodes/wires (~20% opacity). Clicking a legend swatch or terminal card pins the highlight (`Escape` clears).
  - **Below-Node Smart Hover Tooltip:**
    - Hovering a node displays a crisp, non-blocking tooltip anchored below the hovered node in its own column (so highlighted child and target columns to the right remain unobstructed), showing full resolved route (e.g., `orchestrate → 루트 리드 (@lead)` or `review → codex.medium (gpt-5.4)`), node kind (`기본 그룹` / `사용자 그룹` / `역할`), direct target, child count or size, size exceptions, and hop path.
  - **Column Width Budget:**
    - Raise depth column minimum width from `~195px` to `minmax(232px, 1fr)` (with clean horizontal scrolling inside `.gscroll` and `34px` wire gaps) so standard and expanded 4-level graphs display full Korean/English group and playbook names without truncation even in narrow `780px` panes.
- **Rejected alternatives:**
  - Option B (keeping persistent 2-letter destination chips `@L`/`Cx`/`Cl`/`Ag` on every node) — adds resting noise when color-coded wires, left accents, legend pinning, and tooltips already convey the destination.
  - Option C (2-line tall node cards) — increases vertical graph height by ~35% and worsens vertical scrolling.

### 2. Terminal Palette Caller Unification with Full Backend Preservation (`(2300)=a`)
- **Decision:** Unify the two overlapping caller cards (`호출자 · {harness}.*` implicit fallthrough and `호출자 하네스` `@caller.*`) into **one `호출자` card** in the Terminal Palette, while keeping **`루트 리드 (@lead)`** as its own distinct dynamic card (since `@lead.*` has genuinely distinct nested-sublead runtime semantics verified in `root_lead_harness_test.go:59-78`):
  - **Palette drag/drop behavior (unchanged model semantics):**
    - Dropping a user node onto the unified `호출자` card clears its explicit pointer (implicit fallthrough, honoring project `bare` remapping when configured).
    - Dropping a built-in node onto the unified `호출자` card stores `@caller.*` to override the packaged default (preserving existing `dashboard-settings-tiers-model.js:204-217` behavior).
    - Dropping onto `루트 리드 (@lead)` stores `@lead.*` (unchanged).
  - **Secondary `bare`-bypass control in Node Inspector:**
    - Expose an explicit secondary toggle/option inside the Node/Group Inspector (e.g., **"프로젝트 기본 크기(bare) 우회 (`@caller`)"** / **"Bypass project bare sizes (`@caller`)"**) whenever the selected target is `호출자`, allowing power users who configure project `bare` remapping to switch deliberately between omitted fallthrough and explicit `@caller.*` without cluttering the Terminal Palette.
    - Existing configs containing omitted pointers, `@caller.<size|*>`, or `@lead.<size|*>` MUST round-trip through `decode`/`encode` verbatim with zero silent rewrites.
    - In hover tooltips and inspector summaries, clearly distinguish fallthrough vs `@caller.*` (bare-bypass) when applicable so advanced configs remain inspectable.
  - **Catalog doc consistency:** Update the stale `config_registry.go` short description for `agent.tier_routing` (`ValueFields`) to mention `@caller.<size|*>` and `@lead.<size|*>` dynamic pointer targets alongside nodes, harnesses, and bundles.
- **Rejected alternatives:**
  - Keeping all 3 dynamic cards (`기본 (bare 경유)`, `호출자 고정 (@caller)`, `루트 리드 (@lead)`) permanently in the palette — perpetuates palette clutter for the vast majority of projects without custom `bare` remapping.
  - Rewriting `@lead.*` to `@caller.*` or rewriting `@caller.*` to omitted fallthrough — breaks nested sublead root-harness routing (`root_lead_harness_test.go:59-78`) and explicit `bare`-bypass semantics (`tier_routing_dynamic_test.go:61-75`).

### 3. Single-Row Slim Top Header & Attention-Only Status Badge (`(2301)=a`)
- **Decision:** Collapse the redundant `.tr-head` + `.bar.scope-bar` badge clutter into a **single slim card header bar**:
  - Remove the duplicate `.scope-badge.glob` pill (`[전역]` / `[프로젝트]`), the always-on 3-pill `.prec` precedence chain (`우선순위: [프로젝트] → [전역] → [패키지 기본]`), and the always-on green `[유효]` status pill.
  - Move the precedence rule explanation (`프로젝트 > 전역 > 패키지 기본`) into a hover/focus info tooltip (or `title`/accessible info trigger) attached to the scope identity so the rule remains discoverable without consuming horizontal pill space.
  - Render **only** high-signal elements in the slim header:
    - Left: compact scope identity (`전역 (머신)` or `프로젝트 · <name>`, carrying the precedence tooltip) + muted truncated saved-file path (full path on hover) + **attention-only status badge** shown ONLY when noteworthy (`프로젝트 오버라이드 중`, `프로젝트가 가리는 중`, or validation error `[유효하지 않음]` — hidden when valid & unshadowed/default). Keep `agent.tier_routing` key metadata subtle/compact (no giant duplicate `티어 라우팅` title competing with the section `h2`).
    - Right: compact action buttons — `[가져오기/내보내기]` (when supported), `[기본값으로 복원]` (when editable), and read-only scope navigation controls (when viewing a read-only scope).
- **Rejected alternatives:**
  - Conservative cleanup keeping the 3-pill `.prec` chain permanently visible — leaves redundant scope words crowding the card top bar.

### 4. Remove UI Simulation Selectors while Preserving Backend T0 API (`(2302)=a`)
- **Decision:** Completely remove the 11-button simulation selector controls (`호출자` 5-button and `루트 리드 하네스` 6-button segmented controls) and their browser `localStorage` persistence from the Settings Tier Routing UI (`dashboard-settings-tiers.js:50-52`, `63-68`, `345-351`, `543-557`):
  - Dynamic terminal palette cards and hover tooltips MUST display honest, harness-neutral dynamic labels (`호출자 (동적)` / `Caller (dynamic)` and `루트 리드 (동적)` / `Root lead (dynamic)`) rather than substituting an arbitrary simulated harness like `codex.*`.
  - Concrete fixed harness cards (`Codex`, `Claude`, `Pi`, `AGY`, `Werk`) and bundles continue to display their resolved concrete models without any simulation selector.
  - Replace the bulky `.bar.tool-bar` simulation row with a clean, slim legend strip showing the 6 unified classes (`기본 · 사용자 · 예외 · 번들 · 호출자 · 루트 리드`, interactive for hover/pin highlighting).
  - **Backend T0 preservation:** Keep the existing optional `harness` and `lead_harness` query/body parameters on `/api/config/tier-routing` and `/api/config/tier-routing/preview` as well as MCP `ws/config.resolve_agent(tier, harness, lead_harness)` completely intact so power users, CLI/MCP workflows, and existing API callers remain 100% compatible.
- **Rejected alternatives:**
  - Compact `미리보기:` dropdowns or collapsed popover button — adds UI chrome for a simulation workflow that confuses ordinary users and is unnecessary for advanced users who inspect harness buckets in Agent Models or `ws/config.resolve_agent`.

### 5. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent.** No config schema, MCP tool argument, HTTP API contract (optional `harness`/`lead_harness` params preserved), wire format, or runtime tier-resolution semantics change. All persisted `agent.tier_routing` JSON payloads (`nodes`, `bare`, `bundles`, `@caller.<size|*>`, `@lead.<size|*>`) remain 100% identical and round-trip losslessly across old and new binaries.

## Constraints

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft borderless Material tonal surfaces, canonical `--wb-*` tokens, Dark/Light parity)
  - `ai-docs/manuals/config-settings-ui.md` (Settings `tier_routing` catalog/control/selector/translation invariants)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits)
  - `ai-docs/manuals/performance.md` (no layout thrashing or extra file I/O; use `ResizeObserver` + `requestAnimationFrame` for SVG wire redraws)
  - `ai-docs/manuals/release-compatibility.md` (confirm zero schema/API/round-trip regressions)
- **File size & hygiene:** Keep every non-exempt source file strictly under `40,960 B` (`40 KiB`), LF-only. Split helper modules if `dashboard-settings-tiers.js`, `dashboard-settings-tiers-graph.js`, or their CSS approaches the limit. Never edit `.gitattributes`.
- **i18n completeness:** Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for added/updated labels (unified `호출자`, dynamic terminal subtitles, inspector `bare`-bypass toggle, slim header precedence tooltip) and cleanly remove any orphaned simulation-bar or retired-badge keys so `go test ./internal/wsi18n/...` passes with zero missing or unused keys.
- **Out of scope:** Fixed-tier `agent.tier` table (`dashboard-settings-tier-matrix.js`) and the bundle matrix layout below the graph remain unchanged unless minor token alignment is required.

## Phases

### Phase 1: Name-First Visual Encoding, Unified `호출자` Palette, Slim Top Header & Simulation UI Removal

Implement Option A pure visual encoding across the live Settings `agent.tier_routing` graph editor, unify `호출자` / `호출자 하네스 (@caller)` in the Terminal Palette with inspector-level `bare`-bypass control, collapse the 3-row top header into a single slim bar, remove the 11-button simulation selector UI while preserving backend T0 API compatibility, update 11-locale i18n and `config_registry.go`, and verify via Go + Chromium browser acceptance and side-by-side visual comparison against the approved mockup.

- **Scope:**
  - Refactor top header and toolbar in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js` and `dashboard-settings-tiers.css`:
    - Collapse `.tr-head` + `.bar.scope-bar` into a single slim header row: compact scope identity with precedence hover/info tooltip (`프로젝트 > 전역 > 패키지 기본`), truncated file path (full path on hover), attention-only status badge (override / shadowed / invalid only — hide green `[유효]` when valid), and right-aligned actions (`[가져오기/내보내기]`, `[기본값으로 복원]`, and read-only scope jump when applicable).
    - Remove the `호출자` and `루트 리드 하네스` segmented simulation buttons and their `localStorage` reads/writes from the UI while keeping backend `/api/config/tier-routing` & `/preview` optional `harness`/`lead_harness` support untouched.
    - Render the compact 6-item interactive legend strip (`기본 · 사용자 · 예외 · 번들 · 호출자 · 루트 리드`) cleanly above/alongside the canvas.
  - Refactor graph nodes, wires, tooltip, and Terminal Palette in `dashboard-settings-tiers-graph.js`, `dashboard-settings-tiers-graph.css`, `dashboard-settings-tiers-inspector.js`, and `dashboard-settings-tiers-model.js`:
    - Remove inline `@LEAD · AGY`, `→ 호출자`, `그룹`, and `사용자 그룹` text pills from resting nodes.
    - Render Option A left kind+hue indicators (solid 3px bar for built-in group + child count, dashed 3px bar + hollow diamond for user group, 6px dot + plain muted size letter for role, exception hue ring for size exceptions).
    - Color-code SVG Bezier wires by destination hue with dashed (`호출자`/`@lead`), solid (harness/bundle), and dotted (size exception) styles; keep `ResizeObserver` + `rAF` port alignment (`0px` endpoint drift).
    - Wire interactive hover and click-to-pin (`Escape` clears) full upstream + downstream chain highlighting across nodes, wires, terminal cards, and legend swatches, dimming unrelated nodes/wires.
    - Add below-node smart hover tooltip in the hovered node's column showing full route, kind, direct target, count/size, exceptions, and hop path.
    - Update depth column track sizing to `minmax(232px, 1fr)` with horizontal scroll inside `.gscroll` so full node names render without truncation even at `780px` container width.
    - Render a single unified `호출자` dynamic card alongside `루트 리드 (@lead)` in the Terminal Palette (retiring the duplicate `호출자 하네스` palette card) using honest dynamic labels (`호출자 (동적)` / `루트 리드 (동적)`) with no arbitrary simulated harness suffix (`codex.*`).
    - Preserve exact drop rules (user node -> clear pointer/fallthrough, built-in node -> `@caller.*`) and verbatim `decode`/`encode` round-trips for omitted, `@caller.<size|*>`, and `@lead.<size|*>`.
    - Add a clean secondary **"Bypass project bare sizes (`@caller`)"** toggle inside the Node/Group Inspector when routed to `호출자`, switching between omitted fallthrough and explicit `@caller.<size|*>` without disturbing `@lead.<size|*>`.
    - Verify Dark and Light semantic hue contrast against `--wb-*` surfaces.
  - Update `agents-plugin-tool/internal/mcp/config_registry.go` (`ValueFields` description for `agent.tier_routing`) to document `@caller.<size|*>` and `@lead.<size|*>`.
  - Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (removing orphaned simulation/redundant-badge keys) and keep all touched files `< 40,960 B`.
- **Verification:**
  - `go test -race ./internal/wsi18n/... ./internal/mcp -run 'Test.*TierRouting|Test.*ConfigRegistry'`
  - `go test -race ./internal/wsdashboard -run '^(TestSettings|TestTierRouting|TestConfigSummarySettings)'` (update existing assertions in `settings_test.go`, `tier_routing_browser_test.go`, and `config_summary_settings_test.go` for the slim top header, removed simulation buttons, unified `호출자` palette, and Option A markup; add regression assertions for: zero truncated names at `780px` width across 4-level graphs, legend/node hover & pin chain highlighting, single slim header with attention-only status badge and precedence tooltip, absence of `[data-tier-caller]` / `[data-tier-lead]` simulation controls, honest dynamic palette labels without simulated harness suffix, unified `호출자` drop + inspector `bare`-bypass toggle, and verbatim `@caller.*` / `@lead.*` round-trip persistence).
  - Headless Chromium visual verification screenshots in Dark & Light themes (full width + `780px` narrow pane, multi-group expanded graph, slim top header, hover tooltip & pinned highlight, unified `호출자` palette + inspector toggle) compared side by side against `ai-docs/assets/mockups/261205/tier-routing-graph-v1/index.html`.
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.
