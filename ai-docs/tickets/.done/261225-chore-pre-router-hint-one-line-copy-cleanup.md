---
title: "사전 라우터 토글 설명(js.controls.pre_router_hint) 1줄 정리 및 테스트 제약 해제"
related:
  261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract: supersedes (6809) copy constraint on js.controls.pre_router_hint
  261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff: supersedes (7390) copy constraint on js.controls.pre_router_hint after Track 2 lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8900d20b07fd763c
sage-review-completeness-reviewed: 8900d20b07fd763c
completed: 2026-12-25
---

# Clean Up Pre-Router Toggle Hint Copy to One Line Across All 11 Locales

## Background

In the dashboard session-controls panel (`agents-plugin-tool/frontend/src/lib/session-controls-panel.ts:308`), the "Pre-router" toggle renders `js.controls.pre_router_hint`. While sibling toggle hints are concise one-liners (`js.controls.sidecar_hint`: `"Use a helper for whiteboard replies."` / `"화이트보드 답장에 도우미를 사용합니다."`; `js.controls.computer_hint`: `"Allow control of your desktop."` / `"컴퓨터 사용을 허용합니다."`; `js.controls.history_hint`: `"Search and read past sessions."` / `"이전 세션을 검색하고 읽습니다."`), `js.controls.pre_router_hint` grew into a multi-sentence paragraph (four sentences in `en`, five in the other 10 locales; `agents-plugin-tool/internal/wsi18n/tables/en.json#L1405`, `ko.json#L1405`) detailing background prewarming, a 5-minute cold-start ceiling, and attachment/steer routing caveats across all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`).

Additionally, `TestPreRouterHintInEveryLocale` (`agents-plugin-tool/internal/wsi18n/keys_test.go:511-532`; doc comment L511-514, body L515-532) enforces that every locale's `js.controls.pre_router_hint` contains the literal digit `"5"` for the 5-minute cold-start budget.

Because `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff` (Erouter Track 2) is actively in flight and also edits `js.controls.pre_router_hint` across all 11 locales under `(7390)`, this cleanup is sequenced directly behind Track 2 via `blocked-by:` to avoid 11-locale merge conflicts and mid-run authority churn.

## Decisions

### Confirmed User Decisions

- **(7505)=a (Owner confirmed):** Replace `js.controls.pre_router_hint` across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) with a crisp one-line description matching sibling `js.controls.*_hint` toggles, removing the 5-minute cold-start ceiling, background prewarm note, and attachment/steer routing trivia; update `TestPreRouterHintInEveryLocale` to drop the digit-`"5"` constraint. Explicitly supersedes `(6809)` (from `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract`) and `(7390)` (from `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`) solely with respect to `js.controls.pre_router_hint` copy content.
  - *Rejected:* `(7505)=b` (short visible hint plus a separate hover-tooltip i18n key carrying cold-start/routing caveats — adds extra i18n surface area for internal timing trivia that does not belong on the toggle control).

### Technical & Compatibility Decisions (Auto-Confirmed per `pref.ticket-settlement-autonomy`)

- **(7610) Compatibility tier `T0` (announced, `ai-docs/manuals/release-compatibility.md`):**
  - Copy-only edit to an existing i18n key (`js.controls.pre_router_hint`) and its Go unit test; no key rename, no wire/MCP/config surface change, and no compatibility table row required.

- **(7611) Canonical 1-line copy parity & `TestPreRouterHintInEveryLocale` guard update:**
  - Target English and Korean strings (matching sibling `js.controls.*_hint` tone and length):
    - `tables/en.json`: `"js.controls.pre_router_hint": "Routes read-only questions, and board requests when the sidecar is on, before waking the Lead."` (amended by `(7612)`)
    - `tables/ko.json`: `"js.controls.pre_router_hint": "리드를 깨우기 전에 읽기 전용 질문과, 사이드카가 켜져 있으면 보드 요청을 먼저 분류합니다."` (amended by `(7612)`)
    - Remaining 9 tables (`de.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`): natural, idiomatic single-sentence translations conveying the exact English meaning with sibling brevity (no newlines, no `;` / `；`, no 5-minute / 3-second / prewarm / attachment / explicit-steer clauses; keep the sidecar-on condition per `(7612)`).
  - Update `TestPreRouterHintInEveryLocale` (`agents-plugin-tool/internal/wsi18n/keys_test.go:511-532`):
    - Keep the 11-locale count check (`len(Languages()) == 11`), per-locale non-empty check (no fallback to English), and stale English `"3 second"` / `"3-second"` negative check.
    - Remove the `strings.Contains(value, "5")` check and update the doc comment to reflect `(7505)=a`.
    - Add lightweight negative guards confirming no locale value contains `\n`, `\r`, `;`, or `；` (`(7613)`) and English drops the stale `"5 minute"` / `"5-minute"` budget wording (without snapshotting exact localized prose so future copyedits stay low-friction; no `"cold start"` ban per `(7614)`).
  - Leave `agents-plugin-tool/frontend/src/lib/session-controls-panel.ts` and `agents-plugin-tool/frontend/src/lib/session-controls-pre-router.test.ts` untouched (both reference only the key name `js.controls.pre_router_hint`, not its prose).

- **(7612) Keep the sidecar-enabled condition in the one-line copy (auto-confirmed technical, design review):**
  - The `en`/`ko` strings in `(7611)` now say board requests are routed only when the sidecar is on, over the unconditional "questions and board requests" wording - board requests reach the sidecar only when it is enabled (`agents-plugin-tool/internal/wsagent/ambient.go:139` `BoardSidecarEnabled` gate), and the current copy already carries "when enabled". Still one line per `(7505)=a`.

- **(7613) No-semicolon property carried forward (auto-confirmed technical, design review):**
  - All 11 values must contain no `;` or `；`, preserving the property verified in `d521b05c`, and `TestPreRouterHintInEveryLocale` gains a per-locale negative check for both characters, over leaving it unguarded - CJK translations could otherwise reintroduce `；`.

- **(7614) Drop the English `"cold start"` substring ban (auto-confirmed technical, design review):**
  - The English negative guard bans only the stale budget wording (`"5 minute"`, `"5-minute"`) plus the existing `"3 second"`/`"3-second"` check, over also banning `"cold start"` - a generic word ban would break future copyedits, contradicting the test's own "copyedits must not break this parity gate" doc comment.

## Constraints

- **Implementation manuals to read before editing:**
  - `ai-docs/manuals/testing.md` (Go test rules and static guards)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first user-facing copy)
  - `ai-docs/manuals/release-compatibility.md` (`T0` copy-only confirmation)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Sequencing:** Must land only after `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff` is in `.done/` (`blocked-by:` enforced).
- **Key & JSON parity:** All 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` must keep valid JSON, zero duplicate keys, matching placeholder sets, and exact English key parity.

