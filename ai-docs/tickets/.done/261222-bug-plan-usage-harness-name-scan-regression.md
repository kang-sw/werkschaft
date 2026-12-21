---
title: "텔레메트리 7D 병합 이후 plan_usage 하네스명 스캔 회귀 복구"
related:
  261221-feat-telemetry-reset-dropdown-7d-and-noise-cleanup: regression origin (d64e71c2)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 3154abcf978538f1
completed: 2026-12-22
---

# Restore `TestCommonCodeHasNoHarnessNameBranch` after telemetry 7D `plan_usage` merge

## Background

Pre-existing failure on `origin/develop` (`b539bb41f2d1`) surfaced during Slot 1 verification (Sub Dogfood `#261`, blocking future full-suite review sweeps and release gates).

`TestCommonCodeHasNoHarnessNameBranch` in `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` fails on three untouched files under `agents-plugin-tool/internal/wsdashboard/` introduced by the telemetry 7D merge (`d64e71c2`, chaining `59a3a4db32` and `8b3d3df5f0`):

1. `agents-plugin-tool/internal/wsdashboard/plan_usage.go` — `entriesLockedCutoff` (`:1014-1044`) contains persisted `"claude"` (`:1022`) and `"codex"` (`:1032`) assignments without a top-level declaration marker. Commit `59a3a4db32` extracted the body from `entriesLocked` (`:1005-1012`) into `entriesLockedCutoff`, leaving the `(1881 survivor)` persisted-name comment orphaned on the delegating wrapper (`agents-plugin-tool/internal/wsdashboard/plan_usage.go#L1005-L1012`; it does not literally contain `Retained name check:`). Allowlist counts (`"claude"` x5, `"codex"` x2 at `harness_name_scan_test.go:205-206`) already match.
2. `agents-plugin-tool/internal/wsdashboard/plan_usage_openai.go` — `unifiedCodexOpenAIEntryLockedCutoff` (`:171-`) contains `"Codex / OpenAI"` (`:174`) without a declaration marker because the same `59a3a4db32` extraction left the `"Retained name check:"` comment on the delegating wrapper `unifiedCodexOpenAIEntryLocked` (`:165-169`). Allowlist count (`"Codex / OpenAI"` x1 at `harness_name_scan_test.go:224`) already matches.
3. `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_slots.go` — `telemetryGroupRank` (`:128-137`) added an unclassified common-code `switch` with `case "claude_gpt": return 1` (`8b3d3df5f0`). `"claude_gpt"` is adapter-owned AgY family metadata already defined in the exempt adapter file `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:90-93` (`agyGroupByKey`, which maps `"gemini"` -> `order: 0`, `"claude_gpt"` -> `order: 1`), and `plan_usage_telemetry_slots.go:75` already reads `agyGroupByKey[entry.Group]`.

## Decisions

All decisions below are low-risk internal dogfood/CI-guard fixes auto-confirmed under `pref.low-risk-autonomy-ci-soak-and-sweeps` and `pref.drain-first-and-dogfood-batch-triage` (no user-visible behavior, API, wire, or compatibility change):

- **(6470) Restore per-declaration `"Retained name check:"` markers on extracted `*Cutoff` functions.**
  - Add a `"Retained name check:"` (`1881` survivor) doc comment on `entriesLockedCutoff` (`agents-plugin-tool/internal/wsdashboard/plan_usage.go:1014-1017`, covering both persisted `"claude"` at `:1022` and `"codex"` at `:1032` and referencing `TestPlanUsageHistoryValidatorsKeepPersistedNames`).
  - Add a `"Retained name check:"` doc comment on `unifiedCodexOpenAIEntryLockedCutoff` (`agents-plugin-tool/internal/wsdashboard/plan_usage_openai.go:171`, covering persisted display label `"Codex / OpenAI"` at `:174`).
  - Update the delegating wrapper comments (`entriesLocked` and `unifiedCodexOpenAIEntryLocked`) to concise delegation comments (or leave harmless wrapper text) without touching allowlist counts in `harness_name_scan_test.go:205-206,224`.
  - Rejected: weakening `harness_name_scan_test.go`'s `marked()` logic to traverse delegating wrappers (per-declaration marking is intentional and self-tested at `harness_name_scan_test.go:506-536,801-803`).
