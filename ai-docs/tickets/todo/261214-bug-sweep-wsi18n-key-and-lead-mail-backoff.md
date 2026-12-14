---
title: "리뷰 스윕 결함 보수: wsi18n 누락 키 11개 언어 보강 및 보관 리드 메일 감시 백오프 복구"
related:
  261214-feat-remote-chat-pwa-readability-and-ws-view: F1 introduced by 3f9e23a822
  261214-feat-worker-compaction-steer-reliability-and-wording: F2 introduced by 0e22761964
---

# Immediate Sweep Repair: Missing wsi18n Key and Lead Mail Watch Zero-Progress Backoff

## Background

The immediate watermark review sweep over `cd2e2834007522922b4e7b43cee4af6652043538..2074720339c190d68c1827815ce45dd4911cb498` (`review-paths/ee5836cc-01-findings.md`) returned `outcome: fix` with two blocking findings:

1. **F1 (Critical — `lite all` suite failure):** `agents-plugin-tool/frontend/src/remote-chat/ui-chat.ts:187` calls `t("인터랙티브 카드")` (defined in `ui-strings.ts:21` as `"Interactive card"`), but `js.remote.text.인터랙티브 카드` is missing from `agents-plugin-tool/internal/wsi18n/tables/en.json` and all 10 sibling locale tables (`3f9e23a822`), causing `TestEveryUsedKeyIsInTheEnglishTable` in `internal/wsi18n` to fail reproducibly.
2. **F2 (Important — performance regression in `lead_mail.go`):** Commit `0e22761964` changed `pause()` (`agents-plugin-tool/internal/mcp/lead_mail.go:146-163`) to return early on every process-wide `wakeHard` and unpaced `wakeNudge`. When a watched conversation cannot claim queued mail (notably an archived/hidden lead whose `mailChanged` returns early on `c.hidden` at `internal/wsagent/runner_conv_input.go:23-26`, while `setHidden` keeps the watch alive and `parkEligibleLocked` excludes hidden conversations), the watch loses its `leadMailRetryBackoff` (10s / 0.1 Hz) and re-executes `wsmailbox.Wait`, `signalMail`, conversation-loop wake, and `PeekMailSenders` on every daemon-wide mailbox wake without bound.

## Decisions

- **Autonomous immediate-sweep repair contract (`/lead-review` `### Immediate sweep`):** Fix both F1 and F2 cleanly in one bounded ticket executed by `ticket-worker-elevated` (required by Delegation Gate because F1 spans 11 locale tables and F2 changes concurrency/watch-loop wake arbitration across 2–4 Go files), then run targeted repair-diff re-review against `ee5836cc-01-findings.md` and close the claimed review slice.
- **F1 fix contract (11 i18n JSON tables, zero frontend/asset churn):**
  - Add `"js.remote.text.인터랙티브 카드": "Interactive card"` to `agents-plugin-tool/internal/wsi18n/tables/en.json`.
  - Add accurate non-empty localized translations (no placeholders, matching `TestOtherTablesHoldEveryEnglishKey`, `TestOtherTablesHoldOnlyEnglishKeysAndNames`, and `TestPlaceholdersMatchEnglish` in `internal/wsi18n/keys_test.go`) to all 10 sibling locale tables: `de.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`.
  - No frontend source edit or `frontend/build.mjs` / `generate-package-assets.py` regeneration is required (tables ship via Go `//go:embed tables/*.json` in `internal/wsi18n/i18n.go:31-32`).
