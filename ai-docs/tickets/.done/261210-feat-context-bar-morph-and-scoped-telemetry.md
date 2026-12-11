---
title: "컨텍스트 바 인터랙티브 모핑 · 4계층 범위 텔레메트리 · Agent Tree HUD 뱃지 호버 사용량 표기"
related:
  261122-feat-ws-dashboard-session-stats: "superseded UI surface (.cfoot stats chip replaced by morphing bottom status bar + View D modal + Agent Tree HUD badge hover)"
  261201-feat-ws-telemetry-cost-pricing-table: "reuses internal/wspricing pure zero-I/O pricing table"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 2f6b1506bb70c066
completed: 2026-12-11
---

# Interactive morphing context bar, 4-layer scoped telemetry, and Agent Tree HUD badge usage summary

## Background

Today the session dashboard exposes only a static single-line context meter (`.sb.sb-top` / `.sb-ctx` in `dashboard.tmpl` with a plain `.ctx-tip` tooltip and a click-open context breakdown donut) and a global usage popover (`/rail/usage?history=1`) whose View D harness-to-model token table aggregates across the entire dashboard with no session or agent identity. Meanwhile, the Agent Tree HUD (`.hud-node` -> `#hud-tooltip`) and Overview click inspector (`.d-ov-agent-pop`) display per-subagent context meters but omit cumulative input/output/cache tokens and estimated USD cost.

The owner wants an interactive, zero-layout-shift overhaul that cleanly separates telemetry across four non-overlapping inspection layers:
1. **Bottom status bar hover (`32px` `.sb-top`):** quick peek of **this session only** (cumulative usage, rolling 5-hour usage, and morphing bar-pie context breakdown).
2. **Agent Tree HUD badge hover (`.hud-node` -> `#hud-tooltip`) and Overview click inspector (`.d-ov-agent-pop`):** **that single subagent only** (compact 1-line cumulative usage summary beneath its existing context bar).
3. **Bottom status bar click -> View D telemetry modal:** **this session + all descendants recursively** (standard View D 10-column harness-to-model table).
4. **Bottom-right global usage panel (`/rail/usage`):** **all sessions / account-wide** (unchanged).

## Decisions

- **4-layer telemetry scope separation (`(2689)=c`):**
  | Surface | Scope | Contents |
  |---|---|---|
  | Bottom status bar hover (`.sb-top`) | **This session only (self, excluding descendants)** | Left: session cumulative (`tokens`, `cache`, `USD`); Right: session rolling 5H (`tokens`, `cache`, `USD`); Bottom: morphing full-width 30px bar-pie context breakdown |
  | Agent Tree HUD hover (`#hud-tooltip`) & Overview inspector (`.d-ov-agent-pop`) | **That single subagent only** | Existing context bar + compact 1-line cumulative summary (`in/out` tokens, cache hit `%`, estimated `$`) |
  | Bottom status bar click modal (View D) | **This session + all descendants recursively** | Standard View D 10-column harness-to-model table (no `세션 트리별` toggle) |
  | Bottom-right global usage panel (`/rail/usage`) | **All sessions / account-wide** | Unchanged |
  - **Anti-confusion labeling:** Because self-only hover totals intentionally differ from the recursive-tree click modal totals, the hover upper strip MUST carry an explicit `이 세션 단독` scope label, and the click modal header MUST carry an explicit `현재 세션 + 하위 N개 재귀 집계` scope badge.
  - *Rejected:* Account-wide rolling 5H in the bottom status bar hover (`(2683)` option `a` — duplicates the bottom-right global usage panel); session-tree rollup inside the status bar hover (`(2689)` options `a`/`b` — mixes scopes with the self-only context bar); `하네스·모델별` / `세션 트리별` view toggle inside the View D click modal (owner explicitly removed it in v2).

- **Approved visual reference & morphing status bar interaction (`(2686)=a`):**
  - Canonical HTML/CSS/interaction reference: `ai-docs/assets/mockups/261210/context-bar-telemetry-overhaul/index.html` (Opus High v2, verified in real Chromium at 1280px, 960px, and 760px).
  - **Strict hover boundary:** `mouseenter` / `mouseleave` (plus keyboard `focus-within`) bind ONLY to the fixed `32px` `.sb-top` row. The expanded reveal layer and elbow-leader callouts use `pointer-events: none` so hover never shifts layout, never flickers, and never traps pointer travel above the status bar.
  - **Morphing bar-pie & callouts:** `0.44s` smooth morph into a full-width `30px` segmented bar-pie with WCAG-contrast inline labels and staggered alternating top/bottom elbow-leader arrow callouts with zero label overlap or leader crossing.
  - **Compact reveal height:** `64px` single-band upper telemetry strip (left: `이 세션 누적`, right: `이 세션 최근 5시간`), keeping total reveal height around `174px`.
  - **High-fill (`>= 85%`) inline readout fallback:** When context fill leaves insufficient right-side gutter inside the `30px` bar for the inline percentage/token readout, move or clamp the readout cleanly (e.g., inside the bar with contrast backing or into the upper strip header) so it never collides with segment labels or clips off the right edge.
  - *Rejected:* v1 stacked cards / hover-capturing popover; keeping the old `.ctx-tip` tooltip alongside the new reveal.