- **(6471) Replace the common-code `"claude_gpt"` literal branch in `telemetryGroupRank` with `agyGroupByKey` lookup.**
  - In `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_slots.go:128-137`, replace the literal `switch group` (`"gemini"` / `"claude_gpt"`) with a lookup against the existing adapter-owned map:
    ```go
    func telemetryGroupRank(group string) int {
        if spec, ok := agyGroupByKey[group]; ok {
            return spec.order
        }
        return 2
    }
    ```
  - This preserves exact runtime ranking (`"gemini"` -> `0`, `"claude_gpt"` -> `1`, unknown -> `2`, matching `plan_usage_agy.go:90-93`) and keeps common code free of harness-name literals without widening `harness_name_scan_test.go`'s allowlist.
  - Rejected: adding a new `site(plan_usage_telemetry_slots.go, "claude_gpt", ...)` allowlist entry in `harness_name_scan_test.go` (duplicates adapter-owned keys into common code, contrary to `harness_name_scan_test.go:18-49`).
- **Compatibility tier: T0 transparent.**
  - Changes only Go comments and an internal sort-rank lookup that produces identical string values and order (`plan_usage.go:1022,1032`, `plan_usage_openai.go:174`, `plan_usage_agy.go:90-93`, `plan_usage_telemetry.go:30-51`). No MCP tool/argument, wire payload, store schema, or config surface changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Do not modify or relax `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` rules or allowlist entries unless verification uncovers an unrelated pre-existing count mismatch (none expected; escalate if encountered).
- Keep all produced JSON/wire fields, persisted harness names, display labels, and telemetry slot sort ordering bit-for-bit unchanged.

## Prior Decisions

- 261221-feat-telemetry-reset-dropdown-7d-and-noise-cleanup (2026-12-22, commit): "Compatibility tier T0 transparent: additive telemetrySlot.resetWindows, optional window=five_hour|seven_day, legacy resets map and telemetryResponse unchanged, /rail/usage?history=1 stays RAM-only." — bearing: constrains
- 59a3a4db32 (2026-12-22, commit): "telemetrySnapshot builds slot choices from entriesLockedCutoff(now-skew) while snapshot.entries keeps live expiry filtering for history/matrix consumers. Both builds RAM-only over bounded entry set." — bearing: constrains
- 8b3d3df5f0 (2026-12-22, commit): "resetWindows sorted five_hour before seven_day, gemini before claude_gpt; Resets fallback preserved in resetAt." — bearing: constrains
- 3f45e7a731 (2026-12-16, commit): "Fixes v0.55.10 release-gate critical blocker RG55-10-C1" — bearing: supports
- 1639522a9f (2026-11-29, commit): "the agy literal/const and resolveAgySlotLoginCmd live in adapter-owned plan_usage_agy.go; common code calls isAgySlotHarness." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names plan_usage.go, plan_usage_openai.go, plan_usage_telemetry_slots.go and plan_usage_telemetry_test.go under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | Only unexported entriesLockedCutoff, unifiedCodexOpenAIEntryLockedCutoff and telemetryGroupRank change; wire fields stay unchanged |
| scope.new_public_symbol | no | Phase 1 adds comments and reuses existing helpers; no exported symbol |
| scope.new_type_contract | no | Existing function signatures and agyGroupSpec.order remain unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_test.go exists; bounded search for telemetryGroupRank in that file found no direct test |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go#L90-L93 defines agyGroupByKey with orders 0 and 1; plan_usage_telemetry_slots.go#L75 already reads it |
| complexity.side_effect_risk | low | Comment changes plus a read from the existing map replace a pure rank switch with identical known and unknown outputs |
| risk.correctness | moderate | Must preserve ranks 0, 1 and fallback 2 and attach markers to the actual literal-owning declarations |
| risk.fit | low | Existing per-declaration marker policy at agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L506-L536 and adapter map provide both implementation patterns |
| risk.test | moderate | Direct telemetryGroupRank coverage is absent in the named test file; guard and focused telemetry tests are required |
| risk.security_or_contract | low | Phase 1 preserves persisted names, labels, JSON fields and ordering; no new API, schema, credential access or writer |

## Phases

### Phase 1: Restore Cutoff declaration markers and remove common-code `claude_gpt` literal branch

