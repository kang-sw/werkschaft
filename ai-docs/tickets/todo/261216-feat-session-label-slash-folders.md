---
title: "세션 라벨의 슬래시 경로를 접이식 폴더로 표시"
---
# Session label slash folders

## Background

Labels such as `project/frontend/review` currently appear as flat session names.
Use their slash paths as collapsible visual folders inside existing rail sections,
without introducing a folder store or changing session identity. The full label
remains the durable name; a folder is a frontend projection of that name.

## Decisions

- **(5028)=a — Owner confirmed:** Support multi-level (`a/b/c`) collapsible
  slash folders within existing workspace/worktree and favorites/starred
  sections. Preserve nested hired-peer `.rkids[data-parent]` ownership units
  and subagent badges. Malformed or whitespace-padded paths (`/a`, `a/`,
  `a//b`, `FE / BE`, any empty segment, or any segment with leading/trailing
  spaces) remain ordinary flat labels. Folder-contained rows display only
  the leaf segment. Hover/tooltip, session header/title, search/command palette,
  and inline rename editor show the full path.
  Preflight the 64-character maximum before `POST /s/{id}/label`; folder
  moves must show a clear error rather than silently truncate.
  **Rejected:** (5028)=b, single-level folders only; (5028)=c, splitting
  whitespace-padded slash labels such as `FE / BE`.
- **(5029)=a — Owner confirmed:** Integrate folder destinations into the
  existing pointer-based rail DnD engine. Preserve `dragstart` prevention;
  do not add conflicting native HTML5 session dragging. Dropping a session
  onto a folder header/container prepends that folder prefix through
  `POST /s/{id}/label`. Dropping onto the section root strips folder
  prefix(es). Dropping onto another session retains reorder and dwell-to-nest
  (`.rkids`) behavior. Collapsed folder headers aggregate working/running,
  unanswered asks, and `call_user` alerts using the collapsed-worktree
  aggregation pattern.
  Phase 1 excludes whole-folder dragging (multi-session batch rename and
  partial failure recovery) and moving/renaming remote mesh sessions.
  **Rejected:** (5029)=b, whole-folder batch dragging in Phase 1.
- **Compatibility Tier: T0 transparent (pure frontend).** No new wire,
  store, schema, or label syntax is needed. Current backend validation
  permits slash text and limits labels to 64 Unicode runes:
  `agents-plugin-tool/internal/wsdashboard/label_route.go:40`,
  `:60`, `:70`, with `NewSessionLabel` additionally rejecting double
  quotes at `default_session_name.go:279`. Creation uses the same validator
  at `agents-plugin-tool/internal/wsagent/runner_create.go:140`.
  The route validates and persists by reply ID at `label_route.go:170`,
  `:197`, `:202`; SQLite/cache and legacy file writers/readers are at
  `:78`, `:96`, `:113`, `:129`, `:141`.
  Runner storage likewise uses `rec.ReplyID` at `runner_create.go:878`,
  `:885`, `:887`. Existing templates show full labels
  (`assets/dashboard.tmpl:286`, `:648`) and maintain reply-ID ownership
  (`:619`); `assets/dashboard-rail.js:694` posts to the encoded reply-ID
  route while `:695` retains the full label for editing.
  Older binaries using these existing paths read/write the same ordinary
  string and display `folder/session` flat without data loss. Reopening the
  new UI reconstructs folders from that retained string; no recovery or
  migration is required. This verdict is scoped to this frontend change,
  not a claim about unrelated historical store formats.

## Constraints

- Read the applicable manuals before implementation:
  `ai-docs/manuals/shipped-surface-boundary.md`,
  `ai-docs/manuals/release-compatibility.md`,
  `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`,
  `ai-docs/manuals/dashboard-style.md`,
  `ai-docs/manuals/frontend-authoring.md`, and
  `ai-docs/manuals/live-ui-workflow.md`.
  If scope reaches a different Implementation Conventions row, read that
  row's manual too. Shipped text must remain downstream-first.
- Keep backend label validation, storage and reply-ID routing unchanged.
  Check proposed folder-move length in Unicode code points before any
  truncating helper or request. Existing `labelClean` truncates via
  `Array.from(v).slice(0, max)` at
  `assets/dashboard-actions.js:158`; do not silently reuse that behavior
  for folder moves. Preserve server refusals and display request errors.
