---
title: "Locks 원격 텔레메트리 안내 문구(js.lk.tele.jobs.only) 전 로케일 실시간 수집 기준 갱신"
related:
  261217-bug-locks-idle-telemetry-status-and-hello-identity: "preceding fix (12ff38650a5a) that enabled live remote telemetry polling while idle"
  261218-refactor-split-dashboard-locks-view-asset: "sibling todo/ refactor for splitting 82.7 KiB dashboard-locks-view.js (kept untouched here)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fdeed19d0186af37
sage-review-completeness-reviewed: fdeed19d0186af37
completed: 2026-12-18
---

# Update Locks Remote Telemetry Copy (`js.lk.tele.jobs.only`) Across All Locales

## Background

`261217-bug-locks-idle-telemetry-status-and-hello-identity` (`12ff38650a5a`) corrected idle remote host connection display and immediate hello identity propagation; collection already existed and remains modal-demand-driven, including at zero active jobs (predecessor Result; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js#L13-L16). However, the remote-host graph note rendered via `js.lk.tele.jobs.only` still reads `"Collected during jobs only"` in English (`"잡 실행 구간만 수집"` in Korean) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`, contradicting the live behavior.

Owner approved updating this copy across all 11 locales via Home Discuss WB `(5832)=a`.

## Decisions

- **Update all 11 locale values for `js.lk.tele.jobs.only` (`(5832)=a`):** Replace the stale `"Collected during jobs only"` wording in `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json` with concise telemetry wording reflecting live collection while connected across both idle and active job periods using concise, idiomatic translations in the compact register of nearby `js.lk.tele.*` labels. The wording must describe collection while viewing Locks across idle and active jobs; it must not imply continuous background collection or assert the current host health.
  - Rejected: Leaving `"Collected during jobs only"` unchanged (`(5832)=b`).
- **Keep i18n key name `js.lk.tele.jobs.only` unchanged (announced consequence of `(5832)=a` + `(5833)=a` + T0 policy):** Do not rename the key and do not edit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` (currently 82.7 KiB, tracked separately for split in `261218-refactor-split-dashboard-locks-view-asset`).
- **Compatibility tier: T0 transparent:** Value-only copy update to an existing i18n key; no wire, store, manifest, or key-name surface changes. Each binary embeds its own locale values (agents-plugin-tool/internal/wsi18n/i18n.go#L31-L32); ClientTable exposes client keys (same file#L310-L326) and lkGraphBuild reads the unchanged key (agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js#L649-L668). Older binaries retain their bundled wording; rebuilding with the new tables displays the new values without migration.

- **(5851) — Technical, auto-confirmed from the autonomous design-review issue:** Use conditional wording about collection while viewing Locks over connected-only wording, because collection requires modal demand (`agents-plugin-tool/internal/wsdashboard/lock_metrics.go:65-69`) and the caption appears for every remote graph regardless of health (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:668`). This clarifies the already-confirmed idle/active collection scope without changing collection behavior. Exact idiomatic translations remain implementation work. **Rejected:** wording that implies continuous background collection or guarantees current host health.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Edit only the 11 locale JSON tables under `agents-plugin-tool/internal/wsi18n/tables/` (and any existing test literal asserting `"Collected during jobs only"` if one exists); do not modify `dashboard-locks-view.js` or add new i18n keys.
- Preserve modal-demand semantics in every translation: describe collection while viewing Locks across idle and active jobs, without implying continuous background collection or current host health.
- Preserve exact JSON formatting, key ordering, and valid UTF-8 across all 11 locale files (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).

## Prior Decisions