- **Agent Tree HUD badge hover & Overview inspector parity (`(2688)=a`):**
  - Add a compact 1-line cumulative usage summary (`in/out` tokens · cache hit `%` · estimated `$`) directly beneath the existing context bar in `#hud-tooltip` (`frontend/src/hud-card.ts`) AND in the Overview click inspector `.d-ov-agent-pop` (`frontend/src/overview-agents.ts`).
  - Omit or display `—` cleanly for native children (`native: true`) or freshly started agents with zero recorded token deltas; keep vertical height strictly to one compact line so dense trees do not clip against the viewport.
  - *Rejected:* Top-right dashboard header chip hover (owner clarified `(2682)` meant the Agent Tree HUD badges); HUD-only without Overview inspector parity (`(2688)` option `b`); adding a segmented mini context bar inside `#hud-tooltip` (`(2688)` option `c` — +50px vertical clipping risk).

- **Compatibility Tier: `T0` transparent (source-backed):**
  - **Storage:** Do NOT alter the schema, primary keys, or semantics of existing `harness_token_usage_buckets` or `harness_token_usage_daily` (`agents-plugin-tool/internal/wsmeta/store.go#L607-L638`, `agents-plugin-tool/internal/wsmeta/harness_usage.go#L99-L196`). Introduce a separate, isolated append-only SQLite table `session_token_usage_turns` (`CREATE TABLE IF NOT EXISTS`) in `internal/wsmeta`:
    ```sql
    CREATE TABLE IF NOT EXISTS session_token_usage_turns (
      event_id          TEXT PRIMARY KEY,
      ts_ms             INTEGER NOT NULL,
      root_reply_id     TEXT NOT NULL,
      reply_id          TEXT NOT NULL,
      agent_id          TEXT NOT NULL,
      parent_id         TEXT NOT NULL,
      harness           TEXT NOT NULL,
      account_key       TEXT NOT NULL,
      model             TEXT NOT NULL,
      input_tokens      INTEGER NOT NULL,
      output_tokens     INTEGER NOT NULL,
      cache_read_tokens INTEGER NOT NULL,
      cache_write_tokens INTEGER NOT NULL,
      turns             INTEGER NOT NULL
    );
    CREATE INDEX IF NOT EXISTS idx_session_token_usage_reply_ts
      ON session_token_usage_turns (reply_id, ts_ms);
    CREATE INDEX IF NOT EXISTS idx_session_token_usage_root_ts
      ON session_token_usage_turns (root_reply_id, ts_ms);
    ```
    - Old binaries opening the SQLite DB ignore unknown tables and never drop or rewrite `session_token_usage_turns` (`internal/wsmeta/store.go` uses additive `CREATE TABLE IF NOT EXISTS` migrations). Reopening with a newer binary retains all recorded turns.
  - **API:** Add a dedicated session-scoped endpoint `GET /s/{replyID}/usage` rather than overloading `/rail/usage` with an unrecognized query parameter (which an older daemon would silently ignore and return global data for):
    ```json
    {
      "schemaVersion": 1,
      "scope": "session_tree",
      "rootReplyId": "<requested replyID>",
      "descendantCount": 4,
      "self": {
        "cumulative": { "input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "turns": 0, "pricedUSD": 0, "pricedTokens": 0, "unpricedTokens": 0, "unmatchedModelRows": 0 },
        "rolling5h":  { "input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "turns": 0, "pricedUSD": 0, "pricedTokens": 0, "unpricedTokens": 0, "unmatchedModelRows": 0 }
      },
      "treeMatrix": {
        "schemaVersion": 1,
        "scope": "session_tree",
        "pricing": {},
        "activeSessionsAll": 5,
        "hourlyStart": 0,
        "hourly": [[0, 0, 0, 0, 0, 0]],
        "harnesses": { "<harness>": { "harness": "", "totalsAll": {}, "modelsAll": [], "rolling": { "5h": { "startMs": 0, "endMs": 0, "totals": {}, "models": [], "activeSessions": 0 }, "24h": {}, "7d": {} } } }
      }
    }
    ```
    - Field semantics (`(2695)`, `(2697)`): `rootReplyId` is the requested reply ID (the subtree root), not the ledger's top-level `root_reply_id`. Totals objects reuse the existing `tokenMatrixTotals` / `tokenMatrixModelTotals` JSON shapes (`pricedUSD` casing, `plan_usage_token_matrix.go#L53`), so View D renderers consume them unchanged. `descendantCount` counts every retained descendant reply ID (zero-usage ones included) and drives the `하위 N개` badge; `activeSessions` / `activeSessionsAll` count distinct reply IDs (self included) with usage in that window and drive the mockup's `활성 세션 active / roster` KPI (roster = `descendantCount + 1`). `rolling` carries `5h`, `24h`, and `7d` for the mockup's `세션 전체 / 5H / 24H / 7D` range controls; `hourly` rows reuse `tokenMatrixHourlyRow` (`[hourOffset, input, output, cacheRead, cacheWrite, turns]` from `hourlyStart`, covering at most the retained ledger span) and the frontend bins them into each range's sparkline.
    - A reply ID unknown to both the registry and the ledger → `404` with a JSON error body; a known session with no recorded usage → `200` with zero totals and empty `harnesses`. The UI treats every `404` (old daemon or unknown session) as "session telemetry unavailable" and never falls back to `/rail/usage` data.
    - Old servers return 404 to `GET /s/{replyID}/usage`, and the new UI handles 404 gracefully without mislabeling global data as session-scoped.
  - **Pricing (`(2692)`):** The ledger stores tokens only. USD is estimated at aggregation time per model with the dashboard's plan-usage pricing catalog (`planUsageStore.pricingCatalog()`, `plan_usage_pricing.go`; zero-I/O `Catalog.Estimate`), exactly as the global View D `tokenMatrixModelAgg` does, so the same tokens price identically in all four layers. Unknown models contribute `unpricedTokens` / `unmatchedModelRows` instead of `$0.00`.
    - *Rejected:* `usd`/`priced` columns snapshotting cost at write time - stale after catalog refreshes and divergent from the global View D. Native provider USD plumbing - `TokenUsageDelta` carries no USD and only Werk reports `CostUSD` (`internal/werk/protocol.go`), so session totals would price differently from the account-wide panel; out of scope.
  - **View models & snapshots:** Add only optional `omitempty` fields on `ContextBar` (`pageview_band.go`), `HUDNode` (`pageview_hud.go`), and `overviewAgentItem` (`overview_agents_route.go#L42-L74`; frontend `OverviewAgent` is in `frontend/src/overview-agents.ts`). Old JSON/UI consumers ignore unknown fields; no existing SSE/WS event shape is broken.

