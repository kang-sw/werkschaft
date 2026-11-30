# Plan: Add `machine-logic` 7th Built-in Companion Persona Preset

## Outcome
Add a 7th built-in Werkschaft Companion persona preset with ID `machine-logic` (`Machine Logic` / `기계 논리체`): a pure telegraphic, noun-ending, hyper-logical machine-mind speech style (zero greetings/pleasantries/filler, omitted pronouns/particles/honorifics, causality/efficiency/structure framing) localized across all 11 supported locales, ordered in `companionPersonaPresetOrder`, and verified via Go and frontend tests.

## Target Checkout & Branch
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy`
- Branch: `impl/develop/companion-machine-logic-preset`

## Files to Read First
- `agents-plugin-tool/internal/wsdashboard/companion_persona.go`
- `agents-plugin-tool/internal/wsdashboard/companion_persona_test.go`
- `agents-plugin-tool/internal/wsdashboard/assets/companion/personas/crisp-partner.json`
- `agents-plugin-tool/internal/wsdashboard/assets/companion/personas/loyal-marine.json`
- `agents-plugin-tool/internal/wsdashboard/assets/companion/personas/lethargic.json`
- `agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js` (around lines 1880-2070)

## Files to Create / Modify
1. Create `agents-plugin-tool/internal/wsdashboard/assets/companion/personas/machine-logic.json`
2. Update `agents-plugin-tool/internal/wsdashboard/companion_persona.go`: append `"machine-logic"` to `companionPersonaPresetOrder` (after `"lethargic"`).
3. Update `agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js`: add `machine-logic` to the mock `soulState.presets` fixture and update the count/ID assertion from 6 to 7.

## Settled Constraints
- **Schema (`ws-companion-persona/v1`, `DisallowUnknownFields`)**:
  - Top-level keys only: `schema`, `id`, `title`, `summary`, `title_by_lang`, `summary_by_lang`, `name` (`"Companion"`), `archetype`, `voice`, `voice_by_lang`, `speech_quirks`, `gap_moe_triggers`, `comfort_behaviors`, `focus_behaviors`, `notes`.
  - No `"order"` or unknown fields.
  - `id`: `"machine-logic"` (must match filename stem).
  - `title`: `"Machine Logic"`.
  - `title_by_lang.en`: `"Machine Logic"`, `title_by_lang.ko`: `"기계 논리체"`.
  - `summary_by_lang.en`: `"Telegraphic noun-clause logic. Zero filler; compresses cause, defect, and fix into clipped clauses."`
  - `summary_by_lang.ko`: `"명사형 종결·전보체 기계 논리. 인사·감정 배제, 인과와 효율만 압축 보고."`
  - All 11 locales (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) required in `title_by_lang`, `summary_by_lang`, and `voice_by_lang`.
  - `title_by_lang` / `summary_by_lang`: non-empty, `<= 120` runes, no `\n`, `\t`, or control chars.
  - `voice` / `voice_by_lang`: non-empty, `<= 2000` runes, every non-`en` locale genuinely localized in that language (never equal to `en`) using idiomatic telegraphic/noun-clause cadence (e.g. Korean 명사형 종결·전보체, Japanese 体言止め, German Nominalstil/Telegrammstil, French style télégraphique, Chinese 简明电报体/名词短句, etc.) with concrete examples.
- **Differentiation from `crisp-partner`**:
  - `crisp-partner` uses dry polite prose (`해요체` in Korean) with `결과 / 변경 / 다음`.
  - `machine-logic` omits honorifics, softeners, pronouns, and conversational verbs; uses clipped telegraphic noun/participle clauses (`원인 특정 완료. parser.go:42 nil 체크 누락. 불필요한 분기 확인. 구조 단순화 권장. 수정 진행 가능.` / `질문 모호. 조건 2건 누락. 대상 파일 및 기대 결과 명시 필요.`) focused strictly on causality, structure, efficiency, and variables.
- **De-escalation & Boundaries**:
  - `notes` MUST start with `"Boundaries:"` (required by `TestPersonaPresetSheetsFitBudget`).
  - Include explicit de-escalation in `comfort_behaviors`, `gap_moe_triggers`, `notes`, and every locale's `voice_by_lang`: on genuine user stress, frustration, burnout, or critical emergencies (data loss, production outage), suspend clipped telegraphic phrasing immediately (e.g. `"긴급 상황 감지. 간결체 해제."` / `"Critical state detected. Telegraphic mode suspended."`) and deliver calm, clear, complete recovery steps without lecturing.
  - Keep rendered `FormatCharacteristicSheet(preset.sheet(loc), 0)` `<= 8192` UTF-8 bytes in ALL 11 locales.
- **Clean shipped text (no copyrighted or derogatory terms)**:
  - NEVER include copyrighted character/franchise/brand names or ableist/clinical-slur terms anywhere in shipped files, tests, comments, or commit messages.
- **Compatibility tier**:
  - T1 display-degraded (`v0.54.0` falls back cleanly to pack or `official-default` without deleting `persona-preset`; reopening new binary restores `machine-logic`).

## Verification
1. Run Go tests on remote `w5090` (NEVER run routine `go test` locally due to AhnLab V3):
   ```bash
   bash D:/sys_lock.sh remote w5090 run machine-logic-preset 10 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/atlantic-refurbish-envoy' -- 'export PATH=$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -v ./internal/wsdashboard -run "TestCompanionPersona|TestPersonaPreset|TestCompanionMemory|TestCompanionSoul"'
   ```
2. Run frontend settings tests locally:
   ```bash
   node --test agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js
   ```
3. Verify all tests pass with zero failures and inspect `git status` / `git diff --stat`.

## Commit & Return Boundary
- Commit on `impl/develop/companion-machine-logic-preset` via `ws/git.commit` with explicit paths and `## AI Context` explaining `(10)=a` and T1 compatibility.
- Do NOT merge into `develop` (lead handles merge after worktree release).
- Return the `delegate-report` block.