- 261217-feat-rail-slash-folder-free-drag-and-refusal-transparency (2026-12-18, commit): "Pre-merge check verified 0 conflicts and only disjoint-key overlaps in the 11 internal/wsi18n/tables/*.json files (8,499 unique keys each, valid JSON)." — bearing: supports
- 059ac7bb05 (2026-12-18, commit): "Assignment restricted changes to the 11 wsi18n locale tables under agents-plugin-tool/internal/wsi18n/tables; ticket, source, tests, and allowlists untouched." — bearing: supports
- 261218-refactor-split-dashboard-locks-view-asset (2026-12-18, commit): "Owner approved (5832)=a (11-locale i18n copy update for js.lk.tele.jobs.only) and (5833)=a (todo/ module-split refactor for dashboard-locks-view.js) on Home Discuss WB." — bearing: constrains
- 261217-bug-locks-idle-telemetry-status-and-hello-identity (2026-12-17, commit): "Owner-confirmed (3728)=a, (5464)=a, (5469), (5470)=a, (5471)=a; strict T0 compatibility with startup-free on-demand modal telemetry ((3733)=a) preserved." — bearing: constrains
- 73577254d3 (2026-12-17, commit): "Chose explicit own-property status === 'ok' in modal m.hosts as healthy without adding client clocks or changing wire/SQLite schemas (T0 transparent); server already enforces the 15s freshness window." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Eleven agents-plugin-tool/internal/wsi18n/tables/*.json files; existing key at L2477 in each. |
| scope.surface | internal | Existing caption values; unchanged lookup in agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js#L668. |
| scope.new_public_symbol | no | Existing js.lk.tele.jobs.only retained; no new keys. |
| scope.new_type_contract | no | Existing string values only; no signatures or schema changes. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsi18n/keys_test.go and i18n_test.go; browser-tagged locks_timeline_browser_test.go#L30-L33. |
| complexity.reuse_points | confirmed | Existing ClientTable and lkGraphBuild consume unchanged key. |
| complexity.side_effect_risk | low | Value-only edits preserve keys and JSON structure; no polling or storage changes. |
| risk.correctness | moderate | Captions must cover idle and active collection without implying startup collection outside modal demand. |
| risk.fit | moderate | Eleven translations must match adjacent compact telemetry captions. |
| risk.test | moderate | Key parity cannot establish idiomatic meaning; Node helper needs browser tag and explicit test filter. |
| risk.security_or_contract | low | Existing key and JSON string shape retained; no wire, store or manifest changes. |

## Phases

### Phase 1: Update `js.lk.tele.jobs.only` Copy Across All 11 Locales

Update the `js.lk.tele.jobs.only` value in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` so remote telemetry graph notes accurately describe collection across idle and active states while viewing Locks, without implying continuous background collection or current host health.

- Search for `js.lk.tele.jobs.only` and `"Collected during jobs only"` across Go, JS/TS, and test files to ensure no stale assertion breaks.
- Match the concise telemetry-caption register of adjacent `js.lk.tele.*` keys (`slot.tip`, `hover`, `disconnected`, `connected_idle`, `partial_idle`).
- Verification:
  - `go -C agents-plugin-tool test -count=1 ./internal/wsi18n`
  - `go -C agents-plugin-tool test -count=1 ./internal/wsdashboard -run 'TestI18n|TestClientTable|TestLocks'`; the Node helper suite is excluded by this filter and its browser build tag. Run it explicitly with `go -C agents-plugin-tool test -tags browser -count=1 ./internal/wsdashboard -run '^TestFrontendLocksNodeSuite$'` (agents-plugin-tool/internal/wsdashboard/locks_timeline_browser_test.go#L1-L33).
  - Verify all 11 locale JSON files parse cleanly, retain identical key sets, and contain no remaining `"Collected during jobs only"` or equivalent jobs-only phrasing for `js.lk.tele.jobs.only`.

### Result (79e8edf691) - 2026-12-18

Updated `js.lk.tele.jobs.only` in all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) to modal-demand wording covering collection while viewing Locks across idle and active jobs, without implying continuous background collection or current host health. Key name `js.lk.tele.jobs.only` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` remain unchanged; no stale test literal referenced `"Collected during jobs only"`.

Verification:
- `go -C agents-plugin-tool test -count=1 ./internal/wsi18n` — PASS
- `go -C agents-plugin-tool test -count=1 ./internal/wsdashboard -run 'TestI18n|TestClientTable|TestLocks'` — PASS
- `go -C agents-plugin-tool test -tags browser -count=1 ./internal/wsdashboard -run '^TestFrontendLocksNodeSuite$'` — PASS
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — exit 0
- All 11 locale JSON files parse cleanly, share identical key sets (8507 keys each), and contain no remaining `"Collected during jobs only"`.

Review: Lead independent full 4-lens review (review-handler `id:manlyastrologybadgewool`, Mode: full) CLEAR with 0 findings over `6061e7a382114f78597056e34025c48918faa2f1..79e8edf691e7b6acfe00335e2cb3a38e88e794fe` (consolidated findings `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/ce80e798-01-findings.md`).