- **Ledger identity, write path, and retention (`(2690)`, `(2691)`, `(2700)`):**
  - `event_id` = `<replyID>:<holderID>:<seq>:<index>` when the event carries a holder record sequence (`Seq > 0`; replay-stable per `backend.go` `Seq` docs), else `<replyID>:d:<atMs>:<process-local counter>`. Replayed lines are already quiet (`runner_events.go` `!quiet` guard before `emitTokenUsages`), so `event_id` + `INSERT OR IGNORE` is a duplicate-delivery backstop, not the replay mechanism. Werk callbacks (`StartSpec.Root` path, commit 25b82adc) derive the same identity fields from their spawn spec.
  - `root_reply_id` is the top-level ancestor of `reply_id` (resolved through registry `ParentReplyID` at emission); `parent_id` is the direct parent reply ID (empty for top-level). Both are persisted per row so subtree aggregation survives registry pruning.
  - Ledger rows ride the existing RAM-first / 30s debounced relaxed-WAL flush (commit 5161a755) in the same flush cycle as the global buckets; the hot cache updates immediately on receipt.
  - Retention: 35 days (`HarnessUsageRetentionDays`, `harness_usage.go#L13-L18`), matching the global panel's horizon. Before pruning, rows older than the cutoff are folded, in the same transaction, into one carry row per `(reply_id, harness, account_key, model)` with `event_id` `carry:<reply_id>:<harness>:<account_key>:<model>` (token sums added on conflict, `ts_ms` = newest folded row), so `cumulative` stays exact while carry rows fall outside every rolling window.
  - Hot cache: bounded per `performance.md` (active sessions plus a capped LRU of recently viewed ones), keyed by reply ID, holding per-model token sums and a 5h turn window. A projection for an un-warmed session schedules one single-flight asynchronous warm from the ledger off the render path and omits the optional fields until the warm completes and triggers a normal refresh; renders never wait on SQLite.