- New independent frontend logic belongs in strict TypeScript under
  `agents-plugin-tool/frontend/src/`; keep classic-script bridges minimal.
  Follow Read -> Compute -> Write scheduling, keyed DOM patching, focus/IME
  preservation, bounded scalar state and teardown. Do not add per-frame
  full-collection scans, detached DOM caches, or polling for folder status.
- Follow borderless Material tonal surfaces: `--wb-bg`, `--wb-card`,
  `--wb-muted`, `--wb-fg`, `--wb-muted-fg`, `--wb-primary` and semantic
  status tokens. Use quiet hover/selection fills and visible focus, not
  outlined folder cards or hardcoded theme colors.
- Follow unified test waits (`rule.unified-test-wait-criteria`).
  Go positive waits use `wstestutil.Wait/WaitSignal/WaitContext/WaitDeadline`
  with 1m local / 3m CI budgets, `WS_TEST_WAIT_TIMEOUT`, deadline clamping
  and stall diagnostics. No new sleeps/raw timers/arbitrary timeout loops.
  Timeout-error tests use fake clocks or `ShortTimeoutContext/ShortTimeoutTimer`
  (<=2s); negative checks require a causal barrier or justified inline
  `testwait:allow-negative`; elapsed-time measurements require the timing tag.
  JS/TS/Playwright use shared testwait helpers and inherited harness defaults,
  condition-based waits, no fixed sleeps or per-test timeout literals.
  Do not expand frozen baselines. Keep tests isolated and OS/CI portable.
- Owner (3909)=a: execution guidance is host-neutral. Inspect
  `exec.lock_profiles` with `ws/config.get` before heavy verification.
  Use `ws/exec.locked` and an available configured profile where applicable;
  when none is configured, omit `profile` and run locally.
- This todo draft does not authorize implementation or ready promotion.
  Resolve the queue and perform populated design/completeness reviews at
  promotion. No implementation Result is claimed here.

## Verified Source Map

Paths below are relative to `agents-plugin-tool/internal/wsdashboard/`
unless prefixed otherwise. Line references describe this checkout, not edit
instructions; re-find the named symbols when implementing.

| Surface | Verified evidence and relevance |
|---|---|
| Rail data/build | `rail.go:41` `railOrderedView`, `:92` `railBaseView`; `pageview_rail_build.go:137` `groupRailMembership`, `:239` `buildRailViewWith`, `:481` `sortRailRows`. Keep existing membership/order contracts. |
| Template ownership | `assets/dashboard.tmpl:594` `r-rail`; `:619` `rsessions` emits parent row then its `.rkids[data-parent]`. Folder projection must not split those units. |
| Rename/header/hover | `assets/dashboard-rail.js:687` `railRename`; `assets/dashboard-actions.js:175` `labelHead`, `:192` `labelShow`, `:206` `labelStart`, `:232` `labelSave`; `dashboard.tmpl:286` `sname`, `:648` `session-hover`. |
| Pointer DnD | `assets/dashboard-rail-interactions.js:404` `rdUnit`, `:423` `rdRow`, `:486` `rdDwell`, `:644` `rdRowOrLife`, `:740` `rdStart`, `:822` `rdEnd`, `:901` `rdDrop`, `:914` `rdSave`; `:939` pointerdown and `:950` dragstart prevention. |
| Fold/status | `assets/rail.js:151` `wtCollapsed`; `:900` worktree disclosure state; `:914` `wtRollup` traverses hidden live ownership rows, aggregates attention/running/asks/subagents and deduplicates descendant exec counts. Reuse its status pattern without counting a session twice through nested folder headers. |
| Styling | `assets/dashboard-rail.css:16` rail tonal surface; rail styles also include `dashboard-rail-leads.css`, `dashboard-rail-overlays.css`, `dashboard-rail-menu.css`, `dashboard-rail-popovers.css`. |
| Search/palette | `agents-plugin-tool/frontend/src/lib/command-modal-host.ts:173` reads session name from rail `.rid`; `frontend/src/command-modal.ts:1282` sets `activeLeadLabel` from resolved label. Audit these consumers when row text becomes a leaf; retain the full name. `search_palette_test.go:8` verifies modal bridges. |
| Distinct OS-folder feature | `agents-plugin-tool/frontend/src/rail-folder-drop.ts:1` is OS folder/workspace drop, with `DROP_ENDPOINT` at `:12`; its `rail-folder-drop.test.ts` and `rail_folder_drop_browser_test.go` are existing coverage, not the new slash-label feature. |

## Open Decision Queue

Last ID: 5069

