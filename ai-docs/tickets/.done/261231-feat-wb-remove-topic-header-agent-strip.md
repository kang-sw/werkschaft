---
title: "화이트보드 토픽 헤더의 가운데 연관 에이전트 스트립(agentstrip) 제거"
related:
  261201-feat-ws-whiteboard-topic-agent-relate: introduced durable wb:relate topic-agent relations and initial badge/session links
  261230-feat-wb-sidecar-topic-agent-tracking: added sidecar executor topic-agent linking and board_index.agents metadata (preserved untouched)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c0824cb948f8be3e
sage-review-completeness-reviewed: c0824cb948f8be3e
promoted: 2026-12-31
completed: 2026-12-31
---

# Remove Whiteboard Topic Header Clipped Live Agent Strip (`agentstrip`)

## Background

In the whiteboard topic header (`node-head` in `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`), a fixed 26px single-line clipped blue row (`.wb-agent-strip`, defined by template `agentstrip`) renders live (`running` or `failed`) linked agents between the title/ETA bar (`.tbar`) and the recap line (`.tsub`). That conditional strip was originally implemented on 2026-12-02 (`f1164d3e987e`, `(1997)=c+note`) alongside the title-row `.dw.wbag` count badge/popover, and became visibly frequent across active topics after 2026-12-30 sidecar auto-linking (`086a5ffa59df`).

On 2026-12-31 (`wb-topic-header-agent-row-removal-261231`, `(10815)=a`), the Owner explicitly directed removing this middle `agentstrip` row from the topic header while keeping the title-row `.wbag` count badge/popover, Overview linked-agent ribbons, backend `wb:relate` relation storage, and `board_index.agents` metadata intact.

## Decisions

- **Strip-only UI removal (Owner `(10815)=a`, superseding the conditional Option C middle-strip part of 2026-12-02 `(1997)=c+note`):** Remove ONLY the server-rendered `agentstrip` template/call and `.wb-agent-strip` CSS rules from the whiteboard topic header, and update the corresponding Go and Playwright browser tests. Keep the title-row `.dw.wbag` agent count button and popover (`topicagents` / `agentrow`), Overview linked-agent ribbons (`overview-agents.ts`), backend `wb:relate`/`wb:unrelate` storage, `relations.agents` JSON projection, and `board_index.agents` intact.
  - *Rejected:* Removing both `agentstrip` and the title-row `.wbag` count/popover (`(10815)=b`); retiring Overview ribbons and executor agent-link guidance (`(10815)=c`).
- **Compatibility tier T0 vs `v0.57.1` & ledger reservation (auto-confirmed `announced`):** Strictly **T0 (transparent)** presentation-only change against released baseline `v0.57.1` (`60208b08d9`), matching prior UI-only header suppression precedent `5497c43d5164`. No store schema, MCP tool/argument, `/mcp` hello, or config/rsrc manifest change. Reserve **Row #157** (or next free row at merge) in `ai-docs/manuals/release-compatibility.md`.
- **Keep historical legacy byte oracle untouched (auto-confirmed `technical`):** Do not modify `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl`, which serves as an independent historical byte oracle for `board_json_test.go`.

