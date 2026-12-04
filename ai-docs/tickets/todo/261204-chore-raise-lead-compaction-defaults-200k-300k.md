---
title: "리드 압축 기본 기준선 70%|200k · 80%|300k 상향 (T0)"
related:
  261203-feat-home-tutorial-hub-and-compaction-ux: prior threshold adjustment
  261203-feat-idle-compaction-nudge: companion idle-time advisory behavior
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