- **Hover strip content vs mockup data (`(2696)`):** The v2 mockup's upper strip shows a tree rollup (`하위 6개 포함 $X`) on the left and account-wide 5H (`계정 전체 · 세션 9`) on the right; `(2689)=c` (confirmed after the mockup) rejects both for the hover. Implement the mockup's strip layout and interaction exactly, but bind both halves to self-only data: left label `이 세션 누적`, right label `이 세션 최근 5시간`, and the `이 세션 단독` scope label placed in the `.sub` slot of each half (replacing the mockup's rollup / account-wide sub-lines). Side-by-side capture comparison treats these text/data differences as intended.

- **High-fill readout fallback (`(2694)`):** When the narrowest `.ro` readout variant (mockup `pickFit`) does not fit the right gutter (fill end + 10px to soft marker - 8px, or to the bar end once fill passes the soft marker), render the readout as a contrast-backed chip right-aligned inside the filled region; any inline segment label whose box intersects the chip is demoted to an elbow-leader callout, preserving zero label overlap. *Rejected:* moving the readout into the upper strip header - the 64px single-band strip has no free slot without growing the reveal height.

- **HUD / Overview absent usage (`(2693)`):** `native: true` agents omit the usage line entirely (no telemetry source exists); non-native agents with no recorded deltas render the line with `—` placeholders so the summary slot is stable once usage arrives.

- **Compact composer mode (`(2699)`):** Compact mode keeps its existing `.sb-ctx` ring/percentage with no morph reveal (the full-width bar-pie needs the conversation-width row); clicking the compact meter still opens the View D modal. Uncertainty: the compact row may later want a reduced reveal; out of scope here.

- **Retired legacy code (`(2698)`, structural replacement):** Remove the `.ctx-tip` markup in `dashboard.tmpl` `r-ctx`, its CSS (`dashboard-conv-trace.css` `.ctx-tip*` rules, `dashboard-compact-composer.css` `.ctx-tip` rule, `dashboard-ctx-breakdown.css` `.cbd-open .ctx-tip`), the `Tip*` fields on `ContextBar` that only feed it, and the click donut popover (`dashboard-ctx-breakdown.js` / `.css`, their `pages.go` asset registrations, and the `ctx-bd-src` template emitted by `pageview_ctxbreakdown.go` via the `ctxBreakdown` template func). Keep the breakdown row computation in `pageview_ctxbreakdown.go` as the bar-pie segment source. Update or retire the browser tests that assert the removed surfaces (`testdata/composer-controls-and-meter.browser.cjs`, `testdata/convo-composer-layout.browser.cjs`, `testdata/ctx-breakdown.browser.cjs`, `testdata/composer-meter-fixture.cjs`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Zero per-render disk/SQLite I/O on hot paths (`performance.md`):** Maintain a bounded in-memory hot cache of per-session / per-agent cumulative totals and rolling 5-hour turn windows, updated incrementally on `RecordHarnessTokenUsage` and warmed lazily once per active session. Page renders (`pageview_band.go`), HUD projections (`pageview_hud.go`), and SSE ticks MUST NOT issue per-render SQLite queries.
- **Descendant coverage:** Recursive tree aggregation for `GET /s/{replyID}/usage` MUST include all retained descendants (completed, waiting, and closed children: the union of registry `Registration.ParentReplyID` edges and ledger `parent_id` edges, walked from the requested reply ID over rows sharing its `root_reply_id`), not only currently running HUD nodes, so finished worker costs are never dropped.
- **Pricing reuse & graceful unpriced handling:** Price per the `Pricing` decision above (plan-usage catalog at aggregation time); report `unpricedTokens` / `unmatchedModelRows` for unknown model IDs rather than failing or fabricating `$0.00`.
- **Selector & layout invariants:**
  - Preserve `#r-ctx .sb-ctx` contract consumed by `dashboard-mini-frame-emitter.js` and `frontend/src/lib/mini-frame-bridge.test.ts`.
  - Preserve compact composer mode (`.sb-ctx` ring/percentage layout in `dashboard-compact-composer.css`).
  - Mount the View D click modal outside SSE-replaced `#r-ctx` so live stream updates never tear down or reset an open modal.
  - Respect `prefers-reduced-motion: reduce` (disable or shorten the `0.44s` morph animation cleanly).
- **TypeScript authoring:** New frontend controller/rendering code MUST be authored in strict TypeScript under `agents-plugin-tool/frontend/src/` and built into `agents-plugin-tool/internal/wsdashboard/assets/generated/`.

## Prior Art

- Global View D token matrix rendering and formatting helpers: `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js`, `usage-token-matrix.js`, and `plan_usage_token_matrix.go`.
- Existing HUD hover card and Overview agent inspector: `agents-plugin-tool/frontend/src/hud-card.ts`, `frontend/src/overview-agents.ts`, and `internal/wsdashboard/assets/dashboard-hud.js`.
- Existing context breakdown categorization: `agents-plugin-tool/internal/wsdashboard/pageview_ctxbreakdown.go`.
- Approved Opus High v2 visual/interaction mockup: `ai-docs/assets/mockups/261210/context-bar-telemetry-overhaul/index.html`.

## Verified Tree Facts

Verified against HEAD 5277915941 on 2026-12-10 using Git object reads (this documentation checkout omits source directories).

- `agents-plugin-tool/internal/wsagent/backend.go#L639-L651`: `TokenUsageDelta` currently contains only `ProjectRoot`, `At`, `Harness`, `AccountKey`, `Model`, `Input`, `Output`, `CacheRead`, and `CacheWrite`; identity, event ID, native USD and turn count are not carried by this struct. `runner_events.go#L438-L467` fills root/harness/account/model/time and calls `OnTokenUsage`; replay uses the existing quiet guard at lines 43-45.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L39-L51`: the separate `HarnessTokenUsageDelta` adds `AtMs` and `Turns` but also lacks session identity, event ID and USD. `daemon_runtime.go#L239-L247` implements dashboard `RecordHarnessTokenUsage` by forwarding to `planUsage.recordTokenUsage`; the similarly named wsmeta method at `harness_usage.go#L99-L130` writes global hourly/daily aggregates.
- `agents-plugin-tool/internal/wsdashboard/pageview_band.go#L43-L77`, `pageview_hud.go#L32-L66`, and `overview_agents_route.go#L42-L74` are the current projection types. None supplies the proposed cumulative/rolling usage fields. The Go Overview type is `overviewAgentItem`; `OverviewAgent` is its frontend interface.
- `Registration.ParentReplyID` is in `agents-plugin-tool/internal/wsdashboard/registry.go#L82-L151`. It is a registration parent edge; the proposed `root_reply_id` belongs to the new ledger, not the existing global buckets.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L416` defines `r-ctx` and `.sb.sb-top`/`.sb-ctx`; `dashboard-conv-trace.css#L80-L107` styles `.ctx-tip`. The click listener actually targets `#r-ctx .sb-ctx`, and creates a body-level `.ctx-bd` portal in `dashboard-ctx-breakdown.js#L25-L35` and `#L114-L124`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-mini-frame-emitter.js#L30-L34` and `agents-plugin-tool/frontend/src/lib/mini-frame-bridge.test.ts#L553-L557` consume the exact selector `#r-ctx .sb-ctx`. `dashboard-compact-composer.css#L152-L158` hides the standard bar/token/cache children and shows the compact percentage.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js#L16-L20` and `#L115-L135` produce 10 columns: harness/model label, input, output, cache read, cache write, total, estimated USD, coverage, share, cache hit. Existing totals use `pricedUSD` (capital USD); the session endpoint's `self` and `treeMatrix` totals reuse the same casing.
- `/rail/usage` is registered in `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L126`. Session routes trim `/s/` then split reply ID and subpath in `page_routes.go#L55-L70`; the new usage handler must be wired into that dispatcher. No existing session-usage handler is declared there (bounded search: `git grep -n 'sub == "usage"' HEAD -- agents-plugin-tool/internal/wsdashboard/page_routes.go` returns no matches).
- Existing frontend tests are `agents-plugin-tool/frontend/src/hud-card.test.ts`, `overview-agents.test.ts`, and `lib/mini-frame-bridge.test.ts`. Morphing-bar/high-fill/modal tests are planned additions, not existing test names. `internal/wspricing/pricing.go` exposes `Tokens`, `Catalog.Estimate` and `EstimateBuiltin` without file or network I/O.

## Prior Decisions

- 25b82adc (2026-12-06, commit): "ProjectRoot comes from Record.Root for harness emissions and StartSpec.Root for Werk callbacks" — bearing: constrains
- 5f876981 (2026-12-05, commit): "Keep rich telemetry outside BoardAgentStamp and board rendering so token and activity updates cannot invalidate the board SSE region." — bearing: constrains
- 358e4ffb (2026-12-05, commit): "Inline header controls retire the gutter DOM and padding cascade; one symmetric conversation track remains independent of badge and companion state." — bearing: constrains
- 5161a755 (2026-11-30, commit): "dashboard token usage updates hit RAM immediately, flush to SQLite on a 30s debounce + shutdown close via relaxed WAL tx" — bearing: constrains
- 261122-feat-ws-dashboard-session-stats (2026-11-22, Decisions): "Scope toggle: This session vs Include children (subtree rollup)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent/backend.go, wsmeta/store.go, wsdashboard projections and frontend controllers under agents-plugin-tool/ |
| scope.surface | cross-module | wsagent delta callback to wsdashboard and wsmeta; new session HTTP response |
| scope.new_public_symbol | yes | TokenUsageDelta.ReplyID, RootReplyID, AgentID, ParentID and ContextBar.SelfCumulative/SelfRolling5h |
| scope.new_type_contract | yes | session_token_usage_turns and GET /s/{replyID}/usage JSON |
| scope.test_surface | new-files | existing hud-card.test.ts, overview-agents.test.ts and mini-frame-bridge.test.ts plus planned morph/modal tests |
| complexity.reuse_points | confirmed | internal/wspricing pure estimates, View D rendering, registry parent edges and current context breakdown |
| complexity.side_effect_risk | high | new persistent turn ledger and ingestion/cache updates interact with existing global accounting |
| risk.correctness | high | replay deduplication, retained descendant attribution and rolling cutoff must preserve exact totals |
| risk.fit | moderate | two unfinished phases share accounting scope with session-stats and must preserve compact composer and mini-frame selectors |
| risk.test | high | restart/replay, zero-I/O hot rendering and responsive callout geometry need independent verification |
| risk.security_or_contract | moderate | additive session HTTP and SQLite contracts require old-reader preservation and session scope isolation |

## Phases

### Phase 1: T0 per-session token ledger, hot cache, `/s/{replyID}/usage` endpoint, and HUD/Band/Overview projections

**Goals:**
- Extend `wsagent.TokenUsageDelta` (`internal/wsagent/backend.go`, `runner_events.go`) to carry `ReplyID`, `RootReplyID`, `AgentID`, and `ParentID` across all harnesses (Claude, Codex, AGY/ACP, Pi, Werk) without altering global bucket aggregation.
- Add the isolated `session_token_usage_turns` SQLite table and retention/query helpers in `internal/wsmeta`, leaving `harness_token_usage_buckets` and `harness_token_usage_daily` untouched.
- Add a bounded in-memory hot session/agent telemetry cache in `internal/wsdashboard` (populated on turn deltas and warmed once per active session) feeding:
  1. Optional `SelfCumulative` and `SelfRolling5h` fields on `ContextBar` (`pageview_band.go`) — strictly this session only.
  2. Optional cumulative `Usage` summary (`input`, `output`, `cacheRead`, `cacheWrite`, `cacheHitPct`, `usd`, `priced`) on `HUDNode` (`pageview_hud.go`) and `overviewAgentItem` (`overview_agents_route.go#L42-L74`; frontend `OverviewAgent` is in `frontend/src/overview-agents.ts`) — strictly that single subagent only.
  3. Dedicated endpoint `GET /s/{replyID}/usage` (wired into the `page_routes.go` session dispatcher) returning explicit `scope: "session_tree"`, `rootReplyId`, `descendantCount`, `self` (`cumulative` + `rolling5h`), and recursive `treeMatrix` (this session + all retained descendants, standard View D harness-to-model rows with `totalsAll`/`modelsAll`, `rolling` `5h`/`24h`/`7d`, `activeSessions*`, and `hourly` rows) per the API decision. The endpoint is click-driven, not a render hot path, so it may read the ledger.
- Retention prune with carry-row folding (35 days) in the flush transaction.

**Deferred to Phase 2:**
- Frontend morphing status bar, View D click modal UI, and `#hud-tooltip` / `.d-ov-agent-pop` rendering.

**Verification:**
- Unit & `-race` Go tests covering:
  - Identity propagation across harnesses and dedup by `event_id`.
  - Self-only cumulative vs rolling 5H cutoff (turns older than 5h excluded from `rolling5h`, retained in `cumulative`); `24h`/`7d` window bounds and `activeSessions` counts.
  - Retention: rows past 35 days fold into carry rows, `cumulative` unchanged across a prune, carry rows excluded from all rolling windows.
  - Pricing parity: identical tokens yield identical `pricedUSD` in the session endpoint and the global `/rail/usage` token matrix; unknown models land in `unpricedTokens`.
  - Un-warmed session projection omits the optional fields without a synchronous SQLite read, then fills after the async warm.
  - Recursive descendant tree aggregation including completed/closed children, excluding sibling/unrelated sessions.
  - Zero SQLite reads during warm `ContextBar`/`HUDNode` page renders (per `performance.md`).
  - Compatibility tests verifying old `harness_token_usage_*` tables remain untouched, additive JSON fields are `omitempty`, and `GET /s/{replyID}/usage` returns explicit `scope` and handles unknown/empty sessions cleanly.
- From `agents-plugin-tool/`, run `go test -race` on modified packages (`./internal/wsagent`, `./internal/wsmeta`, `./internal/wsdashboard`) and `go vet ./...`; use `ws/exec.locked` for the multi-package race checks per the current execution policy.

### Result (a72910c9b8) - 2026-12-11

**Landed:** `45c3d0d9f9..a72910c9b8`, plus the review fix `305a830047`. The release-compatibility record is in `92595936a1`.
- **`wsagent` identity:** `TokenUsageDelta` now carries `ReplyID`, `RootReplyID`, `AgentID`, `ParentID` and `EventID` for every harness. `AgentID` equals `ReplyID` for runner conversations. The root is resolved from immutable resident parent IDs plus the closed index under `r.mu`, so no ancestor conversation lock is taken (`89853a0282`). Global bucket aggregation is unchanged.
- **`wsmeta` ledger:** `session_token_usage_turns` is a T0 additive table, and `harness_token_usage_*` is untouched. The flush transaction applies 35-day retention, folding expired turns into `carry:<reply>:<harness>:<account>:<model>` rows. Carry rows never enter rolling windows.
  - Indexes: reply- and root-leading, plus `idx_session_token_usage_parent` and a partial `idx_session_token_usage_expiry`. The expiry index skips carry rows and has a no-expiry probe.
  - `LoadSessionTokenUsageSnapshot` returns SQL aggregate totals plus a bounded 5h row window of at most 16,384 rows. On overflow it omits the optional cold projection instead of publishing partial totals.
  - Also added: `LoadSessionTokenUsageChildren` and `LoadSessionTokenUsageEventIDs`.
- **`wsdashboard` hot cache:** RAM-first, capped at 256 idle / 1280 total entries, 32 MiB and 8192 recent event IDs, with a 60s rewarm cooldown. Render paths never read SQLite. A cold miss starts an async single-flight warm, built outside `mu`, whose completion wakes the page and its ancestors.
- **Projections:**
  - `ContextBar.SelfCumulative`, `SelfRolling5h` and `SelfRolling5hBins` (20 × 15-minute bins).
  - `HUDNode.Usage` and `overviewAgentItem.Usage` as `agentUsageSummary` (input, output, cacheRead, cacheWrite, cacheHitPct, usd, priced). Native rows get no usage.
  - `GET /s/{replyID}/usage` returns `scope:"session_tree"`, `rootReplyId`, `descendantCount`, `self` and a recursive View D `treeMatrix` with rolling 5h/24h/7d plus the additive `activeSessionsRolling` and `hourlyCount`. Descendants are found by walking ledger parent edges iteratively, so retained closed and ledger-only middle subtrees count.

**Verification:**
- `go test -race ./internal/wsmeta/...`: PASS.
- Full `go test -race -timeout 75m ./internal/wsdashboard/`: no data races. Its only failures are environmental or pre-existing at `b30bfca530`, plus the CSS class collision fixed in `fb74f444d4` (see Phase 2):
  - `TestSessionPageFollowsTheLanguageChoice`: stale at `df0c1c4138`.
  - `TestCommandModalFileOpBudget`: embedded workflow packages are not generated on this host.
- `go vet ./...`: PASS.
- `go test -race ./internal/wsagent/ ./internal/wsmeta/... ./cmd/ws-mcp/` (final tree): `wsmeta` ok. The failures are all environmental, in files this branch does not touch:
  - `TestPermissionHTTPRegistryAbsentAndLegacy` and `TestDowngradeLegacyWriterSlotProvenance` fail under `-race` load (one with `git rev-parse: not a git repository`) and pass when rerun alone.
  - `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild`: embedded workflow packages are not generated on this host.
- The tests cover:
  - identity propagation and `event_id` dedup
  - cumulative vs rolling 5h, 24h and 7d bounds, and `activeSessions`
  - the carry fold leaving `cumulative` unchanged across a prune
  - pricing parity with `/rail/usage`, with unknown models landing in `unpricedTokens`
  - omission before warm, then fill after warm
  - recursive trees, including closed and ledger-only middle subtrees, excluding siblings
  - zero SQLite reads on warm renders
  - expiry index use and the window bound
  - concurrent pending and persisted redelivery
  - unknown or empty sessions at the endpoint

**Decisions:**
- `AgentID == ReplyID`.
- `EventID` on the delta for ledger identity.
- Lock-free ancestry.
- Additive `activeSessionsRolling`, `hourlyCount` and `SelfRolling5hBins`.
- The overflow policy: a window cap that omits the projection, never partial totals.
- Release-compatibility row 48, graded T0 patch-safe. Turns recorded under an older daemon are missing from the ledger and only show as absent usage.

### Phase 2: Morphing bottom status bar, View D session-tree click modal, and HUD/Overview 1-line usage summary

**Goals:**
- Implement the morphing bottom status bar and View D click modal in strict TypeScript under `agents-plugin-tool/frontend/src/` (compiled to `internal/wsdashboard/assets/generated/`), wired into `dashboard.tmpl` and `dashboard-conv-trace.css` (and retiring the superseded legacy hover `.ctx-tip` / click `.ctx-bd` trigger on `.sb-top` while preserving `#r-ctx .sb-ctx` and compact-composer `.sb-ctx`):
  - Fixed `32px` `.sb-top` hover target with `pointer-events: none` on reveal/callouts.
  - `0.44s` morphing full-width `30px` bar-pie with WCAG inline segment labels, staggered alternating top/bottom elbow-leader callouts (0 overlap/crossing), and high-fill (`>= 85%`) inline readout fallback.
  - `64px` single-band upper telemetry strip labeled `이 세션 단독` (left: `이 세션 누적`, right: `이 세션 최근 5시간`; `~174px` total reveal height), bound to self-only data per the hover-strip decision.
  - Compact composer mode keeps its ring with no morph reveal; its click opens the same modal.
  - Remove the retired legacy code listed in `## Decisions` and update the affected browser tests.
  - Clicking `.sb-top` opens the View D 10-column harness-to-model modal mounted outside `#r-ctx`, fetching `GET /s/{replyID}/usage`, clearly badged `현재 세션 + 하위 N개 재귀 집계`, with the mockup's `세션 전체 / 5H / 24H / 7D` range controls, KPIs, and sparkline, NO `세션 트리별` toggle, and handling 404/empty gracefully.
- Update `frontend/src/hud-card.ts` (`#hud-tooltip`) and `frontend/src/overview-agents.ts` (`.d-ov-agent-pop`) to render the compact 1-line cumulative usage summary (`in/out` tokens · cache hit `%` · estimated `$`) directly below the context bar: omitted for `native: true` agents, `—` placeholders for non-native agents without recorded usage.

**Verification:**
- Frontend TypeScript typecheck/build (from `agents-plugin-tool/frontend/`: `npm run typecheck`, `npm run build`, and `node build.mjs --check`; `npm run build` alone does not typecheck, per `frontend/package.json` and `frontend/build.mjs#L14`) and unit tests (`hud-card`, `overview-agents`, `mini-frame-bridge`, morphing bar / high-fill readout fallback / View D modal).
- Real headless Chromium / Playwright verification at `1280px`, `960px`, and `760px` comparing rendered captures side-by-side against `ai-docs/assets/mockups/261210/context-bar-telemetry-overhaul/index.html`, asserting:
  - Strict `32px` `.sb-top` hover boundary (no layout shift, `pointer-events: none` on reveal/callouts).
  - Zero callout overlap/crossing and readable high-fill (`>= 85%`) readout fallback (in-fill contrast chip, intersecting inline labels demoted to callouts).
  - Side-by-side mockup comparison excludes the intended hover-strip text/data differences (self-only labels and values).
  - `이 세션 단독` hover label vs `현재 세션 + 하위 N개 재귀 집계` modal badge and absence of any `세션 트리별` toggle.
  - Compact 1-line usage summary visible without clipping in both `#hud-tooltip` and `.d-ov-agent-pop`, and clean fallback when usage is absent.
  - SSE stream updates do not close or reset an open View D modal; compact composer `.sb-ctx` and mini-frame emitter remain intact.

### Result (fb74f444d4) - 2026-12-11

**Landed:** `639d9471da..fb74f444d4`:
- P2-A morph bar: `639d9471da`, `fc8d6b6e7d`.
- P2-B modal: `97f6e532a0..e041acfb43`.
- P2-C usage line: `05c90b802a`.
- Review fixes: `3be64dcfff` (scrub readout), `fb74f444d4` (CSS class collision).
- Harness fix: `e5bbef06d0`.

**Morphing bar** (`frontend/src/context-bar-morph.ts`, `lib/context-bar-morph{,-layout}.ts`, `assets/dashboard-context-bar.css`):
- The open state lives on the persistent `#r-ctx` (`.sb-open`, `.sb-instant`, `.sb-scrub`). A MutationObserver keeps it across SSE swaps.
- The reveal stays inside the fixed 32px `.sb-top` with `pointer-events:none`.
- A 0.44s morph produces the 30px bar-pie with inline WCAG labels, alternating elbow-leader callouts, and a high-fill in-fill chip.
- Scrubbing re-plans the readout with the resting gutter rule. If it doesn't fit, it uses the chip or keeps the resting readout, so it never clips.
- The 64px `이 세션 단독` strip (누적 / 최근 5시간 with a 20-bin sparkline) is bound to `ContextBar.Self*`.
- Compact composer mode keeps the ring with no reveal. Clicking its `.sb-ctx` opens the modal.

**Retired:**
- the `.ctx-tip` hover and the click donut
- `dashboard-ctx-breakdown.js`
- the `Tip*` fields, `ctxBreakdown`, `ctxBreakdownHTML` and `ctx-bd-src`
- `ctx_breakdown_browser_test.go` and `testdata/ctx-breakdown.browser.cjs`

`dashboard-ctx-breakdown.css` was renamed to `dashboard-context-bar.css`. `ctxBreakdownView` is kept.

**Spine:** the `ws:session-usage-open` CustomEvent (`frontend/src/lib/session-usage-events.ts`) carries the reply ID from `.sb-top[data-reply-id]`.

**View D modal** (`frontend/src/session-usage-modal.ts`, `lib/session-usage-modal{,-model}.ts`, `assets/dashboard-session-usage.css`):
- Mounted on `body`, outside `#r-ctx`.
- Fetches `GET /s/{replyID}/usage` on open and on manual refresh; there is no polling.
- Shows the badge `현재 세션 + 하위 N개 재귀 집계`, the `세션 전체 / 5H / 24H / 7D` range controls, KPIs and a sparkline. 5H and 24H use hourly bins and 7D uses 7×24h. There is no `세션 트리별` toggle.
- Handles 404, empty and error states.
- Reuses View D through the hostless `WsUsage.tokenViewD(doc)`, and adds 27 `js.ssu.*` keys.

**HUD/Overview 1-line usage** (`frontend/src/lib/agent-usage-line.ts`, shared by `hud-card.ts` and `overview-agents.ts`):
- Format: `↑ in / ↓ out · 캐시 n% · ~$x`. Partial pricing shows `~$x+`, unpriced shows `—`, and tiny amounts show `<$0.01`.
- Non-native rows without usage show `—` placeholders in the same slot. Native rows omit the line.
- `dashboard-hud.js` and the Overview `parseItem` now pass `usage` through. Adds 5 `js.agentusage.*` keys.

**Verification:**
- **Frontend:**
  - `npm run typecheck`: OK.
  - `npm test`: 2980 pass, 0 fail, 3 skipped.
  - `node build.mjs --check` and `npm run build`: OK, 56 bundles.
- **Targeted browser tests** (Chromium, with `WS_PLAYWRIGHT_MODULE` set): all PASS.
  - `TestContextBarMorphBrowser` at 1280/960/760 checks:
    - the 32px hover boundary
    - `pointer-events`
    - callout overlap and crossing
    - high-fill and scrub readout fit
    - the hover label vs the modal badge, and no tree toggle
    - SSE swaps keeping the modal open
    - the compact `.sb-ctx`
  - `TestSessionUsageModalBrowser`.
  - `TestHUDCardBrowser`: 3/3 after the harness fix.
  - `TestOverviewRelatedAgentsBrowser`, `TestConvoComposerLayoutBrowser` and `TestComposerControlsAndMeterBrowser`.
- **Visual comparison against `ai-docs/assets/mockups/261210/context-bar-telemetry-overhaul/index.html`:**
  - `/tmp/bulge-p2a-captures/impl-{1280,960,760}.png` vs `mock-*.png`: match, apart from the intended self-only strip text and data.
  - `/tmp/bulge-p2b-captures/ssu-impl-*.png` vs `ssu-mock-*.png`: match.
- **HUD card captures:** `/tmp/bulge-p2c-captures/compare-*.png` (card vs the 261209 HUD hover mockup) show the usage line beneath the context bar.
- **Full `-tags browser` sweep of `internal/wsdashboard`** (672 tests): 142 failures. Every one reproduced with an identical first error at base `b30bfca530` in a pooled checkout. Causes include `/api/locks` 503, missing embedded workflow packages, and existing geometry and console-error assertions. None comes from this branch.

**Review (lite):** `code-review-lite`, `code-review-performance`, and a frontend coverage pass. Fixes:
- Important, ledger-only subtree discovery: fixed in `305a830047`.
- Important ×2, retention full-table scan and unbounded cold warm: fixed in `305a830047`.
- Important, scrub readout clipping: fixed in `3be64dcfff`.
- Minor, stale release-compatibility row 23: fixed in `92595936a1`.

**Integration fixes:**
- `TestHUDCardBrowser` hit a pre-existing live `#r-tree` swap about 1.8s after load, which happens even with session usage disabled. The harness now also retries when the projected row vanishes mid-hover (`e5bbef06d0`).
- The new `.now` and `.sep` classes collided with the tracker and whiteboard stylesheets. They are now `sb-now` and `sb-sep` (`fb74f444d4`).

**Not done:** the legacy non-frontend HUD fallback card does not render the usage line. Only the TypeScript `hud-card.ts` card does.


## Resolution (2026-12-11)

Session token ledger + /s/{replyID}/usage, morphing context bar with self-only strip, View D session-tree modal, and HUD/Overview usage line landed with lite review fixes.