- **(10823) [confirmed] [announced] Strip-only test consequences (auto-confirmed under the lead's settlement-autonomy instruction):** Remove the rendered `wb.agents.live` ARIA-label expectation and obsolete live-strip fixture fields/comment from `TestRelatedAgentLabelsLocalized`, retaining the `.wbag` related/active/empty/history labels and all localization keys/tables. Describe the browser fixture's existing popover open/history/session-navigation assertions accurately; it has no popover pin control or pin assertion to preserve. These are mechanical consequences of Owner `(10815)=a`, not additional UI removal (`assets/page.tmpl#L30-L31`, `agent_relations_test.go#L333-L360`, `testdata/agent-badges.browser.cjs#L40-L50`, all under `agents-plugin-tool/internal/wswhiteboard/`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- **Compatibility ledger:** T0 vs `v0.57.1`; append Row `#157` or next free row at merge, preserving the lead's in-flight reservations `#155` and `#156`. This checkout's scenario sheet ends at `#154` (`ai-docs/manuals/release-compatibility.md#L305-L306`).
- **Test discipline:** Condition-based Playwright waits; no raw sleeps/timers or new ratchet baselines; retain Windows static parity guards (`ai-docs/manuals/testing.md#L12-L45`).
- **Asset delivery:** Go directly embeds the whiteboard templates and CSS (`agents-plugin-tool/internal/wswhiteboard/render_assets.go#L26`); no TypeScript source or generated-bundle diff is required for this removal.
- **Preserved surfaces (explicitly untouched):**
  - Title-row `.dw.wbag` count badge and popover (`page.tmpl` `topicagents` / `agentrow`, `assets/deps.js`).
  - Overview linked-agent ribbons and chips (`agents-plugin-tool/internal/mcp/dashboard_agent_relations.go`, `agents-plugin-tool/internal/wsdashboard/overview_agents_route.go`, `agents-plugin-tool/frontend/src/overview-agents.ts`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css`).
  - Backend `wb:relate`/`wb:unrelate` durable storage, `board_semantics.go` `relations.agents`, `board_index.agents`, and executor sidecar tracking prompts.
  - Historical test oracle `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl`.
  - Existing Go presentation helpers (`agent_presentation.go`) and localization strings unless an unused-code/lint failure requires cleanup.

## Prior Art

- `5497c43d5164` / `cdd69dd17ae9` (2026-12-02) — UI-only suppression of overflowing header agent pills while preserving all backend/JSON/DB/system-log relation data (T0 presentation-only precedent).

## Prior Decisions

- 086a5ffa59df (2026-12-30, commit): "Leads supply child addresses, roles, status and link instructions. The executor only acts on supplied IDs. No agent discovery tools or live status resolution are added." — bearing: constrains
- 261230-feat-wb-sidecar-topic-agent-tracking (2026-12-30, Decisions): "Expose resident `TopicAgentRelations()` as an optional sorted `agents: [{id, role}]` slice" — bearing: constrains
- dc84b256a3d9 (2026-12-28, commit): "Committed and pending share a direct tray child. Only committed state owns the 3px bar and 8% tint. Keep pin and maximize display decisions with dashboard CSS." — bearing: constrains
- dbec4b403ffb (2026-12-26, commit): "Sticky stacking invariant: the recap bar lives inside .tophead" — bearing: constrains
- 2645ae11140e (2026-12-02, commit): "Keep six shared wb.agents keys complete in all eleven embedded tables; Korean and Japanese rendering fixtures exercise empty active lists and the counted history disclosure." — bearing: constrains
- f1164d3e987e (2026-12-02, commit): "Follow the approved Option B plus conditional single-line Option C" — bearing: constrains
- cdd69dd17ae9 (2026-12-02, commit): "Hotfix directive: suppress only the topic-card header related-agent badge/pill rendering (wb-agent) that overflowed and collided with right-side timestamps and action icons." — bearing: supports
- dc0e6ea1199b (2026-12-01, commit): "Store relation authority in immutable system-entry metadata (storage type 4, existing board SQLite), so old topic UPSERTs cannot strip it." — bearing: constrains

The strip portion of `f1164d3e987e` is expressly superseded by Owner `(10815)=a` in `## Decisions`; its badge/popover behavior remains preserved. The earlier badge suppression in `cdd69dd17ae9` predates the compact badge/popover replacement in `f1164d3e987e`.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names two asset files, two existing test files, and the compatibility ledger. |
| scope.surface | public-interface | Server-rendered topic-header HTML/CSS changes: agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl#L29-L31 and #L45; page-items-status.css#L201-L203. |
| scope.new_public_symbol | no | Phase 1 deletes the agentstrip template and call; existing topicagents and agentrow remain; no new exported Go or frontend symbol is planned. |
| scope.new_type_contract | no | Phase 1 changes markup/CSS and existing assertions only; board_semantics.go#L24-L26 and internal/mcp/whiteboard_index.go#L38-L40 are preserved. |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/agent_relations_test.go#L141-L174 and #L333-L360; testdata/agent-badges.browser.cjs#L1-L55. |
| complexity.reuse_points | confirmed | Existing RenderRegions and RenderTopicFragments assertions in agent_relations_test.go#L151-L173; existing TestTopicAgentBadgesBrowser harness in agent_badges_browser_test.go#L19-L68. |
| complexity.side_effect_risk | moderate | The shared node-head template serves full boards and fragments; its adjacent title-row badge and recap must remain intact: assets/page.tmpl#L45; agent_relations_test.go#L151-L173. |
| risk.correctness | moderate | Existing unit/browser assertions require a live strip and must change together with its removal: agent_relations_test.go#L159-L173 and #L352-L357; testdata/agent-badges.browser.cjs#L20-L38. |
| risk.fit | low | Owner (10815)=a explicitly settles strip-only removal and retained surfaces; Phase 1 names the exact obsolete template, invocation, and three CSS rules. |
| risk.test | moderate | Existing browser coverage exercises two themes, four widths, status changes, history and navigation: testdata/agent-badges.browser.cjs#L6-L50; historical byte oracle remains independent: board_json_test.go#L19-L30 and #L100-L115. |
| risk.security_or_contract | low | Phase 1 is presentation-only T0; no relation command, storage, schema, auth, or MCP change; preserved projections: board_semantics.go#L24-L26 and internal/mcp/whiteboard_index.go#L38-L40. |

## Phases

### Phase 1: Remove `agentstrip` Markup and CSS, Update Tests, and Record Compat Row

1. **Remove `agentstrip` markup (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`):**
   - Delete the `{{define "agentstrip"}}...{{end}}` template block and remove its invocation from `node-head` (between `.tbar` and `.tsub`).
   - Keep `{{define "agentrow"}}`, `{{define "topicagents"}}`, and the `.tbar` invocation of `topicagents` intact.
2. **Remove `.wb-agent-strip` styles (`agents-plugin-tool/internal/wswhiteboard/assets/page-items-status.css`):**
   - Remove the `.wb-agent-strip` container, link, and failed-state CSS rules while keeping `.wbag` and popover styling intact.
3. **Update unit and browser tests:**
   - `agents-plugin-tool/internal/wswhiteboard/agent_relations_test.go`: update `TestTopicCardAgentPresentation` and `TestRelatedAgentLabelsLocalized` to assert that `.wb-agent-strip` is NOT rendered in full board HTML or topic fragments, while continuing to verify `.wbag` count badge/popover markup, localized related/active/empty/history labels, and `TestAgentPresentationStates`. Remove the obsolete rendered `wb.agents.live` assertion and its live-strip-only fixture fields/comment; retain all translation keys and tables.
   - `agents-plugin-tool/internal/wswhiteboard/testdata/agent-badges.browser.cjs` (exercised by `TestTopicAgentBadgesBrowser` in `agent_badges_browser_test.go`): remove strip height/clipping/status checks, add an explicit assertion that `.wb-agent-strip` count is `0` in topic headers across active/failed states, and preserve the existing `.wbag` popover opening, history `<details>`, and `/s/<id>` session link assertions. The current fixture has no popover pin assertion or pin control; no new pin interaction is part of this ticket.
4. **Update compatibility ledger (`ai-docs/manuals/release-compatibility.md`):**
   - Append Row `#157` (or next free row at merge) documenting removal of the `.wb-agent-strip` presentation row as **T0** vs `v0.57.1`.

#### Verification

Run Go commands from `agents-plugin-tool/`.

- `go test -v ./internal/wswhiteboard -run '^(TestTopicCardAgentPresentation|TestRelatedAgentLabelsLocalized|TestAgentPresentationStates|TestBoardJSON)'` passes.
- Browser test `go test -tags browser -v ./internal/wswhiteboard -run '^TestTopicAgentBadgesBrowser$'` passes (headless only, using Home Mac Playwright env per `env.playwright-local-path` and the machine note `rule.no-windowed-electron-on-home-mac`, which explicitly keeps headless Playwright local), verifying `.wb-agent-strip` is absent (`0` elements) while `.wbag` badge/popover/history/session links pass.
- Full `go test ./internal/wswhiteboard` passes with zero failures/regressions.
- Confirm `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page.tmpl` has zero diff and `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'` passes (`internal/wstestutil/wstestutil_test.go#L206`).

### Result (f7fd67bcff) - 2026-12-31

- Landed: removed the `agentstrip` template and its call, and the three `.wb-agent-strip` CSS rules. Go and Playwright tests now assert the row is absent while the `.wbag` count, popover, history and session links still work. Appended compatibility Row #157 (T0 vs `v0.57.1`).
- `frontend/src/board-json/testdata/golden-steps.json` was not listed in the phase but renders from the live templates, so it was regenerated; `testdata/board-json-legacy/page.tmpl` has zero diff.
- `wb.agents.live` and `HasLiveAgent` are no longer rendered but are retained.
- Verification: targeted and full `./internal/wswhiteboard`, `TestTopicAgentBadgesBrowser` and `TestTopicAgentBadgeSSEBrowser` passed headless with no skips; golden parity, static guards, i18n key usage, `npm run typecheck`, `npm test` (5889/5889) and `go vet` for darwin/linux/windows passed.
- Review: lite (`code-review-lite` and `code-review-performance:medium`), both clean.