1. Add the `"Retained name check:"` `(1881)` marker comment to `entriesLockedCutoff` in `agents-plugin-tool/internal/wsdashboard/plan_usage.go` and clean up `entriesLocked`'s orphaned doc comment.
2. Add the `"Retained name check:"` marker comment to `unifiedCodexOpenAIEntryLockedCutoff` in `agents-plugin-tool/internal/wsdashboard/plan_usage_openai.go` and clean up `unifiedCodexOpenAIEntryLocked`'s orphaned doc comment.
3. Refactor `telemetryGroupRank` in `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_slots.go` to derive order from `agyGroupByKey[group].order` with default `2`, preserving identical ordering for `"gemini"`, `"claude_gpt"`, and unknown groups.
4. Add or verify unit test coverage in `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_test.go` confirming `telemetryGroupRank` returns `0` for `"gemini"`, `1` for `"claude_gpt"`, and `2` for unknown keys.

#### Verification

From `agents-plugin-tool/`:
- `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent/` — must PASS with zero unmarked or unclassified sites.
- `go test -race ./internal/wsdashboard/ -run 'TestPlanUsage|TestTelemetry'` — must PASS.
- `go vet ./internal/wsdashboard/ ./internal/wsagent/` — must PASS cleanly.

### Result (634d113b) - 2026-12-22

Phase 1 landed in commit `634d113b8c6b699663009d6a84b06f14b99b9ea7` on `impl/develop/lingo-slush-jeep`:

- `plan_usage.go`: moved the `(1881)` persisted-name marker onto `entriesLockedCutoff` (the literal-owning declaration, referencing `TestPlanUsageHistoryValidatorsKeepPersistedNames`); `entriesLocked` is now a concise delegation comment.
- `plan_usage_openai.go`: moved the `"Retained name check:"` marker onto `unifiedCodexOpenAIEntryLockedCutoff` (covering `"Codex / OpenAI"`); `unifiedCodexOpenAIEntryLocked` is now a concise delegation comment.
- `plan_usage_telemetry_slots.go`: `telemetryGroupRank` now derives order from the adapter-owned `agyGroupByKey` map (fallback `2`), removing the common-code `"claude_gpt"` literal; ranks unchanged (`gemini` 0, `claude_gpt` 1, unknown 2).
- `plan_usage_telemetry_test.go`: added `TestTelemetryGroupRankUsesAgyAdapterOrder` pinning ranks `0/1/2/2` for `gemini`/`claude_gpt`/empty/unknown.
- `harness_name_scan_test.go` untouched; no wire fields, persisted names, display labels, or sort order changed (T0 transparent).

Verification (from `agents-plugin-tool/`):

- Pre-fix reproduction: `TestCommonCodeHasNoHarnessNameBranch` FAILED with exactly the 4 expected sites (`plan_usage.go` `"claude"`/`"codex"` unmarked, `plan_usage_openai.go` `"Codex / OpenAI"` unmarked, `plan_usage_telemetry_slots.go` `"claude_gpt"` unclassified).
- Post-fix: `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent/` PASS.
- `go test -count=1 -run TestTelemetryGroupRankUsesAgyAdapterOrder ./internal/wsdashboard/` PASS; `gofmt -l` clean on all 4 files.
- `go vet ./internal/wsdashboard/ ./internal/wsagent/` PASS (vet_exit=0, no warnings emitted).
- `go test -count=1 -run 'TestTestwaitRatchet$|TestWindowsTestStaticGuards$' ./internal/wstestutil/` PASS.
- `GOOS=windows GOARCH=amd64 go build ./cmd/ws-mcp/...` PASS (build artifact removed, tree clean).
- `go test -race -count=1 ./internal/wsdashboard/ -run 'TestPlanUsage|TestTelemetry'` PASS (25.182s, pipe_exit=0).

Review: lead-selected `lite` scope over `e086f3ef4effe4ee473754f76d80a27922671a8e..634d113b8c6b699663009d6a84b06f14b99b9ea7` — fresh read-only `code-review-lite` (medium) and `code-review-performance:medium` reviewers both returned clean with no `escalation:` signal; no code change resulted, so the reviewed range is also the final code head.

Decisions: wrapper comments reduced to delegation notes so the per-declaration marker semantics in `harness_name_scan_test.go` stay strict (no allowlist/scanner weakening).
