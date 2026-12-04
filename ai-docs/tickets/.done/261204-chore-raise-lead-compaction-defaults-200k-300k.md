---
title: "리드 압축 기본 기준선 70%|200k · 80%|300k 상향 (T0)"
related:
  261203-feat-home-tutorial-hub-and-compaction-ux: prior threshold adjustment
  261203-feat-idle-compaction-nudge: companion idle-time advisory behavior
completed: 2026-12-04
---

# Raise Lead Compaction Builtin Defaults to 70%|200k and 80%|300k (T0)

## Background

Owner confirmed `(2154)=a` and `(2155)=a` on 2026-12-04. Current lead compaction builtin defaults are `70%|180k` (advisory) and `80%|250k` (hard) in `agents-plugin-tool/internal/wsconfig/compaction.go:41-42` (raised from `60%|180k` / `80%|230k` in `261203-feat-home-tutorial-hub-and-compaction-ux`).

Raising the token caps to `70%|200k` and `80%|300k` gives 1M-context models 50k more headroom before hard compaction (the native 120% fallback becomes `360k`), while 200k-context models remain safely protected by the percentage term (`Threshold.Point` in `wsconfig/compaction.go:100-109`: `70%=140k`, `80%=160k`, fallback `192k`; no clamp issues). Idle-time compaction stays on the already-shipped `261203-feat-idle-compaction-nudge` (`100k` tokens / `25m` idle advisory prompt).

## Decisions

- `(2154)=a`: Raise builtin `compaction.lead_advisory` from `"70%|180k"` to `"70%|200k"` and `compaction.lead_hard` from `"80%|250k"` to `"80%|300k"`. **T0 compatibility tier** (`ai-docs/manuals/release-compatibility.md:62,154` — builtin defaults only; stored user overrides are untouched; older binaries ignore nothing new; patch-allowed).
- `(2155)=a`: Keep existing `idle-compaction-nudge` (`100k` / `1500s`); no forced idle auto-compaction.

## Constraints

- Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/config-settings-ui.md` if touched.
- Do not change worker defaults (`70%|200k` / `80%|500k`) or `CLAUDE_CODE_AUTO_COMPACT_WINDOW` (worker-only).
- Run Go/Playwright tests on remote `w5090` only (no local Windows `go test` per V3 policy).

## Phases

### Phase 1: Update Lead Compaction Builtin Defaults & Synced UI/Test Expectations

- `agents-plugin-tool/internal/wsconfig/compaction.go:41-42`: update `compaction.lead_advisory` -> `"70%|200k"` and `compaction.lead_hard` -> `"80%|300k"`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compaction-widget.js:15-16`: update duplicated JS defaults for `lead_advisory` / `lead_hard`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-rows.js:484`: update placeholder example (`"70% · 180k · 70%|180k"` -> `"70% · 200k · 70%|200k"`). Check `dashboard-settings-extras.js` too in case of any remaining `180k`/`250k` literal.
- Verify during implementation that `wsi18n/tables/*.json`, `config-manifest.json`, and `internal/mcp/compaction.go:437-440,525-530` read `CompactionDefaults` dynamically or contain no numeric literals.
- Update default-asserting tests:
  - `internal/wsconfig/compaction_test.go:132-133`
  - `internal/wsagent/compaction_advisory_test.go:49,62,355,380,460` (verify which expectations depend on defaults)
  - `frontend-compaction-widget.test.js`
  - `testdata/settings-compaction.browser.cjs`
  - `settings-ia-reorg.browser.cjs`

#### Verification Plan

- Remote `w5090` targeted Go tests (`./internal/wsconfig/...`, `./internal/wsagent/...`, `./internal/wsdashboard/...`).
- Affected Node/Playwright widget & settings tests.

### Result (947397ebc) - 2026-12-04

Raised lead builtin advisory/hard defaults to 70%|200k and 80%|300k,
with synchronized widget fallbacks and settings placeholder. Updated default
window/milestone, advisory percentage, idle advisory suppression, reset, and
queued sibling clamp expectations. Explicit override/parser fixtures retain
their original thresholds. Worker defaults, idle nudge policy, and
CLAUDE_CODE_AUTO_COMPACT_WINDOW remain unchanged.

MCP config entries read CompactionDefaults dynamically (internal/mcp/compaction.go:
494, 511, 528); locale tables and config manifests have no old lead default
literals. dashboard-settings-extras.js's 250000 is a diff-size limit.
settings-ia-reorg.browser.cjs seeds an explicit 77%|250k override and needs no
default update. Compatibility remains T0: builtin values only, with existing
stored config read/write behavior unchanged.

Verification:
- Local node --test internal/wsdashboard/frontend-compaction-widget.test.js:
  tests 9, pass 9, fail 0, skipped 0.
- w5090 exec_cauterize-revenue-oxygen, go test -count=1
  ./internal/wsconfig ./internal/wsagent ./internal/wsdashboard -run Compaction:
  ok github.com/kang-sw/devenv/internal/wsconfig 0.010s;
  ok github.com/kang-sw/devenv/internal/wsagent 30.877s;
  ok github.com/kang-sw/devenv/internal/wsdashboard 4.867s.
  Includes TestOnboardingSettingsCompactionBrowser in cached Chromium.
- GOOS=windows go vet ./internal/wsconfig ./internal/wsagent
  ./internal/wsdashboard: no diagnostics; combined remote command exit=0.
- git diff --check: passed.

Additional observation: TestSettingsIAReorgBrowser timed out in both false/true
modes at testdata/settings-ia-reorg.browser.cjs:66 waiting for
dashboard.lang_seeded .krow-jump, outside compaction. Baseline was not rerun,
per lead instruction; this is an unrelated observation, not a confirmed baseline.


## Resolution (2026-12-04)

Implemented in 947397ebcc10a97d51045890438f914b5a15950c. Targeted remote compaction Go/Playwright tests and Windows vet passed; local widget tests 9/9. Left branch for lead review and merge.