## Prior Decisions

- 261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract (2026-12-23, commit 771bd385): "Scoped to js.controls.pre_router_hint across all 11 wsi18n tables per decision (6809) in 261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract (Compatibility Tier T0)." — bearing: contradiction-candidate (acknowledged: superseded by (7505)=a via `related:`)
- d521b05c (2026-12-23, commit): "Verified zero ';' or '；' and presence of digit '5' across all 11 tables" — bearing: contradiction-candidate (acknowledged: digit-5 requirement superseded by (7505)=a; no-semicolon wording still compatible)
- 09f25c8d (2026-12-23, commit): introduced `TestPreRouterHintInEveryLocale` at `keys_test.go#L511-L532` (only change to that site) — bearing: contradiction-candidate (acknowledged: digit-5 assertion removed by (7505)=a)
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-24, Decisions): "(7390) ... Update js.controls.pre_router_hint ... to drop the stale \"Messages with images, files, web selections, or console logs go straight to the Lead\" rule" — bearing: contradiction-candidate (acknowledged: superseded by (7505)=a after Track 2 lands via `blocked-by:`)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsi18n/tables/*.json (11 files) and agents-plugin-tool/internal/wsi18n/keys_test.go |
| scope.surface | internal | existing key js.controls.pre_router_hint copy only; key name unchanged; consumers session-controls-panel.ts#L308 and session-controls-pre-router.test.ts#L156 reference the key name only |
| scope.new_public_symbol | no | none; copy and existing test edit only |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | TestPreRouterHintInEveryLocale keys_test.go#L515; TestLocaleTablesHaveNoDuplicateKeys duplicate_keys_test.go#L11; TestPlaceholdersMatchEnglish keys_test.go#L421 |
| complexity.reuse_points | confirmed | existing TestPreRouterHintInEveryLocale and Languages() i18n.go#L143 are reused; no new helper |
| complexity.side_effect_risk | low | grep of pre_router_hint outside tickets finds only the 11 tables, keys_test.go, session-controls-panel.ts and session-controls-pre-router.test.ts (key-name only); no manual or wsflow reference |
| risk.correctness | low | single-sentence copy plus relaxed assertion; T0 per (7610) |
| risk.fit | moderate | copy must stay accurate against post-Track-2 routing (attachments routed, explicit steer direct per (7390)) and lands after 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff edits the same 11 lines |
| risk.test | low | go test ./internal/wsi18n covers JSON validity, duplicates, placeholders and parity |
| risk.security_or_contract | low | (7610) T0 copy-only; no key rename, wire, MCP or config change |

## Phases

### Phase 1: Update `js.controls.pre_router_hint` Across All 11 Locales and Relax `TestPreRouterHintInEveryLocale`

1. Update `"js.controls.pre_router_hint"` in all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) per `(7505)=a` and `(7611)`.
2. Update `TestPreRouterHintInEveryLocale` in `agents-plugin-tool/internal/wsi18n/keys_test.go` per `(7611)`: remove the digit-`"5"` assertion and stale 5-minute comment, keep 11-locale presence + `"3 second"`/`"3-second"` guards, and add single-line, no-semicolon (`;`/`；`), and stale English `"5 minute"`/`"5-minute"` negative checks per `(7613)`/`(7614)`.
3. Verify from `agents-plugin-tool/`:
   - `go test -count=1 ./internal/wsi18n/...`
   - `go test -count=1 ./internal/wsi18n -run 'TestPreRouterHintInEveryLocale|TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed|TestOtherTablesHoldOnlyEnglishKeysAndNames|TestOtherTablesHoldEveryEnglishKey|TestPlaceholdersMatchEnglish|TestLocaleTablesHaveNoDuplicateKeys'`


### Result (d7db7234) - 2026-12-25

Landed one-sentence `js.controls.pre_router_hint` in all 11 locales (sidecar-on condition kept per (7612)); `TestPreRouterHintInEveryLocale` drops the digit-5 check, adds no newline/`;`/`；` guard and English stale 5-minute guard. T0 copy-only. Verification: `go test -count=1 ./internal/wsi18n/...` ok. Review: lite (cdb516b296..d7db7234a9), clean receipt; Minor: stale-wording guard is English-only.