- **(5067) Folder collapse persistence:** Should folder disclosure survive rail
  updates only, page reloads, or synchronization across clients? What is its
  scope/key across workspace/worktree and starred sections? Existing worktree
  collapse storage is prior art, not approval for a new persistence contract.
- **(5068) Existing prefix on folder drop:** For `old/sub/name` dropped on
  `new/deep`, should the result be `new/deep/old/sub/name` (literal prepend)
  or `new/deep/name` (replace old prefix)? Root drop strips all valid prefixes
  as confirmed; malformed flat slash labels also need an explicit move rule.
- **(5069) Ownership-unit label projection:** If a hired peer's full label has
  a different folder prefix than its parent, which folder owns the intact
  parent/`.rkids` unit and what leaf/full display should that peer use?
  Preserve ownership regardless; do not silently choose a conflicting
  per-row grouping policy.

## Phases

### Phase 1: Render slash folders and integrate session moves

Depends on resolving (5067)–(5069) before implementation. Implement the confirmed
multi-level parsing, scoped folder projection, disclosure, full-name consumers,
pointer destinations, and collapsed status rollups as one reviewable feature.
Preserve existing rail order, starred placement, hired-peer ownership, badges,
reveal/navigation and session-target reorder/dwell behavior. Whole-folder batch
moves and remote mesh moves/renames remain excluded.

Acceptance must cover:

- `a/b/c` yields nested folders and leaf `c`; identical prefixes in different
  sections do not merge. Mixed ordinary and malformed slash labels remain flat.
- Full paths survive hover, header/title, command/search results and inline
  editing, including after rename, SSE/keyed row replacement, and rail refresh.
- Folder-header/container and section-root drops perform the confirmed label
  mutation by reply ID, with clear errors and no silent truncation. Test 64
  versus 65 Unicode code points (including supplementary characters), no-op
  destinations, request failure and cancellation; retain original labels on
  refusal. Resolve the queue before asserting existing-prefix outcomes.
- Session targets still reorder and dwell-to-nest. Dragging preserves intact
  ownership units; hired peers and subagent badges do not disappear. Native OS
  folder drop behavior remains distinct and does not intercept session drags.
- Nested collapsed folder headers reflect working/running, unanswered asks and
  call_user changes without double-counting. Check expanded and collapsed
  ancestors, current-session reveal, focus/keyboard disclosure, rename IME and
  teardown. Use existing disclosure accessibility patterns.

Verification (run from `agents-plugin-tool/`; record actual commands/results):

1. Build `node frontend/build.mjs --install`; run
   `npm run --prefix frontend verify`; generate assets then run
   `python3 scripts/generate-package-assets.py --check`.
   The verify command includes TypeScript, unit tests and frontend source/wait
   contracts; run additional targeted post-write/parser contracts if affected.
2. Extend focused rail tests and run only affected unit/VM filters.
   Existing targets include `TestRailDragTrackpadRelease`
   (`rail_drag_trackpad_test.go:7`), `TestRailRowsStructuredSignalsAndNodeCache`
   and `TestRailRowsClientRecovery` (`rail_rows_client_test.go:7,14`),
   `TestSearchPaletteAssets`, `label_route_test.go`, and
   `testdata/rail-worktree-fold.test.cjs`. Add independent parser/move tests
   in frontend TypeScript; do not mistake OS-folder-drop tests for coverage.
3. Opt in to targeted browser protocol/interaction regression coverage for this
   new pointer-drop label mutation. Extend the closest fixtures and run named
   filters only: `TestRailDragReorderBrowser` / `TestRailDragLiveBrowser`
   (`rail_drag_browser_test.go:29,43`), `TestRailWorktreeFoldBrowser`
   (`rail_worktree_fold_browser_test.go:34`), and new explicitly named
   slash-folder drop/rename cases. Existing rename script coverage is
   `TestHeadRenameScript` (`label_route_browser_test.go:180`).
   Never run unfiltered full dashboard/whiteboard browser sweeps per ticket.
4. Follow `live-ui-workflow.md`: prepare/build a dedicated FE live-source
   worktree, watch TypeScript as needed, then verify the live-source swap and
   visual peek/look in both themes with nested folders, starred rows, hired
   peers, collapsed alerts and pointer drops. Trigger swap only under that
   manual's explicit owner-approval rule; otherwise provide the exact prepared
   command for the owner. Capture observed UI evidence and use EMS if needed.
5. Record skips, warnings, omitted broad suites and measured interaction/DOM
   costs honestly in the implementation Result. No backend race sweep is
   required for this frontend projection.