- **F2 fix contract (`lead_mail.go` zero-progress backoff + paced wake):**
  - Pace wake-driven pause early-exits to `wsmailbox.WakeNudgeInterval` (1s) instead of waking on every unpaced hub `Nudge()`/`Wake()`.
  - Distinguish deliberate deferral (conversation armed child-mail debounce via `runner_mail_debounce.go`) from inability to claim (hidden/archived lead returning early on `c.hidden` in `runner_conv_input.go:23-26`) — e.g., via the `changed` callback contract or explicit watch hint at `internal/wsagent/runner_conversation.go:469` — so wake early-exit is armed **only** when debounce/deferral is active, while hidden/unable-to-claim watches retain the full `leadMailRetryBackoff` (10s) zero-progress backoff.
  - Preserve legitimate wake-during-debounce and wake-in-changed-pause-gap delivery semantics (`lead_mail_peek_test.go:167,225`, updating test hooks cleanly if the `changed` contract signature changes).
  - Add a deterministic regression test proving an archived/hidden lead watch with queued mail does **not** invoke `changed()` on repeated daemon-wide `wswake.Mailbox` `Wake()`/`Nudge()` bursts.
- **Compatibility tier: T0 transparent.** Adding an embedded translation key and fixing internal daemon mail-watch pacing change no MCP tool schema, wire protocol, `/mcp` hello, store format, or config manifest.
- **Rejected:** Suppressing or skipping `TestEveryUsedKeyIsInTheEnglishTable`; removing the debounce wake fix from `0e22761964` wholesale (which would regress fast parent-lead delivery when a worker turns done during debounce); handling F1+F2 via un-ticketed `delegate-implementer` (violates Delegation Gate for >2 files and concurrency watch-loop changes).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/ws-mcp.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Keep M1–M12 minor findings from `ee5836cc-01-findings.md` out of scope for this repair ticket so the repair diff stays tight and directly verifiable against F1 and F2.
- All Go tests must use event-driven synchronization and fake clocks/deterministic bounds per `ai-docs/manuals/testing.md` (no real wall-clock sleeps beyond existing tests).

## Phases

### Phase 1: Fix wsi18n Key Parity (F1) and Lead Mail Zero-Progress Backoff (F2)

1. **F1 — Complete 11-locale `wsi18n` table entries:**
   - Add `"js.remote.text.인터랙티브 카드"` with `"Interactive card"` in `en.json` and natural translations in `de.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json` (`"인터랙티브 카드"`), `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`.
2. **F2 — Restore zero-progress backoff and pace wake early-exits:**
   - Update `agents-plugin-tool/internal/mcp/lead_mail.go` (and sole production caller `agents-plugin-tool/internal/wsagent/runner_conversation.go:469` / `runner_conv_input.go` if the `changed` callback returns deferral/claimable intent) so:
     - Zero-progress watches that cannot claim mail (hidden/archived leads) do not break out of `leadMailRetryBackoff` on daemon-wide `Wake()`/`Nudge()` events.
     - Watches with active deliberate deferral (child-mail debounce) pace wake-driven rechecks to `wsmailbox.WakeNudgeInterval` (1s) while keeping wake-in-gap responsiveness for real non-debounced mail arrivals.
   - Update/add tests in `internal/mcp/lead_mail_test.go`, `internal/mcp/lead_mail_peek_test.go`, and `internal/wsagent/` covering:
     - Archived/hidden lead with queued mail stays backed off under repeated `wswake.Mailbox` `Wake()`/`Nudge()` bursts (zero extra `changed()` invocations during backoff).
     - Active debounced parent still wakes promptly (paced) when non-debounced mail arrives or debounce expires.
     - Wake arriving in the gap between `changed()` and `pause()` is not lost for active claimable watches.
3. **Verification (`w5090`):**
   - `go vet ./...`
   - `go test -race -count=1 ./internal/wsi18n`
   - `go test -race -count=1 ./internal/mcp -run 'TestLeadMailbox|TestWatchParked'`
   - `go test -race -count=1 ./internal/wsagent -run 'Test.*Mail|Test.*Debounce|Test.*Hidden'`
   - Run `CI_TEST_SHARD_PREPARED_ASSETS=1 bash scripts/ci-test-shard.sh verify` and targeted `lite all` check (noting environmental `.git` worktree pointer limitation for `wsgit`/`gitbatch` on `w5090` if applicable).
